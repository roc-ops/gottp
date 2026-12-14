package variable

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/memlimit"
)

// A python <vars> body is run by Python TTP's load_python_exec with exec.
// LoadPython follows the part of Python exec it can follow exactly
// (#904). It parses the whole body as Python's compile does (pyparse.go),
// so a body Python can't compile is a *PythonSyntaxError, even where the
// error is in code that never runs, and then runs
//
//   - name = value and a = b = value, where value is a literal, a name
//     set before, +, unary - and +, a conditional expression (x if c
//     else y), not, and or or of those;
//   - name += value, for str, numbers, lists and tuples (a list is
//     extended in place, so a name sharing it sees it too);
//   - if, elif and else whose conditions are such values, so a dead
//     block (if False:) sets nothing;
//   - pass, and a bare value (a string literal is the docstring,
//     __doc__, when it is the first statement).
//
// Any other statement (for, while, def, del, d[k] = v, a, b = 1, 2,
// k -= 1, L.append(1), an if whose condition it can't evaluate, ...) it
// doesn't run: it is a finding (Skipped), with the names it may set
// (SkippedNames) or, when it can't tell them (a call of a function), the
// fact that it may set any (SkippedAny). A later value read from such a
// name is a finding too (Warnings). A value it can't evaluate is read as
// a literal or text, a finding (NotLiteral), for each name it sets.

type pyKind int

const (
	pyOther pyKind = iota
	pyList
	pyTupleKind
)

// pyVal is a value an expression gives: its kind, the id of the list,
// tuple or dict object it is (0 for others), the ids of the objects
// whose items it shares (shares), and whether it was read from a
// variable an unread statement may have set (unsure, naming it).
type pyVal struct {
	v      interface{}
	kind   pyKind
	id     int
	shares []int
	unsure []string
}

// pyInterp runs a python body's statements (see LoadPython).
type pyInterp struct {
	l      *Loader
	src    string
	vals   map[string]interface{}
	order  []string
	kind   map[string]pyKind
	id     map[string]int
	shares map[string][]int
	nextID int
	unsure map[string]bool // set by a statement gottp didn't run
	// anyUnsure: a statement gottp didn't run may have set any name.
	anyUnsure bool
	// opaque: the body defines functions or classes, whose code a call,
	// an attribute or an operator may run, setting any name.
	opaque bool
	// pos is each name's place in order; holders and sharers, by object
	// id, the names whose value is it and whose value shares its items,
	// so += and a skipped statement find them in time linear in them.
	pos              map[string]int
	holders, sharers map[int]map[string]bool
	// memErr is set when a + or += would take the compile past its
	// memory limit (Loader.Mem, #929); the run stops with it.
	memErr error
	// cur is the statement running, which a memory error names; lines,
	// the line of the statement that last set each name (#907).
	cur   *pyStmt
	lines map[string]int
}

// memCheck reports whether the + or += of statement st may make a and b's
// sum, a value of their sizes together, under the compile's memory
// limit; when it may not, it sets in.memErr. For a list a extended in
// place (inplace), b's items and the arrays the list grows out of count
// (memlimit.Meter.Grow); else all of the sum counts, as it may be kept
// beside a and b. In s = s + t, where it isn't, the budget, once spent,
// is re-based on the live heap (memlimit.Meter.Check), so that a value
// grown a little at a time doesn't run out of it.
func (in *pyInterp) memCheck(a, b pyVal, st *pyStmt, inplace bool) bool {
	if in.l == nil || in.l.Mem == nil || in.memErr != nil {
		return in.memErr == nil
	}
	sa, sb := pySize(a.v), pySize(b.v)
	what := "a + or +="
	if st == nil {
		st = in.cur
	}
	if st != nil {
		what = fmt.Sprintf("line %q", shorten(in.text(st), 60))
	}
	desc := func(n int64) string { return fmt.Sprintf("%s would make %s", what, memlimit.Size(n)) }
	var err error
	if inplace {
		err = in.l.Mem.Grow(3*sb, sa+sb, desc)
	} else {
		err = in.l.Mem.Check(sa+sb, func() string { return desc(sa + sb) })
	}
	if err != nil {
		in.memErr = err
		return false
	}
	return true
}

