package compiled

import (
	"reflect"
	"sync"
	"unsafe"

	"go.starlark.net/starlark"
)

// Key order of a group macro's two-key dicts (#193).
//
// Python's dict.update reads a two-item sequence as a key and its value,
// and a dict as the sequence of its keys, in insertion order: TTP saving
// a group macro's result [{"a": 1, "b": 2}] as the first record at its
// path does el.update(result), which gives {"a": "b"}. A Go map has no
// order, so when a group macro returns a list or tuple holding two-key
// dicts, the parse records each one's keys, in the Starlark dict's order,
// by the identity of the Go map it became; pyUpdate looks them up. Only
// that case is recorded, and a parse forgets its records when it ends
// (finishParse), so the registry stays small.

// dictOrders maps a Go map's identity (dictID) to its dictOrder.
var dictOrders sync.Map

type dictOrder struct {
	m    map[string]interface{} // kept, so that its identity isn't reused
	keys [2]string
}

// dictOrderSet is the identities a parse recorded, for finishParse.
type dictOrderSet struct {
	mu  sync.Mutex
	ids []unsafe.Pointer
}

func dictID(m map[string]interface{}) unsafe.Pointer {
	return reflect.ValueOf(m).UnsafePointer()
}

// recordDictOrders records the key order of each two-key dict item of
// sv, a group macro's Starlark result, whose Go value is goVal.
func (r *Runtime) recordDictOrders(sv starlark.Value, goVal interface{}) {
	if r.dictOrders == nil {
		return // not a per-parse copy: it would never forget them
	}
	var items []starlark.Value
	switch x := sv.(type) {
	case *starlark.List:
		for i := 0; i < x.Len(); i++ {
			items = append(items, x.Index(i))
		}
	case starlark.Tuple:
		items = x
	default:
		return
	}
	list, ok := goVal.([]interface{})
	if !ok || len(list) != len(items) {
		return
	}
	for i, item := range items {
		d, ok := item.(*starlark.Dict)
		if !ok || d.Len() != 2 {
			continue
		}
		m, ok := list[i].(map[string]interface{})
		if !ok || len(m) != 2 {
			continue
		}
		kv := d.Items()
		k0, ok0 := kv[0][0].(starlark.String)
		k1, ok1 := kv[1][0].(starlark.String)
		if !ok0 || !ok1 {
			continue
		}
		id := dictID(m)
		dictOrders.Store(id, dictOrder{m: m, keys: [2]string{string(k0), string(k1)}})
		r.dictOrders.mu.Lock()
		r.dictOrders.ids = append(r.dictOrders.ids, id)
		r.dictOrders.mu.Unlock()
	}
}

// forget drops the parse's records.
func (s *dictOrderSet) forget() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.ids {
		dictOrders.Delete(id)
	}
	s.ids = nil
}

// dictKeys returns m's two keys in the order the group macro's dict had
// them, when the parse recorded it and m still has exactly those keys.
func dictKeys(m map[string]interface{}) ([2]string, bool) {
	v, ok := dictOrders.Load(dictID(m))
	if !ok {
		return [2]string{}, false
	}
	o := v.(dictOrder)
	_, has0 := m[o.keys[0]]
	_, has1 := m[o.keys[1]]
	if len(m) != 2 || !has0 || !has1 {
		return [2]string{}, false
	}
	return o.keys, true
}
