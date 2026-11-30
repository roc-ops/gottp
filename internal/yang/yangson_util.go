package yang

import (
	"math/big"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/internal/call"
)

// pyStrRepr is Python's repr() of a str.
func pyStrRepr(s string) string { return call.Repr(s) }

// parsePyDecimal is yangson's Decimal64Type.from_raw of the str s:
// decimal.Decimal(s).quantize(10**-fd), nil when Python raises
// InvalidOperation. A NaN is unsupported: yangson's range check of it
// raises.
func parsePyDecimal(s string, fd int) (interface{}, error) {
	t := strings.TrimFunc(s, isPySpace)
	neg := false
	if strings.HasPrefix(t, "+") || strings.HasPrefix(t, "-") {
		neg = t[0] == '-'
		t = t[1:]
	}
	low := strings.ToLower(t)
	switch {
	case low == "inf" || low == "infinity" || strings.HasPrefix(low, "snan"):
		return nil, nil
	case strings.HasPrefix(low, "nan"):
		return nil, unsupported("the decimal64 value %q is a NaN", s)
	}
	mant, exp := t, ""
	if i := strings.IndexAny(t, "eE"); i >= 0 {
		mant, exp = t[:i], t[i+1:]
	}
	intPart, fracPart, _ := strings.Cut(mant, ".")
	digits := func(d string) (string, bool) {
		var b strings.Builder
		prev := false
		for i, r := range d {
			switch {
			case r >= '0' && r <= '9':
				b.WriteRune(r)
				prev = true
			case r == '_' && prev && i+1 < len(d):
				prev = false
			default:
				return "", false
			}
		}
		return b.String(), d == "" || prev
	}
	ip, ok1 := digits(intPart)
	fp, ok2 := digits(fracPart)
	if !ok1 || !ok2 || ip+fp == "" {
		return nil, nil
	}
	e := int64(0)
	if exp != "" || strings.ContainsAny(t, "eE") {
		es := exp
		eneg := false
		if strings.HasPrefix(es, "+") || strings.HasPrefix(es, "-") {
			eneg = es[0] == '-'
			es = es[1:]
		}
		ed, ok := digits(es)
		if !ok || ed == "" {
			return nil, nil
		}
		n, ok := new(big.Int).SetString(ed, 10)
		if !ok || n.BitLen() > 40 {
			return nil, nil
		}
		e = n.Int64()
		if eneg {
			e = -e
		}
	}
	coef, _ := new(big.Int).SetString(ip+fp, 10)
	e -= int64(len(fp))
	r := new(big.Rat).SetInt(coef)
	if e > 0 {
		r.Mul(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(e), nil)))
	} else if e < 0 {
		r.Quo(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(-e), nil)))
	}
	// Quantize: round r*10^fd half to even.
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(fd)), nil)
	x := new(big.Rat).Mul(r, new(big.Rat).SetInt(scale))
	q, rem := new(big.Int).QuoRem(x.Num(), x.Denom(), new(big.Int))
	twice := new(big.Int).Mul(rem, big.NewInt(2))
	switch twice.Cmp(x.Denom()) {
	case 1:
		q.Add(q, big.NewInt(1))
	case 0:
		if q.Bit(0) == 1 {
			q.Add(q, big.NewInt(1))
		}
	}
	if len(q.String()) > 28 {
		return nil, nil // the quantized coefficient exceeds the context's precision
	}
	if neg {
		q.Neg(q)
	}
	return ysDecimal{r: new(big.Rat).SetFrac(q, scale), fd: fd}, nil
}

// decimalStr is Python's str() of a quantized Decimal.
func decimalStr(d ysDecimal) string {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.fd)), nil)
	q := new(big.Int).Mul(d.r.Num(), scale)
	q.Quo(q, d.r.Denom())
	sign := ""
	if q.Sign() < 0 {
		sign = "-"
		q.Neg(q)
	}
	c := q.String()
	exp := -d.fd
	adjusted := len(c) - 1 + exp
	if adjusted < -6 {
		s := c[:1]
		if len(c) > 1 {
			s += "." + c[1:]
		}
		return sign + s + "E" + itoa(adjusted)
	}
	if d.fd == 0 {
		return sign + c
	}
	if len(c) <= d.fd {
		c = strings.Repeat("0", d.fd-len(c)+1) + c
	}
	return sign + c[:len(c)-d.fd] + "." + c[len(c)-d.fd:]
}

