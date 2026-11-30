package deepdiff

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/roc-ops/gottp/internal/call"
)

// The values DeepDiff sees are TTP results: dicts with string keys, lists,
// strings, ints, floats, bools and None. normalize converts gottp's Go
// forms of them to one form each: map[string]interface{}, []interface{},
// string, int or *big.Int, float64, bool and nil.

type notPresentT struct{}

// notPresent is DeepDiff's notpresent: the side of an added or removed item
// that has no value.
var notPresent interface{} = notPresentT{}

// normalize returns v in that form. A list or dict whose items are in it
// already is returned as it is, not copied, so a DeepDiff report holds the
// results' own lists and dicts, as Python's does (#286).
func normalize(v interface{}) (interface{}, error) {
	n, _, err := norm(v)
	return n, err
}

// norm is normalize, and reports whether v was in the form already (same).
func norm(v interface{}) (out interface{}, same bool, err error) {
	switch x := v.(type) {
	case nil, string, bool, float64, int:
		return x, true, nil
	case float32:
		return float64(x), false, nil
	case int8:
		return int(x), false, nil
	case int16:
		return int(x), false, nil
	case int32:
		return int(x), false, nil
	case int64:
		if int64(int(x)) == x {
			return int(x), false, nil
		}
		return big.NewInt(x), false, nil
	case uint:
		return normalizeUint(uint64(x)), false, nil
	case uint8:
		return int(x), false, nil
	case uint16:
		return int(x), false, nil
	case uint32:
		return normalizeUint(uint64(x)), false, nil
	case uint64:
		return normalizeUint(x), false, nil
	case *big.Int:
		if x.IsInt64() && int64(int(x.Int64())) == x.Int64() {
			return int(x.Int64()), false, nil
		}
		return x, true, nil
	case []interface{}:
		var out []interface{}
		for i, item := range x {
			n, same, err := norm(item)
			if err != nil {
				return nil, false, err
			}
			if !same && out == nil {
				out = make([]interface{}, len(x))
				copy(out, x[:i])
			}
			if out != nil {
				out[i] = n
			}
		}
		if out == nil {
			return x, true, nil
		}
		return out, false, nil
	case []string:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = item
		}
		return out, false, nil
	case []map[string]interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			n, _, err := norm(item)
			if err != nil {
				return nil, false, err
			}
			out[i] = n
		}
		return out, false, nil
	case map[string]interface{}:
		var out map[string]interface{}
		for k, item := range x {
			n, same, err := norm(item)
			if err != nil {
				return nil, false, err
			}
			if !same && out == nil {
				out = make(map[string]interface{}, len(x))
				for kk, vv := range x {
					out[kk] = vv
				}
			}
			if out != nil {
				out[k] = n
			}
		}
		if out == nil {
			return x, true, nil
		}
		return out, false, nil
	case map[string]string:
		out := make(map[string]interface{}, len(x))
		for k, item := range x {
			out[k] = item
		}
		return out, false, nil
	}
	return nil, false, fmt.Errorf("deepdiff: gottp can't compare a value of Go type %T", v)
}

func normalizeUint(u uint64) interface{} {
	if u <= math.MaxInt64 && uint64(int(u)) == u {
		return int(u)
	}
	return new(big.Int).SetUint64(u)
}

// typeName is type(v).__name__.
func typeName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case string:
		return "str"
	case bool:
		return "bool"
	case int, *big.Int:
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

// TypeRepr is how gottp holds a Python type in a diff: the text Python's
// str() gives it, such as "<class 'int'>". A Go result can't hold a Python
// type object.
func TypeRepr(v interface{}) string {
	return "<class '" + typeName(v) + "'>"
}

func isNumber(v interface{}) bool {
	switch v.(type) {
	case bool, int, *big.Int, float64:
		return true
	}
	return false
}

func isBasic(v interface{}) bool {
	switch v.(type) {
	case nil, string, bool, int, *big.Int, float64:
		return true
	}
	return false
}

// pyEqual is Python's ==.
func pyEqual(a, b interface{}) bool {
	return call.Equal(a, b)
}

// pyStr is Python's str() of a normalized value. A dict's keys are in
// sorted order, as gottp's dicts keep no insertion order.
func pyStr(v interface{}) string {
	switch x := v.(type) {
	case *big.Int:
		return x.String()
	}
	return call.Str(v)
}

// numberKey is the key under which Python's dicts (and so difflib and
// DeepHash's cache) find a number: equal numbers share it (1, 1.0 and
// True). ok is false for nan, which equals nothing.
func numberKey(v interface{}) (string, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return "1", true
		}
		return "0", true
	case int:
		return strconv.Itoa(x), true
	case *big.Int:
		return x.String(), true
	case float64:
		switch {
		case math.IsNaN(x):
			return "", false
		case math.IsInf(x, 1):
			return "inf", true
		case math.IsInf(x, -1):
			return "-inf", true
		case x == math.Trunc(x):
			bf := new(big.Float).SetFloat64(x)
			bi, _ := bf.Int(nil)
			return bi.String(), true
		}
		return strconv.FormatFloat(x, 'g', -1, 64), true
	}
	return "", false
}

