package variable

import (
	"fmt"
	"strings"
)

type pyNodeKind int

const (
	nName  pyNodeKind = iota
	nConst            // True, False, None
	nNum
	nStr
	nEllipsis
	nTuple
	nList
	nSet
	nDict
	nComp // a comprehension or generator expression
	nBinOp
	nUnary
	nBoolOp
	nCompare
	nIfExp
	nCall
	nAttr
	nSubscript
	nSlice
	nStarred
	nDStar // **x in a call or a dict display
	nKeyword
	nLambda
	nNamed // name := value
	nYield
	nAwait
	nFString // a string with an f-string piece
)

// pyNode is an expression of a python body: its kind, operator or name,
// its parts, and its byte span in the body.
type pyNode struct {
	kind       pyNodeKind
	op, name   string
	kids       []*pyNode
	start, end int
	line       int
	paren      bool // written in parentheses
	parens     int  // how many parentheses wrap it, (((x))) 3
	bytes      bool // a bytes literal
	yields     bool // an f-string with a yield in a field
}

type pyStmtKind int

const (
	sExpr pyStmtKind = iota
	sAssign
	sAug
	sAnn
	sPass
	sSimple   // any other simple statement (del, import, global, ...)
	sIf       // if, elif and else
	sCompound // for, while, try, with, def, class
	sUnknown  // one gottp can't check (match, async, ...)
)

// pyStmt is a statement of a python body.
type pyStmt struct {
	kind       pyStmtKind
	word       string // its keyword (if, for, del, ...), "" for others
	start, end int
	line       int
	targets    []*pyNode // assignment targets (a = b = value: a and b)
	value      *pyNode   // an assignment's or expression statement's value
	op         string    // an augmented assignment's operator (+=)
	exprs      []*pyNode // the other expressions it holds (headers, ...)
	bound      []string  // names it binds directly (import, def, global, ...)
	clauses    []pyClause
	// deep: its expressions nest deeper than gottp runs (pyMaxDepth).
	deep bool
	// future: a from __future__ import.
	future bool
}

// pyClause is a clause of a compound statement: its keyword, its test
// (if and elif) and its body.
type pyClause struct {
	word string
	test *pyNode
	body []*pyStmt
}

// pyCtx is where a statement is: in a function, in a loop, in a class
// body; outerFn: a scope around this one is a function's; outerClass: a
// scope around this one is a class's (which binds __class__ and
// __classdict__ for the scopes in it).
type pyCtx struct {
	fn, loop, class, outerFn, outerClass bool
}

// inner is the context of a def's (fn) or class's body in ctx.
func (ctx pyCtx) inner(fn bool) pyCtx {
	return pyCtx{fn: fn, class: !fn, outerFn: ctx.fn || ctx.outerFn, outerClass: ctx.class || ctx.outerClass}
}

// pyAwait is an await, or a list, set or dict comprehension with one in
// its own scope, whose scope isn't known yet: the comprehension, lambda
// or statement around it decides (resolveAwaits, flushAwaits).
type pyAwait struct {
	pos, line int
	comp      bool // a comprehension, not an await
}

// pyUnverified is a statement gottp can't tell Python compiles.
type pyUnverified struct {
	line int
	text string
	why  string
}

type pyParser struct {
	src        string
	toks       []pyTok
	p          int
	unverified []pyUnverified
	compDepth  int
	stmtStart  int // the start of the statement being parsed
	yields     int // the f-string fields with a yield parsed
	awaits     []pyAwait
	// noAwait: parsing a function's variable annotation, which Python
	// never evaluates, so it doesn't check the awaits in it.
	noAwait bool
	// depth counts the expressions being parsed, nested: past
	// pyMaxParseDepth, parsing stops (errPyTooDeep).
	depth int
}

// pyMaxParseDepth is how deep gottp parses nested expressions (not not
// ..., - - ..., lambda: lambda: ..., a if b else a if b else ...).
// Python's parser fails before this ("Parser stack overflowed", a
// MemoryError Python TTP doesn't catch), so no body Python TTP loads
// stops here.
const pyMaxParseDepth = 6000

// errPyTooDeep stops parsing a body nested deeper than pyMaxParseDepth.
type errPyTooDeep struct{ line int }

// PythonTooDeepError is the error of a python body whose expressions
// nest deeper than Python's parser allows.
type PythonTooDeepError struct{ Line int }

func (e *PythonTooDeepError) Error() string {
	return fmt.Sprintf("line %d nests deeper than Python's parser allows (Python fails with MemoryError: Parser stack overflowed)", e.Line)
}

// nest counts an expression parsed inside another; done must follow.
func (p *pyParser) nest() {
	p.depth++
	if p.depth > pyMaxParseDepth {
		panic(errPyTooDeep{p.tok().line})
	}
}

func (p *pyParser) done() { p.depth-- }

// errPyParse is a syntax error found parsing.
type errPyParse struct{ err error }

func (p *pyParser) tok() pyTok { return p.toks[p.p] }

func (p *pyParser) peekAt(k int) pyTok {
	if p.p+k < len(p.toks) {
		return p.toks[p.p+k]
	}
	return p.toks[len(p.toks)-1]
}

func (p *pyParser) fail(format string, args ...interface{}) {
	panic(errPyParse{pySyntaxErr(p.tok().line, format, args...)})
}

func (p *pyParser) failAt(line int, format string, args ...interface{}) {
	panic(errPyParse{pySyntaxErr(line, format, args...)})
}

func (p *pyParser) isOp(op string) bool {
	t := p.tok()
	return t.kind == tkOp && t.text == op
}

func (p *pyParser) isKw(kw string) bool {
	t := p.tok()
	return t.kind == tkName && !t.uni && t.text == kw
}

func (p *pyParser) accept(op string) bool {
	if p.isOp(op) {
		p.p++
		return true
	}
	return false
}

func (p *pyParser) acceptKw(kw string) bool {
	if p.isKw(kw) {
		p.p++
		return true
	}
	return false
}

func (p *pyParser) expect(op string) pyTok {
	if !p.isOp(op) {
		p.unexpected()
	}
	t := p.tok()
	p.p++
	return t
}

func (p *pyParser) expectKw(kw string) {
	if !p.acceptKw(kw) {
		p.unexpected()
	}
}

func (p *pyParser) unexpected() {
	t := p.tok()
	switch t.kind {
	case tkIndent:
		p.fail("unexpected indent")
	case tkEnd:
		p.fail("unexpected EOF while parsing")
	}
	p.fail("invalid syntax")
}

// lastEnd is the end of the last token consumed.
func (p *pyParser) lastEnd() int {
	for k := p.p - 1; k >= 0; k-- {
		if t := p.toks[k]; t.kind != tkNewline && t.kind != tkIndent && t.kind != tkDedent {
			return t.end
		}
	}
	return 0
}

// pyParse parses src (normalized) as a Python module. A syntax error is a
// *PythonSyntaxError.
func pyParse(src string) (stmts []*pyStmt, unverified []pyUnverified, err error) {
	toks, err := pyTokenize(src)
	if err != nil {
		return nil, nil, err
	}
	p := &pyParser{src: src, toks: toks}
	defer func() {
		if r := recover(); r != nil {
			if d, ok := r.(errPyTooDeep); ok {
				stmts, unverified, err = nil, nil, &PythonTooDeepError{Line: d.line}
				return
			}
			e, ok := r.(errPyParse)
			if !ok {
				panic(r)
			}
			stmts, unverified, err = nil, nil, e.err
		}
	}()
	for p.tok().kind != tkEnd {
		if p.tok().kind == tkNewline {
			p.p++
			continue
		}
		stmts = append(stmts, p.statement(pyCtx{})...)
		p.flushAwaits(0, false)
	}
	p.checkFuture(stmts)
	p.checkBlocks(stmts, 0)
	for _, st := range stmts {
		// Python's parser and compiler fail a body nested deep enough
		// (5967 nots, 2984 **s or lambdas, 193 (1, 2, ...) tuples:
		// MemoryError; 9997 +s: RecursionError; 22 list comprehensions
		// each in the one before: a crash), by limits gottp doesn't
		// follow: it doesn't run the statement.
		why := ""
		frames, comps := pyStmtCost(st)
		switch {
		case pyStmtDepth(st) > pyMaxDepth:
			why = fmt.Sprintf("its expressions nest more than %d deep, and gottp doesn't check how deep Python's parser allows", pyMaxDepth)
		case frames > pyMaxFrames:
			why = "its brackets and expressions nest deep enough that Python's parser may overflow its stack (MemoryError), which gottp doesn't check"
		case comps >= pyMaxComps:
			why = fmt.Sprintf("it nests %d or more list, set or dict comprehensions, which can crash Python 3.12's compiler (it does at 22)", pyMaxComps)
		}
		if why != "" {
			st.deep = true
			p.unverified = append(p.unverified, pyUnverified{line: st.line, text: strings.TrimSpace(strings.SplitN(p.src[st.start:st.end], "\n", 2)[0]), why: why})
		}
	}
	return stmts, p.unverified, nil
}

