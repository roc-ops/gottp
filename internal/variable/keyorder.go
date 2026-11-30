package variable

import (
	"bytes"
	"encoding/json"
	"reflect"

	"gopkg.in/yaml.v3"
)

// KeyOrder records the order in which a loaded value's dicts were
// written, which gottp's map[string]interface{} dicts lose and Python
// keeps (a dict keeps its insertion order). A Cerberus schema in <vars>
// needs it: Cerberus runs a field's rules in the order they were written.
//
// An entry is keyed by the dict's path from the value, written as a JSON
// array of the dict keys (strings) and list indexes (numbers) that lead to
// it, such as ["a"] or ["a", "anyof", 0] ([] is the value itself); its
// value is the dict's keys in written order. Only dicts with two keys or
// more are recorded, and only those whose order the loader knows: a python
// literal, json or yaml <vars> tag's (not a yaml mapping with a << merge
// key or keys that aren't strings). A dict without an entry has no known
// order.
//
// A list written as a tuple (a python literal's) is recorded too, at its
// path, as TupleMark: gottp's values hold it as a list, which a Cerberus
// schema must tell from a tuple.
type KeyOrder map[string][]string

// TupleMark is the KeyOrder entry of a list that was written as a tuple.
var TupleMark = []string{"\x00tuple"}

// IsTuple reports whether the list at path was written as a tuple.
func (o KeyOrder) IsTuple(path []interface{}) bool {
	if len(o) == 0 {
		return false
	}
	keys, ok := o[KeyOrderPath(path)]
	return ok && isTupleMark(keys)
}

func isTupleMark(keys []string) bool {
	return len(keys) == 1 && keys[0] == TupleMark[0]
}

// VarsOrder is the KeyOrder of each of a set of variables, by name, with
// paths from the variable's value: looking up one variable's order costs
// a map lookup, however many variables and dicts there are.
type VarsOrder map[string]KeyOrder

