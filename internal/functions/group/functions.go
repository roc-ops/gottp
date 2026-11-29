package group

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// Function represents a group function
type Function func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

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
	r.Register("cerberus", cerberus)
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
// built-in functions as kwargs["_defaults"] (nil when there are none).
func recordDefaults(kwargs map[string]interface{}) map[string]interface{} {
	d, _ := kwargs["_defaults"].(map[string]interface{})
	return d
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

// set sets a variable in the data
// Python TTP signature: set(source, target="_use_source_", default="_no_default_value_")
// source - name of source variable to retrieve value from (first argument)
// target - name of field to save into (second argument, defaults to source name if "_use_source_")
// default - default value to use if source variable not found (third argument, format: default='value')
// If source is a variable name, use its value; otherwise use source as literal value
func set(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		return data, true, fmt.Errorf("set requires at least one argument")
	}

	source := args[0] // First arg is source (variable to get value from)
	target := "_use_source_"
	defaultValue := "_no_default_value_"
	
	// Parse arguments - could be: "vrf", "vrf, default='global'", "vrf, target, default='value'"
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "default=") {
			// Extract default value: default='global' -> 'global'
			defaultValue = strings.TrimPrefix(arg, "default=")
			defaultValue = strings.Trim(defaultValue, `"'`)
		} else if target == "_use_source_" {
			// Second argument without default= is the target
			target = arg
		}
	}

	// Resolve source value
	// First check if it's a template variable in kwargs (vars or recorded vars)
	var sourceValue interface{}
	foundSource := false
	if kwargs != nil {
		// Check if it's a template variable or recorded var
		// TTP's set reads _ttp_["vars"], then _ttp_["global_vars"].
		if varValue, ok := kwargs[source]; ok {
			// A dict or list variable is shared by every parse: the
			// record gets a copy.
			sourceValue = copyValue(varValue)
			foundSource = true
		} else if rv, ok := kwargs["_recorded_vars"].(map[string]interface{}); ok {
			if varValue, ok := rv[source]; ok {
				sourceValue = copyValue(varValue)
				foundSource = true
			}
		}
	}
	
	// If not found and default is provided, use default
	if !foundSource && defaultValue != "_no_default_value_" {
		sourceValue = defaultValue
		foundSource = true
	}
	
	// If still not found, check data
	if !foundSource {
		if varValue, ok := data[source]; ok {
			sourceValue = varValue
			foundSource = true
		}
	}
	
	// If still not found, use source as literal value
	if !foundSource {
		sourceValue = source
	}

	// Determine target name
	if target == "_use_source_" {
		target = source
	}

	// Set target field to source value
	data[target] = sourceValue

	return data, true, nil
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

// record records a value for path formation
// Python TTP signature: record(source, target="_use_source_")
// Records the value of source variable to template variables (for path formation)
// Does NOT modify the data itself - only records to template variables
// Also stores in global recorded vars (via _recorded_vars in kwargs) for cross-group access
func record(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		return data, true, fmt.Errorf("record requires at least one argument")
	}

	source := args[0]
	target := source // Default target is source name

	if len(args) >= 2 {
		target = args[1]
	}

	// Record the value to template variables (kwargs) if source exists in data
	// This is used for path formation, not for modifying the data
	if sourceValue, exists := data[source]; exists {
		// Record to template variables (kwargs) so it can be used in path formation
		if kwargs != nil {
			kwargs[target] = sourceValue
			// TTP's record writes _ttp_["vars"] and _ttp_["global_vars"].
			if dv, ok := kwargs["_datum_vars"].(map[string]interface{}); ok && dv != nil {
				dv[target] = sourceValue
			}
			if recordedVars, ok := kwargs["_recorded_vars"].(map[string]interface{}); ok && recordedVars != nil {
				recordedVars[target] = sourceValue
			}
		}
	}

	// Don't modify data - just return it as-is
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
// in kwargs["_args"]; without them (a direct call) the value's text is
// compared with args[1].
func equal(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, false, fmt.Errorf("equal requires key and value arguments")
	}
	key := args[0]
	pyArgs, typed := kwargs["_args"].([]interface{})
	if !typed || len(pyArgs) < 2 {
		value, exists := data[key]
		return data, exists && fmt.Sprintf("%v", value) == args[1], nil
	}
	expected := pyArgs[1]
	if name, ok := expected.(string); ok && !strings.HasPrefix(name, "_") {
		// _ttp_["vars"].get(value, value)
		if v, ok := kwargs[name]; ok {
			expected = v
		}
	}
	// data.get(key) is None for a missing key.
	return data, call.Equal(data[key], expected), nil
}

