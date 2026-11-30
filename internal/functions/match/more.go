package match

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pyipaddr"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"
	"github.com/roc-ops/gottp/internal/variable"
)

// registerMoreFunctions registers additional match functions
func (r *Registry) registerMoreFunctions() {
	r.Register("count", count)
	r.Register("record", record)
	r.Register("set", set)
	r.Register("lookup", lookup)
	r.Register("to", to)
	r.Register("to_list", toList)
	r.Register("to_str", toStr)
	r.Register("to_int", toInt)
	r.Register("to_float", toFloat)
	r.Register("to_ip", toIP)
	r.Register("item", item)
	r.Register("let", let)
	r.Register("void", void)
	r.Register("joinmatches", joinmatches)
	r.Register("sformat", sformat)
	r.Register("resub", resub)
	r.Register("prepend", prepend)
	r.Register("append", appendFunc)
	r.Register("copy", copyFunc)
	r.Register("raise", raise)
	r.Register("default", defaultFunc)
	r.Register("unrange", unrange)
	r.Register("uptimeparse", uptimeparse)
	r.Register("truncate", truncate)
	r.Register("to_cidr", toCIDR)
	r.Register("replaceall", replaceall)
	r.Register("resuball", resuball)
	r.Register("rlookup", rlookup)
	r.Register("to_net", toNet)
	r.Register("print", printFunc)
	r.Register("gpvlookup", gpvlookup)
	r.Register("dns", dns)
	r.Register("rdns", rdns)
	r.Register("ip_info", ipInfo)
	r.Register("geoip_lookup", geoipLookup)
	r.Register("to_unicode", toUnicode)
}

// count counts occurrences or returns length
func count(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	switch v := value.(type) {
	case string:
		return len(v), nil
	case []interface{}:
		return len(v), nil
	case map[string]interface{}:
		return len(v), nil
	default:
		return 1, nil
	}
}

// record stores a value (placeholder - actual implementation in group context)
func record(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	source := args[0]
	target := source // Default target is source name

	if len(args) >= 2 {
		target = args[1]
	}

	// TTP's record writes the datum's variables (_ttp_["vars"]: dynamic
	// paths, <vars name> results and group functions of this datum read
	// them) and the parse-wide recorded ones (_ttp_["global_vars"]: later
	// datums' defaults and set() read them).
	if kwargs != nil {
		kwargs[target] = value
		if dv, ok := kwargs["_datum_vars"].(map[string]interface{}); ok && dv != nil {
			dv[target] = value
		}
		if recordedVars, ok := kwargs["_recorded_vars"].(map[string]interface{}); ok && recordedVars != nil {
			recordedVars[target] = value
		}
	}

	// Return the original value (don't modify it)
	return value, nil
}

// set sets a value (placeholder - actual implementation in group context)
// set sets a variable value in the match result
// Python TTP behavior: {{ var_name | set('value') }} sets var_name to 'value' in match result
// The value can be a template variable name (resolved from vars) or a literal value
func set(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	// Get the variable name from kwargs (passed from runtime) or from value as fallback
	varName := ""
	if kwargs != nil {
		if name, ok := kwargs["_var_name"].(string); ok {
			varName = name
		}
	}
	if varName == "" {
		// Fallback: use value as variable name (might be empty or matched text)
		varName = fmt.Sprintf("%v", value)
	}

	// Get the value to set (first argument)
	setValue := args[0]

	// Check if setValue is a template variable (in kwargs/vars)
	// If it's a template variable, use its value; otherwise use as literal
	var finalValue interface{} = setValue
	if typed, ok := kwargs["_set_value"]; ok {
		// The argument as Python reads it, when it isn't a string
		// (set(True), set(5), set(None)): the runtime passes it.
		finalValue = typed
	} else if kwargs != nil {
		// Check if it's a template variable
		if varValue, ok := kwargs[setValue]; ok {
			finalValue = varValue
		} else {
			// Not a template variable - use as literal string (don't convert)
			// Python TTP: set() keeps string literals as strings, doesn't auto-convert to boolean/number
			finalValue = setValue
		}
	}

	// Set the variable in the match result (similar to let)
	if kwargs != nil {
		if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
			matchData[varName] = finalValue
		}
	}

	// Return the original value (don't replace match result)
	// Note: For set(), we return the original value, but the actual value is set via _match_data
	return value, nil
}

// lookup looks up a value in a lookup table, as Python TTP's lookup does:
// lookup(name, add_field=...) where name is the <lookup> tag's name, or a
// dotted path into its data ("aux.x" is the table x inside the lookup
// aux). Found, the value is replaced by the table's value, or with
// add_field the value is kept and the table's value is added as the field
// add_field names. The runtime passes the name and add_field as Python
// reads the call (_lookup_name, _lookup_add_field: false without
// add_field); without them they come from args.
func lookup(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	tablePath, haveName := kwargs["_lookup_name"].(string)
	if !haveName {
		if len(args) < 1 {
			return value, nil
		}
		tablePath = args[0]
	}
	addFieldArg, typed := kwargs["_lookup_add_field"]
	if !typed {
		addFieldArg = false
		if field, ok := kwargs["add_field"].(string); ok && field != "" {
			addFieldArg = field
		}
		for _, arg := range args[1:] {
			if strings.HasPrefix(arg, "add_field=") {
				addFieldArg = strings.Trim(strings.TrimPrefix(arg, "add_field="), `"'`)
			}
		}
	}

	lookupTables, _ := kwargs["_lookup_tables"].(map[string]map[string]interface{})
	lookupKeys, _ := kwargs["_lookup_keys"].(map[string]variable.PyKeys)
	table, keys, path, exists := LookupTableKeysAt(lookupTables, lookupKeys, tablePath)
	if !exists {
		return value, nil // Table not found
	}

	// The value is looked up by its Python value, as TTP's
	// lookup_data[data] does: the int 1 (after to_int) finds the key 1 of
	// a python or yaml table only, not the key "1", and the string "1"
	// finds the key "1" only.
	lookupResult, found := keys.Get(table, path, value)
	if !found {
		return value, nil // No match found, return original value
	}
	// The result is a copy: a macro or output that edits it must not edit
	// the compiled table, which every Parse shares.
	lookupResult = DeepCopyValue(lookupResult)

	if b, ok := addFieldArg.(bool); ok && !b {
		// No add_field: the table's value replaces the match.
		return lookupResult, nil
	}
	// add_field: keep the match and add the table's value as a field.
	if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
		matchData[pyKeyString(addFieldArg)] = lookupResult
	}
	return value, nil
}

