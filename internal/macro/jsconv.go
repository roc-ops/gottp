package macro

import (
	"fmt"
	"math/big"
	"reflect"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/keyorder"
)

// jsConverter converts a JavaScript macro's data between Go and
// JavaScript, as Converter does for Starlark (#409):
//
//   - a Go map's object has its keys in the results' order (orders, #414;
//     sorted without one), and a map that comes back from an object gets
//     the object's key order recorded in orders. JavaScript puts an
//     object's integer-like keys ("10", "2") first, in numeric order, then
//     the others in insertion order; that is the order a macro sees and the
//     map gets.
//   - a Go map reached twice is one object, and when the macro returns, the
//     object of every Go map is written back into that map, which keeps its
//     identity: a dict several records share (a lookup's result, a template
//     variable's dict) is one object to the macro, and its edit reaches
//     every record, as in Python TTP. The macro's data itself is written
//     back only when the macro keeps it (it returns undefined, null, true
//     or 1); a macro that returns another value replaces it.
type jsConverter struct {
	vm     *goja.Runtime
	orders *keyorder.Table
	// entries pair each Go map toJS converted with its object; byMap and
	// byObj index them. written marks the entries toGo wrote back.
	entries []jsEntry
	byMap   map[uintptr]int
	byObj   map[*goja.Object]int
	// root is the object of the macro's data, when it is a map.
	root *goja.Object
	// stack holds the objects toGo is inside of, to find a cycle.
	stack []*goja.Object
}

type jsEntry struct {
	m       map[string]interface{}
	obj     *goja.Object
	written bool
}

func newJSConverter(vm *goja.Runtime, orders *keyorder.Table) *jsConverter {
	return &jsConverter{vm: vm, orders: orders, byMap: map[uintptr]int{}, byObj: map[*goja.Object]int{}}
}

// toJS converts a Go value to a JavaScript value.
func (c *jsConverter) toJS(v interface{}) goja.Value {
	vm := c.vm
	switch val := v.(type) {
	case []interface{}:
		arr := vm.NewArray()
		for i, item := range val {
			_ = arr.Set(fmt.Sprintf("%d", i), c.toJS(item))
		}
		return arr
	case map[string]interface{}:
		if val == nil {
			return vm.NewObject()
		}
		id := reflect.ValueOf(val).Pointer()
		if i, ok := c.byMap[id]; ok {
			return c.entries[i].obj
		}
		obj := vm.NewObject()
		// Before the values, so that a map that holds itself is one
		// object.
		c.byMap[id] = len(c.entries)
		c.byObj[obj] = len(c.entries)
		c.entries = append(c.entries, jsEntry{m: val, obj: obj})
		for _, k := range c.orders.Keys(val) {
			_ = obj.Set(k, c.toJS(val[k]))
		}
		return obj
	}
	return jsScalar(vm, v)
}

// jsScalar is a value that isn't a list or a dict as a JavaScript value.
func jsScalar(vm *goja.Runtime, v interface{}) goja.Value {
	switch val := v.(type) {
	case string:
		return vm.ToValue(val)
	case int:
		return vm.ToValue(val)
	case int64:
		return vm.ToValue(val)
	case float64:
		return vm.ToValue(val)
	case uint64:
		// A counter above int64 (to_int): a number, rounded beyond 2**53.
		return vm.ToValue(float64(val))
	case *big.Int:
		// An int beyond int64 (a JSON var or lookup, a template literal)
		// is a JS number, rounded to the nearest float64, as it was when
		// gottp read such ints as float64. Not a BigInt: JS arithmetic
		// mixing a BigInt with a number throws.
		f, _ := new(big.Float).SetInt(val).Float64()
		return vm.ToValue(f)
	case bool:
		return vm.ToValue(val)
	case []string:
		arr := vm.NewArray()
		for i, item := range val {
			_ = arr.Set(fmt.Sprintf("%d", i), vm.ToValue(item))
		}
		return arr
	case nil:
		return goja.Undefined()
	}
	return vm.ToValue(fmt.Sprintf("%v", v))
}

