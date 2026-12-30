package yang

import (
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// This file evaluates the XPath 1.0 expressions of YANG (RFC 7950 10):
// when and must conditions, leafref and unique paths. The parser
// (xpath_parse.go) is a port of yangson's, and the evaluator follows
// yangson 1.6.7's (xpathast.py), in one of two modes:
//
//   - Over a record of a group's yang= path (conditions.go): the
//     evaluation is three-valued, and whatever gottp can't decide, or
//     where XPath 1.0 (RFC 7950) and yangson would disagree, is unknown,
//     never true or false. A node the record doesn't hold may exist after
//     all (another group, input or processing step may provide it, a
//     default may supply it), so reaching one is unknown, as is a path
//     that leaves the record (".." above it, an absolute path), and any
//     node-set gottp can't enumerate (a wildcard, a descendant or
//     ancestor axis). Where the two semantics differ: yangson compares
//     Python values (a node-set with a boolean or number compares each
//     node's value with it, a string never equals a number, strings
//     convert to numbers as Python's float() does), its predicates select
//     by number from the whole node-set, its "mod" and substring() follow
//     Python, and its node-sets are in the order of the instance's
//     members rather than in document order. Those are unknown, as is a
//     node-set larger than maxWhenNodes, which keeps a when that reaches
//     a long list of sibling entries from making validation quadratic.
//     In a must over a record that holds all its data (not incomplete,
//     and no other group or input writes into its node), an optional
//     leaf it doesn't hold, or a non-presence container of only such
//     leaves, is absent, an empty node-set (must_absent.go, #931); a when
//     still takes it as unknown. Over a record that is a whole document
//     (the yang package), absent nodes and absolute paths are decided
//     (xdoc.go). Whatever stays
//     unknown in a when or must is reported, never passed (#652).
//   - Over a whole instance (validate_yangson's port, xpath_ys.go): the
//     evaluation is yangson's, with its Python semantics and the defaults
//     it supplies lazily, and is unknown only where gottp can't tell what
//     yangson computes: yangson raises (a Python TypeError and the like),
//     a value whose string or number gottp doesn't derive, a node-set in
//     an order gottp's results don't keep (the members of an object are
//     in name order, yangson's in the order of the raw data) where the
//     order matters. The caller fails loudly then.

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

// xnode is a node of the data tree an expression navigates. Over a record
// it is a record, a container or list entry inside one, or a leaf or
// leaf-list value, and parent is nil above the record, where the tree is
// not known. Over an instance (yi set) it is an instance node, or the
// root.
type xnode struct {
	value  interface{}
	entry  *yang.Entry
	parent *xnode
	// name and index are the node's name under its parent and its index
	// in its list or leaf-list (-1 for none), set by children.
	name  string
	index int32
	// dummy is the node a when on a data node is evaluated at: it stands
	// for the node, with no value and no children (RFC 7950 7.21.5).
	dummy bool
	// yi is the instance node, sn its schema node (the dummy's too).
	yi *yinst
	sn *ysNode
	// root is set for the root of a whole document (xctx.doc): its
	// children are the top-level nodes of every module.
	root bool
}

type xkind uint8

const (
	xUnknown xkind = iota
	xNodes
	xString
	xNumber
	xBool
	// xInt is yangson's position(), a Python int where its other numbers
	// are floats.
	xInt
)

// xval is the value of an expression: a node-set, a string, a number or a
// boolean, or unknown.
type xval struct {
	kind  xkind
	nodes []*xnode
	s     string
	n     float64
	b     bool
	// unordered: the node-set's order is not known to be yangson's (and,
	// over a record, document order); an operation that reads its first
	// node, or selects by position, is unknown.
	unordered bool
	// truth is the truth value of an unknown value (kind xUnknown) that
	// is known only as a truth value: over a record, an "or" or "and"
	// whose deciding operand is not a boolean. mayNum is set when
	// yangson's value of it may be a number.
	truth  tri
	mayNum bool
}

var unknownVal = xval{}

// xctx is what an expression is evaluated with.
type xctx struct {
	node   *xnode // the context node
	origin *xnode // the node the evaluation started at, which current() returns
	// pos and size are the context position and size (in a predicate).
	pos, size int
	module    yang.Node // where the expression is written, for its prefixes
	// defNS is the module unprefixed names are in ("" not known).
	defNS string
	// dummy, when set, replaces the children named dummyName of its
	// parent's data node: of every node of the expression that holds the
	// same data (dummyData), whichever path reaches it. dummyData is the
	// address of dummy.parent's data, which dummy keeps alive as long as
	// the context, so no other data can take it.
	dummy     *xnode
	dummyName string
	dummyData uintptr
	// hide, over a record, names the fields of the record's data (by its
	// identity, hideData) that the output doesn't hold: path values put
	// back into the record (notePathValues, #956). They are read as not
	// there.
	hide     map[string]bool
	hideData uintptr
	// nodes counts the nodes the evaluation has made, against
	// maxWhenNodes (maxYsNodes over an instance).
	nodes *int
	// ys is set over a whole instance: yangson's semantics.
	ys *ysValidator
	// depth bounds the evaluations a lazy default nests (a when of a
	// default evaluated while evaluating another).
	depth int
	// eager: absent nodes get the defaults InstanceNode.add_defaults()
	// adds (a unique statement's).
	eager bool
	// inPred is set in a predicate.
	inPred bool
	// modules, over a record, caches entryModule (its "" is not known).
	modules map[*yang.Entry]string
	// free, when set, holds contexts for predicates to reuse.
	free *[]*xctx
	// doc is set over a record that is a whole document (xdoc.go).
	doc *xdoc
	// held is set when a must is evaluated over a record that holds all
	// its data: an optional leaf it doesn't hold is absent
	// (must_absent.go).
	held *xheld
}

// getCtx is a context for a predicate's evaluations, from c.free if it
// has one.
func (c *xctx) getCtx() *xctx {
	if c.free != nil {
		if f := *c.free; len(f) > 0 {
			*c.free = f[:len(f)-1]
			return f[len(f)-1]
		}
	}
	return new(xctx)
}

// putCtx gives back a context getCtx made, which no evaluation holds.
func (c *xctx) putCtx(pc *xctx) {
	if c.free != nil {
		*pc = xctx{}
		*c.free = append(*c.free, pc)
	}
}

// maxWhenNodes is the most nodes the evaluation of a when over a record may
// visit; beyond it the expression is unknown.
const maxWhenNodes = 256

// maxYsNodes is the bound over an instance.
const maxYsNodes = 1 << 17

// count adds n made nodes, reporting whether the bound is kept.
func (c *xctx) count(n int) bool {
	if c.nodes == nil {
		c.nodes = new(int)
	}
	*c.nodes += n
	if c.ys != nil {
		return *c.nodes <= maxYsNodes
	}
	if c.doc != nil {
		return *c.nodes <= maxDocNodes
	}
	return *c.nodes <= maxWhenNodes
}

// at is c with context node n (a step or a path: the position is kept).
func (c *xctx) at(n *xnode) *xctx {
	d := *c
	d.node = n
	return &d
}

// setDummy makes d, a dummy node standing for the child name of
// d.parent, the expression's context node.
func (c *xctx) setDummy(d *xnode, name string) {
	c.dummy, c.dummyName, c.node = d, name, d
	if c.origin == nil || c.origin == d.parent {
		c.origin = d
	}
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

// xid identifies a data node, whichever path reaches it (yangson's path).
type xid struct {
	p     uintptr
	name  string
	index int
}

func (n *xnode) id() xid {
	if n.yi != nil {
		return xid{p: reflect.ValueOf(n.yi).Pointer(), index: -3}
	}
	if n.dummy {
		var p uintptr
		if n.parent != nil {
			p = n.parent.id().p
		}
		return xid{p: p, name: n.name, index: -2}
	}
	if d := dataIdentity(n.value); d != 0 {
		return xid{p: d, index: -1}
	}
	if n.parent == nil {
		return xid{p: reflect.ValueOf(n).Pointer(), index: -4}
	}
	return xid{p: n.parent.id().p, name: n.name, index: int(n.index)}
}

type xexpr interface {
	eval(c *xctx) xval
}

// evalBool evaluates e as a when or must condition.
func evalBool(e xexpr, c *xctx) tri {
	if c.origin == nil {
		c.origin = c.node
	}
	if c.pos == 0 {
		c.pos, c.size = 1, 1
	}
	v := e.eval(c)
	if c.ys != nil {
		return pyTruth(v)
	}
	return toBool(v)
}

type xConst struct{ v xval }

func (e *xConst) eval(*xctx) xval { return e.v }

type xLogic struct {
	or   bool
	l, r xexpr
}

func (e *xLogic) eval(c *xctx) xval {
	if c.ys != nil {
		// Python's "or" and "and": the deciding operand's value.
		l := e.l.eval(c)
		t := pyTruth(l)
		switch {
		case t == triUnknown:
			return unknownVal
		case e.or && t == triTrue, !e.or && t == triFalse:
			return l
		}
		return e.r.eval(c)
	}
	// XPath 1.0's "or" and "and" give a boolean, yangson's the deciding
	// operand's value: the two agree on the result's truth value, and on
	// the result itself only when the deciding operand is a boolean. So
	// the result is that boolean, or else a value known only as a truth
	// value (toBool, not(), boolean()), unknown to a comparison,
	// arithmetic or a string conversion.
	lv := e.l.eval(c)
	l := toBool(lv)
	if e.or && l == triTrue || !e.or && l == triFalse {
		return logicResult(lv)
	}
	rv := e.r.eval(c)
	if l != triUnknown {
		return logicResult(rv) // Python's value is the right operand
	}
	var t tri
	if e.or {
		t = l.or(toBool(rv))
	} else {
		t = l.and(toBool(rv))
	}
	if t == triUnknown {
		return unknownVal
	}
	// Either operand may be yangson's value.
	return xval{truth: t, mayNum: mayBeNumber(lv) || mayBeNumber(rv)}
}

// logicResult is the value of an "or" or "and" over a record whose
// deciding operand is v (see xLogic.eval).
func logicResult(v xval) xval {
	if v.kind == xBool {
		return v
	}
	return xval{truth: toBool(v), mayNum: mayBeNumber(v)}
}

// mayBeNumber reports whether yangson's value of v may be a number, which
// in a predicate selects by position rather than by truth value.
func mayBeNumber(v xval) bool {
	switch v.kind {
	case xNumber, xInt:
		return true
	case xUnknown:
		return v.truth == triUnknown || v.mayNum
	}
	return false
}

func boolVal(b bool) xval   { return xval{kind: xBool, b: b} }
func numVal(n float64) xval { return xval{kind: xNumber, n: n} }
func strVal(s string) xval  { return xval{kind: xString, s: s} }

func nodesVal(nodes []*xnode, unordered bool) xval {
	return xval{kind: xNodes, nodes: nodes, unordered: unordered}
}

func triVal(t tri) xval {
	if t == triUnknown {
		return unknownVal
	}
	return boolVal(t == triTrue)
}

type xCompare struct {
	op   string
	l, r xexpr
}

func (e *xCompare) eval(c *xctx) xval {
	l := e.l.eval(c)
	r := e.r.eval(c)
	if t, ok := c.identityCompare(e.op, l, r); ok {
		return triVal(t)
	}
	if c.ys != nil {
		return triVal(pyCompare(c, e.op, l, r))
	}
	return triVal(compareVals(e.op, l, r))
}

// xArith is "+", "-", "*", "div" ('/') and "mod" ('%').
type xArith struct {
	op   byte
	l, r xexpr
}

func (e *xArith) eval(c *xctx) xval {
	if c.ys != nil {
		x, ok1 := pyFloatOf(c, e.l.eval(c))
		if !ok1 {
			return unknownVal
		}
		y, ok2 := pyFloatOf(c, e.r.eval(c))
		if !ok2 {
			return unknownVal
		}
		return numVal(pyArith(e.op, x, y))
	}
	x, ok1 := xpathNumber(e.l.eval(c))
	y, ok2 := xpathNumber(e.r.eval(c))
	if !ok1 || !ok2 {
		return unknownVal
	}
	switch e.op {
	case '/':
		if y == 0 && math.Signbit(y) && !math.IsNaN(x) && x != 0 {
			// yangson divides by either zero as by +0.
			return unknownVal
		}
	case '%':
		// XPath's mod truncates; yangson's is Python's (floored, then
		// given the dividend's sign): unknown where they differ.
		a, b := math.Mod(x, y), pyArith('%', x, y)
		if !(a == b || math.IsNaN(a) && math.IsNaN(b)) || a == 0 && math.Signbit(a) != math.Signbit(b) {
			return unknownVal
		}
		return numVal(a)
	}
	return numVal(pyArith(e.op, x, y))
}

// pyArith is yangson's arithmetic of two floats.
func pyArith(op byte, x, y float64) float64 {
	switch op {
	case '+':
		return x + y
	case '-':
		return x - y
	case '*':
		return x * y
	case '/':
		if y == 0 {
			if x == 0 || math.IsNaN(x) {
				return math.NaN()
			}
			return math.Copysign(math.Inf(1), x)
		}
		return x / y
	}
	// copysign(x % y, x), with Python's float %.
	if y == 0 {
		return math.NaN()
	}
	return math.Copysign(pyMod(x, y), x)
}

// pyMod is Python's float x % y (y not 0).
func pyMod(x, y float64) float64 {
	if math.IsInf(y, 0) && !math.IsInf(x, 0) && !math.IsNaN(x) {
		// CPython: fmod(x, ±inf) is x; then the sign fix-up.
		if x == 0 || (x < 0) == (y < 0) {
			return math.Copysign(x, y)
		}
		return y
	}
	mod := math.Mod(x, y)
	if mod != 0 {
		if (y < 0) != (mod < 0) {
			mod += y
		}
	} else {
		mod = math.Copysign(0, y)
	}
	return mod
}

// xNeg is unary minus: negate is false for an even number of them, which
// still makes the operand a number.
type xNeg struct {
	e      xexpr
	negate bool
}

func (e *xNeg) eval(c *xctx) xval {
	var x float64
	var ok bool
	if c.ys != nil {
		x, ok = pyFloatOf(c, e.e.eval(c))
	} else {
		x, ok = xpathNumber(e.e.eval(c))
	}
	if !ok {
		return unknownVal
	}
	if e.negate {
		x = -x
	}
	return numVal(x)
}

type xUnion struct{ l, r xexpr }

func (e *xUnion) eval(c *xctx) xval {
	l := e.l.eval(c)
	r := e.r.eval(c)
	if l.kind != xNodes || r.kind != xNodes {
		return unknownVal
	}
	out := unionNodes(l.nodes, r.nodes)
	unordered := l.unordered || r.unordered
	if c.ys == nil && len(l.nodes) > 0 && len(r.nodes) > 0 {
		// yangson's order (left, then right) is not document order.
		unordered = true
	}
	return nodesVal(out, unordered)
}

// unionNodes is yangson's NodeSet.union: a's nodes, then b's that are not
// in a.
func unionNodes(a, b []*xnode) []*xnode {
	if len(b) == 0 {
		return a
	}
	seen := make(map[xid]bool, len(a))
	for _, n := range a {
		seen[n.id()] = true
	}
	out := append([]*xnode(nil), a...)
	for _, n := range b {
		if !seen[n.id()] {
			out = append(out, n)
		}
	}
	return out
}

// xFilter is a primary expression (a parenthesized expression or a
// function call) with predicates.
type xFilter struct {
	prim  xexpr
	preds []xexpr
}

func (e *xFilter) eval(c *xctx) xval {
	v := e.prim.eval(c)
	if len(e.preds) == 0 {
		return v
	}
	return applyPreds(c, v, e.preds)
}

// xPathExpr is a filter expression followed by a location path.
type xPathExpr struct {
	filter, path xexpr
}

func (e *xPathExpr) eval(c *xctx) xval {
	v := e.filter.eval(c)
	if v.kind != xNodes {
		return unknownVal
	}
	var out []*xnode
	unordered := v.unordered
	for _, n := range v.nodes {
		r := e.path.eval(c.at(n))
		if r.kind != xNodes {
			return unknownVal
		}
		if len(r.nodes) > 0 && len(out) > 0 && c.ys == nil {
			unordered = true
		}
		unordered = unordered || r.unordered
		out = unionNodes(out, r.nodes)
	}
	return nodesVal(out, unordered)
}

type xLocPath struct {
	left xexpr
	step *xStep
}

func (e *xLocPath) eval(c *xctx) xval {
	if n := c.recordSingle(e.left); n != nil {
		return applyPreds(c, e.step.nodes(c, n), e.step.preds)
	}
	l := e.left.eval(c)
	if l.kind != xNodes {
		return unknownVal
	}
	// yangson's bind: the step's nodes from each node, without repeats,
	// in the order first reached; then the step's predicates, over them
	// all. One node's step has no repeats.
	if len(l.nodes) == 1 {
		v := e.step.nodes(c, l.nodes[0])
		if v.kind != xNodes {
			return unknownVal
		}
		v.unordered = v.unordered || l.unordered
		return applyPreds(c, v, e.step.preds)
	}
	var out []*xnode
	var ids []xid         // out's ids, scanned while there are few
	var seen map[xid]bool // then a set
	unordered := l.unordered
	reached := false
	for _, n := range l.nodes {
		v := e.step.nodes(c, n)
		if v.kind != xNodes {
			return unknownVal
		}
		unordered = unordered || v.unordered
		if len(v.nodes) == 0 {
			continue
		}
		if !reached {
			reached = true
			if c.ys == nil && e.step.axis != axChild && e.step.axis != axSelf && e.step.axis != axAttribute {
				unordered = true
			}
		}
		for _, m := range v.nodes {
			id := m.id()
			if seen != nil {
				if seen[id] {
					continue
				}
				seen[id] = true
			} else {
				dup := false
				for _, x := range ids {
					if x == id {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				ids = append(ids, id)
				if len(ids) > 16 {
					seen = make(map[xid]bool, 2*len(ids))
					for _, x := range ids {
						seen[x] = true
					}
				}
			}
			out = append(out, m)
		}
	}
	return applyPreds(c, nodesVal(out, unordered), e.step.preds)
}

// recordSingle is, over a record, the one node e evaluates to when e is
// made of "." and ".." steps that reach a known node (as in "../../x"),
// found without making a node-set; nil when e is not, or doesn't.
func (c *xctx) recordSingle(e xexpr) *xnode {
	if c.ys != nil {
		return nil
	}
	var from *xnode
	var s *xStep
	switch e := e.(type) {
	case *xStep:
		from, s = c.node, e
	case *xLocPath:
		from, s = c.recordSingle(e.left), e.step
	default:
		return nil
	}
	if from == nil || len(s.preds) > 0 || s.qn.kind == qnName {
		return nil
	}
	switch s.axis {
	case axSelf:
		return from
	case axParent:
		return from.parent // nil above the record: not known
	}
	return nil
}

type xRoot struct{}

func (e *xRoot) eval(c *xctx) xval {
	if c.doc != nil {
		return nodesVal([]*xnode{c.doc.root}, false)
	}
	if c.ys == nil {
		return unknownVal // the tree above a record is not known
	}
	return nodesVal([]*xnode{c.ys.rootNode()}, false)
}

type xStep struct {
	axis  xaxis
	qn    xqname
	preds []xexpr
}

func (e *xStep) eval(c *xctx) xval {
	return applyPreds(c, e.nodes(c, c.node), e.preds)
}

// nodes is the step's node-set from n, before its predicates (yangson's
// _node_trans).
func (e *xStep) nodes(c *xctx, n *xnode) xval {
	if c.ys != nil {
		return c.ysStep(e, n)
	}
	return c.recordStep(e, n)
}

// applyPreds is yangson's _apply_predicates.
func applyPreds(c *xctx, v xval, preds []xexpr) xval {
	if len(preds) == 0 {
		return v
	}
	if v.kind != xNodes {
		return unknownVal
	}
	ns := v.nodes
	pc := c.getCtx() // one for every evaluation, reset each time
	defer c.putCtx(pc)
	for _, p := range preds {
		var res []*xnode
		size := len(ns)
	entries:
		for i := 0; i < size; i++ {
			*pc = *c
			pc.node, pc.pos, pc.size, pc.inPred = ns[i], i+1, size, true
			pv := p.eval(pc)
			if c.ys == nil {
				// Over a record: a number selects by position, which
				// yangson does in its own way.
				if pv.kind == xNumber || pv.kind == xInt || pv.kind == xUnknown && pv.mayNum {
					return unknownVal
				}
				switch toBool(pv) {
				case triTrue:
					res = append(res, ns[i])
				case triUnknown:
					return unknownVal
				}
				continue
			}
			if pv.kind == xNumber && pv.n > 0 {
				if v.unordered && size > 1 {
					return unknownVal
				}
				if math.IsInf(pv.n, 1) {
					return unknownVal // int(inf) raises
				}
				k := int64(pv.n) - 1
				if k < 0 {
					k += int64(size) // Python's ns[-1]
				}
				if k < 0 || k >= int64(size) {
					// IndexError: yangson returns what it has.
					return nodesVal(res, v.unordered)
				}
				res = append(res, ns[k])
				break entries
			}
			switch pyTruth(pv) {
			case triTrue:
				res = append(res, ns[i])
			case triUnknown:
				return unknownVal
			}
		}
		ns = res
	}
	return nodesVal(ns, v.unordered)
}

// toBool is the boolean of v over a record, where it agrees with yangson's
// truth value: NaN is true in Python, false in XPath.
func toBool(v xval) tri {
	switch v.kind {
	case xBool:
		return triOf(v.b)
	case xNodes:
		return triOf(len(v.nodes) > 0)
	case xString:
		return triOf(v.s != "")
	case xNumber, xInt:
		if math.IsNaN(v.n) {
			return triUnknown
		}
		return triOf(v.n != 0)
	case xUnknown:
		return v.truth
	}
	return triUnknown
}

// pyTruth is Python's truth value of v.
func pyTruth(v xval) tri {
	switch v.kind {
	case xBool:
		return triOf(v.b)
	case xNodes:
		return triOf(len(v.nodes) > 0)
	case xString:
		return triOf(v.s != "")
	case xNumber, xInt:
		return triOf(v.n != 0) // NaN is true
	}
	return triUnknown
}

// The conversions over a record, where XPath and yangson agree.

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
		if isWhole(v.n) && math.Abs(v.n) >= 1e18 {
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
		if v.unordered && len(v.nodes) > 1 {
			return "", false
		}
		return stringValue(v.nodes[0])
	}
	return "", false
}

// xpathNumber is XPath's number() of v, when yangson's float() of it
// agrees.
func xpathNumber(v xval) (float64, bool) {
	switch v.kind {
	case xNumber, xInt:
		return v.n, true
	case xBool:
		if v.b {
			return 1, true
		}
		return 0, true
	case xString:
		return plainNumber(v.s)
	case xNodes:
		if len(v.nodes) == 0 {
			return math.NaN(), true
		}
		if v.unordered && len(v.nodes) > 1 {
			return 0, false
		}
		return nodeNumber(v.nodes[0])
	}
	return 0, false
}

// toNumber is XPath's number(); NaN when it is not a number or not known
// (a comparison with NaN is false, so an unknown value never compares
// true; the callers check for unknown first where false would matter).
func toNumber(v xval) float64 {
	switch v.kind {
	case xNumber, xInt:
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

// identityCompare compares identityref nodes with a string written with a
// prefix, such as OpenConfig's when "type = 'ianaift:ethernetCsmacd'", as
// identities: the prefix is resolved in the module the expression is
// written in, and a node equals the string when its identity is the one
// the string names. ok is false when the comparison isn't one of these
// (op is not "=" or "!=", the string has no prefix or one the module
// doesn't declare, or a node isn't an identityref leaf with a valid
// value), and the caller compares as before.
//
// This is a deliberate departure from yangson, which compares the
// node's RFC 7951 string ("iana-if-type:ethernetCsmacd", module name)
// with the literal ("ianaift:ethernetCsmacd", prefix), so the when is
// never true. RFC 7950 9.10.3 makes an identityref's value a qualified
// name whose prefix is resolved where the value is written, and 6.4.1
// makes the prefixes of an expression those of its module: both sides
// name the same identity. Over a record (a yang= group, gate 2) it always
// applies; over a whole instance (validate_yangson's port) only with
// YangsonOptions.RFC7950, as validate_yangson keeps yangson's verdicts.
func (c *xctx) identityCompare(op string, a, b xval) (tri, bool) {
	if op != "=" && op != "!=" {
		return triUnknown, false
	}
	if c.ys != nil && !c.ys.m.opts.RFC7950 {
		return triUnknown, false
	}
	if a.kind != xNodes {
		a, b = b, a
	}
	if a.kind != xNodes || b.kind != xString || c.module == nil {
		return triUnknown, false
	}
	prefix, local, ok := strings.Cut(b.s, ":")
	if !ok || prefix == "" || local == "" {
		return triUnknown, false
	}
	m := yang.FindModuleByPrefix(c.module, prefix)
	if m == nil {
		return triUnknown, false
	}
	want := identityName{module: moduleName(m), name: local}
	eq := op == "="
	result := triFalse
	for _, n := range a.nodes {
		var id identityName
		if c.ys != nil {
			if n == nil || n.dummy || n.yi == nil || !n.isIdentityref() {
				return triUnknown, false
			}
			v, ok := n.yi.val.(ysIdent)
			if !ok {
				return triUnknown, false
			}
			id = identityName{module: v.module, name: v.name}
		} else {
			if n == nil {
				return triUnknown, false
			}
			v, ok := nodeIdentity(n)
			if !ok {
				return triUnknown, false
			}
			id = v
		}
		if (id == want) == eq {
			result = triTrue
		}
	}
	return result, true
}
