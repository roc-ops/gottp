package pymethod

import (
	"math"
	"math/big"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// maxStrDigits is Python's default sys.get_int_max_str_digits(): int()
// rejects a decimal string with more digits.
const maxStrDigits = 4300

// Raise returns the Python exception typ with the formatted message, as
// an *Error.
func Raise(typ, format string, a ...interface{}) error {
	return raise(typ, format, a...)
}

// TypeName is Python's type(v).__name__ for a value of a match result.
func TypeName(v interface{}) string { return typeName(v) }

// Int is Python's int(v) for the values a match result holds. The result
// is an int when it fits, else a uint64, else a *big.Int: Python's int has
// no size limit. A string is read as int(s) reads it: surrounding
// whitespace, a sign, Unicode decimal digits and single underscores
// between digits; a bool is 0 or 1 and a float is truncated. It fails with
// Python's exception (an *Error): ValueError for a string that isn't an
// integer or a NaN, OverflowError for an infinity, TypeError for a list, a
// dict or None.
func Int(v interface{}) (interface{}, error) {
	switch x := v.(type) {
	case string:
		n, ok := parseIntString(x)
		if !ok {
			if n != nil {
				// Too many digits (n holds their count).
				return nil, raise("ValueError", "Exceeds the limit (%d digits) for integer string conversion: value has %s digits; use sys.set_int_max_str_digits() to increase the limit", maxStrDigits, n.String())
			}
			return nil, raise("ValueError", "invalid literal for int() with base 10: %s", truncRepr(x))
		}
		return fromBig(n), nil
	case float64:
		return floatToInt(x)
	case float32:
		return floatToInt(float64(x))
	}
	if n, ok := toInt(v); ok {
		return fromBig(n), nil
	}
	return nil, raise("TypeError", "int() argument must be a string, a bytes-like object or a real number, not '%s'", typeName(v))
}

// floatToInt is Python's int(f).
func floatToInt(f float64) (interface{}, error) {
	switch {
	case math.IsNaN(f):
		return nil, raise("ValueError", "cannot convert float NaN to integer")
	case math.IsInf(f, 0):
		return nil, raise("OverflowError", "cannot convert float infinity to integer")
	}
	n, _ := new(big.Float).SetFloat64(math.Trunc(f)).Int(nil)
	return fromBig(n), nil
}

// truncRepr is the %.200R of Python's message: repr(s), cut to 200
// characters.
func truncRepr(s string) string {
	r := []rune(call.Repr(s))
	if len(r) > 200 {
		r = r[:200]
	}
	return string(r)
}

// parseIntString is int(s) for a string in base 10. ok is false when s is
// not an integer; n is then nil, or the count of digits when there are
// more than maxStrDigits.
func parseIntString(s string) (n *big.Int, ok bool) {
	// _PyUnicode_TransformDecimalAndSpaceToASCII, then PyLong_FromString.
	s = strings.TrimFunc(ASCIIDecimals(s), isSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" {
		return nil, false
	}
	var digits strings.Builder
	digits.Grow(len(s))
	prevDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits.WriteByte(c)
			prevDigit = true
		case c == '_' && prevDigit && i+1 < len(s):
			prevDigit = false
		default:
			return nil, false
		}
	}
	if !prevDigit {
		return nil, false
	}
	if digits.Len() > maxStrDigits {
		return big.NewInt(int64(digits.Len())), false
	}
	n, ok = new(big.Int).SetString(digits.String(), 10)
	if !ok {
		return nil, false
	}
	if neg {
		n.Neg(n)
	}
	return n, true
}
