package macro

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"github.com/dop251/goja"
	"github.com/dop251/goja/unistring"
)

// The built-ins that recurse on Go's stack as deep as what a script
// gives them, past what the stack holds, a fatal error no recover
// catches (#970, #975, PR #997 round 1):
//
//   - a regular expression's pattern, compiled as the script runs: by
//     RegExp (called or constructed), RegExp.prototype.compile and
//     String.prototype.match, matchAll and search given a pattern that
//     isn't a RegExp; nested past JSRegexpNest groups, it fails;
//   - Array.prototype.flat, deeper than JSJoinNest (Infinity is): an
//     array that holds itself recursed without end; arrays nested
//     deeper than that fail, as a join's do;
//   - JSON.parse of a text nested deeper than jsonDeepest.
//
// goja makes these built-ins the first time a script reads them, from
// templates shared by every VM. A macro call doesn't make them (they
// cost about 220 allocations, 8% of a call: #970 round 1): the
// templates' factories are wrapped once (jsBuiltinsPatched), and when
// they make a built-in in a call's VM, its guard (jsGuardOf) swaps the
// built-in's Go function for one that checks first, then calls the
// original. A VM with no guard gets goja's built-ins as they are.
//
// A pattern that isn't a string is converted to one here, as goja
// would, reading what goja reads in the same order, and goja is given
// the string: a getter or toString runs once (jsRegExpSource).

// JSRegexpNest is the most groups a regular expression's pattern,
// compiled as a JavaScript macro runs, may have open at once: past it
// the compile would overflow the host's stack (#975). It is above what
// a pattern in a macro's source can have (JSSourceNest), plus the one
// group the Sandbox wraps a pattern in.
var JSRegexpNest = 250_000

// regexpNestError is a pattern nested past JSRegexpNest, at byte at.
func regexpNestError(at int) error {
	return &limitError{fmt.Sprintf("regular expression nested too deeply for gottp to compile, at byte %d of its pattern (gottp's limit: %d nested groups, JSRegexpNest)", at, JSRegexpNest), ErrLimit}
}

// regexpNest is the byte of p at which more than JSRegexpNest groups
// are open at once, or -1: none for a pattern no longer than that.
func regexpNest(p string) int {
	if len(p) <= JSRegexpNest {
		return -1
	}
	class := false
	depth := 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '(':
			if !class {
				depth++
				if depth > JSRegexpNest {
					return i
				}
			}
		case ')':
			if !class && depth > 0 {
				depth--
			}
		}
	}
	return -1
}

// jsonNest is the most arrays and objects a JSON text has open at
// once, past limit, or -1: a scan for a text longer than limit only.
func jsonNest(s goja.String, limit int) int {
	if s.Length() <= limit {
		return -1
	}
	t := s.String()
	depth := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '"':
			for i++; i < len(t) && t[i] != '"'; i++ {
				if t[i] == '\\' {
					i++
				}
			}
		case '[', '{':
			depth++
			if depth > limit {
				return depth
			}
		case ']', '}':
			depth--
		}
	}
	return -1
}

// jsGuards are the guards of the VMs running, by VM (jsGuardOf): a
// map that reuses its slots, so a call adds no allocation for it.
var jsGuards = struct {
	sync.RWMutex
	m map[*goja.Runtime]*jsGuard
}{m: map[*goja.Runtime]*jsGuard{}}

// jsGuardOf is vm's guard, nil for a VM with none.
func jsGuardOf(vm *goja.Runtime) *jsGuard {
	jsGuards.RLock()
	g := jsGuards.m[vm]
	jsGuards.RUnlock()
	return g
}

// register makes g its VM's guard (jsGuardOf).
func (g *jsGuard) register() {
	jsGuards.Lock()
	jsGuards.m[g.vm] = g
	jsGuards.Unlock()
}

// release ends g: its VM's built-ins made from here are goja's.
func (g *jsGuard) release() {
	if g != nil {
		jsGuards.Lock()
		delete(jsGuards.m, g.vm)
		jsGuards.Unlock()
	}
}

