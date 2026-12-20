package macro

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// pyTypeObj is what type(x) returns in a macro (#367): Python's type
// object, as far as a macro can see one. str(type("a")) is <class 'str'>,
// type("a").__name__ is 'str', and calling it makes a value, as the
// built-in of the same name does (type(x)("5")). The type built-ins (str,
// int, float, bool, list, tuple, dict, set and bytes) are type objects
// themselves, so type(1) == int, and type(1) in {int} and {int: 1}[type(1)]
// work anywhere, as in Python: a type object equals, and hashes as, any
// other of the same type. Through the comparisons rewritePython rewrites
// (type(x) == "dict", type(x) in ("int", "float")) it also equals
// Starlark's name of the type, so that a macro written for gottp, when
// type() returned that name, keeps working. Starlark's hash() takes only
// strings and bytes, so hash(int) fails, as hash(1) does.
type pyTypeObj struct {
	starName string // Starlark's name: "string", "dict", ...
	pyName   string // Python's: "str", "dict", ...
}

var (
	_ starlark.Value      = (*pyTypeObj)(nil)
	_ starlark.HasAttrs   = (*pyTypeObj)(nil)
	_ starlark.Comparable = (*pyTypeObj)(nil)
	_ starlark.Callable   = (*pyTypeObj)(nil)
)

func (t *pyTypeObj) String() string        { return "<class '" + t.pyName + "'>" }
func (t *pyTypeObj) Type() string          { return "type" }
func (t *pyTypeObj) Freeze()               {}
func (t *pyTypeObj) Truth() starlark.Bool  { return starlark.True }
func (t *pyTypeObj) Hash() (uint32, error) { return starlark.String(t.starName).Hash() }
func (t *pyTypeObj) Name() string          { return t.pyName }

func (t *pyTypeObj) Attr(name string) (starlark.Value, error) {
	if name == "__name__" {
		return starlark.String(t.pyName), nil
	}
	return nil, nil
}

func (t *pyTypeObj) AttrNames() []string { return []string{"__name__"} }

func (t *pyTypeObj) CompareSameType(op syntax.Token, y starlark.Value, _ int) (bool, error) {
	u := y.(*pyTypeObj)
	switch op {
	case syntax.EQL:
		return t.starName == u.starName, nil
	case syntax.NEQ:
		return t.starName != u.starName, nil
	}
	return false, fmt.Errorf("TypeError: '%s' not supported between instances of 'type' and 'type'", op)
}

// CallInternal makes a value of the type, with the built-in of its name.
func (t *pyTypeObj) CallInternal(thread *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if t.pyName == "NoneType" && len(args) == 0 && len(kwargs) == 0 {
		return starlark.None, nil
	}
	fn, ok := pyTypeCtors[t.pyName]
	if !ok {
		return nil, fmt.Errorf("TypeError: cannot create '%s' instances", t.pyName)
	}
	if err := ctorCheck(thread, t.pyName, args, len(kwargs)); err != nil {
		return nil, err
	}
	return starlark.Call(thread, fn, args, kwargs)
}

// pyTypeCtors are the built-ins a type object calls to make a value.
var pyTypeCtors = map[string]starlark.Value{
	"str":   pyStr,
	"int":   starlark.Universe["int"],
	"float": starlark.Universe["float"],
	"bool":  starlark.Universe["bool"],
	"list":  starlark.Universe["list"],
	"tuple": starlark.Universe["tuple"],
	"dict":  starlark.Universe["dict"],
	"set":   starlark.Universe["set"],
	"bytes": starlark.Universe["bytes"],
}

// pyTypes holds one pyTypeObj for each Starlark type name, so that the
// type objects of two values of one type are the same object.
var pyTypes sync.Map

