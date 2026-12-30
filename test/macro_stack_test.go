package test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strconv"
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
	return stackChildFor(t, time.Minute)
}

// stackChildFor is stackChild with the child given limit, not a minute.
func stackChildFor(t *testing.T, limit time.Duration) bool {
	t.Helper()
	return stackChildStack(t, limit, 64<<20)
}

// stackChildStack is stackChildFor with a Go stack of stack bytes, or Go's
// default (1 GB) for 0: a test that valid input runs needs the stack a
// host has, as a race build's frames are larger.
func stackChildStack(t *testing.T, limit time.Duration, stack int) bool {
	t.Helper()
	if os.Getenv(stackChildEnv) == t.Name() {
		if stack > 0 {
			debug.SetMaxStack(stack)
		}
		return true
	}
	runStackChild(t, t.Name(), t.Name(), limit)
	return false
}

// stackChildParts runs t in n child processes, one after another, each
// running part i of t only, with a Go stack of 64 MB, and each within
// limit: a test with many slow repros splits them so that no child runs
// long on a slow runner (one with -race). It reports the part this child
// runs, or -1 in the parent, which has run them all.
func stackChildParts(t *testing.T, n int, limit time.Duration) int {
	t.Helper()
	return stackChildPartsStack(t, n, limit, 64<<20)
}

// stackChildPartsStack is stackChildParts with a Go stack of stack
// bytes, or Go's default (1 GB) for 0. Its callers' even parts run
// without the Sandbox and odd parts with it: under -race only the
// Sandbox's parts run, as in stackChildPartsSandbox, and the runs
// without -race cover the rest (PR #997 round 15, so that the race job
// stays well in its time on a slow runner).
func stackChildPartsStack(t *testing.T, n int, limit time.Duration, stack int) int {
	t.Helper()
	if v, ok := strings.CutPrefix(os.Getenv(stackChildEnv), t.Name()+"#"); ok {
		part, err := strconv.Atoi(v)
		if err != nil || part < 0 || part >= n {
			t.Fatalf("bad part %q", v)
		}
		if stack > 0 {
			debug.SetMaxStack(stack)
		}
		return part
	}
	name := t.Name()
	for i := 0; i < n; i++ {
		if raceEnabled && i%2 == 0 {
			continue
		}
		t.Run(fmt.Sprintf("part %d", i), func(t *testing.T) {
			runStackChild(t, name, fmt.Sprintf("%s#%d", name, i), limit)
		})
	}
	return -1
}

// stackChildPartsSandbox is stackChildPartsStack for a test whose even
// parts run without the Sandbox and odd parts with it, its children
// run side by side (PR #997 round 11, so that the race job stays in
// its time): under -race, where each takes many times as long, only
// the Sandbox's parts run, and the runs without -race cover the rest.
func stackChildPartsSandbox(t *testing.T, n int, limit time.Duration, stack int) int {
	t.Helper()
	if v, ok := strings.CutPrefix(os.Getenv(stackChildEnv), t.Name()+"#"); ok {
		part, err := strconv.Atoi(v)
		if err != nil || part < 0 || part >= n {
			t.Fatalf("bad part %q", v)
		}
		if stack > 0 {
			debug.SetMaxStack(stack)
		}
		return part
	}
	name := t.Name()
	for i := 0; i < n; i++ {
		if raceEnabled && i%2 == 0 {
			continue
		}
		t.Run(fmt.Sprintf("part %d", i), func(t *testing.T) {
			t.Parallel()
			runStackChild(t, name, fmt.Sprintf("%s#%d", name, i), limit)
		})
	}
	return -1
}

// stackLimitHalf is stackLimitHalves[h], but under -race only its first
// combination: the runs without -race cover the rest.
func stackLimitHalf(h int) []stackLimit {
	if raceEnabled {
		return stackLimitHalves[h][:1]
	}
	return stackLimitHalves[h]
}

// runStackChild runs test name in a child process, with stackChildEnv
// set to env, and fails t on the child's failure, or after limit (three
// times limit under -race, where a child runs several times slower, and
// slower again beside others on a slow runner: PR #997 round 15).
func runStackChild(t *testing.T, name, env string, limit time.Duration) {
	t.Helper()
	if raceEnabled {
		limit *= 3
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(name)+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), stackChildEnv+"="+env)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	tail := string(out)
	if len(tail) > 4000 {
		tail = "..." + tail[len(tail)-4000:]
	}
	switch {
	case ctx.Err() != nil:
		t.Fatalf("the child didn't end within %v:\n%s", limit, tail)
	case err != nil:
		t.Fatalf("the child failed: %v\n%s", err, tail)
	case !strings.Contains(string(out), "--- PASS: "+name):
		t.Fatalf("the child didn't run %s:\n%s", name, tail)
	}
}

