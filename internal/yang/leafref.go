package yang

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// Leafrefs (RFC 7950 9.9, #635 G7). A leafref's value is of its target's
// type, and, unless require-instance is false, it must be the value of a
// node its path selects in the data tree.
//
// The path (9.9.2, path-arg in section 14) is resolved twice: against the
// schema once per leaf (leafref), for the target's type, and against the
// data for each value (checkLeafref). Over records, which are partial
// (the group's records are one part of the data tree, and other groups,
// inputs or processing steps may provide the rest), a path is decided
// only while it stays inside the record: a relative path that climbs above
// it, an absolute path, and a record that holds only some of its data
// (ValidateRecords' incomplete) can't be decided, and the value is
// refused with a warning saying so. With RecordOptions.Instance, the data
// is a whole instance, and every path is decided.

// leafrefPath is a parsed leafref path.
type leafrefPath struct {
	abs   bool
	up    int // the leading ".." steps of a relative path
	steps []leafrefStep
}

// leafrefStep is a node-identifier of the path with its predicates.
type leafrefStep struct {
	prefix, name string
	preds        []leafrefPred
}

// leafrefPred is a predicate "[name = current()/../x/y]": the key leaf
// name equals the node that up ".." steps from current() and then names
// select.
type leafrefPred struct {
	name  string
	up    int
	names []string
}

// leafrefInfo is a leafref type's path, resolved for a leaf.
type leafrefInfo struct {
	arg  string // the path as written
	path *leafrefPath
	// module is the module of the path's first step when absolute.
	module string
	// target is the leaf or leaf-list the path names in the schema; nil
	// with err set when it names none or doesn't parse.
	target *yang.Entry
	err    string
	// optional is set when require-instance is false.
	optional bool
}

// leafrefSet is the values an absolute path without predicates selects in
// the instance, by canonical value.
type leafrefSet struct {
	vals    map[string]bool
	unknown bool
}

type leafrefKey struct {
	entry *yang.Entry
	t     *yang.YangType
}

// leafref resolves the leafref type t of the leaf entry (or a leaf whose
// union has t as a member).
func (v *Validator) leafref(entry *yang.Entry, t *yang.YangType) *leafrefInfo {
	key := leafrefKey{entry, t}
	if li, ok := v.leafrefs.Load(key); ok {
		return li.(*leafrefInfo)
	}
	li := v.resolveLeafref(entry, t)
	actual, _ := v.leafrefs.LoadOrStore(key, li)
	return actual.(*leafrefInfo)
}

func (v *Validator) resolveLeafref(entry *yang.Entry, t *yang.YangType) *leafrefInfo {
	li := &leafrefInfo{arg: t.Path, optional: t.OptionalInstance}
	p, err := parseLeafrefPath(t.Path)
	if err != nil {
		li.err = fmt.Sprintf("its path %q doesn't parse: %v", t.Path, err)
		return li
	}
	li.path = p
	// The path's prefixes are those of the module it is written in (RFC
	// 7950 6.4.1): the typedef's, for a leafref typedef.
	var where yang.Node
	if t.Base != nil && yang.RootNode(t.Base) != nil {
		where = t.Base
	} else if entry != nil && entry.Node != nil && yang.RootNode(entry.Node) != nil {
		where = entry.Node
	}
	var e *yang.Entry
	if p.abs {
		first := p.steps[0]
		var mod *yang.Module
		if where != nil {
			mod = yang.FindModuleByPrefix(where, first.prefix)
		}
		if mod == nil {
			li.err = fmt.Sprintf("its path %q has prefix %q, which names no imported module", t.Path, first.prefix)
			return li
		}
		li.module = mod.Name
		if mod.Kind() == "submodule" && mod.BelongsTo != nil {
			li.module = mod.BelongsTo.Name
		}
		root, ok := v.moduleSet.GetSchema(li.module)
		if !ok {
			li.err = fmt.Sprintf("its path %q names module %s, which isn't loaded", t.Path, li.module)
			return li
		}
		e = root
	} else {
		e = entry
		for i := 0; i < p.up; i++ {
			e = dataParent(e)
			if e == nil {
				li.err = fmt.Sprintf("its path %q climbs above the schema's root", t.Path)
				return li
			}
		}
	}
	for _, st := range p.steps {
		c, ok := lookupChild(e, st.name)
		if !ok {
			li.err = fmt.Sprintf("its path %q names no schema node (at %s)", t.Path, st.name)
			return li
		}
		e = c
	}
	if e.Type == nil || e.Dir != nil {
		li.err = fmt.Sprintf("its path %q names %s, which isn't a leaf or leaf-list", t.Path, e.Name)
		return li
	}
	li.target = e
	return li
}

