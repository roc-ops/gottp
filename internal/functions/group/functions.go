package group

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/cerberus"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pyipaddr"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// Function represents a group function
type Function func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// InternalKey is the kwargs key under which the pipeline passes gottp's own
// arguments to a built-in group function (an *Internal). Every other key
// of kwargs is a template variable. A template variable's name never
// starts with a NUL in practice, so no variable collides with it; the
// functions that read template variables from kwargs skip it all the same
// (templateVar).
const InternalKey = "\x00gottp"

// Internal holds what the pipeline passes a built-in group function
// besides the template variables.
type Internal struct {
	// Args are the call's arguments as Python values, bound to the
	// function's signature (nil for a direct call, which reads args).
	Args []interface{}
	// Intlist is to_int's intlist=True; HasIntlist reports that the
	// pipeline bound it.
	Intlist, HasIntlist bool
	// RecordedVars are the parse-wide recorded variables (TTP's
	// global_vars), which set and sformat read and record writes.
	RecordedVars map[string]interface{}
	// DatumVars are the datum's variables (TTP's _ttp_["vars"]), which
	// record writes too.
	DatumVars map[string]interface{}
	// Defaults are the record's group defaults (TTP's record["DEFAULTS"]).
	Defaults map[string]interface{}
	// CerberusSchema returns the Cerberus schema in the template variable
	// name, whose value is schema, checked once for the parse (nil for a
	// direct call, which checks it on each call).
	CerberusSchema func(name string, schema, allowUnknown interface{}) (*cerberus.Schema, error)
	// PyKeys are the record's keys that set wrote from a Python value that
	// isn't a string (None, a bool or a number), by their result key text:
	// the pipeline keeps them for the record's later set calls (nil until
	// set writes one), which tell those keys from string keys of the same
	// text (#322).
	PyKeys map[string]interface{}
}

// internalOf returns kwargs' *Internal, or an empty one for a direct call.
func internalOf(kwargs map[string]interface{}) *Internal {
	if in, ok := kwargs[InternalKey].(*Internal); ok && in != nil {
		return in
	}
	return &Internal{}
}

// Registry holds all registered group functions
type Registry struct {
	functions map[string]Function
}

// NewRegistry creates a new group function registry
func NewRegistry() *Registry {
	reg := &Registry{
		functions: make(map[string]Function),
	}
	reg.registerBuiltins()
	return reg
}

// Register registers a function
func (r *Registry) Register(name string, fn Function) {
	r.functions[name] = fn
}

// Names returns the names of the registered functions, sorted.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.functions))
	for name := range r.functions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Get retrieves a function by name
func (r *Registry) Get(name string) (Function, bool) {
	fn, ok := r.functions[name]
	return fn, ok
}

// registerBuiltins registers all built-in group functions
func (r *Registry) registerBuiltins() {
	r.Register("contains", contains)
	r.Register("set", set)
	r.Register("record", record)
	r.Register("delete", deleteKey)
	r.Register("del", deleteKey) // Python TTP uses "del" as the function name
	r.Register("expand", expand)
	r.Register("itemize", itemize)
	r.Register("containsall", containsall)
	r.Register("exclude", exclude)
	r.Register("excludeall", excludeall)
	r.Register("equal", equal)
	r.Register("to_int", toInt)
	r.Register("contains_val", containsVal)
	r.Register("exclude_val", excludeVal)
	r.Register("sformat", sformat)
	r.Register("items2dict", items2dict)
	r.Register("to_ip", toIP)
	r.Register("cerberus", cerberusValidate)
	r.Register("validate", validate)
}

// contains checks if data contains at least ONE of the specified keys
// Python TTP: returns True if at least one variable is found, False otherwise
func contains(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	// Without arguments no key is found, as in TTP's contains(data, *args).
	defaults := recordDefaults(kwargs)

	// The first of the keys present decides: a value that is only the
	// group's default for it doesn't count (TTP's contains).
	for _, key := range args {
		if value, exists := data[key]; exists {
			if d, ok := defaults[key]; ok && valuesEqual(d, value) {
				return data, false, nil
			}
			return data, true, nil
		}
	}

	// None of the keys found
	return data, false, nil
}