// toInt converts specified keys to integers
// Python TTP: to_int="key1, key2" or to_int="key, intlist=True"
// If intlist=True, convert each item in the list to integer
func toInt(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	// Check for intlist parameter
	intlist := false
	var keys []string
	for _, arg := range args {
		arg = strings.TrimSpace(arg)
		if strings.HasPrefix(arg, "intlist=") {
			// Parse intlist=True or intlist=False
			value := strings.TrimPrefix(arg, "intlist=")
			value = strings.TrimSpace(value)
			intlist = (value == "True" || value == "true")
		} else if arg != "" {
			keys = append(keys, arg)
		}
	}
	if len(keys) == 0 {
		for key := range data {
			keys = append(keys, key)
		}
	}
	// TTP's to_int (ttp/group/to_converters.py) tries int(v), then
	// float(v), and keeps v when both fail; with intlist=True it does the
	// same for each item of a list.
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
// values a match gives: a string, a bool or a number. ok is false when
// both fail. A float that is nan or infinite is kept as it is (ok false):
// JSON has no such numbers.
func pyIntOrFloat(v interface{}) (interface{}, bool) {
	switch t := v.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int, int64, uint64, int32, uint32:
		return t, true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, false
		}
		// int(9.7) truncates.
		if t >= -9.2e18 && t <= 9.2e18 {
			return int(t), true
		}
		return nil, false
	case string:
		s := pymethod.ASCIIDecimals(strings.TrimFunc(t, pymethod.IsSpace))
		if pyIntSyntax.MatchString(s) {
			s = strings.ReplaceAll(s, "_", "")
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return int(i), true
			}
			if u, err := strconv.ParseUint(s, 10, 64); err == nil {
				return u, true
			}
			// A Python int wider than 64 bits: kept as the string.
			return nil, false
		}
		if pyFloatSyntax.MatchString(s) {
			f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
			if err == nil && !math.IsInf(f, 0) {
				return f, true
			}
		}
	}
	return nil, false
}

// Python's int() and float() syntax for a string (after strip(), with
// Unicode decimal digits read as ASCII ones): digits may be grouped with single underscores. float()'s inf and nan are left
// out on purpose (see pyIntOrFloat).
var (
	pyIntSyntax   = regexp.MustCompile(`^[+-]?[0-9](?:_?[0-9])*$`)
	pyFloatSyntax = regexp.MustCompile(`^[+-]?(?:[0-9](?:_?[0-9])*(?:\.(?:[0-9](?:_?[0-9])*)?)?|\.[0-9](?:_?[0-9])*)(?:[eE][+-]?[0-9](?:_?[0-9])*)?$`)
)

// containsVal checks if a certain key contains a certain value
func containsVal(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 2 {
		return data, false, fmt.Errorf("contains_val requires key and value arguments")
	}

	key := args[0]
	expectedValue := args[1]

	// Resolve expectedValue from template variables if it's a variable name
	// First check if it's a quoted string (remove quotes)
	if (strings.HasPrefix(expectedValue, `"`) && strings.HasSuffix(expectedValue, `"`)) ||
		(strings.HasPrefix(expectedValue, `'`) && strings.HasSuffix(expectedValue, `'`)) {
		expectedValue = strings.Trim(expectedValue, `"'`)
	} else if kwargs != nil {
		// Check if it's a template variable
		if varValue, ok := kwargs[expectedValue]; ok {
			expectedValue = fmt.Sprintf("%v", varValue)
		}
	}

	value, exists := data[key]
	if !exists {
		return data, false, nil
	}

	// Check if value contains the expected value (as string)
	valueStr := fmt.Sprintf("%v", value)
	if strings.Contains(valueStr, expectedValue) {
		return data, true, nil
	}

	return data, false, nil
}