// pySize is the bytes a string's or list's sum takes: a string's
// length, 16 for each item of a list or tuple; 0 for anything else.
func pySize(v interface{}) int64 {
	switch x := v.(type) {
	case string:
		return int64(len(x))
	case []interface{}:
		return int64(len(x)) * 16
	case pyTuple:
		return int64(len(x)) * 16
	}
	return 0
}

func (in *pyInterp) set(name string, v pyVal) {
	if _, ok := in.vals[name]; !ok {
		in.pos[name] = len(in.order)
		in.order = append(in.order, name)
	} else {
		delete(in.holders[in.id[name]], name)
		for _, id := range in.shares[name] {
			delete(in.sharers[id], name)
		}
	}
	pyIndex(in.holders, v.id, name)
	for _, id := range v.shares {
		pyIndex(in.sharers, id, name)
	}
	in.vals[name] = v.v
	in.kind[name] = v.kind
	in.id[name] = v.id
	in.shares[name] = v.shares
	if in.cur != nil {
		in.lines[name] = in.cur.line
	} else {
		delete(in.lines, name)
	}
	if len(v.unsure) > 0 {
		in.unsure[name] = true
	} else {
		delete(in.unsure, name)
	}
}

// text is a statement's text, without the indentation its later lines
// share with its first.
func (in *pyInterp) text(st *pyStmt) string {
	s := in.src[st.start:st.end]
	col := st.start - (strings.LastIndexByte(in.src[:st.start], '\n') + 1)
	if col == 0 || !strings.Contains(s, "\n") {
		return s
	}
	lines := strings.Split(s, "\n")
	for k := 1; k < len(lines); k++ {
		cut := 0
		for cut < col && cut < len(lines[k]) && (lines[k][cut] == ' ' || lines[k][cut] == '\t') {
			cut++
		}
		lines[k] = lines[k][cut:]
	}
	return strings.Join(lines, "\n")
}

// skip records st, a statement gottp doesn't run, and what it may set.
func (in *pyInterp) skip(st *pyStmt) {
	roots, any := in.effects([]*pyStmt{st})
	in.skipText(in.text(st), roots, any)
}

// skipText records a statement gottp doesn't run, text, which may set
// the names roots (and the names sharing their objects), or any name.
func (in *pyInterp) skipText(text string, roots []string, any bool) {
	names := in.touched(roots)
	if any {
		// It may set any name, the ones it names (def f) among them,
		// so no earlier statement is sure to have set one last.
		in.anyUnsure = true
		clear(in.lines)
	}
	in.l.Skipped = append(in.l.Skipped, text)
	in.l.skippedNames = append(in.l.skippedNames, names)
	in.l.skippedAny = append(in.l.skippedAny, any)
	for _, n := range names {
		in.unsure[n] = true
	}
}

func pyIndex(m map[int]map[string]bool, id int, name string) {
	if id == 0 {
		return
	}
	if m[id] == nil {
		m[id] = map[string]bool{}
	}
	m[id][name] = true
}

// touched are roots and the names whose values share an object with one
// of them (an alias, a list made from one with +), which a change to it
// may change.
func (in *pyInterp) touched(roots []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	var more []string
	for _, r := range roots {
		add(r)
		ids := in.shares[r]
		if id := in.id[r]; id != 0 {
			ids = append([]int{id}, ids...)
		}
		for _, id := range ids {
			for n := range in.holders[id] {
				more = append(more, n)
			}
			for n := range in.sharers[id] {
				more = append(more, n)
			}
		}
	}
	for _, n := range in.inOrder(more) {
		add(n)
	}
	return out
}

// inOrder are names, without repeats, in the order the body set them.
func (in *pyInterp) inOrder(names []string) []string {
	names = uniqueNames(names)
	sort.Slice(names, func(i, j int) bool { return in.pos[names[i]] < in.pos[names[j]] })
	return names
}

