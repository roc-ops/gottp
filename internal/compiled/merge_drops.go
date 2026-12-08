package compiled

import (
	"reflect"
	"sort"

	"github.com/roc-ops/gottp/internal/compiler"
)

// MergeDrop is a captured value a "**" path's merge dropped (#708): the
// record merged into a dict that already held the field with a different
// value, which TTP keeps (save_curelements: result_data.update(E);
// E.update(result_data)). See MatchDetail.MergeDropped.
type MergeDrop struct {
	// Field is the record's field.
	Field string
	// Var is the match's captured variable the dropped value came from:
	// Field, or for a field a group macro renamed (d["bw"] =
	// d.pop("speed")), the variable whose captured value equals it.
	Var string
	// Path is the field's path in the results ("system.mtu"), in
	// MatchMapping.ResultPath's form.
	Path string
	// Kept is the value the dict held, which the output has; Dropped the
	// match's value, which it doesn't. Both are copies taken at the merge.
	Kept, Dropped interface{}
}

// mergeDrop is a field a "**" merge dropped from a record (MergeDrop
// without its path, which is known once the results are built).
type mergeDrop struct {
	field         string
	kept, dropped interface{}
	// dict is the dict the record merged into; a value it holds again at
	// the end of the parse reaches the output after all (nil: unknown).
	dict map[string]interface{}
}

// recordDrops are the fields a "**" merge dropped from one record.
type recordDrops struct {
	rec   *smRecord
	drops []mergeDrop
}

// appendMergeDrops appends to drops each field of data whose value the
// merge into el drops: el holds the field with a different value
// (sameMergeValue). Fields come in name order.
func appendMergeDrops(drops []mergeDrop, el, data map[string]interface{}) []mergeDrop {
	keys := make([]string, 0, len(data))
	for k := range data {
		if _, ok := el[k]; ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !sameMergeValue(el[k], data[k]) {
			drops = append(drops, mergeDrop{field: k, kept: deepCopyValue(el[k]), dropped: deepCopyValue(data[k]), dict: el})
		}
	}
	return drops
}

// MergeOverwrite is a captured value a "_" path's merge replaced (#715):
// another record merged into the dict holding it with dict.update (TTP's
// value_to_list: DATA.update(result)) and set the field to a different
// value. See MatchDetail.MergeOverwritten.
type MergeOverwrite struct {
	// Field is the field of the dict, Var the match's captured variable
	// the lost value came from (Field, or the variable a group macro
	// renamed to Field; see MergeDrop.Var).
	Field string
	Var   string
	// Path is the field's path in the results ("system.mtu"), in
	// MatchMapping.ResultPath's form.
	Path string
	// Lost is the match's record's value, which the output doesn't have;
	// By the value that replaced it; Output the value the dict holds at
	// the end of the parse, which differs from By when another record
	// replaced it again (By when the field is no longer there).
	// All are copies.
	Lost, By, Output interface{}
	// WithLast is set when the merge was a merge_with_last merge (#719):
	// a line of the dict's own group matched again after one of its child
	// groups, and TTP merged that record into the group's last record.
	WithLast bool
}

// mergeNotes is what one save did to a dict already in the results, for
// a source map with detail (saveCurElementsAt).
type mergeNotes struct {
	// drops are the record's fields a "**" merge dropped (#708).
	drops []mergeDrop
	// overwrites are the values a "_" merge replaced with the record's
	// (#715).
	overwrites []overwrite
	// writes are the fields the record put into a dict in the results
	// (merged into one already there, or stored as itself), with their
	// values, so a later overwrite finds whose value it replaced.
	writes []dictWrite
	// untracked are the dicts the save changed in a way that isn't
	// followed field by field (a group macro's result that pairsMap can't
	// read): who wrote their fields is no longer known.
	untracked []map[string]interface{}
	// turned are the fields of dicts in the results the save gave a new
	// value without merging into it: a key the path added, a list it
	// appended to, a value it turned into a list.
	turned []dictField
	// keysOnly is set when only the fields written are wanted (the check
	// after the save, yang_aftersave.go), not what a source map with
	// detail notes: no drops, overwrites or copies of the values.
	keysOnly bool
}

// dictField is a field of a dict in the results.
type dictField struct {
	dict map[string]interface{}
	key  string
}

// turn notes that the save gave field key of dict a new value.
func (n *mergeNotes) turn(dict map[string]interface{}, key string) {
	if n != nil {
		n.turned = append(n.turned, dictField{dict: dict, key: key})
	}
}

