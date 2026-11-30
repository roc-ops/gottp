package variable

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"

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
// schema and a macro must tell from a tuple. The loader knows it by its
// type (pyTuple), never by its address: a list may get the memory of a
// tuple a later line replaced.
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

// HasTuples reports whether o marks any list as a tuple.
func (o KeyOrder) HasTuples() bool {
	for _, keys := range o {
		if isTupleMark(keys) {
			return true
		}
	}
	return false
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

// Keep drops the order of every variable keep doesn't hold, but for its
// tuple marks when tuples is set.
func (o VarsOrder) Keep(keep map[string]bool, tuples bool) {
	for name, sub := range o {
		if keep[name] {
			continue
		}
		if tuples && sub.HasTuples() {
			marks := KeyOrder{}
			for path, keys := range sub {
				if isTupleMark(keys) {
					marks[path] = keys
				}
			}
			o[name] = marks
			continue
		}
		delete(o, name)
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
		if out[name] == nil {
			out[name] = sub
			continue
		}
		for k, keys := range sub {
			out[name][k] = keys
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// dictOrders holds, while a python literal loads, each dict's keys in
// written order, by the dict's identity. An entry holds its dict, so the
// dict stays alive as long as the entry: a dict a later line replaces
// can't free its memory for another dict, which would take its order.
// The entry at tuplesSeen, which is no dict's address, marks a load that
// read a tuple (a pyTuple).
type dictOrders map[uintptr]dictOrder

const tuplesSeen uintptr = 0

type dictOrder struct {
	m    map[string]interface{}
	keys []string
}

// keys returns the written order of m's keys, if recorded.
func (o dictOrders) keys(m map[string]interface{}) ([]string, bool) {
	e, ok := o[reflect.ValueOf(m).Pointer()]
	if !ok || reflect.ValueOf(e.m).Pointer() != reflect.ValueOf(m).Pointer() || !sameKeys(e.keys, m) {
		return nil, false
	}
	return e.keys, true
}

// pyTuple is a python literal's tuple while the loader tracks tuples (see
// KeyOrder): convertTuples makes it a []interface{}, as gottp's values
// hold tuples, once walkTuples or walkKeyOrder has recorded its path.
type pyTuple []interface{}

// walkKeyOrder records, with record, the order of each dict under v that
// order holds, and TupleMark for each pyTuple.
func walkKeyOrder(v interface{}, path []interface{}, order dictOrders, record func([]interface{}, []string), depth int) {
	if depth > maxLiteralDepth {
		return
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if keys, ok := order.keys(x); ok && len(keys) > 1 {
			record(path, keys)
		}
		for k, child := range x {
			walkKeyOrder(child, append(append([]interface{}(nil), path...), k), order, record, depth+1)
		}
	case pyTuple:
		record(path, TupleMark)
		for i, child := range x {
			walkKeyOrder(child, append(append([]interface{}(nil), path...), i), order, record, depth+1)
		}
	case []interface{}:
		for i, child := range x {
			walkKeyOrder(child, append(append([]interface{}(nil), path...), i), order, record, depth+1)
		}
	}
}

// walkTuples records, with record, TupleMark at the path of each pyTuple
// under v.
func walkTuples(v interface{}, path []interface{}, record func([]interface{}, []string), depth int) {
	walkKeyOrder(v, path, nil, func(path []interface{}, keys []string) {
		if isTupleMark(keys) {
			record(path, keys)
		}
	}, depth)
}

// convertTuples makes each pyTuple under v a []interface{}, in place in
// v's dicts and lists, and returns v (as a []interface{} when it is a
// pyTuple). A value reached twice (b = a) is converted once.
func convertTuples(v interface{}, depth int) interface{} {
	if depth > maxLiteralDepth {
		return v
	}
	switch x := v.(type) {
	case map[string]interface{}:
		for k, child := range x {
			switch child.(type) {
			case map[string]interface{}, []interface{}, pyTuple:
				x[k] = convertTuples(child, depth+1)
			}
		}
	case pyTuple:
		return convertTuples([]interface{}(x), depth)
	case []interface{}:
		for i, child := range x {
			switch child.(type) {
			case map[string]interface{}, []interface{}, pyTuple:
				x[i] = convertTuples(child, depth+1)
			}
		}
	}
	return v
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

// yamlFlatPairs returns the key and value nodes of the mapping n as
// PyYAML's flatten_mapping orders them: the pairs each << merges (a
// mapping's, flattened; a sequence's mappings', last first), then n's own.
// known is false when a key isn't a string.
func yamlFlatPairs(n *yaml.Node, depth int) (pairs [][2]*yaml.Node, known bool) {
	known = true
	if depth > maxLiteralDepth {
		return nil, false
	}
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, false
	}
	var merge, own [][2]*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if isYAMLMergeKey(k) {
			for v != nil && v.Kind == yaml.AliasNode {
				v = v.Alias
			}
			switch {
			case v == nil:
				known = false
			case v.Kind == yaml.MappingNode:
				p, ok := yamlFlatPairs(v, depth+1)
				merge = append(merge, p...)
				known = known && ok
			case v.Kind == yaml.SequenceNode:
				var subs [][][2]*yaml.Node
				for _, item := range v.Content {
					p, ok := yamlFlatPairs(item, depth+1)
					subs = append(subs, p)
					known = known && ok
				}
				for j := len(subs) - 1; j >= 0; j-- {
					merge = append(merge, subs[j]...)
				}
			default:
				known = false
			}
			continue
		}
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
			known = false
			continue
		}
		own = append(own, [2]*yaml.Node{k, v})
	}
	return append(merge, own...), known
}

// recordOrder records m's keys in written order, for KeyOrder.
func (p *pyLiteralParser) recordOrder(m map[string]interface{}, keys []string) {
	if p.order != nil && len(keys) > 1 {
		p.order[reflect.ValueOf(m).Pointer()] = dictOrder{m: m, keys: keys}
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
			// PyYAML's flatten_mapping puts the pairs a << merges before
			// the mapping's own, and a dict keeps a key where it first
			// came, with its last value (#414).
			pairs, known := yamlFlatPairs(n, 0)
			var keys []string
			last := map[string]*yaml.Node{}
			for _, p := range pairs {
				if _, seen := last[p[0].Value]; !seen {
					keys = append(keys, p[0].Value)
				}
				last[p[0].Value] = p[1]
			}
			for _, k := range keys {
				walk(last[k], m[k], append(append([]interface{}(nil), path...), k), depth+1)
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

// SharedOrders is a VarsOrder as a saved template holds it: each distinct
// KeyOrder once, in Shapes, and in Names[i] the variables (or lookup
// rows) whose KeyOrder is Shapes[i]. A large <lookup> table's rows mostly
// have one shape, which a VarsOrder would repeat for each row (#414):
// that shape, Shapes[Rest-1] when Rest isn't 0, lists no names, and is
// the KeyOrder of every name of the data whose value is a dict or a list
// and that no other shape lists nor None does (None: those without one).
type SharedOrders struct {
	Shapes [][]OrderPath
	Names  [][]string
	Rest   int      `json:",omitempty" yaml:",omitempty"`
	None   []string `json:",omitempty" yaml:",omitempty"`
}

// OrderPath is one entry of a KeyOrder: a path and its dict's keys.
type OrderPath struct {
	Path string   `json:"P" yaml:"p"`
	Keys []string `json:"K" yaml:"k"`
}

// Share returns o, the order of the values of data (a variables' or a
// lookup table's dict), as a SharedOrders; nil for an empty o. The result
// doesn't depend on map order.
func (o VarsOrder) Share(data map[string]interface{}) *SharedOrders {
	if len(o) == 0 {
		return nil
	}
	names := make([]string, 0, len(o))
	for name := range o {
		names = append(names, name)
	}
	sort.Strings(names)
	s := &SharedOrders{}
	byShape := map[string]int{}
	for _, name := range names {
		sub := o[name]
		key := shapeKey(sub)
		i, ok := byShape[key]
		if !ok {
			i = len(s.Shapes)
			byShape[key] = i
			s.Shapes = append(s.Shapes, orderPaths(sub))
			s.Names = append(s.Names, nil)
		}
		s.Names[i] = append(s.Names[i], name)
	}
	// The shape with the most names is the rest: it lists only its names
	// that data doesn't hold as a dict or list, and None lists those of
	// data's names with such a value that have no order.
	rest := 0
	for i := range s.Names {
		if len(s.Names[i]) > len(s.Names[rest]) {
			rest = i
		}
	}
	if len(s.Names[rest]) > 1 {
		for name, v := range data {
			if _, ok := o[name]; !ok && isContainer(v) {
				s.None = append(s.None, name)
			}
		}
		sort.Strings(s.None)
		s.Rest = rest + 1
		var listed []string
		for _, name := range s.Names[rest] {
			if v, ok := data[name]; !ok || !isContainer(v) {
				listed = append(listed, name)
			}
		}
		s.Names[rest] = listed
	}
	return s
}

// Expand returns the VarsOrder s holds, nil for a nil s; data is the
// value Share was given. The names of one shape share its KeyOrder, which
// must not change.
func (s *SharedOrders) Expand(data map[string]interface{}) VarsOrder {
	if s == nil {
		return nil
	}
	o := VarsOrder{}
	shapes := make([]KeyOrder, len(s.Shapes))
	for i, paths := range s.Shapes {
		shapes[i] = make(KeyOrder, len(paths))
		for _, p := range paths {
			shapes[i][p.Path] = p.Keys
		}
	}
	for i, names := range s.Names {
		if i >= len(shapes) {
			break
		}
		for _, name := range names {
			o[name] = shapes[i]
		}
	}
	if s.Rest > 0 && s.Rest <= len(shapes) {
		none := make(map[string]bool, len(s.None))
		for _, name := range s.None {
			none[name] = true
		}
		for name, v := range data {
			if _, listed := o[name]; !listed && !none[name] && isContainer(v) {
				o[name] = shapes[s.Rest-1]
			}
		}
	}
	return o
}

// isContainer reports whether v is a dict or a list.
func isContainer(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return true
	}
	return false
}

// orderPaths is o's entries, sorted by path.
func orderPaths(o KeyOrder) []OrderPath {
	out := make([]OrderPath, 0, len(o))
	for p, keys := range o {
		out = append(out, OrderPath{Path: p, Keys: keys})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// shapeKey is a text that two KeyOrders have alike when they hold the
// same orders.
func shapeKey(o KeyOrder) string {
	paths := make([]string, 0, len(o))
	for p := range o {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(strconv.Quote(p))
		for _, k := range o[p] {
			b.WriteByte(' ')
			b.WriteString(strconv.Quote(k))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
