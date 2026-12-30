package test

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// Tests of the Sandbox's count of a JS array's iteration (#959).

func iterOpts(budget int64) *gottp.CompileOptions {
	return &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget, Timeout: -1, ParseTimeout: 5 * time.Minute}}
}

// iterKeeps is a script that keeps about mib MiB of its own: arrays of
// numbers a push loop makes (no check counts them), or spreads of one
// with a push loop's garbage between them.
func iterKeeps(kind string, mib int) string {
	if kind == "push" {
		return fmt.Sprintf("var all = []; for (var k = 0; k < %d; k++) { var b = []; for (var i = 0; i < 65536; i++) b.push(i * 1.5 + k); all.push(b); } data.n = all.length;", mib)
	}
	return fmt.Sprintf("var src = []; for (var i = 0; i < 65536; i++) src.push(i * 1.5); var all = []; for (var k = 0; k < %d; k++) { var g = []; for (var i = 0; i < 20000; i++) g.push('x' + i); all.push([...src]); } data.n = all.length;", mib)
}

// Parses don't count against each other, nor the host's heap (#959
// review r1016b M1): the iterators once told a for-of loop from a
// spread by how the process's live heap grew, so three parses each
// keeping 26 MiB of spreads at 64 MiB failed one in six, and a count
// raised to the live heap the garbage measure found failed a parse
// beside a host that held 44 MiB. What steps an iterator is now the
// script's own instruction.
func TestParseAllocIterOtherParses(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, kind := range []string{"push", "spread"} {
		for _, n := range []int{3, 4} {
			t.Run(fmt.Sprintf("%s/%d", kind, n), func(t *testing.T) {
				ct := compileT(t, jsMacro(iterKeeps(kind, 26))+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", iterOpts(budget))
				for r := 0; r < 2; r++ {
					var wg sync.WaitGroup
					errs := make([]error, n)
					for g := range n {
						wg.Add(1)
						go func() {
							defer wg.Done()
							_, errs[g] = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
						}()
					}
					wg.Wait()
					for _, err := range errs {
						if err != nil {
							t.Errorf("one of %d parses keeping 26 MiB at 64 MiB: %v", n, err)
						}
					}
				}
			})
		}
	}
}

var iterBallast [][]byte

// A loop over an array beside a host holding most of the budget's heap
// passes. The parse before #959 passed it too: it is a regression guard,
// not a red test of #959's.
func TestParseAllocIterBesideHostHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	iterBallast = make([][]byte, 44)
	for i := range iterBallast {
		iterBallast[i] = make([]byte, 1<<20)
		iterBallast[i][0] = 1
	}
	defer func() { iterBallast = nil }()
	for _, kind := range []string{"push", "spread"} {
		t.Run(kind, func(t *testing.T) {
			for r := 0; r < 3; r++ {
				if _, err := parsePeak(t, jsMacro(iterKeeps(kind, 20)), iterOpts(budget)); err != nil {
					t.Errorf("20 MiB kept at 64 MiB beside 44 MiB the host holds: %v", err)
				}
			}
		})
	}
}

// A step that keeps an array's items fails, not passes, once the items a
// push loop made (no check counted them) and what it makes are past the
// budget (#959 review r1016a M2: a Map of 400,000 pushed pairs at 64
// MiB passed with the heap at 4.4 times the budget). The push loops
// alone pass well past it: that is a leftover of their own. The
// parse before #959 failed these steps too, as it asked 640 bytes an
// item ahead of any iteration: this is a regression guard, not a red
// test of #959's.
func TestParseAllocIterPushBuilt(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, tc := range []struct{ setup, step string }{
		{"for (var i = 0; i < N; i++) a.push([i, i]);", "var m = new Map(a); data.m = m.size;"},
		{"for (var i = 0; i < N; i++) a.push(['k' + i, i]);", "var o = Object.fromEntries(a); data.m = 1;"},
		{"for (var i = 0; i < N; i++) a.push({i: i});", "var k = [...a]; data.m = k.length;"},
		{"for (var i = 0; i < N; i++) a.push({i: i});", "var s = 0; for (var x of a) s += x.i; data.m = s;"},
		{"a = new Array(N); for (var i = 0; i < a.length; i++) a[i] = [i, i];", "var m = new Map(a); data.m = m.size;"},
		// Items made bigger after a first iteration counted the array
		// (#959 review r1016b MF2: the Map passed at 1.8 times the
		// budget).
		{"for (var i = 0; i < N; i++) a.push(i); for (var x of a); for (var i = 0; i < a.length; i++) a[i] = [i, i];", "var m = new Map(a); data.m = m.size;"},
		{"for (var i = 0; i < N; i++) a.push(i); for (var x of a); for (var i = 0; i < a.length; i++) a[i] = {i: i};", "var k = [...a]; data.m = k.length;"},
	} {
		t.Run(tc.step, func(t *testing.T) {
			body := "var a = []; " + strings.ReplaceAll(tc.setup, "N", "200000") + " " + tc.step + " data.n = a.length;"
			_, err := parsePeak(t, jsMacro(body), iterOpts(budget))
			if err == nil || !strings.Contains(err.Error(), "ParseAlloc") {
				t.Errorf("200,000 pushed items, then %s: err %v, want ParseAlloc", tc.step, err)
			}
		})
	}
}

// A spread grows its array as goja's slices grow, holding the old copy
// beside the new, so it asks that its peak fit, not only what it keeps
// (#959 review r1016a M3: [...Array(3e6)] at 64 MiB peaked at 1.57
// times the budget). Each passes within an eighth past the budget or
// fails.
func TestParseAllocIterPeakWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, tc := range []struct {
		name string
		per  float64
		body string
	}{
		{"one spread", 20, "var k = [...Array(N)]; data.n = k.length;"},
		{"spread of spread", 40, "var a = [...Array(N)].fill(1); var k = [...a]; data.n = k.length;"},
		{"Array.from of an array", 40, "var a = [...Array(N)].fill(1.5); var k = Array.from(a); data.n = k.length;"},
		{"keys spread", 56, "var a = [...Array(N)].fill(1); var k = [...a.keys()]; data.n = k.length;"},
		{"string spread", 56, "var s = 'ab'.repeat(N / 2); var k = [...s]; data.n = k.length;"},
		{"rest element", 40, "var a = [...Array(N)].fill(1); var [x, ...k] = a; data.n = k.length;"},
		{"call spread", 40, "var a = [...Array(N)].fill(1); function f() { return arguments.length; } data.n = f(...a);"},
		{"Set spread", 100, "var s = new Set([...Array(N)].map(function (_, i) { return i; })); var k = [...s]; data.n = k.length;"},
		{"Set values spread", 100, "var s = new Set([...Array(N)].map(function (_, i) { return i; })); var k = [...s.values()]; data.n = k.length;"},
		{"Map keys spread", 140, "var m = new Map([...Array(N)].map(function (_, i) { return [i, 1]; })); var k = [...m.keys()]; data.n = k.length;"},
		{"typed spread", 20, "var t = new Float64Array(N); var k = [...t]; data.n = k.length;"},
		// A function that reads arguments makes that object of the items
		// too (#959 review r1016b MF1: up to 2.15 times the budget).
		{"call spread to arguments", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } data.n = f(...a);"},
		{"strict call spread to arguments", 120, "var a = new Array(N).fill(1.5); function f() { 'use strict'; return arguments.length; } data.n = f(...a);"},
		{"call spread summing arguments", 120, "var a = new Array(N).fill(1.5); function f() { var s = 0; for (var i = 0; i < arguments.length; i++) s += arguments[i]; return s; } data.n = f(...a);"},
		{"new with a spread to arguments", 120, "var a = new Array(N).fill(1.5); function F() { this.n = arguments.length; } data.n = new F(...a).n;"},
		{"call spread of an index-built array to arguments", 120, "var a = new Array(N); for (var i = 0; i < a.length; i++) a[i] = i * 1.5; function f() { return arguments.length; } data.n = f(...a);"},
		{"call spread through call to arguments", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } data.n = f.call(null, ...a);"},
		// A guard: it passes before r1016c's fix too.
		{"bound function spread to arguments", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } var g = f.bind(null); data.n = g(...a);"},
		// A callee reached through Function.prototype.call or bind, or
		// past a script's symbol named as goja's marker (#959 review
		// r1016c MF-A: up to 2.5 times the budget).
		{"call.call spread to arguments", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } data.n = Function.prototype.call.call(f, null, ...a);"},
		{"bound call spread to arguments", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } var c = Function.prototype.call.bind(f); data.n = c(null, ...a);"},
		{"bind of a spread, called", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } var g = f.bind(null, ...a); data.n = g();"},
		{"spread past a marker-named symbol", 120, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } var S = Symbol('[variadic marker]'); data.n = f(S, 0, Math.max, ...a);"},
		{"Set call spread to arguments", 140, "var s = new Set([...Array(N)].map(function (_, i) { return i; })); function f() { return arguments.length; } data.n = f(...s);"},
		// A callee that spreads what it was given into another call: the
		// first call's stack and arguments object are live beside the
		// second's (#959 review r1016d MUST-1: up to 2.85 times the
		// budget three calls deep).
		{"arguments forwarded to arguments", 200, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } function g() { return f(...arguments); } data.n = g(...a);"},
		{"arguments forwarded twice", 200, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } function g2() { return f(...arguments); } function g1() { return g2(...arguments); } data.n = g1(...a);"},
		{"arguments forwarded three times", 267, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } function g3() { return f(...arguments); } function g2() { return g3(...arguments); } function g1() { return g2(...arguments); } data.n = g1(...a);"},
		{"rest forwarded to arguments", 180, "var a = new Array(N).fill(1.5); function f() { return arguments.length; } function g(...r) { return f(...r); } data.n = g(...a);"},
		{"super method's rest forwarded to arguments", 180, "var a = new Array(N).fill(1.5); class B { m() { return arguments.length; } } class K extends B { m(...r) { return super.m(...r); } } data.n = new K().m(...a);"},
	} {
		for _, f := range []float64{0.5, 0.75, 1.0} {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				n := int(f * budget / tc.per)
				peak, err := parsePeak(t, jsMacro(strings.ReplaceAll(tc.body, "N", fmt.Sprint(n))), iterOpts(budget))
				runtime.GC()
				if err != nil {
					if !strings.Contains(err.Error(), "ParseAlloc") {
						t.Errorf("err %v, want ParseAlloc", err)
					}
					return
				}
				if most := int64(budget + budget/8); peak > most {
					t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/budget)
				}
			})
		}
	}
}

