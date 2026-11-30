package macro

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// pySemanticsCases are Python expressions and repr() of their value in
// Python 3.12 ("RAISE Type" for an exception): Python's text of values,
// %-formatting and str.format (#332), string length, indexing, slicing and
// search offsets in characters, and type() comparisons (#341). A macro
// evaluates each; TestPythonSemanticsDifferential checks the expectations
// against Python itself.
var pySemanticsCases = []struct{ expr, want string }{
	{"repr(\"a\")", "\"'a'\""},
	{"repr(\"it's\")", "'\"it\\'s\"'"},
	{"repr('say \"hi\"')", "'\\'say \"hi\"\\''"},
	{"repr(\"both ' and \\\"\")", "'\\'both \\\\\\' and \"\\''"},
	{"repr(\"tab\\there\\n\")", "\"'tab\\\\there\\\\n'\""},
	{"repr(\"é—•\")", "\"'é—•'\""},
	{"repr(\"\\x00\\x7f\\x80\u200b\\U0001F600\")", "\"'\\\\x00\\\\x7f\\\\x80\\\\u200b😀'\""},
	{"str(\"plain\")", "'plain'"},
	{"str([\"a\", 1, 1.5, None, True, b\"x\"])", "\"['a', 1, 1.5, None, True, b'x']\""},
	{"str({\"k\": \"v\", \"n\": [1, (2,)]})", "\"{'k': 'v', 'n': [1, (2,)]}\""},
	{"str((\"a\",))", "\"('a',)\""},
	{"str((1, \"b\"))", "\"(1, 'b')\""},
	{"str(())", "'()'"},
	{"str(set())", "'set()'"},
	{"str(set([1]))", "'{1}'"},
	{"repr([])", "'[]'"},
	{"str({})", "'{}'"},
	{"str([[], {}])", "'[[], {}]'"},
	{"str(1e16)", "'1e+16'"},
	{"str(1e15)", "'1000000000000000.0'"},
	{"str(1000000.0)", "'1000000.0'"},
	// A format string in a variable with a number literal on the right.
	{"(lambda s: s % 1000000.0)(\"%s\")", "'1000000.0'"},
	{"(lambda s: s % 3)(\"%05d\")", "'00003'"},
	{"(lambda s: s % 2.5)(\"%.2f\")", "'2.50'"},
	{"(lambda n: n % 2)(7)", "1"},
	{"(lambda n: n % 3)(-7)", "2"},
	{"(lambda n: n % 2)(7.5)", "1.5"},
	{"-7 % 3", "2"},
	{"str(1234567.0)", "'1234567.0'"},
	{"str(123.456)", "'123.456'"},
	{"str(1e100)", "'1e+100'"},
	{"str(1e-5)", "'1e-05'"},
	{"str(0.1)", "'0.1'"},
	{"str(1.0)", "'1.0'"},
	{"str(-0.0)", "'-0.0'"},
	{"str(float(\"inf\"))", "'inf'"},
	{"str(float(\"nan\"))", "'nan'"},
	{"str([1e15, -2.5])", "'[1000000000000000.0, -2.5]'"},
	{"repr(1.5e-7)", "'1.5e-07'"},
	{"str(10)", "'10'"},
	{"str(-10)", "'-10'"},
	{"str(True)", "'True'"},
	{"str(None)", "'None'"},
	{"str(b\"it's\")", "'b\"it\\'s\"'"},
	{"repr(b'say \"x\"')", "'b\\'say \"x\"\\''"},
	{"\"%s\" % b\"x\"", "\"b'x'\""},
	{"\"%s\" % [\"a\"]", "\"['a']\""},
	{"\"%r\" % \"a\"", "\"'a'\""},
	{"\"%s-%s\" % (\"a\", [\"b\"])", "\"a-['b']\""},
	{"\"%s\" % 1000000.0", "'1000000.0'"},
	{"\"%r\" % 1e15", "'1000000000000000.0'"},
	{"\"%d\" % 3", "'3'"},
	{"\"%d\" % 3.7", "'3'"},
	{"\"%i\" % -4", "'-4'"},
	{"\"%5s|\" % \"a\"", "'    a|'"},
	{"\"%-5s|\" % \"a\"", "'a    |'"},
	{"\"%05d\" % 3", "'00003'"},
	{"\"%+d\" % 3", "'+3'"},
	{"\"% d\" % 3", "' 3'"},
	{"\"%.2f\" % 3.14159", "'3.14'"},
	{"\"%10.3f|\" % 3.14159", "'     3.142|'"},
	{"\"%e\" % 12345.678", "'1.234568e+04'"},
	{"\"%g\" % 0.00001234", "'1.234e-05'"},
	{"\"%x\" % 255", "'ff'"},
	{"\"%#x\" % 255", "'0xff'"},
	{"\"%X\" % 255", "'FF'"},
	{"\"%o\" % 8", "'10'"},
	{"\"%#o\" % 8", "'0o10'"},
	{"\"%c\" % 65", "'A'"},
	{"\"%c\" % \"z\"", "'z'"},
	{"\"%%\" % ()", "'%'"},
	{"\"%s\" % (1,)", "'1'"},
	{"\"%s\" % [1, 2]", "'[1, 2]'"},
	{"\"%(a)s and %(b)r\" % {\"a\": [1], \"b\": \"x\"}", "\"[1] and 'x'\""},
	{"\"%.3s\" % \"abcdef\"", "'abc'"},
	{"\"%s %s\" % (\"a\", \"b\")", "'a b'"},
	{"\"%s\" % {\"k\": 1}", "\"{'k': 1}\""},
	{"7 % 3", "1"},
	{"-7 % 3", "2"},
	{"7.5 % 2", "1.5"},
	{"\"{}\".format(b\"x\")", "\"b'x'\""},
	{"\"{}\".format([\"a\"])", "\"['a']\""},
	{"\"{!r}\".format(\"a\")", "\"'a'\""},
	{"\"{!s}\".format(\"a\")", "'a'"},
	{"\"{0} {1}\".format({\"k\": \"v\"}, (\"a\",))", "\"{'k': 'v'} ('a',)\""},
	{"\"{name}\".format(name=[\"a\"])", "\"['a']\""},
	{"\"{:>5}\".format(\"a\")", "'    a'"},
	{"\"{:<5}|\".format(\"a\")", "'a    |'"},
	{"\"{:^7}\".format(\"ab\")", "'  ab   '"},
	{"\"{:*^7}\".format(\"ab\")", "'**ab***'"},
	{"\"{:.2f}\".format(3.14159)", "'3.14'"},
	{"\"{:,}\".format(1234567)", "'1,234,567'"},
	{"\"{:08.3f}\".format(-3.14159)", "'-003.142'"},
	{"\"{:x}\".format(255)", "'ff'"},
	{"\"{:#b}\".format(5)", "'0b101'"},
	{"\"{:>{w}}\".format(\"a\", w=4)", "'   a'"},
	{"\"{0[k]}\".format({\"k\": 1})", "'1'"},
	{"\"{0[1]}\".format([\"a\", \"b\"])", "'b'"},
	{"\"{}{}\".format(1, 2.5)", "'12.5'"},
	{"\"{} {}\".format(True, None)", "'True None'"},
	{"\"{{}} {}\".format(1)", "'{} 1'"},
	{"\"{:5}|\".format(42)", "'   42|'"},
	{"\"{:e}\".format(1234.5)", "'1.234500e+03'"},
	{"len(\"\\N{BULLET}\")", "1"},
	{"len(\"é\")", "1"},
	{"len(\"abc\")", "3"},
	{"len([1, 2])", "2"},
	{"len({\"a\": 1})", "1"},
	{"\"é—x\"[1]", "'—'"},
	{"\"é—x\"[-1]", "'x'"},
	{"\"é—x\"[0]", "'é'"},
	{"\"abc\"[1]", "'b'"},
	{"\"é—x\"[:2]", "'é—'"},
	{"\"é—x\"[1:]", "'—x'"},
	{"\"é—x\"[::-1]", "'x—é'"},
	{"\"é—xyz\"[::2]", "'éxz'"},
	{"\"é—xyz\"[-2:]", "'yz'"},
	{"\"é—xyz\"[5:1:-1]", "'zyx'"},
	{"\"é—xyz\"[-100:100]", "'é—xyz'"},
	{"\"abc\"[::-1]", "'cba'"},
	{"[1, 2, 3][::-1]", "[3, 2, 1]"},
	{"[1, 2, 3][1:]", "[2, 3]"},
	{"(1, 2, 3)[-1]", "3"},
	{"[10, 20][1]", "20"},
	{"{\"a\": 1}[\"a\"]", "1"},
	{"\"aé—x\".find(\"x\")", "3"},
	{"\"aé—x\".index(\"—\")", "2"},
	{"\"aé—xé\".rfind(\"é\")", "4"},
	{"\"aé—xé\".rindex(\"é\")", "4"},
	{"\"aé—x\".find(\"x\", 2)", "3"},
	{"\"aé—x\".find(\"é\", 2)", "-1"},
	{"\"aé—x\".find(\"zz\")", "-1"},
	{"\"aé—xé\".count(\"é\", 2)", "1"},
	{"\"aé—x\".startswith(\"x\", 3)", "True"},
	{"\"aé—x\".endswith(\"é\", 0, 2)", "True"},
	{"\"abc\".find(\"c\")", "2"},
	{"[1, 2, 3].index(2)", "1"},
	{"type(\"a\") == str", "True"},
	{"type(1) == int", "True"},
	{"type(True) == int", "False"},
	{"type(True) == bool", "True"},
	{"type([]) == list", "True"},
	{"type({}) == dict", "True"},
	{"type(None) == type(None)", "True"},
	{"type(\"a\") != str", "False"},
	{"type(1) != str", "True"},
	{"type(\"a\") in (str, bytes)", "True"},
	{"type(1) in [str, bytes]", "False"},
	{"type(1) not in (str, bytes)", "True"},
	{"type(1.5) == float", "True"},
	{"type((1,)) == tuple", "True"},
	{"type(b\"\") == bytes", "True"},
	{"str == type(\"a\")", "True"},
	{"type(\"a\") == type(\"b\")", "True"},
	{"type(\"a\") == type(1)", "False"},
	// #364
	{"None is None", "True"},
	{"[1] is [1]", "False"},
	{"(lambda a: a is a)([1])", "True"},
	{"(lambda a: a is not None)(0)", "True"},
	{"type(\"a\") is str", "True"},
	{"type(1) is not int", "False"},
	{"2 ** 10", "1024"},
	{"-2 ** 2", "-4"},
	{"2 ** 3 ** 2", "512"},
	{"2 ** -2", "0.25"},
	{"0 ** -1", "RAISE ZeroDivisionError"},
	{"\"a\" ** 2", "RAISE TypeError"},
	{"(lambda n: n ** 2)(1.5)", "2.25"},
	{"str({1, 2})", "'{1, 2}'"},
	{"sorted({3, 1, 2})", "[1, 2, 3]"},
	{"sorted({x % 3 for x in range(10)})", "[0, 1, 2]"},
	{"len({\"a\", \"a\"})", "1"},
	// #367
	{"str(type(\"a\"))", "\"<class 'str'>\""},
	{"repr(type([]))", "\"<class 'list'>\""},
	{"type({}).__name__", "'dict'"},
	{"type(None).__name__", "'NoneType'"},
	{"type(1)(\"7\")", "7"},
	{"isinstance(\"a\", type(\"b\"))", "True"},
	{"[type(x) for x in [1, \"a\"]] == [int, str]", "True"},
	{"str in [type(1), type(\"a\")]", "True"},
	{"len({type(1), type(2), int})", "1"},
	{"{int: \"i\"}[type(1)]", "'i'"},
	{"type(1) is int", "True"},
	{"str(int)", "\"<class 'int'>\""},
	{"str(type(int))", "\"<class 'type'>\""},
	{"isinstance(True, int)", "True"},
	// Python's bool is an int (#416): ==, in, dict keys, index, count.
	{"1 == True", "True"},
	{"0 == False", "True"},
	{"True != 1", "False"},
	{"1.0 == True", "True"},
	{"2 == True", "False"},
	{"(lambda x: x % 2 == 1 == True)(3)", "True"},
	{"[1, 2] == [True, 2]", "True"},
	{"(1,) == (True,)", "True"},
	{"{1: 'a'} == {True: 'a'}", "True"},
	{"[[0]] != [[False]]", "False"},
	{"True in [1, 2]", "True"},
	{"1 in [True]", "True"},
	{"0 not in [False]", "False"},
	{"1 in {True: 'x'}", "True"},
	{"True in set([1])", "True"},
	{"True in (2, 3)", "False"},
	{"{1: 'a'}[True]", "'a'"},
	{"{True: 'a'}[1]", "'a'"},
	{"{1: 'a'}.get(True)", "'a'"},
	{"{1: 'a'}.get(False, 'd')", "'d'"},
	{"[1, 2][True]", "2"},
	{"{1: 'a', True: 'b'}", "{1: 'b'}"},
	{"{True: 'a', 1: 'b'}", "{True: 'b'}"},
	{"len(set([1, True, 1.0]))", "1"},
	{"dict([(0, 'a'), (False, 'b')])", "{0: 'b'}"},
	{"{k: 1 for k in [1, True]}", "{1: 1}"},
	{"[1, True].count(1)", "2"},
	{"[0, 1].index(True)", "1"},
	{"(True, 1).index(1)", "0"},
	{"sum([True, True])", "2"},
	{"int(True)", "1"}, // Sets, dict merges, tuple keys and displays (#416).
	{"{1} | {True}", "{1}"},
	{"{1, 2} - {True}", "{2}"},
	{"{1, 2} & {True}", "{True}"},
	{"{True} & {1, 2}", "{True}"},
	{"{1} & {True}", "{True}"},
	{"{True} & {1}", "{1}"},
	{"{1} ^ {True}", "set()"},
	{"{1, 2} ^ {True}", "{2}"},
	{"{True, 3} ^ {1, 2}", "{2, 3}"},
	{"{1}.union({True})", "{1}"},
	{"{1}.union([True, 2])", "{1, 2}"},
	{"{1, 2}.difference({True})", "{2}"},
	{"{1, 2}.difference([True], [2])", "set()"},
	{"{1, 2}.intersection({True})", "{True}"},
	{"{1, 2}.intersection([True, 5])", "{True}"},
	{"{1}.symmetric_difference({True})", "set()"},
	{"{1}.symmetric_difference([True, 2])", "{2}"},
	{"{1}.issubset({True})", "True"},
	{"{1, 2}.issuperset([True])", "True"},
	{"{1}.isdisjoint({True})", "False"},
	{"{3}.isdisjoint([True])", "True"},
	{"{2}.isdisjoint({3})", "True"},
	{"(lambda s: [s.discard(True), s][1])({1})", "set()"},
	{"(lambda s: [s.discard(True), s][1])({1, 2})", "{2}"},
	{"(lambda s: [s.remove(True), s][1])({1, 2})", "{2}"},
	{"(lambda s: s.remove(True))({2})", "RAISE KeyError"},
	{"(lambda s: [s.update({True, 2}), s][1])({1})", "{1, 2}"},
	{"(lambda s, t: [s | t, s - t, s & t, sorted(s ^ t)])({1, 2}, {True, 3})", "[{1, 2, 3}, {2}, {True}, [2, 3]]"},
	{"{1: \"a\"} | {True: \"b\"}", "{1: 'b'}"},
	{"{True: \"a\"} | {1: \"b\", 2: \"c\"}", "{True: 'b', 2: 'c'}"},
	{"(lambda a, b: {**a, **b})({1: \"a\"}, {True: \"b\"})", "{1: 'b'}"},
	{"(lambda a: {True: \"x\", **a})({1: \"y\"})", "{True: 'y'}"},
	{"(True, \"x\") in {(1, \"x\"): 1}", "True"},
	{"{(1, \"x\"): 1}.get((True, \"x\"))", "1"},
	{"{(1, \"x\"): 1}[(True, \"x\")]", "1"},
	{"{(True, \"x\"): 1}.get((1, \"x\"))", "1"},
	{"((1, False),) in {((True, 0),)}", "True"},
	{"len({(1,), (True,)})", "1"},
	{"{(1,), (True,)}", "{(1,)}"},
	{"{(1, \"a\"): 1, (True, \"a\"): 2}", "{(1, 'a'): 2}"},
	{"(lambda d: [d.pop((True,)), d][1])({(1,): 1, 2: 2})", "{2: 2}"},
	{"{(1,): \"a\"} == {(True,): \"a\"}", "True"},
	{"{1: \"a\", True: \"b\", 1.0: \"c\"}", "{1: 'c'}"},
	{"{\"a\": 1, \"a\": 2}", "{'a': 2}"},
	{"{1.0: \"x\", 1: \"y\"}", "{1.0: 'y'}"},
	{"{0: \"a\", False: \"b\", 0.0: \"c\", 1: \"d\"}", "{0: 'c', 1: 'd'}"},
	{"{2} - {1}", "{2}"},
	{"(lambda a, b: a - b)(5, 3)", "2"},
	{"(lambda a, b: a | b)(5, 3)", "7"},
	{"(lambda a, b: a & b)(6, 3)", "2"},
	{"(lambda a, b: a ^ b)(6, 3)", "5"},
	{"(lambda a, b: a | b)({\"a\": 1}, {\"b\": 2})", "{'a': 1, 'b': 2}"},
	// Ordering, abs, range, indexes and &, |, ^, - with a bool (#416).
	{"True < 2", "True"},
	{"2 >= True", "True"},
	{"False <= 0", "True"},
	{"(lambda a, b: a > b)(True, 0.5)", "True"},
	{"sorted([True, 0, 2])", "[0, True, 2]"},
	{"sorted([True, 0, 2], reverse=True)", "[2, True, 0]"},
	{"sorted([1, True, 0, False])", "[0, False, 1, True]"},
	{"sorted([2, True, 1], key=lambda x: [x])", "[True, 1, 2]"},
	{"sorted([\"bb\", \"a\"], key=len)", "['a', 'bb']"},
	{"sorted([3, 1, 2])", "[1, 2, 3]"},
	{"max(True, 0)", "True"},
	{"max([0, False])", "0"},
	{"min([1, True])", "1"},
	{"min(True, 1, 2)", "True"},
	{"max([1, 2], key=lambda x: x == 1)", "1"},
	{"max([], default=5)", "5"},
	{"min([3, 2])", "2"},
	{"[True] < [2]", "True"},
	{"(1, True) < (1, 2)", "True"},
	{"(1, True) <= (1, 1)", "True"},
	{"sorted([(1, True), (1, 0)])", "[(1, 0), (1, True)]"},
	{"[1, 2] < [1, 2, 0]", "True"},
	{"abs(True)", "1"},
	{"abs(-3)", "3"},
	{"\"abc\"[True]", "'b'"},
	{"\"a\u00e9\"[True]", "'é'"},
	{"\"abc\"[True:]", "'bc'"},
	{"[1, 2, 3][False:True]", "[1]"},
	{"list(range(True, 3))", "[1, 2]"},
	{"list(range(3))", "[0, 1, 2]"},
	{"(lambda a, b: a - b)(True, 1)", "0"},
	{"(lambda a, b: a & b)(True, 1)", "1"},
	{"(lambda a, b: a | b)(True, False)", "True"},
	{"(lambda a, b: a ^ b)(True, True)", "False"},
	{"(lambda a, b: a - b)(True, True)", "0"},
	{"(lambda a, b: a - b)(2.5, True)", "1.5"},
	{"True & 1", "1"},
	{"1 - False", "1"},
	{"(True) | 2", "3"},
}

