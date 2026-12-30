package compiled

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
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
// smRecord (nil when source maps are off). src is, for the fields of a
// record a bound group wrote (not a key its path added or a list a save
// made), the record: its values are what the group's own check saw, as
// the schema node that check saw src as.
type yangWrite struct {
	seq   int
	group *compiler.CompiledGroup
	rec   *smRecord
	src   map[string]interface{}
	// withLast is set for a merge_with_last record's merge into the
	// group's last record.
	withLast bool
	// item is set on the write of a list item itemize appended
	// (yangWrites.itemWriter).
	item bool
}

// yangSeen is a check that saw a data node: its order (seq), the check's
// number (job), and the map as the check saw it, whose keys are the
// fields it saw (a copy, a view, or the node itself).
type yangSeen struct {
	seq, job int
	m        map[string]interface{}
	// schema is the schema node the check saw the data node as: only a
	// check that saw it as the node the check after the save does counts,
	// not one of a group bound elsewhere (#733 round 2, M1).
	schema uintptr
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
	// gov is set on a governed place no bound group's save noted
	// (yang_governed.go), and input is its input, for per_input results.
	gov   bool
	input string
	// entries are, for a governed place, the entries checked there (the
	// value itself when single), not every entry the value holds.
	entries []map[string]interface{}
	single  bool
	// self is set on the place of a path of '_' segments only, which is
	// the results map itself. With one '_' ("_"), the records merge into
	// it (merges): it is checked as the node, and only its entry counts
	// are kept there (#750 round 2), the rest being its records' own
	// check's. With more ("_._", "_._._") they are under a '_' key there,
	// not in it: the results map is not counted, the shape is reported
	// (nullShape), and the dicts under '_' that hold the records are
	// counted where they are, each as the node, counts only (#750 round
	// 3). The two are separate places (selfKey).
	self   map[string]interface{}
	merges bool
	// nests is set on the place of a path ending in more than one '_'
	// below a node ("system._._"): container[key] is the node's value,
	// and the records are under its '_' key, where they are counted, as
	// self's are (#755).
	nests bool
	// own is, for a noted place of a bound list's entry, the keys the
	// group's own key segments took there, put back into the entries
	// they key (putBackKeys, #744).
	own []ownKeyAt
	// probe is, for a check of a dict's sibling keys (judgeSiblings),
	// what is kept of it: the findings about those keys and what is
	// under them, each where it is; the check is not the dict, nor
	// anything outside those keys, seen as its node.
	probe *sibProbe
	// entry is set for a check of a list's entry a bound path keys,
	// judged as that list (#773): the group's path plans are of its own
	// node, not the list's. entryUnder holds the dicts under its
	// skeleton keys (a bound path's, judged at its place): no finding in
	// them is the entry's.
	entry      bool
	entryUnder map[uintptr]bool
	// unkeyed is, for an entry its path keyed with fewer segments than
	// the list has keys (#785), the key leaves it gave none for: their
	// absence is that finding's, not reported again.
	unkeyed []string
	// nested holds, by identity, the dicts below the one entry checked
	// at a governed place, each with its keys below it (nestedWhere).
	nested map[uintptr]nestedAt
	// segs and keys are, for a noted place of a path without null
	// segments, the group's path segments (formatters kept, '*'s
	// dropped) and the keys they took there, one per segment.
	// kinds is, of those segments, the ones the bound path's plan names
	// as its list entry's own keys, each dynamic or literal
	// (ownKeyKindAt).
	segs, keys []string
	kinds      map[int]bool
}

type afterPlaceKey struct {
	container uintptr
	key, path string
}

// selfKey is the key of a self place (afterPlace.self) in its
// afterPlaceKey: one place for the groups whose records merge into the
// results map ("_"), and one per group whose records nest under its '_'
// key ("_._", "_._._"), each judged on its own records, whichever group
// saves first (#750 rounds 4-5). A key no path segment can be.
func selfKey(merges bool, group *compiler.CompiledGroup) string {
	if merges {
		return "\x00merge"
	}
	return fmt.Sprintf("\x00nest %p", group)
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
	// opaqueAt holds, per entry a governed place judges (its canonical
	// dict), the key leaves a key that a formatted segment made keys it
	// by (opaqueSeg, #812): not put back, never missing.
	opaqueAt mapTable[[]string]
	// aboveSeen holds the entries (and key leaves) whose key leaf
	// aboveKeys compared with a key segment above a bound node.
	aboveSeen map[afterPlaceKey]bool
	// aboveSegs holds, per bound group, its path's key segments at lists
	// above its node (aboveKeys).
	aboveSegs map[*govGroup][]yang.AboveKey
	// seen holds, by data node in the results, the checks that saw it, and
	// job numbers the checks.
	seen mapTable[[]yangSeen]
	job  int
	// places are the places bound groups saved to, in order.
	places    []*afterPlace
	placeSeen map[afterPlaceKey]bool
	// below caches, per group, the groups below it.
	below map[*compiler.CompiledGroup]map[*compiler.CompiledGroup]bool
	// The governed places (yang_governed.go): the bound groups walked to,
	// the results maps walked, each bound group's key in the validation
	// results, and, by data node, the schema nodes the checks after the
	// save saw it as.
	bound     []*govGroup
	boundDone bool
	// paths are every group's path, as the keys it makes (notePath), for
	// reading the maps at a list a sibling key holds (#749).
	paths    [][]string
	walked   map[uintptr]bool
	resKeys  map[*compiler.CompiledGroup]string
	afterSaw mapTable[[]uintptr]
	claims   map[string][]govClaim
	// skeleton holds, by dict in the results, the keys a bound group's
	// path takes there (yang_governed.go), and items the scalar items
	// itemize appended to a list, by its place, in order, with their
	// group.
	skeleton map[uintptr]map[string]bool
	items    map[afterPlaceKey][]itemWrite
	byGroup  map[*compiler.CompiledGroup]*govGroup
	// counts are the entry counts the checks after the save made
	// (pruneCounts), and within the lists they judged within their
	// limits, by the node that holds them.
	counts map[*yang.ValidationError]afterCount
	within map[countAt]bool
	// placeCounts are the per-results counts of #343 (checkYANGList),
	// which defer to the node's own count of the same list (#751).
	placeCounts []placeCount
	// recCounts are the warnings that a group's records are too many or
	// too few for its list (yang.ValidationError.IsRecordCount), with the
	// records, which defer to the node's count of the list they are in.
	recCounts []recCount
	// withinHolders are the nodes within holds, by identity.
	withinHolders map[uintptr]map[string]interface{}
	// nullRepeats holds the findings of repeated keys the check after
	// the save of a dict under a '_' key made (#777), by the dict and the
	// list's field: a records' check's finding about the same list,
	// which saw some of its entries, defers to it (pruneCounts).
	nullRepeats map[nullRepeat]*yang.ValidationError
	// nullInto maps a record of a path ending in '_' segments to the dict
	// it merged into (noteNullInto): its counts are that dict's. heldBy
	// holds, for a dict under the '_' key at the top, the groups whose
	// records went into it.
	nullInto map[uintptr]map[string]interface{}
	heldBy   map[uintptr][]*compiler.CompiledGroup
	// inputs names, with per_input results, the input of each results map
	// (rootInput).
	inputs map[uintptr]string
}

// rootInput is the input whose results map root is, with per_input
// results of several inputs; "" otherwise (inputNames).
func (r *Runtime) rootInput(w *yangWrites, root uintptr) string {
	if w.inputs == nil {
		w.inputs = r.inputNames()
	}
	return w.inputs[root]
}

// inputNames names the input of each results map, with per_input results
// of more than one input, where a count, which has no line, must say
// which output it is about; empty with one output (one input, or
// per_template results), where it can only be that one.
func (r *Runtime) inputNames() map[uintptr]string {
	out := map[uintptr]string{}
	if r.afterRoots == nil {
		return out
	}
	roots := r.afterRoots()
	if len(roots) < 2 {
		return out
	}
	for _, ar := range roots {
		out[mapID(ar.m)] = ar.input
	}
	return out
}

// countInput is msg, an entry count's message, naming input, the input
// whose output it counted (msg itself for none): a count has no line,
// which would name it (#750 round 2). After the item it names ("… in
// item 0"), the input's output is that item's: "of the output".
func countInput(msg, input string) string {
	if input == "" {
		return msg
	}
	if i := strings.LastIndex(msg, " in item "); i >= 0 && !strings.ContainsAny(msg[i+len(" in item "):], " ;") {
		return fmt.Sprintf("%s of the output of input '%s'", msg, input)
	}
	return fmt.Sprintf("%s in the output of input '%s'", msg, input)
}

// noteNullInto notes, for the records recs saved at parts below root by a
// path ending in '_' segments, the dict they merged into: the value before
// the first '_', or the results map itself.
func (r *Runtime) noteNullInto(group *compiler.CompiledGroup, root map[string]interface{}, parts []pathPart, recs ...map[string]interface{}) {
	w := r.writes()
	if w == nil || !hasNullSegment(parts) || !trailingNulls(parts) {
		return
	}
	t, ok := nullTargetOf(root, parts)
	if !ok {
		return
	}
	into := root
	if t.container != nil {
		m, ok := t.container[t.key].(map[string]interface{})
		if !ok {
			return
		}
		into = m
	}
	if nestsNull(parts) {
		// "_._" and longer, at the top or below a node ("system._._"):
		// the records are under the '_' key of the target, in its dict
		// ("_._") or the last dict of its list ("_._._"), not in the
		// target (#750 round 3, #755).
		last := lastNullHeld(into["_"])
		if last == nil {
			// A record that holds nothing yet (a start line that captured
			// nothing): it merged into the dict under '_', which its
			// children fill later (#776 review).
			switch x := into["_"].(type) {
			case map[string]interface{}:
				last = x
			case []interface{}:
				last, _ = lastDict(x)
			}
			if last == nil {
				return
			}
		}
		into = last
		if w.heldBy == nil {
			w.heldBy = map[uintptr][]*compiler.CompiledGroup{}
		}
		if by := w.heldBy[mapID(into)]; !slices.Contains(by, group) {
			w.heldBy[mapID(into)] = append(by, group)
		}
	}
	if w.nullInto == nil {
		w.nullInto = map[uintptr]map[string]interface{}{}
	}
	for _, rec := range recs {
		if rec != nil && mapID(rec) != mapID(into) {
			w.nullInto[mapID(rec)] = into
		}
	}
}

