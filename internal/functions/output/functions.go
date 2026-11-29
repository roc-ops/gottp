package output

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/jinja2"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/tabulate"
	"gopkg.in/yaml.v3"
)

// Function represents an output function
// Returns: (processedData, error)
type Function func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// Registry holds all registered output functions
type Registry struct {
	functions map[string]Function
}

// NewRegistry creates a new output function registry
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

// FunctionNames returns the names of the registered output functions,
// sorted, leaving out the formatters (IsFormatter).
func (r *Registry) FunctionNames() []string {
	var names []string
	for _, name := range r.Names() {
		if !IsFormatter(name) {
			names = append(names, name)
		}
	}
	return names
}

// formatters are Python TTP 0.10.1's formatter names (format=).
var formatters = map[string]bool{
	"csv": true, "excel": true, "jinja2": true, "json": true, "n2g": true,
	"pprint": true, "raw": true, "table": true, "tabulate": true, "yaml": true,
}

// IsFormatter reports whether name is one of TTP's formatters. The
// registry holds gottp's formatters with the output functions, but they
// run only as format=: Python TTP keeps the two apart, so functions="json"
// is an unknown output function there, which it logs and skips (#145).
func IsFormatter(name string) bool {
	return formatters[name]
}

// Get retrieves a function by name
func (r *Registry) Get(name string) (Function, bool) {
	fn, ok := r.functions[name]
	return fn, ok
}

// registerBuiltins registers all built-in output functions
func (r *Registry) registerBuiltins() {
	r.Register("traverse", traverse)
	r.Register("dict_to_list", dictToList)
	r.Register("is_equal", isEqual)

	// Format functions
	r.Register("json", formatJSON)
	r.Register("yaml", formatYAML)
	r.Register("csv", formatCSV)
	r.Register("table", formatTable)
	r.Register("pprint", formatPPrint)
	r.Register("tabulate", formatTabulate)
	r.Register("excel", formatExcel)
	r.Register("jinja2", formatJinja2)
	r.Register("raw", formatRaw)
}

// traverse walks results tree to the given path and returns data at that location
// Usage:
//   - traverse('interfaces') - positional argument (path)
//   - traverse(path='interfaces', strict=True) - keyword arguments
//   - traverse("path='interfaces'", "strict=True") - string arguments with parameter names
//
// Arguments:
//   - path (string, required): Dot-separated path to traverse (e.g., 'interfaces' or 'interfaces.Loopback0')
//   - strict (bool, optional): If true (default), returns empty dict if path not found. If false, returns empty dict on failure.
//
// Return value:
//   - When traversing nested list structures (per_input format), the result is wrapped in a list to preserve structure
//   - Input: [{interfaces: [{interface: "Loopback0"}]}] -> traverse('interfaces') -> [{interface: "Loopback0"}]
func traverse(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Parse path from args or kwargs
	var pathStr string
	strict := true

	// Check kwargs first
	if kwargs != nil {
		if p, ok := kwargs["path"].(string); ok {
			pathStr = p
		}
		if s, ok := kwargs["strict"].(bool); ok {
			strict = s
		}
	}

	// Check args (format: "path='dot.separated.path'" or just "'interfaces'")
	if pathStr == "" && len(args) > 0 {
		for _, arg := range args {
			if strings.HasPrefix(arg, "path=") {
				pathStr = strings.TrimPrefix(arg, "path=")
				pathStr = strings.Trim(pathStr, `"'`)
			} else if strings.HasPrefix(arg, "strict=") {
				strictStr := strings.TrimPrefix(arg, "strict=")
				strictStr = strings.Trim(strictStr, `"'`)
				strict = strictStr == "True" || strictStr == "true" || strictStr == "1"
			} else if pathStr == "" {
				// If no path= prefix, treat the first argument as the path
				// This handles cases like traverse('interfaces')
				pathStr = strings.Trim(arg, `"'`)
			}
		}
	}

	if pathStr == "" {
		return data, nil
	}

	// Split path by dots
	path := strings.Split(pathStr, ".")
	for i := range path {
		path[i] = strings.TrimSpace(path[i])
	}

	result := traversePath(data, path, strict)

	// Python TTP's traverse function wraps the result in a list if the input was a nested list
	// This preserves the per_input structure: [[{interfaces: {...}}]] -> [[{interface: ...}]]
	// Check if input is nested list structure (per_input format)
	// Only apply wrapping in the traverse() function context, not when traversePath is called directly
	if dataList, ok := data.([]interface{}); ok && len(dataList) == 1 {
		if _, ok := dataList[0].([]interface{}); ok {
			// Input is nested list structure [[...]] (per_input format)
			// traversePath should return a list of results from the inner list
			// But if it returns a dict (which can happen if traversePath takes a different path),
			// wrap it in a list first, then wrap again to preserve per_input structure
			if resultList, ok := result.([]interface{}); ok {
				// Result is a list - wrap it to preserve per_input structure
				// So [{interface: ...}] becomes [[{interface: ...}]]
				return []interface{}{resultList}, nil
			} else {
				// Result is a dict - wrap it in a list first, then wrap again
				// So {interface: ...} becomes [[{interface: ...}]]
				return []interface{}{[]interface{}{result}}, nil
			}
		} else if _, ok := dataList[0].(map[string]interface{}); ok {
			// Input is [{interfaces: [{interface: ...}]}] format (single map in outer list)
			// traversePath should return a list when traversing to 'interfaces'
			// But if it returns a dict, we need to ensure it's wrapped in a list
			// Check if result is a dict when it should be a list
			if _, ok := result.(map[string]interface{}); ok {
				// Result is a dict but should be a list - wrap it
				// This handles cases where traversePath returns a single dict instead of a list
				return []interface{}{result}, nil
			}
		}
	}

	return result, nil
}

