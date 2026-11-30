package pymethod

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// Float is Python's float(v) for the values a match result holds: a
// string as FloatString reads it, an int, a bool or a float. A string
// float() can't read raises ValueError; a value of another type (None, a
// list, a dict) raises TypeError; an int too large for a float raises
// OverflowError.
func Float(v interface{}) (float64, error) {
	switch x := v.(type) {
	case string:
		f, ok := FloatString(x)
		if !ok {
			return 0, raise("ValueError", "could not convert string to float: %s", call.Repr(x))
		}
		return f, nil
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case int:
		return float64(x), nil
	case int8:
		return float64(x), nil
	case int16:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case uint:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		if math.IsInf(f, 0) {
			return 0, raise("OverflowError", "int too large to convert to float")
		}
		return f, nil
	}
	return 0, raise("TypeError", "float() argument must be a string or a real number, not '%s'", typeName(v))
}

// FloatString is Python's float(s) for a string: surrounding whitespace is
// stripped and Unicode decimal digits read as ASCII ones (as for int()),
// then s is a decimal number with an optional sign, fraction and exponent,
// whose digits may be grouped with single underscores ("1_000.5"), or
// inf, infinity or nan in any case. Hexadecimal text ("0x10") and Go-only
// forms are not numbers. ok is false where Python raises ValueError.
func FloatString(s string) (float64, bool) {
	t := strings.TrimFunc(ASCIIDecimals(s), IntSpace)
	body := t
	if body != "" && (body[0] == '+' || body[0] == '-') {
		body = body[1:]
	}
	switch strings.ToLower(body) {
	case "inf", "infinity":
		if t[0] == '-' {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	case "nan":
		return math.NaN(), true
	}
	clean, ok := floatDigits(t)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(clean, 64)
	if err != nil {
		if ne, isNum := err.(*strconv.NumError); isNum && ne.Err == strconv.ErrRange {
			// Python gives inf for an overflow and 0 for an underflow,
			// as ParseFloat's value is then.
			return f, true
		}
		return 0, false
	}
	return f, true
}

// floatDigits checks t against Python's float syntax, [sign] (digits
// ["." [digits]] | "." digits) [("e"|"E") [sign] digits], where digits are
// ASCII digits with single underscores between them, and returns t without
// its underscores.
func floatDigits(t string) (string, bool) {
	var b strings.Builder
	b.Grow(len(t))
	i := 0
	sign := func() {
		if i < len(t) && (t[i] == '+' || t[i] == '-') {
			b.WriteByte(t[i])
			i++
		}
	}
	digits := func() int {
		n := 0
		for i < len(t) {
			c := t[i]
			switch {
			case c >= '0' && c <= '9':
				b.WriteByte(c)
				n++
				i++
			case c == '_' && n > 0 && i+1 < len(t) && t[i+1] >= '0' && t[i+1] <= '9':
				i++
			default:
				return n
			}
		}
		return n
	}
	sign()
	n := digits()
	if i < len(t) && t[i] == '.' {
		b.WriteByte('.')
		i++
		n += digits()
	}
	if n == 0 {
		return "", false
	}
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		b.WriteByte('e')
		i++
		sign()
		if digits() == 0 {
			return "", false
		}
	}
	return b.String(), i == len(t)
}
