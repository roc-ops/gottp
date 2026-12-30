package macro

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Python's text of values, and its str semantics, for Starlark macros
// (#332, #341).
//
// Starlark writes values its own way: strings in double quotes ("a"),
// sets as set([1]), floats in %g form (1e+06), and it counts, indexes and
// slices a string by its UTF-8 bytes. Python TTP's macros are Python, so
// a macro that builds a key or a description with str() of a list, or
// takes s[:3] of a device's non-ASCII text, would give a different result
// silently. str, repr and len are predeclared with Python's behaviour, and
// the rewrite of a block's source (rewritePython) sends %, str.format,
// indexing, slicing, the string search methods and type comparisons to
// the helpers here, which do what Python does for a string and what
// Starlark does for any other value.

// pyRepr is Python's repr() of v; pyStrOf is Python's str().
func pyReprOf(v starlark.Value) string {
	var b strings.Builder
	writePyRepr(&b, v, nil)
	return b.String()
}

func pyStrOf(v starlark.Value) string {
	if s, ok := v.(starlark.String); ok {
		return string(s)
	}
	return pyReprOf(v)
}

// writePyRepr writes Python's repr of v; seen holds the lists, dicts and
// sets being written, so that one holding itself is written as Python
// writes it ([...], {...}).
func writePyRepr(b *strings.Builder, v starlark.Value, seen []starlark.Value) {
	for _, s := range seen {
		if s == v {
			switch v.(type) {
			case *starlark.List:
				b.WriteString("[...]")
			default:
				b.WriteString("{...}")
			}
			return
		}
	}
	switch x := v.(type) {
	case starlark.String:
		b.WriteString(call.Repr(string(x)))
	case starlark.Bytes:
		b.WriteString(pyBytesRepr(string(x)))
	case starlark.Float:
		b.WriteString(call.Repr(float64(x)))
	case starlark.Int, starlark.Bool, starlark.NoneType:
		b.WriteString(x.String())
	case *starlark.List:
		seen = append(seen, x)
		b.WriteByte('[')
		for i := 0; i < x.Len(); i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			writePyRepr(b, x.Index(i), seen)
		}
		b.WriteByte(']')
	case starlark.Tuple:
		b.WriteByte('(')
		for i, item := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			writePyRepr(b, item, seen)
		}
		if len(x) == 1 {
			b.WriteByte(',')
		}
		b.WriteByte(')')
	case *starlark.Set:
		if x.Len() == 0 {
			b.WriteString("set()")
			return
		}
		seen = append(seen, x)
		b.WriteByte('{')
		it := x.Iterate()
		defer it.Done()
		var item starlark.Value
		for i := 0; it.Next(&item); i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			writePyRepr(b, item, seen)
		}
		b.WriteByte('}')
	case starlark.IterableMapping:
		// A dict, or _ttp_ and its read-only dicts.
		seen = append(seen, x)
		b.WriteByte('{')
		for i, kv := range x.Items() {
			if i > 0 {
				b.WriteString(", ")
			}
			writePyRepr(b, kv[0], seen)
			b.WriteString(": ")
			writePyRepr(b, kv[1], seen)
		}
		b.WriteByte('}')
	default:
		b.WriteString(v.String())
	}
}

// pyStr, pyRepr and pyLen are str, repr and len. pyStr is what the str
// type object (pyTypeObj) calls.
var (
	pyStr  = starlark.NewBuiltin("str", pyStrBuiltin)
	pyRepr = starlark.NewBuiltin("repr", pyReprBuiltin)
	pyLen  = starlark.NewBuiltin("len", pyLenBuiltin)
)

// str(object=""), as Python's: Python's text of a value. Any other call
// is Starlark's str.
func pyStrBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) == 0 {
		switch len(args) {
		case 0:
			return starlark.String(""), nil
		case 1:
			if err := ctorCheck(thread, "str", args, 0); err != nil {
				return nil, err
			}
			return starlark.String(pyStrOf(args[0])), nil
		}
	}
	return starlark.Call(thread, starlark.Universe["str"], args, kwargs)
}

// repr(object), as Python's.
func pyReprBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if err := reprCheck(thread, "repr()", args[0]); err != nil {
			return nil, err
		}
		return starlark.String(pyReprOf(args[0])), nil
	}
	return starlark.Call(thread, starlark.Universe["repr"], args, kwargs)
}

// len(s), as Python's: a string's length in characters (code points),
// not bytes; any other value is Starlark's len.
func pyLenBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if s, ok := args[0].(starlark.String); ok {
			return starlark.MakeInt(utf8.RuneCountInString(string(s))), nil
		}
	}
	return starlark.Call(thread, starlark.Universe["len"], args, kwargs)
}