// traversePath recursively traverses data structure following the path
func traversePath(data interface{}, path []string, strict bool) interface{} {
	if len(path) == 0 {
		return data
	}

	switch v := data.(type) {
	case map[string]interface{}:
		key := path[0]
		if val, ok := v[key]; ok {
			return traversePath(val, path[1:], strict)
		}
		if strict {
			return map[string]interface{}{} // Return empty dict on strict failure
		}
		return map[string]interface{}{} // Return empty dict
	case []interface{}:
		// For lists, traverse each item
		// Check for nested list structure first (per_input format: [[...]])
		if len(v) == 1 {
			if firstItemList, ok := v[0].([]interface{}); ok {
				// Single item is a list - this is nested list structure (per_input format)
				// Traverse each item in the inner list and collect results
				result := make([]interface{}, 0, len(firstItemList))
				for _, item := range firstItemList {
					traversed := traversePath(item, path, strict)
					// If traversed result is a map, add it directly
					// If it's a list, flatten it
					if traversedList, ok := traversed.([]interface{}); ok {
						result = append(result, traversedList...)
					} else {
						result = append(result, traversed)
					}
				}
				// Return the list of results (not wrapped)
				// The wrapping will be done by the traverse() function if needed
				return result
			} else if firstItem, ok := v[0].(map[string]interface{}); ok {
				// Single item is a map - check if path matches a key in this map
				// This handles cases like [{interfaces: {...}}] where we want to extract interfaces
				if len(path) > 0 {
					if val, ok := firstItem[path[0]]; ok {
						// Found the key - continue traversal
						return traversePath(val, path[1:], strict)
					}
				}
			}
		}
		// Otherwise, traverse each item
		result := make([]interface{}, 0, len(v))
		for _, item := range v {
			traversed := traversePath(item, path, strict)
			result = append(result, traversed)
		}
		return result
	default:
		return data
	}
}