// pyFutureFeatures are the names Python 3.12 takes in a from __future__
// import (but braces).
var pyFutureFeatures = map[string]bool{
	"nested_scopes": true, "generators": true, "division": true,
	"absolute_import": true, "with_statement": true, "print_function": true,
	"unicode_literals": true, "barry_as_FLUFL": true, "generator_stop": true,
	"annotations": true,
}

// checkFuture fails a from __future__ import that isn't at the start of
// the body: after a docstring and other future imports only, and not in a
// block.
func (p *pyParser) checkFuture(stmts []*pyStmt) {
	lead := true
	var walk func(sts []*pyStmt, top bool)
	walk = func(sts []*pyStmt, top bool) {
		for k, st := range sts {
			if st.future && !(top && lead) {
				p.failAt(st.line, "from __future__ imports must occur at the beginning of the file")
			}
			if top && !st.future && !(k == 0 && st.kind == sExpr && st.value != nil && st.value.kind == nStr && !st.value.bytes) {
				lead = false
			}
			for _, c := range st.clauses {
				walk(c.body, false)
			}
		}
	}
	walk(stmts, true)
}

// pyMaxBlocks is how many blocks Python's compiler nests in a function
// or class body, or the module (CO_MAXBLOCKS).
const pyMaxBlocks = 20

// checkBlocks fails a body nesting more than pyMaxBlocks blocks, dead code
// included, as Python's compile does ("too many statically nested
// blocks"). As Python 3.12's compiler counts: a for or while body is one
// block (its else none), a with body one per item; a try's body is one, an
// except clause's two, its else none, and a finally's one, and with a
// finally the others one more; if is none, and a def or class body starts
// again from none. Statements gottp doesn't
// check (match, async, with (...)) are warnings already.
func (p *pyParser) checkBlocks(stmts []*pyStmt, depth int) {
	for _, st := range stmts {
		if st.kind != sIf && st.kind != sCompound {
			continue
		}
		hasExcept, hasFinally := false, false
		for _, c := range st.clauses {
			hasExcept = hasExcept || c.word == "except"
			hasFinally = hasFinally || c.word == "finally"
		}
		for _, c := range st.clauses {
			d := depth
			switch c.word {
			case "def", "class":
				d = 0
			case "for", "while":
				d++
			case "with":
				d += len(st.exprs)
			case "try":
				d++
				if hasExcept && hasFinally {
					d++
				}
			case "except":
				d += 2
				if hasFinally {
					d++
				}
			case "else":
				if st.word == "try" && hasFinally {
					d++
				}
			case "finally":
				d++
			}
			if d > pyMaxBlocks {
				p.failAt(st.line, "too many statically nested blocks")
			}
			p.checkBlocks(c.body, d)
		}
	}
}

// pyMaxDepth is how deep a statement's expressions may nest for gottp to
// run it (see pyParse): a third of the shallowest limit Python has.
const pyMaxDepth = 1000

// pyMaxFrames is how many of Python's parser frames (its stack holds
// 6000) pyStmtCost may count for gottp to run a statement.
const pyMaxFrames = 5000

// pyMaxComps is how many list, set and dict comprehensions, each inside
// the one before, Python 3.12 is sure to compile (it crashes at 22).
const pyMaxComps = 20

// pyStmtCost is, along the deepest path of st's expressions (the
// statements in its blocks included), at least how many frames Python's
// parser stacks, and how many list, set and dict comprehensions nest in
// one another (Python inlines them into one scope; a generator, a
// lambda's body and a comprehension's first iterable start a new chain).
func pyStmtCost(st *pyStmt) (frames, comps int) {
	var node func(n *pyNode, chain int) (int, int)
	node = func(n *pyNode, chain int) (int, int) {
		if n == nil {
			return 0, chain
		}
		// A bracket: Python's parser takes 23 to 36 frames to reach
		// the next one inside.
		w := 1
		switch {
		case n.paren && n.parens == 0, n.kind == nList, n.kind == nSet, n.kind == nDict, n.kind == nCall, n.kind == nSubscript, n.kind == nComp:
			w = 36
		case n.kind == nLambda, n.kind == nBinOp && n.op == "**":
			w = 2
		}
		w += 36 * n.parens
		inner := chain
		first := -1
		if n.kind == nComp {
			first = 2
			if n.op == "dict" {
				first = 3
			}
			inner = 0
			if n.op != "gen" {
				inner = chain + 1
			}
		}
		f, c := 0, inner
		for k, kid := range n.kids {
			kc := inner
			switch {
			case k == first:
				kc = chain
			case n.kind == nLambda && k == len(n.kids)-1:
				kc = 0
			}
			kf, kcc := node(kid, kc)
			f, c = max(f, kf), max(c, kcc)
		}
		return f + w, c
	}
	add := func(n *pyNode, base int) {
		nf, nc := node(n, 0)
		frames, comps = max(frames, nf+base), max(comps, nc)
	}
	add(st.value, 0)
	for _, ns := range [][]*pyNode{st.targets, st.exprs} {
		for _, n := range ns {
			add(n, 0)
		}
	}
	for k, c := range st.clauses {
		// Python's parser reads each elif inside the one before: the
		// kth clause of an if takes k frames more (5966 elifs overflow).
		base := 0
		if st.kind == sIf {
			base = k
		}
		add(c.test, base)
		for _, b := range c.body {
			bf, bc := pyStmtCost(b)
			frames, comps = max(frames, bf+1+base), max(comps, bc)
		}
	}
	return frames, comps
}

// pyStmtDepth is how deep st's expressions nest, the statements in its
// blocks included.
func pyStmtDepth(st *pyStmt) int {
	var node func(n *pyNode) int
	node = func(n *pyNode) int {
		if n == nil {
			return 0
		}
		d := 0
		for _, k := range n.kids {
			if kd := node(k); kd > d {
				d = kd
			}
		}
		return d + 1
	}
	d := node(st.value)
	for _, ns := range [][]*pyNode{st.targets, st.exprs} {
		for _, n := range ns {
			d = max(d, node(n))
		}
	}
	for _, c := range st.clauses {
		d = max(d, node(c.test))
		for _, b := range c.body {
			d = max(d, pyStmtDepth(b)+1)
		}
	}
	return d
}

// pyParseExpr parses text, an f-string replacement field's expression.
func (p *pyParser) fieldExpr(f pyField, ctx pyCtx, s pyTok) bool {
	toks, err := pyTokenize("(" + f.text + ")")
	if err != nil {
		return false
	}
	sub := &pyParser{src: "(" + f.text + ")", toks: toks, depth: p.depth, noAwait: p.noAwait}
	ok := true
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, isParse := r.(errPyParse); !isParse {
					panic(r)
				}
				ok = false
			}
		}()
		sub.expect("(")
		if strings.TrimSpace(f.text) == "" {
			ok = false
			return
		}
		if sub.isKw("yield") {
			sub.yieldExpr(ctx)
			p.yields++
		} else {
			n := sub.starExpressions(ctx)
			if pyHasYield(n) {
				p.yields++
			}
			if n.kind == nStarred {
				ok = false
				return
			}
		}
		sub.expect(")")
		if sub.tok().kind != tkNewline {
			ok = false
		}
	}()
	p.unverified = append(p.unverified, sub.unverified...)
	p.yields += sub.yields
	if ok {
		// The field's awaits are decided at the f-string, as the
		// awaits of the scope around it.
		for _, a := range sub.awaits {
			p.awaits = append(p.awaits, pyAwait{pos: s.start, line: s.line, comp: a.comp})
		}
	}
	return ok
}

// statement parses one statement (a line of simple statements gives
// one each).
func (p *pyParser) statement(ctx pyCtx) []*pyStmt {
	t := p.tok()
	p.stmtStart = t.start
	switch t.kind {
	case tkIndent:
		p.fail("unexpected indent")
	case tkDedent:
		p.fail("unindent does not match any outer indentation level")
	case tkName:
		switch pyKw(t) {
		case "if":
			return []*pyStmt{p.ifStmt(ctx)}
		case "while", "for", "try", "with", "def", "class":
			return []*pyStmt{p.compound(ctx)}
		case "async":
			return []*pyStmt{p.unknownStmt("async")}
		case "elif", "else", "except", "finally":
			p.fail("invalid syntax")
		case "match":
			if s := p.trySoftCompound(ctx, "match"); s != nil {
				return []*pyStmt{s}
			}
		}
	case tkOp:
		if t.text == "@" {
			return []*pyStmt{p.decorated(ctx)}
		}
	}
	return p.simpleStmts(ctx)
}

