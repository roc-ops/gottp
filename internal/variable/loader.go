package variable

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/roc-ops/gottp/internal/pyjson"
)

// Loader loads variables from various formats
type Loader struct {
	// Warnings holds what LoadPython read leniently, where Python TTP's
	// exec would fail: a dict or list that is JSON but not a Python literal
	// (true, false, null), and a bare true, false, null or none.
	Warnings []string
	// Skipped holds the lines LoadPython skipped because they are not a
	// name = value line (Python's exec would run them, or fail).
	Skipped []string
	// NotLiteral holds the name = value lines LoadPython read whose value
	// is not a Python literal, in order; it keeps such a value as its
	// text (Python's exec would evaluate it, or fail).
	NotLiteral []NotLiteralLine
	fellBack   bool // set by parsePythonValue when it keeps a value as text
	// PyKeys holds the keys of the data LoadTag loaded that aren't Python
	// strings (nil when there are none).
	PyKeys PyKeys
	keys   keyTypes // collects them while LoadTag loads
	// order and pathOrder collect the dicts' written order while Load
	// loads (see KeyOrder).
	order     dictOrders
	pathOrder VarsOrder
	// top is the written order of the loaded data's top-level keys (see
	// TopKeyOrder).
	top []string
}

// testHookLine, when set (by a test), runs before LoadPython reads each
// line: a test forces a garbage collection there, so a value a later line
// replaces is freed and its memory reused.
var testHookLine func()

// NotLiteralLine is a name = value line whose value is not a Python
// literal (see Loader.NotLiteral).
type NotLiteralLine struct {
	Key, Value, Line string
}

// NewLoader creates a new variable loader
func NewLoader() *Loader {
	return &Loader{}
}

// Load loads variables based on format
func (l *Loader) Load(data string, format string) (map[string]interface{}, error) {
	l.order, l.pathOrder, l.top = nil, nil, nil
	switch strings.ToLower(format) {
	case "python":
		l.order = dictOrders{}
		v, err := l.LoadPython(data)
		if _, ok := l.order[tuplesSeen]; !ok {
			return v, err
		}
		// Its tuples are pyTuples: record their paths, and make them
		// the lists gottp's values hold.
		for name, x := range v {
			walkTuples(x, []interface{}{name}, l.recordPath, 1)
		}
		for name, x := range v {
			v[name] = convertTuples(x, 1)
		}
		return v, err
	case "yaml":
		v, err := l.LoadYAML(data)
		if err == nil {
			yamlKeyOrder([]byte(data), v, l.recordPath)
		}
		return v, err
	case "json":
		v, err := l.LoadJSON(data)
		if err == nil {
			jsonKeyOrder([]byte(data), v, l.recordPath)
		}
		return v, err
	case "csv":
		return l.LoadCSV(data, "")
	case "ini":
		return l.loadINI([]string{data})
	default:
		return nil, fmt.Errorf("unsupported variable format: %s", format)
	}
}

// LoadTag loads a <vars> or <lookup> tag's data as Python TTP's load_struct
// does: body is the tag's text and included the text of each file its
// include= attribute names (nil without include=). For python, yaml, json
// and csv the files' text goes after the body, each after a newline, and
// the whole is loaded; ini reads the files first and the body over them,
// so the body's keys win. key is the csv key= column (the first column
// when empty).
func (l *Loader) LoadTag(body string, included []string, format, key string) (map[string]interface{}, error) {
	l.keys = keyTypes{}
	defer func() { l.keys = nil }()
	result, err := l.loadTag(body, included, format, key)
	if err == nil {
		l.PyKeys = collectPyKeys(result, l.keys)
	}
	return result, err
}

func (l *Loader) loadTag(body string, included []string, format, key string) (map[string]interface{}, error) {
	format = strings.ToLower(format)
	if format == "ini" {
		// One configparser reads the files, then the body.
		l.order, l.pathOrder, l.top = nil, nil, nil
		texts := make([]string, 0, len(included)+1)
		for _, inc := range included {
			texts = append(texts, universalNewlines(inc))
		}
		return l.loadINI(append(texts, body))
	}
	text := body
	for _, inc := range included {
		text += "\n" + inc
	}
	if format == "csv" {
		return l.LoadCSV(text, key)
	}
	return l.Load(text, format)
}

