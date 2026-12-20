package test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// resultNestTemplate is a group macro m, macro, run on one match.
func resultNestTemplate(macro string) string {
	return macro + "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
}

// TestMacroResultNestNoCrash (PR #997 round 2): a macro whose result, or
// whose data as it returns, nests dicts, lists, tuples, arrays or
// objects a million deep fails with Python's RecursionError, gottp's
// limit ResultNest (1,000), with the Sandbox and without: converting it
// to Go recursed until the process ended (with a 1 GB stack, it ran
// for minutes first). An Error or arguments object goja exported
// recursed the same way.
func TestMacroResultNestNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	const n = "1000000"
	macros := []string{
		jsMacro("var a = []; for (var i = 0; i < " + n + "; i++) a = [a]; data.j = a;"),
		jsMacro("var a = {}; for (var i = 0; i < " + n + "; i++) a = { a: a }; return a;"),
		jsMacro("var a = {}; for (var i = 0; i < " + n + "; i++) { var e = new Error('x'); e.a = a; a = e; } data.j = a;"),
		jsMacro("var a = /a/; for (var i = 0; i < " + n + "; i++) { var r = /b/; r.a = a; a = r; } data.j = [a];"),
		jsMacro("function f() { return arguments; } var a = 0; for (var i = 0; i < " + n + "; i++) a = f(a); data.j = a;"),
		pyMacro("    a = []\n    for i in range(" + n + "):\n        a = [a]\n    data['j'] = a"),
		pyMacro("    a = {}\n    for i in range(" + n + "):\n        a = {'a': a}\n    return a"),
		pyMacro("    a = ()\n    for i in range(" + n + "):\n        a = (a,)\n    data['j'] = [a]"),
	}
	for _, macro := range macros {
		for _, l := range stackLimits {
			name := macro[strings.Index(macro, "\n")+1:]
			if len(name) > 100 {
				name = name[:100]
			}
			t.Run(l.name+" "+name, func(t *testing.T) {
				ct := compileT(t, resultNestTemplate(macro), &gottp.CompileOptions{Sandbox: l.sandbox})
				start := time.Now()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				if !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") || !strings.Contains(err.Error(), "result nested 1000 deep, ResultNest") {
					t.Errorf("error %v, want the limit ResultNest", err)
				}
				// Python's RecursionError, as MaxDepth's, not ErrMacroLimit.
				if errors.Is(err, gottp.ErrMacroLimit) {
					t.Errorf("error %v is ErrMacroLimit", err)
				}
				if d := time.Since(start); d > 10*time.Second {
					t.Errorf("took %v", d)
				}
			})
		}
	}
}

// TestMacroResultNestValid (PR #997 round 2): a result nested 1,000
// deep, ResultNest, counting the data's dict, is converted as before,
// with the Sandbox and without; 1,001 deep fails. An Error, a RegExp and an arguments object
// convert as goja exported them.
func TestMacroResultNestValid(t *testing.T) {
	for _, tc := range []struct {
		name, macro string
		want        string // in the result; "" fails with ResultNest
	}{
		{"js arrays 1000", jsMacro("var a = 7; for (var i = 0; i < 999; i++) a = [a]; data.j = a;"), strings.Repeat("[", 999) + "7" + strings.Repeat("]", 999)},
		{"js arrays 1001", jsMacro("var a = 7; for (var i = 0; i < 1000; i++) a = [a]; data.j = a;"), ""},
		{"js objects 1000", jsMacro("var a = 7; for (var i = 0; i < 999; i++) a = { a: a }; data.j = a;"), strings.Repeat("map[a:", 999) + "7"},
		{"js objects 1001", jsMacro("var a = 7; for (var i = 0; i < 1000; i++) a = { a: a }; data.j = a;"), ""},
		{"js error", jsMacro("var e = new Error('m'); e.k = { x: [1, 'b'] }; data.j = e;"), "j:map[k:map[x:[1 b]]]"},
		{"js regexp", jsMacro("var r = /a/g; r.k = 'v'; data.j = r;"), "j:map[k:v]"},
		{"js arguments", jsMacro("function f() { return arguments; } data.j = f('a', { x: 'b' });"), "j:[a map[x:b]]"},
		{"py lists 1000", pyMacro("    a = 7\n    for i in range(999):\n        a = [a]\n    data['j'] = a"), strings.Repeat("[", 999) + "7" + strings.Repeat("]", 999)},
		{"py lists 1001", pyMacro("    a = 7\n    for i in range(1000):\n        a = [a]\n    data['j'] = a"), ""},
		{"py tuples 1000", pyMacro("    a = 7\n    for i in range(999):\n        a = (a,)\n    data['j'] = a"), strings.Repeat("[", 999) + "7" + strings.Repeat("]", 999)},
		{"py tuples 1001", pyMacro("    a = 7\n    for i in range(1000):\n        a = (a,)\n    data['j'] = a"), ""},
		{"py dicts 1001", pyMacro("    a = 7\n    for i in range(1000):\n        a = {'a': a}\n    data['j'] = a"), ""},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s sandbox %v", tc.name, sandbox), func(t *testing.T) {
				ct := compileT(t, resultNestTemplate(tc.macro), &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if tc.want == "" {
					if err == nil || !strings.Contains(err.Error(), "result nested 1000 deep, ResultNest") {
						t.Errorf("error %v, want the limit ResultNest", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, tc.want) {
					t.Errorf("got %.300s, want %.300s", got, tc.want)
				}
			})
		}
	}
}