// A fill of the whole of an array new Array(n) made asks what goja
// makes of it: a slot an item, made dense at an eighth of the way, 40
// bytes an item made and 16 kept (#959 review r1016e M1: asked at 16,
// a fill alone of 0.7 to 0.96 times the budget in items of 16 bytes
// passed at 1.17 to 1.58 times it, and one followed by a for-of at 16
// MiB at up to 1.40).
func TestParseAllocIterFillWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	for _, tc := range []struct {
		name   string
		budget int64
		body   string
	}{
		{"fill", 64 << 20, "var a = new Array(N).fill(1.5); data.n = a.length;"},
		{"fill then for-of", 16 << 20, "var a = new Array(N).fill(1.5); var c = 0; for (var x of a) c++; data.n = c;"},
	} {
		for _, f := range []float64{0.7, 0.8, 0.96} {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				n := int(f * float64(tc.budget) / 16)
				for range 2 {
					peak, err := parsePeak(t, jsMacro(strings.ReplaceAll(tc.body, "N", fmt.Sprint(n))), iterOpts(tc.budget))
					runtime.GC()
					if err != nil {
						if !strings.Contains(err.Error(), "ParseAlloc") {
							t.Errorf("err %v, want ParseAlloc", err)
						}
						continue
					}
					if most := tc.budget + tc.budget/8; peak > most {
						t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/float64(tc.budget))
					}
				}
			})
		}
	}
}

// A call's spread on goja's stack grows it a copy at a time, each copy
// holding the items of the calls it runs in beside the new: a rest
// parameter forwarded twice, its last spread asked for its own items
// only, passed at up to 1.19 times a 128 MiB budget, and once at 1.15
// (#959 review r1016e M2). Each passes within an eighth or fails.
func TestParseAllocIterForwardedWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 128 << 20
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	for _, tc := range []struct {
		name string
		f    []float64
		body string
	}{
		{"rest forwarded twice", []float64{0.056}, "function g2(...r) { return f(...r); } function g(...r) { return g2(...r); } data.n = g(...a);"},
		{"rest forwarded", []float64{0.063}, "function g(...r) { return f(...r); } data.n = g(...a);"},
		{"rest forwarded past garbage", []float64{0.063}, "function g(...r) { var j = []; for (var i = 0; i < 20000; i++) j.push('x' + i); return f(...r); } data.n = g(...a);"},
	} {
		for _, f := range tc.f {
			t.Run(fmt.Sprintf("%s/%.3f", tc.name, f), func(t *testing.T) {
				n := int(f * budget / 16)
				for range 2 {
					peak, err := parsePeak(t, jsMacro(strings.ReplaceAll(F+tc.body, "N", fmt.Sprint(n))), iterOpts(budget))
					runtime.GC()
					if err != nil {
						if !strings.Contains(err.Error(), "ParseAlloc") {
							t.Errorf("err %v, want ParseAlloc", err)
						}
						continue
					}
					if most := int64(budget + budget/8); peak > most {
						t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/budget)
					}
				}
			})
		}
	}
}

// withinEighth parses body with N set to n at budget reps times: each
// must pass with the heap within an eighth past the budget, or fail
// for it (ParseAlloc), before the heap is past that eighth too when
// early.
func withinEighth(t *testing.T, budget int64, body string, n, reps int, early bool) {
	t.Helper()
	for range reps {
		peak, err := parsePeak(t, jsMacro(strings.ReplaceAll(body, "N", fmt.Sprint(n))), iterOpts(budget))
		runtime.GC()
		t.Logf("peak %.3f of the budget, failed %v", float64(peak)/float64(budget), err != nil)
		if err != nil && !strings.Contains(err.Error(), "ParseAlloc") {
			t.Errorf("err %v, want ParseAlloc", err)
			continue
		}
		if most := budget + budget/8; peak > most && (err == nil || early) {
			t.Errorf("%v with the heap grown by %.2f times the budget", map[bool]string{true: "failed", false: "passed"}[err != nil], float64(peak)/float64(budget))
		}
	}
}

