package yang

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/internal/call"
)

// A literal path segment at a keyed list node (system.port.p1, list port
// keyed by id) supplies that list's key, as a dynamic segment does
// (#740): the output is port: {"p1": {...}}, the entry whose key is "p1".
// The segment is judged as its output key string, read as the key leaf's
// type (keyValue), exactly as a dynamic one's value is (#713):
//
//   - at the bound list's own key (Own), the key leaf of each record is
//     set from it when the record lacks one; a record that holds the key
//     leaf with another value is reported (the output holds both);
//   - at the key of a list above the bound node, it is checked against
//     that key leaf;
//   - a bound parent reads the map the segment made a key in as the
//     list's entries (the runtime notes it with RecordOptions.DynamicKeys).
//
// A literal segment is template text, not captured: a finding about its
// value has no line. A list with one key is keyed by one segment; a list
// with several keys by one segment per key, in the order of its key
// statement (two.1.x for key "a c", #744). A single segment at a list
// with several keys is no key, as for a dynamic one, and is judged as
// before.

// PathLit is a literal segment of a group's path that the path places at
// the key leaf Leaf of a list (PathPlan): of the bound list
// itself (Own), or of a list above the bound node. Seg is the segment's
// index in the path, and Value its key in the output (the runtime may
// normalize it, as it does the key).
type PathLit struct {
	Leaf  *yang.Entry
	Own   bool
	Seg   int
	Value string
	// Star is set for the key segment followed by one '*' that keys
	// the list of records saved there (OwnStarLit, #785), of a list with
	// one key: it supplies a record's missing key leaf; one the record
	// holds is compared with it by the check of the map (mergedKeys), not
	// here. For a list with several keys it is not set: the records'
	// check compares it (#794).
	Star bool
}

// LitKeySeg reports whether seg is a literal segment that can key a list
// entry, and its key: no variable, not "_" (a null key, #709), and no
// "*" formatter, which makes a list at the key rather than an entry
// ("**" merges into the entry, and keys it).
func LitKeySeg(seg string) (string, bool) {
	key := strings.TrimRight(seg, "*")
	if f := seg[len(key):]; f != "" && f != "**" {
		return "", false
	}
	if key == "" || key == "_" || strings.Contains(key, "{{") {
		return "", false
	}
	return key, true
}

// PathPlan is PathVarPlan, with the literal segments of segs that the
// path places at a list's key (#740). Both are nil when the path doesn't
// match the schema exactly, except that the bound list's name and key
// segments at the end of the path key that list's entry whatever the
// segments above them are (ownTail; #746, #744 review 2): x.nport.9 bound
// to system/nport saves the entry keyed 9, and x.two.5.{{ c }} bound to a
// list with key "a c" the entry keyed 5 and c's value.
func (v *Validator) PathPlan(yangPath string, segs []string) (PathKeys, []PathLit) {
	keys, lits := v.pathPlan(yangPath, segs)
	if lits != nil {
		return keys, lits
	}
	if _, own := v.ownTail(yangPath, segs); own != nil {
		return keys, own
	}
	return keys, nil
}

func (v *Validator) pathPlan(yangPath string, segs []string) (PathKeys, []PathLit) {
	keys := v.PathVarPlan(yangPath, segs)
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return keys, nil
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		names[i] = strings.TrimRight(s, "*")
	}
	var lits []PathLit
	i := len(names) - 1
	for e := entry; e != nil && e.Parent != nil && i >= 0; e = e.Parent {
		if e.IsChoice() || e.IsCase() {
			continue
		}
		switch {
		case e.IsList() && keySegs(e, names, i) > 0:
			n := keySegs(e, names, i)
			for j := 0; j < n; j++ {
				seg := i - n + 1 + j
				if lit := litKeyAt(e, segs[seg], seg, j, n); lit != nil {
					lit.Own = e == entry
					lits = append(lits, *lit)
				}
			}
			i -= n + 1
		case names[i] == e.Name && (!e.IsList() || e == entry):
			i--
		default:
			return keys, nil
		}
	}
	// Segments left above the module's top node are a non-schema prefix
	// (#785, exactVarPlan).
	return keys, lits
}

