package yang

import (
	"encoding/base64"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/openconfig/goyang/pkg/yang"
)

// The comparisons and string values over a record (see xpath.go).

// compareVals compares a and b as XPath 1.0 does (section 3.4): a node-set
// compares true when any of its nodes does. Where yangson compares
// otherwise, it is unknown (see the top of the file).
func compareVals(op string, a, b xval) tri {
	if a.kind == xUnknown || b.kind == xUnknown {
		return triUnknown
	}
	// position() is a Python int, which compares as the float.
	if a.kind == xInt {
		a.kind = xNumber
	}
	if b.kind == xInt {
		b.kind = xNumber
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
		// A number: yangson compares an integer or decimal64 leaf's
		// number with it, and finds any other value unequal, where XPath
		// compares the number of its string. They agree for an integer or
		// decimal64 leaf, and for a string that is no number.
		if isNumericLeaf(n) {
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
	f, isFloat := pyParseFloat(s)
	switch {
	case math.IsNaN(n) && !isFloat:
		return n, true // no number to either
	case !math.IsNaN(n) && isFloat && n == f:
		return n, true
	}
	return 0, false
}

// maybePythonFloat reports whether Python's float() may read s, which
// XPath doesn't read as a number: it has a digit, or names infinity or
// NaN.
func maybePythonFloat(s string) bool {
	l := strings.ToLower(s)
	return strings.ContainsAny(s, "0123456789") || strings.Contains(l, "inf") || strings.Contains(l, "nan")
}

// isNumericLeaf reports whether n is an integer or decimal64 leaf (a
// Python number in yangson, other than a boolean).
func isNumericLeaf(n *xnode) bool {
	if n.dummy || n.entry == nil || n.entry.Type == nil {
		return false
	}
	switch n.entry.Type.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64, yang.Ydecimal64:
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
			return strconv.FormatFloat(f+0, 'f', -1, 64), true // -0 is 0
		}
		return "", false
	case yang.Yempty:
		if l, ok := value.([]interface{}); ok && len(l) == 1 && l[0] == nil {
			return "", true
		}
		return "", value == nil
	case yang.Ydecimal64:
		return decimal64Canonical(value, t.FractionDigits)
	case yang.Ybits:
		return bitsCanonical(value, t)
	case yang.Ybinary:
		s, ok := value.(string)
		if !ok {
			return "", false
		}
		b, err := base64.StdEncoding.Strict().DecodeString(s)
		if err != nil {
			return "", false
		}
		return base64.StdEncoding.EncodeToString(b), true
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

var decimal64Re = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// decimal64Canonical is the canonical string (RFC 7950 9.3.2) of a
// decimal64 leaf's JSON value, a string (RFC 7951 6.1) of at most fd
// fraction digits.
func decimal64Canonical(value interface{}, fd int) (string, bool) {
	s, ok := value.(string)
	if !ok || !decimal64Re.MatchString(s) {
		return "", false
	}
	if _, frac, ok := strings.Cut(s, "."); ok && len(frac) > fd {
		return "", false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return "", false
	}
	return decimalCanonical(ysDecimal{r: r, fd: fd}), true
}

// bitsCanonical is the canonical string of a bits leaf's JSON value: its
// bits in the order of their positions, separated by a space.
func bitsCanonical(value interface{}, t *yang.YangType) (string, bool) {
	s, ok := value.(string)
	if !ok || t.Bit == nil {
		return "", false
	}
	for _, r := range s {
		if r > 0x7f && unicode.IsSpace(r) || r == '\v' || r == '\f' {
			return "", false // whitespace XML doesn't separate on
		}
	}
	names := strings.Fields(s)
	pos := t.Bit.NameMap()
	seen := map[string]bool{}
	for _, n := range names {
		if _, ok := pos[n]; !ok || seen[n] {
			return "", false
		}
		seen[n] = true
	}
	sort.Slice(names, func(i, j int) bool { return pos[names[i]] < pos[names[j]] })
	return strings.Join(names, " "), true
}

// recordStep is a step's node-set from n over a record (before its
// predicates).
func (c *xctx) recordStep(e *xStep, n *xnode) xval {
	isLeaf := !n.dummy && n.entry != nil && n.entry.Dir == nil && n.parent != nil
	switch e.axis {
	case axChild:
		if e.qn.kind != qnName {
			if isLeaf {
				return nodesVal(nil, false) // a leaf has no children
			}
			// The children the record doesn't hold may exist.
			return unknownVal
		}
		kids, known := c.children(n, e.qn, nil)
		if !known {
			return unknownVal
		}
		return nodesVal(kids, false)
	case axSelf:
		if e.qn.kind != qnName {
			return nodesVal([]*xnode{n}, false)
		}
		match, known := c.nameMatches(n, e.qn)
		if !known {
			return unknownVal
		}
		if !match {
			return nodesVal(nil, false)
		}
		return nodesVal([]*xnode{n}, false)
	case axParent:
		if n.root && e.qn.kind != qnName {
			return nodesVal(nil, false) // the root has no parent
		}
		if e.qn.kind == qnName || n.parent == nil {
			// yangson fails on a named parent step; above the record the
			// tree is not known.
			return unknownVal
		}
		return nodesVal([]*xnode{n.parent}, false)
	case axDescendant, axDescendantOrSelf:
		if !isLeaf {
			return unknownVal
		}
		if e.axis == axDescendant {
			return nodesVal(nil, false)
		}
		if e.qn.kind == qnName {
			match, known := c.nameMatches(n, e.qn)
			if !known {
				return unknownVal
			}
			if !match {
				return nodesVal(nil, false)
			}
		}
		return nodesVal([]*xnode{n}, false)
	case axFollowingSibling, axPrecedingSibling:
		// Only list and leaf-list entries have siblings in yangson.
		if n.parent == nil || n.name == "" || n.dummy {
			return unknownVal
		}
		if n.index < 0 {
			return nodesVal(nil, false)
		}
		if e.qn.kind == qnName {
			match, known := c.nameMatches(n, e.qn)
			if !known {
				return unknownVal
			}
			if !match {
				return nodesVal(nil, false)
			}
		}
		all, known := c.children(n.parent, xqname{kind: qnName, name: n.name, prefix: "\x00"}, nil)
		if !known {
			return unknownVal
		}
		var out []*xnode
		if e.axis == axFollowingSibling {
			out = append(out, all[n.index+1:]...)
			return nodesVal(out, false)
		}
		for i := n.index - 1; i >= 0; i-- {
			out = append(out, all[i])
		}
		// yangson's are nearest first, not in document order.
		return nodesVal(out, len(out) > 1)
	}
	// The ancestors leave the record; yangson fails on the attribute
	// axis.
	return unknownVal
}

// qnModule is the module of the names a name test matches: its prefix's,
// or the default namespace. ok is false when that is not known.
func (c *xctx) qnModule(qn xqname) (string, bool) {
	if qn.prefix == "" {
		return c.defNS, c.defNS != ""
	}
	if c.module == nil {
		return "", false
	}
	mod := yang.FindModuleByPrefix(c.module, qn.prefix)
	if mod == nil {
		return "", false
	}
	if mod.Kind() == "submodule" && mod.BelongsTo != nil {
		return mod.BelongsTo.Name, true
	}
	return mod.Name, true
}

// entryModule is the module of the data node entry is: its namespace.
func entryModule(entry *yang.Entry) (string, bool) {
	m, err := entry.InstantiatingModule()
	return m, err == nil && m != ""
}

// entryModule is entryModule(entry), cached for the walker.
func (c *xctx) entryModule(entry *yang.Entry) (string, bool) {
	if c.modules == nil {
		return entryModule(entry)
	}
	m, ok := c.modules[entry]
	if !ok {
		m, _ = entryModule(entry)
		c.modules[entry] = m
	}
	return m, m != ""
}

// nameMatches reports whether n's name is the name test's.
func (c *xctx) nameMatches(n *xnode, qn xqname) (match, known bool) {
	name := n.name
	if n.dummy {
		name = c.dummyName
	}
	if name == "" || n.entry == nil {
		return false, false
	}
	if name != qn.name {
		return false, true
	}
	want, ok1 := c.qnModule(qn)
	have, ok2 := c.entryModule(n.entry)
	if !ok1 || !ok2 {
		return false, false
	}
	return want == have, true
}

// children appends n's children the name test qn names to kids. known is
// false when they are not known: n is not in the schema, or the record
// doesn't hold the node. A prefix of "\x00" skips the namespace check.
func (c *xctx) children(n *xnode, qn xqname, kids []*xnode) ([]*xnode, bool) {
	name := qn.name
	if c.dummy != nil && name == c.dummyName && c.isDummyParent(n) {
		if qn.prefix != "\x00" {
			match, known := c.nameMatches(c.dummy, qn)
			if !known {
				return kids, false
			}
			if !match {
				return kids, true
			}
		}
		return append(kids, c.dummy), true
	}
	if n.dummy {
		// The dummy has no children (RFC 7950 7.21.5); yangson's dummy
		// is a value, not an object, so this is left unknown.
		return kids, false
	}
	m, ok := n.value.(map[string]interface{})
	holder := n.entry
	if n.root && c.doc != nil && qn.prefix != "\x00" {
		// The root of a whole document: the module the name test names
		// holds the node.
		mod, known := c.qnModule(qn)
		if !known {
			return kids, false
		}
		if m, holder, ok = c.doc.module(mod, m); holder == nil {
			return kids, true // no module of the document: no node
		}
	}
	if !ok {
		if n.entry != nil && n.entry.Dir == nil {
			return kids, true // a leaf has no children
		}
		return kids, false
	}
	child, ok := lookupChild(holder, name)
	if !ok {
		return kids, false
	}
	if qn.prefix != "\x00" {
		want, ok1 := c.qnModule(qn)
		have, ok2 := c.entryModule(child)
		if !ok1 || !ok2 {
			return kids, false
		}
		if want != have {
			// A node of another namespace: no node, in yangson and in
			// XPath alike.
			return kids, true
		}
	}
	v, present := m[name]
	if present && c.hide[name] && dataIdentity(m) == c.hideData {
		present = false // a path value: not in the output (#956)
	}
	if !present && c.doc != nil {
		// A whole document: another module's data is as RFC 7951 has
		// it, where a node of an augment's module is "<module>:<name>".
		if cm, ok := c.entryModule(child); ok {
			v, present = m[cm+":"+name]
		}
		if !present {
			return c.doc.absent(c, n, holder, name, child, kids)
		}
	}
	if !present {
		if c.held != nil {
			// A must over a record that holds all its data (#931).
			return c.held.absent(c, n, holder, name, child, kids)
		}
		// An absent node is not known to be absent: another group, input
		// or processing step may provide it, a leaf may have a default
		// (yangson evaluates with it), and a non-presence container
		// exists whenever its parent does.
		return kids, false
	}
	l, isList := v.([]interface{})
	if !isList || !(child.IsList() || child.IsLeafList()) {
		l = []interface{}{v}
		isList = false
	}
	if !c.count(len(l)) {
		return kids, false
	}
	if len(l) == 1 && len(kids) == 0 {
		// One child, and its node-set, in one allocation.
		k := &struct {
			n xnode
			s [1]*xnode
		}{n: xnode{value: l[0], entry: child, parent: n, name: name, index: -1}}
		if isList {
			k.n.index = 0
		}
		k.s[0] = &k.n
		return k.s[:], true
	}
	made := make([]xnode, len(l))
	for i, item := range l {
		made[i] = xnode{value: item, entry: child, parent: n, name: name, index: -1}
		if isList {
			made[i].index = int32(i)
		}
		kids = append(kids, &made[i])
	}
	return kids, true
}
