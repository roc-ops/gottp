package test

import (
	"errors"
	"fmt"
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
// holds itself fails the macro on Python's RecursionError, quickly, and
// never gives a short string (#952 review r952m M1).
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
		{"default depth", nil, "RecursionError: maximum recursion depth exceeded"},
		{"parse depth 50", &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxDepth: 50}}, "RecursionError: maximum recursion depth exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, tc.opts)
			if err == nil {
				t.Fatalf("no error: %v", res)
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
