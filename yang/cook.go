package yang

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

// cook turns a value decoded with json.Decoder.UseNumber into the values
// gottp's validator checks, which are those of a parse's output: a JSON
// number is an int64, a *big.Int beyond it, or a float64. The rest of
// RFC 7951 (64-bit and decimal64 values as strings, module-qualified
// member names, an empty leaf's [null]) the validator takes as it is.
func cook(v any) any {
	switch x := v.(type) {
	case json.Number:
		return number(x)
	case map[string]any:
		for k, val := range x {
			x[k] = cook(val)
		}
	case []any:
		for i, val := range x {
			x[i] = cook(val)
		}
	}
	return v
}

// integer parses s as an integer, as number does a JSON number's text.
func integer(s string) (any, bool) {
	if s == "" || strings.TrimSpace(s) != s {
		return nil, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if b, ok := new(big.Int).SetString(s, 10); ok {
		return b, true
	}
	return nil, false
}

// number is a JSON number's value: an int64 when it is an integer that
// fits, a *big.Int for a larger one, else a float64.
func number(n json.Number) any {
	if !strings.ContainsAny(string(n), ".eE") {
		if v, ok := integer(string(n)); ok {
			return v
		}
	}
	if f, err := n.Float64(); err == nil {
		return f
	}
	return string(n)
}
