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

// JSRegexpNest is the most groups, and the most classes subtracted
// from a class (as regexp2 reads them: regexp2Exact), a regular
// expression's pattern, compiled as a JavaScript macro runs, may have
// open at once (regexpDepth): past it the compile would overflow the
// host's stack (#975). It is above what a pattern in a macro's source
// can have (JSSourceNest), plus the one group the Sandbox wraps a
// pattern in.
var JSRegexpNest = 250_000

// regexpNestError is a pattern nested past JSRegexpNest, at byte at.
func regexpNestError(at int) error {
	return &limitError{fmt.Sprintf("regular expression nested too deeply for gottp to compile, at byte %d of its pattern (gottp's limit: %d nested groups or subtracted character classes, JSRegexpNest)", at, JSRegexpNest), ErrLimit}
}

// regexpNest is the byte of the pattern s at which more than
// JSRegexpNest groups, or subtracted classes, are open at once
// (regexpDepth), or -1: none for a pattern no longer than that.
// regexp2's depth is counted with the u flag and without it, whatever
// flags s is compiled with now: a RegExp made from another with new
// flags compiles its source again under them (PR #997 round 9).
// regexp2 is handed s as goja converts it (gojaEscapeInvalidUtf16), so
// its byte is of that; the two differ only where s has unpaired
// surrogates or, with u, astral characters before it.
func regexpNest(s goja.String) int {
	if s.Length() <= JSRegexpNest {
		return -1
	}
	p := s.String()
	_, at := jsGroupDepth(p, JSRegexpNest)
	if _, a := regexp2Bound(p, JSRegexpNest); a >= 0 {
		if _, a := regexp2Exact(gojaEscapeInvalidUtf16(s), rxEitherUnicode, JSRegexpNest); a >= 0 && (at < 0 || a < at) {
			at = a
		}
	}
	return at
}

// regexpDepth is how deep the pattern p nests as the parser that nests
// it more reads it, with the u flag or without it, and the byte at
// which that first passes limit, or -1. goja reads a pattern twice,
// each time recursing in Go, past what Go's stack holds a fatal
// error: its own parser first, which recurses once per group
// (jsGroupDepth), then, for a pattern Go's regexp can't run, regexp2,
// which recurses only once per class subtracted from a class
// (regexp2Exact, PR #997 round 8). regexp2Bound, a quick bound on
// that, rules most patterns out first: one it bounds at 1 nests no
// class.
func regexpDepth(p string, limit int) (most, at int) {
	most, at = jsGroupDepth(p, limit)
	m2, at2 := regexp2Bound(p, limit)
	if m2 > 1 {
		m2, at2 = regexp2Exact(p, rxEitherUnicode, limit)
	}
	most = max(most, m2)
	if at2 >= 0 && (at < 0 || at2 < at) {
		at = at2
	}
	return most, at
}

// jsGroupDepth is the most groups the pattern p has open at once, as
// goja's own parser (parser.TransformRegExp) reads it, and the byte at
// which that first passes limit, or -1. A class runs from [ to the first
// ] not escaped ([] and [^] included), and a ( or ) in it is a
// character.
func jsGroupDepth(p string, limit int) (most, at int) {
	at = -1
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
				if depth > most {
					most = depth
					if most > limit && at < 0 {
						at = i
					}
				}
			}
		case ')':
			if !class && depth > 0 {
				depth--
			}
		}
	}
	return most, at
}

