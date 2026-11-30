package yang

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/openconfig/goyang/pkg/yang"
)

// XPath over a whole instance, as yangson evaluates it (validate_yangson's
// port): the axes of yangson's InstanceNode, the defaults it supplies
// lazily, and the Python semantics of its values. See xpath.go.

// rootNode is the XPath node of the instance's root.
func (v *ysValidator) rootNode() *xnode { return v.xnodeOf(v.inst.root) }

// xnodeOf returns the XPath node of n.
func (v *ysValidator) xnodeOf(n *yinst) *xnode {
	if n.xn != nil {
		return n.xn
	}
	x := &xnode{yi: n, sn: n.sn, entry: n.sn.entry, index: -1, name: n.iname}
	p := n.parent
	if p != nil && p.isArray {
		x.index = int32(n.index)
		x.name = p.iname
		p = p.parent
	}
	if p != nil {
		x.parent = v.xnodeOf(p)
	}
	n.xn = x
	return x
}

// ysCond is a when evaluated over the instance: at node, or at a dummy
// member standing for the schema node dummy of node.
func (v *ysValidator) evalWhen(c *condition, node *xnode, dummy *ysNode, depth int) tri {
	if c.when == nil || depth > 32 {
		return triUnknown
	}
	ctx := &xctx{node: node, module: c.node, defNS: c.defNS, ys: v, depth: depth}
	if dummy != nil {
		d := &xnode{dummy: true, sn: dummy, entry: dummy.entry, parent: node, name: dummy.iname(), index: -1}
		ctx.dummy, ctx.dummyName, ctx.node, ctx.origin = d, d.name, d, d
	}
	return evalBool(c.when, ctx)
}

// isInternal is yangson's is_internal: an instance of an internal schema
// node (the root, a container, a list entry).
func (n *xnode) isInternal() bool {
	if n.sn == nil {
		return false
	}
	switch n.sn.kind {
	case ysRoot, ysContainer, ysList:
		return true
	}
	return false
}

// ysStep is yangson's _node_trans of a step from n.
func (c *xctx) ysStep(e *xStep, n *xnode) xval {
	switch e.axis {
	case axChild:
		if e.qn.kind == qnName {
			ns, ok := c.qnModule(e.qn)
			if !ok {
				return unknownVal
			}
			kids, known := c.ysNamedChildren(n, e.qn.name, ns)
			if !known {
				return unknownVal
			}
			return nodesVal(kids, false)
		}
		kids, unordered, known := c.ysAllChildren(n)
		if !known {
			return unknownVal
		}
		return nodesVal(kids, unordered)
	case axSelf:
		if e.qn.kind != qnName {
			return nodesVal([]*xnode{n}, false)
		}
		match, known := c.ysQNameIs(n, e.qn)
		if !known {
			return unknownVal
		}
		if match {
			return nodesVal([]*xnode{n}, false)
		}
		return nodesVal(nil, false)
	case axParent:
		if e.qn.kind == qnName || n.parent == nil {
			// yangson fails on a named parent step, and on the root's
			// parent.
			return unknownVal
		}
		return nodesVal([]*xnode{n.parent}, false)
	case axAncestor, axAncestorOrSelf:
		var out []*xnode
		x := n
		if e.axis == axAncestor {
			x = n.parent
			if x == nil {
				return nodesVal(nil, false)
			}
		}
		for ; x != nil; x = x.parent {
			if x.parent == nil { // the root
				if e.qn.kind == qnNone {
					out = append(out, x)
				}
				break
			}
			if e.qn.kind == qnName {
				match, known := c.ysQNameIs(x, e.qn)
				if !known {
					return unknownVal
				}
				if !match {
					continue
				}
			}
			out = append(out, x)
		}
		return nodesVal(out, false)
	case axDescendant, axDescendantOrSelf:
		var out []*xnode
		if e.axis == axDescendantOrSelf {
			include := true
			if e.qn.kind == qnName {
				if n.parent == nil {
					return unknownVal // the root has no qual_name
				}
				match, known := c.ysQNameIs(n, e.qn)
				if !known {
					return unknownVal
				}
				include = match
			}
			if include {
				out = append(out, n)
			}
		}
		unordered, known := c.ysDescendants(n, e.qn, &out)
		if !known {
			return unknownVal
		}
		return nodesVal(out, unordered)
	case axFollowingSibling, axPrecedingSibling:
		if n.index < 0 || n.yi == nil || n.dummy {
			return nodesVal(nil, false)
		}
		if e.qn.kind == qnName {
			match, known := c.ysQNameIs(n, e.qn)
			if !known {
				return unknownVal
			}
			if !match {
				return nodesVal(nil, false)
			}
		}
		arr := n.yi.parent
		var out []*xnode
		if e.axis == axFollowingSibling {
			for _, s := range arr.entries[n.index+1:] {
				out = append(out, c.ys.xnodeOf(s))
			}
		} else {
			for i := n.index - 1; i >= 0; i-- {
				out = append(out, c.ys.xnodeOf(arr.entries[i]))
			}
		}
		if !c.count(len(out)) {
			return unknownVal
		}
		return nodesVal(out, false)
	}
	return unknownVal // the attribute axis: yangson fails
}