// recordDefaults returns the record's group defaults the pipeline passes to
// built-in functions (Internal.Defaults, nil when there are none).
func recordDefaults(kwargs map[string]interface{}) map[string]interface{} {
	return internalOf(kwargs).Defaults
}

// valuesEqual reports whether a and b are equal, for values that may not be
// comparable with ==.
func valuesEqual(a, b interface{}) bool {
	if as, ok := a.(string); ok {
		bs, ok := b.(string)
		return ok && as == bs
	}
	return reflect.DeepEqual(a, b)
}

// set is TTP's set_func(data, source, target="_use_source_",
// default="_no_default_value_") (ttp/group/set_.py): target (source when
// it is "_use_source_") gets the value of the template variable source,
// else of the recorded variable source, else default, else source itself.
// When target is source itself and the record has that key, gottp keeps
// the record's value instead of taking source itself (an extension: TTP
// replaces the matched value with the name, silently dropping it). With
// another target TTP's result is kept: target gets the text source.
//
// The pipeline passes the arguments bound to the signature as Python
// values (Internal.Args), so set("x", default=1) sets the int 1; a direct
// call without them reads args, a "default=..." item as default.
func set(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	in := internalOf(kwargs)
	var source, target, defaultValue interface{} = nil, "_use_source_", "_no_default_value_"
	if pyArgs := in.Args; len(pyArgs) == 3 {
		source, target, defaultValue = pyArgs[0], pyArgs[1], pyArgs[2]
	} else {
		if len(args) < 1 {
			return data, true, fmt.Errorf("set requires at least one argument")
		}
		source = args[0]
		for _, arg := range args[1:] {
			if strings.HasPrefix(arg, "default=") {
				defaultValue = strings.Trim(strings.TrimPrefix(arg, "default="), `"'`)
			} else if target == "_use_source_" {
				target = arg
			}
		}
	}

	var sourceValue interface{}
	found := false
	if name, ok := source.(string); ok {
		// TTP's set reads _ttp_["vars"], then _ttp_["global_vars"].
		if v, ok := lookupVar(kwargs, name); ok {
			// A dict or list variable is shared by every parse: the
			// record gets a copy.
			sourceValue, found = copyValue(v), true
		} else if v, ok := in.RecordedVars[name]; ok {
			sourceValue, found = copyValue(v), true
		}
	}
	if !found && !valuesEqual(defaultValue, "_no_default_value_") {
		sourceValue, found = copyValue(defaultValue), true
	}
	if valuesEqual(target, "_use_source_") {
		target = source
		if !found {
			// The extension: keep the record's own value of source.
			if k, ok := recordKey(data, in.PyKeys, source); ok {
				sourceValue, found = data[k], true
			}
		}
	}
	if !found {
		sourceValue = source
	}
	switch target.(type) {
	case []interface{}, map[string]interface{}:
		// A tuple (the compile rejects one in a template's set; this is
		// a direct call's): TTP's record has it as a key, which no
		// output of gottp's (or TTP's json) can write, and a list or
		// dict raises TypeError in TTP too (#322).
		return nil, false, pymethod.Raise("TypeError", "keys must be str, int, float, bool or None, not %s (gottp's results have string keys)", call.Repr(target))
	}
	key, err := setKey(data, in, target)
	if err != nil {
		return nil, false, err
	}
	data[key] = sourceValue
	return data, true, nil
}

// pyKeyID is a Python dict key's identity, as dict compares keys: None, a
// string, or a number, where True, 1 and 1.0 are the same key.
type pyKeyID struct {
	kind byte // 'z' None, 's' str, 'n' number
	text string
}

func pyKeyIdentity(v interface{}) pyKeyID {
	switch x := v.(type) {
	case nil:
		return pyKeyID{kind: 'z'}
	case string:
		return pyKeyID{kind: 's', text: x}
	case bool:
		if x {
			return pyKeyID{kind: 'n', text: "1"}
		}
		return pyKeyID{kind: 'n', text: "0"}
	case int:
		return pyKeyID{kind: 'n', text: strconv.Itoa(x)}
	case *big.Int:
		return pyKeyID{kind: 'n', text: x.String()}
	case float64:
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			if f := new(big.Float).SetFloat64(x); f.IsInt() {
				i, _ := f.Int(nil)
				return pyKeyID{kind: 'n', text: i.String()}
			}
		}
		return pyKeyID{kind: 'n', text: strconv.FormatFloat(x, 'g', -1, 64)}
	}
	return pyKeyID{kind: 's', text: PyKey(v)}
}