// warnUnsure records that name's value, from statement text, was read
// from variables a statement gottp didn't run may have set.
func (in *pyInterp) warnUnsure(name, text string, from []string) {
	in.l.unsureSet = append(in.l.unsureSet, NotLiteralLine{Key: name, Line: text})
	in.l.Warnings = append(in.l.Warnings, fmt.Sprintf("<vars> %s: the value of %s is read from %s, whose value gottp can't tell (a statement it doesn't run may set it, or it reads its value as text); gottp can't read %s's value (Python TTP runs the text as Python code)", shorten(text, 80), name, strings.Join(uniqueNames(from), ", "), name))
}

func uniqueNames(ns []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range ns {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// block runs stmts.
func (in *pyInterp) block(stmts []*pyStmt) error {
	for _, st := range stmts {
		if err := in.stmt(st); err != nil {
			return err
		}
		if in.memErr != nil {
			return in.memErr
		}
	}
	return nil
}

func (in *pyInterp) stmt(st *pyStmt) error {
	if testHookLine != nil {
		testHookLine()
	}
	in.cur = st
	if st.deep {
		in.skip(st)
		return nil
	}
	switch st.kind {
	case sPass:
		return nil
	case sAssign:
		return in.assign(st)
	case sAug:
		return in.augmented(st)
	case sExpr:
		return in.expr(st)
	case sIf:
		return in.ifStmt(st)
	}
	in.skip(st)
	return nil
}

// pyEffectful reports whether evaluating n may set a name or run code
// gottp can't follow: a := or a call.
func pyEffectful(n *pyNode) bool {
	found := false
	pyWalkRun(n, func(k *pyNode) {
		if k.kind == nNamed || k.kind == nCall || k.kind == nYield || k.kind == nAwait {
			found = true
		}
	})
	return found
}

// assign runs targets = value.
func (in *pyInterp) assign(st *pyStmt) error {
	for _, t := range st.targets {
		if t.kind != nName {
			in.skip(st)
			return nil
		}
	}
	if pyEffectful(st.value) {
		in.skip(st)
		return nil
	}
	valueText := in.src[st.value.start:st.value.end]
	v, err := in.eval(st.value)
	if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
		return bytesVarError(st.targets[0].name, valueText, err)
	}
	if err != nil {
		// Not a value gottp can evaluate: read it as before #904 (a
		// literal JSON reads, or else its text), a finding (NotLiteral)
		// for each name it sets.
		key := st.targets[len(st.targets)-1].name
		in.l.fellBack = false
		parsed, perr := in.l.parsePythonValue(key, valueText)
		switch {
		case errors.Is(perr, ErrBytesLiteral):
			return bytesVarError(key, valueText, perr)
		case perr == nil:
		case strings.HasPrefix(valueText, "{"):
			parsed = valueText
		default:
			parsed = strings.Trim(valueText, `"'`)
		}
		notLiteral := perr != nil || in.l.fellBack
		for _, t := range st.targets {
			val := pyVal{v: parsed}
			if notLiteral {
				// A later read gets gottp's text, not Python's value.
				val.unsure = []string{t.name}
			}
			in.set(t.name, val)
			if notLiteral {
				in.l.NotLiteral = append(in.l.NotLiteral, NotLiteralLine{Key: t.name, Value: valueText, Line: in.text(st)})
			}
		}
		return nil
	}
	for _, t := range st.targets {
		in.set(t.name, v)
		if len(v.unsure) > 0 {
			in.warnUnsure(t.name, in.text(st), v.unsure)
		}
	}
	return nil
}

// augmented runs name += value, and skips other augmented assignments.
func (in *pyInterp) augmented(st *pyStmt) error {
	target := st.targets[0]
	if st.op != "+=" || target.kind != nName || pyEffectful(st.value) {
		in.skip(st)
		return nil
	}
	name := target.name
	cur, defined := in.vals[name]
	if !defined {
		in.skip(st)
		return nil
	}
	v, err := in.eval(st.value)
	if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
		return bytesVarError(name, in.src[st.value.start:st.value.end], err)
	}
	if err != nil {
		in.skip(st)
		return nil
	}
	a := pyVal{v: cur, kind: in.kind[name], id: in.id[name], shares: in.shares[name]}
	if in.unsure[name] || in.anyUnsure {
		a.unsure = []string{name}
	}
	text := in.text(st)
	if a.kind == pyList && (v.kind == pyList || v.kind == pyTupleKind) {
		// list += iterable extends the list in place: every name holding
		// it sees it.
		if !in.memCheck(a, v, st, true) {
			return nil
		}
		// Every name holding the list holds its items: appending to them
		// in place (amortized, as Python's list does) changes no other
		// value.
		items := append(seqItems(a.v), seqItems(v.v)...)
		unsure := append(a.unsure, v.unsure...)
		shares := a.shares
		if pyHasMutable(seqItems(v.v)) {
			shares = pyJoinShares(a.shares, v.shares, v.id)
		}
		holders := []string{name}
		if a.id != 0 {
			for n := range in.holders[a.id] {
				holders = append(holders, n)
			}
		}
		for _, other := range in.inOrder(holders) {
			in.set(other, pyVal{v: items, kind: pyList, id: a.id, shares: shares, unsure: unsure})
			if len(unsure) > 0 {
				in.warnUnsure(other, text, unsure)
			}
		}
		return nil
	}
	if !in.memCheck(a, v, st, false) {
		return nil
	}
	sum, err := pyAdd(a, v)
	if err != nil {
		in.skip(st)
		return nil
	}
	if sum.kind != pyOther {
		in.nextID++
		sum.id = in.nextID
	}
	in.set(name, sum)
	if len(sum.unsure) > 0 {
		in.warnUnsure(name, text, sum.unsure)
	}
	return nil
}