// A built-in that keeps a call's spread in an array it grows (push,
// unshift, splice) grows it a copy at a time, the old copy beside the
// new: chunks of a spread pushed onto one array, each counted as the
// call's own, passed at up to 1.99 times the budget (#959 review
// r1016f M1). Each passes within an eighth or fails.
func TestParseAllocIterGrowWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 16 << 20
	type row struct {
		name, body string
		fs         []float64 // nil: 0.45 and 0.6
	}
	at45 := []float64{0.45} // where they passed at 1.4 times or more
	for _, tc := range []row{
		{"push 16 chunks", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.push(...b); data.n = a.length;", nil},
		{"push 8 chunks", "var b = new Array(N >> 3).fill(1.5); var a = []; for (var k = 0; k < 8; k++) a.push(...b); data.n = a.length;", nil},
		{"push 32 chunks", "var b = new Array(N >> 5).fill(1.5); var a = []; for (var k = 0; k < 32; k++) a.push(...b); data.n = a.length;", nil},
		{"splice at the end", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.splice(a.length, 0, ...b); data.n = a.length;", nil},
		{"splice at the front", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.splice(0, 0, ...b); data.n = a.length;", nil},
		{"unshift", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.unshift(...b); data.n = a.length;", nil},
		// Reached through Function.prototype.call or a bound function
		// (#959 review r1016g M1: 1.42 to 1.58 times the budget).
		{"push through call", "var b = new Array(N >> 4).fill(1.5); var a = []; var p = a.push; for (var k = 0; k < 16; k++) p.call(a, ...b); data.n = a.length;", at45},
		{"bound push", "var b = new Array(N >> 4).fill(1.5); var a = []; var bp = a.push.bind(a); for (var k = 0; k < 16; k++) bp(...b); data.n = a.length;", at45},
		{"splice through call", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) Array.prototype.splice.call(a, a.length, 0, ...b); data.n = a.length;", at45},
		{"unshift through call", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) [].unshift.call(a, ...b); data.n = a.length;", at45},
	} {
		fs := tc.fs
		if fs == nil {
			fs = []float64{0.45, 0.6}
		}
		for _, f := range fs {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				withinEighth(t, budget, tc.body, int(f*budget/16), 1, false)
			})
		}
	}
}

// A call's spread into a callee that may keep its items, reached in a
// way the count followed to no array it grows, passed at 1.15 to 2.27
// times the budget, where base failed them (#959 review r1016h M3): a
// this the spread gives, call bound or reached through Reflect.apply,
// and a Proxy of push or of an array are followed to the array; any
// other is asked as one that keeps them all (jsBlindPeak). Each passes
// within an eighth or fails. A bound push into a fresh array each time
// passed at 1.19 times at 0.45 on 82c30882, and at 1.16 with 16 bytes
// an item asked for the bound call's copy (boundCopy).
func TestParseAllocIterKeepingCalleesWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, tc := range []struct {
		name, body string
		fs         []float64 // nil: 0.3, 0.45 and 0.6
	}{
		{"array-like push", "var b = new Array(N >> 4).fill(1.5); var a = {length: 0}; for (var k = 0; k < 16; k++) [].push.call(a, ...b); data.n = a.length;", nil},
		{"this in the spread", "var b = new Array(N >> 4).fill(1.5); var a = []; var p = a.push; var ab = [a].concat(b); for (var k = 0; k < 16; k++) p.call(...ab); data.n = a.length;", nil},
		{"bound call", "var b = new Array(N >> 4).fill(1.5); var a = []; var pc = Function.prototype.call.bind(a.push); for (var k = 0; k < 16; k++) pc(a, ...b); data.n = a.length;", nil},
		{"proxy of push", "var b = new Array(N >> 4).fill(1.5); var a = []; var pp = new Proxy(a.push, {}); for (var k = 0; k < 16; k++) pp.call(a, ...b); data.n = a.length;", nil},
		{"call through Reflect.apply", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) Reflect.apply(Function.prototype.call, a.push, [a, ...b]); data.n = a.length;", nil},
		{"proxy of an array", "var b = new Array(N >> 4).fill(1.5); var a = new Proxy([], {}); for (var k = 0; k < 16; k++) a.push(...b); data.n = a.length;", nil},
		{"many arrays bound", "var b = new Array(N >> 4).fill(1.5); var keep = []; for (var k = 0; k < 16; k++) { var a = []; a.push.bind(a)(...b); keep.push(a); } data.n = keep.length;", nil},
		// A bound function keeps the arguments bound with it, and a
		// generator or closure the rest or arguments it was called with:
		// bound into push, kept by push, and kept by a generator or a
		// closure, these passed at 1.29 to 3.77 times the budget (#959
		// review r1016i M-2).
		{"bind args push", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) [].push.bind(a, ...b)(); data.n = a.length;", nil},
		{"bind args call", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) Function.prototype.bind.call([].push, a, ...b)(); data.n = a.length;", nil},
		{"keep bound args", "var b = new Array(N >> 4).fill(1.5); var a = []; function g() {} for (var k = 0; k < 16; k++) a.push(g.bind(null, ...b)); data.n = a.length;", nil},
		{"gen rest", "var b = new Array(N >> 4).fill(1.5); var a = []; function* g(...r) { yield r; } for (var k = 0; k < 16; k++) a.push(g(...b)); data.n = a.length;", nil},
		{"closure keep", "var b = new Array(N >> 4).fill(1.5); var a = []; function mk() { var r = arguments; return function () { return r; }; } for (var k = 0; k < 16; k++) a.push(mk(...b)); data.n = a.length;", nil},
	} {
		fs := tc.fs
		if fs == nil {
			fs = []float64{0.3, 0.45, 0.6}
		}
		for _, f := range fs {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				withinEighth(t, budget, tc.body, int(f*budget/16), 1, false)
			})
		}
	}
}

// iterReps is how many times a row whose peak hangs on when the runtime
// collects is parsed: GOTTP_ITER_REPS, or 4. Those that passed past the
// eighth did so in 1 run of 12 to 60, so a check of them sets it to 40.
func iterReps() int {
	n := 4
	if v := os.Getenv("GOTTP_ITER_REPS"); v != "" {
		fmt.Sscan(v, &n)
	}
	return max(n, 1)
}

// iterMiB is the budget, in MiB, of a row whose peak hangs on when the
// runtime collects: GOTTP_ITER_MIB, or def. Some passed past the eighth
// only at 256.
func iterMiB(def int64) int64 {
	n := def
	if v := os.Getenv("GOTTP_ITER_MIB"); v != "" {
		fmt.Sscan(v, &n)
	}
	return max(n, 16) << 20
}

// What a script's callee keeps of a call's items (its arguments object,
// a generator's or a closure's hold on it) is made as the callee is
// entered. Counted as the spread stepped the items, a collection during
// the steps lowered the count to a heap that didn't hold it yet, and
// these passed at 1.33 to 1.42 times the budget, where base failed them
// (#959 round 11). A bound function's later call makes its arguments
// object past any check, and a call into push that grows its array
// holds the old copy beside the new: those passed past the eighth in 1
// or 2 runs of 40 to 60, as the runtime collected. Reached through
// Reflect.apply, a push that grows its array held its ask only until the
// call began, and a collection ending while the call held it left the
// next call past the count: it passed at 1.18 to 1.30 times a 64 MiB
// budget in 1 to 4 runs of 40 (#959 round 16; base passed it within
// the budget). Each passes within an eighth or fails.
func TestParseAllocIterKeptArgsWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	reps := iterReps()
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"return args", F + "function g() { return arguments; } var A = g(...a); data.n = f(...A);", 0.06},
		{"closure fwd", F + "function g() { var A = arguments; return function () { return f(...A); }; } data.n = g(...a)();", 0.06},
		{"gen fwd", F + "function* g() { yield 0; yield f(...arguments); } var it = g(...a); it.next(); data.n = it.next().value;", 0.06},
		{"async fwd", F + "async function g() { await null; return f(...arguments); } g(...a); data.n = 1;", 0.06},
		{"gen fwd2", F + "function* g() { yield 0; yield f(...arguments); } function* g1() { yield 0; yield* g(...arguments); } var it = g1(...a); it.next(); it.next(); data.n = it.next().value;", 0.03},
		{"bind of bound spread", F + "var g = f.bind(null, 1).bind(null, ...a); data.n = g();", 0.06},
		{"this in the spread", "var b = new Array(N >> 4).fill(1.5); var a = []; var p = a.push; var ab = [a].concat(b); for (var k = 0; k < 16; k++) p.call(...ab); data.n = a.length;", 0.3},
		{"push through Reflect.apply", "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) Reflect.apply(Function.prototype.call, a.push, [a, ...b]); data.n = a.length;", 0.3},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), reps, false)
		})
	}
}

// Rest parameters passed down a chain of calls keep a copy of the
// items in each, and each call makes another while the watch's
// collection marks them: beside a parse keeping about 100 MiB of a 256
// MiB budget, a collection let it make 36 to 110 MiB more, and outside
// a hold nothing failed it for that, so it passed at 1.18 to 1.30
// times the budget in 3 or 4 runs of 4, where base failed it and
// 632ab6e3 passed within (#959 round 16). Each passes within an eighth
// or fails.
func TestParseAllocIterRestChainWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(256)
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	reps := iterReps()
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"mutual rest", F + "function p(d, ...x) { return d ? q(d - 1, ...x) : x; } function q(d, ...x) { return p(d, ...x); } var X = p(2, ...a); data.n = f(...X);", 0.03},
		{"recur rest", F + "function r(d, ...x) { return d ? r(d - 1, ...x) : x; } var X = r(3, ...a); data.n = f(...X);", 0.03},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), reps, false)
		})
	}
}

