package macro

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// #146: a missing macro is told apart by ErrMacroNotFound, not by text.
func TestStarlarkEngine_NotFoundIsTyped(t *testing.T) {
	e := NewStarlarkEngine()
	if err := e.RegisterMacroSource("def m(data):\n    return data['route not found']\n"); err != nil {
		t.Fatal(err)
	}
	_, err := e.ExecuteMacro("nope", map[string]interface{}{}, nil)
	if !errors.Is(err, ErrMacroNotFound) {
		t.Errorf("missing macro: got %v, want ErrMacroNotFound", err)
	}
	_, err = e.ExecuteMacro("m", map[string]interface{}{}, nil)
	if err == nil || errors.Is(err, ErrMacroNotFound) || !IsKeyError(err) {
		t.Errorf("KeyError: got %v, want a KeyError that is not ErrMacroNotFound", err)
	}
}

// A name the block uses but doesn't define raises NameError when used; the
// block's other functions load and run, as in Python.
func TestStarlarkEngine_UndefinedNameIsNameError(t *testing.T) {
	e := NewStarlarkEngine()
	src := "def bad(data):\n    return helper_missing(data)\ndef attr(data):\n    return helper_missing.x\n" +
		"def truth(data):\n    if helper_missing:\n        return 1\n    return 0\n" +
		"def eq(data):\n    return helper_missing == 1\n" +
		"def str_(data):\n    return str(helper_missing)\n" +
		"def assign(data):\n    y = helper_missing\n    return data\n" +
		"def length(data):\n    return len(helper_missing)\n" +
		"def unexecuted(data):\n    if False:\n        return helper_missing\n    return data\n" +
		"def good(data):\n    return data + '!'\n"
	if err := e.RegisterMacroSource(src); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ExecuteMacro("good", "a", nil); err != nil || got != "a!" {
		t.Errorf("good: got %v, %v", got, err)
	}
	if got, err := e.ExecuteMacro("unexecuted", "a", nil); err != nil || got != "a" {
		t.Errorf("unexecuted: got %v, %v", got, err)
	}
	for _, name := range []string{"bad", "attr", "truth", "eq", "str_", "assign", "length"} {
		_, err := e.ExecuteMacro(name, "a", nil)
		if err == nil || !strings.Contains(err.Error(), "NameError: name 'helper_missing' is not defined") || IsKeyError(err) {
			t.Errorf("%s: got %v, want NameError", name, err)
		}
	}
	if raised, err := CheckStarlarkSource(src); err != nil || raised {
		t.Errorf("CheckStarlarkSource: got %v, %v; want no error", raised, err)
	}
}

// A name a block's top-level code evaluates but nothing defines raises
// NameError, which fails Python TTP's template load; so does a default
// argument, which is evaluated when the def runs.
func TestCheckStarlarkSource_TopLevelNameError(t *testing.T) {
	for _, src := range []string{
		"x = some_undefined\n",
		"def m(data, x=some_undefined):\n    return data\n",
		"y = some_undefined\nsome_undefined = 1\n",
	} {
		raised, err := CheckStarlarkSource(src)
		if !raised || err == nil || !strings.Contains(err.Error(), "NameError: name 'some_undefined' is not defined") {
			t.Errorf("%q: got %v, %v; want a raised NameError", src, raised, err)
		}
	}
	// Another resolve error still fails the compile.
	if raised, err := CheckStarlarkSource("def m(data):\n    return missing\nbreak\n"); raised || err == nil || !strings.Contains(err.Error(), "break") {
		t.Errorf("break outside loop: got %v, %v; want a compile error", raised, err)
	}
}

// A name only another block defines is undefined in this one, as each of
// Python TTP's blocks is exec'd with its own globals.
func TestStarlarkEngine_OtherBlocksNameIsNameError(t *testing.T) {
	e := NewStarlarkEngine()
	if err := e.RegisterMacroSource("def m(data):\n    return helper(data)\n"); err != nil {
		t.Fatal(err)
	}
	if err := e.RegisterMacroSource("def helper(data):\n    return data\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecuteMacro("m", "a", nil); err == nil || !strings.Contains(err.Error(), "NameError: name 'helper' is not defined") {
		t.Errorf("got %v, want NameError", err)
	}
}

func TestCheckStarlarkSource(t *testing.T) {
	if raised, err := CheckStarlarkSource("def m(data)\n    return data\n"); err == nil || raised {
		t.Errorf("syntax error: got %v, %v; want a compile error", raised, err)
	}
	if raised, err := CheckStarlarkSource("x = {}['a']\n"); err == nil || !raised {
		t.Errorf("top-level raise: got %v, %v; want raised", raised, err)
	}
}

