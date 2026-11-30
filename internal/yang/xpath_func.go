package yang

import (
	"math"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/openconfig/goyang/pkg/yang"
)

// The XPath functions of yangson (xpathast.py's Func classes), in both
// evaluation modes (see xpath.go).

type xFunc struct {
	name string
	args []xexpr
}

// str is the string conversion of v in c's mode.
func (c *xctx) str(v xval) (string, bool) {
	if c.ys != nil {
		return pyString(v)
	}
	return toString(v)
}

// num is the number conversion of v in c's mode.
func (c *xctx) num(v xval) (float64, bool) {
	if c.ys != nil {
		return pyFloatOf(c, v)
	}
	return xpathNumber(v)
}

// first is a node-set's first node: nil for an empty one; ok is false when
// v is not a node-set or its order is not known.
func first(v xval) (n *xnode, ok bool) {
	if v.kind != xNodes {
		return nil, false
	}
	if len(v.nodes) == 0 {
		return nil, true
	}
	if v.unordered && len(v.nodes) > 1 {
		return nil, false
	}
	return v.nodes[0], true
}

func (e *xFunc) eval(c *xctx) xval {
	arg := func(i int) xval { return e.args[i].eval(c) }
	// self is the argument of a function that defaults to the context
	// node.
	self := func() xval {
		if len(e.args) == 0 {
			return nodesVal([]*xnode{c.node}, false)
		}
		return arg(0)
	}
	strArg := func(i int) (string, bool) { return c.str(arg(i)) }
	py := c.ys != nil
	switch e.name {
	case "true":
		return boolVal(true)
	case "false":
		return boolVal(false)
	case "not":
		if py {
			return triVal(pyTruth(arg(0)).not())
		}
		return triVal(toBool(arg(0)).not())
	case "boolean":
		v := arg(0)
		if (v.kind == xNumber || v.kind == xInt) && math.IsNaN(v.n) {
			return boolVal(false)
		}
		if py {
			return triVal(pyTruth(v))
		}
		return triVal(toBool(v))
	case "current":
		return nodesVal([]*xnode{c.origin}, false)
	case "position":
		if !py && c.inPred {
			return unknownVal
		}
		return xval{kind: xInt, n: float64(c.pos)}
	case "last":
		if !py && c.inPred {
			// yangson's predicates count positions in the node-set of
			// the whole path, XPath's in each step's.
			return unknownVal
		}
		return numVal(float64(c.size))
	case "count":
		v := arg(0)
		if v.kind != xNodes {
			return unknownVal
		}
		return numVal(float64(len(v.nodes)))
	case "string":
		var s string
		var ok bool
		if py && len(e.args) == 0 {
			s, ok = pyNodeStr(c.node)
		} else {
			s, ok = c.str(self())
		}
		if !ok {
			return unknownVal
		}
		return strVal(s)
	case "number":
		if py && len(e.args) == 0 {
			f, kind := pyNodeFloat(c.node)
			switch kind {
			case pyFloatOK:
				return numVal(f)
			case pyValueError:
				return numVal(math.NaN())
			}
			return unknownVal
		}
		n, ok := c.num(self())
		if !ok {
			return unknownVal
		}
		return numVal(n)
	case "string-length":
		var s string
		var ok bool
		if py && len(e.args) == 0 {
			s, ok = pyNodeStr(c.node)
		} else {
			s, ok = c.str(self())
		}
		if !ok {
			return unknownVal
		}
		return numVal(float64(utf8.RuneCountInString(s)))
	case "contains", "starts-with", "substring-before", "substring-after":
		a, ok1 := strArg(0)
		if !ok1 {
			return unknownVal
		}
		b, ok2 := strArg(1)
		if !ok2 {
			return unknownVal
		}
		switch e.name {
		case "contains":
			return boolVal(strings.Contains(a, b))
		case "starts-with":
			return boolVal(strings.HasPrefix(a, b))
		case "substring-before":
			if i := strings.Index(a, b); i >= 0 {
				return strVal(a[:i])
			}
			return strVal("")
		}
		if i := strings.Index(a, b); i >= 0 {
			return strVal(a[i+len(b):])
		}
		return strVal("")
	case "concat":
		var sb strings.Builder
		for i := range e.args {
			s, ok := strArg(i)
			if !ok {
				return unknownVal
			}
			sb.WriteString(s)
		}
		return strVal(sb.String())
	case "substring":
		return c.substring(e)
	case "translate":
		s, ok1 := strArg(0)
		if !ok1 {
			return unknownVal
		}
		old, ok2 := strArg(1)
		if !ok2 {
			return unknownVal
		}
		repl, ok3 := strArg(2)
		if !ok3 {
			return unknownVal
		}
		r, ok := translate(s, old, repl, py)
		if !ok {
			return unknownVal
		}
		return strVal(r)
	case "normalize-space":
		var s string
		var ok bool
		if py && len(e.args) == 0 {
			s, ok = pyNodeStr(c.node)
		} else {
			s, ok = c.str(self())
		}
		if !ok {
			return unknownVal
		}
		if !py {
			for _, r := range s {
				if isPySpace(r) && r != ' ' && r != '\t' && r != '\n' && r != '\r' {
					return unknownVal // Python's whitespace, not XML's
				}
			}
		}
		return strVal(strings.Join(strings.FieldsFunc(s, isPySpace), " "))
	case "floor", "ceiling", "round":
		x, ok := c.num(arg(0))
		if !ok {
			return unknownVal
		}
		if e.name == "round" {
			return numVal(xpathRound(x))
		}
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return unknownVal // yangson's math.floor raises
		}
		var r float64
		if e.name == "floor" {
			r = math.Floor(x)
		} else {
			r = math.Ceil(x)
		}
		if r == 0 {
			if py {
				r = 0 // float(int): no negative zero
			} else if math.Signbit(r) {
				return unknownVal
			}
		}
		return numVal(r)
	case "sum":
		return c.sum(arg(0))
	case "local-name", "name":
		v := self()
		n, ok := first(v)
		if !ok {
			return unknownVal
		}
		if n == nil {
			return strVal("")
		}
		if !py {
			if e.name == "name" || n.parent == nil {
				return unknownVal
			}
			name := n.name
			if n.dummy {
				name = c.dummyName
			}
			if name == "" {
				return unknownVal
			}
			return strVal(name)
		}
		name, ok := c.ysName(n)
		if !ok {
			return unknownVal
		}
		if e.name == "local-name" {
			if _, local, ok := strings.Cut(name, ":"); ok {
				name = local
			}
		}
		return strVal(name)
	case "deref":
		if !py {
			return unknownVal
		}
		return c.ysDeref(arg(0))
	case "enum-value":
		return c.enumValue(arg(0))
	case "bit-is-set":
		return c.bitIsSet(arg(0), e.args[1])
	case "re-match":
		s, ok1 := strArg(0)
		if !ok1 {
			return unknownVal
		}
		p, ok2 := strArg(1)
		if !ok2 {
			return unknownVal
		}
		return triVal(reMatch(s, p, py))
	case "derived-from", "derived-from-or-self":
		if py {
			return c.ysDerivedFrom(arg(0), e.args[1], e.name == "derived-from-or-self")
		}
		return triVal(derivedFrom(c, arg(0), arg(1), e.name == "derived-from-or-self"))
	}
	return unknownVal
}