// overwrite is a value of dict a "_" merge replaced with a different one.
type overwrite struct {
	dict     map[string]interface{}
	field    string
	lost, by interface{}
	// withLast: a merge_with_last record replaced it (#719).
	withLast bool
}

// dictWrite is the fields a save put into dict, with copies of their
// values.
type dictWrite struct {
	dict map[string]interface{}
	vals map[string]interface{}
}

// wrote notes the fields of data a merge into el sets: all of them, or
// with all false (a "**" merge, which keeps el's values), those el doesn't
// hold yet. Call it before the merge. For a record stored as itself, el
// is data.
func (n *mergeNotes) wrote(el, data map[string]interface{}, all bool) {
	vals := make(map[string]interface{}, len(data))
	for k, v := range data {
		if _, ok := el[k]; all || !ok {
			if n.keysOnly {
				vals[k] = nil
			} else {
				vals[k] = deepCopyValue(v)
			}
		}
	}
	if len(vals) > 0 {
		n.writes = append(n.writes, dictWrite{dict: el, vals: vals})
	}
}

// mergedWithLast notes the fields a merge_with_last record (data) sets
// in target, the dict it merges into (mergeRecursively: a dict value
// merges into a non-empty dict target holds, field by field; any other
// value replaces target's). The record is rebuilt on target's values, so
// a field it carries over unchanged keeps its writer: the record didn't
// write it (#719). Call it before the merge.
func (n *mergeNotes) mergedWithLast(target, data map[string]interface{}) {
	vals := make(map[string]interface{}, len(data))
	for k, v := range data {
		if dm, ok := v.(map[string]interface{}); ok {
			if em, ok := target[k].(map[string]interface{}); ok && len(em) > 0 {
				if mapID(em) != mapID(dm) {
					n.mergedWithLast(em, dm)
				}
				continue
			}
		}
		if old, ok := target[k]; ok && sameCarried(old, v) {
			continue
		}
		if n.keysOnly {
			vals[k] = nil
			continue
		}
		vals[k] = deepCopyValue(v)
	}
	if len(vals) > 0 {
		n.writes = append(n.writes, dictWrite{dict: target, vals: vals})
	}
}

// withLastOverwrites appends to n.overwrites each field of target whose
// value the merge_with_last record data (rec's) replaces with a different
// one (#719). Only a field the record's own lines may have set counts: one
// a match of rec captured, or one whose new value is a value a match of
// rec captured (a macro that renamed it). A field whose value changed only
// because the group's functions ran again on the value carried over from
// target (a macro appending to it, say) lost nothing to another line. A
// dict value, which merges into target's dict field by field, is not
// followed. Fields come in name order. Call it before the merge.
func (o *smObserver) withLastOverwrites(n *mergeNotes, rec *smRecord, target, data map[string]interface{}) {
	keys := make([]string, 0, len(data))
	for k, v := range data {
		old, ok := target[k]
		if !ok || sameCarried(old, v) {
			continue
		}
		if _, isMap := v.(map[string]interface{}); isMap {
			if em, ok := old.(map[string]interface{}); ok && len(em) > 0 {
				continue
			}
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return
	}
	sort.Strings(keys)
	for _, k := range keys {
		if o.capturedBy(rec, k, data[k]) {
			n.overwrites = append(n.overwrites, overwrite{dict: target, field: k, lost: deepCopyValue(target[k]), by: deepCopyValue(data[k]), withLast: true})
		}
	}
}

// capturedBy reports whether a match of rec captured field, or captured
// v under any name (values the record kept, not those it dropped).
func (o *smObserver) capturedBy(rec *smRecord, field string, v interface{}) bool {
	for _, m := range rec.matches {
		for name, x := range m.values {
			if containsName(o.dropped[m], name) {
				continue
			}
			if name == field || sameMergeValue(x, v) {
				return true
			}
		}
	}
	return false
}

// sameCarried is sameMergeValue for a value a merge_with_last record may
// carry over from its target: the record is rebuilt on target's values,
// so a carried list or dict is the very one target holds, and is equal
// without walking it (a child group's list grows with every record).
func sameCarried(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		if y, ok := b.(map[string]interface{}); ok && mapID(x) == mapID(y) {
			return true
		}
	case []interface{}:
		if y, ok := b.([]interface{}); ok && len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0]) {
			return true
		}
	}
	return sameMergeValue(a, b)
}

// heldInDict reports whether d holds v under any field, at any depth
// (holdsValue).
func heldInDict(d map[string]interface{}, v interface{}) bool {
	for _, x := range d {
		if holdsValue(x, v) {
			return true
		}
	}
	return false
}