// isASCII reports whether s has only ASCII characters, where a byte is a
// character and Starlark's string operations are Python's.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Helpers the rewrite calls (rewritePython).
const (
	pyIndexName     = "__gottp_index__"
	pySliceName     = "__gottp_slice__"
	pyPercentName   = "__gottp_percent__"
	pyFormatName    = "__gottp_format__"
	pyStrMethodName = "__gottp_strmethod__"
	pyTypeEqName    = "__gottp_typeeq__"
	pyTypeInName    = "__gottp_typein__"
	pyIsName        = "__gottp_is__"
	pyPowName       = "__gottp_pow__"
	pySetName       = "__gottp_set__"
)

// pyHelpers are the predeclared helpers of rewritePython.
func pyHelpers() starlark.StringDict {
	h := starlark.StringDict{
		pyIndexName:     starlark.NewBuiltin(pyIndexName, pyIndexBuiltin),
		pySliceName:     starlark.NewBuiltin(pySliceName, pySliceBuiltin),
		pyPercentName:   starlark.NewBuiltin(pyPercentName, pyPercentBuiltin),
		pyFormatName:    starlark.NewBuiltin(pyFormatName, pyFormatBuiltin),
		pyStrMethodName: starlark.NewBuiltin(pyStrMethodName, pyStrMethodBuiltin),
		pyTypeEqName:    starlark.NewBuiltin(pyTypeEqName, pyTypeEqBuiltin),
		pyTypeInName:    starlark.NewBuiltin(pyTypeInName, pyTypeInBuiltin),
		pyIsName:        starlark.NewBuiltin(pyIsName, pyIsBuiltin),
		pyPowName:       starlark.NewBuiltin(pyPowName, pyPow),
		pySetName:       starlark.Universe["set"],
	}
	for k, v := range syntaxHelpers() {
		h[k] = v
	}
	for k, v := range boolHelpers() {
		h[k] = v
	}
	return h
}

// x[y]: a non-ASCII string's character y, else Starlark's x[y].
func pyIndexBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyIndexName)
	}
	x, y := args[0], args[1]
	switch x.(type) {
	case starlark.String, *starlark.List, starlark.Tuple:
		// A bool is an int index: [1, 2][True], "ab"[True] (#416).
		y, _ = boolNumber(y)
	}
	if s, ok := x.(starlark.String); ok && !isASCII(string(s)) {
		i, err := starlark.AsInt32(y)
		if err != nil {
			return nil, fmt.Errorf("TypeError: string indices must be integers, not '%s'", pyTypeName(y))
		}
		n := utf8.RuneCountInString(string(s))
		if i < 0 {
			i += n
		}
		if i < 0 || i >= n {
			return nil, fmt.Errorf("IndexError: string index out of range")
		}
		var c rune
		eachSliceRune(string(s), n, i, i+1, 1, func(r rune) { c = r })
		return starlark.String(string(c)), nil
	}
	switch c := x.(type) {
	case *starlark.Dict:
		// A key equal in Python: {1: "a"}[True] (#416).
		if v, found, err := pyDictGet(c, y); err == nil && found {
			return v, nil
		}
	}
	return starlarkIndex(x, y)
}

// starlarkIndex is Starlark's x[y] (its getIndex, with its messages,
// which IsKeyError reads).
func starlarkIndex(x, y starlark.Value) (starlark.Value, error) {
	switch x := x.(type) {
	case starlark.Mapping:
		z, found, err := x.Get(y)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("key %v not in %s", y, x.Type())
		}
		return z, nil
	case starlark.Indexable:
		n := x.Len()
		i, err := starlark.AsInt32(y)
		if err != nil {
			return nil, fmt.Errorf("%s index: %s", x.Type(), err)
		}
		origI := i
		if i < 0 {
			i += n
		}
		if i < 0 || i >= n {
			if n == 0 {
				return nil, fmt.Errorf("index %d out of range: empty %s", origI, x.Type())
			}
			return nil, fmt.Errorf("%s index %d out of range [%d:%d]", x.Type(), origI, -n, n-1)
		}
		return x.Index(i), nil
	}
	return nil, fmt.Errorf("unhandled index operation %s[%s]", x.Type(), y.Type())
}

// x[lo:hi:step], with None for a missing part: a non-ASCII string sliced
// by characters, else Starlark's slice.
func pySliceBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 4 {
		return nil, fmt.Errorf("%s: want 4 arguments", pySliceName)
	}
	x := args[0]
	if s, ok := x.(starlark.String); ok && !isASCII(string(s)) {
		return runeSlice(thread, string(s), args[1], args[2], args[3])
	}
	sliceable, ok := x.(starlark.Sliceable)
	if !ok {
		return nil, fmt.Errorf("invalid slice operand %s", x.Type())
	}
	start, end, step, err := sliceIndices(args[1], args[2], args[3], sliceable.Len())
	if err != nil {
		return nil, err
	}
	if err := sliceCheck(thread, x, start, end, step); err != nil {
		return nil, err
	}
	return sliceable.Slice(start, end, step), nil
}

