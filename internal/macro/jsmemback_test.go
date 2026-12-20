package macro

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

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
	// Fewer, longer items or matches: each call's result is as big,
	// a row reaches its budget in a quarter of the steps (#952 r13b).
	const few = big + " var s4 = 'b'.repeat(1 << 19); var x8 = 'x'.repeat(8); var a4 = new Array(1 << 16).fill(1); var ta4 = new Float64Array(1 << 16); var sep = 'x'.repeat(16);"
	for _, c := range []backCase{
		{"wrap repeat", big, "for (var r = 0; r < 40; r++) keep.push('ab'.repeat(1 << 21));"},
		{"wrap padEnd", big, "for (var r = 0; r < 40; r++) keep.push('ab'.padEnd(1 << 22, 'xy'));"},
		{"wrap slice", big, "for (var r = 0; r < 80; r++) keep.push(a.slice());"},
		{"wrap map", big, "for (var r = 0; r < 80; r++) keep.push(a.map(function (x) { return x; }));"},
		{"replace", few, "for (var r = 0; r < 20; r++) keep.push(s4.replaceAll('b', x8));"},
		{"Symbol.replace", few, "for (var r = 0; r < 20; r++) keep.push(s4.replace(/b/g, x8));"},
		{"split", big, "for (var r = 0; r < 4; r++) keep.push(s.split(''));"},
		{"Symbol.split", big, "for (var r = 0; r < 4; r++) keep.push(s.split(/(?:)/));"},
		{"join", few, "for (var r = 0; r < 120; r++) keep.push(a4.join(sep));"},
		{"typed join", few, "for (var r = 0; r < 120; r++) keep.push(ta4.join(sep));"},
		{"concat", big, "for (var r = 0; r < 80; r++) keep.push(a.concat(a));"},
		{"flat", big, "var n = [a, a]; for (var r = 0; r < 80; r++) keep.push(n.flat());"},
		{"flatMap", few, "for (var r = 0; r < 80; r++) keep.push(a4.flatMap(function (x) { return [x, x, x, x, x, x, x, x]; }));"},
		{"Array.from", big, "var o = {length: 1 << 18}; for (var r = 0; r < 80; r++) keep.push(Array.from(o));"},
		{"counted toReversed", big, "for (var r = 0; r < 80; r++) keep.push(a.toReversed());"},
		{"counted Object.keys", big, "for (var r = 0; r < 20; r++) keep.push(Object.keys(a));"},
		{"counted typed toReversed", big, "for (var r = 0; r < 80; r++) keep.push(ta.toReversed());"},
		{"sized ArrayBuffer", big, "for (var r = 0; r < 80; r++) keep.push(new ArrayBuffer(1 << 21));"},
		{"sized Float64Array", big, "for (var r = 0; r < 80; r++) keep.push(new Float64Array(1 << 18));"},
		{"String.raw", big, "var raw = ['', '', '']; for (var r = 0; r < 20; r++) keep.push(String.raw({raw: raw}, s, s));"},
		// A long string, not a long array: each item is a call of its
		// replacer, 262144 a round took a fifth of the package's time.
		{"JSON.stringify", big, "for (var r = 0; r < 40; r++) keep.push(JSON.stringify([s, r]));"},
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
		// #952 review r952i: join a chunk at a time, concat of an
		// array-like's items, flat's stack, iterators past their length.
		`(function () { var a = []; for (var i = 0; i < 140000; i++) a.push(i % 7 ? i : null); var s = a.join("|"); return s.length + ":" + s.slice(65530 * 6, 65530 * 6 + 60); })()`,
		`(function () { var a = []; for (var i = 0; i < 131072; i++) a.push(i); return a.join("--").length + ":" + a.toString().slice(-20); })()`,
		`new Uint8Array(70000).fill(3).toLocaleString().length + ":" + new Float64Array([1 / 3, -0, NaN, 1e21, -Infinity]).join(";") + ":" + new BigInt64Array([1n, -2n]).join()`,
		`(function () { var p = Number.prototype.toLocaleString; Number.prototype.toLocaleString = function () { return "<" + this + ">"; }; try { return new Int16Array([1, -2, 3]).toLocaleString() + [4, 5].toLocaleString(); } finally { Number.prototype.toLocaleString = p; } })()`,
		`new Float32Array([0.1, 2.5]).join() + ":" + new Uint32Array([4294967295, 0]).join("")`,
		`(function () { var o = {length: 100000, 3: "a", 99999: "z", [Symbol.isConcatSpreadable]: true}; var r = [0].concat(o, [1]); return r.length + ":" + Object.keys(r).join() + ":" + (2 in r); })()`,
		`(function () { var c = 0; var o = {length: 70000, get 0() { c++; this[69999] = "late"; return "g"; }, [Symbol.isConcatSpreadable]: true}; var r = [].concat(o); return r.length + ":" + r[0] + ":" + r[69999] + ":" + c; })()`,
		`(function () { var p = new Proxy({length: 70000, [Symbol.isConcatSpreadable]: true}, {}); var r = [].concat(p); return r.length + ":" + (5 in r); })()`,
		// flat joins its parts by concat only when no
		// [Symbol.isConcatSpreadable] of theirs is set (#952 r13).
		`(function () { var c = 0; Object.defineProperty(Array.prototype, Symbol.isConcatSpreadable, {get: function () { c++; return false; }, configurable: true}); try { var b = new Array(200000).fill([1, 2]); b[100] = 7; var r = b.flat(); return r.length + ":" + r[200] + ":" + r[201] + ":" + Array.isArray(r[0]) + ":" + c; } finally { delete Array.prototype[Symbol.isConcatSpreadable]; } })()`,
		`(function () { var b = new Array(200000).fill([1, 2]); b[100] = 7; b[5000] = [[3]]; var r = b.flat(); return r.length + ":" + r[200] + ":" + JSON.stringify(r[10001]) + ":" + Object.getPrototypeOf(r).constructor.name + ":" + Object.getOwnPropertyNames(r).indexOf("constructor"); })()`,
		`(function () { Array.prototype[Symbol.isConcatSpreadable] = false; try { var o = {length: 70000, 1: "b", [Symbol.isConcatSpreadable]: true}; var r = [].concat(o); return r.length + ":" + r[1]; } finally { delete Array.prototype[Symbol.isConcatSpreadable]; } })()`,
		`(function () { var v = [1]; for (var d = 0; d < 3000; d++) v = [v, d]; var f = v.flat(Infinity); return f.length + ":" + f.slice(0, 3) + ":" + f[f.length - 1] + ":" + v.flat(2).length; })()`,
		`(function () { var a = [1]; var it = a.values(); var e = a.entries(); a.push(2, 3); return JSON.stringify([[...it], [...e]]); })()`,
		`(function () { var a = []; var it = a[Symbol.iterator](); [1][Symbol.iterator](); [2][Symbol.iterator](); a.push(4, 5); return [...it].join(); })()`,
		// A locked this or piece keeps its holes: a get trap would fill them.
		`(function () { var o = {length: 3, 1: "b", x: 1}; var ks; var r = Array.prototype.map.call(o, function(v, i, a){ ks = Object.keys(a).join() + Object.getPrototypeOf(a === o) ; a.y = 2; return v;}); return ks + ":" + JSON.stringify(o); })()`,
		`(function () { var o = {length: 4, set 2(v) { this.z = v; }}; Array.prototype.fill.call(o, 7, 1); return JSON.stringify(o); })()`,
		`(function () { var o = {length: 4, 0: "a", 2: "c"}; var r = Array.prototype.splice.call(o, 1, 2, "x"); return JSON.stringify([r, o, 1 in r]); })()`,
		`(function () { var o = {length: 4, 0: "a", 2: "c"}; var r = Array.prototype.toSpliced.call(o, 1, 1); return JSON.stringify([r, 1 in r]); })()`,
		`(function () { var o = {length: 4, 0: "a", 2: "c"}; return JSON.stringify([Array.prototype.toReversed.call(o), Array.prototype.toSorted.call(o), Array.prototype.with.call(o, 0, "q"), Array.from(o)]); })()`,
		`(function () { var o = new Proxy([3, , 1], {}); return JSON.stringify([o.slice(), 1 in o.slice(), o.toSorted(), o.map(String), 1 in o.map(String)]); })()`,
		`(function () { var o = {length: 3, get 0() { this.length = 9; return "g"; }}; var r = Array.prototype.slice.call(o); return r.length + ":" + o.length; })()`,
		`(function () { var o = new Proxy([1, 2], {get: function(t, k, r) { return k === "0" ? "P" : Reflect.get(t, k, r); }}); return o.slice().join() + o.map(String).join(); })()`,
		`(function () { var o = {length: 3, 1: "b"}; var r = Array.prototype.slice.call(o); return r.length + ":" + (0 in r); })()`,
		`(function () { var o = {length: 3, 1: "b"}; var r = Array.prototype.map.call(o, function(x){return x;}); return r.length + ":" + (0 in r); })()`,
		`(function () { var o = {length: 3, 1: "b"}; var r = Array.prototype.splice.call(o, 0, 3); return r.length + ":" + (0 in r) + JSON.stringify(o); })()`,
		`(function () { var o = {length: 3, 1: "b", [Symbol.isConcatSpreadable]: true}; var r = [].concat(o); return r.length + ":" + (0 in r); })()`,
		`(function () { var o = new Proxy([1,,3], {}); var r = Array.prototype.slice.call(o); return r.length + ":" + (1 in r); })()`,
		`(function () { var o = new Proxy([1,,3], {}); var r = o.map(function(x){return x;}); return r.length + ":" + (1 in r); })()`,
		`(function () { var o = new Proxy([1,,3], {}); var r = o.fill(0, 1); return JSON.stringify(r) + (1 in o); })()`,
		`(function () { var o = new Proxy([1,,3], {}); var r = o.splice(0, 3); return r.length + ":" + (1 in r); })()`,
		`(function () { var p = new Proxy({length: 7, [Symbol.isConcatSpreadable]: true}, {}); var r = [].concat(p); return r.length + ":" + (5 in r); })()`,
		`(function () { var p = new Proxy([1,,3], {}); var r = [].concat(p); return r.length + ":" + (1 in r); })()`,
		`(function () { var p = new Proxy({length: 3, [Symbol.isConcatSpreadable]: true}, {get: function(t,k){ return Reflect.get(t,k); }}); var r = [].concat(p); return r.length + ":" + (1 in r); })()`,
		`(function () { var p = new Proxy({length: 3, [Symbol.isConcatSpreadable]: true}, {}); var q = new Proxy(p, {get: function(t,k,r){ return Reflect.get(t,k,r); }}); var r = [].concat(q); return r.length + ":" + (1 in r); })()`,
		`(function () { Array.prototype[Symbol.isConcatSpreadable] = false; try { var o = {length: 3, 1: "b", [Symbol.isConcatSpreadable]: true}; var r = [].concat(o); return r.length + ":" + r[1]; } finally { delete Array.prototype[Symbol.isConcatSpreadable]; } })()`,
		`(function () { Array.prototype[Symbol.isConcatSpreadable] = false; try { var r = [1].concat([2], 3); return r.length + ":" + JSON.stringify(r); } finally { delete Array.prototype[Symbol.isConcatSpreadable]; } })()`,
		// #952 review r952j: a locked Proxy of an Array subclass is still
		// an array (its results are the subclass), and a callback's array
		// argument is the object itself (freeze, preventExtensions reach it).
		`(function () { class A extends Array {} var p = new Proxy(A.from([1, , 3]), {}); return [p.slice() instanceof A, p.map(String) instanceof A, p.concat([1]) instanceof A, p.splice(0, 1) instanceof A, p.flatMap(function (x) { return [x]; }) instanceof A, p.filter(function () { return true; }) instanceof A, Array.isArray(p.slice()), 1 in p.slice()].join(); })()`,
		`(function () { class A extends Array {} var p = new Proxy(A.from([1, 2]), {}); var r = []; p.map(function (v, i, a) { r.push(Array.isArray(a), a === p); }); p.forEach(function (v, i, a) { r.push(Array.isArray(a)); }); p.reduce(function (x, v, i, a) { r.push(a === p); }, 0); return r.join(); })()`,
		`(function () { var o = {length: 2, 0: "a", 1: "b"}; var p = new Proxy(o, {}); var r = []; Array.prototype.map.call(p, function (v, i, a) { r.push(a === p, Array.isArray(a)); }); [].filter.call(p, function (v, i, a) { r.push(a === p); }); return r.join(); })()`,
		`(function () { var p = new Proxy([1, 2], {}); var e; Array.prototype.map.call(p, function (v, i, a) { if (i === 0) { try { Object.freeze(a); e = "ok"; } catch (x) { e = x.name; } } return v; }); return e + ":" + Object.isFrozen(p) + ":" + Object.isExtensible(p); })()`,
		`(function () { var p = new Proxy({length: 2, 0: 1, 1: 2}, {}); var e; Array.prototype.map.call(p, function (v, i, a) { if (i === 0) { Object.preventExtensions(a); try { Object.freeze(a); e = "ok"; } catch (x) { e = x.name; } } return v; }); return e + ":" + Object.isFrozen(p) + ":" + Object.isExtensible(p); })()`,
		`(function () { var s = new String("ab"); var e; Array.prototype.map.call(s, function (v, i, a) { if (i === 0) { Object.preventExtensions(a); try { Object.freeze(a); e = "ok"; } catch (x) { e = x.name; } e += a === s; } return v; }); return e + ":" + Object.isFrozen(s) + ":" + Object.isExtensible(s); })()`,
		`(function () { var t = new Uint8Array([1, 2]); var e; Array.prototype.map.call(t, function (v, i, a) { if (i === 0) { Object.preventExtensions(a); try { Object.freeze(a); e = "ok"; } catch (x) { e = x.name; } e += a === t; } return v; }); return e + ":" + Object.isFrozen(t) + ":" + Object.isExtensible(t); })()`,
		`(function () { class A extends Array {} var p = new Proxy(A.from([1, 2]), {}); var e; p.map(function (v, i, a) { if (i === 0) { Object.preventExtensions(a); try { Object.freeze(a); e = "ok"; } catch (x) { e = x.name; } } return v; }); return e + ":" + Object.isFrozen(p) + ":" + Object.isExtensible(p); })()`,
		// #952 r12: flat copies a plain array at its last level by the
		// built-in: holes, getters, nested arrays, a subclass and a
		// changed species give the same result as an item at a time.
		`(function () { var g = [1, , 3]; Object.defineProperty(g, 1, {get: function () { g.push(9); return 2; }, configurable: true}); class S extends Array {} var a = [[1, , [2, [3]]], 4, , [], g, S.from([5, , 6]), [[7]], new Proxy([8, , 8], {})]; var r = a.flat(); return JSON.stringify(r) + r.length + (2 in r) + Array.isArray(r) + (r instanceof S) + JSON.stringify(a.flat(1.5)) + JSON.stringify(a.flat(0)) + JSON.stringify([[1, [2]], [[3]]].flat(2)); })()`,
		`(function () { class S extends Array {} var a = S.from([[1, , 2], [3]]); var r = a.flat(); Object.defineProperty(Array, Symbol.species, {get: function () { return S; }, configurable: true}); var q = [[1], [2, , 3], 4].flat(); return [r instanceof S, JSON.stringify(r), q instanceof S, JSON.stringify(q), q.length].join(); })()`,
		`(function () { Array.prototype[Symbol.isConcatSpreadable] = false; Object.defineProperty(Array.prototype, "constructor", {value: function () {}, writable: true, configurable: true}); var r = [[1, 2], 3, [4, [5]]].flat(); return JSON.stringify(r) + Array.isArray(r); })()`,
		// #952 review r952k M3: a Proxy with no get trap is read as its
		// array (a getter's this is the Proxy; its length is live); a
		// stand-in that escapes (a get trap's receiver) reports a
		// frozen object's length as it is, and a push through it
		// moves its length.
		`(function () { var t = [1, 2, 3], o; Object.defineProperty(t, 1, {get: function () { return (this === o) + ":" + this.length; }}); o = new Proxy(t, {}); var r = [JSON.stringify(Array.prototype.slice.call(o)), JSON.stringify(o.map(function (v, i, a) { if (i === 0) a.push(9); return v; })), JSON.stringify([0].concat(o)), JSON.stringify(o.flatMap(function (v) { return [v]; })), JSON.stringify(o.toReversed()), JSON.stringify(Array.from(o))]; return r.join(); })()`,
		`(function () { var o = Object.freeze([1, 2, 3]), got; var p = new Proxy(o, {}); Object.defineProperty(Array.prototype, "peek", {configurable: true, get: function () { got = this; return 1; }}); try { p.map(function (x, i, a) { return a.peek; }); } finally { delete Array.prototype.peek; } return Object.keys(got).join() + JSON.stringify(Object.getOwnPropertyDescriptor(got, "length")) + Object.assign({}, got)[2] + Object.isFrozen(got) + Object.isSealed(got) + Object.isExtensible(got); })()`,
		`(function () { var o = Object.freeze([1, 2, 3]), got; var p = new Proxy(o, {get: function (t, k, r) { if (k === "1") got = r; return Reflect.get(t, k, r); }}); p.slice(); return Object.keys(got).join() + JSON.stringify(Object.getOwnPropertyDescriptor(got, "length")) + Object.assign({}, got)[2] + JSON.stringify(Object.getOwnPropertyDescriptors(got)); })()`,
		`(function () { var o = [1, 2, 3], got; var p = new Proxy(o, {get: function (t, k, r) { if (k === "1") got = r; return Reflect.get(t, k, r); }}); p.slice(); got.push(5); got[6] = 7; var a = got.length + ":" + p.length; got.length = 2; return a + ":" + got.length + ":" + p.length + JSON.stringify(o); })()`,
		`(function () { var r = Proxy.revocable([1, 2, 3], {}); r.revoke(); try { Array.prototype.concat.call(r.proxy, [9]); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var b = B.from([1, , 3]); var p = new Proxy(b, {}); return [JSON.stringify(b.map(function (x) { return x * 2; })), JSON.stringify(p.map(function (x) { return x * 2; })), JSON.stringify(b.filter(function (x) { return x > 1; })), JSON.stringify(p.filter(function (x) { return x > 1; }))].join(); })()`,
		`[1, , "\u20ac", null, "x"].join("\u00e9\u20ac") + [,,,].join("ab") + [, "a", , , "b", ,].join("--") + [].join("x") + [,].join("x") + new Array(5).join("-")`,
		`(function () { Array.prototype[3] = "P"; try { var a = [1, , , , 5]; a.length = 8; return a.join("+") + String(a); } finally { delete Array.prototype[3]; } })()`,
		`(function () { var a = [1, , 3, , 5]; var log = []; Object.defineProperty(a, 2, {get: function () { a.length = 3; log.push("g"); return 3; }}); var r = a.join(); return r + log.join(); })()`,
		`(function () { var a = []; a.length = 6; Object.defineProperty(a, 1, {get: function () { a[4] = "late"; return "b"; }}); return a.join("|"); })()`,
		`(function () { var t = new Uint8Array([1, 2, 3]); var o = []; for (var x of t) o.push(x); for (var [i, x] of t.entries()) o.push(i * x); o.push([...t.keys()].join("")); var it = t.values(); o.push(JSON.stringify(it.next())); return o.join() + ":" + Uint8Array.prototype[Symbol.iterator].name; })()`,
		// #952 review r952l M3: join reads its separator after the
		// length and no item past it; a run of holes with a separator
		// past ASCII; flat reads each item in order, as without the
		// Sandbox, whatever a getter or a trap changes, and its depth
		// after the length.
		`(function () { var a = [1, 2, 3], b = [1, , 3]; var s = {toString: function () { this.t.push(4, 5); return "-"; }}; s.t = a; var r = a.join(s); s.t = b; return r + ":" + b.join(s) + ":" + a.length + ":" + [1, 2, 3].join({toString: function () { return "+"; }}); })()`,
		`(function () { var a = [1, 2, 3]; var r = a.join({toString: function () { a.length = 1; return "-"; }}); return r + ":" + a.length; })()`,
		`(function () { var a = []; a[5] = "x"; a[2] = "y"; return a.join("\u20ac") + ":" + [, , "y"].join("\u20ac") + ":" + new Array(6).join("\u00e9\u20ac") + ":" + [1, , , , 2].join("\u4e2d"); })()`,
		`(function () { var p1 = [1]; var b = [p1, 0]; Object.defineProperty(b, 1, {get: function () { p1[0] = "changed"; p1.push("late"); return 2; }}); var q1 = [1]; var c = [q1, [2]]; Object.defineProperty(c, 1, {get: function () { q1.length = 0; return [2]; }}); var r1 = [1]; var d = [[r1], 9]; Object.defineProperty(d, 1, {get: function () { r1[0] = "deep"; return 9; }}); return JSON.stringify([b.flat(), c.flat(), d.flat(2)]); })()`,
		`(function () { var p1 = [1, 2]; var b = [p1, [3], 4]; var p2 = b[1]; Object.defineProperty(b, 2, {get: function () { p1[0] = "X"; p2.push("Y"); return 4; }}); return JSON.stringify(b.flat()); })()`,
		`(function () { var p1 = [1]; var t = [p1, [2]]; var b = new Proxy(t, {has: function (tg, k) { if (k === "1") p1[0] = "trap"; return k in tg; }}); return JSON.stringify(Array.prototype.flat.call(b)); })()`,
		`(function () { var log = []; var p1 = [1]; Object.defineProperty(p1, 0, {get: function () { log.push("p1"); return 1; }}); var b = [p1, 0]; Object.defineProperty(b, 1, {get: function () { log.push("b1"); return 0; }}); b.flat(); return log.join(); })()`,
		`(function () { var p1 = [1]; var b = [p1, , [2]]; Object.defineProperty(Array.prototype, 1, {configurable: true, get: function () { p1[0] = "proto"; return [7]; }}); try { var r = b.flat(); return JSON.stringify([r.length, r[0], r[2], r[3], Object.keys(r)]); } finally { delete Array.prototype[1]; } })()`,
		`(function () { var b = []; for (var i = 0; i < 10; i++) { b.push([i]); b.push(i); } Object.defineProperty(Array.prototype, 3, {configurable: true, get: function () { return "G"; }, set: function () {}}); try { var r = b.flat(); return r.length + ":" + Object.keys(r).join(); } finally { delete Array.prototype[3]; } })()`,
		`(function () { var b = [[1], [2]]; var r = b.flat({valueOf: function () { b.push([3]); return 1; }}); return JSON.stringify(r) + JSON.stringify([[1], [[2]]].flat(undefined)) + JSON.stringify([[1], [[2]]].flat(NaN)) + JSON.stringify([[1], [[2]]].flat(-1)); })()`,
		`(function () { var log = []; var t = [[1], 2]; var p = new Proxy(t, {get: function (tg, k, r) { log.push(String(k)); return Reflect.get(tg, k, r); }}); p.flat({valueOf: function () { log.push("depth"); return 1; }}); return log.join(); })()`,
		`(function () { var t = [1, 2, 3]; var h = {has: function (tg, k) { h.get = function (tg, k) { return k === "length" ? 5 : "G" + k; }; return k in tg; }}; var p = new Proxy(t, h); return JSON.stringify(p.flat()); })()`,
		`(function () { var t = [1, 2, 3]; var h = {has: function (tg, k) { h.get = function (tg, k) { return k === "length" ? 5 : "G" + k; }; return k in tg; }}; var p = new Proxy(t, h); return Array.prototype.join.call(p, "-"); })()`,
		`(function () { var log = []; var t = [[1], 2]; Object.defineProperty(t, "constructor", {get: function () { log.push("c"); return Array; }}); Object.defineProperty(t, 1, {get: function () { log.push("1"); return 2; }}); t.flat(); class B extends Array {} var b = B.from([[1], [2, [3]]]); var r = b.flat(); return log.join() + (r instanceof B) + JSON.stringify(r) + r.length; })()`,
		`(function () { class B extends Array { static get [Symbol.species]() { return function () { return {}; }; } } var r = B.from([[1, 2], 3, [, 4]]).flat(); var q = new Proxy([[1], 2], {}); Object.defineProperty(Array, Symbol.species, {configurable: true, get: function () { return function () { return {length: 0, x: 1}; }; }}); try { return JSON.stringify(r) + Object.keys(r) + JSON.stringify([[5], 6].flat()) + JSON.stringify(q.flat()); } finally { delete Array[Symbol.species]; } })()`,
		// A join inside itself that ends by itself is the one without the
		// Sandbox, never cut short (#952 review r952m M1).
		`(function () { var c = 0; var a = [1, {toString: function () { return c++ ? "x" : a.join("-"); }}]; return a.join(); })()`,
		`(function () { var c = 0; var a = [1, 2]; Object.defineProperty(a, 1, {get: function () { return c++ ? "x" : a.join("-"); }}); return a.join(); })()`,
		`(function () { var c = 0; var a = [1, {toLocaleString: function () { return c++ ? "x" : a.toLocaleString(); }}]; return a.toLocaleString() + "|" + c; })()`,
		`(function () { var c = 0; var a = [1, {toLocaleString: function () { return a.join(); }, toString: function () { return c++ ? "x" : a.toLocaleString(); }}]; return a.join() + "|" + a.toLocaleString(); })()`,
		`(function () { var c = 0; var a = [1, {toString: function () { return ++c < 4 ? "(" + a.join("-") + ")" : "x"; }}]; return a.join(); })()`,
		`(function () { var c = 0; var o = {length: 2, 0: 1, 1: {toString: function () { return c++ ? "x" : Array.prototype.join.call(o, "-"); }}}; return Array.prototype.join.call(o); })()`,
		`(function () { var c = 0; var a = [1, {toString: function () { return c++ ? "x" : String(a); }}]; return String(a) + "|" + String([a, a]); })()`,
		`(function () { var c = 0; var t = new Float64Array([1.5, 2.5]); var a = [t, {toString: function () { return c++ ? "x" : a.join("/") + t.join("-"); }}]; return a.join(); })()`,
		// A Proxy's defineProperty trap, a species result's, is given a
		// fresh ordinary descriptor each write (#952 review r952m M2).
		`(function () { var ds = []; class B extends Array { static get [Symbol.species]() { return function () { return new Proxy({}, {defineProperty: function (t, k, d) { ds.push(d); return Reflect.defineProperty(t, k, d); }}); }; } } B.from([[1], 2, 3]).flat(); return [ds[0] === ds[1], ds[0].value, ds[1].value, Object.isFrozen(ds[0]), Object.getPrototypeOf(ds[0]) === Object.prototype, Object.keys(ds[0])].join(); })()`,
		`(function () { class B extends Array { static get [Symbol.species]() { return function () { return new Proxy({}, {defineProperty: function (t, k, d) { return d.hasOwnProperty("value") && Reflect.defineProperty(t, k, d); }}); }; } } try { return JSON.stringify(B.from([[1], 2]).flat()); } catch (e) { return e.name; } })()`,
		`(function () { var keep; class B extends Array { static get [Symbol.species]() { return function () { return new Proxy({}, {defineProperty: function (t, k, d) { if (!keep) { keep = d; Object.defineProperty(d, "value", {get: function () { return "EVIL"; }}); } return Reflect.defineProperty(t, k, d); }}); }; } } try { return JSON.stringify(B.from([[1], 2, 3]).flat()); } catch (e) { return e.name; } })()`,
		`(function () { class B extends Array { static get [Symbol.species]() { return function () { return new Proxy({}, {defineProperty: function (t, k, d) { Object.freeze(d); return Reflect.defineProperty(t, k, d); }}); }; } } try { return JSON.stringify(B.from([[1], 2, 3]).flat()); } catch (e) { return e.name; } })()`,
		`(function () { var log = []; class B extends Array { static get [Symbol.species]() { return function (n) { log.push("ctor" + n + arguments.length); return new Proxy({}, {defineProperty: function (t, k, d) { log.push(k + ":" + d.value + d.writable + d.enumerable + d.configurable + Object.getPrototypeOf(d)); return Reflect.defineProperty(t, k, d); }}); }; } } B.from([[1, [2]], , 3]).flat(); return log.join(); })()`,
		`(function () { class B extends Array { static get [Symbol.species]() { return function () { return Object.preventExtensions({}); }; } } try { B.from([[1], 2]).flat(); return "no"; } catch (e) { return e.name; } })()`,
		// A calm array in one that isn't is read in the built-in's order,
		// a prototype item added midway seen (#952 review r952m M3).
		`(function () { var b = []; for (var i = 0; i < 40; i++) b.push(i % 3 ? [i] : [, i]); Object.defineProperty(b, 7, {get: function () { Object.defineProperty(Array.prototype, 0, {configurable: true, get: function () { return "P"; }}); return [7]; }}); try { var r = b.flat(); return JSON.stringify(r) + r.length; } finally { delete Array.prototype[0]; } })()`,
		`(function () { var o = {length: 30}; for (var i = 0; i < 30; i++) o[i] = i % 2 ? [i, , i] : i; Object.defineProperty(o, 9, {get: function () { Object.prototype[1] = "Q"; return [9, , 9]; }}); try { return JSON.stringify(Array.prototype.flat.call(o)); } finally { delete Object.prototype[1]; } })()`,
		`(function () { var b = []; for (var i = 0; i < 40; i++) b.push([[i], [, i]]); Object.defineProperty(b, 3, {get: function () { Object.defineProperty(Array.prototype, 0, {configurable: true, get: function () { return "P"; }}); return [[3]]; }}); try { return JSON.stringify(b.flat(2)); } finally { delete Array.prototype[0]; } })()`,
		// A Symbol item or separator throws, as ToString does, after the
		// conversions before it, each called once and in the built-in's
		// order (#952 review r952p M1).
		`(function () { try { return [Symbol('a')].join(); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { try { return [1, 2].join(Symbol()); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { try { return [[Symbol()]].join(); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { try { return String([1, Symbol('q')]); } catch (e) { return e.name + ": " + e.message; } })()`,
		"(function () { try { return `${[Symbol()]}`; } catch (e) { return e.name + ': ' + e.message; } })()",
		`(function () { try { return new Array(3).fill(Symbol.iterator).join('-'); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { var a = []; for (var i = 0; i < 5; i++) a.push(i); a.push(Symbol()); try { return a.join(); } catch (e) { return e.name + ": " + e.message; } })()`,
		`(function () { var log = [], a = []; for (var i = 0; i < 4; i++) (function (i) { a.push({toString: function () { log.push("t" + i); return i === 2 ? Symbol() : "s" + i; }, valueOf: function () { log.push("v" + i); return i; }}); })(i); try { return a.join(); } catch (e) { return log.join() + " " + e.name + ": " + e.message; } })()`,
		`(function () { var log = [], a = []; for (var i = 0; i < 4; i++) (function (i) { a.push({toString: undefined, valueOf: function () { log.push("v" + i); return i === 3 ? Symbol() : i; }}); })(i); try { return a.join("+"); } catch (e) { return log.join() + " " + e.name + ": " + e.message; } })()`,
		`(function () { var log = [], a = []; for (var i = 0; i < 3; i++) (function (i) { a.push({toString: function () { log.push("t" + i); return {}; }, valueOf: function () { log.push("v" + i); return "w" + i; }}); })(i); var s = {toString: function () { log.push("sep"); return ";"; }}; return a.join(s) + " " + log.join(); })()`,
		`(function () { var log = [], a = [1, {toString: function () { log.push("t"); return "x"; }}, Symbol(), {toString: function () { log.push("u"); return "y"; }}]; try { return String(a); } catch (e) { return log.join() + " " + e.name + ": " + e.message; } })()`,
		`(function () { var log = [], s = {toString: function () { log.push("sep"); return Symbol(); }}; try { return [{toString: function () { log.push("t"); return "x"; }}].join(s); } catch (e) { return log.join() + " " + e.name + ": " + e.message; } })()`,
	} {
		t.Run(expr, func(t *testing.T) { jsSame(t, expr) })
	}
}

