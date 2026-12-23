package macro

import (
	"testing"

	"github.com/dop251/goja"
)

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
