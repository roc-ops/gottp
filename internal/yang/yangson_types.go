package yang

import (
	"encoding/base64"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/openconfig/goyang/pkg/yang"
)

// The data types of validate_yangson's port, as yangson's DataType
// classes (datatype.py) treat them: fromRaw is from_raw, which accepts a
// raw (RFC 7951 JSON, here Python TTP's result) value of the right kind
// and cooks it; contains is __contains__, which checks the cooked value's
// restrictions and gives yangson's error tag and message.

// Cooked values. A string, an enumeration and a boolean are themselves;
// the others are these types.
type (
	// ysInt is an integer of any integer type.
	ysInt struct{ v *big.Int }
	// ysEmpty is the value of an empty leaf.
	ysEmpty struct{}
	// ysDecimal is a decimal64 value, quantized to the type's fraction
	// digits.
	ysDecimal struct {
		r  *big.Rat
		fd int
		// negZero: the value is zero with a minus sign, which Python's
		// str() of the Decimal keeps ("-0.00"); it equals zero.
		negZero bool
	}
	// ysIdent is an identityref value.
	ysIdent struct{ name, module string }
	// ysBits is a bits value.
	ysBits []string
	// ysBinary is a binary value.
	ysBinary []byte
)

// ysType is a leaf's or leaf-list's type.
type ysType struct {
	kind    yang.TypeKind
	name    string // the typedef the type is derived from, "" for a built-in type
	yt      *yang.YangType
	members []*ysType // a union's
	ref     *ysType   // a leafref's target type
	refPath string
	// refExpr is the leafref path, parsed; refNode is where it is
	// written (its prefixes), refNS the leaf's module.
	refExpr  xexpr
	refNode  yang.Node
	refNS    string
	required bool // a leafref's or instance-identifier's require-instance
	enums    map[string]bool
	bits     map[string]bool
	bases    []ysIdent // an identityref's
	// items are an enumeration's enums or a bits type's bits, with
	// yangson's values and positions.
	items    *itemSet
	ns       string // the module of the leaf, an unprefixed identityref's
	patterns []ysPattern
	length   yang.YangRange
	lenTag   string
	lenMsg   string
	rng      yang.YangRange // nil: the base type's range
	rngTag   string
	rngMsg   string
	fd       int
	model    *YangsonModel
	// bad is set when gottp can't check values of the type as yangson
	// does.
	bad *UnsupportedError
}

type ysPattern struct {
	pattern string
	re      *regexp.Regexp
	invert  bool
	tag     string
	msg     string
}

// newType makes the ysType of yt, the type of entry (node n).
func (m *YangsonModel) newType(yt *yang.YangType, entry *yang.Entry, n *ysNode) (*ysType, *UnsupportedError) {
	return m.makeType(yt, entry, n.ns, 0)
}

