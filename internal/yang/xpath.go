package yang

import (
	"errors"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openconfig/goyang/pkg/yang"
)

// This file evaluates the XPath 1.0 expressions of when statements (RFC
// 7950 7.21.5, 10) over a validated record. It supports the subset YANG
// modules commonly use, and evaluates to unknown, never to true or false,
// whatever it can't decide:
//
//   - relative location paths of child names, "." and ".." (a prefix on a
//     name is ignored, as gottp's data has none), and current() followed
//     by such a path;
//   - string and number literals, "(...)", "and", "or", "=", "!=", "<",
//     "<=", ">" and ">=";
//   - not(), true(), false(), boolean(), count(), string(), number(),
//     string-length(), contains(), starts-with(), current(),
//     derived-from() and derived-from-or-self().
//
// Anything else (absolute paths, predicates, wildcards, axes, arithmetic,
// "|", other functions) makes the expression unsupported, so it is always
// unknown. Evaluating a path that leaves the record (".." above it), that
// names a node the schema doesn't have here, or that reaches a node the
// record doesn't hold (which another group, input or processing step may
// provide, or a default supply) is unknown, as is the string value of a node whose JSON
// value is not its canonical XPath string (identityref, decimal64, bits,
// binary, leafref, instance-identifier, a union with a non-string member,
// containers and lists).
//
// The verdicts it decides agree with yangson's, which departs from XPath
// 1.0 in its comparisons (it compares Python values: a node-set with a
// boolean or number compares each node's value with it, a string never
// equals a number, and strings convert to numbers as Python's float()
// does). Where the two would disagree, gottp is unknown: a node-set
// compared with a boolean, "=" and "!=" between a number and a node that
// is not an integer leaf (unless the node's string is not a number at
// all), "=" and "!=" between values of different types, "<" and the like
// with a string that is not plainly a number, the boolean of NaN, and the
// string value of the dummy node. A node-set larger than maxWhenNodes is
// unknown too, which keeps a when that reaches a long list of sibling
// entries from making validation quadratic.

// tri is a three-valued truth value: what a condition gottp can't decide
// evaluates to is unknown.
type tri uint8

const (
	triUnknown tri = iota
	triFalse
	triTrue
)

func triOf(b bool) tri {
	if b {
		return triTrue
	}
	return triFalse
}

func (a tri) and(b tri) tri {
	switch {
	case a == triFalse || b == triFalse:
		return triFalse
	case a == triTrue && b == triTrue:
		return triTrue
	}
	return triUnknown
}

func (a tri) or(b tri) tri {
	switch {
	case a == triTrue || b == triTrue:
		return triTrue
	case a == triFalse && b == triFalse:
		return triFalse
	}
	return triUnknown
}

func (a tri) not() tri {
	switch a {
	case triTrue:
		return triFalse
	case triFalse:
		return triTrue
	}
	return triUnknown
}

// xnode is a node of the data tree an expression navigates: a record, a
// container or list entry inside one, or a leaf or leaf-list value. parent
// is nil above the validated record, where the tree is not known.
type xnode struct {
	value  interface{}
	entry  *yang.Entry
	parent *xnode
	// dummy is the node a when on a data node is evaluated at: it stands
	// for the node, with no value and no children (RFC 7950 7.21.5).
	dummy bool
}

type xkind uint8

const (
	xUnknown xkind = iota
	xNodes
	xString
	xNumber
	xBool
)

// xval is the value of an expression: a node-set, a string, a number or a
// boolean, or unknown.
type xval struct {
	kind  xkind
	nodes []*xnode
	s     string
	n     float64
	b     bool
}

var unknownVal = xval{}

// xctx is what an expression is evaluated with.
type xctx struct {
	node   *xnode    // the context node, which current() returns
	module yang.Node // where the expression is written, for its prefixes
	// dummy, when set, replaces the children named dummyName of its
	// parent's data node: of every node of the expression that holds the
	// same data (dummyData), whichever path reaches it.
	dummy     *xnode
	dummyName string
	dummyData uintptr
	// nodes counts the nodes the evaluation has made, against
	// maxWhenNodes.
	nodes int
	// complete is set when the data tree is a whole instance
	// (validate_yangson's port), so an absent node is known to be absent
	// unless yangson would supply it as a default.
	complete *Validator
}

