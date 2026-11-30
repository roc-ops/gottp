package macro

import (
	"fmt"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// More Python statements Starlark's parser rejects (#407), rewritten by
// pythonSyntax's edits, each on the lines it was written on:
//
//   - a for or while loop's else, which runs when the loop ends without a
//     break: each break of the loop (not of a loop inside it) becomes
//     pyLoopBreakName(n); break, and else: becomes
//     if pyLoopElseName(n):, which is true unless the loop's break ran;
//   - a starred loop target, for a, *b in rows (in a statement or a
//     comprehension), becomes for a, b in pyStarForName((rows), 1, 0),
//     each item unpacked as a, *b = item is (pyStarUnpack);
//   - a starred target in brackets, [a, *b] = x or (a, *b) = x, as
//     a, *b = x (pythonSyntax's statement);
//   - del of a name, del x, becomes x = pyDeletedName(x, "x", depth):
//     reading x first fails the del of a name that has no value (never
//     assigned, deleted already, a global deleted in a function), and x
//     then holds a deletedName; rewritePython makes every read of a name
//     a del deletes check it (pyReadName), so using x after the del fails
//     the macro with Python's NameError (UnboundLocalError in a function)
//     wherever it is read, until x is assigned again; del x[lo:hi] becomes
//     pyDelSliceName(x, lo, hi, None); del a, b[0] deletes each target in
//     turn.
//
// The walrus operator (:=) is refused with a message: binding a name
// inside an expression needs the binding hoisted, which is exact only in
// some places.

// Helpers of the rewrites above.
const (
	pyLoopBreakName = "__gottp_brk__"
	pyLoopElseName  = "__gottp_lelse__"
	pyStarForName   = "__gottp_starfor__"
	pyDelSliceName  = "__gottp_delslice__"
	pyDeletedName   = "__gottp_deleted__"
	pyReadName      = "__gottp_read__"
)

// loopHelpers are the helpers above, for syntaxHelpers.
func loopHelpers() starlark.StringDict {
	return starlark.StringDict{
		pyLoopBreakName: starlark.NewBuiltin(pyLoopBreakName, pyLoopBreak),
		pyLoopElseName:  starlark.NewBuiltin(pyLoopElseName, pyLoopElse),
		pyStarForName:   starlark.NewBuiltin(pyStarForName, pyStarFor),
		pyDelSliceName:  starlark.NewBuiltin(pyDelSliceName, pyDelSlice),
		pyDeletedName:   starlark.NewBuiltin(pyDeletedName, pyDeleted),
		pyReadName:      starlark.NewBuiltin(pyReadName, pyRead),
	}
}

// loopSlot is the thread-local key of the loops whose break ran.
const loopSlot = "gottp.loopbreak"

// pyLoopBreak records that loop n's break runs. Only the jump to the
// loop's end (its else test) runs between it and pyLoopElse, which
// forgets it, so a loop starts with no break recorded, also in a
// recursive call.
func pyLoopBreak(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	n, err := loopID(args)
	if err != nil {
		return nil, err
	}
	m, _ := thread.Local(loopSlot).(map[int]bool)
	if m == nil {
		m = map[int]bool{}
		thread.SetLocal(loopSlot, m)
	}
	m[n] = true
	return starlark.None, nil
}

// pyLoopElse reports whether loop n ended without a break, and forgets
// its break.
func pyLoopElse(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	n, err := loopID(args)
	if err != nil {
		return nil, err
	}
	m, _ := thread.Local(loopSlot).(map[int]bool)
	broke := m[n]
	delete(m, n)
	return starlark.Bool(!broke), nil
}

func loopID(args starlark.Tuple) (int, error) {
	if len(args) != 1 {
		return 0, fmt.Errorf("loop helper: want 1 argument")
	}
	return starlark.AsInt32(args[0])
}

// pyStarFor is the items of for a, *b, c in x: each item of x unpacked
// as a, *b, c = item.
func pyStarFor(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("%s: want 3 arguments", pyStarForName)
	}
	items, err := pyItems(args[0])
	if err != nil {
		return nil, err
	}
	out := make([]starlark.Value, len(items))
	for i, item := range items {
		v, err := pyStarUnpack(thread, b, starlark.Tuple{item, args[1], args[2]}, nil)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return starlark.NewList(out), nil
}

// pyDelSlice is del x[lo:hi:step], with None for a missing part: a
// list's items in the slice.
func pyDelSlice(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 4 {
		return nil, fmt.Errorf("%s: want 4 arguments", pyDelSliceName)
	}
	l, ok := args[0].(*starlark.List)
	if !ok {
		if _, isDict := args[0].(*starlark.Dict); isDict {
			// Python 3.12's slices are hashable: no such key.
			return nil, fmt.Errorf("KeyError: slice(%s, %s, %s)", pyReprOf(args[1]), pyReprOf(args[2]), pyReprOf(args[3]))
		}
		return nil, fmt.Errorf("TypeError: '%s' object doesn't support item deletion", PyTypeName(args[0]))
	}
	n := l.Len()
	start, end, step, err := sliceIndices(args[1], args[2], args[3], n)
	if err != nil {
		return nil, err
	}
	drop := make([]bool, n)
	if step > 0 {
		for i := start; i < end; i += step {
			drop[i] = true
		}
	} else {
		for i := start; i > end; i += step {
			drop[i] = true
		}
	}
	keep := make([]starlark.Value, 0, n)
	for i := 0; i < n; i++ {
		if !drop[i] {
			keep = append(keep, l.Index(i))
		}
	}
	if err := l.Clear(); err != nil {
		return nil, err
	}
	for _, v := range keep {
		if err := l.Append(v); err != nil {
			return nil, err
		}
	}
	return starlark.None, nil
}

// deletedName is the value del x gives x. Every read of x is checked
// (pyRead), which fails the macro with Python's NameError, as reading x
// does in Python, so the value never reaches another; its own methods
// fail too, as a second guard.
type deletedName struct {
	name  string
	depth int // the number of defs the del is in: 0 for a global
}

// err is Python's error for a read of the name at the top level or in
// the function the del is in.
func (d deletedName) err() error { return d.errAt(d.depth) }

// errAt is Python's error for a read of the name in a function nested
// depth defs deep: a global's NameError, a local's UnboundLocalError, or,
// in a function inside the one the del is in, a free variable's
// NameError.
func (d deletedName) errAt(depth int) error {
	switch {
	case d.depth == 0:
		return fmt.Errorf("NameError: name '%s' is not defined", d.name)
	case depth > d.depth:
		return fmt.Errorf("NameError: cannot access free variable '%s' where it is not associated with a value in enclosing scope", d.name)
	}
	return fmt.Errorf("UnboundLocalError: cannot access local variable '%s' where it is not associated with a value", d.name)
}

func (d deletedName) String() string        { return "<deleted " + d.name + ">" }
func (d deletedName) Type() string          { return "deleted name" }
func (d deletedName) Freeze()               {}
func (d deletedName) Truth() starlark.Bool  { return false }
func (d deletedName) Hash() (uint32, error) { return 0, d.err() }
func (d deletedName) Attr(string) (starlark.Value, error) {
	return nil, d.err()
}
func (d deletedName) AttrNames() []string { return nil }
func (d deletedName) Binary(_ syntax.Token, _ starlark.Value, _ starlark.Side) (starlark.Value, error) {
	return nil, d.err()
}
func (d deletedName) Name() string { return d.name }
func (d deletedName) CallInternal(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return nil, d.err()
}

// pyDeleted is pyDeletedName(x, "x", depth), the value of the name x del
// deletes (deletedName). x is its value before the del, read (and
// checked, pyRead) only to fail the del of a name without one.
func pyDeleted(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("%s: want 3 arguments", pyDeletedName)
	}
	if d, ok := args[0].(deletedName); ok {
		return nil, d.err()
	}
	name, _ := starlark.AsString(args[1])
	depth, err := starlark.AsInt32(args[2])
	if err != nil {
		return nil, err
	}
	return deletedName{name: name, depth: depth}, nil
}