// pyJoinShares are the objects a sequence made from two shares: theirs,
// and the items of the second (id), each once.
func pyJoinShares(a, b []int, id int) []int {
	out := append(append([]int{}, a...), b...)
	if id != 0 {
		out = append(out, id)
	}
	sort.Ints(out)
	return slices.Compact(out)
}

// pyHasMutable reports whether items hold a value a statement may change
// in place (a list or a dict, or a tuple holding one): only then does a
// sequence sharing them see a change to them.
func pyHasMutable(items []interface{}) bool {
	for _, it := range items {
		switch x := it.(type) {
		case []interface{}, map[string]interface{}:
			return true
		case pyTuple:
			if pyHasMutable(x) {
				return true
			}
		}
	}
	return false
}

// expr runs a bare value: Python evaluates it and drops it.
func (in *pyInterp) expr(st *pyStmt) error {
	if pyEffectful(st.value) {
		in.skip(st)
		return nil
	}
	if _, err := in.eval(st.value); err != nil {
		if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
			return bytesVarError("", in.src[st.value.start:st.value.end], err)
		}
		in.skip(st)
	}
	return nil
}

// ifStmt runs the first clause whose condition holds, if gottp can tell
// which; it skips the statement when it can't.
func (in *pyInterp) ifStmt(st *pyStmt) error {
	chosen := -1
	for k, c := range st.clauses {
		if c.word == "else" {
			chosen = k
			break
		}
		if pyEffectful(c.test) {
			in.skip(st)
			return nil
		}
		v, err := in.eval(c.test)
		if err != nil || len(v.unsure) > 0 {
			in.skip(st)
			return nil
		}
		t, ok := pyTruth(v.v)
		if !ok {
			in.skip(st)
			return nil
		}
		if t {
			chosen = k
			break
		}
	}
	if chosen >= 0 {
		return in.block(st.clauses[chosen].body)
	}
	return nil
}