// litKeyAt is the literal segment seg (index i of the path) at the j-th
// of n key segments of the list e, when n is the number of e's keys (one
// segment per key, in the order of its key statement, #744) and seg is
// literal, or nil.
func litKeyAt(e *yang.Entry, seg string, i, j, n int) *PathLit {
	k := keyNames(e)
	if len(k) != n || j >= n {
		return nil
	}
	val, ok := LitKeySeg(seg)
	if !ok {
		return nil
	}
	leaf, ok := lookupChild(e, k[j])
	if !ok {
		return nil
	}
	return &PathLit{Leaf: leaf, Seg: i, Value: val}
}

// PathLitsBelow is the literal segments of KeySegsBelow (segs from index
// from on, matched down from yangPath's node), as PathLits: the path of
// an unbound group under a bound one, whose records the bound group's
// check judges (#740).
func (v *Validator) PathLitsBelow(yangPath string, segs []string, from int, ends func(i int) bool) []PathLit {
	var out []PathLit
	for _, k := range v.KeySegsBelow(yangPath, segs, from, ends) {
		if k.Lit {
			out = append(out, PathLit{Leaf: k.Leaf, Seg: k.Seg, Value: k.Value})
		}
	}
	return out
}

// KeySeg is a segment of a path that keys a list's entry (KeySegsBelow):
// its index (Seg) and the key leaf it fills (Leaf); Lit when it is
// literal, Value then its key.
type KeySeg struct {
	Leaf  *yang.Entry
	Seg   int
	Lit   bool
	Value string
}

// KeySegsBelow is the segments of segs from index from on that key a
// list's entry below yangPath's node, matched down from it: a container
// is its name's segment, and a list its name's segment followed by one
// segment per key, in the order of its key statement (one, for a list
// with one key; #744), each filling its key leaf whatever its text: a
// literal key, or a variable of any name (#757, #766). It stops where
// the path leaves the schema, with the segments matched so far: at a
// '_' segment, a "*" formatter (a list at the key, not an entry; a
// variable key before the last with one '*' is placed, and ends it), a list
// without keys, or fewer key segments than keys. ends(i) (nil for none)
// reports that a group's path ends at the list name's segment i, saving
// its record there, an entry of the list: a literal segment after it
// that names a container or a list of the list is that node in the
// record, not a key (#767); one named like a leaf is a key, as the record
// saved there can't be the leaf.
func (v *Validator) KeySegsBelow(yangPath string, segs []string, from int, ends func(i int) bool) []KeySeg {
	e, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || e == nil {
		return nil
	}
	var out []KeySeg
	for i := from; i < len(segs); {
		child, ok := lookupChild(e, strings.TrimRight(segs[i], "*"))
		if !ok {
			break
		}
		if !child.IsList() {
			if !child.IsContainer() {
				break
			}
			e, i = child, i+1
			continue
		}
		keys := keyNames(child)
		if len(keys) == 0 || i+len(keys) >= len(segs) {
			break
		}
		if ends != nil && ends(i) {
			if _, lit := LitKeySeg(segs[i+1]); lit {
				// Only a container or a list can hold the record saved
				// there; a segment named like a leaf is a key, as before.
				if node, named := lookupChild(child, strings.TrimRight(segs[i+1], "*")); named && (node.IsContainer() || node.IsList()) {
					e, i = child, i+1
					continue
				}
			}
		}
		var level []KeySeg
		for j, key := range keys {
			seg := segs[i+1+j]
			if j == len(keys)-1 && i+1+j < len(segs)-1 && strings.HasSuffix(seg, "*") && !strings.HasSuffix(seg, "**") {
				// The last key followed by one '*', with segments after
				// it: each record saved at the key is the entry, and holds
				// what they name (mport.1*.sub.{{ x }}, #808 review).
				seg = strings.TrimSuffix(seg, "*")
			}
			leaf, ok := lookupChild(child, key)
			if !ok {
				return out
			}
			if val, lit := LitKeySeg(seg); lit {
				level = append(level, KeySeg{Leaf: leaf, Seg: i + 1 + j, Lit: true, Value: val})
				continue
			}
			if !v.Legacy827 && j < len(keys)-1 && strings.HasSuffix(seg, "}}*") && !strings.HasSuffix(seg, "}}**") && strings.Contains(seg, "{{") {
				// A variable key before the last followed by one '*'
				// (two.{{ a }}*.{{ c }}): the map it keys in is the list's,
				// each value there a list of records where the next key's
				// map should be (#827). Nothing below it is matched.
				return append(append(out, level...), KeySeg{Leaf: leaf, Seg: i + 1 + j})
			}
			if !strings.Contains(seg, "{{") || strings.TrimRight(seg, "*") == "_" || strings.HasSuffix(seg, "}}*") {
				return out
			}
			level = append(level, KeySeg{Leaf: leaf, Seg: i + 1 + j})
		}
		out = append(out, level...)
		e, i = child, i+1+len(keys)
	}
	return out
}