// ysQNameIs reports whether n's qualified name is qn's.
func (c *xctx) ysQNameIs(n *xnode, qn xqname) (match, known bool) {
	if n.parent == nil || n.sn == nil {
		return false, false // the root has no qual_name
	}
	ns, ok := c.qnModule(qn)
	if !ok {
		return false, false
	}
	return n.sn.name == qn.name && n.sn.ns == ns, true
}

// ysDescendants appends the descendants of n the name test matches to
// out, in yangson's order (_descendants).
func (c *xctx) ysDescendants(n *xnode, qn xqname, out *[]*xnode) (unordered, known bool) {
	if c.depth > 64 {
		return false, false
	}
	kids, unordered, known := c.ysAllChildren(n)
	if !known {
		return false, false
	}
	for _, k := range kids {
		include := true
		if qn.kind == qnName {
			match, known := c.ysQNameIs(k, qn)
			if !known {
				return false, false
			}
			include = match
		}
		if include {
			*out = append(*out, k)
		}
		d := *c
		d.depth++
		u, known := d.ysDescendants(k, qn, out)
		if !known {
			return false, false
		}
		unordered = unordered || u
	}
	return unordered, true
}

// member is the present member of object n for schema node cn, with the
// dummy in place of it.
func (c *xctx) member(n *xnode, cn *ysNode) (*xnode, *yinst) {
	if c.dummy != nil && c.dummy.parent == n && c.dummy.sn == cn {
		return c.dummy, nil
	}
	for _, m := range n.yi.members {
		if m.sn == cn {
			return nil, m
		}
	}
	return nil, nil
}

// nodeSet is yangson's _node_set of instance m: an array's entries, or m.
func (c *xctx) nodeSet(m *yinst) ([]*xnode, bool) {
	if m.isArray {
		if !c.count(len(m.entries)) {
			return nil, false
		}
		out := make([]*xnode, len(m.entries))
		for i, e := range m.entries {
			out[i] = c.ys.xnodeOf(e)
		}
		return out, true
	}
	if !c.count(1) {
		return nil, false
	}
	return []*xnode{c.ys.xnodeOf(m)}, true
}