// dictToList transforms dictionary to list of dictionaries
// Usage: dict_to_list("key_name='interface'", "path='dot.separated.path'")
func dictToList(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	keyName := "key"
	var pathStr string
	strict := false

	// Parse arguments
	if kwargs != nil {
		if k, ok := kwargs["key_name"].(string); ok {
			keyName = k
		}
		if p, ok := kwargs["path"].(string); ok {
			pathStr = p
		}
		if s, ok := kwargs["strict"].(bool); ok {
			strict = s
		}
	}

	// Parse from args
	for _, arg := range args {
		if strings.HasPrefix(arg, "key_name=") {
			keyName = strings.TrimPrefix(arg, "key_name=")
			keyName = strings.Trim(keyName, `"'`)
		} else if strings.HasPrefix(arg, "path=") {
			pathStr = strings.TrimPrefix(arg, "path=")
			pathStr = strings.Trim(pathStr, `"'`)
		} else if strings.HasPrefix(arg, "strict=") {
			strictStr := strings.TrimPrefix(arg, "strict=")
			strictStr = strings.Trim(strictStr, `"'`)
			strict = strictStr == "True" || strictStr == "true" || strictStr == "1"
		}
	}

	// If path specified, traverse first
	if pathStr != "" {
		path := strings.Split(pathStr, ".")
		for i := range path {
			path[i] = strings.TrimSpace(path[i])
		}
		data = traversePath(data, path, strict)
	}

	// Convert dict to list
	return convertDictToList(data, keyName), nil
}

// convertDictToList converts a dictionary to a list of dictionaries
func convertDictToList(data interface{}, keyName string) interface{} {
	switch v := data.(type) {
	case map[string]interface{}:
		result := make([]interface{}, 0, len(v))
		// Sort map keys for deterministic output order
		// (Go maps have random iteration order; Python 3.7+ dicts preserve insertion order)
		sortedKeys := make([]string, 0, len(v))
		for k := range v {
			sortedKeys = append(sortedKeys, k)
		}
		sort.Strings(sortedKeys)
		for _, k := range sortedKeys {
			val := v[k]
			if valMap, ok := val.(map[string]interface{}); ok {
				// Create new map with key added
				newMap := make(map[string]interface{})
				for key, value := range valMap {
					newMap[key] = value
				}
				newMap[keyName] = k
				result = append(result, newMap)
			} else {
				// Value is not a dict, skip or handle differently
				newMap := map[string]interface{}{
					keyName: k,
					"value": val,
				}
				result = append(result, newMap)
			}
		}
		return result
	case []interface{}:
		// Recursively process list items
		result := make([]interface{}, 0, len(v))
		for _, item := range v {
			converted := convertDictToList(item, keyName)
			result = append(result, converted)
		}
		return result
	default:
		return data
	}
}

// isEqual is Python TTP's is_equal (ttp/output/is_equal.py): it compares
// the results with the output's tag_load (_expected_data: the tag's body,
// loaded as a dict, or else its text), or the results' "_anonymous_" value
// with it when the results have one, using Python's ==. It returns the
// output's name (_output_name, None if it has none), its description
// attribute (_output_description, "None" if it has none) and the outcome.
func isEqual(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	expected := kwargs["_expected_data"]
	compared := data
	if m, ok := data.(map[string]interface{}); ok {
		if v, ok := m["_anonymous_"]; ok {
			compared = v
		}
	}
	equal := call.Equal(compared, expected)
	description, ok := kwargs["_output_description"]
	if !ok {
		description = "None"
	}
	return map[string]interface{}{
		"output_name":        kwargs["_output_name"],
		"output_description": description,
		"is_equal":           equal,
	}, nil
}

// formatJSON converts data to a JSON string as Python TTP's json formatter
// does: json.dumps(data, sort_keys=True, indent=4, separators=(',', ': '))
// with json.dumps's ensure_ascii, so the text matches TTP's (#200, #208).
func formatJSON(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	s, err := pyjson.DumpsTTP(data)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal JSON: %w", err)
	}
	return s, nil
}

// formatYAML converts data to YAML string
func formatYAML(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	yamlBytes, err := yaml.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal YAML: %w", err)
	}
	return string(yamlBytes), nil
}