// keyIdentity is the identity of the record's key text k: the Python
// value set wrote it from, else the string k.
func keyIdentity(pyKeys map[string]interface{}, k string) pyKeyID {
	if v, ok := pyKeys[k]; ok {
		return pyKeyIdentity(v)
	}
	return pyKeyID{kind: 's', text: k}
}

// recordKey returns the key text of the record's key that is the Python
// value v (a dict key equal to v), if the record has one.
func recordKey(data map[string]interface{}, pyKeys map[string]interface{}, v interface{}) (string, bool) {
	id := pyKeyIdentity(v)
	if id.kind == 's' {
		if _, ok := data[id.text]; ok && keyIdentity(pyKeys, id.text) == id {
			return id.text, true
		}
		return "", false
	}
	for k := range pyKeys {
		if _, ok := data[k]; ok && keyIdentity(pyKeys, k) == id {
			return k, true
		}
	}
	return "", false
}

// setKey returns the result key set writes target's value to. A record
// key equal to target as a Python dict key is that key (as Python keeps
// a dict's first key object: set 1 then True writes the key 1). A target
// that isn't a string has a key text, as Python's json.dumps writes it,
// that another key of the record may already have (set None on a record
// with the variable null): Python TTP keeps both keys, which gottp's
// string keys can't, so the parse fails rather than drop a value (#322).
func setKey(data map[string]interface{}, in *Internal, target interface{}) (string, error) {
	if k, ok := recordKey(data, in.PyKeys, target); ok {
		return k, nil
	}
	key := PyKey(target)
	if _, taken := data[key]; taken {
		return "", fmt.Errorf("the record's key is Python's %s, whose result key %q the record already has as Python's %s: Python TTP keeps both keys, which gottp's string keys can't (#322)", call.Repr(target), key, keyRepr(in.PyKeys, key))
	}
	if _, isStr := target.(string); !isStr {
		if in.PyKeys == nil {
			in.PyKeys = map[string]interface{}{}
		}
		in.PyKeys[key] = target
	}
	return key, nil
}

// keyRepr is the Python repr of the record's key text k.
func keyRepr(pyKeys map[string]interface{}, k string) string {
	if v, ok := pyKeys[k]; ok {
		return call.Repr(v)
	}
	return call.Repr(k)
}

// PyKey is the result key a Python value makes as a dict key, as
// Python's json.dumps writes it: a string is itself, None is "null", True and False "true"
// and "false", and a number its Python text (#322).
func PyKey(v interface{}) string {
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
	case float64:
		// json.dumps writes these floats as JavaScript's names.
		switch {
		case math.IsNaN(x):
			return "NaN"
		case math.IsInf(x, 1):
			return "Infinity"
		case math.IsInf(x, -1):
			return "-Infinity"
		}
	}
	return call.Str(v)
}

// copyValue returns a deep copy of a dict or list value, and any other
// value as it is.
func copyValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{}, len(t))
		for k, e := range t {
			m[k] = copyValue(e)
		}
		return m
	case []interface{}:
		l := make([]interface{}, len(t))
		for i, e := range t {
			l[i] = copyValue(e)
		}
		return l
	}
	return v
}

// record is TTP's record(data, source, target="_use_source_")
// (ttp/group/record.py): when the record has the key source, its value is
// saved as the template variable target (source when target is
// "_use_source_"), which later groups' set() and the results' paths read.
// The record itself is unchanged.
func record(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		return data, true, fmt.Errorf("record requires at least one argument")
	}
	source := args[0]
	target := source
	if len(args) >= 2 && args[1] != "_use_source_" {
		target = args[1]
	}
	if sourceValue, exists := data[source]; exists && kwargs != nil {
		in := internalOf(kwargs)
		kwargs[target] = sourceValue
		// TTP's record writes _ttp_["vars"] and _ttp_["global_vars"].
		if in.DatumVars != nil {
			in.DatumVars[target] = sourceValue
		}
		if in.RecordedVars != nil {
			in.RecordedVars[target] = sourceValue
		}
	}
	return data, true, nil
}

