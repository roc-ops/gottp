package compiled

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/roc-ops/gottp/internal/yang"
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

// owned is what of a map in the results YANG validates for other groups,
// each at its yang= path's schema node: all of it (at the nodes in all),
// or the fields a record of recs holds with the values the map holds (at
// that record's node). A lineless group's check leaves out only what was
// validated at the schema node it checks the value at (#711 review, B5
// and B7); an unprefixed path, which may resolve in any module, covers
// nothing (yang.Validator.SchemaNode).
type owned struct {
	all  []yang.SchemaNode
	recs []ownedRec
}

// ownedRec is a record whose fields another group's YANG check holds, at
// the schema node node.
type ownedRec struct {
	rec  map[string]interface{}
	node yang.SchemaNode
}

// addAll notes that a check at node holds all of the map.
func (o *owned) addAll(node yang.SchemaNode) {
	if !slices.Contains(o.all, node) {
		o.all = append(o.all, node)
	}
}

// addRec notes that a check at node holds rec's fields.
func (o *owned) addRec(rec map[string]interface{}, node yang.SchemaNode) {
	for _, r := range o.recs {
		if mapID(r.rec) == mapID(rec) && r.node == node {
			return
		}
	}
	o.recs = append(o.recs, ownedRec{rec: rec, node: node})
}

// coversAll reports whether a check at node holds all of the map.
func (o *owned) coversAll(node yang.SchemaNode) bool {
	return o != nil && node != nil && slices.Contains(o.all, node)
}

// covers reports whether a check at node holds the field name of holder,
// the map o is about, with the value it holds.
func (o *owned) covers(holder map[string]interface{}, name string, node yang.SchemaNode) bool {
	if o == nil || node == nil {
		return false
	}
	if slices.Contains(o.all, node) {
		return true
	}
	for _, r := range o.recs {
		if v, ok := r.rec[name]; ok && r.node == node && sameSaved(v, holder[name]) {
			return true
		}
	}
	return false
}

// ownedIn is into's entry in table, made when there is none.
func ownedIn(table *mapTable[*owned], into map[string]interface{}) *owned {
	o := table.at(into)
	if o == nil {
		o = &owned{}
		table.set(into, o)
	}
	return o
}

// yangNode is the schema node path resolves to (yang.Validator.SchemaNode),
// resolved once per parse; nil when it resolves to none deterministically.
func (r *Runtime) yangNode(path string) yang.SchemaNode {
	if r.yangValidator == nil || path == "" {
		return nil
	}
	if n, ok := r.yangNodes[path]; ok {
		return n
	}
	n, _ := r.yangValidator.SchemaNode(path)
	if r.yangNodes != nil {
		r.yangNodes[path] = n
	}
	return n
}

// noteCovered notes in table what a check at node holds of the map at
// parts in results, once a bound group's record m was saved there: all of
// it when m is that map; else the fields of view, the map's view a "**"
// path's merges validate (yangMerges), when there is one, or m's own
// fields (a "_" path, which updates the map at its parent's path).
func noteCovered(table *mapTable[*owned], results map[string]interface{}, parts []pathPart, m, view map[string]interface{}, node yang.SchemaNode) {
	if node == nil {
		return
	}
	into := lastMapAt(results, parts)
	if into == nil {
		return
	}
	o := ownedIn(table, into)
	switch {
	case mapID(into) == mapID(m):
		o.addAll(node)
	case view != nil:
		o.addRec(view, node)
	default:
		o.addRec(m, node)
	}
}

// coveredBefore reports whether a check of this parse validated the field
// name of into, as it held it before the tree's records were saved, at
// node, into's schema node: the field of into, or the whole value, a map
// or the maps of a list, at the field's schema node.
func (r *Runtime) coveredBefore(into map[string]interface{}, name string, node yang.SchemaNode) bool {
	if r.yangCovered.at(into).covers(into, name, node) {
		return true
	}
	child := yang.ChildNode(node, name)
	if child == nil {
		return false
	}
	switch v := into[name].(type) {
	case map[string]interface{}:
		return r.yangCovered.at(v).coversAll(child)
	case []interface{}:
		for _, e := range v {
			m, ok := e.(map[string]interface{})
			if !ok || !r.yangCovered.at(m).coversAll(child) {
				return false
			}
		}
		return len(v) > 0
	}
	return false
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

// noteOwned notes what YANG validates for tg, a bound group, of the map
// its record m was just saved as, or merged into, at parts
// (noteCovered): in the parse's table, for the checks of lineless groups
// of later runs, and in the run's, when tg is a child group whose check a
// lineless group of this run leaves out.
func (t *treeRun) noteOwned(tg *treeGroup, m map[string]interface{}, parts []pathPart) {
	if t.r.yangValidator == nil || tg.yang == "" {
		return
	}
	node := t.r.yangNode(tg.yang)
	if node == nil {
		return
	}
	var view map[string]interface{}
	if parts[len(parts)-1].formatter == "**" {
		if e, ok := t.mergedYANG[tg.cg].get(lastMapAt(t.results, parts)); ok {
			// Its view, filled by yangMerges.finish before validation.
			view = e.view
		}
	}
	noteCovered(&t.r.yangCovered, t.results, parts, m, view, node)
	if tg.parent != nil && t.prunes() {
		noteCovered(&t.yangOwned, t.results, parts, m, view, node)
	}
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
		node := t.r.yangNode(l.tg.yang)
		if node != nil && l.tg != t.top {
			// Validated for l.tg at node: left out of the check of a
			// lineless group above it.
			t.linelessMaps.set(into, node)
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
		if node != nil {
			// Once validated, for a later run's check (coveredBefore).
			r := t.r
			j.after = func() { ownedIn(&r.yangCovered, into).addAll(node) }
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
// validations, each at the schema node node of the map holding the
// field: a field of into it held before, unchanged, that a check of this
// parse validated at node (coveredBefore); and, unless l is merged, a
// field of any map that a bound child group, or a nested lineless group,
// of this run checks at node.
func (t *treeRun) skipFor(l *linelessGroup, into map[string]interface{}) func(map[string]interface{}, string, yang.SchemaNode) bool {
	before := l.prev != nil && mapID(l.prev) == mapID(into)
	return func(holder map[string]interface{}, name string, node yang.SchemaNode) bool {
		if before && mapID(holder) == mapID(into) {
			if old, ok := l.vals[name]; ok && unchanged(old, holder[name]) && t.r.coveredBefore(into, name, node) {
				return true
			}
		}
		return !l.merged && t.yangOwned.at(holder).covers(holder, name, node)
	}
}

// ownedNode reports whether a check of this run holds all of m, at the
// schema node node, m's: a bound child group's, or a nested lineless
// group's.
func (t *treeRun) ownedNode(m map[string]interface{}, node yang.SchemaNode) bool {
	return t.yangOwned.at(m).coversAll(node) || node != nil && t.linelessMaps.at(m) == node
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