// placeCount is a count #343 made of the list's entries at key in
// container, in the results (checkYANGList).
type placeCount struct {
	e         *yang.ValidationError
	container map[string]interface{}
	key, list string
}

// recCount is a group's record-count warning and the records it counted.
type recCount struct {
	e    *yang.ValidationError
	recs []map[string]interface{}
}

// noteRecordCounts notes, of res, the findings of a check of the records
// data, the record-count warnings (pruneCounts, #751).
func (r *Runtime) noteRecordCounts(res *yang.ValidationResult, data interface{}) {
	w := r.writes()
	if w == nil || res == nil {
		return
	}
	for _, e := range res.Warnings {
		if !e.IsRecordCount() {
			continue
		}
		var recs []map[string]interface{}
		switch d := data.(type) {
		case map[string]interface{}:
			recs = append(recs, d)
		case []map[string]interface{}:
			recs = d
		case []interface{}:
			for _, item := range d {
				if m, ok := item.(map[string]interface{}); ok {
					recs = append(recs, m)
				}
			}
		}
		w.recCounts = append(w.recCounts, recCount{e, recs})
	}
}

// countAt is a list counted in a data node: the node, its schema node's
// identity, and the list's path from it (yang.ValidationError.CountedIn).
type countAt struct {
	holder, node uintptr
	key          string
}

// countWithin notes that a check after the save judged the list at key
// below holder (checked as the schema node node) within its limits.
func (w *yangWrites) countWithin(holder map[string]interface{}, node uintptr, key string) {
	if w.within == nil {
		w.within = map[countAt]bool{}
	}
	w.within[countAt{mapID(holder), node, key}] = true
	if w.withinHolders == nil {
		w.withinHolders = map[uintptr]map[string]interface{}{}
	}
	w.withinHolders[mapID(holder)] = holder
}

// writes returns the parse's yangWrites, nil when YANG doesn't validate.
func (r *Runtime) writes() *yangWrites {
	if r.yangValidator == nil || r.yangWOff {
		return nil
	}
	if r.yangW == nil {
		if !r.anyBound() {
			// No group is bound: nothing to check after the save, and
			// nothing is recorded.
			r.yangWOff = true
			return nil
		}
		r.yangW = &yangWrites{}
	}
	return r.yangW
}

// anyBound reports whether a group of the template has a yang= path.
func (r *Runtime) anyBound() bool {
	if r.compiled == nil {
		return false
	}
	var visit func(gs []*compiler.CompiledGroup) bool
	visit = func(gs []*compiler.CompiledGroup) bool {
		for _, g := range gs {
			if g.Attributes["yang"] != "" || visit(g.Groups) {
				return true
			}
		}
		return false
	}
	return visit(r.compiled.Groups)
}

// noteSave records what a save of group's record (smr its smRecord) did
// to the dicts in the results: notes (keys only), and data itself when it
// was stored as itself.
func (w *yangWrites) noteSave(group *compiler.CompiledGroup, smr *smRecord, notes *mergeNotes, data interface{}, saved saveResult, withLast bool) {
	if w == nil {
		return
	}
	w.seq++
	wr := &yangWrite{seq: w.seq, group: group, rec: smr, withLast: withLast}
	if dm, ok := data.(map[string]interface{}); ok && group != nil && group.Attributes["yang"] != "" {
		wr.src = dm
	}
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

// saw notes that check job saw node (in the results), as m, as the
// schema node schema.
func (w *yangWrites) saw(node, m map[string]interface{}, job int, schema uintptr) {
	list := w.seen.at(node)
	if n := len(list); n > 0 && list[n-1].job == job && mapID(list[n-1].m) == mapID(m) {
		return
	}
	w.seen.set(node, append(list, yangSeen{seq: w.seq, job: job, m: m, schema: schema}))
}

// seenAt reports whether a check saw node as the schema node schema.
func (w *yangWrites) seenAt(node map[string]interface{}, schema uintptr) bool {
	for _, s := range w.seen.at(node) {
		if s.schema == schema {
			return true
		}
	}
	return false
}

// seenField reports whether a check of the records saw the value field
// of node, checked as the schema node schema, holds now: the bound group
// that wrote it saw its record as that node (not a group bound to another
// node, #733 review A2, nor one bound to the same path whose record went
// to another place, round 3), or a check saw node as schema after the
// write.
func (w *yangWrites) seenField(node map[string]interface{}, field string, schema uintptr) bool {
	wr := w.last(node, field)
	if wr != nil && wr.src != nil && w.seenAt(wr.src, schema) {
		return true
	}
	for _, s := range w.seen.at(node) {
		if _, ok := s.m[field]; ok && s.schema == schema && (wr == nil || wr.seq < s.seq) {
			return true
		}
	}
	return false
}

// position is where wr wrote field, whose value is now cur: the last of
// its record's matches that captured it, or no line (ok false).
func (wr *yangWrite) position(field string, cur interface{}) (yang.Position, bool) {
	if wr == nil {
		return yang.Position{}, false
	}
	return capturedAt(wr.rec, field, cur)
}

// capturedAt is the last of rec's matches that captured field as the
// value cur (holdsValue), or no line (ok false): none captured field, or
// none captured it as cur (a macro or a function changed it: no line,
// never a line that holds another value, #733 rounds 2-4).
func capturedAt(rec *smRecord, field string, cur interface{}) (yang.Position, bool) {
	if rec == nil {
		return yang.Position{}, false
	}
	var m *smMatch
	var col int
	for _, cand := range rec.matches {
		if vr, has := cand.vars[field]; has && cand.holds(field, cur, false) {
			m, col = cand, vr.StartCol
		}
	}
	if m == nil {
		return yang.Position{}, false
	}
	return yang.Position{Input: m.input, Line: m.line + 1, Column: col + 1}, true
}

// holds reports whether the text m's line captured for field, read as
// cur's type, is cur; true when the text isn't known. key is set when cur
// is a dynamic path key, a string made from the value (textIs).
func (m *smMatch) holds(field string, cur interface{}, key bool) bool {
	raw, ok := m.raw[field]
	if !ok {
		return true
	}
	return textIs(raw, cur, key)
}

// textIs reports whether raw, a line's captured text, read as v's type (as
// to_int or to_float read it, Python's digit separators included), is v.
// A string is compared as text (raw trimmed, not v: a function that added
// spaces changed it), or, for a dynamic path key (key), as the number it
// was made from: 3 | to_float makes the key "3.0" (#733 round 5).
func textIs(raw string, v interface{}, key bool) bool {
	t := strings.TrimSpace(raw)
	switch x := v.(type) {
	case string:
		if raw == x || t == x {
			return true
		}
		if !key {
			return false
		}
		a, ok1 := pyFloat(t)
		b, ok2 := pyFloat(x)
		return ok1 && ok2 && a == b
	case int:
		n, ok := pyInt(t)
		return ok && n == int64(x)
	case int64:
		n, ok := pyInt(t)
		return ok && n == x
	case uint64:
		n, err := strconv.ParseUint(pyDigits(t), 10, 64)
		return err == nil && n == x
	case float64:
		f, ok := pyFloat(t)
		return ok && f == x
	case json.Number:
		if t == x.String() {
			return true
		}
		a, ok := pyFloat(t)
		b, err := x.Float64()
		return ok && err == nil && a == b
	case bool:
		b, err := strconv.ParseBool(t)
		return err == nil && b == x
	case nil:
		return false
	}
	return fmt.Sprint(v) == t
}

// pyDigits is s without the '_' digit separators Python's int() and
// float() accept (one between two digits), or s when one is elsewhere.
func pyDigits(s string) string {
	if !strings.Contains(s, "_") {
		return s
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '_' {
			continue
		}
		if i == 0 || i == len(s)-1 || !isDigit(s[i-1]) || !isDigit(s[i+1]) {
			return s
		}
	}
	return strings.ReplaceAll(s, "_", "")
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// pyInt reads s as Python's int() does a decimal: sign, leading zeros and
// digit separators.
func pyInt(s string) (int64, bool) {
	n, err := strconv.ParseInt(pyDigits(s), 10, 64)
	return n, err == nil
}

// pyFloat reads s as Python's float() does, digit separators included.
func pyFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(pyDigits(s), 64)
	return f, err == nil
}

// relocate applies the line rule to every finding of the parse (#733
// round 4): a finding about a field's scalar value is at a line only when
// the text that line captured is the value. One at a capture of the field
// that holds another value, or at a line that captured nothing of it
// (a parent record's line for its child's value), is moved to the capture
// of the record that wrote the value when that holds it, or has no line.
// A value no line captured (set(), let, a default, a field a macro added)
// has no line and its message says the template set it (#747; #706 gave
// it its record's line), as do repeated key or unique values all of which
// are the template's.
func (r *Runtime) relocate(w *yangWrites) {
	if r.smObs == nil {
		return
	}
	type at struct {
		input string
		line  int
	}
	var byLine map[at][]*smMatch
	tv := &templateValues{r: r, w: w}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		for _, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
			for _, e := range list {
				if rep := e.RepeatedEntry(); rep != nil {
					// One warning counts every repeat of the list: its
					// line, and so its note, follow its first repeating
					// entry, the one it names (first: ...).
					if tv.tuple(rep, e.UniqueLeaves()) {
						// The repeated key or unique values are all the
						// template's: no line holds them (#747).
						e.Input, e.Line, e.Column = "", 0, 0
						yang.MarkTemplateValue(e)
						continue
					}
					// At the line that captured the whole repeated
					// tuple, or at none: the repeating record's first
					// line may have captured none of it (#761).
					if pos, ok := tv.tupleAt(rep, e.RepeatedAt(), e.UniqueLeaves()); ok {
						e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
					} else {
						e.Input, e.Line, e.Column = "", 0, 0
					}
					continue
				}
				v, scalar := e.CheckedValue()
				holder := e.Holder()
				if e.Field == "" || !scalar || holder == nil {
					continue
				}
				switch tv.value(holder, e.Field, v) {
				case tvTemplate:
					// No line captured the value: the template made it
					// (set(), let, a default, a macro), at no line (#747).
					e.Input, e.Line, e.Column = "", 0, 0
					yang.MarkTemplateValue(e)
					continue
				case tvKeyCaptured:
					// A "**" key a line captured: no note; its line only
					// when it is at such a capture, never at a record's
					// line that didn't capture the key.
					if !tv.keyCaptureAt(e, v) {
						e.Input, e.Line, e.Column = "", 0, 0
					}
					continue
				case tvMoved:
					// A group macro copied or renamed a captured value:
					// no line, as for other macro-changed values (#733),
					// and no note, since a line captured it.
					e.Input, e.Line, e.Column = "", 0, 0
					continue
				}
				if e.Line == 0 {
					continue
				}
				if byLine == nil {
					byLine = map[at][]*smMatch{}
					for _, m := range r.smObs.matches {
						k := at{m.input, m.line + 1}
						byLine[k] = append(byLine[k], m)
					}
				}
				// A dynamic path key: the output holds the value as a
				// key, not in the node.
				node := r.canonOf(holder)
				_, inNode := node[e.Field]
				key := !inNode || r.isPathVar(holder, e.Field)
				// At a capture of the field that holds the value: kept.
				capture, holds := false, false
				for _, m := range byLine[at{e.Input, e.Line}] {
					if vr, ok := m.vars[e.Field]; ok && vr.StartCol+1 == e.Column {
						capture, holds = true, m.holds(e.Field, v, key)
					}
				}
				if holds {
					continue
				}
				wr := w.last(node, e.Field)
				if wr == nil || wr.rec == nil || !capturedBy(wr.rec, e.Field) {
					if capture {
						e.Input, e.Line, e.Column = "", 0, 0
					}
					// Not a value the template made (templateValues): a
					// path variable's key, or one whose write isn't
					// known; located as before #747.
					continue
				}
				if pos, ok := capturedAt(wr.rec, e.Field, v); ok {
					e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
				} else {
					e.Input, e.Line, e.Column = "", 0, 0
				}
			}
		}
	}
}