// dataParent is the data node above e in the schema: its parent, past
// choices and cases, which aren't data nodes; nil above the module.
func dataParent(e *yang.Entry) *yang.Entry {
	p := e.Parent
	for p != nil && (p.IsChoice() || p.IsCase()) {
		p = p.Parent
	}
	return p
}

// effectiveType is the type a leaf's values have: a leafref's is its
// target's (following a chain of leafrefs), with that target's entry. A
// leafref whose path doesn't resolve keeps its own type, which accepts
// any value (checkLeafref warns about it).
func (v *Validator) effectiveType(entry *yang.Entry) (*yang.YangType, *yang.Entry) {
	t, e := entry.Type, entry
	for i := 0; i < 16 && t != nil && t.Kind == yang.Yleafref; i++ {
		li := v.leafref(e, t)
		if li.target == nil {
			break
		}
		t, e = li.target.Type, li.target
	}
	return t, e
}

// leafrefTypes lists the leafref types value is checked as: entry's own
// type when it is a leafref, or the leafref members of its union when no
// other member takes value (a value another member takes needs no
// instance).
func (v *Validator) leafrefTypes(entry *yang.Entry, value interface{}) []*yang.YangType {
	t := entry.Type
	if t == nil {
		return nil
	}
	if t.Kind == yang.Yleafref {
		return []*yang.YangType{t}
	}
	if t.Kind != yang.Yunion || !hasLeafref(t, 0) {
		return nil
	}
	var refs []*yang.YangType
	var walk func(ts []*yang.YangType) bool
	walk = func(ts []*yang.YangType) bool {
		for _, m := range ts {
			switch m.Kind {
			case yang.Yleafref:
				if v.valueOfType(value, m, entry, true) {
					refs = append(refs, m)
				}
			case yang.Yunion:
				if walk(m.Type) {
					return true
				}
			default:
				if v.valueOfType(value, m, entry, true) {
					return true
				}
			}
		}
		return false
	}
	if walk(t.Type) {
		return nil
	}
	return refs
}

// hasLeafref reports whether the union t has a leafref member.
func hasLeafref(t *yang.YangType, depth int) bool {
	if depth > 16 {
		return false
	}
	for _, m := range t.Type {
		if m.Kind == yang.Yleafref || m.Kind == yang.Yunion && hasLeafref(m, depth+1) {
			return true
		}
	}
	return false
}

