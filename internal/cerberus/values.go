package cerberus

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/variable"
)

// The validator works on Python values: string, int (or *big.Int beyond
// int64), float64, bool, nil, []interface{} (a list), tuple, *omap (a dict,
// which keeps its keys in insertion order, as Python's does) and pyset (a
// set, only ever formatted into a message). Values from gottp are
// converted on the way in (fromGo): a map[string]interface{} becomes an
// *omap with its keys sorted, since a Go map keeps no order. Any other Go
// value (an IP address object, say) is opaque: it is hashable, and it is
// no type Cerberus knows.

// tuple is a Python tuple.
type tuple []interface{}

// pyset is a Python set, kept in insertion order.
type pyset []interface{}

// nilKey is None as a dict key.
type nilKey struct{}

// reprKey is a hashable value without a natural Go key (a big int, a
// tuple), keyed by its repr.
type reprKey string

// omap is a Python dict: keys in insertion order. Keys are compared as
// Python compares them: 1, 1.0 and True are the same key. A small dict is
// searched in order; one of more than indexFrom keys has an index.
type omap struct {
	keys  []interface{}       // the keys as inserted, in order
	ckeys []interface{}       // their canonical forms (canon)
	vals  []interface{}       // their values
	index map[interface{}]int // canonical key -> position, for a large dict
}

const indexFrom = 8

func newOmap() *omap {
	return &omap{}
}

// canon returns k's canonical form as a Go map key, or raises Python's
// TypeError for an unhashable key. A string or an int is k itself (no new
// interface value is made).
func canon(k interface{}) interface{} {
	switch x := k.(type) {
	case string, int:
		return k
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<62 {
			return int(x)
		}
		return x
	case *big.Int:
		if x.IsInt64() {
			return int(x.Int64())
		}
		return reprKey("big:" + x.String())
	case nil:
		return nilKey{}
	case tuple:
		for _, e := range x {
			canon(e)
		}
		return reprKey("tuple:" + repr(x))
	case []interface{}, *omap, pyset:
		raise("TypeError", "unhashable type: '%s'", typeName(k))
	}
	if reflect.TypeOf(k).Comparable() {
		return k
	}
	raise("TypeError", "unhashable type: '%s'", typeName(k))
	return nil
}

// find returns the position of the key whose canonical form is c, or -1.
func (m *omap) find(c interface{}) int {
	if m.index != nil {
		if i, ok := m.index[c]; ok {
			return i
		}
		return -1
	}
	for i, ck := range m.ckeys {
		if ck == c {
			return i
		}
	}
	return -1
}

func (m *omap) reindex() {
	if len(m.keys) <= indexFrom {
		m.index = nil
		return
	}
	m.index = make(map[interface{}]int, len(m.ckeys))
	for i, ck := range m.ckeys {
		m.index[ck] = i
	}
}

func (m *omap) Len() int { return len(m.keys) }

func (m *omap) Get(k interface{}) (interface{}, bool) {
	if i := m.find(canon(k)); i >= 0 {
		return m.vals[i], true
	}
	return nil, false
}

// GetOr is m.get(k, def).
func (m *omap) GetOr(k, def interface{}) interface{} {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
}

func (m *omap) Has(k interface{}) bool {
	return m.find(canon(k)) >= 0
}

// Set is m[k] = v: an existing key keeps its place (and its original
// key), a new one goes last.
func (m *omap) Set(k, v interface{}) {
	c := canon(k)
	if i := m.find(c); i >= 0 {
		m.vals[i] = v
		return
	}
	m.keys = append(m.keys, k)
	m.ckeys = append(m.ckeys, c)
	m.vals = append(m.vals, v)
	switch {
	case m.index != nil:
		m.index[c] = len(m.keys) - 1
	case len(m.keys) > indexFrom:
		m.reindex()
	}
}