// DeepCopyValue copies the lists and dicts in v, as Python's deepcopy does.
func DeepCopyValue(v interface{}) interface{} {
	switch t := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = DeepCopyValue(x)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, x := range t {
			out[k] = DeepCopyValue(x)
		}
		return out
	case []string:
		return append([]string(nil), t...)
	}
	return v
}

// pyKeyString is the result key a Python value makes, as JSON writes a
// dict key: a string is itself, True is "true" and None "null".
func pyKeyString(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "null"
	}
	return fmt.Sprint(v)
}

// LookupTableAt finds the table path names in tables, as Python TTP's
// lookup reads its name: a dotted path whose first part is a lookup's name
// and whose other parts are keys into its data, each part with spaces
// trimmed. A path whose first part names no lookup is looked up as a whole
// name, so a table given with a dotted name (ParseOptions.Lookups) is
// found. It reports false when the path leads to no table.
func LookupTableAt(tables map[string]map[string]interface{}, path string) (map[string]interface{}, bool) {
	table, _, _, ok := LookupTableKeysAt(tables, nil, path)
	return table, ok
}

// LookupTableKeysAt is LookupTableAt for tables whose keys that aren't
// Python strings keys holds, by lookup name. A part of the path is a
// string, so it doesn't find a key 1 that is an int. It also returns the
// table's PyKeys and its path in them.
func LookupTableKeysAt(tables map[string]map[string]interface{}, keys map[string]variable.PyKeys, path string) (map[string]interface{}, variable.PyKeys, []string, bool) {
	parts := strings.Split(path, ".")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	table, ok := tables[parts[0]]
	if !ok {
		table, ok = tables[path]
		return table, keys[path], nil, ok
	}
	pyKeys := keys[parts[0]]
	for i, p := range parts[1:] {
		v, found := pyKeys.Get(table, parts[1:i+1], p)
		next, ok := v.(map[string]interface{})
		if !found || !ok {
			return nil, nil, nil, false
		}
		table = next
	}
	return table, pyKeys, parts[1:], true
}

// to converts value to specified type
func to(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	targetType := strings.ToLower(args[0])
	str := fmt.Sprintf("%v", value)

	switch targetType {
	case "int", "integer":
		if i, err := strconv.Atoi(str); err == nil {
			return i, nil
		}
		return value, nil
	case "float":
		if f, err := strconv.ParseFloat(str, 64); err == nil {
			return f, nil
		}
		return value, nil
	case "str", "string":
		return str, nil
	case "bool", "boolean":
		if b, err := strconv.ParseBool(str); err == nil {
			return b, nil
		}
		return value, nil
	default:
		return value, nil
	}
}

// item gets an item from a list or dict
func item(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	indexStr := args[0]
	index, err := strconv.Atoi(indexStr)
	if err != nil {
		return nil, fmt.Errorf("invalid index: %s", indexStr)
	}

	switch v := value.(type) {
	case []interface{}:
		// Handle negative indices
		if index < 0 {
			index = len(v) + index
		}
		if index >= 0 && index < len(v) {
			return v[index], nil
		}
		// Python TTP behavior: out of range returns last item if positive, first item if negative
		if index >= len(v) {
			return v[len(v)-1], nil
		}
		return v[0], nil
	case map[string]interface{}:
		if item, ok := v[indexStr]; ok {
			return item, nil
		}
		return nil, fmt.Errorf("key not found: %s", indexStr)
	case string:
		// Python TTP treats strings as iterables (character sequences)
		// Handle negative indices
		if index < 0 {
			index = len(v) + index
		}
		if index >= 0 && index < len(v) {
			return string(v[index]), nil
		}
		// Python TTP behavior: out of range returns last character if positive, first character if negative
		if index >= len(v) {
			return string(v[len(v)-1]), nil
		}
		return string(v[0]), nil
	default:
		return value, nil
	}
}

// let statically assigns a value to a variable. The runtime runs a match
// variable's let itself (compiled.letOrCopy), with the arguments' Python
// types; this one reads them from strings and only runs for a call TTP's let
// doesn't take.
// Python TTP behavior:
// - let(value): single argument - replaces match result with that value
// - let(var_name, value): two arguments - sets a new field var_name to value in match result
func let(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	// If two arguments: set a new field in the match result
	if len(args) >= 2 {
		// Get match result data structure from kwargs
		if kwargs != nil {
			if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
				// Set the new field
				fieldName := args[0]
				fieldValue := args[1]

				// Convert fieldValue to appropriate type
				// Try to parse as boolean
				if fieldValue == "True" || fieldValue == "true" {
					matchData[fieldName] = true
				} else if fieldValue == "False" || fieldValue == "false" {
					matchData[fieldName] = false
				} else {
					// Try to parse as number
					if intVal, err := strconv.Atoi(fieldValue); err == nil {
						matchData[fieldName] = intVal
					} else if floatVal, err := strconv.ParseFloat(fieldValue, 64); err == nil {
						matchData[fieldName] = floatVal
					} else {
						// Use as string
						matchData[fieldName] = fieldValue
					}
				}
			}
		}
		// Return original value (don't replace match result)
		return value, nil
	}

	// Single argument: replace match result with that value
	return args[0], nil
}

// void is TTP's void (ttp/match/void.py): it returns False, which
// discards the line's whole match, as any failing condition does (#248).
func void(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return &ConditionResult{Value: value, Condition: false}, nil
}

// toList converts a value to a list
func toList(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// If already a list, return as-is
	if list, ok := value.([]interface{}); ok {
		return list, nil
	}
	// Wrap in a list
	return []interface{}{value}, nil
}