// A push(...b) whose growth copies the ask credited all as collected
// passed at 1.21 times the budget in about 1 run of 30, into a
// subclass's array, one under another prototype or a plain one: the
// collection that marked while the push grew the array kept the copies
// it made as live (#959 review r1016k M5). Each passes within an eighth
// or fails early, over 30 runs at least.
func TestParseAllocIterGrowCopiesWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	B := "var b = new Array(N).fill(1.5); "
	E := " a.push(...b); data.n = a.length;"
	reps := max(iterReps(), 30)
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"subclass", B + "class K extends Array {} var a = new K();" + E, 0.128},
		{"proto", B + "var a = []; Object.setPrototypeOf(a, Object.create(Array.prototype));" + E, 0.128},
		{"plain", B + "var a = [];" + E, 0.128},
	} {
		t.Run(fmt.Sprintf("%s/%.3f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), reps, true)
		})
	}
}

// Array.of with a this that is a constructor other than Array makes
// its result with new and gives it each item as a property, not a
// slot: counted as Array's slots, a spread into it passed at 1.38 times
// the budget, and sixteen of them pushed at 2.25 (#959 review r1016j
// M-1). Each passes within an eighth or fails.
func TestParseAllocIterArrayOfWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	A := "var a = new Array(N).fill(1.5); function C() {} "
	P := "var b = new Array(N >> 4).fill(1.5); var a = []; function C() {} for (var k = 0; k < 16; k++) "
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"ctor", A + "var r = Array.of.call(C, ...a); data.n = 1;", 0.1},
		{"object", A + "var r = Array.of.call(Object, ...a); data.n = 1;", 0.1},
		{"own of", A + "C.of = Array.of; var r = C.of(...a); data.n = 1;", 0.1},
		{"ctor chunks", P + "a.push(Array.of.call(C, ...b)); data.n = a.length;", 0.3},
		{"bound ctor chunks", "var ao = Array.of.bind(function C() {}); " + P + "a.push(ao(...b)); data.n = a.length;", 0.3},
		{"bind ctor chunks", P + "a.push(Array.of.bind(C, ...b)()); data.n = a.length;", 0.3},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), 2, false)
		})
	}
}

// A spread through a bound call (Function.prototype.call.bind([].push))
// was asked as call's this being the spread's first item, past the
// call's own first argument: with that item an empty array, sixteen
// chunks pushed onto one passed to 1.14 times the budget, and a callee
// keeping its arguments object, near the budget, ran with a 16th of
// garbage past it beside what its call reserved, to 1.13 times it
// (#959 review r1016j S-1). Each fails, or passes, within an eighth.
func TestParseAllocIterLateKeepWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	A := "var b = [[]].concat(new Array(N >> 4).fill(1.5)); var a = []; "
	P := "var b = new Array(N >> 4).fill(1.5); var a = []; "
	L := "for (var k = 0; k < 16; k++) "
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"bound call push", A + "var cp = Function.prototype.call.bind([].push); " + L + "cp(a, ...b); data.n = a.length;", 0.45},
		{"bindbind call push", A + "var cp = Function.prototype.bind.bind(Function.prototype.call)([].push); " + L + "cp(a, ...b); data.n = a.length;", 0.45},
		{"global args keep", P + "var K = []; function g() { K.push(arguments); } " + L + "g(...b); data.n = K.length;", 0.45},
		{"map args keep", P + "var M = new Map(); function g() { M.set(M.size, arguments); } " + L + "g(...b); data.n = M.size;", 0.45},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), iterReps(), true)
		})
	}
}

// What a function applied to a list keeps of it (its arguments object)
// stays counted once it returns, as a call's spread keeps it: asked at
// 228 bytes an item and counted none after, k.apply(null, a) of a k that
// returns arguments, spread again, passed at 1.30 times the budget
// (#959 round 12). Each passes within an eighth or fails. The hole was
// only ever in round 12's work: before it, apply asked 640 bytes an
// item and failed these at a tenth of the budget, so they pass on
// b01aee64; with the keep taken out of the count, they pass at 1.28 to
// 1.38 times (#959 review r1016k S1).
func TestParseAllocIterApplyKeepWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	for _, tc := range []struct{ name, body string }{
		{"apply keep", F + "function k() { return arguments; } var A = k.apply(null, a); data.n = f(...A);"},
		{"reflect apply keep", F + "function k() { return arguments; } var A = Reflect.apply(k, null, a); data.n = f(...A);"},
		{"bound apply keep", F + "function k() { return arguments; } var A = k.bind(null).apply(null, a); data.n = f(...A);"},
		{"construct keep", F + "function C() { this.A = arguments; } var c = Reflect.construct(C, a); data.n = f(...c.A);"},
	} {
		for _, f := range []float64{0.03, 0.06} {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				withinEighth(t, budget, tc.body, int(f*float64(budget)/16), 2, false)
			})
		}
	}
	// A function with a rest is asked the list and its stack copy alone
	// (#959 round 13), one reached through call a copy more. A
	// generator or async function keeps its frame past its return:
	// asked as a rest, g.apply(null, b) of a function* g(...r) passed at
	// 1.51 times the budget.
	for _, tc := range []struct{ name, body string }{
		// Through call, applied, call copies the list once more (asked
		// none, it passed at 1.135 times).
		{"call apply", "var b = new Array(N).fill(1.5); function f() { return arguments.length; } data.n = f.call.apply(f, [null].concat(b));"},
		{"gen rest apply", "var b = new Array(N).fill(1.5); function* g(...r) { yield r.length; } var it = g.apply(null, b); data.n = it.next().value;"},
		{"async rest apply", "var b = new Array(N).fill(1.5); var K; async function g(...r) { K = r; return 1; } g.apply(null, b); data.n = K.length;"},
		{"rest keep x4", "var b = new Array(N).fill(1.5); function k(...r) { return r; } var K = []; for (var i = 0; i < 4; i++) K.push(k.apply(null, b)); data.n = K.length;"},
		{"construct rest", "var b = new Array(N).fill(1.5); function C(...r) { this.r = r; } var c = Reflect.construct(C, b); data.n = c.r.length;"},
	} {
		for _, f := range []float64{0.07, 0.12, 0.25, 0.3} {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				withinEighth(t, budget, tc.body, int(f*float64(budget)/16), 2, false)
			})
		}
	}
}

