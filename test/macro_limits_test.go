package test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// Macro call limits (#330): MacroLimits on CompileOptions and
// ParseOptions, their defaults with and without Sandbox, and the errors.

// loopTemplate is a template whose group macro, in lang, runs forever.
func loopTemplate(lang string) string {
	if lang == "js" {
		return `<macro language="js">
function m(data) { while (true) {} }
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
	}
	return `<macro>
def m(data):
    while True:
        pass
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
}

// recurseTemplate's group macro recurses n deep, in lang.
func recurseTemplate(lang string, n int) string {
	if lang == "js" {
		return fmt.Sprintf(`<macro language="js">
function f(n) { return n == 0 ? 0 : 1 + f(n - 1); }
function m(data) { data.d = f(%d); return data; }
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`, n)
	}
	return fmt.Sprintf(`<macro>
def f(n):
    if n == 0:
        return 0
    return 1 + f(n - 1)
def m(data):
    data["d"] = f(%d)
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`, n)
}

func compileT(t *testing.T, tmpl string, opts *gottp.CompileOptions) *gottp.CompiledTemplate {
	t.Helper()
	ct, err := gottp.CompileTemplateWithOptions(tmpl, opts)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return ct
}

func TestMacroLimitsStepsAndTimeout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lang  string
		opts  *gottp.CompileOptions
		popts *gottp.ParseOptions
		want  string
	}{
		// Under -race Starlark is slow enough for the 2 s to come first.
		{"starlark sandbox default", "starlark", &gottp.CompileOptions{Sandbox: true}, nil, "100000000 Starlark steps|ran for 2s"},
		{"starlark compile steps", "starlark", &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: 1_000_000}}, nil, "1000000 Starlark steps"},
		{"starlark parse steps", "starlark", nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: 1_000_000}}, "1000000 Starlark steps"},
		{"starlark timeout", "starlark", nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{Timeout: 50 * time.Millisecond}}, "ran for 50ms"},
		{"starlark parse over sandbox", "starlark", &gottp.CompileOptions{Sandbox: true}, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: -1, Timeout: 50 * time.Millisecond}}, "ran for 50ms"},
		{"js sandbox default", "js", &gottp.CompileOptions{Sandbox: true}, nil, "ran for 2s"},
		{"js timeout", "js", nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{Timeout: 50 * time.Millisecond}}, "ran for 50ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct := compileT(t, loopTemplate(tc.lang), tc.opts)
			start := time.Now()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, tc.popts)
			if err == nil {
				t.Fatal("parse succeeded")
			}
			if !errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("error doesn't match ErrMacroLimit: %v", err)
			}
			found := false
			for _, w := range strings.Split(tc.want, "|") {
				found = found || strings.Contains(err.Error(), w)
			}
			if !found || !strings.Contains(err.Error(), "group macro m") {
				t.Errorf("error %q, want it to name the macro and %q", err, tc.want)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

func TestMacroLimitsRecursion(t *testing.T) {
	for _, lang := range []string{"starlark", "js"} {
		t.Run(lang, func(t *testing.T) {
			// Python TTP 0.10.1 runs this recursion 980 deep and raises
			// RecursionError at 990.
			ct := compileT(t, recurseTemplate(lang, 950), nil)
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatalf("950 deep: %v", err)
			}
			if got := fmt.Sprint(res); !strings.Contains(got, "d:950") {
				t.Errorf("950 deep: %s", got)
			}
			ct = compileT(t, recurseTemplate(lang, 5000), nil)
			_, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded") {
				t.Fatalf("5000 deep: %v", err)
			}
			if errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("RecursionError matches ErrMacroLimit: %v", err)
			}
			// A deeper limit, or none, lets it run.
			for _, depth := range []int{10_000, -1} {
				_, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: depth}})
				if err != nil {
					t.Errorf("MaxDepth %d: %v", depth, err)
				}
			}
		})
	}
}

// TestMacroLimitsNoDefaultSteps: without Sandbox a long macro call runs
// to the end, as in Python TTP.
func TestMacroLimitsNoDefaultSteps(t *testing.T) {
	ct := compileT(t, `<macro>
def m(data):
    n = 0
    for i in range(3000000):
        n += 1
    data["n"] = n
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`, nil)
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(res); !strings.Contains(got, "n:3000000") {
		t.Errorf("got %s", got)
	}
}