// LoadPython loads Python-formatted variables: name = value lines, whose
// values are Python literals (see parsePythonValue). A value whose
// brackets ({, [ or ( outside string literals) are still open at the end
// of its line goes on over the next lines until they close, as Python
// reads it: a dict, a list or a tuple can span several lines. A value that
// is the name of an earlier variable is that variable's value.
//
// Python TTP execs the text, and when that defines no names it evals it
// (load_python_exec), so a text that is one dict literal loads as that
// dict. gottp does the same; a text that defines no name and is not a dict
// literal (another literal, or code) is an error, and one with nothing but
// comments loads as no variables.
func (l *Loader) LoadPython(data string) (map[string]interface{}, error) {
	result := make(map[string]interface{})
	// order is the variables' assignment order: exec's dict keeps a
	// name where it was first assigned.
	var order []string
	set := func(key string, v interface{}) {
		if _, ok := result[key]; !ok {
			order = append(order, key)
		}
		result[key] = v
	}

	lines := strings.Split(data, "\n")

	var currentKey string
	var currentValue strings.Builder
	depth := 0

	for _, line := range lines {
		if testHookLine != nil {
			testHookLine()
		}
		line = stripPythonComment(strings.TrimSpace(line))

		// Skip empty lines and comments
		if line == "" {
			continue
		}

		// Inside a value spanning several lines: add the line until the
		// brackets close, then parse the whole value.
		if depth > 0 {
			currentValue.WriteString("\n")
			currentValue.WriteString(line)
			depth += pythonBracketDepth(line)
			if depth <= 0 {
				depth = 0
				parsed, err := l.parsePythonValue(currentKey, currentValue.String())
				if errors.Is(err, ErrBytesLiteral) {
					return nil, bytesVarError(currentKey, currentValue.String(), err)
				}
				if err == nil {
					set(currentKey, parsed)
				}
				currentKey = ""
				currentValue.Reset()
			}
			continue
		}

		// Try to parse key = value
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 || !isPythonIdentifier(strings.TrimSpace(parts[0])) || strings.HasPrefix(parts[1], "=") {
			l.Skipped = append(l.Skipped, line)
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if d := pythonBracketDepth(value); d > 0 {
			// The value goes on over the next lines.
			currentKey = key
			currentValue.WriteString(value)
			depth = d
			continue
		}

		if v, ok := result[value]; ok && isPythonIdentifier(value) {
			// b = a: the value of the variable a, as exec gives it.
			set(key, v)
			continue
		}

		l.fellBack = false
		parsed, err := l.parsePythonValue(key, value)
		switch {
		case errors.Is(err, ErrBytesLiteral):
			return nil, bytesVarError(key, value, err)
		case err == nil:
			set(key, parsed)
		case strings.HasPrefix(value, "{"):
			// A dictionary that doesn't parse is kept as its text.
			set(key, value)
		default:
			// Remove quotes if present and use as string
			set(key, strings.Trim(value, `"'`))
		}
		if err != nil || l.fellBack {
			l.NotLiteral = append(l.NotLiteral, NotLiteralLine{Key: key, Value: value, Line: line})
		}
	}

	if depth > 0 {
		// A bracket still open at the end of the text: Python's compile
		// raises SyntaxError, so Python TTP's load_python logs it and loads
		// nothing from the tag (and a named tag then fails, see #413).
		return nil, &PythonSyntaxError{Msg: fmt.Sprintf("%s = %s: a bracket is never closed", currentKey, shorten(currentValue.String(), 60))}
	}
	if len(result) == 0 {
		return l.loadPythonExpression(data)
	}
	l.top = order
	return result, nil
}

// PythonSyntaxError is the error of a python <vars> or <lookup> body that
// Python's compile is sure to reject (a bracket left open): Python TTP's
// load_python logs the SyntaxError and loads nothing from the tag.
type PythonSyntaxError struct{ Msg string }

func (e *PythonSyntaxError) Error() string { return "SyntaxError: " + e.Msg }

// bytesVarError is the error for a variable whose value holds a bytes
// literal (b"x"): Python makes bytes, which gottp has no value for, so
// the template fails to compile rather than load another value (#242).
func bytesVarError(key, value string, err error) error {
	if errors.Is(err, ErrMixedBytes) {
		return &mixedBytesError{fmt.Sprintf("%s = %s", key, shorten(value, 60))}
	}
	return fmt.Errorf("%s = %s: %w", key, shorten(value, 60), ErrBytesVar)
}

// mixedBytesError is the error for a value with a bytes literal next to a
// str literal ("a" b"b"): Python raises SyntaxError, so Python TTP loads
// nothing from the tag (it logs the error). It matches ErrBytesVar: gottp
// fails the compile, as for any bytes literal, rather than load the tag
// without the line.
type mixedBytesError struct{ what string }

func (e *mixedBytesError) Error() string {
	return e.what + ": SyntaxError: cannot mix bytes and nonbytes literals (Python TTP logs it and loads nothing from the tag; gottp fails the compile)"
}

func (e *mixedBytesError) Is(target error) bool { return target == ErrBytesVar }

// ErrBytesVar is the error for a <vars> or <lookup> value holding a bytes
// literal (b"..."), which Python TTP loads as bytes.
var ErrBytesVar = errors.New("a bytes literal (b\"...\") is not supported: Python TTP loads it as bytes, which gottp has no value for (and which TTP's functions, written for str, reject or never match, and its json and yaml outputs can't write); use a str")

// loadPythonExpression loads a Python text that defines no names, as
// load_python_exec's eval does: a dict literal is the variables, a text
// with nothing but comments is none, and anything else is an error.
// Its lines are not name = value lines, so none is reported as skipped.
func (l *Loader) loadPythonExpression(data string) (map[string]interface{}, error) {
	l.Skipped = nil
	text := strings.TrimSpace(data)
	v, err := parsePythonLiteralErr(text, l.keys, l.order)
	if errors.Is(err, ErrMixedBytes) {
		return nil, &mixedBytesError{shorten(text, 60)}
	}
	if errors.Is(err, ErrBytesLiteral) {
		return nil, fmt.Errorf("%s: %w", shorten(text, 60), ErrBytesVar)
	}
	if err == nil {
		if m, ok := v.(map[string]interface{}); ok {
			if keys, ok := l.order.keys(m); ok {
				l.top = keys
			}
			return m, nil
		}
		return nil, fmt.Errorf("the Python text is a %s, not a dict or name = value lines", pythonTypeName(v))
	}
	p := &pyLiteralParser{s: text}
	p.skipSpace()
	if p.i == len(p.s) {
		return map[string]interface{}{}, nil
	}
	return nil, fmt.Errorf("the Python text is neither name = value lines nor a dict literal gottp can read (Python TTP runs it as Python code): %q", shorten(text, 60))
}

// pythonTypeName is the Python type name of a literal's value.
func pythonTypeName(v interface{}) string {
	switch v.(type) {
	case []interface{}:
		return "list"
	case string:
		return "str"
	case bool:
		return "bool"
	case nil:
		return "None"
	case float64:
		return "float"
	}
	return "int"
}

// isPythonIdentifier reports whether s is a Python name (ASCII letters,
// digits and _, not starting with a digit).
func isPythonIdentifier(s string) bool {
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		return false
	}
	for _, c := range s {
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c > 127) {
			return false
		}
	}
	return true
}

