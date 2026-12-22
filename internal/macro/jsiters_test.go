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

// The sample of an array's items falls on each kind of item of a layout
// repeating every few of them as often as the array holds it (#959
// review r1016c MF-B: a step of n/64 counted alternating numbers and
// arrays at the numbers only), the items of the arrays it holds too:
// within a tenth under all of them, and 15% over (the safe side: 64
// samples of a period of 128 fall on half its residues).
func TestJSItersSampleLayouts(t *testing.T) {
	vm := goja.New()
	for _, n := range []int{1024, 128 * 300, 245760, 245760 + 64} {
		for _, p := range []int{2, 3, 4, 8, 64, 128} {
			vs := make([]goja.Value, n)
			for i := range vs {
				if i%p < p/2 {
					vs[i] = vm.ToValue(i)
				} else {
					vs[i] = vm.ToValue(vm.NewArray(i, i, i, i))
				}
			}
			var exact float64
			for _, v := range vs {
				if o, ok := v.(*goja.Object); ok {
					exact += jsObjectBytes(o, true)
				} else {
					exact += jsValueBytes(v)
				}
			}
			exact += 16 * float64(n)
			if got := jsItemsBytes(vs); got < 0.9*exact || got > 1.15*exact {
				t.Errorf("n %d, period %d: sampled %.0f bytes, all of them %.0f", n, p, got, exact)
			}
		}
	}
	for _, l := range []int{32, 48, 64, 96} {
		for _, p := range []int{2, 4, 8} {
			row := make([]any, l)
			for j := range row {
				if j%p < p/2 {
					row[j] = j
				} else {
					row[j] = vm.NewArray(j, j, j, j)
				}
			}
			o := vm.NewArray(row...)
			var exact float64 = jsArrBytes + 16*float64(l)
			for _, v := range row {
				if a, ok := v.(*goja.Object); ok {
					exact += jsObjectBytes(a, false)
				} else {
					exact += jsValueBytes(vm.ToValue(v))
				}
			}
			if got := jsObjectBytes(o, true); got < 0.9*exact || got > 1.15*exact {
				t.Errorf("row of %d, period %d: sampled %.0f bytes, all of them %.0f", l, p, got, exact)
			}
		}
	}
}
