package jinja2

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"math"
	"math/big"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// Values are the Go forms of TTP results ([]interface{}, string, int,
// *big.Int, float64, bool, nil; a map[string]interface{} becomes a *dict)
// and these:

// undefined is Jinja2's default Undefined: it prints as "", is false and
// iterates as empty; most other uses raise UndefinedError with msg.
type undefined struct{ msg string }

// tuple is a Python tuple.
type tuple []interface{}

// dict is a Python dict with str keys, which keeps its insertion order as
// Python's does: a dict the template builds walks in the template's order,
// a dict of the results in the results' order (RenderOrdered), or sorted.
type dict struct {
	keys []string
	m    map[string]interface{}
}

func newDict(n int) *dict { return &dict{m: make(map[string]interface{}, n)} }

// set is d[k] = v: a new key goes last, an existing one keeps its place.
func (d *dict) set(k string, v interface{}) {
	if _, ok := d.m[k]; !ok {
		d.keys = append(d.keys, k)
	}
	d.m[k] = v
}

// markup is the Markup string tojson returns. gottp prints it and shows its
// repr, and passes it through default; Markup escapes the other operand of
// its operators and methods, which gottp doesn't port, so every other use
// is unsupported (checkMarkup).
type markup struct{ s string }

// rangeV is a Python range.
type rangeV struct{ start, stop, step int }

// view is a dict's items(), keys() or values().
type view struct {
	kind  string
	items []interface{}
}

// namespace is Jinja2's namespace().
type namespace struct{ attrs map[string]interface{} }

// loopV is a for loop's loop variable.
type loopV struct {
	items []interface{}
	i     int
}

// method is a bound method: a Python method of self.
type method struct {
	self interface{}
	name string
}

// builtin is a global function (range, dict, namespace) or loop.cycle.
type builtin struct {
	name string
	fn   func(args []interface{}, kwargs []kwargValue, line int) (interface{}, error)
}

type kwargValue struct {
	key   string
	value interface{}
}

func undef(format string, a ...interface{}) *undefined {
	return &undefined{msg: fmt.Sprintf(format, a...)}
}

// typeName is type(v).__name__.
func typeName(v interface{}) string {
	switch x := v.(type) {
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
	case *dict:
		return "dict"
	case *markup:
		return "Markup"
	case *gen:
		return x.kind

	case *undefined:
		return "Undefined"
	case rangeV:
		return "range"
	case *view:
		return "dict_" + x.kind
	case *namespace:
		return "Namespace"
	case *loopV:
		return "LoopContext"
	case *method, *builtin:
		return "builtin_function_or_method"
	}
	return fmt.Sprintf("%T", v)
}

// objectTypeRepr is Jinja2's object_type_repr, for undefined messages.
func objectTypeRepr(v interface{}) string {
	if v == nil {
		return "None"
	}
	return "'" + typeName(v) + " object'"
}

// normalizeValue converts a Go value of the results to its form here,
// a dict's keys sorted.
func normalizeValue(v interface{}) (interface{}, error) {
	return normalizeValueKeys(v, nil)
}

// normalizeValueKeys is normalizeValue with a dict's keys in keys's order
// (sorted when keys is nil).
func normalizeValueKeys(v interface{}, keys keyorder.KeysFunc) (interface{}, error) {
	switch x := v.(type) {
	case nil, string, bool, float64, int, tuple:
		return x, nil
	case float32:
		return float64(x), nil
	case int8:
		return int(x), nil
	case int16:
		return int(x), nil
	case int32:
		return int(x), nil
	case int64:
		return int(x), nil
	case uint8:
		return int(x), nil
	case uint16:
		return int(x), nil
	case uint32:
		return int(x), nil
	case uint:
		return bigOrInt(new(big.Int).SetUint64(uint64(x))), nil
	case uint64:
		return bigOrInt(new(big.Int).SetUint64(x)), nil
	case *big.Int:
		return bigOrInt(x), nil
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			n, err := normalizeValueKeys(item, keys)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case []string:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = item
		}
		return out, nil
	case *dict, *markup:
		return x, nil
	case map[string]interface{}:
		// A result's dict, its keys in the results' order.
		out := newDict(len(x))
		for _, k := range keyorder.Of(keys, x) {
			n, err := normalizeValueKeys(x[k], keys)
			if err != nil {
				return nil, err
			}
			out.set(k, n)
		}
		return out, nil
	}
	return nil, fmt.Errorf("jinja2: gottp can't render a value of Go type %T", v)
}