func (m *YangsonModel) makeType(yt *yang.YangType, entry *yang.Entry, ns string, depth int) (*ysType, *UnsupportedError) {
	if yt == nil {
		return nil, unsupported("node %s has no type", entry.Name)
	}
	if depth > 16 {
		return nil, unsupported("the leafref chain of node %s", entry.Name)
	}
	t := &ysType{kind: yt.Kind, yt: yt, ns: ns, model: m, fd: yt.FractionDigits}
	if yt.Name != yt.Kind.String() {
		t.name = yt.Name
	}
	bad := func(format string, args ...interface{}) {
		if t.bad == nil {
			t.bad = unsupported(format, args...)
		}
	}
	// An oc-ext:posix-pattern (goyang's POSIXPattern) is an extension
	// statement, which yangson ignores: it checks the type's pattern
	// statements only, and so does gottp.
	switch yt.Kind {
	case yang.Ystring:
		for _, p := range yt.Pattern {
			cp := compileYangsonPattern(p)
			switch cp.kind {
			case ysPatternInvalid:
				// elementpath's RegexError: yangson's DataModel raises
				// InvalidArgument when it builds the type.
				m.loadError(p, &PythonError{Type: "yangson.exceptions.InvalidArgument", Message: p})
				bad("pattern '%s' of node %s: %s", p, entry.Name, cp.why)
				continue
			case ysPatternLoadUnknown:
				m.loadError(p, unsupported("validate_yangson: pattern '%s' of node %s: %s, so gottp can't tell whether yangson loads the data model", p, entry.Name, cp.why))
				bad("pattern '%s' of node %s: %s", p, entry.Name, cp.why)
				continue
			case ysPatternValueUnsupported:
				bad("validate_yangson can't check pattern '%s' of node %s: %s", p, entry.Name, cp.why)
				continue
			}
			invert, ambiguous := m.ms.patternModifier(p)
			if ambiguous {
				bad("pattern '%s' of node %s is used both with and without 'modifier invert-match'", p, entry.Name)
				continue
			}
			yp := ysPattern{pattern: p, re: cp.re, invert: invert, msg: "pattern '" + p + "'"}
			if pt := findPatternStmt(yt.Base, p); pt != nil {
				if pt.ErrorAppTag != nil {
					yp.tag = pt.ErrorAppTag.Name
				}
				if pt.ErrorMessage != nil {
					yp.msg = pt.ErrorMessage.Name
				}
			}
			t.patterns = append(t.patterns, yp)
		}
		t.length = yt.Length
		t.lenMsg = "invalid length"
		if yt.Base != nil && yt.Base.Length != nil {
			if yt.Base.Length.ErrorAppTag != nil {
				t.lenTag = yt.Base.Length.ErrorAppTag.Name
			}
			if yt.Base.Length.ErrorMessage != nil {
				t.lenMsg = yt.Base.Length.ErrorMessage.Name
			}
		}
	case yang.Ybinary:
		t.length = yt.Length
		t.lenMsg = "invalid length"
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64, yang.Ydecimal64:
		if yt.Kind == yang.Ydecimal64 && (t.fd < 1 || t.fd > 18) {
			bad("the fraction-digits of node %s", entry.Name)
		}
		if len(yt.Range) > 0 && !sameRange(yt.Range, baseRange(yt.Kind, t.fd)) {
			t.rng = yt.Range
			t.rngMsg = "not in range"
			if yt.Base != nil && yt.Base.Range != nil {
				if yt.Base.Range.ErrorAppTag != nil {
					t.rngTag = yt.Base.Range.ErrorAppTag.Name
				}
				if yt.Base.Range.ErrorMessage != nil {
					t.rngMsg = yt.Base.Range.ErrorMessage.Name
				}
			}
		}
	case yang.Yenum, yang.Ybits:
		// yangson's enum and bit dicts: those whose if-features hold,
		// numbered as yangson numbers them.
		set, ok := typeItems(entry, yt, yt.Kind == yang.Ybits, m.evalFeature)
		if !ok {
			bad("the %s of node %s: gottp can't read its type statements, or evaluate their if-features", yt.Kind, entry.Name)
			break
		}
		t.items = set
		t.enums = map[string]bool{}
		for _, n := range set.names {
			t.enums[n] = true
		}
		if yt.Kind == yang.Ybits {
			t.bits, t.enums = t.enums, nil
		}
	case yang.Yidentityref:
		args, node, ok := identityrefBases(entry, yt)
		if !ok {
			bad("the identityref of node %s has no base gottp can resolve", entry.Name)
			break
		}
		// The bases goyang wasn't given (stripMultiBases).
		if path, mod := stmtPath(node); path != "" {
			if all := m.multiBases[mod][path]; all != nil {
				args = all
			}
		}
		for _, arg := range args {
			prefix, local, qualified := strings.Cut(arg, ":")
			mod := yang.RootNode(node)
			if qualified {
				mod = yang.FindModuleByPrefix(node, prefix)
			} else {
				local = arg
			}
			if mod == nil {
				bad("the base %s of the identityref of node %s", arg, entry.Name)
				break
			}
			t.bases = append(t.bases, ysIdent{name: local, module: moduleName(mod)})
		}
	case yang.Yleafref:
		t.refPath = yt.Path
		t.required = !yt.OptionalInstance
		t.refNS = ns
		t.refNode = entry.Node
		if yt.Base != nil && yt.Base.Path != nil {
			t.refNode = yt.Base
		}
		// yangson parses the path as an XPath expression, ignoring what
		// follows it.
		if e, err := parseXPathPrefix(yt.Path); err != nil {
			m.xpathError("leafref path %q of node %s", yt.Path, entry.Name)
		} else {
			t.refExpr = e
			m.checkPrefixes(e, t.refNode, "leafref path %q of node %s", yt.Path, entry.Name)
		}
		target := entry.Find(stripPredicates(yt.Path))
		if target == nil || target.Type == nil {
			bad("the leafref path %q of node %s", yt.Path, entry.Name)
			break
		}
		tns, _ := target.InstantiatingModule()
		// yangson doesn't build the target's type for the leafref: its
		// patterns are the target node's.
		m.inRef++
		ref, err := m.makeType(target.Type, target, tns, depth+1)
		m.inRef--
		if err != nil {
			bad("%s", err.What)
		}
		t.ref = ref
	case yang.YinstanceIdentifier:
		bad("node %s is an instance-identifier, which validate_yangson's port doesn't check", entry.Name)
	case yang.Yunion:
		for _, mt := range yt.Type {
			member, err := m.makeType(mt, entry, ns, depth+1)
			if err != nil {
				bad("%s", err.What)
			}
			t.members = append(t.members, member)
		}
	case yang.Yempty, yang.Ybool:
	default:
		bad("the type %s of node %s", yt.Kind, entry.Name)
	}
	if t.bad != nil {
		return t, t.bad
	}
	return t, nil
}

