package variable

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/roc-ops/gottp/internal/pyjson"
	"gopkg.in/yaml.v3"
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
}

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
	switch format {
	case "python":
		return l.LoadPython(data)
	case "yaml":
		return l.LoadYAML(data)
	case "json":
		return l.LoadJSON(data)
	case "csv":
		return l.LoadCSV(data, "")
	case "ini":
		return l.LoadINI(data)
	default:
		return nil, fmt.Errorf("unsupported variable format: %s", format)
	}
}

// LoadPython loads Python-formatted variables. A value whose brackets
// ({, [ or ( outside string literals) are still open at the end of its line
// goes on over the next lines until they close, as Python reads it: a dict,
// a list or a tuple can span several lines.
func (l *Loader) LoadPython(data string) (map[string]interface{}, error) {
	result := make(map[string]interface{})

	lines := strings.Split(data, "\n")

	var currentKey string
	var currentValue strings.Builder
	depth := 0

	for _, line := range lines {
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
				if parsed, err := l.parsePythonValue(currentKey, currentValue.String()); err == nil {
					result[currentKey] = parsed
				}
				currentKey = ""
				currentValue.Reset()
			}
			continue
		}

		// Try to parse key = value
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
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

		l.fellBack = false
		parsed, err := l.parsePythonValue(key, value)
		switch {
		case err == nil:
			result[key] = parsed
		case strings.HasPrefix(value, "{"):
			// A dictionary that doesn't parse is kept as its text.
			result[key] = value
		default:
			// Remove quotes if present and use as string
			result[key] = strings.Trim(value, `"'`)
		}
		if err != nil || l.fellBack {
			l.NotLiteral = append(l.NotLiteral, NotLiteralLine{Key: key, Value: value, Line: line})
		}
	}

	return result, nil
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

	if v, ok := parsePythonLiteral(value); ok {
		return v, nil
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
func (l *Loader) LoadYAML(data string) (map[string]interface{}, error) {
	var result map[string]interface{}
	if err := yaml.Unmarshal([]byte(data), &result); err != nil {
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

// LoadCSV loads CSV-formatted variables
func (l *Loader) LoadCSV(data string, keyColumn string) (map[string]interface{}, error) {
	reader := csv.NewReader(strings.NewReader(data))
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to parse CSV: %w", err)
	}

	if len(records) == 0 {
		return make(map[string]interface{}), nil
	}

	// First row is headers
	headers := records[0]
	result := make(map[string]interface{})

	// If key column specified, create map
	if keyColumn != "" {
		keyIndex := -1
		for i, h := range headers {
			if h == keyColumn {
				keyIndex = i
				break
			}
		}
		if keyIndex == -1 {
			return nil, fmt.Errorf("key column %s not found", keyColumn)
		}

		for i := 1; i < len(records); i++ {
			if keyIndex < len(records[i]) {
				key := records[i][keyIndex]
				item := make(map[string]interface{})
				for j, header := range headers {
					if j < len(records[i]) {
						item[header] = records[i][j]
					}
				}
				result[key] = item
			}
		}
	} else {
		// Convert to list of maps
		items := make([]map[string]interface{}, 0, len(records)-1)
		for i := 1; i < len(records); i++ {
			item := make(map[string]interface{})
			for j, header := range headers {
				if j < len(records[i]) {
					item[header] = records[i][j]
				}
			}
			items = append(items, item)
		}
		result["_items_"] = items
	}

	return result, nil
}

// LoadINI loads INI-formatted variables
func (l *Loader) LoadINI(data string) (map[string]interface{}, error) {
	result := make(map[string]interface{})
	currentSection := ""

	lines := strings.Split(data, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}

		// Section header
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			currentSection = strings.Trim(line, "[]")
			result[currentSection] = make(map[string]interface{})
			continue
		}

		// Key=value or Key:value (INI format supports both)
		// Check for : first (more common in INI), then =
		var parts []string
		if strings.Contains(line, ":") {
			parts = strings.SplitN(line, ":", 2)
		} else if strings.Contains(line, "=") {
			parts = strings.SplitN(line, "=", 2)
		}

		if len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			value := strings.TrimSpace(parts[1])

			if currentSection != "" {
				if section, ok := result[currentSection].(map[string]interface{}); ok {
					section[key] = value
				}
			} else {
				result[key] = value
			}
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