// tvKind is what templateValues.value tells of a finding's value.
type tvKind int

const (
	// tvUnknown: a value a line captured, or one whose write isn't
	// known; its line is decided as before.
	tvUnknown tvKind = iota
	// tvTemplate: a value the template made, which no line captured.
	tvTemplate
	// tvMoved: a value no line captured as this field, but a line of
	// the record captured as another (a group macro copied or renamed
	// it, #25's equal-value rule).
	tvMoved
	// tvKeyCaptured: a "**" path key some line captured: no note, and a
	// line only at such a capture (keyCaptureAt).
	tvKeyCaptured
)

// templateValues decides which findings are about values the template
// made, not ones captured from the input (#747), remembering what each
// record's matches captured: one record (a "**" merge's) can hold many
// lines and many findings.
type templateValues struct {
	r     *Runtime
	w     *yangWrites
	infos map[*smRecord]*tvRecord
	// keys indexes every capture of a path variable (a {{ var }} of
	// its group's path) by its text (keyText), built on first use.
	keys     map[string][]tvKeyCapture
	keysDone bool
}

// tvKeyCapture is a match's capture of its group's path variable name.
type tvKeyCapture struct {
	m    *smMatch
	name string
}

// keyText is the text t of a key, the number it reads as in a common
// form when it reads as one, so "03", "3" and "3.0" meet.
func keyText(t string) string {
	t = strings.TrimSpace(t)
	if f, ok := pyFloat(t); ok {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return t
}

// keyCaptures are the captures of a path variable that hold v as a key.
func (tv *templateValues) keyCaptures(v interface{}) []tvKeyCapture {
	if !tv.keysDone {
		tv.keysDone = true
		vars := map[*compiler.CompiledGroup][]string{}
		for _, m := range tv.r.smObs.matches {
			if m.group == nil {
				continue
			}
			names, ok := vars[m.group]
			if !ok {
				for _, sub := range dynPathVarRe.FindAllStringSubmatch(m.group.Name, -1) {
					names = append(names, sub[1])
				}
				vars[m.group] = names
			}
			for _, name := range names {
				raw, has := m.raw[name]
				if _, captured := m.vars[name]; !has || !captured {
					continue
				}
				if pv := patternVar(m, name); pv != nil && (pv.HasSet || letsValue(pv)) {
					continue
				}
				if tv.keys == nil {
					tv.keys = map[string][]tvKeyCapture{}
				}
				k := keyText(raw)
				tv.keys[k] = append(tv.keys[k], tvKeyCapture{m: m, name: name})
			}
		}
	}
	var out []tvKeyCapture
	for _, c := range tv.keys[keyText(fmt.Sprint(v))] {
		if c.m.holds(c.name, v, true) {
			out = append(out, c)
		}
	}
	return out
}

// mergedKey judges a "**" path key holding v: the node it keys may hold
// records of several groups and records (one that sets the key, another
// that captures it, a record that holds the key only), which the node's
// writes don't all name. A value some line of the parse captured as a
// path variable came from the input (tvKeyCaptured); one none did is the
// template's.
func (tv *templateValues) mergedKey(v interface{}) tvKind {
	if len(tv.keyCaptures(v)) > 0 {
		return tvKeyCaptured
	}
	return tvTemplate
}

// keyCaptureAt reports whether e is at a capture of a path variable that
// holds v as a key: the only line a "**" key finding may have.
func (tv *templateValues) keyCaptureAt(e *yang.ValidationError, v interface{}) bool {
	for _, c := range tv.keyCaptures(v) {
		if vr := c.m.vars[c.name]; c.m.input == e.Input && c.m.line+1 == e.Line && vr != nil && vr.StartCol+1 == e.Column {
			return true
		}
	}
	return false
}

// tvRecord is what a record's matches captured: the variables (a set()
// variable of a line isn't captured from it), the captured values,
// printed, and the variables a set() or a one-argument let() of a line
// gives a value of the template's.
type tvRecord struct {
	captured map[string]bool
	values   map[string]bool
	set      map[string]bool
}

// info is rec's tvRecord.
func (tv *templateValues) info(rec *smRecord) *tvRecord {
	if in := tv.infos[rec]; in != nil {
		return in
	}
	in := &tvRecord{captured: map[string]bool{}, values: map[string]bool{}, set: map[string]bool{}}
	for _, m := range rec.matches {
		for name := range m.vars {
			pv := patternVar(m, name)
			if pv != nil && pv.HasSet {
				in.set[name] = true
				continue
			}
			in.captured[name] = true
			if pv != nil && letsValue(pv) {
				in.set[name] = true
				continue
			}
			if x, ok := m.values[name]; ok && isScalarValue(x) {
				in.values[fmt.Sprintf("%#v", x)] = true
			}
		}
	}
	if tv.infos == nil {
		tv.infos = map[*smRecord]*tvRecord{}
	}
	tv.infos[rec] = in
	return in
}

// value tells whether the value v of field of the data node holder (the
// output's, or a copy standing for it) was made by the template: the
// record that last wrote the field still holds v there, and none of its
// matches captured the field (an unconditional or conditional set(), let,
// default=, default(), a group macro's field), or a line's set() or
// one-argument let() replaced what the field's capture held. A value
// another match of the record captured under another name is tvMoved. A
// path key is judged by its segment's variable (pathKey).
func (tv *templateValues) value(holder map[string]interface{}, field string, v interface{}) tvKind {
	r := tv.r
	node := r.canonOf(holder)
	if name, ok := tv.pathVar(holder, node, field); ok {
		if tv.w.stored.at(node) == nil {
			// A "**" key: records of any group, key-only ones
			// included, may have keyed the node (mergedKey).
			return tv.mergedKey(v)
		}
		return tv.pathKey(node, name, v)
	}
	if r.isPathVar(holder, field) {
		return tvUnknown
	}
	cur, ok := node[field]
	if !ok || !isScalarValue(cur) || fmt.Sprintf("%#v", cur) != fmt.Sprintf("%#v", v) {
		return tvUnknown
	}
	wr := tv.w.last(node, field)
	if wr == nil || wr.rec == nil {
		return tvUnknown
	}
	return tv.judge(wr.rec, field, v)
}

// judge is value's verdict on the variable name, holding v, of the record
// rec.
func (tv *templateValues) judge(rec *smRecord, name string, v interface{}) tvKind {
	in := tv.info(rec)
	if !in.captured[name] {
		if in.values[fmt.Sprintf("%#v", v)] {
			return tvMoved
		}
		return tvTemplate
	}
	if !in.set[name] {
		return tvUnknown
	}
	// A set() or let() line beside a capture of the field: the
	// template's when v is that set() or let()'s argument and no capture
	// holds v. Any other value was computed (a macro scaling what the
	// line held): not known to be the template's.
	argument := false
	for _, m := range rec.matches {
		if _, has := m.vars[name]; !has {
			continue
		}
		if pv := patternVar(m, name); pv != nil && (pv.HasSet || letsValue(pv)) {
			argument = argument || setsValue(pv, v)
			continue
		}
		if m.holds(name, v, false) {
			return tvUnknown
		}
	}
	if !argument {
		return tvUnknown
	}
	return tvTemplate
}

// setsValue reports whether a set() or one-argument let() of v gives the
// value x: its argument, read as x's type, is x.
func setsValue(v *pattern.MatchVariable, x interface{}) bool {
	for _, c := range v.Calls().All {
		if (c.Name == "set" || c.Name == "let" && len(c.Args) == 1 && len(c.Kwargs) == 0) && len(c.Strs) > 0 && textIs(c.Strs[0], x, false) {
			return true
		}
	}
	return false
}

// pathVar is, for a finding about field of holder (a record with its path
// values put back), the path variable whose segment holds the value: field
// itself, or the variable a segment at the bound list's key puts back as
// that key leaf under another name (#744).
func (tv *templateValues) pathVar(holder, node map[string]interface{}, field string) (string, bool) {
	restored := tv.r.yangRestored.at(holder)
	if len(restored) == 0 {
		return "", false
	}
	if slices.Contains(restored, field) {
		return field, true
	}
	if _, held := holder[field]; held {
		// The record captured the key leaf itself: its value is no path
		// value, whatever segment keys the entry (#758).
		return "", false
	}
	for _, wr := range tv.writes(node) {
		if wr.group == nil {
			continue
		}
		for _, name := range restored {
			for _, pk := range tv.r.yangPathKeys[wr.group][name] {
				if pk.Own && pk.Leaf != nil && pk.Leaf.Name == field {
					return name, true
				}
			}
		}
	}
	return "", false
}

// pathKey judges a path key by its segment's variable name, in the
// records that saved node: one no match of them captured is the
// template's (a set(), a default()); a captured one keeps its line. A
// "**" path merges several records into node: each that wrote there
// counts. Only a segment of the saving group's own path counts: a literal
// segment another group's check put back as the key (#744) is #740's, and
// keeps its own message.
func (tv *templateValues) pathKey(node map[string]interface{}, name string, v interface{}) tvKind {
	var recs []*smRecord
	add := func(wr *yangWrite) {
		if wr == nil || wr.rec == nil || wr.group == nil || len(wr.rec.matches) == 0 || !pathHasVar(wr.group.Name, name) {
			return
		}
		if !slices.Contains(recs, wr.rec) {
			recs = append(recs, wr.rec)
		}
	}
	for _, wr := range tv.writes(node) {
		add(wr)
	}
	if len(recs) == 0 {
		return tvUnknown
	}
	kind := tvUnknown
	for _, rec := range recs {
		if tv.info(rec).captured[name] {
			return tvUnknown
		}
		switch tv.judge(rec, name, v) {
		case tvMoved:
			kind = tvMoved
		case tvTemplate:
			if kind == tvUnknown {
				kind = tvTemplate
			}
		}
	}
	return kind
}

// pathHasVar reports whether the group path path has a {{ name }}
// segment.
func pathHasVar(path, name string) bool {
	for _, sub := range dynPathVarRe.FindAllStringSubmatch(path, -1) {
		if sub[1] == name {
			return true
		}
	}
	return false
}

// writes are the saves that wrote node: the one that stored it as its
// record, then those that wrote its fields (a "**" merge's records), in
// the order of their saves.
func (tv *templateValues) writes(node map[string]interface{}) []*yangWrite {
	var out []*yangWrite
	if wr := tv.w.stored.at(node); wr != nil {
		out = append(out, wr)
	}
	for _, wr := range tv.w.fields.at(node) {
		if wr != nil && !slices.Contains(out, wr) {
			out = append(out, wr)
		}
	}
	slices.SortStableFunc(out[min(1, len(out)):], func(a, b *yangWrite) int { return a.seq - b.seq })
	return out
}

// tuple reports whether every leaf of a key or unique constraint (paths,
// each from the entry) holds, in the entry rep, a value the template made
// (value).
func (tv *templateValues) tuple(rep map[string]interface{}, paths [][]string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if len(p) != 1 {
			return false
		}
		v, ok := rep[p[0]]
		if !ok || tv.value(rep, p[0], v) != tvTemplate {
			return false
		}
	}
	return true
}