// pyRead is pyReadName(x, depth), a read of a name a del deletes, in a
// function nested depth defs (or lambdas) deep: x, or Python's NameError
// (UnboundLocalError) when x holds a deletedName.
func pyRead(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyReadName)
	}
	if d, ok := args[0].(deletedName); ok {
		depth, _ := starlark.AsInt32(args[1])
		return nil, d.errAt(depth)
	}
	return args[0], nil
}

// deletedNames returns the names f's del statements delete: the second
// argument of each pyDeletedName call.
func deletedNames(f *syntax.File) map[string]bool {
	var out map[string]bool
	syntax.Walk(f, func(n syntax.Node) bool {
		c, ok := n.(*syntax.CallExpr)
		if !ok || len(c.Args) != 3 {
			return true
		}
		if id, ok := c.Fn.(*syntax.Ident); !ok || id.Name != pyDeletedName {
			return true
		}
		if lit, ok := c.Args[1].(*syntax.Literal); ok && lit.Token == syntax.STRING {
			if out == nil {
				out = map[string]bool{}
			}
			out[lit.Value.(string)] = true
		}
		return true
	})
	return out
}

// logicalLine is a logical line's tokens [start, end] and its indent.
type logicalLine struct {
	start, end int
	indent     string
}

// logicalLines returns src's logical lines.
func logicalLines(src string, toks []pyToken) []logicalLine {
	var out []logicalLine
	start := 0
	flush := func(end int) {
		if start > end {
			return
		}
		at := toks[start].start
		ls := strings.LastIndexByte(src[:at], '\n') + 1
		out = append(out, logicalLine{start, end, src[ls:at]})
	}
	for k, t := range toks {
		if t.kind == tokNewline {
			flush(k - 1)
			start = k + 1
		}
	}
	flush(len(toks) - 1)
	return out
}