// runeSlice is s[lo:hi:step] for a non-ASCII s, by characters (a bad
// byte is one, and becomes U+FFFD), as a new string. It is checked at
// its real size (#952 review r952e M4), and walks s rather than making
// a []rune of it (4 bytes a character, which was not counted).
func runeSlice(thread *starlark.Thread, s string, lo, hi, step starlark.Value) (starlark.Value, error) {
	n := utf8.RuneCountInString(s)
	start, end, st, err := sliceIndices(lo, hi, step, n)
	if err != nil {
		return nil, err
	}
	var size int
	eachSliceRune(s, n, start, end, st, func(r rune) { size += utf8.RuneLen(r) })
	if memOn(thread) {
		if err := memCheck(thread, int64(size), func() string { return "a slice of a str" }); err != nil {
			return nil, err
		}
	}
	var b strings.Builder
	b.Grow(size)
	eachSliceRune(s, n, start, end, st, func(r rune) { b.WriteRune(r) })
	return starlark.String(b.String()), nil
}

// eachSliceRune calls f with each character of s[start:end:step] (as
// Slice takes them; n is s's character count), in order. A bad byte is
// one character, utf8.RuneError, as []rune(s) has it.
func eachSliceRune(s string, n, start, end, step int, f func(rune)) {
	if step > 0 {
		i := 0
		for _, r := range s {
			if i >= end {
				return
			}
			if i >= start && (i-start)%step == 0 {
				f(r)
			}
			i++
		}
		return
	}
	i := n
	for j := len(s); j > 0; {
		r, w := utf8.DecodeLastRuneInString(s[:j])
		j -= w
		i--
		if i <= end {
			return
		}
		if i <= start && (start-i)%(-step) == 0 {
			f(r)
		}
	}
}

// sliceIndices are Python's (and Starlark's) slice indices of lo:hi:step
// over n items, as Slice takes them.
func sliceIndices(lo, hi, stepV starlark.Value, n int) (start, end, step int, err error) {
	// A bool is an int (#416).
	lo, _ = boolNumber(lo)
	hi, _ = boolNumber(hi)
	stepV, _ = boolNumber(stepV)
	step = 1
	if stepV != starlark.None {
		if step, err = starlark.AsInt32(stepV); err != nil {
			return 0, 0, 0, fmt.Errorf("invalid slice step: %s", err)
		}
		if step == 0 {
			return 0, 0, 0, fmt.Errorf("zero is not a valid slice step")
		}
	}
	index := func(v starlark.Value, dflt int, what string) (int, error) {
		if v == starlark.None {
			return dflt, nil
		}
		i, err := starlark.AsInt32(v)
		if err != nil {
			return 0, fmt.Errorf("invalid %s index: %s", what, err)
		}
		if i < 0 {
			i += n
		}
		return i, nil
	}
	if step > 0 {
		if start, err = index(lo, 0, "start"); err != nil {
			return
		}
		if end, err = index(hi, n, "end"); err != nil {
			return
		}
		start = max(0, min(start, n))
		end = max(0, min(end, n))
		if end < start {
			end = start
		}
		return start, end, step, nil
	}
	if start, err = index(lo, n-1, "start"); err != nil {
		return
	}
	if end, err = index(hi, -1, "end"); err != nil {
		return
	}
	if hi != starlark.None && end < 0 {
		end = -1
	}
	start = min(start, n-1)
	if start < -1 {
		start = -1
	}
	if end > start {
		end = start
	}
	return start, end, step, nil
}

// pyStrMethods are the string methods that take or give an offset into
// the string, which Python counts in characters.
var pyStrMethods = map[string]bool{
	"find": true, "rfind": true, "index": true, "rindex": true,
	"count": true, "startswith": true, "endswith": true,
}

