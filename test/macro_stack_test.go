package test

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

	"github.com/roc-ops/gottp"
)

// A JavaScript macro that would recurse on Go's stack without end, or
// too deep, fails with a macro error that names gottp's limit: never
// the fatal stack overflow that ended the host process, with or without
// the Sandbox, whatever the limits (#970, #975). The repros run in a
// child process (stackChild), so that a regression fails the test
// instead of ending the test binary.

// stackChildEnv names the test a child process runs: stackChild.
const stackChildEnv = "GOTTP_TEST_STACK_CHILD"

// stackChild runs t in a child process (this test binary, run again for
// t only) and reports whether this is the child, which then runs it,
// with a Go stack of 64 MB, not 1 GB, so that a regression fails fast
// and small. The parent fails t on the child's failure, or after a
// minute.
func stackChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(stackChildEnv) == t.Name() {
		debug.SetMaxStack(64 << 20)
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), stackChildEnv+"="+t.Name())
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

// stackLimits are the limit combinations each repro runs with.
var stackLimits = []struct {
	name    string
	sandbox bool
	opts    *gottp.ParseOptions
}{
	{"defaults", false, nil},
	{"every limit off", false, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: -1, Timeout: -1, ParseTimeout: -1, ParseAlloc: -1}}},
	{"ParseAlloc", false, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: 1 << 30}}},
	{"Sandbox", true, nil},
	{"Sandbox, every limit off", true, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: -1, Timeout: -1, ParseTimeout: -1, ParseAlloc: -1}}},
}

// TestMacroJoinCycleNoCrash (#970): a join of an array that holds
// itself, or of two that hold each other, and of arrays nested 10,000
// deep, fails the macro on Python's RecursionError, the limit of arrays
// joined inside each other (1,000), with the Sandbox and without, even
// if the script catches it. Without the Sandbox goja's join recursed in
// Go until the process ended.
func TestMacroJoinCycleNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	for _, body := range []string{
		"var a = [1]; a.push(a); data.j = a.join();",
		"var a = [1]; a.push(a); data.j = String(a);",
		"var a = [1]; a.push(a); data.j = a.toLocaleString();",
		"var a = [1]; a.push(a); data.j = 'x' + a;",
		"var a = [1], b = [a, 2]; a.push(b); data.j = String(a);",
		"var a = [1], b = [a, 2]; a.push(b); data.j = b.toLocaleString();",
		"var a = [1]; a.push(a); try { a.join(); } catch (e) {} data.j = 'caught';",
		"var c = [1]; for (var k = 0; k < 10000; k++) c = [1, c]; data.j = c.join();",
		"var c = [1]; for (var k = 0; k < 10000; k++) c = [1, c]; data.j = String(c);",
	} {
		for _, l := range stackLimits {
			t.Run(l.name+" "+body, func(t *testing.T) {
				ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
				start := time.Now()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				if !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") || !strings.Contains(err.Error(), "arrays joined 1000 deep") {
					t.Errorf("error %v, want the limit of arrays joined", err)
				}
				// Without the Sandbox it is Python's RecursionError only,
				// as a recursion past MaxDepth is; the Sandbox's own caps
				// are its limit too (#952).
				if l.sandbox && (!errors.Is(err, gottp.ErrMacroLimit) || !errors.Is(err, gottp.ErrSandbox)) {
					t.Errorf("error %v isn't ErrMacroLimit and ErrSandbox", err)
				}
				if d := time.Since(start); d > 10*time.Second {
					t.Errorf("took %v", d)
				}
			})
		}
	}
}

