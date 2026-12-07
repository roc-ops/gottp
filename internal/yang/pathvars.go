package yang

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/internal/call"
)

// A group's dynamic path segment ({{ k }}) takes the variable out of the
// record: the output holds its value as a key, not as a field (#713). The
// runtime puts the value back into the copy of the record it validates
// only where the schema can judge it
// (PathVarChecked): a leaf the bound node defines (a key of the bound list
// included), or a key of a list above the bound node. A value put back is
// judged as the key it is in the output: its string (as the path got it),
// read as the leaf's type (keyValue), so "3" and 3 make the same key and
// 3.0 (key "3.0") is no uint8.
// One the bound node doesn't define is checked against the key leaf of
// the list its segment belongs to in the group's path (PathVarPlan,
// RecordOptions.PathKeys); where the path can't be matched to the schema,
// it is reported as a field the node doesn't define, as before.
//
// A map a dynamic segment made (results "port" → {"3": {...}, "4": ...})
// sits where a bound parent's record holds the list node port. It is that
// list's entries keyed by the variable (RecordOptions.DynamicKeys): each
// entry is validated as a list entry with its key leaf set to the map key,
// read as the key leaf's type, so a bad key or value is still reported.
// An entry that holds the key leaf with another value is no entry of it:
// the map is then judged as before.

// keyNames is the names of entry's keys, without a module prefix.
func keyNames(entry *yang.Entry) []string {
	if entry == nil || !entry.IsList() || entry.Key == "" {
		return nil
	}
	var out []string
	for _, k := range strings.Fields(entry.Key) {
		if _, name, ok := strings.Cut(k, ":"); ok {
			k = name
		}
		out = append(out, k)
	}
	return out
}

// ancestorKey reports whether a list above entry has a key named name.
func ancestorKey(entry *yang.Entry, name string) bool {
	for p := entry.Parent; p != nil; p = p.Parent {
		for _, k := range keyNames(p) {
			if k == name {
				return true
			}
		}
	}
	return false
}

// PathVarChecked reports whether a group bound to yangPath has its path
// variable name put back into its records: when the node defines a leaf
// of that name (its list's keys included), or a list above the node has
// a key of that name. Otherwise putting it back would only give a false
// "not defined" (#713).
func (v *Validator) PathVarChecked(yangPath, name string) bool {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return false
	}
	if _, ok := lookupChild(entry, name); ok {
		return true
	}
	return ancestorKey(entry, name)
}

// PathKeys maps a path variable of a group to the key leaf of the list
// above the bound node that its path segment is the key of (PathVarPlan).
type PathKeys map[string]*yang.Entry

// wholeVar is the variable of seg when seg is one variable and nothing
// else, or "".
func wholeVar(seg string) string {
	s := strings.TrimSpace(seg)
	if !strings.HasPrefix(s, "{{") || !strings.HasSuffix(s, "}}") {
		return ""
	}
	name := strings.TrimSpace(s[2 : len(s)-2])
	if name == "" || strings.ContainsAny(name, "{} \t") {
		return ""
	}
	return name
}

// PathVarPlan matches the path segments segs of a group bound to yangPath
// (formatters included) to the schema, from the bound node up: a
// container is its name's segment, and a list above the node its name's
// segment followed by its key's (the bound list may also be its name's
// segment alone). It returns, for each segment that is one variable and
// the key of a list above the node with one key, that key leaf. When the
// path doesn't match the schema exactly, it returns nil: no variable is
// mapped (#713).
func (v *Validator) PathVarPlan(yangPath string, segs []string) PathKeys {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return nil
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		names[i] = strings.TrimRight(s, "*")
	}
	var out PathKeys
	i := len(names) - 1
	for e := entry; e != nil && e.Parent != nil && i >= 0; e = e.Parent {
		if e.IsChoice() || e.IsCase() {
			continue
		}
		switch {
		case e.IsList() && i >= 1 && names[i-1] == e.Name:
			if e != entry {
				if k := keyNames(e); len(k) == 1 {
					if name := wholeVar(names[i]); name != "" {
						if leaf, ok := lookupChild(e, k[0]); ok && name == k[0] {
							if out == nil {
								out = PathKeys{}
							}
							out[name] = leaf
						}
					}
				}
			}
			i -= 2
		case names[i] == e.Name && (!e.IsList() || e == entry):
			i--
		default:
			return nil
		}
	}
	if i >= 0 {
		return nil
	}
	return out
}

// keyValue is the value a key string s of the output stands for, as a
// leaf of yangType: s read as a number of an integer or decimal64 type,
// or as a boolean, and s itself for any other type or when it doesn't
// read as one (which the type check then reports). A union takes its
// first member type that s reads as and accepts.
func (v *Validator) keyValue(s string, yangType *yang.YangType, entry *yang.Entry) interface{} {
	if yangType == nil {
		return s
	}
	switch yangType.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64:
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	case yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n
		}
	case yang.Ydecimal64:
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	case yang.Ybool:
		switch s {
		case "true":
			return true
		case "false":
			return false
		}
	case yang.Yunion:
		for _, m := range yangType.Type {
			if val := v.keyValue(s, m, entry); v.validateValueType(val, m, entry, false) {
				return val
			}
		}
	}
	return s
}

// leafKeyValue is keyValue for the leaf entry (a leafref's target type).
func (v *Validator) leafKeyValue(s string, leaf *yang.Entry) interface{} {
	typ, typEntry := v.effectiveType(leaf)
	return v.keyValue(s, typ, typEntry)
}