// stackLimit is a limit combination a repro runs with.
type stackLimit struct {
	name    string
	sandbox bool
	opts    *gottp.ParseOptions
}

// stackLimitHalves are stackLimits without the Sandbox, then with it.
var stackLimitHalves = [2][]stackLimit{stackLimits[:3], stackLimits[3:]}

// stackLimits are the limit combinations each repro runs with.
var stackLimits = []stackLimit{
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
	deep := "'('.repeat(300000) + '1' + ')'.repeat(300000)"
	// Each group runs in a child of its own, without the Sandbox and then
	// with it (stackChildParts).
	evals := [][]string{{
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
	}, {
		// PR #997 round 6: JavaScript ends a class at its first ].
		"data.j = eval('/[0-[]' + '('.repeat(600000) + 'a' + ')'.repeat(600000) + '/');",
		"data.j = eval('/[!--[]' + '('.repeat(600000) + 'a' + ')'.repeat(600000) + '/');",
	}, {
		// PR #997 round 7: regexp2 reads [:b:] and \c] as taking their
		// ], so these nest it one class per "-[".
		"data.j = eval('/(?=a)[a-' + '[[:b:]a-'.repeat(1000000) + '[c' + ']'.repeat(1000001) + '/').test('c');",
	}, {
		"data.j = eval('/(?=a)[a-' + '[\\\\c]a-'.repeat(1000000) + '[c' + ']'.repeat(1000001) + '/').test('c');",
		"data.j = eval('/(?=a)' + '[-'.repeat(1000000) + 'a' + ']'.repeat(1000000) + '/').test('a');",
	}}
	blocks := [][]string{{
		"function m(data) { data.j = " + strings.Repeat("(", 300000) + "1" + strings.Repeat(")", 300000) + "; return data; }",
		"function m(data) { data.j = " + strings.Repeat("[", 300000) + strings.Repeat("]", 300000) + "; return data; }",
		"function m(data) { data.j = " + strings.Repeat("!", 3000000) + "1; return data; }",
		"function m(data) { data.j = /" + strings.Repeat("(", 600000) + "a" + strings.Repeat(")", 600000) + "/; return data; }",
		"function m(data) { data.j = /(?=a)" + strings.Repeat("[-", 1000000) + "a" + strings.Repeat("]", 1000000) + "/.test('a'); return data; }",
	}, {
		"function m(data) { data.j = /[0-[]" + strings.Repeat("(", 600000) + "a" + strings.Repeat(")", 600000) + "/; return data; }",
		"function m(data) { data.j = /[!--[]" + strings.Repeat("(", 600000) + "a" + strings.Repeat(")", 600000) + "/; return data; }",
	}, {
		"function m(data) { data.j = /(?=a)[a-" + strings.Repeat("[[:b:]a-", 1000000) + "[c" + strings.Repeat("]", 1000001) + "/.test('c'); return data; }",
	}, {
		"function m(data) { data.j = /(?=a)[a-" + strings.Repeat(`[\c]a-`, 1000000) + "[c" + strings.Repeat("]", 1000001) + "/.test('c'); return data; }",
	}}
	part := stackChildParts(t, 2*(len(evals)+len(blocks)), time.Minute)
	if part < 0 {
		return
	}
	group, sandbox := part/2, part%2 == 1
	if group < len(evals) {
		stackReproLimits(t, evals[group], stackLimitHalves[part%2], 0, func(t *testing.T, _ bool, err error) {
			if !strings.Contains(err.Error(), "JavaScript source nested too deeply") || !strings.Contains(err.Error(), "JSSourceNest") {
				t.Errorf("error %v, want the limit JSSourceNest", err)
			}
			if !errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("error %v isn't ErrMacroLimit", err)
			}
		})
		return
	}
	for _, src := range blocks[group-len(evals)] {
		for _, lang := range []string{"js", "javascript"} {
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

// TestMacroRegexpAfterBraceNoCrash (PR #997 round 10): a regular
// expression literal where goja reads one but gottp's scan read a
// division (after a block's }, a function or class declaration's, an
// arrow function's {} body, a prefix ++, a declared name or break's
// label at a line's end) was never counted, so a deep one overflowed
// Go's stack: in regexp2 as the macro ran it (classes subtracted from
// classes, '[!-[' a level), or in goja's parser as it compiled
// (groups). Each fails the compile with gottp's limit, in a block and in
// an eval, Function or indirect eval, with the Sandbox and without.
func TestMacroRegexpAfterBraceNoCrash(t *testing.T) {
	const n = 1000000
	class := "[" + strings.Repeat("'[!-[';", n) + "c]"
	group := strings.Repeat("'(';", n) + "a" + strings.Repeat("')';", n)
	forms := []string{
		"{} /",
		"function g() {}\n/",
		"var f = () => {}\n/",
		"if (1) {}\n/",
		"class K {}\n/",
		"var a\n/",
		"var q = ++/",
	}
	const keep = "var saved; RegExp.prototype.keep = function () { saved = this; return this; }; "
	const run = " saved.lastIndex = 1; data.j = String(saved.exec('xc')); return data; }"
	var execs, compiles []string
	for _, f := range forms {
		execs = append(execs, "function m(data) { "+keep+f+class+"/y.keep().lastIndex;"+run)
		compiles = append(compiles, "function m(data) { "+f+group+"/.lastIndex; data.j = 'ran'; return data; }")
	}
	compiles = append(compiles,
		"function m(data) { l: for (;;) { break l\n/"+group+"/; } data.j = 'ran'; return data; }",
		"{} /"+group+"/;\nfunction m(data) { data.j = 'ran'; return data; }")
	names := append(forms[:len(forms):len(forms)], "break l\n/", "top level {} /")
	b := "var b = '[' + \"'[!-[';\".repeat(1000000) + 'c]'; "
	g := "var g = \"'(';\".repeat(1000000) + 'a' + \"')';\".repeat(1000000); "
	evals := []string{
		keep + b + "eval('{} /' + b + '/y.keep();');" + strings.TrimSuffix(run, " return data; }"),
		g + "eval('{} /' + g + '/;'); data.j = 'ran';",
		g + "(0, eval)('if (1) {}\\n/' + g + '/;'); data.j = 'ran';",
		g + "new Function('var f = () => {}\\n/' + g + '/;')(); data.j = 'ran';",
	}
	// Each group runs in a child of its own, side by side, without the
	// Sandbox and with it (under -race, with it only;
	// stackChildPartsSandbox): blocks as the macro runs them, blocks as
	// goja compiles them, and evals.
	blocks := [][]string{execs, compiles}
	part := stackChildPartsSandbox(t, 2*(len(blocks)+1), time.Minute, 64<<20)
	if part < 0 {
		return
	}
	group2, sandbox := part/2, part%2 == 1
	limit := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "JavaScript source nested too deeply") || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("error %v, want the limit JSSourceNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %v isn't ErrMacroLimit", err)
		}
	}
	if group2 == len(blocks) {
		stackReproLimits(t, evals, stackLimitHalf(part%2), 0, func(t *testing.T, _ bool, err error) { limit(t, err) })
		return
	}
	for i, src := range blocks[group2] {
		t.Run(fmt.Sprintf("%q sandbox %v", names[i], sandbox), func(t *testing.T) {
			ct, err := gottp.CompileTemplateWithOptions("<macro language=\"js\">\n"+src+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
			if err == nil {
				// A regression: the parse runs the block (and crashed).
				var res interface{}
				res, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				t.Fatalf("the compile passed; the parse gave %.200v, %v", res, err)
			}
			limit(t, err)
		})
	}
}