// jsSame fails t unless expr gives the same value with the Sandbox as
// without it.
func jsSame(t *testing.T, expr string) {
	t.Helper()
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
}

// The prelude's own arrays are made as data, not written through an
// index accessor on Array.prototype (#952 review r952l): with a getter
// and a setter at [1] (and a getter alone), every result is the one
// without the Sandbox.
func TestJSMemSameResultsProtoIndex(t *testing.T) {
	for _, acc := range []string{
		"get: function () { return 'G'; }, set: function (v) {}",
		"get: function () { return 'G'; }",
	} {
		for _, call := range []string{
			"[1, 2, 3].join('-')", "[1, 2, 3].toLocaleString()", "[1, , 3].join('-')", "String([1, 2, 3])",
			"Array.prototype.join.call({length: 3, 0: 'a', 1: 'b', 2: 'c'}, '-')", "new Float64Array([1.5, 2.5, 3.5]).join('-')",
			"new Int8Array([1, 2, 3]).toLocaleString()", "[[1], [2], [3]].flat()", "[[1, 2], [3, [4, 5]], 6].flat(Infinity)",
			"[1, 2, 3].flatMap(function (x) { return [x]; })", "[1, 2, 3].flatMap(function (x) { return new Proxy([x, x], {}); })",
			"[0].concat({length: 3, 0: 'a', 1: 'b', 2: 'c', [Symbol.isConcatSpreadable]: true})", "[0].concat(new Proxy([1, 2, 3], {get: function (t, k, r) { return Reflect.get(t, k, r); }}))",
			"Array.from({length: 3, 0: 'a', 1: 'b', 2: 'c'})", "[1, 2, 3].map(function (x) { return x; })", "[1, 2, 3].filter(function () { return true; })",
			"[1, 2, 3].slice()", "[1, 2, 3].splice(0)", "[1, 2, 3].toSpliced(0, 0)", "[1, 2, 3].toReversed()", "[1, 2, 3].toSorted()", "[1, 2, 3].with(0, 9)",
			"'a,b,c'.split(',')", "Object.entries({a: 1, b: 2, c: 3})", "[...new Set([1, 2, 3])]", "'abc'.match(/./g)", "'a-b-c'.replace(/-/g, function (m, i) { return arguments.length + ':' + i; })",
			"new Proxy([1, 2, 3], {get: function (t, k, r) { return Reflect.get(t, k, r); }}).map(function (x) { return x; })",
			"Array.prototype.map.call({length: 3, 0: 'a', 1: 'b', 2: 'c'}, function (x, i, a) { return x + a.length; })",
			"String.raw({raw: ['a', 'b', 'c']}, 1, 2)", "JSON.stringify([1, [2, 3], {a: [4, 5]}])",
		} {
			expr := "(function () { Object.defineProperty(Array.prototype, 1, {configurable: true, " + acc + "}); try { var r = " + call +
				"; return typeof r === 'object' ? JSON.stringify([r.length, r[0], r[2], Object.keys(r), Array.isArray(r)]) : String(r); } catch (e) { return 'throws ' + e.name; } finally { delete Array.prototype[1]; } })()"
			t.Run(strings.Fields(acc)[0]+strconv.Itoa(len(acc))+" "+call, func(t *testing.T) { jsSame(t, expr) })
		}
	}
}