// effects are the names stmts may set or change (the names they assign,
// and the names whose objects they may change: L in L.append(1) or
// L[0] = 1), or any when gottp can't tell (a call of a function).
func (in *pyInterp) effects(stmts []*pyStmt) (roots []string, any bool) {
	var walkStmts func([]*pyStmt)
	var walkExpr func(*pyNode)
	var target func(*pyNode)
	root := func(n *pyNode) {
		for n != nil && (n.kind == nAttr || n.kind == nSubscript) {
			n = n.kids[0]
		}
		if n != nil && n.kind == nName {
			roots = append(roots, n.name)
		}
	}
	target = func(n *pyNode) {
		switch n.kind {
		case nName:
			roots = append(roots, n.name)
		case nAttr, nSubscript:
			root(n)
			walkExpr(n)
		case nTuple, nList, nStarred:
			for _, k := range n.kids {
				target(k)
			}
		default:
			walkExpr(n)
		}
	}
	walkExpr = func(n *pyNode) {
		pyWalkRun(n, func(k *pyNode) {
			switch k.kind {
			case nNamed:
				roots = append(roots, k.name)
			case nCall:
				callee := k.kids[0]
				base := callee
				for base.kind == nAttr || base.kind == nSubscript {
					base = base.kids[0]
				}
				if callee.kind == nAttr && base.kind == nName && !in.opaque {
					// A method of a value the body made (a list, a dict):
					// it may change that value.
					root(callee)
				} else {
					any = true
				}
			case nAttr, nSubscript, nBinOp, nUnary, nCompare:
				if in.opaque {
					// Code the body defines may run.
					any = true
				}
			}
		})
	}
	walkStmts = func(stmts []*pyStmt) {
		for _, st := range stmts {
			if st.kind == sUnknown {
				// A statement gottp doesn't parse (match, type): it may
				// set any name, among them the names written in it.
				any = true
				if toks, err := pyTokenize(strings.TrimSpace(in.src[st.start:st.end])); err == nil {
					for _, t := range toks {
						if t.kind == tkName && !pyKeywordsAll[pyKw(t)] {
							roots = append(roots, t.text)
						}
					}
				}
				continue
			}
			for _, t := range st.targets {
				target(t)
			}
			if st.kind == sAnn {
				roots = append(roots, "__annotations__")
			}
			walkExpr(st.value)
			for _, e := range st.exprs {
				walkExpr(e)
			}
			for _, b := range st.bound {
				if b == "*" {
					any = true
					continue
				}
				roots = append(roots, b)
			}
			for _, c := range st.clauses {
				if c.test != nil {
					walkExpr(c.test)
				}
				if c.word == "def" || c.word == "class" {
					// Its body runs when it is called (a call is any).
					continue
				}
				walkStmts(c.body)
			}
		}
	}
	walkStmts(stmts)
	return uniqueNames(roots), any
}

// errPyEval is the error of a value gottp can't evaluate as Python does.
var errPyEval = errors.New("not a value gottp can evaluate")

// pyLiteralNode reports whether n is a literal gottp's literal parser
// reads: a number, a string, True, False, None, a signed number, and a
// list, tuple or dict of those.
func pyLiteralNode(n *pyNode) bool {
	switch n.kind {
	case nNum, nStr, nConst:
		return true
	case nUnary:
		return (n.op == "-" || n.op == "+") && n.kids[0].kind == nNum && !n.kids[0].paren
	case nList, nTuple, nDict:
		for _, k := range n.kids {
			if k == nil || !pyLiteralNode(k) {
				return false
			}
		}
		return true
	}
	return false
}

// eval evaluates n. An error Python raises evaluating it (a name not
// set, a TypeError) is returned as an error, as is a value gottp can't
// evaluate.
func (in *pyInterp) eval(n *pyNode) (pyVal, error) {
	r, err := in.evalRes(n)
	if err != nil {
		return pyVal{}, err
	}
	if r.err != nil {
		return pyVal{}, r.err
	}
	return r.pyVal, nil
}

// pyRes is a value, or err, an error Python raises evaluating it (which
// matters only if the value is used).
type pyRes struct {
	pyVal
	err error
}