// TestMacroDivisionAfterBraceValid (PR #997 round 10): a / that goja
// reads as a division, after an object literal's }, a template's, a
// function or class expression's or a value at a line's end, still
// divides, with the Sandbox and without, and a big source (past 100,000
// bytes, so scanned) runs. It guards against over-counting only: gottp's
// scan reads each such / both ways (PR #997 round 11), and a / misread
// as a regular expression fails nothing here unless the count passes the
// limit; TestMacroRegexpQuirkNoCrash and internal/macro's tests guard
// the count.
func TestMacroDivisionAfterBraceValid(t *testing.T) {
	pad := "/* " + strings.Repeat("x", 100000) + " */ "
	for _, tc := range []struct{ body, want string }{
		{"var a = {} / 2; data.j = String(a);", "NaN"},
		{"var x = 2; data.j = String(({}) / x / 1);", "NaN"},
		{"var y = 2, z = 3; var x = {a: 6}.a / y / z; data.j = String(x + ({a: 1} / y / z));", "NaN"},
		{"var y = 2, z = 3; data.j = String({a: 6}.a / y / z);", "1"},
		{"var y = 2; data.j = String(`${4}` / y / 1);", "2"},
		{"var y = 2; data.j = String(`${ {a: 4}.a }` / y / 1);", "2"},
		{"var y = 2; data.j = String(function () {} / y / 1);", "NaN"},
		{"var y = 2; data.j = String(class {} / y / 1);", "NaN"},
		{"var y = 2; data.j = String((() => {}) / y / 1);", "NaN"},
		{"var y = 2, w = 6\n/ y / 3; data.j = String(w);", "1"},
		{"var o = { m() { return 8; } }, y = 2; data.j = String(o.m() / y / 2);", "2"},
		{"var a = 8, y = 2; a++\n/ y / 2; data.j = String(a);", "9"},
		{"var y = 2; data.j = String({ get: 6 }.get / y / 3);", "1"},
		{"var y = 2, of = 6; data.j = String(of / y / 3);", "1"},
		{"var a = {return: 6, default: 6}, y = 2; data.j = String(a.return / y / 3 + a?.default / y / 3);", "2"},
		{"var y = 2, let = 6, yield = 6, await = 6; data.j = String(let / y / 3 + yield / y / 3 + await / y / 3);", "3"},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.40s sandbox %v", tc.body, sandbox), func(t *testing.T) {
				ct := compileT(t, jsMacro(pad+tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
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

// TestMacroDeepSourceValid (#975): a macro, or eval of a source, nested
// a few thousand levels still runs, with the Sandbox and without.
func TestMacroDeepSourceValid(t *testing.T) {
	const d = 3000
	for _, tc := range []struct {
		name, body string
		want       interface{}
	}{
		{"parens", "data.j = " + strings.Repeat("(", d) + "1" + strings.Repeat(")", d) + ";", "1"},
		{"arrays", "var x = " + strings.Repeat("[", d) + strings.Repeat("]", d) + ", n = 0; while (x.length) { x = x[0]; n++; } data.j = n;", fmt.Sprint(d - 1)},
		{"functions", "data.j = typeof " + strings.Repeat("function () { return ", d) + "1" + strings.Repeat("; }", d) + ";", "function"},
		{"eval", "data.j = eval('('.repeat(" + fmt.Sprint(d) + ") + '1' + ')'.repeat(" + fmt.Sprint(d) + "));", "1"},
		{"Function", "data.j = Function('return ' + '['.repeat(" + fmt.Sprint(d) + ") + ']'.repeat(" + fmt.Sprint(d) + "))().length;", "1"},
		{"strings and comments", "/* " + strings.Repeat("(", 200000) + " */ data.j = '" + strings.Repeat("[", 200000) + "'.length;", "200000"},
		// PR #997 round 6: a class JavaScript ends at its first ].
		{"class [0-[]", "var r = new RegExp('[0-[]' + '('.repeat(300) + 'b' + ')'.repeat(300)); data.j = r.test('0b') + '|' + r.test('[b') + '|' + /[0-[]x/.test('Ax') + '|' + /[0-[](((b)))/.test('-b');", "true|true|true|false"},
		{"class [!--[] regexp2", "var r = new RegExp('(?=a)\\\\1(a)[!--[]' + '('.repeat(5) + 'b' + ')'.repeat(5)); data.j = r.test('ab') + '|' + r.test('a[b');", "false|true"},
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

// stackRepro runs each body, as a group macro, with each of stackLimits,
// and checks its error with check.
func stackRepro(t *testing.T, bodies []string, check func(t *testing.T, sandbox bool, err error)) {
	t.Helper()
	stackReproLimits(t, bodies, stackLimits, 10*time.Second, check)
}

// stackReproLimits is stackRepro with limits, failing a parse that takes
// longer than took, unless it is 0.
func stackReproLimits(t *testing.T, bodies []string, limits []stackLimit, took time.Duration, check func(t *testing.T, sandbox bool, err error)) {
	t.Helper()
	for _, body := range bodies {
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
				check(t, l.sandbox, err)
				if d := time.Since(start); took > 0 && d > took {
					t.Errorf("took %v", d)
				}
			})
		}
	}
}

// TestMacroRegexpNestNoCrash (#975, PR #997 rounds 1 and 4): a pattern
// nested past JSRegexpNest (250,000 groups or subtracted classes), compiled as the
// macro runs, fails the macro on gottp's limit, by each way a script
// compiles one: goja's compile overflowed Go's stack. 1,000,000 deep is
// past what the child's 64 MB stack holds, so a regression crashes it.
// A class subtracted from a class ([a-[b]], which regexp2 parses
// recursively) is a level too.
func TestMacroRegexpNestNoCrash(t *testing.T) {
	const deep = "var p = '('.repeat(1000000) + 'a' + ')'.repeat(1000000); "
	const sub = "var p = '(?=a)\\\\1(a)' + '[!-'.repeat(1000000) + '!' + ']'.repeat(1000000); "
	const posix = "var p = '(?=a)[a-' + '[[:b:]a-'.repeat(1000000) + '[c' + ']'.repeat(1000001); "
	const ctl = "var p = '(?=a)[a-' + '[\\\\c]a-'.repeat(1000000) + '[c' + ']'.repeat(1000001); "
	const subD = "var p = '(?=a)\\\\1(a)[' + '\\\\d-['.repeat(1000000) + '!' + ']'.repeat(1000001); "
	// Each group runs in a child of its own, without the Sandbox and then
	// with it (stackChildParts).
	groups := [][]string{{
		sub + "data.j = new RegExp(p).test('a');",
		subD + "data.j = new RegExp(p).test('a');",
		sub + "data.j = 'a'.match(p);",
	}, {
		deep + "data.j = new RegExp(p);",
		deep + "data.j = RegExp(p, 'g');",
		deep + "data.j = new RegExp({ toString: function () { return p; } });",
		deep + "data.j = new RegExp({ [Symbol.match]: true, source: p, flags: 'i' });",
		deep + "data.j = Reflect.construct(RegExp, [p]);",
		deep + "class R extends RegExp {} data.j = new R(p);",
		deep + "data.j = /a/.constructor(p);",
		deep + "data.j = Object.getPrototypeOf(/a/).constructor(p);",
		deep + "data.j = /a/.compile(p);",
		deep + "data.j = /a/.compile({ toString: function () { return p; } });",
		deep + "data.j = 'a'.match(p);",
		deep + "data.j = 'a'.match({ toString: function () { return p; } });",
		deep + "data.j = 'a'.search(p);",
		deep + "data.j = [...'a'.matchAll(p)];",
		deep + "data.j = [...'a'.matchAll({ toString: function () { return p; } })];",
		deep + "data.j = RegExp.prototype[Symbol.split].call({ constructor: { [Symbol.species]: RegExp }, flags: '', toString: function () { return p; } }, 'a');",
		deep + "data.j = 'a'.replace(new RegExp(p), 'b');",
		deep + "data.j = 'a'.replaceAll(new RegExp(p, 'g'), 'b');",
		deep + "data.j = 'a'.split(new RegExp(p));",
		deep + "try { new RegExp(p); } catch (e) {} data.j = 'caught';",
		deep + "data.j = eval('new RegExp(p)');",
		// PR #997 round 6: JavaScript ends a class at its first ], so
		// the groups after [0-[] nest goja's own parser.
		"var p = '[0-[]' + '('.repeat(1000000) + 'b' + ')'.repeat(1000000); data.j = new RegExp(p);",
		"var p = '[!--[]' + '('.repeat(1000000) + 'b' + ')'.repeat(1000000); data.j = new RegExp(p);",
		"var p = '(?=a)\\\\1(a)[0-[]' + '('.repeat(1000000) + 'b' + ')'.repeat(1000000); data.j = new RegExp(p);",
		// PR #997 round 7: regexp2 reads [:b:] and \c] as taking their
		// ], and a - first in a class before [ as a range's start, so
		// each "-[" here opens a class in a class.
	}, {
		posix + "data.j = new RegExp(p).test('c');",
	}, {
		posix + "data.j = 'c'.match(p);",
	}, {
		ctl + "data.j = new RegExp(p).test('c');",
		"var p = '(?=a)' + '[-'.repeat(1000000) + 'a' + ']'.repeat(1000000); data.j = new RegExp(p).test('a');",
		"var p = '(?=a)' + '[^-'.repeat(1000000) + 'a' + ']'.repeat(1000000); data.j = new RegExp(p).test('a');",
	}}
	part := stackChildParts(t, 2*len(groups), time.Minute)
	if part < 0 {
		return
	}
	stackReproLimits(t, groups[part/2], stackLimitHalves[part%2], 10*time.Second, func(t *testing.T, sandbox bool, err error) {
		if !strings.Contains(err.Error(), "regular expression nested too deeply") || !strings.Contains(err.Error(), "JSRegexpNest") {
			t.Errorf("error %v, want the limit JSRegexpNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %v isn't ErrMacroLimit", err)
		}
	})
}

// TestMacroRegexpNestValid (PR #997 round 7): a pattern under
// JSRegexpNest by each parser's count compiles and runs, Sandbox on and
// off: regexp2 doesn't nest groups in Go, so 200,000 groups around
// 200,000 classes in classes is under both counts, and "-[" before a ]
// opens no class that can hold another.
func TestMacroRegexpNestValid(t *testing.T) {
	// Go's default stack: under -race, regexp2's 200,000 subtracted
	// classes need more than 64 MB.
	if !stackChildStack(t, 2*time.Minute, 0) {
		return
	}
	// A race build runs goja's compile of these patterns several times
	// slower, near the Sandbox's default Timeout (2s) on a slow runner, so
	// the Sandbox's row there has a Timeout of 30s.
	limits := stackLimits
	if raceEnabled {
		limits = append(stackLimits[:0:0], stackLimits...)
		for i := range limits {
			if limits[i].sandbox && limits[i].opts == nil {
				limits[i] = stackLimit{"Sandbox, Timeout 30s", true, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{Timeout: 30 * time.Second}}}
			}
		}
	}
	for _, body := range []string{
		"var p = '(?=a)\\\\1(a)' + '('.repeat(200000) + '[!-'.repeat(200000) + '!' + ']'.repeat(200000) + ')'.repeat(200000); data.j = String(new RegExp(p).test('a'));",
		"var p = '(?=a)' + '[!--[]'.repeat(300000); data.j = String(new RegExp(p).test('a'));",
		"var p = '(?=a)' + '[!--[^]'.repeat(300000); data.j = String(new RegExp(p).test('a'));",
		"data.j = String(eval('/(?=a)' + '[!--[]'.repeat(300000) + '/').test('a'));",
		// PR #997 round 8 (leftover 22): classes side by side, each
		// with a subtracted class, open 2 at once, not one per "-[".
		// regexp2 rejects them (a subtraction must be last), so goja
		// runs them with Go's regexp.
		"var p = '[!-[a]'.repeat(300000); data.j = String(new RegExp(p).test('a'));",
		"var p = '[a-z0-9.-[_]'.repeat(300000); data.j = String(new RegExp(p).test('a'));",
		"var p = '[^!-[a]'.repeat(300000); data.j = String(new RegExp(p).test('a'));",
		"var p = '[!-[a]'.repeat(300000); data.j = String(new RegExp(p, 'u').test('a'));",
		"data.j = String(eval('/' + '[!-[a]'.repeat(300000) + '/u').test('a'));",
	} {
		// base is how long the run without the Sandbox took (the
		// "defaults" row runs first), so the Sandbox's check is timed
		// against the same machine, not a fixed bound a slow runner
		// could pass.
		var base time.Duration
		for _, l := range limits {
			t.Run(l.name+" "+body[:60], func(t *testing.T) {
				ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
				start := time.Now()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err != nil {
					t.Fatalf("error %v", err)
				}
				// The Sandbox's checks of a valid pattern are linear:
				// they add a small part to the run without them.
				d := time.Since(start)
				if l.name == "defaults" {
					base = d
				} else if !raceEnabled && l.sandbox && base > 0 && d > 4*base+time.Second {
					t.Errorf("took %v, over 4x the %v without the Sandbox", d, base)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, "j:") {
					t.Errorf("result %.300v, want the macro's j", got)
				}
			})
		}
	}
}

// TestMacroRegexpFlagSwapNoCrash (PR #997 round 9): a pattern whose
// regexp2 depth is shallow with the u flag (regexp2 stops at the bad
// \u{zz}) and deep without it fails as it is made, Sandbox on and off,
// on the 1 GB stack a host has: a RegExp made from it with other flags
// (new RegExp(re, "y")) compiled it again without u, and a sticky exec
// past 0 made regexp2 overflow the stack. Each reading is counted, and
// a RegExp made from another with new flags is checked again.
func TestMacroRegexpFlagSwapNoCrash(t *testing.T) {
	const p = "var p = '\\\\c\\\\\\\\u{zz}' + '[!-['.repeat(8000000) + 'c]'; "
	// Each body runs in a child of its own, without the Sandbox and then
	// with it: a race build takes about 5s a parse.
	bodies := []string{
		p + "var re = new RegExp(p, 'u'); var r2 = new RegExp(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));",
		p + "var re = new RegExp(p, 'u'); var r2 = RegExp(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));",
		p + "var re = eval('/' + p + '/u'); var r2 = new RegExp(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));",
		p + "var re = new RegExp(p, 'u'); Object.defineProperty(re, 'flags', {value: ''}); data.j = String('xcxc'.split(re));",
		p + "var re = new RegExp(p, 'u'); class R extends RegExp {} var r2 = new R(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));",
		p + "var re = new RegExp(p, 'u'); Object.defineProperty(re, 'source', {value: 'a'}); var r2 = new RegExp(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));",
	}
	part := stackChildPartsStack(t, 2*len(bodies), 3*time.Minute, 0)
	if part < 0 {
		return
	}
	took := 10 * time.Second
	if raceEnabled {
		took = 0
	}
	stackReproLimits(t, bodies[part/2:part/2+1], stackLimitHalves[part%2], took, func(t *testing.T, sandbox bool, err error) {
		if !strings.Contains(err.Error(), "JSRegexpNest") && !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("error %v, want the limit JSRegexpNest or JSSourceNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %v isn't ErrMacroLimit", err)
		}
	})
}

// TestMacroRegexpFlagSwapLiteralNoCrash (PR #997 round 9): the same
// pattern as a /.../u literal in the block's own source fails the
// compile (or, past it, the parse), Sandbox on and off.
func TestMacroRegexpFlagSwapLiteralNoCrash(t *testing.T) {
	// Without the Sandbox, then with it, each in a child of its own.
	part := stackChildPartsStack(t, 2, 3*time.Minute, 0)
	if part < 0 {
		return
	}
	lit := "/\\c\\\\u{zz}" + strings.Repeat("[!-[", 8000000) + "c]/u"
	body := "var re = " + lit + "; var r2 = new RegExp(re, 'y'); r2.lastIndex = 1; data.j = String(r2.exec('xc'));"
	for _, l := range stackLimitHalves[part] {
		t.Run(l.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplateWithOptions(jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
			if err == nil {
				var res interface{}
				res, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if err == nil {
					t.Fatalf("no error: %.200v", res)
				}
			}
			if !strings.Contains(err.Error(), "JSSourceNest") && !strings.Contains(err.Error(), "JSRegexpNest") {
				t.Errorf("error %v, want the limit JSSourceNest or JSRegexpNest", err)
			}
			if !errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("error %v isn't ErrMacroLimit", err)
			}
		})
	}
}