// A derived class with no constructor of its own constructs its parent
// with every argument it is given: read as a function that makes
// neither, sixteen Reflect.construct(D, b) of a B that keeps arguments,
// pushed, passed at 3.88 times the budget where base failed them, new
// D(...b) at 2.13, and one call at 1.35 (#959 review r1016k M1). Each
// passes within an eighth or fails.
func TestParseAllocIterDerivedWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	BA := "class B { constructor() { this.A = arguments; } } "
	P := "var b = new Array(N >> 4).fill(1.5); var a = []; "
	L := "for (var k = 0; k < 16; k++) "
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"construct", F + BA + "class D extends B {} var c = Reflect.construct(D, a); data.n = f(...c.A);", 0.06},
		{"new", F + BA + "class D extends B {} var c = new D(...a); data.n = f(...c.A);", 0.06},
		{"two levels", F + BA + "class E extends B {} class D extends E {} var c = Reflect.construct(D, a); data.n = f(...c.A);", 0.06},
		{"function parent", F + "function B() { this.A = arguments; } class D extends B {} var c = Reflect.construct(D, a); data.n = f(...c.A);", 0.06},
		{"construct chunks", P + BA + "class D extends B {} " + L + "a.push(Reflect.construct(D, b)); data.n = a.length;", 0.6},
		{"new chunks", P + BA + "class D extends B {} " + L + "a.push(new D(...b)); data.n = a.length;", 0.4},
		{"bound new", F + BA + "class D extends B {} var G = D.bind(null, ...a); var c = new G(); data.n = f(...c.A);", 0.06},
		{"bound construct", F + BA + "class D extends B {} var c = Reflect.construct(D.bind(null), a); data.n = f(...c.A);", 0.06},
		{"trapped parent", F + "var K; class D extends new Proxy(function () {}, {construct(t, args) { K = args; return {}; }}) {} Reflect.construct(D, a); data.n = f(...K);", 0.06},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), 2, false)
		})
	}
	// A Proxy with an apply trap and no construct trap, constructed,
	// constructs its target: read as a Proxy whose trap counts none, a
	// parent B that keeps its arguments passed at 1.30 to 1.39 times
	// the budget, and sixteen Reflect.construct of it pushed at 3.6,
	// where base failed them (#959 review r1016l M3, M4). A trap is
	// given the list too, and may keep it: the apply-trap rows guard
	// that. Each runs at least 10 times (the timer's collections made
	// the singles fail in 7 of 10).
	FB := "function B() { this.A = arguments; } "
	Q := "new Proxy(B, {apply() { return 0; }})"
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"proxy parent", F + FB + "class D extends " + Q + " {} var c = Reflect.construct(D, a); data.n = f(...c.A);", 0.06},
		{"proxy parent new", F + FB + "class D extends " + Q + " {} var c = new D(...a); data.n = f(...c.A);", 0.06},
		{"proxy prototype", F + FB + "class D extends Object {} Object.setPrototypeOf(D, " + Q + "); var c = Reflect.construct(D, a); data.n = f(...c.A);", 0.06},
		{"proxy construct", F + FB + "var c = Reflect.construct(" + Q + ", a); data.n = f(...c.A);", 0.06},
		{"proxy construct chunks", P + FB + "var Q = " + Q + "; " + L + "a.push(Reflect.construct(Q, b)); data.n = a.length;", 0.45},
		{"proxy parent chunks", P + FB + "class D extends " + Q + " {} " + L + "a.push(Reflect.construct(D, b)); data.n = a.length;", 0.45},
		{"construct trap", F + "var K; var c = Reflect.construct(new Proxy(function () {}, {construct(t, args) { K = args; return {}; }}), a); data.n = f(...K);", 0.06},
		{"apply trap applied", F + "var K; var Q = new Proxy(function () {}, {apply(t, th, args) { K = args; }}); Q.apply(null, a); data.n = f(...K);", 0.06},
		{"apply trap reflect", F + "var K; var Q = new Proxy(function () {}, {apply(t, th, args) { K = args; }}); Reflect.apply(Q, null, a); data.n = f(...K);", 0.06},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), max(iterReps(), 10), false)
		})
	}
}

// Array.of with a this that is a constructor other than Array, or one
// not known (bound), keeps each item as a property of what it makes:
// counted none once it returns, sixteen Array.of.apply(C, b) pushed
// passed at 3.98 times the budget where base failed them, and
// Array.of.bind(C).apply(Array, a) at 1.16 in 14 runs of 40 (#959
// review r1016k M3, M4). Each passes within an eighth or fails.
func TestParseAllocIterArrayOfKeptWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	A := "var a = new Array(N).fill(1.5); function C() {} "
	P := "var b = new Array(N >> 4).fill(1.5); var a = []; function C() {} for (var k = 0; k < 16; k++) "
	for _, tc := range []struct {
		name, body string
		f          float64
		reps       int
	}{
		{"bound apply", A + "var A = Array.of.bind(C).apply(Array, a); data.n = Object.keys(A).length;", 0.06, max(iterReps(), 12)},
		{"apply chunks", P + "a.push(Array.of.apply(C, b)); data.n = a.length;", 0.45, 2},
		{"apply chunks", P + "a.push(Array.of.apply(C, b)); data.n = a.length;", 0.5, 2},
		{"reflect chunks", P + "a.push(Reflect.apply(Array.of, C, b)); data.n = a.length;", 0.45, 2},
		// These failed, but at 2.86 times the budget (#959 review r1016k
		// S2): they fail within the eighth.
		{"object chunks", P + "a.push(Array.of.apply(Object, b)); data.n = a.length;", 0.6, 2},
		{"reflect chunks", P + "a.push(Reflect.apply(Array.of, C, b)); data.n = a.length;", 0.6, 2},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), tc.reps, true)
		})
	}
}

// A script's function that keeps its arguments object while its own
// loop makes garbage makes no checks: the garbage went unmeasured and
// uncollected, g.apply(null, a) passing at 1.42 times the budget and
// g(...a) at 1.24 where base failed them, and arrays kept beside a
// loop's garbage at 1.31 (#959 review r1016k M2). Each passes within
// an eighth or fails.
func TestParseAllocIterChurnWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(64)
	G := "var s = 0; for (var k = 0; k < 400; k++) { var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); s += x.length; } "
	A := "var a = new Array(N).fill(1.5); "
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"args apply", A + "function g() { " + G + "return s + arguments.length; } data.r = g.apply(null, a);", 0.08},
		{"args apply", A + "function g() { " + G + "return s + arguments.length; } data.r = g.apply(null, a);", 0.06},
		{"args spread", A + "function g() { " + G + "return s + arguments.length; } data.r = g(...a);", 0.06},
		{"args kept", A + "function k() { return arguments; } var K = k.apply(null, a); " + G + "data.r = s + K.length;", 0.06},
		{"rest kept", A + "function k(...r) { return r; } var K = k.apply(null, a); " + G + "data.r = s + K.length;", 0.2},
		{"arrays", A + "var b = new Array(N).fill(2.5); var c = new Array(N).fill(3.5); " + G + "data.r = s + a.length + b.length + c.length;", 0.2},
		// A churn in a function the kept one calls, and one recursing
		// (#959 round 15: with a collection forced at most once an
		// eighth of the budget allocated, these passed at 1.16 to 1.22
		// times it).
		{"nested outer", A + "function g() { " + G + "return s; } function h() { return g() + arguments.length; } data.r = h.apply(null, a);", 0.06},
		{"recursion", A + "function r(n) { if (!n) return 0; var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); return x.length + r(n - 1); } function g() { var s = 0; for (var k = 0; k < 40; k++) s += r(10); return s + arguments.length; } data.r = g.apply(null, a);", 0.08},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), 2, false)
		})
	}
}

// A collection from the watch during a call, finding the live heap
// under the count, takes the count down to it: done while the call held
// the arguments object it was making, it took the hold off with it, and
// what the call made after the collection went uncounted. Two arguments
// objects kept beside a loop's garbage passed at 1.12 to 1.21 times a
// 256 MiB budget, the second apply asked against a count of 75 MiB with
// 200 MiB live (#959 round 16; round 15 failed it at that ask). Each
// passes within an eighth or fails.
func TestParseAllocIterKeptChurnWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(256)
	G := "var s = 0; for (var k = 0; k < 400; k++) { var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); s += x.length; } "
	A := "var a = new Array(N).fill(1.5); function k() { return arguments; } "
	for _, tc := range []struct {
		name, body string
		f          float64
	}{
		{"kept twice", A + "var K = k.apply(null, a), K2 = k.apply(null, a); " + G + "data.r = s + K.length + K2.length;", 0.06},
		{"kept twice", A + "var K = k.apply(null, a), K2 = k.apply(null, a); " + G + "data.r = s + K.length + K2.length;", 0.08},
		{"reflect twice", A + "var K = Reflect.apply(k, null, a), K2 = Reflect.apply(k, null, a); " + G + "data.r = s + K.length + K2.length;", 0.06},
		{"kept then churn", A + "var K = k.apply(null, a); " + G + "data.r = s + K.length;", 0.06},
	} {
		t.Run(fmt.Sprintf("%s/%.2f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*float64(budget)/16), max(iterReps(), 3), false)
		})
	}
}

// A script's own Math.max that pushes its arguments onto one array,
// called with a spread sixteen times, keeps each call's arguments as
// the array grows: it passed at 1.19 times a 256 MiB budget in one run
// of four where base failed it (#959 round 16). It passes within an
// eighth or fails.
func TestParseAllocIterWrapSpreadWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	budget := iterMiB(256)
	body := "var b = new Array(N).fill(1.5); var a = []; var mx = Math.max; Math.max = function () { a.push.apply(a, arguments); return mx.apply(null, arguments); }; for (var k = 0; k < 16; k++) Math.max(...b); data.n = a.length;"
	for _, f := range []float64{0.30} {
		t.Run(fmt.Sprintf("wrap max/%.2f", f), func(t *testing.T) {
			withinEighth(t, budget, body, int(f*float64(budget)/256), max(iterReps(), 6), false)
		})
	}
}