// joinmatches collects multiple matches and joins them
// This is a special function that works with the match context
// For now, it just returns the value as-is (the actual joining happens in the runtime)
func joinmatches(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// joinmatches is handled specially in the runtime
	// It collects values from multiple matches of the same pattern
	// For now, return value as-is - the runtime will handle collection
	return value, nil
}

// toStr converts value to string
func toStr(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return fmt.Sprintf("%v", value), nil
}

// toInt is TTP's to_int (ttp/match/to.py): Python's int(value), which
// reads Unicode decimal digits and "1_000" and has no size limit (an int
// past the uint64 range is a *big.Int, #278). TTP catches only ValueError,
// which keeps the value; any other exception (int() of a list, of None, of
// an infinite float) fails the parse. An int is an int64, as before.
func toInt(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if str, ok := value.(string); ok {
		// int() of a string only raises ValueError, which TTP catches.
		n, ok := pymethod.IntString(str)
		if !ok {
			return value, nil
		}
		if i, ok := n.(int); ok {
			return int64(i), nil
		}
		return n, nil
	}
	n, err := pymethod.Int(value)
	if err != nil {
		var pe *pymethod.Error
		if errors.As(err, &pe) && pe.Type == "ValueError" {
			return value, nil
		}
		return nil, err
	}
	if i, ok := n.(int); ok {
		return int64(i), nil
	}
	return n, nil
}

// toFloat is TTP's to_float (ttp/match/to.py): Python's float(value),
// with Python's syntax (pymethod.Float). TTP catches only TypeError
// (float() of None or a list), which keeps the value; a string float()
// can't read raises ValueError, which fails the parse (#318).
func toFloat(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	f, err := pymethod.Float(value)
	if err != nil {
		var pe *pymethod.Error
		if errors.As(err, &pe) && pe.Type == "TypeError" {
			return value, nil
		}
		return nil, err
	}
	return f, nil
}

// toIP is TTP's to_ip(data, *args) (ttp/match/ip.py): the address
// ipaddress.ip_address(data) or, for text with a "/" or a space, the
// interface ipaddress.ip_interface(data.replace(" ", "/")), so "address
// netmask" is an interface too (#92). An "ipv4" or "ipv6" argument limits
// it to that version (IPv6 text takes no space). gottp holds the address
// or interface as its str(), "10.0.0.1" or "10.0.0.1/24". Text that is
// none raises ValueError, as in TTP, which fails the parse.
func toIP(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return pyToIP(value, args)
}

// pyToIP is toIP, shared with is_ip.
func pyToIP(value interface{}, args []string) (string, error) {
	data, ok := value.(string)
	if !ok {
		switch value.(type) {
		case []interface{}, map[string]interface{}:
		default:
			// "/" in data
			return "", pymethod.Raise("TypeError", "argument of type '%s' is not iterable", pymethod.TypeName(value))
		}
		return "", pymethod.Raise("ValueError", "%s does not appear to be an IPv4 or IPv6 address", pymethod.Str(value))
	}
	iface := strings.ContainsAny(data, "/ ")
	switch {
	case slices.Contains(args, "ipv4"):
		if iface {
			if v, ok := pyipaddr.IPv4Interface(strings.ReplaceAll(data, " ", "/")); ok {
				return v, nil
			}
		} else if v, ok := pyipaddr.IPv4Address(data); ok {
			return v, nil
		}
		return "", pymethod.Raise("AddressValueError", "%s is not a valid IPv4 address or interface", call.Repr(data))
	case slices.Contains(args, "ipv6"):
		if strings.Contains(data, "/") {
			if v, ok := pyipaddr.IPv6Interface(data); ok {
				return v, nil
			}
		} else if v, ok := pyipaddr.IPv6Address(data); ok {
			return v, nil
		}
		return "", pymethod.Raise("AddressValueError", "%s is not a valid IPv6 address or interface", call.Repr(data))
	case iface:
		text := strings.ReplaceAll(data, " ", "/")
		if v, ok := pyipaddr.Interface(text); ok {
			return v, nil
		}
		return "", pymethod.Raise("ValueError", "%s does not appear to be an IPv4 or IPv6 interface", call.Repr(text))
	}
	if v, ok := pyipaddr.Address(data); ok {
		return v, nil
	}
	return "", pymethod.Raise("ValueError", "%s does not appear to be an IPv4 or IPv6 address", call.Repr(data))
}

// sformat formats string using format string
func sformat(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}
	formatStr := args[0]
	// Replace {} with the value
	result := strings.Replace(formatStr, "{}", fmt.Sprintf("%v", value), -1)
	return result, nil
}

// resub is TTP's resub(old, new, count=1): Python's re.sub(old, new, data,
// count=count), with Python's regex and replacement syntax (#151). A count
// of 0 replaces every match. An invalid regex or replacement is an error,
// as Python raises one.
func resub(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	if len(args) < 2 {
		return str, nil
	}
	count := 1 // Default: replace only first occurrence (TTP behavior)
	if len(args) > 2 {
		if c, err := strconv.Atoi(args[2]); err == nil {
			count = c
		}
	}
	if count < 0 {
		// Python's re.sub replaces nothing for a negative count.
		return str, nil
	}
	pattern := args[0]
	if v, ok := templateVar(kwargs, pattern); ok {
		// TTP's resub escapes a template variable's value (re.escape).
		s, isStr := v.(string)
		if !isStr {
			// Python's re.escape takes a non-str for bytes.
			return str, pymethod.Raise("TypeError", "decoding to str: need a bytes-like object, %s found", pymethod.TypeName(v))
		}
		pattern = pyre.Escape(s)
	}
	return pySub(pattern, args[1], str, count)
}

// pySub is Python's re.sub(pattern, repl, s, count).
func pySub(pattern, repl, s string, count int) (string, error) {
	re, err := pyre.Cached(pattern)
	if err != nil {
		return s, err
	}
	return re.Sub(repl, s, count)
}

// prepend prepends a string to the value
func prepend(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}
	prefix := args[0]

	switch v := value.(type) {
	case string:
		return prefix + v, nil
	case []interface{}:
		// Prepend to list
		result := make([]interface{}, len(v)+1)
		result[0] = prefix
		copy(result[1:], v)
		return result, nil
	default:
		return prefix + fmt.Sprintf("%v", value), nil
	}
}

