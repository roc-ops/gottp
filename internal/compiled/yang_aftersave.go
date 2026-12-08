package compiled

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// Gate 2 judges the output as saved at every bound path (#717, #722).
//
// A bound group's records are checked as its top group finishes, but the
// output can change after that, or around the records the check sees: an
// unbound group (a '_' child, one on the same path) can change a value in
// a bound group's map, a non-"**" save can turn a bound container's map
// into a list of entries, two bound groups can save entries with the same
// key into one list, and a path with two '_' segments puts the records
// under a stray '_' key. So once every record is saved (with the entry
// counts and the '_' key checks, before outputs), the value at each place
// a bound group saved to is checked again, as it is in the output
// (checkAfterSave): a dict as one node, a list's dict entries as the
// entries of one list instance (their keys and unique values across
// groups), or, for a container, each entry as an instance.
//
// What a check of the records already saw is not reported again: each
// save notes, for the dicts in the results it wrote, the fields it wrote
// and the group (yangWrites), and each check notes the data nodes it saw
// and their fields. A finding of the check after the save is kept when its
// value is one no check saw: written by an unbound group, or after the
// check of the node it is in (or into a node no check saw at all). A
// finding about a node as a whole (a missing leaf) is kept only for a node
// no check saw, and one about the entries of a list (repeated keys) only
// where no one check saw them all.
//
// A kept finding is located at the line that wrote its value, or at none
// (never at the bound record's: no line is better than a wrong one), and
// a check of the records names a value another group wrote into a record
// before the check ran at that group's line, or at none (#717's f1/h2).

// yangWrite is a save that wrote fields into dicts in the results: its
// order among the saves and checks (seq), its group, and its record's
// smRecord (nil when source maps are off). checked is set when the
// group's own check saw the values: the record's fields a bound group
// wrote, not a key its path added or a list a save made.
type yangWrite struct {
	seq     int
	group   *compiler.CompiledGroup
	rec     *smRecord
	checked bool
}

// yangSeen is a check that saw a data node: its order (seq), the check's
// number (job), and the map as the check saw it, whose keys are the
// fields it saw (a copy, a view, or the node itself).
type yangSeen struct {
	seq, job int
	m        map[string]interface{}
}

// afterPlace is a place in the results where a bound group saved records
// (or, for a path with a null segment, the value they merged into), which
// checkAfterSave checks as it is in the output.
type afterPlace struct {
	container map[string]interface{}
	key       string
	root      uintptr
	group     *compiler.CompiledGroup
	resKey    string // the group's key in the validation results
	path      string // its yang= path
	nesting   int
	where     string // the place's keys, joined with "."
	null      bool   // the group's path has a null segment
}

type afterPlaceKey struct {
	container uintptr
	key, path string
}

// yangWrites is a parse's record of the saves into the results and the
// checks of the records (see above).
type yangWrites struct {
	seq int
	// fields holds, by dict, the last save that wrote each field, and
	// stored the save that stored a record as the dict itself, which wrote
	// every field fields doesn't name.
	fields mapTable[map[string]*yangWrite]
	stored mapTable[*yangWrite]
	// seen holds, by data node in the results, the checks that saw it, and
	// job numbers the checks.
	seen mapTable[[]yangSeen]
	job  int
	// places are the places bound groups saved to, in order.
	places    []*afterPlace
	placeSeen map[afterPlaceKey]bool
	// below caches, per group, the groups below it.
	below map[*compiler.CompiledGroup]map[*compiler.CompiledGroup]bool
}

// writes returns the parse's yangWrites, nil when YANG doesn't validate.
func (r *Runtime) writes() *yangWrites {
	if r.yangValidator == nil {
		return nil
	}
	if r.yangW == nil {
		r.yangW = &yangWrites{}
	}
	return r.yangW
}

// noteSave records what a save of group's record (smr its smRecord) did
// to the dicts in the results: notes (keys only), and data itself when it
// was stored as itself.
func (w *yangWrites) noteSave(group *compiler.CompiledGroup, smr *smRecord, notes *mergeNotes, data interface{}, saved saveResult) {
	if w == nil {
		return
	}
	w.seq++
	bound := group != nil && group.Attributes["yang"] != ""
	wr := &yangWrite{seq: w.seq, group: group, rec: smr, checked: bound}
	if dm, ok := data.(map[string]interface{}); ok && saved == saveStored {
		w.stored.set(dm, wr)
		w.fields.del(dm)
	}
	if notes == nil {
		return
	}
	for _, d := range notes.writes {
		for k := range d.vals {
			w.wrote(d.dict, k, wr)
		}
	}
	if len(notes.turned) > 0 {
		tw := &yangWrite{seq: w.seq, group: group, rec: smr}
		for _, f := range notes.turned {
			w.wrote(f.dict, f.key, tw)
		}
	}
	for _, d := range notes.untracked {
		// Who wrote which field is no longer known: every field is this
		// save's, located at no line.
		for k := range d {
			w.wrote(d, k, &yangWrite{seq: w.seq, group: group})
		}
	}
}

