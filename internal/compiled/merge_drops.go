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
	// Field is the record's field (the variable's name).
	Field string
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
// field and kept it (a later repeat in the record is dropped-match's). A
// field no match captured (a default, set, let or a macro's value) isn't
// a value from the input and gets none. pathOf is a record's path in the
// results.
func (o *smObserver) resolveMergeDrops(pathOf func(*smRecord) string) map[*smMatch][]MergeDrop {
	if len(o.mergeDrops) == 0 {
		return nil
	}
	out := make(map[*smMatch][]MergeDrop)
	for _, rd := range o.mergeDrops {
		for _, d := range rd.drops {
			var m *smMatch
			for _, cand := range rd.rec.matches {
				if _, ok := cand.vars[d.field]; ok && !containsName(o.dropped[cand], d.field) {
					m = cand
					break
				}
			}
			if m == nil {
				continue
			}
			path := escapePathKey(d.field)
			if p := pathOf(rd.rec); p != "" {
				path = p + "." + path
			}
			out[m] = append(out[m], MergeDrop{Field: d.field, Path: path, Kept: d.kept, Dropped: d.dropped})
		}
	}
	return out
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