// StarKeyBelow is OwnStarKey for a segment below yangPath's node, matched
// down from it as KeySegsBelow matches: the last of segs is the key of a
// list followed by one '*' (mport.1* under a group bound to system): the
// map it makes keys in is that list's entries, each a list of records
// (#752, #776 review). For a list with several keys it is the last key,
// the segments before it giving the others (two.1.x*, #777). It returns
// the key leaf's name.
func (v *Validator) StarKeyBelow(yangPath string, segs []string, from int, ends func(i int) bool) (string, bool) {
	n := len(segs)
	if n < 2 || n-1 < from {
		return "", false
	}
	last := segs[n-1]
	key := strings.TrimSuffix(last, "*")
	if key == last || strings.HasSuffix(key, "*") || key == "" || key == "_" {
		return "", false
	}
	trimmed := append(append([]string(nil), segs[:n-1]...), key)
	for _, k := range v.KeySegsBelow(yangPath, trimmed, from, ends) {
		if k.Seg != n-1 || k.Leaf == nil {
			continue
		}
		// The last key of its list: for a list with several keys
		// (two.1.x*, #777), the segments before it give the others
		// (StarLitsBelow).
		if keys := keyNames(k.Leaf.Parent); len(keys) > 0 && keys[len(keys)-1] == k.Leaf.Name {
			return k.Leaf.Name, true
		}
	}
	return "", false
}

// StarLitsBelow is PathLitsBelow for segs whose last segment is a key
// followed by one '*' (StarKeyBelow): the literal segments matched with
// that '*' left out, so a list with several keys gets the keys before
// the last (two.1.x*: 1 at a, x at c; #777). Nil when StarKeyBelow is
// not ok.
func (v *Validator) StarLitsBelow(yangPath string, segs []string, from int, ends func(i int) bool) []PathLit {
	if _, ok := v.StarKeyBelow(yangPath, segs, from, ends); !ok {
		return nil
	}
	n := len(segs)
	trimmed := append(append([]string(nil), segs[:n-1]...), strings.TrimSuffix(segs[n-1], "*"))
	return v.PathLitsBelow(yangPath, trimmed, from, ends)
}

// litRecord returns rec, the record of item item of the bound list
// entry, with its key leaf set from the literal segment that keys it in
// the output (RecordOptions.PathLits, Own) when it lacks one: read as the
// key leaf's type, and located at no line (w.lineless). A record that
// holds the key leaf with another value is noted for checkLits. It is a
// copy, or rec when nothing changes.
func (w *walker) litRecord(item int, rec map[string]interface{}, entry *yang.Entry) map[string]interface{} {
	for _, lit := range w.pathLits {
		if !lit.Own || lit.Leaf.Parent != entry {
			continue
		}
		key := lit.Leaf.Name
		if own, has := rec[key]; has {
			if lit.Star {
				continue
			}
			switch own.(type) {
			case map[string]interface{}, []interface{}, nil:
				continue // reported as the field it is
			}
			// The output holds the segment as the key: when it fails
			// its leaf (type or restrictions), that is reported, at no
			// line, by checkLitKeys, whatever the field holds. The two
			// are compared only when both are values of the key leaf's
			// type; otherwise the type finding is the report (the
			// field's at its line), not a guess at a mismatch.
			if !w.v.keyValid(lit.Value, lit.Leaf) {
				w.litOwnChecked = true
			}
			if same, ok := w.v.sameKey(call.Str(own), lit.Value, lit.Leaf); ok && !same {
				if w.litDiffers == nil {
					w.litDiffers = map[int][]litDiff{}
				}
				w.litDiffers[item] = append(w.litDiffers[item], litDiff{key: key, value: call.Str(own), lit: lit.Value, rec: rec, entry: entry})
			}
			continue
		}
		out := make(map[string]interface{}, len(rec)+1)
		for k, x := range rec {
			out[k] = x
		}
		out[key] = w.v.leafKeyValue(lit.Value, lit.Leaf)
		if w.lineless == nil {
			w.lineless = map[int]map[string]bool{}
		}
		if w.lineless[item] == nil {
			w.lineless[item] = map[string]bool{}
		}
		w.lineless[item][key] = true
		w.noteCopy(out, rec)
		rec = out
	}
	return rec
}