// trySoftCompound parses a statement that starts with a soft keyword
// (match): as a simple statement when it is one, or else, when its line
// ends with ":", as a statement gottp can't check.
func (p *pyParser) trySoftCompound(ctx pyCtx, word string) (out *pyStmt) {
	save := p.p
	saveU := len(p.unverified)
	ok := true
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, isParse := r.(errPyParse); !isParse {
					panic(r)
				}
				ok = false
			}
		}()
		p.simpleStmts(ctx)
	}()
	p.p = save
	p.unverified = p.unverified[:saveU]
	if ok {
		return nil
	}
	// Does its logical line end with ":"?
	k := p.p
	for p.toks[k].kind != tkNewline && p.toks[k].kind != tkEnd {
		k++
	}
	if k > p.p && p.toks[k-1].kind == tkOp && p.toks[k-1].text == ":" {
		return p.unknownStmt(word)
	}
	return nil
}

// unknownStmt skips a statement gottp can't check (with its block), and
// records it.
func (p *pyParser) unknownStmt(word string) *pyStmt {
	t := p.tok()
	st := &pyStmt{kind: sUnknown, word: word, start: t.start, line: t.line}
	for p.tok().kind != tkNewline && p.tok().kind != tkEnd {
		p.p++
	}
	if p.tok().kind == tkNewline {
		p.p++
	}
	if p.tok().kind == tkIndent {
		depth := 0
		for {
			switch p.tok().kind {
			case tkIndent:
				depth++
			case tkDedent:
				depth--
			case tkEnd:
				depth = 0
			}
			if p.tok().kind != tkEnd {
				p.p++
			}
			if depth == 0 {
				break
			}
		}
	}
	st.end = p.lastEnd()
	p.unverified = append(p.unverified, pyUnverified{line: st.line, text: strings.TrimSpace(p.src[st.start:st.end]), why: fmt.Sprintf("gottp doesn't check %s statements", word)})
	return st
}

// block parses a compound statement's body after its ":".
func (p *pyParser) block(ctx pyCtx) []*pyStmt {
	if p.tok().kind != tkNewline {
		// A body on the header's line.
		out := p.simpleStmts(ctx)
		p.flushAwaits(0, ctx.fn)
		return out
	}
	line := p.tok().line
	p.p++
	if p.tok().kind != tkIndent {
		p.failAt(line, "expected an indented block")
	}
	p.p++
	var out []*pyStmt
	for p.tok().kind != tkDedent && p.tok().kind != tkEnd {
		if p.tok().kind == tkNewline {
			p.p++
			continue
		}
		out = append(out, p.statement(ctx)...)
		p.flushAwaits(0, ctx.fn)
	}
	if p.tok().kind == tkDedent {
		p.p++
	}
	return out
}

func (p *pyParser) ifStmt(ctx pyCtx) *pyStmt {
	t := p.tok()
	st := &pyStmt{kind: sIf, word: "if", start: t.start, line: t.line}
	p.p++
	test := p.namedExpression(ctx)
	p.expect(":")
	st.clauses = append(st.clauses, pyClause{word: "if", test: test, body: p.block(ctx)})
	for p.isKw("elif") {
		p.p++
		test := p.namedExpression(ctx)
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "elif", test: test, body: p.block(ctx)})
	}
	if p.isKw("else") {
		p.p++
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "else", body: p.block(ctx)})
	}
	st.end = p.lastEnd()
	return st
}

func (p *pyParser) decorated(ctx pyCtx) *pyStmt {
	start := p.tok()
	var decos []*pyNode
	for p.accept("@") {
		decos = append(decos, p.namedExpression(ctx))
		if p.tok().kind != tkNewline {
			p.unexpected()
		}
		p.p++
	}
	switch {
	case p.isKw("def"), p.isKw("class"):
		st := p.compound(ctx)
		st.start, st.line = start.start, start.line
		st.exprs = append(st.exprs, decos...)
		return st
	case p.isKw("async"):
		st := p.unknownStmt("async")
		st.start, st.line = start.start, start.line
		return st
	}
	p.unexpected()
	return nil
}

// compound parses for, while, try, with, def and class.
func (p *pyParser) compound(ctx pyCtx) *pyStmt {
	t := p.tok()
	st := &pyStmt{kind: sCompound, word: t.text, start: t.start, line: t.line}
	p.p++
	loopCtx := ctx
	loopCtx.loop = true
	switch pyKw(t) {
	case "while":
		st.exprs = append(st.exprs, p.namedExpression(ctx))
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "while", body: p.block(loopCtx)})
		if p.acceptKw("else") {
			p.expect(":")
			st.clauses = append(st.clauses, pyClause{word: "else", body: p.block(ctx)})
		}
	case "for":
		target := p.starTargets(ctx)
		p.checkTarget(target, "for")
		st.targets = append(st.targets, target)
		p.expectKw("in")
		st.exprs = append(st.exprs, p.starExpressions(ctx))
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "for", body: p.block(loopCtx)})
		if p.acceptKw("else") {
			p.expect(":")
			st.clauses = append(st.clauses, pyClause{word: "else", body: p.block(ctx)})
		}
	case "try":
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "try", body: p.block(ctx)})
		excepts, bare := 0, false
		for p.isKw("except") {
			line := p.tok().line
			p.p++
			if bare {
				p.failAt(line, "default 'except:' must be last")
			}
			if p.isOp("*") {
				// except* has rules gottp doesn't check (no bare except*,
				// no except next to it, no break in it, ...).
				p.p++
				if p.isOp(":") {
					p.fail("expected one or more exception types")
				}
				p.unverified = append(p.unverified, pyUnverified{line: line, text: "except*", why: "gottp doesn't check except* clauses"})
			}
			if p.isOp(":") {
				bare = true
			} else {
				st.exprs = append(st.exprs, p.expression(ctx))
				if p.accept(",") {
					p.fail("multiple exception types must be parenthesized")
				}
				if p.acceptKw("as") {
					n := p.tok()
					if n.kind != tkName || pyKeywordsAll[pyKw(n)] {
						p.unexpected()
					}
					p.checkName(n.text, n.line)
					st.bound = append(st.bound, n.text)
					p.p++
				}
			}
			p.expect(":")
			st.clauses = append(st.clauses, pyClause{word: "except", body: p.block(ctx)})
			excepts++
		}
		if excepts > 0 && p.acceptKw("else") {
			p.expect(":")
			st.clauses = append(st.clauses, pyClause{word: "else", body: p.block(ctx)})
		}
		if p.acceptKw("finally") {
			p.expect(":")
			st.clauses = append(st.clauses, pyClause{word: "finally", body: p.block(ctx)})
		} else if excepts == 0 {
			p.fail("expected 'except' or 'finally' block")
		}
	case "with":
		if p.isOp("(") {
			// with (a as b, c as d): needs the parenthesized form's
			// grammar, which gottp doesn't check.
			p.p = p.indexOf(t)
			return p.unknownStmt("with")
		}
		for {
			st.exprs = append(st.exprs, p.expression(ctx))
			if p.acceptKw("as") {
				target := p.starTarget(ctx)
				p.checkTarget(target, "with")
				st.targets = append(st.targets, target)
			}
			if !p.accept(",") {
				break
			}
		}
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "with", body: p.block(ctx)})
	case "def":
		n := p.tok()
		if n.kind != tkName || pyKeywordsAll[pyKw(n)] {
			p.unexpected()
		}
		p.p++
		p.checkName(n.text, n.line)
		st.bound = append(st.bound, n.text)
		if p.isOp("[") {
			p.p = p.indexOf(t)
			return p.unknownStmt("def")
		}
		p.expect("(")
		st.exprs = append(st.exprs, p.params(ctx, ")", true)...)
		p.expect(")")
		if p.accept("->") {
			st.exprs = append(st.exprs, p.expression(ctx))
		}
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "def", body: p.block(ctx.inner(true))})
	case "class":
		n := p.tok()
		if n.kind != tkName || pyKeywordsAll[pyKw(n)] {
			p.unexpected()
		}
		p.p++
		p.checkName(n.text, n.line)
		st.bound = append(st.bound, n.text)
		if p.isOp("[") {
			p.p = p.indexOf(t)
			return p.unknownStmt("class")
		}
		if p.accept("(") {
			call := &pyNode{kind: nCall}
			if p.args(ctx, call) {
				// class C(x for x in y): Python's grammar has no bare
				// generator in a class's bases.
				p.fail("invalid syntax")
			}
			p.expect(")")
			st.exprs = append(st.exprs, call.kids...)
		}
		p.expect(":")
		st.clauses = append(st.clauses, pyClause{word: "class", body: p.block(ctx.inner(false))})
	}
	st.end = p.lastEnd()
	return st
}