// jsFactory is a goja template's factory of a built-in.
type jsFactory = func(*goja.Runtime) goja.Value

// jsBuiltins are the templates' original factories, nil where this
// goja's templates aren't what jsBuiltinsPatched knows.
var jsBuiltins struct {
	regexp, json, match, matchAll, search, flat jsFactory
	join, toLocaleString                        jsFactory
	patched                                     bool
}

// jsTypes are the dynamic types of goja's RegExp, array and Proxy
// objects (an Object's self), found once.
var jsTypes struct {
	regexp, array, proxy reflect.Type
	values               []int // arrayObject.values
}

func init() { jsBuiltinsPatched() }

// jsBuiltinsPatched wraps goja's templates' factories of the built-ins
// guarded (see above), once, before any VM runs: they are shared by
// every VM. It reports whether all were wrapped.
func jsBuiltinsPatched() (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if jsBuiltins.patched {
		return true
	}
	l := jsNativeFuncLayout()
	self, found := reflect.TypeOf(goja.Object{}).FieldByName("self")
	if !l.found || !found {
		return false
	}
	vm := goja.New()
	dyn := func(o *goja.Object) reflect.Value {
		return reflect.ValueOf(o).Elem().Field(self.Index[0]).Elem()
	}
	arr := vm.NewArray()
	rx, err := vm.RunString(`[/a/, new Proxy({}, {})]`)
	if err != nil {
		return false
	}
	rxo := rx.ToObject(vm)
	jsTypes.regexp = dyn(rxo.Get("0").ToObject(vm)).Type()
	jsTypes.proxy = dyn(rxo.Get("1").ToObject(vm)).Type()
	jsTypes.array = dyn(arr).Type()
	vf, found := jsTypes.array.Elem().FieldByName("values")
	if !found || vf.Type != reflect.TypeOf([]goja.Value(nil)) {
		return false
	}
	jsTypes.values = vf.Index
	// Each template's props, by name: a map of factories.
	props := func(o *goja.Object) reflect.Value {
		t := dyn(o).Elem().FieldByName("tmpl").Elem().FieldByName("props")
		return reflect.NewAt(t.Type(), unsafe.Pointer(t.UnsafeAddr())).Elem()
	}
	fnType := reflect.TypeOf(jsFactory(nil))
	wrap := func(m reflect.Value, name string, w func(orig jsFactory) jsFactory) (jsFactory, bool) {
		k := reflect.ValueOf(unistring.String(name))
		f := m.MapIndex(k)
		if !f.IsValid() || !f.Type().ConvertibleTo(fnType) {
			return nil, false
		}
		orig := f.Convert(fnType).Interface().(jsFactory)
		m.SetMapIndex(k, reflect.ValueOf(w(orig)).Convert(m.Type().Elem()))
		return orig, true
	}
	global := props(vm.GlobalObject())
	str := props(vm.Get("String").ToObject(vm).Get("prototype").ToObject(vm))
	array := props(arr.Prototype())
	type patch struct {
		m    reflect.Value
		name string
		w    func(orig jsFactory) jsFactory
		to   *jsFactory
	}
	// A method: the guard swaps its Go function (method) when it's made.
	method := func(name string, guarded func(g *jsGuard, orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value) func(orig jsFactory) jsFactory {
		return func(orig jsFactory) jsFactory {
			return func(r *goja.Runtime) goja.Value {
				v := orig(r)
				if g := jsGuardOf(r); g != nil {
					g.swap(jsTemplateValue(v), guarded)
				}
				return v
			}
		}
	}
	patches := []patch{
		{global, "RegExp", func(orig jsFactory) jsFactory {
			return func(r *goja.Runtime) goja.Value {
				v := orig(r)
				if g := jsGuardOf(r); g != nil {
					g.ensureRegExp()
				}
				return v
			}
		}, &jsBuiltins.regexp},
		{global, "JSON", func(orig jsFactory) jsFactory {
			return func(r *goja.Runtime) goja.Value {
				v := orig(r)
				if g := jsGuardOf(r); g != nil {
					if o := jsTemplateValue(v); o != nil {
						if p, ok := o.Get("parse").(*goja.Object); ok {
							g.swap(p, (*jsGuard).guardJSONParse)
						}
					}
				}
				return v
			}
		}, &jsBuiltins.json},
		{str, "match", method("match", func(g *jsGuard, orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
			return g.guardMatch(orig, goja.SymMatch, "RegExp matcher is not a function")
		}), &jsBuiltins.match},
		{str, "search", method("search", func(g *jsGuard, orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
			return g.guardMatch(orig, goja.SymSearch, "RegExp searcher is not a function")
		}), &jsBuiltins.search},
		{str, "matchAll", method("matchAll", (*jsGuard).guardMatchAll), &jsBuiltins.matchAll},
		{array, "flat", method("flat", (*jsGuard).guardFlat), &jsBuiltins.flat},
		{array, "join", method("join", (*jsGuard).guardJoin), &jsBuiltins.join},
		{array, "toLocaleString", method("toLocaleString", (*jsGuard).guardJoin), &jsBuiltins.toLocaleString},
	}
	// Each is found before any is wrapped: all or none.
	for _, p := range patches {
		if f := p.m.MapIndex(reflect.ValueOf(unistring.String(p.name))); !f.IsValid() || !f.Type().ConvertibleTo(fnType) {
			return false
		}
	}
	for _, p := range patches {
		orig, ok := wrap(p.m, p.name, p.w)
		if !ok {
			return false
		}
		*p.to = orig
	}
	jsBuiltins.patched = true
	return true
}

// jsTemplateValue is the object a template's factory made: goja gives
// it bare or in a property of its attributes (valueProperty.value).
func jsTemplateValue(v goja.Value) *goja.Object {
	if o, ok := v.(*goja.Object); ok {
		return o
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return nil
	}
	f := rv.Elem().FieldByName("value")
	if !f.IsValid() || f.Kind() != reflect.Interface {
		return nil
	}
	f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	o, _ := f.Interface().(*goja.Object)
	return o
}

// swap puts guarded(the original) in place of fn's Go function.
func (g *jsGuard) swap(fn *goja.Object, guarded func(g *jsGuard, orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value) {
	if fn == nil {
		return
	}
	f, ok := jsNativeFuncLayout().funcOf(fn)
	if !ok || f.IsNil() {
		return
	}
	orig := f.Interface().(func(goja.FunctionCall) goja.Value)
	f.Set(reflect.ValueOf(guarded(g, orig)))
}

// jsSelf is o's implementation's type (an Object's self).
func jsSelf(o *goja.Object) reflect.Type {
	l := jsNativeFuncLayout()
	return reflect.ValueOf(o).Elem().Field(l.self).Elem().Type()
}

// isRegExp reports whether o is one of goja's RegExp objects.
func isRegExp(o *goja.Object) bool { return jsSelf(o) == jsTypes.regexp }

// nullish reports whether v is undefined or null (or missing).
func nullish(v goja.Value) bool { return v == nil || goja.IsUndefined(v) || goja.IsNull(v) }

// ensureRegExp guards vm's RegExp constructor and RegExp.prototype's
// compile, making them if they aren't yet: before the script can reach
// them, as the global RegExp or a literal's constructor (checkSource).
func (g *jsGuard) ensureRegExp() {
	if g.regexp || jsBuiltins.regexp == nil {
		return
	}
	g.regexp = true
	ctor := jsTemplateValue(jsBuiltins.regexp(g.vm))
	if ctor == nil {
		return
	}
	l := jsNativeFuncLayout()
	f, ok := l.funcOf(ctor)
	c, ok2 := l.constructOf(ctor)
	if !ok || !ok2 || f.IsNil() || c.IsNil() {
		return
	}
	g.reCtor = ctor
	g.reCall = f.Interface().(func(goja.FunctionCall) goja.Value)
	g.reNew = c.Interface().(func([]goja.Value, *goja.Object) *goja.Object)
	f.Set(reflect.ValueOf(g.regexpCall))
	c.Set(reflect.ValueOf(g.regexpConstruct))
	if proto, ok := ctor.Get("prototype").(*goja.Object); ok {
		if compile, ok := proto.Get("compile").(*goja.Object); ok {
			g.swap(compile, (*jsGuard).guardCompile)
		}
	}
}

// checkPattern fails the call on a string pattern nested too deeply.
func (g *jsGuard) checkPattern(p goja.Value) {
	s, ok := p.(goja.String)
	if !ok || s.Length() <= JSRegexpNest {
		return
	}
	if at := regexpNest(s.String()); at >= 0 {
		g.fail(regexpNestError(at))
	}
}

// symbolString throws goja's error for a symbol converted to a string.
func (g *jsGuard) symbolString(v goja.Value) {
	if _, ok := v.(*goja.Symbol); ok {
		panic(g.vm.NewTypeError("Cannot convert a Symbol value to a string"))
	}
}

// isRegexpLike is goja's isRegexp of o: its Symbol.match, else whether
// it is a RegExp.
func isRegexpLike(o *goja.Object) bool {
	if m := o.GetSymbol(goja.SymMatch); m != nil && !goja.IsUndefined(m) {
		return m.ToBoolean()
	}
	return isRegExp(o)
}

// jsRegExpSource is goja's newRegExp's conversion of o (not one of its
// RegExps) and flags, in its order: o's Symbol.match, then its source
// and flags (when flags are undefined) if that is truthy, else its
// string. The flags given are left to goja to convert, after.
func (g *jsGuard) jsRegExpSource(o *goja.Object, flags goja.Value) (goja.Value, goja.Value) {
	if isRegexpLike(o) {
		src := o.Get("source")
		if src == nil {
			src = goja.Undefined()
		}
		g.symbolString(src)
		p := g.toString(src)
		if flags == nil || goja.IsUndefined(flags) {
			fl := o.Get("flags")
			if fl == nil {
				fl = goja.Undefined()
			}
			g.symbolString(fl)
			flags = g.toString(fl)
		}
		return p, flags
	}
	return o.ToString(), flags
}

// toString is v converted to a string: goja's Value.ToString leaves
// undefined and null as they are, where goja's own conversion makes
// "undefined" and "null".
func (g *jsGuard) toString(v goja.Value) goja.Value {
	if nullish(v) {
		return g.vm.ToValue(v.String())
	}
	return v.ToString()
}

// regexpCall is the RegExp constructor called (RegExp(p, flags)).
func (g *jsGuard) regexpCall(call goja.FunctionCall) goja.Value {
	p := call.Argument(0)
	o, ok := p.(*goja.Object)
	if !ok || isRegExp(o) {
		g.checkPattern(p)
		return g.reCall(call)
	}
	flags := call.Argument(1)
	if isRegexpLike(o) && goja.IsUndefined(flags) && o.Get("constructor") == goja.Value(g.reCtor) {
		return o
	}
	src, fl := g.jsRegExpSource(o, flags)
	g.checkPattern(src)
	return g.reCall(goja.FunctionCall{This: call.This, Arguments: []goja.Value{src, fl}})
}

// regexpConstruct is the RegExp constructor constructed (new RegExp,
// super, Reflect.construct, a species).
func (g *jsGuard) regexpConstruct(args []goja.Value, newTarget *goja.Object) *goja.Object {
	var p goja.Value = goja.Undefined()
	if len(args) > 0 {
		p = args[0]
	}
	o, ok := p.(*goja.Object)
	if !ok || isRegExp(o) {
		g.checkPattern(p)
		return g.reNew(args, newTarget)
	}
	// goja reads the new object's prototype first.
	var proto *goja.Object
	if newTarget != nil && newTarget != g.reCtor {
		proto, _ = newTarget.Get("prototype").(*goja.Object)
	}
	var flags goja.Value = goja.Undefined()
	if len(args) > 1 {
		flags = args[1]
	}
	src, fl := g.jsRegExpSource(o, flags)
	g.checkPattern(src)
	rx := g.reNew([]goja.Value{src, fl}, nil)
	if proto != nil {
		if err := rx.SetPrototype(proto); err != nil {
			panic(err)
		}
	}
	return rx
}

// guardCompile is RegExp.prototype.compile's guard.
func (g *jsGuard) guardCompile(orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		this, ok := call.This.(*goja.Object)
		if !ok || !isRegExp(this) {
			return orig(call)
		}
		p := call.Argument(0)
		if o, ok := p.(*goja.Object); ok && !isRegExp(o) {
			src := o.ToString()
			g.checkPattern(src)
			return orig(goja.FunctionCall{This: call.This, Arguments: []goja.Value{src, call.Argument(1)}})
		}
		g.checkPattern(p)
		return orig(call)
	}
}

// callMethod calls m, a method of o's read from it, as goja's toMethod
// would: undefined or null isn't one (false), and one not callable
// throws.
func (g *jsGuard) callMethod(m goja.Value, this goja.Value, args ...goja.Value) (goja.Value, bool) {
	if nullish(m) {
		return nil, false
	}
	fn, ok := goja.AssertFunction(m)
	if !ok {
		panic(g.vm.NewTypeError("%s is not a method", m.String()))
	}
	v, err := fn(this, args...)
	if err != nil {
		panic(err)
	}
	return v, true
}

// matchWith calls rx's sym method on this as a string, as goja does
// with the RegExp it made, or throws notFn.
func (g *jsGuard) matchWith(rx *goja.Object, sym *goja.Symbol, this goja.Value, notFn string) goja.Value {
	m := rx.GetSymbol(sym)
	mo, ok := m.(*goja.Object)
	if !ok {
		s := "undefined"
		if m != nil {
			s = m.String()
		}
		panic(g.vm.NewTypeError("Value is not an object: %s", s))
	}
	fn, ok := goja.AssertFunction(mo)
	if !ok {
		panic(g.vm.NewTypeError(notFn))
	}
	g.symbolString(this)
	v, err := fn(rx, this.ToString())
	if err != nil {
		panic(err)
	}
	return v
}

// tooDeepString fails the call on p, a string nested too deeply for a
// RegExp, unless String.prototype has a sym method, which goja calls
// instead of making one.
func (g *jsGuard) tooDeepString(p goja.Value, sym *goja.Symbol) bool {
	s, ok := p.(goja.String)
	if !ok || s.Length() <= JSRegexpNest {
		return false
	}
	at := regexpNest(s.String())
	if at < 0 {
		return false
	}
	if !nullish(p.ToObject(g.vm).GetSymbol(sym)) {
		return false
	}
	g.fail(regexpNestError(at))
	return true
}

// guardMatch is String.prototype.match's or search's guard (sym, and
// the error for a RegExp without it).
func (g *jsGuard) guardMatch(orig func(goja.FunctionCall) goja.Value, sym *goja.Symbol, notFn string) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		p := call.Argument(0)
		o, ok := p.(*goja.Object)
		g.ensureRegExp()
		if nullish(call.This) || nullish(p) || ok && isRegExp(o) {
			return orig(call)
		}
		if !ok {
			g.tooDeepString(p, sym)
			return orig(call)
		}
		if v, ok := g.callMethod(o.GetSymbol(sym), o, call.This); ok {
			return v
		}
		src, fl := g.jsRegExpSource(o, goja.Undefined())
		g.checkPattern(src)
		return g.matchWith(g.reNew([]goja.Value{src, fl}, nil), sym, call.This, notFn)
	}
}