// TestMacroLimitsPerCall: the limits are per call, so many records whose
// macro calls each stay under MaxSteps parse, and a thread shared by a
// record's macros starts each call afresh.
func TestMacroLimitsPerCall(t *testing.T) {
	ct := compileT(t, `<macro>
def a(data):
    for i in range(20000):
        pass
    return data
def b(data):
    for i in range(20000):
        pass
    data["ok"] = True
    return data
</macro>
<group name="i" macro="a, b">
interface {{ intf }}
</group>`, &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: 150_000}})
	var in strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&in, "interface Gi%d\n", i)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": in.String()}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// TestMacroLimitsConcurrent runs parses with and without limits at once on
// one compiled template (go test -race): each parse's limits are its own.
func TestMacroLimitsConcurrent(t *testing.T) {
	for _, lang := range []string{"starlark", "js"} {
		t.Run(lang, func(t *testing.T) {
			tmpl := `<macro>
def m(data):
    if data["intf"] == "loop":
        while True:
            pass
    data["ok"] = True
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
			if lang == "js" {
				tmpl = `<macro language="js">
function m(data) { if (data.intf == "loop") { while (true) {} } data.ok = true; return data; }
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
			}
			// Timeout is wall-clock: 16 parses at once under -race on a
			// shared CI runner can take well over 100 ms for a call that
			// finishes, so it is generous; the endless loops still stop.
			ct := compileT(t, tmpl, &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{Timeout: 2 * time.Second, MaxSteps: 2_000_000}})
			var wg sync.WaitGroup
			errs := make([]error, 16)
			for i := range errs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					data := "interface Gi1\n"
					if i%2 == 0 {
						data = "interface Gi1\ninterface loop\n"
					}
					_, errs[i] = ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
				}()
			}
			wg.Wait()
			for i, err := range errs {
				if i%2 == 0 && !errors.Is(err, gottp.ErrMacroLimit) {
					t.Errorf("parse %d: %v, want ErrMacroLimit", i, err)
				}
				if i%2 == 1 && err != nil {
					t.Errorf("parse %d: %v", i, err)
				}
			}
		})
	}
}

