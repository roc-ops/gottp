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
	"go.starlark.net/syntax"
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
	// for and while loops' else, starred loop and bracketed targets, del of
	// a name, a slice and several targets (#407)
	"def f():\n    out = []\n    for x in [1, 2, 3]:\n        if x == 2:\n            break\n    else:\n        out.append(\"no break 1\")\n    for x in [1, 2, 3]:\n        pass\n    else:\n        out.append(\"else 2\")\n    n = 0\n    while n < 3:\n        n += 1\n        for y in [1]:\n            break\n    else:\n        out.append(\"while else\")\n    for x in []: break\n    else: out.append(\"empty else\")\n    for i in [1, 2]:\n        for j in [1, 2]:\n            pass\n        else:\n            break\n    else:\n        out.append(\"not here\")\n    for a, *b in [(1, 2, 3), (4,)]:\n        out.append([a, b])\n    out.append([b for a, *b in [[1, 2], [3]]])\n    out.append([(c, d) for *c, d in [\"xy\", \"zab\"]])\n    [p, *q] = (1, 2, 3)\n    (r, *s) = [4]\n    out.append([p, q, r, s])\n    l = [0, 1, 2, 3, 4, 5]\n    del l[1:3]\n    out.append(list(l))\n    del l[::2]\n    out.append(list(l))\n    d = {\"k\": 1, \"j\": 2}\n    z = 5\n    del d[\"k\"], z\n    out.append(d)\n    m = [1, 2, 3]\n    del m[-1:], m[0]\n    out.append(m)\n    return out\n\n",
	"def f():\n    out = []\n    for x in [1, 2]: break\n    else: out.append('no')\n    while True:\n        def g():\n            for y in [1]:\n                break\n            else:\n                return 'g else'\n            return 'g broke'\n        out.append(g())\n        break\n    else:\n        out.append('never')\n    return out\n",
	"def f():\n    def g(n):\n        for i in range(3):\n            if n > 0 and i == 1:\n                g(n - 1)\n            if n == 2 and i == 2:\n                break\n        else:\n            return 'done %d' % n\n        return 'broke %d' % n\n    return [g(0), g(1), g(2)]\n",
	"def f():\n    for a, *b, c in [[1]]:\n        pass\n",
	"def f():\n    for a, *b in [5]:\n        pass\n",
	"def f():\n    x = 1\n    del x\n    return x + 1\n",
	"def f():\n    x = [1]\n    del x\n    x = 2\n    return x\n",
	"def f():\n    d = {}\n    del d[1:2]\n",
	"def f():\n    s = 'ab'\n    del s[0:1]\n",
	"def f():\n    [a, *b, c] = [1]\n",
	// augmented set and dict operators: Python's bool is an int, and a
	// set's (a dict's |=) changes in place (#416)
	"def f():\n    s = {1, 2}\n    a = s\n    s |= {True, 3}\n    t = {1, 2}\n    t -= {True}\n    u = {1, 2}\n    u &= {True}\n    v = {1}\n    v ^= {True}\n    d = {1: 'a'}\n    e = d\n    d |= {True: 'b'}\n    n = 5\n    n -= 2\n    m = 6\n    m |= 1\n    return [sorted(a), a is s, sorted(t), [str(x) for x in u], len(v), str(e), n, m]\n",
	"def f():\n    l = [{1}]\n    l[0] |= {True}\n    k = {'x': {2}}\n    k['x'] -= {2}\n    return [len(l[0]), len(k['x'])]\n",
	// every read of a deleted name raises, until it is assigned again
	"def f():\n    x = 1\n    del x\n    return str(x)\n",
	"def f():\n    x = 1\n    del x\n    return x or 5\n",
	"def f():\n    x = 1\n    del x\n    return 1 if x else 2\n",
	"def f():\n    x = 1\n    del x\n    return x == 1\n",
	"def f():\n    x = 1\n    del x\n    return x is None\n",
	"def f():\n    x = 1\n    del x\n    return isinstance(x, int)\n",
	"def f():\n    x = 1\n    del x\n    return type(x)\n",
	"def f():\n    x = 1\n    l = []\n    del x\n    l.append(x)\n    return l\n",
	"def f():\n    x = 1\n    del x\n    return [x]\n",
	"def f():\n    x = 1\n    del x\n    del x\n",
	"def f():\n    x = [1]\n    del x\n    x += [2]\n",
	"def f():\n    x = {}\n    del x\n    x['a'] = 1\n",
	"def f():\n    x = 1\n    def g():\n        return x\n    del x\n    return g()\n",
	"def f():\n    x = 1\n    del x\n    x = 3\n    return [x, [x for x in [4]]]\n",
	// the walrus operator, in conditions, comprehensions (binding the
	// enclosing scope), while loops, lambdas and closures (#407)
	"def f():\n    out = []\n    data = [1, 2, 3, 4]\n    if (n := len(data)) > 3:\n        out.append(n)\n    ys = [y for x in data if (y := x * 2) > 4]\n    out.append([ys, y])\n    i = 0\n    while (i := i + 1) < 3:\n        out.append(i)\n    out.append([a := 5, a ** 2])\n    g = lambda: (z := 7) + z\n    out.append(g())\n    def h():\n        return n + 1\n    n = 10\n    out.append(h())\n    out.append(0 and (q := 1))\n    for n in [1, 2]:\n        pass\n    out.append(n)\n    n += 5\n    out.append(n)\n    return out\n",
	"def f():\n    if 0 and (x := 1):\n        pass\n    return x\n",
	"def f(x=3):\n    [(x := x + i) for i in range(3)]\n    return x\n",
	"def f():\n    g = lambda n: [(n := n * 2) for _ in range(3)] and n\n    return g(1)\n",
	"def f():\n    r = [[(t := i + j) for j in range(2)] for i in range(2)]\n    return [r, t]\n",
	"def f():\n    d = {k: (last := v * 2) for k, v in [('a', 1), ('b', 2)]}\n    return [d, last]\n",
	"def f():\n    a = (b := 1) or (c := 2)\n    return [a, b]\n",
	"def f():\n    a = (b := 1) or (c := 2)\n    return c\n",
	"def f():\n    d = {'a': 1, 'b': 2}\n    return [d[(k := 'a')], d[k := 'b'], k, len(s := 'abc'), s]\n",
	"def f():\n    g = lambda: n\n    (n := 1)\n    r = [g()]\n    n = 2\n    r.append(g())\n    return r\n",
	"def f():\n    x = 3\n    out = []\n    while (x := x - 1) > 0:\n        out.append(x)\n    else:\n        out.append('else')\n    return [out, x]\n",
	"def f():\n    (x := 1)\n    del x\n    return x\n",
	"def f():\n    (g := 1)\n    def g():\n        return 5\n    return g()\n",
	"def f():\n    (a := 1)\n    a, b = 2, 3\n    for (a, c) in [(4, 5)]:\n        pass\n    return [a, b, c]\n",
	"def f():\n    out = []\n    if 0 < (m := 5) < 10:\n        out.append(m)\n    out.append('y' if (p := m * 2) > 5 else (p := -1))\n    out.append(p)\n    out.append(('%s-%d' % ((s := 'h\u00e9llo')[1], (q := 3)), s, q))\n    return out\n",
	"def f():\n    [(last := x) for x in range(3)]\n    return last\n",
	"def f():\n    def g(n):\n        if (m := n - 1) > 0:\n            return g(m) + m\n        return 0\n    return [g(4), g(1)]\n",
	"def f():\n    return [sorted({q := 1, 2, q + 5}), [*(xs := [1, 2]), 3], xs, dict(a=(v := 1)), v]\n",
	"def f():\n    s = 0\n    for i in range(4):\n        if (h := i % 2) == 0:\n            continue\n        s += h + i\n    return [s, h]\n",
	"def f():\n    rows = ['a=1', 'b', 'c=3']\n    out = {}\n    for r in rows:\n        if (eq := r.find('=')) >= 0:\n            out[r[:eq]] = int(r[eq + 1:])\n    return out\n",
	"def f():\n    x = 5\n    def g():\n        return [(x := 9), x]\n    return [g(), x]\n",
	"def f():\n    x = 1\n    def g():\n        [(x := 2) for i in [1]]\n        return x\n    return [g(), x]\n",
	"def f():\n    g = lambda: x\n    if 0:\n        (x := 1)\n    return g()\n",
	"def f():\n    n = 0\n    (n := n + 1)\n    n *= 10\n    n -= 1\n    l = [1]\n    (l := l)\n    l += [2]\n    return [n, l]\n",
	"def f():\n    out = []\n    data = {'k': [1, 2]}\n    if (v := data.get('k')) is not None and (w := len(v)) == 2:\n        out.append([v, w])\n    return out\n",
	"def f():\n    return [(i, j) for i in range(3) if (j := i * i) % 2 == 0 if j > -1]\n",
	"def f():\n    x = 0\n    return [x := x + 1 for _ in range(3)] + [x]\n",
	"def f():\n    y = [[(acc := i) for i in range(n)] for n in range(1, 4)]\n    return [y, acc]\n",
	"def f():\n    return [lambda: (i := 1) for i in [1]][0]() \n",
	// a walrus in a generator expression whose name isn't used outside
	// it: the result can't differ from Python's
	"def f():\n    d = ['a', '', 'b']\n    return sum(1 for c in d if (t := c))\n",
	"def f():\n    d = [3, 0, 5]\n    return [any((w := c) > 4 for c in d), max(w2 * 2 for c in d if (w2 := c + 1) > 1)]\n",
	"def f():\n    d = [1, 2, 3]\n    return list((p := c) + p for c in d)\n",
	"def f():\n    g = lambda v: v * 2\n    return sum(g(n := v) for v in [1, 2])\n",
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
	"def f():\n    x = 1\n    del x\n    return x + 1\n",
	"def f():\n    for a, *b, c in [[1]]:\n        pass\n",
	"def f():\n    d = {}\n    del d[1:2]\n",
	"def f():\n    l = [1]\n    l.remove(2) if False else None\n    return l.index(3)\n",
	"def f():\n    x = 1\n    del x\n    return str(x)\n",
	"def f():\n    x = 1\n    del x\n    del x\n",
	"def f():\n    x = 1\n    def g():\n        return x\n    del x\n    return g()\n",
	"def f():\n    x = 1\n    g = lambda: [x]\n    del x\n    return g()\n",
	"def f():\n    if 0 and (x := 1):\n        pass\n    return x\n",
	"def f():\n    a = (b := 1) or (c := 2)\n    return c\n",
	"def f():\n    (x := 1)\n    del x\n    return x\n",
	"def f():\n    g = lambda: x\n    if 0:\n        (x := 1)\n    return g()\n",
	"V = 0 and (w := 1)\ndef f():\n    return w\n",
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

