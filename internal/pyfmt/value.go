// Package pyfmt writes text as two Python formatters that Python TTP's
// output formatters call write it, byte for byte:
//
//   - PFormat is pprint.pformat(data, indent=4) (TTP's pprint formatter),
//     Python 3.12's pprint.PrettyPrinter with width 80 and sorted dicts;
//   - YAMLDump is PyYAML 6's yaml.dump(data, default_flow_style=False)
//     (TTP's yaml formatter): the Representer, Serializer, Resolver and
//     Emitter of yaml.Dumper, which sorts a mapping's keys.
//
// Both sort a dict's keys, so Go's unordered maps give the same text as
// Python's ordered dicts. The values are those of TTP results: None, bool,
// int, float, str, lists and dicts with str keys.
package pyfmt

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/roc-ops/gottp/internal/call"
)

type kind int

const (
	kNone kind = iota
	kBool
	kInt
	kFloat
	kStr
	kList
	kDict
)

// val is a Python value: s is an int's digits or a str's text, items a
// list's items or a dict's values, keys a dict's keys in sorted order.
type val struct {
	k     kind
	b     bool
	s     string
	f     float64
	items []*val
	keys  []string

	rep    string // repr, once computed
	hasRep bool

	// id is the Go identity of a list or dict (identity), zero for a
	// value without one: what PyYAML's anchors stand for.
	id identity
}

// identity is a list's or dict's Go identity: a map's pointer, or a
// slice's array and length. Two values with one identity are one object:
// the same map, or the same memory, so they hold the same items.
type identity struct {
	ptr uintptr
	n   int
	k   kind
}

// maxDepth stops a value nested too deeply.
const maxDepth = 1000

// newVal returns data as a val. A list or dict met again, by identity, is
// the val it gave the first time (what PyYAML's anchors stand for). A
// value that holds itself fails: gottp's results never do (a deepdiff
// add_field report holds a copy of the results, KNOWN_DIFFERENCES.md).
func newVal(data interface{}, depth int) (*val, error) {
	return newValOrdered(data, depth, nil)
}

// newValOrdered is newVal with a dict's keys in less's order (sorted when
// less is nil).
func newValOrdered(data interface{}, depth int, less func(a, b string) bool) (*val, error) {
	b := &valBuilder{memo: map[identity]*val{}, open: map[identity]bool{}, less: less}
	return b.val(data, depth)
}

// valBuilder builds vals; memo holds the lists and dicts built, by
// identity, and open those being built, the ancestors of the value being
// built.
type valBuilder struct {
	memo map[identity]*val
	open map[identity]bool
	less func(a, b string) bool // a dict's key order; nil sorts
}

var errCircular = fmt.Errorf("value is circular")