// TestMacroLimitsSandboxJoinCycle: with Sandbox, a join of an array that
// holds itself fails the macro on Python's RecursionError, the Sandbox's
// limit of arrays joined inside each other, quickly, whatever MaxDepth
// and the time limits are, and never gives a short string (#952 reviews
// r952m M1, r952n S1).
func TestMacroLimitsSandboxJoinCycle(t *testing.T) {
	ct := compileT(t, `<macro language="js">
function m(data) { var a = [1]; a.push(a); data.j = a.join(); return data; }
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`, &gottp.CompileOptions{Sandbox: true})
	for _, tc := range []struct {
		name string
		opts *gottp.ParseOptions
		want string
	}{
		{"default depth", nil, "RecursionError: maximum recursion depth exceeded (the Sandbox's limit"},
		{"parse depth 50", &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: 50}}, "RecursionError: maximum recursion depth exceeded (the Sandbox's limit"},
		// With MaxDepth, Timeout and ParseTimeout off, the Sandbox's own
		// limit stops it: it ended the process (a Go stack overflow) in
		// about 70 s (#952 review r952n S1).
		{"depth and time limits off", &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: -1, Timeout: -1, ParseTimeout: -1}}, "RecursionError: maximum recursion depth exceeded (the Sandbox's limit"},
		{"depth off", &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: -1}}, "RecursionError: maximum recursion depth exceeded (the Sandbox's limit"},
		// With ParseAlloc off too, the Sandbox's checks still run, with
		// no budget: without them goja's own join overflowed the Go stack
		// and ended the process.
		{"every limit off", &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: -1, Timeout: -1, ParseTimeout: -1, ParseAlloc: -1}}, "RecursionError: maximum recursion depth exceeded (the Sandbox's limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, tc.opts)
			if err == nil {
				t.Fatalf("no error: %v", res)
			}
			if !errors.Is(err, gottp.ErrSandbox) || !errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("error %v, want one matching ErrSandbox and ErrMacroLimit", err)
			}
			found := false
			for _, w := range strings.Split(tc.want, "|") {
				found = found || strings.Contains(err.Error(), w)
			}
			if !found {
				t.Errorf("error %q, want %q", err, tc.want)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

// TestMacroLimitsSandboxJoinCatchLoop: a loop inside a join that
// catches the stop and joins again is stopped by the time limits all
// the same: each join it started pushed the stop's backup interrupt
// back, so the macro's Timeout was ignored (the parse ran to
// ParseTimeout) and with ParseTimeout off it never ended (#952 review
// r952o M1). Each row runs under a hard bound so a regression fails
// instead of hanging.
func TestMacroLimitsSandboxJoinCatchLoop(t *testing.T) {
	ct := compileT(t, jsMacro("data.j = [1, {toString: function () { for (;;) { try { [1].join() } catch (e) {} } }}].join();")+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: true})
	for _, tc := range []struct {
		name  string
		l     *gottp.MacroLimits
		want  string
		bound time.Duration
	}{
		{"defaults", nil, "macro ran for 2s", 6 * time.Second},
		{"parse timeout off", &gottp.MacroLimits{ParseTimeout: -1}, "macro ran for 2s", 6 * time.Second},
		// Timeout off: the parse's time limit stops it (3 s here, not the
		// default 30 s, to keep the test short; it is the same stop).
		{"timeout off", &gottp.MacroLimits{Timeout: -1, ParseTimeout: 3 * time.Second}, "parse ran for 3s", 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bound := tc.bound
			if raceEnabled {
				bound *= 2
			}
			done := make(chan error, 1)
			start := time.Now()
			go func() {
				_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: tc.l})
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, gottp.ErrMacroLimit) || !strings.Contains(fmt.Sprint(err), tc.want) {
					t.Errorf("error %v, want %q", err, tc.want)
				}
				if d := time.Since(start); d > bound {
					t.Errorf("took %s, want at most %s", d, bound)
				}
			case <-time.After(bound):
				t.Fatalf("still running after %s", bound) // the parse goroutine is left running
			}
		})
	}
}

// TestMacroLimitsSandboxDepthOff: with Sandbox, a recursion through a
// built-in fails on the Sandbox's own call-depth limit (or its join limit) when MaxDepth is
// off or above it, quickly, where it ended the process (a Go stack
// overflow) or took minutes to unwind (#952 review r952n S1).
func TestMacroLimitsSandboxDepthOff(t *testing.T) {
	depthOffBound := 3 * time.Second
	if raceEnabled {
		depthOffBound = 6 * time.Second // 0.4 s here under load
	}
	const calls = "RecursionError: maximum recursion depth exceeded (the Sandbox's limit: 3000 nested calls"
	for _, tc := range []struct{ name, body, want string }{
		{"toString", "var o = { toString: function () { return String(o); } }; data.j = String(o);", calls},
		// An array joined inside itself reaches the Sandbox's limit of
		// 1,000 arrays joined inside each other (two calls a level) before
		// its 3,000 calls (#952 round 16c).
		{"toLocaleString", "var a = [1]; a.push({ toLocaleString: function () { return a.toLocaleString(); } }); data.j = a.toLocaleString();",
			"RecursionError: maximum recursion depth exceeded (the Sandbox's limit: arrays joined 1000 deep"},
		{"plain recursion", "function f(n) { return f(n + 1) + 1; } data.j = f(0);", calls},
		{"sort comparator", "function f() { [2, 1].sort(function (x, y) { return f(); }); } f();", calls},
	} {
		ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: true})
		for _, lim := range []struct {
			name string
			l    *gottp.MacroLimits
		}{
			{"all off", &gottp.MacroLimits{MaxDepth: -1, Timeout: -1, ParseTimeout: -1}},
			{"depth off", &gottp.MacroLimits{MaxDepth: -1}},
			{"depth above the Sandbox's", &gottp.MacroLimits{MaxDepth: 1 << 30, Timeout: -1, ParseTimeout: -1}},
		} {
			if raceEnabled && lim.name != "all off" {
				continue // the slowest rows; one set of limits shows it under -race
			}
			t.Run(tc.name+"/"+lim.name, func(t *testing.T) {
				start := time.Now()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: lim.l})
				if err == nil {
					t.Fatalf("no error: %v", res)
				}
				if !strings.Contains(err.Error(), tc.want) ||
					!errors.Is(err, gottp.ErrSandbox) || !errors.Is(err, gottp.ErrMacroLimit) {
					t.Errorf("error %v, want the Sandbox's depth limit", err)
				}
				// goja's unwind out of the Sandbox's 3,000 calls (quadratic in
				// the depth) takes about 0.3 s here under load, so about 1 s
				// on CI, which ran 4 times slower at 10,000 (10 s, #952 round
				// 16b); 3 s keeps 3 times that.
				if d := time.Since(start); d > depthOffBound {
					t.Errorf("took %s, want at most %s", d, depthOffBound)
				}
			})
		}
	}
}

