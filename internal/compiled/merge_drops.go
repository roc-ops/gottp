package compiled

import (
	"reflect"
	"sort"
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
			drops = append(drops, mergeDrop{field: k, kept: deepCopyValue(el[k]), dropped: deepCopyValue(data[k])})
		}
	}
	return drops
}

// MergeOverwrite is a captured value a "_" path's merge replaced (#715): a
// later record merged into the dict holding it with dict.update (TTP's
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
	// the end of the parse, which differs from By when a still later
	// record replaced it again (By when the field is no longer there).
	// All are copies.
	Lost, By, Output interface{}
}

// mergeNotes is what one save did to a dict already in the results, for
// a source map with detail (saveCurElementsAt).
type mergeNotes struct {
	// drops are the record's fields a "**" merge dropped (#708).
	drops []mergeDrop
	// overwrites are the values a "_" merge replaced with the record's
	// (#715).
	overwrites []overwrite
	// writes are the fields the record put into a dict that was already
	// in the results, so a later overwrite finds whose value it replaced.
	writes []dictWrite
}

// overwrite is a value of dict a "_" merge replaced with a different one.
type overwrite struct {
	dict     map[string]interface{}
	field    string
	lost, by interface{}
}

// dictWrite is the fields a save put into dict.
type dictWrite struct {
	dict   map[string]interface{}
	fields []string
}

// wrote notes the fields of data a merge into el sets: all of them, or
// with all false (a "**" merge, which keeps el's values), those el doesn't
// hold yet. Call it before the merge.
func (n *mergeNotes) wrote(el, data map[string]interface{}, all bool) {
	fields := make([]string, 0, len(data))
	for k := range data {
		if _, ok := el[k]; all || !ok {
			fields = append(fields, k)
		}
	}
	if len(fields) > 0 {
		n.writes = append(n.writes, dictWrite{dict: el, fields: fields})
	}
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

// recordOverwrite is a value a "_" merge replaced: src's, the record that
// put it into the dict.
type recordOverwrite struct {
	src *smRecord
	ow  overwrite
}

// noteMerge records, for a source map with detail, what saving rec did to
// the dicts in the results (mergeNotes): the fields a "**" merge dropped
// from it, the values of earlier records its "_" merge replaced (each
// tied to the record that wrote it: the last one that merged the field
// into the dict, else the record stored as the dict), and the fields it
// wrote.
func (o *smObserver) noteMerge(rec *smRecord, n *mergeNotes) {
	if len(n.drops) > 0 {
		o.mergeDrops = append(o.mergeDrops, recordDrops{rec: rec, drops: n.drops})
	}
	for _, ow := range n.overwrites {
		src := o.writers.at(ow.dict)[ow.field]
		if src == nil {
			src = o.owners.at(ow.dict)
		}
		if src != nil && src != rec {
			o.overwrites = append(o.overwrites, recordOverwrite{src: src, ow: ow})
		}
	}
	for _, w := range n.writes {
		by := o.writers.at(w.dict)
		if by == nil {
			by = make(map[string]*smRecord, len(w.fields))
			o.writers.set(w.dict, by)
		}
		for _, f := range w.fields {
			by[f] = rec
		}
	}
}

// resolveOverwrites gives each value a "_" merge replaced the match of the
// record that wrote it which captured it (dropSource: by name, or by the
// value for a field a group macro only renamed). A value no match
// captured, and one the dict holds again at the end of the parse (a still
// later record set the field back to it), gets none. dictPath is a dict's
// path in the results of rec's input, ok false when it isn't found there;
// pathOf a record's path, used then.
func (o *smObserver) resolveOverwrites(pathOf func(*smRecord) string, dictPath func(rec *smRecord, dict map[string]interface{}) (string, bool)) map[*smMatch][]MergeOverwrite {
	if len(o.overwrites) == 0 {
		return nil
	}
	out := make(map[*smMatch][]MergeOverwrite)
	for _, ro := range o.overwrites {
		ow := ro.ow
		output, ok := ow.dict[ow.field]
		if ok && sameMergeValue(output, ow.lost) {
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
		out[m] = append(out[m], MergeOverwrite{Field: ow.field, Var: v, Path: path, Lost: ow.lost, By: ow.by, Output: deepCopyValue(output)})
	}
	return out
}

// resolveMergeDrops gives each dropped field the match of its record that
// captured the value the merge dropped: the first one that captured the
// field and kept it (a later repeat in the record is dropped-match's).
// For a field no match captured by name, in a group with a macro, it is
// the first captured variable (in match order, then name order) whose
// value equals the dropped one, as aliasMacroRenames ties a renamed field
// (d["bw"] = d.pop("speed")). A field no match captured otherwise (a
// default, set or let value, or one a macro renamed and changed) can't be
// tied to a line and gets none. pathOf is a record's path in the results.
func (o *smObserver) resolveMergeDrops(pathOf func(*smRecord) string) map[*smMatch][]MergeDrop {
	if len(o.mergeDrops) == 0 {
		return nil
	}
	out := make(map[*smMatch][]MergeDrop)
	for _, rd := range o.mergeDrops {
		for _, d := range rd.drops {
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
// variable it captured it as (resolveMergeDrops); nil when there is none.
func (o *smObserver) dropSource(rec *smRecord, d mergeDrop) (*smMatch, string) {
	for _, cand := range rec.matches {
		if _, ok := cand.vars[d.field]; ok && !containsName(o.dropped[cand], d.field) {
			return cand, d.field
		}
	}
	if rec.group == nil || rec.group.Macro == "" {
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
			if v, ok := cand.values[name]; ok && sameMergeValue(v, d.dropped) {
				return cand, name
			}
		}
	}
	return nil, ""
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
