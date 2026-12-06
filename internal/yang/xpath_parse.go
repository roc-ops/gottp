package yang

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// The XPath parser is a port of yangson 1.6.7's XPathParser
// (xpathparser.py), character for character, so that gottp parses exactly
// the expressions yangson parses, into the same tree: the quirks of its
// grammar (a function call is a filter expression, "current()//a" is
// current() followed by an absolute path, "and", "or", "div" and "mod"
// are matched as plain strings, names are YANG identifiers) are kept.
// An expression yangson rejects is errInvalidXPath (yangson's DataModel
// raises when it loads it).

// errInvalidXPath is an expression yangson's parser rejects.
var errInvalidXPath = errors.New("invalid XPath")

// errUnsupported is kept for the callers that test for a parse failure.
var errUnsupported = errInvalidXPath

// xaxis is an XPath axis (yangson's Axis).
type xaxis uint8

const (
	axChild xaxis = iota
	axAncestor
	axAncestorOrSelf
	axAttribute
	axDescendant
	axDescendantOrSelf
	axFollowingSibling
	axParent
	axPrecedingSibling
	axSelf
)

var axisNames = map[string]xaxis{
	"ancestor": axAncestor, "ancestor_or_self": axAncestorOrSelf, "attribute": axAttribute,
	"child": axChild, "descendant": axDescendant, "descendant_or_self": axDescendantOrSelf,
	"following_sibling": axFollowingSibling, "parent": axParent,
	"preceding_sibling": axPrecedingSibling, "self": axSelf,
}

// xqname is a step's name test: a qualified name, "*" (any), or none
// (node(), ".", ".." and the step of "//").
type xqname struct {
	kind   uint8  // qnNone, qnAny or qnName
	name   string // the local name
	prefix string // the prefix as written, "" for none (the default namespace)
}

const (
	qnNone uint8 = iota
	qnAny
	qnName
)

// parseXPath parses an expression as yangson's when, must and unique
// statements do: the whole argument must be one expression.
func parseXPath(s string) (xexpr, error) {
	p := &xparser{in: s}
	e, err := p.parse()
	if err != nil {
		return nil, err
	}
	if !p.atEnd() {
		return nil, errInvalidXPath
	}
	return e, nil
}

// parseXPathPrefix parses an expression as yangson's leafref path is: what
// follows the expression is ignored.
func parseXPathPrefix(s string) (xexpr, error) {
	p := &xparser{in: s}
	return p.parse()
}

type xparser struct {
	in  string
	off int
	// depth bounds the recursion; yangson's would hit Python's limit.
	depth int
}

var (
	xIdentRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.\-]*`)
	xUfloatRe = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)`)
)

func (p *xparser) atEnd() bool { return p.off >= len(p.in) }

// peek is the next character; ok is false at the end (EndOfInput).
func (p *xparser) peek() (byte, bool) {
	if p.off < len(p.in) {
		return p.in[p.off], true
	}
	return 0, false
}

func (p *xparser) skipWS() bool {
	start := p.off
	for p.off < len(p.in) {
		switch p.in[p.off] {
		case ' ', '\n', '\t', '\r':
			p.off++
			continue
		}
		break
	}
	return p.off > start
}

func (p *xparser) advSkipWS() bool {
	p.off++
	return p.skipWS()
}

func (p *xparser) testString(s string) bool {
	if strings.HasPrefix(p.in[p.off:], s) {
		p.off += len(s)
		return true
	}
	return false
}

func (p *xparser) char(c byte) error {
	if n, ok := p.peek(); ok && n == c {
		p.off++
		return nil
	}
	return errInvalidXPath
}

func (p *xparser) yangIdentifier() (string, bool) {
	m := xIdentRe.FindString(p.in[p.off:])
	if m == "" {
		return "", false
	}
	p.off += len(m)
	return m, true
}

func (p *xparser) parse() (xexpr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 200 {
		return nil, errInvalidXPath
	}
	p.skipWS()
	return p.orExpr()
}

func (p *xparser) orExpr() (xexpr, error) {
	l, err := p.andExpr()
	if err != nil {
		return nil, err
	}
	for p.testString("or") {
		p.skipWS()
		r, err := p.andExpr()
		if err != nil {
			return nil, err
		}
		l = &xLogic{or: true, l: l, r: r}
	}
	return l, nil
}

