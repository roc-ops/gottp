package variable

import (
	"fmt"
	"reflect"
	"strings"
)

// PyKeys records the dict keys of loaded data that are not Python strings
// (1, 2.5, True, None), which gottp holds as strings in its
// map[string]interface{} dicts. A lookup finds a value by its Python value,
// as Python TTP's lookup_data[value] does: the int 1 finds the key 1, not
// the key "1", and the string "1" finds the key "1" only. Data without such
// keys (an ini, csv or json table, ParseOptions.Lookups) has nil PyKeys:
// all its keys are strings.
//
// A dict is named by its path from the data's root, the string keys that
// lead to it. Two kinds of entries are kept: "k" path key -> the Python
// identity of the key (pyKeyIdentity), and "i" path identity -> the key.
// A dict that has both 1 and "1" holds only the later of the two, as
// gottp's dicts have one "1" key.
type PyKeys map[string]string

const pyKeySep = "\x1f"

func pyKeyEntry(kind string, path []string, last string) string {
	var b strings.Builder
	b.WriteString(kind)
	for _, p := range path {
		b.WriteString(pyKeySep)
		b.WriteString(p)
	}
	b.WriteString(pyKeySep)
	b.WriteString(pyKeySep)
	b.WriteString(last)
	return b.String()
}

// IsStringKey reports whether key of the dict at path is a Python string.
func (p PyKeys) IsStringKey(path []string, key string) bool {
	if p == nil {
		return true
	}
	_, nonStr := p[pyKeyEntry("k", path, key)]
	return !nonStr
}

// Get returns the value of the dict table, at path in the data, for the
// Python key v, as table[v] reads it in Python.
func (p PyKeys) Get(table map[string]interface{}, path []string, v interface{}) (interface{}, bool) {
	if s, ok := v.(string); ok {
		value, found := table[s]
		if !found || !p.IsStringKey(path, s) {
			return nil, false
		}
		return value, true
	}
	if p == nil {
		return nil, false
	}
	id := PyKeyIdentity(v)
	key, ok := p[pyKeyEntry("i", path, id)]
	if !ok || p[pyKeyEntry("k", path, key)] != id {
		return nil, false
	}
	value, found := table[key]
	return value, found
}

// PyKeyIdentity is a dict key's identity as Python's == and hash see it:
// True, 1 and 1.0 are the same key, and "1" another.
func PyKeyIdentity(k interface{}) string {
	return pyKeyIdentity(k)
}

// keyTypes collects, while data loads, the non-string keys of each dict by
// the dict's identity, for collectPyKeys. An entry holds its dict, so the
// dict stays alive as long as the entry: a dict a later line replaces
// can't free its memory for another dict, which would take its keys.
type keyTypes map[uintptr]*dictKeyTypes

type dictKeyTypes struct {
	m   map[string]interface{}
	ids map[string]string
}

// of returns the non-string keys recorded for m.
func (kt keyTypes) of(m map[string]interface{}) map[string]string {
	ptr := reflect.ValueOf(m).Pointer()
	if rec := kt[ptr]; rec != nil && reflect.ValueOf(rec.m).Pointer() == ptr {
		return rec.ids
	}
	return nil
}

func (kt keyTypes) set(m map[string]interface{}, key string, k interface{}) {
	if kt == nil {
		return
	}
	ptr := reflect.ValueOf(m).Pointer()
	if _, isStr := k.(string); isStr {
		if rec := kt[ptr]; rec != nil {
			delete(rec.ids, key)
		}
		return
	}
	rec := kt[ptr]
	if rec == nil {
		rec = &dictKeyTypes{m: m, ids: map[string]string{}}
		kt[ptr] = rec
	}
	rec.ids[key] = pyKeyIdentity(k)
}

// collectPyKeys gives the PyKeys of data, whose dicts' non-string keys kt
// holds, or nil when there are none. Only dicts reached through dicts are
// named: a lookup's path walks dicts.
func collectPyKeys(data map[string]interface{}, kt keyTypes) PyKeys {
	if len(kt) == 0 {
		return nil
	}
	out := PyKeys{}
	var walk func(m map[string]interface{}, path []string)
	walk = func(m map[string]interface{}, path []string) {
		for key, id := range kt.of(m) {
			if _, ok := m[key]; !ok {
				continue
			}
			out[pyKeyEntry("k", path, key)] = id
			out[pyKeyEntry("i", path, id)] = key
		}
		for key, v := range m {
			if child, ok := v.(map[string]interface{}); ok && len(path) < maxLiteralDepth {
				walk(child, append(append([]string(nil), path...), key))
			}
		}
	}
	walk(data, nil)
	if len(out) == 0 {
		return nil
	}
	return out
}

// stringKeyedYAML turns the map[interface{}]interface{} dicts yaml.v3
// decodes a mapping with keys that aren't all strings into (and does so
// inside lists too) into map[string]interface{}, each key written with
// fmt.Sprint, as the Python literal loader writes one, recording the keys'
// types in kt.
func stringKeyedYAML(v interface{}, kt keyTypes, depth int) interface{} {
	if depth > maxLiteralDepth {
		return v
	}
	switch x := v.(type) {
	case map[interface{}]interface{}:
		out := make(map[string]interface{}, len(x))
		// The keys Python finds equal are one key (yaml.v3 keeps them
		// apart only when they differ in Go type: 1 and 1.0).
		keys := map[string]string{}
		for k, val := range x {
			id := pyKeyIdentity(k)
			key, seen := keys[id]
			if !seen {
				key = fmt.Sprint(k)
				keys[id] = key
			}
			out[key] = stringKeyedYAML(val, kt, depth+1)
			kt.set(out, key, k)
		}
		return out
	case map[string]interface{}:
		for k, val := range x {
			x[k] = stringKeyedYAML(val, kt, depth+1)
		}
		return x
	case []interface{}:
		for i, val := range x {
			x[i] = stringKeyedYAML(val, kt, depth+1)
		}
		return x
	}
	return v
}
