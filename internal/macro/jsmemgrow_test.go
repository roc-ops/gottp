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
		{"typed join", "var sep = 'x'.repeat(15);", "for (var r = 0; r < 16; r++) keep.push(new Float64Array(750000).join(sep));"},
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
		// flat of many small pieces: each piece's own arrays count, and
		// an array inside itself is an item (#952 review r952k M1).
		{"flat one-item pieces", "var b = new Array(1000000).fill([1]);", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		{"flat two-item pieces", "var b = new Array(400000).fill([1, 2]);", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		{"flat self-nested pieces", "var a = []; a.push(a); var b = new Array(1000000).fill(a);", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		// map's result made by a species that isn't an array: each item
		// is a property of a plain object (#952 review r952k M2).
		{"map species plain object", "class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = B.from(new Array(500000).fill(1));", "for (var r = 0; r < 8; r++) keep.push(b.map(function (x) { return x; }));"},
		{"map species plain object, Proxy", "class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = new Proxy(B.from(new Array(500000).fill(1)), {});", "for (var r = 0; r < 8; r++) keep.push(b.map(function (x) { return x; }));"},
		{"filter species plain object", "class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = B.from(new Array(500000).fill(1));", "for (var r = 0; r < 8; r++) keep.push(b.filter(function (x) { return true; }));"},
		// flat's result made by a species that isn't an array, counted
		// as it is written (#952 review r952l M1).
		{"flat species plain object", "Object.defineProperty(Array, Symbol.species, {configurable: true, get: function () { return function () { return {}; }; }}); var b = new Array(500000).fill(1);", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		{"flat subclass species plain object", "class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = B.from(new Array(500000).fill(1));", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		{"flat nested subclass species plain object", "class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = B.from([new Array(500000).fill(1)]);", "for (var r = 0; r < 8; r++) keep.push(b.flat());"},
		// A text with a char past Latin-1 takes two bytes a char (#952
		// review r952k S1).
		{"join wide separator", "var a = new Array(200000).fill('');", "for (var r = 0; r < 8; r++) keep.push(a.join('\u20ac'.repeat(100)));"},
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
		// A plain array's holes aren't items either (#959): 1e6 of
		// them were counted 122 MiB.
		{"concat sparse array", "var a = []; a.length = 1000000; a[0] = 1;", "for (var r = 0; r < 8; r++) keep.push([].concat(a, a));"},
		{"concat sparse array this", "var a = []; a.length = 1000000; a[999999] = 1;", "for (var r = 0; r < 8; r++) keep.push(a.concat(a));"},
		{"concat sparse array ends", "var a = []; a.length = 1000000; a[0] = 1; a[999999] = 1;", "for (var r = 0; r < 8; r++) keep.push([].concat(a, a));"},
		{"concat sparse array-like getter", "var o = {length: 1000000, get 0() { return 1; }, [Symbol.isConcatSpreadable]: true};", "for (var r = 0; r < 8; r++) keep.push([].concat(o, o));"},
		// Deep, within the 1,000 arrays flat goes into (#970).
		{"flat deep", "var d = []; for (var i = 0; i < 220; i++) { var x = [1]; for (var j = 0; j < 900; j++) x = [x, 1]; d.push(x); }", "for (var r = 0; r < 8; r++) keep.push(d.flat(Infinity));"},
		{"typed toLocaleString", "", "keep.push(new Uint8Array(1000000).toLocaleString());"},
		{"typed join floats", "var ta = new Float64Array(1000000); for (var i = 0; i < ta.length; i++) ta[i] = i / 7;", "keep.push(ta.join());"},
		{"iterator loop grows its array", "", "var q = [0]; for (var x of q) if (x < 200000) q.push(x + 1); keep.push(q.length);"},
		{"typed loop", "var ta = new Uint8Array(1000000);", "var n = 0; for (var x of ta) n += x; for (var [i, x] of ta.entries()) n += x; keep.push(n);"},
		// flat of small pieces and of empty ones (#952 review r952k M1).
		{"flat one-item pieces", "var b = new Array(400000).fill([1]);", "keep.push(b.flat());"},
		{"flat ten-item pieces", "var b = new Array(100000).fill([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);", "keep.push(b.flat());"},
		{"flat empty pieces", "var b = new Array(1000000).fill([]);", "keep.push(b.flat());"},
		// map of a subclass, or of a Proxy with a get trap, makes an
		// array: counted as one (#952 review r952k M2); counted as a
		// plain object's items (128 bytes each), 600000 are past the
		// budget.
		{"map subclass", "class B extends Array {} var b = B.from(new Array(600000).fill(1));", "keep.push(b.map(function (x) { return x; }));"},
		{"map Proxy get trap", "var b = new Proxy(new Array(600000).fill(1), {get: function (t, k, r) { return Reflect.get(t, k, r); }});", "keep.push(b.map(function (x) { return x; }));"},
		// flat of a subclass makes an array (#952 review r952l M1).
		{"flat subclass", "class B extends Array {} var b = B.from(new Array(400000).fill([1]));", "keep.push(b.flat());"},
		// A join of mostly holes (#952 review r952k S2).
		{"join holes", "var a = []; a.length = 10000000; a[5] = 'x';", "keep.push(a.join(','));"},
	} {
		t.Run(c.name, func(t *testing.T) {
			grown, err := runKept(t, c, budget)
			if err != nil {
				t.Errorf("stopped after growing %d MiB on a budget of %d MiB: %v", grown>>20, budget>>20, err)
			}
		})
	}
}