// evalMacroExpr returns repr() of expr's value in a Starlark macro, or
// "RAISE " and the error.
func evalMacroExpr(t *testing.T, expr string) string {
	t.Helper()
	src := "def f():\n    return " + expr + "\n"
	globals, err := LoadStarlarkSource(src, PythonBuiltins())
	if err != nil {
		return "RAISE " + err.Error()
	}
	v, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil)
	if err != nil {
		return "RAISE " + err.Error()
	}
	return pyReprOf(v)
}

func TestPythonSemantics(t *testing.T) {
	for _, c := range pySemanticsCases {
		got := evalMacroExpr(t, c.expr)
		if strings.HasPrefix(c.want, "RAISE ") {
			if !strings.HasPrefix(got, "RAISE ") {
				t.Errorf("%s: got %s, want %s", c.expr, got, c.want)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.expr, got, c.want)
		}
	}
}

// TestPythonSemanticsDifferential checks pySemanticsCases against Python.
func TestPythonSemanticsDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	script := `import json, sys
out = []
for e in json.load(sys.stdin):
    try:
        out.append(repr(eval(e)))
    except Exception as ex:
        out.append("RAISE " + type(ex).__name__)
print(json.dumps(out))
`
	exprs := make([]string, len(pySemanticsCases))
	for i, c := range pySemanticsCases {
		exprs[i] = c.expr
	}
	in, _ := json.Marshal(exprs)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(in)
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want []string
	if err := json.Unmarshal(stdout, &want); err != nil {
		t.Fatal(err)
	}
	for i, c := range pySemanticsCases {
		if want[i] != c.want {
			t.Errorf("%s: Python gives %s, the case says %s", c.expr, want[i], c.want)
		}
	}
}

