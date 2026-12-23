package macro

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// jsChildEnv names the test a child process (this test binary, run
// again) runs: inChild.
const jsChildEnv = "GOTTP_TEST_JSGUARD_CHILD"

// inChild runs t in a child process, as a test whose regression is a
// fatal Go stack overflow must, so that it can't end the test process
// (or hang it, past a minute): it reports whether this is the child,
// which then runs the test, with a Go stack of 64 MB (not 1 GB) so that
// a regression fails fast and small. The parent fails t on the child's
// failure, with its output.
func inChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(jsChildEnv) == t.Name() {
		debug.SetMaxStack(64 << 20)
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), jsChildEnv+"="+t.Name())
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	tail := string(out)
	if len(tail) > 4000 {
		tail = "..." + tail[len(tail)-4000:]
	}
	switch {
	case ctx.Err() != nil:
		t.Fatalf("the child didn't end within a minute:\n%s", tail)
	case err != nil:
		t.Fatalf("the child failed: %v\n%s", err, tail)
	case !strings.Contains(string(out), "--- PASS: "+t.Name()):
		t.Fatalf("the child didn't run %s:\n%s", t.Name(), tail)
	}
	return false
}

// The parser hook finds goja's source (jsParserLayout): if a goja
// update moves it, sources are no longer checked (#975), and this
// TestJSNativeFuncLayoutFound pins that the join guard swaps goja's own
// functions (no allocation per call): a goja update that moves the field
// falls back to wrappers, which this test catches.
func TestJSNativeFuncLayoutFound(t *testing.T) {
	if !jsNativeFuncLayout().found {
		t.Fatal("goja's native function layout not found: the join guard wraps instead")
	}
}

// fails.
func TestJSParserLayoutFound(t *testing.T) {
	if !jsParserLayout().found {
		t.Fatal("goja's parser layout isn't the one known: eval and Function sources aren't checked for nesting (#975)")
	}
	for _, src := range []string{"", "1", "var a = [1, 2];\n", strings.Repeat("x;", 5000)} {
		var got []string
		if _, err := goja.Parse("", src, jsParseHook(func(s string) { got = append(got, s) })); err != nil {
			t.Fatalf("%.20q: %v", src, err)
		}
		if len(got) != 1 || got[0] != src {
			t.Errorf("%.20q: the hook saw %.40q", src, got)
		}
	}
}

// withSourceNest runs f with JSSourceNest set to n, so a test's sources
// stay small.
func withSourceNest(t *testing.T, n int, f func()) {
	t.Helper()
	saved := JSSourceNest
	JSSourceNest = n
	defer func() { JSSourceNest = saved }()
	f()
}