// shorten cuts s to at most n bytes, marking a cut with "...".
func shorten(s string, n int) string {
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}

// pythonBracketDepth returns how many more brackets ({, [ and () s opens
// than it closes, outside string literals and comments. A string literal
// is taken to end on its line.
func pythonBracketDepth(s string) int {
	depth, _ := scanPythonLine(s)
	return depth
}

// stripPythonComment cuts a # comment off s, ignoring a # inside a string
// literal, as Python does: b = 5  # note is 5.
func stripPythonComment(s string) string {
	if _, at := scanPythonLine(s); at >= 0 {
		return strings.TrimSpace(s[:at])
	}
	return s
}

// scanPythonLine walks s as one line of Python. It returns the bracket depth
// s adds outside string literals and comments, and the index of the # that
// starts a comment, or -1. Single, double and triple-quoted literals are
// skipped; a literal is taken to end on its line.
func scanPythonLine(s string) (depth, comment int) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			delim := string(c)
			if strings.HasPrefix(s[i:], strings.Repeat(delim, 3)) {
				delim = strings.Repeat(delim, 3)
			}
			i += len(delim)
			for i < len(s) && !strings.HasPrefix(s[i:], delim) {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			i += len(delim) - 1
		case '#':
			return depth, i
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			depth--
		}
	}
	return depth, -1
}

