package macro

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// jsonShapes are JSON texts of one shape of item, many times, that
// JSON.parse's charge is tested on (#952 review r952f M2).
func jsonShapes() []struct{ name, text string } {
	rep := func(item string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	obj := func(m int) string {
		var b strings.Builder
		b.WriteString("{")
		for i := 0; i < m; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, "\"k%d\":%d", i, i)
		}
		b.WriteString("}")
		return b.String()
	}
	var ids strings.Builder
	ids.WriteString("[")
	for i := 0; i < 100000; i++ {
		if i > 0 {
			ids.WriteString(",")
		}
		fmt.Fprintf(&ids, `{"id":%d,"up":%t}`, i*7, i%3 == 0)
	}
	ids.WriteString("]")
	const n = 300000
	return []struct{ name, text string }{
		{"{}", rep("{}", n)},
		{"[]", rep("[]", n)},
		{"[1,2]", rep("[1,2]", n)},
		{`["a"]`, rep(`["a"]`, n)},
		{`{"a":1}`, rep(`{"a":1}`, n)},
		{`{"a":"x","b":"y"}`, rep(`{"a":"x","b":"y"}`, n)},
		{"1.5", rep("1.5", n)},
		{"123", rep("123", n)},
		{"256", rep("256", n)},
		{"100000", rep("100000", n)},
		{"true", rep("true", n)},
		{"null", rep("null", n)},
		{`"ab"`, rep(`"ab"`, n)},
		{`"abcdefghijklmnopq"`, rep(`"abcdefghijklmnopq"`, n)},
		{`"é"`, rep(`"é"`, n)},
		{`"éx"`, rep(`"éx"`, n)},
		{`{"é":1}`, rep(`{"é":1}`, n)},
		{"[[[]]]", rep("[[[]]]", n/2)},
		{"obj 9", rep(obj(9), 30000)},
		{"obj 17", rep(obj(17), 20000)},
		{"obj 100", rep(obj(100), 3000)},
		{"obj 224", rep(obj(224), 1000)},
		{"obj 897", rep(obj(897), 300)},
		{"obj 1790", rep(obj(1790), 150)},
		{"obj 2000", rep(obj(2000), 150)},
		{"obj 5000", rep(obj(5000), 60)},
		{"obj 7300", rep(obj(7300), 40)},
		{"obj 30000", obj(30000)},
		{"obj 300000", obj(300000)},
		{"ids", ids.String()},
		{`"\"" * 3M`, `"` + strings.Repeat(`\"`, 3000000) + `"`},
		{`"é" * 1M`, `"` + strings.Repeat("é", 1000000) + `"`},
		{`"x" * 200`, rep(`"`+strings.Repeat("x", 200)+`"`, 30000)},
		{`"é" * 200`, rep(`"`+strings.Repeat("é", 200)+`"`, 30000)},
	}
}

// jsonCost is what JSON.parse keeps of a text (#952 review r952f M2:
// its count of commas and colons was 4 to 25 times under the real cost
// of a text of containers, and 1.5 to 2 times over one of small
// numbers or escapes): within a tenth of the heap goja's JSON.parse
// keeps, measured, for each shape.
func TestJSONCostMatchesHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("unit sizes; runs without -race")
	}
	for _, tc := range jsonShapes() {
		t.Run(tc.name, func(t *testing.T) {
			vm := goja.New()
			vm.Set("src", tc.text)
			if _, err := vm.RunString("var t = ('' + src).slice(0); var keep;"); err != nil {
				t.Fatal(err)
			}
			cost := jsonCost(vm.Get("t"))
			before := liveHeap()
			if _, err := vm.RunString("keep = JSON.parse(t)"); err != nil {
				t.Fatal(err)
			}
			real := liveHeap() - before
			runtime.KeepAlive(vm)
			r := float64(cost) / float64(real)
			t.Logf("charged %d, kept %d: %.3f", cost, real, r)
			if r < 0.9 || r > 1.1 {
				t.Errorf("charged %d, kept %d: %.2f of it, want 0.9 to 1.1", cost, real, r)
			}
		})
	}
}

// A JSON.parse that keeps its values fails when the budget can't hold
// them, at about the copy its cost says (#952 review r952f M2: 40 copies
// of an array of 30000 empty arrays, 700 MiB, passed a budget of 64
// MiB), and one that is just under passes.
func TestJSONParseKeptCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("unit sizes; runs without -race")
	}
	for _, tc := range []struct{ name, item string }{
		{"[]", "[]"}, {"{}", "{}"}, {`{"a":1}`, `{"a":1}`}, {"[1,2]", "[1,2]"}, {"1.5", "1.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "[" + strings.TrimSuffix(strings.Repeat(tc.item+",", 30000), ",") + "]"
			vm := goja.New()
			vm.Set("src", text)
			if _, err := vm.RunString("var t = ('' + src).slice(0); var keep = [];"); err != nil {
				t.Fatal(err)
			}
			one := jsonCost(vm.Get("t"))
			// Room for room copies past what is live now; the loop makes
			// twice that.
			const room, copies = 20, 40
			alloc := liveHeap() + room*one
			m := memlimit.Start(alloc, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			v, err := vm.RunString(fmt.Sprintf("var n = 0; try { for (; n < %d; n++) keep.push(JSON.parse(t)); } catch (e) {} n", copies))
			if err == nil {
				t.Fatalf("all %d copies of %d bytes each passed a budget for %d (n = %v)", copies, one, room, v)
			}
			// A rebase may let the count go an eighth past the budget.
			if kept := len(vm.Get("keep").Export().([]any)); kept < room-2 || kept > room+room/8+2 {
				t.Errorf("failed after %d copies, want about %d (the budget's)", kept, room)
			}
			runtime.KeepAlive(vm)
		})
	}
}