func (w *yangWrites) wrote(d map[string]interface{}, k string, wr *yangWrite) {
	by := w.fields.at(d)
	if by == nil {
		by = map[string]*yangWrite{}
		w.fields.set(d, by)
	}
	by[k] = wr
}

// last is the save that last wrote field of d, or nil when none is known.
func (w *yangWrites) last(d map[string]interface{}, field string) *yangWrite {
	if wr := w.fields.at(d)[field]; wr != nil {
		return wr
	}
	if wr := w.stored.at(d); wr != nil {
		if _, ok := d[field]; ok {
			return wr
		}
	}
	return nil
}

// beginCheck starts a check of records, returning its number.
func (w *yangWrites) beginCheck() int {
	w.seq++
	w.job++
	return w.job
}

// saw notes that check job saw node (in the results), as m.
func (w *yangWrites) saw(node, m map[string]interface{}, job int) {
	list := w.seen.at(node)
	if n := len(list); n > 0 && list[n-1].job == job && mapID(list[n-1].m) == mapID(m) {
		return
	}
	w.seen.set(node, append(list, yangSeen{seq: w.seq, job: job, m: m}))
}

// seenField reports whether a check of the records saw the value field
// of node holds now.
func (w *yangWrites) seenField(node map[string]interface{}, field string) bool {
	wr := w.last(node, field)
	if wr != nil && wr.checked {
		return true
	}
	for _, s := range w.seen.at(node) {
		if _, ok := s.m[field]; ok && (wr == nil || wr.seq < s.seq) {
			return true
		}
	}
	return false
}

// position is where wr wrote field: the last of its record's matches that
// captured it, or no line (ok false).
func (wr *yangWrite) position(field string) (yang.Position, bool) {
	if wr == nil || wr.rec == nil {
		return yang.Position{}, false
	}
	var m *smMatch
	var col int
	for _, cand := range wr.rec.matches {
		if vr, has := cand.vars[field]; has {
			m, col = cand, vr.StartCol
		}
	}
	if m == nil {
		return yang.Position{}, false
	}
	return yang.Position{Input: m.input, Line: m.line + 1, Column: col + 1}, true
}

// outside reports whether wr's group is neither g nor a group below it.
func (w *yangWrites) outside(wr *yangWrite, g *compiler.CompiledGroup) bool {
	if wr.group == nil || wr.group == g {
		return false
	}
	if w.below == nil {
		w.below = map[*compiler.CompiledGroup]map[*compiler.CompiledGroup]bool{}
	}
	set, ok := w.below[g]
	if !ok {
		set = map[*compiler.CompiledGroup]bool{}
		var visit func(c *compiler.CompiledGroup)
		visit = func(c *compiler.CompiledGroup) {
			for _, x := range c.Groups {
				set[x] = true
				visit(x)
			}
		}
		visit(g)
		w.below[g] = set
	}
	return !set[wr.group]
}

// checkOptions sets, on the options of a check of g's records (job), the
// hooks that note what it sees and locate a value a group outside g wrote
// into a record before the check at that group's line, or at none.
func (r *Runtime) checkOptions(o *yang.RecordOptions, g *compiler.CompiledGroup) {
	w := r.writes()
	if w == nil {
		return
	}
	job := w.beginCheck()
	o.Visit = func(node, m map[string]interface{}) {
		w.saw(r.canonOf(node), m, job)
	}
	o.WrittenBy = func(holder map[string]interface{}, field string) (yang.Position, bool, bool) {
		wr := w.last(r.canonOf(holder), field)
		if wr == nil || !w.outside(wr, g) {
			return yang.Position{}, false, false
		}
		pos, ok := wr.position(field)
		return pos, ok, true
	}
}