func bigOrInt(b *big.Int) interface{} {
	if b.IsInt64() {
		return int(b.Int64())
	}
	return new(big.Int).Set(b)
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// toStr is Python's str(v), as Jinja2 prints a value.
func toStr(v interface{}, line int) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case *undefined:
		return "", nil
	case *markup:
		return x.s, nil
	case nil, bool, int, float64:
		return call.Str(x), nil

	case *big.Int:
		return intStr(x, line)
	}
	return toRepr(v, line)
}

// toRepr is Python's repr(v).
func toRepr(v interface{}, line int) (string, error) {
	switch x := v.(type) {
	case string:
		return call.Repr(x), nil
	case nil, bool, int, float64:
		return call.Str(x), nil
	case *big.Int:
		return intStr(x, line)
	case []interface{}:
		return reprItems("[", "]", x, line)
	case tuple:
		if len(x) == 1 {
			s, err := toRepr(x[0], line)
			return "(" + s + ",)", err
		}
		return reprItems("(", ")", x, line)
	case *markup:
		return "Markup(" + call.Repr(x.s) + ")", nil
	case *dict:
		var b strings.Builder
		b.WriteString("{")
		for i, k := range x.keys {
			if i > 0 {
				b.WriteString(", ")
			}
			vs, err := toRepr(x.m[k], line)
			if err != nil {
				return "", err
			}
			b.WriteString(call.Repr(k) + ": " + vs)
		}
		b.WriteString("}")
		return b.String(), nil
	case *undefined:
		// The default Undefined's repr, as in [missing].
		return "Undefined", nil
	case rangeV:
		if x.step == 1 {
			return fmt.Sprintf("range(%d, %d)", x.start, x.stop), nil
		}
		return fmt.Sprintf("range(%d, %d, %d)", x.start, x.stop, x.step), nil
	}
	return "", errorf("unsupported", line, "printing a %s", typeName(v))
}

func reprItems(open, close string, items []interface{}, line int) (string, error) {
	var b strings.Builder
	b.WriteString(open)
	for i, item := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		s, err := toRepr(item, line)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	b.WriteString(close)
	return b.String(), nil
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case *undefined:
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
	case *dict:
		return len(x.keys) > 0
	case *markup:
		return x.s != ""
	case rangeV:
		return x.length() > 0
	case *view:
		return len(x.items) > 0
	}
	return true
}

func (r rangeV) length() int {
	if r.step > 0 && r.start < r.stop {
		return (r.stop - r.start + r.step - 1) / r.step
	}
	if r.step < 0 && r.start > r.stop {
		return (r.start - r.stop - r.step - 1) / -r.step
	}
	return 0
}