// xpathRound is XPath's round(), which yangson's (Decimal's
// to_integral_value, half up above 0, half down below) agrees with: the
// closest integer, a half rounded towards positive infinity, -0 for a
// number in [-0.5, 0).
func xpathRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == math.Trunc(x) {
		return x
	}
	f := math.Floor(x)
	r := f
	if x-f >= 0.5 {
		r = f + 1
	}
	if r == 0 && x < 0 {
		return math.Copysign(0, -1)
	}
	return r
}

// substring is yangson's substring() (Python's round() and slicing),
// which over a record must agree with XPath's.
func (c *xctx) substring(e *xFunc) xval {
	s, ok := c.str(e.args[0].eval(c))
	if !ok {
		return unknownVal
	}
	start, ok := c.num(e.args[1].eval(c))
	if !ok {
		return unknownVal
	}
	hasLen := len(e.args) == 3
	var length float64
	if hasLen {
		if length, ok = c.num(e.args[2].eval(c)); !ok {
			return unknownVal
		}
	}
	r := []rune(s)
	py, pyOK := pySubstring(r, start, length, hasLen)
	if c.ys != nil {
		if !pyOK {
			return unknownVal
		}
		return strVal(py)
	}
	x := xpathSubstring(r, start, length, hasLen)
	if !pyOK || py != x {
		return unknownVal
	}
	return strVal(x)
}