// headerColon returns the ":" that ends the compound statement header of
// tokens [a, b] (not a lambda's or a subscript's), or -1.
func headerColon(toks []pyToken, match []int, a, b int) int {
	lambdas := 0
	for k := a; k <= b; k++ {
		if toks[k].kind == tokOpen && match[k] >= 0 {
			k = match[k]
			continue
		}
		if isKw(toks[k], "lambda") {
			lambdas++
		}
		if isOpTok(toks[k], ":") {
			if lambdas == 0 {
				return k
			}
			lambdas--
		}
	}
	return -1
}

// loops rewrites loop elses, starred loop targets and the walrus.
func (se *syntaxEdits) loops(src string, toks []pyToken, match []int) error {
	for k, t := range toks {
		if isOpTok(t, ":=") {
			return unsupported(src, t.start, "the walrus operator (:=) is not supported in gottp's macros yet (#407): assign the value to the name in a statement of its own first")
		}
		if isKw(t, "for") {
			if err := se.starredFor(src, toks, match, k); err != nil {
				return err
			}
		}
	}
	lines := logicalLines(src, toks)
	for i, l := range lines {
		if !isKw(toks[l.start], "else") || l.start+1 > l.end || !isOpTok(toks[l.start+1], ":") {
			continue
		}
		// The statement this else belongs to: the line before at its
		// indent.
		p := -1
		for j := i - 1; j >= 0; j-- {
			if len(lines[j].indent) < len(l.indent) {
				break
			}
			if lines[j].indent == l.indent {
				p = j
				break
			}
		}
		if p < 0 {
			continue
		}
		head := toks[lines[p].start]
		if !isKw(head, "for") && !isKw(head, "while") {
			continue
		}
		id := head.start
		// The loop's breaks: in its header line after the ":" and in the
		// lines up to the else, but not in a loop or def inside it.
		var breaks []int
		colon := headerColon(toks, match, lines[p].start+1, lines[p].end)
		if colon < 0 {
			continue // not Python; Starlark reports it
		}
		scan := func(a, b int) {
			for k := a; k <= b; k++ {
				if isKw(toks[k], "break") {
					breaks = append(breaks, k)
				}
			}
		}
		if inner := toks[colon+1 : lines[p].end+1]; len(inner) == 0 || (!isKw(inner[0], "for") && !isKw(inner[0], "while") && !isKw(inner[0], "def")) {
			scan(colon+1, lines[p].end)
		}
		skipIndent := "" // inside a nested loop or def deeper than this
		skipping := false
		for j := p + 1; j < i; j++ {
			lj := lines[j]
			if skipping {
				if len(lj.indent) > len(skipIndent) {
					continue
				}
				skipping = false
			}
			first := toks[lj.start]
			if isKw(first, "for") || isKw(first, "while") || isKw(first, "def") {
				skipping, skipIndent = true, lj.indent
				continue
			}
			scan(lj.start, lj.end)
		}
		for _, b := range breaks {
			se.pre = append(se.pre, opEdit{at: toks[b].start, s: fmt.Sprintf("%s(%d); ", pyLoopBreakName, id)})
		}
		se.pre = append(se.pre, opEdit{at: toks[l.start].start, del: len("else"), s: fmt.Sprintf("if %s(%d)", pyLoopElseName, id)})
	}
	return nil
}