// tupleAt is the one line that captured, in the repeating entry or
// record rep (at, for an entry of a list in the data, as the data holds
// it), the value of every leaf of a key or unique constraint (paths, each
// from the entry): each leaf's capture, all on one line, at the leftmost
// of them. A leaf's capture is that of the record that last wrote it,
// holding the value the output has; for a leaf no known save wrote into
// at (a dynamic map's key), where its locator puts it. ok is false when
// the values came from several lines, or one has no capture (a set(), a
// macro's value): no one line's text is the tuple (#761, the one line
// rule of #733).
func (tv *templateValues) tupleAt(rep, at map[string]interface{}, paths [][]string) (yang.Position, bool) {
	var pos yang.Position
	from := rep
	if at != nil {
		from = at
	}
	for i, p := range paths {
		if len(p) == 0 {
			return yang.Position{}, false
		}
		node := tv.r.canonOf(from)
		var steps []yang.PathStep
		for _, step := range p[:len(p)-1] {
			child, ok := node[step].(map[string]interface{})
			if !ok {
				return yang.Position{}, false
			}
			node = tv.r.canonOf(child)
			steps = append(steps, yang.PathStep{Key: step, Index: -1})
		}
		field := p[len(p)-1]
		var at1 yang.Position
		var ok bool
		if at != nil && !sameRepeated(rep, at, p) {
			// The entry holds another value than the one that repeats
			// (a key leaf that disagrees with the segment keying the
			// entry, #808 review): at the line that captured the
			// segment's variable, when its text is the repeated value,
			// else at none.
			if len(p) != 1 {
				return yang.Position{}, false
			}
			d := tv.r.yangDynEntry.at(node)
			if d == nil {
				return yang.Position{}, false
			}
			kv, has := d.keyVar(field)
			if !has {
				return yang.Position{}, false
			}
			if at1, ok = capturedAt(kv.rec, kv.varName, rep[field]); !ok {
				return yang.Position{}, false
			}
		} else if v, held := node[field]; held && isScalarValue(v) && tv.w.last(node, field) != nil {
			at1, ok = tv.w.last(node, field).position(field, v)
		} else if at != nil {
			at1, ok = tv.r.locateIn(at, steps, field)
			ok = ok && at1.Line > 0
		}
		if !ok {
			return yang.Position{}, false
		}
		switch {
		case i == 0:
			pos = at1
		case at1.Input != pos.Input || at1.Line != pos.Line:
			return yang.Position{}, false
		case at1.Column < pos.Column:
			pos.Column = at1.Column
		}
	}
	return pos, len(paths) > 0
}