// toGo converts a JavaScript value to a Go value. An object that came from
// a Go map is written back into it (see jsConverter); writeRoot says
// whether the macro's data's object is.
func (c *jsConverter) toGo(v goja.Value, writeRoot bool) (interface{}, error) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil
	}
	obj, ok := v.(*goja.Object)
	if !ok {
		return jsExported(v.Export()), nil
	}
	// goja's Export walks the values of an Error, a RegExp, the arguments
	// object or any other object it exports as a map or a list in Go's
	// recursion, with no bound: those go through toGo too, as an Object
	// or an Array, so a deep one fails with ResultNest's RecursionError
	// rather than crashing the host (PR #997 round 2).
	class := obj.ClassName()
	if class != "Array" && class != "Object" {
		switch {
		case class == "Arguments":
			class = "Array"
		case obj.ExportType() == jsExportMapType:
			class = "Object"
		}
	}
	switch class {
	case "Array":
		if err := c.enter(obj); err != nil {
			return nil, err
		}
		defer c.leave()
		n := int(obj.Get("length").ToInteger())
		out := make([]interface{}, n)
		for i := range out {
			x, err := c.toGo(obj.Get(fmt.Sprintf("%d", i)), writeRoot)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case "Object":
		var target map[string]interface{}
		at, shared := c.byObj[obj]
		if shared && (obj != c.root || writeRoot) {
			if c.entries[at].written {
				return c.entries[at].m, nil
			}
			target = c.entries[at].m
		}
		if err := c.enter(obj); err != nil {
			return nil, err
		}
		defer c.leave()
		keys := obj.Keys()
		result := target
		if result != nil {
			// Written back into the map the object came from, which
			// keeps its identity.
			clear(result)
			c.entries[at].written = true
		} else {
			result = make(map[string]interface{}, len(keys))
		}
		order := make([]string, 0, len(keys))
		for _, k := range keys {
			x, err := c.toGo(obj.Get(k), writeRoot)
			if err != nil {
				return nil, err
			}
			if _, dup := result[k]; !dup {
				order = append(order, k)
			}
			result[k] = x
		}
		c.orders.Set(result, order)
		return result, nil
	}
	return jsExported(obj.Export()), nil
}

// flush writes back the object of every Go map toGo hasn't reached, but
// the macro's data's, as a macro that edits a shared dict and returns
// another value still changed it.
func (c *jsConverter) flush() error {
	for i := 0; i < len(c.entries); i++ {
		if e := c.entries[i]; !e.written && e.obj != c.root {
			if _, err := c.toGo(e.obj, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// enter pushes obj, failing when toGo is already inside it, a value that
// holds itself, which a result can't (#396), or is ResultNest deep.
func (c *jsConverter) enter(obj *goja.Object) error {
	if len(c.stack) >= ResultNest {
		return resultNestError()
	}
	for _, o := range c.stack {
		if o == obj {
			return ErrCyclicResult
		}
	}
	c.stack = append(c.stack, obj)
	return nil
}

func (c *jsConverter) leave() { c.stack = c.stack[:len(c.stack)-1] }

// jsExportMapType is the type goja exports a plain object as.
var jsExportMapType = reflect.TypeOf(map[string]interface{}(nil))

// jsExported is a value goja exported, as a macro's result: a map with
// keys that aren't strings gets string keys.
func jsExported(exported interface{}) interface{} {
	switch val := exported.(type) {
	case map[interface{}]interface{}:
		result := make(map[string]interface{})
		for k, v := range val {
			result[fmt.Sprintf("%v", k)] = v
		}
		return result
	}
	return exported
}

// jsKeepsData reports whether a macro's result, as Go, keeps the data it
// got, as TTP's `res in [True, None]` does.
func jsKeepsData(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return x
	case int64:
		return x == 1
	case float64:
		return x == 1
	}
	return false
}
