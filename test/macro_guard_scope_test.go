package test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// TestMacroTopLevelNoCrash (PR #997 round 4, M1 and M2): a block's
// top-level code, run as the block is registered and again before each
// call, is checked as a macro's body is: a source it gives eval or
// Function nested past JSSourceNest, or a pattern nested past
// JSRegexpNest that it compiles, fails on gottp's limit, with the
// Sandbox and without. Only the block's own text, checked as it was
// registered, is trusted; what it ran wasn't checked at all, and goja's
// parser and regexp compile overflowed Go's stack. A // comment ends at
// U+2028 and U+2029 as at a newline, as goja's lexer ends it, so that a
// regexp literal after one is seen, and so is the nesting after one.
//
// A block whose own text nests too deeply fails the compile; one whose
// top-level code fails is refused as it is registered, and each parse
// fails with its error, naming the block (PR #997 round 7); a failure in
// the macro's body fails the parse on the limit.
func TestMacroTopLevelNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	const deepRe = "'('.repeat(2000000) + ')'.repeat(2000000)"
	for _, tc := range []struct {
		top, body, want string
	}{
		{`var s = "[".repeat(2000000) + "]".repeat(2000000); eval(s);`, "", "JSSourceNest"},
		{`(0, eval)("(".repeat(2000000) + "1" + ")".repeat(2000000));`, "", "JSSourceNest"},
		{`Function("return " + "[".repeat(2000000) + "]".repeat(2000000));`, "", "JSSourceNest"},
		{`function f() { eval("[".repeat(2000000) + "]".repeat(2000000)); } f();`, "", "JSSourceNest"},
		{"var re = eval(String.fromCharCode(47,97,47)); re.constructor(" + deepRe + ");", "", "JSRegexpNest"},
		{"var re = 1; // x\u2028re = /a/; re.constructor(" + deepRe + ");", "", "JSRegexpNest"},
		{"var re = 1; // x\u2029re = /a/; re.constructor(" + deepRe + ");", "", "JSRegexpNest"},
		{"", "var re = 1; // x\u2028re = /a/; re.constructor(" + deepRe + ");", "JSRegexpNest"},
		{"// x\u2028var d = " + strings.Repeat("(", 2000000) + "1" + strings.Repeat(")", 2000000) + ";", "", "JSSourceNest"},
		{"", "// x\u2029data.j = " + strings.Repeat("[", 2000000) + strings.Repeat("]", 2000000) + ";", "JSSourceNest"},
	} {
		for _, l := range stackLimits {
			name := tc.top + "|" + tc.body
			if len(name) > 100 {
				name = name[:100]
			}
			t.Run(fmt.Sprintf("%s %q", l.name, name), func(t *testing.T) {
				tmpl := "<macro language=\"js\">\n" + tc.top + "\nfunction m(data) { " + tc.body + " data.j = 1; return data; }\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
				ct, err := gottp.CompileTemplateWithOptions(tmpl, &gottp.CompileOptions{Sandbox: l.sandbox})
				if strings.HasPrefix(tc.top+tc.body, "//") {
					// The block's own text: the compile refuses it.
					if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, gottp.ErrMacroLimit) {
						t.Fatalf("compile: error %.300v, want the limit %s", err, tc.want)
					}
					return
				}
				if err != nil {
					t.Fatalf("compile: %.300v", err)
				}
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if tc.top != "" && (err == nil || !strings.Contains(err.Error(), `<macro language="js"> block 1`)) {
					// The block was refused: the parse fails, naming it.
					t.Fatalf("got %.200v, %.300v; want the block's error", res, err)
				}
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error %v, want the limit %s", err, tc.want)
				}
				if !errors.Is(err, gottp.ErrMacroLimit) {
					t.Errorf("error %v isn't ErrMacroLimit", err)
				}
			})
		}
	}
}

// TestMacroTopLevelValid (PR #997 round 4): a block's top-level code that
// evals, builds a Function or compiles a pattern a few hundred deep,
// and a // comment ended at U+2028, still run as plain goja runs them.
func TestMacroTopLevelValid(t *testing.T) {
	for _, tc := range []struct {
		top, body, want string
	}{
		{`var e = eval("(".repeat(3000) + "1" + ")".repeat(3000));`, "data.j = e;", "1"},
		{`var f = Function("return " + "[".repeat(3000) + "]".repeat(3000));`, "data.j = f().length;", "1"},
		{`var re = new RegExp("(".repeat(300) + "a" + ")".repeat(300));`, "data.j = re.test('a');", "true"},
		{"var re = 1; // x\u2028re = /a+/;", "data.j = re.exec('caab')[0];", "aa"},
		{"", "var re = 1; // x\u2028re = /b/; data.j = re.source;", "b"},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.40q sandbox %v", tc.top+tc.body, sandbox), func(t *testing.T) {
				tmpl := "<macro language=\"js\">\n" + tc.top + "\nfunction m(data) { " + tc.body + " return data; }\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
				ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, "j:"+tc.want) {
					t.Errorf("got %.300s, want j %v", got, tc.want)
				}
			})
		}
	}
}

