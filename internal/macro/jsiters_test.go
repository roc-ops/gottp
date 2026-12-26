package macro

import (
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// jsItersVM is a Runtime with the prelude's checks on a budget of 64 MiB
// past the heap now.
func jsItersVM(t *testing.T) (*goja.Runtime, *memlimit.Meter) {
	t.Helper()
	vm := goja.New()
	m := memlimit.Start(liveHeap()+64<<20, 0, nil)
	t.Cleanup(m.Stop)
	if err := jsMemoryChecks(vm, m, "m"); err != nil {
		t.Fatal(err)
	}
	return vm, m
}

// A bind records its this from what the prelude read before the script
// ran: a getter the script defines on Array.prototype.splice, or on the
// global Array, isn't run by it, and a throwing one doesn't make the
// bind throw (#959 review r1016h M4: the bind read the live global and
// its splice, running the getter, and threw where the Sandbox was off).
func TestJSItersBindRunsNoScript(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"splice getter", `var runs = 0, sp = Array.prototype.splice;
			Object.defineProperty(Array.prototype, "splice", {get: function () { runs++; return sp; }, configurable: true});
			var f = function () {}.bind({}), g = [].push.bind([]); runs`},
		{"throwing Array", `var A = Array, runs = 0;
			Object.defineProperty(globalThis, "Array", {get: function () { runs++; throw new Error("got Array"); }, configurable: true});
			var f = A.prototype.splice.bind([1, 2]); f(0, 1); runs`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vm, _ := jsItersVM(t)
			v, err := vm.RunString(tc.src)
			if err != nil {
				t.Fatalf("bind threw: %v", err)
			}
			if n := v.ToInteger(); n != 0 {
				t.Errorf("the script's getter ran %d times, want 0", n)
			}
		})
	}
}

// Recording binds costs the same a bind however many the script keeps
// or drops (#959 review r1016h M2: each bind past 256 kept scanned them
// all, and 32,000 kept binds took 2 s, 64,000 dropped ones 23 s; 0.03 s
// with the Sandbox off).
func TestJSItersBindsScale(t *testing.T) {
	if raceEnabled {
		t.Skip("timed; runs without -race")
	}
	for _, tc := range []struct{ name, src string }{
		{"kept", "var a = [], keep = []; for (var i = 0; i < 64000; i++) keep.push([].push.bind(a)); keep.length"},
		{"dropped", "var a = [], s = 0; for (var i = 0; i < 64000; i++) { var f = [].push.bind(a); s += f(1); a.length = 0; } s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vm, _ := jsItersVM(t)
			t0 := time.Now()
			if _, err := vm.RunString(tc.src); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(t0); d > 2*time.Second {
				t.Errorf("64,000 binds took %v, want under 2 s", d)
			}
		})
	}
}

// A Proxy with no apply or construct trap is resolved to the function
// it wraps; one whose handler, or a prototype of it, has either trap or
// is a Proxy is not, and the handler's getters aren't run (#959 review r1016i S-1).
func TestJSItersUntrapped(t *testing.T) {
	vm := goja.New()
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{"new Proxy(function () {}, {})", true},
		{"new Proxy(new Proxy(function () {}, {}), {})", true},
		{"new Proxy(function () {}, {apply() {}})", false},
		// Constructed, it runs the construct trap (#959 review r1016l M3).
		{"new Proxy(function () {}, {construct() { return {}; }})", false},
		{"new Proxy(function () {}, Object.create({apply() {}}))", false},
		{"new Proxy(function () {}, Object.create(new Proxy({}, {})))", false},
		{"new Proxy(function () {}, Object.defineProperty({}, 'apply', {get() { throw new Error('ran'); }}))", false},
		{"function () {}", false},
	} {
		v, err := vm.RunString("(" + tc.src + ")")
		if err != nil {
			t.Fatal(err)
		}
		if got := jsUntrapped(v.(*goja.Object)) != nil; got != tc.want {
			t.Errorf("%s: resolved %v, want %v", tc.src, got, tc.want)
		}
	}
}

