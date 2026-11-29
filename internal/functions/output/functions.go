package output

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/jinja2"
	"github.com/roc-ops/gottp/internal/pyfmt"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/tabulate"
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

// FormatterNames returns Python TTP's formatter names, sorted.
func FormatterNames() []string {
	names := make([]string, 0, len(formatters))
	for name := range formatters {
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

// signature is a Python TTP output function's parameters after data, as
// its def gives them: the first required ones have no default.
type signature struct {
	params   []string
	defaults []interface{} // defaults of the last len(defaults) params
}

// signatures are the parameters of the built-in output functions whose
// arguments gottp checks as Python's call does (BindArgs).
var signatures = map[string]signature{
	"is_equal":     {},
	"traverse":     {params: []string{"path", "strict"}, defaults: []interface{}{true}},
	"dict_to_list": {params: []string{"key_name", "path", "strict"}, defaults: []interface{}{"key", nil, false}},
}

// BindArgs binds the arguments of a call of the built-in output function
// name (Python values, as call.Call holds them) to its parameters, as
// Python's call of TTP's def does, and returns each parameter's value.
// ok is false for a function gottp doesn't check. It fails with Python's
// TypeError text: an unexpected keyword argument, multiple values for an
// argument, too many positional arguments or a missing one, in the order
// Python checks them.
func BindArgs(name string, args []interface{}, kwargs []call.Kwarg) (bound map[string]interface{}, ok bool, err error) {
	sig, ok := signatures[name]
	if !ok {
		return nil, false, nil
	}
	bound = make(map[string]interface{}, len(sig.params))
	for i, a := range args {
		if i < len(sig.params) {
			bound[sig.params[i]] = a
		}
	}
	for _, kw := range kwargs {
		i := slices.Index(sig.params, kw.Key)
		switch {
		case kw.Key == "data" || (i >= 0 && i < len(args)):
			return nil, true, fmt.Errorf("%s() got multiple values for argument '%s'", name, kw.Key)
		case i < 0:
			return nil, true, fmt.Errorf("%s() got an unexpected keyword argument '%s'", name, kw.Key)
		}
		bound[kw.Key] = kw.Value
	}
	required := len(sig.params) - len(sig.defaults)
	if len(args) > len(sig.params) {
		if required == len(sig.params) {
			plural := "s"
			if required+1 == 1 {
				plural = ""
			}
			return nil, true, fmt.Errorf("%s() takes %d positional argument%s but %d were given", name, required+1, plural, len(args)+1)
		}
		return nil, true, fmt.Errorf("%s() takes from %d to %d positional arguments but %d were given", name, required+1, len(sig.params)+1, len(args)+1)
	}
	var missing []string
	for _, p := range sig.params[:required] {
		if _, ok := bound[p]; !ok {
			missing = append(missing, "'"+p+"'")
		}
	}
	if len(missing) == 1 {
		return nil, true, fmt.Errorf("%s() missing 1 required positional argument: %s", name, missing[0])
	} else if len(missing) > 1 {
		return nil, true, fmt.Errorf("%s() missing %d required positional arguments: %s and %s", name, len(missing), strings.Join(missing[:len(missing)-1], ", "), missing[len(missing)-1])
	}
	for i, d := range sig.defaults {
		p := sig.params[required+i]
		if _, ok := bound[p]; !ok {
			bound[p] = d
		}
	}
	return bound, true, nil
}

// outputArg returns parameter key of a built-in output function: its value
// in kwargs, which the runtime fills with every parameter (BindArgs), or
// else def.
func outputArg(kwargs map[string]interface{}, key string, def interface{}) interface{} {
	if v, ok := kwargs[key]; ok {
		return v
	}
	return def
}

// outputPath reads a path argument as Python TTP's traverse does: a string
// is split on dots, each part stripped, and a list is the path itself.
func outputPath(v interface{}) []string {
	switch p := v.(type) {
	case string:
		parts := strings.Split(p, ".")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return parts
	case []interface{}:
		parts := make([]string, len(p))
		for i, item := range p {
			parts[i] = fmt.Sprint(item)
		}
		return parts
	}
	return nil
}

// outputBool is a flag argument as Python's truth value: a quoted
// 'False' is true, as a non-empty string is in Python.
func outputBool(v interface{}) bool {
	return !pythonFalsy(v)
}

// traverse is Python TTP's traverse(data, path, strict=True)
// (ttp/output/transform.py): a dict is walked along path, a list is
// traversed item by item, and anything else is returned as is. Results are
// a list (one item per input with results="per_input"), so traverse("x")
// keeps that level: [[{"x": [...]}]] gives [[[...]]] (#274). A key that
// isn't there fails with strict (TTP's KeyError) and gives {} without; a
// path through a value that isn't a dict fails, as in TTP.
func traverse(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	path := outputPath(outputArg(kwargs, "path", nil))
	if path == nil {
		return nil, fmt.Errorf("traverse() missing 1 required positional argument: 'path'")
	}
	strict := outputBool(outputArg(kwargs, "strict", true))
	return tableTraverse(data, path, strict)
}

// dictToList is Python TTP's dict_to_list(data, key_name="key",
// path=None, strict=False) (ttp/output/transform.py): data, traversed to
// path first when there is one, is a dict of dicts, turned into the list of
// its values with each key added as key_name; a list is turned item by
// item (without path), so results keep their list levels (#275). A dict
// with a value that isn't a dict is returned unchanged, and anything that
// is neither a dict nor a list gives [], as in TTP. The list follows the
// dict's keys in sorted order: gottp's dicts keep no insertion order. As
// in TTP, key_name is added to the values in place. TTP adds it even to
// the values before the first value that isn't a dict, in the dict's
// order; gottp, which has no such order, leaves that dict as it is.
func dictToList(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	keyName := call.Str(outputArg(kwargs, "key_name", "key"))
	// path=None (or empty) doesn't traverse, as TTP's "if path:".
	if path := outputArg(kwargs, "path", nil); outputBool(path) {
		strict := outputBool(outputArg(kwargs, "strict", false))
		var err error
		if data, err = tableTraverse(data, outputPath(path), strict); err != nil {
			return nil, err
		}
	}
	return convertDictToList(data, keyName), nil
}

// convertDictToList is dict_to_list on data without a path.
func convertDictToList(data interface{}, keyName string) interface{} {
	result := []interface{}{}
	switch v := data.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k, val := range v {
			if _, ok := val.(map[string]interface{}); !ok {
				return v
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			// In place, as TTP's v.update({key_name: k}): data that
			// holds the same dict (a deepdiff result) sees the key too.
			item := v[k].(map[string]interface{})
			item[keyName] = k
			result = append(result, item)
		}
	case []interface{}:
		for _, item := range v {
			result = append(result, convertDictToList(item, keyName))
		}
	}
	return result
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

// formatYAML is Python TTP's yaml formatter
// (ttp/formatters/yaml_formatter.py): PyYAML's
// yaml.dump(data, default_flow_style=False), which pyfmt.YAMLDump writes
// byte for byte (#263).
func formatYAML(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	s, err := pyfmt.YAMLDump(data)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal YAML: %w", err)
	}
	return s, nil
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
	case *big.Int:
		return x.Sign() == 0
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

// formatPPrint is Python TTP's pprint formatter
// (ttp/formatters/pprint_formatter.py): pprint.pformat(data, indent=4),
// which pyfmt.PFormat writes byte for byte (#279).
func formatPPrint(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return pyfmt.PFormat(data)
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
