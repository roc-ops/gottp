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
// reused while the table may be asked for it. A parse records through a
// session (Session): a handle on the same table that logs the maps it
// records first, so that the parse can drop those that left its results
// (Sweep) — a macro's input dict it replaced, a dropped record, a record a
// stream already emitted — and the table holds only what is reachable. A
// Table is safe for concurrent use: several parses may record into one.
// A nil *Table records nothing and gives every map's keys sorted.
package keyorder

import (
	"reflect"
	"slices"
	"sort"
	"sync"
)

// KeysFunc gives a map's keys in order; nil means sorted order (Sorted).
type KeysFunc func(m map[string]interface{}) []string

// Table is the key order of the maps of one parse's results (or of
// several parses' that share it). A Table value is a handle on a store;
// the handles Session returns share their table's store.
type Table struct {
	s *store
	// log, for a session (Session), holds the maps this handle recorded
	// that the store didn't hold, for Sweep; nil for a table.
	log *[]map[string]interface{}
}

// store is a table's data, shared by its sessions.
type store struct {
	mu   sync.RWMutex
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
	// guessed is set when keys were made up in part (some of m's keys
	// sorted, for want of their order): Knows doesn't trust them.
	guessed bool
}

// guessedOrder reports whether ordered(keys, m) has keys of m that keys
// lacks, sorted for want of their order, among two or more.
func guessedOrder(keys []string, m map[string]interface{}) bool {
	if len(m) < 2 {
		return false
	}
	n := 0
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if _, ok := m[k]; ok && !seen[k] {
			seen[k] = true
			n++
		}
	}
	return n < len(m)
}

// New returns an empty table.
func New() *Table {
	return &Table{s: &store{maps: make(map[uintptr]entry)}}
}

// Session returns a handle on t's table that logs each map it records
// that the table didn't hold, so that Sweep can drop those no longer
// reachable. A parse records through its own session: the maps it logs
// are its own, whatever other parses record into the table. A nil t
// gives nil.
func (t *Table) Session() *Table {
	if t == nil {
		return nil
	}
	return &Table{s: t.s, log: new([]map[string]interface{})}
}

// InSession reports whether t is a session (Session).
func (t *Table) InSession() bool {
	return t != nil && t.log != nil
}

// SameTable reports whether t and u are handles on one table.
func (t *Table) SameTable(u *Table) bool {
	return t != nil && u != nil && t.s == u.s
}

// AddParent makes t read the order of a map it doesn't hold from parent,
// which must not change afterwards.
func (t *Table) AddParent(parent *Table) {
	if t == nil || parent == nil || parent.s == t.s {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	for _, p := range t.s.parents {
		if p.s == parent.s {
			return
		}
	}
	t.s.parents = append(t.s.parents, parent)
}

// SetParents replaces t's parents (AddParent) with parents.
func (t *Table) SetParents(parents ...*Table) {
	if t == nil {
		return
	}
	t.s.mu.Lock()
	t.s.parents = nil
	t.s.mu.Unlock()
	for _, p := range parents {
		t.AddParent(p)
	}
}

// get returns m's entry, from t or a parent. No lock may be held: it
// takes t's, then each parent's, one at a time, so tables that are each
// other's parents (the Python-style API's templates') never wait on each
// other.
func (t *Table) get(m map[string]interface{}) (entry, bool) {
	i := id(m)
	t.s.mu.RLock()
	e, ok := t.s.maps[i]
	parents := t.s.parents
	t.s.mu.RUnlock()
	if ok {
		return e, true
	}
	return parentGet(parents, i)
}

// parentGet returns the entry at i of the first of parents that holds
// one. No lock may be held.
func parentGet(parents []*Table, i uintptr) (entry, bool) {
	for _, p := range parents {
		p.s.mu.RLock()
		e, ok := p.s.maps[i]
		p.s.mu.RUnlock()
		if ok {
			return e, true
		}
	}
	return entry{}, false
}

// ownOrParent returns, for a change of m's entry, m's entry in a parent
// when t doesn't hold one (inParent), read before t is locked. No lock may
// be held.
func (t *Table) ownOrParent(i uintptr) (pe entry, inParent bool) {
	t.s.mu.RLock()
	_, own := t.s.maps[i]
	parents := t.s.parents
	t.s.mu.RUnlock()
	if own || len(parents) == 0 {
		return entry{}, false
	}
	return parentGet(parents, i)
}

// put stores m's entry, and logs m when t is a session and the table
// didn't hold m. t.s.mu is held.
func (t *Table) put(i uintptr, e entry) {
	if t.log != nil {
		if _, had := t.s.maps[i]; !had {
			*t.log = append(*t.log, e.m)
		}
	}
	t.s.maps[i] = e
}

func id(m map[string]interface{}) uintptr {
	return reflect.ValueOf(m).Pointer()
}

// Len is the number of maps the table holds.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	t.s.mu.RLock()
	defer t.s.mu.RUnlock()
	return len(t.s.maps)
}

