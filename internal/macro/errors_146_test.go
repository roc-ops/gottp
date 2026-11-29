package macro

import (
	"errors"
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
	src := "def bad(data):\n    return helper_missing(data)\ndef attr(data):\n    return helper_missing.x\ndef good(data):\n    return data + '!'\n"
	if err := e.RegisterMacroSource(src); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ExecuteMacro("good", "a", nil); err != nil || got != "a!" {
		t.Errorf("good: got %v, %v", got, err)
	}
	for _, name := range []string{"bad", "attr"} {
		_, err := e.ExecuteMacro(name, "a", nil)
		if err == nil || !strings.Contains(err.Error(), "NameError: name 'helper_missing' is not defined") || IsKeyError(err) {
			t.Errorf("%s: got %v, want NameError", name, err)
		}
	}
	if raised, err := CheckStarlarkSource(src); err != nil || raised {
		t.Errorf("CheckStarlarkSource: got %v, %v; want no error", raised, err)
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
	src := "def pop(data):\n    return {}.pop('x')\ndef idx(data):\n    return [][1]\ndef nested(data):\n    return pop(data)\n"
	if err := e.RegisterMacroSource(src); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"pop": true, "nested": true, "idx": false} {
		_, err := e.ExecuteMacro(name, "a", nil)
		if got := IsKeyError(err); got != want {
			t.Errorf("%s: IsKeyError(%v) = %v, want %v", name, err, got, want)
		}
	}
}

// A tuple is a list in Go, as in TTP's JSON results.
func TestStarlarkToGo_Tuple(t *testing.T) {
	e := NewStarlarkEngine()
	got := e.StarlarkToGo(starlark.Tuple{starlark.String("a"), starlark.Tuple{starlark.MakeInt(1)}})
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