// pyTypeOf returns v's type object.
func pyTypeOf(v starlark.Value) *pyTypeObj {
	starName := v.Type()
	if t, ok := pyTypes.Load(starName); ok {
		return t.(*pyTypeObj)
	}
	pyName := starName
	switch starName {
	case "string":
		pyName = "str"
	case "function":
	default:
		if _, ok := v.(*starlark.Builtin); !ok {
			pyName = pyTypeName(v)
		}
	}
	t, _ := pyTypes.LoadOrStore(starName, &pyTypeObj{starName: starName, pyName: pyName})
	return t.(*pyTypeObj)
}

// type(x), as Python's: x's type object (pyTypeObj).
func pyTypeBuiltin(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 || len(args) != 1 {
		return nil, fmt.Errorf("TypeError: type() takes 1 argument")
	}
	return pyTypeOf(args[0]), nil
}

// print(*args, sep=" ", end="\n"), as Python's: each argument's str(), as
// pyStrOf writes it (#367), to the thread's Print, as Starlark's print
// does (stderr when the thread has none). The Print writes a line, so
// output that doesn't end with end's line break still ends a line.
// file=None and flush are accepted; any other file is refused, since a
// macro has no file to write to.
func pyPrintBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	sep, end := " ", "\n"
	for _, kv := range kwargs {
		k, v := string(kv[0].(starlark.String)), kv[1]
		switch k {
		case "sep", "end":
			s := " "
			if k == "end" {
				s = "\n"
			}
			switch v := v.(type) {
			case starlark.String:
				s = string(v)
			case starlark.NoneType:
			default:
				return nil, fmt.Errorf("TypeError: %s must be None or a string, not %s", k, pyTypeName(v))
			}
			if k == "sep" {
				sep = s
			} else {
				end = s
			}
		case "flush":
		case "file":
			if v != starlark.None {
				return nil, fmt.Errorf("TypeError: print(file=...) is not supported in gottp's macros")
			}
		default:
			return nil, fmt.Errorf("TypeError: '%s' is an invalid keyword argument for print()", k)
		}
	}
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(pyStrOf(a))
	}
	b.WriteString(end)
	// Starlark's print writes the line: to the thread's Print, or stderr.
	msg := strings.TrimSuffix(b.String(), "\n")
	return starlark.Call(thread, starlark.Universe["print"], starlark.Tuple{starlark.String(msg)}, nil)
}

// pyIs is Python's x is y, as gottp approximates it (#364). None, True
// and False are singletons, as in Python. A list, dict, set, function or
// other mutable value is the same object only if it is: [1] is [1] is
// False, and x is x True. Starlark doesn't give strings, numbers, bytes
// and tuples an identity, so for them is means the same type and ==:
// "ab" is "a" + "b" is True where CPython (whose answer depends on
// interning and small-int caching) may say False.
func pyIs(x, y starlark.Value) bool {
	switch x := x.(type) {
	case starlark.NoneType:
		_, ok := y.(starlark.NoneType)
		return ok
	case starlark.Bool:
		b, ok := y.(starlark.Bool)
		return ok && x == b
	case starlark.String:
		s, ok := y.(starlark.String)
		return ok && x == s
	case starlark.Bytes:
		s, ok := y.(starlark.Bytes)
		return ok && x == s
	case starlark.Int:
		n, ok := y.(starlark.Int)
		if !ok {
			return false
		}
		eq, _ := starlark.Equal(x, n)
		return eq
	case starlark.Float:
		f, ok := y.(starlark.Float)
		return ok && math.Float64bits(float64(x)) == math.Float64bits(float64(f))
	case starlark.Tuple:
		t, ok := y.(starlark.Tuple)
		if !ok || len(t) != len(x) {
			return false
		}
		for i := range x {
			if !pyIs(x[i], t[i]) {
				return false
			}
		}
		return true
	case *pyTypeObj:
		t, ok := y.(*pyTypeObj)
		return ok && x.starName == t.starName
	}
	tx, ty := reflect.TypeOf(x), reflect.TypeOf(y)
	return tx == ty && tx.Comparable() && x == y
}

// x is y (pyIs), for the rewrite.
func pyIsBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyIsName)
	}
	return starlark.Bool(pyIs(args[0], args[1])), nil
}