// heldInOutput reports whether dict, at the end of the parse, holds v at
// any depth under one of the fields rec saved (rec.vals) other than field:
// a copy rec's macro made that is still in the output. Only rec's fields
// are searched, so the cost is the record's size, not the results'.
func heldInOutput(rec *smRecord, dict map[string]interface{}, field string, v interface{}) bool {
	for k := range rec.vals {
		if k == field {
			continue
		}
		if x, ok := dict[k]; ok && holdsValue(x, v) {
			return true
		}
	}
	return false
}

// holdsValue reports whether x is v (sameMergeValue) or holds it in a
// nested dict or list, at any depth: a macro may copy a value into a
// nested structure (d["meta"] = {"orig": d["desc"]}), where the output
// still has it (#730 review).
func holdsValue(x, v interface{}) bool {
	if sameMergeValue(x, v) {
		return true
	}
	switch t := x.(type) {
	case map[string]interface{}:
		for _, y := range t {
			if holdsValue(y, v) {
				return true
			}
		}
	case []interface{}:
		for _, y := range t {
			if holdsValue(y, v) {
				return true
			}
		}
	}
	return false
}

// pairsMap is the dict a dict.update with v (a group macro's result that
// is not a dict, such as a list of pairs) applies, the last pair winning
// for a key given twice; ok is false when it can't be read without the
// key order table (a pair given as a dict), or the update fails.
func pairsMap(v interface{}) (map[string]interface{}, bool) {
	m := make(map[string]interface{})
	if err := pyUpdate(m, v, nil); err != nil {
		return nil, false
	}
	return m, true
}

// appendOverwrites appends to ows each field of el whose value the merge
// of data into it (dict.update) replaces with a different one
// (sameMergeValue). Fields come in name order. Call it before the merge.
func appendOverwrites(ows []overwrite, el, data map[string]interface{}) []overwrite {
	keys := make([]string, 0, len(data))
	for k := range data {
		if _, ok := el[k]; ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !sameMergeValue(el[k], data[k]) {
			ows = append(ows, overwrite{dict: el, field: k, lost: deepCopyValue(el[k]), by: deepCopyValue(data[k])})
		}
	}
	return ows
}

// fieldWriter is the record that last wrote a field of a dict in the
// results, and a copy of the value it wrote.
type fieldWriter struct {
	rec *smRecord
	val interface{}
}

// recordOverwrite is a value a "_" merge replaced: src's, the record that
// put it into the dict.
type recordOverwrite struct {
	src *smRecord
	ow  overwrite
}

// noteMerge records, for a source map with detail, what saving rec did to
// the dicts in the results (mergeNotes): the fields a "**" merge dropped
// from it, the values of other records its "_" merge replaced, and the
// fields it wrote. A replaced value is tied to the record that last wrote
// the field into the dict (stored as it, or merged into it), only when
// that record wrote the value replaced: a value whose writer isn't known
// (a dict changed in a way that isn't followed, see untracked, or one
// copied by a macro) is not tied to any record, so never to a line whose
// value differs (#718 review B1).
func (o *smObserver) noteMerge(rec *smRecord, n *mergeNotes) {
	if len(n.drops) > 0 {
		o.mergeDrops = append(o.mergeDrops, recordDrops{rec: rec, drops: n.drops})
	}
	for _, ow := range n.overwrites {
		w, ok := o.writers.at(ow.dict)[ow.field]
		if ok && w.rec != nil && w.rec != rec && sameMergeValue(w.val, ow.lost) {
			o.overwrites = append(o.overwrites, recordOverwrite{src: w.rec, ow: ow})
		}
	}
	for _, d := range n.untracked {
		o.writers.del(d)
	}
	o.noteWrites(rec, n.writes)
}

// noteWrites records rec as the writer of the fields in writes.
func (o *smObserver) noteWrites(rec *smRecord, writes []dictWrite) {
	for _, w := range writes {
		by := o.writers.at(w.dict)
		if by == nil {
			by = make(map[string]fieldWriter, len(w.vals))
			o.writers.set(w.dict, by)
		}
		for f, v := range w.vals {
			by[f] = fieldWriter{rec: rec, val: v}
		}
	}
}