// TestMacroRegexpSplitFlagsOverridden (PR #997 round 9): split with a
// RegExp whose flags property is overridden builds its splitter from
// the RegExp's own source with those flags (and y), as goja does: the
// result is plain goja's, Sandbox on and off.
func TestMacroRegexpSplitFlagsOverridden(t *testing.T) {
	for _, l := range stackLimits {
		t.Run(l.name, func(t *testing.T) {
			body := "var re = /a/u; Object.defineProperty(re, 'flags', {value: ''}); data.j = JSON.stringify('xaxa'.split(re)) + JSON.stringify('xbAb'.split(new RegExp(re, 'i')));"
			ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
			if err != nil {
				t.Fatalf("error %v", err)
			}
			if got, want := fmt.Sprint(res), `j:["x","x",""]["xb","b"]`; !strings.Contains(got, want) {
				t.Errorf("result %.300v, want %s", got, want)
			}
		})
	}
}

// TestMacroFlatNestNoCrash (#970, PR #997 round 1): flat(Infinity) of
// an array that holds itself, or of arrays nested past JSJoinNest
// (1,000), fails the macro on Python's RecursionError, as a join does,
// with the Sandbox and without: goja's flat recursed in Go until the
// process ended, and the Sandbox's ran until its timeout.
func TestMacroFlatNestNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	stackRepro(t, []string{
		"var a = [1]; a.push(a); data.j = a.flat(Infinity);",
		"var a = [1]; a.push(a); data.j = a.flat(1e9);",
		"var a = [1]; a.push(a); data.j = a.flat('Infinity');",
		"var a = [1]; a.push(a); data.j = a.flat({ valueOf: function () { return Infinity; } });",
		"var a = [1]; var b = [a]; a.push(b); data.j = b.flat(Infinity);",
		"var a = [1]; a.push(new Proxy(a, {})); data.j = a.flat(Infinity);",
		"var a = [1]; a.push(a); try { a.flat(Infinity); } catch (e) {} data.j = 'caught';",
		"var c = [1]; for (var k = 0; k < 10000; k++) c = [1, c]; data.j = c.flat(Infinity);",
	}, func(t *testing.T, sandbox bool, err error) {
		if !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") || !strings.Contains(err.Error(), "arrays flattened 1000 deep") {
			t.Errorf("error %v, want the limit of arrays flattened", err)
		}
		if sandbox && (!errors.Is(err, gottp.ErrMacroLimit) || !errors.Is(err, gottp.ErrSandbox)) {
			t.Errorf("error %v isn't ErrMacroLimit and ErrSandbox", err)
		}
	})
}