// Del is del m[k]; it reports whether k was there.
func (m *omap) Del(k interface{}) bool {
	i := m.find(canon(k))
	if i < 0 {
		return false
	}
	m.keys = append(m.keys[:i:i], m.keys[i+1:]...)
	m.ckeys = append(m.ckeys[:i:i], m.ckeys[i+1:]...)
	m.vals = append(m.vals[:i:i], m.vals[i+1:]...)
	if m.index != nil {
		m.reindex()
	}
	return true
}

// Keys returns m's keys in order (a copy).
func (m *omap) Keys() []interface{} {
	return append([]interface{}(nil), m.keys...)
}

// Copy is dict.copy(): a shallow copy.
func (m *omap) Copy() *omap {
	n := &omap{
		keys:  append([]interface{}(nil), m.keys...),
		ckeys: append([]interface{}(nil), m.ckeys...),
		vals:  append([]interface{}(nil), m.vals...),
	}
	if m.index != nil {
		n.reindex()
	}
	return n
}

// Values returns m's values in key order.
func (m *omap) Values() []interface{} {
	return append([]interface{}(nil), m.vals...)
}

// omapOf builds a dict from alternating keys and values.
func omapOf(kv ...interface{}) *omap {
	m := newOmap()
	for i := 0; i+1 < len(kv); i += 2 {
		m.Set(kv[i], kv[i+1])
	}
	return m
}

// fromGo converts a gottp value into the validator's values, deeply. A
// map's keys are sorted (gottp's maps keep no order).
func fromGo(v interface{}) interface{} {
	return (&converter{}).conv(v, nil)
}

// converter is fromGo that gives a map's keys in the written order order
// records (by the map's path), when it is set. track is set when order
// is, or unknown is wanted: unknown then gets each dict of two keys or
// more whose order isn't known (its keys are sorted).
type converter struct {
	order   variable.KeyOrder
	track   bool
	unknown map[*omap]bool
}

func (c *converter) sub(path []interface{}, k interface{}) []interface{} {
	if !c.track {
		return nil
	}
	return append(append(make([]interface{}, 0, len(path)+1), path...), k)
}

func (c *converter) conv(v interface{}, path []interface{}) interface{} {
	switch x := v.(type) {
	case nil, string, bool, float64, int, *omap, tuple:
		return v
	case *big.Int:
		if x.IsInt64() {
			return int(x.Int64())
		}
		return x
	case float32:
		return float64(x)
	case int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		n := new(big.Int)
		rv := reflect.ValueOf(v)
		if rv.CanInt() {
			n.SetInt64(rv.Int())
		} else {
			n.SetUint64(rv.Uint())
		}
		return c.conv(n, path)
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = c.conv(e, c.sub(path, i))
		}
		if c.track && c.order.IsTuple(path) {
			return tuple(out) // written as a tuple
		}
		return out
	case map[string]interface{}:
		var keys []string
		known := false
		if c.track {
			if written, ok := c.order.Keys(path); ok && len(written) == len(x) {
				known = true
				for _, k := range written {
					if _, has := x[k]; !has {
						known = false
						break
					}
				}
				if known {
					keys = written
				}
			}
		}
		if !known {
			keys = make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		m := newOmap()
		for _, k := range keys {
			m.Set(k, c.conv(x[k], c.sub(path, k)))
		}
		if !known && c.unknown != nil && len(keys) > 1 {
			c.unknown[m] = true
		}
		return m
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		out := make([]interface{}, rv.Len())
		for i := range out {
			out[i] = c.conv(rv.Index(i).Interface(), c.sub(path, i))
		}
		return out
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			m := map[string]interface{}{}
			for _, k := range rv.MapKeys() {
				m[k.String()] = rv.MapIndex(k).Interface()
			}
			return c.conv(m, path)
		}
	}
	return v
}

