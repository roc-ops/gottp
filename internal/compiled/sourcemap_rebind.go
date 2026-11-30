package compiled

import (
	"fmt"
	"hash/maphash"
	"math"
	"math/big"
	"reflect"
)

// rebindCopies gives each record map in before (the shape of a saved value
// before a merge) that the merge replaced with a copy its copy: the copy
// becomes the record's final map. A group macro rebuilds the dicts and lists
// it returns (#187), so the child records below a merge_with_last record are
// copies of the ones that were saved.
//
// A dict is followed by key, and its record moves to the copy when the copy
// holds the same keys and the same scalar values (ownEqual): a macro that
// only reorders or edits what is nested below a record leaves the record
// itself in place. A list's elements are matched by contents, not position,
// since the macro may have reordered or filtered the list (matchList).
func (o *smObserver) rebindCopies(before *smShape, after interface{}) {
	if before == nil {
		return
	}
	if before.kids != nil {
		b, ok := after.(map[string]interface{})
		if !ok {
			return
		}
		if mapID(b) != mapID(before.dict) {
			if old, ok := before.val.(map[string]interface{}); ok && ownEqual(old, b) {
				o.rebindMap(before.dict, b)
			}
		}
		for k, ks := range before.kids {
			if v, ok := b[k]; ok {
				o.rebindCopies(ks, v)
			}
		}
		return
	}
	l, ok := after.([]interface{})
	if !ok {
		return
	}
	for i, j := range matchList(before.elems, l) {
		if j >= 0 {
			o.rebindCopies(before.elems[i], l[j])
		}
	}
}

// matchList pairs each element of a list before a merge (elems, the shape of
// each; nil for a scalar) with the element of the list after it (l) that is
// its copy, or -1. It runs in time linear in the size of the lists:
//
//   - An element kept as itself pairs by identity.
//   - When every element deep-equals the one at its own place (a macro that
//     returned its data unchanged), elements pair by position.
//   - Otherwise elements are put in classes of deep-equal values (bucketed by
//     a structural hash, confirmed with reflect.DeepEqual). A class with one
//     old element and one new element pairs them. A class with several on
//     either side is ambiguous, and its elements stay unpaired, so their
//     lines get an empty ResultPath rather than another record's path.
//   - Old dict elements still unpaired are tried once more on their own keys
//     and scalar values (ownHash, ownEqual), with the same uniqueness rule,
//     so a record whose nested lists the macro reordered or edited keeps its
//     path, as a dict child does.
//
// A removed element, or one whose own fields the macro edited, has no match.
func matchList(elems []*smShape, l []interface{}) []int {
	match := make([]int, len(elems))
	for i := range match {
		match[i] = -1
	}
	used := make([]bool, len(l))
	// present indexes l's dicts, alive in l, by address; each shape holds
	// its dict, so a shape's dict and one of l's share an address only
	// when they are the same dict.
	present := make(map[uintptr]int)
	for j, e := range l {
		if m, ok := e.(map[string]interface{}); ok {
			present[mapID(m)] = j
		}
	}
	pending := make([]int, 0, len(elems))
	for i, es := range elems {
		if es == nil {
			continue
		}
		if es.kids != nil {
			if j, ok := present[mapID(es.dict)]; ok && !used[j] {
				used[j] = true
				match[i] = j
				continue
			}
		}
		pending = append(pending, i)
	}
	if len(pending) == 0 {
		return match
	}

	// Unchanged list: every element still at its own place.
	if len(elems) == len(l) {
		inPlace := true
		for _, i := range pending {
			if used[i] || !sameValue(elems[i].val, l[i]) {
				inPlace = false
				break
			}
		}
		if inPlace {
			for _, i := range pending {
				match[i] = i
			}
			return match
		}
	}

	seed := maphash.MakeSeed()
	pending = pairClasses(elems, l, pending, used, match,
		func(v interface{}) uint64 { return structHash(seed, v) }, sameValue)
	// Second chance for dict records on their own fields.
	dicts := pending[:0]
	for _, i := range pending {
		if _, ok := elems[i].val.(map[string]interface{}); ok {
			dicts = append(dicts, i)
		}
	}
	if len(dicts) > 0 {
		pairClasses(elems, l, dicts, used, match,
			func(v interface{}) uint64 {
				m, ok := v.(map[string]interface{})
				if !ok {
					return structHash(seed, v)
				}
				return ownHash(seed, m)
			},
			func(a, b interface{}) bool {
				am, ok1 := a.(map[string]interface{})
				bm, ok2 := b.(map[string]interface{})
				return ok1 && ok2 && ownEqual(am, bm)
			})
	}
	return match
}

// rebindClass is one class of equal values met while pairing: the old
// elements and the unused new elements in it.
type rebindClass struct {
	rep  interface{}
	olds []int
	news []int
}