// starredFor rewrites the for at token k when a target is starred: the
// star goes, and the iterable is unpacked by pyStarForName.
func (se *syntaxEdits) starredFor(src string, toks []pyToken, match []int, k int) error {
	in := -1
	for m := k + 1; m < len(toks); m++ {
		u := toks[m]
		if u.kind == tokOpen && match[m] >= 0 {
			m = match[m]
			continue
		}
		if isKw(u, "in") {
			in = m
			break
		}
		if u.kind == tokNewline || u.kind == tokClose || isOpTok(u, ":") {
			return nil
		}
	}
	if in < 0 || in == k+1 {
		return nil
	}
	a, b := k+1, in-1
	// (a, *b) in parentheses: the items inside.
	if toks[a].kind == tokOpen && toks[a].text == "(" && match[a] == b {
		a, b = a+1, b-1
	}
	targets := splitTop(toks, match, a, b)
	if k := nestedStar(toks, match, targets); k >= 0 {
		return unsupported(src, toks[k].start, nestedStarMsg)
	}
	star := -1
	for n, tg := range targets {
		if tg[0] <= tg[1] && isOpTok(toks[tg[0]], "*") {
			if star >= 0 {
				return unsupported(src, toks[tg[0]].start, "multiple starred expressions in assignment")
			}
			star = n
		}
	}
	if star < 0 {
		return nil
	}
	// The iterable: to the header's ":" in a statement, else (in a
	// comprehension) to the next for or if at its level or the closing
	// bracket.
	end := -1
	for m := in + 1; m < len(toks); m++ {
		u := toks[m]
		if u.kind == tokOpen && match[m] >= 0 {
			m = match[m]
			continue
		}
		if u.kind == tokClose || u.kind == tokNewline || isOpTok(u, ":") || isKw(u, "for") || isKw(u, "if") || isKw(u, "async") {
			end = m - 1
			break
		}
	}
	if end < 0 {
		end = len(toks) - 1
	}
	if end <= in {
		return nil
	}
	se.pre = append(se.pre,
		opEdit{at: toks[targets[star][0]].start, del: 1, s: ""},
		opEdit{at: toks[in+1].start, s: pyStarForName + "(("})
	se.post = append(se.post, opEdit{at: toks[end].end, s: fmt.Sprintf("), %d, %d)", star, len(targets)-star-1), closing: true})
	return nil
}