// A Set of the numbers a map made, spread: the map's array, the Set and
// the spread are kept at once. With a collection's junk raised to the
// heap it left, the spread's ask fitted where the heap held more, and it
// passed at 1.66 times a 64 MiB budget every run, where base and round
// 15 failed it (#959 round 16, review r1016a OVER). Each passes within
// an eighth or fails.
func TestParseAllocIterSetSpreadWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	body := "var a = [...Array(N)].map(function (_, i) { return i; }); var s = new Set(a); var k = [...s]; data.n = k.length;"
	for _, f := range []float64{0.50, 0.75, 0.90} {
		t.Run(fmt.Sprintf("Set spread/%.2f", f), func(t *testing.T) {
			withinEighth(t, budget, body, int(f*budget/100), 2, false)
		})
	}
}

// An array whose index is an accessor or isn't writable holds goja's
// own record of it where its values are, which the Sandbox counted and
// goja panicked at: a spread of such a source of 12,000 items or more
// failed the macro (#959 review r1016j M-3). Each runs as it does with
// the Sandbox off.
func TestParseAllocIterAccessorItems(t *testing.T) {
	G := "var b = new Array(40000).fill(1.5); Object.defineProperty(b, 0, {get() { return 2.5; }}); "
	for _, tc := range []struct{ name, body string }{
		{"push", G + "var a = []; a.push(...b); data.r = a.length;"},
		{"arguments", G + "function f() { return arguments.length; } data.r = f(...b);"},
		{"for-of", G + "var n = 0; for (var x of b) n += x; data.r = n;"},
		{"map", G + "var m = new Map(b.map(function (x, i) { return [i, x]; })); data.r = m.size;"},
		{"non-writable", "var b = new Array(40000).fill(1.5); Object.defineProperty(b, 3, {value: [1, 2], writable: false}); var k = [...b]; data.r = k.length;"},
		{"frozen", "var b = Object.freeze(new Array(40000).fill('ab')); var k = [...b, ...b]; data.r = k.length;"},
		{"getter this", "var a = []; var b = [a].concat(new Array(20000).fill(1.5)); Object.defineProperty(b, 0, {get() { return a; }}); var p = a.push; p.call(...b); data.r = a.length;"},
		{"value this", "var a = []; var b = [a].concat(new Array(20000).fill(1.5)); Object.defineProperty(b, 0, {value: a, writable: false}); var p = a.push; p.call(...b); data.r = a.length;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parsePeak(t, jsMacro(tc.body), iterOpts(256<<20)); err != nil {
				t.Errorf("Sandbox on: %v", err)
			}
		})
	}
}

// A source that grows while it is spread, a getter on its first item
// pushing onto it, spreads items past the length it was asked at: into
// push and into a function that reads arguments, these passed at 1.96
// and 1.32 times the budget (#959 review r1016i M-1). Each passes
// within an eighth or fails.
func TestParseAllocIterGrownSourceWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	G := "var c = new Array(N).fill(2.5); var b = [0]; Object.defineProperty(b, 0, {get() { b.push(...c); return 0; }}); "
	for _, tc := range []struct{ name, body string }{
		{"into push", G + "var a = []; a.push(...b); data.n = a.length;"},
		{"into arguments", G + "function f() { return arguments.length; } data.n = f(...b);"},
	} {
		for _, f := range []float64{0.65, 0.8} {
			t.Run(fmt.Sprintf("%s/%.2f", tc.name, f), func(t *testing.T) {
				withinEighth(t, budget, tc.body, int(f*budget/100), 1, false)
			})
		}
	}
}

// Each spread of one call holds its items on goja's stack beside the
// spreads before it: asked as the call's only spread, three spreads of
// one array into a function that reads arguments passed at up to 1.65
// times the budget, and a rest parameter's at 1.65 (#959 review r1016f
// M2). Each passes within an eighth or fails.
func TestParseAllocIterSpreadsWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	F := "var a = new Array(N).fill(1.5); function f() { return arguments.length; } "
	for _, tc := range []struct {
		name   string
		budget int64
		f      float64
		body   string
	}{
		{"three spreads", 64 << 20, 0.04, "data.n = f(...a, ...a, ...a);"},
		{"rest spread thrice", 64 << 20, 0.04, "function g(...r) { return f(...r, ...r, ...r); } data.n = g(...a);"},
		{"rest spread twice", 128 << 20, 0.045, "function g(...r) { return f(...r, ...r); } data.n = g(...a);"},
	} {
		t.Run(fmt.Sprintf("%s/%.3f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, tc.budget, F+tc.body, int(tc.f*float64(tc.budget)/16), 2, false)
		})
	}
}

// A call's several spreads into a built-in hold their items on goja's
// stack beside one another as a script callee's do, and push grows its
// array by them all: asked each as the call's only spread, ten spreads
// into push passed at 2.04 times the budget, three at 1.68, and ten
// into Array.of failed only past 1.13 (#959 review r1016g M2, S1). An
// apply of push grows its array too (1.37 times, M1), as does each of
// many arrays a push fills (1.24). Each passes within an eighth, or
// fails, those marked early within an eighth too.
func TestParseAllocIterNativeSpreadsWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	F := "var a = new Array(N).fill(1.5); "
	ten := strings.TrimSuffix(strings.Repeat("...a, ", 10), ", ")
	for _, tc := range []struct {
		name  string
		f     float64
		early bool
		body  string
	}{
		{"push three", 0.07, false, F + "var c = []; c.push(...a, ...a, ...a); data.n = c.length;"},
		{"push ten", 0.027, false, F + "var c = []; c.push(" + ten + "); data.n = c.length;"},
		{"Array.of ten", 0.027, true, F + "data.n = Array.of(" + ten + ").length;"},
		{"push four chunks", 0.45, true, "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 4; k++) a.push(...b, ...b, ...b, ...b); data.n = a.length;"},
		{"push apply", 0.45, false, "var b = new Array(N >> 4).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.push.apply(a, [...b]); data.n = a.length;"},
		{"many arrays push", 0.6, false, "var b = new Array(N >> 4).fill(1.5); var keep = []; for (var k = 0; k < 16; k++) { var a = []; a.push(...b); keep.push(a); } data.n = keep.length;"},
		// Chunks of 1-item arrays pushed onto one array: each call into
		// an array it doesn't find empty asks its growth's copies kept,
		// and a spread's fit is read against the Room as the last check
		// left it (#959 review r1016h round 9: 1.15 times the budget
		// while the fit first measured the garbage made since).
		{"push objs chunks", 0.6, false, "var b = []; for (var i = 0; i < (N >> 6); i++) b.push([i]); var a = []; for (var k = 0; k < 16; k++) a.push(...b); data.n = a.length;"},
	} {
		t.Run(fmt.Sprintf("%s/%.3f", tc.name, tc.f), func(t *testing.T) {
			withinEighth(t, budget, tc.body, int(tc.f*budget/16), 1, tc.early)
		})
	}
}

// A fill of an array made longer than its items asks before it makes
// the array dense: the write that does was made first, and the heap
// passed 1.53 times the budget before the fill failed (#959 review
// r1016f S1). It fails, or passes, within an eighth.
func TestParseAllocIterFillExtendWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, f := range []float64{0.6, 0.8} {
		t.Run(fmt.Sprintf("%.1f", f), func(t *testing.T) {
			withinEighth(t, budget, "var a = new Array(N >> 1).fill(1.5); a.length = N; a.fill(2.5); data.n = a.length;", int(f*budget/16), 1, true)
		})
	}
}