// appendFunc appends a string to the value
func appendFunc(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}
	suffix := args[0]

	switch v := value.(type) {
	case string:
		return v + suffix, nil
	case []interface{}:
		// Append to list using built-in append
		result := make([]interface{}, len(v)+1)
		copy(result, v)
		result[len(v)] = suffix
		return result, nil
	default:
		return fmt.Sprintf("%v", value) + suffix, nil
	}
}

// copyFunc keeps the value. The runtime runs a match variable's copy(name)
// itself (compiled.letOrCopy), adding the field name as TTP's new_field
// does (#66); this registry entry only names the function.
func copyFunc(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return value, nil
}

// raise is TTP's raise(message="") (ttp/match/raise_.py): it raises
// RuntimeError(message), which fails the parse.
func raise(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	message := ""
	if len(args) > 0 {
		message = args[0]
	}
	return nil, pymethod.Raise("RuntimeError", "%s", message)
}

// defaultFunc returns default value if current value is empty. The runtime
// doesn't call it for a match variable: it keeps a matched value, empty or
// not, and gives the default only to the empty capture of the engine's .*?
// fallback (#165, #64).
func defaultFunc(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	// Check if value is empty
	str := fmt.Sprintf("%v", value)
	if strings.TrimSpace(str) == "" || str == "<nil>" || value == nil {
		return args[0], nil
	}
	return value, nil
}

// unrange expands integer ranges in a string
// Example: "8,10-13,20" with rangechar='-' and joinchar=',' becomes "8,10,11,12,13,20"
func unrange(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)

	// Get rangechar and joinchar from args or kwargs
	rangechar := "-"
	joinchar := ","

	if len(args) >= 1 {
		rangechar = args[0]
	}
	if len(args) >= 2 {
		joinchar = args[1]
	}

	// Check kwargs for rangechar and joinchar
	if kwargs != nil {
		if rc, ok := kwargs["rangechar"].(string); ok {
			rangechar = rc
		} else if rc, ok := kwargs["rangechar"]; ok {
			// Try to convert to string
			rangechar = fmt.Sprintf("%v", rc)
		}
		if jc, ok := kwargs["joinchar"].(string); ok {
			joinchar = jc
		} else if jc, ok := kwargs["joinchar"]; ok {
			// Try to convert to string
			joinchar = fmt.Sprintf("%v", jc)
		}
	}

	// If rangechar not in data, return as-is
	if !strings.Contains(str, rangechar) {
		return str, nil
	}

	var result []string

	// Split by rangechar
	parts := strings.Split(str, rangechar)
	for i, part := range parts {
		// Split by joinchar and filter empty strings
		var itemParts []string
		for _, item := range strings.Split(part, joinchar) {
			item = strings.TrimSpace(item)
			if item != "" {
				itemParts = append(itemParts, item)
			}
		}

		if i == 0 {
			// First part - just add all items
			result = itemParts
		} else {
			// Subsequent parts - expand range
			if len(result) == 0 {
				result = itemParts
				continue
			}

			// Get last number from result
			lastStr := result[len(result)-1]
			startInt, err := strconv.Atoi(lastStr)
			if err != nil {
				// Not a number, can't expand range
				result = append(result, itemParts...)
				continue
			}

			// Get first number from current part
			if len(itemParts) == 0 {
				continue
			}
			endInt, err := strconv.Atoi(itemParts[0])
			if err != nil {
				// Not a number, can't expand range
				result = append(result, itemParts...)
				continue
			}

			// Generate range (inclusive of both start and end)
			// For "166-173", we want 166,167,168,169,170,171,172,173
			// startInt is 166 (last number from previous part), endInt is 173
			// We need to generate [startInt+1, endInt] inclusive
			for num := startInt + 1; num <= endInt; num++ {
				result = append(result, strconv.Itoa(num))
			}

			// Add remaining items from current part (skip the first one as it's already included in the range)
			if len(itemParts) > 1 {
				result = append(result, itemParts[1:]...)
			}
		}
	}

	return strings.Join(result, joinchar), nil
}