func (in *pyInterp) evalRes(n *pyNode) (pyRes, error) {
	switch n.kind {
	case nName:
		v, ok := in.vals[n.name]
		if !ok {
			if in.anyUnsure {
				return pyRes{}, errPyEval
			}
			return pyRes{err: fmt.Errorf("name %q is not defined", n.name)}, nil
		}
		r := pyRes{pyVal: pyVal{v: v, kind: in.kind[n.name], id: in.id[n.name], shares: in.shares[n.name]}}
		if in.unsure[n.name] || in.anyUnsure {
			r.unsure = []string{n.name}
		}
		return r, nil
	case nConst:
		switch n.name {
		case "True":
			return pyRes{pyVal: pyVal{v: true}}, nil
		case "False":
			return pyRes{pyVal: pyVal{v: false}}, nil
		}
		return pyRes{}, nil
	case nNum, nStr, nList, nTuple, nDict:
		if !pyLiteralNode(n) {
			return pyRes{}, errPyEval
		}
		text := in.src[n.start:n.end]
		lp := &pyLiteralParser{s: text, keys: in.l.keys, order: in.l.order}
		v, err := lp.value()
		if err == nil {
			lp.skipSpace()
			if lp.i != len(lp.s) {
				err = errPyEval
			}
		}
		if err != nil {
			if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
				return pyRes{}, err
			}
			return pyRes{}, errPyEval
		}
		r := pyRes{pyVal: pyVal{v: v}}
		switch n.kind {
		case nList:
			r.kind = pyList
		case nTuple:
			r.kind = pyTupleKind
		}
		if n.kind == nList || n.kind == nTuple || n.kind == nDict {
			in.nextID++
			r.id = in.nextID
		}
		return r, nil
	case nUnary:
		if n.op == "not" {
			v, err := in.evalRes(n.kids[0])
			if err != nil || v.err != nil {
				return v, err
			}
			t, ok := pyTruth(v.v)
			if !ok {
				return pyRes{}, errPyEval
			}
			return pyRes{pyVal: pyVal{v: !t, unsure: v.unsure}}, nil
		}
		if n.op != "-" && n.op != "+" {
			return pyRes{}, errPyEval
		}
		v, err := in.evalRes(n.kids[0])
		if err != nil || v.err != nil {
			return v, err
		}
		x, ok := pyNumber(v.v)
		if !ok {
			return pyRes{}, errPyEval
		}
		switch x := x.(type) {
		case float64:
			if n.op == "-" {
				x = -x
			}
			return pyRes{pyVal: pyVal{v: x, unsure: v.unsure}}, nil
		case *big.Int:
			if n.op == "-" {
				x = new(big.Int).Neg(x)
			}
			return pyRes{pyVal: pyVal{v: pyIntValue(x), unsure: v.unsure}}, nil
		}
		return pyRes{}, errPyEval
	case nBinOp:
		if n.op != "+" {
			return pyRes{}, errPyEval
		}
		a, err := in.evalRes(n.kids[0])
		if err != nil {
			return a, err
		}
		b, err := in.evalRes(n.kids[1])
		if err != nil {
			return b, err
		}
		if a.err != nil {
			return a, nil
		}
		if b.err != nil {
			return b, nil
		}
		if !in.memCheck(a.pyVal, b.pyVal, nil, false) {
			return pyRes{err: errPyEval}, nil
		}
		s, err := pyAdd(a.pyVal, b.pyVal)
		if err != nil {
			return pyRes{err: err}, nil
		}
		if s.kind != pyOther {
			in.nextID++
			s.id = in.nextID
		}
		return pyRes{pyVal: s}, nil
	case nIfExp:
		body, err := in.evalRes(n.kids[0])
		if err != nil {
			return body, err
		}
		c, err := in.evalRes(n.kids[1])
		if err != nil {
			return c, err
		}
		orelse, err := in.evalRes(n.kids[2])
		if err != nil {
			return orelse, err
		}
		if c.err != nil {
			return c, nil
		}
		t, ok := pyTruth(c.v)
		if !ok {
			return pyRes{}, errPyEval
		}
		r := orelse
		if t {
			r = body
		}
		r.unsure = append(append([]string{}, c.unsure...), r.unsure...)
		return r, nil
	case nBoolOp:
		// Python gives the first operand that decides it (for or a true
		// one, for and a false one), or the last.
		stopOn := n.op == "or"
		var vals []pyRes
		for _, k := range n.kids {
			v, err := in.evalRes(k)
			if err != nil {
				return v, err
			}
			vals = append(vals, v)
		}
		var unsure []string
		for k, v := range vals {
			if v.err != nil || k == len(vals)-1 {
				if len(unsure) > 0 {
					v.unsure = append(append([]string{}, unsure...), v.unsure...)
				}
				return v, nil
			}
			t, ok := pyTruth(v.v)
			if !ok {
				return pyRes{}, errPyEval
			}
			unsure = append(unsure, v.unsure...)
			if t == stopOn {
				v.unsure = unsure
				return v, nil
			}
		}
	}
	return pyRes{}, errPyEval
}

