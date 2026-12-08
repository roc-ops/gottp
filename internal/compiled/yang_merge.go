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
	// both nil when source maps are off. firstOwn is the first record's
	// own fields, as parsed.
	first, last *smRecord
	firstOwn    map[string]interface{}
	// pending are keys into may have gained since claimInto last ran
	// (hint), counted the keys of into it has seen, and done how many of
	// them into holds.
	pending []string
	counted map[string]struct{}
	done    int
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
		e.claimInto(e.last)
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
		e.claimOwn(own, smr)
		e.claimInto(smr, own)
		e.last = smr
		return nil, false
	}
	e := &yangMerge{into: into, view: map[string]interface{}{}, first: smr, last: smr, firstOwn: own}
	if snap.prev != nil && mapID(snap.prev) == mapID(into) {
		e.pre = snap.vals
	}
	e.claimOwn(own, smr)
	e.claimInto(smr, own)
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

// claimOwn is claim for own, a record's own fields as parsed, only those
// whose value the map holds (the merge kept no earlier one): a value the
// merge dropped is not the record's to be located at (#727 review N1).
func (e *yangMerge) claimOwn(own map[string]interface{}, smr *smRecord) {
	if e.first == nil || smr == nil {
		return
	}
	kept := make(map[string]interface{}, len(own))
	for k, v := range own {
		if reflect.DeepEqual(v, e.into[k]) {
			kept[k] = v
		}
	}
	e.claim(kept, smr)
}

// noLine locates a field at no line: an owner with no matches.
var noLine = &smRecord{}

// unlocate gives no line to each field of the view that no record claimed
// when the first record's own value for it isn't the map's (the merge kept
// a value the map held before over the record's: its match captured a
// value the output doesn't hold), or when the map held it before,
// unchanged, and the record has none (no record of the merge put it
// there) (#727 review N1). No line is better than a wrong one. A value the
// map held before that this run changed keeps the record's first line,
// the parent record of the child group that changed it.
func (e *yangMerge) unlocate() {
	if e.first == nil {
		return
	}
	for k, v := range e.into {
		if _, ok := e.first.owners[k]; ok {
			continue
		}
		if own, ok := e.firstOwn[k]; ok {
			if reflect.DeepEqual(own, v) {
				continue
			}
		} else if old, held := e.pre[k]; !held || !unchanged(old, v) {
			continue
		}
		if e.first.owners == nil {
			e.first.owners = map[string]*smRecord{}
		}
		e.first.owners[k] = noLine
	}
}

// claimInto is claim(e.into, smr), reading only the keys into may have
// gained since it last ran (#725): a map a static "**" path merges every
// record into gains a key or two with each (the record's own fields, its
// child groups'), and walking all of it for each record is quadratic. It
// reads the keys of the records owns (the record merged, whose fields the
// merge adds) and the keys hint noted; it walks into's whole key set only
// when into then holds keys it hasn't seen (a save hint didn't see, such as
// another group's). The parse removes no key from a map in the results
// while it saves records, so a key count that adds up means none is
// missed.
func (e *yangMerge) claimInto(smr *smRecord, owns ...map[string]interface{}) {
	if e.first == nil || smr == nil {
		return
	}
	if e.counted == nil {
		e.counted = make(map[string]struct{}, len(e.into))
	}
	for _, own := range owns {
		for k := range own {
			e.count(k, smr)
		}
	}
	for _, k := range e.pending {
		e.count(k, smr)
	}
	e.pending = e.pending[:0]
	if len(e.into) == e.done {
		return
	}
	e.done = 0
	for k := range e.into {
		e.counted[k] = struct{}{}
		e.done++
		e.own(k, smr)
	}
}

// count notes that into holds k, if it does, which claimInto locates at
// smr when it hasn't seen it before.
func (e *yangMerge) count(k string, smr *smRecord) {
	if _, ok := e.counted[k]; ok {
		return
	}
	if _, ok := e.into[k]; !ok {
		return
	}
	e.counted[k] = struct{}{}
	e.done++
	e.own(k, smr)
}

// own locates k at smr, unless it is in pre or has a record already.
func (e *yangMerge) own(k string, smr *smRecord) {
	if _, ok := e.pre[k]; ok {
		return
	}
	if _, ok := e.first.owners[k]; ok {
		return
	}
	if e.first.owners == nil {
		e.first.owners = map[string]*smRecord{}
	}
	e.first.owners[k] = smr
}