// uptimeparse parses uptime strings and converts them to seconds or a dictionary
// Example: "27 weeks, 3 days, 10 hours, 46 minutes" -> seconds or dict
func uptimeparse(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := strings.TrimSpace(fmt.Sprintf("%v", value))

	// Get format from args or kwargs (default: "seconds")
	format := "seconds"
	if len(args) >= 1 {
		format = args[0]
	}
	if kwargs != nil {
		if f, ok := kwargs["format"].(string); ok {
			format = f
		}
	}

	// Regex patterns for time units
	yearsRe := regexp.MustCompile(`(?i)(\d+)\s*(?:ys?|yrs?.?|years?)`)
	monthsRe := regexp.MustCompile(`(?i)(\d+)\s*(?:mos?.?|mths?.?|months?)`)
	weeksRe := regexp.MustCompile(`(?i)([\d.]+)\s*(?:w|wks?|weeks?)`)
	daysRe := regexp.MustCompile(`(?i)([\d.]+)\s*(?:d|dys?|days?)`)
	hoursRe := regexp.MustCompile(`(?i)([\d.]+)\s*(?:h|hrs?|hours?)`)
	minsRe := regexp.MustCompile(`(?i)([\d.]+)\s*(?:m|mins?|minutes?)`)
	secsRe := regexp.MustCompile(`(?i)([\d.]+)\s*(?:s|secs?|seconds?)`)

	// Extract time components
	years := 0
	months := 0
	weeks := 0.0
	days := 0.0
	hours := 0.0
	mins := 0.0
	secs := 0.0

	if match := yearsRe.FindStringSubmatch(str); match != nil {
		if y, err := strconv.Atoi(match[1]); err == nil {
			years = y
		}
	}
	if match := monthsRe.FindStringSubmatch(str); match != nil {
		if m, err := strconv.Atoi(match[1]); err == nil {
			months = m
		}
	}
	if match := weeksRe.FindStringSubmatch(str); match != nil {
		if w, err := strconv.ParseFloat(match[1], 64); err == nil {
			weeks = w
		}
	}
	if match := daysRe.FindStringSubmatch(str); match != nil {
		if d, err := strconv.ParseFloat(match[1], 64); err == nil {
			days = d
		}
	}
	if match := hoursRe.FindStringSubmatch(str); match != nil {
		if h, err := strconv.ParseFloat(match[1], 64); err == nil {
			hours = h
		}
	}
	if match := minsRe.FindStringSubmatch(str); match != nil {
		if m, err := strconv.ParseFloat(match[1], 64); err == nil {
			mins = m
		}
	}
	if match := secsRe.FindStringSubmatch(str); match != nil {
		if s, err := strconv.ParseFloat(match[1], 64); err == nil {
			secs = s
		}
	}

	// Check if we found any time components
	if years == 0 && months == 0 && weeks == 0 && days == 0 && hours == 0 && mins == 0 && secs == 0 {
		// No time components found, return original value
		return str, nil
	}

	// Convert to seconds
	// Multipliers (approximate)
	secondsPerYear := 60 * 60 * 24 * 365
	secondsPerMonth := 60 * 60 * 24 * 30
	secondsPerWeek := 60 * 60 * 24 * 7
	secondsPerDay := 60 * 60 * 24
	secondsPerHour := 60 * 60
	secondsPerMinute := 60

	totalSeconds := float64(years*secondsPerYear) +
		float64(months*secondsPerMonth) +
		weeks*float64(secondsPerWeek) +
		days*float64(secondsPerDay) +
		hours*float64(secondsPerHour) +
		mins*float64(secondsPerMinute) +
		secs

	if format == "dict" {
		// Return as dictionary
		result := make(map[string]interface{})
		if years > 0 {
			result["years"] = strconv.Itoa(years)
		}
		if months > 0 {
			result["months"] = strconv.Itoa(months)
		}
		if weeks > 0 {
			result["weeks"] = fmt.Sprintf("%.0f", weeks)
		}
		if days > 0 {
			result["days"] = fmt.Sprintf("%.0f", days)
		}
		if hours > 0 {
			result["hours"] = fmt.Sprintf("%.0f", hours)
		}
		if mins > 0 {
			result["mins"] = fmt.Sprintf("%.0f", mins)
		}
		if secs > 0 {
			result["secs"] = fmt.Sprintf("%.0f", secs)
		}
		return result, nil
	}

	// Return as seconds (integer)
	return int(totalSeconds), nil
}

// truncate is TTP's truncate(data, truncate) (ttp/match/string.py): the
// first truncate words of data split on " ", when it has that many; a
// negative truncate drops that many from the end, as Python's slice does.
// The runtime raises Python's TypeError for an argument that isn't an int
// (truncateArgError); a value that isn't a string has no split, which
// raises AttributeError.
func truncate(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str, ok := value.(string)
	if !ok {
		return nil, pymethod.Raise("AttributeError", "'%s' object has no attribute 'split'", pymethod.TypeName(value))
	}
	if len(args) == 0 {
		return value, nil
	}
	n, err := strconv.Atoi(args[0])
	if err != nil {
		switch args[0] {
		case "True":
			n = 1
		case "False":
			n = 0
		default:
			return value, nil
		}
	}
	words := strings.Split(str, " ")
	if len(words) < n {
		return str, nil
	}
	end := n
	if end < 0 {
		end = max(len(words)+end, 0)
	}
	return strings.Join(words[:end], " "), nil
}

// toCIDR converts a netmask to CIDR notation
// Example: "255.255.255.0" -> "24"
func toCIDR(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := strings.TrimSpace(fmt.Sprintf("%v", value))

	// Check if already in CIDR format (contains /)
	if strings.Contains(str, "/") {
		// Extract the CIDR part
		parts := strings.Split(str, "/")
		if len(parts) == 2 {
			// Convert to integer to match Python TTP behavior
			if cidrInt, err := strconv.Atoi(parts[1]); err == nil {
				return cidrInt, nil
			}
			return parts[1], nil
		}
		return str, nil
	}

	// Parse netmask (e.g., "255.255.255.0")
	parts := strings.Split(str, ".")
	if len(parts) != 4 {
		return str, nil // Not a valid netmask format
	}

	// Convert each octet to integer and count bits
	cidr := 0
	for _, part := range parts {
		octet, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || octet < 0 || octet > 255 {
			return str, nil // Invalid octet
		}

		// Count set bits in octet
		for octet > 0 {
			if octet&1 == 1 {
				cidr++
			}
			octet >>= 1
		}
	}

	// Return as integer to match Python TTP behavior
	return cidr, nil
}