// TestMacroJSONNestNoCrash (PR #997 round 1): JSON.parse of a text
// nested past 1,048,576 levels fails the macro; goja's parse recursed
// past Go's stack. With the memory checks (the Sandbox, ParseAlloc)
// their budget can fail it first.
func TestMacroJSONNestNoCrash(t *testing.T) {
	if !stackChild(t) {
		return
	}
	stackRepro(t, []string{
		"data.j = JSON.parse('['.repeat(3000000));",
		"data.j = JSON.parse('['.repeat(3000000) + ']'.repeat(3000000));",
		"data.j = JSON.parse({ toString: function () { return '{\"a\":'.repeat(1100000); } });",
	}, func(t *testing.T, sandbox bool, err error) {
		if !strings.Contains(err.Error(), "JSON text nested 1048576 deep") && !strings.Contains(err.Error(), "nested deeper than its stack can go") && !strings.Contains(err.Error(), "MacroLimits.ParseAlloc") {
			t.Errorf("error %v, want the limit of JSON text nested", err)
		}
	})
}

// TestMacroStringifyNest (PR #997 round 1): with the memory checks,
// JSON.stringify of values nested past JSJoinNest fails on Python's
// RecursionError; 999 deep it runs.
func TestMacroStringifyNest(t *testing.T) {
	for _, l := range stackLimits {
		if l.name == "defaults" || l.name == "every limit off" {
			continue
		}
		for _, tc := range []struct {
			body string
			ok   bool
		}{
			{"var o = {}; for (var k = 0; k < 2000; k++) o = { a: o }; data.j = JSON.stringify(o).length;", false},
			{"var o = []; for (var k = 0; k < 2000; k++) o = [o]; data.j = JSON.stringify(o, ['a']).length;", false},
			{"var o = {}; for (var k = 0; k < 998; k++) o = { a: o }; data.j = JSON.stringify(o).length;", true},
		} {
			t.Run(l.name+" "+tc.body[:60], func(t *testing.T) {
				ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: l.sandbox})
				_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, l.opts)
				if tc.ok {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				// A replacer's walk can reach MaxDepth's limit first.
				if err == nil || !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") {
					t.Errorf("error %v, want the limit of values stringified", err)
				}
			})
		}
	}
}