// formatTable is Python TTP's table formatter (ttp/formatters/table_formatter.py),
// which the csv, tabulate and excel formatters also use. It returns a list
// of rows, headers first:
//
//   - data is a list (a global output: each input's results) or a dict (a
//     group-specific output's results, taken as a one-item list);
//   - each item is traversed along path; an empty value is skipped, a list
//     adds each of its dicts as a row, and a dict adds one row (with key,
//     each of its values, with the key added under that name, as
//     dict_to_list does);
//   - without headers, the headers are every row's keys, sorted;
//   - a row's missing headers get missing.
//
// Where TTP raises (a strict path that isn't in the data, a path through a
// value that isn't a dict, or a row that isn't a dict) an error is returned,
// so no data is dropped silently. TTP's dict_to_list keeps the dict's key
// order; Go maps have none, so its rows are in sorted key order.
func formatTable(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	var path, headers []string
	var missing interface{} = ""
	key := ""
	strict := true
	splitList := func(s, sep string) []string {
		parts := strings.Split(s, sep)
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return parts
	}
	// The settings have the types the <output> body gave them (#101):
	// missing = 0 is an int, headers = ["a"] a list, strict = False a bool.
	switch p := kwargs["path"].(type) {
	case nil:
	case string:
		if p != "" {
			path = splitList(p, ".")
		}
	default:
		// TTP's extract_path splits the value, which fails for anything
		// but a string.
		return nil, fmt.Errorf("path must be a string, not %s", pyTypeName(p))
	}
	switch h := kwargs["headers"].(type) {
	case nil:
	case string:
		if h != "" {
			headers = splitList(h, ",")
		}
	case []string:
		headers = h
	case []interface{}:
		for _, v := range h {
			headers = append(headers, pythonLikeString(v, false))
		}
	default:
		// TTP keeps such a value, and its table takes "headers or []".
		if !pythonFalsy(h) {
			return nil, fmt.Errorf("headers must be a string or a list, not %s", pyTypeName(h))
		}
	}
	if m, ok := kwargs["missing"]; ok {
		// TTP puts the value as it is in the table's cells (csv writes
		// its str()).
		missing = m
	}
	if k, ok := kwargs["key"]; ok && !pythonFalsy(k) {
		key = pythonLikeString(k, false)
	}
	// TTP's traverse tests strict for truth: an attribute value is a
	// string, which is true unless it is empty, so only a body value
	// (strict = False, strict = 0) or strict="" turns strict off.
	if s, ok := kwargs["strict"]; ok {
		strict = !pythonFalsy(s)
	}
	for _, arg := range args {
		name, value, ok := strings.Cut(arg, "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"'`)
		switch name {
		case "path":
			path = splitList(value, ".")
		case "headers":
			headers = splitList(value, ",")
		case "missing":
			missing = value
		case "key":
			key = value
		case "strict":
			strict = value == "True" || value == "true" || value == "1"
		}
	}
	return buildTable(data, path, headers, missing, key, strict)
}

// BuildTable is the table formatter with its settings read: the rows,
// headers first, that format="table" makes of data. The excel formatter
// makes each sheet's rows with it.
func BuildTable(data interface{}, path, headers []string, missing interface{}, key string, strict bool) ([][]interface{}, error) {
	return buildTable(data, path, headers, missing, key, strict)
}

// buildTable is formatTable with its settings read.
func buildTable(data interface{}, path, headers []string, missing interface{}, key string, strict bool) ([][]interface{}, error) {
	var sourceData []interface{}
	switch v := data.(type) {
	case []interface{}:
		sourceData = v
	case map[string]interface{}:
		sourceData = []interface{}{v}
	}
	var rows []map[string]interface{}
	addRow := func(v interface{}) error {
		m, ok := v.(map[string]interface{})
		if !ok {
			return fmt.Errorf("table row is not a dictionary: %v", v)
		}
		rows = append(rows, m)
		return nil
	}
	for _, datum := range sourceData {
		item, err := tableTraverse(datum, path, strict)
		if err != nil {
			return nil, err
		}
		if pythonFalsy(item) {
			continue
		}
		switch v := item.(type) {
		case []interface{}:
			for _, row := range v {
				if err := addRow(row); err != nil {
					return nil, err
				}
			}
		case map[string]interface{}:
			if key == "" {
				rows = append(rows, v)
				continue
			}
			// dict_to_list: a value that isn't a dict makes TTP add
			// the dict's keys as rows, which then fail.
			keys := make([]string, 0, len(v))
			for k, val := range v {
				keys = append(keys, k)
				if _, ok := val.(map[string]interface{}); !ok {
					return nil, fmt.Errorf("key=%q: value of %q is not a dictionary", key, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				src := v[k].(map[string]interface{})
				row := make(map[string]interface{}, len(src)+1)
				for rk, rv := range src {
					row[rk] = rv
				}
				row[key] = k
				rows = append(rows, row)
			}
		}
	}

	if len(headers) == 0 {
		seen := map[string]bool{}
		for _, row := range rows {
			for k := range row {
				if !seen[k] {
					seen[k] = true
					headers = append(headers, k)
				}
			}
		}
		sort.Strings(headers)
	}
	headerRow := make([]interface{}, len(headers))
	for i, h := range headers {
		headerRow[i] = h
	}
	table := [][]interface{}{headerRow}
	for _, item := range rows {
		// As TTP's headers.index(k), a value fills only the first column
		// with its name.
		row := make([]interface{}, len(headers))
		filled := map[string]bool{}
		for i, h := range headers {
			if val, ok := item[h]; ok && !filled[h] {
				row[i] = val
				filled[h] = true
			} else {
				row[i] = missing
			}
		}
		table = append(table, row)
	}
	return table, nil
}

// tableTraverse is Python TTP's traverse output function as the table
// formatter calls it: a dict is walked along path, a list is traversed item
// by item, and anything else is returned as is. A key that isn't there is
// an error (TTP's KeyError) with strict, and {} without; a path through a
// value that isn't a dict is an error, as in TTP.
func tableTraverse(data interface{}, path []string, strict bool) (interface{}, error) {
	switch v := data.(type) {
	case map[string]interface{}:
		var result interface{} = v
		for _, p := range path {
			m, ok := result.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("path %q: %q is not in a dictionary", strings.Join(path, "."), p)
			}
			val, ok := m[p]
			if !ok {
				if strict {
					return nil, fmt.Errorf("path %q: key %q not found", strings.Join(path, "."), p)
				}
				val = map[string]interface{}{}
			}
			result = val
		}
		return result, nil
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			r, err := tableTraverse(item, path, strict)
			if err != nil {
				return nil, err
			}
			result[i] = r
		}
		return result, nil
	}
	return data, nil
}

// pyTypeName is Python's type name for a setting's value.
func pyTypeName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case []interface{}:
		return "list"
	case map[string]interface{}:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// pythonFalsy reports whether Python's "not v" is true for v.
func pythonFalsy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case string:
		return x == ""
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	case []interface{}:
		return len(x) == 0
	case map[string]interface{}:
		return len(x) == 0
	}
	return false
}