func itoa(n int) string { return big.NewInt(int64(n)).String() }

// decimalCanonical is yangson's Decimal64Type.canonical_string.
func decimalCanonical(d ysDecimal) string {
	if d.r.Sign() == 0 {
		return "0.0"
	}
	s := strings.TrimRight(decimalStr(d), "0")
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	return s
}

// evalFeature evaluates the if-feature expression arg written in node
// with the library's features.
func (m *YangsonModel) evalFeature(node yang.Node, arg string) tri {
	c := newFeatureCond(node, arg)
	if c.feat == nil {
		return triUnknown
	}
	return c.feat.eval(node, m.ms.features)
}

// evalCondFeature evaluates the if-feature condition c.
func (m *YangsonModel) evalCondFeature(c *condition) tri {
	if c.feat == nil || m.ms.features == nil {
		return triUnknown
	}
	return c.feat.eval(c.node, m.ms.features)
}

// identityGraph records the identities of the implemented modules, as
// yangson's identity_adjs: each identity's bases.
func (m *YangsonModel) identityGraph() {
	m.identities = map[ysIdent][]ysIdent{}
	add := func(mod *yang.Module, owner string) {
		for _, id := range mod.Identity {
			skip := false
			for _, f := range id.IfFeature {
				if f != nil && m.evalFeature(id, f.Name) != triTrue {
					skip = true
				}
			}
			if skip {
				continue
			}
			key := ysIdent{name: id.Name, module: owner}
			bases := []ysIdent{}
			for _, b := range id.Base {
				if b == nil {
					continue
				}
				prefix, local, ok := strings.Cut(b.Name, ":")
				bm := owner
				if ok {
					if bmod := yang.FindModuleByPrefix(id, prefix); bmod != nil {
						bm = bmod.Name
						if bmod.Kind() == "submodule" && bmod.BelongsTo != nil {
							bm = bmod.BelongsTo.Name
						}
					}
				} else {
					local = b.Name
				}
				bases = append(bases, ysIdent{name: local, module: bm})
			}
			m.identities[key] = bases
		}
	}
	for _, ym := range m.modules {
		if !ym.implement {
			continue
		}
		if mod, ok := m.ms.mset.Modules[ym.name]; ok {
			add(mod, ym.name)
		}
		for _, sm := range ym.submodules {
			if mod, ok := m.ms.mset.SubModules[sm.name]; ok {
				add(mod, ym.name)
			}
		}
	}
}

// isDerivedFrom is yangson's is_derived_from.
func (m *YangsonModel) isDerivedFrom(id, base ysIdent) bool {
	return m.derived(id, base, 0)
}

func (m *YangsonModel) derived(id, base ysIdent, depth int) bool {
	bases, ok := m.identities[id]
	if !ok || depth > 64 {
		return false
	}
	for _, b := range bases {
		if b == base {
			return true
		}
	}
	for _, b := range bases {
		if m.derived(b, base, depth+1) {
			return true
		}
	}
	return false
}

// scanFeatureEnums reports whether a module has an enum or bit with an
// if-feature, which goyang's types don't keep.
func (m *YangsonModel) scanFeatureEnums() bool {
	var walk func(s *yang.Statement) bool
	walk = func(s *yang.Statement) bool {
		if s == nil {
			return false
		}
		if s.Keyword == "enum" || s.Keyword == "bit" {
			if findSub(s, "if-feature", "") != nil {
				return true
			}
		}
		for _, sub := range s.SubStatements() {
			if walk(sub) {
				return true
			}
		}
		return false
	}
	for _, ym := range m.modules {
		if walk(ym.stmt) {
			return true
		}
		for _, sm := range ym.submodules {
			if walk(sm.stmt) {
				return true
			}
		}
	}
	return false
}

// mayDefault reports whether yangson may supply entry as a default when
// the data lacks it: a leaf or leaf-list with a default, or a container
// without presence (which exists whenever its parent does).
func (v *Validator) mayDefault(entry *yang.Entry) bool {
	switch {
	case entry.IsContainer():
		return !v.props(entry).presence
	case entry.IsLeaf() || entry.IsLeafList():
		return len(entry.DefaultValues()) > 0
	case entry.IsChoice() || entry.IsCase():
		return true
	}
	return false
}