// guardMatchAll is String.prototype.matchAll's guard.
func (g *jsGuard) guardMatchAll(orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		p := call.Argument(0)
		o, ok := p.(*goja.Object)
		g.ensureRegExp()
		if nullish(call.This) || nullish(p) || ok && isRegExp(o) {
			return orig(call)
		}
		if !ok {
			g.tooDeepString(p, goja.SymMatchAll)
			return orig(call)
		}
		if isRegexpLike(o) {
			fl := o.Get("flags")
			if nullish(fl) {
				panic(g.vm.NewTypeError("Value is not object coercible"))
			}
			g.symbolString(fl)
			if !strings.Contains(fl.ToString().String(), "g") {
				panic(g.vm.NewTypeError("RegExp doesn't have global flag set"))
			}
		}
		if v, ok := g.callMethod(o.GetSymbol(goja.SymMatchAll), o, call.This); ok {
			return v
		}
		src, fl := g.jsRegExpSource(o, g.vm.ToValue("g"))
		g.checkPattern(src)
		return g.matchWith(g.reNew([]goja.Value{src, fl}, nil), goja.SymMatchAll, call.This, "RegExp matcher is not a function")
	}
}

// guardJSONParse is JSON.parse's guard: its text converted once, here,
// and one nested deeper than jsonDeepest fails.
func (g *jsGuard) guardJSONParse(orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		t := call.Argument(0)
		if o, ok := t.(*goja.Object); ok {
			t = o.ToString()
			args := append([]goja.Value{t}, call.Arguments[1:]...)
			call = goja.FunctionCall{This: call.This, Arguments: args}
		}
		if s, ok := t.(goja.String); ok && jsonNest(s, jsonDeepest) >= 0 {
			g.fail(nestErrorOf("JSON text nested", jsonDeepest, g.sandbox))
		}
		return orig(call)
	}
}

