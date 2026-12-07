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

// noteMergeDrops records the fields a "**" merge dropped from rec, for a
// source map with detail.
func (o *smObserver) noteMergeDrops(rec *smRecord, drops []mergeDrop) {
	o.mergeDrops = append(o.mergeDrops, recordDrops{rec: rec, drops: drops})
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
