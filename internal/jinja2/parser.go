package jinja2

import (
	"errors"
	"math/big"

	"strconv"
	"strings"
)

// Nodes of the template.
type node interface{}

type (
	textNode   struct{ text string }
	outputNode struct{ expr expr }
	ifNode     struct {
		conds  []expr
		bodies [][]node
		orElse []node
	}
	forNode struct {
		target  target
		iter    expr
		filter  expr
		body    []node
		orElse  []node
		line    int
		hasElse bool
	}
	setNode struct {
		target target
		value  expr
		// A block set ({% set x %}...{% endset %}) has a body and filters.
		body    []node
		filters []*filterExpr
		isBlock bool
	}
	filterBlockNode struct {
		filters []*filterExpr
		body    []node
		line    int
	}
)

// target is an assignment target: a name, a tuple of targets, or a
// namespace attribute (ns.attr).
type target struct {
	name  string
	attr  string // for ns.attr
	items []target
	tuple bool
	line  int
}

// Expressions.
type expr interface{}

type (
	constExpr struct{ v interface{} }
	nameExpr  struct {
		name string
		line int
	}
	listExpr    struct{ items []expr }
	tupleExpr   struct{ items []expr }
	dictExpr    struct{ keys, values []expr }
	getattrExpr struct {
		obj  expr
		attr string
		line int
	}
	getitemExpr struct {
		obj, key expr
		line     int
	}
	sliceExpr struct {
		obj               expr
		start, stop, step expr
		line              int
	}
	callExpr struct {
		fn     expr
		args   []expr
		kwargs []kwarg
		line   int
	}
	filterExpr struct {
		arg    expr // nil in a filter block
		name   string
		args   []expr
		kwargs []kwarg
		line   int
	}
	testExpr struct {
		arg    expr
		name   string
		args   []expr
		kwargs []kwarg
		negate bool
		line   int
	}
	binExpr struct {
		op          string
		left, right expr
		line        int
	}
	unaryExpr struct {
		op   string
		arg  expr
		line int
	}
	compareExpr struct {
		first expr
		ops   []string
		rest  []expr
		line  int
	}
	andExpr  struct{ left, right expr }
	orExpr   struct{ left, right expr }
	notExpr  struct{ arg expr }
	condExpr struct {
		test, then, orElse expr // orElse nil: undefined
	}
	concatExpr struct {
		items []expr
	}
)

type kwarg struct {
	key   string
	value expr
}

type parser struct {
	toks []token
	pos  int
}

func (p *parser) cur() token { return p.toks[p.pos] }

func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != tEOF {
		p.pos++
	}
	return t
}

func (p *parser) isOp(op string) bool {
	t := p.cur()
	return t.kind == tOp && t.val == op
}

func (p *parser) isName(name string) bool {
	t := p.cur()
	return t.kind == tName && t.val == name
}

func (p *parser) syntax(format string, a ...interface{}) *Error {
	return errorf("TemplateSyntaxError", p.cur().line, format, a...)
}

func (p *parser) expectOp(op string) error {
	if !p.isOp(op) {
		return p.syntax("expected token '%s', got %s", op, describe(p.cur()))
	}
	p.next()
	return nil
}

func describe(t token) string {
	switch t.kind {
	case tEOF:
		return "'end of template'"
	case tVarEnd:
		return "'end of print statement'"
	case tBlockEnd:
		return "'end of statement block'"
	case tString:
		return "'string'"
	case tInt:
		return "'integer'"
	case tFloat:
		return "'float'"
	}
	return "'" + t.val + "'"
}

func (p *parser) expectBlockEnd() error {
	if p.cur().kind != tBlockEnd {
		return p.syntax("expected token 'end of statement block', got %s", describe(p.cur()))
	}
	p.next()
	return nil
}

func parse(src string) ([]node, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	body, end, err := p.subparse(nil)
	if err != nil {
		return nil, err
	}
	if end != "" {
		return nil, p.syntax("Encountered unknown tag '%s'.", end)
	}
	// Jinja2's compiler, after the parser: a for loop must not assign loop.
	if line, bad := loopAssigned(body); bad {
		return nil, errorf("TemplateAssertionError", line, "Can't assign to special loop variable in for-loop target")
	}
	return body, nil
}

