package macro

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// PythonBuiltins returns Python 3 built-ins that Starlark lacks, for a
// macro's predeclared names: round, isinstance, sum, map, filter, divmod,
// pow, bin, oct and hex. Python TTP's macros are Python, so templates call these freely
// (#203). Each follows Python 3.12 as far as Starlark's types allow; the
// differences are:
//   - map and filter return a list, not a lazy iterator. Iterating it,
//     list(), len() and indexing all behave alike, but the function runs
//     on every item at once.
//   - isinstance knows the types Starlark has: str, int, float, bool,
//     bytes, list, tuple, dict and set. bool counts as int, as in Python.
//   - pow of a negative number to a fractional power raises ValueError;
//     Python returns a complex number, which Starlark doesn't have.
//
// It also holds the helper that makes for loops iterate a string by its
// characters (see wrapForIterables, #212), and the helpers of
// rewritePython. str, repr and len shadow Starlark's built-ins: str and
// repr give Python's text of a value ('a', ['a', 1], {'k': 1}, b'x',
// 1000000.0) (#233, #332), and len counts a string's characters, not its
// bytes (#341). A new dict is returned each call, so callers may add to
// it.
func PythonBuiltins() starlark.StringDict {
	d := make(starlark.StringDict, len(pythonBuiltins))
	for k, v := range pythonBuiltins {
		d[k] = v
	}
	return d
}

// pythonBuiltins are PythonBuiltins' values, made once: a built-in can't
// be changed, so every macro block shares them.
var pythonBuiltins = func() starlark.StringDict {
	d := starlark.StringDict{
		pyIterName:   starlark.NewBuiltin(pyIterName, pyIter),
		"round":      starlark.NewBuiltin("round", pyRound),
		"isinstance": starlark.NewBuiltin("isinstance", pyIsinstance),
		"sum":        starlark.NewBuiltin("sum", pySum),
		"map":        starlark.NewBuiltin("map", pyMap),
		"filter":     starlark.NewBuiltin("filter", pyFilter),
		"divmod":     starlark.NewBuiltin("divmod", pyDivmod),
		"pow":        starlark.NewBuiltin("pow", pyPow),
		"bin":        starlark.NewBuiltin("bin", pyIntString(2, "0b")),
		"oct":        starlark.NewBuiltin("oct", pyIntString(8, "0o")),
		"hex":        starlark.NewBuiltin("hex", pyIntString(16, "0x")),
		"repr":       pyRepr,
		"len":        pyLen,
		"type":       starlark.NewBuiltin("type", pyTypeBuiltin),
		"print":      starlark.NewBuiltin("print", pyPrintBuiltin),
	}
	for k, v := range pyHelpers() {
		d[k] = v
	}
	// The type built-ins are the type objects type() returns (#367), so
	// that type(1) == int, int in {type(1)}, {int: "i"}[type(1)] and
	// hash(type(1)) are Python's everywhere, not only in the comparisons
	// rewritePython rewrites. Called, each makes a value as the built-in
	// of its name does.
	for _, v := range []starlark.Value{
		starlark.String(""), starlark.MakeInt(0), starlark.Float(0), starlark.False,
		starlark.NewList(nil), starlark.Tuple(nil), starlark.NewDict(0), starlark.NewSet(0), starlark.Bytes(""),
	} {
		t := pyTypeOf(v)
		d[t.pyName] = t
	}
	return d
}()

// pyBytesRepr is Python's repr of bytes b: b'...', in double quotes when b
// has a single quote and no double quote, with \\, \t, \n, \r, the quote and
// any byte outside printable ASCII escaped.
func pyBytesRepr(b string) string {
	quote := byte('\'')
	if strings.IndexByte(b, '\'') >= 0 && strings.IndexByte(b, '"') < 0 {
		quote = '"'
	}
	var sb strings.Builder
	sb.WriteString("b")
	sb.WriteByte(quote)
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == quote || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c == '\t':
			sb.WriteString(`\t`)
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c < 0x20 || c >= 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte(quote)
	return sb.String()
}

