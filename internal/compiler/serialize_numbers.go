package compiler

import (
	"encoding"
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/pyjson"
	"gopkg.in/yaml.v3"
)

// A compiled template holds values parsed from the template as Python TTP
// parses them (lookups, <vars>, defaults, function arguments) in interface{}
// slots, where an int and a whole float are different values: TTP writes
// 5 and 5.0. JSON and YAML write a whole float64 as "5", which reads back
// as a number with no fraction, so a plain round trip can't tell them apart.
// Saving writes whole floats as "5.0" (encodableCopy), and loading JSON
// reads integers as ints (restoreNumbers); YAML already reads "5" as an int.
// An integer beyond int64 (a *big.Int from a JSON lookup or vars, or a
// template literal) keeps all its digits in JSON and gob. YAML reads one
// from 2**63 to 2**64-1 back as a uint64, which is made a *big.Int again;
// one above 2**64-1 or below -2**63 (-9223372036854775809) comes back from
// YAML as a float64 and loses its digits (KNOWN_DIFFERENCES.md).

// pyFloat is a whole, finite float64 written with a fraction so it reads
// back as a float.
type pyFloat float64

func (f pyFloat) text() string {
	s := strconv.FormatFloat(float64(f), 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// MarshalJSON writes f as a JSON number with a fraction or exponent.
func (f pyFloat) MarshalJSON() ([]byte, error) { return []byte(f.text()), nil }

// MarshalYAML writes f as a !!float scalar.
func (f pyFloat) MarshalYAML() (interface{}, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: f.text()}, nil
}

// pyBigInt is an integer beyond int64, written as plain digits in YAML
// (a *big.Int would be written as a quoted string).
type pyBigInt struct{ *big.Int }

// MarshalJSON writes the digits.
func (b pyBigInt) MarshalJSON() ([]byte, error) { return []byte(b.String()), nil }

// MarshalYAML writes the digits as a plain scalar.
func (b pyBigInt) MarshalYAML() (interface{}, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: b.String()}, nil
}

var (
	bigIntType    = reflect.TypeOf((*big.Int)(nil))
	uint64Type    = reflect.TypeOf(uint64(0))
	jsonMarshaler = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	yamlMarshaler = reflect.TypeOf((*yaml.Marshaler)(nil)).Elem()
	textMarshaler = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	float64Type   = reflect.TypeOf(float64(0))
)

func marshalsItself(t reflect.Type) bool {
	for _, m := range []reflect.Type{jsonMarshaler, yamlMarshaler, textMarshaler} {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			return true
		}
	}
	return false
}

// encodableCopy returns a copy of v, for JSON or YAML encoding, in which each
// whole finite float64 held in an interface{} is a pyFloat. Only what the
// encoders write is copied: unexported struct fields are left zero, and a
// value that marshals itself is shared, not copied. v is not changed.
// With a non-nil ys (YAML), each string yaml.v3 can't write as a block
// scalar it reads back is replaced by a placeholder (see yamlStrings).
func encodableCopy(v reflect.Value, ys *yamlStrings) reflect.Value {
	if ys != nil {
		if r, ok := ys.replace(v); ok {
			return r
		}
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		e := v.Elem()
		out := reflect.New(v.Type()).Elem()
		if v.Type().NumMethod() == 0 && e.Type() == float64Type {
			if f := e.Float(); f == math.Trunc(f) && !math.IsInf(f, 0) {
				out.Set(reflect.ValueOf(pyFloat(f)))
				return out
			}
		}
		if v.Type().NumMethod() == 0 && e.Type() == bigIntType && !e.IsNil() {
			out.Set(reflect.ValueOf(pyBigInt{e.Interface().(*big.Int)}))
			return out
		}
		out.Set(encodableCopy(e, ys))
		return out
	case reflect.Pointer:
		if v.IsNil() || marshalsItself(v.Type().Elem()) {
			return v
		}
		p := reflect.New(v.Type().Elem())
		p.Elem().Set(encodableCopy(v.Elem(), ys))
		return p
	case reflect.Struct:
		if marshalsItself(v.Type()) {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				out.Field(i).Set(encodableCopy(v.Field(i), ys))
			}
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(encodableCopy(iter.Key(), ys), encodableCopy(iter.Value(), ys))
		}
		return out
	case reflect.Slice:
		if v.IsNil() || v.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(encodableCopy(v.Index(i), ys))
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(encodableCopy(v.Index(i), ys))
		}
		return out
	}
	return v
}

var jsonNumberType = reflect.TypeOf(json.Number(""))

// restoreNumbers replaces, in place, each number held in an interface{}
// inside v that a decoder read in a form a compiled template doesn't hold: a
// json.Number (JSON decoded with UseNumber) becomes an int, *big.Int or
// float64, as Python's json.loads reads it, and a uint64 (YAML's form of an
// integer beyond int64) a *big.Int. v must be settable.
func restoreNumbers(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		e := v.Elem()
		switch e.Type() {
		case jsonNumberType:
			v.Set(reflect.ValueOf(pyjson.Number(e.Interface().(json.Number))))
			return
		case uint64Type:
			v.Set(reflect.ValueOf(new(big.Int).SetUint64(e.Uint())))
			return
		}
		switch e.Kind() {
		case reflect.Map, reflect.Slice:
			restoreNumbers(e) // shares v's storage
		case reflect.Pointer, reflect.Struct, reflect.Array, reflect.Interface:
			c := reflect.New(e.Type()).Elem()
			c.Set(e)
			restoreNumbers(c)
			v.Set(c)
		}
	case reflect.Pointer:
		if !v.IsNil() {
			restoreNumbers(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				restoreNumbers(v.Field(i))
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(iter.Value())
			restoreNumbers(e)
			v.SetMapIndex(iter.Key(), e)
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := 0; i < v.Len(); i++ {
			restoreNumbers(v.Index(i))
		}
	}
}