func (p *xparser) andExpr() (xexpr, error) {
	l, err := p.equalityExpr()
	if err != nil {
		return nil, err
	}
	for p.testString("and") {
		p.skipWS()
		r, err := p.equalityExpr()
		if err != nil {
			return nil, err
		}
		l = &xLogic{l: l, r: r}
	}
	return l, nil
}

func (p *xparser) equalityExpr() (xexpr, error) {
	l, err := p.relationalExpr()
	if err != nil {
		return nil, err
	}
	for {
		next, ok := p.peek()
		if !ok {
			return l, nil
		}
		negate := false
		if next == '!' {
			p.off++
			negate = true
			if next, ok = p.peek(); !ok {
				return nil, errInvalidXPath
			}
		}
		if next != '=' {
			if negate {
				return nil, errInvalidXPath
			}
			return l, nil
		}
		p.advSkipWS()
		r, err := p.relationalExpr()
		if err != nil {
			return nil, err
		}
		op := "="
		if negate {
			op = "!="
		}
		l = &xCompare{op: op, l: l, r: r}
	}
}

func (p *xparser) relationalExpr() (xexpr, error) {
	l, err := p.additiveExpr()
	if err != nil {
		return nil, err
	}
	for {
		rel, ok := p.peek()
		if !ok || rel != '<' && rel != '>' {
			return l, nil
		}
		p.off++
		op := string(rel)
		if p.testString("=") {
			op += "="
		}
		p.skipWS()
		r, err := p.additiveExpr()
		if err != nil {
			return nil, err
		}
		l = &xCompare{op: op, l: l, r: r}
	}
}

func (p *xparser) additiveExpr() (xexpr, error) {
	l, err := p.multiplicativeExpr()
	if err != nil {
		return nil, err
	}
	for {
		pm, ok := p.peek()
		if !ok || pm != '+' && pm != '-' {
			return l, nil
		}
		p.advSkipWS()
		r, err := p.multiplicativeExpr()
		if err != nil {
			return nil, err
		}
		l = &xArith{op: pm, l: l, r: r}
	}
}

func (p *xparser) multiplicativeExpr() (xexpr, error) {
	l, err := p.unaryMinusExpr()
	if err != nil {
		return nil, err
	}
	for {
		var op byte
		switch {
		case p.testString("*"):
			op = '*'
		case p.testString("div"):
			op = '/'
		case p.testString("mod"):
			op = '%'
		default:
			return l, nil
		}
		p.skipWS()
		r, err := p.unaryMinusExpr()
		if err != nil {
			return nil, err
		}
		l = &xArith{op: op, l: l, r: r}
	}
}

func (p *xparser) unaryMinusExpr() (xexpr, error) {
	minus, negate := false, false
	for p.testString("-") {
		minus, negate = true, !negate
		p.skipWS()
	}
	e, err := p.unionExpr()
	if err != nil {
		return nil, err
	}
	if !minus {
		return e, nil
	}
	return &xNeg{e: e, negate: negate}, nil
}

func (p *xparser) unionExpr() (xexpr, error) {
	l, err := p.litNumPath()
	if err != nil {
		return nil, err
	}
	for p.testString("|") {
		p.skipWS()
		r, err := p.litNumPath()
		if err != nil {
			return nil, err
		}
		l = &xUnion{l: l, r: r}
	}
	return l, nil
}

func isNodeType(s string) bool {
	switch s {
	case "node", "comment", "processing-instruction", "text":
		return true
	}
	return false
}

func (p *xparser) litNumPath() (xexpr, error) {
	next, ok := p.peek()
	if !ok {
		return nil, errInvalidXPath
	}
	if next == '(' {
		p.advSkipWS()
		return p.pathExpr("", false)
	}
	if next == '\'' || next == '"' {
		p.off++
		end := strings.IndexByte(p.in[p.off:], next)
		if end < 0 {
			return nil, errInvalidXPath
		}
		v := p.in[p.off : p.off+end]
		p.off += end + 1
		p.skipWS()
		return &xConst{v: xval{kind: xString, s: v}}, nil
	}
	if next >= '0' && next <= '9' || next == '.' && p.off+1 < len(p.in) && p.in[p.off+1] >= '0' && p.in[p.off+1] <= '9' {
		m := xUfloatRe.FindString(p.in[p.off:])
		if m == "" {
			return nil, errInvalidXPath
		}
		p.off += len(m)
		n, err := strconv.ParseFloat(m, 64)
		if err != nil {
			return nil, errInvalidXPath
		}
		p.skipWS()
		return &xConst{v: xval{kind: xNumber, n: n}}, nil
	}
	start := p.off
	fname, ok := p.yangIdentifier()
	if !ok {
		return p.locationPath()
	}
	p.skipWS()
	if p.testString("(") && !isNodeType(fname) {
		p.skipWS()
		return p.pathExpr(fname, true)
	}
	p.off = start
	return p.locationPath()
}