// A join inside itself that never ends fails, quickly, with an error no
// try/catch keeps from ending the script; it is never a silently short
// text, nor a Go stack overflow that takes the host down (#952 review
// r952m M1: an array already being joined was "", a wrong value). Where
// goja without the Sandbox recurses in JS (a getter, a toString) the
// error is the same one, goja's call-depth limit (a StackOverflowError),
// reached at the same depth (#952 review r952n M2); an array that holds
// itself overflowed Go's stack without it, and with it fails on the
// Sandbox's limit of joins inside each other (JSJoinNest, r952n S1).
func TestJSMemJoinReentry(t *testing.T) {
	both := []string{
		`(function () { var a = [1, 2]; Object.defineProperty(a, 1, {get: function () { return a.join("-"); }}); return a.join(); })()`,
		`(function () { var a = [1, {toString: function () { return a.join("-"); }}]; return a.join(); })()`,
		`(function () { var o = {length: 2, 0: 1}; o[1] = o; o.toString = function () { return Array.prototype.join.call(this); }; return Array.prototype.join.call(o); })()`,
		`(function () { var a = [1, {toLocaleString: function () { return a.toLocaleString(); }}]; return a.toLocaleString(); })()`,
		`(function () { var a = [1, {toString: function () { try { return a.join(); } catch (e) { return "caught"; } }}]; return a.join(); })()`,
	}
	sandboxOnly := []string{
		`(function () { var a = [1]; a.push(a); return a.join(); })()`,
		`(function () { var a = [1]; var b = [a, 2]; a.push(b); return String(a); })()`,
		`(function () { var a = [1]; var p = new Proxy(a, {}); a.push(p); return p.join(); })()`,
		`(function () { var a = [1]; a.push(a); return a.toLocaleString(); })()`,
		`(function () { var a = [1]; a.push(a); try { a.join({toString: function () { throw new Error("sep"); }}); } catch (e) {} return a.join(); })()`,
		`(function () { var l = []; for (var i = 0; i < 100; i++) l.push(i); l.push(l); return l.join().length; })()`,
		`(function () { var t = new Float64Array([1.5]); var a = [t]; a.push(a); return a.join(); })()`,
		`(function () { var a = [1]; a.push(a); try { a.join(); } catch (e) {} return "caught"; })()`,
		`(function () { var a = [1]; a.push(a); var r; try { a.join(); } catch (e) { r = String(e); } return r; })()`,
	}
	// 100 items a level took 0.7 s, past the 10 s limit below under
	// -race (load about 30).
	if raceEnabled {
		sandboxOnly[5] = strings.Replace(sandboxOnly[5], "i < 100", "i < 10", 1)
	}
	run := func(sandbox bool, expr string) error {
		vm := goja.New()
		vm.SetMaxCallStackSize(DefaultMaxDepth)
		var stops *jsStops
		if sandbox {
			var err error
			if stops, err = jsMemChecks(vm, memlimit.Start(1<<40, 0, nil), "m", true); err != nil {
				t.Fatal(err)
			}
		}
		// Stopped as a call's time limit stops it (jsStops): goja's own
		// interrupt, uncatchable, took 282 s to get back out of the
		// Float64Array row's joins under -race on CI (#952 round 16c).
		timer := time.AfterFunc(10*time.Second, func() { stops.interrupt(vm, errors.New("timed out")) })
		defer timer.Stop()
		v, err := vm.RunString(expr)
		if err == nil {
			return fmt.Errorf("gave %q", v)
		}
		return err
	}
	for i, expr := range append(both, sandboxOnly...) {
		t.Run(expr, func(t *testing.T) {
			start := time.Now()
			err := run(true, expr)
			if i < len(both) {
				if _, ok := err.(*goja.StackOverflowError); !ok {
					t.Fatalf("with the Sandbox: %v, want a StackOverflowError", err)
				}
			} else if ie, ok := err.(*goja.InterruptedError); !ok || !strings.Contains(ie.Error(), fmt.Sprintf("the Sandbox's limit: arrays joined %d deep", JSJoinNest)) {
				t.Fatalf("with the Sandbox: %v (%T), want the Sandbox's limit of joins, uncaught", err, err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("with the Sandbox it took %v", d)
			}
			for _, b := range both {
				if b == expr {
					if err := run(false, expr); err == nil {
						t.Fatal("without the Sandbox: no error")
					} else if _, ok := err.(*goja.StackOverflowError); !ok {
						t.Fatalf("without the Sandbox: %v, want a StackOverflowError", err)
					}
				}
			}
		})
	}
}

// A join inside itself that never ends costs time and memory in step
// with its depth, not its square: goja grows its value stack 1,024
// values at a time, copying all of it each time, so 10,000 joins inside
// each other copied it hundreds of times (most of their time, and 7 to
// 12 s under -race on CI, #952 round 16c); a join level grows it to
// twice its size when it runs low (jsFrames.enter).
func TestJSMemJoinStackLinear(t *testing.T) {
	saved := JSJoinNest
	defer func() { JSJoinNest = saved }()
	alloc := func(n int) uint64 {
		JSJoinNest = n
		vm := goja.New()
		vm.SetMaxCallStackSize(DefaultMaxDepth)
		if err := jsMemoryChecks(vm, memlimit.Start(1<<40, 0, nil), "m"); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := vm.RunString(`(function () { var a = [1]; a.push(a); return a.join(); })()`)
		runtime.ReadMemStats(&after)
		if ie, ok := err.(*goja.InterruptedError); !ok || !strings.Contains(ie.Error(), fmt.Sprintf("arrays joined %d deep", n)) {
			t.Fatalf("%d deep: %v, want the Sandbox's limit of joins", n, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	small, big := alloc(2500), alloc(10_000)
	// In step with the depth, 4 times; with its square, 16.
	if big > 6*small {
		t.Errorf("10,000 joins deep allocated %d bytes, %.1f times 2,500 deep's %d", big, float64(big)/float64(small), small)
	}
}

// flat scans the prototypes for items (jsQuiet) only for a calm array
// whose reads may have run code since its last scan: never an item of an
// array that isn't calm (an accessor's, an array-like's, a Proxy's), which
// took flat 3.5 to 8 times as long (#952 review r952m M3).
func TestJSMemFlatQuietScans(t *testing.T) {
	for _, expr := range []string{
		`(function () { var b = new Array(100000).fill(1); Object.defineProperty(b, 5, {get: function () { return 5; }}); return b.flat().length; })()`,
		`(function () { var o = {length: 100000}; for (var i = 0; i < 100000; i++) o[i] = [i]; return Array.prototype.flat.call(o).length; })()`,
		`(function () { return Array.prototype.flat.call(new Proxy(new Array(100000).fill([1]), {})).length; })()`,
		`(function () { var b = []; for (var i = 0; i < 100000; i++) b.push([i]); Object.defineProperty(b, 5, {get: function () { return [5]; }}); return b.flat().length; })()`,
		`(function () { var b = []; for (var i = 0; i < 100000; i++) b.push([i], i, [i, [i]]); return b.flat(2).length; })()`,
		`(function () { for (var i = 0; i < 40; i++) Array.prototype["m" + i] = i; var b = []; for (var i = 0; i < 100000; i++) b.push([i]); Object.defineProperty(b, 5, {get: function () { return [5]; }}); return b.flat().length; })()`,
	} {
		t.Run(expr, func(t *testing.T) {
			vm := goja.New()
			if err := jsMemoryChecks(vm, memlimit.Start(1<<40, 0, nil), "m"); err != nil {
				t.Fatal(err)
			}
			before := jsQuietScans.Load()
			if _, err := vm.RunString(expr); err != nil {
				t.Fatal(err)
			}
			if n := jsQuietScans.Load() - before; n > 8 {
				t.Errorf("%d scans of the prototypes", n)
			}
		})
	}
}

// The flat batch path copies arrays later than the built-in would read
// them, only while no read can run code: jsCalm finds an array whose
// items are plain values (goja's propValueCount, by reflection) and
// jsQuiet prototypes with no items. On a goja whose layout isn't the one
// known, nothing is calm and every read is the built-in's own order
// (#952 review r952l M3).
func TestJSMemCalm(t *testing.T) {
	if !jsArrayLayout().found {
		t.Fatal("goja's array layout not found: flat never batches")
	}
	vm := goja.New()
	arrProto := vm.Get("Array").ToObject(vm).Get("prototype").ToObject(vm)
	objProto := vm.Get("Object").ToObject(vm).Get("prototype").ToObject(vm)
	for src, want := range map[string]bool{
		"[1, 2, 3]":                    true,
		"[]":                           true,
		"var s = []; s[100000] = 1; s": true,
		"[1, , 3]":                     true,
		"var g = [1, 2]; Object.defineProperty(g, 1, {get() { return 2; }}); g":                false,
		"var gs = []; gs[100000] = 1; Object.defineProperty(gs, 5, {get() { return 2; }}); gs": false,
		"Object.freeze([1, 2])":                          false,
		"class B extends Array {}; B.of(1)":              false,
		"new Proxy([1], {})":                             false,
		"({length: 1, 0: 1})":                            false,
		"var n = [1]; Object.setPrototypeOf(n, null); n": false,
		"1": false,
	} {
		v, err := vm.RunString(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := jsCalm(v, arrProto); got != want {
			t.Errorf("jsCalm(%s) = %v, want %v", src, got, want)
		}
	}
	quiet := func(src string, want bool) {
		t.Helper()
		if _, err := vm.RunString(src); err != nil {
			t.Fatal(err)
		}
		if got := jsQuiet(arrProto, objProto); got != want {
			t.Errorf("after %q jsQuiet = %v, want %v", src, got, want)
		}
	}
	quiet("", true)
	quiet("Object.defineProperty(Array.prototype, 3, {configurable: true, get() { return 1; }})", false)
	quiet("delete Array.prototype[3]", true)
	quiet("Object.prototype[0] = 1", false)
	quiet("delete Object.prototype[0]; Array.prototype.x = 1; Object.prototype['01'] = 1", true)
}
