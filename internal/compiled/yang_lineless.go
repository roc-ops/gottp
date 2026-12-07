package compiled

import (
	"fmt"
	"maps"
	"slices"
)

// A group bound to YANG with no lines of its own has no records to
// validate: its child groups save into the map at its path. YANG validates
// that map for it, once the child groups have saved, as it validates a map
// records merged into (yangMerges): without what the map held before the
// tree's records were saved, unless they changed it.
//
//   - A top group whose path ends in "**" (#706 review, N2) checks the
//     whole map, what its bound child groups check too.
//   - A top group whose path doesn't end in "**", and a child of lineless
//     groups bound in the same way, check the map without what a bound
//     child group checks (#710): each value is checked once, by the
//     nearest bound group. A nested lineless group's map is left out of
//     the check of a lineless group above it in the same way.
//
// A map the child groups saved nothing into is not validated, so an
// untouched path can't give a false "missing" error. The errors have no
// sample line: the group has no record of its own.

// linelessGroup is a bound group with no lines of its own whose map YANG
// validates (treeRun.lineless).
type linelessGroup struct {
	tg    *treeGroup
	parts []pathPart
	snap  mergeSnapshot
	// merged is set for a top group whose path ends in "**" (#706): its
	// view goes to the top group's records as it is, nothing left out.
	merged bool
	// view is what YANG validates for a group that isn't merged, filled
	// by yangMerges.finish and pruned by finishLineless; nil when the
	// child groups put nothing there.
	view map[string]interface{}
}

// noteLineless notes, before the tree's records are saved, the bound
// groups with no lines of their own whose map YANG validates, with what
// the map at each one's path holds before. A path must form without a
// record (it is static, or its variables have values already).
func (t *treeRun) noteLineless() {
	if t.r.yangValidator == nil || len(t.top.cg.Patterns) > 0 {
		return
	}
	if t.top.yang != "" {
		if parts, ok := t.formPath(t.top, nil); ok && len(parts) > 0 && parts[len(parts)-1].formatter == "**" {
			// It validates all its child groups save into its map.
			t.lineless = []*linelessGroup{{tg: t.top, parts: parts, merged: true, snap: t.mergedYANG.before(t.top.cg, lastMapAt(t.results, parts))}}
			return
		}
	}
	var visit func(tg *treeGroup)
	visit = func(tg *treeGroup) {
		if len(tg.cg.Patterns) > 0 || tg.void || tg.abs {
			return
		}
		// An anonymous child has its parent's path, and map.
		if tg.yang != "" && (tg == t.top || len(tg.rel) > 0) {
			if parts, ok := t.formPath(tg, nil); ok && len(parts) > 0 && parts[len(parts)-1].formatter != "**" {
				t.lineless = append(t.lineless, &linelessGroup{tg: tg, parts: parts, snap: t.mergedYANG.before(tg.cg, lastMapAt(t.results, parts))})
			}
		}
		for _, c := range tg.children {
			visit(c)
		}
	}
	visit(t.top)
}

// prunes reports whether a lineless group's check leaves out what bound
// child groups check (yangOwned).
func (t *treeRun) prunes() bool {
	return len(t.lineless) > 0 && !t.lineless[0].merged
}

// noteOwned notes the map a record of tg was just saved as, or merged
// into, at parts, when tg is a bound child group, which validates it.
func (t *treeRun) noteOwned(tg *treeGroup, parts []pathPart) {
	if t.r.yangValidator == nil || tg.yang == "" || tg.parent == nil || !t.prunes() {
		return
	}
	if m := lastMapAt(t.results, parts); m != nil {
		t.yangOwned.set(m, true)
	}
}