// regexp2Bound is a bound on how deep regexp2's parser recurses as it
// reads the pattern p, and the byte at which that bound first passes
// limit, or -1 (PR #997 round 7): regexp2Exact's depth is never above
// it (TestRegexp2DepthDifferential), and it is quick, so a check runs
// regexp2Exact only where it passes 1 or the limit. regexp2 recurses
// only on a [ that directly follows a - it read unescaped, so each
// class open below the outermost one was opened by a distinct "-[" in
// p; and one whose [ is followed by ], ^] or the end of p closes
// before it can open another. So no more classes are open at once than
// 1 plus the "-[" not followed by those, plus 1 if any "-[" is, and
// none more than p has [. goja's conversions of p before regexp2
// reads it (gojaEscapeInvalidUtf16, gojaRegexpToUtf16,
// gojaRegexpToUnicode) add and remove no "-[", ] or ^, so the bound
// holds for what regexp2 reads too.
func regexp2Bound(p string, limit int) (most, at int) {
	at = -1
	brackets, pairs, ends := 0, 0, 0
	for i := 0; i < len(p); i++ {
		if p[i] != '[' {
			continue
		}
		brackets++
		if i > 0 && p[i-1] == '-' {
			r := p[i+1:]
			if len(r) > 0 && r[0] == '^' {
				r = r[1:]
			}
			if len(r) == 0 || r[0] == ']' {
				ends = 1
			} else {
				pairs++
			}
		}
		if d := min(brackets, 1+pairs+ends); d > most {
			most = d
			if most > limit && at < 0 {
				at = i
			}
		}
	}
	return most, at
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

// jsTypes are the dynamic types of goja's RegExp, array and plain
// objects (an Object's self), found once.
var jsTypes struct {
	regexp, array reflect.Type
	values        []int // arrayObject.values
	// objCount is arrayObject.objCount (its items, not its holes), and
	// sparse and items sparseArrayObject and its items (#959); nil where
	// this goja's have other names.
	objCount, items []int
	sparse          reflect.Type
	rxSource        []int // regexpObject.source
	// plain is *baseObject, an ordinary object's (one JSON.parse
	// makes), or nil if goja's has another name, and propNames its own
	// properties' names (nil where it has none of that name).
	plain     reflect.Type
	propNames []int
	// ints and floats are the types of goja's numbers (jsValueBytes).
	ints, floats reflect.Type
	// arrayIter is goja's array iterator's, iterObj and iterIdx its
	// array and the index of its next item (jsIterOf); nil where it has
	// other names.
	arrayIter        reflect.Type
	iterObj, iterIdx []int
	// typed is goja's typed array's, typedLen and typedElem its length
	// and the bytes of an item (jsObjectBytes); nil where it has other
	// names.
	typed               reflect.Type
	typedLen, typedElem []int
	// prop is the type goja stores in an array's values for an index
	// that is an accessor or isn't writable (its valueProperty), and
	// propValue its value's field (jsPropValue); bigint a BigInt's
	// (jsValueBytes). nil where goja has other ones.
	prop, bigint reflect.Type
	propValue    []int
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
	jsTypes.array = dyn(arr).Type()
	jsTypes.ints, jsTypes.floats = reflect.TypeOf(vm.ToValue(1)), reflect.TypeOf(vm.ToValue(1.5))
	if it, err := vm.RunString(`[][Symbol.iterator]()`); err == nil {
		if t := dyn(it.ToObject(vm)).Type(); t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
			obj, ok1 := t.Elem().FieldByName("obj")
			idx, ok2 := t.Elem().FieldByName("nextIdx")
			if ok1 && ok2 && obj.Type == reflect.TypeOf((*goja.Object)(nil)) && idx.Type.Kind() == reflect.Int64 {
				jsTypes.arrayIter, jsTypes.iterObj, jsTypes.iterIdx = t, obj.Index, idx.Index
			}
		}
	}
	if ta, err := vm.RunString(`new Float64Array(2)`); err == nil {
		if t := dyn(ta.ToObject(vm)).Type(); t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
			n, ok1 := t.Elem().FieldByName("length")
			e, ok2 := t.Elem().FieldByName("elemSize")
			if ok1 && ok2 && n.Type.Kind() == reflect.Int && e.Type.Kind() == reflect.Int {
				jsTypes.typed, jsTypes.typedLen, jsTypes.typedElem = t, n.Index, e.Index
			}
		}
	}
	if t := dyn(vm.NewObject()).Type(); t.Kind() == reflect.Pointer && t.String() == "*goja.baseObject" {
		jsTypes.plain = t
		if f, ok := t.Elem().FieldByName("propNames"); ok && f.Type.Kind() == reflect.Slice {
			jsTypes.propNames = f.Index
		}
	}
	vf, found := jsTypes.array.Elem().FieldByName("values")
	if !found || vf.Type != reflect.TypeOf([]goja.Value(nil)) {
		return false
	}
	jsTypes.values = vf.Index
	if f, ok := jsTypes.array.Elem().FieldByName("objCount"); ok && f.Type.Kind() == reflect.Int {
		jsTypes.objCount = f.Index
	}
	if p, err := vm.RunString(`var p = [0]; Object.defineProperty(p, 0, {get() { return 0; }}); p`); err == nil {
		if vs, ok := jsDense(p.ToObject(vm)); ok && len(vs) == 1 && vs[0] != nil {
			if t := reflect.TypeOf(vs[0]); t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
				if f, ok := t.Elem().FieldByName("value"); ok && f.Type == reflect.TypeOf((*goja.Value)(nil)).Elem() {
					jsTypes.prop, jsTypes.propValue = t, f.Index
				}
			}
		}
	}
	if b, err := vm.RunString(`10n`); err == nil {
		jsTypes.bigint = reflect.TypeOf(b)
	}
	if sp, err := vm.RunString(`var s = []; s[100000000] = 1; s`); err == nil {
		if t := dyn(sp.ToObject(vm)).Type(); t != jsTypes.array && t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
			if f, ok := t.Elem().FieldByName("items"); ok && f.Type.Kind() == reflect.Slice {
				jsTypes.sparse, jsTypes.items = t, f.Index
			}
		}
	}
	sf, found := jsTypes.regexp.Elem().FieldByName("source")
	if !found || sf.Type != reflect.TypeOf((*goja.String)(nil)).Elem() {
		return false
	}
	jsTypes.rxSource = sf.Index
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