// ysNamedChildren is yangson's _children(qname) of n: the node-set of the
// member, or of the default yangson supplies for it.
func (c *xctx) ysNamedChildren(n *xnode, name, ns string) ([]*xnode, bool) {
	if n.dummy {
		if n.isInternal() {
			return nil, false // yangson's dummy is no object
		}
		return nil, true
	}
	if n.yi == nil || !n.yi.isObject {
		return nil, true // a terminal node has no children
	}
	cn := n.sn.dataChild(name, ns)
	if cn == nil {
		return nil, true
	}
	if d, m := c.member(n, cn); d != nil {
		return []*xnode{d}, true
	} else if m != nil {
		return c.nodeSet(m)
	}
	if c.eager {
		// add_defaults(): the defaults _add_defaults adds to n.
		if n.yi.hasMeta {
			return nil, false
		}
		present := map[*ysNode]bool{}
		for _, m := range n.yi.members {
			present[m.sn] = true
		}
		var defs []*yinst
		if !c.addDefaults(n, n.sn, present, &defs) {
			return nil, false
		}
		for _, d := range defs {
			if d.sn == cn {
				return c.nodeSet(d)
			}
		}
		return nil, true
	}
	// _default_instance, then the conditions of the choices, cases and
	// groups between the member and n.
	def, known := c.defaultInstance(n, cn)
	if !known {
		return nil, false
	}
	if def == nil {
		return nil, true
	}
	for _, w := range cn.groupWhens {
		switch c.ys.evalWhen(w, n, nil, c.depth+1) {
		case triFalse:
			return nil, true
		case triUnknown:
			return nil, false
		}
	}
	for p := cn.parent; p != nil && p != n.sn; p = p.parent {
		if p.when != nil {
			switch c.ys.evalWhen(p.when, n, nil, c.depth+1) {
			case triFalse:
				return nil, true
			case triUnknown:
				return nil, false
			}
		}
		if p.kind == ysCase && !p.isDefaultCase() {
			return nil, true
		}
		for _, w := range p.groupWhens {
			switch c.ys.evalWhen(w, n, nil, c.depth+1) {
			case triFalse:
				return nil, true
			case triUnknown:
				return nil, false
			}
		}
	}
	return c.nodeSet(def)
}

// isDefaultCase reports whether case n is its choice's default case.
func (n *ysNode) isDefaultCase() bool {
	ch := n.parent
	if ch == nil || ch.kind != ysChoice || ch.entry == nil {
		return false
	}
	d := ch.entry.Default
	if ch.dfltSet {
		d = ch.dflt
	}
	return len(d) == 1 && (strings.TrimSpace(d[0]) == n.name || strings.HasSuffix(d[0], ":"+n.name))
}

// defaultInstance is DataNode._default_instance of cn, absent from object
// n: the default member yangson adds (nil for none). known is false when
// gottp can't tell.
func (c *xctx) defaultInstance(n *xnode, cn *ysNode) (*yinst, bool) {
	switch cn.kind {
	case ysContainer:
		if cn.presence {
			return nil, true
		}
	case ysLeaf, ysLeafList:
		if !cn.hasDefault && !cn.typeHasDefault() {
			return nil, true
		}
	default:
		return nil, true
	}
	if cn.when != nil {
		switch c.ys.evalWhen(cn.when, n, cn, c.depth+1) {
		case triFalse:
			return nil, true
		case triUnknown:
			return nil, false
		}
	}
	obj := n.yi
	if d, ok := obj.defaults[cn]; ok {
		return d, true
	}
	d := &yinst{sn: cn, parent: obj, iname: cn.iname()}
	switch cn.kind {
	case ysContainer:
		d.isObject, d.byName, d.bare = true, map[string]*yinst{}, map[string]interface{}{}
	case ysLeaf:
		val, state := cn.defaultValue()
		switch state {
		case dfltNone:
			return nil, true
		case dfltUnknown:
			return nil, false
		}
		d.val = val[0]
	case ysLeafList:
		vals, state := cn.defaultValue()
		switch state {
		case dfltNone:
			return nil, true
		case dfltUnknown:
			return nil, false
		}
		d.isArray = true
		for i, x := range vals {
			d.entries = append(d.entries, &yinst{sn: cn, parent: d, val: x, index: i})
		}
	}
	if obj.defaults == nil {
		obj.defaults = map[*ysNode]*yinst{}
	}
	obj.defaults[cn] = d
	return d, true
}

func (n *ysNode) typeHasDefault() bool {
	return n.entry != nil && n.entry.Type != nil && n.entry.Type.HasDefault
}

const (
	dfltNone = iota
	dfltOK
	dfltUnknown
)

// defaultValue is yangson's default of leaf or leaf-list n, cooked.
func (n *ysNode) defaultValue() ([]interface{}, int) {
	if n.mandatory || n.kind == ysLeafList && n.min > 0 {
		return nil, dfltNone
	}
	texts := n.defaultTexts()
	if len(texts) == 0 {
		return nil, dfltNone
	}
	if n.kind == ysLeaf && len(texts) != 1 {
		return nil, dfltUnknown
	}
	if n.typ == nil || n.typ.bad != nil {
		return nil, dfltUnknown
	}
	var out []interface{}
	for _, t := range texts {
		v, ok := n.typ.fromYang(t)
		if !ok {
			return nil, dfltUnknown
		}
		out = append(out, v)
	}
	return out, dfltOK
}

