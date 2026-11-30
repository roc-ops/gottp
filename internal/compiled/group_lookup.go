package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/variable"
)

// groupLookup is a group's lookup= attribute or functions="lookup(...)", a
// port of Python TTP 0.10.1's group function (ttp/group/lookup.py):
//
//	lookup(data, key, name=None, template=None, group=None,
//	       add_field=False, replace=True, update=False)
//
// It looks the record's value of key up in the <lookup> table name (a
// dotted path into the lookups, as for the match function lookup) and, when
// it is found, adds it as the field add_field, or with update=True merges a
// dict it found into the record, or else (replace, the default) replaces
// the value of key with it. Without name=, template= or group= takes the
// table from parse results (resultsLookupData, #306).
type groupLookup struct {
	key      interface{}
	name     interface{}
	source   lookupSource
	addField interface{}
	replace  interface{}
	update   interface{}
}

// newGroupLookup reads a lookup() call, binding its arguments to lookup()'s
// signature (groupSignatures) as Python's call does. A call Python can't
// bind gives the TypeError TTP raises when it runs.
func newGroupLookup(c *call.Call) (*groupLookup, error) {
	fs := groupSignatures["lookup"]
	vals, _, err := fs.sig.Bind(fs.py, c.Args, c.Kwargs)
	if err != nil {
		return nil, fmt.Errorf("TypeError: %w", err)
	}
	return &groupLookup{
		key:      vals["key"],
		name:     vals["name"],
		source:   lookupSource{template: vals["template"], group: vals["group"]},
		addField: vals["add_field"],
		replace:  vals["replace"],
		update:   vals["update"],
	}, nil
}

// lookupTable returns the lookup table named name, with the keys of its
// data that aren't Python strings: a ParseOptions.Lookups table (whose
// keys are all strings), else the template's <lookup> of that name.
func (r *Runtime) lookupTable(name string) (map[string]interface{}, variable.PyKeys, bool) {
	if t, ok := r.runtimeLookups[name]; ok {
		return t, nil, true
	}
	if r.compiled != nil {
		for _, lookup := range r.compiled.Lookups {
			if lookup.Name == name {
				t, ok := lookup.Data.(map[string]interface{})
				return t, lookup.PyKeys, ok
			}
		}
	}
	return nil, nil, false
}

// run runs the lookup on one record, as TTP's does: data is changed in
// place and returned. An error is the Python exception TTP raises.
func (lk *groupLookup) run(r *Runtime, data map[string]interface{}) (map[string]interface{}, error) {
	if lk.source.active(lk.name) {
		table, get, err := r.resultsLookupData(lk.source, true)
		if err != nil {
			return nil, err
		}
		return lk.apply(data, table, nil, nil, nil, get, r.keyOrder)
	}
	if !truthy(lk.name) {
		// No table: TTP does nothing.
		return data, nil
	}
	name := call.Str(lk.name)
	path := strings.Split(name, ".")
	for i := range path {
		path[i] = strings.TrimSpace(path[i])
	}
	// TTP walks the path from its lookups with dict.get(i, {}).
	var lookupData interface{} = map[string]interface{}{}
	var pyKeys variable.PyKeys
	if t, keys, ok := r.lookupTable(path[0]); ok {
		lookupData, pyKeys, path = t, keys, path[1:]
	} else if t, keys, ok := r.lookupTable(name); ok {
		// gottp also finds a lookup named "a.b" (as the match function
		// lookup does); TTP never does.
		lookupData, pyKeys, path = t, keys, nil
	} else {
		path = nil
	}
	for i, p := range path {
		m, ok := lookupData.(map[string]interface{})
		if !ok {
			return nil, noAttrRaw(lookupData, "get")
		}
		next, found := pyKeys.Get(m, path[:i], p)
		if !found {
			// TTP's dict.get(i, {}): a key that isn't there, or isn't
			// the string i (the int 1 for "1"), gives an empty table.
			next, pyKeys = map[string]interface{}{}, nil
		}
		lookupData = next
	}

	return lk.apply(data, lookupData, pyKeys, path, r.sharedCopies, nil, r.keyOrder)
}

// apply is the rest of TTP's lookup, on the lookup data it found at path
// (whose non-string keys are pyKeys). copies shares the copies of a
// <lookup> table's values within the parse; it is nil for a table from
// parse results, whose values are copied each time (they change as the
// parse goes on). get, when not nil, finds a key in a table from parse
// results with dynamic_path_key_to_int (resultsGetter), in place of
// pyKeys.
func (lk *groupLookup) apply(data map[string]interface{}, lookupData interface{}, pyKeys variable.PyKeys, path []string, copies *match.SharedCopies, get resultsGet, ko *keyorder.Table) (map[string]interface{}, error) {
	// TTP: found_value = lookup_data[data[key]] when lookup_data is a dict;
	// a KeyError keeps the record as it is.
	var found interface{}
	if table, ok := lookupData.(map[string]interface{}); ok {
		key, ok := lk.key.(string)
		if !ok {
			return data, nil
		}
		value, ok := data[key]
		if !ok {
			return data, nil
		}
		switch value.(type) {
		case []interface{}, map[string]interface{}:
			return nil, pyExc("TypeError", "unhashable type: '%s'", pyTypeName(value))
		}
		// The key is found by its Python value: the int 1 finds the
		// key 1 only, not the key "1", as in TTP.
		v, ok := pyKeys.Get(table, path, value)
		if get != nil {
			var err error
			if v, ok, err = get(table, value); err != nil {
				return nil, err
			}
		}
		if !ok {
			return data, nil
		}
		// The value is a copy: an edit to the record must not edit the
		// table, which every parse shares. The records of one parse
		// share it, as in TTP they share the table's dict (#293).
		if copies != nil {
			found = copies.Share(nil, v)
		} else {
			found = deepCopyValue(v)
			ko.CarryDeep(found, v)
		}
	}
	switch {
	case truthy(lk.addField):
		data[pyKeyName(lk.addField)] = found
	case lk.update == true:
		if m, ok := found.(map[string]interface{}); ok {
			ko.Update(data, m)
			for k, v := range m {
				data[k] = v
			}
			break
		}
		if truthy(lk.replace) {
			data[pyKeyName(lk.key)] = found
		}
	case truthy(lk.replace):
		data[pyKeyName(lk.key)] = found
	}
	return data, nil
}

// pyKeyName is the result key a Python value makes, as JSON writes a dict
// key: a string is itself, True is "true" and None "null".
func pyKeyName(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(v)
}
