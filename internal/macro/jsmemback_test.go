package macro

import (
	"runtime"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// backCase is a script whose loop keeps what a built-in makes, each
// call well under the budget, together far over it.
type backCase struct{ name, setup, loop string }

// runKept runs loop under a Meter with budget past the live heap and
// reports what the heap grew by and whether the script was stopped.
func runKept(t *testing.T, c backCase, budget int64) (grown int64, err error) {
	t.Helper()
	vm := goja.New()
	if _, err := vm.RunString(c.setup + "; var keep = [];"); err != nil {
		t.Fatal(err)
	}
	live := liveHeap()
	m := memlimit.Start(live+budget, 0, nil)
	if err := jsMemoryChecks(vm, m, "m"); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(live, func() string { return "fill" }); err != nil {
		t.Fatal(err)
	}
	_, err = vm.RunString(c.loop)
	grown = liveHeap() - live
	runtime.KeepAlive(vm)
	return grown, err
}

// The backstop (#952 review r952h B1): when the check before a
// built-in counts too little, whatever the cause, the result's real
// size is counted once it is made, so a script goes over its budget by
// no more than one call's result. jsMemScale 0 makes every check before
// a built-in count nothing; each kind of built-in must still be stopped
// near its budget.
func TestJSMemBackstopCatchesUnderEstimate(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	defer func(s float64) { jsMemScale = s }(jsMemScale)
	jsMemScale = 0
	const budget = 64 << 20
	const big = "var s = 'b'.repeat(1 << 21); var a = new Array(1 << 18).fill(1); var ta = new Float64Array(1 << 18);"
	for _, c := range []backCase{
		{"wrap repeat", big, "for (var r = 0; r < 40; r++) keep.push('ab'.repeat(1 << 21));"},
		{"wrap padEnd", big, "for (var r = 0; r < 40; r++) keep.push('ab'.padEnd(1 << 22, 'xy'));"},
		{"wrap slice", big, "for (var r = 0; r < 80; r++) keep.push(a.slice());"},
		{"wrap map", big, "for (var r = 0; r < 80; r++) keep.push(a.map(function (x) { return x; }));"},
		{"replace", big, "for (var r = 0; r < 20; r++) keep.push(s.replaceAll('b', 'xx'));"},
		{"Symbol.replace", big, "for (var r = 0; r < 20; r++) keep.push(s.replace(/b/g, 'xx'));"},
		{"split", big, "for (var r = 0; r < 4; r++) keep.push(s.split(''));"},
		{"Symbol.split", big, "for (var r = 0; r < 4; r++) keep.push(s.split(/(?:)/));"},
		{"join", big, "for (var r = 0; r < 120; r++) keep.push(a.join('xxxx'));"},
		{"typed join", big, "for (var r = 0; r < 120; r++) keep.push(ta.join('xxxx'));"},
		{"concat", big, "for (var r = 0; r < 80; r++) keep.push(a.concat(a));"},
		{"flat", big, "var n = [a, a]; for (var r = 0; r < 80; r++) keep.push(n.flat());"},
		{"flatMap", big, "for (var r = 0; r < 80; r++) keep.push(a.flatMap(function (x) { return [x, x]; }));"},
		{"Array.from", big, "var o = {length: 1 << 18}; for (var r = 0; r < 80; r++) keep.push(Array.from(o));"},
		{"counted toReversed", big, "for (var r = 0; r < 80; r++) keep.push(a.toReversed());"},
		{"counted Object.keys", big, "for (var r = 0; r < 20; r++) keep.push(Object.keys(a));"},
		{"counted typed toReversed", big, "for (var r = 0; r < 80; r++) keep.push(ta.toReversed());"},
		{"sized ArrayBuffer", big, "for (var r = 0; r < 80; r++) keep.push(new ArrayBuffer(1 << 21));"},
		{"sized Float64Array", big, "for (var r = 0; r < 80; r++) keep.push(new Float64Array(1 << 18));"},
		{"String.raw", big, "var raw = ['', '', '']; for (var r = 0; r < 20; r++) keep.push(String.raw({raw: raw}, s, s));"},
		{"JSON.stringify", big, "for (var r = 0; r < 200; r++) keep.push(JSON.stringify(a));"},
	} {
		t.Run(c.name, func(t *testing.T) {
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

// A value a built-in reads twice is read once (#952 review r952h B2,
// M2, S1): a length getter, a Proxy, a toString, toJSON or a space
// object that gives the check one size and the built-in another can't
// take one call past its budget.
func TestJSMemReadsOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	const tog = "var c = 0; function tg(big) { return (c++ % 2) ? big : 0; } "
	const sep = "var sep = 'x'.repeat(1 << 16); "
	for _, c := range []backCase{
		{"join length getter", tog + sep + "var o = { get length() { return tg(400); } };", "for (var r = 0; r < 20; r++) keep.push(Array.prototype.join.call(o, sep));"},
		{"join length valueOf", tog + sep + "var o = { length: { valueOf: function () { return tg(400); } } };", "for (var r = 0; r < 20; r++) keep.push(Array.prototype.join.call(o, sep));"},
		{"join Proxy length", tog + sep + "var o = new Proxy([], { get: function (t, k) { return k === 'length' ? tg(400) : t[k]; } });", "for (var r = 0; r < 20; r++) keep.push(Array.prototype.join.call(o, sep));"},
		{"join objects toString", "var s = 'y'.repeat(1 << 20); var o = { toString: function () { return s; } }; var a = []; for (var i = 0; i < 100; i++) a.push(o);", "for (var r = 0; r < 6; r++) keep.push(a.join(''));"},
		{"String of objects", "var s = 'y'.repeat(1 << 20); var o = { toString: function () { return s; } }; var a = []; for (var i = 0; i < 100; i++) a.push(o);", "for (var r = 0; r < 6; r++) keep.push(String(a));"},
		{"Array.from length getter", tog + "var o = { get length() { return tg(2000000); } };", "for (var r = 0; r < 8; r++) keep.push(Array.from(o));"},
		{"slice Proxy length", tog + "var o = new Proxy({}, { get: function (t, k) { return k === 'length' ? tg(1000000) : 1; }, has: function () { return true; } });", "for (var r = 0; r < 8; r++) keep.push(Array.prototype.slice.call(o));"},
		{"toReversed length getter", tog + "var o = { get length() { return tg(1000000); } };", "for (var r = 0; r < 8; r++) keep.push(Array.prototype.toReversed.call(o));"},
		{"toSpliced length getter", tog + "var o = { get length() { return tg(1000000); } };", "for (var r = 0; r < 8; r++) keep.push(Array.prototype.toSpliced.call(o, 0, 0));"},
		{"concat spreadable getter", tog + "var o = { get length() { return tg(1000000); } }; o[Symbol.isConcatSpreadable] = true; o[0] = 1; o[999999] = 1;", "for (var r = 0; r < 8; r++) keep.push([].concat(o));"},
		{"String.raw Proxy", "var s = 'y'.repeat(1 << 20); var raw = new Proxy({}, { get: function (t, k) { return k === 'length' ? 100 : s; } });", "for (var r = 0; r < 6; r++) keep.push(String.raw({ raw: raw }));"},
		{"stringify toJSON", "var s = 'y'.repeat(1 << 20); var a = []; for (var i = 0; i < 100; i++) a.push({ toJSON: function () { return s; } });", "for (var r = 0; r < 6; r++) keep.push(JSON.stringify(a));"},
		{"stringify getter", "var s = 'y'.repeat(1 << 20); var o = {}; for (var i = 0; i < 100; i++) Object.defineProperty(o, 'k' + i, { get: function () { return s; }, enumerable: true });", "for (var r = 0; r < 6; r++) keep.push(JSON.stringify(o));"},
		{"stringify ownKeys", "var s = 'y'.repeat(1 << 20); var ks = []; for (var i = 0; i < 100; i++) ks.push('k' + i); var o = new Proxy({}, { ownKeys: function () { return ks; }, getOwnPropertyDescriptor: function () { return { value: s, enumerable: true, configurable: true }; }, get: function () { return s; } });", "for (var r = 0; r < 6; r++) keep.push(JSON.stringify(o));"},
		{"stringify space object", "var a = []; for (var i = 0; i < 1000; i++) a.push([[[[[[[[1]]]]]]]]);", "for (var r = 0; r < 200; r++) keep.push(JSON.stringify(a, null, new String('          ')), JSON.stringify(a, null, new Number(10)));"},
	} {
		t.Run(c.name, func(t *testing.T) {
			grown, err := runKept(t, c, budget)
			if grown > budget*9/8 {
				t.Errorf("grew %d MiB on a budget of %d MiB (err %v)", grown>>20, budget>>20, err)
			}
		})
	}
}

// What a script sees is what it sees without the Sandbox (#952 review
// r952h): a built-in a wrapper reads once, locks or boxes gives the
// value the built-in gives.
func TestJSMemSameResults(t *testing.T) {
	for _, expr := range []string{
		`JSON.stringify([[1, 2], new Number(3), new String("x"), {a: [new Boolean(true)]}], null, new String("  "))`,
		`JSON.stringify({a: 1, b: {toJSON: function (k) { return "k=" + k; }}}, null, new Number(2))`,
		`JSON.stringify({a: [1, {b: 2}], c: "d"}, function (k, v) { return typeof v === "number" ? v + 1 : v; }, 1)`,
		`JSON.stringify({a: 1, b: 2, c: {a: 3, b: 4}}, ["a", "c"])`,
		`(function () { var o = {x: 1}; var r = [].concat(o, [2], 3); return r.length === 3 && r[0] === o; })()`,
		`(function () { var o = {length: 2, 0: "a", 1: "b"}; o[Symbol.isConcatSpreadable] = true; return JSON.stringify([0].concat(o)); })()`,
		`JSON.stringify(Array.prototype.concat.call("ab", [1]))`,
		`JSON.stringify([1, [2, [3, [4]]], , 5].flat(2))`,
		`(function () { class A extends Array {} var a = A.from([1, [2]]); var f = a.flat(); return (f instanceof A) + ":" + JSON.stringify(f); })()`,
		`JSON.stringify([1, 2].flatMap(function (x) { return [x, [x]]; }))`,
		`[1, null, undefined, {toString: function () { return "o"; }}, [2, 3]].join("-")`,
		`String([1, [2, [3]], null])`,
		`Array.prototype.join.call({length: 3, 0: "a", 2: "c"}, "+")`,
		`new Float32Array([1.5, 2, 3]).join(", ")`,
		`[1234.5, new Date(0)].toLocaleString().length > 0`,
		`String.raw({raw: ["a", "b", "c"]}, 1, {toString: function () { return "t"; }})`,
		`String.raw({raw: {length: 2, 0: "x", 1: "y"}}, "-")`,
		`JSON.stringify(Array.from({length: 3, 0: "a"}))`,
		`JSON.stringify(Array.from(new Map([[1, 2]])))`,
		`JSON.stringify(Array.from([1, 2, 3].keys(), function (x) { return x * 2; }))`,
		`JSON.stringify(Array.prototype.toReversed.call({length: 2, 0: "a", 1: "b"}))`,
		`JSON.stringify(Array.prototype.slice.call({length: 3, 1: "b"}, 1))`,
		`JSON.stringify(Object.keys({a: 1, b: 2}).concat(Object.values({c: 3})))`,
		`[Array.prototype.join.name, Array.prototype.concat.name, Array.prototype.flat.name, String.raw.name, JSON.stringify.name, Array.from.name, Object.keys.name].join()`,
		`[Array.prototype[Symbol.iterator].name, Set.prototype[Symbol.iterator].name, Set.prototype.keys.name, Map.prototype[Symbol.iterator].name].join()`,
		`(function () { var it = [1, 2][Symbol.iterator](); var a = it.next(), b = it.next(), c = it.next(); return JSON.stringify([a, b, c]); })()`,
		`(function () { var o = []; for (var [k, v] of [5, 6].entries()) o.push(k + v); for (var [k, v] of new Map([[1, 2]])) o.push(k * v); for (var v of new Set([7])) o.push(v); return o.join(); })()`,
	} {
		t.Run(expr, func(t *testing.T) {
			vm := goja.New()
			want, err := vm.RunString(expr)
			if err != nil {
				t.Fatal(err)
			}
			vm = goja.New()
			if err := jsMemoryChecks(vm, memlimit.Start(1<<40, 0, nil), "m"); err != nil {
				t.Fatal(err)
			}
			got, err := vm.RunString(expr)
			if err != nil {
				t.Fatalf("with the Sandbox: %v (without: %v)", err, want)
			}
			if !got.StrictEquals(want) {
				t.Errorf("with the Sandbox %v, without %v", got, want)
			}
		})
	}
}
