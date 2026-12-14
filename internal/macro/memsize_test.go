package macro

import (
	"runtime"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
	"go.starlark.net/starlark"
)

func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// A kept copy's charge is near what it takes (#952 review r952d M2): an
// undercount lets the kept copies pass the budget by as much before a
// rebase finds them, and an overcount fails a parse that fits. Each
// charge must be within 0.75 to 1.35 times the value's measured size: a
// meter with a budget of 0.75 times it (past the live heap) fails the
// check, and one of 1.35 times it passes.
func TestMemChargeNearSize(t *testing.T) {
	for _, tc := range []struct {
		name, setup, expr string
		check             func(*starlark.Thread, starlark.StringDict) error
	}{
		{"dict(d) 1000000", "d = {i: i for i in range(1000000)}", "dict(d)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "dict", starlark.Tuple{g["d"]}, 0)
		}},
		{"dict(d) 100000", "d = {i: i for i in range(100000)}", "dict(d)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "dict", starlark.Tuple{g["d"]}, 0)
		}},
		{"set(l) 1000000", "l = list(range(1000000))", "set(l)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "set", starlark.Tuple{g["l"]}, 0)
		}},
		{"list(a.elems())", "a = 'x' * 1000000\ne = a.elems()", "list(e)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "list", starlark.Tuple{g["e"]}, 0)
		}},
		{"list(a.codepoints())", "a = 'x' * 1000000\ne = a.codepoints()", "list(e)", func(th *starlark.Thread, g starlark.StringDict) error {
			it := memResult(th, g["a"], "codepoints", g["e"])
			return ctorCheck(th, "list", starlark.Tuple{it}, 0)
		}},
		{"list(l)", "l = list(range(1000000))", "list(l)", func(th *starlark.Thread, g starlark.StringDict) error {
			return ctorCheck(th, "list", starlark.Tuple{g["l"]}, 0)
		}},
		{"d.items()", "d = {i: i for i in range(1000000)}", "d.items()", func(th *starlark.Thread, g starlark.StringDict) error {
			return memMethodCheck(th, g["d"], "items", nil, 0)
		}},
		{"s.union([])", "s = set(range(1000000))", "s.union([])", func(th *starlark.Thread, g starlark.StringDict) error {
			return memMethodCheck(th, g["s"], "union", starlark.Tuple{starlark.NewList(nil)}, 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := &starlark.Thread{}
			g, err := starlark.ExecFileOptions(fileOptions, th, "x.star", tc.setup+"\ndef f(): return "+tc.expr, nil)
			if err != nil {
				t.Fatal(err)
			}
			before := liveHeap()
			v, err := starlark.Call(th, g["f"], nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			size := liveHeap() - before
			runtime.KeepAlive(v)
			v = nil
			for _, f := range []float64{0.75, 1.35} {
				base := liveHeap()
				alloc := base + int64(f*float64(size))
				m := memlimit.Start(alloc, 0, nil)
				// Fill the count to the budget, so the check rebases.
				if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
					t.Fatal(err)
				}
				setMemory(th, m, "m")
				err := tc.check(th, g)
				setMemory(th, nil, "")
				if f < 1 && err == nil {
					t.Errorf("budget %.2f of its %d bytes: passed, want an undercount to fail", f, size)
				}
				if f > 1 && err != nil {
					t.Errorf("budget %.2f of its %d bytes: %v, want an overcount to pass", f, size, err)
				}
			}
			runtime.KeepAlive(g)
		})
	}
}

// The same for the JavaScript built-ins' charges.
func TestJSMemChargeNearSize(t *testing.T) {
	const setup = "var N = 300000; var a = []; for (var i = 0; i < N; i++) a.push(i);" +
		" var pairs = a.map(function (i) { return [i, i]; }); var o = {}; for (var i = 0; i < N; i++) o['k' + i] = i;" +
		" var m = new Map(pairs); var js = JSON.stringify(o); var ja = JSON.stringify(a); var keep;"
	// These iterate an array, which first asks that its spread (640
	// bytes an item, growth's garbage included) fits: more than half
	// again their size leaves, so only the undercount is tested (#959).
	iterated := map[string]bool{"new Map(pairs)": true, "new Set(a)": true, "Object.fromEntries(pairs)": true}
	for _, expr := range []string{
		"new Map(pairs)", "new Set(a)", "Object.fromEntries(pairs)", "Object.assign({}, o)",
		"Object.keys(o)", "Object.entries(o)", "[...m]", "JSON.parse(js)", "JSON.parse(ja)",
	} {
		t.Run(expr, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			before := liveHeap()
			if _, err := vm.RunString("keep = " + expr); err != nil {
				t.Fatal(err)
			}
			size := liveHeap() - before
			if _, err := vm.RunString("keep = null"); err != nil {
				t.Fatal(err)
			}
			for _, f := range []float64{0.75, 1.35} {
				vm := goja.New()
				if _, err := vm.RunString(setup); err != nil {
					t.Fatal(err)
				}
				alloc := liveHeap() + int64(f*float64(size))
				m := memlimit.Start(alloc, 0, nil)
				if err := jsMemoryChecks(vm, m, "m"); err != nil {
					t.Fatal(err)
				}
				if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
					t.Fatal(err)
				}
				_, err := vm.RunString("keep = " + expr)
				if f < 1 && err == nil {
					t.Errorf("budget %.2f of its %d bytes: passed, want an undercount to fail", f, size)
				}
				if f > 1 && err != nil && !iterated[expr] {
					t.Errorf("budget %.2f of its %d bytes: %v, want an overcount to pass", f, size, err)
				}
				runtime.KeepAlive(vm)
			}
			runtime.KeepAlive(vm)
		})
	}
}

// textWidth and textCount read a goja string as the regexps they
// replace did (#952 CI: a regexp walk of a long string was most of a
// Sandbox call's time): 1 for all ASCII, else 2, and a char's count.
func TestJSTextScan(t *testing.T) {
	vm := goja.New()
	for _, tc := range []struct {
		src           string
		width, commas int64
	}{
		{`""`, 1, 0},
		{`"a,b,,c"`, 1, 3},
		{`"é,a"`, 2, 1},
		{`"é".slice(1) + ",,"`, 1, 2},
		{`"aĀ".slice(0, 1)`, 1, 0},
		{`"x".repeat(100000) + "￿"`, 2, 0},
		{`12345`, 1, 0},
	} {
		v, err := vm.RunString(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if w := textWidth(v); w != tc.width {
			t.Errorf("width of %s = %d, want %d", tc.src, w, tc.width)
		}
		if c := textCount(v, ','); c != tc.commas {
			t.Errorf("commas of %s = %d, want %d", tc.src, c, tc.commas)
		}
	}
}