// deleteKey removes keys from data
// Python TTP: del="key1, key2" deletes all specified keys
func deleteKey(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	// Delete all specified keys
	for _, key := range args {
		delete(data, key)
	}

	return data, true, nil
}

// expand expands dot-separated match variable names to nested dictionary structure
// Example: {"target.x": "value1", "target.y": "value2"} -> {"target": {"x": "value1", "y": "value2"}}
func expand(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if data == nil {
		return data, true, nil
	}

	ret := make(map[string]interface{})

	// Python TTP walks the keys in insertion order, so a plain key such as
	// "config" (say, from the record a merge_with_last line is merged into)
	// comes before "config.mtu", which then goes into that map. Go maps
	// have no order: take the keys without a dot first, then the rest,
	// each sorted, so the result doesn't depend on map order.
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		di, dj := strings.Contains(keys[i], "."), strings.Contains(keys[j], ".")
		if di != dj {
			return !di
		}
		return keys[i] < keys[j]
	})

	// Expand match variable names to dictionary
	for _, key := range keys {
		value := data[key]
		ref := ret
		parts := splitDotPath(key)

		// Navigate/create nested structure
		for i, k := range parts {
			if i == len(parts)-1 {
				// Last key - set the value
				ref[k] = value
				break
			}

			// Not the last key - create nested map if needed
			if nextRef, exists := ref[k]; exists {
				if nextMap, ok := nextRef.(map[string]interface{}); ok {
					ref = nextMap
				} else {
					// Key exists but is not a map - create new map
					newMap := make(map[string]interface{})
					ref[k] = newMap
					ref = newMap
				}
			} else {
				// Key doesn't exist - create new map
				newMap := make(map[string]interface{})
				ref[k] = newMap
				ref = newMap
			}
		}
	}

	return ret, true, nil
}

// splitDotPath splits a dot-separated path into individual keys
func splitDotPath(path string) []string {
	if path == "" {
		return []string{}
	}

	var keys []string
	var current strings.Builder

	for _, char := range path {
		if char == '.' {
			if current.Len() > 0 {
				keys = append(keys, current.String())
				current.Reset()
			}
		} else {
			current.WriteRune(char)
		}
	}

	if current.Len() > 0 {
		keys = append(keys, current.String())
	}

	return keys
}

// itemize extracts a key from data and creates a list of values
// This is a special function that needs to work with the runtime to save items to a path
// For now, we'll mark the itemized value in the data and let the runtime handle saving
func itemize(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	// Get key from args or kwargs
	var key string
	if len(args) > 0 {
		key = args[0]
	} else if kwargs != nil {
		if k, ok := kwargs["key"].(string); ok {
			key = k
		}
	}

	if key == "" {
		return data, false, fmt.Errorf("itemize requires a key argument")
	}

	// Check if key exists in data
	value, exists := data[key]
	if !exists {
		// Key not found - invalidate group
		return data, false, nil
	}

	// Python TTP's itemize returns the value directly and modifies the path
	// For now, we'll return the value wrapped in a list to match Python TTP's behavior
	// The value should be stored directly in the group name as a list
	// We'll use a special key that the runtime can recognize and process

	// Remove the original key from data (as per Python implementation)
	delete(data, key)

	// Store itemize metadata
	data["_itemize_key"] = key
	data["_itemize_value"] = value

	return data, true, nil
}

// containsall checks if data contains ALL of the specified keys. A key
// whose value is only the group's default for it doesn't count (TTP's
// containsall).
func containsall(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	// Without arguments every key (none) is found, as in TTP's
	// containsall(data, *args).
	defaults := recordDefaults(kwargs)

	for _, key := range args {
		value, exists := data[key]
		if !exists {
			return data, false, nil
		}
		if d, ok := defaults[key]; ok && valuesEqual(d, value) {
			return data, false, nil
		}
	}

	return data, true, nil
}

