// Package pyjson writes JSON text as Python's json.dumps writes it, for
// output that must match Python TTP's byte for byte (#200, #208).
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"io"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// DumpsTTP returns data as Python TTP's json formatter writes it:
// json.dumps(data, sort_keys=True, indent=4, separators=(",", ": ")), with
// json.dumps's defaults ensure_ascii=True and allow_nan=True
// (ttp/formatters/json_formatter.py). So:
//   - keys are sorted by code point, and each level is indented by four
//     spaces; an empty list or dict is [] or {};
//   - a string escapes ", \ and the control characters (\n, \r, \t, \b
//     and \f by name, the rest as \u00XX), and every character above
//     U+007E as \uXXXX, written as a surrogate pair above U+FFFF; & < >
//     and / are written as they are;
//   - a float is written as Python's repr writes it, so a whole float
//     keeps its decimal point (3.0), and nan and inf are NaN, Infinity and
//     -Infinity, which aren't JSON, as in Python.
//
// A value of a type other than nil, bool, string, the Go numbers,
// *big.Int, json.Number, maps and slices is written as encoding/json
// writes it and then re-read, so a struct's JSON field names are used.
func DumpsTTP(data interface{}) (string, error) {
	return DumpsTTPWith(data, nil)
}

// DumpsTTPWith is DumpsTTP where intKey reports the keys that are Python
// ints, with their digits (Python TTP's dynamic_path_key_to_int): a dict
// whose keys are all ints is sorted by value and each key written as the
// int's digits, as json.dumps writes it; a dict with int and str keys
// fails with the TypeError sort_keys raises in Python. nil reads every
// key as a str.
func DumpsTTPWith(data interface{}, intKey func(m map[string]interface{}, k string) (string, bool)) (string, error) {
	var b strings.Builder
	if err := (encoder{intKey: intKey}).write(&b, data, 0, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

const indent = "    "

// DumpsCompact returns data as Python's json.dumps(data, sort_keys=True,
// separators=(",", ":")) writes it: on one line with no spaces, keys
// sorted, and strings and numbers as DumpsTTP writes them (a whole float
// keeps ".0"; & < > are not escaped).
func DumpsCompact(data interface{}) (string, error) {
	var b strings.Builder
	if err := (encoder{compact: true, tight: true}).write(&b, data, 0, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Dumps returns data as Python's json.dumps(data) writes it with its
// defaults: on one line, with ", " and ": " between items, ensure_ascii and
// allow_nan, as DumpsTTP describes. Python keeps a dict's insertion order;
// Go maps have none, so the keys are sorted (DumpsOrdered).
func Dumps(data interface{}) (string, error) {
	return DumpsOrdered(data, nil)
}

// DumpsOrdered is Dumps with each dict's keys in keys's order, the order
// Python TTP's dicts have them in (#414); sorted when keys is nil.
func DumpsOrdered(data interface{}, keys keyorder.KeysFunc) (string, error) {
	var b strings.Builder
	if err := (encoder{compact: true, keysOf: keys}).write(&b, data, 0, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

// maxDepth stops a cyclic value, as Python's "Circular reference detected".
const maxDepth = 1000

// encoder writes the indented form, or with compact json.dumps's default
// form: no newlines, and ", " between items.
type encoder struct {
	compact bool
	// tight drops the spaces after "," and ":" (compact only).
	tight  bool
	intKey func(m map[string]interface{}, k string) (string, bool)
	// keysOf gives a dict's keys in order (json.dumps without
	// sort_keys); nil sorts them.
	keysOf keyorder.KeysFunc
}

func (e encoder) newline(b *strings.Builder, level int) {
	if e.compact {
		return
	}
	b.WriteByte('\n')
	for i := 0; i < level; i++ {
		b.WriteString(indent)
	}
}

func (e encoder) write(b *strings.Builder, v interface{}, level, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("pyjson: value nested too deeply or circular")
	}
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		writeString(b, v)
	case float64:
		b.WriteString(FloatRepr(v))
	case float32:
		b.WriteString(FloatRepr(float64(v)))
	case int:
		b.WriteString(strconv.Itoa(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case int32:
		b.WriteString(strconv.FormatInt(int64(v), 10))
	case int16:
		b.WriteString(strconv.FormatInt(int64(v), 10))
	case int8:
		b.WriteString(strconv.FormatInt(int64(v), 10))
	case uint:
		b.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint64:
		b.WriteString(strconv.FormatUint(v, 10))
	case uint32:
		b.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint16:
		b.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint8:
		b.WriteString(strconv.FormatUint(uint64(v), 10))
	case *big.Int:
		b.WriteString(v.String())
	case json.Number:
		b.WriteString(v.String())
	case map[string]interface{}:
		if e.keysOf != nil {
			return e.writeObjectInOrder(b, e.keysOf(v), func(k string) interface{} { return v[k] }, level, depth)
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		if e.intKey != nil {
			if done, err := e.writeIntKeyObject(b, v, keys, level, depth); done || err != nil {
				return err
			}
		}
		return e.writeObject(b, keys, func(k string) interface{} { return v[k] }, level, depth)
	case []interface{}:
		return e.writeArray(b, len(v), func(i int) interface{} { return v[i] }, level, depth)
	default:
		return e.writeReflect(b, v, level, depth)
	}
	return nil
}

func (e encoder) writeObject(b *strings.Builder, keys []string, get func(string) interface{}, level, depth int) error {
	sort.Strings(keys) // UTF-8 byte order is code point order
	return e.writeObjectInOrder(b, keys, get, level, depth)
}

// writeObjectInOrder is writeObject with the keys in keys's order.
func (e encoder) writeObjectInOrder(b *strings.Builder, keys []string, get func(string) interface{}, level, depth int) error {
	if len(keys) == 0 {
		b.WriteString("{}")
		return nil
	}
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
			if e.compact && !e.tight {
				b.WriteByte(' ')
			}
		}
		e.newline(b, level+1)
		writeString(b, k)
		if e.tight {
			b.WriteByte(':')
		} else {
			b.WriteString(": ")
		}
		if err := e.write(b, get(k), level+1, depth+1); err != nil {
			return err
		}
	}
	e.newline(b, level)
	b.WriteByte('}')
	return nil
}

func (e encoder) writeArray(b *strings.Builder, n int, get func(int) interface{}, level, depth int) error {
	if n == 0 {
		b.WriteString("[]")
		return nil
	}
	b.WriteByte('[')
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
			if e.compact && !e.tight {
				b.WriteByte(' ')
			}
		}
		e.newline(b, level+1)
		if err := e.write(b, get(i), level+1, depth+1); err != nil {
			return err
		}
	}
	e.newline(b, level)
	b.WriteByte(']')
	return nil
}

// writeReflect writes the other maps and slices, and anything else by way
// of encoding/json.
func (e encoder) writeReflect(b *strings.Builder, v interface{}, level, depth int) error {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.IsNil() {
			b.WriteString("null")
			return nil
		}
		if rv.Type().Key().Kind() == reflect.String {
			vals := make(map[string]interface{}, rv.Len())
			keys := make([]string, 0, rv.Len())
			for it := rv.MapRange(); it.Next(); {
				k := it.Key().String()
				keys = append(keys, k)
				vals[k] = it.Value().Interface()
			}
			return e.writeObject(b, keys, func(k string) interface{} { return vals[k] }, level, depth)
		}
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			b.WriteString("null")
			return nil
		}
		if rv.Type().Elem().Kind() != reflect.Uint8 { // []byte is base64 in encoding/json
			return e.writeArray(b, rv.Len(), func(i int) interface{} { return rv.Index(i).Interface() }, level, depth)
		}
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			b.WriteString("null")
			return nil
		}
		if _, ok := v.(json.Marshaler); !ok {
			return e.write(b, rv.Elem().Interface(), level, depth+1)
		}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic interface{}
	if err := dec.Decode(&generic); err != nil {
		return err
	}
	return e.write(b, generic, level, depth+1)
}

// writeString writes s as a JSON string with Python's ensure_ascii escapes.
func writeString(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	u4 := func(r rune) {
		b.WriteString(`\u`)
		b.WriteByte(hex[r>>12&0xf])
		b.WriteByte(hex[r>>8&0xf])
		b.WriteByte(hex[r>>4&0xf])
		b.WriteByte(hex[r&0xf])
	}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r >= 0x20 && r <= 0x7e:
				b.WriteRune(r)
			case r > 0xffff:
				r1, r2 := utf16.EncodeRune(r)
				u4(r1)
				u4(r2)
			case r == utf8.RuneError:
				u4(0xfffd) // invalid UTF-8, which a Python str can't hold
			default:
				u4(r)
			}
		}
	}
	b.WriteByte('"')
}

