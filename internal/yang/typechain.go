package yang

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The enums and bits of a type, with their if-features (RFC 7950 9.6.4,
// 9.7.4), and the bases of an identityref (9.10.2), which goyang's
// YangType doesn't keep: they are read from the type statements, from the
// leaf's (or union member's) own down the typedefs it derives from.

// leafTypeStatement is the type statement of a leaf or leaf-list entry.
func leafTypeStatement(entry *yang.Entry) *yang.Type {
	if entry == nil {
		return nil
	}
	switch n := entry.Node.(type) {
	case *yang.Leaf:
		return n.Type
	case *yang.LeafList:
		return n.Type
	}
	return nil
}

// typeStatement finds the type statement yt was made from, under root (the
// leaf's type statement): root itself, a union member, or one of the
// typedefs they derive from.
func typeStatement(root *yang.Type, yt *yang.YangType) *yang.Type {
	seen := map[*yang.Type]bool{}
	var visit func(st *yang.Type) *yang.Type
	visit = func(st *yang.Type) *yang.Type {
		if st == nil || seen[st] || len(seen) > 256 {
			return nil
		}
		seen[st] = true
		if st.YangType == yt {
			return st
		}
		for _, m := range st.Type {
			if r := visit(m); r != nil {
				return r
			}
		}
		if st.YangType != nil {
			return visit(st.YangType.Base)
		}
		return nil
	}
	return visit(root)
}

// typeChain is the type statements from st down to the built-in type it
// derives from (base, whose name is kind's): st, the typedef's type
// statement st names, and so on. ok is false when the chain can't be
// followed.
func typeChain(st *yang.Type, base string) (chain []*yang.Type, ok bool) {
	for depth := 0; st != nil && depth < 64; depth++ {
		chain = append(chain, st)
		if st.Name == base {
			return chain, true
		}
		if st.YangType == nil || st.YangType.Base == nil || st.YangType.Base == st {
			return nil, false
		}
		st = st.YangType.Base
	}
	return nil, false
}

// namedItem is an enum or a bit: its name, its value or position (nil
// when assigned), and where it is written (for its if-features).
type namedItem struct {
	name     string
	val      *yang.Value
	node     yang.Node
	features []*yang.Value
}

func enumItems(st *yang.Type) []namedItem {
	var out []namedItem
	for _, e := range st.Enum {
		if e != nil {
			out = append(out, namedItem{name: e.Name, val: e.Value, node: e, features: e.IfFeature})
		}
	}
	return out
}

func bitItems(st *yang.Type) []namedItem {
	var out []namedItem
	for _, b := range st.Bit {
		if b != nil {
			out = append(out, namedItem{name: b.Name, val: b.Position, node: b, features: b.IfFeature})
		}
	}
	return out
}

// itemSet is a type's enums or bits: each name's value or position, in the
// order of their statements.
type itemSet struct {
	names []string
	vals  map[string]int64
}

func (s *itemSet) has(name string) bool {
	_, ok := s.vals[name]
	return ok
}

// typeItems computes the enums (bits false) or bits of yt, the type of
// entry, keeping those whose if-features hold: feat evaluates one
// if-feature expression written in a node (triUnknown when it can't).
// Values are assigned as yangson's _handle_properties assigns them: an
// enum without a value gets the next after the previous one's (an enum
// left out by its if-feature takes none). ok is false when the type's
// statements can't be followed, or an if-feature is unknown.
func typeItems(entry *yang.Entry, yt *yang.YangType, bits bool, feat func(node yang.Node, expr string) tri) (*itemSet, bool) {
	st := typeStatement(leafTypeStatement(entry), yt)
	if st == nil {
		return nil, false
	}
	base, items := "enumeration", enumItems
	if bits {
		base, items = "bits", bitItems
	}
	chain, ok := typeChain(st, base)
	if !ok {
		return nil, false
	}
	enabled := func(it namedItem) (bool, bool) {
		for _, f := range it.features {
			if f == nil {
				continue
			}
			switch feat(it.node, f.Name) {
			case triFalse:
				return false, true
			case triUnknown:
				return false, false
			}
		}
		return true, true
	}
	set := &itemSet{vals: map[string]int64{}}
	var next int64
	for _, it := range items(chain[len(chain)-1]) {
		on, known := enabled(it)
		if !known {
			return nil, false
		}
		if !on {
			continue
		}
		if it.val != nil {
			v, err := strconv.ParseInt(strings.TrimSpace(it.val.Name), 10, 64)
			if err != nil {
				return nil, false
			}
			set.vals[it.name] = v
			if v > next {
				next = v
			}
		} else {
			set.vals[it.name] = next
		}
		set.names = append(set.names, it.name)
		next++
	}
	// The restrictions of the derived types (YANG 1.1): only the enums or
	// bits each lists, whose if-features hold, remain.
	for _, rst := range chain[:len(chain)-1] {
		rs := items(rst)
		if len(rs) == 0 {
			continue
		}
		keep := map[string]bool{}
		for _, it := range rs {
			on, known := enabled(it)
			if !known {
				return nil, false
			}
			if on {
				keep[it.name] = true
			}
		}
		var names []string
		for _, n := range set.names {
			if keep[n] {
				names = append(names, n)
			} else {
				delete(set.vals, n)
			}
		}
		set.names = names
	}
	return set, true
}

// identityrefBases are the arguments of the base statements of the
// identityref type yt of entry (RFC 7950 9.10.2: a value is derived from
// every one), and the type statement they are written in (for their
// prefixes).
func identityrefBases(entry *yang.Entry, yt *yang.YangType) (bases []string, node yang.Node, ok bool) {
	st := typeStatement(leafTypeStatement(entry), yt)
	if st == nil {
		return nil, nil, false
	}
	chain, ok := typeChain(st, "identityref")
	if !ok {
		return nil, nil, false
	}
	base := chain[len(chain)-1]
	if base.Source == nil {
		return nil, nil, false
	}
	for _, s := range base.Source.SubStatements() {
		if s.Keyword == "base" {
			bases = append(bases, s.Argument)
		}
	}
	return bases, base, len(bases) > 0
}

// featureEval evaluates an if-feature expression written in node with
// the features SetFeatures set; unknown without them.
func (v *Validator) featureEval(node yang.Node, expr string) tri {
	features := v.features()
	if features == nil {
		return triUnknown
	}
	e, err := parseFeatureExpr(expr)
	if err != nil {
		return triUnknown
	}
	return e.eval(node, features)
}

// supportedItems is the enums or bits of yangType (of entry) whose
// if-features hold, with the features SetFeatures set; nil when not set,
// or when they can't be told.
func (v *Validator) supportedItems(entry *yang.Entry, yangType *yang.YangType, bits bool) *itemSet {
	features := v.features()
	if features == nil {
		return nil
	}
	type cached struct {
		features map[string]bool
		set      *itemSet
	}
	if c, ok := v.itemCache.Load(yangType); ok {
		if c := c.(cached); reflect.ValueOf(c.features).Pointer() == reflect.ValueOf(features).Pointer() {
			return c.set
		}
	}
	set, ok := typeItems(entry, yangType, bits, v.featureEval)
	if !ok {
		set = nil
	}
	v.itemCache.Store(yangType, cached{features, set})
	return set
}

// identityEnabled reports whether identity id is supported: its
// if-features hold (RFC 7950 7.18); true without the features set.
func (v *Validator) identityEnabled(id *yang.Identity) bool {
	for _, f := range id.IfFeature {
		if f != nil && v.featureEval(id, f.Name) == triFalse {
			return false
		}
	}
	return true
}

// identityDerives reports whether id is derived from base through
// identities that are all supported (yangson's is_derived_from over the
// identities whose if-features hold).
func (v *Validator) identityDerives(id, base *yang.Identity, depth int) bool {
	if depth > 64 || !v.identityEnabled(id) {
		return false
	}
	for _, b := range id.Base {
		if b == nil {
			continue
		}
		prefix, local, ok := strings.Cut(b.Name, ":")
		mod := yang.RootNode(id)
		if ok {
			mod = yang.FindModuleByPrefix(id, prefix)
		} else {
			local = b.Name
		}
		if mod == nil {
			continue
		}
		bid := findIdentity(mod, local)
		if bid == nil {
			continue
		}
		if bid == base || v.identityDerives(bid, base, depth+1) {
			return true
		}
	}
	return false
}

// identityrefOK is identityrefAccepts, which with the features set also
// needs the identity, and those it derives from the base through, to be
// supported.
func (v *Validator) identityrefOK(value string, base *yang.Identity, entry *yang.Entry) bool {
	if !identityrefAccepts(value, base, entry) {
		return false
	}
	if v.features() == nil {
		return true
	}
	modName, name, qualified := strings.Cut(value, ":")
	if !qualified {
		name, modName = value, ""
		if m, err := entry.InstantiatingModule(); err == nil {
			modName = m
		}
	}
	for _, id := range base.Values {
		if id.Name == name && (modName == "" || identityModule(id) == modName) {
			return v.identityDerives(id, base, 0)
		}
	}
	return false
}