// A step over an array a push loop just made comes with the heap
// holding what the loop made since the runtime's last collection, which
// the count's items cancelled from the garbage measured (#959 review
// r1016d MUST-3: alternating numbers or strings and four-item arrays,
// about 0.9 times a 64 MiB budget live, passed at 1.15 to 1.25 times
// it). Base failed them, at 0.85 to 1.04 times.
func TestParseAllocIterAfterPushLoop(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, tc := range []struct{ name, body string }{
		{"pairs spread", "var a = []; for (var i = 0; i < N / 2; i++) a.push('k' + i, [i, i, i, i]); var k = [...a]; data.n = k.length;"},
		{"odd items spread", "var a = []; for (var i = 0; i < N; i++) a.push(i); for (var i = 1; i < a.length; i += 2) a[i] = [i, i, i, i]; var k = [...a]; data.n = k.length;"},
		{"pairs to Array.from", "var a = []; for (var i = 0; i < N / 2; i++) a.push(i, [i, i, i, i]); var b = Array.from(a); data.n = b.length;"},
	} {
		for _, n := range []int{153600, 153664} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				for range 2 {
					peak, err := parsePeak(t, jsMacro(strings.ReplaceAll(tc.body, "N", fmt.Sprint(n))), iterOpts(budget))
					runtime.GC()
					if err != nil {
						if !strings.Contains(err.Error(), "ParseAlloc") {
							t.Errorf("err %v, want ParseAlloc", err)
						}
						continue
					}
					if most := int64(budget + budget/8); peak > most {
						t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/budget)
					}
				}
			})
		}
	}
}

// What a script's own loop gave an array's items is counted item by
// item, so no layout of them is counted at the small ones (#959 review
// r1016c MF-B: sampled every n/64th item, an array of 245,760
// alternating numbers and arrays was counted at its numbers, and its
// spread passed at up to 2.45 times the budget; review r1016d MUST-2:
// a sample spread evenly still missed periods that don't divide the
// length, records of 24 fields passing at 1.6 times the budget and
// blocks of 656 at 5.6). An item's own items are counted too (rows).
func TestParseAllocIterSampledItems(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	loop := func(n int, body string) string {
		return fmt.Sprintf("var a = []; for (var i = 0; i < %d; i++) { %s } var k = [...a]; data.n = k.length;", n, body)
	}
	big := "[" + strings.TrimSuffix(strings.Repeat("j, ", 64), ", ") + "]"
	zeros := strings.TrimSuffix(strings.Repeat("0, ", 23), ", ")
	records := "var a = ['h']; for (var j = 0; j < 10000; j++) a.push(" + big + ", " + zeros + "); "
	const eight = "[i, i, i, i, i, i, i, i]"
	for _, tc := range []struct {
		name   string
		budget int64
		body   string
	}{
		{"period 2", 64 << 20, loop(245760, "a.push(i % 2 ? [i, i, i, i] : i);")},
		{"period 3", 64 << 20, loop(245760, "a.push(i % 3 ? [i, i, i, i] : i);")},
		{"period 4", 64 << 20, loop(245760, "a.push(i % 4 < 2 ? i : [i, i, i, i]);")},
		{"period 8", 64 << 20, loop(245760, "a.push(i % 8 < 4 ? i : [i, i, i, i]);")},
		{"period 64", 64 << 20, loop(245760, "a.push(i % 64 < 32 ? i : [i, i, i, i]);")},
		{"period 128", 64 << 20, loop(245760, "a.push(i % 128 < 64 ? i : [i, i, i, i]);")},
		{"pairs", 64 << 20, loop(245760, "if (i % 2 == 0) a.push('k' + i, [i, i, i, i]);")},
		{"rows of period 2", 64 << 20, loop(7680, "var r = []; for (var j = 0; j < 32; j++) r.push(j % 2 ? [i, j, i, j] : j); a.push(r);")},
		{"records of 24", 24 << 20, records + "var k = [...a]; data.n = k.length;"},
		{"records of 24 to Array.from", 24 << 20, records + "var k = Array.from(a); data.n = k.length;"},
		{"blocks of 656", 32 << 20, loop(400000, "a.push(i % 656 < 328 ? "+eight+" : i);")},
		{"blocks of 322 over a Fibonacci length", 24 << 20, loop(317811, "a.push(i % 322 < 161 ? "+eight+" : i);")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := tc.budget
			peak, err := parsePeak(t, jsMacro(tc.body), iterOpts(budget))
			runtime.GC()
			if err != nil {
				if !strings.Contains(err.Error(), "ParseAlloc") {
					t.Errorf("err %v, want ParseAlloc", err)
				}
				return
			}
			if most := budget + budget/8; peak > most {
				t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/float64(budget))
			}
		})
	}
}

// A spread whose setup's rebase took the ceiling an eighth past the
// budget still asks its peak of the budget (#959: a spread of 4.3
// million items filled, at 256 MiB, peaked at 1.31 times it). The
// parse before #959 failed it, loud, asking 640 bytes an item: this is
// a regression guard for the new count, not a red test of #959's.
func TestParseAllocIterPeakPastFloor(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 256 << 20
	body := "var a = [...Array(4297539)].fill(1); var k = [...a]; data.n = k.length;"
	peak, err := parsePeak(t, jsMacro(body), iterOpts(budget))
	runtime.GC()
	if err != nil {
		if !strings.Contains(err.Error(), "ParseAlloc") {
			t.Errorf("err %v, want ParseAlloc", err)
		}
		return
	}
	if most := int64(budget + budget/8); peak > most {
		t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/budget)
	}
}