// KeyOrderPath is the KeyOrder key of the dict at path, whose items are
// strings (dict keys) and ints (list indexes).
func KeyOrderPath(path []interface{}) string {
	if len(path) == 0 {
		return "[]"
	}
	b, err := json.Marshal(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// Keys returns the written order of the keys of the dict at path, and
// whether it is known.
func (o KeyOrder) Keys(path []interface{}) ([]string, bool) {
	if len(o) == 0 {
		return nil, false
	}
	keys, ok := o[KeyOrderPath(path)]
	if ok && isTupleMark(keys) {
		return nil, false
	}
	return keys, ok
}

// Var returns the order of the variable named name, or nil when none is
// known.
func (o VarsOrder) Var(name string) KeyOrder {
	return o[name]
}

// SetVars records order, the written order of the variables vars just
// loaded, in o, dropping what o held for those variables. o must not be
// nil.
func (o VarsOrder) SetVars(vars map[string]interface{}, order VarsOrder) {
	for name := range vars {
		delete(o, name)
	}
	for name, sub := range order {
		if len(sub) > 0 {
			o[name] = sub
		}
	}
}

// Keep drops the order of every variable keep doesn't hold.
func (o VarsOrder) Keep(keep map[string]bool) {
	for name := range o {
		if !keep[name] {
			delete(o, name)
		}
	}
}

// add records keys, the order of the dict at path from the variables'
// root, under the variable path starts with.
func (o VarsOrder) add(path []interface{}, keys []string) {
	if len(path) == 0 {
		return
	}
	name, ok := path[0].(string)
	if !ok {
		return
	}
	sub := o[name]
	if sub == nil {
		sub = KeyOrder{}
		o[name] = sub
	}
	sub[KeyOrderPath(path[1:])] = keys
}

// recordPath records keys, the written order of the dict at path from the
// loaded data: path [] is the data's top level (TopKeyOrder), any other
// is recorded under its first key (KeyOrder).
func (l *Loader) recordPath(path []interface{}, keys []string) {
	if len(path) == 0 {
		l.top = keys
		return
	}
	if l.pathOrder == nil {
		l.pathOrder = VarsOrder{}
	}
	l.pathOrder.add(path, keys)
}

// TopKeyOrder is the written order of the top-level keys of data, the
// data the last Load or LoadTag call returned (a python tag's assignment
// order, a yaml or json tag's top-level keys, an ini tag's sections, a csv
// tag's rows), or nil when it isn't known or data has fewer than two
// keys. A <lookup>'s rlookup and gpvlookup take a table's keys in this
// order (#370).
func (l *Loader) TopKeyOrder(data map[string]interface{}) []string {
	if len(l.top) > 1 && sameKeys(l.top, data) {
		return l.top
	}
	return nil
}

// KeyOrder is the written order of the dicts in vars, the variables the
// last Load call returned (see KeyOrder), or nil when none is known.
func (l *Loader) KeyOrder(vars map[string]interface{}) VarsOrder {
	out := VarsOrder{}
	if l.order != nil {
		for name, v := range vars {
			walkKeyOrder(v, []interface{}{name}, l.order, out.add, 1)
		}
	}
	for name, sub := range l.pathOrder {
		out[name] = sub
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// walkKeyOrder records, with record, the order of each dict under v that
// order (by the dict's identity) holds.
func walkKeyOrder(v interface{}, path []interface{}, order map[uintptr][]string, record func([]interface{}, []string), depth int) {
	if depth > maxLiteralDepth {
		return
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if keys, ok := order[reflect.ValueOf(x).Pointer()]; ok && len(keys) > 1 && sameKeys(keys, x) {
			record(path, keys)
		}
		for k, child := range x {
			walkKeyOrder(child, append(append([]interface{}(nil), path...), k), order, record, depth+1)
		}
	case []interface{}:
		if cap(x) > 0 {
			if keys, ok := order[reflect.ValueOf(x).Pointer()]; ok && isTupleMark(keys) {
				record(path, TupleMark)
			}
		}
		for i, child := range x {
			walkKeyOrder(child, append(append([]interface{}(nil), path...), i), order, record, depth+1)
		}
	}
}

// sameKeys reports whether keys are m's keys.
func sameKeys(keys []string, m map[string]interface{}) bool {
	if len(keys) != len(m) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// recordOrder records m's keys in written order, for KeyOrder.
func (p *pyLiteralParser) recordOrder(m map[string]interface{}, keys []string) {
	if p.order != nil && len(keys) > 1 {
		p.order[reflect.ValueOf(m).Pointer()] = keys
	}
}

// jsonKeyOrder records the written order of the objects in data, the JSON
// text that loaded as the variables v, with record (path [] is the top
// level).
func jsonKeyOrder(data []byte, v interface{}, record func([]interface{}, []string)) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var walk func(v interface{}, path []interface{}, depth int) bool
	walk = func(v interface{}, path []interface{}, depth int) bool {
		tok, err := dec.Token()
		if err != nil || depth > maxLiteralDepth {
			return false
		}
		d, isDelim := tok.(json.Delim)
		if !isDelim {
			return true
		}
		switch d {
		case '{':
			m, _ := v.(map[string]interface{})
			var keys []string
			seen := map[string]bool{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return false
				}
				k, _ := kt.(string)
				if !seen[k] {
					seen[k] = true
					keys = append(keys, k)
				}
				if !walk(m[k], append(append([]interface{}(nil), path...), k), depth+1) {
					return false
				}
			}
			if _, err := dec.Token(); err != nil {
				return false
			}
			if m != nil && len(keys) > 1 && sameKeys(keys, m) {
				record(path, keys)
			}
		case '[':
			l, _ := v.([]interface{})
			for i := 0; dec.More(); i++ {
				var item interface{}
				if i < len(l) {
					item = l[i]
				}
				if !walk(item, append(append([]interface{}(nil), path...), i), depth+1) {
					return false
				}
			}
			if _, err := dec.Token(); err != nil {
				return false
			}
		}
		return true
	}
	walk(v, nil, 0)
}

// yamlKeyOrder records the written order of the mappings in data, the YAML
// text that loaded as v, with record (path [] is the top level). A mapping
// with a << merge key, or with a key that isn't a string, is left out.
func yamlKeyOrder(data []byte, v interface{}, record func([]interface{}, []string)) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || doc.Kind == 0 {
		return
	}
	dedupeYAMLKeys(&doc, map[*yaml.Node]bool{})
	var walk func(n *yaml.Node, v interface{}, path []interface{}, depth int)
	walk = func(n *yaml.Node, v interface{}, path []interface{}, depth int) {
		if n == nil || depth > maxLiteralDepth {
			return
		}
		switch n.Kind {
		case yaml.DocumentNode:
			if len(n.Content) == 1 {
				walk(n.Content[0], v, path, depth)
			}
		case yaml.AliasNode:
			walk(n.Alias, v, path, depth+1)
		case yaml.MappingNode:
			m, ok := v.(map[string]interface{})
			if !ok {
				return
			}
			var keys []string
			known := true
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || k.Value == "<<" && k.Style == 0 {
					known = false
					continue
				}
				keys = append(keys, k.Value)
				walk(n.Content[i+1], m[k.Value], append(append([]interface{}(nil), path...), k.Value), depth+1)
			}
			if known && len(keys) > 1 && sameKeys(keys, m) {
				record(path, keys)
			}
		case yaml.SequenceNode:
			l, ok := v.([]interface{})
			if !ok {
				return
			}
			for i, c := range n.Content {
				if i < len(l) {
					walk(c, l[i], append(append([]interface{}(nil), path...), i), depth+1)
				}
			}
		}
	}
	walk(&doc, v, nil, 0)
}