// exclude invalidates group results if ANY of the given keys are present.
// A key the group has a default for is not counted (TTP's exclude).
func exclude(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		return data, true, nil // No keys to exclude, so valid
	}
	defaults := recordDefaults(kwargs)

	for _, key := range args {
		if _, exists := data[key]; exists {
			if _, ok := defaults[key]; ok {
				continue
			}
			return data, false, nil
		}
	}

	return data, true, nil
}

// excludeall invalidates group results if ALL of the given keys are
// present. A key the group has a default for is not counted (TTP's
// excludeall).
func excludeall(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		// TTP's excludeall rejects when every key given (none) is found.
		return data, false, nil
	}
	defaults := recordDefaults(kwargs)

	for _, key := range args {
		if _, exists := data[key]; !exists {
			return data, true, nil
		}
		if _, ok := defaults[key]; ok {
			return data, true, nil
		}
	}

	// All keys exist: invalidate
	return data, false, nil
}

// equal keeps the record when its key equals value, as TTP's
// equal(data, key, value): value names a template variable, or is itself
// the value, and the two compare by type and value (call.Equal), so "1"
// doesn't equal 1. The pipeline passes the arguments as Python reads them
// in Internal.Args; without them (a direct call) the value's text is
// compared with args[1].
func equal(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, false, fmt.Errorf("equal requires key and value arguments")
	}
	pyArgs := internalOf(kwargs).Args
	if len(pyArgs) < 2 {
		value, exists := data[args[0]]
		return data, exists && fmt.Sprintf("%v", value) == args[1], nil
	}
	// data.get(key) is None for a missing key.
	var value interface{}
	if k, ok := pyArgs[0].(string); ok {
		value = data[k]
	}
	return data, call.Equal(value, templateVar(pyArgs[1], kwargs)), nil
}

// toInt is TTP's to_int(data, *keys, intlist=False)
// (ttp/group/to_converters.py): each key's value (every key's, without
// keys) becomes Python's int(v), or float(v) when int(v) fails, or stays
// as it is when both fail; with intlist=True a list's items are converted
// the same way. int(v) reads floats, bools, "1_000" and Unicode digits,
// and has no size limit: an int past the uint64 range is a *big.Int
// (#196, #278).
//
// The pipeline passes intlist in Internal.Intlist; a direct call without
// it reads an "intlist=True" item of args.
func toInt(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	in := internalOf(kwargs)
	intlist, bound := in.Intlist, in.HasIntlist
	var keys []string
	for _, arg := range args {
		if !bound {
			arg = strings.TrimSpace(arg)
			if strings.HasPrefix(arg, "intlist=") {
				value := strings.TrimSpace(strings.TrimPrefix(arg, "intlist="))
				intlist = value == "True" || value == "true"
				continue
			}
			if arg == "" {
				continue
			}
		}
		keys = append(keys, arg)
	}
	if len(keys) == 0 {
		for key := range data {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		value, exists := data[key]
		if !exists {
			continue
		}
		if n, ok := pyIntOrFloat(value); ok {
			value = n
			data[key] = n
		}
		if list, ok := value.([]interface{}); ok && intlist {
			converted := make([]interface{}, len(list))
			for i, item := range list {
				converted[i] = item
				if n, ok := pyIntOrFloat(item); ok {
					converted[i] = n
				}
			}
			data[key] = converted
		}
	}
	return data, true, nil
}

// pyIntOrFloat is Python's int(v), or float(v) when int(v) fails, for the
// values a match gives. ok is false when both fail. A float that is nan or
// infinite stays as it is (ok false), and float() of a string doesn't read
// "nan" or "inf": JSON has no such numbers.
func pyIntOrFloat(v interface{}) (interface{}, bool) {
	if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return nil, false
	}
	if s, ok := v.(string); ok {
		if n, ok := pymethod.IntString(s); ok {
			return n, true
		}
	} else if n, err := pymethod.Int(v); err == nil {
		return n, true
	}
	if s, ok := v.(string); ok {
		s = pymethod.ASCIIDecimals(strings.TrimFunc(s, pymethod.IntSpace))
		if pyFloatSyntax.MatchString(s) {
			f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
			if err == nil && !math.IsInf(f, 0) {
				return f, true
			}
		}
	}
	return nil, false
}