// toGo converts an errors tree into gottp's values: a dict becomes a
// map[string]interface{}, whose keys are str() of an int key and repr() of
// any other key that isn't a string (Python's json.dumps writes an int key
// as its digits too).
func toGo(v interface{}) interface{} {
	switch x := v.(type) {
	case *omap:
		out := make(map[string]interface{}, x.Len())
		for _, k := range x.keys {
			val, _ := x.Get(k)
			out[keyString(k)] = toGo(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = toGo(e)
		}
		return out
	case tuple:
		return toGo([]interface{}(x))
	case pyset:
		return toGo([]interface{}(x))
	}
	return v
}

func keyString(k interface{}) string {
	switch x := k.(type) {
	case string:
		return x
	case int, *big.Int:
		return str(x)
	}
	return repr(k)
}

// typeName is Python's type(v).__name__.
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
	case tuple:
		return "tuple"
	case *omap:
		return "dict"
	case pyset:
		return "set"
	}
	return reflect.TypeOf(v).Name()
}

// str is Python's str(v).
func str(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case *big.Int, int, bool, nil, float64:
		return call.Str(x)
	case []interface{}, tuple, *omap, pyset:
		return repr(v)
	}
	if s, ok := v.(fmt.Stringer); ok {
		return s.String()
	}
	return fmt.Sprint(v)
}

// repr is Python's repr(v).
func repr(v interface{}) string {
	switch x := v.(type) {
	case string, *big.Int, int, bool, nil, float64:
		return call.Repr(x)
	case []interface{}:
		return "[" + joinRepr(x) + "]"
	case tuple:
		if len(x) == 1 {
			return "(" + repr(x[0]) + ",)"
		}
		return "(" + joinRepr(x) + ")"
	case pyset:
		if len(x) == 0 {
			return "set()"
		}
		return "{" + joinRepr(x) + "}"
	case *omap:
		parts := make([]string, len(x.keys))
		for i, k := range x.keys {
			val, _ := x.Get(k)
			parts[i] = repr(k) + ": " + repr(val)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return str(v)
}

func joinRepr(items []interface{}) string {
	parts := make([]string, len(items))
	for i, e := range items {
		parts[i] = repr(e)
	}
	return strings.Join(parts, ", ")
}

// Type predicates, as Python's isinstance with collections.abc.

func isStr(v interface{}) bool {
	_, ok := v.(string)
	return ok
}

func isMapping(v interface{}) bool {
	_, ok := v.(*omap)
	return ok
}

// isSequence is Sequence: str, list, tuple.
func isSequence(v interface{}) bool {
	switch v.(type) {
	case string, []interface{}, tuple:
		return true
	}
	return false
}

// isIterable is Iterable (and Sized, Container): str, list, tuple, dict,
// set.
func isIterable(v interface{}) bool {
	switch v.(type) {
	case string, []interface{}, tuple, *omap, pyset:
		return true
	}
	return false
}

// isHashable is Hashable: anything but a list, dict or set (a tuple is
// Hashable whatever it holds).
func isHashable(v interface{}) bool {
	switch v.(type) {
	case []interface{}, *omap, pyset:
		return false
	}
	return true
}

func isInt(v interface{}) bool {
	switch v.(type) {
	case int, *big.Int, bool:
		return true
	}
	return false
}

func isBool(v interface{}) bool {
	_, ok := v.(bool)
	return ok
}

func isFloat(v interface{}) bool {
	_, ok := v.(float64)
	return ok
}

// truthy is Python's bool(v).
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
	case tuple:
		return len(x) > 0
	case pyset:
		return len(x) > 0
	case *omap:
		return x.Len() > 0
	}
	return true
}

// pyLen is len(v), or Python's TypeError.
func pyLen(v interface{}) int {
	switch x := v.(type) {
	case string:
		return utf8.RuneCountInString(x)
	case []interface{}:
		return len(x)
	case tuple:
		return len(x)
	case pyset:
		return len(x)
	case *omap:
		return x.Len()
	}
	raise("TypeError", "object of type '%s' has no len()", typeName(v))
	return 0
}