// indexOf is the index of token t.
func (p *pyParser) indexOf(t pyTok) int {
	for k := range p.toks {
		if p.toks[k].start == t.start && p.toks[k].kind == t.kind {
			return k
		}
	}
	return p.p
}

// params parses a def's or lambda's parameters up to close, checking
// them as Python does; it returns their defaults and annotations.
func (p *pyParser) params(ctx pyCtx, close string, annotated bool) []*pyNode {
	var exprs []*pyNode
	seen := map[string]bool{}
	sawDefault, sawStar, sawSlash, sawDStar := false, false, false, false
	bareStar := false
	count := 0
	name := func() string {
		t := p.tok()
		if t.kind != tkName || pyKeywordsAll[pyKw(t)] {
			p.unexpected()
		}
		p.checkName(t.text, t.line)
		if seen[t.text] {
			p.fail("duplicate argument '%s' in function definition", t.text)
		}
		seen[t.text] = true
		p.p++
		if annotated && p.accept(":") {
			exprs = append(exprs, p.expression(ctx))
		}
		return t.text
	}
	for !p.isOp(close) {
		if sawDStar {
			p.fail("arguments cannot follow var-keyword argument")
		}
		switch {
		case p.accept("/"):
			if sawSlash || sawStar || count == 0 {
				p.fail("invalid syntax")
			}
			sawSlash = true
		case p.accept("**"):
			name()
			sawDStar = true
			if bareStar {
				p.fail("named arguments must follow bare *")
			}
		case p.accept("*"):
			if sawStar {
				p.fail("* argument may appear only once")
			}
			sawStar = true
			if p.isOp(",") || p.isOp(close) {
				bareStar = true
			} else {
				name()
			}
		default:
			name()
			count++
			if bareStar {
				bareStar = false
			}
			if p.accept("=") {
				exprs = append(exprs, p.expression(ctx))
				if !sawStar {
					sawDefault = true
				}
			} else if sawDefault && !sawStar {
				p.fail("parameter without a default follows parameter with a default")
			}
		}
		if !p.accept(",") {
			break
		}
	}
	if bareStar {
		p.fail("named arguments must follow bare *")
	}
	return exprs
}

// simpleStmts parses simple statements separated by ";" up to the end of
// the line.
func (p *pyParser) simpleStmts(ctx pyCtx) []*pyStmt {
	var out []*pyStmt
	for {
		p.stmtStart = p.tok().start
		out = append(out, p.smallStmt(ctx))
		if !p.accept(";") {
			break
		}
		if p.tok().kind == tkNewline || p.tok().kind == tkEnd {
			break
		}
	}
	switch p.tok().kind {
	case tkNewline:
		p.p++
	case tkEnd:
	default:
		p.unexpected()
	}
	return out
}

var pyAugOps = map[string]bool{
	"+=": true, "-=": true, "*=": true, "/=": true, "//=": true, "%=": true,
	"**=": true, ">>=": true, "<<=": true, "&=": true, "|=": true, "^=": true, "@=": true,
}

func (p *pyParser) smallStmt(ctx pyCtx) *pyStmt {
	t := p.tok()
	st := &pyStmt{kind: sSimple, start: t.start, line: t.line}
	defer func() { st.end = p.lastEnd() }()
	if t.kind == tkName {
		switch pyKw(t) {
		case "pass":
			p.p++
			st.kind, st.word = sPass, "pass"
			return st
		case "break", "continue":
			p.p++
			if !ctx.loop {
				p.failAt(t.line, "'%s' outside loop", t.text)
			}
			st.word = t.text
			return st
		case "return":
			p.p++
			if !ctx.fn {
				p.failAt(t.line, "'return' outside function")
			}
			st.word = "return"
			if !p.atStmtEnd() {
				st.exprs = append(st.exprs, p.starExpressions(ctx))
			}
			return st
		case "raise":
			p.p++
			st.word = "raise"
			if !p.atStmtEnd() {
				st.exprs = append(st.exprs, p.expression(ctx))
				if p.acceptKw("from") {
					st.exprs = append(st.exprs, p.expression(ctx))
				}
			}
			return st
		case "global", "nonlocal":
			p.p++
			st.word = t.text
			for {
				n := p.tok()
				if n.kind != tkName || pyKeywordsAll[pyKw(n)] {
					p.unexpected()
				}
				st.bound = append(st.bound, n.text)
				p.p++
				if !p.accept(",") {
					break
				}
			}
			if t.text == "nonlocal" {
				if !ctx.fn && !ctx.class {
					p.failAt(t.line, "nonlocal declaration not allowed at module level")
				}
				for _, name := range st.bound {
					// Only a function's scope around this one can bind
					// a name, but a class's binds __class__ and
					// __classdict__ for the scopes in it.
					if !ctx.outerFn && !(ctx.outerClass && (name == "__class__" || name == "__classdict__")) {
						p.failAt(t.line, "no binding for nonlocal '%s' found", name)
					}
				}
			}
			p.unverified = append(p.unverified, pyUnverified{line: t.line, text: strings.TrimSpace(p.src[t.start:p.lastEnd()]), why: fmt.Sprintf("gottp doesn't check where a %s statement may appear", t.text)})
			return st
		case "del":
			p.p++
			st.word = "del"
			n := p.targetList(ctx)
			p.checkTarget(n, "del")
			st.targets = append(st.targets, n)
			return st
		case "assert":
			p.p++
			st.word = "assert"
			st.exprs = append(st.exprs, p.expression(ctx))
			if p.accept(",") {
				st.exprs = append(st.exprs, p.expression(ctx))
			}
			return st
		case "import":
			p.p++
			st.word = "import"
			for {
				first := p.dottedName()
				bound := first
				if i := strings.IndexByte(first, '.'); i >= 0 {
					bound = first[:i]
				}
				if p.acceptKw("as") {
					bound = p.plainName()
				}
				p.checkName(bound, t.line)
				st.bound = append(st.bound, bound)
				if !p.accept(",") {
					break
				}
			}
			return st
		case "from":
			p.p++
			st.word = "from"
			dots := 0
			for p.isOp(".") || p.isOp("...") {
				dots += len(p.tok().text)
				p.p++
			}
			if !p.isKw("import") {
				// Python takes from __future__ (relative or not) as a
				// future statement.
				st.future = p.dottedName() == "__future__"
			} else if dots == 0 {
				p.unexpected()
			}
			p.expectKw("import")
			if p.accept("*") {
				if st.future {
					p.failAt(t.line, "future feature * is not defined")
				}
				if ctx.fn || ctx.class {
					p.failAt(t.line, "import * only allowed at module level")
				}
				st.bound = append(st.bound, "*")
				return st
			}
			paren := p.accept("(")
			for {
				name := p.plainName()
				if st.future {
					if name == "braces" {
						p.failAt(t.line, "not a chance")
					}
					if !pyFutureFeatures[name] {
						p.failAt(t.line, "future feature %s is not defined", name)
					}
				}
				if p.acceptKw("as") {
					name = p.plainName()
				}
				p.checkName(name, t.line)
				st.bound = append(st.bound, name)
				if !p.accept(",") {
					break
				}
				if paren && p.isOp(")") {
					break
				}
				if !paren && p.atStmtEnd() {
					p.fail("trailing comma not allowed without surrounding parentheses")
				}
			}
			if paren {
				p.expect(")")
			}
			return st
		case "type":
			if n := p.peekAt(1); n.kind == tkName && !pyKeywordsAll[pyKw(n)] {
				p.unverifiedSimple(st, "type")
				return st
			}
		}
	}
	// An expression, an assignment or an augmented assignment.
	var first *pyNode
	if p.isKw("yield") {
		first = p.yieldExpr(ctx)
	} else {
		first = p.starExpressions(ctx)
	}
	switch {
	case p.isOp("="):
		st.kind = sAssign
		targets := []*pyNode{first}
		var value *pyNode
		for p.accept("=") {
			if p.isKw("yield") {
				value = p.yieldExpr(ctx)
			} else {
				value = p.starExpressions(ctx)
			}
			if p.isOp("=") {
				targets = append(targets, value)
			}
		}
		for _, tg := range targets {
			p.checkTarget(tg, "assign")
		}
		p.checkStarredValue(value)
		st.targets, st.value = targets, value
		return st
	case p.tok().kind == tkOp && pyAugOps[p.tok().text]:
		st.kind = sAug
		st.op = p.tok().text
		p.checkTarget(first, "aug")
		p.p++
		if p.isKw("yield") {
			st.value = p.yieldExpr(ctx)
		} else {
			st.value = p.starExpressions(ctx)
			p.checkStarredValue(st.value)
		}
		st.targets = []*pyNode{first}
		return st
	case p.isOp(":"):
		st.kind = sAnn
		p.checkTarget(first, "ann")
		p.p++
		saved := p.noAwait
		p.noAwait = saved || ctx.fn
		st.exprs = append(st.exprs, p.expression(ctx))
		p.noAwait = saved
		if p.accept("=") {
			if p.isKw("yield") {
				st.value = p.yieldExpr(ctx)
			} else {
				st.value = p.starExpressions(ctx)
				p.checkStarredValue(st.value)
			}
		}
		st.targets = []*pyNode{first}
		return st
	}
	st.kind = sExpr
	if first.kind == nStarred {
		p.failAt(first.line, "can't use starred expression here")
	}
	st.value = first
	return st
}