// pyRound is Python's round() of a float to an int (half to even); ok is
// false where it raises (NaN, infinity).
func pyRound(x float64) (int64, bool) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 1<<62 {
		return 0, false
	}
	return int64(math.RoundToEven(x)), true
}

func pySlice(r []rune, i, j int64) string {
	n := int64(len(r))
	clamp := func(k int64) int64 {
		if k < 0 {
			k += n
			if k < 0 {
				k = 0
			}
		}
		if k > n {
			k = n
		}
		return k
	}
	i, j = clamp(i), clamp(j)
	if i >= j {
		return ""
	}
	return string(r[i:j])
}

func pySubstring(r []rune, start, length float64, hasLen bool) (string, bool) {
	rs, ok := pyRound(start)
	if !ok {
		if math.IsNaN(start) || math.IsInf(start, 0) {
			if hasLen || !math.IsInf(start, -1) {
				return "", true
			}
			return string(r), true
		}
		return "", false
	}
	st := rs - 1
	if st < 0 {
		st = 0
	}
	if !hasLen {
		return pySlice(r, st, int64(len(r))), true
	}
	rl, ok := pyRound(length)
	if !ok {
		if math.IsNaN(length) || math.IsInf(length, 0) {
			if math.IsInf(length, 1) {
				return pySlice(r, st, int64(len(r))), true
			}
			return "", true
		}
		return "", false
	}
	return pySlice(r, st, rs-1+rl), true
}

// xpathSubstring is XPath 1.0's substring().
func xpathSubstring(r []rune, start, length float64, hasLen bool) string {
	rs := xpathRound(start)
	end := math.Inf(1)
	if hasLen {
		end = rs + xpathRound(length)
	}
	var sb strings.Builder
	for i, ch := range r {
		p := float64(i + 1)
		if p >= rs && p < end {
			sb.WriteRune(ch)
		}
	}
	return sb.String()
}

// translate is yangson's translate(): str.translate with
// str.maketrans(old[:len(new)], new, old[len(new):]), new cut to old's
// length. Over a record (py false) a character repeated in old, where
// XPath and Python differ, is unknown.
func translate(s, old, repl string, py bool) (string, bool) {
	o, n := []rune(old), []rune(repl)
	if len(n) > len(o) {
		n = n[:len(o)]
	}
	m := map[rune]rune{}
	del := map[rune]bool{}
	seen := map[rune]bool{}
	for i, ch := range o {
		if seen[ch] && !py {
			return "", false
		}
		seen[ch] = true
		if i < len(n) {
			m[ch] = n[i]
			delete(del, ch)
		}
	}
	for _, ch := range o[len(n):] {
		del[ch] = true
	}
	var sb strings.Builder
	for _, ch := range s {
		if del[ch] {
			continue
		}
		if t, ok := m[ch]; ok {
			sb.WriteRune(t)
		} else {
			sb.WriteRune(ch)
		}
	}
	return sb.String(), true
}