// iterate is iter(v) as a list.
func iterate(v interface{}, line int) ([]interface{}, error) {
	switch x := v.(type) {
	case []interface{}:
		return x, nil
	case tuple:
		return x, nil
	case string:
		out := make([]interface{}, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	case *dict:
		out := make([]interface{}, len(x.keys))
		for i, k := range x.keys {
			out[i] = k
		}
		return out, nil
	case *markup:
		return nil, errMarkup(line)
	case *view:
		return x.items, nil
	case *gen:
		return x.drain(line)
	case rangeV:
		n := x.length()
		if n > maxAlloc {
			return nil, errorf("MemoryError", line, "a range this long (gottp iterates at most %d items)", maxAlloc)
		}
		out := make([]interface{}, n)
		for i := 0; i < n; i++ {
			out[i] = x.start + i*x.step
		}
		return out, nil
	case *undefined:
		return nil, nil
	}
	return nil, errorf("TypeError", line, "'%s' object is not iterable", typeName(v))
}

// pyLen is len(v).
func pyLen(v interface{}, line int) (int, error) {
	switch x := v.(type) {
	case string:
		return len([]rune(x)), nil
	case []interface{}:
		return len(x), nil
	case tuple:
		return len(x), nil
	case *dict:
		return len(x.keys), nil
	case *markup:
		return 0, errMarkup(line)
	case *view:
		return len(x.items), nil
	case rangeV:
		return x.length(), nil
	case *undefined:
		return 0, nil
	}
	return 0, errorf("TypeError", line, "object of type '%s' has no len()", typeName(v))
}

// plain converts a value to the forms the results use, for the Python
// methods and for tojson: a tuple is a list.
func plain(v interface{}, line int) (interface{}, error) {
	switch x := v.(type) {
	case tuple:
		out := make([]interface{}, len(x))
		for i, item := range x {
			p, err := plain(item, line)
			if err != nil {
				return nil, err
			}
			out[i] = p
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			p, err := plain(item, line)
			if err != nil {
				return nil, err
			}
			out[i] = p
		}
		return out, nil
	case *dict:
		out := make(map[string]interface{}, len(x.keys))
		for k, item := range x.m {
			p, err := plain(item, line)
			if err != nil {
				return nil, err
			}
			out[k] = p
		}
		return out, nil
	case nil, string, bool, int, *big.Int, float64:
		return x, nil
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", x.msg)
	}
	return nil, errorf("unsupported", line, "passing a %s to a Python method or filter", typeName(v))
}

// equal is Python's ==.
func equal(a, b interface{}) bool {
	switch x := a.(type) {
	case *undefined:
		_, ok := b.(*undefined)
		return ok
	case tuple:
		y, ok := b.(tuple)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case *dict:
		y, ok := b.(*dict)
		if !ok || len(x.keys) != len(y.keys) {
			return false
		}
		for k, v := range x.m {
			w, ok := y.m[k]

			if !ok || !equal(v, w) {
				return false
			}
		}
		return true
	case rangeV:
		y, ok := b.(rangeV)
		if !ok {
			return false
		}
		xs, _ := iterate(x, 0)
		ys, _ := iterate(y, 0)
		return equal(tuple(xs), tuple(ys))
	case *view:
		// dict_keys and dict_items compare as sets (with each other
		// too); dict_values only equals itself.
		y, ok := b.(*view)
		if !ok || x.kind == "values" || y.kind == "values" {
			return a == b
		}
		if len(x.items) != len(y.items) {
			return false
		}
		for _, it := range x.items {
			found := false
			for _, jt := range y.items {
				if equal(it, jt) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case *undefined, tuple, []interface{}, *dict, rangeV, *view:
		return false
	}
	if isNum(a) || isNum(b) || isStr(a) || isStr(b) || a == nil || b == nil {
		return call.Equal(a, b)
	}
	return a == b
}

func isNum(v interface{}) bool {
	switch v.(type) {
	case bool, int, *big.Int, float64:
		return true
	}
	return false
}

func isStr(v interface{}) bool {
	_, ok := v.(string)
	return ok
}

// toBig returns an int or bool as a *big.Int.
func toBig(v interface{}) (*big.Int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return big.NewInt(0), true
	case int:
		return big.NewInt(int64(x)), true
	case *big.Int:
		return x, true
	}
	return nil, false
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool, int, *big.Int:
		b, _ := toBig(x)
		f, _ := new(big.Float).SetInt(b).Float64()
		return f, true
	}
	return 0, false
}

// unhashable returns the type name of v when hash(v) raises TypeError: a
// list, a dict, a dict's keys() or items(), or a tuple holding one.
func unhashable(v interface{}) (string, bool) {
	switch x := v.(type) {
	case []interface{}, *dict:
		return typeName(v), true
	case *view:
		if x.kind != "values" {
			return typeName(v), true
		}
	case tuple:
		for _, it := range x {
			if t, ok := unhashable(it); ok {
				return t, true
			}
		}
	}
	return "", false
}

// toFloatChecked is float(v) for a number: OverflowError for an int too
// large for a float, as Python raises.
func toFloatChecked(v interface{}, line int) (float64, error) {
	f, ok := toFloat(v)
	if !ok {
		return 0, errorf("TypeError", line, "must be real number, not %s", typeName(v))
	}
	if _, isF := v.(float64); !isF && math.IsInf(f, 0) {
		return 0, errorf("OverflowError", line, "int too large to convert to float")
	}
	return f, nil
}

// compare is Python's a < b (and the other orderings): -1, 0 or 1.
func compare(a, b interface{}, op string, line int) (int, error) {
	if isNum(a) && isNum(b) {
		c, ok := call.Compare(a, b)
		if !ok {
			// nan compares false every way.
			return 2, nil
		}
		return c, nil
	}
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok {
			return strings.Compare(x, y), nil
		}
	}
	seq := func(v interface{}) ([]interface{}, string, bool) {
		switch s := v.(type) {
		case []interface{}:
			return s, "list", true
		case tuple:
			return s, "tuple", true
		}
		return nil, "", false
	}
	if xs, kx, ok := seq(a); ok {
		if ys, ky, ok := seq(b); ok && kx == ky {
			for i := 0; i < len(xs) && i < len(ys); i++ {
				if equal(xs[i], ys[i]) {
					continue
				}
				return compare(xs[i], ys[i], op, line)
			}
			switch {
			case len(xs) < len(ys):
				return -1, nil
			case len(xs) > len(ys):
				return 1, nil
			}
			return 0, nil
		}
	}
	if u, ok := a.(*undefined); ok {
		return 0, errorf("UndefinedError", line, "%s", u.msg)
	}
	if u, ok := b.(*undefined); ok {
		return 0, errorf("UndefinedError", line, "%s", u.msg)
	}
	return 0, errorf("TypeError", line, "'%s' not supported between instances of '%s' and '%s'", op, typeName(a), typeName(b))
}