// The count of a call's spread reads goja's stack, its marker and its
// functions' code with reflection (callArgs): where an upgrade of goja
// moves them, the count asks every call's spread for an arguments
// object, which this fails on rather than letting it pass unseen.
func TestJSItersGojaLayout(t *testing.T) {
	m := jsMarker()
	if sym, ok := m.(*goja.Symbol); !ok || sym.String() != jsVariadicMarker {
		t.Fatalf("goja's variadic marker not found: %v", m)
	}
	vm := goja.New()
	var found, seen bool
	_ = vm.Set("probe", func(goja.FunctionCall) goja.Value {
		stack, ok := jsVMStack(vm)
		found = ok
		for _, v := range stack {
			if v == m {
				seen = true
			}
		}
		return goja.Undefined()
	})
	if _, err := vm.RunString("probe(...[1, 2])"); err != nil {
		t.Fatal(err)
	}
	if !found || !seen {
		t.Fatalf("goja's stack read %v, marker on it %v; want both", found, seen)
	}
	// An array's record of an accessor index is found, so its items are
	// counted (jsPropValue); without it, they count as none.
	if jsTypes.prop == nil || jsTypes.bigint == nil {
		t.Fatalf("goja's property record %v, BigInt %v; want both", jsTypes.prop, jsTypes.bigint)
	}
	// A generator or async function is told from another script's
	// function (jsSuspends), so apply asks it as keeping its items.
	for src, want := range map[string]bool{
		"(function f() {})": false, "(() => 1)": false, "({m() {}}).m": false,
		"(function* g() {})": true, "(async function f() {})": true, "(async () => 1)": true,
		"({*m() {}}).m": true, "({async m() {}}).m": true,
	} {
		v, err := vm.RunString(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsSuspends(v.(*goja.Object)); got != want {
			t.Errorf("jsSuspends(%s) = %v, want %v", src, got, want)
		}
	}
}

// makesArgs follows Function.prototype.call and bind to the function a
// spread's items reach, and asks for an arguments object where it can't
// tell (#959 review r1016c MF-A).
func TestJSItersMakesArgs(t *testing.T) {
	vm := goja.New()
	if _, err := vm.RunString(`
		var f = function () { return arguments.length; };
		var g = function (x) { return x; };
		var call = Function.prototype.call, bind = Function.prototype.bind;
		var fb = f.bind(null), gb = g.bind(null), cb = call.bind(f), bb = bind.bind(f);
	`); err != nil {
		t.Fatal(err)
	}
	fp, _ := vm.Get("Function").(*goja.Object).Get("prototype").(*goja.Object)
	s := &jsIters{vm: vm}
	s.callFn, _ = fp.Get("call").(*goja.Object)
	s.bindFn, _ = fp.Get("bind").(*goja.Object)
	get := func(n string) goja.Value { return vm.Get(n) }
	null := goja.Null()
	for _, tc := range []struct {
		name         string
		callee, this goja.Value
		args         []goja.Value
		want         bool
	}{
		{"f", get("f"), null, nil, true},
		{"g", get("g"), null, nil, false},
		{"Math.max", vm.Get("Math").(*goja.Object).Get("max"), null, nil, false},
		{"f.call", get("call"), get("f"), []goja.Value{null}, true},
		{"g.call", get("call"), get("g"), []goja.Value{null}, false},
		{"call.call(f, null, ...)", get("call"), get("call"), []goja.Value{get("f"), null}, true},
		{"call.call(g, null, ...)", get("call"), get("call"), []goja.Value{get("g"), null}, false},
		{"call.call(...)", get("call"), get("call"), nil, true},
		{"f.bind(null, ...)", get("bind"), get("f"), []goja.Value{null}, true},
		{"g.bind(null, ...)", get("bind"), get("g"), []goja.Value{null}, false},
		{"bound f", get("fb"), null, nil, true},
		{"bound g", get("gb"), null, nil, false},
		{"call bound to f", get("cb"), null, []goja.Value{null}, true},
		{"bind bound to f", get("bb"), null, []goja.Value{null}, true},
		{"a number", vm.ToValue(1), null, nil, false},
	} {
		if got := s.makesArgs(tc.callee, tc.this, tc.args, 0); got != tc.want {
			t.Errorf("%s: makesArgs %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Every item of an array is counted (#959 review r1016d MUST-2: a
// sample spread over the array missed periods that don't divide its
// length, records of 24 and blocks of 656 among them), and every item of
// the arrays it holds: the count is the bytes each layout takes, an
// item array of four numbers 590 bytes, its slots and its numbers.
func TestJSItersItemsBytes(t *testing.T) {
	vm := goja.New()
	const four = jsArrBytes + 4*16 + 4*jsNumBytes
	for _, n := range []int{1024, 128 * 300, 240001, 317811, 400000} {
		for _, p := range []int{2, 3, 4, 8, 24, 64, 128, 322, 656} {
			vs := make([]goja.Value, n)
			want := 16 * float64(n)
			for i := range vs {
				if i%p < p/2 {
					vs[i] = vm.ToValue(i)
					want += jsNumBytes
				} else {
					vs[i] = vm.ToValue(vm.NewArray(i, i, i, i))
					want += four
				}
			}
			if got := jsItemsBytes(vs, 1e15, true); got != want {
				t.Errorf("n %d, period %d: counted %.0f bytes, want %.0f", n, p, got, want)
			}
		}
	}
	// A row's own arrays count their slots, not their items (not deep).
	row := make([]any, 96)
	want := float64(jsArrBytes + 16*96)
	for j := range row {
		if j%2 == 0 {
			row[j] = j
			want += jsNumBytes
		} else {
			row[j] = vm.NewArray(j, j, j, j)
			want += jsArrBytes + 4*16
		}
	}
	if got := jsObjectBytes(vm.NewArray(row...), 1e15); got != want {
		t.Errorf("row: counted %.0f bytes, want %.0f", got, want)
	}
	// An object's properties are counted, and an object a run of items
	// holds (a fill's) is counted once.
	obj := vm.NewObject()
	_ = obj.Set("i", 1)
	_ = obj.Set("j", 2)
	fill := make([]goja.Value, 1000)
	for i := range fill {
		fill[i] = obj
	}
	if got, want := jsItemsBytes(fill, 1e15, true), 16*1000.0+jsObjBytes+2*jsPropBytes; got != want {
		t.Errorf("fill: counted %.0f bytes, want %.0f", got, want)
	}
	// Two objects taking turns are counted each time, so the count
	// stops past most (and the Meter measures).
	other := vm.NewObject()
	for i := range fill {
		if i%2 == 0 {
			fill[i] = other
		}
	}
	if got := jsItemsBytes(fill, 1<<16, true); got <= 1<<16 || got > 1<<16+2*jsObjBytes+2*jsPropBytes+16*1000 {
		t.Errorf("turns: counted %.0f bytes, want just past %d", got, 1<<16)
	}
}

// An array's raw storage holds goja's own values for an accessor or a
// non-writable index: reading one's export panicked goja (#959 review
// r1016j M-3: a getter on an index of a spread's source, at 12,000
// items and up, failed the macro with "Cannot export valueProperty").
// Each is counted as a property a script's code may give any value
// (jsAccessorBytes), and every other value goja stores is counted
// without a panic.
func TestJSItersAccessorItems(t *testing.T) {
	vm := goja.New()
	v, err := vm.RunString(`var b = [1.5, 2, "ab", true, null, undefined, Symbol("s"), 10n, {}, 0, 0];
		Object.defineProperty(b, 9, {get() { return 2.5; }});
		Object.defineProperty(b, 10, {value: 3, writable: false});
		b`)
	if err != nil {
		t.Fatal(err)
	}
	vs, ok := jsDense(v.(*goja.Object))
	if !ok {
		t.Fatal("not dense")
	}
	vs = append(vs, nil) // a hole
	got := jsItemsBytes(vs, 1e15, true)
	want := 16*float64(len(vs)) + 3*jsNumBytes + jsStrBytes + 2 + jsObjBytes + 2*jsAccessorBytes + jsBigIntBytes
	if got != want {
		t.Errorf("counted %.0f bytes, want %.0f", got, want)
	}
	f, err := vm.RunString(`var f = Object.freeze([1, 2, 3]); f`)
	if err != nil {
		t.Fatal(err)
	}
	if vs, ok := jsDense(f.(*goja.Object)); ok {
		_ = jsItemsBytes(vs, 1e15, true)
	}
	_ = jsObjectBytes(v.(*goja.Object), 1e15)
}

// A typed array counts its items' bytes, not a property an index
// (#959 review r1016e S2: counted 80 bytes an item of 8).
func TestJSItersTypedBytes(t *testing.T) {
	vm := goja.New()
	for _, tc := range []struct {
		src  string
		want float64
	}{
		{"new Float64Array(1000)", jsObjBytes + 8000},
		{"new Uint8Array(1000)", jsObjBytes + 1000},
		{"new Int32Array(new ArrayBuffer(4096), 1024, 10)", jsObjBytes + 40},
	} {
		v, err := vm.RunString(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsObjectBytes(v.ToObject(vm), 1e15); got != tc.want {
			t.Errorf("%s: counted %.0f bytes, want %.0f", tc.src, got, tc.want)
		}
	}
}

// An array's count stands while its length does and the heap has
// allocated less than the larger of small and a sixteenth of it since
// (#959 review r1016e S1).
func TestJSWalkFresh(t *testing.T) {
	w := jsWalk{n: 1 << 24, l: 1000, allocs: 5000}
	for _, tc := range []struct {
		l    int
		at   uint64
		want bool
	}{
		{1000, 5000, true},
		{1000, 5000 + 1<<20 - 1, true},
		{1000, 5000 + 1<<20, false},
		{1001, 5000, false},
		{1000, 4000, false},
	} {
		if got := w.fresh(tc.l, tc.at, 1<<16); got != tc.want {
			t.Errorf("l %d, at %d: fresh %v, want %v", tc.l, tc.at, got, tc.want)
		}
	}
	if small := (jsWalk{n: 1000, l: 10}); !small.fresh(10, 1<<16-1, 1<<16) || small.fresh(10, 1<<16, 1<<16) {
		t.Error("a small count stands for less than small allocated")
	}
}

// What a call's spread reserves for its callee's run (the stack and the
// growth no check sees) is held past its last item till the callee
// returns, and a spread inside the callee reserves beside it (#959
// round 10: released at the last item, a collection as push grew its
// array marked the growth unreserved, and p.call(...ab) at 0.3 of the
// budget passed at 1.16 times it).
func TestJSItersCallReserve(t *testing.T) {
	var got []float64
	s := &jsIters{reserve: func(n float64) { got = append(got, n) }}
	last := func() float64 { return got[len(got)-1] }

	st := &iterState{left: 1, holdCall: 30, grow: 70}
	s.reserved(st, stepCall)
	if last() != 100 || !st.resCall {
		t.Fatalf("a call's spread reserved %v (resCall %v), want 100", last(), st.resCall)
	}
	// Its last item: a built-in's call (no hold) keeps it till the next check.
	s.callRes, s.callResAt = st.res, -1
	s.unreserved()
	if last() != 0 || s.callRes != 0 {
		t.Errorf("a built-in's call's reserve after the next check: %v, want 0", last())
	}

	// A script's callee: held while its call's hold is.
	s.holds = []jsHold{{}}
	s.callRes, s.callResAt = 100, 1
	s.unreserved()
	if s.callRes != 100 {
		t.Errorf("a running callee's call let go of its reserve")
	}
	inner := &iterState{left: 1, hold: 40}
	s.reserved(inner, stepKeeps)
	if last() != 140 {
		t.Errorf("a spread inside the callee reserved %v, want 140 beside its call's", last())
	}
	s.holds = nil // the callee returned
	s.unreserved()
	if last() != 0 || s.callRes != 0 {
		t.Errorf("a returned callee's call's reserve: %v, want 0", last())
	}
}