// loopAssigned finds a for loop among the nodes (at any depth) that
// assigns loop.
func loopAssigned(body []node) (int, bool) {
	for _, n := range body {
		var kids [][]node
		switch x := n.(type) {
		case *forNode:
			if targetNames(x.target, "loop") || assignsLoop(x.body) || assignsLoop(x.orElse) {
				return x.line, true
			}
			kids = [][]node{x.body, x.orElse}
		case *ifNode:
			kids = append(append(kids, x.bodies...), x.orElse)
		case *setNode:
			kids = [][]node{x.body}
		case *filterBlockNode:
			kids = [][]node{x.body}
		}
		for _, k := range kids {
			if line, bad := loopAssigned(k); bad {
				return line, true
			}
		}
	}
	return 0, false
}

// subparse parses nodes until one of the end tags (a block tag whose name
// is in ends), which it returns with the parser after the tag's name.
func (p *parser) subparse(ends []string) ([]node, string, error) {
	var body []node
	for {
		t := p.cur()
		switch t.kind {
		case tEOF:
			if len(ends) > 0 {
				return nil, "", p.syntax("Unexpected end of template. Jinja was looking for the following tags: %s.", quoteList(ends))
			}
			return body, "", nil
		case tData:
			p.next()
			body = append(body, &textNode{t.val})
		case tVarBegin:
			p.next()
			e, err := p.parseTuple(true, false)
			if err != nil {
				return nil, "", err
			}
			if p.cur().kind != tVarEnd {
				return nil, "", p.syntax("expected token 'end of print statement', got %s", describe(p.cur()))
			}
			p.next()
			body = append(body, &outputNode{e})
		case tBlockBegin:
			p.next()
			nt := p.cur()
			if nt.kind != tName {
				return nil, "", p.syntax("tag name expected")
			}
			for _, e := range ends {
				if nt.val == e {
					p.next()
					return body, e, nil
				}
			}
			n, err := p.statement()
			if err != nil {
				return nil, "", err
			}
			body = append(body, n)
		default:
			return nil, "", p.syntax("unexpected %s", describe(t))
		}
	}
}

func quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "'" + n + "'"
	}
	return strings.Join(q, " or ")
}

// unsupportedTags are Jinja2's other tags, which gottp doesn't render.
var unsupportedTags = map[string]bool{
	"macro": true, "call": true, "include": true, "import": true, "from": true,
	"extends": true, "block": true, "with": true, "autoescape": true, "do": true,
	"break": true, "continue": true, "trans": true, "print": true,
}

func (p *parser) statement() (node, error) {
	t := p.next()
	switch t.val {
	case "if":
		return p.parseIf()
	case "for":
		return p.parseFor(t.line)
	case "set":
		return p.parseSet(t.line)
	case "filter":
		return p.parseFilterBlock(t.line)
	}
	if unsupportedTags[t.val] {
		return nil, errorf("unsupported", t.line, "the {%% %s %%} tag", t.val)
	}
	return nil, errorf("TemplateSyntaxError", t.line, "Encountered unknown tag '%s'.", t.val)
}

func (p *parser) parseIf() (node, error) {
	n := &ifNode{}
	for {
		cond, err := p.parseTuple(false, false)
		if err != nil {
			return nil, err
		}
		if err := p.expectBlockEnd(); err != nil {
			return nil, err
		}
		body, end, err := p.subparse([]string{"elif", "else", "endif"})
		if err != nil {
			return nil, err
		}
		n.conds = append(n.conds, cond)
		n.bodies = append(n.bodies, body)
		switch end {
		case "elif":
			continue
		case "else":
			if err := p.expectBlockEnd(); err != nil {
				return nil, err
			}
			orElse, _, err := p.subparse([]string{"endif"})
			if err != nil {
				return nil, err
			}
			n.orElse = orElse
		}
		return n, p.expectBlockEnd()
	}
}

