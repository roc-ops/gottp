package macro

import (
	"fmt"
	"math"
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
	dup := func(m int) string {
		return "{" + strings.TrimSuffix(strings.Repeat(`"key":0,`, m), ",") + "}"
	}
	// Three keys, each m/3 times, with values goja boxes (past 255) or
	// arrays: only the last of each is kept.
	dupVals := func(m int, val func(i int) string) string {
		var b strings.Builder
		b.WriteString("{")
		for i := 0; i < m; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `"k%d":%s`, i%3, val(i))
		}
		b.WriteString("}")
		return b.String()
	}
	num := func(i int) string { return fmt.Sprint(1000 + i) }
	arr := func(i int) string { return "[1,2,3,[4]]" }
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
		// A key more than once is one member (#952 review r952g S3).
		{"dup 30", rep(dup(30), 10000)},
		{"dup 3000", rep(dup(3000), 200)},
		{"dup a b a", rep(`{"ab":0,"cd":0,"ab":0,"\u0061b":0}`, 100000)},
		{"dup numbers 30", rep(dupVals(30, num), 20000)},
		{"dup numbers 3000", rep(dupVals(3000, num), 200)},
		{"dup arrays 300", rep(dupVals(300, arr), 2000)},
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

// growCap is the capacity append gives a slice of 16-byte values that
// hold pointers, as goja's JSON.parse grows an array's items and an
// object's keys (#952 review r952g M1: with Go's 8-byte header on a
// block of pointers past 512 bytes, which the model left out, 257 items
// were a capacity of 303, not 512), for each n up to 300,000.
func TestGrowCapMatchesAppend(t *testing.T) {
	var vals []goja.Value
	var keys []string
	for n := 1; n <= 300000; n++ {
		vals = append(vals, nil)
		keys = append(keys, "")
		want := growCap(int64(n))
		if int64(cap(vals)) != want || int64(cap(keys)) != want {
			t.Fatalf("%d items: capacity %d ([]Value) and %d ([]string), growCap %d", n, cap(vals), cap(keys), want)
		}
	}
	// On the heap, as goja's are (Go 1.25 starts a slice that stays in
	// its function on the stack).
	grownVals, grownKeys = vals, keys
}

var (
	grownVals []goja.Value
	grownKeys []string
)

// JSON.parse's charge for an array of n small ints, and an object of n
// members, is within a tenth of the heap goja keeps for it, for n from
// 1 to 300,000 (#952 review r952g M1), each measured on copies that add
// up to at least 4 MiB.
func TestJSONCostSizes(t *testing.T) {
	if raceEnabled {
		t.Skip("unit sizes; runs without -race")
	}
	rep := func(item string, n int) string {
		return strings.TrimSuffix(strings.Repeat(item+",", n), ",")
	}
	var ns []int
	for n := 1; n <= 300000; n += max(1, n/6) {
		ns = append(ns, n)
	}
	ns = append(ns, 129, 257, 300, 1025, 1536, 1537, 3000, 300000)
	lo, hi := map[string]float64{}, map[string]float64{}
	defer func() {
		t.Logf("charged/kept: arrays %.3f to %.3f, objects %.3f to %.3f", lo["array"], hi["array"], lo["object"], hi["object"])
	}()
	for _, n := range ns {
		var o strings.Builder
		o.WriteString("{")
		for i := 0; i < n; i++ {
			if i > 0 {
				o.WriteString(",")
			}
			fmt.Fprintf(&o, `"%d":0`, i)
		}
		o.WriteString("}")
		for _, kind := range []struct{ name, one string }{{"array", "[" + rep("0", n) + "]"}, {"object", o.String()}} {
			one := kind.one
			vm := goja.New()
			vm.Set("one", one)
			if _, err := vm.RunString("var t1 = ('' + one).slice(0); var keep;"); err != nil {
				t.Fatal(err)
			}
			copies := max(1, int(4<<20/max(jsonCost(vm.Get("t1")), 1)))
			vm.Set("src", "["+rep(one, copies)+"]")
			if _, err := vm.RunString("var t = ('' + src).slice(0); src = null; one = null;"); err != nil {
				t.Fatal(err)
			}
			// The outer array is the model's too: take it away.
			cost := jsonCost(vm.Get("t"))
			before := liveHeap()
			if _, err := vm.RunString("keep = JSON.parse(t)"); err != nil {
				t.Fatal(err)
			}
			real := liveHeap() - before
			runtime.KeepAlive(vm)
			r := float64(cost) / float64(real)
			if lo[kind.name] == 0 || r < lo[kind.name] {
				lo[kind.name] = r
			}
			hi[kind.name] = max(hi[kind.name], r)
			if r < 0.9 || r > 1.1 {
				t.Errorf("%s of %d (%d copies): charged %d, kept %d: %.3f, want 0.9 to 1.1", kind.name, n, copies, cost, real, r)
			}
		}
	}
}