// hint notes, for claimInto, the keys a save of data at parts below root
// may have added to a map g's records merged into: the key the path takes
// out of each map on it (dictByPath adds it when missing), and data's keys
// in the map at its end (a merge adds them). It costs a lookup per map on
// the path, and nothing when no record merged anywhere or source maps are
// off.
//
// saver is the group that saved. A key it adds to a map another group g
// merged into, when saver is neither g nor below it, is not g's (#727
// review M1): it is noted in g's pre, as a key the map held before, so g's
// view has no line for it and its findings about it are copies of the
// check of the group that put it there.
func (ms yangMerges) hint(root map[string]interface{}, parts []pathPart, data interface{}, saver *treeGroup) {
	if len(ms) == 0 {
		return
	}
	note := func(m map[string]interface{}, keys ...string) {
		for g, t := range ms {
			e, ok := t.get(m)
			if !ok {
				continue
			}
			if saver.under(g) {
				if e.first != nil {
					e.pending = append(e.pending, keys...)
				} else {
					e.mine(keys)
				}
				continue
			}
			for _, k := range keys {
				e.foreign(k)
			}
		}
	}
	var cur interface{} = root
	for _, key := range walkKeys(parts) {
		m, ok := lastMap(cur)
		if !ok {
			return
		}
		note(m, key)
		if cur, ok = m[key]; !ok {
			return
		}
	}
	m, ok := lastMap(cur)
	dm, isMap := data.(map[string]interface{})
	if !ok || !isMap {
		return
	}
	for k := range dm {
		note(m, k)
	}
}

// foreign notes that k, if it is new to into, was put there by another
// group than e's (hint): in pre, as a key into held before.
func (e *yangMerge) foreign(k string) {
	v, ok := e.into[k]
	if !ok {
		return
	}
	if _, ok := e.pre[k]; ok {
		return
	}
	if e.first != nil && e.last != nil {
		// The keys g's own saves noted are g's: locate them now, as
		// claimInto would, so k is told from them.
		if e.counted == nil {
			e.counted = make(map[string]struct{}, len(e.into))
		}
		for _, p := range e.pending {
			e.count(p, e.last)
		}
		e.pending = e.pending[:0]
		if _, ok := e.first.owners[k]; ok {
			return
		}
	}
	if _, ok := e.counted[k]; ok {
		return
	}
	if e.pre == nil {
		e.pre = map[string]interface{}{}
	}
	e.pre[k] = preValue(v)
}

// mine notes, with source maps off (no claimInto), keys a save by e's
// group or a group below it noted, which foreign then leaves to it.
func (e *yangMerge) mine(keys []string) {
	if e.counted == nil {
		e.counted = make(map[string]struct{}, len(e.into))
	}
	for _, k := range keys {
		if _, ok := e.into[k]; ok {
			e.counted[k] = struct{}{}
		}
	}
}

// under reports whether tg is g's group or below it; a nil tg is not.
func (tg *treeGroup) under(g *compiler.CompiledGroup) bool {
	for ; tg != nil; tg = tg.parent {
		if tg.cg == g {
			return true
		}
	}
	return false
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
			e.claimInto(e.last)
			e.unlocate()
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
func (ms yangMerges) secondary(r *Runtime, g *compiler.CompiledGroup, recs []map[string]interface{}) func(int, string) bool {
	if len(ms[g]) == 0 {
		return nil
	}
	var pre []map[string]interface{}
	var into []map[string]interface{}
	for i, m := range recs {
		if e := ms.viewOf(r, g, m); e != nil && len(e.pre) > 0 {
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

// viewOf is the merge of g whose view m is, or nil: one lookup by
// identity, through the map the view stands for (finish), not a scan of
// g's maps (#723, #727 review M2: secondary runs per parent record).
func (ms yangMerges) viewOf(r *Runtime, g *compiler.CompiledGroup, m map[string]interface{}) *yangMerge {
	into := r.yangCanon.at(m)
	if into == nil {
		return nil
	}
	if e, ok := ms[g].get(into); ok && mapID(e.view) == mapID(m) {
		return e
	}
	return nil
}

// isView reports whether m is a view of a map g's records merged into.
func (ms yangMerges) isView(r *Runtime, g *compiler.CompiledGroup, m map[string]interface{}) bool {
	return ms.viewOf(r, g, m) != nil
}

// oneMerged is the data YANG validates for g's records recs (restored, as
// list): the one map they merged into, alone, when that is all there is,
// as a nested group's one record is, so its messages name no item.
func oneMerged(r *Runtime, ms yangMerges, g *compiler.CompiledGroup, list []map[string]interface{}, recs []map[string]interface{}) interface{} {
	if len(recs) == 1 && ms.isView(r, g, recs[0]) {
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