// TestDelNameWithoutValueFails: del of a name with no value (never
// assigned, deleted already, a global deleted in a function without
// global) raises in Python; gottp fails the macro or the block too
// (#407), though with Starlark's message where the name was never
// assigned.
func TestDelNameWithoutValueFails(t *testing.T) {
	for _, src := range []string{
		"def f():\n    del y\n",
		"def f():\n    del y\n    y = 1\n",
		"X = 1\ndef f():\n    del X\n",
		"def f():\n    x = 1\n    del x\n    del x\n",
		"X = 1\ndel X\ndef f():\n    return X\n",
		"X = 1\ndel X\ndel X\ndef f():\n    return 1\n",
		"del nothing\ndef f():\n    return 1\n",
	} {
		g, err := LoadStarlarkSource(src, PythonBuiltins())
		if err == nil {
			_, err = starlark.Call(&starlark.Thread{}, g["f"], nil, nil)
		}
		if err == nil {
			t.Errorf("%q: no error, want Python's NameError or UnboundLocalError", src)
		}
	}
}

// TestPythonSyntaxRefused checks the syntax the rewrite refuses rather
// than run differently (#377).
func TestPythonSyntaxRefused(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"def f(d):\n    a = d[2 ** 2] = 1\n    return a\n", "chained assignment"},
		{"def f(d):\n    d[2 ** 2] = b = 1\n    return b\n", "chained assignment"},
		{"def f(x):\n    if any((n := v) > 1 for v in x):\n        return n\n", "generator expression"},
		// the name is used outside the generator: read, in an f-string,
		// declared global, rebound, or the generator has a lambda
		{"def f(x):\n    s = sum(1 for v in x if (n := v))\n    return f'{n}'\n", "generator expression"},
		{"def f(x):\n    s = sum(1 for v in x if (n := v))\n    n = 1\n", "generator expression"},
		{"def f(x):\n    return list((lambda: n) for v in x if (n := v))\n", "generator expression"},
		{"def f(x):\n    return sum(1 for v in x if (n := v))\ndef g():\n    return n\n", "generator expression"},
		{"def f(x):\n    a, (b, *c) = x\n    return c\n", "starred target inside a target in brackets"},
		{"def f(x):\n    [(a, *b)] = x\n    return b\n", "starred target inside a target in brackets"},
		{"def f(x):\n    for (a, *b), c in x:\n        pass\n", "starred target inside a target in brackets"},
		{"def f(x):\n    return [b for a, [b, *c] in x]\n", "starred target inside a target in brackets"},
	} {
		_, err := LoadStarlarkSource(c.src, PythonBuiltins())
		var u *UnsupportedSyntaxError
		if !errors.As(err, &u) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), ":2:") {
			t.Errorf("%q: error %v, want an UnsupportedSyntaxError about %s on line 2", c.src, err, c.want)
		}
	}
}