// sameRepeated reports whether rep, a repeated tuple's entry (with a key
// a segment made put back), and at, the entry as the data holds it, hold
// the same value at path p, or at holds none there (the key put back).
func sameRepeated(rep, at map[string]interface{}, p []string) bool {
	if mapID(rep) == mapID(at) {
		return true
	}
	var a, b interface{} = rep, at
	for _, step := range p {
		ma, ok := a.(map[string]interface{})
		if !ok {
			return true
		}
		mb, ok := b.(map[string]interface{})
		if !ok {
			return true
		}
		var hb bool
		a = ma[step]
		if b, hb = mb[step]; !hb {
			return true
		}
	}
	if !isScalarValue(a) || !isScalarValue(b) {
		return true
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// patternVar is the variable name of m's line, or nil.
func patternVar(m *smMatch, name string) *pattern.MatchVariable {
	if m.group == nil || m.patternIdx < 0 || m.patternIdx >= len(m.group.Patterns) {
		return nil
	}
	return m.group.Patterns[m.patternIdx].Variables[name]
}

// letsValue reports whether v has a one-argument let(): it replaces the
// captured value with the template's.
func letsValue(v *pattern.MatchVariable) bool {
	for _, c := range v.Calls().All {
		if c.Name == "let" && len(c.Args) == 1 && len(c.Kwargs) == 0 {
			return true
		}
	}
	return false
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
	o.Visit = func(node, m map[string]interface{}, schema uintptr) {
		w.saw(r.canonOf(node), m, job, schema)
	}
	o.Foreign = func(holder map[string]interface{}, field string) bool {
		node := r.canonOf(holder)
		wr := w.last(node, field)
		return wr != nil && w.outside(wr, g)
	}
	o.WrittenBy = func(holder map[string]interface{}, field string) (yang.Position, bool, bool) {
		node := r.canonOf(holder)
		wr := w.last(node, field)
		switch {
		case wr == nil:
			return yang.Position{}, false, false
		case w.outside(wr, g):
			pos, ok := wr.position(field, node[field])
			return pos, ok, true
		case !isScalarValue(node[field]):
			// A child group's dict or list, which the record holds.
			return yang.Position{}, false, false
		case wr == w.stored.at(node):
			// The record's own value: at its line, unless the group's
			// macro or functions, or the variable's macro, changed what
			// the line captured (#733 rounds 2-3), which has no line.
			if wr.rec != nil && capturedBy(wr.rec, field) {
				if _, ok := capturedAt(wr.rec, field, node[field]); !ok {
					return yang.Position{}, false, true
				}
			}
			return yang.Position{}, false, false
		case wr.group == g && !wr.withLast:
			// Another record of a "**" merge: the view's owners locate it.
			return yang.Position{}, false, false
		default:
			// A merge_with_last line of the group (#733 review L2) or a
			// child group (a '_' child, L1) merged it into the record: at
			// the line that captured it, or none (a macro's value).
			pos, ok := wr.position(field, node[field])
			return pos, ok, true
		}
	}
}

// capturedBy reports whether a match of rec captured field.
func capturedBy(rec *smRecord, field string) bool {
	for _, m := range rec.matches {
		if _, has := m.vars[field]; has {
			return true
		}
	}
	return false
}

// isScalarValue reports whether v is a leaf's value, not a dict or list.
func isScalarValue(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return false
	}
	return true
}

// noteAfterPlace notes the place a record of group (bound to yangPath,
// with resKey its key in the validation results, nesting its depth in its
// template) saved at parts below root went to; segs is group's path.
func (r *Runtime) noteAfterPlace(group *compiler.CompiledGroup, resKey, yangPath string, nesting int, root map[string]interface{}, segs []string, parts []pathPart) {
	w := r.writes()
	if w == nil || yangPath == "" || len(parts) == 0 {
		return
	}
	if _, ok := w.resKeys[group]; !ok {
		if w.resKeys == nil {
			w.resKeys = map[*compiler.CompiledGroup]string{}
		}
		w.resKeys[group] = resKey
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
		if !ok || !trailingNulls(parts) {
			return
		}
		if t.container == nil {
			// The results map itself: its counts (above).
			merges := len(parts) == 1
			pk := afterPlaceKey{container: mapID(root), key: selfKey(merges, group), path: yangPath}
			if w.placeSeen[pk] {
				return
			}
			if w.placeSeen == nil {
				w.placeSeen = map[afterPlaceKey]bool{}
			}
			w.placeSeen[pk] = true
			w.places = append(w.places, &afterPlace{root: mapID(root), group: group, resKey: resKey, path: yangPath, nesting: nesting, null: true, self: root, merges: merges})
			return
		}
		container, key, where, null = t.container, t.key, t.path, true
		if nestsNull(parts) {
			// "system._._": the records are under the '_' key of the
			// node's value, each group's judged on its own (as at the
			// top, #755).
			pk := afterPlaceKey{container: mapID(container), key: key + selfKey(false, group), path: yangPath}
			if w.placeSeen[pk] {
				return
			}
			if w.placeSeen == nil {
				w.placeSeen = map[afterPlaceKey]bool{}
			}
			w.placeSeen[pk] = true
			w.places = append(w.places, &afterPlace{container: container, key: key, root: mapID(root), group: group, resKey: resKey, path: yangPath, nesting: nesting, where: where, null: true, nests: true})
			return
		}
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
	p := &afterPlace{container: container, key: key, root: mapID(root), group: group, resKey: resKey, path: yangPath, nesting: nesting, where: where, null: null}
	if !null && len(segs) == len(parts) {
		p.segs, p.keys = make([]string, len(segs)), make([]string, len(parts))
		for i, pp := range parts {
			p.segs[i], p.keys[i] = strings.TrimRight(segs[i], "*"), pp.key
		}
		p.kinds = r.ownKeyKindAt(segs, yangPath)
		// The keys its own key segments took (#744).
		if own := r.ownKeySegs(group, segs, yangPath); len(own) > 0 {
			keys := make([]string, len(parts))
			dicts := make([]map[string]interface{}, len(parts))
			for i, pp := range parts {
				keys[i] = pp.key
				if i < len(parts)-1 && i >= own[0].seg {
					dicts[i] = lastMapAt(root, parts[:i+1])
				}
			}
			p.own = ownKeysAt(own, len(segs), keys, dicts)
		}
	}
	w.places = append(w.places, p)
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

// hasField reports whether m holds field (false for "", the node itself).
func hasField(m map[string]interface{}, field string) bool {
	if field == "" {
		return false
	}
	_, ok := m[field]
	return ok
}

// nestsNull reports whether parts, a path ending in '_' segments
// (trailingNulls), has more than one: its records go under a '_' key of
// the value before the first ("_._", "system._._"), not into it ("_",
// "system._").
func nestsNull(parts []pathPart) bool {
	n := 0
	for _, p := range parts {
		if p.key == "_" {
			n++
		}
	}
	return n > 1
}

// checkAfterSave checks the places noted in the results map root (every
// place when root is nil) as they are in the output, and forgets them.
func (r *Runtime) checkAfterSave(root map[string]interface{}) {
	// A bound group's own dynamic map, as the output holds it (#732).
	r.checkOwnDyn(root)
	w := r.yangW
	if w == nil {
		if root == nil {
			r.restoreOwnDyn()
		}
		return
	}
	// The governed places no bound group saved to, in root, or in every
	// results map (yang_governed.go), found before the noted places are
	// checked and forgotten.
	var gov []*govPlace
	if root != nil {
		gov = r.governedPlaces(w, root, r.yangInput)
	} else if r.afterRoots != nil {
		for _, ar := range r.afterRoots() {
			gov = append(gov, r.governedPlaces(w, ar.m, ar.input)...)
		}
	}
	if len(w.places) == 0 && len(gov) == 0 {
		if root == nil {
			// The parse's last call (a group's outputs checked its places
			// already): drop what the checks saw and the write log.
			r.pruneCounts(w)
			r.rejudgeReplaced(w)
			r.relocate(w)
			w.drop()
		}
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
		pk := afterPlaceKey{container: mapID(p.container), key: p.key, path: p.path}
		switch {
		case p.self != nil:
			pk.container, pk.key = mapID(p.self), selfKey(p.merges, p.group)
		case p.nests:
			pk.key += selfKey(false, p.group)
		}
		delete(w.placeSeen, pk)
		r.checkPlace(w, p, nullHeld, nil)
	}
	for i := len(keep); i < len(w.places); i++ {
		w.places[i] = nil
	}
	w.places = keep
	// The governed places' findings are merged once per key: one merge
	// per place would cost the findings so far each time.
	// Each governed place is judged once the noted places' checks have
	// run: what they saw is known (yang_governed.go).
	acc := &govResults{}
	for _, gp := range gov {
		for _, p := range r.judgePlace(w, gp, acc) {
			r.checkPlace(w, p, nullHeld, acc)
		}
	}
	acc.merge(r)
	if root == nil && len(keep) == 0 {
		r.pruneCounts(w)
		r.rejudgeReplaced(w)
		r.relocate(w)
		w.drop()
	}
}

// afterCount is an entry count the check after the save of place made:
// its order, and the place.
type afterCount struct {
	seq   int
	place *afterPlace
}

// noteCount notes e, an entry count, as made by the check after the save
// of p.
func (w *yangWrites) noteCount(e *yang.ValidationError, p *afterPlace) {
	if w.counts == nil {
		w.counts = map[*yang.ValidationError]afterCount{}
	}
	w.counts[e] = afterCount{seq: len(w.counts), place: p}
}

// pruneCounts leaves each entry count of the parse judged once, on the
// output as it holds the list once every group (and input) has saved
// (#741, #745). A count the check of the records made is dropped only
// where a check after the save judged the same list in the same node (as
// the same schema node): it made a count there that is kept, or found the
// list within its limits. A check after the save that saw the node but
// reported nothing (its count dropped as one already reported, at a
// governed place) proves nothing, and the records' count stays: a miss is
// worse than a duplicate. Of the checks after the save that counted one
// list in one node, the nearest bound group's (then the first) is kept.
func (r *Runtime) pruneCounts(w *yangWrites) {
	keyOf := func(e *yang.ValidationError) (countAt, bool) {
		h, node, key := e.CountedIn()
		if h == nil || node == 0 || key == "" {
			return countAt{}, false
		}
		h = r.canonOf(h)
		if into := w.nullInto[mapID(h)]; into != nil {
			h = into // a record a '_' path merged into it
		}
		return countAt{mapID(h), node, key}, true
	}
	type countMsg struct {
		at  countAt
		msg string
	}
	best := map[countMsg]*yang.ValidationError{}
	kept := map[countAt]bool{}
	for e, c := range w.counts {
		k, ok := keyOf(e)
		if !ok {
			continue
		}
		kept[k] = true
		km := countMsg{k, e.Message}
		b, seen := best[km]
		if !seen {
			best[km] = e
			continue
		}
		bc := w.counts[b]
		if c.place.nesting > bc.place.nesting || (c.place.nesting == bc.place.nesting && c.seq < bc.seq) {
			best[km] = e
		}
	}
	drop := func(e *yang.ValidationError) bool {
		if !e.IsCount() {
			return false
		}
		k, ok := keyOf(e)
		if !ok {
			return false
		}
		if _, after := w.counts[e]; after {
			return best[countMsg{k, e.Message}] != e
		}
		return kept[k] || w.within[k]
	}
	// A list a node's check counted (a count it kept, or found within
	// its limits), as the dict that holds it and its key there.
	type listAt struct {
		container uintptr
		key       string
	}
	counted := map[listAt]bool{}
	listHolders := map[uintptr]map[string]interface{}{}
	holders := map[uintptr]map[string]interface{}{}
	note := func(k countAt) {
		segs := strings.Split(strings.TrimPrefix(k.key, "/"), "/")
		h := holders[k.holder]
		for _, seg := range segs[:len(segs)-1] {
			if h, _ = h[seg].(map[string]interface{}); h == nil {
				return
			}
		}
		counted[listAt{mapID(h), segs[len(segs)-1]}] = true
		listHolders[mapID(h)] = h
	}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		n := len(res.Errors)
		res.Errors = slices.DeleteFunc(res.Errors, drop)
		res.Warnings = slices.DeleteFunc(res.Warnings, drop)
		if n > 0 && len(res.Errors) == 0 {
			res.Valid = true
		}
		if len(w.placeCounts) == 0 && len(w.recCounts) == 0 {
			continue
		}
		for _, l := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
			for _, e := range l {
				if !e.IsCount() {
					continue
				}
				if k, ok := keyOf(e); ok {
					h, _, _ := e.CountedIn()
					h = r.canonOf(h)
					if into := w.nullInto[mapID(h)]; into != nil {
						h = into
					}
					holders[k.holder] = h
					note(k)
				}
			}
		}
	}
	if len(w.placeCounts) > 0 || len(w.recCounts) > 0 {
		for k := range w.within {
			if h := w.withinHolders[k.holder]; h != nil {
				holders[k.holder] = h
				note(k)
			}
		}
		// #343's count of a list the node's check counted defers to it:
		// one count per list, with one severity (#751).
		drop := map[*yang.ValidationError]bool{}
		for _, pc := range w.placeCounts {
			if counted[listAt{mapID(pc.container), pc.key}] && pc.key == pc.list {
				drop[pc.e] = true
			}
		}
		// A group's record count, where every record is an entry of a
		// list a node's check counted, defers to that count (#751).
		if len(w.recCounts) > 0 {
			inCounted := map[uintptr]string{} // record → the list's key
			for at := range counted {
				h := listHolders[at.container]
				if h == nil {
					continue
				}
				switch v := h[at.key].(type) {
				case map[string]interface{}:
					inCounted[mapID(r.canonOf(v))] = at.key
				case []interface{}:
					for _, item := range v {
						if m, ok := item.(map[string]interface{}); ok {
							inCounted[mapID(r.canonOf(m))] = at.key
						}
					}
				}
			}
			for _, rc := range w.recCounts {
				list := rc.e.Path[strings.LastIndexAny(rc.e.Path, ":/")+1:]
				if len(rc.recs) > 0 && !slices.ContainsFunc(rc.recs, func(m map[string]interface{}) bool { return inCounted[mapID(r.canonOf(m))] != list }) {
					drop[rc.e] = true
				}
			}
		}
		if len(drop) > 0 {
			for _, res := range r.validationResults {
				if res == nil {
					continue
				}
				n := len(res.Errors)
				res.Errors = slices.DeleteFunc(res.Errors, func(e *yang.ValidationError) bool { return drop[e] })
				res.Warnings = slices.DeleteFunc(res.Warnings, func(e *yang.ValidationError) bool { return drop[e] })
				if n > 0 && len(res.Errors) == 0 {
					res.Valid = true
				}
			}
		}
	}
	r.dropNullRepeats(w)
	r.restoreOwnDyn()
	r.nameEntrySavers()
	r.dedupeNullShapes()
	w.counts, w.within, w.nullInto, w.heldBy, w.placeCounts, w.recCounts, w.withinHolders, w.nullRepeats = nil, nil, nil, nil, nil, nil, nil, nil
}

// nameEntrySavers adds, to a finding about an entry of a map a literal
// key segment made (EntryKeys) that an unbound group saved (a child's
// mport.1* under a bound system), the group that saved it: the finding is about that group's records (#776
// review).
func (r *Runtime) nameEntrySavers() {
	done := map[*yang.ValidationError]bool{}
	// The entries bound groups' own maps saved, by map (noteOwnMap).
	var byMap map[uintptr]map[string]bool
	ownSaved := func(m map[string]interface{}, key string) bool {
		if byMap == nil {
			byMap = map[uintptr]map[string]bool{}
			for k, saved := range r.yangOwnSaved {
				if byMap[k.holder] == nil {
					byMap[k.holder] = map[string]bool{}
				}
				for e := range saved {
					byMap[k.holder][e] = true
				}
			}
		}
		return byMap[mapID(m)][key]
	}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		for _, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
			for _, e := range list {
				keys, h := e.EntryKeys(), e.Holder()
				if len(keys) != 1 || h == nil || e.Field == "" || done[e] {
					continue
				}
				done[e] = true
				m, ok := r.canonOf(h)[e.Field].(map[string]interface{})
				if !ok {
					continue
				}
				// A bound saver's own check of the map reports the entry
				// itself; this copy is then dropped as its duplicate.
				// An entry a bound group's own map saved too is not the
				// unbound group's alone (#777).
				if g := r.entrySaver(m, keys[0]); g != nil && g.Attributes["yang"] == "" && !ownSaved(m, keys[0]) {
					if note := "; saved by " + govGroupName(g); !strings.HasSuffix(e.Message, note) {
						e.Message += note
					}
				}
			}
		}
	}
}