// Logged is the number of maps t's session logged since its last Sweep or
// Persist; 0 for a table that isn't a session.
func (t *Table) Logged() int {
	if t == nil || t.log == nil {
		return 0
	}
	t.s.mu.RLock()
	defer t.s.mu.RUnlock()
	return len(*t.log)
}

// Persist empties t's session log: the maps it logged stay in the table
// until it drops them itself (Forget, ForgetAll), as the maps a parse sets
// up before its records are (its datums' variables).
func (t *Table) Persist() {
	if t == nil || t.log == nil {
		return
	}
	t.s.mu.Lock()
	*t.log = nil
	t.s.mu.Unlock()
}

// Sweep drops from the table each map t's session logged (since its last
// Persist) that is no longer reachable: from roots (values whose maps,
// lists and the maps in them, at any depth, are live), or from a logged
// map keep reports must be kept (keep may be nil). A map live from roots
// stays logged, so a later Sweep checks it again; one keep keeps, and the
// maps in it, stay in the table for good, no longer logged. It returns the
// number dropped. keep is called without the table's lock held.
func (t *Table) Sweep(keep func(map[string]interface{}) bool, roots ...interface{}) int {
	if t == nil || t.log == nil {
		return 0
	}
	t.s.mu.Lock()
	logged := *t.log
	*t.log = nil
	t.s.mu.Unlock()
	if len(logged) == 0 {
		return 0
	}
	live := make(map[uintptr]bool)
	for _, r := range roots {
		markLive(live, r, 0)
	}
	var kept map[uintptr]bool
	if keep != nil {
		for _, m := range logged {
			if !live[id(m)] && keep(m) {
				if kept == nil {
					kept = make(map[uintptr]bool)
				}
				markLive(kept, m, 0)
			}
		}
	}
	n := 0
	var still []map[string]interface{}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	for _, m := range logged {
		i := id(m)
		if kept[i] {
			continue
		}
		if live[i] {
			still = append(still, m)
			continue
		}
		// The log holds m, so no other map has its identity: the entry
		// at i is m's.
		if _, ok := t.s.maps[i]; ok {
			delete(t.s.maps, i)
			n++
		}
	}
	*t.log = append(still, *t.log...)
	return n
}

// Retain drops from the table every map not reachable from roots (see
// Sweep), whoever recorded it. Only the owner of a table no other parse
// shares should call it.
func (t *Table) Retain(roots ...interface{}) int {
	if t == nil {
		return 0
	}
	live := make(map[uintptr]bool)
	for _, r := range roots {
		markLive(live, r, 0)
	}
	n := 0
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	for i := range t.s.maps {
		if !live[i] {
			delete(t.s.maps, i)
			n++
		}
	}
	if t.log != nil {
		*t.log = nil
	}
	return n
}

// markLive adds the identity of each map in v, at any depth, to live.
func markLive(live map[uintptr]bool, v interface{}, depth int) {
	if depth > 1000 {
		return
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if x == nil {
			return
		}
		i := id(x)
		if live[i] {
			return
		}
		live[i] = true
		for _, item := range x {
			switch item.(type) {
			case map[string]interface{}, []interface{}:
				markLive(live, item, depth+1)
			}
		}
	case []interface{}:
		for _, item := range x {
			switch item.(type) {
			case map[string]interface{}, []interface{}:
				markLive(live, item, depth+1)
			}
		}
	}
}

// Set records keys as m's key order. keys is kept and may be shared with
// other maps: the caller must not change it afterwards.
func (t *Table) Set(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.put(id(m), entry{m: m, keys: keys})
}