// parsePythonValue parses the Python value of the variable key: a literal
// (string, number, True, False, None, or a dict, list or tuple of
// literals), as Python TTP's exec reads it. A dict or list that isn't a
// Python literal but is JSON once Python's True, False, None and single
// quotes are mapped (so {"a": true}) is read as JSON, and a bare true,
// false, null or none as the bool or None, each with a warning: Python TTP
// fails to load such a <vars> block.
func (l *Loader) parsePythonValue(key, value string) (interface{}, error) {
	value = strings.TrimSpace(value)

	v, err := parsePythonLiteralErr(value, l.keys, l.order)
	if err == nil {
		return v, nil
	}
	if errors.Is(err, ErrBytesLiteral) {
		return nil, err
	}

	switch value {
	case "true", "false", "null", "none":
		l.warnLenient(key, value)
		switch value {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, nil
	}

	if strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}") {
		if v, err := pyjson.Loads([]byte(l.pythonDictToJSON(value))); err == nil {
			if result, ok := v.(map[string]interface{}); ok {
				l.warnLenient(key, value)
				return result, nil
			}
		}
		return nil, fmt.Errorf("failed to parse dictionary")
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		if v, err := pyjson.Loads([]byte(l.pythonListToJSON(value))); err == nil {
			if result, ok := v.([]interface{}); ok {
				l.warnLenient(key, value)
				return result, nil
			}
		}
		return nil, fmt.Errorf("failed to parse list")
	}

	// Anything else (a name, an expression) is kept as its text, without
	// quotes.
	l.fellBack = true
	return strings.Trim(value, `"'`), nil
}

// warnLenient records that key's value was read leniently (see
// parsePythonValue).
func (l *Loader) warnLenient(key, value string) {
	if len(value) > 60 {
		value = value[:57] + "..."
	}
	l.Warnings = append(l.Warnings, fmt.Sprintf("<vars> %s = %s is not a Python literal; gottp reads it as JSON, but Python TTP fails to load this <vars> block", key, value))
}

// pythonDictToJSON converts Python dict syntax to JSON
func (l *Loader) pythonDictToJSON(pythonDict string) string {
	// Replace Python booleans and None
	result := pythonDict
	result = strings.ReplaceAll(result, "True", "true")
	result = strings.ReplaceAll(result, "False", "false")
	result = strings.ReplaceAll(result, "None", "null")

	// Python allows single quotes for strings, JSON requires double quotes
	// But we need to be careful not to replace quotes inside strings
	// Simple approach: replace single quotes with double quotes (works for most cases)
	// This is a simplified approach - for production, use a proper parser
	result = strings.ReplaceAll(result, "'", `"`)

	return result
}

// pythonListToJSON converts Python list syntax to JSON
func (l *Loader) pythonListToJSON(pythonList string) string {
	// Replace Python booleans and None
	result := pythonList
	result = strings.ReplaceAll(result, "True", "true")
	result = strings.ReplaceAll(result, "False", "false")
	result = strings.ReplaceAll(result, "None", "null")

	// Replace single quotes with double quotes
	result = strings.ReplaceAll(result, "'", `"`)

	return result
}

