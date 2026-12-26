package macro

import (
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// An array's iteration is counted by what each item it steps to keeps
// (#959): a for-of loop keeps none of them, so it passes beside an
// array far bigger than the room left, and a spread or a new Map, Set
// or object of an array passes with a third more room than it keeps.
// The iterator asked first that 640 bytes an item fit, its spread's
// growth garbage included, so a loop over an array of 300,000 items
// needed 183 MiB. What is counted before it is made (a Map's, a Set's
// or an object's entries) fails with a quarter less room than it keeps;
// a spread is counted as it is made, so it may pass by the eighth a
// rebase allows (TestJSMemArraySpreadsKept).
func TestJSMemArrayIterationNearBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("300k-item values; runs without -race")
	}
	const setup = "var N = 300000, a = [], s = [], pairs = []; for (var i = 0; i < N; i++) { a.push(i); s.push('k' + i); pairs.push([i, i]); }" +
		" var sparse = []; sparse.length = N; var keep, n;"
	for _, tc := range []struct {
		expr  string
		ahead bool // counted before it is made: fails at 0.75 times its size
	}{
		{"n = 0; for (var x of a) n++", false},
		{"n = 0; for (var x of s) n += x.length", false},
		{"n = 0; for (var [x, y] of pairs) n += y", false},
		{"n = 0; for (var x of a.values()) n++", false},
		{"n = 0; for (var x of a.keys()) n++", false},
		{"n = 0; for (var [i, x] of a.entries()) n += x", false},
		{"n = 0; for (var x of sparse) n++", false},
		{"n = 0; Array.from(a, function (x) { n++; return 0; }).length", false},
		{"n = 0; var it = a[Symbol.iterator](); while (!it.next().done) n++", false},
		{"n = 0; for (var c of 'abcdefghij'.repeat(N / 10)) n++", false},
		{"keep = [...a]", false},
		{"keep = [...s]", false},
		{"keep = [...a.keys()]", false},
		{"keep = [...a.entries()]", false},
		{"keep = Array.from(a.entries())", false},
		{"keep = [...sparse]", false},
		{"keep = new Map(pairs)", true},
		{"keep = new Set(a)", true},
		{"keep = new Set(s)", true},
		{"keep = Object.fromEntries(pairs)", true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			before := liveHeap()
			need, err := heapPeak(func() error { _, err := vm.RunString(tc.expr); return err })
			if err != nil {
				t.Fatal(err)
			}
			size := liveHeap() - before
			runtime.KeepAlive(vm)
			fs := []float64{1.35}
			if tc.ahead {
				fs = []float64{0.75, 1.35}
			}
			for _, f := range fs {
				vm := goja.New()
				if _, err := vm.RunString(setup); err != nil {
					t.Fatal(err)
				}
				// It passes with a third more room than it needs: the most
				// the heap grew while it ran (a spread holds its array's
				// old copy beside the new as it grows: #959 review r1016b),
				// and fails with a quarter less than it keeps. A loop keeps
				// nothing: it is given 2 MiB, a 16th of its array's slots.
				room := max(int64(f*float64(size)), 2<<20)
				if f > 1 {
					room = max(int64(f*float64(max(size, need))), 2<<20)
				}
				alloc := liveHeap() + room
				m := memlimit.Start(alloc, 0, nil)
				if err := jsMemoryChecks(vm, m, "m"); err != nil {
					t.Fatal(err)
				}
				if err := m.Check(alloc-1, func() string { return "fill" }); err != nil {
					t.Fatal(err)
				}
				_, err := vm.RunString(tc.expr)
				vm.RunString("keep = null") //nolint:errcheck
				runtime.KeepAlive(vm)
				if f < 1 && err == nil {
					t.Errorf("room %.2f of its %d bytes: passed, want it to fail", f, size)
				}
				if f > 1 && err != nil {
					t.Errorf("room %d bytes (%.2f of its %d, %d at its peak): %v, want it to pass", room, f, size, need, err)
				}
			}
		})
	}
}

// heapPeak runs do and returns the most the heap's objects grew by
// while it ran, garbage included: what a step needs room for.
func heapPeak(do func() error) (int64, error) {
	runtime.GC()
	base := heapObjects()
	var peak atomic.Uint64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	sample := func() {
		if h := heapObjects(); h > peak.Load() {
			peak.Store(h)
		}
	}
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			sample()
			time.Sleep(200 * time.Microsecond)
		}
	}()
	err := do()
	close(done)
	wg.Wait()
	sample()
	return int64(peak.Load()) - int64(base), err
}

func heapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// Spreads kept fail within the budget and an eighth of ParseAlloc, the
// bound a count made as items are stepped to allows (#959). The count
// before #959 (640 bytes an item, asked ahead) failed them too: a
// regression guard.
func TestJSMemArraySpreadsKept(t *testing.T) {
	if raceEnabled {
		t.Skip("millions of items; runs without -race")
	}
	const setup = "var a = [], s = 'abcdefghij'.repeat(20000), sparse = [], keep = []; for (var i = 0; i < 200000; i++) a.push(i); sparse.length = 200000;"
	for _, spread := range []string{"[...a]", "[...a.keys()]", "[...a.entries()]", "Array.from(a.values())", "[...sparse]", "[...s]"} {
		t.Run(spread, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			live := liveHeap()
			const budget = 64 << 20
			m := memlimit.Start(live+budget, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			if err := m.Check(live, func() string { return "fill" }); err != nil {
				t.Fatal(err)
			}
			_, err := vm.RunString("for (var r = 0; r < 2000; r++) keep.push(" + spread + ");")
			grown := liveHeap() - live
			runtime.KeepAlive(vm)
			if err == nil || !strings.Contains(err.Error(), "ParseAlloc") {
				t.Errorf("kept %d MiB of spreads against %d MiB: err %v", grown>>20, budget>>20, err)
			}
			t.Logf("kept %d MiB", grown>>20)
			if most := budget + (live+budget)/8; grown > most {
				t.Errorf("kept %d MiB past the bound of %d MiB", grown>>20, most>>20)
			}
		})
	}
}

// An iterator whose items would be more than the budget alone could
// never be spread, but a for-of loop over it keeps nothing and passes
// (#959: for (i of Array(n).keys()) is a range loop); its spread fails
// fast, before the heap has grown by half the budget.
func TestJSMemIterOverBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("millions of steps; runs without -race")
	}
	for _, tc := range []struct {
		expr string
		pass bool
	}{
		{"n = 0; for (var i of Array(2000000).keys()) n++", true},
		{"n = 0; for (var x of new Array(2000000)) n++", true},
		{"n = 0; for (var [i, x] of new Array(100000).entries()) n++", true},
		{"n = 0; for (var c of 'x'.repeat(1000000)) n++", true},
		{"keep = [...Array(2000000).keys()]", false},
		{"keep = Array.from(new Array(2000000).values())", false},
		{"keep = [...new Array(100000).entries()]", false},
		{"keep = [...'x'.repeat(1000000)]", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString("var n, keep;"); err != nil {
				t.Fatal(err)
			}
			live := liveHeap()
			const budget = 16 << 20
			m := memlimit.Start(live+budget, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			_, err := vm.RunString(tc.expr)
			grown := liveHeap() - live
			runtime.KeepAlive(vm)
			if tc.pass && err != nil {
				t.Errorf("%v, want it to pass", err)
			}
			if !tc.pass {
				if err == nil || !strings.Contains(err.Error(), "ParseAlloc") {
					t.Errorf("kept %d MiB: err %v, want ParseAlloc", grown>>20, err)
				}
				if grown > budget/2 {
					t.Errorf("kept %d MiB before failing, past half the %d MiB budget", grown>>20, budget>>20)
				}
			}
		})
	}
}

// jsArrayHas reads the items goja's arrays have, dense or sparse
// (#959): a goja whose arrays it can't read falls back to their
// lengths, and concat of a sparse array fails within its budget again.
func TestJSArrayHas(t *testing.T) {
	vm := goja.New()
	for _, c := range []struct {
		src  string
		want int
	}{
		{"[1, 2, 3]", 3},
		{"var a = [1, 2, 3]; delete a[1]; a", 2},
		{"var a = []; a.length = 1000000; a[0] = 1; a", 1},
		{"var a = []; a[100000000] = 1; a[5] = 2; a", 2},
		{"new Array(1000)", 0},
		{"new Array(1000).fill(0)", 1000},
	} {
		v, err := vm.RunString(c.src)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsArrayHas(v.ToObject(vm)); got != c.want {
			t.Errorf("%s: has %d, want %d", c.src, got, c.want)
		}
	}
}