var octHexRe = regexp.MustCompile(`^[-+]?0([x0-9])`)

// fromYang is yangson's from_yang of a default: the cooked value of its
// text; ok is false where gottp doesn't cook it as yangson does.
func (t *ysType) fromYang(text string) (interface{}, bool) {
	switch t.kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		if m := octHexRe.FindStringSubmatch(text); m != nil {
			base := 8
			if m[1] == "x" {
				base = 16
			}
			body := strings.TrimLeft(text, "+-")
			if base == 16 {
				body = body[2:]
			}
			if body == "" || strings.ContainsAny(body, "_ \t\n") {
				return nil, false
			}
			n, ok := new(big.Int).SetString(body, base)
			if !ok {
				return nil, false
			}
			if strings.HasPrefix(text, "-") {
				n.Neg(n)
			}
			return ysInt{n}, true
		}
	case yang.Yleafref:
		return t.ref.fromYang(text)
	case yang.Yunion:
		for _, m := range t.members {
			v, ok := m.parseValue(text)
			if !ok {
				return nil, false
			}
			if v == nil {
				continue
			}
			in, _, _, err := m.contains(v)
			if err != nil {
				return nil, false
			}
			if in {
				return v, true
			}
		}
		return nil, false
	}
	v, ok := t.parseValue(text)
	if !ok || v == nil {
		return nil, false
	}
	return v, true
}

// parseValue is yangson's parse_value of text: nil (with ok) where it
// returns None.
func (t *ysType) parseValue(text string) (interface{}, bool) {
	switch t.kind {
	case yang.Ystring:
		return text, true
	case yang.Yenum:
		if t.enums[text] {
			return text, true
		}
		return nil, true
	case yang.Ybool:
		switch text {
		case "true":
			return true, true
		case "false":
			return false, true
		}
		return nil, true
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		n, err := pyIntFromString(text)
		if err != nil {
			return nil, false
		}
		if n == nil {
			return nil, true
		}
		return ysInt{n}, true
	case yang.Ydecimal64:
		v, err := parsePyDecimal(text, t.fd)
		if err != nil {
			return nil, false
		}
		return v, true
	case yang.Yleafref:
		return t.ref.parseValue(text)
	}
	return nil, false
}

// ysAllChildren is yangson's _children() of n: its members, in the raw
// data's order, with the defaults _add_defaults supplies (lazily) after
// them, in schema order. unordered is set when they are members of
// several names and n's members aren't known to be in the raw data's
// order (yinst.ordered: a dict whose key order the parse didn't record).
func (c *xctx) ysAllChildren(n *xnode) (kids []*xnode, unordered, known bool) {
	if n.dummy {
		if n.isInternal() {
			return nil, false, false
		}
		return nil, false, true
	}
	if n.yi == nil || !n.yi.isObject {
		return nil, false, true
	}
	if n.yi.hasMeta {
		return nil, false, false // yangson's _member of "@..." raises
	}
	present := map[*ysNode]bool{}
	names := 0
	add := func(xs []*xnode) {
		if len(xs) > 0 {
			names++
		}
		kids = append(kids, xs...)
	}
	for _, m := range n.yi.members {
		if m.sn.op {
			return nil, false, false // yangson's _member raises
		}
		present[m.sn] = true
		if d, _ := c.member(n, m.sn); d != nil {
			add([]*xnode{d})
			continue
		}
		xs, ok := c.nodeSet(m)
		if !ok {
			return nil, false, false
		}
		add(xs)
	}
	if c.dummy != nil && c.dummy.parent == n && !present[c.dummy.sn] {
		present[c.dummy.sn] = true
		add([]*xnode{c.dummy})
	}
	var defs []*yinst
	if !c.addDefaults(n, n.sn, present, &defs) {
		return nil, false, false
	}
	for _, d := range defs {
		xs, ok := c.nodeSet(d)
		if !ok {
			return nil, false, false
		}
		add(xs)
	}
	return kids, names > 1 && !n.yi.ordered, true
}