// dedupeNullShapes drops, under each results key, a repeat of a warning
// about where a path's '_' segments put the records ("The records of
// group … are not at …", "Field '_' not defined …"): two groups with one
// path ("system._._" twice) share the key, and each place said it (#776
// review). Where the '_' keys a group's path leaves ("Field '_' not
// defined …: it comes from the '_' segment of the path of group …") are
// told at no line as well as at a line ("system._._._" leaves one in the
// record and one in the dict below it, which the '_' key check located
// at the record's line, a line that captured no '_' value, and the check
// after the save at none), they are one fault, its path, told once, at
// no line (#777). Elsewhere each copy stays as it was: one per input's
// output, each at its line.
func (r *Runtime) dedupeNullShapes() {
	type seen struct {
		field, msg, input string
		line, col         int
	}
	pathKey := func(e *yang.ValidationError) bool {
		return e.Field == "_" && strings.HasPrefix(e.Message, nullPathKeyPrefix)
	}
	for _, res := range r.validationResults {
		if res == nil || len(res.Warnings) < 2 {
			continue
		}
		lineless := map[string]bool{}
		for _, e := range res.Warnings {
			if pathKey(e) && e.Line == 0 {
				lineless[e.Message] = true
			}
		}
		had := map[seen]bool{}
		res.Warnings = slices.DeleteFunc(res.Warnings, func(e *yang.ValidationError) bool {
			if !strings.HasPrefix(e.Message, "The records of group '") && !(e.Field == "_" && strings.HasPrefix(e.Message, "Field '_' not defined")) {
				return false
			}
			if pathKey(e) && e.Line != 0 && lineless[e.Message] {
				return true
			}
			k := seen{e.Field, e.Message, e.Input, e.Line, e.Column}
			if had[k] {
				return true
			}
			had[k] = true
			return false
		})
	}
}

// drop forgets, once every place is checked, what the checks saw (copies
// included) and who wrote what.
func (w *yangWrites) drop() {
	w.seen, w.fields, w.stored, w.placeSeen, w.afterSaw = nil, nil, nil, nil, nil
	w.skeleton, w.items = nil, nil
}