// sum is yangson's sum(): float(sum of the nodes' values), NaN when Python
// can't add them. Over a record only integer leaves, which XPath sums
// alike, are known.
func (c *xctx) sum(v xval) xval {
	if v.kind != xNodes {
		return unknownVal
	}
	if c.ys != nil {
		return c.ysSum(v.nodes)
	}
	total := new(big.Rat)
	for _, n := range v.nodes {
		if !isNumericLeaf(n) || n.entry.Type.Kind == yang.Ydecimal64 {
			return unknownVal
		}
		s, ok := stringValue(n)
		if !ok {
			return unknownVal
		}
		r, ok := new(big.Rat).SetString(s)
		if !ok {
			return unknownVal
		}
		total.Add(total, r)
	}
	f, exact := total.Float64()
	if !exact || math.Abs(f) > 1<<53 {
		return unknownVal
	}
	return numVal(f)
}

// enumValue is enum-value(): the value of the first node's enum.
func (c *xctx) enumValue(v xval) xval {
	n, ok := first(v)
	if !ok {
		return unknownVal
	}
	if n == nil {
		return numVal(math.NaN())
	}
	if c.ys != nil {
		return c.ysEnumValue(n)
	}
	if n.dummy || n.entry == nil || n.entry.Type == nil {
		return unknownVal
	}
	t := n.entry.Type
	switch t.Kind {
	case yang.Yenum:
		s, ok := n.value.(string)
		if !ok || t.Enum == nil {
			return unknownVal
		}
		val, ok := t.Enum.NameMap()[s]
		if !ok {
			return unknownVal
		}
		return numVal(float64(val))
	case yang.Yunion, yang.Yleafref:
		return unknownVal
	}
	if n.entry.Dir != nil {
		return unknownVal
	}
	return numVal(math.NaN())
}

// bitIsSet is bit-is-set(): whether the first node's value has the bit
// (yangson: whether the bit name is "in" the Python value).
func (c *xctx) bitIsSet(v xval, bitExpr xexpr) xval {
	if v.kind != xNodes {
		return unknownVal
	}
	bit, ok := c.str(bitExpr.eval(c))
	if !ok {
		return unknownVal
	}
	n, ok := first(v)
	if !ok {
		return unknownVal
	}
	if n == nil {
		return boolVal(false)
	}
	if c.ys != nil {
		return c.ysBitIsSet(n, bit)
	}
	if n.dummy || n.entry == nil || n.entry.Type == nil {
		return unknownVal
	}
	switch n.entry.Type.Kind {
	case yang.Ybits:
		s, ok := stringValue(n)
		if !ok {
			return unknownVal
		}
		for _, b := range strings.Fields(s) {
			if b == bit {
				return boolVal(true)
			}
		}
		return boolVal(false)
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64, yang.Ydecimal64, yang.Ybool:
		return boolVal(false)
	}
	return unknownVal
}

// reMatch is re-match(): whether s matches the XSD regular expression p,
// as yangson matches it (Python's re.match of elementpath's
// translation); over a record (py false) XSD's own semantics must agree.
func reMatch(s, p string, py bool) tri {
	cp := compileYangsonPattern(p)
	if cp.kind != ysPatternOK {
		return triUnknown
	}
	got := cp.re.MatchString(s)
	if py {
		return triOf(got)
	}
	xp := compilePattern(p)
	if xp.err != nil || xp.re.MatchString(s) != got {
		return triUnknown
	}
	return triOf(got)
}

// derivedFrom is RFC 7950 10.4.1-2 over a record: whether any node of
// nodes is an identityref whose identity is derived from the identity
// ident names (or is it, with orSelf). ident's prefix is the expression's
// module's.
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
	identityrefs := 0
	for _, n := range nodes.nodes {
		if n.dummy || n.entry == nil || n.entry.Type != nil && n.entry.Type.Kind == yang.Yidentityref {
			identityrefs++
		}
	}
	if identityrefs == 0 {
		return triFalse // no identityref, in yangson and XPath alike
	}
	result := triFalse
	for _, n := range nodes.nodes {
		if !n.dummy && n.entry != nil && (n.entry.Type == nil || n.entry.Type.Kind != yang.Yidentityref) {
			// yangson's derived-from is false at the first node that
			// is not an identityref; XPath's goes on.
			return triUnknown
		}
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