// guardFlat is Array.prototype.flat's guard: a depth past JSJoinNest
// (Infinity) is flattened JSJoinNest deep, and an array left in the
// result (nested deeper, or holding itself) fails the call, as joins
// nested that deep do (#970).
func (g *jsGuard) guardFlat(orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			return orig(call)
		}
		limit := g.vm.ToValue(JSJoinNest)
		var clamped bool
		var d goja.Value
		switch v := call.Arguments[0].(type) {
		case *goja.Object:
			// Converted where goja converts it (after the array's
			// length), through an object of no prototype whose valueOf
			// converts it.
			shim := g.vm.NewObject()
			if err := shim.SetPrototype(nil); err != nil {
				panic(err)
			}
			if err := shim.Set("valueOf", func(goja.FunctionCall) goja.Value {
				n := v.ToNumber()
				if n.ToFloat() > float64(JSJoinNest) {
					clamped = true
					return limit
				}
				return n
			}); err != nil {
				panic(err)
			}
			d = shim
		case *goja.Symbol:
			return orig(call)
		default:
			if nullish(v) {
				return orig(call)
			}
			if _, ok := v.(goja.String); !ok {
				switch v.ExportType().Kind() {
				case reflect.Int64, reflect.Float64, reflect.Bool:
				default:
					return orig(call)
				}
			}
			if !(v.ToFloat() > float64(JSJoinNest)) {
				return orig(call)
			}
			clamped = true
			d = limit
		}
		args := append([]goja.Value{d}, call.Arguments[1:]...)
		res := orig(goja.FunctionCall{This: call.This, Arguments: args})
		if clamped {
			g.flatCheck(res)
		}
		return res
	}
}