// pyIntString returns bin, oct or hex, as Python 3's: an int (or bool) in
// base, with prefix after any minus sign.
func pyIntString(base int, prefix string) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if len(kwargs) > 0 {
			return nil, fmt.Errorf("TypeError: %s() takes no keyword arguments", b.Name())
		}
		if len(args) != 1 {
			return nil, fmt.Errorf("TypeError: %s() takes exactly one argument (%d given)", b.Name(), len(args))
		}
		n, err := pyIndex(args[0])
		if err != nil {
			return nil, err
		}
		v := n.BigInt()
		sign := ""
		if v.Sign() < 0 {
			sign = "-"
			v.Neg(v)
		}
		return starlark.String(sign + prefix + v.Text(base)), nil
	}
}

// PyTypeName is the Python name of v's type: str for a string, NoneType
// for None, function for a function or built-in, and otherwise Starlark's
// name, which is Python's (int, float, bool, bytes, list, tuple, dict,
// set).
func PyTypeName(v starlark.Value) string { return pyTypeName(v) }

// pyTypeName is the Python name of v's type, for error messages.
func pyTypeName(v starlark.Value) string {
	switch v.(type) {
	case starlark.String:
		return "str"
	case starlark.NoneType:
		return "NoneType"
	case *starlark.Function, *starlark.Builtin:
		return "function"
	}
	return v.Type()
}

// pyNumber returns v as a Starlark Int or Float, with a bool as an Int,
// as Python's bool is an int. ok is false for a non-number.
func pyNumber(v starlark.Value) (starlark.Value, bool) {
	switch v := v.(type) {
	case starlark.Int, starlark.Float:
		return v, true
	case starlark.Bool:
		if v {
			return starlark.MakeInt(1), true
		}
		return starlark.MakeInt(0), true
	}
	return nil, false
}

// pyIndex returns v, an int or bool, as an Int, with Python's error for
// any other type.
func pyIndex(v starlark.Value) (starlark.Int, error) {
	n, ok := pyNumber(v)
	if i, isInt := n.(starlark.Int); ok && isInt {
		return i, nil
	}
	return starlark.Int{}, fmt.Errorf("TypeError: '%s' object cannot be interpreted as an integer", pyTypeName(v))
}

var bigTen = big.NewInt(10)

// round(number, ndigits=None), as Python 3's.
func pyRound(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var number, ndigits starlark.Value = nil, starlark.None
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "number", &number, "ndigits?", &ndigits); err != nil {
		return nil, err
	}
	x, ok := pyNumber(number)
	if !ok {
		return nil, fmt.Errorf("TypeError: type %s doesn't define __round__ method", pyTypeName(number))
	}
	if ndigits == starlark.None {
		if i, ok := x.(starlark.Int); ok {
			return i, nil
		}
		f := float64(x.(starlark.Float))
		if math.IsInf(f, 0) {
			return nil, fmt.Errorf("OverflowError: cannot convert float infinity to integer")
		}
		if math.IsNaN(f) {
			return nil, fmt.Errorf("ValueError: cannot convert float NaN to integer")
		}
		return starlark.NumberToInt(starlark.Float(math.RoundToEven(f)))
	}
	nd, err := pyIndex(ndigits)
	if err != nil {
		return nil, err
	}
	if i, ok := x.(starlark.Int); ok {
		return roundInt(i, nd), nil
	}
	return roundFloat(float64(x.(starlark.Float)), nd)
}

// roundInt is Python's int.__round__(ndigits): unchanged for ndigits >= 0,
// otherwise rounded half to even to a multiple of 10**-ndigits.
func roundInt(x, ndigits starlark.Int) starlark.Value {
	if ndigits.Sign() >= 0 {
		return x
	}
	k, ok := ndigits.Int64()
	if !ok || k < -int64(len(x.String()))-1 {
		return starlark.MakeInt(0) // 10**-k is larger than 2*|x|
	}
	pow := new(big.Int).Exp(bigTen, big.NewInt(-k), nil)
	q, r := new(big.Int).DivMod(x.BigInt(), pow, new(big.Int)) // floor, 0 <= r < pow
	switch c := new(big.Int).Lsh(r, 1).Cmp(pow); {
	case c > 0, c == 0 && q.Bit(0) == 1:
		q.Add(q, big.NewInt(1))
	}
	return starlark.MakeBigInt(q.Mul(q, pow))
}

