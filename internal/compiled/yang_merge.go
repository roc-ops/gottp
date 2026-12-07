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
		vals[k] = shallowState(v)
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

// finish fills each view with its map as saved, without the keys the map
// held before; what the latest record's child groups saved is located at
// that record.
func (ms yangMerges) finish() {
	for _, t := range ms {
		for _, ent := range t {
			e := ent.v
			e.claim(e.into, e.last)
			for k, v := range e.into {
				if old, ok := e.pre[k]; !ok || !unchanged(old, v) {
					e.view[k] = v
				}
			}
		}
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

// valueState is what unchanged compares of a dict or list value: its
// identity and length, which a save into it in place changes.
type valueState struct {
	id  uintptr
	n   int
	ptr bool
}

// shallowState is v as unchanged compares it later: a dict's or list's
// valueState, else v itself.
func shallowState(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		return valueState{id: mapID(x), n: len(x), ptr: true}
	case []interface{}:
		return valueState{id: reflect.ValueOf(x).Pointer(), n: len(x), ptr: true}
	}
	return v
}

// unchanged reports whether v is still the value old (shallowState)
// recorded. A value that can't be compared counts as changed.
func unchanged(old, v interface{}) bool {
	cur := shallowState(v)
	if s, ok := old.(valueState); ok {
		c, ok := cur.(valueState)
		return ok && c == s
	}
	if _, ok := cur.(valueState); ok {
		return false
	}
	if old == nil || cur == nil {
		return old == nil && cur == nil
	}
	t := reflect.TypeOf(old)
	return t == reflect.TypeOf(cur) && t.Comparable() && old == cur
}