// resolveOverwrites gives each value a "_" merge replaced the match of the
// record that wrote it which captured it (dropSource: by name, or by the
// value for a field a group macro only renamed). A value no match
// captured, and one the dict holds again at the end of the parse (another
// record set the field back to it), gets none. dictPath is a dict's
// path in the results of rec's input, ok false when it isn't found there;
// pathOf a record's path, used then.
func (o *smObserver) resolveOverwrites(pathOf func(*smRecord) string, dictPath func(rec *smRecord, dict map[string]interface{}) (string, bool)) map[*smMatch][]MergeOverwrite {
	if len(o.overwrites) == 0 {
		return nil
	}
	out := make(map[*smMatch][]MergeOverwrite)
	// A dict a later merge took out of the results (a top-level "_"
	// record replacing the key that held it) is still judged by what it
	// holds: losing the whole dict isn't a replaced value, and isn't
	// reported here (Python TTP reports nothing there either).
	for _, ro := range o.overwrites {
		ow := ro.ow
		output, ok := ow.dict[ow.field]
		if ok && sameMergeValue(output, ow.lost) {
			continue
		}
		if macroLike(ro.src.group) && heldInOutput(ro.src, ow.dict, ow.field, ow.lost) {
			// The writer's macro copied the value into another of its
			// fields, perhaps nested (d["meta"] = {"orig": d["speed"]}),
			// and the dict still holds it there: the line's value is in
			// the output (#730 review).
			continue
		}
		if ow.withLast && groupMayChange(ro.src.group) && heldInDict(ow.dict, ow.lost) {
			// The group's functions ran again on the merged record and
			// may have moved the value to another field (a macro swapping
			// two): the output may hold the line's value there. Silence
			// over a wrong line.
			continue
		}
		if !ok {
			output = ow.by
		}
		m, v := o.dropSource(ro.src, mergeDrop{field: ow.field, dropped: ow.lost})
		if m == nil {
			continue
		}
		p, found := dictPath(ro.src, ow.dict)
		if !found {
			p = pathOf(ro.src)
		}
		path := escapePathKey(ow.field)
		if p != "" {
			path = p + "." + path
		}
		out[m] = append(out[m], MergeOverwrite{Field: ow.field, Var: v, Path: path, Lost: ow.lost, By: ow.by, Output: deepCopyValue(output), WithLast: ow.withLast})
	}
	return out
}

// resolveMergeDrops gives each dropped field the match of its record that
// captured the value the merge dropped: the first one that captured the
// field and kept it (a later repeat in the record is dropped-match's).
// dropSource finds it: by name with the very value, else (in a group that
// may change values, groupMayChange) the same value captured under
// another name, else by name where the group may have changed the value.
// A value no match can be tied to that way (a default, set or let value,
// or one a macro renamed and changed) gets none, and so does a value the
// dict holds at the end of the parse anyway. pathOf is a record's path in the results.
func (o *smObserver) resolveMergeDrops(pathOf func(*smRecord) string) map[*smMatch][]MergeDrop {
	if len(o.mergeDrops) == 0 {
		return nil
	}
	out := make(map[*smMatch][]MergeDrop)
	for _, rd := range o.mergeDrops {
		for _, d := range rd.drops {
			if out, ok := d.dict[d.field]; ok && sameMergeValue(out, d.dropped) {
				// A later merge set the field to the dropped value: the
				// output has it (#718 review N2).
				continue
			}
			m, v := o.dropSource(rd.rec, d)
			if m == nil {
				continue
			}
			path := escapePathKey(d.field)
			if p := pathOf(rd.rec); p != "" {
				path = p + "." + path
			}
			out[m] = append(out[m], MergeDrop{Field: d.field, Var: v, Path: path, Kept: d.kept, Dropped: d.dropped})
		}
	}
	return out
}

// dropSource is the match of rec that captured d's dropped value, and the
// variable it captured it as (resolveMergeDrops, resolveOverwrites); nil
// when there is none. In order:
//  1. a match that captured the field by name with the very value;
//  2. in a group that may change values (groupMayChange), a match that
//     captured the very value under another name the record doesn't hold
//     it under (a macro that renamed or swapped fields; renameSource);
//  3. a match that captured the field by name whose value the group, or
//     the line's join, may have changed (mayChange), unless the group runs
//     a macro and the record holds the value under another field too: the
//     value is in the output there, and the field's own line lost its
//     value to the macro, not the merge.
//
// So a line whose value differs is not named for a value that came from
// elsewhere (set, let), and a line whose value is in the output is not
// named for a copy of it (#718 review).
func (o *smObserver) dropSource(rec *smRecord, d mergeDrop) (*smMatch, string) {
	// First a match that captured the field with the very value.
	for _, cand := range rec.matches {
		if _, ok := cand.vars[d.field]; ok && !containsName(o.dropped[cand], d.field) {
			if v, ok := cand.values[d.field]; ok && sameMergeValue(v, d.dropped) {
				return cand, d.field
			}
		}
	}
	// Then, where the group may have moved values between fields (a
	// macro that renamed or swapped them), a match that captured the
	// very value under another name; then one that captured the field by
	// name, whose value the group, or its line's join, may have changed.
	if m, name := o.renameSource(rec, d); m != nil {
		return m, name
	}
	if macroLike(rec.group) && heldElsewhere(rec, d.field, d.dropped) {
		return nil, ""
	}
	for _, cand := range rec.matches {
		if _, ok := cand.vars[d.field]; ok && !containsName(o.dropped[cand], d.field) && mayChange(cand) {
			return cand, d.field
		}
	}
	return nil, ""
}