// maxStrDigits is Python 3.12's default sys.get_int_max_str_digits():
// converting an int of more decimal digits to a str, or a str of more
// digits to an int (in a base that isn't a power of 2), raises ValueError.
const maxStrDigits = 4300

// intStr is str(n), with Python's limit on the digits.
func intStr(n *big.Int, line int) (string, error) {
	s := n.String()
	if d := len(s); d > maxStrDigits && (n.Sign() >= 0 || d-1 > maxStrDigits) {
		return "", errorf("ValueError", line, "Exceeds the limit (%d digits) for integer string conversion; use sys.set_int_max_str_digits() to increase the limit", maxStrDigits)
	}
	return s, nil
}

// hasHugeInt reports whether v is or holds an int that str() rejects.
func hasHugeInt(v interface{}) bool {
	switch x := v.(type) {
	case *big.Int:
		_, err := intStr(x, 0)
		return err != nil
	case []interface{}:
		for _, it := range x {
			if hasHugeInt(it) {
				return true
			}
		}
	case tuple:
		for _, it := range x {
			if hasHugeInt(it) {
				return true
			}
		}
	case *dict:
		for _, it := range x.m {
			if hasHugeInt(it) {
				return true
			}
		}
	}
	return false
}

// pyIntStr formats an int for messages.
func pyIntStr(v interface{}) string {
	if b, ok := toBig(v); ok {
		return b.String()
	}
	return fmt.Sprint(v)
}

// floatStr is Python's repr of a float.
func floatStr(f float64) string { return call.Str(f) }

func errMarkup(line int) error {
	return errorf("unsupported", line, "using tojson's result (a Markup string) other than printing it")
}

// hasMarkup reports whether v is or holds a Markup string.
func hasMarkup(v interface{}) bool { return holdsMarkup(v, nil) }

// holdsMarkup is hasMarkup; seen holds the namespaces it is in, as a
// namespace can hold itself.
func holdsMarkup(v interface{}, seen map[*namespace]bool) bool {
	any := func(items []interface{}) bool {
		for _, it := range items {
			if holdsMarkup(it, seen) {
				return true
			}
		}
		return false
	}
	switch x := v.(type) {
	case *markup:
		return true
	case []interface{}:
		return any(x)
	case tuple:
		return any(x)
	case *gen:
		return x.markup
	case *view:
		return any(x.items)
	case *dict:
		for _, it := range x.m {
			if holdsMarkup(it, seen) {
				return true
			}
		}
	case *method:
		return holdsMarkup(x.self, seen)
	case *namespace:
		if seen[x] {
			return false
		}
		if seen == nil {
			seen = map[*namespace]bool{}
		}
		seen[x] = true
		for _, it := range x.attrs {
			if holdsMarkup(it, seen) {
				return true
			}
		}
	}
	return false
}

// checkMarkup fails where any of vs is or holds a Markup string.
func checkMarkup(line int, vs ...interface{}) error {
	for _, v := range vs {
		if hasMarkup(v) {
			return errMarkup(line)
		}
	}
	return nil
}