// maxWhenNodes is the most nodes the evaluation of a when may visit;
// beyond it the expression is unknown.
const maxWhenNodes = 256

// setDummy makes d, a dummy node standing for the child name of
// d.parent, the expression's context node.
func (c *xctx) setDummy(d *xnode, name string) {
	c.dummy, c.dummyName, c.node = d, name, d
	c.dummyData = dataIdentity(d.parent.value)
}

// dataIdentity identifies the data node a container or list entry's JSON
// object is, 0 for any other value.
func dataIdentity(v interface{}) uintptr {
	if m, ok := v.(map[string]interface{}); ok && m != nil {
		return reflect.ValueOf(m).Pointer()
	}
	return 0
}

// isDummyParent reports whether n is the data node the dummy's parent
// stands for.
func (c *xctx) isDummyParent(n *xnode) bool {
	if n == c.dummy.parent {
		return true
	}
	return c.dummyData != 0 && dataIdentity(n.value) == c.dummyData
}

type xexpr interface {
	eval(c *xctx) xval
}

// evalBool evaluates e as a when condition.
func evalBool(e xexpr, c *xctx) tri {
	return toBool(e.eval(c))
}

var errUnsupported = errors.New("unsupported XPath")

// parseXPath parses a when expression, or returns errUnsupported.
func parseXPath(s string) (xexpr, error) {
	toks, err := lexXPath(s)
	if err != nil {
		return nil, err
	}
	p := &xparser{toks: toks}
	e, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, errUnsupported
	}
	return e, nil
}

type xtokKind uint8

const (
	tName xtokKind = iota // a name or QName, also "and" and "or"
	tLiteral
	tNumber
	tOp // an operator or punctuation: / ( ) , = != < <= > >= . ..
)

type xtok struct {
	kind xtokKind
	s    string
	n    float64
}

// lexXPath splits s into tokens, failing on anything the subset doesn't
// support.
func lexXPath(s string) ([]xtok, error) {
	var toks []xtok
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '\'' || c == '"':
			j := strings.IndexByte(s[i+1:], c)
			if j < 0 {
				return nil, errUnsupported
			}
			toks = append(toks, xtok{kind: tLiteral, s: s[i+1 : i+1+j]})
			i += j + 2
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.') {
				j++
			}
			n, err := strconv.ParseFloat(s[i:j], 64)
			if err != nil {
				return nil, errUnsupported
			}
			toks = append(toks, xtok{kind: tNumber, n: n})
			i = j
		case c == '.':
			if i+1 < len(s) && s[i+1] == '.' {
				toks = append(toks, xtok{kind: tOp, s: ".."})
				i += 2
			} else {
				toks = append(toks, xtok{kind: tOp, s: "."})
				i++
			}
		case c == '/':
			if i+1 < len(s) && s[i+1] == '/' {
				return nil, errUnsupported
			}
			toks = append(toks, xtok{kind: tOp, s: "/"})
			i++
		case c == '(' || c == ')' || c == ',' || c == '=':
			toks = append(toks, xtok{kind: tOp, s: string(c)})
			i++
		case c == '!' || c == '<' || c == '>':
			if i+1 < len(s) && s[i+1] == '=' {
				toks = append(toks, xtok{kind: tOp, s: s[i : i+2]})
				i += 2
			} else if c == '!' {
				return nil, errUnsupported
			} else {
				toks = append(toks, xtok{kind: tOp, s: string(c)})
				i++
			}
		case isNameStart(rune(c)) || c >= 0x80:
			j := scanNCName(s, i)
			if j == i {
				return nil, errUnsupported
			}
			// A QName: prefix:local (but not an axis, prefix::).
			if j+1 < len(s) && s[j] == ':' && s[j+1] != ':' {
				k := scanNCName(s, j+1)
				if k == j+1 {
					return nil, errUnsupported
				}
				j = k
			}
			toks = append(toks, xtok{kind: tName, s: s[i:j]})
			i = j
		default:
			// [ ] @ * | + - $ :: and the rest are not in the subset.
			return nil, errUnsupported
		}
	}
	return toks, nil
}

func isNameStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

// scanNCName returns the end of the NCName at s[i:], i when there is none.
func scanNCName(s string, i int) int {
	j := i
	for j < len(s) {
		r := rune(s[j])
		size := 1
		if r >= 0x80 {
			r, size = utf8.DecodeRuneInString(s[j:])
		}
		if j == i && !isNameStart(r) {
			break
		}
		if !(isNameStart(r) || unicode.IsDigit(r) || r == '-' || r == '.') {
			break
		}
		j += size
	}
	return j
}

type xparser struct {
	toks []xtok
	pos  int
}

func (p *xparser) peek() *xtok {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

func (p *xparser) isOp(s string) bool {
	t := p.peek()
	return t != nil && t.kind == tOp && t.s == s
}

func (p *xparser) isName(s string) bool {
	t := p.peek()
	return t != nil && t.kind == tName && t.s == s
}

func (p *xparser) parseOr() (xexpr, error) {
	l, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.isName("or") {
		p.pos++
		r, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		l = &xLogic{or: true, l: l, r: r}
	}
	return l, nil
}

func (p *xparser) parseAnd() (xexpr, error) {
	l, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.isName("and") {
		p.pos++
		r, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		l = &xLogic{l: l, r: r}
	}
	return l, nil
}

func (p *xparser) parseEquality() (xexpr, error) {
	l, err := p.parseRelational()
	if err != nil {
		return nil, err
	}
	for p.isOp("=") || p.isOp("!=") {
		op := p.peek().s
		p.pos++
		r, err := p.parseRelational()
		if err != nil {
			return nil, err
		}
		l = &xCompare{op: op, l: l, r: r}
	}
	return l, nil
}

func (p *xparser) parseRelational() (xexpr, error) {
	l, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for p.isOp("<") || p.isOp("<=") || p.isOp(">") || p.isOp(">=") {
		op := p.peek().s
		p.pos++
		r, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		l = &xCompare{op: op, l: l, r: r}
	}
	return l, nil
}

// xfuncArity is the functions of the subset and their numbers of
// arguments: min and max.
var xfuncArity = map[string][2]int{
	"not": {1, 1}, "true": {0, 0}, "false": {0, 0}, "boolean": {1, 1},
	"count": {1, 1}, "string": {0, 1}, "number": {0, 1}, "string-length": {0, 1},
	"contains": {2, 2}, "starts-with": {2, 2}, "current": {0, 0},
	"derived-from": {2, 2}, "derived-from-or-self": {2, 2},
}

func (p *xparser) parsePrimary() (xexpr, error) {
	t := p.peek()
	if t == nil {
		return nil, errUnsupported
	}
	switch {
	case t.kind == tLiteral:
		p.pos++
		return &xConst{v: xval{kind: xString, s: t.s}}, nil
	case t.kind == tNumber:
		p.pos++
		return &xConst{v: xval{kind: xNumber, n: t.n}}, nil
	case t.kind == tOp && t.s == "(":
		p.pos++
		e, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if !p.isOp(")") {
			return nil, errUnsupported
		}
		p.pos++
		if p.isOp("/") {
			return nil, errUnsupported
		}
		return e, nil
	case t.kind == tName && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == tOp && p.toks[p.pos+1].s == "(":
		name := t.s
		arity, ok := xfuncArity[name]
		if !ok {
			return nil, errUnsupported
		}
		p.pos += 2
		var args []xexpr
		for !p.isOp(")") {
			if len(args) > 0 {
				if !p.isOp(",") {
					return nil, errUnsupported
				}
				p.pos++
			}
			a, err := p.parseOr()
			if err != nil {
				return nil, err
			}
			args = append(args, a)
		}
		p.pos++
		if len(args) < arity[0] || len(args) > arity[1] {
			return nil, errUnsupported
		}
		f := &xFunc{name: name, args: args}
		if p.isOp("/") {
			if name != "current" {
				return nil, errUnsupported
			}
			p.pos++
			steps, err := p.parseSteps()
			if err != nil {
				return nil, err
			}
			return &xPath{start: f, steps: steps}, nil
		}
		return f, nil
	case t.kind == tName || t.kind == tOp && (t.s == "." || t.s == ".."):
		steps, err := p.parseSteps()
		if err != nil {
			return nil, err
		}
		return &xPath{steps: steps}, nil
	}
	// An absolute path ("/..."), and anything else.
	return nil, errUnsupported
}

// parseSteps parses a relative location path: steps of names, "." and
// "..", separated by "/".
func (p *xparser) parseSteps() ([]string, error) {
	var steps []string
	for {
		t := p.peek()
		if t == nil || !(t.kind == tName || t.kind == tOp && (t.s == "." || t.s == "..")) {
			return nil, errUnsupported
		}
		// A name followed by "(" is a node type test or a function, which
		// a step can't be in the subset.
		if t.kind == tName && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == tOp && p.toks[p.pos+1].s == "(" {
			return nil, errUnsupported
		}
		steps = append(steps, t.s)
		p.pos++
		if !p.isOp("/") {
			return steps, nil
		}
		p.pos++
	}
}

type xConst struct{ v xval }

func (e *xConst) eval(*xctx) xval { return e.v }

type xLogic struct {
	or   bool
	l, r xexpr
}

func (e *xLogic) eval(c *xctx) xval {
	l := evalBool(e.l, c)
	if e.or && l == triTrue || !e.or && l == triFalse {
		return boolVal(l == triTrue)
	}
	r := evalBool(e.r, c)
	var t tri
	if e.or {
		t = l.or(r)
	} else {
		t = l.and(r)
	}
	return triVal(t)
}

func boolVal(b bool) xval { return xval{kind: xBool, b: b} }

func triVal(t tri) xval {
	if t == triUnknown {
		return unknownVal
	}
	return boolVal(t == triTrue)
}

type xPath struct {
	start xexpr // nil: the context node
	steps []string
}

func (e *xPath) eval(c *xctx) xval {
	// The steps' node lists live in two buffers, swapped at each step;
	// the result is copied out of them.
	var bufA, bufB [4]*xnode
	nodes := append(bufA[:0], c.node)
	next := bufB[:0]
	if e.start != nil {
		v := e.start.eval(c)
		if v.kind != xNodes {
			return unknownVal
		}
		nodes = v.nodes
	}
	for _, step := range e.steps {
		next = next[:0]
		switch step {
		case ".":
			next = append(next, nodes...)
		case "..":
			var seen map[*xnode]bool // for many nodes; else a scan of next
			if len(nodes) > 16 {
				seen = make(map[*xnode]bool, len(nodes))
			}
			for _, n := range nodes {
				if n.parent == nil {
					return unknownVal
				}
				dup := seen[n.parent]
				for i := 0; seen == nil && i < len(next) && !dup; i++ {
					dup = next[i] == n.parent
				}
				if !dup {
					next = append(next, n.parent)
					if seen != nil {
						seen[n.parent] = true
					}
				}
			}
		default:
			_, name, ok := strings.Cut(step, ":")
			if !ok {
				name = step
			}
			for _, n := range nodes {
				var known bool
				if next, known = c.children(n, name, next); !known {
					return unknownVal
				}
			}
		}
		nodes, next = next, nodes
	}
	return xval{kind: xNodes, nodes: append([]*xnode(nil), nodes...)}
}

// children appends n's children called name to kids. known is false
// when they are not known: n is not in the schema, the schema has no data
// node name under it, or the record doesn't hold the node.
func (c *xctx) children(n *xnode, name string, kids []*xnode) ([]*xnode, bool) {
	if c.dummy != nil && name == c.dummyName && c.isDummyParent(n) {
		return append(kids, c.dummy), true
	}
	if n.dummy {
		// The dummy has no children (RFC 7950 7.21.5); yangson's dummy
		// is a value, not an object, so this is left unknown.
		return kids, false
	}
	m, ok := n.value.(map[string]interface{})
	if !ok {
		if n.entry != nil && n.entry.Dir == nil {
			return kids, true // a leaf has no children
		}
		return kids, false
	}
	child, ok := lookupChild(n.entry, name)
	if !ok {
		return kids, false
	}
	v, present := m[name]
	if !present && c.complete != nil && !c.complete.mayDefault(child) {
		return kids, true
	}
	if !present {
		// An absent node is not known to be absent: another group, input
		// or processing step may provide it, a leaf may have a default
		// (yangson evaluates with it), and a non-presence container
		// exists whenever its parent does.
		return kids, false
	}
	l, isList := v.([]interface{})
	if !isList {
		l = []interface{}{v}
	}
	if c.nodes += len(l); c.nodes > maxWhenNodes {
		return kids, false
	}
	made := make([]xnode, len(l))
	for i, item := range l {
		made[i] = xnode{value: item, entry: child, parent: n}
		kids = append(kids, &made[i])
	}
	return kids, true
}

type xCompare struct {
	op   string
	l, r xexpr
}

func (e *xCompare) eval(c *xctx) xval {
	return triVal(compareVals(e.op, e.l.eval(c), e.r.eval(c)))
}

// compareVals compares a and b as XPath 1.0 does (section 3.4): a node-set
// compares true when any of its nodes does. Where yangson compares
// otherwise, it is unknown (see the top of the file).
func compareVals(op string, a, b xval) tri {
	if a.kind == xUnknown || b.kind == xUnknown {
		return triUnknown
	}
	if a.kind != xNodes && b.kind == xNodes {
		return compareVals(flipOp(op), b, a)
	}
	if a.kind != xNodes {
		return compareAtoms(op, a, b)
	}
	if b.kind == xBool {
		// XPath compares the node-set's boolean, yangson each node's
		// value.
		return triUnknown
	}
	result := triFalse
	for _, n := range a.nodes {
		var t tri
		if b.kind == xNodes {
			t = triFalse
			for _, m := range b.nodes {
				u := compareNodes(op, n, m)
				if u == triTrue {
					return triTrue
				}
				if u == triUnknown {
					t = triUnknown
				}
			}
		} else {
			t = compareNode(op, n, b)
		}
		if t == triTrue {
			return triTrue
		}
		if t == triUnknown {
			result = triUnknown
		}
	}
	return result
}

// compareNodes compares two nodes: by their string values for "=" and
// "!=", by their numbers for the others.
func compareNodes(op string, n, m *xnode) tri {
	if op == "=" || op == "!=" {
		s, ok1 := stringValue(n)
		t, ok2 := stringValue(m)
		if !ok1 || !ok2 {
			return triUnknown
		}
		return triOf((s == t) == (op == "="))
	}
	x, ok1 := nodeNumber(n)
	y, ok2 := nodeNumber(m)
	if !ok1 || !ok2 {
		return triUnknown
	}
	return compareNumbers(op, x, y)
}

// compareNode compares node n with b, a string or a number.
func compareNode(op string, n *xnode, b xval) tri {
	if op == "=" || op == "!=" {
		if b.kind == xString {
			s, ok := stringValue(n)
			if !ok {
				return triUnknown
			}
			return triOf((s == b.s) == (op == "="))
		}
		// A number: yangson compares an integer leaf's number with it,
		// and finds any other value unequal, where XPath compares the
		// number of its string. They agree for an integer leaf, and for a
		// string that is no number.
		if isIntegerLeaf(n) {
			x, ok := nodeNumber(n)
			if !ok {
				return triUnknown
			}
			return triOf((x == b.n) == (op == "="))
		}
		s, ok := stringValue(n)
		if !ok || isBoolLeaf(n) || !math.IsNaN(parseXPathNumber(s)) || maybePythonFloat(s) {
			return triUnknown
		}
		return triOf(op == "!=")
	}
	x, ok := nodeNumber(n)
	if !ok {
		return triUnknown
	}
	y, ok := atomNumber(b)
	if !ok {
		return triUnknown
	}
	return compareNumbers(op, x, y)
}

// nodeNumber is n's number, when XPath's number() and Python's float() of
// its value agree on it: an integer leaf's, or a string leaf's that is
// plainly a number.
func nodeNumber(n *xnode) (float64, bool) {
	if isBoolLeaf(n) {
		return 0, false // float(True) is 1 in yangson, NaN in XPath
	}
	s, ok := stringValue(n)
	if !ok {
		return 0, false
	}
	return plainNumber(s)
}

// atomNumber is a string, number or boolean's number, when XPath and
// Python agree on it.
func atomNumber(v xval) (float64, bool) {
	switch v.kind {
	case xNumber:
		return v.n, true
	case xBool:
		return toNumber(v), true
	case xString:
		return plainNumber(v.s)
	}
	return 0, false
}

// plainNumber is s's number when s is plainly one (XPath's Number
// syntax), which Python's float() reads the same; not otherwise, as
// Python reads "inf", "1e3", "+1" and more that XPath makes NaN.
func plainNumber(s string) (float64, bool) {
	n := parseXPathNumber(s)
	return n, !math.IsNaN(n)
}

// maybePythonFloat reports whether Python's float() may read s, which
// XPath doesn't read as a number: it has a digit, or names infinity or
// NaN.
func maybePythonFloat(s string) bool {
	l := strings.ToLower(s)
	return strings.ContainsAny(s, "0123456789") || strings.Contains(l, "inf") || strings.Contains(l, "nan")
}

func isIntegerLeaf(n *xnode) bool {
	if n.dummy || n.entry == nil || n.entry.Type == nil {
		return false
	}
	switch n.entry.Type.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		return true
	}
	return false
}