// x.name(*args): for a non-ASCII string, Starlark's method with its
// offsets counted in characters; for any other value, x's own method.
func pyStrMethodBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyStrMethodName)
	}
	x, nameV, rest := args[0], args[1], args[2:]
	name, _ := starlark.AsString(nameV)
	if seq, ok := x.(starlark.Indexable); ok && len(kwargs) == 0 && len(rest) >= 1 {
		if _, isList := x.(*starlark.List); isList || x.Type() == "tuple" {
			// A list's or tuple's index and count, with Python's ==, in
			// which True is 1 (#416).
			switch {
			case name == "count" && len(rest) == 1:
				return seqCount(seq, rest[0])
			case name == "index" && len(rest) <= 3:
				return seqIndex(seq, PyTypeName(x), rest)
			}
		}
	}
	if memMethods[name] {
		if err := memMethodCheck(thread, x, name, rest, len(kwargs)); err != nil {
			return nil, err
		}
	}
	method, err := getattr(x, name)
	if err != nil {
		return nil, err
	}
	if !pyStrMethods[name] {
		// A method memMethods names, which takes no offsets.
		r, err := starlark.Call(thread, method, rest, kwargs)
		return memResult(thread, x, name, r), err
	}
	s, ok := x.(starlark.String)
	if !ok || isASCII(string(s)) || len(kwargs) > 0 {
		return starlark.Call(thread, method, rest, kwargs)
	}
	// Character offsets: the start and end arguments become byte offsets,
	// and a found offset a character one.
	str := string(s)
	runes := []rune(str)
	byteAt := func(i int) int { return len(string(runes[:i])) }
	conv := make(starlark.Tuple, len(rest))
	copy(conv, rest)
	for i := 1; i < len(conv) && i <= 2; i++ {
		if conv[i] == starlark.None {
			continue
		}
		n, err := starlark.AsInt32(conv[i])
		if err != nil {
			return starlark.Call(thread, method, rest, kwargs)
		}
		if n < 0 {
			n += len(runes)
		}
		conv[i] = starlark.MakeInt(byteAt(max(0, min(n, len(runes)))))
	}
	res, err := starlark.Call(thread, method, conv, nil)
	if err != nil {
		return nil, err
	}
	switch name {
	case "find", "rfind", "index", "rindex":
		if n, ok := res.(starlark.Int); ok {
			if b, ok := n.Int64(); ok && b >= 0 {
				return starlark.MakeInt(utf8.RuneCountInString(str[:b])), nil
			}
		}
	}
	return res, nil
}

// pyTypeEqBuiltin is a == b where a or b may be a type built-in (str,
// int, ...) or what type() returns (pyTypeObj): type(x) == str is True
// for a string, as in Python, and so is type(x) == "string", Starlark's
// name of the type, which macros written for gottp compare with. Without
// either it is Starlark's ==.
func pyTypeEqBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyTypeEqName)
	}
	eq, err := typeEqual(args[0], args[1])
	return starlark.Bool(eq), err
}

func typeEqual(a, b starlark.Value) (bool, error) {
	na, aType := typeObjName(a)
	nb, bType := typeObjName(b)
	switch {
	case aType && bType:
		return na == nb, nil
	case aType:
		if s, ok := b.(starlark.String); ok {
			return string(s) == na, nil
		}
	case bType:
		if s, ok := a.(starlark.String); ok {
			return string(s) == nb, nil
		}
	}
	return starlark.Equal(a, b)
}

// typeObjName returns Starlark's name of the type v stands for, a type
// built-in (str) or a type object (type(x)), and whether it is one.
func typeObjName(v starlark.Value) (string, bool) {
	if t, ok := v.(*pyTypeObj); ok {
		return t.starName, true
	}
	name, ok := pyTypeNames[v]
	return name, ok
}

// pyTypeInBuiltin is a in b, with typeEqual for the items of a tuple or
// list b: type(x) in (str, bytes) and type(x) in ("dict", "list"). For a
// type object a and any other b (a set or dict), a or Starlark's name of
// its type is in b.
func pyTypeInBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyTypeInName)
	}
	a, b := args[0], args[1]
	var items []starlark.Value
	switch x := b.(type) {
	case starlark.Tuple:
		items = x
	case *starlark.List:
		for i := 0; i < x.Len(); i++ {
			items = append(items, x.Index(i))
		}
	default:
		in, err := starlark.Binary(syntax.IN, a, b)
		if t, ok := a.(*pyTypeObj); ok && err == nil && in == starlark.False {
			return starlark.Binary(syntax.IN, starlark.String(t.starName), b)
		}
		return in, err
	}
	for _, item := range items {
		eq, err := typeEqual(a, item)
		if err != nil {
			return nil, err
		}
		if eq {
			return starlark.True, nil
		}
	}
	return starlark.False, nil
}

// pyKeyError is Python's KeyError for key k, which IsKeyError knows.
func pyKeyError(k starlark.Value) error {
	return fmt.Errorf("%w: %s", errKeyError, pyReprOf(k))
}

// pyExcError is the Python exception of a pymethod error, as gottp's
// macro errors write one ("ValueError: ..."); a KeyError is errKeyError.
func pyExcError(err error) error {
	var pe *pymethod.Error
	if errors.As(err, &pe) && pe.Type == "KeyError" {
		return fmt.Errorf("%w: %s", errKeyError, pe.Msg)
	}
	return err
}

// x % y: Python's printf-style formatting for a string x; Starlark's %
// (a number's remainder) for anything else.
func pyPercentBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyPercentName)
	}
	s, ok := args[0].(starlark.String)
	if !ok {
		return starlark.Binary(syntax.PERCENT, args[0], args[1])
	}
	if memOn(thread) {
		if err := formatCheck(thread, "% formatting", string(s), '%', args[1]); err != nil {
			return nil, err
		}
	}
	out, err := pyPercent(string(s), args[1])
	if err != nil {
		return nil, err
	}
	return starlark.String(out), nil
}

