package macro

import (
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// TestPythonOperators checks the operator rewrite on its own (#364).
func TestPythonOperators(t *testing.T) {
	P, S := pyPowName, pySetName
	tests := []struct{ in, want string }{
		{`x is None`, `x == None`},
		{`x is not None`, `x !=     None`},
		{"f(x is \\\n  not y)", "f(x != \\\n      y)"},
		{`a is b is c`, `a == b == c`},
		{`2 ** 10`, P + `(2 , 10)`},
		{`-x ** 2`, `-` + P + `(x , 2)`},
		{`a ** b ** c`, P + `(a , ` + P + `(b , c))`},
		{`(a ** b) ** c`, P + `((` + P + `(a , b)) , c)`},
		{`o.a[i](j) ** -k.m(n)`, P + `(o.a[i](j) , -k.m(n))`},
		{`x**2*y**3`, P + `(x,2)*` + P + `(y,3)`},
		{`1e-5 ** 2`, P + `(1e-5 , 2)`},
		{`0x1e-5 ** 2`, `0x1e-` + P + `(5 , 2)`},
		{`"a" ** 2`, P + `("a" , 2)`},
		{`x **= 2`, `x *=  2`},
		{`{1, 2}`, S + `([1, 2])`},
		{`{x for x in y}`, S + `([x for x in y])`},
		{`{(1, 2), f(a, {3})}`, S + `([(1, 2), f(a, ` + S + `([3]))])`},
		{`{a ** 2}`, S + `([` + P + `(a , 2)])`},
		// left alone
		{`{}`, `{}`},
		{`{"a": 1, "b": {2: 3}}`, `{"a": 1, "b": {2: 3}}`},
		{`{k: v for k, v in x}`, `{k: v for k, v in x}`},
		{`{**d}`, `{**d}`},
		{`{**a, **b}`, `{**a, **b}`},
		{`f(*a, **kw)`, `f(*a, **kw)`},
		{`def f(a, **kw): pass`, `def f(a, **kw): pass`},
		{`lambda **kw: kw`, `lambda **kw: kw`},
		{`x = "a is b ** {1, 2}"  # is ** {3, 4}`, `x = "a is b ** {1, 2}"  # is ** {3, 4}`},
		{`this = island`, `this = island`},
		{`x[1:2]`, `x[1:2]`},
	}
	for _, tt := range tests {
		got, _ := pythonOperators(tt.in)
		if got != tt.want {
			t.Errorf("pythonOperators(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

// TestPythonOperatorsMarks: the marks are at the rewritten operators'
// Starlark positions, after other rewrites on the same line.
func TestPythonOperatorsMarks(t *testing.T) {
	src := "é = 2 ** 3 is 8\ny = (x\n  is not None)\nz **= 2\n"
	_, marks := pythonOperators(src)
	want := pyMarks{{1, 26}: markIs, {3, 3}: markIsNot, {4, 3}: markPowAssign}
	if len(marks) != len(want) {
		t.Fatalf("marks %v, want %v", marks, want)
	}
	for k, v := range want {
		if marks[k] != v {
			t.Errorf("mark at %v: %v, want %v (all: %v)", k, marks[k], v, marks)
		}
	}
}

// TestPythonOperatorsMacro runs the rewritten operators in macros.
func TestPythonOperatorsMacro(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"def f(data):\n    if data.get('x') is None:\n        data['x'] = 2 ** 8\n    return data\n", "{'x': 256}"},
		{"def f(data):\n    seen = {1, 2}\n    seen.add(3)\n    return sorted(seen)\n", "[1, 2, 3]"},
		{"def f(data):\n    data['n'] = 3\n    data['n'] **= 2\n    return data\n", "{'n': 9}"},
		{"def f(data):\n    o = [data]\n    o[0]['s'] = '%s!'\n    o[0]['s'] %= 'hi'\n    return data\n", "{'s': 'hi!'}"},
		// a mark after a rewrite that moved columns on its line
		{"def f(data):\n    return [2 ** 3 is 8, {'é'} is not None, [1] is [1]]\n", "[True, True, False]"},
		// a block that binds is-like names keeps them
		{"def f(data):\n    island, this = 1, 2\n    return island + this\n", "3"},
	} {
		globals, err := LoadStarlarkSource(c.src, PythonBuiltins())
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		v, err := starlark.Call(&starlark.Thread{}, globals["f"], starlark.Tuple{starlark.NewDict(0)}, nil)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		if got := pyReprOf(v); got != c.want {
			t.Errorf("%s: got %s, want %s", c.src, got, c.want)
		}
	}
}

// TestAugmentedAssignmentRefused: x %= y and x **= y with a call in the
// target fail the compile, naming the line, rather than call it twice.
func TestAugmentedAssignmentRefused(t *testing.T) {
	for _, src := range []string{
		"def f(d):\n    d[g()] %= 2\n",
		"def f(d):\n    g().x **= 2\n",
	} {
		_, err := LoadStarlarkSource(src, PythonBuiltins())
		if err == nil || !IsGottpRefusal(err) || !strings.Contains(err.Error(), ":2:") {
			t.Errorf("%q: error %v, want gottp's refusal on line 2", src, err)
		}
	}
}

// TestPythonPrint: print writes Python's text of its arguments (#367).
func TestPythonPrint(t *testing.T) {
	for _, c := range []struct{ args, want string }{
		{`["a"], 1.0, None`, "['a'] 1.0 None"},
		{`"x", {"k": (1,)}, sep="|"`, "x|{'k': (1,)}"},
		{`1, 2, sep=None, end=None`, "1 2"},
		{`"a", end="!"`, "a!"},
		{``, ""},
		{`b"x", 1e16`, "b'x' 1e+16"},
	} {
		globals, err := LoadStarlarkSource("def f():\n    print("+c.args+")\n", PythonBuiltins())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		thread := &starlark.Thread{Print: func(_ *starlark.Thread, msg string) { got = append(got, msg) }}
		if _, err := starlark.Call(thread, globals["f"], nil, nil); err != nil {
			t.Errorf("print(%s): %v", c.args, err)
			continue
		}
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("print(%s): %q, want %q", c.args, got, c.want)
		}
	}
	for _, args := range []string{`1, file=x`, `1, foo=2`, `1, sep=3`} {
		globals, err := LoadStarlarkSource("x = 1\ndef f():\n    print("+args+")\n", PythonBuiltins())
		if err != nil {
			t.Fatal(err)
		}
		thread := &starlark.Thread{Print: func(*starlark.Thread, string) {}}
		if _, err := starlark.Call(thread, globals["f"], nil, nil); err == nil || !strings.Contains(err.Error(), "TypeError") {
			t.Errorf("print(%s): error %v, want a TypeError", args, err)
		}
	}
}

// TestPyIs covers pyIs's identity rules directly.
func TestPyIs(t *testing.T) {
	l := starlark.NewList(nil)
	d := starlark.NewDict(0)
	for _, c := range []struct {
		x, y starlark.Value
		want bool
	}{
		{starlark.None, starlark.None, true},
		{starlark.None, starlark.False, false},
		{starlark.MakeInt(0), starlark.False, false},
		{starlark.MakeInt(1), starlark.MakeInt(1), true},
		{starlark.MakeInt(1), starlark.Float(1), false},
		{starlark.String("a"), starlark.String("a"), true},
		{l, l, true},
		{l, starlark.NewList(nil), false},
		{d, d, true},
		{starlark.Tuple{l}, starlark.Tuple{l}, true},
		{starlark.Tuple{l}, starlark.Tuple{starlark.NewList(nil)}, false},
		{pyTypeOf(starlark.String("")), pyTypeOf(starlark.String("x")), true},
		{pyTypeOf(starlark.String("")), pyTypeOf(starlark.MakeInt(1)), false},
	} {
		if got := pyIs(c.x, c.y); got != c.want {
			t.Errorf("%s is %s: %v, want %v", c.x, c.y, got, c.want)
		}
	}
}
