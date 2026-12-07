package compiled

import "fmt"

// A group bound to YANG with no lines of its own has no records to
// validate: its child groups save into the map at its path. YANG validates
// that map for it, whole and as saved, once the child groups have saved
// (#710): a top group (whatever its path's formatter, #706 review N2), and
// a child of lineless groups whose path doesn't end in "**". Everything in
// the map counts as present (a mandatory leaf, a list key) and every value
// is checked. A value another check sees too (a bound child group's, a
// group's that saved there before) can then be reported twice; the copies
// are dropped from the parse's findings (yang.DedupeResults).
//
// A map the child groups saved nothing into is not validated, so an
// untouched path can't give a false "missing" error. The errors have no
// sample line: the group has no record of its own.

// linelessGroup is a bound group with no lines of its own whose map YANG
// validates (treeRun.lineless).
type linelessGroup struct {
	tg    *treeGroup
	parts []pathPart
	// prev is the map at the path before the tree's records were saved,
	// and vals its values then (preValue), by key: a map they left as it
	// was is not validated.
	prev map[string]interface{}
	vals map[string]interface{}
}

// noteLineless notes, before the tree's records are saved, the bound
// groups with no lines of their own whose map YANG validates, with what
// the map at each one's path holds before. A path must form without a
// record (it is static, or its variables have values already).
func (t *treeRun) noteLineless() {
	if t.r.yangValidator == nil || len(t.top.cg.Patterns) > 0 {
		return
	}
	var visit func(tg *treeGroup)
	visit = func(tg *treeGroup) {
		if len(tg.cg.Patterns) > 0 || tg.void || tg.abs {
			return
		}
		// An anonymous child has its parent's path, and map.
		if tg.yang != "" && (tg == t.top || len(tg.rel) > 0) {
			if parts, ok := t.formPath(tg, nil); ok && len(parts) > 0 && (tg == t.top || parts[len(parts)-1].formatter != "**") {
				l := &linelessGroup{tg: tg, parts: parts, prev: lastMapAt(t.results, parts)}
				if l.prev != nil {
					l.vals = make(map[string]interface{}, len(l.prev))
					for k, v := range l.prev {
						l.vals[k] = preValue(v)
					}
				}
				t.lineless = append(t.lineless, l)
			}
		}
		for _, c := range tg.children {
			visit(c)
		}
	}
	visit(t.top)
}

// linelessJobs, once the child groups have saved, is the validation of
// the map at the path of each lineless group they put something in.
func (t *treeRun) linelessJobs() []yangJob {
	var jobs []yangJob
	for _, l := range t.lineless {
		if l.tg == t.top && len(t.topYang) > 0 {
			continue // records at its path (an anonymous child's) hold it
		}
		into := lastMapAt(t.results, l.parts)
		if into == nil || l.untouched(into) {
			continue // the child groups put nothing there
		}
		var sms []*smRecord
		if t.obs != nil {
			sms = []*smRecord{nil}
		}
		key := l.tg.cg.Name
		if l.tg != t.top {
			key = fmt.Sprintf("%s[%d]", key, t.parentIndex(l.tg))
		}
		// Each finding may be a copy of another check's (a bound child
		// group's, a group's that saved there before).
		jobs = append(jobs, yangJob{key: key, path: l.tg.yang, name: l.tg.cg.Name, group: l.tg.cg, data: into, loc: yangLocator(sms),
			secondary: func(int, string) bool { return true }})
	}
	return jobs
}

// untouched reports whether into is the map that was at l's path before
// the records were saved, with nothing in it changed.
func (l *linelessGroup) untouched(into map[string]interface{}) bool {
	if l.prev == nil || mapID(l.prev) != mapID(into) {
		return false
	}
	for k, v := range into {
		if old, ok := l.vals[k]; !ok || !unchanged(old, v) {
			return false
		}
	}
	return true
}

// noteCanon notes, for yang.DedupeResults, that each of list, the records
// YANG validates, stands for the record of recs at its index when it is a
// copy of it (pathValues.restoreAll).
func (r *Runtime) noteCanon(list, recs []map[string]interface{}) {
	for i, m := range list {
		if i < len(recs) && mapID(m) != mapID(recs[i]) {
			r.yangCanon.set(m, recs[i])
		}
	}
}

// canonOf is the map in the results m stands for (noteCanon, a view of a
// merged dict), or m.
func (r *Runtime) canonOf(m map[string]interface{}) map[string]interface{} {
	for i := 0; i < 4; i++ {
		c := r.yangCanon.at(m)
		if c == nil {
			return m
		}
		m = c
	}
	return m
}

// restoreAll is pv.restoreAll(recs), noting each copy it makes
// (noteCanon).
func (r *Runtime) restoreAll(pv pathValues, recs []map[string]interface{}) []map[string]interface{} {
	list := pv.restoreAll(recs)
	r.noteCanon(list, recs)
	return list
}