// pyPercent is Python's format % args.
func pyPercent(format string, args starlark.Value) (string, error) {
	var list starlark.Tuple
	mapping, _ := args.(starlark.Mapping)
	tuple, isTuple := args.(starlark.Tuple)
	if isTuple {
		list = tuple
	}
	single := true
	next := 0
	nextArg := func() (starlark.Value, error) {
		if !isTuple {
			if !single {
				return nil, fmt.Errorf("TypeError: not enough arguments for format string")
			}
			single = false
			return args, nil
		}
		if next >= len(list) {
			return nil, fmt.Errorf("TypeError: not enough arguments for format string")
		}
		next++
		return list[next-1], nil
	}
	var b strings.Builder
	usedKey := false
	for i := 0; i < len(format); {
		c := format[i]
		if c != '%' {
			j := strings.IndexByte(format[i:], '%')
			if j < 0 {
				j = len(format) - i
			}
			b.WriteString(format[i : i+j])
			i += j
			continue
		}
		i++
		if i >= len(format) {
			return "", fmt.Errorf("ValueError: incomplete format")
		}
		var arg starlark.Value
		if format[i] == '(' {
			if mapping == nil {
				return "", fmt.Errorf("TypeError: format requires a mapping")
			}
			depth, j := 1, i+1
			for j < len(format) && depth > 0 {
				switch format[j] {
				case '(':
					depth++
				case ')':
					depth--
				}
				j++
			}
			if depth > 0 {
				return "", fmt.Errorf("ValueError: incomplete format key")
			}
			key := starlark.String(format[i+1 : j-1])
			v, found, err := mapping.Get(key)
			if err != nil {
				return "", err
			}
			if !found {
				return "", pyKeyError(key)
			}
			arg = v
			usedKey = true
			i = j
		}
		flags := ""
		for i < len(format) && strings.IndexByte("-+ #0", format[i]) >= 0 {
			flags += format[i : i+1]
			i++
		}
		readNum := func(what string) (string, error) {
			if i < len(format) && format[i] == '*' {
				return "", fmt.Errorf("gottp: a * %s in %%-formatting is not supported", what)
			}
			j := i
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				i++
			}
			return format[j:i], nil
		}
		width, err := readNum("width")
		if err != nil {
			return "", err
		}
		prec, hasPrec := "", false
		if i < len(format) && format[i] == '.' {
			hasPrec = true
			i++
			if prec, err = readNum("precision"); err != nil {
				return "", err
			}
			if prec == "" {
				prec = "0"
			}
		}
		for i < len(format) && (format[i] == 'h' || format[i] == 'l' || format[i] == 'L') {
			i++
		}
		if i >= len(format) {
			return "", fmt.Errorf("ValueError: incomplete format")
		}
		conv, size := utf8.DecodeRuneInString(format[i:])
		i += size
		if conv == '%' {
			b.WriteByte('%')
			continue
		}
		if arg == nil {
			if arg, err = nextArg(); err != nil {
				return "", err
			}
		}
		s, err := percentOne(conv, flags, width, prec, hasPrec, arg)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	if usedKey || mapping != nil {
		return b.String(), nil
	}
	if _, isList := args.(*starlark.List); isList {
		// A list has __getitem__: Python doesn't check it is used up.
		return b.String(), nil
	}
	if (isTuple && next < len(list)) || (!isTuple && single) {
		return "", fmt.Errorf("TypeError: not all arguments converted during string formatting")
	}
	return b.String(), nil
}

// maxFormatWidth bounds a width or precision, as Python's does (it
// raises MemoryError or OverflowError for a huge one).
const maxFormatWidth = 1 << 20

