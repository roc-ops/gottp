package macro

import (
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// An iterator's results kept by hand (out[j] = it.next()) are counted
// (#952 review r952g): each is a {value, done} object of about 531
// bytes, past the item a for-of loop is counted for. Kept results stop
// within the documented bound: the budget plus an eighth of ParseAlloc.
func TestJSMemIteratorResultsKept(t *testing.T) {
	if raceEnabled {
		t.Skip("millions of results; runs without -race")
	}
	const setup = "var N = 400000, a = [], m = new Map(), st = new Set(), out = [];" +
		" for (var i = 0; i < N; i++) { m.set(i, i); st.add(i); } for (var i = 0; i < 50000; i++) a.push(i);"
	for _, it := range []string{"st.values()", "st.keys()", "st.entries()", "m.entries()", "m.keys()", "m.values()", "a.values()", "a.keys()", "a.entries()"} {
		t.Run(it, func(t *testing.T) {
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
			_, err := vm.RunString("for (var r = 0; r < 40; r++) { var it = " + it + ", x; while (!(x = it.next()).done) out.push(x); }")
			grown := liveHeap() - live
			runtime.KeepAlive(vm)
			if err == nil || !strings.Contains(err.Error(), "ParseAlloc") {
				t.Errorf("kept %d MiB of results against %d MiB: err %v", grown>>20, budget>>20, err)
			}
			t.Logf("kept %d MiB", grown>>20)
			if most := budget + (live+budget)/8; grown > most {
				t.Errorf("kept %d MiB past the bound of %d MiB", grown>>20, most>>20)
			}
		})
	}
}

// for...of, a spread and Array.from never show an iterator's results,
// so they count only its items, whether the iterator is the
// collection's own or one entries/keys/values made (their own
// [Symbol.iterator] re-tags them). It passes on the count before #959
// too: a regression guard.
func TestJSMemIteratorLoopsCountItems(t *testing.T) {
	if raceEnabled {
		t.Skip("millions of items; runs without -race")
	}
	const setup = "var N = 300000, a = [], m = new Map(), st = new Set();" +
		" for (var i = 0; i < N; i++) { a.push(i); m.set(i, i); st.add(i); }"
	// unit is what an item is counted for: 640 a Map pair, 16 a key or
	// a Set item, and for an array's iterator what its spread keeps (20
	// an item, 36 a key, 660 an entry: #959). A result counted too would
	// add 544. An array the setup pushed, which no check counted, is
	// counted too the first time it is iterated, 32 an item (#959 review
	// r1016a M2).
	for _, tc := range []struct {
		loop string
		unit int64
	}{
		{"var n = 0; for (var e of m.entries()) n++;", 640},
		{"var n = 0; for (var e of m.keys()) n++;", 16},
		{"var n = 0; for (var e of st.values()) n++;", 16},
		{"var n = 0; for (var e of a.values()) n++;", 20 + 32},
		{"var n = 0; for (var e of a.entries()) n++;", 660 + 32},
		{"var n = [...m.keys()].length + [...st.values()].length + [...a.values()].length;", 2*16 + 20 + 32},
		{"var n = Array.from(st.values()).length + Array.from(a.keys()).length;", 16 + 36 + 32},
		{"var it = m.entries(); it[Symbol.iterator](); var n = 0; while (!it.next().done) n++;", 640},
	} {
		t.Run(tc.loop, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(setup); err != nil {
				t.Fatal(err)
			}
			m := memlimit.Start(1<<40, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			before := m.Counted()
			if _, err := vm.RunString(tc.loop); err != nil {
				t.Fatal(err)
			}
			got := m.Counted() - before
			t.Logf("counted %d B an item", got/300000)
			if most := tc.unit*300000*11/10 + memlimit.Small; got > most {
				t.Errorf("counted %d, more than the items' %d", got, most)
			}
		})
	}
}
