package macro

import (
	"runtime"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// A wrapper reads its arguments once (#952 review r952g M2): it converts
// `this` and each argument the built-in converts (an object's toString
// or valueOf) and gives the built-in what it converted, so an object
// that is small when the check reads it can't be big when the built-in
// does. tog(small, big) is an object that converts to small, then big,
// then small...; c counts its conversions.
func TestJSMemConvertsOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("large strings; runs without -race")
	}
	const prelude = `var c = 0;
function tog(small, big) {
	var f = function () { return (c++ % 2) ? big : small; };
	return {toString: f, valueOf: f};
}
var arr = new Array(1000000).fill(1); var keep = [];`
	for _, tc := range []struct {
		kind, setup, expr string
		convs             int // the conversions a call makes
	}{
		// wrap: this, a number and a string argument, every argument.
		{"wrap", "var n = tog(1, 16000000);", "('a' + r).repeat(n)", 1},
		{"wrap", "var n = tog(1, 16000000);", "'ab'.padStart(n, 'xy')", 1},
		{"wrap", "var f = tog('', 'xyxyxyxyxyxyxyxyxyxyxyxyxyxyxy');", "'ab'.padEnd(4000000, f).length", 1},
		{"wrap", "var s = 'b'.repeat(16000000); var o = tog('x', s);", "'a'.concat(o, o)", 2},
		{"wrap", "var sep = tog(',', ',,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,');", "arr.join(sep)", 1},
		{"wrap", "var e = tog(0, 1000000);", "arr.slice(0, e).join(',')", 1},
		// counted: this, an argument.
		{"counted", "var s = '\\u00e9'.repeat(8000000); var o = tog('x', s);", "String.prototype.toUpperCase.call(o)", 1},
		{"counted", "var s = '\\ufdfa'.repeat(1000000); var o = tog('x', s);", "String.prototype.normalize.call(o, 'NFKD')", 1},
		{"counted", "var s = '\\ufdfa'.repeat(1000000); var f = tog('NFC', 'NFKD');", "s.normalize(f)", 1},
		{"counted", "var s = '\\u00e9'.repeat(4000000); var o = tog('x', s);", "encodeURIComponent(o)", 1},
		// iter: this.
		{"iter", "var s = 'b'.repeat(2000000); var o = tog('x', s);", "[...String.prototype[Symbol.iterator].call(o)].length", 1},
		// JSON.parse: its text.
		{"JSON.parse", "var big = '[' + '[],'.repeat(100000) + '[]]'; var o = tog('1', big);", "JSON.parse(o)", 1},
		// split: its separator and limit.
		{"split", "var s = 'b'.repeat(2000000); var sep = tog('x', '');", "s.split(sep).length", 1},
		{"split", "var s = 'b'.repeat(2000000); var l = tog(1, 4000000);", "s.split('', l).length", 1},
		// replace: a pattern's [Symbol.replace], its replacement.
		{"replace", "var s = 'b'.repeat(2000000); var p = {get [Symbol.replace]() { return (c++ % 2) ? undefined : function (s) { return 'x'; }; }, toString: function () { return 'b'; }};", "s.replaceAll(p, 'xxxxxxxx').length", 1},
		{"replace", "var s = 'b'.repeat(2000000); var rp = tog('x', 'xxxxxxxxxxxxxxxx');", "s.replaceAll('b', rp).length", 1},
		// sized: a constructor's length.
		{"sized", "var n = tog(1, 40000000);", "new ArrayBuffer(n).byteLength", 1},
	} {
		t.Run(tc.kind+": "+tc.expr, func(t *testing.T) {
			// The conversions: as many as the built-in makes.
			vm := goja.New()
			if _, err := vm.RunString(prelude + tc.setup); err != nil {
				t.Fatal(err)
			}
			if err := jsMemoryChecks(vm, memlimit.Start(1<<40, 0, nil), "m"); err != nil {
				t.Fatal(err)
			}
			if _, err := vm.RunString("c = 0; var r = 0; keep.push(" + tc.expr + "); keep = [];"); err != nil {
				t.Fatal(err)
			}
			if got := vm.Get("c").ToInteger(); got != int64(tc.convs) {
				t.Errorf("%d conversions a call, want %d", got, tc.convs)
			}

			// The size: kept results grow no more than the budget.
			vm = goja.New()
			if _, err := vm.RunString(prelude + tc.setup); err != nil {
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
			_, err := vm.RunString("for (var r = 0; r < 8; r++) keep.push(" + tc.expr + ");")
			grown := liveHeap() - live
			if grown > budget*5/4 {
				t.Errorf("kept %d MiB past a budget of %d MiB (err %v)", grown>>20, budget>>20, err)
			}
			runtime.KeepAlive(vm)
		})
	}
}