// percentOne formats arg for one % conversion.
func percentOne(conv rune, flags, width, prec string, hasPrec bool, arg starlark.Value) (string, error) {
	w := 0
	for _, n := range []string{width, prec} {
		if n == "" {
			continue
		}
		if v, err := strconv.Atoi(n); err != nil || v > maxFormatWidth {
			return "", fmt.Errorf("OverflowError: a %%-format width or precision of %s is too big for gottp", n)
		}
	}
	if width != "" {
		w, _ = strconv.Atoi(width)
	}
	pad := func(s string, numeric bool) string {
		n := utf8.RuneCountInString(s)
		if n >= w {
			return s
		}
		if strings.Contains(flags, "-") {
			return s + strings.Repeat(" ", w-n)
		}
		if numeric && strings.Contains(flags, "0") {
			sign := ""
			if s != "" && (s[0] == '-' || s[0] == '+' || s[0] == ' ') {
				sign, s = s[:1], s[1:]
			}
			if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "0o") {
				sign, s = sign+s[:2], s[2:]
			}
			return sign + strings.Repeat("0", w-n) + s
		}
		return strings.Repeat(" ", w-n) + s
	}
	sign := func(s string, neg bool) string {
		if neg {
			return s
		}
		switch {
		case strings.Contains(flags, "+"):
			return "+" + s
		case strings.Contains(flags, " "):
			return " " + s
		}
		return s
	}
	intOf := func() (*big.Int, bool) {
		switch x := arg.(type) {
		case starlark.Int:
			return x.BigInt(), true
		case starlark.Bool:
			if x {
				return big.NewInt(1), true
			}
			return big.NewInt(0), true
		}
		return nil, false
	}
	switch conv {
	case 's', 'r', 'a':
		var s string
		switch conv {
		case 's':
			s = pyStrOf(arg)
		case 'r':
			s = pyReprOf(arg)
		default:
			s = asciiOf(pyReprOf(arg))
		}
		if hasPrec {
			p, _ := strconv.Atoi(prec)
			if r := []rune(s); len(r) > p {
				s = string(r[:p])
			}
		}
		return pad(s, false), nil
	case 'd', 'i', 'u':
		n, ok := intOf()
		if !ok {
			f, isFloat := arg.(starlark.Float)
			if !isFloat {
				return "", fmt.Errorf("TypeError: %%%c format: a real number is required, not %s", conv, pyTypeName(arg))
			}
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				return "", fmt.Errorf("ValueError: cannot convert float %s to integer", call.Repr(float64(f)))
			}
			n, _ = new(big.Float).SetFloat64(math.Trunc(float64(f))).Int(nil)
		}
		s := new(big.Int).Abs(n).String()
		if hasPrec {
			p, _ := strconv.Atoi(prec)
			if len(s) < p {
				s = strings.Repeat("0", p-len(s)) + s
			}
		}
		if n.Sign() < 0 {
			s = "-" + s
		}
		return pad(sign(s, n.Sign() < 0), true), nil
	case 'x', 'X', 'o':
		n, ok := intOf()
		if !ok {
			return "", fmt.Errorf("TypeError: %%%c format: an integer is required, not %s", conv, pyTypeName(arg))
		}
		base := 16
		if conv == 'o' {
			base = 8
		}
		s := new(big.Int).Abs(n).Text(base)
		if conv == 'X' {
			s = strings.ToUpper(s)
		}
		if hasPrec {
			p, _ := strconv.Atoi(prec)
			if len(s) < p {
				s = strings.Repeat("0", p-len(s)) + s
			}
		}
		if strings.Contains(flags, "#") {
			s = map[rune]string{'x': "0x", 'X': "0X", 'o': "0o"}[conv] + s
		}
		if n.Sign() < 0 {
			s = "-" + s
		}
		return pad(sign(s, n.Sign() < 0), true), nil
	case 'f', 'F', 'e', 'E', 'g', 'G':
		var f float64
		switch x := arg.(type) {
		case starlark.Float:
			f = float64(x)
		case starlark.Int, starlark.Bool:
			n, _ := intOf()
			f, _ = new(big.Float).SetInt(n).Float64()
		default:
			return "", fmt.Errorf("TypeError: must be real number, not %s", pyTypeName(arg))
		}
		spec := ""
		if strings.Contains(flags, "#") {
			spec += "#"
		}
		p := "6"
		if hasPrec {
			p = prec
		}
		s, err := pymethod.Format(f, spec+"."+p+string(conv))
		if err != nil {
			return "", err
		}
		return pad(sign(s, strings.HasPrefix(s, "-")), !math.IsInf(f, 0) && !math.IsNaN(f)), nil
	case 'c':
		switch x := arg.(type) {
		case starlark.String:
			if utf8.RuneCountInString(string(x)) != 1 {
				return "", fmt.Errorf("TypeError: %%c requires an int or a unicode character, not a string of length %d", utf8.RuneCountInString(string(x)))
			}
			return pad(string(x), false), nil
		case starlark.Int, starlark.Bool:
			n, _ := intOf()
			if !n.IsInt64() || n.Int64() < 0 || n.Int64() > 0x10ffff {
				return "", fmt.Errorf("OverflowError: %%c arg not in range(0x110000)")
			}
			return pad(string(rune(n.Int64())), false), nil
		}
		return "", fmt.Errorf("TypeError: %%c requires an int or a unicode character, not %s", pyTypeName(arg))
	}
	return "", fmt.Errorf("ValueError: unsupported format character '%c' (0x%x)", conv, conv)
}

// asciiOf escapes the non-ASCII characters of a repr, as ascii() does.
func asciiOf(s string) string {
	if isASCII(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	return b.String()
}

// x.format(*args, **kwargs): Python's str.format for a string x, else
// x's own format method.
func pyFormatBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("%s: want 1 argument", pyFormatName)
	}
	s, ok := args[0].(starlark.String)
	if !ok {
		method, err := getattr(args[0], "format")
		if err != nil {
			return nil, err
		}
		return starlark.Call(thread, method, args[1:], kwargs)
	}
	if memOn(thread) {
		vals := append(starlark.Tuple(nil), args[1:]...)
		for _, kv := range kwargs {
			vals = append(vals, kv[1])
		}
		if err := formatCheck(thread, "str.format", string(s), '{', vals...); err != nil {
			return nil, err
		}
	}
	f := &pyFormatter{thread: thread, pos: args[1:], kw: make(map[string]starlark.Value, len(kwargs))}
	for _, kv := range kwargs {
		k, _ := starlark.AsString(kv[0])
		f.kw[k] = kv[1]
	}
	out, err := f.format(string(s), 2)
	if err != nil {
		return nil, err
	}
	return starlark.String(out), nil
}