// unverifiedSimple skips a simple statement gottp can't check, to the end
// of its line.
func (p *pyParser) unverifiedSimple(st *pyStmt, word string) {
	st.kind, st.word = sUnknown, word
	for p.tok().kind != tkNewline && p.tok().kind != tkEnd && !p.isOp(";") {
		p.p++
	}
	p.unverified = append(p.unverified, pyUnverified{line: st.line, text: strings.TrimSpace(p.src[st.start:p.lastEnd()]), why: fmt.Sprintf("gottp doesn't check %s statements", word)})
}

func (p *pyParser) atStmtEnd() bool {
	t := p.tok()
	return t.kind == tkNewline || t.kind == tkEnd || (t.kind == tkOp && t.text == ";")
}

func (p *pyParser) plainName() string {
	t := p.tok()
	if t.kind != tkName || pyKeywordsAll[pyKw(t)] {
		p.unexpected()
	}
	p.p++
	return t.text
}

func (p *pyParser) dottedName() string {
	name := p.plainName()
	for p.accept(".") {
		name += "." + p.plainName()
	}
	return name
}

// checkStarredValue fails a value that is a lone starred expression
// (x = *a), which Python can't use.
func (p *pyParser) checkStarredValue(v *pyNode) {
	if v != nil && v.kind == nStarred {
		p.failAt(v.line, "can't use starred expression here")
	}
}

// checkName fails a name Python can't bind (__debug__).
func (p *pyParser) checkName(name string, line int) {
	if name == "__debug__" {
		p.failAt(line, "cannot assign to __debug__")
	}
}

// checkTarget fails n as an assignment target of kind assign, for, with,
// del, aug (augmented) or ann (annotated) where Python's compile does.
func (p *pyParser) checkTarget(n *pyNode, kind string) {
	switch n.kind {
	case nName:
		p.checkName(n.name, n.line)
		return
	case nAttr:
		if n.name == "__debug__" && kind != "aug" && kind != "del" {
			p.failAt(n.line, "cannot assign to __debug__")
		}
		return
	case nSubscript:
		return
	case nTuple, nList:
		if kind == "aug" {
			p.failAt(n.line, "'%s' is an illegal expression for augmented assignment", pyNodeWhat(n))
		}
		if kind == "ann" {
			p.failAt(n.line, "only single target (not %s) can be annotated", pyNodeWhat(n))
		}
		stars := 0
		for _, k := range n.kids {
			if k.kind == nStarred {
				if kind == "del" {
					p.failAt(k.line, "cannot delete starred")
				}
				stars++
				if stars > 1 {
					p.failAt(k.line, "multiple starred expressions in assignment")
				}
				p.checkTarget(k.kids[0], kind)
				continue
			}
			p.checkTarget(k, kind)
		}
		return
	case nStarred:
		if kind == "del" {
			p.failAt(n.line, "cannot delete starred")
		}
		p.failAt(n.line, "starred assignment target must be in a list or tuple")
	}
	verb := "assign to"
	if kind == "del" {
		verb = "delete"
	}
	if kind == "aug" {
		p.failAt(n.line, "'%s' is an illegal expression for augmented assignment", pyNodeWhat(n))
	}
	p.failAt(n.line, "cannot %s %s", verb, pyNodeWhat(n))
}

func pyNodeWhat(n *pyNode) string {
	switch n.kind {
	case nConst:
		return n.name
	case nNum, nStr, nEllipsis, nFString:
		return "literal"
	case nTuple:
		return "tuple"
	case nList:
		return "list"
	case nCall:
		return "function call"
	case nCompare:
		return "comparison"
	case nNamed:
		return "named expression"
	case nLambda:
		return "lambda"
	case nIfExp:
		return "conditional expression"
	}
	return "expression"
}

// starTargets parses a for statement's or comprehension's targets.
func (p *pyParser) starTargets(ctx pyCtx) *pyNode {
	first := p.starTarget(ctx)
	if !p.isOp(",") {
		return first
	}
	n := &pyNode{kind: nTuple, kids: []*pyNode{first}, start: first.start, line: first.line}
	for p.accept(",") {
		if p.isKw("in") || p.isOp("=") {
			break
		}
		n.kids = append(n.kids, p.starTarget(ctx))
	}
	n.end = p.lastEnd()
	return n
}

func (p *pyParser) starTarget(ctx pyCtx) *pyNode {
	if p.isOp("*") {
		t := p.tok()
		p.p++
		inner := p.bitOr(ctx)
		return &pyNode{kind: nStarred, kids: []*pyNode{inner}, start: t.start, end: inner.end, line: t.line}
	}
	return p.bitOr(ctx)
}

// targetList parses del's targets.
func (p *pyParser) targetList(ctx pyCtx) *pyNode {
	first := p.bitOr(ctx)
	if !p.isOp(",") {
		return first
	}
	n := &pyNode{kind: nTuple, kids: []*pyNode{first}, start: first.start, line: first.line}
	for p.accept(",") {
		if p.atStmtEnd() {
			break
		}
		n.kids = append(n.kids, p.bitOr(ctx))
	}
	n.end = p.lastEnd()
	return n
}

// pyKeywordsAll are Python's hard keywords.
var pyKeywordsAll = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true,
	"def": true, "del": true, "elif": true, "else": true, "except": true, "finally": true,
	"for": true, "from": true, "global": true, "if": true, "import": true, "in": true,
	"is": true, "lambda": true, "nonlocal": true, "not": true, "or": true, "pass": true,
	"raise": true, "return": true, "try": true, "while": true, "with": true, "yield": true,
}

// starExpressions parses expressions separated by commas, a tuple when
// there is a comma; an item may be starred.
func (p *pyParser) starExpressions(ctx pyCtx) *pyNode {
	first := p.starExpression(ctx)
	if !p.isOp(",") {
		return first
	}
	n := &pyNode{kind: nTuple, kids: []*pyNode{first}, start: first.start, line: first.line}
	for p.accept(",") {
		if !p.startsExpression() {
			break
		}
		n.kids = append(n.kids, p.starExpression(ctx))
	}
	n.end = p.lastEnd()
	return n
}

func (p *pyParser) starExpression(ctx pyCtx) *pyNode {
	if p.isOp("*") {
		t := p.tok()
		p.p++
		inner := p.bitOr(ctx)
		return &pyNode{kind: nStarred, kids: []*pyNode{inner}, start: t.start, end: inner.end, line: t.line}
	}
	return p.expression(ctx)
}

// startsExpression reports whether the next token can start an
// expression.
func (p *pyParser) startsExpression() bool {
	t := p.tok()
	switch t.kind {
	case tkName:
		switch pyKw(t) {
		case "not", "lambda", "await", "True", "False", "None":
			return true
		}
		return !pyKeywordsAll[pyKw(t)]
	case tkNumber, tkString:
		return true
	case tkOp:
		switch pyKw(t) {
		case "(", "[", "{", "-", "+", "~", "*", "...":
			return true
		}
	}
	return false
}