// jsSourceNest counts brackets and unbroken chains of tokens, not what
// is inside strings, comments, template text or regular expressions, and
// a line that ends a statement starts the count again; a chain that
// nests across lines (if, else if, a call, a member, an operator at a
// line's end) still counts (#975).
func TestJSSourceNest(t *testing.T) {
	rep := strings.Repeat
	withSourceNest(t, 2000, func() {
		for _, tc := range []struct {
			name string
			src  string
			deep bool
		}{
			{"short, however deep", rep("(", 900), false},
			{"parens", rep("(", 1001) + "1" + rep(")", 1001), true},
			{"parens at the limit", rep("(", 999) + "1" + rep(")", 999), false},
			{"arrays", "x = " + rep("[", 1001) + rep("]", 1001), true},
			{"objects", "x = " + rep("{a:", 700) + "1" + rep("}", 700), true},
			{"template substitutions", "x = " + rep("`${", 1001) + "1" + rep("}`", 1001), true},
			{"template text", "x = `" + rep("(", 3000) + "`;", false},
			{"strings", "x = '" + rep("(", 3000) + "' + \"" + rep("[", 3000) + "\";", false},
			{"escaped quotes", "x = '\\'" + rep("(", 3000) + "';", false},
			{"line comment", "// " + rep("(", 3000) + "\nx = 1;", false},
			{"block comment", "/* " + rep("{", 3000) + " */ x = 1;", false},
			{"regular expressions", rep("x = /[(]((/.test(y);\n", 300), false},
			{"division", rep("x = a / (b) / (c);\n", 300), false},
			{"regular expression groups", "x = /" + rep("(", 2001) + "a" + rep(")", 2001) + "/;", true},
			{"regular expression groups in a class", "x = /[" + rep("(", 3000) + "]/;", false},
			{"regular expression escaped parens", "x = /" + rep("\\(", 3000) + "/;", false},
			{"regular expression sibling groups", "x = /" + rep("(a)", 3000) + "/;", false},
			{"siblings", "x = [" + rep("[1, 2], ", 1500) + "];", false},
			{"statements", rep("x = 1;", 1500), false},
			{"statements without semicolons", rep("x = a + b\n", 1500), false},
			{"blocks", rep("{ x = 1 }\n", 1500), false},
			{"functions", rep("function f(a) { return a + 1 }\n", 400), false},
			{"unary chain", "x = " + rep("!", 2500) + "1;", true},
			{"unary chain across lines", "x = " + rep("!\n", 2500) + "1;", true},
			{"binary chain across lines", "x = " + rep("1 +\n", 2500) + "1;", true},
			{"arrow chain", "x = " + rep("a=>", 1100) + "1;", true},
			{"if chain across lines", rep("if (1)\n", 2500) + "x = 1;", true},
			{"else if chain across lines", "if (1) {}" + rep("\nelse if (1) {}", 1500), true},
			{"while chain", rep("while (x)\n", 2500) + "x = 1;", true},
			{"label chain", rep("a:\n", 2500) + "x = 1;", true},
			{"member chain across lines", "x" + rep("\n.b", 2500), true},
			{"call chain across lines", "f" + rep("\n(1)", 2500), true},
			{"new chain", "x = " + rep("new ", 2500) + "f;", true},
			{"new chain past ASCII spaces", "x = " + rep("new\u00a0", 2500) + "f;", true},
			{"typeof chain", "x = " + rep("typeof ", 2500) + "f;", true},
			{"conditional chain", "x = " + rep("1 ? 1 : ", 1000) + "1;", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				at := jsSourceNest(tc.src)
				if (at >= 0) != tc.deep {
					t.Errorf("jsSourceNest = %d, want deep %v (%d bytes)", at, tc.deep, len(tc.src))
				}
				if at >= len(tc.src) {
					t.Errorf("offset %d past the source's %d bytes", at, len(tc.src))
				}
			})
		}
	})
}

// joinGuarded runs expr in a VM with the call guard and no memory
// checks, as a call without them runs, under a time limit.
func joinGuarded(t *testing.T, expr string, sandbox bool) (goja.Value, error) {
	t.Helper()
	vm := goja.New()
	g := newJSGuard(vm, sandbox)
	t.Cleanup(g.release)
	if err := g.guardJoins(); err != nil {
		t.Fatal(err)
	}
	vm.SetMaxCallStackSize(DefaultMaxDepth)
	timer := time.AfterFunc(10*time.Second, func() { vm.Interrupt(errors.New("timed out")) })
	defer timer.Stop()
	v, err := vm.RunString(expr)
	if e := g.err(); e != nil {
		return v, e
	}
	return v, err
}

// Without the memory checks, a join of an array inside itself, or of
// two inside each other, fails on the limit of arrays joined inside each
// other (JSJoinNest) quickly, even if the script catches it, as it does
// with the Sandbox; goja's own join recursed in Go until the process
// ended (#970). A join that recurses through a macro's own function (a
// toString, a getter) still stops on the call depth first, as before.
func TestJSGuardJoins(t *testing.T) {
	if !inChild(t) {
		return
	}
	cycles := []string{
		`(function () { var a = [1]; a.push(a); return a.join(); })()`,
		`(function () { var a = [1]; a.push(a); return String(a); })()`,
		`(function () { var a = [1]; a.push(a); return "" + a; })()`,
		`(function () { var a = [1]; a.push(a); return a.toLocaleString(); })()`,
		`(function () { var a = [1]; var b = [a, 2]; a.push(b); return String(a); })()`,
		`(function () { var a = [1]; var b = [a, 2]; a.push(b); return b.toLocaleString(); })()`,
		`(function () { var a = [1]; var p = new Proxy(a, {}); a.push(p); return p.join(); })()`,
		`(function () { var a = [1]; a.push(a); try { a.join(); } catch (e) {} return "caught"; })()`,
		`(function () { var a = [1]; a.push(a); var r; try { a.join(); } catch (e) { r = String(e); } return r; })()`,
		`(function () { var c = [1]; for (var k = 0; k < 10000; k++) c = [1, c]; return c.join(); })()`,
		`(function () { var c = [1]; for (var k = 0; k < 10000; k++) c = [1, c]; return c.toLocaleString(); })()`,
	}
	for _, sandbox := range []bool{false, true} {
		want := nestError(JSJoinNest, sandbox).Error()
		for _, expr := range cycles {
			t.Run(fmt.Sprintf("sandbox %v %s", sandbox, expr), func(t *testing.T) {
				start := time.Now()
				v, err := joinGuarded(t, expr, sandbox)
				if err == nil || err.Error() != want {
					t.Fatalf("gave %v, error %v; want %q", v, err, want)
				}
				if !errors.Is(err, ErrRecursion) {
					t.Errorf("%v isn't ErrRecursion", err)
				}
				if d := time.Since(start); d > 5*time.Second {
					t.Errorf("took %v", d)
				}
			})
		}
	}
	for _, expr := range []string{
		`(function () { var a = [1, 2]; Object.defineProperty(a, 1, {get: function () { return a.join("-"); }}); return a.join(); })()`,
		`(function () { var a = [1, {toString: function () { return a.join("-"); }}]; return a.join(); })()`,
		`(function () { var a = [1, {toLocaleString: function () { return a.toLocaleString(); }}]; return a.toLocaleString(); })()`,
	} {
		t.Run(expr, func(t *testing.T) {
			_, err := joinGuarded(t, expr, false)
			if _, ok := err.(*goja.StackOverflowError); !ok {
				t.Fatalf("%v (%T), want a StackOverflowError", err, err)
			}
		})
	}
}