// The ndigits range outside of which CPython's float rounding returns x,
// or a zero, unchanged (floatobject.c NDIGITS_MAX and NDIGITS_MIN).
const (
	roundNdigitsMax = (53 - (-1021)) * 30103 / 100000
	roundNdigitsMin = -(1024 + 1) * 30103 / 100000
)

// roundFloat is Python's float.__round__(ndigits). CPython rounds the
// float's exact binary value to ndigits decimals, half to even, and reads
// the decimal back as the nearest float, so round(2.675, 2) is 2.67
// (2.675 is 2.67499999... in binary). Exact rational arithmetic does the
// same.
func roundFloat(x float64, ndigits starlark.Int) (starlark.Value, error) {
	if x == 0 || math.IsInf(x, 0) || math.IsNaN(x) {
		return starlark.Float(x), nil
	}
	n, ok := ndigits.Int64()
	if !ok {
		// Past int64: CPython clamps ndigits first, so a huge negative
		// ndigits rounds to zero and a huge positive one keeps x.
		if ndigits.Sign() < 0 {
			return starlark.Float(math.Copysign(0, x)), nil
		}
		return starlark.Float(x), nil
	}
	if n > roundNdigitsMax {
		return starlark.Float(x), nil
	}
	if n < roundNdigitsMin {
		return starlark.Float(math.Copysign(0, x)), nil
	}
	scale := new(big.Rat).SetInt(new(big.Int).Exp(bigTen, big.NewInt(abs64(n)), nil))
	r := new(big.Rat).SetFloat64(x)
	if n >= 0 {
		r.Mul(r, scale)
	} else {
		r.Quo(r, scale)
	}
	// Round r half to even to an integer.
	q, m := new(big.Int).DivMod(r.Num(), r.Denom(), new(big.Int)) // floor
	switch c := new(big.Int).Lsh(m, 1).Cmp(r.Denom()); {
	case c > 0, c == 0 && q.Bit(0) == 1:
		q.Add(q, big.NewInt(1))
	}
	r.SetInt(q)
	if n >= 0 {
		r.Quo(r, scale)
	} else {
		r.Mul(r, scale)
	}
	f, _ := r.Float64()
	if math.IsInf(f, 0) {
		return nil, fmt.Errorf("OverflowError: rounded value too large to represent")
	}
	if f == 0 {
		f = math.Copysign(0, x)
	}
	return starlark.Float(f), nil
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// pyTypeNames maps Starlark's type built-ins, as isinstance's classinfo,
// to the type() names they stand for.
var pyTypeNames = map[starlark.Value]string{
	starlark.Universe["str"]:   "string",
	pyStr:                      "string",
	starlark.Universe["int"]:   "int",
	starlark.Universe["float"]: "float",
	starlark.Universe["bool"]:  "bool",
	starlark.Universe["list"]:  "list",
	starlark.Universe["tuple"]: "tuple",
	starlark.Universe["dict"]:  "dict",
	starlark.Universe["set"]:   "set",
	starlark.Universe["bytes"]: "bytes",
}

// isinstance(object, classinfo), as Python 3's, for Starlark's types.
// classinfo is a type built-in such as str, or a tuple of them, nested
// tuples included.
func pyIsinstance(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("TypeError: isinstance() takes no keyword arguments")
	}
	if len(args) != 2 {
		return nil, fmt.Errorf("TypeError: isinstance expected 2 arguments, got %d", len(args))
	}
	ok, err := isInstanceOf(args[0], args[1])
	if err != nil {
		return nil, err
	}
	return starlark.Bool(ok), nil
}

