package compiled

import (
	"fmt"
	"reflect"
	"slices"
)

// A group bound to YANG with no lines of its own has no records to
// validate: its child groups save into the map at its path. YANG validates
// that map for it, as saved, once the child groups have saved.
//
// The whole map is validated, so what it holds counts as present (a
// mandatory leaf, a list key) and its shape is checked. What other
// validations check is left out of the checks of values only
// (yang.RecordOptions.Skip and SkipNode), so each value is reported once:
//
//   - what the map held before the tree's records were saved (another
//     group's values, or an earlier input's), unless they changed it: the
//     run that put it there checks it;
//   - for a top group whose path doesn't end in "**", and a child of
//     lineless groups bound in the same way (#710): what a bound child
//     group checks (its records, or the fields of the map its records
//     merged into that its check holds), and the map of a nested lineless
//     group. Where such a value is is still checked: the field is in the
//     schema, and a container holds one instance.
//
// A top group whose path ends in "**" (#706 review, N2) checks all its
// child groups put there, what its bound child groups check too.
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
	// and vals its values then (preValue), by key.
	prev map[string]interface{}
	vals map[string]interface{}
	// merged is set for a top group whose path ends in "**" (#706): its
	// check leaves out only what the map held before.
	merged bool
}

// owned is what of a map in the results YANG validates for other groups
// (treeRun.yangOwned), each at the schema node its yang= path names: all
// of it (at the paths in all), or the fields a record of recs holds with
// the values the map holds (at that record's path). A lineless group's
// check leaves out only what is validated at the schema node it checks
// the value at (#711 review, B5).
type owned struct {
	all  []string
	recs []ownedRec
}

// ownedRec is a record whose fields another group's YANG check holds, at
// the schema node path.
type ownedRec struct {
	rec  map[string]interface{}
	path string
}

// noteLineless notes, before the tree's records are saved, the bound
// groups with no lines of their own whose map YANG validates, with what
// the map at each one's path holds before. A path must form without a
// record (it is static, or its variables have values already).
func (t *treeRun) noteLineless() {
	if t.r.yangValidator == nil || len(t.top.cg.Patterns) > 0 {
		return
	}
	note := func(tg *treeGroup, parts []pathPart, merged bool) {
		l := &linelessGroup{tg: tg, parts: parts, merged: merged, prev: lastMapAt(t.results, parts)}
		if l.prev != nil {
			l.vals = make(map[string]interface{}, len(l.prev))
			for k, v := range l.prev {
				l.vals[k] = preValue(v)
			}
		}
		t.lineless = append(t.lineless, l)
	}
	if t.top.yang != "" {
		if parts, ok := t.formPath(t.top, nil); ok && len(parts) > 0 && parts[len(parts)-1].formatter == "**" {
			// It validates all its child groups save into its map.
			note(t.top, parts, true)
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
				note(tg, parts, false)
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

// noteOwned notes what YANG validates for tg, a bound child group, of
// the map its record m was just saved as, or merged into, at parts: all
// of it when m is that map; else the fields of the map its records merged
// into that its check holds ("**", yangMerges), or m's own fields (a "_"
// path, which updates the map at its parent's path).
func (t *treeRun) noteOwned(tg *treeGroup, m map[string]interface{}, parts []pathPart) {
	if t.r.yangValidator == nil || tg.yang == "" || tg.parent == nil || !t.prunes() {
		return
	}
	into := lastMapAt(t.results, parts)
	if into == nil {
		return
	}
	o := t.ownedOf(into)
	switch {
	case mapID(into) == mapID(m):
		o.addAll(tg.yang)
	case parts[len(parts)-1].formatter == "**":
		if e, ok := t.mergedYANG[tg.cg].get(into); ok {
			// Its view, filled by yangMerges.finish before validation.
			o.addRec(e.view, tg.yang)
			return
		}
		o.addRec(m, tg.yang)
	default:
		o.addRec(m, tg.yang)
	}
}

// addAll notes that a check at path holds all of the map.
func (o *owned) addAll(path string) {
	if !slices.Contains(o.all, path) {
		o.all = append(o.all, path)
	}
}

// addRec notes that a check at path holds rec's fields.
func (o *owned) addRec(rec map[string]interface{}, path string) {
	for _, r := range o.recs {
		if mapID(r.rec) == mapID(rec) && r.path == path {
			return
		}
	}
	o.recs = append(o.recs, ownedRec{rec: rec, path: path})
}

// ownedOf is into's entry in yangOwned, made when there is none.
func (t *treeRun) ownedOf(into map[string]interface{}) *owned {
	o := t.yangOwned.at(into)
	if o == nil {
		o = &owned{}
		t.yangOwned.set(into, o)
	}
	return o
}

// linelessJobs, once the child groups have saved and yangMerges.finish
// has run, is the validation of the map at the path of each lineless
// group they put something in. The map of a nested one is left out of
// the checks of those above it.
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
		if l.tg != t.top {
			t.ownedOf(into).addAll(l.tg.yang)
		}
		var sms []*smRecord
		if t.obs != nil {
			sms = []*smRecord{nil}
		}
		key := l.tg.cg.Name
		if l.tg != t.top {
			key = fmt.Sprintf("%s[%d]", key, t.parentIndex(l.tg))
		}
		j := yangJob{key: key, path: l.tg.yang, name: l.tg.cg.Name, group: l.tg.cg, data: into, loc: yangLocator(sms), skip: t.skipFor(l, into)}
		if !l.merged {
			j.skipNode = t.ownedNode
		}
		jobs = append(jobs, j)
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

// skipFor reports the fields l's check of into leaves to other
// validations: a field of into it held before, unchanged, and (unless l
// is merged) a field of any map that a bound child group checks at the
// schema node path, where l's check validates the map.
func (t *treeRun) skipFor(l *linelessGroup, into map[string]interface{}) func(map[string]interface{}, string, string) bool {
	before := l.prev != nil && mapID(l.prev) == mapID(into)
	return func(holder map[string]interface{}, name, path string) bool {
		if before && mapID(holder) == mapID(into) {
			if old, ok := l.vals[name]; ok && unchanged(old, holder[name]) {
				return true
			}
		}
		if l.merged {
			return false
		}
		o := t.yangOwned.at(holder)
		if o == nil {
			return false
		}
		for _, r := range o.recs {
			if v, ok := r.rec[name]; ok && r.path == path && sameSaved(v, holder[name]) {
				return true
			}
		}
		return false
	}
}

// ownedNode reports whether another group's check holds all of m, at
// the schema node path, where the lineless check validates m.
func (t *treeRun) ownedNode(m map[string]interface{}, path string) bool {
	o := t.yangOwned.at(m)
	return o != nil && slices.Contains(o.all, path)
}

// sameSaved reports whether a and b are the same saved value: the same dict or
// list (by identity), or equal values.
func sameSaved(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		return ok && mapID(x) == mapID(y)
	case []interface{}:
		y, ok := b.([]interface{})
		return ok && len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
	}
	return reflect.DeepEqual(a, b)
}
