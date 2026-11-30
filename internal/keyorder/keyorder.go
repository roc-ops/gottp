// Package keyorder records the key order of the dicts of gottp's results:
// the order Python TTP's dicts have their keys in, which is the order the
// keys were added (#414).
//
// gottp's results are Go maps, which keep no order. A Table is a side
// table, keyed by a map's identity, that holds a map's keys in TTP's order.
// The parse fills it as it builds the results (each record's keys as TTP's
// _results_class adds them, a path's keys as dict_by_path adds them, and so
// on), and whatever prints or walks a dict reads it with Keys: the jinja2,
// table, csv, tabulate and excel formatters, Python's str() of the results,
// the syslog returner, macros, validate_yangson.
//
// Keys of a map the table doesn't know, and keys added to a map after its
// order was recorded, come after the recorded ones, sorted; a recorded key
// the map no longer has is skipped. So a map the parse never recorded walks
// sorted, as all of them did before #414.
//
// A Table keeps every map it records alive, so that a map's identity isn't
// reused while the table may be asked for it. It is not safe for
// concurrent writes: one parse fills it; reads may run concurrently once it
// is filled. A nil *Table records nothing and gives every map's keys
// sorted.
package keyorder

import (
	"reflect"
	"slices"
	"sort"
)

// KeysFunc gives a map's keys in order; nil means sorted order (Sorted).
type KeysFunc func(m map[string]interface{}) []string

// Table is the key order of the maps of one parse's results.
type Table struct {
	maps map[uintptr]entry
	// parents hold the order of maps this table doesn't: a compiled
	// template's variables and lookups, which every parse of it reads and
	// none changes.
	parents []*Table
}

type entry struct {
	m map[string]interface{} // keeps the map alive, so its identity isn't reused
	// keys are m's keys in order. They may be shared with other entries
	// (Set), and are copied before they change (owned).
	keys  []string
	owned bool
}

// New returns an empty table.
func New() *Table {
	return &Table{maps: make(map[uintptr]entry)}
}

// AddParent makes t read the order of a map it doesn't hold from parent,
// which must not change afterwards.
func (t *Table) AddParent(parent *Table) {
	if t == nil || parent == nil || parent == t || slices.Contains(t.parents, parent) {
		return
	}
	t.parents = append(t.parents, parent)
}

// SetParents replaces t's parents (AddParent) with parents.
func (t *Table) SetParents(parents ...*Table) {
	if t == nil {
		return
	}
	t.parents = t.parents[:0:0]
	for _, p := range parents {
		t.AddParent(p)
	}
}

// get returns m's entry, from t or a parent.
func (t *Table) get(m map[string]interface{}) (entry, bool) {
	i := id(m)
	if e, ok := t.maps[i]; ok {
		return e, true
	}
	for _, p := range t.parents {
		if e, ok := p.maps[i]; ok {
			return e, true
		}
	}
	return entry{}, false
}

func id(m map[string]interface{}) uintptr {
	return reflect.ValueOf(m).Pointer()
}

// Len is the number of maps the table holds.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	return len(t.maps)
}

// Set records keys as m's key order. keys is kept and may be shared with
// other maps: the caller must not change it afterwards.
func (t *Table) Set(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	t.maps[id(m)] = entry{m: m, keys: keys}
}

// SetCopy records a copy of keys as m's key order.
func (t *Table) SetCopy(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	t.maps[id(m)] = entry{m: m, keys: slices.Clone(keys), owned: true}
}

// Has reports whether the table holds m's order.
func (t *Table) Has(m map[string]interface{}) bool {
	if t == nil || m == nil {
		return false
	}
	_, ok := t.get(m)
	return ok
}

// Recorded returns the keys recorded for m, as they were recorded (they
// may name keys m no longer has, and miss keys it has), or nil. The
// result must not be changed.
func (t *Table) Recorded(m map[string]interface{}) []string {
	if t == nil || m == nil {
		return nil
	}
	e, _ := t.get(m)
	return e.keys
}

// Add records that the key k is added to m, before m holds it: a new key
// goes last. If m holds k already, nothing changes. A map the table
// doesn't know is recorded first with its keys sorted (or its parent's
// order).
func (t *Table) Add(m map[string]interface{}, k string) {
	if t == nil || m == nil {
		return
	}
	if _, ok := m[k]; ok {
		return
	}
	i := id(m)
	e, ok := t.maps[i]
	if !ok {
		if pe, inParent := t.get(m); inParent {
			e = entry{m: m, keys: slices.Clone(ordered(pe.keys, m)), owned: true}
		} else {
			e = entry{m: m, keys: Sorted(m), owned: true}
		}
	} else if !e.owned {
		e.keys, e.owned = slices.Clone(e.keys), true
	}
	// The recorded keys may name keys m no longer has, or miss keys it
	// gained: Keys reads them against m. So adding is O(1).
	e.keys = append(e.keys, k)
	t.maps[i] = e
}

// Update records Python's dst.update(src) of the map src into dst, before
// dst holds src's keys: src's keys dst lacks go last, in src's order.
func (t *Table) Update(dst, src map[string]interface{}) {
	if t == nil || dst == nil || len(src) == 0 {
		return
	}
	t.AddKeys(dst, t.Keys(src))
}

// AddKeys records keys added to m in order, before m holds them (Add for
// each); keys must not repeat.
func (t *Table) AddKeys(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	for _, k := range keys {
		t.Add(m, k)
	}
}