func (p *parser) parseFor(line int) (node, error) {
	tgt, err := p.parseAssignTarget(false)
	if err != nil {
		return nil, err
	}
	if !p.isName("in") {
		return nil, p.syntax("expected token 'in', got %s", describe(p.cur()))
	}
	p.next()
	iter, err := p.parseTuple(false, true)
	if err != nil {
		return nil, err
	}
	n := &forNode{target: tgt, iter: iter, line: line}
	if p.isName("if") {
		p.next()
		if n.filter, err = p.parseExpr(true); err != nil {
			return nil, err
		}
	}
	if p.isName("recursive") {
		return nil, errorf("unsupported", p.cur().line, "a recursive for loop")
	}
	if err := p.expectBlockEnd(); err != nil {
		return nil, err
	}
	body, end, err := p.subparse([]string{"endfor", "else"})
	if err != nil {
		return nil, err
	}
	n.body = body
	if end == "else" {
		if err := p.expectBlockEnd(); err != nil {
			return nil, err
		}
		if n.orElse, _, err = p.subparse([]string{"endfor"}); err != nil {
			return nil, err
		}
		n.hasElse = true
	}
	return n, p.expectBlockEnd()
}

func (p *parser) parseSet(line int) (node, error) {
	tgt, err := p.parseAssignTarget(true)
	if err != nil {
		return nil, err
	}
	if p.isOp("=") {
		p.next()
		// Jinja2's parse_set reads parse_tuple(), with conditional
		// expressions.
		v, err := p.parseTuple(true, false)
		if err != nil {
			return nil, err
		}
		return &setNode{target: tgt, value: v}, p.expectBlockEnd()
	}
	if tgt.tuple || tgt.attr != "" {
		return nil, p.syntax("expected token '=', got %s", describe(p.cur()))
	}
	n := &setNode{target: tgt, isBlock: true}
	for p.isOp("|") {
		f, err := p.parseFilter(nil)
		if err != nil {
			return nil, err
		}
		n.filters = append(n.filters, f)
	}
	if err := p.expectBlockEnd(); err != nil {
		return nil, err
	}
	if n.body, _, err = p.subparse([]string{"endset"}); err != nil {
		return nil, err
	}
	return n, p.expectBlockEnd()
}

func (p *parser) parseFilterBlock(line int) (node, error) {
	n := &filterBlockNode{line: line}
	for {
		f, err := p.parseFilterName(nil)
		if err != nil {
			return nil, err
		}
		n.filters = append(n.filters, f)
		if !p.isOp("|") {
			break
		}
		p.next()
	}
	if err := p.expectBlockEnd(); err != nil {
		return nil, err
	}
	var err error
	if n.body, _, err = p.subparse([]string{"endfilter"}); err != nil {
		return nil, err
	}
	return n, p.expectBlockEnd()
}

// parseAssignTarget is Jinja2's parse_assign_target for a for or set
// target: names, a tuple of them, which may nest in parentheses, and in a
// set (allowAttr) namespace attributes (ns.attr) outside parentheses.
// Outside parentheses a comma must be followed by another target (Jinja2
// rejects {% set a, = x %} and {% for a, in x %}).
func (p *parser) parseAssignTarget(allowAttr bool) (target, error) {
	line := p.cur().line
	first, err := p.targetPrimary(allowAttr)
	if err != nil {
		return target{}, err
	}
	if !p.isOp(",") {
		return first, nil
	}
	tg := target{tuple: true, items: []target{first}, line: line}
	for p.isOp(",") {
		p.next()
		item, err := p.targetPrimary(allowAttr)
		if err != nil {
			return target{}, err
		}
		tg.items = append(tg.items, item)
	}
	return tg, nil
}

// targetPrimary parses a name, a namespace attribute (allowAttr), or a
// parenthesized target, where a tuple may end with a comma or be empty.
func (p *parser) targetPrimary(allowAttr bool) (target, error) {
	t := p.cur()
	switch {
	case t.kind == tName:
		switch t.val {
		case "true", "false", "none", "True", "False", "None":
			return target{}, p.syntax("can't assign to 'const'")
		}
		p.next()
		tg := target{name: t.val, line: t.line}
		if allowAttr && p.isOp(".") {
			p.next()
			a := p.next()
			if a.kind != tName {
				return target{}, p.syntax("expected token 'name', got %s", describe(a))
			}
			tg.attr = a.val
		}
		return tg, nil
	case p.isOp("("):
		p.next()
		tg := target{tuple: true, line: t.line}
		comma := false
		for !p.isOp(")") {
			item, err := p.targetPrimary(false)
			if err != nil {
				return target{}, err
			}
			tg.items = append(tg.items, item)
			if !p.isOp(",") {
				break
			}
			p.next()
			comma = true
		}
		if err := p.expectOp(")"); err != nil {
			return target{}, err
		}
		if len(tg.items) == 1 && !comma {
			return tg.items[0], nil
		}
		return tg, nil
	}
	return target{}, p.syntax("can't assign to %s", describe(t))
}