func (b *valBuilder) val(v interface{}, depth int) (*val, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("value nested too deeply")
	}
	switch x := v.(type) {
	case nil:
		return &val{k: kNone}, nil
	case bool:
		return &val{k: kBool, b: x}, nil
	case string:
		return &val{k: kStr, s: x}, nil
	case int:
		return &val{k: kInt, s: strconv.Itoa(x)}, nil
	case int64:
		return &val{k: kInt, s: strconv.FormatInt(x, 10)}, nil
	case int32:
		return &val{k: kInt, s: strconv.FormatInt(int64(x), 10)}, nil
	case int16:
		return &val{k: kInt, s: strconv.FormatInt(int64(x), 10)}, nil
	case int8:
		return &val{k: kInt, s: strconv.FormatInt(int64(x), 10)}, nil
	case uint:
		return &val{k: kInt, s: strconv.FormatUint(uint64(x), 10)}, nil
	case uint64:
		return &val{k: kInt, s: strconv.FormatUint(x, 10)}, nil
	case uint32:
		return &val{k: kInt, s: strconv.FormatUint(uint64(x), 10)}, nil
	case uint16:
		return &val{k: kInt, s: strconv.FormatUint(uint64(x), 10)}, nil
	case uint8:
		return &val{k: kInt, s: strconv.FormatUint(uint64(x), 10)}, nil
	case *big.Int:
		return &val{k: kInt, s: x.String()}, nil
	case float64:
		return &val{k: kFloat, f: x}, nil
	case float32:
		return &val{k: kFloat, f: float64(x)}, nil
	case json.Number:
		if i, ok := new(big.Int).SetString(x.String(), 10); ok {
			return &val{k: kInt, s: i.String()}, nil
		}
		f, err := x.Float64()
		if err != nil {
			return nil, err
		}
		return &val{k: kFloat, f: f}, nil
	case []interface{}:
		out := &val{k: kList, items: make([]*val, len(x))}
		if cap(x) > 0 {
			// A slice with no array (cap 0) may share its pointer with
			// any other: it has no identity.
			out.id = identity{ptr: uintptr(unsafe.Pointer(unsafe.SliceData(x))), n: len(x), k: kList}
			if b.open[out.id] {
				return nil, errCircular
			}
			if seen, ok := b.memo[out.id]; ok {
				return seen, nil
			}
			b.memo[out.id] = out
			b.open[out.id] = true
			defer delete(b.open, out.id)
		}
		for i, item := range x {
			n, err := b.val(item, depth+1)
			if err != nil {
				return nil, err
			}
			out.items[i] = n
		}
		return out, nil
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		out := &val{k: kDict}
		if x != nil {
			out.id = identity{ptr: reflect.ValueOf(x).Pointer(), k: kDict}
			if b.open[out.id] {
				return nil, errCircular
			}
			if seen, ok := b.memo[out.id]; ok {
				return seen, nil
			}
			b.memo[out.id] = out
			b.open[out.id] = true
			defer delete(b.open, out.id)
		}
		return out, b.fillDict(out, keys, func(k string) interface{} { return x[k] }, depth)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.IsNil() {
			return &val{k: kNone}, nil
		}
		if rv.Type().Key().Kind() == reflect.String {
			vals := make(map[string]interface{}, rv.Len())
			keys := make([]string, 0, rv.Len())
			for it := rv.MapRange(); it.Next(); {
				k := it.Key().String()
				keys = append(keys, k)
				vals[k] = it.Value().Interface()
			}
			out := &val{k: kDict}
			return out, b.fillDict(out, keys, func(k string) interface{} { return vals[k] }, depth)
		}
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return &val{k: kNone}, nil
		}
		items := make([]interface{}, rv.Len())
		for i := range items {
			items[i] = rv.Index(i).Interface()
		}
		return b.val(items, depth)
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return &val{k: kNone}, nil
		}
	}
	// Anything else is written as encoding/json writes it, re-read.
	raw, err := json.Marshal(v)
	if err != nil {
		return &val{k: kStr, s: fmt.Sprint(v)}, nil
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var back interface{}
	if err := d.Decode(&back); err != nil {
		return &val{k: kStr, s: fmt.Sprint(v)}, nil
	}
	return b.val(back, depth+1)
}

// fillDict sets out's keys, sorted (or in b.less's order), and its values.
func (b *valBuilder) fillDict(out *val, keys []string, get func(string) interface{}, depth int) error {
	sort.Strings(keys) // UTF-8 byte order is code point order
	if b.less != nil {
		sort.SliceStable(keys, func(i, j int) bool { return b.less(keys[i], keys[j]) })
	}
	out.keys, out.items = keys, make([]*val, len(keys))
	for i, k := range keys {
		n, err := b.val(get(k), depth+1)
		if err != nil {
			return err
		}
		out.items[i] = n
	}
	return nil
}

// repr is Python's repr() of the value, with a dict's keys sorted.
func (v *val) repr() string {
	if v.hasRep {
		return v.rep
	}
	var s string
	switch v.k {
	case kNone:
		s = "None"
	case kBool:
		s = "False"
		if v.b {
			s = "True"
		}
	case kInt:
		s = v.s
	case kFloat:
		s = call.Repr(v.f)
	case kStr:
		s = call.Repr(v.s)
	case kList, kDict:
		parts := make([]string, len(v.items))
		for i, item := range v.items {
			r := item.repr()
			if v.k == kDict {
				r = call.Repr(v.keys[i]) + ": " + r
			}
			parts[i] = r
		}
		if v.k == kList {
			s = "[" + strings.Join(parts, ", ") + "]"
		} else {
			s = "{" + strings.Join(parts, ", ") + "}"
		}
	}
	v.rep, v.hasRep = s, true
	return s
}

// pyLen is Python's len() of a str: its code points.
func pyLen(s string) int { return utf8.RuneCountInString(s) }

// Repr is Python's repr(data) for the values of TTP results, a dict's keys
// sorted: strings are quoted and escaped as Python quotes them (a "'" in
// the text makes it '"'-quoted, "\\" is doubled). An error is a value that
// holds itself or is nested too deeply.
func Repr(data interface{}) (string, error) {
	v, err := newVal(data, 0)
	if err != nil {
		return "", err
	}
	return v.repr(), nil
}

// Str is Python's str(data): a string is its own text, anything else its
// Repr.
func Str(data interface{}) (string, error) {
	return StrOrdered(data, nil)
}

// StrOrdered is Str with each dict's keys in less's order (sorted when
// less is nil, or for keys less leaves equal).
func StrOrdered(data interface{}, less func(a, b string) bool) (string, error) {
	if s, ok := data.(string); ok {
		return s, nil
	}
	v, err := newValOrdered(data, 0, less)
	if err != nil {
		return "", err
	}
	return v.repr(), nil
}