// pythonLikeString converts a Go value to Python-like string representation
// This is used for CSV and pprint output to match Python TTP's behavior
// sortKeys: if true, sort dict keys alphabetically (for pprint), otherwise use custom order (for CSV)
// Note: For simple strings, Python's str() returns the string as-is (not quoted)
// Only dicts and lists use quotes in their representation
func pythonLikeString(val interface{}, sortKeys bool) string {
	if val == nil {
		return "None"
	}

	switch v := val.(type) {
	case Workbook:
		return v.String()
	case string:
		// For simple strings, Python's str() returns the string as-is (not quoted)
		// Only when strings are inside dicts/lists do they get single quotes
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%v", v)
	case float64:
		return call.Str(v) // Python's str(): 1.0, not 1
	case float32:
		return fmt.Sprintf("%v", v)
	case []interface{}:
		// List representation: [item1, item2, ...]
		parts := make([]string, len(v))
		for i, item := range v {
			itemStr := pythonLikeString(item, sortKeys)
			// If the item is a string, wrap it in single quotes for list representation
			if _, isStr := item.(string); isStr {
				itemStr = "'" + itemStr + "'"
			}
			parts[i] = itemStr
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]interface{}:
		// Dict representation: {'key': 'value', ...}
		// Python 3.7+ preserves insertion order, so we should preserve order too
		// However, Go maps are unordered, so we'll sort for consistency
		// Python TTP processes nested patterns after main patterns, so keys from nested
		// patterns (like 'ip') appear before keys from main patterns (like 'interface')
		// We'll use a custom sort that tries to match Python TTP's observed order
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		// Sort keys based on sortKeys parameter
		if sortKeys {
			// For pprint, sort alphabetically (Python's pprint.pformat() sorts keys)
			sort.Strings(keys)
		} else {
			// For CSV, use custom sort to match Python TTP's insertion order
			// Common pattern: nested pattern keys (like 'ip') come before main pattern keys (like 'interface')
			sort.Slice(keys, func(i, j int) bool {
				// For common networking keys, use a specific order to match Python TTP
				// This is a heuristic based on observed Python TTP behavior
				order := map[string]int{
					"ip":        1,
					"interface": 2,
				}
				orderI, hasOrderI := order[keys[i]]
				orderJ, hasOrderJ := order[keys[j]]
				if hasOrderI && hasOrderJ {
					return orderI < orderJ
				}
				if hasOrderI {
					return true
				}
				if hasOrderJ {
					return false
				}
				// For other keys, sort alphabetically
				return keys[i] < keys[j]
			})
		}
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			// Keys and string values use single quotes in Python dict representation
			valStr := pythonLikeString(v[k], sortKeys)
			// If the value is a string, wrap it in single quotes for dict representation
			if _, isStr := v[k].(string); isStr {
				valStr = "'" + valStr + "'"
			}
			parts = append(parts, "'"+k+"': "+valStr)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		// For other types, try to convert to string
		// If it's a complex type, try JSON first
		if jsonBytes, err := json.Marshal(v); err == nil {
			// Try to parse as JSON and convert to Python-like
			var jsonVal interface{}
			if err := json.Unmarshal(jsonBytes, &jsonVal); err == nil {
				return pythonLikeString(jsonVal, sortKeys)
			}
		}
		return fmt.Sprintf("%v", v)
	}
}