// LoadYAML loads YAML-formatted variables
// A mapping whose keys aren't all strings is read with its keys as
// strings, and their types kept in PyKeys when LoadTag loads it.
func (l *Loader) LoadYAML(data string) (map[string]interface{}, error) {
	var v interface{}
	if err := UnmarshalYAML([]byte(data), &v); err == nil {
		switch m := stringKeyedYAML(v, l.keys, 0).(type) {
		case map[string]interface{}:
			return m, nil
		case nil:
			return nil, nil
		}
	}
	// Not a mapping: yaml.v3's error says so.
	var result map[string]interface{}
	if err := UnmarshalYAML([]byte(data), &result); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}
	return result, nil
}

// LoadJSON loads JSON-formatted variables
// with integers as ints, as Python's json.loads reads them.
func (l *Loader) LoadJSON(data string) (map[string]interface{}, error) {
	v, err := pyjson.Loads([]byte(data))
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}
	result, ok := v.(map[string]interface{})
	if !ok && v != nil {
		return nil, fmt.Errorf("failed to parse JSON: want an object, got %T", v)
	}
	return result, nil
}

// LoadCSV loads CSV data as Python TTP's load_csv does: the first row is
// the headers, and each other row is a dict of its columns, keyed by its
// keyColumn value (the first column when keyColumn is empty), without that
// column. A blank row is skipped, a row shorter than the headers has only
// the columns it has, and a later row with the same key replaces an
// earlier one. A keyColumn the headers lack, a row with more columns than
// the headers, and a row without the key column are errors (Python TTP
// loads nothing for the first and fails on the others).
func (l *Loader) LoadCSV(data string, keyColumn string) (map[string]interface{}, error) {
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to parse CSV: %w", err)
	}
	result := make(map[string]interface{})
	var headers []string
	var top []string
	rowOrder := map[string][]string{}
	keyIndex := 0
	for _, row := range records {
		if len(row) == 0 {
			continue
		}
		if headers == nil {
			headers = row
			if keyColumn != "" {
				keyIndex = -1
				for i, h := range headers {
					if h == keyColumn {
						keyIndex = i
						break
					}
				}
				if keyIndex == -1 {
					return nil, fmt.Errorf("key column %q not found in CSV headers %v", keyColumn, headers)
				}
			}
			continue
		}
		if len(row) > len(headers) {
			return nil, fmt.Errorf("CSV row %v has more columns than the headers %v", row, headers)
		}
		if keyIndex >= len(row) {
			return nil, fmt.Errorf("CSV row %v has no %q column", row, headers[keyIndex])
		}
		item := make(map[string]interface{}, len(row))
		var cols []string
		for j, v := range row {
			if _, seen := item[headers[j]]; !seen && headers[j] != headers[keyIndex] {
				cols = append(cols, headers[j])
			}
			item[headers[j]] = v
		}
		key := item[headers[keyIndex]].(string)
		delete(item, headers[keyIndex])
		if _, seen := result[key]; !seen {
			top = append(top, key)
		}
		result[key] = item
		rowOrder[key] = cols
	}
	// The rows' order, and each row's columns' (the headers' order).
	l.order, l.pathOrder, l.top = nil, nil, nil
	if len(top) > 1 {
		l.top = top
	}
	for _, key := range top {
		if len(rowOrder[key]) > 1 {
			l.recordPath([]interface{}{key}, rowOrder[key])
		}
	}
	return result, nil
}

// LoadFromFile loads variables from a file
func (l *Loader) LoadFromFile(path string, format string) (map[string]interface{}, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %s: %w", path, err)
	}
	return l.Load(string(data), format)
}

// LoadFromReader loads variables from an io.Reader
func (l *Loader) LoadFromReader(reader io.Reader, format string) (map[string]interface{}, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("failed to read from reader: %w", err)
	}
	return l.Load(string(data), format)
}