// SetOnly records keys as m's key order, as Set does, and drops every
// other map's: a table holding one map's order, the last set.
func (t *Table) SetOnly(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	clear(t.s.maps)
	t.put(id(m), entry{m: m, keys: keys})
}

// SetCopy records a copy of keys as m's key order.
func (t *Table) SetCopy(m map[string]interface{}, keys []string) {
	if t == nil || m == nil {
		return
	}
	keys = slices.Clone(keys)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.put(id(m), entry{m: m, keys: keys, owned: true})
}

// Has reports whether the table holds m's order.
func (t *Table) Has(m map[string]interface{}) bool {
	if t == nil || m == nil {
		return false
	}
	_, ok := t.get(m)
	return ok
}

// Knows reports whether the table holds the order of all of m's keys: m
// has fewer than two, or each is a recorded key and none was recorded
// sorted for want of its order (a map recorded from one the table didn't
// know). Keys of a map it doesn't know may not be the order the keys were
// added in.
func (t *Table) Knows(m map[string]interface{}) bool {
	if len(m) < 2 {
		return true
	}
	if t == nil {
		return false
	}
	e, ok := t.get(m)
	return ok && !e.guessed && !guessedOrder(e.keys, m)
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
	pe, inParent := t.ownOrParent(i)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	e, ok := t.s.maps[i]
	if !ok {
		if inParent {
			e = entry{m: m, keys: slices.Clone(ordered(pe.keys, m)), owned: true, guessed: pe.guessed || guessedOrder(pe.keys, m)}
		} else {
			e = entry{m: m, keys: Sorted(m), owned: true, guessed: len(m) > 1}
		}
	} else if !e.owned {
		e.keys, e.owned = slices.Clone(e.keys), true
	}
	// The recorded keys may name keys m no longer has, or miss keys it
	// gained: Keys reads them against m. So adding is O(1).
	e.keys = append(e.keys, k)
	t.put(i, e)
}

// Update records Python's dst.update(src) of the map src into dst, before
// dst holds src's keys: src's keys dst lacks go last, in src's order.
func (t *Table) Update(dst, src map[string]interface{}) {
	if t == nil || dst == nil || len(src) == 0 {
		return
	}
	t.AddKeys(dst, t.Keys(src))
	if !t.Knows(src) {
		// src's keys went in sorted, for want of their order.
		i := id(dst)
		t.s.mu.Lock()
		defer t.s.mu.Unlock()
		if e, ok := t.s.maps[i]; ok && !e.guessed {
			e.guessed = true
			t.put(i, e)
		}
	}
}

// UpdateMissing records Python's src.update(dst) then dst.update(src), a
// "**" path's merge (TTP's save_curelements), for dst, before dst holds
// src's keys: src's keys dst lacks go last, in src's order, and dst's
// order is no longer known (Knows) when that of src after the first update
// isn't. It does what the two Updates do to dst, and nothing to src, which
// the merge leaves behind, but walks only src's keys, not dst's: a merge
// into a map that grows with each record stays linear (#725).
//
// One difference: the first update makes src's order guessed when dst's
// isn't known, and the second then marks dst's guessed. UpdateMissing
// doesn't read dst's keys to find that out; dst's order isn't known then
// either way, unless keys dst holds that were never recorded go away.
func (t *Table) UpdateMissing(dst, src map[string]interface{}) {
	if t == nil || dst == nil || len(src) == 0 {
		return
	}
	e, known := t.get(src)
	_, inParent := t.ownOrParent(id(src))
	keys := Sorted(src)
	if known {
		keys = ordered(e.keys, src)
	}
	// shared counts src's keys dst holds; dst has keys src lacks (which the
	// first update adds to src) when it holds more.
	var missing []string
	shared := 0
	for _, k := range keys {
		if _, ok := dst[k]; ok {
			shared++
		} else {
			missing = append(missing, k)
		}
	}
	dstExtra := len(dst) > shared
	// Is src's order, after src.update(dst), not known?
	var guessed bool
	switch {
	case !known:
		// Without dst's keys src is left unrecorded, sorted; with them it
		// is recorded sorted, a guess for two keys or more.
		guessed = len(src) > 1
	case inParent && dstExtra:
		// The first update records src from its parent's order.
		guessed = e.guessed || guessedOrder(e.keys, src)
	default:
		unrecorded := 0
		seen := make(map[string]bool, len(e.keys))
		for _, k := range e.keys {
			if _, ok := src[k]; ok && !seen[k] {
				seen[k] = true
				unrecorded--
			}
		}
		unrecorded += len(src)
		after := len(src)
		if dstExtra {
			after = 2 // at least: src's one key and one of dst's
		}
		guessed = e.guessed || (unrecorded > 0 && after >= 2)
	}
	t.AddKeys(dst, missing)
	if !guessed {
		return
	}
	i := id(dst)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	if de, ok := t.s.maps[i]; ok && !de.guessed {
		de.guessed = true
		t.put(i, de)
	}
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
	pe, inParent := t.ownOrParent(i)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	e, ok := t.s.maps[i]
	if !ok {
		if inParent {
			t.put(i, entry{m: m, keys: slices.Clone(ordered(pe.keys, m)), owned: true, guessed: pe.guessed || guessedOrder(pe.keys, m)})
			return
		}
		t.put(i, entry{m: m, keys: Sorted(m), owned: true, guessed: len(m) > 1})
		return
	}
	keys := ordered(e.keys, m)
	if len(keys) > 0 && len(e.keys) > 0 && &keys[0] == &e.keys[0] {
		return
	}
	t.put(i, entry{m: m, keys: keys, owned: true, guessed: e.guessed || guessedOrder(e.keys, m)})
}