// pyFormatter is str.format's state.
type pyFormatter struct {
	thread         *starlark.Thread
	pos            starlark.Tuple
	kw             map[string]starlark.Value
	auto           int
	manual, autoed bool
}

func (f *pyFormatter) format(s string, depth int) (string, error) {
	if depth == 0 {
		return "", fmt.Errorf("ValueError: Max string recursion exceeded")
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '{' && i+1 < len(s) && s[i+1] == '{':
			b.WriteByte('{')
			i += 2
		case c == '}' && i+1 < len(s) && s[i+1] == '}':
			b.WriteByte('}')
			i += 2
		case c == '}':
			return "", fmt.Errorf("ValueError: Single '}' encountered in format string")
		case c == '{':
			end, err := formatFieldEnd(s, i)
			if err != nil {
				return "", err
			}
			out, err := f.field(s[i+1:end], depth)
			if err != nil {
				return "", err
			}
			b.WriteString(out)
			i = end + 1
		default:
			j := strings.IndexAny(s[i:], "{}")
			if j < 0 {
				j = len(s) - i
			}
			b.WriteString(s[i : i+j])
			i += j
		}
	}
	return b.String(), nil
}

// formatFieldEnd is the index of the "}" closing the field at i.
func formatFieldEnd(s string, i int) (int, error) {
	depth := 0
	inBracket := false
	for j := i; j < len(s); j++ {
		switch {
		case inBracket:
			if s[j] == ']' {
				inBracket = false
			}
		case s[j] == '[':
			inBracket = true
		case s[j] == '{':
			depth++
		case s[j] == '}':
			depth--
			if depth == 0 {
				return j, nil
			}
		}
	}
	return 0, fmt.Errorf("ValueError: expected '}' before end of string")
}

// field renders one replacement field's text: name!conv:spec.
func (f *pyFormatter) field(text string, depth int) (string, error) {
	name, spec := text, ""
	// The name ends at the first ! or : outside brackets.
	inBracket := false
	cut := -1
	for j := 0; j < len(text); j++ {
		switch c := text[j]; {
		case inBracket:
			if c == ']' {
				inBracket = false
			}
		case c == '[':
			inBracket = true
		case c == '!' || c == ':':
			cut = j
		}
		if cut >= 0 {
			break
		}
	}
	conv := byte(0)
	if cut >= 0 {
		name = text[:cut]
		rest := text[cut:]
		if rest[0] == '!' {
			if len(rest) < 2 {
				return "", fmt.Errorf("ValueError: end of string while looking for conversion specifier")
			}
			conv = rest[1]
			rest = rest[2:]
			if rest != "" && rest[0] != ':' {
				return "", fmt.Errorf("ValueError: expected ':' after conversion specifier")
			}
		}
		if rest != "" {
			spec = rest[1:]
		}
	}
	v, err := f.lookup(name)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(spec, "{}") {
		if spec, err = f.format(spec, depth-1); err != nil {
			return "", err
		}
	}
	switch conv {
	case 0:
	case 's':
		v = starlark.String(pyStrOf(v))
	case 'r':
		v = starlark.String(pyReprOf(v))
	case 'a':
		v = starlark.String(asciiOf(pyReprOf(v)))
	default:
		return "", fmt.Errorf("ValueError: Unknown conversion specifier %c", conv)
	}
	if w := specWidth(spec); w >= memSmall {
		// "{:>800000000}" pads its field to that size (#929).
		if err := memCheck(f.thread, sat(w+reprSize(v, 1<<62), 2), func() string { return fmt.Sprintf("str.format width or precision of %d", w) }); err != nil {
			return "", err
		}
	}
	return formatSpec(v, spec)
}