// TestMacroDeepSourceNoCrash (#975): JavaScript nested past
// JSSourceNest (300,000 brackets, past gottp's limit of 100,000) fails
// with a macro error naming the limit, whether it is the macro's source
// or a string the macro gives eval, Function or another function
// constructor; goja's parser and compiler overflowed Go's stack.
func TestMacroDeepSourceNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	deep := "'('.repeat(300000) + '1' + ')'.repeat(300000)"
	for _, body := range []string{
		"data.j = eval(" + deep + ");",
		"data.j = (0, eval)(" + deep + ");",
		"data.j = Function('return ' + " + deep + ")();",
		"data.j = new Function('a', 'return ' + " + deep + ")(1);",
		"data.j = Object.getPrototypeOf(function* () {}).constructor(" + deep + ");",
		"data.j = Object.getPrototypeOf(async function () {}).constructor(" + deep + ");",
		"try { eval(" + deep + "); } catch (e) {} data.j = 'caught';",
		"data.j = eval('[' + '[1, '.repeat(300000) + ']'.repeat(300001));",
		"data.j = eval('x => '.repeat(300000) + '1');",
		"data.j = eval('/' + '('.repeat(600000) + 'a' + ')'.repeat(600000) + '/');",
	} {
		for _, l := range stackLimits {
			t.Run(l.name+" "+body, func(t *testing.T) {
				ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
				if !strings.Contains(err.Error(), "JavaScript source nested too deeply") || !strings.Contains(err.Error(), "JSSourceNest") {
					t.Errorf("error %v, want the limit JSSourceNest", err)
				}
				if !errors.Is(err, gottp.ErrMacroLimit) {
					t.Errorf("error %v isn't ErrMacroLimit", err)
				}
			})
		}
	}
	for _, src := range []string{
		"function m(data) { data.j = " + strings.Repeat("(", 300000) + "1" + strings.Repeat(")", 300000) + "; return data; }",
		"function m(data) { data.j = " + strings.Repeat("[", 300000) + strings.Repeat("]", 300000) + "; return data; }",
		"function m(data) { data.j = " + strings.Repeat("!", 3000000) + "1; return data; }",
		"function m(data) { data.j = /" + strings.Repeat("(", 600000) + "a" + strings.Repeat(")", 600000) + "/; return data; }",
	} {
		for _, lang := range []string{"js", "javascript"} {
			for _, sandbox := range []bool{false, true} {
				t.Run(fmt.Sprintf("macro source %s %.20s sandbox %v", lang, src[19:], sandbox), func(t *testing.T) {
					// The compile refuses the block, as it does a Starlark
					// block gottp refuses: registration's errors are
					// skipped at parse time.
					_, err := gottp.CompileTemplateWithOptions("<macro language=\""+lang+"\">\n"+src+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
					if err == nil || !strings.Contains(err.Error(), "JSSourceNest") {
						t.Errorf("error %v, want the limit JSSourceNest", err)
					}
					if !errors.Is(err, gottp.ErrMacroLimit) {
						t.Errorf("error %v isn't ErrMacroLimit", err)
					}
				})
			}
		}
	}
}

// TestMacroDeepSourceValid (#975): a macro, or eval of a source, nested
// a few thousand levels still runs, with the Sandbox and without.
func TestMacroDeepSourceValid(t *testing.T) {
	const d = 3000
	for _, tc := range []struct {
		name, body string
		want       interface{}
	}{
		{"parens", "data.j = " + strings.Repeat("(", d) + "1" + strings.Repeat(")", d) + ";", "1"},
		{"arrays", "data.j = JSON.stringify(" + strings.Repeat("[", d) + strings.Repeat("]", d) + ").length;", fmt.Sprint(2 * d)},
		{"functions", "data.j = typeof " + strings.Repeat("function () { return ", d) + "1" + strings.Repeat("; }", d) + ";", "function"},
		{"eval", "data.j = eval('('.repeat(" + fmt.Sprint(d) + ") + '1' + ')'.repeat(" + fmt.Sprint(d) + "));", "1"},
		{"Function", "data.j = Function('return ' + '['.repeat(" + fmt.Sprint(d) + ") + ']'.repeat(" + fmt.Sprint(d) + "))().length;", "1"},
		{"strings and comments", "/* " + strings.Repeat("(", 200000) + " */ data.j = '" + strings.Repeat("[", 200000) + "'.length;", "200000"},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s sandbox %v", tc.name, sandbox), func(t *testing.T) {
				ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, "j:"+fmt.Sprint(tc.want)) {
					t.Errorf("got %.300s, want j %v", got, tc.want)
				}
			})
		}
	}
}