func (p *xparser) pathExpr(fname string, isFunc bool) (xexpr, error) {
	f, err := p.filterExpr(fname, isFunc)
	if err != nil {
		return nil, err
	}
	if p.testString("/") {
		lp, err := p.locationPath()
		if err != nil {
			return nil, err
		}
		return &xPathExpr{filter: f, path: lp}, nil
	}
	return f, nil
}

func (p *xparser) filterExpr(fname string, isFunc bool) (xexpr, error) {
	var prim xexpr
	var err error
	if !isFunc {
		prim, err = p.orExpr()
	} else {
		prim, err = p.function(fname)
	}
	if err != nil {
		return nil, err
	}
	if err := p.char(')'); err != nil {
		return nil, err
	}
	p.skipWS()
	preds, err := p.predicates()
	if err != nil {
		return nil, err
	}
	return &xFilter{prim: prim, preds: preds}, nil
}

func (p *xparser) predicates() ([]xexpr, error) {
	var res []xexpr
	for p.testString("[") {
		p.skipWS()
		e, err := p.orExpr()
		if err != nil {
			return nil, err
		}
		res = append(res, e)
		if err := p.char(']'); err != nil {
			return nil, err
		}
		p.skipWS()
	}
	return res, nil
}

func (p *xparser) locationPath() (xexpr, error) {
	var l xexpr
	if p.testString("/") {
		p.skipWS()
		if p.atEnd() {
			return &xRoot{}, nil
		}
		s, err := p.step()
		if err != nil {
			return nil, err
		}
		l = &xLocPath{left: &xRoot{}, step: s}
	} else {
		s, err := p.step()
		if err != nil {
			return nil, err
		}
		l = s
	}
	for p.testString("/") {
		p.skipWS()
		s, err := p.step()
		if err != nil {
			return nil, err
		}
		l = &xLocPath{left: l, step: s}
	}
	return l, nil
}

func (p *xparser) step() (*xStep, error) {
	axis, qn, err := p.axisQName()
	if err != nil {
		return nil, err
	}
	preds, err := p.predicates()
	if err != nil {
		return nil, err
	}
	return &xStep{axis: axis, qn: qn, preds: preds}, nil
}

func (p *xparser) axisQName() (xaxis, xqname, error) {
	next, ok := p.peek()
	if !ok {
		return 0, xqname{}, errInvalidXPath
	}
	switch next {
	case '*':
		p.advSkipWS()
		return axChild, xqname{kind: qnAny}, nil
	case '/':
		p.skipWS()
		return axDescendantOrSelf, xqname{}, nil
	case '.':
		p.off++
		axis := axSelf
		if p.testString(".") {
			axis = axParent
		}
		p.skipWS()
		return axis, xqname{}, nil
	}
	yid, ok := p.yangIdentifier()
	if !ok {
		return 0, xqname{}, errInvalidXPath
	}
	ws := p.skipWS()
	next, ok = p.peek()
	if !ok {
		return axChild, xqname{kind: qnName, name: yid}, nil
	}
	if next == '(' {
		qn, err := p.nodeType(yid)
		return axChild, qn, err
	}
	if next == ':' {
		p.off++
		next, ok = p.peek()
		if !ok {
			return 0, xqname{}, errInvalidXPath
		}
		if next == ':' {
			p.advSkipWS()
			axis, known := axisNames[strings.ReplaceAll(yid, "-", "_")]
			if !known {
				return 0, xqname{}, errInvalidXPath
			}
			qn, err := p.qname()
			return axis, qn, err
		}
		if ws {
			return 0, xqname{}, errInvalidXPath
		}
		loc, ok := p.yangIdentifier()
		if !ok {
			return 0, xqname{}, errInvalidXPath
		}
		p.skipWS()
		return axChild, xqname{kind: qnName, name: loc, prefix: yid}, nil
	}
	return axChild, xqname{kind: qnName, name: yid}, nil
}

