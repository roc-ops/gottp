package output

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/jinja2"
	"github.com/roc-ops/gottp/internal/n2g"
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
	r.Register("n2g", formatN2G)
}

// formatN2G is Python TTP's n2g formatter (ttp/formatters/n2g_formatter.py)
// for a yEd diagram, through gottp's port of N2G (package n2g): each
// result, traversed to path as TTP's traverse does, goes to the diagram's
// from_list or from_dict, and the formatter returns its GraphML text. An
// unknown module returns the data unchanged, as TTP logs it and does; the
// drawio module, algo layouts, SVG nodes and other methods fail.
func formatN2G(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	out, _, err := n2g.Format(data, kwargs, func(d interface{}, path []string) (interface{}, error) {
		if len(path) == 0 {
			return d, nil
		}
		return tableTraverse(d, path, true)
	})
	return out, err
}

// signatures are the parameters of the built-in output functions whose
// arguments gottp checks as Python's call does (BindArgs).
var signatures = map[string]call.Signature{
	"is_equal":     {},
	"traverse":     {Params: []string{"path", "strict"}, Defaults: []interface{}{true}},
	"dict_to_list": {Params: []string{"key_name", "path", "strict"}, Defaults: []interface{}{"key", nil, false}},
}

// BindArgs binds the arguments of a call of the built-in output function
// name (Python values, as call.Call holds them) to its parameters, as
// Python's call of TTP's def does (call.Signature.Bind), and returns each
// parameter's value. ok is false for a function gottp doesn't check.
func BindArgs(name string, args []interface{}, kwargs []call.Kwarg) (bound map[string]interface{}, ok bool, err error) {
	sig, ok := signatures[name]
	if !ok {
		return nil, false, nil
	}
	bound, _, err = sig.Bind(name, args, kwargs)
	return bound, true, err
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
//
// A path that is neither a string nor a list (traverse="1",
// traverse="None") fails as TTP's "for i in path" does, with a TypeError,
// once the traversal reaches a dict; data without one is returned as it
// is, as in TTP.
func traverse(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	p, given := kwargs["path"]
	if !given {
		return nil, fmt.Errorf("traverse() missing 1 required positional argument: 'path'")
	}
	path := outputPath(p)
	if path == nil {
		if _, ok := p.(map[string]interface{}); ok {
			return nil, fmt.Errorf("traverse(path=%s): gottp can't traverse a dict's keys, whose order it doesn't keep", call.Repr(p))
		}
		if holdsDict(data) {
			return nil, fmt.Errorf("TypeError: '%s' object is not iterable", pyTypeName(p))
		}
		return data, nil
	}
	strict := outputBool(outputArg(kwargs, "strict", true))
	return tableTraverse(data, path, strict)
}

// holdsDict reports whether traverse reaches a dict in data: data is one,
// or a list (at any depth) holds one.
func holdsDict(data interface{}) bool {
	switch v := data.(type) {
	case map[string]interface{}:
		return true
	case []interface{}:
		for _, item := range v {
			if holdsDict(item) {
				return true
			}
		}
	}
	return false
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
	var intKey func(map[string]interface{}, string) (string, bool)
	if f, ok := kwargs[IntKeyArg].(func(map[string]interface{}, string) (string, bool)); ok {
		intKey = f
	}
	s, err := pyjson.DumpsTTPWith(data, intKey)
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
	s, err := pyfmt.YAMLDumpWith(data, intKeyOptions(kwargs))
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
			headers = append(headers, pythonLikeString(v))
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
		key = pythonLikeString(k)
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
	return buildTable(data, path, headers, missing, key, strict, intKeyFunc(kwargs), intKeySeqFunc(kwargs))
}

// BuildTable is the table formatter with its settings read: the rows,
// headers first, that format="table" makes of data. The excel formatter
// makes each sheet's rows with it.
func BuildTable(data interface{}, path, headers []string, missing interface{}, key string, strict bool) ([][]interface{}, error) {
	return buildTable(data, path, headers, missing, key, strict, nil, nil)
}

// buildTable is formatTable with its settings read. intKey reports the
// results' int keys (dynamic_path_key_to_int, IntKeyArg), nil for none:
// a key= column holds such a key as an int, and a header made of one is
// an int, as in TTP (#406). seq gives the order the int keys were added
// in (IntKeySeqArg): a key= column's rows are in that order, as TTP's
// dict_to_list walks the dict.
func buildTable(data interface{}, path, headers []string, missing interface{}, key string, strict bool, intKey func(map[string]interface{}, string) (string, bool), seq func(map[string]interface{}, string) (int, bool)) ([][]interface{}, error) {
	var sourceData []interface{}
	switch v := data.(type) {
	case []interface{}:
		sourceData = v
	case map[string]interface{}:
		sourceData = []interface{}{v}
	}
	var rows []map[string]interface{}
	// srcs[i] is the results' map whose keys rows[i] has (rows[i] itself,
	// or the record a key= row copies), where intKey finds its int keys.
	var srcs []map[string]interface{}
	addRow := func(v interface{}) error {
		m, ok := v.(map[string]interface{})
		if !ok {
			return fmt.Errorf("table row is not a dictionary: %v", v)
		}
		rows = append(rows, m)
		srcs = append(srcs, m)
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
				srcs = append(srcs, v)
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
			if intKey != nil {
				if err := intKeyRowOrder(v, keys, intKey, seq); err != nil {
					return nil, err
				}
			}
			for _, k := range keys {
				src := v[k].(map[string]interface{})
				row := make(map[string]interface{}, len(src)+1)
				for rk, rv := range src {
					row[rk] = rv
				}
				row[key] = k
				if intKey != nil {
					if d, ok := intKey(v, k); ok {
						// dict_to_list sets the key itself: an int.
						row[key] = digitsInt(d)
					}
				}
				rows = append(rows, row)
				srcs = append(srcs, src)
			}
		}
	}

	// intHeaders holds the headers that are int keys, with their digits.
	var intHeaders map[string]string
	if len(headers) == 0 {
		seen := map[string]bool{}
		for i, row := range rows {
			for k := range row {
				if intKey != nil {
					if d, ok := intKey(srcs[i], k); ok {
						if intHeaders == nil {
							intHeaders = map[string]string{}
						}
						intHeaders[k] = d
					}
				}
				if !seen[k] {
					seen[k] = true
					headers = append(headers, k)
				}
			}
		}
		sort.Strings(headers)
		if len(intHeaders) > 0 {
			if len(intHeaders) != len(headers) {
				// TTP's sorted() of int and str headers.
				return nil, fmt.Errorf("TypeError: '<' not supported between instances of 'str' and 'int' (the table's headers are the int keys %s and str keys, which Python TTP's table formatter can't sort)", strings.Join(sortedIntHeaders(intHeaders), ", "))
			}
			sort.Slice(headers, func(i, j int) bool {
				a, b := intHeaders[headers[i]], intHeaders[headers[j]]
				if len(a) != len(b) {
					return len(a) < len(b)
				}
				return a < b
			})
		}
	}
	headerRow := make([]interface{}, len(headers))
	for i, h := range headers {
		headerRow[i] = h
		if d, ok := intHeaders[h]; ok {
			headerRow[i] = digitsInt(d)
		}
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

// intKeyRowOrder puts keys, the keys of v that dict_to_list makes rows
// of, in the order TTP's dict walks them: a dict whose keys are all ints
// in the order they were added (seq). A dict with int and str keys fails
// (pyfmt.ErrMixedKeyOrder), as gottp doesn't keep the str keys' order;
// without seq the int keys come first, by value.
func intKeyRowOrder(v map[string]interface{}, keys []string, intKey func(map[string]interface{}, string) (string, bool), seq func(map[string]interface{}, string) (int, bool)) error {
	ints := 0
	for _, k := range keys {
		if _, ok := intKey(v, k); ok {
			ints++
		}
	}
	if ints == 0 {
		return nil
	}
	if seq != nil {
		if ints != len(keys) {
			return pyfmt.ErrMixedKeyOrder
		}
		sort.SliceStable(keys, func(i, j int) bool {
			a, _ := seq(v, keys[i])
			b, _ := seq(v, keys[j])
			return a < b
		})
		return nil
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, aInt := intKey(v, keys[i])
		b, bInt := intKey(v, keys[j])
		if aInt != bInt || !aInt {
			return aInt && !bInt
		}
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})
	return nil
}

// digitsInt is the int of an int key's decimal digits: an int, or a
// *big.Int when it doesn't fit.
func digitsInt(d string) interface{} {
	if n, err := strconv.Atoi(d); err == nil {
		return n
	}
	n, _ := new(big.Int).SetString(d, 10)
	return n
}

// sortedIntHeaders lists the int headers' digits in order, for an error.
func sortedIntHeaders(h map[string]string) []string {
	out := make([]string, 0, len(h))
	for _, d := range h {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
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

// PyStr is Python's str() of a cell of the table formatter's rows, as the
// csv formatter writes it (pythonLikeString).
func PyStr(val interface{}) string {
	return pythonLikeString(val)
}

// pythonLikeString is Python's str(val) (pyfmt.Str) for a csv, tabulate
// or table cell: a string is its own text, and a string inside a list or
// dict is quoted and escaped as Python's repr() writes it. Go maps keep no
// insertion order, so a dict's keys are in cellKeyLess's order.
func pythonLikeString(val interface{}) string {
	return pyStrOrdered(val, cellKeyLess)
}

// pyStrOrdered is pyfmt.StrOrdered of val, a Workbook its own text.
func pyStrOrdered(val interface{}, less func(a, b string) bool) string {
	return pyStrWith(val, less, nil)
}

// pyStrWith is pyStrOrdered read with opts (pyfmt.StrWith).
func pyStrWith(val interface{}, less func(a, b string) bool, opts *pyfmt.Options) string {
	if w, ok := val.(Workbook); ok {
		return w.String()
	}
	s, err := pyfmt.StrWith(val, less, opts)
	if err != nil {
		// Results never hold themselves; a value that does is written
		// as Go writes it rather than dropped.
		return fmt.Sprint(val)
	}
	return s
}

// cellKeyLess orders a dict cell's keys: "ip" before "interface" before
// the rest, sorted. TTP prints a dict in the order its results added the
// keys, which gottp's maps don't keep; for the most common template
// (interface {{ interface }} / ip address {{ ip }}) TTP adds ip first, and
// this order gives its text. Other records differ in key order (#414).
func cellKeyLess(a, b string) bool {
	return cellKeyRank(a) < cellKeyRank(b)
}

func cellKeyRank(k string) int {
	switch k {
	case "ip":
		return 0
	case "interface":
		return 1
	}
	return 2
}

// formatCSV converts data to CSV string using table formatter
func formatCSV(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// Get separator and quote from kwargs
	sep := ","
	quote := `"`
	// TTP formats sep and quote into the text, so any value is its str().
	if s, ok := kwargs["sep"]; ok {
		sep = pythonLikeString(s)
	}
	if q, ok := kwargs["quote"]; ok {
		quote = pythonLikeString(q)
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
	ik := intKeyFunc(kwargs)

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
		if _, isStr := val.(string); !isStr && ik != nil {
			// sep.join(table[0]) of an int key's header.
			return nil, fmt.Errorf("TypeError: sequence item %d: expected str instance, %s found", i, pyTypeName(val))
		}
		// Convert to Python-like string representation (CSV uses insertion order, not sorted)
		headerRow[i] = pythonLikeString(val)
	}
	// Join with quoted separator and wrap in quotes
	result := quote + strings.Join(headerRow, sepQuoted) + quote

	// Format data rows (TTP joins str() of each value)
	for _, row := range tableList[1:] {
		// Normal row formatting
		rowStr := make([]string, len(row))
		for i, val := range row {
			// Convert to Python-like string representation (CSV uses insertion order, not sorted)
			if rowStr[i], err = cellString(val, kwargs); err != nil {
				return nil, err
			}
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
	return pyfmt.PFormatWith(data, intKeyOptions(kwargs))
}

// IntKeyArg is the formatter argument that gives the yaml and pprint
// formatters the results' int keys (dynamic_path_key_to_int): a
// func(map[string]interface{}, string) (string, bool), as
// pyfmt.Options.IntKey.
const IntKeyArg = "_int_key"

// intKeyOptions reads IntKeyArg from kwargs.
func intKeyOptions(kwargs map[string]interface{}) *pyfmt.Options {
	if f := intKeyFunc(kwargs); f != nil {
		return &pyfmt.Options{IntKey: f}
	}
	return nil
}

// intKeyFunc is IntKeyArg's function in kwargs, nil when there is none.
func intKeyFunc(kwargs map[string]interface{}) func(map[string]interface{}, string) (string, bool) {
	f, _ := kwargs[IntKeyArg].(func(map[string]interface{}, string) (string, bool))
	return f
}

// IntKeySeqArg is the formatter argument that gives the table, csv and
// tabulate formatters the order the results' int keys were added in: a
// func(map[string]interface{}, string) (int, bool), as
// pyfmt.Options.IntKeySeq.
const IntKeySeqArg = "_int_key_seq"

// intKeySeqFunc is IntKeySeqArg's function in kwargs, nil when there is
// none.
func intKeySeqFunc(kwargs map[string]interface{}) func(map[string]interface{}, string) (int, bool) {
	f, _ := kwargs[IntKeySeqArg].(func(map[string]interface{}, string) (int, bool))
	return f
}

// cellString is pythonLikeString with the results' int keys (kwargs'
// IntKeyArg, none when it has none) written as ints, in the order they
// were added (IntKeySeqArg), as Python's str() writes a dict.
func cellString(val interface{}, kwargs map[string]interface{}) (string, error) {
	intKey := intKeyFunc(kwargs)
	if intKey == nil {
		return pythonLikeString(val), nil
	}
	if w, ok := val.(Workbook); ok {
		return w.String(), nil
	}
	return pyfmt.StrWith(val, cellKeyLess, &pyfmt.Options{IntKey: intKey, IntKeySeq: intKeySeqFunc(kwargs)})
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
		headers[i] = pythonLikeString(h)
	}
	rows := make([][]interface{}, len(tableList)-1)
	for i, row := range tableList[1:] {
		cells := make([]interface{}, len(row))
		for j, v := range row {
			switch v.(type) {
			case []interface{}, map[string]interface{}:
				if cells[j], err = cellString(v, kwargs); err != nil {
					return nil, err
				}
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
// returner prints them: strings inside lists and dicts are quoted and
// escaped as Python's repr() writes them (pyfmt.Repr), None,
// True and False are spelled as in Python, and dict keys are sorted (Go maps
// keep no insertion order).
func PythonStr(v interface{}) string {
	return pyStrOrdered(v, nil)
}

// PythonStrIntKeys is PythonStr with the results' int keys
// (dynamic_path_key_to_int) written as ints, in the order they were added
// to their dict, as Python's str() writes them: intKey and seq report
// them, as pyfmt.Options.IntKey and IntKeySeq. A dict with int and str
// keys fails (pyfmt.ErrMixedKeyOrder).
func PythonStrIntKeys(v interface{}, intKey func(map[string]interface{}, string) (string, bool), seq func(map[string]interface{}, string) (int, bool)) (string, error) {
	if w, ok := v.(Workbook); ok {
		return w.String(), nil
	}
	return pyfmt.StrWith(v, nil, &pyfmt.Options{IntKey: intKey, IntKeySeq: seq})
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
