package macro

import (
	"fmt"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// TestStarlarkModuleGlobals checks each module runs the blocks whose
// globals a macro can change again, so its changes are its own (#190), and
// shares the globals of the blocks whose can't.
func TestStarlarkModuleGlobals(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		shared    bool
	}{
		{"functions and constants", "N = 1\nT = (1, \"a\")\ndef m(data):\n    return data + str(N)\n", true},
		{"a builtin alias", "s = str\ndef m(data):\n    return s(data)\n", true},
		{"a dict", "C = {}\ndef m(data):\n    C[data] = C.get(data, 0) + 1\n    return C[data]\n", false},
		{"a list default", "def m(data, seen=[]):\n    seen.append(data)\n    return len(seen)\n", false},
		{"a closure", "def mk():\n    c = [0]\n    def f(data):\n        c[0] += 1\n        return c[0]\n    return f\nm = mk()\n", false},
		{"_ttp_", "def m(data):\n    return len(_ttp_)\n", false},
	} {
		e := NewStarlarkEngine()
		if err := e.RegisterMacroSource(tt.src); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := e.blocks[0].shared != nil; got != tt.shared {
			t.Errorf("%s: shared %v, want %v", tt.name, got, tt.shared)
		}
		run := func() string {
			m, err := e.NewModule(nil)
			if err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			var out []interface{}
			for i := 0; i < 2; i++ {
				v, err := m.ExecuteMacro("m", "a")
				if err != nil {
					t.Fatalf("%s: %v", tt.name, err)
				}
				out = append(out, v)
			}
			return fmt.Sprint(out)
		}
		first, second := run(), run()
		if first != second {
			t.Errorf("%s: a module saw another's changes: %s then %s", tt.name, first, second)
		}
		if !tt.shared && tt.name != "_ttp_" && first != "[1 2]" {
			t.Errorf("%s: got %s, want [1 2]: the change didn't last within the module", tt.name, first)
		}
	}
}

// TestStarlarkModuleTopLevelTTP checks that a block's top-level code, run
// again for a parse's module, sees TTP's load-time _ttp_ (empty vars),
// while its macros see the parse's (#206).
func TestStarlarkModuleTopLevelTTP(t *testing.T) {
	e := NewStarlarkEngine()
	if err := e.RegisterMacroSource("V = dict(_ttp_.get(\"vars\", {}))\ndef m(data):\n    return [V, _ttp_[\"vars\"][\"k\"]]\n"); err != nil {
		t.Fatal(err)
	}
	ttp := func() starlark.Value {
		return NewTTPDict(TTPData{Vars: func() map[string]interface{} { return map[string]interface{}{"k": "v"} }})
	}
	m, err := e.NewModule(ttp)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := m.ExecuteMacro("m", nil); err != nil || fmt.Sprint(v) != "[map[] v]" {
		t.Errorf("got %v, %v; want [map[] v]", v, err)
	}
}

// TestStarlarkRecursionLimit checks unbounded recursion fails with
// Python's RecursionError instead of overflowing the stack (#205).
func TestStarlarkRecursionLimit(t *testing.T) {
	e := NewStarlarkEngine()
	if err := e.RegisterMacroSource("def f(n):\n    return f(n + 1)\ndef m(data):\n    return f(0)\n"); err != nil {
		t.Fatal(err)
	}
	m, err := e.NewModule(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ExecuteMacro("m", nil); err == nil || !strings.Contains(err.Error(), "RecursionError") {
		t.Errorf("error %v, want a RecursionError", err)
	}
}