// loadError records a pattern of a node's type that makes yangson's
// DataModel fail (or that gottp can't tell doesn't), when yangson builds
// the type.
func (m *YangsonModel) loadError(p string, err error) {
	if m.inRef > 0 {
		return
	}
	if m.patternErrs == nil {
		m.patternErrs = map[string]error{}
	}
	if _, ok := m.patternErrs[p]; !ok {
		m.patternErrs[p] = err
		m.patternOrder = append(m.patternOrder, p)
	}
}

// patternLoadError is the error yangson's DataModel raises for the
// patterns of the loaded modules, nil when it raises none: the
// InvalidArgument of a pattern elementpath rejects in a node's type. A
// pattern gottp can't tell about, one of a statement gottp doesn't build
// a type for (a typedef no node uses, an rpc's), and several
// InvalidArguments, of which yangson raises the first it builds, are an
// UnsupportedError.
func (m *YangsonModel) patternLoadError() error {
	var other []string
	collect := func(mods map[string]*yang.Module) {
		var walk func(st *yang.Statement)
		walk = func(st *yang.Statement) {
			if st == nil {
				return
			}
			if st.Keyword == "pattern" {
				if cp := compileYangsonPattern(st.Argument); cp.kind == ysPatternInvalid || cp.kind == ysPatternLoadUnknown {
					if _, built := m.patternErrs[st.Argument]; !built {
						other = append(other, st.Argument)
					}
				}
			}
			for _, sub := range st.SubStatements() {
				walk(sub)
			}
		}
		for _, mod := range mods {
			walk(mod.Source)
		}
	}
	collect(m.ms.mset.Modules)
	collect(m.ms.mset.SubModules)
	for _, p := range m.patternOrder {
		if _, ok := m.patternErrs[p].(*UnsupportedError); ok {
			return m.patternErrs[p]
		}
	}
	if len(other) > 0 {
		sort.Strings(other)
		return unsupported("validate_yangson: pattern '%s' is one elementpath (yangson's regular expressions) rejects or Python's re may, in a statement gottp doesn't build a type for, so gottp can't tell whether yangson loads the data model", other[0])
	}
	switch len(m.patternOrder) {
	case 0:
		return nil
	case 1:
		return m.patternErrs[m.patternOrder[0]]
	}
	return unsupported("validate_yangson: patterns '%s' and '%s' are ones elementpath (yangson's regular expressions) rejects; yangson's DataModel raises InvalidArgument for the first it builds, which gottp can't tell", m.patternOrder[0], m.patternOrder[1])
}