// Carry records the order of dst, a map made from src (a copy, or what a
// function returned for it): src's keys dst holds, in src's order, then
// dst's others, sorted. A dst that is src, or whose order t already
// holds (its maker recorded it), is Settle.
func (t *Table) Carry(dst, src map[string]interface{}) {
	if t == nil || dst == nil {
		return
	}
	t.s.mu.RLock()
	_, own := t.s.maps[id(dst)]
	t.s.mu.RUnlock()
	if own || src == nil || id(dst) == id(src) {
		// dst's order was recorded as it was made.
		t.Settle(dst)
		return
	}
	e, ok := t.get(src)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	if ok {
		keys := ordered(e.keys, dst)
		shared := len(keys) > 0 && len(e.keys) > 0 && &keys[0] == &e.keys[0]
		t.put(id(dst), entry{m: dst, keys: keys, owned: !shared, guessed: e.guessed || guessedOrder(e.keys, dst)})
		return
	}
	t.put(id(dst), entry{m: dst, keys: Sorted(dst), owned: true, guessed: len(dst) > 1})
}

// Copy records m's order as that of its copy c (dict.copy()).
func (t *Table) Copy(c, m map[string]interface{}) {
	if t == nil || c == nil {
		return
	}
	if e, ok := t.get(m); ok {
		t.s.mu.Lock()
		defer t.s.mu.Unlock()
		t.put(id(c), entry{m: c, keys: e.keys, guessed: e.guessed})
	}
}

// CarryDeep records, for each map in dst, a deep copy of src (lists and
// dicts copied, as DeepCopyValue copies them), the order of the map at the
// same place in src.
func (t *Table) CarryDeep(dst, src interface{}) {
	if t == nil {
		return
	}
	// The orders are read first, and written under one lock after.
	var found []entry
	t.carryDeep(dst, src, 0, &found)
	if len(found) == 0 {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	for _, e := range found {
		t.put(id(e.m), e)
	}
}

func (t *Table) carryDeep(dst, src interface{}, depth int, found *[]entry) {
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
				*found = append(*found, entry{m: d, keys: keys, owned: !shared, guessed: e.guessed || guessedOrder(e.keys, d)})
			}
		}
		for k, v := range d {
			switch v.(type) {
			case map[string]interface{}, []interface{}:
				t.carryDeep(v, s[k], depth+1, found)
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
				t.carryDeep(d[i], s[i], depth+1, found)
			}
		}
	}
}

// Forget drops m's record.
func (t *Table) Forget(m map[string]interface{}) {
	if t == nil || m == nil {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	delete(t.s.maps, id(m))
}

// ForgetAll drops the records of the maps in v (a result), at any depth,
// but those of keep's maps and the maps inside them (keep nil keeps none).
// keep is called without the table's lock held.
func (t *Table) ForgetAll(v interface{}, keep func(map[string]interface{}) bool) {
	if t == nil {
		return
	}
	var drop []uintptr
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
			drop = append(drop, id(x))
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
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	for _, i := range drop {
		delete(t.s.maps, i)
	}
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