// addDefaults is InternalNode._add_defaults (lazy) of the children of x,
// a schema node at or under n's: the defaults of the members present
// lacks.
func (c *xctx) addDefaults(n *xnode, x *ysNode, present map[*ysNode]bool, out *[]*yinst) bool {
	for _, ch := range x.children {
		switch ch.kind {
		case ysChoice:
			if ch.when != nil {
				switch c.ys.evalWhen(ch.when, n, nil, c.depth+1) {
				case triFalse:
					continue
				case triUnknown:
					return false
				}
			}
			var active *ysNode
			for _, cs := range ch.children {
				if hasPresentData(cs, present) {
					active = cs
					break
				}
			}
			if active == nil {
				for _, cs := range ch.children {
					if cs.isDefaultCase() {
						active = cs
					}
				}
				if active == nil {
					continue
				}
				if active.when != nil {
					switch c.ys.evalWhen(active.when, n, nil, c.depth+1) {
					case triFalse:
						continue
					case triUnknown:
						return false
					}
				}
			}
			if !c.addDefaults(n, active, present, out) {
				return false
			}
		case ysCase:
			if !c.addDefaults(n, ch, present, out) {
				return false
			}
		default:
			if present[ch] {
				continue
			}
			d, known := c.defaultInstance(n, ch)
			if !known {
				return false
			}
			if d != nil {
				present[ch] = true
				*out = append(*out, d)
			}
		}
	}
	return true
}

// hasPresentData reports whether a data node under schema node x (through
// choices and cases) is present.
func hasPresentData(x *ysNode, present map[*ysNode]bool) bool {
	for _, ch := range x.children {
		if ch.isData() {
			if present[ch] {
				return true
			}
		} else if hasPresentData(ch, present) {
			return true
		}
	}
	return false
}

// ysName is the name() of n: its instance name, "" for the root.
func (c *xctx) ysName(n *xnode) (string, bool) {
	if n.parent == nil {
		return "", true
	}
	if n.name == "" {
		return "", false
	}
	return n.name, true
}

// The values of instance nodes, as Python sees them.

type pyFloatKind uint8

const (
	pyFloatOK pyFloatKind = iota
	pyValueError
	pyTypeError
	pyFloatUnknown
)

// pyNodeFloat is Python's float() of n's value.
func pyNodeFloat(n *xnode) (float64, pyFloatKind) {
	if n.dummy || n.isInternal() {
		return 0, pyTypeError // a tuple, an ObjectValue
	}
	if n.yi == nil || n.sn == nil || n.sn.kind == ysAnydata {
		return 0, pyFloatUnknown
	}
	switch x := n.yi.val.(type) {
	case string:
		f, ok := pyParseFloat(x)
		if !ok {
			return 0, pyValueError
		}
		return f, pyFloatOK
	case bool:
		if x {
			return 1, pyFloatOK
		}
		return 0, pyFloatOK
	case ysInt:
		f, _ := new(big.Float).SetInt(x.v).Float64()
		if math.IsInf(f, 0) {
			return 0, pyFloatUnknown // OverflowError
		}
		return f, pyFloatOK
	case ysDecimal:
		f, _ := x.r.Float64()
		if x.negZero || f == 0 && x.r.Sign() < 0 {
			f = math.Copysign(0, -1)
		}
		return f, pyFloatOK
	case ysEmpty, ysIdent, ysBits:
		return 0, pyTypeError
	}
	return 0, pyFloatUnknown
}

// pyIsNumber reports whether n's value is a Python Number (an int, a
// bool, a Decimal).
func pyIsNumber(n *xnode) bool {
	if n.dummy || n.yi == nil || n.isInternal() || n.sn.kind == ysAnydata {
		return false
	}
	switch n.yi.val.(type) {
	case bool, ysInt, ysDecimal:
		return true
	}
	return false
}

// pyNodeStr is Python's str() of n (its value's canonical string).
func pyNodeStr(n *xnode) (string, bool) {
	if n.dummy || n.yi == nil || n.isInternal() || n.sn.kind == ysAnydata || n.sn.typ == nil {
		return "", false
	}
	return n.sn.typ.canonical(n.yi.val)
}

