package macro

import (
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// TestPythonOperators checks the operator rewrite on its own (#364).
func TestPythonOperators(t *testing.T) {
	P, S := pyPowName, pySetName
	D, L, U, A, X := pyDictName, pyListName, pyUnpackName, pyAssertName, pyDelName
	tests := []struct{ in, want string }{
		{`x is None`, `x == None`},
		{`x is not None`, `x !=     None`},
		{"f(x is \\\n  not y)", "f(x != \\\n      y)"},
		{`a is b is c`, `(a == b  and b == c)`},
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
		// a logical line ends an operand: a bracket on the next line is an
		// atom, not a call or subscript of the line before
		{"x = g\n(2) ** 2", "x = g\n" + P + "((2) , 2)"},
		{"y = x ** 2\n(a, b) = (y, 1)", "y = " + P + "(x , 2)\n(a, b) = (y, 1)"},
		{"n = 2 ** 3\n[o.append(i) for i in r]", "n = " + P + "(2 , 3)\n[o.append(i) for i in r]"},
		{"y = x ** 2  # c\n\n(a, b) = (y, 1)", "y = " + P + "(x , 2)  # c\n\n(a, b) = (y, 1)"},
		{"x = f\r\n[1][0] ** 2", "x = f\r\n" + P + "([1][0] , 2)"},
		{"s = g\n{1, 2}", "s = g\n" + S + "([1, 2])"},
		{"t = a\n(b) is c", "t = a\n(b) == c"},
		// but not inside brackets or after a backslash
		{"f(x **\n  2)", "f(" + P + "(x ,\n  2))"},
		{"f(x\n  [0] ** 2)", "f(" + P + "(x\n  [0] , 2))"},
		{"c = 2 \\\n  ** 3", "c = " + P + "(2 \\\n  , 3)"},
		{"e = x ** \\\n  y\\\n  [0]", "e = " + P + "(x , \\\n  y\\\n  [0])"},
		{"k = (a\n  is b)", "k = (a\n  == b)"},
		{"u = {a,\n  b}", "u = " + S + "([a,\n  b])"},
		// left alone
		{`{}`, `{}`},
		{`{"a": 1, "b": {2: 3}}`, `{"a": 1, "b": {2: 3}}`},
		{`{k: v for k, v in x}`, `{k: v for k, v in x}`},
		{`{**d}`, D + `(d)`},
		{`{**a, **b}`, D + `(a, b)`},
		{`{**a, "k": 1, "j": 2, **b}`, D + `(a, {"k": 1, "j": 2}, b)`},
		{`{"k": 1, **a}`, D + `({"k": 1}, a)`},
		{`[*a, 1, *b]`, L + `(a, [1], b)`},
		{`(*a, 1)`, `tuple(` + L + `(a, [1]))`},
		{`{*a, 1}`, S + `(` + pySetListName + `(a, [1]))`},
		{`[*a, x ** 2]`, L + `(a, [` + P + `(x , 2)])`},
		{`0 < x < 10`, `(0 < x  and x < 10)`},
		{`not 0 < x <= y < 9`, `not (0 < x  and x <= y  and y < 9)`},
		{`a < b.c[0] in d`, `(a < b.c[0]  and b.c[0] in d)`},
		{`a < b not in c`, `(a < b  and b not in c)`},
		{`f(1 < x < 2, y)`, `f((1 < x  and x < 2), y)`},
		{`[x for x in y if 0 < x < 5]`, `[x for x in y if (0 < x  and x < 5)]`},
		{`for k, v in d: x = 0 < v < 2`, `for k, v in d: x = (0 < v  and v < 2)`},
		{`x ** 2 < y < z ** 2`, `(` + P + `(x , 2) < y  and y < ` + P + `(z , 2))`},
		{`a = b = 0`, `a = 0; b = a`},
		{`a = d["k"] = c.x = f(1)  # c`, `a = f(1); d["k"] = a; c.x = a  # c`},
		{`if x: a = b = []`, `if x: a = []; b = a`},
		{`f = lambda x=1: x`, `f = lambda x=1: x`},
		{`a, *b = x`, `a, b = ` + U + `((x), 1, 0)`},
		{`*a, b, c = 1, 2, 3`, `a, b, c = ` + U + `((1, 2, 3), 0, 2)`},
		{`del d["k"]`, X + `(d, "k")`},
		{`del o.a[i][j]`, X + `(o.a[i], j)`},
		{`del x`, `x = __gottp_deleted__("x", False)`},
		{`del l[1:2]`, `__gottp_delslice__(l, 1, 2, None)`},
		{`del l[::2], a`, `__gottp_delslice__(l, None, None, 2); a = __gottp_deleted__("a", False)`},
		{"for x in y:\n    break\nelse:\n    z", "for x in y:\n    __gottp_brk__(0); break\nif __gottp_lelse__(0):\n    z"},
		{`for a, *b in c: pass`, `for a, b in __gottp_starfor__((c), 1, 0): pass`},
		{`assert x`, `( x) or ` + A + `()`},
		{`assert x > 1, "m" + s`, `( x > 1) or ` + A + `(( "m" + s))`},
		{`f(*a, **kw)`, `f(*a, **kw)`},
		{`def f(a, **kw): pass`, `def f(a, **kw): pass`},
		{`lambda **kw: kw`, `lambda **kw: kw`},
		{`x = "a is b ** {1, 2}"  # is ** {3, 4}`, `x = "a is b ** {1, 2}"  # is ** {3, 4}`},
		{`this = island`, `this = island`},
		{`x[1:2]`, `x[1:2]`},
	}
	for _, tt := range tests {
		got, _, err := pythonOperators(tt.in)
		if err != nil {
			t.Errorf("pythonOperators(%q): %v", tt.in, err)
		}
		if got != tt.want {
			t.Errorf("pythonOperators(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

// TestPythonOperatorsMarks: the marks are at the rewritten operators'
// Starlark positions, after other rewrites on the same line.
func TestPythonOperatorsMarks(t *testing.T) {
	src := "é = 2 ** 3 is 8\ny = (x\n  is not None)\nz **= 2\n"
	_, marks, _ := pythonOperators(src)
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
		{"def f(data):\n    return [2 ** 3 is data, {'é'} is not None, [1] is [1]]\n", "[False, True, False]"},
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

// TestIsLiteralRefused: is and is not against a str, bytes or number
// literal fail the compile, naming the line, where CPython's answer
// depends on interning (and it warns); against None, True and False they
// compile.
func TestIsLiteralRefused(t *testing.T) {
	for _, expr := range []string{
		`s is "Gi1/0"`, `int("1001") is 1001`, `s is not 1.5`, `b"x" is s`, `s is -1`, `s is ("a")`,
	} {
		src := "def f(s):\n    return " + expr + "\n"
		_, err := LoadStarlarkSource(src, PythonBuiltins())
		if err == nil || !IsGottpRefusal(err) || !strings.Contains(err.Error(), ":2:") || !strings.Contains(err.Error(), "use == to compare values") {
			t.Errorf("%s: error %v, want gottp's refusal on line 2", expr, err)
		}
	}
	for _, expr := range []string{`s is None`, `s is not True`, `s is (False)`, `s is s`, `type(s) is str`} {
		src := "def f(s):\n    return " + expr + "\n"
		if _, err := LoadStarlarkSource(src, PythonBuiltins()); err != nil {
			t.Errorf("%s: %v", expr, err)
		}
	}
}

// TestTypeBuiltinsAreTypeObjects: the type built-ins are what type()
// returns (#367), so they equal and hash as type(x) outside a rewritten
// comparison; hash() itself takes only strings, as Starlark's does.
func TestTypeBuiltinsAreTypeObjects(t *testing.T) {
	for expr, want := range map[string]string{
		`[type(x) for x in [1, "a"]] == [int, str]`: "True",
		`str in [type(1), type("a")]`:              "True",
		`len({type(1), type(2), int})`:             "1",
		`{int: "i"}[type(1)]`:                      "'i'",
		`(lambda t: t == int)(type(True))`:         "False",
		`str(int)`:                                 `"<class 'int'>"`,
		`int.__name__`:                             "'int'",
		`int("ff", 16)`:                            "255",
		`str(type(int))`:                           `"<class 'type'>"`,
	} {
		if got := evalMacroExpr(t, expr); got != want {
			t.Errorf("%s: got %s, want %s", expr, got, want)
		}
	}
	if got := evalMacroExpr(t, "hash(type(1))"); !strings.Contains(got, "want string or bytes") {
		t.Errorf("hash(type(1)): got %s, want Starlark's error", got)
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