// checkPlace checks the value at p as it is in the output, adding the
// findings no check of the records saw to p's group's results (to acc,
// when set, for one merge later).
func (r *Runtime) checkPlace(w *yangWrites, p *afterPlace, nullHeld map[uintptr]bool, acc *govResults) {
	var entries []map[string]interface{}
	single, list := false, false
	switch {
	case p.gov:
		entries, single = p.entries, p.single
	case p.self != nil && p.merges:
		entries, single = []map[string]interface{}{p.self}, true
	case p.self != nil || p.nests:
		// The records are under the '_' key: counted where they are, as
		// each is an instance of the node (the results map, or the
		// node's value, isn't one, #755). Each dict that holds records is
		// counted once, by the place of the first group whose records
		// went into it (heldBy): a dict holding several groups' records
		// is counted under a group that saved some of them, never under
		// one that saved none (#750 round 5, #755).
		top := p.self
		if top == nil {
			top, _ = p.container[p.key].(map[string]interface{})
		}
		for _, d := range nullHeldRecords(top["_"]) {
			if by := w.heldBy[mapID(d)]; len(by) > 0 && by[0] == p.group {
				entries = append(entries, d)
			}
		}
	default:
		switch v := p.container[p.key].(type) {
		case map[string]interface{}:
			entries, single = []map[string]interface{}{v}, true
		case []interface{}:
			for _, item := range v {
				if m, ok := item.(map[string]interface{}); ok {
					entries = append(entries, m)
				}
			}
			list = len(entries) > 0
		}
	}
	// The entry as the records' check saw its record: with the keys its
	// path took put back as its key leaves (#744). The entry itself stays
	// the item, which the findings are located by. Records saved at one
	// key (a list there) are judged as before: the own-map check reports
	// that shape (yang_pathvars.go).
	data := entries
	if single && !p.gov && p.self == nil && !p.nests {
		data = r.putBackKeys(entries, p.own, p.path, nil)
	}
	// Records of several groups saved at the entry's key, a list there
	// (#832): each is under the entry's keys all the same. The keys the
	// group's own key segments took are put back into each, as into one
	// entry; a key a formatted segment made, its text, is never missing.
	// A dict no group saved as a record there, made by a path through
	// the key (….cfg saved first), is the entry's too: a leaf another
	// item holds isn't missing from it.
	var opaque, elsewhere map[uintptr][]string
	var listed map[uintptr]bool // listedSkeletons, read when asked
	var put []ownKeyAt
	// unput is entries as they were, when keys were put back into data:
	// the repeats of those keys are read from it, as before (#832).
	var unput interface{}
	if list && !p.gov && p.self == nil && !p.nests && !p.null {
		put, opaque = r.listEntryKeys(w, p, entries)
		// The group's own records are judged as before (its records'
		// check judged their keys): only the others get the keys back.
		var others []map[string]interface{}
		var at []int
		for i, e := range entries {
			if wr := w.stored.at(r.canonOf(e)); wr == nil || wr.group != p.group {
				others, at = append(others, e), append(at, i)
			}
		}
		if len(others) > 0 {
			data = slices.Clone(entries)
			for j, e := range r.putBackKeys(others, put, p.path, nil) {
				data[at[j]] = e
			}
			unput = entries
		}
		elsewhere = w.heldElsewhere(r, entries)
	}
	if len(entries) == 0 && p.self == nil && !p.nests {
		return
	}
	_, _, container := r.yangValidator.ContainerOf(p.path)
	place := r.yangValidator.SchemaNodeID(p.path)
	res := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
	type sawAs struct {
		node   map[string]interface{}
		schema uintptr
	}
	var pending []sawAs
	// target is set while a nesting place's node value is checked
	// (p.nests): its records aren't in it, so only the values it holds
	// are judged there, not the node as a whole (a count, a missing
	// leaf), which the records under its '_' key are (#755).
	var target map[string]interface{}
	// cur is the dict under '_' being checked (p.self, p.nests): the
	// records of the groups heldBy holds for it.
	var cur map[string]interface{}
	run := func(data interface{}, items []map[string]interface{}) {
		o := yang.RecordOptions{
			Counted: true, Shaped: true, OneInstance: true,
			// A place's check sees the values put there, some of them
			// alone (a nesting place's target): a must reading a node it
			// lacks is not decided here, but in the bound groups' records
			// (#931).
			Shared: true,
			Visit: func(node, _ map[string]interface{}, schema uintptr) {
				if p.entryUnder != nil && p.entryUnder[mapID(r.canonOf(node))] {
					return // a bound path's place, judged there (#812)
				}
				if p.probe != nil {
					if _, ok := p.probe.where[mapID(r.canonOf(node))]; !ok {
						return
					}
				}
				pending = append(pending, sawAs{r.canonOf(node), schema})
			},
			CountSeen: func(holder map[string]interface{}, schema uintptr, key string) {
				w.countWithin(r.canonOf(holder), schema, key)
			},
			NullKey: r.nullKeyMessage, PathVar: r.isPathVar, HeldPathValue: r.heldPathValue, PathKeys: r.yangPathKeys[p.group], PathLits: r.yangPathLits[p.group], DynamicKeys: r.dynKeys, DynamicKeyList: r.dynKeyList, LocateIn: r.locateIn, Nesting: p.nesting,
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
				node := r.canonOf(holder)
				pos, ok := w.last(node, field).position(field, node[field])
				return pos, ok, true
			},
		}
		// A governed place's check runs after the noted places': what
		// one of those (or an earlier governed place's) saw there is not
		// reported again (yang_governed.go).
		keepIt := func(e *yang.ValidationError) bool {
			if target != nil {
				if e.IsCount() {
					return false
				}
				if h := e.Holder(); h == nil || (mapID(r.canonOf(h)) == mapID(target) && !hasField(target, e.Field)) {
					return false // about the node, whose records aren't in it
				}
			} else if (p.self != nil || p.nests) && !e.IsCount() {
				// The records' own check's (self), except a key repeated
				// in a list of a dict the records merged into, where no
				// one records' check saw every entry (newAfterSave): the
				// records of two groups with one path (#777).
				if cur == nil || e.UniqueLeaves() == nil {
					return false
				}
			}
			if p.probe != nil {
				if _, ok := p.probe.keeps(r, e); !ok {
					return false // about the dict's other keys, or the dict
				}
			}
			if len(p.unkeyed) > 0 && slices.Contains(p.unkeyed, e.Field) && strings.HasPrefix(e.Message, "List key '"+e.Field+"' is missing") {
				return false // the incomplete key path's (#785)
			}
			if h := e.Holder(); h != nil && slices.Contains(w.opaqueAt.at(r.canonOf(h)), e.Field) && strings.HasPrefix(e.Message, "List key '"+e.Field+"' is missing") {
				return false // keyed by a formatted segment's key (#812)
			}
			if h := e.Holder(); h != nil && opaque != nil && slices.Contains(opaque[mapID(r.canonOf(h))], e.Field) && strings.HasPrefix(e.Message, "List key '"+e.Field+"' is missing") {
				return false // the same, in a list at the key (#832)
			}
			if h := e.Holder(); h != nil && !p.null && p.self == nil && !p.nests && w.skeleton[mapID(r.canonOf(h))] != nil && w.stored.at(r.canonOf(h)) == nil {
				if listed == nil {
					listed = w.listedSkeletons(r, p.container[p.key])
				}
				if listed[mapID(r.canonOf(h))] {
					// A bound path's map of entries, an item of a list
					// there beside records saved at the list's key: the
					// entries are judged at that path's place, the
					// records beside them as its list's (#812, #832).
					return false
				}
			}
			if h := e.Holder(); h != nil && elsewhere != nil && slices.Contains(elsewhere[mapID(r.canonOf(h))], e.Field) && strings.HasPrefix(e.Message, "Required field '") {
				return false // another item at the key holds it (#832)
			}
			if h := e.Holder(); p.entryUnder != nil && h != nil && p.entryUnder[mapID(r.canonOf(h))] {
				return false // a bound path's, below the entry (#773)
			}
			if h := e.Holder(); !e.IsCount() && h != nil && slices.Contains(r.yangPutBack.at(h), e.Field) {
				// A key put back from the group's own path: its records'
				// check judged that path value (pathVarRecord).
				return false
			}
			if e.IsCount() && !p.gov {
				// An entry count is judged here, on the output once
				// every group has saved, not by the check of the records
				// (#741): pruneCounts drops that check's copy. It has no
				// line: it names the input whose output it is about.
				e.Message = countInput(e.Message, r.rootInput(w, p.root))
				w.noteCount(e, p)
				return true
			}
			if !r.newAfterSave(w, e, p.path, place, items, nullHeld) {
				return false
			}
			if cur != nil && e.UniqueLeaves() != nil {
				r.nameRepeater(e)
				if h := e.Holder(); h != nil {
					if w.nullRepeats == nil {
						w.nullRepeats = map[nullRepeat]*yang.ValidationError{}
					}
					w.nullRepeats[nullRepeat{mapID(r.canonOf(h)), e.Field}] = e
				}
			}
			if p.gov {
				if r.afterSeen(w, e, items) || r.govCovered(w, e) {
					return false
				}
				if e.IsCount() {
					e.Message = countInput(e.Message, p.input)
					w.noteCount(e, p)
				}
				e.Message += r.govNote(w, p, e, items)
				if h := e.Holder(); e.Line == 0 && h != nil && r.isPathVar(h, e.Field) {
					// A key the path put back: at the line that captured
					// it, when that line's text is the key.
					if k, ok := h[e.Field].(string); ok {
						if pos, ok := r.keyPos(r.canonOf(h), k); ok {
							e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
						}
					}
				}
			}
			return true
		}
		if p.probe != nil {
			// The node's check of the dict, not the group's records: its
			// path's plan is not the dict's.
			o.PathKeys, o.PathLits, o.DynamicKeys = nil, nil, p.probe.dynKeys(r)
		}
		if p.entry {
			o.PathKeys, o.PathLits = nil, nil
		}
		got := r.yangValidator.ValidateRecordsWith(data, p.path, p.group.Name, o)
		if unput != nil && !container {
			// The keys put back are the one entry's, which each record
			// at the key is part of: entries that repeat only them are
			// that entry's shape (#752, reported as it), not repeats the
			// put back made. The repeats of those keys are the entries'
			// as they are, with no key put back. So is the path's level
			// error (no field of the records is the node's): a key put
			// back is a field the node defines, which would hide it.
			putRepeat := func(e *yang.ValidationError) bool {
				if e.Field == "" && strings.Contains(e.Message, " defines none of the fields ") {
					return true
				}
				return e.Field == "" && len(e.UniqueLeaves()) > 0 && !slices.ContainsFunc(e.UniqueLeaves(), func(l []string) bool {
					return len(l) != 1 || !slices.ContainsFunc(put, func(k ownKeyAt) bool { return k.field == l[0] })
				})
			}
			got.Errors = slices.DeleteFunc(got.Errors, putRepeat)
			got.Warnings = slices.DeleteFunc(got.Warnings, putRepeat)
			ou := o
			ou.Visit, ou.CountSeen = nil, nil
			as := r.yangValidator.ValidateRecordsWith(unput, p.path, p.group.Name, ou)
			for _, e := range as.Errors {
				if putRepeat(e) {
					got.Errors = append(got.Errors, e)
				}
			}
			for _, e := range as.Warnings {
				if putRepeat(e) {
					got.Warnings = append(got.Warnings, e)
				}
			}
		}
		for _, e := range got.Errors {
			if keepIt(e) {
				res.Valid = false
				res.Errors = append(res.Errors, e)
			}
		}
		for _, e := range got.Warnings {
			if keepIt(e) {
				res.Warnings = append(res.Warnings, e)
			}
		}
	}
	if p.nests {
		if m, ok := p.container[p.key].(map[string]interface{}); ok {
			target = m
			run(m, []map[string]interface{}{m})
			target = nil
		}
	}
	switch {
	case len(entries) == 0:
	case (p.self != nil && !p.merges) || p.nests:
		for i, e := range entries {
			cur = e
			run(data[i], []map[string]interface{}{e})
		}
		cur = nil
	case single:
		run(data[0], entries)
	case container:
		// Each entry is an instance (the list itself fails the shape
		// check, yang_counts.go).
		for i, e := range entries {
			run(data[i], []map[string]interface{}{e})
		}
	default:
		run(data, entries)
	}
	for _, s := range pending {
		w.afterSawAt(s.node, s.schema)
	}
	if p.null && !p.merges {
		r.nullShape(p, res)
	}
	if len(res.Errors) == 0 && len(res.Warnings) == 0 {
		return
	}
	if acc != nil {
		acc.add(p.resKey, res)
		return
	}
	r.validationResults[p.resKey] = yang.MergeResults(r.validationResults[p.resKey], res)
}

// newAfterSave reports whether e, a finding of the check after the save
// at a place bound to path (the schema node place) whose entries are
// items, is about something no check of the records saw (see above).
func (r *Runtime) newAfterSave(w *yangWrites, e *yang.ValidationError, path string, place uintptr, items []map[string]interface{}, nullHeld map[uintptr]bool) bool {
	holder := e.Holder()
	if holder == nil {
		// About the place's entries (their repeated keys): one entry
		// has none (a level error is about the records' fields, which the
		// findings about them name).
		if len(items) < 2 {
			return false
		}
		return !sawCurrent(w, items, e.UniqueLeaves(), place)
	}
	node := r.canonOf(holder)
	if e.Field == "_" && nullHeld[mapID(node)] {
		return false // the '_' key check reports it (yang_nullkey.go)
	}
	schema := e.NodeID()
	if e.Field == "" {
		return !w.seenAt(node, schema)
	}
	v, ok := node[e.Field]
	if !ok {
		// A leaf the node lacks (a missing key): about the node.
		return !w.seenAt(node, schema)
	}
	if l, ok := v.([]interface{}); ok && e.UniqueLeaves() != nil {
		// A list's entries that repeat a key: seen when one check saw
		// them all, with their keys as they are.
		var entries []map[string]interface{}
		for _, item := range l {
			if m, ok := item.(map[string]interface{}); ok {
				entries = append(entries, m)
			}
		}
		if len(entries) > 0 {
			return !sawCurrent(w, entries, e.UniqueLeaves(), e.ListNodeID())
		}
	}
	return !w.seenField(node, e.Field, schema)
}

// sawCurrent reports whether one check of the records saw every entry,
// as the list's schema node list,
// and, of each, the value each leaf of leaves (paths from an entry: a
// list's key and unique leaves) holds now (#733 review A1): a value
// written after that check (a '_' group changing a key) wasn't compared
// with the other entries'.
func sawCurrent(w *yangWrites, entries []map[string]interface{}, leaves [][]string, list uintptr) bool {
	var jobs map[int]bool
	for _, e := range entries {
		these := map[int]bool{}
		for _, s := range w.seen.at(e) {
			if s.schema == list && (jobs == nil || jobs[s.job]) {
				these[s.job] = true
			}
		}
		if len(these) == 0 {
			return false
		}
		jobs = these
	}
	for _, e := range entries {
		for _, leaf := range leaves {
			node, ok := e, true
			for _, step := range leaf[:len(leaf)-1] {
				if node, ok = node[step].(map[string]interface{}); !ok {
					break
				}
			}
			field := leaf[len(leaf)-1]
			if _, has := node[field]; !ok || !has {
				continue
			}
			wr := w.last(node, field)
			these := map[int]bool{}
			for _, s := range w.seen.at(node) {
				if _, saw := s.m[field]; jobs[s.job] && saw && (wr == nil || wr.seq < s.seq) {
					these[s.job] = true
				}
			}
			if len(these) == 0 {
				return false
			}
			jobs = these
		}
	}
	return true
}