// flatCheck fails the call when v, flat's result, holds an array.
func (g *jsGuard) flatCheck(v goja.Value) {
	o, ok := v.(*goja.Object)
	if !ok {
		return
	}
	check := func(e goja.Value) {
		if eo, ok := e.(*goja.Object); ok && g.isArray(eo) {
			g.fail(nestErrorOf("arrays flattened", JSJoinNest, g.sandbox))
		}
	}
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Type() == jsTypes.array {
		vs := impl.Elem().FieldByIndex(jsTypes.values)
		vs = reflect.NewAt(vs.Type(), unsafe.Pointer(vs.UnsafeAddr())).Elem()
		for _, e := range vs.Interface().([]goja.Value) {
			check(e)
		}
		return
	}
	n := o.Get("length")
	if n == nil {
		return
	}
	l := n.ToInteger()
	for i := int64(0); i < l; i++ {
		check(o.Get(strconv.FormatInt(i, 10)))
	}
}

// isArray is goja's IsArray: through a Proxy to its target.
func (g *jsGuard) isArray(o *goja.Object) bool {
	for jsSelf(o) == jsTypes.proxy {
		t := o.Export().(goja.Proxy).Target()
		if t == nil {
			panic(g.vm.NewTypeError("Cannot perform 'IsArray' on a proxy that has been revoked"))
		}
		o = t
	}
	return o.ClassName() == "Array"
}