// findPatternStmt finds the pattern statement p in the type statement t.
func findPatternStmt(t *yang.Type, p string) *yang.Pattern {
	if t == nil {
		return nil
	}
	for _, pt := range t.Pattern {
		if pt != nil && pt.Name == p {
			return pt
		}
	}
	return nil
}

// stripPredicates removes the predicates of a leafref path.
func stripPredicates(p string) string {
	var b strings.Builder
	depth := 0
	for _, r := range p {
		switch {
		case r == '[':
			depth++
		case r == ']':
			depth--
		case depth == 0 && !unicode.IsSpace(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func numRat(n yang.Number) *big.Rat {
	r := new(big.Rat).SetInt(new(big.Int).SetUint64(n.Value))
	if n.FractionDigits > 0 {
		r.Quo(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n.FractionDigits)), nil)))
	}
	if n.Negative {
		r.Neg(r)
	}
	return r
}

// baseRange is the range of a built-in numeric type.
func baseRange(k yang.TypeKind, fd int) [2]*big.Rat {
	i := func(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }
	switch k {
	case yang.Yint8:
		return [2]*big.Rat{i("-128"), i("127")}
	case yang.Yint16:
		return [2]*big.Rat{i("-32768"), i("32767")}
	case yang.Yint32:
		return [2]*big.Rat{i("-2147483648"), i("2147483647")}
	case yang.Yint64:
		return [2]*big.Rat{i("-9223372036854775808"), i("9223372036854775807")}
	case yang.Yuint8:
		return [2]*big.Rat{i("0"), i("255")}
	case yang.Yuint16:
		return [2]*big.Rat{i("0"), i("65535")}
	case yang.Yuint32:
		return [2]*big.Rat{i("0"), i("4294967295")}
	case yang.Yuint64:
		return [2]*big.Rat{i("0"), i("18446744073709551615")}
	case yang.Ydecimal64:
		q := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(fd)), nil))
		lim := i("9223372036854775808")
		lo := new(big.Rat).Quo(new(big.Rat).Neg(lim), q)
		hi := new(big.Rat).Quo(new(big.Rat).Sub(lim, big.NewRat(1, 1)), q)
		return [2]*big.Rat{lo, hi}
	}
	return [2]*big.Rat{}
}

func sameRange(r yang.YangRange, b [2]*big.Rat) bool {
	if b[0] == nil {
		return false
	}
	return len(r) == 1 && numRat(r[0].Min).Cmp(b[0]) == 0 && numRat(r[0].Max).Cmp(b[1]) == 0
}

func inRanges(v *big.Rat, r yang.YangRange) bool {
	for _, x := range r {
		if v.Cmp(numRat(x.Min)) >= 0 && v.Cmp(numRat(x.Max)) <= 0 {
			return true
		}
	}
	return false
}

// yangType is yangson's yang_type(): the built-in type's name.
func (t *ysType) yangType() string {
	return t.kind.String()
}

// String is yangson's str() of the type: "name(base)" for a derived
// type.
func (t *ysType) String() string {
	if t.kind == yang.YinstanceIdentifier {
		return "instance-identifier"
	}
	if t.name != "" {
		return t.name + "(" + t.yangType() + ")"
	}
	return t.yangType()
}

// pyInt returns v as an integer when it is a Python int (not a bool).
func pyInt(v interface{}) (*big.Int, bool) {
	switch x := v.(type) {
	case int:
		return big.NewInt(int64(x)), true
	case int8:
		return big.NewInt(int64(x)), true
	case int16:
		return big.NewInt(int64(x)), true
	case int32:
		return big.NewInt(int64(x)), true
	case int64:
		return big.NewInt(x), true
	case uint:
		return new(big.Int).SetUint64(uint64(x)), true
	case uint8:
		return new(big.Int).SetUint64(uint64(x)), true
	case uint16:
		return new(big.Int).SetUint64(uint64(x)), true
	case uint32:
		return new(big.Int).SetUint64(uint64(x)), true
	case uint64:
		return new(big.Int).SetUint64(x), true
	case *big.Int:
		if x == nil {
			return nil, false
		}
		return new(big.Int).Set(x), true
	}
	return nil, false
}