// TestStarlarkTypeNameComparison: type() returns a type object (#367),
// but a macro written for gottp when it returned Starlark's type name, and
// that compares it with one (type(x) == "dict"), keeps working.
func TestStarlarkTypeNameComparison(t *testing.T) {
	for expr, want := range map[string]string{
		`type({}) == "dict"`:                "True",
		`"dict" == type({})`:                "True",
		`type("a") == "string"`:             "True",
		`type("a") != "string"`:             "False",
		`type("a") == "str"`:                "False",
		`type(1) in ("int", "float")`:       "True",
		`type(1) not in ["int", "float"]`:   "False",
		`type(1) in {"int": 1}`:             "True",
		`type([]) in ("dict", list)`:        "True",
		`type("a")`:                         "<class 'str'>",
		`(lambda t: t == "dict")(type({}))`: "False",
	} {
		if got := evalMacroExpr(t, expr); got != want {
			t.Errorf("%s: got %s, want %s", expr, got, want)
		}
	}
}

// TestPythonSemanticsShadowing: a block that binds type or str itself
// keeps its own, and assignment targets aren't rewritten.
func TestPythonSemanticsShadowing(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"def type(x):\n    return 'T'\ndef f():\n    return type(1) == 'T'\n", "True"},
		{"def f():\n    d = {}\n    k = 'a'\n    d[k] = [0, 0]\n    d[k][1] += 5\n    d['b'] = d[k][1:]\n    return d\n", "{'a': [0, 5], 'b': [5]}"},
		{"def f():\n    l = [1, 2, 3]\n    a, l[0] = 'é—'[1], 9\n    return [a, l]\n", "['—', [9, 2, 3]]"},
		{"def f(s='é—x'[1:]):\n    return [c for c in s if c != 'x'][0] + ('%d' % len(s))\n", "'—2'"},
		{"def f():\n    g = lambda s: s[-1]\n    return g('aé')\n", "'é'"},
	} {
		globals, err := LoadStarlarkSource(c.src, PythonBuiltins())
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		v, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		if got := pyReprOf(v); got != c.want {
			t.Errorf("%s: got %s, want %s", c.src, got, c.want)
		}
	}
}