// TestMacroLimitsSandboxLimitNames: with Sandbox, an error names the
// limit that fired (#952 review r952o): a MaxDepth under about 10 (the
// Sandbox's own setup took the calls, and the call failed with no
// message at all, S2), a MaxDepth the Sandbox lowered to its own (N2),
// and a value past the Sandbox's limit with ParseAlloc off (it named a
// ParseAlloc budget of 1048576 TiB, N1).
func TestMacroLimitsSandboxLimitNames(t *testing.T) {
	const recurse = "function f(n) { return f(n + 1) + 1; } data.j = f(0);"
	for _, tc := range []struct {
		name, body string
		l          *gottp.MacroLimits
		want       string // "" for no error
	}{
		// The Sandbox's join is a JavaScript call, goja's a Go one: at
		// MaxDepth 1 the macro's own call leaves it no room.
		{"join at MaxDepth 1", "data.j = [1, [2]].join();", &gottp.MacroLimits{MaxDepth: 1},
			"RecursionError: maximum recursion depth exceeded (gottp's limit: 1 nested calls, MacroLimits.MaxDepth)"},
		{"join at MaxDepth 5", "data.j = [1, [2]].join();", &gottp.MacroLimits{MaxDepth: 5}, ""},
		{"recursion at MaxDepth 5", recurse, &gottp.MacroLimits{MaxDepth: 5},
			"RecursionError: maximum recursion depth exceeded (gottp's limit: 5 nested calls, MacroLimits.MaxDepth)"},
		{"MaxDepth lowered", recurse, &gottp.MacroLimits{MaxDepth: 5000},
			"(the Sandbox's limit: 3000 nested calls; MacroLimits.MaxDepth is set above it, and the Sandbox lowers it to 3000)"},
		{"MaxDepth off", recurse, &gottp.MacroLimits{MaxDepth: -1},
			"(the Sandbox's limit: 3000 nested calls, with MacroLimits.MaxDepth off or above it)"},
		{"ParseAlloc off", "data.j = JSON.parse('['.repeat(3000000) + ']'.repeat(3000000)).length;", &gottp.MacroLimits{ParseAlloc: -1},
			"more than any value may take, the Sandbox's limit (1048576 TiB, with MacroLimits.ParseAlloc off)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct := compileT(t, jsMacro(tc.body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: true})
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: tc.l})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("error %v, want none (as without the Sandbox)", err)
				}
				if got := fmt.Sprint(res); !strings.Contains(got, "1,2") {
					t.Errorf("result %s, want the join 1,2", got)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
			if strings.Contains(tc.want, "the Sandbox's limit") && !errors.Is(err, gottp.ErrMacroLimit) {
				t.Errorf("error %v isn't ErrMacroLimit", err)
			}
		})
	}
}

