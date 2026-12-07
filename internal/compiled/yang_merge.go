package compiled

import (
	"reflect"

	"github.com/roc-ops/gottp/internal/compiler"
)

// yangMerges holds, per group, the maps in the results a "**" path merged
// the group's records into (#704). YANG validates such a map as saved, in
// place of the records merged into it: the merge keeps the first value of
// each field, so a value it dropped is not in the results and isn't
// judged. What it validates is the map without the keys it held before
// the group's first record merged into it (another group's, or another
// input's run of this group): only what this group's records, and their
// child groups, put there, each value once, by the run that put it there.
type yangMerges map[*compiler.CompiledGroup]mapTable[*yangMerge]

// yangMerge is one map a group's records merged into.
type yangMerge struct {
	into map[string]interface{}
	// pre are the values into held before the group's first record merged
	// into it, by key, which YANG doesn't validate for the group unless
	// the group's records or child groups changed them (unchanged).
	pre map[string]interface{}
	// view is what YANG validates: into without pre, filled by finish.
	view map[string]interface{}
	// first is the smRecord of the first record merged into the map, which
	// locates the view's fields (its owners), and last the latest one;
	// both nil when source maps are off.
	first, last *smRecord
}

// mergeSnapshot is what yangMerges.before saw of the map at a record's
// path before the record was saved.
type mergeSnapshot struct {
	prev map[string]interface{}
	vals map[string]interface{}
}

// before is called before a record of g is saved at a "**" path whose map
// is now prev (nil when there is none). The keys of prev that no record of
// g has claimed were put there by the child groups of g's latest record
// merged into it, which they are located at. It returns prev's keys, for
// add, when g has merged into prev before.
func (ms yangMerges) before(g *compiler.CompiledGroup, prev map[string]interface{}) mergeSnapshot {
	if prev == nil {
		return mergeSnapshot{}
	}
	if e, ok := ms[g].get(prev); ok {
		e.claim(e.into, e.last)
		return mergeSnapshot{prev: prev}
	}
	vals := make(map[string]interface{}, len(prev))
	for k, v := range prev {
		vals[k] = preValue(v)
	}
	return mergeSnapshot{prev: prev, vals: vals}
}

// add notes that a record of g, whose own fields are own and whose
// smRecord is smr, merged into into; snap is before's for the record. The
// first time it returns the view YANG validates in the record's place and
// true; after that, nil and false.
func (ms *yangMerges) add(g *compiler.CompiledGroup, into map[string]interface{}, snap mergeSnapshot, own map[string]interface{}, smr *smRecord) (map[string]interface{}, bool) {
	if *ms == nil {
		*ms = yangMerges{}
	}
	t := (*ms)[g]
	if e, seen := t.get(into); seen {
		e.claim(own, smr)
		e.claim(into, smr)
		e.last = smr
		return nil, false
	}
	e := &yangMerge{into: into, view: map[string]interface{}{}, first: smr, last: smr}
	if snap.prev != nil && mapID(snap.prev) == mapID(into) {
		e.pre = snap.vals
	}
	e.claim(own, smr)
	e.claim(into, smr)
	t.set(into, e)
	(*ms)[g] = t
	return e.view, true
}

// claim locates the keys of m that are in the view (not pre) and have no
// record yet at smr.
func (e *yangMerge) claim(m map[string]interface{}, smr *smRecord) {
	if e.first == nil || smr == nil {
		return
	}
	for k := range m {
		if _, ok := e.pre[k]; ok {
			continue
		}
		if _, ok := e.first.owners[k]; ok {
			continue
		}
		if e.first.owners == nil {
			e.first.owners = map[string]*smRecord{}
		}
		e.first.owners[k] = smr
	}
}

// finish fills each view with its map as saved, whole (#710): what the
// map held before is checked too, so a value another group put there
// unchecked, or checked against another schema node, or changed after its
// check, is judged; a value the check that put it there reports too is
// dropped from the parse's findings as a copy (yang.DedupeResults). Values
// this group's records and their child groups put there are located at
// those records (claim); the others have no line. The view stands for the
// map (Runtime.canonOf).
func (ms yangMerges) finish(r *Runtime) {
	for _, t := range ms {
		for _, ent := range t {
			e := ent.v
			e.claim(e.into, e.last)
			for k, v := range e.into {
				e.view[k] = v
			}
			r.yangCanon.set(e.view, e.into)
		}
	}
}

// secondary reports, for the records recs YANG validates for g, the
// fields of a view that the map held, unchanged, before g's first record
// merged into it: a check that put them there may report them too, and
// yang.DedupeResults may drop this check's findings as copies. Nil when
// no record is a view.
func (ms yangMerges) secondary(g *compiler.CompiledGroup, recs []map[string]interface{}) func(int, string) bool {
	// The views that held something before, by identity: one lookup per
	// record, not a scan of g's maps (#723), which a dynamic path makes
	// one per record.
	var views mapTable[*yangMerge]
	for _, ent := range ms[g] {
		if len(ent.v.pre) > 0 {
			views.set(ent.v.view, ent.v)
		}
	}
	if len(views) == 0 {
		return nil
	}
	var pre []map[string]interface{}
	var into []map[string]interface{}
	for i, m := range recs {
		if e, ok := views.get(m); ok {
			if pre == nil {
				pre = make([]map[string]interface{}, len(recs))
				into = make([]map[string]interface{}, len(recs))
			}
			pre[i], into[i] = e.pre, e.into
		}
	}
	if pre == nil {
		return nil
	}
	return func(item int, field string) bool {
		if item < 0 || item >= len(pre) || pre[item] == nil {
			return false
		}
		old, ok := pre[item][field]
		return ok && unchanged(old, into[item][field])
	}
}

// isView reports whether m is a view of a map merged into.
func (ms yangMerges) isView(g *compiler.CompiledGroup, m map[string]interface{}) bool {
	for _, ent := range ms[g] {
		if mapID(ent.v.view) == mapID(m) {
			return true
		}
	}
	return false
}

// oneMerged is the data YANG validates for g's records recs (restored, as
// list): the one map they merged into, alone, when that is all there is,
// as a nested group's one record is, so its messages name no item.
func oneMerged(ms yangMerges, g *compiler.CompiledGroup, list []map[string]interface{}, recs []map[string]interface{}) interface{} {
	if len(recs) == 1 && ms.isView(g, recs[0]) {
		return list[0]
	}
	return list
}

// preValue is v as unchanged compares it later: a deep copy of a
// dict or list, so a save anywhere inside it counts as a change, else v.
func preValue(v interface{}) interface{} {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return deepCopyValue(v)
	}
	return v
}

// unchanged reports whether v still equals old (preValue), all the
// way down.
func unchanged(old, v interface{}) bool {
	return reflect.DeepEqual(old, v)
}