// pyString is yangson's _eval_string of v.
func pyString(v xval) (string, bool) {
	switch v.kind {
	case xString:
		return v.s, true
	case xNumber:
		return pyFloatStr(v.n), true
	case xInt:
		return strconv.FormatInt(int64(v.n), 10), true
	case xBool:
		if v.b {
			return "true", true
		}
		return "false", true
	case xNodes:
		n, ok := first(v)
		if !ok {
			return "", false
		}
		if n == nil {
			return "", true
		}
		return pyNodeStr(n)
	}
	return "", false
}

// pyFloatStr is yangson's string of a float: an integral one as str(int()),
// "Infinity", "-Infinity", "NaN", any other as Python's str().
func pyFloatStr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0" // str(int(-0.0))
	case f == math.Trunc(f):
		return new(big.Float).SetFloat64(f).Text('f', 0)
	case math.Abs(f) < 1e-4:
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// pyFloatOf is yangson's _eval_float of v: Python's float() of it, NaN
// where that raises ValueError.
func pyFloatOf(c *xctx, v xval) (float64, bool) {
	switch v.kind {
	case xNumber, xInt:
		return v.n, true
	case xBool:
		if v.b {
			return 1, true
		}
		return 0, true
	case xString:
		f, ok := pyParseFloat(v.s)
		if !ok {
			return math.NaN(), true
		}
		return f, true
	case xNodes:
		n, ok := first(v)
		if !ok {
			return 0, false
		}
		if n == nil {
			return math.NaN(), true
		}
		f, kind := pyNodeFloat(n)
		switch kind {
		case pyFloatOK:
			return f, true
		case pyValueError:
			return math.NaN(), true
		}
	}
	return 0, false
}

var pyFloatRe = regexp.MustCompile(`^[+-]?(?:(?:[0-9](?:_?[0-9])*)(?:\.(?:[0-9](?:_?[0-9])*)?)?|\.[0-9](?:_?[0-9])*)(?:[eE][+-]?[0-9](?:_?[0-9])*)?$`)
var pySpecialRe = regexp.MustCompile(`(?i)^[+-]?(?:inf|infinity|nan)$`)