// Settle records m's keys as they are now ordered (Keys): keys m gained
// since its order was recorded go after the recorded ones, sorted, and
// keys added later go after them.
func (t *Table) Settle(m map[string]interface{}) {
	if t == nil || m == nil {
		return
	}
	i := id(m)
	e, ok := t.maps[i]
	if !ok {
		if pe, inParent := t.get(m); inParent {
			t.maps[i] = entry{m: m, keys: slices.Clone(ordered(pe.keys, m)), owned: true}
			return
		}
		t.maps[i] = entry{m: m, keys: Sorted(m), owned: true}
		return
	}
	keys := ordered(e.keys, m)
	if len(keys) > 0 && len(e.keys) > 0 && &keys[0] == &e.keys[0] {
		return
	}
	t.maps[i] = entry{m: m, keys: keys, owned: true}
}

// Carry records the order of dst, a map made from src (a copy, or what a
// function returned for it): src's keys dst holds, in src's order, then
// dst's others, sorted. A dst that is src, or whose order t already
// holds (its maker recorded it), is Settle.
func (t *Table) Carry(dst, src map[string]interface{}) {
	if t == nil || dst == nil {
		return
	}
	if _, own := t.maps[id(dst)]; own || src == nil || id(dst) == id(src) {
		// dst's order was recorded as it was made.
		t.Settle(dst)
		return
	}
	if e, ok := t.get(src); ok {
		keys := ordered(e.keys, dst)
		shared := len(keys) > 0 && len(e.keys) > 0 && &keys[0] == &e.keys[0]
		t.maps[id(dst)] = entry{m: dst, keys: keys, owned: !shared}
		return
	}
	t.maps[id(dst)] = entry{m: dst, keys: Sorted(dst), owned: true}
}

// Copy records m's order as that of its copy c (dict.copy()).
func (t *Table) Copy(c, m map[string]interface{}) {
	if t == nil || c == nil {
		return
	}
	if e, ok := t.get(m); ok {
		t.maps[id(c)] = entry{m: c, keys: e.keys}
	}
}

// CarryDeep records, for each map in dst, a deep copy of src (lists and
// dicts copied, as DeepCopyValue copies them), the order of the map at the
// same place in src.
func (t *Table) CarryDeep(dst, src interface{}) {
	if t == nil {
		return
	}
	t.carryDeep(dst, src, 0)
}

func (t *Table) carryDeep(dst, src interface{}, depth int) {
	if depth > 1000 {
		return
	}
	switch d := dst.(type) {
	case map[string]interface{}:
		s, ok := src.(map[string]interface{})
		if !ok {
			return
		}
		if len(d) > 1 {
			if e, ok := t.get(s); ok {
				keys := ordered(e.keys, d)
				shared := len(keys) > 0 && len(e.keys) > 0 && &keys[0] == &e.keys[0]
				t.maps[id(d)] = entry{m: d, keys: keys, owned: !shared}
			}
		}
		for k, v := range d {
			switch v.(type) {
			case map[string]interface{}, []interface{}:
				t.carryDeep(v, s[k], depth+1)
			}
		}
	case []interface{}:
		s, ok := src.([]interface{})
		if !ok {
			return
		}
		for i := 0; i < len(d) && i < len(s); i++ {
			switch d[i].(type) {
			case map[string]interface{}, []interface{}:
				t.carryDeep(d[i], s[i], depth+1)
			}
		}
	}
}

// Forget drops m's record.
func (t *Table) Forget(m map[string]interface{}) {
	if t == nil || m == nil {
		return
	}
	delete(t.maps, id(m))
}

// ForgetAll drops the records of the maps in v (a result), at any depth,
// but those of keep's maps and the maps inside them (keep nil keeps none).
func (t *Table) ForgetAll(v interface{}, keep func(map[string]interface{}) bool) {
	if t == nil || len(t.maps) == 0 {
		return
	}
	var walk func(v interface{}, depth int)
	walk = func(v interface{}, depth int) {
		if depth > 1000 {
			return
		}
		switch x := v.(type) {
		case map[string]interface{}:
			if keep != nil && keep(x) {
				return
			}
			delete(t.maps, id(x))
			for _, item := range x {
				walk(item, depth+1)
			}
		case []interface{}:
			for _, item := range x {
				walk(item, depth+1)
			}
		}
	}
	walk(v, 0)
}

// Keys returns m's keys in order: the recorded keys m holds, in their
// order, then m's other keys, sorted. The result must not be changed.
func (t *Table) Keys(m map[string]interface{}) []string {
	if t == nil || m == nil {
		return Sorted(m)
	}
	e, ok := t.get(m)
	if !ok {
		return Sorted(m)
	}
	return ordered(e.keys, m)
}

// Func is t.Keys as a KeysFunc; nil for a nil table.
func (t *Table) Func() KeysFunc {
	if t == nil {
		return nil
	}
	return t.Keys
}

// ordered is m's keys: those of keys m holds, in their order, then m's
// others, sorted. It returns keys itself when it holds exactly m's keys.
func ordered(keys []string, m map[string]interface{}) []string {
	n := 0
	for _, k := range keys {
		if _, ok := m[k]; ok {
			n++
		}
	}
	if n == len(keys) && n == len(m) {
		return keys
	}
	out := make([]string, 0, len(m))
	seen := make(map[string]bool, n)
	for _, k := range keys {
		if _, ok := m[k]; ok && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	if len(out) < len(m) {
		start := len(out)
		for k := range m {
			if !seen[k] {
				out = append(out, k)
			}
		}
		sort.Strings(out[start:])
	}
	return out
}

// Ordered returns m's keys: those of keys m holds, in keys's order, then
// m's others, sorted. It may return keys itself.
func Ordered(keys []string, m map[string]interface{}) []string {
	return ordered(keys, m)
}

// Sorted returns m's keys, sorted.
func Sorted(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Of returns m's keys in f's order, or sorted when f is nil.
func Of(f KeysFunc, m map[string]interface{}) []string {
	if f == nil {
		return Sorted(m)
	}
	return f(m)
}