func isBoolLeaf(n *xnode) bool {
	return !n.dummy && n.entry != nil && n.entry.Type != nil && n.entry.Type.Kind == yang.Ybool
}

func compareNumbers(op string, x, y float64) tri {
	switch op {
	case "=":
		return triOf(x == y)
	case "!=":
		return triOf(x != y)
	case "<":
		return triOf(x < y)
	case "<=":
		return triOf(x <= y)
	case ">":
		return triOf(x > y)
	}
	return triOf(x >= y)
}

func flipOp(op string) string {
	switch op {
	case "<":
		return ">"
	case "<=":
		return ">="
	case ">":
		return "<"
	case ">=":
		return "<="
	}
	return op
}

// compareAtoms compares two values that are not node-sets. yangson
// compares them as Python values: values of different types are unequal
// (but true equals 1), and strings compare as strings with "<" and the
// like; those comparisons are unknown.
func compareAtoms(op string, a, b xval) tri {
	if op == "=" || op == "!=" {
		if a.kind != b.kind {
			return triUnknown
		}
		var eq bool
		switch a.kind {
		case xBool:
			eq = a.b == b.b
		case xNumber:
			return compareNumbers(op, a.n, b.n)
		default:
			eq = a.s == b.s
		}
		return triOf(eq == (op == "="))
	}
	if a.kind == xString || b.kind == xString {
		return triUnknown
	}
	return compareNumbers(op, toNumber(a), toNumber(b))
}