// pyIntFromString is Python's int(s) for a str s, nil when it raises
// ValueError. A digit outside ASCII is unsupported.
func pyIntFromString(s string) (*big.Int, *UnsupportedError) {
	s = strings.TrimFunc(s, isPySpace)
	body := s
	if strings.HasPrefix(body, "+") || strings.HasPrefix(body, "-") {
		body = body[1:]
	}
	if body == "" {
		return nil, nil
	}
	var digits strings.Builder
	prevDigit := false
	for i, r := range body {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
			prevDigit = true
		case r == '_' && prevDigit && i+1 < len(body):
			prevDigit = false
		case unicode.IsDigit(r):
			return nil, unsupported("the integer %q has a digit outside ASCII", s)
		default:
			return nil, nil
		}
	}
	if !prevDigit {
		return nil, nil
	}
	n, ok := new(big.Int).SetString(digits.String(), 10)
	if !ok {
		return nil, nil
	}
	if strings.HasPrefix(s, "-") {
		n.Neg(n)
	}
	return n, nil
}

// isPySpace reports whether Python's str.strip() strips r.
func isPySpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x1f, 0x85:
		return true
	}
	return r > 0x7f && unicode.IsSpace(r)
}

// isStr reports whether v is a Python str.
func isStr(v interface{}) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// fromRaw is yangson's from_raw: the cooked value, or nil when raw is not
// of the type's kind.
func (t *ysType) fromRaw(raw interface{}) (interface{}, error) {
	if t.bad != nil {
		return nil, t.bad
	}
	switch t.kind {
	case yang.Ystring, yang.Yenum:
		if s, ok := isStr(raw); ok {
			return s, nil
		}
		return nil, nil
	case yang.Ybool:
		if b, ok := raw.(bool); ok {
			return b, nil
		}
		return nil, nil
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yuint8, yang.Yuint16, yang.Yuint32:
		if n, ok := pyInt(raw); ok {
			return ysInt{n}, nil
		}
		return nil, nil
	case yang.Yint64, yang.Yuint64:
		s, ok := isStr(raw)
		if !ok {
			return nil, nil
		}
		n, err := pyIntFromString(s)
		if err != nil {
			return nil, err
		}
		if n == nil {
			return nil, nil
		}
		return ysInt{n}, nil
	case yang.Ydecimal64:
		s, ok := isStr(raw)
		if !ok {
			return nil, nil
		}
		return parsePyDecimal(s, t.fd)
	case yang.Yempty:
		if l, ok := raw.([]interface{}); ok && len(l) == 1 && l[0] == nil {
			return ysEmpty{}, nil
		}
		return nil, nil
	case yang.Ybits:
		s, ok := isStr(raw)
		if !ok {
			return nil, nil
		}
		return ysBits(strings.FieldsFunc(s, isPySpace)), nil
	case yang.Ybinary:
		s, ok := isStr(raw)
		if !ok {
			return nil, nil
		}
		if !b64Chars.MatchString(s) {
			return nil, nil
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, nil
		}
		return ysBinary(b), nil
	case yang.Yidentityref:
		s, ok := isStr(raw)
		if !ok {
			return nil, nil
		}
		if p, local, ok := strings.Cut(s, ":"); ok {
			return ysIdent{name: local, module: p}, nil
		}
		return ysIdent{name: s, module: t.ns}, nil
	case yang.Yleafref:
		return t.ref.fromRaw(raw)
	case yang.Yunion:
		for _, m := range t.members {
			v, err := m.fromRaw(raw)
			if err != nil {
				return nil, err
			}
			if v == nil {
				continue
			}
			ok, _, _, err := m.contains(v)
			if err != nil {
				return nil, err
			}
			if ok {
				return v, nil
			}
		}
		return nil, nil
	}
	return nil, unsupported("values of type %s", t)
}