// replaceall performs multiple string replacements
// Python TTP syntax: replaceall("new", "old1", "old2", ...)
// If only one argument: replaceall("old") - replaces "old" with empty string
// If multiple arguments: first is the replacement, rest are old values to replace
// Case 2: If value found in variables and variable value is a list, iterate over list
//
//	and for each item run replace where *new* set to first value and *old* equal to each list item
//
// Case 3: If value found in variables and variable value is a dict, iterate over dict items
//
//	and set *new* to item key and *old* to item value
func replaceall(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)

	if len(args) == 0 {
		return str, nil
	}

	result := str
	var newStr string
	var oldValues []string

	if len(args) == 1 {
		// Only one argument: replace it with empty string
		// But check if it's a variable name first
		arg := args[0]
		if kwargs != nil {
			var varValue interface{}
			var found bool

			// First, try to find the variable by name
			if val, ok := kwargs[arg]; ok {
				varValue = val
				found = true
			} else {
				// Arg might be a string representation of a resolved variable
				// Try to find a variable whose string representation matches
				for varName, val := range kwargs {
					// Skip special kwargs
					if varName == "_recorded_vars" || varName == "_datum_vars" || varName == "_match_data" || varName == "_var_name" {
						continue
					}
					if fmt.Sprintf("%v", val) == arg {
						varValue = val
						found = true
						arg = varName
						break
					}
				}
			}

			if found {
				// Variable found - check if it's a list or dict
				if listValue, ok := varValue.([]interface{}); ok {
					// Case 2: List variable - replace each item with empty string
					newStr = ""
					oldValues = make([]string, len(listValue))
					for i, item := range listValue {
						oldValues[i] = fmt.Sprintf("%v", item)
					}
				} else if dictValue, ok := varValue.(map[string]interface{}); ok {
					// Case 3: Dict variable - iterate over dict items
					// For each item, set new to key and old to value
					// If value is a list, iterate over list items
					for newKey, oldVal := range dictValue {
						if oldList, ok := oldVal.([]interface{}); ok {
							// Value is a list - replace each item with key
							for _, item := range oldList {
								oldStr := fmt.Sprintf("%v", item)
								result = strings.ReplaceAll(result, oldStr, newKey)
							}
						} else {
							// Value is a string - replace with key
							oldStr := fmt.Sprintf("%v", oldVal)
							result = strings.ReplaceAll(result, oldStr, newKey)
						}
					}
					return result, nil
				} else {
					// Variable is not a list or dict - use as literal
					newStr = ""
					oldValues = []string{fmt.Sprintf("%v", varValue)}
				}
			} else {
				// Not a variable - use as literal
				newStr = ""
				oldValues = []string{arg}
			}
		} else {
			// No kwargs - use as literal
			newStr = ""
			oldValues = []string{arg}
		}
	} else {
		// Multiple arguments: first is replacement, rest are old values
		// Check if first argument is a variable
		firstArg := args[0]
		if kwargs != nil {
			if varValue, ok := kwargs[firstArg]; ok {
				newStr = fmt.Sprintf("%v", varValue)
			} else {
				newStr = firstArg
			}
		} else {
			newStr = firstArg
		}

		// Process remaining arguments - check if any are variables
		oldValues = make([]string, 0, len(args)-1)
		for _, arg := range args[1:] {
			if kwargs != nil {
				// Check if arg is a variable name in kwargs
				// Note: parseArguments may have resolved the variable to its string representation
				// So we need to check if the arg matches a variable name first
				var varValue interface{}
				var found bool

				// First, try to find the variable by name
				if val, ok := kwargs[arg]; ok {
					varValue = val
					found = true
				} else {
					// Arg might be a string representation of a resolved variable
					// Try to find a variable whose string representation matches
					// This handles the case where parseArguments resolved the variable
					// during argument parsing (it converts lists/dicts to strings)
					for varName, val := range kwargs {
						// Skip special kwargs
						if varName == "_recorded_vars" || varName == "_datum_vars" || varName == "_match_data" || varName == "_var_name" {
							continue
						}
						if fmt.Sprintf("%v", val) == arg {
							varValue = val
							found = true
							arg = varName // Use the variable name for consistency
							break
						}
					}
				}

				if found {
					// Variable found - check if it's a list
					if listValue, ok := varValue.([]interface{}); ok {
						// Case 2: List variable - expand to individual items
						for _, item := range listValue {
							oldValues = append(oldValues, fmt.Sprintf("%v", item))
						}
					} else if dictValue, ok := varValue.(map[string]interface{}); ok {
						// Case 3: Dict variable - iterate over dict items
						// For each item, set new to key and old to value
						// If value is a list, iterate over list items
						for newKey, oldVal := range dictValue {
							if oldList, ok := oldVal.([]interface{}); ok {
								// Value is a list - replace each item with key
								for _, item := range oldList {
									oldStr := fmt.Sprintf("%v", item)
									result = strings.ReplaceAll(result, oldStr, newKey)
								}
							} else {
								// Value is a string - replace with key
								oldStr := fmt.Sprintf("%v", oldVal)
								result = strings.ReplaceAll(result, oldStr, newKey)
							}
						}
						return result, nil
					} else {
						// Variable is not a list or dict - use as literal
						oldValues = append(oldValues, fmt.Sprintf("%v", varValue))
					}
				} else {
					// Not a variable - use as literal
					oldValues = append(oldValues, arg)
				}
			} else {
				// No kwargs - use as literal
				oldValues = append(oldValues, arg)
			}
		}
	}

	// Replace all old values with new value
	for _, oldStr := range oldValues {
		result = strings.ReplaceAll(result, oldStr, newStr)
	}

	return result, nil
}

// resuball is TTP's resuball(data, *args): with more than one argument the
// first is the replacement (new) and the others are patterns; with one, it
// is a pattern replaced with "". A pattern naming a template variable is
// that variable's value, as TTP reads it:
//
//   - a string is a literal (re.escape), replaced with new;
//   - a list is regexes, each replaced with new (items that aren't strings
//     are skipped);
//   - a dict maps a replacement to a regex or a list of regexes;
//   - any other value replaces nothing.
//
// Any other pattern is a regex. The runtime passes the arguments as written
// (TTP's resuball isn't one of the functions whose arguments it reads from
// the template variables), and the variables in kwargs.
func resuball(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	data := fmt.Sprintf("%v", value)
	if len(args) == 0 {
		return data, nil
	}
	newValue := ""
	patterns := args
	if len(args) > 1 {
		newValue, patterns = args[0], args[1:]
	}
	sub := func(pattern, repl string) error {
		var err error
		data, err = pySub(pattern, repl, data, 0)
		return err
	}
	for _, name := range patterns {
		v, isVar := templateVar(kwargs, name)
		if !isVar {
			if err := sub(name, newValue); err != nil {
				return data, err
			}
			continue
		}
		switch v := v.(type) {
		case []interface{}:
			for _, item := range v {
				if s, ok := item.(string); ok {
					if err := sub(s, newValue); err != nil {
						return data, err
					}
				}
			}
		case map[string]interface{}:
			if err := resubDict(name, v, &data); err != nil {
				return data, err
			}
		case string:
			if err := sub(pyre.Escape(v), newValue); err != nil {
				return data, err
			}
		}
	}
	return data, nil
}

// ErrNotPorted is a match function's error for a case gottp can't do as
// TTP does; it fails the parse rather than give another result.
var ErrNotPorted = errors.New("not ported from TTP")