// walrusSyntaxErrors are walruses Python's compiler rejects (PEP 572):
// gottp's compile fails on the same line, with Python's message unless
// msg is "" (where CPython's message depends on the statement around it).
var walrusSyntaxErrors = []struct {
	src  string
	line int
	msg  string
}{
	{"def f():\n    y := 1\n", 2, "invalid syntax"},
	{"def f():\n    x = y := 1\n", 2, "invalid syntax"},
	{"def f():\n    g(a=y:=1)\n", 2, "invalid syntax"},
	{"def f(a=y:=1):\n    pass\n", 1, "invalid syntax"},
	{"def f():\n    return lambda: y := 1\n", 2, ""},
	{"def f(a):\n    (a.b := 1)\n", 2, "cannot use assignment expressions with attribute"},
	{"def f(a):\n    (a[0] := 1)\n", 2, "cannot use assignment expressions with subscript"},
	{"def f():\n    ((a) := 1)\n", 2, "cannot use assignment expressions with name"},
	{"def f():\n    (True := 1)\n", 2, "cannot use assignment expressions with True"},
	{"def f():\n    (None := 1)\n", 2, "cannot use assignment expressions with None"},
	{"def f():\n    x := 1, 2\n", 2, "invalid syntax"},
	{"def f():\n    return x := 1\n", 2, "invalid syntax"},
	{"def f():\n    for i in y := [1]:\n        pass\n", 2, "invalid syntax"},
	{"def f():\n    assert x := 1\n", 2, "invalid syntax"},
	{"def f():\n    return {y := 1: 2}\n", 2, "invalid syntax"},
	{"def f():\n    return {1: y := 2}\n", 2, "invalid syntax"},
	{"def f(a):\n    return a[x := 1:2]\n", 2, "invalid syntax"},
	{"def f():\n    return [i := 0 for i in range(3)]\n", 2, "assignment expression cannot rebind comprehension iteration variable 'i'"},
	{"def f():\n    return [[(i := 1) for j in range(2)] for i in range(3)]\n", 2, "assignment expression cannot rebind comprehension iteration variable 'i'"},
	{"def f():\n    return [x for x in (y := [1])]\n", 2, "assignment expression cannot be used in a comprehension iterable expression"},
	{"def f():\n    return [x for x in [1] for z in (y := [1])]\n", 2, "assignment expression cannot be used in a comprehension iterable expression"},
	{"def f():\n    return [x for x in [1] if y := x]\n", 2, "invalid syntax"},
	{"def f():\n    x += y := 1\n", 2, "invalid syntax"},
	{"def f(x):\n    return [*x := []]\n", 2, "invalid syntax"},
	{"def f(b, c):\n    return b if c := 1 else c\n", 2, ""},
	{"def f(x):\n    return not x := 1\n", 2, ""},
	{"def f(a, b):\n    return (a or x := b)\n", 2, "cannot use assignment expressions with expression"},
	{"def f():\n    return [x for x in (lambda: (y := 1))()]\n", 2, "assignment expression cannot be used in a comprehension iterable expression"},
	{"def f():\n    (1 := 2)\n", 2, "cannot use assignment expressions with literal"},
	{"def f(g):\n    (g() := 1)\n", 2, "cannot use assignment expressions with function call"},
	{"def f(a, b):\n    return (a + b := 1)\n", 2, "cannot use assignment expressions with expression"},
	{"def f(a, b, x):\n    return a if b else x := 1\n", 2, ""},
	{"def f():\n    return [j for i in range(5) if (j := i) for j in range(3)]\n", 2, "comprehension inner loop cannot rebind assignment expression target 'j'"},
	{"def f():\n    return [x for x in [y for z in [1] if (q := 1)]]\n", 2, "assignment expression cannot be used in a comprehension iterable expression"},
	{"def f():\n    return [x for i in [1] for x in [1] if (i := 2)]\n", 2, "assignment expression cannot rebind comprehension iteration variable 'i'"},
	{"def f():\n    return [i for i in [1] if [(i := 2) for z in [1]]]\n", 2, "assignment expression cannot rebind comprehension iteration variable 'i'"},
	{"def f():\n    return [(i := 1) for i, j in [(1, 2)]]\n", 2, "assignment expression cannot rebind comprehension iteration variable 'i'"},
	{"def f(x := 1):\n    pass\n", 1, "invalid syntax"},
	{"def f():\n    (:= 1)\n", 2, "invalid syntax"},
	{"def f():\n    (x := )\n", 2, "invalid syntax"},
	{"def f(g, x):\n    return g(*x := [])\n", 2, "invalid syntax"},
}