// checkLeafref checks that value, of the field name of data (element of a
// leaf-list when element >= 0), is the value of an instance its leafref
// path selects, when its type is a leafref (or a union whose only members
// taking it are). The value's type has been checked.
func (w *walker) checkLeafref(data map[string]interface{}, name string, element int, value interface{}, entry *yang.Entry, s scope) {
	if entry.Type == nil || entry.Type.Kind != yang.Yleafref && entry.Type.Kind != yang.Yunion {
		return
	}
	refs := w.v.leafrefTypes(entry, value)
	if len(refs) == 0 {
		return
	}
	what := fmt.Sprintf("Field '%s'", name)
	if element >= 0 {
		what = fmt.Sprintf("Field '%s' leaf-list element [%d]", name, element)
	}
	unknown := false
	var paths []string
	for _, t := range refs {
		li := w.v.leafref(entry, t)
		if li.target == nil {
			w.warn(s, name, fmt.Sprintf("Field '%s' is a leafref, but %s, so its values aren't checked", name, li.err), true)
			unknown = true
			continue
		}
		if li.optional {
			return
		}
		paths = append(paths, li.arg)
		switch w.leafrefHas(li, value, s) {
		case triTrue:
			return
		case triUnknown:
			unknown = true
		}
	}
	if unknown {
		if len(paths) > 0 {
			w.warn(s, name, fmt.Sprintf("Field '%s' is a leafref to %s, which the record can't show (the path leaves the record, or the record holds only part of its data), so its value isn't checked: gottp can't tell whether a node there has it", name, strings.Join(paths, " or ")), true)
		}
		return
	}
	w.fail(s, name, fmt.Sprintf("%s value %s has no leafref target: no node at %s has this value (require-instance)", what, quoteValue(value), strings.Join(paths, " or "))+s.inItem())
}

// leafrefHas reports whether a node li's path selects has value, from the
// leaf whose parent is the last of w.anc.
func (w *walker) leafrefHas(li *leafrefInfo, value interface{}, s scope) tri {
	p := li.path
	want, ok := canonicalValue(value, li.target.Type)
	if !ok {
		return triFalse
	}
	cacheable := p.abs && !hasPreds(p)
	if cacheable && w.lrSets != nil {
		if set := w.lrSets[li]; set != nil {
			return set.has(want)
		}
	}
	var start map[string]interface{}
	if p.abs {
		if w.instance == nil {
			return triUnknown
		}
		start = w.instance[li.module]
		if start == nil {
			start = map[string]interface{}{}
		}
	} else {
		i := len(w.anc) - p.up
		if i < 0 {
			return triUnknown
		}
		start = w.anc[i]
	}
	vals, unknown := w.leafrefSelect(p, start, li)
	if w.instance == nil && w.recordIncomplete(s) {
		// The record holds only some of its data: an absent node may
		// exist after all.
		unknown = true
	}
	set := &leafrefSet{vals: map[string]bool{}, unknown: unknown}
	for _, v := range vals {
		if c, ok := canonicalValue(v, li.target.Type); ok {
			set.vals[c] = true
		}
	}
	if cacheable {
		if w.lrSets == nil {
			w.lrSets = map[*leafrefInfo]*leafrefSet{}
		}
		w.lrSets[li] = set
	}
	return set.has(want)
}

func (set *leafrefSet) has(want string) tri {
	if set.vals[want] {
		return triTrue
	}
	if set.unknown {
		return triUnknown
	}
	return triFalse
}

func hasPreds(p *leafrefPath) bool {
	for _, st := range p.steps {
		if len(st.preds) > 0 {
			return true
		}
	}
	return false
}

// leafrefSelect returns the values of the nodes p's steps select from
// start. unknown is set when a node the path needs may exist without the
// data holding it: a target leaf with a default the data lacks counts as
// that default.
func (w *walker) leafrefSelect(p *leafrefPath, start map[string]interface{}, li *leafrefInfo) (vals []interface{}, unknown bool) {
	cur := []interface{}{start}
	for i, st := range p.steps {
		last := i == len(p.steps)-1
		var next []interface{}
		for _, n := range cur {
			m, ok := n.(map[string]interface{})
			if !ok {
				continue
			}
			val, found := member(m, st.name)
			if !found {
				if last && li.target.ListAttr == nil {
					// An absent leaf with a default has it (RFC 7950 7.6.1).
					if d, ok := li.target.SingleDefaultValue(); ok {
						next = append(next, d)
					} else if t := li.target.Type; t != nil && t.HasDefault {
						next = append(next, t.Default)
					}
				}
				continue
			}
			if list, isList := val.([]interface{}); isList {
				next = append(next, list...)
			} else {
				next = append(next, val)
			}
		}
		if len(st.preds) > 0 {
			kept := next[:0]
			for _, n := range next {
				m, ok := n.(map[string]interface{})
				if !ok {
					continue
				}
				match := true
				for _, pr := range st.preds {
					t, u := w.predicateHolds(m, pr)
					if u {
						unknown = true
					}
					if !t {
						match = false
						break
					}
				}
				if match {
					kept = append(kept, n)
				}
			}
			next = kept
		}
		cur = next
	}
	return cur, unknown
}