// jsRegexpLiterals caches whether a registered source may hold a
// regular expression literal (jsMaybeRegexp), up to jsRegexpLiteralMost
// sources of at most jsRegexpLiteralLen bytes each: the cache keeps its
// keys for the life of the process, so a large source isn't kept.
var (
	jsRegexpLiterals    sync.Map
	jsRegexpLiteralN    atomic.Int64
	jsRegexpLiteralMost = int64(4096)
	jsRegexpLiteralLen  = 64 << 10
)

// maybeRegexp is jsMaybeRegexp of src, cached when cache is set.
func maybeRegexp(src string, cache bool) bool {
	if !cache || len(src) > jsRegexpLiteralLen {
		return jsMaybeRegexp(src)
	}
	if v, ok := jsRegexpLiterals.Load(src); ok {
		return v.(bool)
	}
	r := jsMaybeRegexp(src)
	if jsRegexpLiteralN.Load() < jsRegexpLiteralMost {
		if _, loaded := jsRegexpLiterals.LoadOrStore(src, r); !loaded {
			jsRegexpLiteralN.Add(1)
		}
	}
	return r
}

// jsMaybeRegexp reports whether src may hold a regular expression
// literal: a / outside a comment, string or template's text that
// doesn't follow what ends an operand (a name that isn't a keyword, a
// number, a string or a ]). A ) or } may end a statement's head or
// block, so a / after one is taken as a literal too: a division may be
// taken for one, never a literal missed.
func jsMaybeRegexp(src string) bool {
	if strings.IndexByte(src, '/') < 0 {
		return false
	}
	var tmpl []int // the brace depth at each template's open ${
	braces := 0
	operand := false // the last token ended an operand
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' && src[i] != '\r' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				return false
			}
			i += j + 4
		case c == '/':
			if !operand {
				return true
			}
			operand = false
			i++
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f':
			i++
		case c >= 0x80 && jsSpaceAt(src, i) > 0:
			i += jsSpaceAt(src, i)
		case c == '"' || c == '\'':
			i = skipQuoted(src, i)
			operand = true
		case c == '`':
			var open bool
			i, open = skipTemplate(src, i+1)
			if open {
				tmpl = append(tmpl, braces)
				operand = false
			} else {
				operand = true
			}
		case c == '{':
			braces++
			operand = false
			i++
		case c == '}':
			i++
			if k := len(tmpl); k > 0 && tmpl[k-1] == braces {
				tmpl = tmpl[:k-1]
				var open bool
				i, open = skipTemplate(src, i)
				if open {
					tmpl = append(tmpl, braces)
					operand = false
				} else {
					operand = true
				}
				continue
			}
			braces--
			operand = false
		case c == ']':
			operand = true
			i++
		case c >= '0' && c <= '9' || jsIdentStart(c):
			j := identEnd(src, i)
			word := src[i:j]
			i = j
			if c >= '0' && c <= '9' {
				// A number's exponent sign, as in 1e+5.
				for i < n && (src[i] == '.' || jsIdentPart(src[i]) || (src[i] == '+' || src[i] == '-') && (src[i-1] == 'e' || src[i-1] == 'E')) {
					i++
				}
				operand = true
				continue
			}
			_, ends := jsKeyword(word)
			if strings.IndexByte(word, '\\') >= 0 {
				// A keyword may be spelled with escapes.
				ends = false
			}
			switch word {
			case "this", "super", "null", "true", "false":
				ends = true
			}
			operand = ends
		case c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			i++
			for i < n && (src[i] == '.' || jsIdentPart(src[i])) {
				i++
			}
			operand = true
		default:
			op := jsPunctuator(src[i:])
			i += len(op)
			operand = false
		}
	}
	return false
}

// jsSpaceAt is the size of the white space (not ASCII) at src[i], or 0.
func jsSpaceAt(src string, i int) int {
	if r, size := utf8.DecodeRuneInString(src[i:]); jsSpace(r) {
		return size
	}
	return 0
}