var b64Chars = regexp.MustCompile(`^[A-Za-z0-9+/]*={0,2}$`)

// contains is yangson's __contains__: whether the cooked value v meets the
// type's restrictions, and if not the error tag and message yangson
// raises with. tag "" is yangson's None (a leafref's).
func (t *ysType) contains(v interface{}) (ok bool, tag, msg string, err error) {
	if t.bad != nil {
		return false, "", "", t.bad
	}
	invalid := func(tag, msg string) (bool, string, string, error) {
		if tag == "" {
			tag = "invalid-type"
		}
		if msg == "" {
			msg = "expected " + t.String()
		}
		return false, tag, msg, nil
	}
	switch t.kind {
	case yang.Ystring:
		s, isS := v.(string)
		if !isS {
			return invalid("", "")
		}
		if len(t.length) > 0 && !inRanges(big.NewRat(int64(len([]rune(s))), 1), t.length) {
			return invalid(t.lenTag, t.lenMsg)
		}
		for _, p := range t.patterns {
			if p.re.MatchString(s) == p.invert {
				return invalid(p.tag, p.msg+": "+s)
			}
		}
		return true, "", "", nil
	case yang.Ybinary:
		b, isB := v.(ysBinary)
		if !isB {
			return invalid("", "")
		}
		if len(t.length) > 0 && !inRanges(big.NewRat(int64(len(b)), 1), t.length) {
			return invalid(t.lenTag, t.lenMsg)
		}
		return true, "", "", nil
	case yang.Ybool:
		if _, isB := v.(bool); isB {
			return true, "", "", nil
		}
		return invalid("", "")
	case yang.Yenum:
		if s, isS := v.(string); isS && t.enums[s] {
			return true, "", "", nil
		}
		return invalid("", "")
	case yang.Yempty:
		if _, isE := v.(ysEmpty); isE {
			return true, "", "", nil
		}
		return invalid("", "")
	case yang.Ybits:
		bits, isB := v.(ysBits)
		if !isB {
			return invalid("", "")
		}
		for _, b := range bits {
			if !t.bits[b] {
				return invalid("", "unknown bit "+b)
			}
		}
		return true, "", "", nil
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64,
		yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		n, isI := v.(ysInt)
		if !isI {
			return invalid("", "")
		}
		r := new(big.Rat).SetInt(n.v)
		if t.rng == nil {
			b := baseRange(t.kind, 0)
			if r.Cmp(b[0]) >= 0 && r.Cmp(b[1]) <= 0 {
				return true, "", "", nil
			}
			return invalid("", "")
		}
		if inRanges(r, t.rng) {
			return true, "", "", nil
		}
		return invalid(t.rngTag, t.rngMsg)
	case yang.Ydecimal64:
		d, isD := v.(ysDecimal)
		if !isD {
			return invalid("", "")
		}
		if t.rng == nil {
			b := baseRange(t.kind, t.fd)
			if d.r.Cmp(b[0]) >= 0 && d.r.Cmp(b[1]) <= 0 {
				return true, "", "", nil
			}
			return invalid("", "")
		}
		if inRanges(d.r, t.rng) {
			return true, "", "", nil
		}
		return invalid(t.rngTag, t.rngMsg)
	case yang.Yidentityref:
		id, isI := v.(ysIdent)
		if !isI {
			return invalid("", "")
		}
		for _, b := range t.bases {
			if !t.model.isDerivedFrom(id, b) {
				return invalid("", fmt.Sprintf("'%s:%s' not derived from '%s:%s'", id.module, id.name, b.module, b.name))
			}
		}
		return true, "", "", nil
	case yang.Yleafref:
		ok, _, _, err := t.ref.contains(v)
		return ok, "", "", err
	case yang.Yunion:
		for _, m := range t.members {
			ok, _, _, err := m.contains(v)
			if err != nil {
				return false, "", "", err
			}
			if ok {
				return true, "", "", nil
			}
		}
		// yangson's UnionType sets no error info.
		return false, "", "", nil
	}
	return false, "", "", unsupported("values of type %s", t)
}