// excludeVal drops the record when its key equals value, as TTP's
// exclude_val(data, key, value): value names a template variable, or is
// itself the value, and the two compare by type and value (call.Equal), so
// "12" doesn't equal 12 and "1" doesn't exclude "12". A missing key keeps
// the record. The pipeline passes the arguments as Python reads them in
// kwargs["_args"]; without them (a direct call) the value's text is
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
	pyArgs, typed := kwargs["_args"].([]interface{})
	if !typed || len(pyArgs) < 2 {
		expected := args[1]
		if len(expected) >= 2 && (expected[0] == '"' || expected[0] == '\'') && expected[len(expected)-1] == expected[0] {
			expected = expected[1 : len(expected)-1]
		} else if v, ok := kwargs[expected]; ok {
			expected = fmt.Sprintf("%v", v)
		}
		return data, fmt.Sprintf("%v", value) != expected, nil
	}
	expected := pyArgs[1]
	if name, ok := expected.(string); ok && !strings.HasPrefix(name, "_") {
		// _ttp_["vars"].get(value, value)
		if v, ok := kwargs[name]; ok {
			expected = v
		}
	}
	return data, !call.Equal(value, expected), nil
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
	if rv, ok := kwargs["_recorded_vars"].(map[string]interface{}); ok {
		for k, v := range rv {
			formatData[k] = v
		}
	}
	for k, v := range kwargs {
		switch k {
		case "_recorded_vars", "_datum_vars", "_defaults", "_args":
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
	bound, ok := BindArgs(args, "key_name", "value_name")
	if !ok {
		return data, true, fmt.Errorf("items2dict requires key_name and value_name arguments")
	}

	keyName := bound[0]
	valueName := bound[1]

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

// toIP converts specified keys to IP address objects (strings for now)
func toIP(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	if len(args) < 1 {
		return data, true, nil // No keys specified, return as-is
	}

	// Convert each specified key to IP address format
	for _, key := range args {
		if value, exists := data[key]; exists {
			str := strings.TrimSpace(fmt.Sprintf("%v", value))

			// Basic IP validation and normalization
			// For now, just validate and return as string
			// In the future, could return IP address objects
			ipv4Regex := regexp.MustCompile(`^(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?:/[0-9]{1,2})?$`)
			if ipv4Regex.MatchString(str) {
				// Validate each octet
				parts := strings.Split(strings.Split(str, "/")[0], ".")
				valid := true
				for _, part := range parts {
					octet, err := strconv.Atoi(part)
					if err != nil || octet < 0 || octet > 255 {
						valid = false
						break
					}
				}
				if valid {
					data[key] = str // Store validated IP
				}
			}
			// If not valid IP, leave as-is (like Python TTP)
		}
	}

	return data, true, nil
}

// BindArgs binds a group function's arguments to its parameters, as Python
// binds a call: positional arguments first, then each "name=value" argument
// (the form keyword arguments reach group functions in) to the parameter
// of that name. It reports false when a parameter gets no value. An
// argument whose text before "=" isn't one of params is positional.
func BindArgs(args []string, params ...string) ([]string, bool) {
	out := make([]string, len(params))
	set := make([]bool, len(params))
	pos := 0
	for _, a := range args {
		if name, value, found := strings.Cut(a, "="); found {
			if i := indexOf(params, name); i >= 0 {
				out[i], set[i] = value, true
				continue
			}
		}
		for pos < len(params) && set[pos] {
			pos++
		}
		if pos < len(params) {
			out[pos], set[pos] = a, true
			pos++
		}
	}
	for _, ok := range set {
		if !ok {
			return out, false
		}
	}
	return out, true
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}
