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
	"github.com/roc-ops/gottp/internal/keyorder"
	"math/big"
	"reflect"
	"runtime"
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
	// intKeys marks the keys that are Python ints (Options.IntKey): such
	// a key holds the int's digits. nil when every key is a str.
	intKeys []bool
	// mixedKeys is set for a dict with int and str keys.
	mixedKeys bool

	rep    string // repr, once computed
	hasRep bool

	// id is the Go identity of a list or dict (identity), zero for a
	// value without one: what PyYAML's anchors stand for.
	id identity
}

// identity is a list's or dict's Go identity: a map's pointer, or a
// slice's array and length. Two values with one identity are one object:
// the same map, or the same memory, so they hold the same items. The
// identities of one val tree are taken while the whole value is alive
// (newValWith and newValOrdered keep it alive until the tree is built),
// so no two of its objects share one, though later only the vals hold
// them.
type identity struct {
	ptr uintptr
	n   int
	k   kind
}

// maxDepth stops a value nested too deeply.
const maxDepth = 1000

// Options change how PFormatWith and YAMLDumpWith read the Go value.
type Options struct {
	// IntKey reports whether the key k of the dict m is a Python int,
	// and gives the int's decimal digits (Python TTP's
	// dynamic_path_key_to_int makes a result path key of digits an int).
	// nil reads every key as a str.
	IntKey func(m map[string]interface{}, k string) (digits string, ok bool)
	// MixedKeyOrder, with IntKey, gives the insertion order of a dict with
	// int and str keys, which Python can't sort: PyYAML's sort_keys then
	// writes the dict as it is (the results' key order, #414). nil fails
	// YAMLDumpWith on such a dict.
	MixedKeyOrder keyorder.KeysFunc
}

// newValWith returns data as a val, read with opts. A list or dict met
// again, by identity, is the val it gave the first time (what PyYAML's
// anchors stand for). A
// value that holds itself fails: gottp's results never do (a deepdiff
// add_field report holds a copy of the results, KNOWN_DIFFERENCES.md).
func newValWith(data interface{}, depth int, opts *Options) (*val, error) {
	b := &valBuilder{memo: map[identity]*val{}, open: map[identity]bool{}}
	if opts != nil {
		b.intKey, b.mixedOrder = opts.IntKey, opts.MixedKeyOrder
	}
	v, err := b.val(data, depth)
	runtime.KeepAlive(data) // identities stay unique (see identity)
	return v, err
}

func newVal(data interface{}, depth int) (*val, error) {
	return newValOrdered(data, depth, nil)
}

// newValOrdered is newVal with a dict's keys in keys's order (sorted when
// keys is nil).
func newValOrdered(data interface{}, depth int, keys keyorder.KeysFunc) (*val, error) {
	b := &valBuilder{memo: map[identity]*val{}, open: map[identity]bool{}, keysOf: keys}
	v, err := b.val(data, depth)
	runtime.KeepAlive(data) // identities stay unique (see identity)
	return v, err
}