// predicateHolds evaluates pr on the list entry m: whether m's key leaf
// equals the node current()/../... names. unknown is set when that node
// lies above the record.
func (w *walker) predicateHolds(m map[string]interface{}, pr leafrefPred) (holds, unknown bool) {
	i := len(w.anc) - pr.up
	if i < 0 {
		return false, true
	}
	var node interface{} = w.anc[i]
	for _, n := range pr.names {
		mm, ok := node.(map[string]interface{})
		if !ok {
			return false, false
		}
		if node, ok = member(mm, n); !ok {
			return false, false
		}
	}
	key, ok := member(m, pr.name)
	if !ok {
		return false, false
	}
	return looseEqual(key, node), false
}

// member is the member of m for the node name: by its local name, or
// module-qualified (RFC 7951 4) in an instance's raw data.
func member(m map[string]interface{}, name string) (interface{}, bool) {
	if v, ok := m[name]; ok {
		return v, true
	}
	suffix := ":" + name
	for k, v := range m {
		if strings.HasSuffix(k, suffix) && !strings.Contains(k[:len(k)-len(suffix)], ":") {
			return v, true
		}
	}
	return nil, false
}

// canonicalValue is a leaf value as compared with a leafref's: a number
// as its exact value (so 5, "5" in RFC 7951's form of a 64-bit integer and
// 5.0 are one value), a string as it is, a boolean as true or false. t is
// the target's type: for a numeric one, a string in a number's lexical form
// is that number.
func canonicalValue(v interface{}, t *yang.YangType) (string, bool) {
	numeric := false
	if t != nil {
		switch t.Kind {
		case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64, yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64, yang.Ydecimal64:
			numeric = true
		}
	}
	switch x := v.(type) {
	case string:
		if numeric && decimalLexical(x) {
			if r, ok := new(big.Rat).SetString(x); ok {
				return "n:" + r.RatString(), true
			}
		}
		return "s:" + x, true
	case bool:
		return fmt.Sprintf("b:%v", x), true
	case nil:
		return "z:", true
	case map[string]interface{}, []interface{}:
		return "", false
	}
	if r, ok := decimalRat(v); ok {
		return "n:" + r.RatString(), true
	}
	return "s:" + fmt.Sprint(v), true
}

// looseEqual reports whether two leaf values are one value, where neither
// one's type is at hand: as numbers when both are (a number, or a string
// in a number's lexical form), else as canonicalValue writes them.
func looseEqual(a, b interface{}) bool {
	ra, ok1 := decimalRat(a)
	rb, ok2 := decimalRat(b)
	if ok1 && ok2 {
		return ra.Cmp(rb) == 0
	}
	ca, ok1 := canonicalValue(a, nil)
	cb, ok2 := canonicalValue(b, nil)
	return ok1 && ok2 && ca == cb
}