// noteVals keeps a copy of data, the record as it is saved, in rec.vals
// when rec's group may change its values (groupMayChange); a group
// macro's list of pairs is kept as the dict it applies.
func (rec *smRecord) noteVals(data interface{}) {
	if !groupMayChange(rec.group) {
		return
	}
	m, ok := data.(map[string]interface{})
	if !ok {
		if m, ok = pairsMap(data); !ok {
			return
		}
	}
	if c, ok := deepCopyValue(m).(map[string]interface{}); ok {
		rec.vals = c
	}
}

// heldElsewhere reports whether rec's saved values (vals) hold v under a
// field other than field, at any depth (holdsValue).
func heldElsewhere(rec *smRecord, field string, v interface{}) bool {
	for k, x := range rec.vals {
		if k != field && holdsValue(x, v) {
			return true
		}
	}
	return false
}

// macroLike reports whether g runs code that may move values between
// fields: a macro, or functions= or chain= (which may call one).
func macroLike(g *compiler.CompiledGroup) bool {
	return g != nil && (g.Macro != "" || g.Functions != "" || g.Chain != "")
}

// renameSource is dropSource's match that captured d's value under another
// name than d's field, in a group that may move values between fields
// (groupMayChange): the first such variable in match order, then name
// order, as aliasMacroRenames ties a renamed field. A variable the record
// still holds that value under is skipped: that line's value is accounted
// for there (a field with an equal value, or a copy), not lost.
func (o *smObserver) renameSource(rec *smRecord, d mergeDrop) (*smMatch, string) {
	if !groupMayChange(rec.group) {
		return nil, ""
	}
	for _, cand := range rec.matches {
		names := make([]string, 0, len(cand.vars))
		for name := range cand.vars {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if name == d.field || containsName(o.dropped[cand], name) {
				continue
			}
			if x, ok := rec.vals[name]; ok && sameMergeValue(x, d.dropped) {
				continue
			}
			if v, ok := cand.values[name]; ok && sameMergeValue(v, d.dropped) {
				return cand, name
			}
		}
	}
	return nil, ""
}

// mayChange reports whether the record's value of a variable match m
// captured may differ from m's own value legitimately: m's group may
// change values (groupMayChange), or m's line joins its value with
// others' (joinmatches, _line_).
func mayChange(m *smMatch) bool {
	if groupMayChange(m.group) {
		return true
	}
	return m.group != nil && m.patternIdx < len(m.group.Patterns) && m.group.Profile().Pattern(m.patternIdx).Action == compiler.ActionJoin
}

// valueChangingGroupAttrs are the group function attributes that may
// change a record's values or move them between fields.
var valueChangingGroupAttrs = []string{"to_int", "to_ip", "sformat", "set", "expand", "items2dict", "lookup", "validate"}

// groupMayChange reports whether g's record values may differ from what
// its lines captured: g has a macro, functions= or chain=, or a group
// function attribute that changes values (valueChangingGroupAttrs).
func groupMayChange(g *compiler.CompiledGroup) bool {
	if g == nil {
		return false
	}
	if g.Macro != "" || g.Functions != "" || g.Chain != "" {
		return true
	}
	for _, a := range valueChangingGroupAttrs {
		if _, ok := g.Attributes[a]; ok {
			return true
		}
	}
	return false
}

func containsName(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// sameMergeValue reports whether a and b are the same value, of the same type:
// what the output would hold is the same whichever is kept. Go's integer
// kinds are one type (Python's int); a float and an int, a bool and an
// int, or a string and a number differ, as their JSON does ("5" and 5),
// though Python's 5 == 5.0 and 1 == True hold.
func sameMergeValue(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !sameMergeValue(v, w) {
				return false
			}
		}
		return true
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameMergeValue(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	if ai, ok := intValue(a); ok {
		bi, ok := intValue(b)
		return ok && ai == bi
	}
	if _, ok := intValue(b); ok {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// intValue is v as an int64 when v is a Go integer.
func intValue(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	}
	return 0, false
}