// assignsLoop reports whether a for loop's nodes assign the name loop,
// which Jinja2 rejects anywhere in the loop: its target, a set in its
// body or else, or a nested loop's target.
func assignsLoop(body []node) bool {
	for _, n := range body {
		switch x := n.(type) {
		case *ifNode:
			for _, b := range x.bodies {
				if assignsLoop(b) {
					return true
				}
			}
			if assignsLoop(x.orElse) {
				return true
			}
		case *forNode:
			if targetNames(x.target, "loop") || assignsLoop(x.body) || assignsLoop(x.orElse) {
				return true
			}
		case *setNode:
			if targetNames(x.target, "loop") || assignsLoop(x.body) {
				return true
			}
		case *filterBlockNode:
			if assignsLoop(x.body) {
				return true
			}
		}
	}
	return false
}

// targetNames reports whether t binds name (a namespace attribute binds
// no name).
func targetNames(t target, name string) bool {
	if t.tuple {
		for _, it := range t.items {
			if targetNames(it, name) {
				return true
			}
		}
		return false
	}
	return t.attr == "" && t.name == name
}

// parseTuple is Jinja2's parse_tuple: an expression, or a tuple of them
// when commas separate them.
func (p *parser) parseTuple(withCondexpr, forIter bool) (expr, error) {
	var items []expr
	isTuple := false
	for {
		if len(items) > 0 {
			if !p.isOp(",") {
				break
			}
			p.next()
			isTuple = true
		}
		if p.atTupleEnd(forIter) {
			break
		}
		e, err := p.parseExpr(withCondexpr)
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	if !isTuple {
		if len(items) == 0 {
			return nil, p.syntax("Expected an expression, got %s", describe(p.cur()))
		}
		return items[0], nil
	}
	return &tupleExpr{items}, nil
}

func (p *parser) atTupleEnd(forIter bool) bool {
	t := p.cur()
	switch t.kind {
	case tVarEnd, tBlockEnd, tEOF:
		return true
	case tOp:
		return t.val == ")" || t.val == "]" || t.val == "}"
	case tName:
		return forIter && (t.val == "if" || t.val == "recursive")
	}
	return false
}

func (p *parser) parseExpr(withCondexpr bool) (expr, error) {
	if !withCondexpr {
		return p.parseOr()
	}
	e, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	for p.isName("if") {
		p.next()
		test, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		var orElse expr
		if p.isName("else") {
			p.next()
			if orElse, err = p.parseExpr(true); err != nil {
				return nil, err
			}
		}
		e = &condExpr{test: test, then: e, orElse: orElse}
	}
	return e, nil
}

func (p *parser) parseOr() (expr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.isName("or") {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &orExpr{left, right}
	}
	return left, nil
}

func (p *parser) parseAnd() (expr, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for p.isName("and") {
		p.next()
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = &andExpr{left, right}
	}
	return left, nil
}

func (p *parser) parseNot() (expr, error) {
	if p.isName("not") {
		p.next()
		arg, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return &notExpr{arg}, nil
	}
	return p.parseCompare()
}

func (p *parser) parseCompare() (expr, error) {
	line := p.cur().line
	first, err := p.parseMath1()
	if err != nil {
		return nil, err
	}
	var ops []string
	var rest []expr
	for {
		t := p.cur()
		var op string
		switch {
		case t.kind == tOp && (t.val == "==" || t.val == "!=" || t.val == ">" || t.val == ">=" || t.val == "<" || t.val == "<="):
			op = t.val
			p.next()
		case t.kind == tName && t.val == "in":
			op = "in"
			p.next()
		case t.kind == tName && t.val == "not" && p.toks[p.pos+1].kind == tName && p.toks[p.pos+1].val == "in":
			op = "notin"
			p.next()
			p.next()
		}
		if op == "" {
			break
		}
		e, err := p.parseMath1()
		if err != nil {
			return nil, err
		}
		ops = append(ops, op)
		rest = append(rest, e)
	}
	if len(ops) == 0 {
		return first, nil
	}
	return &compareExpr{first: first, ops: ops, rest: rest, line: line}, nil
}

func (p *parser) parseMath1() (expr, error) {
	left, err := p.parseConcat()
	if err != nil {
		return nil, err
	}
	for p.isOp("+") || p.isOp("-") {
		t := p.next()
		right, err := p.parseConcat()
		if err != nil {
			return nil, err
		}
		left = &binExpr{op: t.val, left: left, right: right, line: t.line}
	}
	return left, nil
}

func (p *parser) parseConcat() (expr, error) {
	first, err := p.parseMath2()
	if err != nil {
		return nil, err
	}
	items := []expr{first}
	for p.isOp("~") {
		p.next()
		e, err := p.parseMath2()
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	if len(items) == 1 {
		return first, nil
	}
	return &concatExpr{items}, nil
}

func (p *parser) parseMath2() (expr, error) {
	left, err := p.parsePow()
	if err != nil {
		return nil, err
	}
	for p.isOp("*") || p.isOp("/") || p.isOp("//") || p.isOp("%") {
		t := p.next()
		right, err := p.parsePow()
		if err != nil {
			return nil, err
		}
		left = &binExpr{op: t.val, left: left, right: right, line: t.line}
	}
	return left, nil
}

func (p *parser) parsePow() (expr, error) {
	left, err := p.parseUnary(true)
	if err != nil {
		return nil, err
	}
	for p.isOp("**") {
		t := p.next()
		right, err := p.parseUnary(true)
		if err != nil {
			return nil, err
		}
		left = &binExpr{op: "**", left: left, right: right, line: t.line}
	}
	return left, nil
}

func (p *parser) parseUnary(withFilter bool) (expr, error) {
	var n expr
	var err error
	t := p.cur()
	switch {
	case p.isOp("-"):
		p.next()
		arg, err := p.parseUnary(false)
		if err != nil {
			return nil, err
		}
		n = &unaryExpr{op: "-", arg: arg, line: t.line}
	case p.isOp("+"):
		p.next()
		arg, err := p.parseUnary(false)
		if err != nil {
			return nil, err
		}
		n = &unaryExpr{op: "+", arg: arg, line: t.line}
	default:
		if n, err = p.parsePrimary(); err != nil {
			return nil, err
		}
	}
	if n, err = p.parsePostfix(n); err != nil {
		return nil, err
	}
	if withFilter {
		return p.parseFilterExpr(n)
	}
	return n, nil
}

func (p *parser) parsePrimary() (expr, error) {
	t := p.cur()
	switch t.kind {
	case tName:
		p.next()
		switch t.val {
		case "true", "True":
			return &constExpr{true}, nil
		case "false", "False":
			return &constExpr{false}, nil
		case "none", "None":
			return &constExpr{nil}, nil
		}
		return &nameExpr{name: t.val, line: t.line}, nil
	case tString:
		p.next()
		s := t.val
		for p.cur().kind == tString {
			s += p.next().val
		}
		return &constExpr{s}, nil
	case tInt:
		p.next()
		v, err := p.intLiteral(t)
		if err != nil {
			return nil, err
		}
		if v.IsInt64() {
			return &constExpr{int(v.Int64())}, nil
		}
		return &constExpr{v}, nil
	case tFloat:
		p.next()
		// literal_eval: an overflow is inf, an underflow 0.0.
		f, err := strconv.ParseFloat(t.val, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, p.syntax("bad float %s", t.val)
		}
		return &constExpr{f}, nil
	case tOp:
		switch t.val {
		case "(":
			p.next()
			if p.isOp(")") {
				p.next()
				return &tupleExpr{}, nil
			}
			e, err := p.parseTuple(true, false)
			if err != nil {
				return nil, err
			}
			return e, p.expectOp(")")
		case "[":
			p.next()
			var items []expr
			for !p.isOp("]") {
				if len(items) > 0 {
					if err := p.expectOp(","); err != nil {
						return nil, err
					}
					if p.isOp("]") {
						break
					}
				}
				e, err := p.parseExpr(true)
				if err != nil {
					return nil, err
				}
				items = append(items, e)
			}
			p.next()
			return &listExpr{items}, nil
		case "{":
			p.next()
			d := &dictExpr{}
			for !p.isOp("}") {
				if len(d.keys) > 0 {
					if err := p.expectOp(","); err != nil {
						return nil, err
					}
					if p.isOp("}") {
						break
					}
				}
				k, err := p.parseExpr(true)
				if err != nil {
					return nil, err
				}
				if err := p.expectOp(":"); err != nil {
					return nil, err
				}
				v, err := p.parseExpr(true)
				if err != nil {
					return nil, err
				}
				d.keys = append(d.keys, k)
				d.values = append(d.values, v)
			}
			p.next()
			return d, nil
		}
	}
	return nil, p.syntax("unexpected %s", describe(t))
}

func (p *parser) parsePostfix(n expr) (expr, error) {
	for {
		t := p.cur()
		switch {
		case p.isOp("."):
			p.next()
			a := p.next()
			switch a.kind {
			case tName:
				n = &getattrExpr{obj: n, attr: a.val, line: a.line}
			case tInt:
				v, err := p.intLiteral(a)
				if err != nil {
					return nil, err
				}
				n = &getitemExpr{obj: n, key: &constExpr{bigOrInt(v)}, line: a.line}
			default:
				return nil, p.syntax("expected name or number")
			}
		case p.isOp("["):
			p.next()
			e, err := p.parseSubscript(n, t.line)
			if err != nil {
				return nil, err
			}
			n = e
		case p.isOp("("):
			c, err := p.parseCall(n)
			if err != nil {
				return nil, err
			}
			n = c
		default:
			return n, nil
		}
	}
}

// parseSubscript parses what follows "[": an index, a slice, or a tuple
// of them (an error).
func (p *parser) parseSubscript(obj expr, line int) (expr, error) {
	var parts [3]expr
	isSlice := false
	idx := 0
	for !p.isOp("]") {
		if p.isOp(":") {
			p.next()
			isSlice = true
			idx++
			if idx > 2 {
				return nil, p.syntax("invalid slice")
			}
			continue
		}
		e, err := p.parseExpr(true)
		if err != nil {
			return nil, err
		}
		parts[idx] = e
		if p.isOp(",") {
			return nil, errorf("unsupported", p.cur().line, "a tuple subscript")
		}
		if !p.isOp(":") && !p.isOp("]") {
			return nil, p.syntax("expected token ']', got %s", describe(p.cur()))
		}
	}
	p.next()
	if !isSlice {
		if parts[0] == nil {
			// Jinja2 reads x[] as x[()].
			parts[0] = &tupleExpr{}
		}
		return &getitemExpr{obj: obj, key: parts[0], line: line}, nil
	}
	return &sliceExpr{obj: obj, start: parts[0], stop: parts[1], step: parts[2], line: line}, nil
}

func (p *parser) parseArgs() ([]expr, []kwarg, error) {
	if err := p.expectOp("("); err != nil {
		return nil, nil, err
	}
	var args []expr
	var kwargs []kwarg
	for !p.isOp(")") {
		if len(args)+len(kwargs) > 0 {
			if err := p.expectOp(","); err != nil {
				return nil, nil, err
			}
			if p.isOp(")") {
				break
			}
		}
		if p.isOp("*") || p.isOp("**") {
			return nil, nil, errorf("unsupported", p.cur().line, "*args and **kwargs in a call")
		}
		if p.cur().kind == tName && p.toks[p.pos+1].kind == tOp && p.toks[p.pos+1].val == "=" {
			key := p.next().val
			p.next()
			v, err := p.parseExpr(true)
			if err != nil {
				return nil, nil, err
			}
			kwargs = append(kwargs, kwarg{key, v})
			continue
		}
		if len(kwargs) > 0 {
			return nil, nil, p.syntax("invalid syntax for function call expression")
		}
		v, err := p.parseExpr(true)
		if err != nil {
			return nil, nil, err
		}
		args = append(args, v)
	}
	p.next()
	return args, kwargs, nil
}

func (p *parser) parseCall(fn expr) (expr, error) {
	line := p.cur().line
	args, kwargs, err := p.parseArgs()
	if err != nil {
		return nil, err
	}
	return &callExpr{fn: fn, args: args, kwargs: kwargs, line: line}, nil
}

func (p *parser) parseFilterExpr(n expr) (expr, error) {
	for {
		switch {
		case p.isOp("|"):
			f, err := p.parseFilter(n)
			if err != nil {
				return nil, err
			}
			n = f
		case p.isName("is"):
			t, err := p.parseTest(n)
			if err != nil {
				return nil, err
			}
			n = t
		case p.isOp("("):
			c, err := p.parseCall(n)
			if err != nil {
				return nil, err
			}
			n = c
		default:
			return n, nil
		}
	}
}

func (p *parser) parseFilter(arg expr) (*filterExpr, error) {
	p.next() // "|"
	return p.parseFilterName(arg)
}

func (p *parser) parseFilterName(arg expr) (*filterExpr, error) {
	t := p.next()
	if t.kind != tName {
		return nil, errorf("TemplateSyntaxError", t.line, "expected token 'name', got %s", describe(t))
	}
	name := t.val
	for p.isOp(".") {
		p.next()
		name += "." + p.next().val
	}
	f := &filterExpr{arg: arg, name: name, line: t.line}
	if p.isOp("(") {
		var err error
		if f.args, f.kwargs, err = p.parseArgs(); err != nil {
			return nil, err
		}
	}
	if _, ok := filters[name]; !ok {
		if knownJinjaFilters[name] {
			return nil, errorf("unsupported", t.line, "the filter '%s'", name)
		}
		return nil, errorf("TemplateAssertionError", t.line, "No filter named '%s'.", name)
	}
	return f, nil
}

func (p *parser) parseTest(arg expr) (expr, error) {
	p.next() // "is"
	te := &testExpr{arg: arg, line: p.cur().line}
	if p.isName("not") {
		p.next()
		te.negate = true
	}
	t := p.next()
	if t.kind != tName {
		return nil, errorf("TemplateSyntaxError", t.line, "expected token 'name', got %s", describe(t))
	}
	te.name = t.val
	for p.isOp(".") {
		p.next()
		te.name += "." + p.next().val
	}
	c := p.cur()
	switch {
	case p.isOp("("):
		var err error
		if te.args, te.kwargs, err = p.parseArgs(); err != nil {
			return nil, err
		}
	case c.kind == tName && c.val != "else" && c.val != "or" && c.val != "and",
		c.kind == tString, c.kind == tInt, c.kind == tFloat, p.isOp("["), p.isOp("{"):
		if c.kind == tName && c.val == "is" {
			return nil, p.syntax("You cannot chain multiple tests with is")
		}
		a, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		if a, err = p.parsePostfix(a); err != nil {
			return nil, err
		}
		te.args = []expr{a}
	}
	if _, ok := tests[te.name]; !ok {
		if knownJinjaTests[te.name] {
			return nil, errorf("unsupported", t.line, "the test '%s'", te.name)
		}
		return nil, errorf("TemplateAssertionError", t.line, "No test named '%s'.", te.name)
	}
	return te, nil
}

// intLiteral is the lexer's int(value.replace("_", ""), 0), which has
// Python's limit on a decimal int's digits.
func (p *parser) intLiteral(t token) (*big.Int, error) {
	digits := strings.ReplaceAll(t.val, "_", "")
	low := strings.ToLower(digits)
	if !strings.HasPrefix(low, "0x") && !strings.HasPrefix(low, "0o") && !strings.HasPrefix(low, "0b") && len(digits) > maxStrDigits {
		return nil, errorf("ValueError", t.line, "Exceeds the limit (%d digits) for integer string conversion: value has %d digits; use sys.set_int_max_str_digits() to increase the limit", maxStrDigits, len(digits))
	}
	v, ok := new(big.Int).SetString(t.val, 0)
	if !ok {
		return nil, p.syntax("bad integer %s", t.val)
	}
	return v, nil
}