func seqItems(v interface{}) []interface{} {
	switch s := v.(type) {
	case []interface{}:
		return s
	case pyTuple:
		return s
	}
	return nil
}

// pyTruth is Python's truth of v; ok is false for a value gottp can't
// tell.
func pyTruth(v interface{}) (truth, ok bool) {
	switch x := v.(type) {
	case nil:
		return false, true
	case bool:
		return x, true
	case int:
		return x != 0, true
	case *big.Int:
		return x.Sign() != 0, true
	case float64:
		return x != 0, true
	case string:
		return x != "", true
	case []interface{}:
		return len(x) > 0, true
	case pyTuple:
		return len(x) > 0, true
	case map[string]interface{}:
		return len(x) > 0, true
	}
	return false, false
}

// pyAdd is Python's a + b for str, numbers (bool as int), lists and
// tuples; other operands are an error (Python raises TypeError).
func pyAdd(a, b pyVal) (pyVal, error) {
	unsure := append(append([]string{}, a.unsure...), b.unsure...)
	if x, ok := a.v.(string); ok {
		if y, ok := b.v.(string); ok {
			return pyVal{v: x + y, unsure: unsure}, nil
		}
		return pyVal{}, errPyEval
	}
	if a.kind != pyOther || b.kind != pyOther {
		if a.kind != b.kind {
			return pyVal{}, errPyEval
		}
		items := append(append([]interface{}{}, seqItems(a.v)...), seqItems(b.v)...)
		var v interface{} = items
		if _, ok := a.v.(pyTuple); ok {
			v = pyTuple(items)
		}
		var shares []int
		if pyHasMutable(items) {
			shares = pyJoinShares(append(append([]int{}, a.shares...), a.id), b.shares, b.id)
		}
		return pyVal{v: v, kind: a.kind, shares: shares, unsure: unsure}, nil
	}
	x, xok := pyNumber(a.v)
	y, yok := pyNumber(b.v)
	if !xok || !yok {
		return pyVal{}, errPyEval
	}
	_, xf := x.(float64)
	_, yf := y.(float64)
	if xf || yf {
		fx, ok := pyFloat(x)
		if !ok {
			return pyVal{}, errPyEval
		}
		fy, ok := pyFloat(y)
		if !ok {
			return pyVal{}, errPyEval
		}
		return pyVal{v: fx + fy, unsure: unsure}, nil
	}
	return pyVal{v: pyIntValue(new(big.Int).Add(x.(*big.Int), y.(*big.Int))), unsure: unsure}, nil
}

// pyIntValue is s as gottp holds an int: an int when it fits, else the
// *big.Int.
func pyIntValue(s *big.Int) interface{} {
	if s.IsInt64() && s.Int64() >= math.MinInt && s.Int64() <= math.MaxInt {
		return int(s.Int64())
	}
	return s
}

// pyNumber is v as a *big.Int (an int, a bool) or a float64.
func pyNumber(v interface{}) (interface{}, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return big.NewInt(0), true
	case int:
		return big.NewInt(int64(x)), true
	case *big.Int:
		return x, true
	case float64:
		return x, true
	}
	return nil, false
}

// pyFloat is Python's float() of a number (a float64 or a *big.Int, as
// pyNumber gives), which raises for an int too large.
func pyFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		if math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// pyHasAnnotations reports whether stmts, a module's, hold an annotated
// assignment outside a def or class: Python then sets __annotations__
// to {} before running the module.
func pyHasAnnotations(stmts []*pyStmt) bool {
	for _, st := range stmts {
		if st.kind == sAnn {
			return true
		}
		if st.word == "def" || st.word == "class" {
			continue
		}
		for _, c := range st.clauses {
			if pyHasAnnotations(c.body) {
				return true
			}
		}
	}
	return false
}