func TestIsKeyError(t *testing.T) {
	e := NewStarlarkEngine()
	src := "def pop(data):\n    return {}.pop('x')\ndef idx(data):\n    return [][1]\ndef nested(data):\n    return pop(data)\n" +
		"def getitem(data):\n    return {}['x']\ndef popitem(data):\n    return {}.popitem()\n" +
		"def setremove(data):\n    return set().remove(1)\ndef setpop(data):\n    return set().pop()\n" +
		"def pct(data):\n    return '%(k)s' % {}\ndef format(data):\n    return '{k}'.format()\n" +
		"def listremove(data):\n    return [].remove(1)\ndef index(data):\n    return 'a'.index('b')\n"
	if err := e.RegisterMacroSource(src); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"pop": true, "nested": true, "getitem": true, "popitem": true, "setremove": true,
		"setpop": true, "pct": true, "format": true,
		// Python's ValueError and IndexError.
		"idx": false, "listremove": false, "index": false,
	} {
		_, err := e.ExecuteMacro(name, "a", nil)
		if got := IsKeyError(err); got != want {
			t.Errorf("%s: IsKeyError(%v) = %v, want %v", name, err, got, want)
		}
	}
}

// A tuple is a list in Go, as in TTP's JSON results.
func TestStarlarkToGo_Tuple(t *testing.T) {
	e := NewStarlarkEngine()
	got, _ := e.StarlarkToGo(starlark.Tuple{starlark.String("a"), starlark.Tuple{starlark.MakeInt(1)}})
	list, ok := got.([]interface{})
	if !ok || len(list) != 2 || list[0] != "a" {
		t.Fatalf("got %#v, want a list", got)
	}
	if inner, ok := list[1].([]interface{}); !ok || len(inner) != 1 || inner[0] != int64(1) {
		t.Errorf("inner: got %#v, want [1]", list[1])
	}
}

// A later block's name replaces an earlier one's, as TTP's macro.update.
func TestStarlarkEngine_LaterBlockWins(t *testing.T) {
	e := NewStarlarkEngine()
	_ = e.RegisterMacroSource("def m(data):\n    return 'first'\n")
	_ = e.RegisterMacroSource("def m(data):\n    return 'second'\n")
	if got, err := e.ExecuteMacro("m", "", nil); err != nil || got != "second" {
		t.Errorf("got %v, %v; want second", got, err)
	}
}

func TestJavaScriptEngine_NotFoundIsTyped(t *testing.T) {
	e := NewJavaScriptEngine()
	if err := e.RegisterMacroSource("function m(data) { return data; }"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecuteMacro("nope", "a", nil); !errors.Is(err, ErrMacroNotFound) {
		t.Errorf("got %v, want ErrMacroNotFound", err)
	}
}

// A name bound to a value that isn't a function is Python's TypeError, as
// Python TTP calls whatever the name holds; only a name nothing defines is
// skipped as not found.
func TestEngines_NotCallableIsTypeError(t *testing.T) {
	js := NewJavaScriptEngine()
	if err := js.RegisterMacroSource("var m = 5; var s = 'x';"); err != nil {
		t.Fatal(err)
	}
	st := NewStarlarkEngine()
	if err := st.RegisterMacroSource("m = 5\ns = 'x'\n"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		engine interface {
			ExecuteMacro(string, interface{}, map[string]interface{}) (interface{}, error)
		}
		name, want string
	}{
		{js, "m", "TypeError: 'number' object is not callable"},
		{js, "s", "TypeError: 'string' object is not callable"},
		{st, "m", "TypeError: 'int' object is not callable"},
		{st, "s", "TypeError: 'string' object is not callable"},
	} {
		_, err := c.engine.ExecuteMacro(c.name, "a", nil)
		if err == nil || errors.Is(err, ErrMacroNotFound) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%T %s: got %v, want %q", c.engine, c.name, err, c.want)
		}
	}
	if _, err := js.ExecuteMacro("nope", "a", nil); !errors.Is(err, ErrMacroNotFound) {
		t.Errorf("js nope: got %v, want ErrMacroNotFound", err)
	}
}

// errKeyError, a ported method's KeyError, is a KeyError.
func TestIsKeyError_ErrKeyError(t *testing.T) {
	if !IsKeyError(fmt.Errorf("failed to call macro function m: %w", errKeyError)) {
		t.Error("IsKeyError(errKeyError) = false")
	}
}

// TestCheckStarlarkSource_TopLevelPythonBuiltins checks that the compile
// check runs a block with the #203 built-ins, so top-level code that calls
// them loads instead of raising NameError.
func TestCheckStarlarkSource_TopLevelPythonBuiltins(t *testing.T) {
	source := `x = round(1.5)
ok = isinstance(x, int)
y = sum(map(int, filter(None, ["1", "2"]))) + divmod(7, 2)[0] + pow(2, 2)
def f(data):
    return data
`
	if raised, err := CheckStarlarkSource(source); err != nil {
		t.Errorf("CheckStarlarkSource() = raised %v, %v; want no error", raised, err)
	}
}