// del rewrites the del statement of tokens [a, b]: each target, a name
// (x = pyDeletedName(x, "x", depth)), a subscript (pyDelName(x, k)) or a slice
// (pyDelSliceName(x, lo, hi, step)), perhaps in parentheses, in turn,
// the commas between them made semicolons. A target of another kind
// (del (a, b), del a.b) leaves the statement to Starlark, which rejects
// it.
func (se *syntaxEdits) del(src string, toks []pyToken, match []int, a, b int) error {
	if a == b {
		return nil
	}
	type delTarget struct {
		start, end  int
		open, close int // the subscript's brackets; -1 for a name
	}
	var targets []delTarget
	var parens []int
	tgs := splitTop(toks, match, a+1, b)
	for _, tg := range tgs {
		s, e := tg[0], tg[1]
		for s < e && toks[s].kind == tokOpen && toks[s].text == "(" && match[s] == e {
			parens = append(parens, s, e)
			s, e = s+1, e-1
		}
		if s > e {
			return nil
		}
		if s == e && toks[s].kind == tokName && !pyKeywords[toks[s].text] {
			targets = append(targets, delTarget{s, e, -1, -1})
			continue
		}
		if e <= s || toks[e].kind != tokClose || toks[e].text != "]" {
			return nil
		}
		open := match[e]
		if open <= s || !toks[open-1].endsOperand() || open+1 == e || primaryStart(toks, match, e) != s {
			return nil
		}
		targets = append(targets, delTarget{s, e, open, e})
	}
	se.pre = append(se.pre, opEdit{at: toks[a].start, del: len("del") + spacesAt(src, toks[a].end), s: ""})
	for _, k := range parens {
		se.pre = append(se.pre, opEdit{at: toks[k].start, del: 1, s: ""})
	}
	// The commas between the targets.
	for n := 1; n < len(tgs); n++ {
		comma := tgs[n][0] - 1
		se.pre = append(se.pre, opEdit{at: toks[comma].start, del: 1, s: ";"})
	}
	for _, tg := range targets {
		if tg.open < 0 {
			name := toks[tg.start].text
			se.post = append(se.post, opEdit{at: toks[tg.end].end, s: fmt.Sprintf(" = %s(%s, %q, %d)", pyDeletedName, name, name, funcDepth(src, toks, a)), closing: true})
			continue
		}
		var colons []int
		for k := tg.open + 1; k < tg.close; k++ {
			if toks[k].kind == tokOpen && match[k] >= 0 {
				k = match[k]
				continue
			}
			if isKw(toks[k], "lambda") {
				colons = nil
				break
			}
			if isOpTok(toks[k], ":") {
				colons = append(colons, k)
			}
		}
		if len(colons) > 0 && len(colons) <= 2 {
			// del x[lo:hi:step]: each part, None when it is empty.
			bounds := append(append([]int{tg.open}, colons...), tg.close)
			empty := func(n int) string {
				if bounds[n]+1 == bounds[n+1] {
					return "None"
				}
				return ""
			}
			se.pre = append(se.pre,
				opEdit{at: toks[tg.start].start, s: pyDelSliceName + "("},
				opEdit{at: toks[tg.open].start, del: 1, s: ", " + empty(0)})
			for n, c := range colons {
				se.pre = append(se.pre, opEdit{at: toks[c].start, del: 1, s: ", " + empty(n+1)})
			}
			se.post = append(se.post, opEdit{at: toks[tg.close].start, del: 1, s: strings.Repeat(", None", 2-len(colons)) + ")"})
			continue
		}
		// A key with a comma is a tuple: del d[1, 2] deletes (1, 2).
		open, close := ", ", ")"
		if hasTopLevel(toks, match, tg.open+1, tg.close-1, ",") {
			open, close = ", (", "))"
		}
		se.pre = append(se.pre,
			opEdit{at: toks[tg.start].start, s: pyDelName + "("},
			opEdit{at: toks[tg.open].start, del: 1, s: open})
		se.post = append(se.post, opEdit{at: toks[tg.close].start, del: 1, s: close})
	}
	return nil
}

// funcDepth is the number of defs token k is in: a line before it with
// less indent, and before that one with less, ..., that starts with def.
func funcDepth(src string, toks []pyToken, k int) int {
	lines := logicalLines(src, toks)
	cur := -1
	for i, l := range lines {
		if l.start <= k && k <= l.end {
			cur = i
		}
	}
	if cur < 0 {
		return 0
	}
	depth := 0
	indent := lines[cur].indent
	// A one-line def: def g(): del x.
	if isKw(toks[lines[cur].start], "def") && lines[cur].start < k {
		depth++
	}
	for i := cur - 1; i >= 0 && indent != ""; i-- {
		if len(lines[i].indent) < len(indent) {
			if isKw(toks[lines[i].start], "def") {
				depth++
			}
			indent = lines[i].indent
		}
	}
	return depth
}