func toBool(v xval) tri {
	switch v.kind {
	case xBool:
		return triOf(v.b)
	case xNodes:
		return triOf(len(v.nodes) > 0)
	case xString:
		return triOf(v.s != "")
	case xNumber:
		if math.IsNaN(v.n) {
			return triUnknown // NaN is true in Python
		}
		return triOf(v.n != 0)
	}
	return triUnknown
}

// toString is XPath's string(): of a node-set, the string value of its
// first node. ok is false when that is not known.
func toString(v xval) (string, bool) {
	switch v.kind {
	case xString:
		return v.s, true
	case xNumber:
		// Python writes a fraction below 1e-4 with an exponent.
		if v.n != math.Trunc(v.n) && math.Abs(v.n) < 1e-4 {
			return "", false
		}
		return formatXPathNumber(v.n), true
	case xBool:
		if v.b {
			return "true", true
		}
		return "false", true
	case xNodes:
		if len(v.nodes) == 0 {
			return "", true
		}
		return stringValue(v.nodes[0])
	}
	return "", false
}

// toNumber is XPath's number(); NaN when it is not a number or not known
// (a comparison with NaN is false, so an unknown value never compares
// true; the callers check for unknown first where false would matter).
func toNumber(v xval) float64 {
	switch v.kind {
	case xNumber:
		return v.n
	case xBool:
		if v.b {
			return 1
		}
		return 0
	}
	s, ok := toString(v)
	if !ok {
		return math.NaN()
	}
	return parseXPathNumber(s)
}