func (p *xparser) nodeType(typ string) (xqname, error) {
	if typ == "node" {
		p.advSkipWS()
		if err := p.char(')'); err != nil {
			return xqname{}, err
		}
		p.skipWS()
		return xqname{}, nil
	}
	return xqname{}, errInvalidXPath
}

func (p *xparser) qname() (xqname, error) {
	if p.testString("*") {
		p.skipWS()
		return xqname{kind: qnAny}, nil
	}
	ident, ok := p.yangIdentifier()
	if !ok {
		return xqname{}, errInvalidXPath
	}
	ws := p.skipWS()
	next, ok := p.peek()
	if !ok {
		return xqname{kind: qnName, name: ident}, nil
	}
	if next == '(' {
		return p.nodeType(ident)
	}
	var res xqname
	if !ws && p.testString(":") {
		loc, ok := p.yangIdentifier()
		if !ok {
			return xqname{}, errInvalidXPath
		}
		res = xqname{kind: qnName, name: loc, prefix: ident}
	} else {
		res = xqname{kind: qnName, name: ident}
	}
	p.skipWS()
	return res, nil
}

// function parses the arguments of function fname, as yangson's
// _func_NAME methods do ("-" and "_" are alike in the name).
func (p *xparser) function(fname string) (xexpr, error) {
	name := strings.ReplaceAll(fname, "_", "-")
	f := &xFunc{name: name}
	one := func() error {
		e, err := p.parse()
		if err != nil {
			return err
		}
		f.args = append(f.args, e)
		return nil
	}
	two := func() error {
		if err := one(); err != nil {
			return err
		}
		if err := p.char(','); err != nil {
			return err
		}
		p.skipWS()
		return one()
	}
	opt := func() error {
		if c, ok := p.peek(); ok && c == ')' {
			return nil
		} else if !ok {
			return errInvalidXPath
		}
		return one()
	}
	var err error
	switch name {
	case "bit-is-set", "contains", "derived-from", "derived-from-or-self", "re-match",
		"starts-with", "substring-after", "substring-before":
		err = two()
	case "boolean", "ceiling", "count", "deref", "enum-value", "floor", "not", "round", "sum":
		err = one()
	case "concat":
		if err = one(); err == nil {
			for err == nil && p.testString(",") {
				p.skipWS()
				err = one()
			}
			if err == nil && len(f.args) < 2 {
				err = errInvalidXPath
			}
		}
	case "current", "false", "last", "position", "true":
	case "local-name", "name", "normalize-space", "number", "string", "string-length":
		err = opt()
	case "substring":
		if err = two(); err == nil && p.testString(",") {
			p.skipWS()
			err = one()
		}
	case "translate":
		if err = two(); err == nil {
			if err = p.char(','); err == nil {
				p.skipWS()
				err = one()
			}
		}
	default:
		// id(), lang(), namespace-uri() are NotSupported, the rest
		// InvalidXPath: yangson rejects them all.
		err = errInvalidXPath
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// xpathPrefixes returns the prefixes of the names and of the identities
// (derived-from's literal argument) e names, for checking that they are
// declared.
func xpathPrefixes(e xexpr) []string {
	var out []string
	walkXPathSteps(e, func(x *xStep) {
		if x.qn.kind == qnName && x.qn.prefix != "" {
			out = append(out, x.qn.prefix)
		}
	})
	return out
}

// walkXPathSteps calls f with every step of e, those in predicates too.
func walkXPathSteps(e xexpr, f func(*xStep)) {
	var walk func(e xexpr)
	walk = func(e xexpr) {
		switch x := e.(type) {
		case *xLogic:
			walk(x.l)
			walk(x.r)
		case *xCompare:
			walk(x.l)
			walk(x.r)
		case *xArith:
			walk(x.l)
			walk(x.r)
		case *xUnion:
			walk(x.l)
			walk(x.r)
		case *xNeg:
			walk(x.e)
		case *xFilter:
			walk(x.prim)
			for _, p := range x.preds {
				walk(p)
			}
		case *xPathExpr:
			walk(x.filter)
			walk(x.path)
		case *xLocPath:
			walk(x.left)
			walk(x.step)
		case *xStep:
			f(x)
			for _, p := range x.preds {
				walk(p)
			}
		case *xFunc:
			for _, a := range x.args {
				walk(a)
			}
		}
	}
	walk(e)
}