func (p *pyParser) yieldExpr(ctx pyCtx) *pyNode {
	t := p.tok()
	p.p++
	if !ctx.fn {
		p.failAt(t.line, "'yield' outside function")
	}
	// A yield in a comprehension fails in checkCompYield.
	n := &pyNode{kind: nYield, start: t.start, line: t.line}
	if p.acceptKw("from") {
		n.kids = append(n.kids, p.expression(ctx))
	} else if p.startsExpression() {
		n.kids = append(n.kids, p.starExpressions(ctx))
	}
	n.end = p.lastEnd()
	return n
}

// namedExpression is an expression or name := expression.
func (p *pyParser) namedExpression(ctx pyCtx) *pyNode {
	t := p.tok()
	if t.kind == tkName && !pyKeywordsAll[pyKw(t)] && p.peekAt(1).kind == tkOp && p.peekAt(1).text == ":=" {
		p.p += 2
		p.checkName(t.text, t.line)
		v := p.expression(ctx)
		if p.compDepth > 0 {
			p.unverified = append(p.unverified, pyUnverified{line: t.line, text: strings.TrimSpace(p.src[t.start:v.end]), why: "gottp doesn't check := in a comprehension"})
		}
		return &pyNode{kind: nNamed, name: t.text, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line}
	}
	n := p.expression(ctx)
	if p.isOp(":=") {
		p.fail("cannot use assignment expressions with %s", pyNodeWhat(n))
	}
	return n
}

func (p *pyParser) expression(ctx pyCtx) *pyNode {
	p.nest()
	defer p.done()
	if p.isKw("lambda") {
		return p.lambda(ctx)
	}
	body := p.disjunction(ctx)
	if !p.isKw("if") {
		return body
	}
	p.p++
	test := p.disjunction(ctx)
	if !p.acceptKw("else") {
		p.fail("expected 'else' after 'if' expression")
	}
	orelse := p.expression(ctx)
	return &pyNode{kind: nIfExp, kids: []*pyNode{body, test, orelse}, start: body.start, end: orelse.end, line: body.line}
}

func (p *pyParser) lambda(ctx pyCtx) *pyNode {
	t := p.tok()
	p.p++
	n := &pyNode{kind: nLambda, start: t.start, line: t.line}
	n.kids = append(n.kids, p.params(ctx, ":", false)...)
	p.expect(":")
	saved := p.compDepth
	p.compDepth = 0
	awaits := len(p.awaits)
	body := p.expression(pyCtx{fn: true, outerFn: ctx.fn || ctx.outerFn, outerClass: ctx.class || ctx.outerClass})
	p.compDepth = saved
	// A lambda is never async.
	p.flushAwaits(awaits, true)
	n.kids = append(n.kids, body)
	n.end = body.end
	return n
}

func (p *pyParser) boolChain(ctx pyCtx, kw string, next func(pyCtx) *pyNode) *pyNode {
	first := next(ctx)
	if !p.isKw(kw) {
		return first
	}
	n := &pyNode{kind: nBoolOp, op: kw, kids: []*pyNode{first}, start: first.start, line: first.line}
	for p.acceptKw(kw) {
		n.kids = append(n.kids, next(ctx))
	}
	n.end = n.kids[len(n.kids)-1].end
	return n
}

func (p *pyParser) disjunction(ctx pyCtx) *pyNode {
	return p.boolChain(ctx, "or", p.conjunction)
}

func (p *pyParser) conjunction(ctx pyCtx) *pyNode {
	return p.boolChain(ctx, "and", p.inversion)
}

func (p *pyParser) inversion(ctx pyCtx) *pyNode {
	p.nest()
	defer p.done()
	if p.isKw("not") {
		t := p.tok()
		p.p++
		v := p.inversion(ctx)
		return &pyNode{kind: nUnary, op: "not", kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line}
	}
	return p.comparison(ctx)
}

func (p *pyParser) compOp() (string, bool) {
	t := p.tok()
	if t.kind == tkOp {
		switch pyKw(t) {
		case "==", "!=", "<", ">", "<=", ">=":
			p.p++
			return t.text, true
		}
		return "", false
	}
	if t.kind == tkName {
		switch pyKw(t) {
		case "in":
			p.p++
			return "in", true
		case "is":
			p.p++
			if p.acceptKw("not") {
				return "is not", true
			}
			return "is", true
		case "not":
			if n := p.peekAt(1); n.kind == tkName && pyKw(n) == "in" {
				p.p += 2
				return "not in", true
			}
		}
	}
	return "", false
}

func (p *pyParser) comparison(ctx pyCtx) *pyNode {
	first := p.bitOr(ctx)
	op, ok := p.compOp()
	if !ok {
		return first
	}
	n := &pyNode{kind: nCompare, op: op, kids: []*pyNode{first}, start: first.start, line: first.line}
	for ok {
		n.kids = append(n.kids, p.bitOr(ctx))
		_, ok = p.compOp()
	}
	n.end = n.kids[len(n.kids)-1].end
	return n
}

// binary parses left-associative binary operators ops over next.
func (p *pyParser) binary(ctx pyCtx, ops []string, next func(pyCtx) *pyNode) *pyNode {
	left := next(ctx)
	for {
		t := p.tok()
		if t.kind != tkOp {
			return left
		}
		matched := false
		for _, o := range ops {
			if t.text == o {
				matched = true
				break
			}
		}
		if !matched {
			return left
		}
		p.p++
		right := next(ctx)
		left = &pyNode{kind: nBinOp, op: t.text, kids: []*pyNode{left, right}, start: left.start, end: right.end, line: left.line}
	}
}

func (p *pyParser) bitOr(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"|"}, p.bitXor)
}

func (p *pyParser) bitXor(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"^"}, p.bitAnd)
}

func (p *pyParser) bitAnd(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"&"}, p.shift)
}

func (p *pyParser) shift(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"<<", ">>"}, p.sum)
}

func (p *pyParser) sum(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"+", "-"}, p.term)
}

func (p *pyParser) term(ctx pyCtx) *pyNode {
	return p.binary(ctx, []string{"*", "/", "//", "%", "@"}, p.factor)
}

func (p *pyParser) factor(ctx pyCtx) *pyNode {
	p.nest()
	defer p.done()
	t := p.tok()
	if t.kind == tkOp && (t.text == "-" || t.text == "+" || t.text == "~") {
		p.p++
		v := p.factor(ctx)
		return &pyNode{kind: nUnary, op: t.text, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line}
	}
	return p.power(ctx)
}

func (p *pyParser) power(ctx pyCtx) *pyNode {
	var base *pyNode
	if p.isKw("await") {
		// Valid in a generator expression's own scope (an async
		// generator) only: gottp parses no async def.
		t := p.tok()
		p.p++
		v := p.primary(ctx)
		base = &pyNode{kind: nAwait, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line}
		if !p.noAwait {
			p.awaits = append(p.awaits, pyAwait{pos: t.start, line: t.line})
		}
	} else {
		base = p.primary(ctx)
	}
	if p.accept("**") {
		exp := p.factor(ctx)
		return &pyNode{kind: nBinOp, op: "**", kids: []*pyNode{base, exp}, start: base.start, end: exp.end, line: base.line}
	}
	return base
}

func (p *pyParser) primary(ctx pyCtx) *pyNode {
	n := p.atom(ctx)
	for {
		switch {
		case p.isOp("."):
			p.p++
			name := p.plainName()
			n = &pyNode{kind: nAttr, name: name, kids: []*pyNode{n}, start: n.start, end: p.lastEnd(), line: n.line}
		case p.isOp("("):
			p.p++
			call := &pyNode{kind: nCall, kids: []*pyNode{n}, start: n.start, line: n.line}
			p.args(ctx, call)
			p.expect(")")
			call.end = p.lastEnd()
			n = call
		case p.isOp("["):
			p.p++
			sub := &pyNode{kind: nSubscript, kids: []*pyNode{n}, start: n.start, line: n.line}
			sub.kids = append(sub.kids, p.slices(ctx))
			p.expect("]")
			sub.end = p.lastEnd()
			n = sub
		default:
			return n
		}
	}
}