func isInstanceOf(x, classinfo starlark.Value) (bool, error) {
	if t, ok := classinfo.(starlark.Tuple); ok {
		for _, c := range t {
			ok, err := isInstanceOf(x, c)
			if ok || err != nil {
				return ok, err
			}
		}
		return false, nil
	}
	name, ok := typeObjName(classinfo)
	if !ok {
		return false, fmt.Errorf("TypeError: isinstance() arg 2 must be a type, a tuple of types, or a union")
	}
	got := x.Type()
	return got == name || (name == "int" && got == "bool"), nil
}

// pyAdd is a + b with Python's bool-as-int and Python's error wording.
func pyAdd(a, b starlark.Value) (starlark.Value, error) {
	x, y := a, b
	if n, ok := pyNumber(a); ok {
		x = n
	}
	if n, ok := pyNumber(b); ok {
		y = n
	}
	v, err := starlark.Binary(syntax.PLUS, x, y)
	if err != nil {
		return nil, fmt.Errorf("TypeError: unsupported operand type(s) for +: '%s' and '%s'", pyTypeName(a), pyTypeName(b))
	}
	return v, nil
}

// sum(iterable, /, start=0), as Python 3.12's, which adds floats with
// Neumaier's compensated summation, so sum([0.1] * 10) is 1.0.
func pySum(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var iterable starlark.Iterable
	var start starlark.Value = starlark.MakeInt(0)
	if n := len(args) + len(kwargs); n > 2 {
		return nil, fmt.Errorf("TypeError: sum() takes at most 2 arguments (%d given)", n)
	}
	if len(args) == 2 {
		start, args = args[1], args[:1]
	}
	if len(args) == 1 {
		v, ok := args[0].(starlark.Iterable)
		if !ok {
			return nil, fmt.Errorf("TypeError: '%s' object is not iterable", pyTypeName(args[0]))
		}
		iterable = v
	}
	if iterable == nil {
		return nil, fmt.Errorf("TypeError: sum() takes at least 1 positional argument (0 given)")
	}
	for _, kw := range kwargs {
		if k, _ := starlark.AsString(kw[0]); k == "start" {
			start = kw[1]
			continue
		}
		return nil, fmt.Errorf("TypeError: sum() got an unexpected keyword argument %s", kw[0])
	}
	switch start.(type) {
	case starlark.String:
		return nil, fmt.Errorf("TypeError: sum() can't sum strings [use ''.join(seq) instead]")
	case starlark.Bytes:
		return nil, fmt.Errorf("TypeError: sum() can't sum bytes [use b''.join(seq) instead]")
	}

	it := iterable.Iterate()
	defer it.Done()
	var item starlark.Value
	result := start
	var err error

	// Ints, exactly (CPython's int fast path; Starlark ints are big, so
	// there's no overflow to fall out of it for).
	if acc, ok := result.(starlark.Int); ok {
		for {
			if !it.Next(&item) {
				return acc, nil
			}
			n, ok := pyNumber(item)
			if i, isInt := n.(starlark.Int); ok && isInt {
				acc = acc.Add(i)
				continue
			}
			if result, err = pyAdd(acc, item); err != nil {
				return nil, err
			}
			break
		}
	}

	// Floats, with compensation; an int that fits in a C long joins the
	// sum uncompensated, as in CPython.
	if f, ok := result.(starlark.Float); ok {
		sum, c := float64(f), 0.0
		finish := func() float64 {
			if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
				return sum + c
			}
			return sum
		}
		for {
			if !it.Next(&item) {
				return starlark.Float(finish()), nil
			}
			if x, ok := item.(starlark.Float); ok {
				x := float64(x)
				t := sum + x
				if math.Abs(sum) >= math.Abs(x) {
					c += (sum - t) + x
				} else {
					c += (x - t) + sum
				}
				sum = t
				continue
			}
			if n, ok := pyNumber(item); ok {
				if i, isInt := n.(starlark.Int); isInt {
					if v, ok := i.Int64(); ok {
						sum += float64(v)
						continue
					}
				}
			}
			if result, err = pyAdd(starlark.Float(finish()), item); err != nil {
				return nil, err
			}
			break
		}
	}

	for it.Next(&item) {
		if result, err = pyAdd(result, item); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// pyCall calls fn with args, with Python's error for a non-callable.
func pyCall(thread *starlark.Thread, fn starlark.Value, args starlark.Tuple) (starlark.Value, error) {
	c, ok := fn.(starlark.Callable)
	if !ok {
		return nil, fmt.Errorf("TypeError: '%s' object is not callable", pyTypeName(fn))
	}
	return starlark.Call(thread, c, args, nil)
}

// map(function, iterable, *iterables), as Python 3's but returning a list:
// it calls function on the items of the iterables taken together, stopping
// at the shortest.
func pyMap(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("TypeError: map() takes no keyword arguments")
	}
	if len(args) < 2 {
		return nil, fmt.Errorf("TypeError: map() must have at least two arguments")
	}
	iters := make([]starlark.Iterator, 0, len(args)-1)
	defer func() {
		for _, it := range iters {
			it.Done()
		}
	}()
	for _, a := range args[1:] {
		v, ok := pyIterable(a)
		if !ok {
			return nil, fmt.Errorf("TypeError: '%s' object is not iterable", pyTypeName(a))
		}
		iters = append(iters, v.Iterate())
	}
	var out []starlark.Value
	for {
		call := make(starlark.Tuple, len(iters))
		for i, it := range iters {
			if !it.Next(&call[i]) {
				return starlark.NewList(out), nil
			}
		}
		v, err := pyCall(thread, args[0], call)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

// pyIterable returns v as an iterable, as Python iterates it: a string
// gives its characters (code points), which a Starlark string doesn't.
func pyIterable(v starlark.Value) (starlark.Iterable, bool) {
	if s, ok := v.(starlark.String); ok {
		chars := make([]starlark.Value, 0, len(s))
		for _, r := range string(s) {
			chars = append(chars, starlark.String(string(r)))
		}
		return starlark.NewList(chars), true
	}
	it, ok := v.(starlark.Iterable)
	return it, ok
}

// filter(function, iterable), as Python 3's but returning a list: the
// items function returns true for, or the true items if function is None.
func pyFilter(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("TypeError: filter() takes no keyword arguments")
	}
	if len(args) != 2 {
		return nil, fmt.Errorf("TypeError: filter expected 2 arguments, got %d", len(args))
	}
	iterable, ok := pyIterable(args[1])
	if !ok {
		return nil, fmt.Errorf("TypeError: '%s' object is not iterable", pyTypeName(args[1]))
	}
	it := iterable.Iterate()
	defer it.Done()
	var out []starlark.Value
	var item starlark.Value
	for it.Next(&item) {
		keep := item
		if args[0] != starlark.None {
			v, err := pyCall(thread, args[0], starlark.Tuple{item})
			if err != nil {
				return nil, err
			}
			keep = v
		}
		if keep.Truth() {
			out = append(out, item)
		}
	}
	return starlark.NewList(out), nil
}

// divmod(a, b), as Python 3's: (a // b, a % b), with Python's float
// algorithm, so divmod(1, 0.1) is (9.0, 0.09999999999999995).
func pyDivmod(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("TypeError: divmod() takes no keyword arguments")
	}
	if len(args) != 2 {
		return nil, fmt.Errorf("TypeError: divmod expected 2 arguments, got %d", len(args))
	}
	x, okx := pyNumber(args[0])
	y, oky := pyNumber(args[1])
	if !okx || !oky {
		return nil, fmt.Errorf("TypeError: unsupported operand type(s) for divmod(): '%s' and '%s'", pyTypeName(args[0]), pyTypeName(args[1]))
	}
	xi, xInt := x.(starlark.Int)
	yi, yInt := y.(starlark.Int)
	if xInt && yInt {
		if yi.Sign() == 0 {
			return nil, fmt.Errorf("ZeroDivisionError: integer division or modulo by zero")
		}
		q, m := new(big.Int).DivMod(xi.BigInt(), yi.BigInt(), new(big.Int)) // Euclidean
		if m.Sign() != 0 && yi.Sign() < 0 {                                 // to floor
			q.Sub(q, big.NewInt(1))
			m.Add(m, yi.BigInt())
		}
		return starlark.Tuple{starlark.MakeBigInt(q), starlark.MakeBigInt(m)}, nil
	}
	vx, _ := starlark.AsFloat(x)
	wx, _ := starlark.AsFloat(y)
	if wx == 0 {
		return nil, fmt.Errorf("ZeroDivisionError: float divmod()")
	}
	// CPython's float_divmod.
	mod := math.Mod(vx, wx)
	div := (vx - mod) / wx
	if mod != 0 {
		if (wx < 0) != (mod < 0) {
			mod += wx
			div -= 1
		}
	} else {
		mod = math.Copysign(0, wx)
	}
	var floordiv float64
	if div != 0 {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv++
		}
	} else {
		floordiv = math.Copysign(0, vx/wx)
	}
	return starlark.Tuple{starlark.Float(floordiv), starlark.Float(mod)}, nil
}