// lookup resolves a field name: an argument (automatic, numbered or
// named) followed by .attr and [key] parts.
func (f *pyFormatter) lookup(name string) (starlark.Value, error) {
	end := strings.IndexAny(name, ".[")
	if end < 0 {
		end = len(name)
	}
	first, rest := name[:end], name[end:]
	var v starlark.Value
	switch {
	case first == "":
		if f.manual {
			return nil, fmt.Errorf("ValueError: cannot switch from manual field specification to automatic field numbering")
		}
		f.autoed = true
		if f.auto >= len(f.pos) {
			return nil, fmt.Errorf("IndexError: Replacement index %d out of range for positional args tuple", f.auto)
		}
		v = f.pos[f.auto]
		f.auto++
	case first[0] >= '0' && first[0] <= '9':
		if f.autoed {
			return nil, fmt.Errorf("ValueError: cannot switch from automatic field numbering to manual field specification")
		}
		f.manual = true
		n, err := strconv.Atoi(first)
		if err != nil {
			return nil, pyKeyError(starlark.String(first))
		}
		if n >= len(f.pos) {
			return nil, fmt.Errorf("IndexError: Replacement index %d out of range for positional args tuple", n)
		}
		v = f.pos[n]
	default:
		x, ok := f.kw[first]
		if !ok {
			return nil, pyKeyError(starlark.String(first))
		}
		v = x
	}
	for rest != "" {
		switch rest[0] {
		case '.':
			j := strings.IndexAny(rest[1:], ".[")
			if j < 0 {
				j = len(rest) - 1
			}
			attr := rest[1 : 1+j]
			rest = rest[1+j:]
			x, err := getattr(v, attr)
			if err != nil {
				return nil, fmt.Errorf("AttributeError: '%s' object has no attribute '%s'", pyTypeName(v), attr)
			}
			v = x
		case '[':
			j := strings.IndexByte(rest, ']')
			if j < 0 {
				return nil, fmt.Errorf("ValueError: Missing ']' in format string")
			}
			key := rest[1:j]
			rest = rest[j+1:]
			var k starlark.Value = starlark.String(key)
			if n, err := strconv.Atoi(key); err == nil && key != "" && key[0] >= '0' && key[0] <= '9' {
				k = starlark.MakeInt(n)
			}
			x, err := pyIndexBuiltin(nil, nil, starlark.Tuple{v, k}, nil)
			if err != nil {
				if _, isMap := v.(starlark.Mapping); isMap {
					return nil, pyKeyError(k)
				}
				return nil, err
			}
			v = x
		default:
			return nil, fmt.Errorf("ValueError: Only '.' or '[' may follow ']' in format field specifier")
		}
	}
	return v, nil
}

// formatSpec is Python's format(v, spec).
func formatSpec(v starlark.Value, spec string) (string, error) {
	var goV interface{}
	switch x := v.(type) {
	case starlark.String:
		goV = string(x)
	case starlark.Int:
		goV = x.BigInt()
	case starlark.Float:
		goV = float64(x)
	case starlark.Bool:
		goV = bool(x)
	case starlark.NoneType:
		goV = nil
	default:
		if spec == "" {
			return pyStrOf(v), nil
		}
		return "", fmt.Errorf("TypeError: unsupported format string passed to %s.__format__", pyTypeName(v))
	}
	s, err := pymethod.Format(goV, spec)
	if err != nil {
		return "", pyExcError(err)
	}
	return s, nil
}

// getattr is Starlark's x.name.
func getattr(x starlark.Value, name string) (starlark.Value, error) {
	if h, ok := x.(starlark.HasAttrs); ok {
		v, err := h.Attr(name)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%s has no .%s field or method", x.Type(), name)
}

// seqCount is a list's or tuple's count(v): the items equal to v in
// Python.
func seqCount(seq starlark.Indexable, v starlark.Value) (starlark.Value, error) {
	n := 0
	for i := 0; i < seq.Len(); i++ {
		eq, err := pyEqual(seq.Index(i), v, maxCompareDepth)
		if err != nil {
			return nil, err
		}
		if eq {
			n++
		}
	}
	return starlark.MakeInt(n), nil
}

// seqIndex is a list's or tuple's index(v, start, end): the first item
// equal to v in Python, between start and end (clamped, negative ones
// from the end, as Python reads them).
func seqIndex(seq starlark.Indexable, typ string, args starlark.Tuple) (starlark.Value, error) {
	n := seq.Len()
	bound := func(i int, def int) (int, error) {
		if i >= len(args) || args[i] == starlark.None {
			return def, nil
		}
		k, _ := boolNumber(args[i])
		v, err := starlark.AsInt32(k)
		if err != nil {
			return 0, fmt.Errorf("TypeError: slice indices must be integers or have an __index__ method")
		}
		if v < 0 {
			v += n
		}
		return max(0, min(v, n)), nil
	}
	start, err := bound(1, 0)
	if err != nil {
		return nil, err
	}
	end, err := bound(2, n)
	if err != nil {
		return nil, err
	}
	for i := start; i < end; i++ {
		eq, err := pyEqual(seq.Index(i), args[0], maxCompareDepth)
		if err != nil {
			return nil, err
		}
		if eq {
			return starlark.MakeInt(i), nil
		}
	}
	if typ == "tuple" {
		return nil, fmt.Errorf("ValueError: tuple.index(x): x not in tuple")
	}
	return nil, fmt.Errorf("ValueError: %s is not in list", pyReprOf(args[0]))
}