// TestMacroJSONReviverNoCrash (PR #997 round 4, M4): a JSON.parse
// reviver that puts a value holding itself where the walk goes next
// fails the macro on Python's RecursionError once the walk is nested
// past 1,048,576 levels, the JSON text's own limit, with the Sandbox and
// without, even if the script catches it: goja's walk recursed in Go
// until the process ended.
//
// Each case walks the full 1,048,576 levels, a reviver call each: about
// 0.3 s, and 2.5 s under the race detector here, more on a slow runner.
// So each script runs in a child of its own (PR #997 round 6: the 20
// cases in one child took 38 s under the race detector here), and, as
// in TestMacroResultNestNoCrash, the Sandbox row runs with every
// other Sandbox limit at its default and a Timeout of a minute, so that
// it is the walk's limit, not the Timeout, that fails it, and the child
// and each case have more time under the race detector. (At the default
// Timeout, a walk that slow fails with ErrMacroLimit instead, as it
// should.)
func TestMacroJSONReviverNoCrash(t *testing.T) {
	childLimit, caseLimit := 2*time.Minute, 15*time.Second
	if raceEnabled {
		childLimit, caseLimit = 10*time.Minute, time.Minute
	}
	limits := append(stackLimits[:0:0], stackLimits...)
	for i := range limits {
		if limits[i].sandbox && limits[i].opts == nil {
			limits[i].name = "Sandbox, Timeout 1m"
			limits[i].opts = &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{Timeout: time.Minute, ParseTimeout: 2 * time.Minute}}
		}
	}
	const cyc = "var cyc = []; cyc[0] = cyc; "
	for i, body := range []string{
		cyc + `data.j = JSON.parse("[0,0]", function (k, v) { if (k === "0") this[1] = cyc; return v; });`,
		`var o = {}; o.a = o; data.j = JSON.parse('{"x":0,"y":0}', function (k, v) { if (k === "x") this.y = o; return v; });`,
		`var c = []; c[0] = new Proxy(c, {}); data.j = JSON.parse("[0,0]", function (k, v) { if (k === "0") this[1] = c; return v; });`,
		cyc + `try { JSON.parse("[0,0]", function (k, v) { if (k === "0") this[1] = cyc; return v; }); } catch (e) {} data.j = "caught";`,
	} {
		t.Run(fmt.Sprintf("script %d", i), func(t *testing.T) {
			if !stackChildFor(t, childLimit) {
				return
			}
			for _, l := range limits {
				name := body
				if len(name) > 120 {
					name = name[:120]
				}
				t.Run(l.name+" "+name, func(t *testing.T) {
					ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
					start := time.Now()
					res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
					if err == nil {
						t.Fatalf("no error: %.200v", res)
					}
					if !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") || !strings.Contains(err.Error(), "JSON values revived 1048576 deep") {
						t.Errorf("error %v, want the limit of JSON values revived", err)
					}
					if l.sandbox && (!errors.Is(err, gottp.ErrMacroLimit) || !errors.Is(err, gottp.ErrSandbox)) {
						t.Errorf("error %v isn't ErrMacroLimit and ErrSandbox", err)
					}
					if d := time.Since(start); d > caseLimit {
						t.Errorf("took %v, over %v", d, caseLimit)
					}
				})
			}
		})
	}
}

// TestMacroFlatSpecies (PR #997 round 4, M5): flat past JSJoinNest into
// a species' object that isn't an array checks only the elements flat
// wrote: a length of 1e12 runs as plain goja runs it, with the Sandbox
// and without, at the default Timeout, and an array left nested too deep
// fails whatever the object's length says. It runs in a child process:
// the scan up to the length ran in Go, past the Timeout, without end.
func TestMacroFlatSpecies(t *testing.T) {
	if !stackChild(t) {
		return
	}
	const species = "a.constructor = {}; a.constructor[Symbol.species] = function () { return %s; }; "
	for _, tc := range []struct {
		body, want string
	}{
		{"var a = [1, [2]]; " + fmt.Sprintf(species, "{length: 1e12}") + "var r = a.flat(Infinity); data.j = r.length + ',' + r[0] + r[1];", "1000000000000,12"},
		{"var a = [1, [2]]; " + fmt.Sprintf(species, "{length: 0}") + "var r = a.flat(Infinity); data.j = r.length + ',' + r[0] + r[1];", "0,12"},
		{"var c = [1]; for (var k = 0; k < 2000; k++) c = [c]; var a = [c]; " + fmt.Sprintf(species, "{length: 0}") + "data.j = a.flat(Infinity);", "arrays flattened 1000 deep"},
		{"var c = [1]; c.push(c); var a = [c]; " + fmt.Sprintf(species, "{}") + "data.j = a.flat(Infinity);", "arrays flattened 1000 deep"},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.60s sandbox %v", tc.body, sandbox), func(t *testing.T) {
				ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if strings.Contains(tc.want, "deep") {
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("got %.200v, %v; want the limit %s", res, err, tc.want)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, "j:"+tc.want) {
					t.Errorf("got %.300s, want j %v", got, tc.want)
				}
			})
		}
	}
}
