package macro

import "testing"

// A script that keeps what it makes is stopped before the heap grows
// past its budget and an eighth (#952 review r952i 1, 2): a typed
// array's toLocaleString makes a string for each item before it joins
// them, and an array's iterator may be made before its array grows.
// The loop runs in a try: what the failed call made stays on goja's
// stack, so the heap after it is near its peak.
func TestJSMemStopsNearBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, c := range []backCase{
		{"typed toLocaleString", "", "for (var r = 0; r < 8; r++) keep.push(new Uint8Array(3000000).fill(255).toLocaleString());"},
		{"typed join", "", "for (var r = 0; r < 8; r++) keep.push(new Float64Array(3000000).join());"},
		{"array toLocaleString", "", "for (var r = 0; r < 8; r++) { var a = []; for (var i = 0; i < 1000000; i++) a.push(i * 7); keep.push(a.toLocaleString()); }"},
		{"iterator spread after grow", "", "for (var r = 0; r < 8; r++) { var a = []; var it = a[Symbol.iterator](); a.length = 4000000; keep.push([...it]); }"},
		{"iterator Array.from after grow", "", "for (var r = 0; r < 8; r++) { var a = []; var it = a[Symbol.iterator](); a.length = 4000000; keep.push(Array.from(it)); }"},
		{"values Array.from after grow", "", "for (var r = 0; r < 8; r++) { var a = []; var it = a.values(); a.length = 4000000; keep.push(Array.from(it)); }"},
		{"entries spread after grow", "", "for (var r = 0; r < 8; r++) { var a = []; var it = a.entries(); a.length = 400000; keep.push([...it]); }"},
		{"iterator lost from the cache", "", "for (var r = 0; r < 8; r++) { var a = []; var it = a[Symbol.iterator](); [1, 2][Symbol.iterator](); [3][Symbol.iterator](); a.length = 4000000; keep.push([...it]); }"},
		{"concat dense array-like", "var o = {length: 1000000, [Symbol.isConcatSpreadable]: true}; for (var i = 0; i < 1000000; i++) o[i] = i;", "for (var r = 0; r < 40; r++) keep.push([].concat(o));"},
		{"flat self", "var a = []; a.push(a);", "keep.push(a.flat(Infinity));"},
		// A missing item takes about 65 bytes in toReversed's and with's
		// result, not 16.
		{"toReversed sparse", "", "for (var r = 0; r < 8; r++) { var a = []; a.length = 1000000; keep.push(a.toReversed()); }"},
		{"with array-like holes", "var o = {length: 1000000, 0: 1, 999999: 1};", "for (var r = 0; r < 8; r++) keep.push(Array.prototype.with.call(o, 1, 2));"},
		// Long texts from few items: the check follows the text read, not
		// the items (#952 review r952j S2).
		{"join long item texts", "var o = {toString() { return 'x'.repeat(30000); }};", "keep.push(new Array(20000).fill(o).join(''));"},
		{"typed spread", "", "for (var r = 0; r < 8; r++) keep.push([...new Uint8Array(4000000)]);"},
		{"typed entries spread", "", "for (var r = 0; r < 8; r++) keep.push([...new Uint8Array(400000).entries()]);"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.loop = "try { " + c.loop + " } catch (e) { keep.err = String(e); }"
			grown, err := runKept(t, c, budget)
			if err == nil {
				t.Errorf("not stopped; grew %d MiB on a budget of %d MiB", grown>>20, budget>>20)
			}
			if grown > budget*9/8 {
				t.Errorf("grew %d MiB on a budget of %d MiB (err %v)", grown>>20, budget>>20, err)
			}
		})
	}
}

// A valid script whose heap grows well within its budget isn't stopped
// (#952 review r952i 3): what the check counts follows what the
// built-in makes.
func TestJSMemWithinBudgetPasses(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	for _, c := range []backCase{
		{"concat sparse array-like", "var o = {length: 1000000, 0: 1, [Symbol.isConcatSpreadable]: true};", "for (var r = 0; r < 8; r++) keep.push([].concat(o, o));"},
		{"concat sparse array-like getter", "var o = {length: 1000000, get 0() { return 1; }, [Symbol.isConcatSpreadable]: true};", "for (var r = 0; r < 8; r++) keep.push([].concat(o, o));"},
		{"flat deep", "var d = [1]; for (var i = 0; i < 200000; i++) d = [d, 1];", "for (var r = 0; r < 8; r++) keep.push(d.flat(Infinity));"},
		{"typed toLocaleString", "", "keep.push(new Uint8Array(1000000).toLocaleString());"},
		{"typed join floats", "var ta = new Float64Array(1000000); for (var i = 0; i < ta.length; i++) ta[i] = i / 7;", "keep.push(ta.join());"},
		{"iterator loop grows its array", "", "var q = [0]; for (var x of q) if (x < 200000) q.push(x + 1); keep.push(q.length);"},
		{"typed loop", "var ta = new Uint8Array(1000000);", "var n = 0; for (var x of ta) n += x; for (var [i, x] of ta.entries()) n += x; keep.push(n);"},
	} {
		t.Run(c.name, func(t *testing.T) {
			grown, err := runKept(t, c, budget)
			if err != nil {
				t.Errorf("stopped after growing %d MiB on a budget of %d MiB: %v", grown>>20, budget>>20, err)
			}
		})
	}
}