// FloatRepr returns f as Python's repr(float) writes it: the shortest
// digits that read back as f, in fixed notation with at least one decimal
// (3.0, 0.0001) when the decimal exponent is from -4 to 15, and otherwise
// as d.ddde+XX with at least two exponent digits (1e+16, 1e-05); nan and
// inf are NaN, Infinity and -Infinity, as json.dumps writes them.
func FloatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // -d.ddde±XX
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	if exp < -4 || exp >= 16 {
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		return fmt.Sprintf("%se%s%02d", mant, sign, exp)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// Loads reads JSON text as Python's json.loads does as far as Go's types
// allow: an integer is an int, not a float64, so a number TTP keeps as an
// int is written back as one (5, not 5.0). An integer too large for an int
// is a *big.Int, which keeps every digit.
func Loads(data []byte) (interface{}, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("invalid character after top-level value")
	}
	return Numbers(v), nil
}

// Number returns n as json.loads reads it: an int, a *big.Int for an
// integer beyond int, or a float64.
func Number(n json.Number) interface{} {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") {
		if i, err := strconv.ParseInt(s, 10, 0); err == nil {
			return int(i)
		}
		if b, ok := new(big.Int).SetString(s, 10); ok {
			return b
		}
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// Numbers replaces, in place, each json.Number in v (a value decoded with
// UseNumber) with what Number returns, and returns v.
func Numbers(v interface{}) interface{} {
	switch v := v.(type) {
	case json.Number:
		return Number(v)
	case map[string]interface{}:
		for k, e := range v {
			v[k] = Numbers(e)
		}
	case []interface{}:
		for i, e := range v {
			v[i] = Numbers(e)
		}
	}
	return v
}

// writeIntKeyObject writes m when e.intKey makes any of its keys an int;
// done is false when none is.
func (e encoder) writeIntKeyObject(b *strings.Builder, m map[string]interface{}, keys []string, level, depth int) (bool, error) {
	digits := make(map[string]string, len(keys))
	for _, k := range keys {
		if d, ok := e.intKey(m, k); ok {
			digits[k] = d
		}
	}
	if len(digits) == 0 {
		return false, nil
	}
	if len(digits) != len(keys) {
		return true, fmt.Errorf("TypeError: '<' not supported between instances of 'str' and 'int' (json.dumps sort_keys with int and str keys)")
	}
	sort.Slice(keys, func(i, j int) bool {
		a, c := digits[keys[i]], digits[keys[j]]
		if len(a) != len(c) {
			return len(a) < len(c)
		}
		return a < c
	})
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
			if e.compact && !e.tight {
				b.WriteByte(' ')
			}
		}
		e.newline(b, level+1)
		writeString(b, digits[k])
		b.WriteString(": ")
		if err := e.write(b, m[k], level+1, depth+1); err != nil {
			return true, err
		}
	}
	e.newline(b, level)
	b.WriteByte('}')
	return true, nil
}