// pyParseFloat is Python's float() of a str; ok is false where it raises
// ValueError.
func pyParseFloat(s string) (float64, bool) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case isPySpace(r):
			b.WriteByte(' ')
		default:
			d, ok := pyDecimalDigit(r)
			if !ok {
				return 0, false
			}
			b.WriteByte(byte('0' + d))
		}
	}
	t := strings.TrimFunc(b.String(), isPySpace)
	if pySpecialRe.MatchString(t) {
		neg := strings.HasPrefix(t, "-")
		if strings.Contains(strings.ToLower(t), "nan") {
			return math.NaN(), true
		}
		if neg {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	}
	if !pyFloatRe.MatchString(t) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(t, "_", ""), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

// pyCompare is yangson's comparison of a and b (Python's, with NodeSet's
// own operators).
func pyCompare(c *xctx, op string, a, b xval) tri {
	if a.kind == xUnknown || b.kind == xUnknown {
		return triUnknown
	}
	if a.kind == xNodes {
		return pyNodesCompare(op, a, b)
	}
	if b.kind == xNodes {
		// Python tries the reflected operator of the node-set.
		return pyNodesCompare(flipOp(op), b, a)
	}
	num := func(v xval) (float64, bool) {
		switch v.kind {
		case xNumber, xInt:
			return v.n, true
		case xBool:
			if v.b {
				return 1, true
			}
			return 0, true
		}
		return 0, false
	}
	x, xn := num(a)
	y, yn := num(b)
	switch {
	case xn && yn:
		return compareNumbers(op, x, y)
	case a.kind == xString && b.kind == xString:
		switch op {
		case "=":
			return triOf(a.s == b.s)
		case "!=":
			return triOf(a.s != b.s)
		case "<":
			return triOf(a.s < b.s)
		case "<=":
			return triOf(a.s <= b.s)
		case ">":
			return triOf(a.s > b.s)
		}
		return triOf(a.s >= b.s)
	}
	// A string and a number: unequal, and not ordered (TypeError).
	switch op {
	case "=":
		return triFalse
	case "!=":
		return triTrue
	}
	return triUnknown
}

// pyNodesCompare is NodeSet's comparison operator op with val.
func pyNodesCompare(op string, ns, val xval) tri {
	if val.kind == xNodes {
		// The comparison decorator: each value node's string in turn.
		for _, m := range val.nodes {
			if m.isInternal() {
				continue
			}
			s, ok := pyNodeStr(m)
			if !ok {
				return triUnknown
			}
			switch pyNodesAtom(op, ns, strVal(s)) {
			case triTrue:
				return triTrue
			case triUnknown:
				return triUnknown
			}
		}
		return triFalse
	}
	return pyNodesAtom(op, ns, val)
}

func pyNodesAtom(op string, ns, val xval) tri {
	var vf float64
	switch val.kind {
	case xNumber, xInt:
		vf = val.n
	case xBool:
		if val.b {
			vf = 1
		}
	}
	switch op {
	case "=", "!=":
		eq := op == "="
		for _, n := range ns.nodes {
			if n.isInternal() {
				continue
			}
			if val.kind == xString {
				s, ok := pyNodeStr(n)
				if !ok {
					return triUnknown
				}
				if (s == val.s) == eq {
					return triTrue
				}
				continue
			}
			if pyIsNumber(n) {
				f, kind := pyNodeFloat(n)
				if kind != pyFloatOK {
					return triUnknown
				}
				if (f == vf) == eq {
					return triTrue
				}
				continue
			}
			if n.yi == nil && !n.dummy || n.sn != nil && n.sn.kind == ysAnydata {
				return triUnknown
			}
			// A str, a tuple or bytes never equals a number or a bool.
			if !eq {
				return triTrue
			}
		}
		return triFalse
	}
	if val.kind == xString {
		f, ok := pyParseFloat(val.s)
		if !ok {
			return triFalse
		}
		vf = f
	}
	for _, n := range ns.nodes {
		f, kind := pyNodeFloat(n)
		switch kind {
		case pyFloatOK:
			if compareNumbers(op, f, vf) == triTrue {
				return triTrue
			}
		case pyFloatUnknown:
			return triUnknown
		}
	}
	return triFalse
}

// ysDeref is deref(): the nodes the first node of v refers to.
func (c *xctx) ysDeref(v xval) xval {
	if v.kind != xNodes {
		return unknownVal
	}
	n, ok := first(v)
	if !ok || n == nil {
		return unknownVal // IndexError
	}
	if n.isInternal() {
		return nodesVal(nil, false)
	}
	if n.dummy || n.yi == nil || n.sn.typ == nil || n.sn.typ.kind != yang.Yleafref {
		return unknownVal
	}
	nodes, ok := c.ys.leafrefTargets(n, c.depth+1)
	if !ok {
		return unknownVal
	}
	return nodesVal(nodes, false)
}

// leafrefTargets is LeafrefType._deref of leafref node n: the nodes its
// path reaches whose string is n's.
func (v *ysValidator) leafrefTargets(n *xnode, depth int) ([]*xnode, bool) {
	t := n.sn.typ
	if t.refExpr == nil || depth > 32 {
		return nil, false
	}
	own, ok := pyNodeStr(n)
	if !ok {
		return nil, false
	}
	ctx := &xctx{node: n, origin: n, pos: 1, size: 1, module: t.refNode, defNS: t.refNS, ys: v, depth: depth}
	r := t.refExpr.eval(ctx)
	if r.kind != xNodes {
		return nil, false
	}
	var out []*xnode
	for _, x := range r.nodes {
		s, ok := pyNodeStr(x)
		if !ok {
			return nil, false
		}
		if s == own {
			out = append(out, x)
		}
	}
	return out, true
}

// ysEnumValue is enum-value() of n.
func (c *xctx) ysEnumValue(n *xnode) xval {
	if n.dummy || n.yi == nil || n.isInternal() || n.sn.typ == nil || n.sn.typ.kind != yang.Yenum {
		if n.sn != nil && n.sn.kind == ysAnydata {
			return unknownVal
		}
		return numVal(math.NaN()) // AttributeError, KeyError
	}
	t := n.sn.typ
	s, ok := n.yi.val.(string)
	if !ok || !t.enums[s] || t.items == nil {
		return numVal(math.NaN())
	}
	return numVal(float64(t.items.vals[s]))
}

// ysBitIsSet is bit-is-set() of n: Python's "bit in n.value".
func (c *xctx) ysBitIsSet(n *xnode, bit string) xval {
	if n.dummy {
		return boolVal(false) // in (None,)
	}
	if n.yi == nil || n.sn.kind == ysAnydata {
		return unknownVal
	}
	if n.yi.isObject {
		if n.yi.hasMeta {
			return unknownVal
		}
		for _, m := range n.yi.members {
			if m.iname == bit {
				return boolVal(true)
			}
		}
		if len(n.yi.defaults) > 0 {
			return unknownVal
		}
		return boolVal(false)
	}
	switch x := n.yi.val.(type) {
	case ysBits:
		for _, b := range x {
			if b == bit {
				return boolVal(true)
			}
		}
		return boolVal(false)
	case string:
		return boolVal(strings.Contains(x, bit))
	case ysIdent:
		return boolVal(x.name == bit || x.module == bit)
	case ysEmpty:
		return boolVal(false)
	case bool, ysInt, ysDecimal:
		return boolVal(false) // TypeError
	}
	return unknownVal
}

// ysDerivedFrom is yangson's derived-from() and derived-from-or-self().
func (c *xctx) ysDerivedFrom(v xval, identExpr xexpr, orSelf bool) xval {
	if v.kind != xNodes {
		return unknownVal
	}
	s, ok := pyString(identExpr.eval(c))
	if !ok || c.module == nil {
		return unknownVal
	}
	prefix, local, qualified := strings.Cut(s, ":")
	var mod string
	if qualified {
		m := yang.FindModuleByPrefix(c.module, prefix)
		if m == nil {
			return unknownVal // UnknownPrefix
		}
		mod = moduleName(m)
	} else {
		local = s
		m := yang.RootNode(c.module)
		if m == nil {
			return unknownVal
		}
		mod = moduleName(m)
	}
	base := ysIdent{name: local, module: mod}
	if v.unordered && len(v.nodes) > 1 {
		for _, n := range v.nodes {
			if !n.isIdentityref() {
				return unknownVal
			}
		}
	}
	for _, n := range v.nodes {
		if !n.isIdentityref() {
			if n.sn != nil && n.sn.kind == ysAnydata {
				return unknownVal
			}
			return boolVal(false)
		}
		if n.dummy {
			continue
		}
		id, ok := n.yi.val.(ysIdent)
		if !ok {
			return unknownVal
		}
		if orSelf && id == base || c.ys.m.isDerivedFrom(id, base) {
			return boolVal(true)
		}
	}
	return boolVal(false)
}

func (n *xnode) isIdentityref() bool {
	return n.sn != nil && n.sn.typ != nil && n.sn.typ.kind == yang.Yidentityref && (n.sn.kind == ysLeaf || n.sn.kind == ysLeafList)
}

// moduleName is the module a module or submodule belongs to.
func moduleName(m *yang.Module) string {
	if m.Kind() == "submodule" && m.BelongsTo != nil {
		return m.BelongsTo.Name
	}
	return m.Name
}

// ysSum is yangson's sum(): float(sum(n.value for n in ns)), NaN on a
// TypeError.
func (c *xctx) ysSum(nodes []*xnode) xval {
	total := new(big.Rat)
	decimal := false
	for _, n := range nodes {
		if n.dummy || n.isInternal() {
			return numVal(math.NaN())
		}
		if n.yi == nil || n.sn.kind == ysAnydata {
			return unknownVal
		}
		switch x := n.yi.val.(type) {
		case bool:
			if x {
				total.Add(total, big.NewRat(1, 1))
			}
		case ysInt:
			total.Add(total, new(big.Rat).SetInt(x.v))
		case ysDecimal:
			decimal = true
			total.Add(total, x.r)
		case string, ysEmpty, ysIdent, ysBits, ysBinary:
			return numVal(math.NaN())
		default:
			return unknownVal
		}
	}
	if decimal && len(total.FloatString(30)) > 40 {
		return unknownVal // Decimal's context rounds to 28 digits
	}
	f, _ := total.Float64()
	if math.IsInf(f, 0) {
		return unknownVal // OverflowError
	}
	return numVal(f)
}

// unicodeIsSpace is kept for the record mode's checks.
var _ = unicode.IsSpace
