package macro

import (
	"bytes"
	"encoding/json"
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
		{`f(a, (b for b in c))`, `f(a, (b for b in c))`},
		{`x = (b for b in c)`, `x = (b for b in c)`},
		{`if (b for b in c): pass`, `if (b for b in c): pass`},
		{`return (b for b in c)`, `return (b for b in c)`},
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
		{`"\n\t\r\\\'\"\a\b\f\v\0\177\x41\u00e9\U0001F600\N{BULLET}"`, `"\n\t\r\\\'\"\a\b\f\v\0\177\x41\u00e9\U0001F600\N{BULLET}"`},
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
		if got := pythonSource(tt.in); got != tt.want {
			t.Errorf("pythonSource(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
		if got := pythonSource(tt.in); strings.Count(got, "\n") != strings.Count(tt.in, "\n") {
			t.Errorf("pythonSource(%q) changed the line count", tt.in)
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
		b, _ := json.Marshal(e.StarlarkToGo(v))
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
		"def f():\n    return (x for x in [1])\n",
		"def f():\n    return \"\\N{BULLET}\"\n",
	} {
		_, err := LoadStarlarkSource(src, PythonBuiltins())
		if err == nil {
			t.Errorf("%q: compiled, want an error", src)
		} else if !strings.Contains(err.Error(), ":2:") {
			t.Errorf("%q: error %v, want it on line 2", src, err)
		}
	}
}
