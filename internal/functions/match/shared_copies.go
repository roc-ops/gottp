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
	// onCopy, when set, is called with each value copied and its copy
	// (SetOnCopy).
	onCopy func(src, dst interface{})
	// shared holds the identities of the dicts Share and Copy share.
	shared map[uintptr]bool
}

// IsShared reports whether m is a dict s shares between the parse's
// records (Share, Copy).
func (s *SharedCopies) IsShared(m map[string]interface{}) bool {
	if s == nil || m == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shared[reflect.ValueOf(m).Pointer()]
}

// SetOnCopy makes s call f with each value it copies and the copy, as
// the runtime records the copy's dict key order (#414).
func (s *SharedCopies) SetOnCopy(f func(src, dst interface{})) {
	if s != nil {
		s.onCopy = f
	}
}

// Fresh returns a new copy of v (DeepCopyValue), shared with nothing.
func (s *SharedCopies) Fresh(v interface{}) interface{} {
	c := DeepCopyValue(v)
	if s != nil && s.onCopy != nil {
		s.onCopy(v, c)
	}
	return c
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
		return s.Fresh(v)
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
	c := s.Fresh(v)
	s.copies[key] = shareEntry{src: v, copy: c}
	if m, ok := c.(map[string]interface{}); ok && m != nil {
		if s.shared == nil {
			s.shared = map[uintptr]bool{}
		}
		s.shared[reflect.ValueOf(m).Pointer()] = true
	}
	return c
}

// Copy is Share for a list or dict inside one of the stable values
// NewSharedCopies was given, and DeepCopyValue for any other value, such
// as one made during the parse.
func (s *SharedCopies) Copy(scope, v interface{}) interface{} {
	id, ok := identityOf(v)
	if !ok || s == nil {
		return s.Fresh(v)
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
			return s.Fresh(v)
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