// iter is list(v), or Python's TypeError: a str's characters, a dict's
// keys.
func iter(v interface{}) []interface{} {
	switch x := v.(type) {
	case string:
		out := make([]interface{}, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out
	case []interface{}:
		return x
	case tuple:
		return x
	case pyset:
		return x
	case *omap:
		return x.Keys()
	}
	raise("TypeError", "'%s' object is not iterable", typeName(v))
	return nil
}

// eq is Python's ==.
func eq(a, b interface{}) bool {
	if call.IsNumber(a) || call.IsNumber(b) {
		if !call.IsNumber(a) || !call.IsNumber(b) {
			return false
		}
		c, ok := call.Compare(a, b)
		return ok && c == 0
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []interface{}:
		y, ok := b.([]interface{})
		return ok && seqEq(x, y)
	case tuple:
		y, ok := b.(tuple)
		return ok && seqEq(x, y)
	case pyset:
		y, ok := b.(pyset)
		if !ok || len(x) != len(y) {
			return false
		}
		for _, e := range x {
			if !contains(y, e) {
				return false
			}
		}
		return true
	case *omap:
		y, ok := b.(*omap)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.keys {
			yv, ok := y.Get(k)
			xv, _ := x.Get(k)
			if !ok || !eq(xv, yv) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case nil, string, []interface{}, tuple, pyset, *omap:
		return false
	}
	return reflect.DeepEqual(a, b)
}

func seqEq(x, y []interface{}) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if !eq(x[i], y[i]) {
			return false
		}
	}
	return true
}

func contains(items []interface{}, x interface{}) bool {
	for _, e := range items {
		if eq(x, e) {
			return true
		}
	}
	return false
}

// in is Python's `x in c`, or its TypeError.
func in(x, c interface{}) bool {
	switch y := c.(type) {
	case []interface{}:
		return contains(y, x)
	case tuple:
		return contains(y, x)
	case pyset:
		canon(x)
		return contains(y, x)
	case *omap:
		return y.Has(x)
	case string:
		s, ok := x.(string)
		if !ok {
			raise("TypeError", "'in <string>' requires string as left operand, not %s", typeName(x))
		}
		return strings.Contains(y, s)
	}
	raise("TypeError", "argument of type '%s' is not iterable", typeName(c))
	return false
}

// newSet is set(items): the items, each hashable, without duplicates.
func newSet(items []interface{}) pyset {
	var out pyset
	for _, e := range items {
		canon(e)
		if !contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// lt is Python's a < b; ok is false where Python raises TypeError.
func lt(a, b interface{}) (result, ok bool) {
	if call.IsNumber(a) && call.IsNumber(b) {
		c, cok := call.Compare(a, b)
		return cok && c < 0, true // nan compares False
	}
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return x < y, true
		}
	case []interface{}:
		if y, ok := b.([]interface{}); ok {
			return seqLt(x, y)
		}
	case tuple:
		if y, ok := b.(tuple); ok {
			return seqLt(x, y)
		}
	case pyset:
		if y, ok := b.(pyset); ok {
			// a proper subset
			if len(x) >= len(y) {
				return false, true
			}
			for _, e := range x {
				if !contains(y, e) {
					return false, true
				}
			}
			return true, true
		}
	}
	return false, false
}

// seqLt compares sequences as Python does: at the first items that
// differ, or by length.
func seqLt(x, y []interface{}) (bool, bool) {
	for i := 0; i < len(x) && i < len(y); i++ {
		if !eq(x[i], y[i]) {
			return lt(x[i], y[i])
		}
	}
	return len(x) < len(y), true
}

// gt is Python's a > b.
func gt(a, b interface{}) (bool, bool) {
	return lt(b, a)
}

// itoa is strconv.Itoa.
func itoa(i int) string { return strconv.Itoa(i) }