// pyDefines reports whether stmts define a function or a class (or hold
// a lambda or a statement gottp doesn't parse).
func pyDefines(stmts []*pyStmt) bool {
	found := false
	var walk func([]*pyStmt)
	lambda := func(n *pyNode) {
		pyWalk(n, func(k *pyNode) {
			if k.kind == nLambda {
				found = true
			}
		})
	}
	walk = func(stmts []*pyStmt) {
		for _, st := range stmts {
			if st.word == "def" || st.word == "class" || st.kind == sUnknown {
				found = true
			}
			lambda(st.value)
			for _, e := range st.exprs {
				lambda(e)
			}
			for _, t := range st.targets {
				lambda(t)
			}
			for _, c := range st.clauses {
				if c.test != nil {
					lambda(c.test)
				}
				walk(c.body)
			}
		}
	}
	walk(stmts)
	return found
}

// runPython runs stmts, a parsed body, for l.
func (l *Loader) runPython(src string, stmts []*pyStmt) (*pyInterp, error) {
	in := &pyInterp{
		l:       l,
		src:     src,
		vals:    map[string]interface{}{},
		kind:    map[string]pyKind{},
		id:      map[string]int{},
		shares:  map[string][]int{},
		unsure:  map[string]bool{},
		opaque:  pyDefines(stmts),
		pos:     map[string]int{},
		holders: map[int]map[string]bool{},
		sharers: map[int]map[string]bool{},
		lines:   map[string]int{},
	}
	if pyHasAnnotations(stmts) {
		in.nextID++
		in.set("__annotations__", pyVal{v: map[string]interface{}{}, id: in.nextID})
	}
	if len(stmts) > 0 && stmts[0].kind == sExpr && stmts[0].value.kind == nStr && !stmts[0].value.bytes {
		// The docstring: a string literal (not an f-string), the first
		// statement.
		st := stmts[0]
		if testHookLine != nil {
			testHookLine()
		}
		v, err := in.eval(st.value)
		if err != nil {
			in.skipText(in.text(st), []string{"__doc__"}, false)
		} else {
			in.set("__doc__", v)
		}
		stmts = stmts[1:]
	}
	return in, in.block(stmts)
}

// PythonSetLine runs data, a python <vars> body, as LoadPython does,
// and returns the 1-based line, in data, of the statement that last set
// name, and the value it gave name: the definition the value comes from,
// though the line doesn't read like one (k += ..., if c: k = ..., a = 1;
// k = ...) or the value reads name's earlier one (k = k + ...). ok is
// false when gottp can't tell: the body doesn't load, doesn't set name,
// or a statement gottp doesn't run may set it (#907).
func PythonSetLine(data, name string) (line int, value interface{}, ok bool) {
	src := pyNormalize(data)
	stmts, _, err := pyParse(src)
	if err != nil {
		return 0, nil, false
	}
	in, err := NewLoader().runPython(src, stmts)
	if err != nil || in.unsure[name] {
		return 0, nil, false
	}
	v, set := in.vals[name]
	line = in.lines[name]
	if !set || line == 0 {
		return 0, nil, false
	}
	return line, v, true
}

// SkippedNames are the names each statement in Skipped may set, in the
// same order (nil for one that sets none gottp can tell).
func (l *Loader) SkippedNames() [][]string { return l.skippedNames }

// UnsureSet are the names LoadPython set from a value read from a name
// whose value it can't tell (see Skipped and NotLiteral), each with the
// statement that set it: Python TTP may give them other values.
func (l *Loader) UnsureSet() []NotLiteralLine { return l.unsureSet }

// SkippedAny reports, for each statement in Skipped, whether it may set
// any variable (it calls a function, say), in the same order.
func (l *Loader) SkippedAny() []bool { return l.skippedAny }