// TestWalrusSyntaxErrors checks that a walrus Python rejects fails the
// compile as a SyntaxError (#407).
func TestWalrusSyntaxErrors(t *testing.T) {
	for _, c := range walrusSyntaxErrors {
		_, err := LoadStarlarkSource(c.src, PythonBuiltins())
		var se syntax.Error
		if !errors.As(err, &se) {
			t.Errorf("%q: error %v, want a syntax.Error", c.src, err)
			continue
		}
		if int(se.Pos.Line) != c.line || (c.msg != "" && se.Msg != c.msg) {
			t.Errorf("%q: %v, want line %d %q", c.src, err, c.line, c.msg)
		}
	}
}

// TestWalrusSyntaxErrorsDifferential checks walrusSyntaxErrors against
// Python 3.12's compiler.
func TestWalrusSyntaxErrorsDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	script := `import json, sys
out = []
for src in json.load(sys.stdin):
    try:
        compile(src, "<macro>", "exec")
        out.append([0, ""])
    except SyntaxError as e:
        out.append([e.lineno, e.msg])
print(json.dumps(out))
`
	var srcs []string
	for _, c := range walrusSyntaxErrors {
		srcs = append(srcs, c.src)
	}
	in, _ := json.Marshal(srcs)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(in)
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want [][2]interface{}
	if err := json.Unmarshal(stdout, &want); err != nil {
		t.Fatal(err)
	}
	for i, c := range walrusSyntaxErrors {
		line, msg := int(want[i][0].(float64)), want[i][1].(string)
		if line != c.line || (c.msg != "" && msg != c.msg) {
			t.Errorf("%q: Python line %d %q, table line %d %q", c.src, line, msg, c.line, c.msg)
		}
	}
}

// TestWalrusPlacesPythonAccepts checks that a walrus where Python's
// grammar allows one compiles (#407).
func TestWalrusPlacesPythonAccepts(t *testing.T) {
	for _, src := range []string{
		"def f(a, g):\n    if x := 1:\n        pass\n    elif y := 2:\n        pass\n    while z := 0:\n        pass\n    g(w := 1)\n    g(a, v := 1)\n    g(u := 1, a)\n    a[t := 0]\n    a[s := 0, 1]\n    return [(r := 1, 2), [q := 1, 2], {p := 1}, (o := lambda b, c=1: b), {n: (m := 1)}, [l := 1 for i in a]]\n",
		"def f(a):\n    if (n := len(a)) > 1 and (m := a[0]):\n        return [n, m]\n    return [x for x in a if (y := x) if y]\n",
		"def f():\n    return (x := 1 if True else 2)\n",
	} {
		if _, err := LoadStarlarkSource(src, PythonBuiltins()); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}