// args parses a call's arguments into call.kids (after the callee). It
// tells whether they hold a generator expression without parentheses.
func (p *pyParser) args(ctx pyCtx, call *pyNode) bool {
	keywords := map[string]bool{}
	sawKeyword, sawDStar := false, false
	count := 0
	genexp := false
	for !p.isOp(")") {
		t := p.tok()
		switch {
		case p.accept("**"):
			v := p.expression(ctx)
			call.kids = append(call.kids, &pyNode{kind: nDStar, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line})
			sawDStar = true
		case p.accept("*"):
			if sawDStar {
				p.failAt(t.line, "iterable argument unpacking follows keyword argument unpacking")
			}
			v := p.expression(ctx)
			call.kids = append(call.kids, &pyNode{kind: nStarred, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line})
		case t.kind == tkName && p.peekAt(1).kind == tkOp && p.peekAt(1).text == "=":
			if pyKeywordsAll[pyKw(t)] {
				if t.text == "True" || t.text == "False" || t.text == "None" {
					p.failAt(t.line, "cannot assign to %s", t.text)
				}
				p.unexpected()
			}
			p.checkName(t.text, t.line)
			if keywords[t.text] {
				p.failAt(t.line, "keyword argument repeated: %s", t.text)
			}
			keywords[t.text] = true
			p.p += 2
			v := p.expression(ctx)
			call.kids = append(call.kids, &pyNode{kind: nKeyword, name: t.text, kids: []*pyNode{v}, start: t.start, end: v.end, line: t.line})
			sawKeyword = true
		default:
			v := p.namedExpression(ctx)
			if p.isKw("for") || p.isKw("async") {
				v = p.comprehension(ctx, "gen", v, nil)
				genexp = true
			} else if p.isOp("=") {
				p.failAt(t.line, "expression cannot contain assignment, perhaps you meant \"==\"?")
			}
			if sawDStar {
				p.failAt(t.line, "positional argument follows keyword argument unpacking")
			}
			if sawKeyword {
				p.failAt(t.line, "positional argument follows keyword argument")
			}
			call.kids = append(call.kids, v)
		}
		count++
		if !p.accept(",") {
			break
		}
		if genexp && p.isOp(")") {
			// f(x for x in y,)
			count++
		}
	}
	if genexp && count > 1 {
		p.fail("Generator expression must be parenthesized")
	}
	return genexp
}

// slices parses a subscript's slices.
func (p *pyParser) slices(ctx pyCtx) *pyNode {
	first := p.slice(ctx)
	if !p.isOp(",") {
		return first
	}
	n := &pyNode{kind: nTuple, kids: []*pyNode{first}, start: first.start, line: first.line}
	for p.accept(",") {
		if p.isOp("]") {
			break
		}
		n.kids = append(n.kids, p.slice(ctx))
	}
	n.end = p.lastEnd()
	return n
}

func (p *pyParser) slice(ctx pyCtx) *pyNode {
	t := p.tok()
	if p.isOp("*") {
		return p.starExpression(ctx)
	}
	var lo *pyNode
	if !p.isOp(":") {
		lo = p.namedExpression(ctx)
		if !p.isOp(":") {
			return lo
		}
	}
	n := &pyNode{kind: nSlice, start: t.start, line: t.line}
	if lo != nil {
		n.kids = append(n.kids, lo)
	}
	p.expect(":")
	if !p.isOp(":") && !p.isOp("]") && !p.isOp(",") {
		n.kids = append(n.kids, p.expression(ctx))
	}
	if p.accept(":") {
		if !p.isOp("]") && !p.isOp(",") {
			n.kids = append(n.kids, p.expression(ctx))
		}
	}
	n.end = p.lastEnd()
	return n
}

// comprehension parses a comprehension's for and if clauses after its
// element (and value, for a dict). Its op is its kind: list, set, dict or
// gen (a generator expression).
func (p *pyParser) comprehension(ctx pyCtx, op string, elt, value *pyNode) *pyNode {
	n := &pyNode{kind: nComp, op: op, kids: []*pyNode{elt}, start: elt.start, line: elt.line}
	if value != nil {
		n.kids = append(n.kids, value)
	}
	if elt.kind == nStarred {
		p.failAt(elt.line, "iterable unpacking cannot be used in comprehension")
	}
	p.compDepth++
	defer func() { p.compDepth-- }()
	var targets, iters, ifs []*pyNode
	for p.isKw("for") || p.isKw("async") {
		if p.isKw("async") {
			// Python allows it in an async function only (and in some
			// other places, by rules gottp doesn't check).
			t := p.tok()
			p.p++
			if !p.isKw("for") {
				p.unexpected()
			}
			p.unverified = append(p.unverified, pyUnverified{line: t.line, text: "async for", why: "gottp doesn't check async comprehensions"})
		}
		p.p++
		target := p.starTargets(ctx)
		p.checkTarget(target, "for")
		n.kids = append(n.kids, target)
		targets = append(targets, target)
		p.expectKw("in")
		iter := p.disjunction(ctx)
		n.kids = append(n.kids, iter)
		iters = append(iters, iter)
		for p.acceptKw("if") {
			cond := p.disjunction(ctx)
			n.kids = append(n.kids, cond)
			ifs = append(ifs, cond)
		}
	}
	p.checkCompWalrus(ctx, elt, value, targets, iters, ifs)
	parts := append([]*pyNode{elt, value}, ifs...)
	parts = append(parts, targets...)
	if len(iters) > 1 {
		parts = append(parts, iters[1:]...)
	}
	p.checkCompYield(op, parts)
	n.end = p.lastEnd()
	p.resolveAwaits(n, op, iters[0])
	return n
}

// resolveAwaits settles the awaits in comprehension n's own scope (all
// of it but its first iterable, which is in the scope around it): a
// generator expression with one is an async generator, valid anywhere;
// a list, set or dict comprehension with one is async, which Python
// 3.12 allows only in an async function or in a comprehension's scope,
// so it is decided as an await of the scope around it.
func (p *pyParser) resolveAwaits(n *pyNode, op string, first *pyNode) {
	kept := p.awaits[:0]
	own := false
	for _, a := range p.awaits {
		if a.pos >= n.start && (a.pos < first.start || a.pos >= first.end) {
			own = true
			continue
		}
		kept = append(kept, a)
	}
	p.awaits = kept
	if own && op != "gen" {
		p.awaits = append(p.awaits, pyAwait{pos: n.start, line: n.line, comp: true})
	}
}

// flushAwaits fails the awaits found since the first from: their scope
// is a function or the module, not an async function.
func (p *pyParser) flushAwaits(from int, fn bool) {
	if len(p.awaits) <= from {
		return
	}
	a := p.awaits[from]
	switch {
	case a.comp:
		p.failAt(a.line, "asynchronous comprehension outside of an asynchronous function")
	case fn:
		p.failAt(a.line, "'await' outside async function")
	default:
		p.failAt(a.line, "'await' outside function")
	}
}

// checkCompYield fails a yield in a comprehension's own scope: its
// element, value, conditions, targets (the first's too) and iterables
// but the first (which Python evaluates in the scope around it),
// outside a lambda's body.
func (p *pyParser) checkCompYield(op string, parts []*pyNode) {
	what := map[string]string{"list": "list comprehension", "set": "set comprehension", "dict": "dict comprehension", "gen": "generator expression"}[op]
	for _, n := range parts {
		if y := pyFindYield(n); y != nil {
			p.failAt(y.line, "'yield' inside %s", what)
		}
	}
}

// pyFindYield is a yield in n (an f-string's field included), outside
// a lambda's body, or nil.
func pyFindYield(n *pyNode) *pyNode {
	if n == nil {
		return nil
	}
	if n.kind == nYield || n.yields {
		return n
	}
	kids := n.kids
	if n.kind == nLambda && len(kids) > 0 {
		kids = kids[:len(kids)-1]
	}
	for _, k := range kids {
		if y := pyFindYield(k); y != nil {
			return y
		}
	}
	return nil
}

func pyHasYield(n *pyNode) bool { return pyFindYield(n) != nil }

// checkCompWalrus fails a := in a comprehension where Python's compile
// does: in an iterable (even in a lambda there), rebinding an iteration
// variable (in this comprehension or one it holds), or in a class body.
// A lambda's body is its own scope for the last two.
func (p *pyParser) checkCompWalrus(ctx pyCtx, elt, value *pyNode, targets, iters, ifs []*pyNode) {
	for _, it := range iters {
		pyWalkNamed(it, true, func(w *pyNode) {
			p.failAt(w.line, "assignment expression cannot be used in a comprehension iterable expression")
		})
	}
	vars := map[string]bool{}
	var bind func(t *pyNode)
	bind = func(t *pyNode) {
		if t.kind == nName {
			vars[t.name] = true
		}
		for _, k := range t.kids {
			bind(k)
		}
	}
	for _, t := range targets {
		bind(t)
	}
	check := func(w *pyNode) {
		if vars[w.name] {
			p.failAt(w.line, "assignment expression cannot rebind comprehension iteration variable '%s'", w.name)
		}
		if ctx.class {
			p.failAt(w.line, "assignment expression within a comprehension cannot be used in a class body")
		}
	}
	for _, e := range append([]*pyNode{elt, value}, ifs...) {
		pyWalkNamed(e, false, check)
	}
}