var xpathNumberRe = regexp.MustCompile(`^\s*-?([0-9]+(\.[0-9]*)?|\.[0-9]+)\s*$`)

func parseXPathNumber(s string) float64 {
	if !xpathNumberRe.MatchString(s) {
		return math.NaN()
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return math.NaN()
	}
	return n
}

func formatXPathNumber(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	case n == math.Trunc(n) && math.Abs(n) < 1e18:
		return strconv.FormatInt(int64(n), 10)
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

// stringValue is the XPath string value of n: a leaf's value in its
// canonical form. ok is false when that is not known from the JSON value.
func stringValue(n *xnode) (string, bool) {
	if n.dummy {
		// RFC 7950 7.21.5's dummy has no value; yangson's is a value
		// that is not "".
		return "", false
	}
	if n.entry == nil || n.entry.Type == nil {
		return "", false
	}
	return canonicalString(n.value, n.entry.Type)
}

// canonicalString is value's canonical string for a leaf of type t, when
// gottp can tell it from the JSON value.
func canonicalString(value interface{}, t *yang.YangType) (string, bool) {
	switch t.Kind {
	case yang.Ystring, yang.Yenum:
		s, ok := value.(string)
		return s, ok
	case yang.Ybool:
		b, ok := value.(bool)
		if !ok {
			return "", false
		}
		return strconv.FormatBool(b), true
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		if r := exactInt(value); r != nil {
			return r.Num().String(), true
		}
		if f, ok := value.(float64); ok && isWhole(f) {
			return strconv.FormatFloat(f, 'f', -1, 64), true
		}
		return "", false
	case yang.Yempty:
		return "", value == nil
	case yang.Yunion:
		s, ok := value.(string)
		if !ok {
			return "", false
		}
		for _, m := range t.Type {
			if m.Kind != yang.Ystring && m.Kind != yang.Yenum {
				return "", false
			}
		}
		return s, true
	}
	return "", false
}

type xFunc struct {
	name string
	args []xexpr
}

func (e *xFunc) eval(c *xctx) xval {
	arg := func(i int) xval { return e.args[i].eval(c) }
	// self is the argument of a function that defaults to the context
	// node.
	self := func() xval {
		if len(e.args) == 0 {
			return xval{kind: xNodes, nodes: []*xnode{c.node}}
		}
		return arg(0)
	}
	switch e.name {
	case "true":
		return boolVal(true)
	case "false":
		return boolVal(false)
	case "not":
		return triVal(toBool(arg(0)).not())
	case "boolean":
		return triVal(toBool(arg(0)))
	case "current":
		return xval{kind: xNodes, nodes: []*xnode{c.node}}
	case "count":
		v := arg(0)
		if v.kind != xNodes {
			return unknownVal
		}
		return xval{kind: xNumber, n: float64(len(v.nodes))}
	case "string":
		s, ok := toString(self())
		if !ok {
			return unknownVal
		}
		return xval{kind: xString, s: s}
	case "number":
		v := self()
		var n float64
		ok := true
		switch v.kind {
		case xUnknown:
			ok = false
		case xNodes:
			// yangson's is Python's float() of the first node's value.
			if len(v.nodes) == 0 {
				n = math.NaN()
			} else {
				n, ok = nodeNumber(v.nodes[0])
			}
		default:
			n, ok = atomNumber(v)
		}
		if !ok {
			return unknownVal
		}
		return xval{kind: xNumber, n: n}
	case "string-length":
		s, ok := toString(self())
		if !ok {
			return unknownVal
		}
		return xval{kind: xNumber, n: float64(len([]rune(s)))}
	case "contains", "starts-with":
		a, ok1 := toString(arg(0))
		b, ok2 := toString(arg(1))
		if !ok1 || !ok2 {
			return unknownVal
		}
		if e.name == "contains" {
			return boolVal(strings.Contains(a, b))
		}
		return boolVal(strings.HasPrefix(a, b))
	case "derived-from", "derived-from-or-self":
		return triVal(derivedFrom(c, arg(0), arg(1), e.name == "derived-from-or-self"))
	}
	return unknownVal
}

// derivedFrom is RFC 7950 10.4.1-2: whether any node of nodes is an
// identityref whose identity is derived from the identity ident names
// (or is it, with orSelf). ident's prefix is the expression's module's.
func derivedFrom(c *xctx, nodes, ident xval, orSelf bool) tri {
	if nodes.kind != xNodes {
		return triUnknown
	}
	name, ok := toString(ident)
	if !ok || c.module == nil {
		return triUnknown
	}
	prefix, local, qualified := strings.Cut(name, ":")
	if !qualified {
		prefix, local = "", name
	}
	mod := yang.FindModuleByPrefix(c.module, prefix)
	if mod == nil {
		return triUnknown
	}
	base := findIdentity(mod, local)
	if base == nil {
		return triUnknown
	}
	baseMod := identityModule(base)
	result := triFalse
	for _, n := range nodes.nodes {
		id, ok := nodeIdentity(n)
		if !ok {
			result = triUnknown
			continue
		}
		if orSelf && id.name == base.Name && id.module == baseMod {
			return triTrue
		}
		for _, d := range base.Values {
			if d.Name == id.name && identityModule(d) == id.module {
				return triTrue
			}
		}
	}
	return result
}

type identityName struct{ module, name string }

// nodeIdentity is the identity an identityref node's JSON value names (RFC
// 7951 6.8: "module:identity", the module left out when it is the leaf's).
func nodeIdentity(n *xnode) (identityName, bool) {
	if n.dummy || n.entry == nil || n.entry.Type == nil || n.entry.Type.Kind != yang.Yidentityref {
		return identityName{}, false
	}
	s, ok := n.value.(string)
	if !ok {
		return identityName{}, false
	}
	mod, name, qualified := strings.Cut(s, ":")
	if !qualified {
		m, err := n.entry.InstantiatingModule()
		if err != nil || m == "" {
			return identityName{}, false
		}
		mod, name = m, s
	}
	// The value must be a valid identity of the leaf (else its type check
	// fails and the comparison is not known).
	if !identityrefAccepts(mod+":"+name, n.entry.Type.IdentityBase, n.entry) {
		return identityName{}, false
	}
	return identityName{module: mod, name: name}, true
}

// findIdentity finds the identity name of mod (a module or submodule), in
// the module or any of its submodules.
func findIdentity(mod *yang.Module, name string) *yang.Identity {
	if mod.Kind() == "submodule" && mod.BelongsTo != nil && mod.Modules != nil {
		if parent := mod.Modules.Modules[mod.BelongsTo.Name]; parent != nil {
			mod = parent
		}
	}
	seen := map[*yang.Module]bool{}
	var find func(m *yang.Module) *yang.Identity
	find = func(m *yang.Module) *yang.Identity {
		if m == nil || seen[m] {
			return nil
		}
		seen[m] = true
		for _, id := range m.Identity {
			if id.Name == name {
				return id
			}
		}
		for _, inc := range m.Include {
			if inc != nil {
				if id := find(inc.Module); id != nil {
					return id
				}
			}
		}
		return nil
	}
	return find(mod)
}
