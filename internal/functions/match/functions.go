package match

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/pymethod"
)

// Cached compiled regexes for performance
var (
	ipRegex = regexp.MustCompile(`^(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?:\*)?$`)
)

// Function represents a match function
type Function func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// Registry holds all registered match functions
type Registry struct {
	functions map[string]Function
}

// NewRegistry creates a new function registry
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

// registerBuiltins registers all built-in match functions
func (r *Registry) registerBuiltins() {
	// upper, lower, strip, lstrip, rstrip, split, replace, startswith and
	// endswith are not TTP match functions: TTP runs the str methods of
	// those names (getattr fallback), as gottp does (package pymethod).
	r.Register("join", join)
	r.Register("IP", ip)
	r.Register("mac_eui", macEUI)
	// column("HDR") is gottp's column check (ADR 0007), which the parse
	// runtime runs: it needs the value's place in its line.
	r.Register("column", column)

	// Register additional functions
	r.registerMoreFunctions()

	// Register condition functions
	r.RegisterConditionFunctions()
}

// column stands for gottp's column check in the registry, so the name is
// a known match function. The parse runtime runs the check itself
// (internal/compiled, ADR 0007) and never calls this; a caller that does
// gets an error, never an unchecked value.
func column(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return nil, fmt.Errorf("column() is checked by the parse runtime, which needs the value's place in its line")
}

// join is TTP's join(data, char) (ttp/match/string.py): a list is joined
// with char, as Python's char.join(data), and any other value is returned
// unchanged (#234). As in Python, a list item that isn't a string raises
// TypeError, which fails the parse.
func join(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	delim := ","
	if len(args) > 0 {
		delim = args[0]
	}
	switch v := value.(type) {
	case []interface{}:
		parts := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, pymethod.Raise("TypeError", "sequence item %d: expected str instance, %s found", i, pymethod.TypeName(item))
			}
			parts[i] = s
		}
		return strings.Join(parts, delim), nil
	case []string:
		return strings.Join(v, delim), nil
	}
	return value, nil
}

// ip validates and normalizes IP address
func ip(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := strings.TrimSpace(fmt.Sprintf("%v", value))
	// Use cached compiled regex for better performance
	if ipRegex.MatchString(str) {
		return str, nil
	}
	return str, nil // Return as-is if not valid IP
}

// macEUI converts a MAC address to EUI format, as TTP's mac_eui does:
// it removes the delimiters [.:-], lowercases, pads an alphanumeric
// result of fewer than 12 characters with "0"s and joins it in pairs
// with colons ("0007.1122.7a73" -> "00:07:11:22:7a:73"). Text that isn't
// alphanumeric after that (also empty text, or text with spaces) is
// returned unchanged. Like TTP, it doesn't strip the value.
func macEUI(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	var buf strings.Builder
	buf.Grow(len(str))
	for _, r := range str {
		if r != ':' && r != '-' && r != '.' {
			buf.WriteRune(r)
		}
	}
	mac := pymethod.Lower(buf.String())
	if !pymethod.IsAlnum(mac) {
		return value, nil
	}
	rs := []rune(mac)
	for len(rs) < 12 {
		rs = append(rs, '0')
	}
	var out strings.Builder
	for i := 0; i < len(rs); i += 2 {
		if i > 0 {
			out.WriteByte(':')
		}
		end := i + 2
		if end > len(rs) {
			end = len(rs)
		}
		out.WriteString(string(rs[i:end]))
	}
	return out.String(), nil
}