// The guarded joins give what goja's own do, and look like them.
func TestJSGuardJoinsSame(t *testing.T) {
	for _, expr := range []string{
		`[1, [2, [3, null, undefined]], "x"].join()`,
		`[1, 2, 3].join("-")`,
		`[1, 2].join(undefined)`,
		`String([1, [2, 3]])`,
		`[1.5, new Date(0)].toLocaleString() === [1.5, new Date(0)].toLocaleString()`,
		`Array.prototype.join.call({length: 3, 0: "a", 2: "c"}, "+")`,
		`Array.prototype.toLocaleString.call({length: 2, 0: 1, 1: 2})`,
		`(function () { var c = [1]; for (var k = 0; k < 998; k++) c = [1, c]; return c.join().length; })()`,
		`[Array.prototype.join.name, Array.prototype.join.length, Array.prototype.toLocaleString.name, Array.prototype.toLocaleString.length].join()`,
		`String(Array.prototype.join) + String(Array.prototype.toLocaleString)`,
		`JSON.stringify(["join", "toLocaleString"].map(function (k) { var d = Object.getOwnPropertyDescriptor(Array.prototype, k); return [d.writable, d.enumerable, d.configurable]; }))`,
		`JSON.stringify(["name", "length"].map(function (k) { var d = Object.getOwnPropertyDescriptor(Array.prototype.join, k); return [d.writable, d.enumerable, d.configurable]; }))`,
		`Object.keys(Array.prototype).length`,
		`new Float64Array([1.5, 2]).join("|")`,
		`(function () { try { Array.prototype.join.call(null); } catch (e) { return e.name; } })()`,
		`(function () { try { new Array.prototype.join(); } catch (e) { return e.name; } })()`,
	} {
		t.Run(expr, func(t *testing.T) {
			plain, perr := goja.New().RunString(expr)
			got, err := joinGuarded(t, expr, false)
			if fmt.Sprint(perr) != fmt.Sprint(err) || perr == nil && !got.StrictEquals(plain) {
				t.Errorf("guarded %v, %v; goja's own %v, %v", got, err, plain, perr)
			}
		})
	}
}

// A source eval, Function or another compile path is given is checked
// before goja parses it; with the check the call fails loudly, even if
// the script catches it, and a source of usual size isn't scanned at
// all (#975).
func TestJSGuardSources(t *testing.T) {
	if !inChild(t) {
		return
	}
	withSourceNest(t, 2000, func() {
		deep := `"` + strings.Repeat("(", 1100) + "1" + strings.Repeat(")", 1100) + `"`
		for _, expr := range []string{
			"eval(" + deep + ")",
			"(0, eval)(" + deep + ")",
			"(function () { var x = 1; return eval(" + deep + "); })()",
			"Function(" + deep + ")",
			"new Function('a', " + deep + ")",
			"Object.getPrototypeOf(function* () {}).constructor(" + deep + ")",
			"Object.getPrototypeOf(async function () {}).constructor(" + deep + ")",
			"(function () { try { eval(" + deep + "); } catch (e) {} return 'caught'; })()",
		} {
			t.Run(expr[:30], func(t *testing.T) {
				_, err := joinGuarded(t, expr, false)
				if err == nil || !strings.Contains(err.Error(), "JSSourceNest") || !errors.Is(err, ErrLimit) {
					t.Fatalf("error %v, want the limit JSSourceNest", err)
				}
			})
		}
		// Within the limit, and a direct eval still sees the function's
		// own variables.
		v, err := joinGuarded(t, "(function () { var x = 41; return eval('x + ' + '('.repeat(500) + '1' + ')'.repeat(500)); })()", false)
		if err != nil || v.ToInteger() != 42 {
			t.Errorf("gave %v, %v; want 42", v, err)
		}
	})
}

