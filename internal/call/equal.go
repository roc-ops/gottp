package call

import (
	"math"
	"math/big"
	"reflect"
)

// Equal is Python's == for the values gottp's functions see: strings
// compare as strings, numbers (bool, int, float) as numbers (True == 1),
// None only to None, and a string never equals a number ("1" != 1,
// "True" != True). Lists and dicts compare item by item.
func Equal(a, b interface{}) bool {
	if IsNumber(a) {
		c, ok := Compare(a, b)
		return ok && c == 0
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case nil:
		return b == nil
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !Equal(v, w) {
				return false
			}
		}
		return true
	}
	if IsNumber(b) {
		return false
	}
	if _, ok := b.(string); ok {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// IsNumber reports whether v is a Python number: a bool, an int of any Go
// integer type or *big.Int, or a float.
func IsNumber(v interface{}) bool {
	_, _, kind := number(v)
	return kind != 0
}

// Compare compares two Python numbers exactly, as Python does: ints of any
// size against each other, and an int against a float without rounding the
// int to a float (2**53 + 1 != 2.0**53). It returns -1, 0 or 1, and false
// when either isn't a number or a float is nan.
func Compare(a, b interface{}) (int, bool) {
	if x, ok := a.(int); ok {
		if y, ok := b.(int); ok {
			switch {
			case x < y:
				return -1, true
			case x > y:
				return 1, true
			}
			return 0, true
		}
	}
	ia, fa, ka := number(a)
	ib, fb, kb := number(b)
	if ka == 0 || kb == 0 {
		return 0, false
	}
	switch {
	case ka == numInt && kb == numInt:
		return ia.Cmp(ib), true
	case ka == numFloat && kb == numFloat:
		if math.IsNaN(fa) || math.IsNaN(fb) {
			return 0, false
		}
		switch {
		case fa < fb:
			return -1, true
		case fa > fb:
			return 1, true
		}
		return 0, true
	case ka == numInt:
		c, ok := cmpIntFloat(ia, fb)
		return c, ok
	default:
		c, ok := cmpIntFloat(ib, fa)
		return -c, ok
	}
}

// cmpIntFloat compares an int with a float exactly.
func cmpIntFloat(i *big.Int, f float64) (int, bool) {
	switch {
	case math.IsNaN(f):
		return 0, false
	case math.IsInf(f, 1):
		return -1, true
	case math.IsInf(f, -1):
		return 1, true
	}
	return new(big.Rat).SetInt(i).Cmp(new(big.Rat).SetFloat64(f)), true
}

const (
	numInt   = 1
	numFloat = 2
)

// number returns v as a *big.Int (kind numInt) or float64 (numFloat), or
// kind 0 when v isn't a number. A bool is the int 0 or 1.
func number(v interface{}) (*big.Int, float64, int) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), 0, numInt
		}
		return big.NewInt(0), 0, numInt
	case int:
		return big.NewInt(int64(x)), 0, numInt
	case int8:
		return big.NewInt(int64(x)), 0, numInt
	case int16:
		return big.NewInt(int64(x)), 0, numInt
	case int32:
		return big.NewInt(int64(x)), 0, numInt
	case int64:
		return big.NewInt(x), 0, numInt
	case uint:
		return new(big.Int).SetUint64(uint64(x)), 0, numInt
	case uint8:
		return new(big.Int).SetUint64(uint64(x)), 0, numInt
	case uint16:
		return new(big.Int).SetUint64(uint64(x)), 0, numInt
	case uint32:
		return new(big.Int).SetUint64(uint64(x)), 0, numInt
	case uint64:
		return new(big.Int).SetUint64(x), 0, numInt
	case *big.Int:
		if x == nil {
			return nil, 0, 0
		}
		return x, 0, numInt
	case float64:
		return nil, x, numFloat
	case float32:
		return nil, float64(x), numFloat
	}
	return nil, 0, 0
}