// noteAfterPlace notes the place a record of group (bound to yangPath,
// with resKey its key in the validation results, nesting its depth in its
// template) saved at parts below root went to.
func (r *Runtime) noteAfterPlace(group *compiler.CompiledGroup, resKey, yangPath string, nesting int, root map[string]interface{}, parts []pathPart) {
	w := r.writes()
	if w == nil || yangPath == "" || len(parts) == 0 {
		return
	}
	var container map[string]interface{}
	var key, where string
	null := false
	if hasNullSegment(parts) {
		// The records merge into the value before the first null segment,
		// the node the group binds, when only null segments follow it
		// ("system._", "system._._"); else the '_' is above the node,
		// where gate 2 checks nothing (yang_nullkey.go).
		t, ok := nullTargetOf(root, parts)
		if !ok || t.container == nil || !trailingNulls(parts) {
			return
		}
		container, key, where, null = t.container, t.key, t.path, true
	} else {
		c, k, uncertain := placeOf(root, parts)
		if c == nil || uncertain != "" {
			return // an "_anonymous_" place holds every anonymous group's records
		}
		container, key = c, k
		keys := make([]string, len(parts))
		for i, p := range parts {
			keys[i] = p.key
		}
		where = strings.Join(keys, ".")
	}
	pk := afterPlaceKey{container: mapID(container), key: key, path: yangPath}
	if w.placeSeen[pk] {
		return
	}
	if w.placeSeen == nil {
		w.placeSeen = map[afterPlaceKey]bool{}
	}
	w.placeSeen[pk] = true
	w.places = append(w.places, &afterPlace{container: container, key: key, root: mapID(root), group: group, resKey: resKey, path: yangPath, nesting: nesting, where: where, null: null})
}

// trailingNulls reports whether every segment after parts' first null
// segment is one too.
func trailingNulls(parts []pathPart) bool {
	seen := false
	for _, p := range parts {
		if p.key == "_" {
			seen = true
		} else if seen {
			return false
		}
	}
	return true
}

func hasNullSegment(parts []pathPart) bool {
	for _, p := range parts {
		if p.key == "_" {
			return true
		}
	}
	return false
}

// checkAfterSave checks the places noted in the results map root (every
// place when root is nil) as they are in the output, and forgets them.
func (r *Runtime) checkAfterSave(root map[string]interface{}) {
	w := r.yangW
	if w == nil || len(w.places) == 0 {
		return
	}
	nullHeld := map[uintptr]bool{}
	for _, c := range r.nullChecks {
		nullHeld[mapID(c.holder)] = true
	}
	var rootPtr uintptr
	if root != nil {
		rootPtr = mapID(root)
	}
	keep := w.places[:0]
	for _, p := range w.places {
		if root != nil && p.root != rootPtr {
			keep = append(keep, p)
			continue
		}
		delete(w.placeSeen, afterPlaceKey{container: mapID(p.container), key: p.key, path: p.path})
		r.checkPlace(w, p, nullHeld)
	}
	for i := len(keep); i < len(w.places); i++ {
		w.places[i] = nil
	}
	w.places = keep
}

// checkPlace checks the value at p as it is in the output, adding the
// findings no check of the records saw to p's group's results.
func (r *Runtime) checkPlace(w *yangWrites, p *afterPlace, nullHeld map[uintptr]bool) {
	var entries []map[string]interface{}
	single := false
	switch v := p.container[p.key].(type) {
	case map[string]interface{}:
		entries, single = []map[string]interface{}{v}, true
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				entries = append(entries, m)
			}
		}
	}
	if len(entries) == 0 {
		return
	}
	_, _, container := r.yangValidator.ContainerOf(p.path)
	res := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
	run := func(data interface{}, items []map[string]interface{}) {
		o := yang.RecordOptions{
			Counted: true, Shaped: true, OneInstance: true,
			NullKey: r.nullKeyMessage, PathVar: r.isPathVar, PathKeys: r.yangPathKeys[p.group], DynamicKeys: r.dynKeys, LocateIn: r.locateIn, Nesting: p.nesting,
			Loc: func(item int, field string) (yang.Position, bool) {
				if field != "" || item < 0 || item >= len(items) {
					return yang.Position{}, true // no line
				}
				// The node itself (a leaf it lacks): the record it is.
				if wr := w.stored.at(items[item]); wr != nil && wr.rec != nil {
					return wr.rec.position("")
				}
				return yang.Position{}, true
			},
			WrittenBy: func(holder map[string]interface{}, field string) (yang.Position, bool, bool) {
				pos, ok := w.last(r.canonOf(holder), field).position(field)
				return pos, ok, true
			},
		}
		got := r.yangValidator.ValidateRecordsWith(data, p.path, p.group.Name, o)
		// Of the place-wide findings (repeated keys across a list's
		// entries), keep those no one check saw every entry for; one
		// entry has none (a level error is about the records' fields,
		// which the findings about them name).
		wide := len(items) > 1 && !oneCheckSaw(w, items)
		for _, e := range got.Errors {
			if r.newAfterSave(w, e, wide, nullHeld) {
				res.Valid = false
				res.Errors = append(res.Errors, e)
			}
		}
		for _, e := range got.Warnings {
			if r.newAfterSave(w, e, wide, nullHeld) {
				res.Warnings = append(res.Warnings, e)
			}
		}
	}
	switch {
	case single:
		run(entries[0], entries)
	case container:
		// Each entry is an instance (the list itself fails the shape
		// check, yang_counts.go).
		for _, e := range entries {
			run(e, []map[string]interface{}{e})
		}
	default:
		run(entries, entries)
	}
	if p.null {
		r.nullShape(p, res)
	}
	if len(res.Errors) == 0 && len(res.Warnings) == 0 {
		return
	}
	r.validationResults[p.resKey] = yang.MergeResults(r.validationResults[p.resKey], res)
}