// TestBoolIntStatements: a dict key set or deleted through a bool or an
// int keeps the key Python's dict has (#416).
func TestBoolIntStatements(t *testing.T) {
	src := `def f():
    d = {1: "a"}
    d[True] = "b"
    d[True] += "c"
    e = {False: 0}
    e[0] += 1
    l = [1, 2]
    l[True] = 5
    g = {1: "x", 2: "y"}
    del g[True]
    h = {1: "a", 2: "b"}
    h.update({True: "x"})
    p = {0: "z"}.pop(False)
    m = [True, 1, 2]
    m.remove(1)
    t = set([1])
    t.add(True)
    return [d, e, l, g, h, p, m, len(t)]
`
	globals, err := LoadStarlarkSource(src, PythonBuiltins())
	if err != nil {
		t.Fatal(err)
	}
	v, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Python 3.12 gives this.
	if got, want := pyReprOf(v), "[{1: 'bc'}, {False: 1}, [1, 5], {2: 'y'}, {1: 'x', 2: 'b'}, 'z', [1, 2], 1]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestBoolIntLoudFailures: arithmetic between a bool and an int that
// gottp doesn't rewrite (+, *, //, unary -, and orderings and &, |, ^ and
// - of a name and a number literal), which Python computes, fails the
// macro rather than give another value (#416).
func TestBoolIntLoudFailures(t *testing.T) {
	for _, expr := range []string{
		"True + 1", "True * 3", "-True", "True // 1", `"ab" * True`, "(lambda x: x - 1)(True)", "(lambda x: x < 2)(True)",
	} {
		if got := evalMacroExpr(t, expr); !strings.HasPrefix(got, "RAISE ") {
			t.Errorf("%s: got %s, want a failure", expr, got)
		}
	}
}
