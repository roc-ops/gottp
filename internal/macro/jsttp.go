package macro

import (
	"sort"

	"github.com/dop251/goja"
)

// A JavaScript macro's _ttp_ (#331): the same keys as a Starlark macro's
// (ttpDict), as JavaScript objects. vars and global_vars are copies of
// the parse's, behind a Proxy that throws a TypeError on any change, so a
// change fails where Python TTP's macros could make it, rather than
// changing a copy that is then lost. Reading one of TTP's own objects or
// function tables (ttpUnsupported) throws too. macro is a plain object
// of the block's functions, which the macro may change.

// jsReadOnlySource makes the Proxy wrappers: it evaluates to a function
// taking _ttp_'s data object and the keys that throw on reading.
const jsReadOnlySource = `(function (data, unsupported) {
	var cache = new WeakMap();
	function fail(path) {
		throw new TypeError(path + " is read-only in gottp's macros (Python TTP's macros can change it)");
	}
	function handler(path) {
		return {
			get: function (t, k, r) {
				var v = Reflect.get(t, k, r);
				return (v !== null && typeof v === "object") ? wrap(v, path) : v;
			},
			set: function () { fail(path); },
			deleteProperty: function () { fail(path); },
			defineProperty: function () { fail(path); },
			setPrototypeOf: function () { fail(path); },
			preventExtensions: function () { fail(path); }
		};
	}
	function wrap(o, path) {
		var p = cache.get(o);
		if (!p) {
			p = new Proxy(o, handler(path));
			cache.set(o, p);
		}
		return p;
	}
	return new Proxy(data, {
		get: function (t, k, r) {
			if (typeof k === "string" && unsupported.indexOf(k) >= 0) {
				throw new Error('_ttp_["' + k + '"] is not available in gottp\'s macros: gottp\'s _ttp_ has only "vars", "global_vars", "macro" and "python_major_version" (Python TTP\'s also holds its own objects and functions)');
			}
			var v = Reflect.get(t, k, r);
			if (k === "vars" || k === "global_vars") {
				return wrap(v, '_ttp_["' + k + '"]');
			}
			return v;
		},
		has: function (t, k) {
			return Reflect.has(t, k) || (typeof k === "string" && unsupported.indexOf(k) >= 0);
		},
		set: function () { fail("_ttp_"); },
		deleteProperty: function () { fail("_ttp_"); },
		defineProperty: function () { fail("_ttp_"); }
	});
})`

// jsReadOnlyProgram is jsReadOnlySource compiled once, for every VM.
var jsReadOnlyProgram = goja.MustCompile("<gottp _ttp_>", jsReadOnlySource, true)

// jsUnsupported are the ttpUnsupported keys, sorted.
var jsUnsupported = func() []interface{} {
	keys := make([]string, 0, len(ttpUnsupported))
	for k := range ttpUnsupported {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]interface{}, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}()

// jsTTP returns the _ttp_ of a parse's JavaScript macro call: d's data,
// read only, and macros, the block's functions.
func jsTTP(vm *goja.Runtime, e *JavaScriptEngine, d TTPData, macros *goja.Object) (goja.Value, error) {
	data := vm.NewObject()
	vars, globals := map[string]interface{}(nil), map[string]interface{}(nil)
	if d.Vars != nil {
		vars = d.Vars()
	}
	if d.GlobalVars != nil {
		globals = d.GlobalVars()
	}
	for _, kv := range []struct {
		k string
		v goja.Value
	}{
		{"macro", macros},
		{"python_major_version", vm.ToValue(3)},
		{"global_vars", jsObject(vm, e, globals)},
		{"vars", jsObject(vm, e, vars)},
	} {
		if err := data.Set(kv.k, kv.v); err != nil {
			return nil, err
		}
	}
	return jsReadOnly(vm, data)
}

// jsLoadTimeTTP is the _ttp_ a block's top-level code sees, as
// loadTimeTTP is a Starlark block's: python_major_version and empty
// vars, global_vars and macro.
func jsLoadTimeTTP(vm *goja.Runtime) goja.Value {
	v, err := jsTTP(vm, nil, TTPData{}, vm.NewObject())
	if err != nil {
		return vm.NewObject()
	}
	return v
}

// jsObject is m as a JavaScript object (an empty one for nil).
func jsObject(vm *goja.Runtime, e *JavaScriptEngine, m map[string]interface{}) goja.Value {
	if m == nil {
		return vm.NewObject()
	}
	return e.goToJS(vm, m)
}

// jsReadOnly wraps data, _ttp_'s object, in jsReadOnlySource's Proxy.
func jsReadOnly(vm *goja.Runtime, data *goja.Object) (goja.Value, error) {
	f, err := vm.RunProgram(jsReadOnlyProgram)
	if err != nil {
		return nil, err
	}
	fn, _ := goja.AssertFunction(f)
	return fn(goja.Undefined(), data, vm.ToValue(jsUnsupported))
}

// jsMacros returns the functions the block defined, by name, as
// _ttp_["macro"] holds a Starlark block's.
func jsMacros(vm *goja.Runtime) *goja.Object {
	out := vm.NewObject()
	global := vm.GlobalObject()
	for _, k := range global.Keys() {
		if k == "_ttp_" {
			continue
		}
		if _, ok := goja.AssertFunction(global.Get(k)); ok {
			_ = out.Set(k, global.Get(k))
		}
	}
	return out
}