// pairClasses puts the old elements in pending and the unused new elements
// in classes by eq (bucketed by hash, which must agree with eq), and pairs
// the old and new element of each class with exactly one of each. It returns
// the old elements left unpaired.
func pairClasses(elems []*smShape, l []interface{}, pending []int, used []bool, match []int,
	hash func(interface{}) uint64, eq func(a, b interface{}) bool) []int {
	buckets := make(map[uint64][]*rebindClass)
	classOf := func(v interface{}) *rebindClass {
		h := hash(v)
		for _, c := range buckets[h] {
			if eq(c.rep, v) {
				return c
			}
		}
		c := &rebindClass{rep: v}
		buckets[h] = append(buckets[h], c)
		return c
	}
	oldClass := make([]*rebindClass, len(pending))
	for k, i := range pending {
		c := classOf(elems[i].val)
		c.olds = append(c.olds, i)
		oldClass[k] = c
	}
	for j, e := range l {
		if used[j] {
			continue
		}
		h := hash(e)
		for _, c := range buckets[h] {
			if eq(c.rep, e) {
				c.news = append(c.news, j)
				break
			}
		}
	}
	left := pending[:0]
	for k, i := range pending {
		c := oldClass[k]
		if len(c.olds) == 1 && len(c.news) == 1 {
			used[c.news[0]] = true
			match[i] = c.news[0]
			continue
		}
		left = append(left, i)
	}
	return left
}

// ownEqual reports whether two record maps have the same keys and the same
// scalar values; a dict or list value only has to be a dict or list in both.
func ownEqual(a, b map[string]interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		ak, bk := containerKind(av), containerKind(bv)
		if ak != bk {
			return false
		}
		if ak == 0 && !sameValue(av, bv) {
			return false
		}
	}
	return true
}

// containerKind is 1 for a dict, 2 for a list and 0 for anything else.
func containerKind(v interface{}) int {
	switch v.(type) {
	case map[string]interface{}:
		return 1
	case []interface{}:
		return 2
	}
	return 0
}

// Hash tags, so values of different types hash apart as reflect.DeepEqual
// tells them apart.
const (
	tagNil byte = iota
	tagString
	tagBool
	tagInt
	tagInt64
	tagFloat
	tagBig
	tagMap
	tagList
	tagOther
)

// structHash hashes v so that reflect.DeepEqual values hash the same: map
// entries are combined without regard to order, list elements in order.
func structHash(seed maphash.Seed, v interface{}) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	writeValue(&h, seed, v, false)
	return h.Sum64()
}

// ownHash hashes a record map's keys and scalar values, with only the kind
// of each dict or list value, agreeing with ownEqual.
func ownHash(seed maphash.Seed, m map[string]interface{}) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	writeMap(&h, seed, m, true)
	return h.Sum64()
}

func writeValue(h *maphash.Hash, seed maphash.Seed, v interface{}, shallow bool) {
	switch t := v.(type) {
	case nil:
		h.WriteByte(tagNil)
	case string:
		h.WriteByte(tagString)
		writeUint(h, uint64(len(t)))
		h.WriteString(t)
	case bool:
		h.WriteByte(tagBool)
		if t {
			h.WriteByte(1)
		} else {
			h.WriteByte(0)
		}
	case int:
		h.WriteByte(tagInt)
		writeUint(h, uint64(t))
	case int64:
		h.WriteByte(tagInt64)
		writeUint(h, uint64(t))
	case float64:
		h.WriteByte(tagFloat)
		if t == 0 {
			t = 0 // -0.0 deep-equals 0.0
		}
		if t != t {
			t = math.NaN() // every NaN is the same value to sameValue
		}
		writeUint(h, math.Float64bits(t))
	case *big.Int:
		h.WriteByte(tagBig)
		if t != nil {
			h.WriteString(t.String())
		}
	case map[string]interface{}:
		h.WriteByte(tagMap)
		if !shallow {
			writeMap(h, seed, t, false)
		}
	case []interface{}:
		h.WriteByte(tagList)
		if !shallow {
			writeUint(h, uint64(len(t)))
			for _, e := range t {
				writeValue(h, seed, e, false)
			}
		}
	default:
		h.WriteByte(tagOther)
		h.WriteString(fmt.Sprintf("%T", v))
		// Other types are rare in records: a basic value hashes by its
		// text, anything else (which may hold pointers DeepEqual follows)
		// by its type alone, and DeepEqual decides.
		switch reflect.ValueOf(v).Kind() {
		case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Complex64, reflect.Complex128, reflect.String:
			h.WriteString(fmt.Sprintf("%v", v))
		}
	}
}

// writeMap adds a map's entries to h as the sum of a hash of each entry, so
// the order Go iterates them in doesn't matter. shallow hashes only the kind
// of a dict or list value.
func writeMap(h *maphash.Hash, seed maphash.Seed, m map[string]interface{}, shallow bool) {
	h.WriteByte(tagMap)
	writeUint(h, uint64(len(m)))
	var sum uint64
	for k, v := range m {
		var e maphash.Hash
		e.SetSeed(seed)
		e.WriteString(k)
		e.WriteByte(0)
		writeValue(&e, seed, v, shallow)
		sum += e.Sum64()
	}
	writeUint(h, sum)
}

func writeUint(h *maphash.Hash, u uint64) {
	var b [8]byte
	for i := range b {
		b[i] = byte(u >> (8 * i))
	}
	h.Write(b[:])
}

// sameValue is reflect.DeepEqual for result values, except that a NaN
// equals a NaN: a record holding a NaN is the same record after a macro
// returns it unchanged. Without this, records alike but for a NaN each
// open their own class in one hash bucket, and pairing turns quadratic.
func sameValue(a, b interface{}) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || x != x && y != y)
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok || len(x) != len(y) || (x == nil) != (y == nil) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !sameValue(xv, yv) {
				return false
			}
		}
		return true
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) || (x == nil) != (y == nil) {
			return false
		}
		for i := range x {
			if !sameValue(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}