// pyFloatSyntax is Python's float() syntax for a string (after strip(),
// with Unicode decimal digits read as ASCII ones): digits may be grouped
// with single underscores. float()'s inf and nan are left out on purpose
// (see pyIntOrFloat).
var pyFloatSyntax = regexp.MustCompile(`^[+-]?(?:[0-9](?:_?[0-9])*(?:\.(?:[0-9](?:_?[0-9])*)?)?|\.[0-9](?:_?[0-9])*)(?:[eE][+-]?[0-9](?:_?[0-9])*)?$`)

// containsVal is TTP's contains_val(data, key, value)
// (ttp/group/contains_val.py): value names a template variable, or is
// itself the value, and the record is kept when Python's
// `value in data.get(key, "")` is true: a substring test on a string (a
// value that isn't a string raises TypeError, #220), membership in a list
// and a key test on a dict. The pipeline passes the arguments as Python
// values in Internal.Args; a direct call without them tests args[1], a
// quoted args[1] unquoted, as a string.
func containsVal(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, false, fmt.Errorf("contains_val requires key and value arguments")
	}
	var key, expected interface{} = args[0], args[1]
	if pyArgs := internalOf(kwargs).Args; len(pyArgs) == 2 {
		key, expected = pyArgs[0], pyArgs[1]
	} else if s := args[1]; len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		expected = s[1 : len(s)-1]
	}
	expected = templateVar(expected, kwargs)
	var haystack interface{} = ""
	if k, ok := key.(string); ok {
		if v, ok := data[k]; ok {
			haystack = v
		}
	}
	in, err := pyContains(haystack, expected)
	if err != nil {
		return data, false, err
	}
	return data, in, nil
}

// templateVar is TTP's _ttp_["vars"].get(value, value): a string that
// names a template variable is the variable's value.
func templateVar(value interface{}, kwargs map[string]interface{}) interface{} {
	if name, ok := value.(string); ok {
		if v, ok := lookupVar(kwargs, name); ok {
			return v
		}
	}
	return value
}

// lookupVar returns the template variable name from kwargs, never gottp's
// own arguments (InternalKey), whatever the variable's name.
func lookupVar(kwargs map[string]interface{}, name string) (interface{}, bool) {
	if name == InternalKey {
		return nil, false
	}
	v, ok := kwargs[name]
	return v, ok
}

// pyContains is Python's `needle in haystack`, with its TypeError.
func pyContains(haystack, needle interface{}) (bool, error) {
	switch h := haystack.(type) {
	case string:
		s, ok := needle.(string)
		if !ok {
			return false, pymethod.Raise("TypeError", "'in <string>' requires string as left operand, not %s", pymethod.TypeName(needle))
		}
		return strings.Contains(h, s), nil
	case []interface{}:
		for _, item := range h {
			if call.Equal(item, needle) {
				return true, nil
			}
		}
		return false, nil
	case map[string]interface{}:
		switch n := needle.(type) {
		case string:
			_, ok := h[n]
			return ok, nil
		case []interface{}, map[string]interface{}:
			return false, pymethod.Raise("TypeError", "unhashable type: '%s'", pymethod.TypeName(needle))
		}
		return false, nil
	}
	return false, pymethod.Raise("TypeError", "argument of type '%s' is not iterable", pymethod.TypeName(haystack))
}