// litDiff is a record's key leaf key, holding value, at an entry the
// literal segment lit keys in the output.
type litDiff struct {
	key, value, lit string
	// rec is the record holding the key leaf, and entry its list: the
	// data and schema nodes the finding is about (DedupeResults).
	rec   map[string]interface{}
	entry *yang.Entry
}

// checkLits reports each key leaf of the record of item item (s its
// scope) that holds another value than the literal segment keying the
// record's entry in the output (litRecord), at the line that captured
// it: the output holds both, and they disagree.
func (w *walker) checkLits(item int, s scope) {
	for _, d := range w.litDiffers[item] {
		ds := s
		ds.schema, ds.holder = d.entry, d.rec
		w.fail(ds, d.key, litDiffMessage(d.key, d.value, d.lit))
	}
}

// checkLitKeys checks each literal segment of the group's path at the key
// of a list above the bound node against that key leaf, as the key's own
// field, at no line (s is the validation's scope). The findings are the
// group's once, however many checks of its records see the segment
// (MergeResults).
func (w *walker) checkLitKeys(s scope) {
	ne, nw := len(w.res.Errors), len(w.res.Warnings)
	defer func() {
		for _, e := range w.res.Errors[ne:] {
			e.once = true
		}
		for _, e := range w.res.Warnings[nw:] {
			e.once = true
		}
	}()
	for _, lit := range w.pathLits {
		if lit.Own && !w.litOwnChecked {
			continue
		}
		if lit.Own && w.v.keyValid(lit.Value, lit.Leaf) {
			continue // the record's own key leaf is checked
		}
		ks := s
		ks.noLine = true
		w.checkKeyValue(ks, lit.Leaf, lit.Value)
	}
}

// litTuple reports whether every leaf of paths (a key or unique
// constraint's) is, in the record of item item, a key leaf set from a
// literal path segment: a repeat of that tuple holds no captured value,
// so it has no line (#740).
func (w *walker) litTuple(item int, paths [][]string) bool {
	if w.lineless[item] == nil || len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if len(p) != 1 || !w.lineless[item][p[0]] {
			return false
		}
	}
	return true
}

// LitKey is the value a map a literal path segment made holds for its key
// (RecordOptions.DynamicKeys): the segment's key. An entry there that
// holds the key leaf with another value is still the list's entry, and
// the disagreement is reported (keyedEntries).
type LitKey string

// OpaqueKey is a key a path segment that is a variable with a formatter
// made ("ent.{{ name | upper }}*"): TTP writes the segment as it is, so
// the key is no value of the key leaf the template meant. A map keyed by
// it is the list's entries all the same, but the key is neither checked
// as the leaf's value nor compared with the key leaf an entry holds
// (#803).
type OpaqueKey string

// keyOfType reports whether the key string s reads as a value of the key
// leaf's type (keyValue), its restrictions aside.
func (v *Validator) keyOfType(s string, leaf *yang.Entry) bool {
	typ, typEntry := v.effectiveType(leaf)
	if typ == nil {
		return true
	}
	return v.validateValueType(v.keyValue(s, typ, typEntry), typ, typEntry, false)
}

// sameKey reports whether the key strings a and b are the same value of
// the key leaf's type (read with keyValue: "03" and "3" are the uint8 3),
// and ok when both read as that type.
// A decimal64 is compared as the exact decimal it writes ("1.5" and
// "1.50" are one value), an identityref as the identity it names, its
// module resolved ("foo" and "kl:foo" in module kl are one identity), and
// a union's values as the same key when one of its member types accepts
// both and compares them equal; otherwise they are compared as text.
func (v *Validator) sameKey(a, b string, leaf *yang.Entry) (same, ok bool) {
	if !v.keyOfType(a, leaf) || !v.keyOfType(b, leaf) {
		return a == b, false
	}
	typ, typEntry := v.effectiveType(leaf)
	if typ == nil {
		return a == b, true
	}
	return v.sameOfType(a, b, typ, typEntry), true
}

