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

// pythonSyntaxCases each define f(), which returns a JSON value; each must
// return what it returns in Python 3.12 (#377), or raise the same
// exception (compared by its class name).
var pythonSyntaxCases = []string{
	// chained comparisons
	"def f():\n    x = 5\n    return [0 < x < 10, 0 < x < 3, 1 < 2 < 3 < 4 < 3, not 0 < x < 10]\n",
	"def f():\n    d = {'k': 2}\n    return [1 < d['k'] <= 2, 'a' < 'b' in ['b'], 1 == 1 != 2, 3 > 2 not in [1]]\n",
	"def f():\n    x = None\n    return [x is None is not False, [v for v in range(9) if 2 < v < 5]]\n",
	"def f():\n    x = 0\n    return 1 < x < (1 // x)\n", // short-circuits: no ZeroDivisionError
	"def f():\n    x = 3\n    y = 'in' if 0 < x < 5 else 'out'\n    return [y, 2 ** 2 < x < 4 ** 2]\n",
	// chained assignment
	"def f():\n    a = b = []\n    a.append(1)\n    return [a, b, a is b]\n",
	"def f():\n    d = {}\n    n = d['k'] = d['j'] = 7\n    return [n, d]\n",
	"def f():\n    out = []\n    for i in range(2): a = b = i\n    return [a, b]\n",
	// unpacking in displays
	"def f():\n    a = {'x': 1, 'y': 2}\n    b = {'y': 3, 'z': 4}\n    return {**a, 'k': 0, **b}\n",
	"def f():\n    a = {'x': 1}\n    return list({'y': 1, **a, 'x': 2}.keys())\n",
	"def f():\n    return [*'ab', 1, *[2, 3], *(4,), *{'k': 1}]\n",
	"def f():\n    return [list((*range(2), 9)), sorted({*'aba', 'c'})]\n",
	"def f():\n    return [*1]\n",
	// starred assignment
	"def f():\n    a, *b = [1, 2, 3]\n    *c, d = 'xyz'\n    e, *g, h = 1, 2\n    return [a, b, c, d, e, g, h]\n",
	"def f():\n    a, *b, c = [1]\n    return a\n",
	// del
	"def f():\n    d = {'a': 1, 'b': 2}\n    l = [1, 2, 3]\n    del d['a']\n    del l[-1]\n    return [d, l]\n",
	"def f():\n    d = {}\n    del d['a']\n",
	"def f():\n    d = {'x': {'y': 1, 'z': 2}}\n    del d['x']['y']\n    return d\n",
	// assert
	"def f():\n    assert 1 < 2, 'never'\n    assert [1]\n    return 'ok'\n",
	"def f():\n    assert 1 > 2\n",
	"def f():\n    assert 1 > 2, 'm'\n",
	// a chained comparison's middle operand that isn't plain: evaluated
	// once, in Python's order, short-circuiting
	"def f():\n    calls = []\n    def g(n):\n        calls.append(n)\n        return n\n    r = [0 < g(1) < 5, g(2) < g(3) < g(4) < g(0) < g(9), 9 < g(5) < g(6), 0 < len('ab') < 5, 0 < 1 + 1 < 3]\n    return [r, calls]\n",
	"def f():\n    calls = []\n    def g(n):\n        calls.append(n)\n        return n\n    return [[v for v in range(5) if 0 < g(v) * 2 < 6], 1 < int(0 < g(7) < 9) + 1 < 3, calls]\n",
	"def f():\n    def g(n):\n        if n == 0:\n            return 0\n        return n + g(n - 1) if 0 <= g(n - 1) + 1 < 9 else -1\n    return [g(3), g(12)]\n",
	// chained assignment whose first target isn't a name
	"def f():\n    calls = []\n    def g(n):\n        calls.append(n)\n        return n\n    d = {}\n    d['k'] = n = g(0)\n    l = [0, 0]\n    l[g(1)] = d[g(2)] = m = g(3)\n    return [d, n, l, m, calls]\n",
	"def f():\n    d = {}\n    if True: d['a'] = d['b'] = []\n    d['a'].append(1)\n    return d\n",
	// del with several targets, in parentheses, a tuple key
	"def f():\n    a = {1: 1, 2: 2}\n    b = [1, 2, 3]\n    del a[1], b[0]\n    del (a[2])\n    c = {(1, 2): 3, 4: 5}\n    del c[1, 2]\n    return [a, b, c]\n",
	"def f():\n    a = {1: 1}\n    b = {}\n    del a[1], b[2], a[3]\n",
	// a tuple without brackets with a starred item; a trailing comma
	// after starred targets
	"def f():\n    a = [1, 2]\n    x = *a, 3\n    y = 0, *'ab',\n    p, *q = *a, *a\n    m = n = *a, 9\n    def g():\n        return *a, *a, 4\n    return [x, y, p, q, m, n, g()]\n",
	"def f():\n    a, *b, = [1, 2, 3]\n    *c, = 'xy'\n    return [a, b, c]\n",
}