// excludeVal drops the record when its key equals value, as TTP's
// exclude_val(data, key, value): value names a template variable, or is
// itself the value, and the two compare by type and value (call.Equal), so
// "12" doesn't equal 12 and "1" doesn't exclude "12". A missing key keeps
// the record. The pipeline passes the arguments as Python reads them in
// Internal.Args; without them (a direct call) the value's text is
// compared with args[1], a quoted args[1] unquoted.
func excludeVal(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, true, nil // No key/value to exclude, so valid
	}
	key := args[0]
	value, exists := data[key]
	if !exists {
		return data, true, nil
	}
	pyArgs := internalOf(kwargs).Args
	if len(pyArgs) < 2 {
		expected := args[1]
		if len(expected) >= 2 && (expected[0] == '"' || expected[0] == '\'') && expected[len(expected)-1] == expected[0] {
			expected = expected[1 : len(expected)-1]
		} else if v, ok := kwargs[expected]; ok {
			expected = fmt.Sprintf("%v", v)
		}
		return data, fmt.Sprintf("%v", value) != expected, nil
	}
	return data, !call.Equal(value, templateVar(pyArgs[1], kwargs)), nil
}

// sformat formats a string using data values and template variables
// Example: sformat('description', 'Interface {interface} on {device}')
// The format string uses {key} placeholders that are replaced with values from data
func sformat(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, true, fmt.Errorf("sformat requires format string and field name arguments")
	}

	// Python TTP signature: sformat(data, string, add_field)
	// string - format string with {key} placeholders
	// add_field - name of field to store formatted result
	// Format order: 1) global vars (record), 2) template vars, 3) match results (later override earlier)

	stringArg := args[0] // The format string
	addField := args[1]  // The field name to store result in

	// Build a map with all available variables for formatting
	// Order: 1) kwargs (template vars and recorded vars), 2) data (match results override)
	formatData := make(map[string]interface{})
	// TTP: global_vars, then _ttp_["vars"] over them.
	for k, v := range internalOf(kwargs).RecordedVars {
		formatData[k] = v
	}
	for k, v := range kwargs {
		if k == InternalKey {
			continue
		}
		formatData[k] = v
	}
	// Then add data (match results override template vars)
	for k, v := range data {
		formatData[k] = v
	}

	// Format the string using Python-style .format() behavior
	// Replace {key} with values from formatData
	result := stringArg
	for k, v := range formatData {
		placeholder := "{" + k + "}"
		result = strings.ReplaceAll(result, placeholder, fmt.Sprintf("%v", v))
	}

	// Set the formatted result in data using addField as the key
	// This matches Python TTP: data[add_field] = string.format(**data)
	data[addField] = result

	return data, true, nil
}

// items2dict combines values of key_name and value_name keys into a dictionary
// Example: items2dict('key', 'value') where data has key=['a','b'] and value=[1,2]
// Results in: {'a': 1, 'b': 2}
func items2dict(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, true, fmt.Errorf("items2dict requires key_name and value_name arguments")
	}

	keyName := args[0]
	valueName := args[1]

	// Get key and value from data
	key, keyExists := data[keyName]
	value, valueExists := data[valueName]

	if !keyExists || !valueExists {
		return data, false, nil // a missing key drops the record, as in TTP
	}

	// Python TTP's items2dict does: data[data.pop(key_name)] = data.pop(value_name)
	// This means it:
	// 1. Gets the value of key_name (e.g., 'hostname')
	// 2. Gets the value of value_name (e.g., 'router1')
	// 3. Removes both keys from data
	// 4. Creates a new key using the key_name's value: data['hostname'] = 'router1'

	keyStr := fmt.Sprintf("%v", key)

	// Remove original keys (Python TTP does data.pop())
	delete(data, keyName)
	delete(data, valueName)

	// Create new key using the key_name's value
	data[keyStr] = value

	return data, true, nil
}

// toIP is TTP's to_ip(data, ip_key, mask_key) (ttp/group/to_ip.py): when
// the record has both keys, ip_key's value becomes the IP interface of
// "ip/mask", as Python's ipaddress.ip_interface reads it (a prefix length,
// or an IPv4 netmask or hostmask), written as its str(), "10.0.0.1/24".
// A value that isn't an interface stays as it is.
func toIP(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, true, nil
	}
	ip, ok := data[args[0]]
	if !ok {
		return data, true, nil
	}
	mask, ok := data[args[1]]
	if !ok {
		return data, true, nil
	}
	if v, ok := pyipaddr.InterfaceString(pymethod.Str(ip) + "/" + pymethod.Str(mask)); ok {
		data[args[0]] = v
	}
	return data, true, nil
}
