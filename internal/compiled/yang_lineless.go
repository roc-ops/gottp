package compiled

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
// A map is validated only when a child group of the lineless group saved a
// record (saved, tracked when it is saved, whatever it changed: one that
// saves the value the map held already counts), so an untouched path can't
// give a false "missing" error. The errors have no sample line: the group
// has no record of its own.

// linelessGroup is a bound group with no lines of its own whose map YANG
// validates (treeRun.lineless).
type linelessGroup struct {
	tg    *treeGroup
	parts []pathPart
}

// noteLineless notes, before the tree's records are saved, the bound
// groups with no lines of their own whose map YANG validates. A path must
// form without a record (it is static, or its variables have values
// already).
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
				t.lineless = append(t.lineless, &linelessGroup{tg: tg, parts: parts})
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
		if into == nil || !t.childSaved(l.tg) {
			continue // no child group saved a record there
		}
		// The check after the save checks the map as the output has it.
		t.r.noteAfterPlace(l.tg.cg, t.yangKey(l.tg), l.tg.yang, l.tg.nesting(), t.results, l.tg.path, l.parts)
		var sms []*smRecord
		if t.obs != nil {
			sms = []*smRecord{nil}
		}
		// Each finding may be a copy of another check's (a bound child
		// group's, a group's that saved there before).
		jobs = append(jobs, yangJob{key: t.yangKey(l.tg), path: l.tg.yang, name: l.tg.label, group: l.tg.cg, data: into, loc: yangLocator(sms),
			secondary: func(int, string) bool { return true }, nesting: l.tg.nesting()})
	}
	return jobs
}

// childSaved reports whether a group below tg, saving under its path (not
// an outside group), saved a record, an itemized value or a macro's value
// (treeRun.saved).
func (t *treeRun) childSaved(tg *treeGroup) bool {
	for _, c := range tg.children {
		if !c.abs && (t.saved[c] || t.childSaved(c)) {
			return true
		}
	}
	return false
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
	r.notePathVars(list, recs)
	r.noteHeldPathValues(pv, list, recs)
	return list
}

// markSaved notes that tg saved something, when a lineless group's map may
// be validated.
func (t *treeRun) markSaved(tg *treeGroup) {
	if len(t.lineless) == 0 {
		return
	}
	if t.saved == nil {
		t.saved = make(map[*treeGroup]bool)
	}
	t.saved[tg] = true
}
