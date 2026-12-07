package yang

import (
	"fmt"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// A group's dynamic path segment ({{ k }}) takes the variable out of the
// record: the output holds its value as a key, not as a field (#713). The
// runtime puts the value back into the copy of the record it validates
// only where the schema can judge it (PathVarChecked): a leaf the bound
// node defines (a key of the bound list included), or a key of a list
// above the bound node, which the output's key at that level stands for.
// A value put back that the bound node doesn't define is checked against
// that list's key leaf (RecordOptions.PathVar, pathVarAliases).
//
// A map a dynamic segment made (results "port" → {"3": {...}, "4": ...})
// sits where a bound parent's record holds the list node port. It is that
// list's entries keyed by the variable (RecordOptions.DynamicKeys): each
// entry is validated as a list entry with its key leaf filled from the
// variable's value, so a bad key or value is still reported.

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

// ancestorKey is the key leaf named name of the nearest list above entry
// that has one, or nil.
func ancestorKey(entry *yang.Entry, name string) *yang.Entry {
	for p := entry.Parent; p != nil; p = p.Parent {
		for _, k := range keyNames(p) {
			if k == name {
				if leaf, ok := lookupChild(p, name); ok {
					return leaf
				}
			}
		}
	}
	return nil
}

// PathVarChecked reports whether a group bound to yangPath has its path
// variable name validated with its records: when the node defines a leaf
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
	return ancestorKey(entry, name) != nil
}

// pathVarAliases notes, for the record rec of item item, the fields that
// are path values put back (RecordOptions.PathVar) which entry doesn't
// define but a list above it has as a key: they are checked against that
// key leaf.
func (w *walker) pathVarAliases(item int, rec map[string]interface{}, entry *yang.Entry) {
	if w.pathVar == nil || entry == nil {
		return
	}
	for name := range rec {
		if _, ok := lookupChild(entry, name); ok || !w.pathVar(rec, name) {
			continue
		}
		if leaf := ancestorKey(entry, name); leaf != nil {
			if w.aliases == nil {
				w.aliases = map[int]map[string]*yang.Entry{}
			}
			if w.aliases[item] == nil {
				w.aliases[item] = map[string]*yang.Entry{}
			}
			w.aliases[item][name] = leaf
		}
	}
}

// alias is the key leaf a record's field name is checked against
// (pathVarAliases), at a record's own level only.
func (w *walker) alias(s scope, name string) (*yang.Entry, bool) {
	if s.top != "" || w.aliases == nil {
		return nil, false
	}
	e, ok := w.aliases[s.item][name]
	return e, ok
}

// keyedEntries reports whether m, the value of the list node entry, is a
// map a dynamic path segment made (RecordOptions.DynamicKeys) whose
// variable is entry's one key, and if so returns its entries, in key
// order, each with its key leaf filled from the variable's value, and
// the entries' own maps in the data (nil for a value that is no map),
// which their findings are located in. Any value that is not a map is
// returned as is.
func (w *walker) keyedEntries(m map[string]interface{}, entry *yang.Entry) ([]interface{}, []map[string]interface{}, bool) {
	if w.dynKeys == nil || !entry.IsList() {
		return nil, nil, false
	}
	keys := keyNames(entry)
	if len(keys) != 1 {
		return nil, nil, false
	}
	name, vals, ok := w.dynKeys(m)
	if !ok || name != keys[0] {
		return nil, nil, false
	}
	mk := make([]string, 0, len(m))
	for k := range m {
		if _, ok := vals[k]; !ok {
			return nil, nil, false // a key no dynamic segment made
		}
		mk = append(mk, k)
	}
	sort.Strings(mk)
	out := make([]interface{}, 0, len(mk))
	origs := make([]map[string]interface{}, 0, len(mk))
	for _, k := range mk {
		e, ok := m[k].(map[string]interface{})
		origs = append(origs, e)
		if !ok {
			out = append(out, m[k])
			continue
		}
		if _, has := e[name]; !has {
			c := make(map[string]interface{}, len(e)+1)
			for f, x := range e {
				c[f] = x
			}
			c[name] = vals[k]
			e = c
		}
		out = append(out, e)
	}
	return out, origs, true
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