// checkPattern fails the call on a string pattern nested too deeply
// (regexpNest).
func (g *jsGuard) checkPattern(p goja.Value) {
	s, ok := p.(goja.String)
	if !ok {
		return
	}
	if at := regexpNest(s); at >= 0 {
		g.fail(regexpNestError(at))
	}
}

// checkRegExpFlags fails the call on o, one of goja's RegExps (or nil),
// made into a new RegExp with flags: goja compiles o's source again
// under them, so it is checked again (PR #997 round 9). regexpNest
// counts each reading, so a source checked as its RegExp was made
// passes again; this check stands if a RegExp is ever made some way
// the guard doesn't see. Without flags goja copies o's compiled
// pattern.
func (g *jsGuard) checkRegExpFlags(o *goja.Object, flags goja.Value) {
	if o == nil || goja.IsUndefined(flags) {
		return
	}
	if src := jsRegExpOwnSource(o); src != nil {
		g.checkPattern(src)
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
	flags := call.Argument(1)
	if !ok || isRegExp(o) {
		g.checkPattern(p)
		g.checkRegExpFlags(o, flags)
		return g.reCall(call)
	}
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
	var flags goja.Value = goja.Undefined()
	if len(args) > 1 {
		flags = args[1]
	}
	o, ok := p.(*goja.Object)
	if !ok || isRegExp(o) {
		g.checkPattern(p)
		g.checkRegExpFlags(o, flags)
		return g.reNew(args, newTarget)
	}
	// goja reads the new object's prototype first.
	var proto *goja.Object
	if newTarget != nil && newTarget != g.reCtor {
		proto, _ = newTarget.Get("prototype").(*goja.Object)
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
// instead of making one. The RegExp goja makes has no u flag (match
// and search give it none, matchAll g).
func (g *jsGuard) tooDeepString(p goja.Value, sym *goja.Symbol) bool {
	s, ok := p.(goja.String)
	if !ok {
		return false
	}
	at := regexpNest(s)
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
		if r, ok := call.Argument(1).(*goja.Object); ok {
			if _, ok := goja.AssertFunction(r); ok {
				v := orig(goja.FunctionCall{This: call.This, Arguments: []goja.Value{t}})
				return g.revive(gojaToCallable(g.vm, r), v)
			}
		}
		return orig(call)
	}
}

// jsonReviveDeepest is how deep JSON.parse's reviver walk may go: the
// text's own limit, jsonDeepest (a variable for the tests).
var jsonReviveDeepest = jsonDeepest

// goja's own operations, as its reviver walk uses them: unchanged by
// what a script does to the built-ins, and with no wrapper between the
// walk and goja (PR #997 round 6: the public API's, AssertFunction's
// vm.try a call and an Object.keys array an object, made the walk twice
// as slow as goja's).
//
//go:linkname gojaCreateDataProperty github.com/dop251/goja.createDataProperty
func gojaCreateDataProperty(o *goja.Object, p, v goja.Value)

//go:linkname gojaGet github.com/dop251/goja.(*Object).get
func gojaGet(o *goja.Object, p, receiver goja.Value) goja.Value

//go:linkname gojaDelete github.com/dop251/goja.(*Object).delete
func gojaDelete(o *goja.Object, n goja.Value, throw bool) bool

//go:linkname gojaObjectKeys github.com/dop251/goja.(*Runtime).object_keys
func gojaObjectKeys(r *goja.Runtime, call goja.FunctionCall) goja.Value

//go:linkname gojaToCallable github.com/dop251/goja.(*Runtime).toCallable
func gojaToCallable(r *goja.Runtime, v goja.Value) func(goja.FunctionCall) goja.Value

//go:linkname gojaIsArray github.com/dop251/goja.isArray
func gojaIsArray(o *goja.Object) bool

//go:linkname gojaHasProperty github.com/dop251/goja.(*Object).hasProperty
func gojaHasProperty(o *goja.Object, p goja.Value) bool

//go:linkname gojaArraySpeciesCreate github.com/dop251/goja.arraySpeciesCreate
func gojaArraySpeciesCreate(o *goja.Object, size int64) *goja.Object

//go:linkname gojaCreateDataPropertyOrThrow github.com/dop251/goja.createDataPropertyOrThrow
func gojaCreateDataPropertyOrThrow(o *goja.Object, p, v goja.Value)

// gojaPlainKeys is (*baseObject).stringKeys, called only with an
// object's self whose type is jsTypes.plain: its enumerable own string
// keys, as goja's walk reads them.
//
//go:linkname gojaPlainKeys github.com/dop251/goja.(*baseObject).stringKeys
func gojaPlainKeys(self unsafe.Pointer, all bool, keys []goja.Value) []goja.Value

// reviveKeys is o's enumerable own string keys, as Object.keys gives
// them: a plain object's read as goja's walk reads them, any other's
// by Object.keys.
func reviveKeys(vm *goja.Runtime, o *goja.Object) []goja.Value {
	if self := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem(); jsTypes.plain != nil && self.Type() == jsTypes.plain {
		return gojaPlainKeys(self.UnsafePointer(), false, nil)
	}
	return jsArrayValues(gojaObjectKeys(vm, goja.FunctionCall{Arguments: []goja.Value{o}}).(*goja.Object))
}

// reviveFrame is a value the reviver walk is in: the property name of
// holder that it was read from, and, for an object, its names (nil for
// an array, of n elements) and the next one to walk (i).
type reviveFrame struct {
	holder *goja.Object
	name   goja.Value
	value  goja.Value
	obj    *goja.Object
	keys   []goja.Value
	n, i   int64
}

// revive is JSON.parse's reviver walk of value (InternalizeJSONProperty),
// as goja's own (builtinJSON_reviveWalk) does it, in the same order, but
// on a stack of its own: goja's recursed in Go, and a reviver that puts
// a value holding itself where the walk goes next recursed until the
// process ended (PR #997 round 4). Past jsonReviveDeepest levels the
// call fails, as a text nested that deep does.
func (g *jsGuard) revive(reviver func(goja.FunctionCall) goja.Value, value goja.Value) goja.Value {
	vm := g.vm
	root := vm.NewObject()
	empty := vm.ToValue("")
	gojaCreateDataProperty(root, empty, value)
	var stack reviveStack
	indexes := reviveIndexes()
	start := func(f *reviveFrame) {
		f.value = gojaGet(f.holder, f.name, nil)
		if f.value == nil {
			f.value = goja.Undefined()
		}
		o, ok := f.value.(*goja.Object)
		if !ok {
			return
		}
		if stack.n > jsonReviveDeepest {
			g.fail(nestErrorOf("JSON values revived", jsonReviveDeepest, g.sandbox))
		}
		f.obj = o
		if gojaIsArray(o) {
			f.n = jsToLength(o.Get("length"))
			return
		}
		f.keys = reviveKeys(vm, o)
		f.n = int64(len(f.keys))
	}
	start(stack.push(root, empty))
	for {
		f := stack.top()
		if f.obj != nil && f.i < f.n {
			var name goja.Value
			switch {
			case f.keys != nil:
				name = f.keys[f.i]
			case f.i < reviveIndexNames:
				name = indexes[f.i]
			default:
				name = vm.ToValue(strconv.FormatInt(f.i, 10))
			}
			f.i++
			start(stack.push(f.obj, name))
			continue
		}
		v := reviver(goja.FunctionCall{This: f.holder, Arguments: []goja.Value{f.name, f.value}})
		if stack.n == 1 {
			return v
		}
		holder, name := f.holder, f.name
		stack.pop()
		if v == goja.Undefined() {
			gojaDelete(holder, name, false)
		} else {
			gojaCreateDataProperty(holder, name, v)
		}
	}
}

// reviveIndexNames is how many of an array's first index names ("0",
// "1", ...) the reviver walk makes once, for every walk (reviveIndexes):
// a string is a primitive, bound to no runtime, so the same one serves
// each array of every VM.
const reviveIndexNames = 1024

// reviveIndexes is the first reviveIndexNames index names, made once.
var reviveIndexes = sync.OnceValue(func() *[reviveIndexNames]goja.Value {
	var names [reviveIndexNames]goja.Value
	vm := goja.New()
	for i := range names {
		names[i] = vm.ToValue(strconv.Itoa(i))
	}
	return &names
})

// reviveChunk is how many frames each chunk of a reviveStack holds.
const reviveChunk = 1024

// reviveStack is the reviver walk's stack, in chunks: a walk a million
// levels deep doesn't copy its frames as it grows, as a slice does,
// which with the GC's write barriers took a third of the walk's time.
// Each chunk grows to reviveChunk as a slice does, so a walk of a few
// values makes a few frames, not a chunk's (PR #997 round 6).
type reviveStack struct {
	chunks [][]reviveFrame
	n      int
}

// push puts a frame for the name of holder on the stack and returns it,
// good until the next push.
func (s *reviveStack) push(holder *goja.Object, name goja.Value) *reviveFrame {
	c, i := s.n/reviveChunk, s.n%reviveChunk
	if c == len(s.chunks) {
		s.chunks = append(s.chunks, make([]reviveFrame, 0, 8))
	}
	ch := &s.chunks[c]
	if i == len(*ch) {
		if len(*ch) == cap(*ch) {
			*ch = append(make([]reviveFrame, 0, min(2*cap(*ch), reviveChunk)), *ch...)
		}
		*ch = (*ch)[:i+1]
	}
	f := &(*ch)[i]
	*f = reviveFrame{holder: holder, name: name}
	s.n++
	return f
}

// top is the frame on top of the stack.
func (s *reviveStack) top() *reviveFrame {
	i := s.n - 1
	return &s.chunks[i/reviveChunk][i%reviveChunk]
}

// pop takes the top frame off the stack, dropping what it held.
func (s *reviveStack) pop() {
	*s.top() = reviveFrame{}
	s.n--
}

// jsToLength is goja's toLength: v as an integer from 0 to 2^53-1.
func jsToLength(v goja.Value) int64 {
	if v == nil {
		return 0
	}
	i := v.ToInteger()
	if i < 0 {
		return 0
	}
	if i >= 1<<53 {
		return 1<<53 - 1
	}
	return i
}

// jsArrayValues is the elements of o, an array goja made (a slice of
// it: not to be changed).
func jsArrayValues(o *goja.Object) []goja.Value {
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	vs := impl.Elem().FieldByIndex(jsTypes.values)
	vs = reflect.NewAt(vs.Type(), unsafe.Pointer(vs.UnsafeAddr())).Elem()
	return vs.Interface().([]goja.Value)
}

// jsDense is the items of o when goja keeps them in one slice (a plain
// array that isn't sparse), and false for any other object (#959): as
// goja stores them, so a hole is nil and an accessor or a non-writable
// index goja's own record of it (jsPropValue), never to be exported.
func jsDense(o *goja.Object) ([]goja.Value, bool) {
	if jsTypes.array == nil || jsTypes.values == nil {
		return nil, false
	}
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Type() != jsTypes.array {
		return nil, false
	}
	vs := impl.Elem().FieldByIndex(jsTypes.values)
	vs = reflect.NewAt(vs.Type(), unsafe.Pointer(vs.UnsafeAddr())).Elem()
	return vs.Interface().([]goja.Value), true
}

// jsPropValue reports whether v, read from an array's values, is goja's
// own record of an index that is an accessor or isn't writable (never
// exported: its Export panics), and then the value it holds (nil for
// an accessor's, whose getter makes one at each read) (#959 review
// r1016j M-3).
func jsPropValue(v goja.Value) (goja.Value, bool) {
	if v == nil || jsTypes.prop == nil || reflect.TypeOf(v) != jsTypes.prop {
		return nil, false
	}
	f := reflect.ValueOf(v).Elem().FieldByIndex(jsTypes.propValue)
	f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	inner, _ := f.Interface().(goja.Value)
	return inner, true
}

// jsArrayHas is how many items o, an array goja made, has (not its
// holes), or -1 if this goja's arrays aren't what jsBuiltinsPatched
// found (#959): read where goja keeps it, without a step per item.
func jsArrayHas(o *goja.Object) int {
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	switch t := impl.Type(); {
	case t == jsTypes.array && jsTypes.objCount != nil:
		return int(impl.Elem().FieldByIndex(jsTypes.objCount).Int())
	case t == jsTypes.sparse && jsTypes.sparse != nil:
		return impl.Elem().FieldByIndex(jsTypes.items).Len()
	}
	return -1
}

// jsRegExpOwnSource is the source o, one of goja's RegExps, was
// compiled from: what goja compiles again when a RegExp is made from
// it with new flags, whatever its source property says.
func jsRegExpOwnSource(o *goja.Object) goja.String {
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	s := impl.Elem().FieldByIndex(jsTypes.rxSource)
	s = reflect.NewAt(s.Type(), unsafe.Pointer(s.UnsafeAddr())).Elem()
	src, _ := s.Interface().(goja.String)
	return src
}

// guardFlat is Array.prototype.flat's guard: with a depth past
// JSJoinNest (Infinity), an array that would be left nested deeper, or
// one that holds itself, fails the call, as joins nested that deep do
// (#970). Such a call, or one whose depth is an object (converted
// where goja converts it), runs as goja's flat does, step for step
// (flat): only it knows which elements it wrote, so an array a species
// put in its result, and the result's other properties, are left as
// goja leaves them (PR #997 round 6).
func (g *jsGuard) guardFlat(orig func(goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			return orig(call)
		}
		switch v := call.Arguments[0].(type) {
		case *goja.Object:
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
		}
		return g.flat(call)
	}
}

// flat is goja's Array.prototype.flat (arrayproto_flat), but a depth
// past JSJoinNest is JSJoinNest, and an array met there fails the call.
func (g *jsGuard) flat(call goja.FunctionCall) goja.Value {
	vm := g.vm
	o := call.This.ToObject(vm)
	lengthKey := vm.ToValue("length")
	l := jsToLength(gojaGet(o, lengthKey, nil))
	depth := call.Argument(0).ToInteger()
	clamped := depth > int64(JSJoinNest)
	if clamped {
		depth = int64(JSJoinNest)
	}
	a := gojaArraySpeciesCreate(o, 0)
	g.flattenInto(a, o, l, 0, depth, clamped, lengthKey)
	return a
}

// flattenInto is goja's flattenIntoArray (FlattenIntoArray, with no
// mapper), recursing at most JSJoinNest deep: when clamped, an array it
// would write at depth 0 fails the call. lengthKey is "length", made once
// per flat call.
func (g *jsGuard) flattenInto(target, source *goja.Object, sourceLen, start, depth int64, clamped bool, lengthKey goja.Value) int64 {
	vm := g.vm
	targetIndex := start
	for sourceIndex := int64(0); sourceIndex < sourceLen; sourceIndex++ {
		p := vm.ToValue(sourceIndex)
		if !gojaHasProperty(source, p.ToString()) {
			continue
		}
		element := gojaGet(source, p, source)
		if element == nil {
			element = goja.Undefined()
		}
		if eo, ok := element.(*goja.Object); ok && (depth > 0 || clamped) && gojaIsArray(eo) {
			if depth == 0 {
				g.fail(nestErrorOf("arrays flattened", JSJoinNest, g.sandbox))
			}
			targetIndex = g.flattenInto(target, eo, jsToLength(gojaGet(eo, lengthKey, nil)), targetIndex, depth-1, clamped, lengthKey)
			continue
		}
		if targetIndex >= 1<<53-1 {
			panic(vm.NewTypeError("Invalid array length"))
		}
		gojaCreateDataPropertyOrThrow(target, vm.ToValue(targetIndex), element)
		targetIndex++
	}
	return targetIndex
}

// jsRegexpLiterals caches whether a registered source may hold a
// regular expression literal (jsMaybeRegexp): sources of at most
// jsRegexpLiteralLen bytes each, up to jsRegexpLiteralBudget bytes of
// them in all, each counted with what the map keeps besides it
// (jsRegexpLiteralEntry). The cache keeps its keys for the life of the process, so
// a large source isn't kept, nor more than a few MiB (PR #997 round 4).
var (
	jsRegexpLiterals      sync.Map
	jsRegexpLiteralBytes  atomic.Int64
	jsRegexpLiteralBudget = int64(4 << 20)
	jsRegexpLiteralLen    = 64 << 10
	jsRegexpLiteralEntry  = int64(128)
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
	n := int64(len(src)) + jsRegexpLiteralEntry
	if jsRegexpLiteralBytes.Add(n) <= jsRegexpLiteralBudget {
		if _, loaded := jsRegexpLiterals.LoadOrStore(src, r); !loaded {
			return r
		}
	}
	jsRegexpLiteralBytes.Add(-n)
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
			i = jsLineEnd(src, i)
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
			at := i
			j := identEnd(src, i)
			word := src[i:j]
			i = j
			if c >= '0' && c <= '9' {
				// A number, as goja reads one: ASCII only (1\u00a0in /a/),
				// to just past a BigInt's n (1nin /a/), with an
				// exponent's sign (1e+5).
				i = at + 1
				for i < n && src[i-1] != 'n' && (src[i] == '.' || jsIdentPart(src[i]) && src[i] < 0x80 && src[i] != '\\' || (src[i] == '+' || src[i] == '-') && (src[i-1] == 'e' || src[i-1] == 'E')) {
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
			for i < n && (src[i] == '.' || jsIdentPart(src[i]) && src[i] < 0x80) {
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
