package compiled

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/functions/match"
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
// the value of key with it. The template= and group= sources (the results
// of another template or group) are not supported (#306): the compiler
// warns, and the record is kept.
type groupLookup struct {
	key      interface{}
	name     interface{}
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
		addField: vals["add_field"],
		replace:  vals["replace"],
		update:   vals["update"],
	}, nil
}

// lookupTable returns the lookup table named name: a ParseOptions.Lookups
// table, else the template's <lookup> of that name.
func (r *Runtime) lookupTable(name string) (map[string]interface{}, bool) {
	if t, ok := r.runtimeLookups[name]; ok {
		return t, true
	}
	if r.compiled != nil {
		for _, lookup := range r.compiled.Lookups {
			if lookup.Name == name {
				t, ok := lookup.Data.(map[string]interface{})
				return t, ok
			}
		}
	}
	return nil, false
}

// run runs the lookup on one record, as TTP's does: data is changed in
// place and returned. An error is the Python exception TTP raises.
func (lk *groupLookup) run(r *Runtime, data map[string]interface{}) (map[string]interface{}, error) {
	if !truthy(lk.name) {
		// No table: TTP does nothing (or, with template= or group=,
		// reads other results, which gottp doesn't support, #306).
		return data, nil
	}
	name := call.Str(lk.name)
	path := strings.Split(name, ".")
	for i := range path {
		path[i] = strings.TrimSpace(path[i])
	}
	// TTP walks the path from its lookups with dict.get(i, {}).
	var lookupData interface{} = map[string]interface{}{}
	if t, ok := r.lookupTable(path[0]); ok {
		lookupData, path = t, path[1:]
	} else if t, ok := r.lookupTable(name); ok {
		// gottp also finds a lookup named "a.b" (as the match function
		// lookup does); TTP never does.
		lookupData, path = t, nil
	} else {
		path = nil
	}
	for _, p := range path {
		m, ok := lookupData.(map[string]interface{})
		if !ok {
			return nil, noAttrRaw(lookupData, "get")
		}
		next, found := m[p]
		if !found {
			next = map[string]interface{}{}
		}
		lookupData = next
	}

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
		tableKey, err := lookupTableKey(value)
		if err != nil {
			return nil, err
		}
		v, ok := table[tableKey]
		if !ok {
			return data, nil
		}
		// The value is a copy: an edit to the record must not edit the
		// table, which every parse shares.
		found = match.DeepCopyValue(v)
	}
	switch {
	case truthy(lk.addField):
		data[pyKeyName(lk.addField)] = found
	case lk.update == true:
		if m, ok := found.(map[string]interface{}); ok {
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

// lookupTableKey is the key of a lookup table (whose keys gottp holds as
// strings) that a record's value finds. A value Python can't hash fails as
// in TTP.
func lookupTableKey(v interface{}) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case []interface{}, map[string]interface{}:
		return "", pyExc("TypeError", "unhashable type: '%s'", pyTypeName(v))
	}
	return pyKeyName(v), nil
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