// pathVarRecord notes, for the record rec of item item, the path values
// put back (RecordOptions.PathVar) which entry doesn't define but whose
// segment is the key of a list above it (PathKeys), which are checked
// against that key leaf; and returns rec with each path value it judges
// read as the key it is in the output (keyValue): a copy, or rec when
// there is none.
func (w *walker) pathVarRecord(item int, rec map[string]interface{}, entry *yang.Entry) map[string]interface{} {
	if w.pathVar == nil || entry == nil {
		return rec
	}
	var out map[string]interface{}
	for name, val := range rec {
		if !w.pathVar(rec, name) {
			continue
		}
		leaf, ok := lookupChild(entry, name)
		if !ok {
			if leaf = w.pathKeys[name]; leaf == nil {
				continue
			}
			if w.aliases == nil {
				w.aliases = map[int]map[string]*yang.Entry{}
			}
			if w.aliases[item] == nil {
				w.aliases[item] = map[string]*yang.Entry{}
			}
			w.aliases[item][name] = leaf
		}
		switch val.(type) {
		case map[string]interface{}, []interface{}, nil:
			continue
		}
		if leaf.Type == nil {
			continue
		}
		if kv := w.v.leafKeyValue(call.Str(val), leaf); !sameScalar(kv, val) {
			if out == nil {
				out = make(map[string]interface{}, len(rec))
				for k, x := range rec {
					out[k] = x
				}
			}
			out[name] = kv
		}
	}
	if out == nil {
		return rec
	}
	return out
}

// alias is the key leaf a record's field name is checked against
// (pathVarRecord), at a record's own level only.
func (w *walker) alias(s scope, name string) (*yang.Entry, bool) {
	if s.top != "" || w.aliases == nil {
		return nil, false
	}
	e, ok := w.aliases[s.item][name]
	return e, ok
}

// keyedSet is the entries of a map a dynamic path segment made, in key
// order: each value with its key leaf set (values), the entry's own map
// in the data, which its findings are located in (origs; nil for a value
// that is no map), and its key (labels).
type keyedSet struct {
	values []interface{}
	origs  []map[string]interface{}
	labels []string
}

// keyedEntries reports whether m, the value of the list node entry, is a
// map a dynamic path segment made (RecordOptions.DynamicKeys) whose
// variable is entry's one key, and if so returns its entries, each with
// its key leaf set to the map key read as the leaf's type. An entry that
// holds the key leaf with a value whose string isn't its map key makes m
// no such map. Any value that is not a map is returned as is.
func (w *walker) keyedEntries(m map[string]interface{}, entry *yang.Entry) (*keyedSet, bool) {
	if w.dynKeys == nil || !entry.IsList() {
		return nil, false
	}
	keys := keyNames(entry)
	if len(keys) != 1 {
		return nil, false
	}
	name, vals, ok := w.dynKeys(m)
	if !ok || name != keys[0] {
		return nil, false
	}
	leaf, ok := lookupChild(entry, name)
	if !ok {
		return nil, false
	}
	mk := make([]string, 0, len(m))
	for k := range m {
		if _, ok := vals[k]; !ok {
			return nil, false // a key no dynamic segment made
		}
		if e, ok := m[k].(map[string]interface{}); ok {
			if own, has := e[name]; has && call.Str(own) != k {
				return nil, false // the entry says another key
			}
		}
		mk = append(mk, k)
	}
	sort.Strings(mk)
	ks := &keyedSet{}
	for _, k := range mk {
		e, ok := m[k].(map[string]interface{})
		ks.origs = append(ks.origs, e)
		ks.labels = append(ks.labels, k)
		if !ok {
			ks.values = append(ks.values, m[k])
			continue
		}
		c := make(map[string]interface{}, len(e)+1)
		for f, x := range e {
			c[f] = x
		}
		c[name] = w.v.leafKeyValue(k, leaf)
		ks.values = append(ks.values, c)
	}
	return ks, true
}

// checkAliasType checks the type of the path value name of a record
// against key, the key leaf of a list above the record's node (its
// restrictions are checked with the other fields', validateConstraints).
func (w *walker) checkAliasType(name string, value interface{}, key *yang.Entry, s scope) {
	typ, typEntry := w.v.effectiveType(key)
	if typ == nil {
		return
	}
	if !w.v.validateValueType(value, typ, typEntry, w.strict) {
		got, expected := describeMismatch(value, typ)
		msg := fmt.Sprintf("Field '%s' has %s, expected %s", name, got, expected)
		if s.index >= 0 {
			msg = fmt.Sprintf("Field '%s' has %s in item %d, expected %s", name, got, s.index, expected)
		}
		w.fail(s, name, msg)
	}
}

// sameScalar reports whether a and b are the same value: equal numbers of
// any Go type, or equal otherwise.
func sameScalar(a, b interface{}) bool {
	if x, y := exactInt(a), exactInt(b); x != nil && y != nil {
		return x.Cmp(y) == 0
	}
	if exactInt(a) != nil || exactInt(b) != nil {
		return false
	}
	if a == nil || b == nil || !reflect.TypeOf(a).Comparable() || !reflect.TypeOf(b).Comparable() {
		return false
	}
	return a == b
}

// firstMap is the first map of v, a list of records, or nil.
func firstMap(v interface{}) map[string]interface{} {
	if l, ok := v.([]interface{}); ok {
		for _, x := range l {
			if m, ok := x.(map[string]interface{}); ok {
				return m
			}
		}
	}
	return nil
}
