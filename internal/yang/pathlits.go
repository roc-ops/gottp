package yang

import (
	"fmt"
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
// value has no line. Only a list with one key is keyed by one segment;
// at a list with several keys a literal segment is no key, as for a
// dynamic one, and is judged as before.

// PathLit is a literal segment of a group's path that the path places at
// the key leaf Leaf of a list with one key (PathPlan): of the bound list
// itself (Own), or of a list above the bound node. Seg is the segment's
// index in the path, and Value its key in the output (the runtime may
// normalize it, as it does the key).
type PathLit struct {
	Leaf  *yang.Entry
	Own   bool
	Seg   int
	Value string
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
// path places at a single-key list's key (#740). Both are nil when the
// path doesn't match the schema exactly.
func (v *Validator) PathPlan(yangPath string, segs []string) (PathKeys, []PathLit) {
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
		case e.IsList() && i >= 1 && names[i-1] == e.Name:
			if lit := litAt(e, segs[i], i); lit != nil {
				lit.Own = e == entry
				lits = append(lits, *lit)
			}
			i -= 2
		case names[i] == e.Name && (!e.IsList() || e == entry):
			i--
		default:
			return keys, nil
		}
	}
	if i >= 0 {
		return keys, nil
	}
	return keys, lits
}

// litAt is the literal key segment seg (index i) of the list e, when e
// has one key and seg is literal, or nil.
func litAt(e *yang.Entry, seg string, i int) *PathLit {
	k := keyNames(e)
	if len(k) != 1 {
		return nil
	}
	val, ok := LitKeySeg(seg)
	if !ok {
		return nil
	}
	leaf, ok := lookupChild(e, k[0])
	if !ok {
		return nil
	}
	return &PathLit{Leaf: leaf, Seg: i, Value: val}
}

// PathLitsBelow is the literal segments of segs from index from on that
// place a single-key list's key below yangPath's node, matched down from
// it: a container is its name's segment, and a list its name's segment
// followed by its key's. It stops where the path leaves the schema, with
// the segments matched so far: the path of an unbound group under a
// bound one, whose records the bound group's check judges (#740).
func (v *Validator) PathLitsBelow(yangPath string, segs []string, from int) []PathLit {
	e, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || e == nil {
		return nil
	}
	var out []PathLit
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
		if i+1 >= len(segs) {
			break
		}
		lit := litAt(child, segs[i+1], i+1)
		if lit == nil {
			break
		}
		out = append(out, *lit)
		e, i = child, i+2
	}
	return out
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
			switch own.(type) {
			case map[string]interface{}, []interface{}, nil:
				continue // reported as the field it is
			}
			if s := call.Str(own); s != lit.Value {
				if w.litDiffers == nil {
					w.litDiffers = map[int][]litDiff{}
				}
				w.litDiffers[item] = append(w.litDiffers[item], litDiff{key: key, value: s, lit: lit.Value})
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
}

// checkLits reports each key leaf of the record of item item (s its
// scope) that holds another value than the literal segment keying the
// record's entry in the output (litRecord), at the line that captured
// it: the output holds both, and they disagree.
func (w *walker) checkLits(item int, s scope) {
	for _, d := range w.litDiffers[item] {
		w.fail(s, d.key, fmt.Sprintf("List key '%s' is '%s', but the path segment '%s' keys this entry in the output", d.key, d.value, d.lit))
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
		if lit.Own {
			continue
		}
		data := map[string]interface{}{lit.Leaf.Name: w.v.leafKeyValue(lit.Value, lit.Leaf)}
		ks := s
		ks.noLine = true
		ks.schema, ks.holder = lit.Leaf.Parent, data
		depth := len(w.anc)
		w.anc = append(w.anc, data)
		w.validateFieldTypes(data, []string{lit.Leaf.Name}, lit.Leaf.Parent, ks)
		w.validateConstraints(data, []string{lit.Leaf.Name}, lit.Leaf.Parent, ks)
		w.anc = w.anc[:depth]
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