// pythonSyntaxMessages are cases whose exception must also have Python's
// message.
var pythonSyntaxMessages = []string{
	"def f():\n    dd = {1: 2}\n    del dd[1, 2]\n",
	"def f():\n    assert 0, {'a': 'b'}\n",
	"def f():\n    assert 0, ['q', 1]\n",
	"def f():\n    assert 0, 'x'\n",
	"def f():\n    return [*5]\n",
	"def f():\n    return (*5,)\n",
	"def f():\n    return {*5}\n",
	"def f():\n    return {**5}\n",
	"def f():\n    a, *b = 5\n",
}

func TestPythonSyntaxDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	script := `import json, sys
out = []
for src in json.load(sys.stdin):
    g = {}
    exec(src, g)
    try:
        out.append(g["f"]())
    except Exception as e:
        out.append(type(e).__name__)
print(json.dumps(out))
`
	in, _ := json.Marshal(pythonSyntaxCases)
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
	for i, src := range pythonSyntaxCases {
		globals, err := LoadStarlarkSource(src, e.predeclared)
		if err != nil {
			t.Errorf("case %d: %v\n%s", i, err, src)
			continue
		}
		v, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil)
		if err != nil {
			// An exception, by its class name.
			v = starlark.String(strings.SplitN(err.Error(), ":", 2)[0])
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

// TestPythonSyntaxMessages checks that the rewrites raise Python's
// exception messages (#377).
func TestPythonSyntaxMessages(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	script := `import json, sys
out = []
for src in json.load(sys.stdin):
    g = {}
    exec(src, g)
    try:
        g["f"]()
        out.append("no exception")
    except Exception as e:
        out.append(type(e).__name__ + ": " + str(e))
print(json.dumps(out))
`
	in, _ := json.Marshal(pythonSyntaxMessages)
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
	e := NewStarlarkEngine()
	for i, src := range pythonSyntaxMessages {
		globals, err := LoadStarlarkSource(src, e.predeclared)
		if err != nil {
			t.Errorf("case %d: %v\n%s", i, err, src)
			continue
		}
		got := "no exception"
		if _, err := starlark.Call(&starlark.Thread{}, globals["f"], nil, nil); err != nil {
			got = err.Error()
			var ee *starlark.EvalError
			if errors.As(err, &ee) {
				got = ee.Msg
			}
		}
		if got != want[i] {
			t.Errorf("case %d: got %q, Python %q\n%s", i, got, want[i], src)
		}
	}
}

// TestPythonSyntaxRefused checks the syntax the rewrite refuses rather
// than run differently (#377).
func TestPythonSyntaxRefused(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"def f(d):\n    a = d[2 ** 2] = 1\n    return a\n", "chained assignment"},
		{"def f(d):\n    d[2 ** 2] = b = 1\n    return b\n", "chained assignment"},
	} {
		_, err := LoadStarlarkSource(c.src, PythonBuiltins())
		var u *UnsupportedSyntaxError
		if !errors.As(err, &u) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), ":2:") {
			t.Errorf("%q: error %v, want an UnsupportedSyntaxError about %s on line 2", c.src, err, c.want)
		}
	}
}