// valBuilder builds vals; memo holds the lists and dicts built, by
// identity, and open those being built, the ancestors of the value being
// built.
type valBuilder struct {
	memo   map[identity]*val
	open   map[identity]bool
	keysOf keyorder.KeysFunc // a dict's key order; nil sorts
	intKey func(m map[string]interface{}, k string) (string, bool)
	// mixedOrder orders a dict with int and str keys (Options.MixedKeyOrder).
	mixedOrder keyorder.KeysFunc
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
		if b.intKey != nil {
			return out, b.fillIntKeyDict(out, x, keys, depth)
		}
		if b.keysOf != nil {
			return out, b.fillDictInOrder(out, b.keysOf(x), func(k string) interface{} { return x[k] }, depth)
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

// fillDict sets out's keys, sorted, and its values.
func (b *valBuilder) fillDict(out *val, keys []string, get func(string) interface{}, depth int) error {
	sort.Strings(keys) // UTF-8 byte order is code point order
	return b.fillDictInOrder(out, keys, get, depth)
}

// fillDictInOrder sets out's keys, in keys's order, and its values.
func (b *valBuilder) fillDictInOrder(out *val, keys []string, get func(string) interface{}, depth int) error {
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

// intKeyText is a dict's key: its text, and whether it is an int, with
// the int's digits.
type intKeyText struct {
	text, digits string
	isInt        bool
}

// fillIntKeyDict is fillDict for a dict some of whose keys may be ints
// (Options.IntKey). With a key order (keysOf) the keys, int and str, are
// in that order, the order Python's dict has them in (str() of the
// results, #406, #414); without one they are in Python's sorted order,
// which pprint's _safe_key gives a dict with both: the ints first, by
// value, then the strs.
func (b *valBuilder) fillIntKeyDict(out *val, m map[string]interface{}, keys []string, depth int) error {
	if b.keysOf != nil {
		keys = b.keysOf(m)
	}
	ks := make([]intKeyText, len(keys))
	ints := 0
	for i, k := range keys {
		d, ok := b.intKey(m, k)
		ks[i] = intKeyText{text: k, digits: d, isInt: ok}
		if ok {
			ints++
		}
	}
	if ints == 0 {
		if b.keysOf != nil {
			return b.fillDictInOrder(out, keys, func(k string) interface{} { return m[k] }, depth)
		}
		return b.fillDict(out, keys, func(k string) interface{} { return m[k] }, depth)
	}
	if b.keysOf != nil {
		// Python's insertion order.
		return b.fillKeys(out, m, ks, ints, depth)
	}
	if b.mixedOrder != nil && ints != len(ks) {
		// A dict Python can't sort, in its insertion order
		// (Options.MixedKeyOrder).
		ordered := b.mixedOrder(m)
		at := make(map[string]int, len(ordered))
		for i, k := range ordered {
			at[k] = i
		}
		sort.SliceStable(ks, func(i, j int) bool { return at[ks[i].text] < at[ks[j].text] })
		return b.fillKeys(out, m, ks, ints, depth)
	}
	sort.Slice(ks, func(i, j int) bool {
		a, c := ks[i], ks[j]
		if a.isInt != c.isInt {
			return a.isInt
		}
		if a.isInt {
			if len(a.digits) != len(c.digits) {
				return len(a.digits) < len(c.digits)
			}
			return a.digits < c.digits
		}
		return a.text < c.text
	})
	return b.fillKeys(out, m, ks, ints, depth)
}

// fillKeys sets out's keys, ks in their order, and its values.
func (b *valBuilder) fillKeys(out *val, m map[string]interface{}, ks []intKeyText, ints, depth int) error {
	out.keys, out.items, out.intKeys = make([]string, len(ks)), make([]*val, len(ks)), make([]bool, len(ks))
	out.mixedKeys = ints != len(ks)
	for i, k := range ks {
		n, err := b.val(m[k.text], depth+1)
		if err != nil {
			return err
		}
		out.items[i] = n
		out.keys[i] = k.text
		if k.isInt {
			out.keys[i], out.intKeys[i] = k.digits, true
		}
	}
	return nil
}

// keyRepr is the repr of the dict v's i-th key.
func (v *val) keyRepr(i int) string {
	if v.intKeys != nil && v.intKeys[i] {
		return v.keys[i]
	}
	return call.Repr(v.keys[i])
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
				r = v.keyRepr(i) + ": " + r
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

// StrOrdered is Str with each dict's keys in keys's order (sorted when
// keys is nil): Python's str() of a dict lists its keys in insertion
// order, which the results' keyorder.Table holds (#414).
func StrOrdered(data interface{}, keys keyorder.KeysFunc) (string, error) {
	return StrWith(data, keys, nil)
}

// StrWith is StrOrdered read with opts: a dict's int keys
// (Options.IntKey) are written as ints, in keys's order with its str keys
// (or, when keys is nil, before them, the ints in order of value).
func StrWith(data interface{}, keys keyorder.KeysFunc, opts *Options) (string, error) {
	if s, ok := data.(string); ok {
		return s, nil
	}
	b := &valBuilder{memo: map[identity]*val{}, open: map[identity]bool{}, keysOf: keys}
	if opts != nil {
		b.intKey = opts.IntKey
	}
	v, err := b.val(data, 0)
	runtime.KeepAlive(data) // identities stay unique (see identity)
	if err != nil {
		return "", err
	}
	return v.repr(), nil
}