// parseLeafrefPath parses a leafref path (path-arg, RFC 7950 14).
func parseLeafrefPath(s string) (*leafrefPath, error) {
	lp := &leafrefParser{s: s}
	p := &leafrefPath{}
	lp.space()
	if lp.peek('/') {
		p.abs = true
	} else {
		for lp.ups() {
			p.up++
		}
		if p.up == 0 {
			return nil, fmt.Errorf("a path starts with / or ../")
		}
	}
	for {
		lp.space()
		if p.abs || len(p.steps) > 0 {
			if !lp.eat('/') {
				break
			}
			lp.space()
		}
		prefix, name, err := lp.qname()
		if err != nil {
			return nil, err
		}
		st := leafrefStep{prefix: prefix, name: name}
		for {
			lp.space()
			if !lp.eat('[') {
				break
			}
			pr, err := lp.predicate()
			if err != nil {
				return nil, err
			}
			st.preds = append(st.preds, pr)
		}
		p.steps = append(p.steps, st)
		if lp.done() {
			break
		}
	}
	lp.space()
	if !lp.done() {
		return nil, fmt.Errorf("unexpected %q", lp.s[lp.i:])
	}
	return p, nil
}

type leafrefParser struct {
	s string
	i int
}

func (lp *leafrefParser) done() bool { return lp.i >= len(lp.s) }

func (lp *leafrefParser) space() {
	for lp.i < len(lp.s) && strings.ContainsRune(" \t\r\n", rune(lp.s[lp.i])) {
		lp.i++
	}
}

func (lp *leafrefParser) peek(c byte) bool { return lp.i < len(lp.s) && lp.s[lp.i] == c }

func (lp *leafrefParser) eat(c byte) bool {
	if lp.peek(c) {
		lp.i++
		return true
	}
	return false
}

// ups eats one "../" (with optional space around the slash).
func (lp *leafrefParser) ups() bool {
	save := lp.i
	lp.space()
	if strings.HasPrefix(lp.s[lp.i:], "..") {
		lp.i += 2
		lp.space()
		if lp.eat('/') {
			return true
		}
	}
	lp.i = save
	return false
}

// ident scans an identifier (RFC 7950 14): a letter or "_", then letters,
// digits, "_", "-" and ".".
func (lp *leafrefParser) ident() string {
	start := lp.i
	for lp.i < len(lp.s) {
		c := lp.s[lp.i]
		alpha := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !alpha && (lp.i == start || !(c >= '0' && c <= '9' || c == '-' || c == '.')) {
			break
		}
		lp.i++
	}
	return lp.s[start:lp.i]
}

func (lp *leafrefParser) qname() (prefix, name string, err error) {
	a := lp.ident()
	if a == "" {
		return "", "", fmt.Errorf("expected a node name at %q", lp.s[lp.i:])
	}
	if lp.eat(':') {
		b := lp.ident()
		if b == "" {
			return "", "", fmt.Errorf("expected a node name after prefix %s", a)
		}
		return a, b, nil
	}
	return "", a, nil
}

// predicate parses "name = current()/../a/b]" (the "[" eaten).
func (lp *leafrefParser) predicate() (leafrefPred, error) {
	var pr leafrefPred
	lp.space()
	_, name, err := lp.qname()
	if err != nil {
		return pr, err
	}
	pr.name = name
	lp.space()
	if !lp.eat('=') {
		return pr, fmt.Errorf("expected = in a predicate")
	}
	lp.space()
	if !strings.HasPrefix(lp.s[lp.i:], "current") {
		return pr, fmt.Errorf("a predicate compares with current()/../<path>")
	}
	lp.i += len("current")
	lp.space()
	if !lp.eat('(') {
		return pr, fmt.Errorf("expected current()")
	}
	lp.space()
	if !lp.eat(')') {
		return pr, fmt.Errorf("expected current()")
	}
	lp.space()
	if !lp.eat('/') {
		return pr, fmt.Errorf("expected / after current()")
	}
	for lp.ups() {
		pr.up++
	}
	if pr.up == 0 {
		return pr, fmt.Errorf("expected ../ after current()/")
	}
	for {
		lp.space()
		_, n, err := lp.qname()
		if err != nil {
			return pr, err
		}
		pr.names = append(pr.names, n)
		lp.space()
		if !lp.eat('/') {
			break
		}
	}
	lp.space()
	if !lp.eat(']') {
		return pr, fmt.Errorf("expected ] after a predicate")
	}
	return pr, nil
}