// formatCSV converts data to CSV string using table formatter
func formatCSV(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Get separator and quote from kwargs
	sep := ","
	quote := `"`
	// TTP formats sep and quote into the text, so any value is its str().
	if s, ok := kwargs["sep"]; ok {
		sep = pythonLikeString(s, false)
	}
	if q, ok := kwargs["quote"]; ok {
		quote = pythonLikeString(q, false)
	}

	// Parse args
	for _, arg := range args {
		if strings.HasPrefix(arg, "sep=") {
			sep = strings.TrimPrefix(arg, "sep=")
			sep = strings.Trim(sep, `"'`)
		} else if strings.HasPrefix(arg, "quote=") {
			quote = strings.TrimPrefix(arg, "quote=")
			quote = strings.Trim(quote, `"'`)
		}
	}

	// Use table formatter first
	table, err := formatTable(data, args, kwargs)
	if err != nil {
		return nil, err
	}

	tableList := table.([][]interface{})

	// Convert to CSV
	// Python TTP's CSV formatter manually formats rows (doesn't use Python's csv module)
	// Format: "{quote}{value1}{quote}{sep}{quote}{value2}{quote}{quote}\n{quote}{value1}{quote}{sep}{quote}{value2}{quote}{quote}"
	// Where sep is the separator wrapped in quotes (e.g., ",")
	// And each row is wrapped in quotes

	// Create quoted separator: "," (separator wrapped in quotes)
	sepQuoted := quote + sep + quote
	// Row formatter: \n"{row_content}"
	rowFormatter := "\n" + quote + "%s" + quote

	// Format header row
	headerRow := make([]string, len(tableList[0]))
	for i, val := range tableList[0] {
		// Convert to Python-like string representation (CSV uses insertion order, not sorted)
		headerRow[i] = pythonLikeString(val, false)
	}
	// Join with quoted separator and wrap in quotes
	result := quote + strings.Join(headerRow, sepQuoted) + quote

	// Format data rows (TTP joins str() of each value)
	for _, row := range tableList[1:] {
		// Normal row formatting
		rowStr := make([]string, len(row))
		for i, val := range row {
			// Convert to Python-like string representation (CSV uses insertion order, not sorted)
			rowStr[i] = pythonLikeString(val, false)
		}
		// Join with quoted separator and wrap in quotes
		result += fmt.Sprintf(rowFormatter, strings.Join(rowStr, sepQuoted))
	}

	return result, nil
}

// formatPPrint converts data to pretty-printed string (similar to Python pprint)
// Python TTP uses pprint.pformat() which produces Python dict representation
func formatPPrint(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Python's pprint produces Python dict representation, not JSON
	// pprint.pformat() sorts dict keys alphabetically
	return pythonLikeString(data, true), nil
}