// A registered source that nests too deeply fails as it is registered,
// before goja parses it (#975).
func TestJSRegisterSourceNest(t *testing.T) {
	if !inChild(t) {
		return
	}
	withSourceNest(t, 2000, func() {
		e := NewJavaScriptEngine()
		err := e.RegisterMacroSource("function m(d) { return " + strings.Repeat("[", 1100) + strings.Repeat("]", 1100) + "; }")
		if err == nil || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Fatalf("error %v, want the limit JSSourceNest", err)
		}
		// Its top-level code's joins are guarded too (#970).
		err = e.RegisterMacroSource("var a = [1]; a.push(a); a.join(); function m(d) { return d; }")
		if err == nil || !errors.Is(err, ErrRecursion) {
			t.Fatalf("error %v, want the limit of arrays joined", err)
		}
	})
}

// A block's top-level code is checked as a macro's body is: a source it
// gives eval or Function, or a pattern it compiles, nested past gottp's
// limits fails as the block is registered, and as a call runs the block,
// with the Sandbox and without; only the block's own text, checked as it
// was registered, isn't checked again (PR #997 round 4, M1). Before,
// the whole run was trusted, and goja's parser and regexp compile
// overflowed Go's stack. A // comment ends at U+2028 and U+2029, as
// goja's lexer ends it (M2).
func TestJSRegisterTopLevel(t *testing.T) {
	if !inChild(t) {
		return
	}
	const deepRe = "'('.repeat(2000000) + ')'.repeat(2000000)"
	for _, tc := range []struct{ src, want string }{
		{`var s = "[".repeat(2000000) + "]".repeat(2000000); eval(s);`, "JSSourceNest"},
		{`(0, eval)("(".repeat(2000000) + "1" + ")".repeat(2000000));`, "JSSourceNest"},
		{`Function("return " + "[".repeat(2000000) + "]".repeat(2000000));`, "JSSourceNest"},
		{`function f() { eval("[".repeat(2000000) + "]".repeat(2000000)); } f();`, "JSSourceNest"},
		{"var re = eval(String.fromCharCode(47,97,47)); re.constructor(" + deepRe + ");", "JSRegexpNest"},
		{"var re = 1; // x\u2028re = /a/; re.constructor(" + deepRe + ");", "JSRegexpNest"},
		{"var re = 1; // x\u2029re = /a/; re.constructor(" + deepRe + ");", "JSRegexpNest"},
		{"// x\u2028var d = " + strings.Repeat("(", 2000000) + "1" + strings.Repeat(")", 2000000) + ";", "JSSourceNest"},
	} {
		src := tc.src + "\nfunction m(d) { return d; }"
		name := tc.src
		if len(name) > 60 {
			name = name[:60]
		}
		t.Run(name, func(t *testing.T) {
			err := NewJavaScriptEngine().RegisterMacroSource(src)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, ErrLimit) {
				t.Fatalf("registered: error %.300v, want the limit %s", err, tc.want)
			}
			// As a call runs it: the block's text was checked as it was
			// registered, but what it runs is checked again.
			if tc.want == "JSSourceNest" && strings.HasPrefix(tc.src, "//") {
				return // the block's own text, refused as it is registered
			}
			for _, sandbox := range []bool{false, true} {
				vm := goja.New()
				g := newJSGuard(vm, sandbox)
				if err := g.guardJoins(); err != nil {
					t.Fatal(err)
				}
				_, err := g.run(src)
				if e := g.err(); e != nil {
					err = e
				}
				g.release()
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("run, sandbox %v: error %.300v, want the limit %s", sandbox, err, tc.want)
				}
			}
		})
	}
}