// templateVar returns the template variable name: resub and resuball get
// only the template variables (TTP's _ttp_["vars"]) as kwargs.
func templateVar(kwargs map[string]interface{}, name string) (interface{}, bool) {
	v, ok := kwargs[name]
	return v, ok
}

// resubDict runs resuball's replacements from the dict variable name: each
// key replaces its regex, or each regex of its list. TTP runs them in the
// order the dict is written, which gottp's dicts don't keep (#336). When
// the keys' replacements can't interact (dictReplacementsIndependent), any
// order gives TTP's result; otherwise a dict of up to maxDictOrders keys
// runs in every order, and a result that the order changes fails the
// parse, as does a larger dict, rather than guess.
func resubDict(name string, dict map[string]interface{}, data *string) error {
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	regexes := make(map[string][]string, len(keys))
	for _, k := range keys {
		switch old := dict[k].(type) {
		case []interface{}:
			for _, item := range old {
				if r, ok := item.(string); ok {
					regexes[k] = append(regexes[k], r)
				}
			}
		case string:
			regexes[k] = []string{old}
		}
	}
	run := func(order []string) (string, error) {
		s := *data
		for _, newValue := range order {
			for _, r := range regexes[newValue] {
				var err error
				if s, err = pySub(r, newValue, s, 0); err != nil {
					return s, err
				}
			}
		}
		return s, nil
	}
	out, err := run(keys)
	if err != nil {
		return err
	}
	if len(keys) > 1 && !dictReplacementsIndependent(keys, regexes) {
		orderErr := fmt.Errorf("resuball(%q): the result may depend on the order of the dict's keys, which gottp doesn't keep (Python TTP replaces in the order the dict is written; #336): %w", name, ErrNotPorted)
		if len(keys) > maxDictOrders {
			return orderErr
		}
		same := true
		permute(keys, func(order []string) bool {
			if other, err := run(order); err != nil || other != out {
				same = false
			}
			return same
		})
		if !same {
			return orderErr
		}
	}
	*data = out
	return nil
}

// maxDictOrders is the most keys of a resuball dict variable whose
// replacements gottp runs in every order (6! = 720 orders).
const maxDictOrders = 6

// permute calls f with each order of keys (Heap's algorithm) until f
// returns false; keys is reordered in place.
func permute(keys []string, f func([]string) bool) {
	c := make([]int, len(keys))
	if !f(keys) {
		return
	}
	for i := 1; i < len(keys); {
		if c[i] < i {
			if i%2 == 0 {
				keys[0], keys[i] = keys[i], keys[0]
			} else {
				keys[c[i]], keys[i] = keys[i], keys[c[i]]
			}
			if !f(keys) {
				return
			}
			c[i]++
			i = 1
		} else {
			c[i] = 0
			i++
		}
	}
}

// dictReplacementsIndependent reports whether the replacements of
// different keys can't change each other's matches, so that any order
// gives the same result: every regex is plain text, and none overlaps a
// regex or the replacement of another key (dictTextsOverlap). A regex
// that isn't plain text may match a replacement or the text around it, so
// it is never independent.
func dictReplacementsIndependent(keys []string, regexes map[string][]string) bool {
	for _, k := range keys {
		// A replacement is a re.sub template: \101 or \t in it inserts other
		// text than it reads, so the overlap checks below can't see it.
		if strings.Contains(k, `\`) {
			return false
		}
		for _, r := range regexes[k] {
			if strings.ContainsAny(r, `.^$*+?{}[]\|()`) {
				return false
			}
		}
	}
	for i, ki := range keys {
		for _, kj := range keys[i+1:] {
			for _, ri := range regexes[ki] {
				if dictTextsOverlap(ri, kj) {
					return false
				}
				for _, rj := range regexes[kj] {
					if dictTextsOverlap(ri, rj) {
						return false
					}
				}
			}
			for _, rj := range regexes[kj] {
				if dictTextsOverlap(rj, ki) {
					return false
				}
			}
		}
	}
	return true
}

// dictTextsOverlap reports whether a match of the text a and a match of
// the text b could share or touch characters: either is empty, one holds
// the other, or an end of one is a start of the other.
func dictTextsOverlap(a, b string) bool {
	if a == "" || b == "" || strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	for n := 1; n < len(a) && n < len(b); n++ {
		if strings.HasSuffix(a, b[:n]) || strings.HasSuffix(b, a[:n]) {
			return true
		}
	}
	return false
}

// rlookup performs reverse lookup - finds the key in lookup table that matches the value
// Example: rlookup("table_name", add_field="key") where value="host1" finds key="10.0.0.1"
// This is the reverse of normal lookup which finds value by key
// Supports dot-separated paths like "locations.cities" to access nested lookup tables
func rlookup(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	tablePath := args[0] // Can be "table_name" or "table_name.section.key"

	// Get lookup tables from kwargs (passed from runtime)
	var lookupTables map[string]map[string]interface{}
	if kwargs != nil {
		if tables, ok := kwargs["_lookup_tables"].(map[string]map[string]interface{}); ok {
			lookupTables = tables
		}
	}

	if lookupTables == nil {
		return value, nil // No lookup tables available
	}

	// Handle dot-separated paths (e.g., "locations.cities")
	// Split path to get table name and nested path
	pathParts := strings.Split(tablePath, ".")
	tableName := pathParts[0]

	table, exists := lookupTables[tableName]
	if !exists {
		return value, nil // Table not found
	}

	// Navigate nested structure if path has multiple parts
	var targetTable map[string]interface{}
	if len(pathParts) > 1 {
		// Navigate through nested structure
		current := interface{}(table)
		for i := 1; i < len(pathParts); i++ {
			if currentMap, ok := current.(map[string]interface{}); ok {
				if nested, exists := currentMap[pathParts[i]]; exists {
					current = nested
				} else {
					return value, nil // Path not found
				}
			} else {
				return value, nil // Path not found (not a map)
			}
		}
		// Final target should be a map for reverse lookup
		if finalMap, ok := current.(map[string]interface{}); ok {
			targetTable = finalMap
		} else {
			return value, nil // Final target is not a map
		}
	} else {
		// No nested path - use table directly
		targetTable = table
	}

	// Check if add_field is specified
	var addField string
	var hasAddField bool
	if kwargs != nil {
		// Check if add_field is in kwargs (from keyword arguments)
		if field, ok := kwargs["add_field"].(string); ok && field != "" {
			addField = field
			hasAddField = true
		}

		// Also check args for add_field (in case it's passed positionally)
		if !hasAddField && len(args) > 1 {
			for _, arg := range args[1:] {
				if strings.HasPrefix(arg, "add_field=") {
					addField = strings.TrimPrefix(arg, "add_field=")
					addField = strings.Trim(addField, `"'`)
					hasAddField = true
					break
				}
			}
		}
	}

	// Reverse lookup: find key pattern that matches the value
	// Example: value="vic-mel-core1", pattern="-mel-" should match (substring match)
	// Python TTP uses substring matching for reverse lookup patterns
	valueStr := fmt.Sprintf("%v", value)
	var matchedKey string
	var matchedValue interface{}

	for k, v := range targetTable {
		// Check if the key pattern is contained in the value (substring match)
		// This handles patterns like "-mel-" matching "vic-mel-core1"
		if strings.Contains(valueStr, k) {
			matchedKey = k
			matchedValue = v
			break
		}
		// Also check glob pattern matching (for patterns with wildcards)
		matched, err := filepath.Match(k, valueStr)
		if err == nil && matched {
			matchedKey = k
			matchedValue = v
			break
		}
		// Also check exact match (fallback)
		if k == valueStr {
			matchedKey = k
			matchedValue = v
			break
		}
	}

	if matchedKey == "" {
		// No match found, return original value
		return value, nil
	}
	matchedValue = DeepCopyValue(matchedValue)

	// Handle add_field parameter
	if hasAddField && addField != "" {
		// Add the matched key to match data instead of replacing the value
		if matchData, ok := kwargs["_match_data"].(map[string]interface{}); ok {
			matchData[addField] = matchedValue
		}
		// Return original value (don't replace)
		return value, nil
	}

	// No add_field - return the matched key (replace value)
	return matchedKey, nil
}