// sameOfType reports whether the key strings a and b, both values of
// yangType, are one value of it (sameKey).
func (v *Validator) sameOfType(a, b string, yangType *yang.YangType, entry *yang.Entry) bool {
	if a == b {
		return true
	}
	switch yangType.Kind {
	case yang.Ydecimal64:
		x, okx := new(big.Rat).SetString(a)
		y, oky := new(big.Rat).SetString(b)
		return okx && oky && x.Cmp(y) == 0
	case yang.Yidentityref:
		return identityKey(a, entry) == identityKey(b, entry)
	case yang.Yunion:
		for _, m := range yangType.Type {
			va, vb := v.keyValue(a, m, entry), v.keyValue(b, m, entry)
			if v.validateValueType(va, m, entry, false) && v.validateValueType(vb, m, entry, false) && v.sameOfType(a, b, m, entry) {
				return true
			}
		}
		return false
	}
	return sameScalar(v.keyValue(a, yangType, entry), v.keyValue(b, yangType, entry))
}

// identityKey is the identityref value s as "module:name", an
// unqualified name taking the module of the leaf entry (as
// identityrefAccepts reads it).
func identityKey(s string, entry *yang.Entry) string {
	if strings.Contains(s, ":") {
		return s
	}
	if entry != nil {
		if m, err := entry.InstantiatingModule(); err == nil {
			return m + ":" + s
		}
	}
	return s
}

// litDiffMessage is the finding about a key leaf key holding value at an
// entry the literal path segment lit keys in the output.
func litDiffMessage(key, value, lit string) string {
	return fmt.Sprintf("List key '%s' is '%s', but the path segment '%s' keys this entry in the output", key, value, lit)
}

// litEntry notes, for the entry i of ks that a segment keys as k and
// that holds the key leaf leaf as own, a value that disagrees with k
// (both of the key leaf's type, compared as its values: sameKey), and
// that k fails the key leaf (its type or restrictions): the output holds
// k as the key, so it is named whatever the entry holds (when own fails,
// its own check says so). A key a dynamic segment made that is the very
// string the entry holds is the held value's: its own check reports it.
func (w *walker) litEntry(ks *keyedSet, i int, own interface{}, k string, leaf *yang.Entry, lit bool) {
	switch own.(type) {
	case map[string]interface{}, []interface{}, nil:
		return
	}
	d := keyDiff{leaf: leaf.Name, held: call.Str(own), seg: k}
	if (lit || d.held != k) && !w.v.keyValid(k, leaf) {
		if ks.badKeys == nil {
			ks.badKeys = map[int][]keyDiff{}
		}
		ks.badKeys[i] = append(ks.badKeys[i], d)
	}
	if same, ok := w.v.sameKey(d.held, k, leaf); ok && !same {
		if ks.diffs == nil {
			ks.diffs = map[int][]keyDiff{}
		}
		ks.diffs[i] = append(ks.diffs[i], d)
	}
}

// checkLitEntry reports what litEntry noted about the entry i of ks, the
// value of the list node entry (s the entry's scope, located in it): a
// key leaf that disagrees with the segment keying the entry, at the line
// that captured the key leaf, and a key that fails its key leaf, at no
// line. Both are secondary: a bound group whose record the entry is
// reports them too.
func (w *walker) checkLitEntry(ks *keyedSet, i int, entry *yang.Entry, s scope) {
	s.secondary = true
	for _, d := range ks.diffs[i] {
		ds := s
		ds.schema, ds.holder = entry, ks.origs[i]
		w.fail(ds, d.leaf, litDiffMessage(d.leaf, d.held, d.seg))
	}
	for _, d := range ks.badKeys[i] {
		if leaf, ok := lookupChild(entry, d.leaf); ok {
			ls := s
			ls.noLine, ls.ent = true, nil
			ne, nw := len(w.res.Errors), len(w.res.Warnings)
			w.checkKeyValue(ls, leaf, d.seg)
			// Once, however many checks see the entry (MergeResults).
			for _, e := range w.res.Errors[ne:] {
				e.once = true
			}
			for _, e := range w.res.Warnings[nw:] {
				e.once = true
			}
		}
	}
}