// addLineless adds, once the child groups have saved, the map at the path
// of each lineless group they put something in: to the records YANG
// validates at the top group's path for a merged top group, else as the
// group's view.
func (t *treeRun) addLineless() {
	for _, l := range t.lineless {
		if l.tg == t.top && len(t.topYang) > 0 {
			continue // records at its path (an anonymous child's) hold it
		}
		into := lastMapAt(t.results, l.parts)
		if into == nil || l.untouched(into) {
			continue // the child groups put nothing there
		}
		view, ok := t.mergedYANG.add(l.tg.cg, into, l.snap, nil, nil)
		if !ok {
			continue
		}
		if l.merged {
			t.topYang = append(t.topYang, view)
			if t.obs != nil {
				t.topYangSM = append(t.topYangSM, nil)
			}
			continue
		}
		l.view = view
		if l.tg != t.top {
			// Validated for l.tg, so left out of the check of a lineless
			// group above it.
			t.yangOwned.set(into, true)
		}
	}
}

// untouched reports whether into is the map that was at l's path before
// the records were saved, with nothing in it changed.
func (l *linelessGroup) untouched(into map[string]interface{}) bool {
	if l.snap.prev == nil || mapID(l.snap.prev) != mapID(into) {
		return false
	}
	return !slices.ContainsFunc(slices.Collect(maps.Keys(into)), func(k string) bool {
		old, ok := l.snap.vals[k]
		return !ok || !unchanged(old, into[k])
	})
}

// finishLineless, after yangMerges.finish, leaves out of each lineless
// group's view what bound child groups validate, and returns the jobs of
// the nested ones; a top group's view becomes its record. A view left
// empty is not validated.
func (t *treeRun) finishLineless() []yangJob {
	var jobs []yangJob
	for _, l := range t.lineless {
		if l.view == nil {
			continue
		}
		pruneOwned(l.view, t.yangOwned)
		if len(l.view) == 0 {
			continue
		}
		var sms []*smRecord
		if t.obs != nil {
			sms = []*smRecord{nil}
		}
		if l.tg == t.top {
			t.topYang = append(t.topYang, l.view)
			t.topYangSM = append(t.topYangSM, sms...)
			continue
		}
		jobs = append(jobs, yangJob{key: fmt.Sprintf("%s[%d]", l.tg.cg.Name, t.parentIndex(l.tg)), path: l.tg.yang, name: l.tg.cg.Name, group: l.tg.cg,
			data: l.view, loc: yangLocator(sms)})
	}
	return jobs
}

// pruneOwned removes from view, in place, the maps in owned at any depth
// below it (see withoutOwned).
func pruneOwned(view map[string]interface{}, owned mapTable[bool]) {
	if len(owned) == 0 {
		return
	}
	for k, v := range view {
		nv, keep, changed := withoutOwned(v, owned)
		switch {
		case !keep:
			delete(view, k)
		case changed:
			view[k] = nv
		}
	}
}

// withoutOwned is v without the maps in owned at any depth, copying what
// it changes (v is in the results). keep is false when nothing is left of
// v: it is an owned map, or a map or list that held only what was removed.
func withoutOwned(v interface{}, owned mapTable[bool]) (out interface{}, keep, changed bool) {
	switch x := v.(type) {
	case map[string]interface{}:
		if owned.at(x) {
			return nil, false, true
		}
		var c map[string]interface{}
		for k, e := range x {
			ne, keepE, changedE := withoutOwned(e, owned)
			if !changedE {
				continue
			}
			if c == nil {
				c = maps.Clone(x)
			}
			if keepE {
				c[k] = ne
			} else {
				delete(c, k)
			}
		}
		if c == nil {
			return x, true, false
		}
		return c, len(c) > 0, true
	case []interface{}:
		var c []interface{}
		for i, e := range x {
			ne, keepE, changedE := withoutOwned(e, owned)
			if changedE && c == nil {
				c = slices.Clone(x[:i:i])
			}
			if c != nil && keepE {
				c = append(c, ne)
			}
		}
		if c == nil {
			return x, true, false
		}
		return c, len(c) > 0, true
	}
	return v, true, false
}