// elementKey maps a basic value to a key that is equal for values Python's
// == and hash() make equal. nan gets a key of its own, unique by n.
func elementKey(v interface{}, n int) string {
	switch x := v.(type) {
	case string:
		return "s" + x
	case nil:
		return "N"
	}
	if k, ok := numberKey(v); ok {
		return "n" + k
	}
	return fmt.Sprintf("x%d", n)
}

// toFloat is Python's float(x) for a number.
func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int:
		return float64(x), true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		if math.IsInf(f, 0) {
			return 0, false // OverflowError
		}
		return f, true
	case float64:
		return x, true
	}
	return 0, false
}

// convertTo is new_type(value) for DeepDiff's delta type_changes: ok is
// false when Python raises.
func convertTo(typ string, v interface{}) (interface{}, bool) {
	switch typ {
	case "str":
		return pyStr(v), true
	case "int":
		switch x := v.(type) {
		case bool:
			if x {
				return 1, true
			}
			return 0, true
		case int, *big.Int:
			return x, true
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, false
			}
			bi, _ := new(big.Float).SetFloat64(math.Trunc(x)).Int(nil)
			n, _ := normalize(bi)
			return n, true
		case string:
			return parsePyInt(x)
		}
		return nil, false
	case "float":
		switch x := v.(type) {
		case bool, int, *big.Int, float64:
			return toFloat(x)
		case string:
			return parsePyFloat(x)
		}
		return nil, false
	case "bool":
		return truthy(v), true
	case "list":
		switch x := v.(type) {
		case string:
			out := []interface{}{}
			for _, r := range x {
				out = append(out, string(r))
			}
			return out, true
		case []interface{}:
			return x, true
		case map[string]interface{}:
			return sortedKeysList(x), true
		}
		return nil, false
	case "dict":
		switch x := v.(type) {
		case map[string]interface{}:
			return x, true
		case []interface{}:
			out := map[string]interface{}{}
			for _, item := range x {
				var pair []interface{}
				switch p := item.(type) {
				case []interface{}:
					pair = p
				case string:
					for _, r := range p {
						pair = append(pair, string(r))
					}
				default:
					return nil, false
				}
				if len(pair) != 2 {
					return nil, false
				}
				k, ok := pair[0].(string)
				if !ok {
					return nil, false
				}
				out[k] = pair[1]
			}
			return out, true
		case string:
			if x == "" {
				return map[string]interface{}{}, true
			}
		}
		return nil, false
	}
	// NoneType(x) raises TypeError.
	return nil, false
}

func sortedKeysList(m map[string]interface{}) []interface{} {
	keys := sortedKeys(m)
	out := make([]interface{}, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case *big.Int:
		return x.Sign() != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []interface{}:
		return len(x) > 0
	case map[string]interface{}:
		return len(x) > 0
	}
	return true
}

// pyStrip strips the whitespace Python's int() and float() ignore.
func pyStrip(s string) string {
	return strings.TrimFunc(s, unicode.IsSpace)
}

// parsePyInt is int(s) for a string: an optional sign, then decimal digits
// with single underscores between them.
func parsePyInt(s string) (interface{}, bool) {
	s = pyStrip(s)
	sign := ""
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = "-"
		}
		s = s[1:]
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return nil, false
	}
	var digits strings.Builder
	for _, r := range s {
		switch {
		case r == '_':
		case unicode.IsDigit(r):
			digits.WriteRune(rune('0' + digitValue(r)))
		default:
			return nil, false
		}
	}
	bi, ok := new(big.Int).SetString(sign+digits.String(), 10)
	if !ok {
		return nil, false
	}
	n, _ := normalize(bi)
	return n, true
}

func digitValue(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	// A Unicode decimal digit: its value is its offset in its block of ten.
	for base := r; base > r-10; base-- {
		if !unicode.IsDigit(base - 1) {
			return int(r - base)
		}
	}
	return 0
}

// parsePyFloat is float(s) for a string.
func parsePyFloat(s string) (interface{}, bool) {
	s = pyStrip(s)
	low := strings.ToLower(s)
	switch strings.TrimLeft(low, "+-") {
	case "inf", "infinity":
		if strings.HasPrefix(low, "-") {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	case "nan":
		return math.NaN(), true
	}
	if strings.Contains(s, "__") || strings.HasPrefix(s, "_") || strings.HasSuffix(s, "_") {
		return nil, false
	}
	clean := strings.ReplaceAll(s, "_", "")
	for _, r := range clean {
		if !(r >= '0' && r <= '9' || r == '.' || r == 'e' || r == 'E' || r == '+' || r == '-') {
			return nil, false
		}
	}
	if strings.ContainsAny(clean, "xXpP") || clean == "" {
		return nil, false
	}
	f, err := strconv.ParseFloat(clean, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return nil, false
	}
	return f, true
}
