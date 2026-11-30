package macro

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// TestPythonSource checks the source rewrite on its own (#212): what it
// changes, and the strings, comments and brackets it must leave alone.
func TestPythonSource(t *testing.T) {
	tests := []struct{ in, want string }{
		// a generator expression that is a call's only argument
		{`any(c.isdigit() for c in s)`, `any([c.isdigit() for c in s])`},
		{`sorted(set(x for x in y))`, `sorted(set([x for x in y]))`},
		{`obj.m(x for x in y if x)`, `obj.m([x for x in y if x])`},
		{`f(x)(y for y in z)`, `f(x)([y for y in z])`},
		{`d["k"](y for y in z)`, `d["k"]([y for y in z])`},
		{"f(\n  x  # a comment with ) and \"\n  for x in y\n)", "f([\n  x  # a comment with ) and \"\n  for x in y\n])"},
		{`f((a, b) for a, b in d.items())`, `f([(a, b) for a, b in d.items()])`},
		{`any(x in "for (" for x in y)`, `any([x in "for (" for x in y])`},
		// left alone: not a sole argument, not a call, or not a generator
		{`f(a, b for b in c)`, `f(a, b for b in c)`},
		{`f(x for x in y,)`, `f(x for x in y,)`},
		{"f(x for x in y,  # c\n)", "f(x for x in y,  # c\n)"},
		// a comma in a comment isn't a trailing comma
		{"any(c.isdigit() for c in s  # trailing,\n)", "any([c.isdigit() for c in s  # trailing,\n])"},
		// a generator expression in parentheses of its own that is a
		// call's argument (#228)
		{`f(a, (b for b in c))`, `f(a, ([b for b in c]))`},
		{`sum((x for x in y))`, `sum(([x for x in y]))`},
		{`f((x for x in y), b)`, `f(([x for x in y]), b)`},
		{`f(k=(x for x in y))`, `f(k=([x for x in y]))`},
		{"f((x for x in y)  # c\n)", "f(([x for x in y])  # c\n)"},
		{`x = (a, b)`, `x = (a, b)`},
		// a generator expression whose item starts with a run of adjacent
		// string literals: the generator's "[" goes before the run's "("
		{`"-".join("a" "b" for c in [1, 2])`, `"-".join([("a" + "b") for c in [1, 2]])`},
		{`f(("a" "b" for c in y))`, `f(([("a" + "b") for c in y]))`},
		{`f(u"a" "b" for c in y)`, `f([("a" + "b") for c in y])`},
		{`f(x for x in "a" "b")`, `f([x for x in ("a" + "b")])`},
		// adjacent string literals are joined (#228)
		{`"a" "b"`, `("a" + "b")`},
		{`u"x" "y"`, `("x" + "y")`},
		{`"%s-" "%s" % v`, `("%s-" + "%s") % v`},
		{"x = (\"a\"\n     \"b\")", "x = ((\"a\" +\n     \"b\"))"},
		{"x = \"a\" \\\n    'b'", "x = (\"a\" + \\\n    'b')"},
		{"x = \"a\"\ny = \"b\"", "x = \"a\"\ny = \"b\""},
		{`f("a", "b")`, `f("a", "b")`},
		{`"a" + "b"`, `"a" + "b"`},
		{`"a" "b".upper()`, `("a" + "b").upper()`},
		{`"a" r"\d" b`, `("a" + r"\d") b`},
		{`f([x for x in y])`, `f([x for x in y])`},
		{`f({k: v for k, v in y})`, `f({k: v for k, v in y})`},
		{`f("x for x in y")`, `f("x for x in y")`},
		{`f(lambda: [x for x in y])`, `f(lambda: [x for x in y])`},
		{`for x in f(y): pass`, `for x in f(y): pass`},
		{`f(x) # f(x for x in y)`, `f(x) # f(x for x in y)`},
		// escapes Python doesn't know keep their backslash
		{`"\S+"`, `"\\S+"`},
		{`'\d+\.\d+'`, `'\\d+\\.\\d+'`},
		{`"""Matches \S+ tokens."""`, `"""Matches \\S+ tokens."""`},
		{"'''a\n\\w \"b\" 'c'\n'''", "'''a\n\\\\w \"b\" 'c'\n'''"},
		{`"\8\9"`, `"\\8\\9"`},
		{`b"\u00e9\N{X}\d"`, `b"\\u00e9\\N{X}\\d"`},
		{`u"\S"`, `"\\S"`},
		// valid escapes, raw strings, f-strings and comments are left alone
		{`"\n\t\r\\\'\"\a\b\f\v\0\177\x41\u00e9\U0001F600"`, `"\n\t\r\\\'\"\a\b\f\v\0\177\x41\u00e9\U0001F600"`},
		// \N{name} becomes the character's \u or \U escape (#228)
		{`"\N{BULLET}\N{degree sign}\N{GRINNING FACE}\N{CJK UNIFIED IDEOGRAPH-4E00}"`, `"\u2022\u00b0\U0001f600\u4e00"`},
		{`"\N{NO SUCH NAME}"`, `"\N{NO SUCH NAME}"`},
		{`r"\N{BULLET}"`, `r"\N{BULLET}"`},
		{"\"a\\\nb\"", "\"a\\\nb\""},
		{`r"\S+\"" + R'\d'`, `r"\S+\"" + r'\d'`},
		{`rb"\S" + Br"\d"`, `rb"\S" + rb"\d"`},
		// upper-case prefixes, br and u, which Starlark rejects
		{`Rb"\d" + RB'x' + bR"y" + BR"z"`, `rb"\d" + rb'x' + rb"y" + rb"z"`},
		{`B"\d" + U"\S" + U'x' + u"""y"""`, `b"\\d" + "\\S" + 'x' + """y"""`},
		{`F"\S{x}" + fR"{y}"`, `F"\S{x}" + fR"{y}"`},
		{`f"\S{x}"`, `f"\S{x}"`},
		{`x = 1 # "\S" it's`, `x = 1 # "\S" it's`},
		{`"it's \\S"`, `"it's \\S"`},
		{`'say "\S"'`, `'say "\\S"'`},
		// non-ASCII \x and octal escapes in a str become \u
		{`"\xe9\351\xE9"`, `"\u00e9\u00e9\u00E9"`},
		{`b"\xe9\351"`, `b"\xe9\351"`},
		{`"\x7f\177"`, `"\x7f\177"`},
		// identifiers ending in a prefix letter aren't prefixes
		{`bar"\S"`, `bar"\\S"`},
	}
	for _, tt := range tests {
		got, err := pythonSource(tt.in)
		if err != nil {
			t.Errorf("pythonSource(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("pythonSource(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
		if strings.Count(got, "\n") != strings.Count(tt.in, "\n") {
			t.Errorf("pythonSource(%q) changed the line count", tt.in)
		}
	}
}

// TestPythonSource_GeneratorNotArgument checks that a generator
// expression that isn't a call's argument fails, naming the construct and
// its position, rather than being computed as a list, which can be
// iterated twice where Python's generator can't.
func TestPythonSource_GeneratorNotArgument(t *testing.T) {
	for _, tt := range []struct{ in, pos string }{
		{`x = (b for b in c)`, "<macro>:1:5"},
		{`if (b for b in c): pass`, "<macro>:1:4"},
		{"def f():\n    return (b for b in c)", "<macro>:2:12"},
		{`x = (a for a in b), c`, "<macro>:1:5"},
		{`f((x for x in y) + z)`, "<macro>:1:3"},
		{`f((x for x in y)[0])`, "<macro>:1:3"},
		{`[(x for x in y)]`, "<macro>:1:2"},
	} {
		_, err := pythonSource(tt.in)
		var u *UnsupportedSyntaxError
		if !errors.As(err, &u) {
			t.Errorf("pythonSource(%q): error %v, want an UnsupportedSyntaxError", tt.in, err)
			continue
		}
		if !strings.HasPrefix(err.Error(), tt.pos+": ") || !strings.Contains(err.Error(), "generator expression") {
			t.Errorf("pythonSource(%q): error %q, want one at %s naming the generator expression", tt.in, err, tt.pos)
		}
	}
}

// pythonSourceCases are macro blocks that are Python but not Starlark as
// written, or iterate strings: each defines f(), whose result must be what
// Python 3.12 returns.
var pythonSourceCases = []string{
	`def f():
    """Matches \S+ tokens."""
    return any(c.isdigit() for c in "a1")`,
	`def f():
    return [all(c.isalpha() for c in w) for w in ["ab", "a1"]]`,
	`def f():
    return sum([1 for c in "abc" if c != "b"]), sorted(c for c in "cab")`,
	`def f():
    return "\d+\.\S" + '\w' + """\s
\z"""`,
	`def f():
    return r"\d" + "\\d" + "\x41\xe9\351\u00e9\n"`,
	`def f():
    out = []
    for c in "héllo":
        out.append(c.upper())
    return out`,
	`def f():
    return [c for c in "ab"], {c: i for i, c in enumerate("ab")}`,
	`def f():
    return list("ab"), tuple("ab"), sorted("cba"), list(reversed("ab")), list(zip("ab", "xy"))`,
	`def f():
    return any("ab"), all(""), min("bca"), max("bca"), min("b", "a"), sorted("ba", reverse=True)`,
	`def f():
    return "-".join("abc"), ", ".join(["a", "b"]), len(set("aab"))`,
	`def f():
    d = {"a": 1, "b": 2}
    return [k for k in d], [v for v in d.values()], [x for x in [1, 2]]`,
	`def f():
    # a comment with \S, "quotes" and for x in (
    return ",".join(s for s in ["a", "b"])`,
	`def f():
    s = "a1"
    return any(c.isdigit() for c in s  # trailing,
    ), R"\d" + r"\d" + U"\S" + u"\xe9", len(B"\d"), len(Rb"\d"), BR"\d" == rb"\d", B"a\x41" == b"aA"`,
	`def list(x):
    return "mine"

def f():
    return list("ab")`,
	// #228
	`def f():
    return list((c.upper() for c in "ab")), sum((int(c) for c in "123")), max((len(w) for w in ["a", "abc"]))`,
	`def f():
    return "-".join("a" "b" for c in [1, 2]), list(("x" 'y' for c in "ab")), sorted(c for c in "b" "a")`,
	`def f():
    return u"x" "y", ("interface " "Gi1"
        " up"), "%s-" "%s" % ("a", "b"), "a" 'b'.upper()`,
	`def f():
    return "\N{BULLET} \N{degree sign}\N{GRINNING FACE}", "\N{EM DASH}"`,
	// #233
	`def f():
    return str(b"x"), repr(b"it's"), str(b'say "hi"'), str(b"a\tb\x00\xff\\"), str(5), str("s"), isinstance("s", str)`,
	// #205
	`N = 0
for i in range(3):
    N += i
if N > 2:
    N = N * 10
def fact(n):
    return 1 if n <= 1 else n * fact(n - 1)
def f():
    i, out = 0, []
    while len(out) != 3:
        out.append(i)
        i += 1
    return N, fact(5), out`,
	// #364: is and is not
	`def f(d=None, e=[1]):
    x = [1]
    y = x
    return [d is None, d is not None, x is y, x is [1], x is not [1], e is not None,
        True is True, d is True, e is False, None is not None, (d) is (None),
        type("a") is str, type(1) is not str, len is len, x is not y]`,
	// #364: **, **= and %=
	`def f():
    a = 2 ** 10
    b = -2 ** 2
    x = 3
    x **= 2
    s = "%s-%s"
    s %= ("a", [1])
    n = 17
    n %= 5
    d = {"k": "%05.1f"}
    d["k"] %= 3.14159
    return [a, b, 2 ** -1, 2 ** 3 ** 2, (2 ** 3) ** 2, [1, 2][1] ** 2, 2 * 3 ** 2,
        "%d" % 2 ** 3, x, 10 ** 20, 4 ** .5, 1e-1 ** 2, (-8) ** 2,
        [i ** 2 for i in range(4)], -x**-1, True ** 2, s, n, d["k"]]`,
	// #364: set displays and comprehensions
	`def f():
    s = {3, 1, 2}
    t = {c for c in "abca"}
    u = {1, 2} | {2, 3}
    s.add(4)
    return [sorted(s), sorted(t), sorted(u), len({1, 1, 1}), 2 in {1, 2},
        {"a": {1, 2} == {2, 1}}, sorted({(1, 2), (1, 2)}), {}, {"k": 1}, {k: 0 for k in "a"}]`,
	// #364: a ** operand, an is and a set display stop at the end of a
	// logical line, but not inside brackets or after a backslash
	`def f():
    g = 3
    x = g
    (2) ** 2
    y = x ** 2
    (a, b) = (y, 1)
    n = 2 ** 3
    out = []
    [out.append(i) for i in range(2)]
    r = x ** 2  # a comment

    [r]
    z = [1]
    w = z
    (w) is z
    k = (z
        is w)
    m = 2 ** n
    {m, 1}
    p = [3] \
        [0] ** 2
    q = 2 \
        ** 3
    u = {m,
        1}
    return [x, y, a, b, n, out, r, k, m, p, q, sorted(u), [i ** 2
        for i in range(3)]]`,
	// #367: type()
	`def f():
    return [str(type("a")), type([]).__name__, str(type(None)), type("x")(5),
        isinstance(1, type(2)), "%s" % type(1.0), repr(type({})), type(1) == type(2),
        type(1) != type(2.0), str(type(True))]`,
}

// TestPythonSourceDifferential runs each of pythonSourceCases in Python
// (GOTTP_PYTHON) and as a gottp Starlark macro block, and compares f()'s
// results.
func TestPythonSourceDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	script := `import json, sys, warnings
warnings.simplefilter("ignore")
out = []
for src in json.load(sys.stdin):
    g = {}
    exec(src, g)
    out.append(g["f"]())
print(json.dumps(out))
`
	in, _ := json.Marshal(pythonSourceCases)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(in)
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want []interface{}
	if err := json.Unmarshal(stdout, &want); err != nil {
		t.Fatal(err)
	}
	e := NewStarlarkEngine()
	for i, src := range pythonSourceCases {
		globals, err := LoadStarlarkSource(src, e.predeclared)
		if err != nil {
			t.Errorf("case %d: %v\n%s", i, err, src)
			continue
		}
		v, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil)
		if err != nil {
			t.Errorf("case %d: f(): %v\n%s", i, err, src)
			continue
		}
		gv, _ := e.StarlarkToGo(v)
		b, _ := json.Marshal(gv)
		var got interface{}
		_ = json.Unmarshal(b, &got)
		if !reflect.DeepEqual(got, want[i]) {
			wb, _ := json.Marshal(want[i])
			t.Errorf("case %d: got %s, Python %s\n%s", i, b, wb, src)
		}
	}
}

// TestLoadStarlarkSource_PythonOnlyErrors checks that what the rewrite
// can't fix still fails to compile, as before, with the right line.
func TestLoadStarlarkSource_PythonOnlyErrors(t *testing.T) {
	for _, src := range []string{
		"def f():\n    return f\"{1}\"\n",
		"def f():\n    return \"\\N{NO SUCH NAME}\"\n",
	} {
		_, err := LoadStarlarkSource(src, PythonBuiltins())
		if err == nil {
			t.Errorf("%q: compiled, want an error", src)
		} else if !strings.Contains(err.Error(), ":2:") {
			t.Errorf("%q: error %v, want it on line 2", src, err)
		}
	}
}

// BenchmarkLoadNamedEscape loads a block with a \N{name} escape at the end
// of Unicode's name table, which is looked up once and then cached.
func BenchmarkLoadNamedEscape(b *testing.B) {
	src := "SEP = \"\\N{TAG LATIN SMALL LETTER Z}\"\n"
	predeclared := PythonBuiltins()
	for i := 0; i < b.N; i++ {
		if _, err := LoadStarlarkSource(src, predeclared); err != nil {
			b.Fatal(err)
		}
	}
}