// gpvlookup performs glob pattern lookup - finds value in lookup table using glob pattern matching
// Example: gpvlookup("table_name", pattern="*.example.com") where value="host.example.com"
// This uses glob patterns instead of exact match like lookup
func gpvlookup(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) < 1 {
		return value, nil
	}

	tableName := args[0]

	// Get pattern from kwargs or args
	var pattern string
	if kwargs != nil {
		if p, ok := kwargs["pattern"].(string); ok {
			pattern = p
		}
	}

	// If pattern not in kwargs, check if it's in args
	if pattern == "" && len(args) > 1 {
		pattern = args[1]
	}

	// If no pattern specified, use value as pattern
	if pattern == "" {
		pattern = fmt.Sprintf("%v", value)
	}

	// Get lookup table from kwargs (passed from runtime)
	// The runtime should pass lookup tables in kwargs["_lookup_tables"]
	var lookupTables map[string]map[string]interface{}
	if kwargs != nil {
		if tables, ok := kwargs["_lookup_tables"].(map[string]map[string]interface{}); ok {
			lookupTables = tables
		}
	}

	if lookupTables == nil {
		return value, nil // No lookup tables available
	}

	table, exists := lookupTables[tableName]
	if !exists {
		return value, nil // Table not found
	}

	// Convert pattern to glob pattern if needed
	// Remove quotes if present
	pattern = strings.Trim(pattern, `"'`)

	// Use glob pattern matching to find matching key
	// Match pattern against table keys
	for k, v := range table {
		// Match key against pattern using glob
		matched, err := filepath.Match(pattern, k)
		if err != nil {
			// Invalid pattern, skip
			continue
		}

		if matched {
			// Found matching key, return a copy of its value
			return DeepCopyValue(v), nil
		}
	}

	// No match found, return original value
	return value, nil
}

// toNet converts value to IP network object (CIDR notation)
// Example: "192.168.0.0/24" -> returns network string representation
// For now, returns CIDR string; in future could return network object
func toNet(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := strings.TrimSpace(fmt.Sprintf("%v", value))

	// Check if already in CIDR format
	if strings.Contains(str, "/") {
		// Validate it's a valid CIDR
		parts := strings.Split(str, "/")
		if len(parts) == 2 {
			// Validate IP part
			ipStr := parts[0]
			prefixStr := parts[1]

			// Basic IP validation
			ipv4Regex := regexp.MustCompile(`^(?:[0-9]{1,3}\.){3}[0-9]{1,3}$`)
			if ipv4Regex.MatchString(ipStr) {
				// Validate octets
				ipParts := strings.Split(ipStr, ".")
				valid := true
				for _, part := range ipParts {
					octet, err := strconv.Atoi(part)
					if err != nil || octet < 0 || octet > 255 {
						valid = false
						break
					}
				}

				// Validate prefix length
				prefix, err := strconv.Atoi(prefixStr)
				if err == nil && prefix >= 0 && prefix <= 32 && valid {
					return str, nil // Valid CIDR
				}
			}
		}
	}

	// If not in CIDR format, try to convert IP to /32 network
	ipv4Regex := regexp.MustCompile(`^(?:[0-9]{1,3}\.){3}[0-9]{1,3}$`)
	if ipv4Regex.MatchString(str) {
		// Validate octets
		parts := strings.Split(str, ".")
		valid := true
		for _, part := range parts {
			octet, err := strconv.Atoi(part)
			if err != nil || octet < 0 || octet > 255 {
				valid = false
				break
			}
		}
		if valid {
			return str + "/32", nil // Convert single IP to /32 network
		}
	}

	// Not a valid IP or network, return as-is
	return str, nil
}

// printFunc prints the value to stdout (for debugging)
// Returns the value unchanged
func printFunc(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Print to stdout
	fmt.Printf("%v\n", value)
	// Return value unchanged
	return value, nil
}

// toUnicode converts value to unicode (no-op in Go since strings are UTF-8 by default)
// This is provided for Python TTP compatibility
func toUnicode(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Go strings are already UTF-8, so this is a no-op
	return value, nil
}