// TestMacroNestValid (PR #997 round 1): patterns, flat and JSON nested
// within the limits run as before, with the Sandbox and without.
func TestMacroNestValid(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       interface{}
	}{
		{"regexp", "data.j = String(new RegExp('('.repeat(500) + 'a' + ')'.repeat(500)).test('a'));", "true"},
		{"match", "data.j = 'xay'.match({ toString: function () { return '(a)'; } })[1] + 'xay'.search('a');", "a1"},
		{"matchAll", "data.j = [...'aXa'.matchAll('a')].length;", "2"},
		{"compile", "var r = /x/; r.compile('b+', 'g'); data.j = r.source + r.flags;", "b+g"},
		{"flat", "var a = [1]; for (var k = 0; k < 999; k++) a = [a]; data.j = a.flat(Infinity).join() + [[1, [2, [3]]]].flat(Infinity).join();", "11,2,3"},
		{"flat depth", "data.j = JSON.stringify([[[[1]]]].flat(2)) + JSON.stringify([[[1]]].flat('1')) + JSON.stringify([[1]].flat(undefined));", "[[1]][[1]][[1]]"},
		{"JSON", "data.j = JSON.parse('['.repeat(5000) + ']'.repeat(5000)).length;", "1"},
		{"reviver", "data.j = JSON.parse('['.repeat(5000) + ']'.repeat(5000), function (k, v) { return v; }).length;", "1"},
		{"reviver edits", "data.j = JSON.stringify(JSON.parse('{\"a\":[1,2,{\"b\":3}],\"c\":4}', function (k, v) { return v === 2 ? undefined : typeof v === 'number' ? v * 10 : v; }));", `{"a":[10,null,{"b":30}],"c":40}`},
	} {
		for _, sandbox := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s sandbox %v", tc.name, sandbox), func(t *testing.T) {
				ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				got := fmt.Sprint(res)
				if !strings.Contains(got, "j:"+fmt.Sprint(tc.want)+" ") && !strings.Contains(got, "j:"+fmt.Sprint(tc.want)+"]") {
					t.Errorf("got %v, want j %v", got, tc.want)
				}
			})
		}
	}
}