// TestMacroLimitsSandboxDeepJoin: a nested array deeper than MaxDepth
// allows calls joins to the same text with Sandbox as without: the
// Sandbox's join takes no call depth of its own for an array inside an
// array (it took about five calls a level, so a nesting of 199 failed
// on RecursionError, #952 review r952n M2). Past the Sandbox's limit of
// arrays joined inside each other, it fails loudly. A join inside an
// item's toString counts the item's calls as without the Sandbox: a
// depth that passes without it passes with it.
func TestMacroLimitsSandboxDeepJoin(t *testing.T) {
	run := func(t *testing.T, body string, sandbox bool) (interface{}, error) {
		t.Helper()
		ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
		return ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	}
	nest := func(d int, end string) string {
		return fmt.Sprintf("var c = [1]; for (var k = 0; k < %d; k++) c = [1, c]; data.j = %s;", d, end)
	}
	// 998 is the deepest [c, c].join() the Sandbox's limit of 1,000
	// arrays joined inside each other allows (#952 round 16c).
	for _, d := range []int{199, 250, 500, 998} {
		for _, end := range []string{"c.join()", "String(c)", "c.toLocaleString()", "c.join('-')", "[c, c].join()"} {
			t.Run(fmt.Sprintf("%d %s", d, end), func(t *testing.T) {
				off, err := run(t, nest(d, end), false)
				if err != nil {
					t.Fatalf("without Sandbox: %v", err)
				}
				on, err := run(t, nest(d, end), true)
				if err != nil {
					t.Fatalf("with Sandbox: %v", err)
				}
				if !reflect.DeepEqual(on, off) {
					t.Errorf("with Sandbox %.200v, without %.200v", on, off)
				}
			})
		}
	}
	// The Sandbox's limit is 1,000 arrays joined inside each other:
	// c.join() of 999 nestings (1,000 arrays) passes, of 1,000 fails
	// loudly.
	t.Run("at the Sandbox's limit", func(t *testing.T) {
		for _, end := range []string{"c.join()", "String(c)", "c.toLocaleString()"} {
			off, err := run(t, nest(999, end), false)
			if err != nil {
				t.Fatalf("%s without Sandbox: %v", end, err)
			}
			on, err := run(t, nest(999, end), true)
			if err != nil {
				t.Fatalf("%s with Sandbox: %v", end, err)
			}
			if !reflect.DeepEqual(on, off) {
				t.Errorf("%s: with Sandbox %.200v, without %.200v", end, on, off)
			}
			_, err = run(t, nest(1000, end), true)
			if err == nil || !strings.Contains(err.Error(), "the Sandbox's limit: arrays joined 1000 deep") {
				t.Errorf("%s one deeper: error %v, want the Sandbox's limit", end, err)
			}
		}
	})
	// A time limit that fires hundreds of joins deep stops the call
	// soon after: goja's uncatchable interrupt took 25 to 50 s to get
	// back out of 9,000 joins inside each other.
	t.Run("time limit inside joins", func(t *testing.T) {
		if raceEnabled {
			t.Skip("the joins' depth at the time limit is too small under -race")
		}
		ct := compileT(t, jsMacro(nest(990, "0; for (var r = 0; r < 1e9; r++) c.join()"))+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: true})
		for range 3 {
			start := time.Now()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if !errors.Is(err, gottp.ErrMacroLimit) || !strings.Contains(err.Error(), "macro ran for 2s") {
				t.Fatalf("error %v, want the time limit", err)
			}
			if d := time.Since(start); d > 6*time.Second {
				t.Errorf("took %s", d)
			}
		}
	})
	t.Run("past the Sandbox's limit", func(t *testing.T) {
		_, err := run(t, nest(20000, "c.join().length"), true)
		if err == nil || !strings.Contains(err.Error(), "RecursionError: maximum recursion depth exceeded (the Sandbox's limit") {
			t.Errorf("error %v, want the Sandbox's limit", err)
		}
	})
	for _, n := range []int{100, 200, 300, 320, 330, 340, 400, 500} {
		for _, call := range []string{"a.join()", "String(a)", "a.toLocaleString()"} {
			m := "toString"
			if call == "a.toLocaleString()" {
				m = "toLocaleString"
			}
			body := fmt.Sprintf("var c = 0, a = [1]; a.push({ %s: function () { return c++ < %d ? %s : 'e'; } }); data.j = %s;", m, n, call, call)
			t.Run(fmt.Sprintf("re-entry %d %s", n, call), func(t *testing.T) {
				off, err := run(t, body, false)
				if err != nil {
					t.Skipf("fails without Sandbox: %v", err)
				}
				on, err := run(t, body, true)
				if err != nil {
					t.Fatalf("with Sandbox: %v", err)
				}
				if !reflect.DeepEqual(on, off) {
					t.Errorf("with Sandbox %.200v, without %.200v", on, off)
				}
			})
		}
	}
}