// nullShape adds to res, for a place a path with a null segment merged
// records into, the shape the output has there when the records are not
// directly in it: a '_' key holding a list, where they went (#722).
func (r *Runtime) nullShape(p *afterPlace, res *yang.ValidationResult) {
	m, at := p.self, "the top of the output"
	if m == nil {
		var ok bool
		if m, ok = p.container[p.key].(map[string]interface{}); !ok {
			return
		}
		at = fmt.Sprintf("'%s' in the output", p.where)
	}
	if d, ok := m["_"].(map[string]interface{}); ok && p.self != nil {
		// "_._" at the top: the records went into the dict under '_'
		// (#750 round 3); at the top only a path of '_' segments, this
		// group's, makes it (the leading '_' is noted as making no key).
		if slices.ContainsFunc(slices.Collect(maps.Keys(d)), func(k string) bool { return k != "_" }) {
			res.Warnings = append(res.Warnings, &yang.ValidationError{GroupName: p.group.Name, Path: p.path, Message: fmt.Sprintf(
				"The records of group '%s' are not at %s: the '_' segments of its path put them in a dict under the key '_' there, where the YANG node has no '_'; the output there is %s; change the group's path",
				p.group.Name, at, shapeOf(m))})
		}
		return
	}
	l, ok := m["_"].([]interface{})
	if !ok {
		return
	}
	// The path made the '_' value, and the save put the records in a
	// list there ("system._._"); else they merged into the node, as the
	// path means ("system._*" leaves an empty list).
	_, made := r.yangNull.get(m)
	if (!made && p.self == nil) || !slices.ContainsFunc(l, func(item interface{}) bool {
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
	res.Warnings = append(res.Warnings, &yang.ValidationError{GroupName: p.group.Name, Path: p.path, Message: fmt.Sprintf(
		"The records of group '%s' are not at %s: the '_' segments of its path put them in a list of %d %s under the key '_' there, where the YANG node has no '_'; the output there is %s; change the group's path",
		p.group.Name, at, len(l), plural(len(l), "entry", "entries"), shapeOf(m))})
}

// nullHeldRecords are the dicts under the '_' key a path of '_' segments
// made (at the top, or below a node, "system._._") that hold records: the
// dict itself ("_._"), or the dict entries of its list with a key but '_'
// ("_._._"), in order. With several "_._._" records, TTP nests the
// earlier ones in a list inside it ({"_":[[{"_":{}},{r1}],{r2}]}): those
// are taken too, depth first, so each record is counted where it is
// (#755).
func nullHeldRecords(v interface{}) []map[string]interface{} {
	holds := func(m map[string]interface{}) bool {
		for k := range m {
			if k != "_" {
				return true
			}
		}
		return false
	}
	var out []map[string]interface{}
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			if holds(x) {
				out = append(out, x)
			}
		case []interface{}:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(v)
	return out
}

// lastNullHeld is the last of nullHeldRecords(v), found from the end: the
// dict the record just saved went into, without a walk of every record
// saved before it.
func lastNullHeld(v interface{}) map[string]interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		for k := range x {
			if k != "_" {
				return x
			}
		}
	case []interface{}:
		for i := len(x) - 1; i >= 0; i-- {
			if m := lastNullHeld(x[i]); m != nil {
				return m
			}
		}
	}
	return nil
}

// shapeOf is m as JSON, cut at 200 bytes on a character boundary.
func shapeOf(m map[string]interface{}) string {
	shape, err := json.Marshal(m)
	if err != nil {
		return "?"
	}
	s := string(shape)
	if len(s) > 200 {
		cut := 200
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// nullRepeat is a list (its field) of a dict under a '_' key.
type nullRepeat struct {
	dict  uintptr
	field string
}

// dropNullRepeats drops each records' check's finding of repeated keys
// in a list of a dict under a '_' key whose check after the save
// reported its repeats (nullRepeats): that one counts every entry the
// records merged there, the records' check only its record's, so both
// would tell two counts of one list (#777).
func (r *Runtime) dropNullRepeats(w *yangWrites) {
	if len(w.nullRepeats) == 0 {
		return
	}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		drop := func(e *yang.ValidationError) bool {
			h := e.Holder()
			if e.UniqueLeaves() == nil || h == nil {
				return false
			}
			h = r.canonOf(h)
			if into := w.nullInto[mapID(h)]; into != nil {
				h = into
			}
			kept := w.nullRepeats[nullRepeat{mapID(h), e.Field}]
			return kept != nil && kept != e
		}
		n := len(res.Errors)
		res.Errors = slices.DeleteFunc(res.Errors, drop)
		res.Warnings = slices.DeleteFunc(res.Warnings, drop)
		if n > 0 && len(res.Errors) == 0 {
			res.Valid = true
		}
	}
}

// nameRepeater adds to e, a finding of the check after the save of a
// dict under a '_' key that records merged into, about a list's entries
// that repeat a key or unique values (UniqueLeaves), the group that saved
// the first repeating entry, the one its message names: no records'
// check saw it with the entry it repeats (newAfterSave), as when two
// groups with one path saved them (#777). relocate puts it at the line
// that captured that entry's values. Without source maps, or when no
// record saved the entry, e is left as it is.
func (r *Runtime) nameRepeater(e *yang.ValidationError) {
	if r.smObs == nil {
		return
	}
	rep := e.RepeatedAt()
	if rep == nil {
		rep = e.RepeatedEntry()
	}
	if rep == nil {
		return
	}
	rec := r.smObs.owners.at(r.canonOf(rep))
	if rec == nil {
		return
	}
	if note := "; saved by " + r.groupChainName(rec.group); !strings.HasSuffix(e.Message, note) {
		e.Message += note
	}
}

// groupChainName is govGroupName of g, followed, for a child group, by
// the top group it is under ("group 'mport*' (unbound) of group
// 'system._._'"): two top groups' children may share a name.
func (r *Runtime) groupChainName(g *compiler.CompiledGroup) string {
	name := govGroupName(g)
	if r.compiled == nil || !g.IsNested {
		return name
	}
	var under func(cg *compiler.CompiledGroup) bool
	under = func(cg *compiler.CompiledGroup) bool {
		for _, c := range cg.Groups {
			if c == g || under(c) {
				return true
			}
		}
		return false
	}
	for _, top := range r.compiled.Groups {
		if !top.IsNested && under(top) {
			return name + " of " + govGroupName(top)
		}
	}
	return name
}

// listEntryKeys is, for the entries of a list at p's key (several
// groups' records saved at one entry, #832), the keys p's path took
// there, one per key leaf of the list: put is the keys a plain or a
// literal segment took, put back into the entries that lack them (the
// bound group's records' check judged them, pathVarRecord, PathLits),
// and opaque the key leaves each entry lacks whose key a formatted
// segment made there (madeByFormatted): the key is that segment's text,
// never the leaf's value, so never missing (#812).
func (r *Runtime) listEntryKeys(w *yangWrites, p *afterPlace, entries []map[string]interface{}) (put []ownKeyAt, opaque map[uintptr][]string) {
	keys := r.yangValidator.ListKeys(p.path)
	n := len(keys)
	if n == 0 || len(p.segs) < n {
		return nil, nil
	}
	// The entry is keyed by the path's last segments, one per key leaf,
	// each an own key the plan names or a formatted segment.
	for j := range keys {
		i := len(p.segs) - n + j
		if _, ok := p.kinds[i]; !ok && !opaqueSeg(p.segs[i]) {
			return nil, nil
		}
	}
	gg := &govGroup{cg: p.group, segs: p.segs, raw: p.segs}
	for j, leaf := range keys {
		i := len(p.segs) - n + j
		k := ownKeyAt{field: leaf, key: p.keys[i]}
		if _, ok := p.kinds[i]; ok {
			put = append(put, k)
			continue
		}
		for _, e := range entries {
			if _, has := e[leaf]; has {
				continue
			}
			if !r.madeByFormatted(w, gg, []map[string]interface{}{e}, k, i) {
				continue
			}
			if opaque == nil {
				opaque = map[uintptr][]string{}
			}
			id := mapID(r.canonOf(e))
			opaque[id] = append(opaque[id], leaf)
		}
	}
	return put, opaque
}

// heldElsewhere is, for each of entries that is only a holder (a dict a
// path through their key made: no group saved it as a record and every
// value in it is a dict or a list), the fields another of them holds. A
// record with a value of its own is never one, whether or not it is in
// w.stored (a "**" group's records are not, #832).
func (w *yangWrites) heldElsewhere(r *Runtime, entries []map[string]interface{}) map[uintptr][]string {
	var out map[uintptr][]string
	for i, e := range entries {
		c := r.canonOf(e)
		if wr := w.stored.at(c); wr != nil || !holderOnly(e) {
			continue
		}
		for j, o := range entries {
			if j == i {
				continue
			}
			for f := range o {
				if _, has := e[f]; has {
					continue
				}
				if out == nil {
					out = map[uintptr][]string{}
				}
				out[mapID(c)] = append(out[mapID(c)], f)
			}
		}
	}
	return out
}

// listedSkeletons is, by identity, the dicts a bound path's dynamic
// segment made (dynKeys), which its keys go through (skeleton), that no
// group saved as a record and that are items of a list in v, at any
// depth: a bound path's map of a list's entries
// that records another group saved at the list's key went beside, in a
// list there (#832).
func (w *yangWrites) listedSkeletons(r *Runtime, v interface{}) map[uintptr]bool {
	out := map[uintptr]bool{}
	seen := map[uintptr]bool{}
	var walk func(v interface{}, inList bool)
	walk = func(v interface{}, inList bool) {
		switch x := v.(type) {
		case map[string]interface{}:
			id := mapID(x)
			if _, _, dyn := r.dynKeys(x); inList && dyn && w.skeleton[mapID(r.canonOf(x))] != nil && w.stored.at(r.canonOf(x)) == nil {
				out[mapID(r.canonOf(x))] = true
			}
			if seen[id] {
				return
			}
			seen[id] = true
			for _, c := range x {
				walk(c, false)
			}
		case []interface{}:
			for _, c := range x {
				walk(c, true)
			}
		}
	}
	walk(v, false)
	return out
}

// holderOnly is whether every value of e is a dict or a list: a dict made
// only to hold the levels below it.
func holderOnly(e map[string]interface{}) bool {
	if len(e) == 0 {
		return false
	}
	for _, v := range e {
		switch v.(type) {
		case map[string]interface{}, []interface{}:
		default:
			return false
		}
	}
	return true
}
