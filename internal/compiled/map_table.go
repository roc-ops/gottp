package compiled

// mapTable is a side table keyed by a dict's identity (mapID). Each entry
// holds its dict, so the dict stays alive as long as the entry: a record
// a parse drops or replaces can't free its memory for another dict while
// its entry lasts, which would take the entry (#421). A lookup checks the
// dict it finds is the one asked about.
//
// The zero mapTable is empty; set allocates it.
type mapTable[V any] map[uintptr]mapEntry[V]

type mapEntry[V any] struct {
	m map[string]interface{}
	v V
}

// get returns the value recorded for m.
func (t mapTable[V]) get(m map[string]interface{}) (V, bool) {
	if e, ok := t[mapID(m)]; ok && mapID(e.m) == mapID(m) {
		return e.v, true
	}
	var zero V
	return zero, false
}

// at is get without the ok flag: the zero V when m has no entry.
func (t mapTable[V]) at(m map[string]interface{}) V {
	v, _ := t.get(m)
	return v
}

// set records v for m.
func (t *mapTable[V]) set(m map[string]interface{}, v V) {
	if *t == nil {
		*t = make(mapTable[V])
	}
	(*t)[mapID(m)] = mapEntry[V]{m: m, v: v}
}

// del removes m's entry.
func (t mapTable[V]) del(m map[string]interface{}) {
	delete(t, mapID(m))
}

// copyTo records from's value for to, when from has one.
func (t *mapTable[V]) copyTo(from, to map[string]interface{}) {
	if v, ok := t.get(from); ok {
		t.set(to, v)
	}
}