// memberFor is the member type of a union whose values v is (the first
// that contains it), or t itself.
func (t *ysType) memberFor(v interface{}) *ysType {
	switch t.kind {
	case yang.Yleafref:
		return t.ref.memberFor(v)
	case yang.Yunion:
		for _, m := range t.members {
			if ok, _, _, err := m.contains(v); err == nil && ok {
				return m.memberFor(v)
			}
		}
		return nil
	}
	return t
}

// canonical is yangson's canonical_string of v.
func (t *ysType) canonical(v interface{}) (string, bool) {
	mt := t.memberFor(v)
	if mt == nil {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case ysInt:
		return x.v.String(), true
	case ysEmpty:
		return "", true
	case ysDecimal:
		return decimalCanonical(x), true
	case ysIdent:
		return x.module + ":" + x.name, true
	case ysBits:
		return mt.bitsCanonical(x), true
	case ysBinary:
		return base64.StdEncoding.EncodeToString(x), true
	}
	return "", false
}

// pyStr is Python's str() of a cooked value (an EntryValue's text).
func pyStr(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case ysInt:
		return x.v.String()
	case ysEmpty:
		return "(None,)"
	case ysDecimal:
		return decimalStr(x)
	case ysIdent:
		return "(" + pyStrRepr(x.name) + ", " + pyStrRepr(x.module) + ")"
	case ysBits:
		return pyTupleStr(x)
	case ysBinary:
		return pyBytesRepr(x)
	}
	return fmt.Sprint(v)
}

// pyRepr is Python's repr() of a cooked value.
func pyRepr(v interface{}) string {
	switch x := v.(type) {
	case string:
		return pyStrRepr(x)
	case ysDecimal:
		return "Decimal(" + pyStrRepr(decimalStr(x)) + ")"
	}
	return pyStr(v)
}

func pyTupleStr(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = pyStrRepr(s)
	}
	if len(parts) == 1 {
		return "(" + parts[0] + ",)"
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func pyBytesRepr(b []byte) string {
	quote := byte('\'')
	if strings.IndexByte(string(b), '\'') >= 0 && strings.IndexByte(string(b), '"') < 0 {
		quote = '"'
	}
	var sb strings.Builder
	sb.WriteByte('b')
	sb.WriteByte(quote)
	for _, c := range b {
		switch {
		case c == '\\' || c == quote:
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c == '\t':
			sb.WriteString(`\t`)
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c < 0x20 || c >= 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte(quote)
	return sb.String()
}

// pyEqualKey is a key under which cooked values Python finds equal are
// equal: 1, True and Decimal("1.0") alike.
func pyEqualKey(v interface{}) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "n1"
		}
		return "n0"
	case ysInt:
		return "n" + new(big.Rat).SetInt(x.v).RatString()
	case ysDecimal:
		return "n" + x.r.RatString()
	case string:
		return "s" + x
	case ysEmpty:
		return "e"
	case ysIdent:
		return "i" + x.name + "\x00" + x.module
	case ysBits:
		return "t" + strings.Join(x, "\x00")
	case ysBinary:
		return "b" + string(x)
	}
	return fmt.Sprintf("?%v", v)
}

// toList returns v as a list when it is a Python list.
func toList(v interface{}) ([]interface{}, bool) {
	switch x := v.(type) {
	case []interface{}:
		return x, true
	case nil:
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice || rv.Type().Elem().Kind() == reflect.Uint8 {
		return nil, false
	}
	out := make([]interface{}, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// toDict returns v as a dict when it is a Python dict.
func toDict(v interface{}) (map[string]interface{}, bool) {
	m, ok := v.(map[string]interface{})
	return m, ok && m != nil
}