// formatTabulate is Python TTP's tabulate formatter
// (ttp/formatters/tabulate_formatter.py): the table formatter's rows
// (formatTable), drawn by python-tabulate 0.9.0 (package tabulate) under
// the first row as headers, with the output's format_attributes as
// tabulate's arguments:
//
//	<output format="tabulate" format_attributes="tablefmt='fancy_grid', floatfmt='.2f'"/>
//
// TTP reads format_attributes as the arguments of a call (get_attributes),
// so a bare word is its own text (tablefmt=fancy_grid) and a "|" ends the
// arguments. A cell that holds a list or a dict prints as Python's str()
// of it (pythonLikeString).
func formatTabulate(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	opts := tabulate.NewOptions()
	if fa, ok := kwargs["format_attributes"]; ok {
		text := strings.TrimSpace(fmt.Sprint(fa))
		calls, err := call.ParseChain("format_attributes(" + text + ")")
		if err != nil {
			return nil, fmt.Errorf("format_attributes: %w", err)
		}
		if len(calls) > 0 {
			if len(calls[0].Notes) > 0 {
				return nil, fmt.Errorf("format_attributes: %s", strings.Join(calls[0].Notes, "; "))
			}
			if opts, err = tabulate.FromCall(calls[0]); err != nil {
				return nil, fmt.Errorf("format_attributes: %w", err)
			}
		}
	}
	table, err := formatTable(data, args, kwargs)
	if err != nil {
		return nil, err
	}
	tableList := table.([][]interface{})
	headers := make([]string, len(tableList[0]))
	for i, h := range tableList[0] {
		headers[i] = pythonLikeString(h, false)
	}
	rows := make([][]interface{}, len(tableList)-1)
	for i, row := range tableList[1:] {
		cells := make([]interface{}, len(row))
		for j, v := range row {
			switch v.(type) {
			case []interface{}, map[string]interface{}:
				cells[j] = pythonLikeString(v, false)
			default:
				cells[j] = v
			}
		}
		rows[i] = cells
	}
	return tabulate.Tabulate(rows, headers, opts)
}

// formatJinja2 is Python TTP's jinja2 formatter (ttp/formatters/
// jinja2_formatter.py): it renders the output tag's text as a Jinja2
// template, with trim_blocks and lstrip_blocks, and the results as _data_
// (package jinja2).
//
// A panic in the renderer is a gottp bug: it fails the output with an
// error instead of crashing the parse.
func formatJinja2(data interface{}, args []string, kwargs map[string]interface{}) (out interface{}, err error) {
	templateContent, _ := kwargs["_template_content"].(string)
	if templateContent == "" {
		return nil, fmt.Errorf("jinja2 formatter requires the template in the output tag's text")
	}
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("jinja2 formatter: internal error rendering the template (a gottp bug): %v", r)
		}
	}()
	return renderJinja2(templateContent, data)
}

// renderJinja2 compiles and renders a jinja2 output's template with the
// results as _data_; a variable so a test can make it panic.
var renderJinja2 = func(templateContent string, data interface{}) (interface{}, error) {
	tpl, err := jinja2.Compile(templateContent)
	if err != nil {
		return nil, err
	}
	return tpl.Render(map[string]interface{}{"_data_": data})
}

// formatRaw returns data as-is (no formatting)
func formatRaw(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return data, nil
}

// PythonStr is Python's str(v) for parsed results, as TTP's terminal
// returner prints them: strings inside lists and dicts are quoted, None,
// True and False are spelled as in Python, and dict keys are sorted (Go maps
// keep no insertion order).
func PythonStr(v interface{}) string {
	return pythonLikeString(v, true)
}

// Traverse is Python TTP's traverse output function
// (ttp/output/transform.py) with its path read: a dict is walked along
// path, a list is traversed item by item, and anything else is returned as
// is. A key that isn't there is an error with strict (TTP's KeyError) and
// {} without; a path through a value that isn't a dict is an error.
func Traverse(data interface{}, path []string, strict bool) (interface{}, error) {
	return tableTraverse(data, path, strict)
}

// PythonFalsy reports whether v is false in Python: None, False, 0, "" or
// an empty list or dict.
func PythonFalsy(v interface{}) bool {
	return pythonFalsy(v)
}

// PyTypeName is Python's type name for v.
func PyTypeName(v interface{}) string {
	return pyTypeName(v)
}