// oneCheckSaw reports whether one check of the records saw every entry.
func oneCheckSaw(w *yangWrites, entries []map[string]interface{}) bool {
	var jobs map[int]bool
	for _, e := range entries {
		these := map[int]bool{}
		for _, s := range w.seen.at(e) {
			if jobs == nil || jobs[s.job] {
				these[s.job] = true
			}
		}
		if len(these) == 0 {
			return false
		}
		jobs = these
	}
	return true
}

// newAfterSave reports whether e, a finding of the check after the save,
// is about something no check of the records saw (see above). wide is set
// when no one check saw every entry of the place.
func (r *Runtime) newAfterSave(w *yangWrites, e *yang.ValidationError, wide bool, nullHeld map[uintptr]bool) bool {
	holder := e.Holder()
	if holder == nil {
		return wide
	}
	node := r.canonOf(holder)
	if e.Field == "_" && nullHeld[mapID(node)] {
		return false // the '_' key check reports it (yang_nullkey.go)
	}
	if e.Field == "" {
		return len(w.seen.at(node)) == 0
	}
	v, ok := node[e.Field]
	if !ok {
		// A leaf the node lacks (a missing key): about the node.
		return len(w.seen.at(node)) == 0
	}
	if l, ok := v.([]interface{}); ok {
		// A list's entries (their keys, count): seen when one check saw
		// them all.
		var entries []map[string]interface{}
		for _, item := range l {
			if m, ok := item.(map[string]interface{}); ok {
				entries = append(entries, m)
			}
		}
		if len(entries) > 0 {
			return !oneCheckSaw(w, entries)
		}
	}
	return !w.seenField(node, e.Field)
}

// nullShape adds to res, for a place a path with a null segment merged
// records into, the shape the output has there when the records are not
// directly in it: a '_' key holding a list, where they went (#722).
func (r *Runtime) nullShape(p *afterPlace, res *yang.ValidationResult) {
	m, ok := p.container[p.key].(map[string]interface{})
	if !ok {
		return
	}
	l, ok := m["_"].([]interface{})
	if !ok {
		return
	}
	// The path made the '_' value, and the save put the records in a
	// list there ("system._._"); else they merged into the node, as the
	// path means ("system._*" leaves an empty list).
	if _, ok := r.yangNull.get(m); !ok || !slices.ContainsFunc(l, func(item interface{}) bool {
		e, ok := item.(map[string]interface{})
		if !ok {
			return false
		}
		for k := range e {
			if k != "_" {
				return true
			}
		}
		return false
	}) {
		return
	}
	shape, err := json.Marshal(m)
	if err != nil {
		return
	}
	s := string(shape)
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	res.Warnings = append(res.Warnings, &yang.ValidationError{GroupName: p.group.Name, Path: p.path, Message: fmt.Sprintf(
		"The records of group '%s' are not at '%s' in the output: the '_' segments of its path put them in a list of %d %s under the key '_' there, where the YANG node has no '_'; the output there is %s; change the group's path",
		p.group.Name, p.where, len(l), plural(len(l), "entry", "entries"), s)})
}