// A text nested deep is the parse's stack as well as its containers,
// and one it doesn't close is its containers all the same (#952 review
// r952g S1: '['.repeat(3e6) was charged nothing and ended the process
// with a stack overflow): it fails, and its scan stops at the budget,
// taking little of it. One nested 20,000 deep passes.
func TestJSONParseDeepFailsCleanly(t *testing.T) {
	if raceEnabled {
		t.Skip("large texts; runs without -race")
	}
	for _, tc := range []struct {
		name, text string
		pass       bool
	}{
		{"[ * 3M", "'['.repeat(3000000)", false},
		{"[ * 20M", "'['.repeat(20000000)", false},
		{"[ * 3M, closed", "'['.repeat(3000000) + ']'.repeat(3000000)", false},
		{`{"a": * 1M, closed`, `'{"a":'.repeat(1000000) + '0' + '}'.repeat(1000000)`, false},
		{"[ * 20k, closed", "'['.repeat(20000) + ']'.repeat(20000)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString("var keep; var t = " + tc.text + ";"); err != nil {
				t.Fatal(err)
			}
			live := liveHeap()
			m := memlimit.Start(live+256<<20, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			if err := m.Check(live, func() string { return "fill" }); err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := vm.RunString("keep = JSON.parse(t)")
			runtime.ReadMemStats(&after)
			switch made := after.TotalAlloc - before.TotalAlloc; {
			case tc.pass && err != nil:
				t.Errorf("%v, want it to pass", err)
			case !tc.pass && err == nil:
				t.Errorf("passed, want it to fail")
			case !tc.pass && made > 32<<20:
				t.Errorf("made %d MiB before it failed, want little", made>>20)
			}
			runtime.KeepAlive(vm)
		})
	}
	// Past what Go's stack can hold, whatever the budget.
	vm := goja.New()
	vm.Set("t", strings.Repeat("[", jsonDeepest+1)+strings.Repeat("]", jsonDeepest+1))
	if got := jsonCost(vm.Get("t")); got != jsonTooDeep {
		t.Errorf("%d levels: cost %d, want jsonTooDeep", jsonDeepest+1, got)
	}
	// And the scan stops there, with no budget to stop it (ParseAlloc
	// off): it built its stack of all 3,145,728 levels, 97 MiB made
	// (39 MiB now), and took 1 to 2.5 s under -race (#952 round 17, CI).
	const deep = 3 * jsonDeepest
	vm.Set("t", strings.Repeat("[", deep)+strings.Repeat("]", deep))
	text := vm.Get("t")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := jsonCostUpTo(text, math.MaxInt64)
	runtime.ReadMemStats(&after)
	if got != jsonTooDeep {
		t.Errorf("%d levels: cost %d, want jsonTooDeep", deep, got)
	}
	if made := after.TotalAlloc - before.TotalAlloc; made > 56<<20 {
		t.Errorf("%d levels: the scan made %d MiB, want it to stop past %d levels", deep, made>>20, jsonDeepest)
	}
}

// A text too short for its cost to be checked makes less than small,
// whatever its shape (#952 review r952g S2: nested arrays are 304 bytes
// a char, and 320 chars of them, 97 KB, weren't counted): the longest
// such text of nested arrays, and of empty ones, costs less than small.
func TestJSONParseGateCoversShapes(t *testing.T) {
	const gate = 310 // jsMemPrelude's bytes a char
	n := (memlimit.Small+gate-1)/gate - 1
	vm := goja.New()
	for _, text := range []string{
		strings.Repeat("[", n/2) + strings.Repeat("]", n/2),
		"[" + strings.TrimSuffix(strings.Repeat("[],", n/3), ",") + "]",
		"[" + strings.TrimSuffix(strings.Repeat("{},", n/3), ",") + "]",
		strings.Repeat(`{"":`, n/5) + "0" + strings.Repeat("}", n/5),
	} {
		if c := jsonCost(vm.ToValue(text)); c >= memlimit.Small {
			t.Errorf("%d chars of %.10s...: cost %d, want under %d", len(text), text, c, memlimit.Small)
		}
	}
}

// An escaped key is the char it stands for (#952 review r952h M1: "\n"
// was keyed as "n", so {"n": big, "\n": 0} was charged as one key that
// took the small value): each escape's key is told apart from the
// letter after its backslash, and is the same key as its char.
func TestJSONCostEscapedKeys(t *testing.T) {
	arr := "[" + strings.TrimSuffix(strings.Repeat("0,", 2000), ",") + "]"
	cost := func(text string) int64 {
		vm := goja.New()
		vm.Set("src", text)
		v, err := vm.RunString("('' + src).slice(0)")
		if err != nil {
			t.Fatal(err)
		}
		return jsonCost(v)
	}
	for _, tc := range []struct{ esc, letter, char string }{
		{`\n`, "n", `\u000a`}, {`\t`, "t", `\u0009`}, {`\b`, "b", `\u0008`},
		{`\f`, "f", `\u000c`}, {`\r`, "r", `\u000d`}, {`\/`, "Q", "/"},
		{`\\`, "Q", `\u005c`}, {`\"`, "Q", `\u0022`},
	} {
		t.Run(tc.esc, func(t *testing.T) {
			// Two keys: the letter's big value is kept.
			two := cost(`{"` + tc.letter + `":` + arr + `,"` + tc.esc + `":0}`)
			want := cost(`{"` + tc.letter + `":` + arr + `,"Z":0}`)
			if two != want {
				t.Errorf(`{"%s": big, "%s": 0} charged %d, want %d (two keys)`, tc.letter, tc.esc, two, want)
			}
			// One key: the escape and its char are the same key.
			one := cost(`{"` + tc.esc + `":` + arr + `,"` + tc.char + `":0}`)
			if dup := cost(`{"Z":` + arr + `,"Z":0}`); one != dup {
				t.Errorf(`{"%s": big, "%s": 0} charged %d, want %d (one key)`, tc.esc, tc.char, one, dup)
			}
		})
	}
}