// Valid scripts pass with a third more than they need: the most the
// heap grew by with the Sandbox off, a tenth off for its own measure's
// garbage (#959 review r1016a S1, S2: an array a fill made then
// iterated, a concat of 2e6 holes at 16 MiB). A for-of loop, a for-of
// over values() and a destructuring keep nothing of their arrays, so
// they ask nothing for the peak a spread of them would hold.
func TestParseAllocIterValid(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	off := &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: -1, Timeout: -1, ParseTimeout: 5 * time.Minute}}
	for _, tc := range []struct {
		name, body string
		least      int64 // the least budget it is given, past 1.35 times its need
	}{
		{"for-of", "var a = new Array(N).fill(1.5); var s = 0; for (var x of a) s += x; data.r = s > 0;", 0},
		{"for-of values", "var a = new Array(N).fill(1.5); var s = 0; for (var x of a.values()) s += x; data.r = s > 0;", 0},
		{"for-of entries", "var a = new Array(N/2|0).fill(1.5); var s = 0; for (var [i, x] of a.entries()) s += x; data.r = s > 0;", 0},
		{"destructuring", "var a = new Array(N).fill(1.5); var [x, y] = a; data.r = x + y;", 0},
		{"spread", "var a = new Array(N).fill(1); var k = [...a]; data.r = k.length;", 0},
		{"Array.from", "var a = new Array(N).fill(1); var k = Array.from(a); data.r = k.length;", 0},
		{"Map of entries", "var a = new Array(N/4|0).fill(0).map(function (_, i) { return i; }); var m = new Map(a.entries()); data.r = m.size;", 0},
		{"sparse spread", "var a = []; a.length = N; a[0] = 1; var k = [...a]; data.r = k.length;", 0},
		{"concat holey", "var a = []; a.length = 2 * N; a[5] = 1; var b = [].concat(a); data.r = b.length;", 0},
		{"call spread", "var a = new Array(N/4|0).fill(1); data.r = Math.max(...a);", 0},
		{"call spread to rest", "var a = new Array(N/4|0).fill(1); function f(...r) { return r.length; } data.r = f(...a);", 0},
		{"call spread to arguments", "var a = new Array(N/4|0).fill(1); function f() { return arguments.length; } data.r = f(...a);", 0},
		{"push spread chunks", "var b = new Array(N/32|0).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.push(...b); data.r = a.length;", 0},
		// One spread into an empty array asks what goja keeps of it, not
		// the copies its growth left (#959 review r1016h M1: asked 168
		// bytes an item, it failed at 1.35 times its need).
		{"one big push", "var b = new Array(N/2|0).fill(1.5); var a = []; a.push(...b); data.r = a.length;", 0},
		{"fresh arrays pushed", "var b = new Array(N/16|0).fill(1.5); var keep = []; for (var k = 0; k < 16; k++) { var a = []; a.push(...b); keep.push(a); } data.r = keep.length;", 0},
		{"splice spread chunks", "var b = new Array(N/32|0).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.splice(a.length, 0, ...b); data.r = a.length;", 0},
		{"unshift spread chunks", "var b = new Array(N/64|0).fill(1.5); var a = []; for (var k = 0; k < 16; k++) a.unshift(...b); data.r = a.length;", 0},
		{"three spreads to arguments", "var a = new Array(N/24|0).fill(1); function f() { return arguments.length; } data.r = f(...a, ...a, ...a);", 0},
		// Its need with the Sandbox off was measured at 23.7 to 25.6 MiB
		// on runners and GOMAXPROCS, its ask with it on is set by its
		// items: it passed at 31 MiB and failed at 30, so a runner
		// measuring 23 would fail it (#959 review r1016k S3). It is given
		// 1.35 times the most measured.
		{"rest spread twice to arguments", "var a = new Array(N/16|0).fill(1); function f() { return arguments.length; } function g(...r) { return f(...r, ...r); } data.r = g(...a);", 36 << 20},
		{"fill extended", "var a = new Array(N/2|0).fill(1.5); a.length = N; a.fill(2.5); data.r = a.length;", 0},
		{"rest forwarded twice to arguments", "var a = new Array(N/8|0).fill(1); function f() { return arguments.length; } function g2(...r) { return f(...r); } function g(...r) { return g2(...r); } data.r = g(...a);", 0},
		// A call spread of 1e6 items takes 9 seconds, so these spread a
		// quarter of them. No arguments object: a parameter's, an
		// arrow's, f.call's, and call's of call or bind, in one script.
		{"call spreads to a parameter", "var a = new Array(N/4|0).fill(1); function f(x) { return x; } var g = (x) => x; var c = Function.prototype.call; data.r = f(...a) + g(...a) + f.call(null, ...a) + c.call(f, null, ...a) + f.bind(null, ...a)();", 0},
		// Array.of, a Proxy with no apply trap and a bound chain into a
		// script's function, asked 640 or 180 bytes an item, failed at
		// 1.35 times their need where round 8 passed (#959 review r1016i
		// S-1).
		{"call spreads resolved", "var a = new Array(N/4|0).fill(1); function f() { return arguments.length; } var p = new Proxy(f, {}); var g = f.bind(null).bind(null); data.r = Array.of(...a).length + p(...a) + g(...a);", 0},
		// bind bound to a function (Function.prototype.bind.bind(f)) is
		// called with a this the count can't know: reading it as a
		// bound function panicked in goja (#959 round 11), and the
		// bound chains here must fit at 1.35 times their need.
		{"bind of bind", "var a = new Array(N/4|0).fill(1); function f() { return arguments.length; } var bb = Function.prototype.bind.bind(f); var g = f.bind(null, 1).bind(null, ...a); data.r = bb(null, ...a)() + g();", 0},
		{"for-of a Set", "var s = new Set(new Array(N).fill(0).map(function (_, i) { return i; })); var n = 0; for (var x of s) n += x; data.r = n > 0;", 0},
		{"Set spread", "var s = new Set(new Array(N).fill(0).map(function (_, i) { return i; })); var k = [...s]; data.r = k.length;", 0},
		{"Set destructured", "var s = new Set(new Array(N).fill(0).map(function (_, i) { return i; })); var [x, ...k] = s; data.r = k.length;", 0},
		{"Map keys spread", "var m = new Map(new Array(N/4|0).fill(0).map(function (_, i) { return [i, 1]; })); var k = [...m.keys()]; data.r = k.length;", 0},
		{"typed spread", "var t = new Float64Array(N); var k = [...t]; data.r = k.length;", 0},
		{"for-of typed", "var t = new Float64Array(N); var n = 0; for (var x of t) n += x; data.r = n === 0;", 0},
		{"pushed then spread", "var all = []; for (var i = 0; i < N; i++) all.push(i * 1.5); var k = [...all]; data.r = k.length;", 0},
		// f.apply of a plain array into a function that reads arguments
		// failed at 1.35 times its need where round 9 passed (#959 review
		// r1016j M-2).
		{"user apply", "function f() { return arguments.length; } var b = new Array(524288).fill(1.5); data.r = f.apply(null, b);", 0},
		// A getter or a non-writable value on an index of a spread's
		// source panicked goja as the items were counted (#959 review
		// r1016j M-3).
		{"getter item", "var b = new Array(N/16|0).fill(1.5); Object.defineProperty(b, 0, {get() { return 2.5; }}); Object.defineProperty(b, 1, {value: 3, writable: false}); var a = []; a.push(...b); data.r = a.length;", 0},
		{"frozen spread", "var b = Object.freeze(new Array(N/16|0).fill(1.5)); var a = []; a.push(...b); data.r = a.length;", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(tc.body, "N", "1000000")
			var need int64
			for range 2 {
				peak, live, err := parseHeaps(t, jsMacro(body), off)
				if err != nil {
					t.Fatalf("Sandbox off: %v", err)
				}
				need = max(need, live, peak*10/11)
			}
			budget := max(need*135/100, 16<<20, tc.least)
			for range 2 {
				if _, err := parsePeak(t, jsMacro(body), iterOpts(budget)); err != nil {
					t.Errorf("needs %.1f MiB, given %.1f: %v", float64(need)/(1<<20), float64(budget)/(1<<20), err)
				}
			}
			runtime.GC()
		})
	}
}

// f.apply of 524288 items into a function that reads arguments
// needs about 103 MiB with the Sandbox off; asked 256 B an item past
// the live heap, it failed at a 130 MiB budget, 1.26 times its need,
// where round 9 sometimes passed (#959 review r1016j M-2). A fixed
// budget keeps the test from riding on the Sandbox-off measure.
func TestParseAllocIterUserApplyFits(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	body := "function f() { return arguments.length; } var b = new Array(524288).fill(1.5); data.r = f.apply(null, b);"
	for range 3 {
		if _, err := parsePeak(t, jsMacro(body), iterOpts(130<<20)); err != nil {
			t.Errorf("at 130 MiB: %v", err)
		}
		runtime.GC()
	}
}

// The same apply needed 88.5 MiB on a runner, so its budget was 119.4
// MiB, and failed there, asked 228 bytes an item whatever its function
// makes (#959 round 13, CI on 51ba8b4f). Asked what the function makes
// of each item, as a call's spread is, it fits at 1.35 times the least
// need it measures (86 MiB), and one with a rest parameter or neither
// fits at 1.35 times their 29 MiB.
func TestParseAllocIterUserApplyFitsLowNeed(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	for _, tc := range []struct {
		name, body string
		mib        int64
	}{
		{"arguments", "function f() { return arguments.length; } var b = new Array(524288).fill(1.5); data.r = f.apply(null, b);", 116},
		{"reflect", "function f() { return arguments.length; } var b = new Array(524288).fill(1.5); data.r = Reflect.apply(f, null, b);", 116},
		{"rest", "function f(...r) { return r.length; } var b = new Array(524288).fill(1.5); data.r = f.apply(null, b);", 40},
		{"neither", "function f() { return 1; } var b = new Array(524288).fill(1.5); data.r = f.apply(null, b);", 40},
		{"math max", "var b = new Array(524288).fill(1.5); data.r = Math.max.apply(null, b);", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 3 {
				if _, err := parsePeak(t, jsMacro(tc.body), iterOpts(tc.mib<<20)); err != nil {
					t.Errorf("at %d MiB: %v", tc.mib, err)
				}
				runtime.GC()
			}
		})
	}
}

// A loop of garbage beside a heap near the budget collects at most a
// geometric few times, not at each check (#959 review r1016a S3: 316
// collections in 5.4 seconds). The loop's pushes make no checks: since
// round 14 (review r1016k M2) a timer measures their garbage as well,
// asking room for what the heap grows during a collection it runs
// beside the script, so the push loop is collected too: 233 to 251
// collections here at GOMAXPROCS 2 and 4 (154 on 5a0f925b), in the
// same 3.1 to 3.6 seconds.
func TestParseAllocIterGarbageCollectsFew(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	body := "var keep = []; for (var k = 0; k < 50; k++) keep.push([...Array(65536)]); var s = 0; for (var k = 0; k < 200; k++) { var g = []; for (var i = 0; i < 5000; i++) g.push('x' + i); s += [...g].length; } data.r = s;"
	ct := compileT(t, jsMacro(body)+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", iterOpts(64<<20))
	runtime.GC()
	f0 := forcedGCs()
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	n := forcedGCs() - f0
	t.Logf("%d forced collections", n)
	if n > 280 {
		t.Errorf("%d forced collections, want 280 at most", n)
	}
}