// pow(base, exp, mod=None), as Python 3's.
func pyPow(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var base, exp, mod starlark.Value = nil, nil, starlark.None
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "base", &base, "exp", &exp, "mod?", &mod); err != nil {
		return nil, err
	}
	x, okx := pyNumber(base)
	y, oky := pyNumber(exp)
	if !okx || !oky {
		return nil, fmt.Errorf("TypeError: unsupported operand type(s) for ** or pow(): '%s' and '%s'", pyTypeName(base), pyTypeName(exp))
	}
	xi, xInt := x.(starlark.Int)
	yi, yInt := y.(starlark.Int)
	if mod != starlark.None {
		m, okm := pyNumber(mod)
		mi, mInt := m.(starlark.Int)
		if !okm || !xInt || !yInt || !mInt {
			return nil, fmt.Errorf("TypeError: pow() 3rd argument not allowed unless all arguments are integers")
		}
		if mi.Sign() == 0 {
			return nil, fmt.Errorf("ValueError: pow() 3rd argument cannot be 0")
		}
		am := new(big.Int).Abs(mi.BigInt())
		if am.Cmp(big.NewInt(1)) == 0 {
			return starlark.MakeInt(0), nil
		}
		bx := new(big.Int).Mod(xi.BigInt(), am)
		r := new(big.Int).Exp(bx, yi.BigInt(), am)
		if r == nil {
			return nil, fmt.Errorf("ValueError: base is not invertible for the given modulus")
		}
		r.Mod(r, am)
		if mi.Sign() < 0 && r.Sign() != 0 {
			r.Add(r, mi.BigInt())
		}
		return starlark.MakeBigInt(r), nil
	}
	if xInt && yInt && yi.Sign() >= 0 {
		if err := powCheck(thread, xi, yi); err != nil {
			return nil, err
		}
		return starlark.MakeBigInt(new(big.Int).Exp(xi.BigInt(), yi.BigInt(), nil)), nil
	}
	fx, _ := starlark.AsFloat(x)
	fy, _ := starlark.AsFloat(y)
	if fx == 0 && fy < 0 {
		return nil, fmt.Errorf("ZeroDivisionError: 0.0 cannot be raised to a negative power")
	}
	if fx < 0 && fy != math.Trunc(fy) && !math.IsInf(fy, 0) {
		return nil, fmt.Errorf("ValueError: pow() of a negative number to a fractional power is complex, which Starlark doesn't support")
	}
	r := math.Pow(fx, fy)
	if math.IsInf(r, 0) && !math.IsInf(fx, 0) && !math.IsInf(fy, 0) {
		return nil, fmt.Errorf("OverflowError: (34, 'Result too large')")
	}
	return starlark.Float(r), nil
}
