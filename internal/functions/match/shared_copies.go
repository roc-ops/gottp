package match

import (
	"reflect"
	"sync"
	"unsafe"
)

// SharedCopies holds one parse's copies of the values that can't change
// while it runs: the lookup tables and the template variables (the
// compiled template's, and the ones the parse passes). A record never
// holds such a value itself, since every parse shares it, but the records
// of one parse that get one value hold one copy of it, as TTP's records
// hold the value itself (#293).
//
// A value made during the parse (a recorded variable, a list a match
// function built) is copied every time instead: it may be edited in place
// between two records, and once it is garbage collected another value may
// take its address, so its identity can't key a copy. The stable values
// are kept alive by the template and the parse's options, and nothing
// edits them, so their identities can.
//
// Groups may match concurrently, so a SharedCopies is locked.
type SharedCopies struct {
	mu     sync.Mutex
	copies map[shareKey]shareEntry
	// template holds the identities of the lists and dicts in the
	// compiled template's variables, found once for every parse; roots
	// are the parse's own variables, and stable their identities, found
	// the first time Copy needs them. Copy shares the lists and dicts of
	// both.
	template *StableSet
	roots    []interface{}
	stable   map[identity]bool
}

// StableSet holds the identities of the lists and dicts in a compiled
// template's variables (its <vars> and named <vars>), which nothing edits:
// every parse of the template reads it, and it is found once, the first
// time a parse needs it.
type StableSet struct {
	once  sync.Once
	roots []interface{}
	ids   map[identity]bool
}

// NewStableSet returns the StableSet of roots (each a value or a map of
// them).
func NewStableSet(roots ...interface{}) *StableSet {
	return &StableSet{roots: roots}
}

// has reports whether id is in t; a nil StableSet has no identities.
func (t *StableSet) has(id identity) bool {
	if t == nil {
		return false
	}
	t.once.Do(func() {
		t.ids = map[identity]bool{}
		for _, root := range t.roots {
			addIdentities(t.ids, root)
		}
	})
	return t.ids[id]
}

// identity is a list's or a dict's identity: a map's pointer, or a
// slice's array and length. Only identities of values kept alive key a
// table: a copy's entry holds its source, and the stable sets' roots
// (StableSet.roots, SharedCopies.roots) hold theirs, so no freed value's
// memory can stand for another.
type identity struct {
	ptr   uintptr
	n     int
	isMap bool
}

// shareKey is a copy's key: the scope it is shared in and the source's
// identity.
type shareKey struct {
	scope interface{}
	id    identity
}

// shareEntry is a copy and its source, which the entry keeps alive.
type shareEntry struct {
	src, copy interface{}
}

// NewSharedCopies returns an empty SharedCopies for one parse. Copy
// shares the lists and dicts in template (the compiled template's
// variables, nil for none) and in the stable values (each a value or a
// map of them): the variables the parse passes.
func NewSharedCopies(template *StableSet, stable ...interface{}) *SharedCopies {
	return &SharedCopies{copies: map[shareKey]shareEntry{}, template: template, roots: stable}
}

// identityOf returns v's identity, if v is a list or a dict that has one
// (an empty slice and a nil map don't).
func identityOf(v interface{}) (identity, bool) {
	switch x := v.(type) {
	case map[string]interface{}:
		if x == nil {
			return identity{}, false
		}
		return identity{ptr: reflect.ValueOf(x).Pointer(), isMap: true}, true
	case []interface{}:
		if cap(x) == 0 {
			return identity{}, false
		}
		return identity{ptr: uintptr(unsafe.Pointer(unsafe.SliceData(x))), n: len(x)}, true
	}
	return identity{}, false
}

// Share returns the parse's copy of v in scope (DeepCopyValue), made the
// first time. v must be a value that can't change during the parse, a
// lookup table's. scope (nil for the whole parse, or a comparable value)
// limits the sharing: a copy is shared only by the calls with its scope.
// A scalar, a list or dict without an identity, and any value on a nil
// SharedCopies are copied every time.
func (s *SharedCopies) Share(scope, v interface{}) interface{} {
	id, ok := identityOf(v)
	if !ok || s == nil {
		return DeepCopyValue(v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shareLocked(scope, id, v)
}

func (s *SharedCopies) shareLocked(scope interface{}, id identity, v interface{}) interface{} {
	key := shareKey{scope: scope, id: id}
	if e, ok := s.copies[key]; ok {
		return e.copy
	}
	c := DeepCopyValue(v)
	s.copies[key] = shareEntry{src: v, copy: c}
	return c
}

// Copy is Share for a list or dict inside one of the stable values
// NewSharedCopies was given, and DeepCopyValue for any other value, such
// as one made during the parse.
func (s *SharedCopies) Copy(scope, v interface{}) interface{} {
	id, ok := identityOf(v)
	if !ok || s == nil {
		return DeepCopyValue(v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.template.has(id) {
		if s.stable == nil {
			s.stable = map[identity]bool{}
			for _, root := range s.roots {
				addIdentities(s.stable, root)
			}
		}
		if !s.stable[id] {
			return DeepCopyValue(v)
		}
	}
	return s.shareLocked(scope, id, v)
}

// addIdentities adds the identities of the lists and dicts in v to set.
func addIdentities(set map[identity]bool, v interface{}) {
	if id, ok := identityOf(v); ok {
		if set[id] {
			return
		}
		set[id] = true
	}
	switch x := v.(type) {
	case map[string]interface{}:
		for _, e := range x {
			addIdentities(set, e)
		}
	case []interface{}:
		for _, e := range x {
			addIdentities(set, e)
		}
	}
}

// sharedCopy is the parse's copy of a lookup table's value
// (SharedCopies.Share): the runtime passes the parse's SharedCopies as
// _lookup_copies.
func sharedCopy(kwargs map[string]interface{}, v interface{}) interface{} {
	s, _ := kwargs["_lookup_copies"].(*SharedCopies)
	return s.Share(nil, v)
}
