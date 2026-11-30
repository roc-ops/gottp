package match

import (
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"
)

// ConditionResult represents the result of a condition function
// If Condition is false, the match should be rejected
type ConditionResult struct {
	Value     interface{}
	Condition bool
}

// IsConditionFunction checks if a function name is a condition function
func IsConditionFunction(name string) bool {
	conditionFunctions := map[string]bool{
		"contains":         true,
		"contains_re":     true,
		"startswith_re":   true,
		"endswith_re":     true,
		"notstartswith":   true,
		"notstartswith_re": true,
		"notendswith":     true,
		"notendswith_re":   true,
		"exclude":         true,
		"exclude_re":      true,
		"equal":           true,
		"notequal":        true,
		"isdigit":         true,
		"notdigit":        true,
		"greaterthan":     true,
		"lessthan":        true,
		"is_ip":           true,
		"cidr_match":      true,
	}
	return conditionFunctions[name]
}

// RegisterConditionFunctions registers all condition functions
func (r *Registry) RegisterConditionFunctions() {
	r.Register("contains", contains)
	r.Register("contains_re", containsRe)
	r.Register("startswith_re", startswithRe)
	r.Register("endswith_re", endswithRe)
	r.Register("notstartswith", notstartswith)
	r.Register("notstartswith_re", notstartswithRe)
	r.Register("notendswith", notendswith)
	r.Register("notendswith_re", notendswithRe)
	r.Register("exclude", exclude)
	r.Register("exclude_re", excludeRe)
	r.Register("equal", equal)
	r.Register("notequal", notequal)
	r.Register("isdigit", isdigit)
	r.Register("notdigit", notdigit)
	r.Register("greaterthan", greaterthan)
	r.Register("lessthan", lessthan)
	r.Register("is_ip", isIP)
	r.Register("cidr_match", cidrMatch)
}

// contains checks if value contains any of the given patterns
func contains(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)

	// Check if any pattern is contained in the string; with none, TTP's
	// loop ends and returns False.
	for _, pattern := range args {
		if strings.Contains(str, pattern) {
			return &ConditionResult{Value: value, Condition: true}, nil
		}
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// containsRe checks if value contains a regex pattern
func containsRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly(pattern)
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}


// startswithRe checks if value starts with a regex pattern
func startswithRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly("^" + pattern)
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}


// endswithRe checks if value ends with a regex pattern
func endswithRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly(pattern + "$")
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// notstartswith checks if value does NOT start with the given prefix (non-regex)
func notstartswith(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	prefix := args[0]
	if !strings.HasPrefix(str, prefix) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// notstartswithRe checks if value does NOT start with a regex pattern
func notstartswithRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly("^" + pattern)
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if !re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// notendswith checks if value does NOT end with the given suffix (non-regex)
func notendswith(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	suffix := args[0]
	if !strings.HasSuffix(str, suffix) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// notendswithRe checks if value does NOT end with a regex pattern
func notendswithRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly(pattern + "$")
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if !re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// exclude checks if value does NOT contain the pattern
func exclude(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	if !strings.Contains(str, pattern) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// excludeRe checks if value does NOT match a regex pattern
func excludeRe(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	str := fmt.Sprintf("%v", value)
	
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	pattern := args[0]
	re, err := pyre.CachedMatchOnly(pattern)
	if err != nil {
		return &ConditionResult{Value: value, Condition: false}, err
	}
	
	if !re.Search(str) {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	
	return &ConditionResult{Value: value, Condition: false}, nil
}

// equal checks if value equals the given value, as TTP's data == value:
// by type and value (call.Equal), so the string "True" doesn't equal
// True and "1" doesn't equal 1. The runtime passes the argument as Python
// reads it in kwargs["_equal_value"]; without it (a direct call) the
// value's text is compared with args[0].
func equal(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	eq, ok := equalTo(value, args, kwargs)
	return &ConditionResult{Value: value, Condition: !ok || eq}, nil
}

// notequal checks if value does NOT equal the given value (see equal).
func notequal(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	eq, ok := equalTo(value, args, kwargs)
	return &ConditionResult{Value: value, Condition: !ok || !eq}, nil
}

// equalTo compares value with the argument of equal() or notequal(); ok
// is false when there is no argument.
func equalTo(value interface{}, args []string, kwargs map[string]interface{}) (eq, ok bool) {
	if v, ok := kwargs["_equal_value"]; ok {
		return call.Equal(value, v), true
	}
	if len(args) == 0 {
		return false, false
	}
	return fmt.Sprintf("%v", value) == args[0], true
}

// isdigit checks if value is a digit string (all characters are digits)
func isdigit(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	// TTP: data.strip().isdigit(), Python's Unicode digits (#159).
	return &ConditionResult{Value: value, Condition: pymethod.StripIsDigit(fmt.Sprintf("%v", value))}, nil
}

// notdigit checks if value is NOT a digit string
func notdigit(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return &ConditionResult{Value: value, Condition: !pymethod.StripIsDigit(fmt.Sprintf("%v", value))}, nil
}

// compareDigits is the comparison of TTP's greaterthan and lessthan
// (ttp/match/string.py): both sides, stripped, must be digits
// (str.isdigit(), any Unicode digit), and int() compares them, at any size.
// ok is false otherwise, which fails the condition. As in Python, a value
// that isn't a string has no strip() (AttributeError), and a digit int()
// doesn't read, such as "²", raises ValueError; both fail the parse.
func compareDigits(value interface{}, arg string) (cmp int, ok bool, err error) {
	s, isStr := value.(string)
	if !isStr {
		return 0, false, pymethod.Raise("AttributeError", "'%s' object has no attribute 'strip'", pymethod.TypeName(value))
	}
	if !pymethod.StripIsDigit(s) || !pymethod.StripIsDigit(arg) {
		return 0, false, nil
	}
	// int(data.strip()): str.strip() takes \x1c to \x1f too, int() not.
	a, err := pymethod.Int(strings.TrimFunc(s, pymethod.IsSpace))
	if err != nil {
		return 0, false, err
	}
	b, err := pymethod.Int(strings.TrimFunc(arg, pymethod.IsSpace))
	if err != nil {
		return 0, false, err
	}
	c, _ := call.Compare(a, b)
	return c, true, nil
}

// greaterthan is TTP's greaterthan(data, value): data.strip() and
// value.strip() are digits and int(data) > int(value).
func greaterthan(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	c, ok, err := compareDigits(value, args[0])
	if err != nil {
		return nil, err
	}
	return &ConditionResult{Value: value, Condition: ok && c == 1}, nil
}

// lessthan is TTP's lessthan(data, value): data.strip() and value.strip()
// are digits and int(data) < int(value).
func lessthan(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	if len(args) == 0 {
		return &ConditionResult{Value: value, Condition: true}, nil
	}
	c, ok, err := compareDigits(value, args[0])
	if err != nil {
		return nil, err
	}
	return &ConditionResult{Value: value, Condition: ok && c == -1}, nil
}

// isIP is TTP's is_ip(data, *args): see PyCall.
func isIP(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	v, _, err := PyCall("is_ip", value, strArgs(args), Env{})
	return v, err
}

// cidrMatch is TTP's cidr_match(data, prefix): see pyCidrMatch.
func cidrMatch(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	v, _, err := pyCidrMatch(value, strArgs(args), Env{})
	return v, err
}