// pyWalkNamed calls f on each := in n, in a lambda's body only when
// lambdas is set.
func pyWalkNamed(n *pyNode, lambdas bool, f func(*pyNode)) {
	if n == nil {
		return
	}
	if n.kind == nNamed {
		f(n)
	}
	kids := n.kids
	if n.kind == nLambda && !lambdas && len(kids) > 0 {
		kids = kids[:len(kids)-1]
	}
	for _, k := range kids {
		pyWalkNamed(k, lambdas, f)
	}
}

func (p *pyParser) atom(ctx pyCtx) *pyNode {
	t := p.tok()
	switch t.kind {
	case tkName:
		switch pyKw(t) {
		case "True", "False", "None":
			p.p++
			return &pyNode{kind: nConst, name: t.text, start: t.start, end: t.end, line: t.line}
		}
		if pyKeywordsAll[pyKw(t)] {
			p.unexpected()
		}
		p.p++
		return &pyNode{kind: nName, name: t.text, start: t.start, end: t.end, line: t.line}
	case tkNumber:
		p.p++
		return &pyNode{kind: nNum, name: t.text, start: t.start, end: t.end, line: t.line}
	case tkString:
		n := &pyNode{kind: nStr, start: t.start, line: t.line}
		sawBytes, sawStr := false, false
		yields := p.yields
		for p.tok().kind == tkString {
			s := p.tok()
			prefix := strings.ToLower(s.text[:strings.IndexAny(s.text, `"'`)])
			if strings.Contains(prefix, "b") {
				sawBytes = true
			} else {
				sawStr = true
			}
			if strings.Contains(prefix, "f") {
				n.kind = nFString
				for _, f := range s.fields {
					if f.unchecked || !p.fieldExpr(f, ctx, s) {
						p.unverified = append(p.unverified, pyUnverified{line: f.line, text: strings.TrimSpace(s.text), why: fmt.Sprintf("gottp can't check the f-string field {%s}", f.text)})
					}
				}
			}
			if s.unverified != "" {
				p.unverified = append(p.unverified, pyUnverified{line: s.line, text: s.text, why: s.unverified})
			}
			p.p++
		}
		if sawBytes && sawStr {
			// Python's SyntaxError; gottp fails it as a bytes literal
			// (see mixedBytesError).
			panic(errPyParse{&mixedBytesError{shorten(strings.TrimSpace(p.src[p.stmtStart:p.lastEnd()]), 60)}})
		}
		n.bytes = sawBytes
		n.yields = p.yields > yields
		n.end = p.lastEnd()
		return n
	case tkOp:
		switch pyKw(t) {
		case "...":
			p.p++
			return &pyNode{kind: nEllipsis, start: t.start, end: t.end, line: t.line}
		case "(":
			return p.parenAtom(ctx)
		case "[":
			return p.listAtom(ctx)
		case "{":
			return p.dictAtom(ctx)
		}
	}
	p.unexpected()
	return nil
}

func (p *pyParser) starNamed(ctx pyCtx) *pyNode {
	if p.isOp("*") {
		t := p.tok()
		p.p++
		inner := p.bitOr(ctx)
		return &pyNode{kind: nStarred, kids: []*pyNode{inner}, start: t.start, end: inner.end, line: t.line}
	}
	return p.namedExpression(ctx)
}

func (p *pyParser) parenAtom(ctx pyCtx) *pyNode {
	t := p.expect("(")
	if p.accept(")") {
		return &pyNode{kind: nTuple, start: t.start, end: p.lastEnd(), line: t.line, paren: true}
	}
	if p.isKw("yield") {
		n := p.yieldExpr(ctx)
		p.expect(")")
		n.paren = true
		n.start, n.end = t.start, p.lastEnd()
		return n
	}
	first := p.starNamed(ctx)
	if p.isKw("for") || p.isKw("async") {
		n := p.comprehension(ctx, "gen", first, nil)
		p.expect(")")
		n.start, n.end, n.paren = t.start, p.lastEnd(), true
		return n
	}
	if !p.isOp(",") {
		p.expect(")")
		if first.kind == nStarred {
			p.failAt(first.line, "cannot use starred expression here")
		}
		inner := *first
		inner.paren = true
		inner.parens++
		inner.start, inner.end = t.start, p.lastEnd()
		return &inner
	}
	n := &pyNode{kind: nTuple, kids: []*pyNode{first}, start: t.start, line: t.line, paren: true}
	for p.accept(",") {
		if p.isOp(")") {
			break
		}
		n.kids = append(n.kids, p.starNamed(ctx))
	}
	p.expect(")")
	n.end = p.lastEnd()
	return n
}

func (p *pyParser) listAtom(ctx pyCtx) *pyNode {
	t := p.expect("[")
	n := &pyNode{kind: nList, start: t.start, line: t.line}
	if p.accept("]") {
		n.end = p.lastEnd()
		return n
	}
	first := p.starNamed(ctx)
	if p.isKw("for") || p.isKw("async") {
		c := p.comprehension(ctx, "list", first, nil)
		p.expect("]")
		c.start, c.end = t.start, p.lastEnd()
		return c
	}
	n.kids = append(n.kids, first)
	for p.accept(",") {
		if p.isOp("]") {
			break
		}
		n.kids = append(n.kids, p.starNamed(ctx))
	}
	p.expect("]")
	n.end = p.lastEnd()
	return n
}

func (p *pyParser) dictAtom(ctx pyCtx) *pyNode {
	t := p.expect("{")
	if p.accept("}") {
		return &pyNode{kind: nDict, start: t.start, end: p.lastEnd(), line: t.line}
	}
	// A dict when the first item is ** or key: value.
	var n *pyNode
	if p.isOp("**") {
		n = &pyNode{kind: nDict, start: t.start, line: t.line}
	} else {
		first := p.starNamed(ctx)
		if p.isOp(":") && first.kind == nNamed && !first.paren {
			// {a := 1: 2}
			p.fail("invalid syntax")
		}
		if p.accept(":") {
			if first.kind == nStarred {
				p.failAt(first.line, "cannot use a starred expression in a dictionary value")
			}
			v := p.expression(ctx)
			if p.isKw("for") || p.isKw("async") {
				c := p.comprehension(ctx, "dict", first, v)
				p.expect("}")
				c.start, c.end = t.start, p.lastEnd()
				return c
			}
			n = &pyNode{kind: nDict, kids: []*pyNode{first, v}, start: t.start, line: t.line}
			if !p.accept(",") {
				p.expect("}")
				n.end = p.lastEnd()
				return n
			}
		} else {
			if p.isKw("for") || p.isKw("async") {
				c := p.comprehension(ctx, "set", first, nil)
				p.expect("}")
				c.start, c.end = t.start, p.lastEnd()
				return c
			}
			n = &pyNode{kind: nSet, kids: []*pyNode{first}, start: t.start, line: t.line}
			for p.accept(",") {
				if p.isOp("}") {
					break
				}
				n.kids = append(n.kids, p.starNamed(ctx))
			}
			p.expect("}")
			n.end = p.lastEnd()
			return n
		}
	}
	for !p.isOp("}") {
		if p.accept("**") {
			v := p.bitOr(ctx)
			n.kids = append(n.kids, nil, v)
		} else {
			k := p.expression(ctx)
			p.expect(":")
			v := p.expression(ctx)
			n.kids = append(n.kids, k, v)
		}
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	n.end = p.lastEnd()
	return n
}

// pyWalk calls f with n and each expression under it.
func pyWalk(n *pyNode, f func(*pyNode)) {
	if n == nil {
		return
	}
	f(n)
	for _, k := range n.kids {
		pyWalk(k, f)
	}
}

// pyWalkRun calls f with n and each expression under it that Python
// evaluates when it evaluates n: not a lambda's body, which runs only
// when the lambda is called.
func pyWalkRun(n *pyNode, f func(*pyNode)) {
	if n == nil {
		return
	}
	f(n)
	kids := n.kids
	if n.kind == nLambda && len(kids) > 0 {
		kids = kids[:len(kids)-1]
	}
	for _, k := range kids {
		pyWalkRun(k, f)
	}
}

// pyKw is t's text as Python's parser matches it against a keyword: none
// for a name with a non-ASCII letter, which Python's NFKC normalization
// may make a keyword's text (ｉｆ is the name if), and keywords are
// matched before it.
func pyKw(t pyTok) string {
	if t.uni {
		return ""
	}
	return t.text
}
