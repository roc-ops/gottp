package macro

import (
	"fmt"
	"sync"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// The parse's memory limit (#929) in a JavaScript macro: a goja call is
// stopped between instructions when its parse's Meter cancels it (a
// loop that grows a value), but not in one built-in that makes a huge
// value ("a".repeat(900000000)). With a Meter, a call's VM wraps those
// built-ins first, so that each asks the Meter with the size it would
// make before it runs.

// jsMemPrelude wraps the built-ins; it is called with the check function
// (n bytes, what), which throws when n would go over the limit.
const jsMemPrelude = `(function (check) {
	"use strict";
	var small = 65536;
	function wrap(obj, owner, name, size) {
		var orig = obj[name];
		var f = {
			[name]: function () {
				var n = size(this, arguments);
				if (n >= small) check(n, owner + name);
				return orig.apply(this, arguments);
			}
		}[name];
		Object.defineProperty(obj, name, { value: f, writable: true, configurable: true, enumerable: false });
	}
	function num(v, d) { v = Number(v); return v === v ? Math.trunc(v) : d; }
	function len(o) { return o == null ? 0 : Math.max(num(o.length, 0), 0); }
	function span(o, args, a, b) {
		var l = len(o), s = num(args[a], 0), e = args[b] === undefined ? l : num(args[b], l);
		if (s < 0) s = Math.max(l + s, 0);
		if (e < 0) e = Math.max(l + e, 0);
		return Math.max(Math.min(e, l) - Math.min(s, l), 0);
	}
	var S = String.prototype, A = Array.prototype;
	wrap(S, "String.prototype.", "repeat", function (s, a) { return String(s).length * Math.max(num(a[0], 0), 0); });
	wrap(S, "String.prototype.", "padStart", function (s, a) { return num(a[0], 0); });
	wrap(S, "String.prototype.", "padEnd", function (s, a) { return num(a[0], 0); });
	wrap(A, "Array.prototype.", "fill", function (o, a) { return span(o, a, 1, 2) * 16; });
	wrap(A, "Array.prototype.", "join", function (o, a) { var l = len(o); return l * 16 + Math.max(l - 1, 0) * (a[0] === undefined ? 1 : String(a[0]).length); });
	wrap(A, "Array.prototype.", "toString", function (o) { return len(o) * 16; });
	wrap(A, "Array.prototype.", "map", function (o) { return len(o) * 16; });
	wrap(A, "Array.prototype.", "slice", function (o, a) { return span(o, a, 0, 1) * 16; });
	wrap(Array, "Array.", "from", function (o, a) { return len(a[0]) * 16; });
})`

var (
	jsMemOnce sync.Once
	jsMemProg *goja.Program
	jsMemErr  error
)

// jsMemoryChecks wraps vm's built-ins for m (see jsMemPrelude): a
// built-in over the limit throws, and interrupts vm so that a try can't
// catch it.
func jsMemoryChecks(vm *goja.Runtime, m *memlimit.Meter, macroName string) error {
	jsMemOnce.Do(func() { jsMemProg, jsMemErr = goja.Compile("gottp-memory", jsMemPrelude, true) })
	if jsMemErr != nil {
		return jsMemErr
	}
	v, err := vm.RunProgram(jsMemProg)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return fmt.Errorf("memory prelude is not a function")
	}
	check := func(n float64, name string) {
		size := int64(n)
		if n > 1<<62 {
			size = 1 << 62
		}
		if err := m.Err(); err != nil {
			vm.Interrupt(memError(err))
			panic(vm.NewGoError(memError(err)))
		}
		if m.Check(size, "") != nil {
			err := memError(&memlimit.Error{Limit: m.Limit(), What: fmt.Sprintf("macro %s's %s would make %s", macroName, name, memlimit.Size(size))})
			vm.Interrupt(err)
			panic(vm.NewGoError(err))
		}
	}
	_, err = fn(goja.Undefined(), vm.ToValue(check))
	return err
}