// checkKeyValue checks the key string value against the key leaf leaf,
// as the key's own field (s its scope).
func (w *walker) checkKeyValue(s scope, leaf *yang.Entry, value string) {
	data := map[string]interface{}{leaf.Name: w.v.leafKeyValue(value, leaf)}
	s.schema, s.holder = leaf.Parent, data
	depth := len(w.anc)
	w.anc = append(w.anc, data)
	w.validateFieldTypes(data, []string{leaf.Name}, leaf.Parent, s)
	w.validateConstraints(data, []string{leaf.Name}, leaf.Parent, s)
	w.anc = w.anc[:depth]
}

// keyValid reports whether the key string s is a valid value of the key
// leaf: its type and its restrictions (range, length, patterns), as the
// leaf's own check judges it (checkKeyValue, on a walker of its own).
func (v *Validator) keyValid(s string, leaf *yang.Entry) bool {
	w := v.newWalker("", "", RecordOptions{})
	w.checkKeyValue(scope{index: -1, item: -1}, leaf, s)
	return len(w.res.Errors) == 0 && len(w.res.Warnings) == 0
}

// keyLeafOf is the key leaf leaf of the list yangPath names, or nil.
func (v *Validator) keyLeafOf(yangPath, leaf string) *yang.Entry {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || entry.Dir == nil {
		return nil
	}
	return entry.Dir[leaf]
}

// PathKeyFindings are the findings about the key string key that a path
// segment makes in the output, as the key leaf leaf of the list yangPath
// names: its type and restrictions, as keyValid judges them
// (checkKeyValue).
func (v *Validator) PathKeyFindings(yangPath, groupName, leaf, key string) *ValidationResult {
	w := v.newWalker(yangPath, groupName, RecordOptions{})
	if l := v.keyLeafOf(yangPath, leaf); l != nil {
		w.checkKeyValue(scope{index: -1, item: -1}, l, key)
	}
	return w.res
}

// PathKeyValue is the key string key that a path segment makes in the
// output, read as the key leaf leaf of the list yangPath names (keyValue):
// the value a record's check puts back for it (#744). key itself when
// the leaf isn't known.
func (v *Validator) PathKeyValue(yangPath, leaf, key string) interface{} {
	l := v.keyLeafOf(yangPath, leaf)
	if l == nil {
		return key
	}
	return v.leafKeyValue(key, l)
}

// PathKeyDiff is the finding (litDiffMessage) about an entry at the key a
// path segment makes in the output that holds the key leaf leaf of the
// list yangPath names as held, another value (sameKey): only when both
// are valid values of the leaf. A key that isn't is reported on its own
// (PathKeyFindings), and a held value that isn't (a map, a list, null, or
// a value of another type or out of its restrictions) by its own check.
func (v *Validator) PathKeyDiff(yangPath, leaf, key string, held interface{}) (string, bool) {
	l := v.keyLeafOf(yangPath, leaf)
	if l == nil {
		return "", false
	}
	switch held.(type) {
	case map[string]interface{}, []interface{}, nil:
		return "", false
	}
	if !v.keyValid(key, l) || !v.heldValid(held, l) {
		return "", false
	}
	h := call.Str(held)
	if same, ok := v.sameKey(h, key, l); ok && !same {
		return litDiffMessage(leaf, h, key), true
	}
	return "", false
}

// heldValid reports whether held, as a record holds it, is a valid value
// of the leaf: its type and restrictions (checkKeyValue's checks, on the
// value itself rather than a key string).
func (v *Validator) heldValid(held interface{}, leaf *yang.Entry) bool {
	w := v.newWalker("", "", RecordOptions{})
	data := map[string]interface{}{leaf.Name: held}
	s := scope{index: -1, item: -1}
	s.schema, s.holder = leaf.Parent, data
	w.anc = append(w.anc, data)
	w.validateFieldTypes(data, []string{leaf.Name}, leaf.Parent, s)
	w.validateConstraints(data, []string{leaf.Name}, leaf.Parent, s)
	return len(w.res.Errors) == 0 && len(w.res.Warnings) == 0
}
