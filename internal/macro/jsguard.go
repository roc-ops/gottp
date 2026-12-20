package macro

import (
	"reflect"
	"strings"
	"sync"
	"unsafe"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

// jsGuard keeps a macro call's VM from recursing on Go's stack past
// what it holds, which is a fatal error no recover catches: it ended the
// host process, with or without the Sandbox.
//
//   - Each source goja compiles in the VM (eval, Function and the other
//     function constructors, a macro's source) is checked first for
//     nesting past JSSourceNest (#975), through a parser option: goja's
//     parser and compiler recurse a level of nesting at a time.
//   - Without the memory checks (jsMemChecks, which have their own), a
//     join of arrays inside each other (Array.prototype.join and
//     toLocaleString, and so String() and an array's toString) fails
//     past JSJoinNest, as it does with the Sandbox (#970): goja's join
//     calls itself in Go, and an array that holds itself, or two that
//     hold each other, recursed without end.
//
// Either fails the call loudly, even if the script catches the error,
// as the Sandbox's join limit does (#952): the error is thrown, so the
// script stops where it was, and the call is interrupted with it.
type jsGuard struct {
	vm      *goja.Runtime
	stops   *jsStops
	sandbox bool
	// trusted is set while the call runs its registered sources, which
	// were checked as they were registered (validateJS).
	trusted bool
	depth   int   // the joins running, one inside another
	pending error // the limit hit
}

// newJSGuard sets up g on vm; stops are the call's memory checks, nil
// when it has none (and then the joins are guarded here).
func newJSGuard(vm *goja.Runtime, stops *jsStops, sandbox bool) (*jsGuard, error) {
	g := &jsGuard{vm: vm, stops: stops, sandbox: sandbox}
	vm.SetParserOptions(jsParseHook(g.checkSource))
	if stops == nil {
		if err := g.guardJoins(); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// err is the limit the call hit; nil for a nil g.
func (g *jsGuard) err() error {
	if g == nil {
		return nil
	}
	return g.pending
}

// run runs a registered source, checked as it was registered.
func (g *jsGuard) run(source string) (goja.Value, error) {
	g.trusted = true
	defer func() { g.trusted = false }()
	return g.vm.RunString(source)
}

// fail stops the call on err: it interrupts the VM (through the memory
// checks' stop, when there are any, which the joins running pass on)
// and throws err where the script is, so it goes no further.
func (g *jsGuard) fail(err error) {
	if g.pending == nil {
		g.pending = err
	}
	g.stops.interrupt(g.vm, g.pending)
	panic(g.vm.NewGoError(g.pending))
}

// checkSource is the parser hook: a source goja is about to compile.
func (g *jsGuard) checkSource(src string) {
	if g.trusted {
		return
	}
	if at := jsSourceNest(src); at >= 0 {
		g.fail(sourceNestError(at))
	}
}

// CheckJSSource reports a JavaScript macro block that gottp refuses
// before goja compiles it: source nested deeper than JSSourceNest,
// which would overflow the host's stack. The compiler fails the
// template with it, as it does for a Starlark block gottp refuses. It
// is one O(n) scan, and none for a block shorter than JSSourceNest/2
// bytes.
func CheckJSSource(source string) error {
	return checkSources(source)
}

// checkSources checks registered sources before they run (validateJS).
func checkSources(sources ...string) error {
	for _, s := range sources {
		if at := jsSourceNest(s); at >= 0 {
			return sourceNestError(at)
		}
	}
	return nil
}

// guardJoins makes Array.prototype.join and toLocaleString count the
// joins running inside each other: past JSJoinNest the call fails
// (fail), with the error the Sandbox's joins give (#970). The original
// runs as it did, Go calling Go: it costs no call depth (MaxDepth). It
// swaps the Go function in goja's own function objects; where it can't
// (jsNativeFuncLayout), it puts wrappers with their names and lengths in
// their place.
func (g *jsGuard) guardJoins() error {
	// An array's prototype: the Array constructor, which goja makes when
	// it is first read, needn't be made.
	proto := g.vm.NewArray().Prototype()
	if proto == nil {
		return nil
	}
	l := jsNativeFuncLayout()
	for _, m := range []struct {
		name   string
		length int
	}{{"join", 1}, {"toLocaleString", 0}} {
		fn, ok := proto.Get(m.name).(*goja.Object)
		if !ok {
			continue
		}
		orig, ok := fn.Export().(func(goja.FunctionCall) goja.Value)
		if !ok {
			continue
		}
		guarded := func(call goja.FunctionCall) goja.Value {
			if g.depth >= JSJoinNest {
				g.fail(nestError(JSJoinNest, g.sandbox))
			}
			g.depth++
			defer func() { g.depth-- }()
			return orig(call)
		}
		// goja's own function object, with its Go function swapped: the
		// same object, name, length and attributes, and no allocation
		// but the closure, so a call without the Sandbox costs what it
		// did (#970).
		if f, ok := l.funcOf(fn); ok {
			f.Set(reflect.ValueOf(guarded))
			continue
		}
		w := g.vm.ToValue(guarded).(*goja.Object)
		for _, p := range []struct {
			k string
			v goja.Value
		}{{"name", g.vm.ToValue(m.name)}, {"length", g.vm.ToValue(m.length)}} {
			if err := w.DefineDataProperty(p.k, p.v, goja.FLAG_FALSE, goja.FLAG_TRUE, goja.FLAG_FALSE); err != nil {
				return err
			}
		}
		if err := proto.DefineDataProperty(m.name, w, goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE); err != nil {
			return err
		}
	}
	return nil
}

// nativeFuncLayout is where goja keeps a native function object's Go
// function: the goja.Object field of its implementation (self), the
// implementation's type and the function's field in it.
type nativeFuncLayout struct {
	self  int
	impl  reflect.Type
	f     []int
	found bool
}

// funcOf is fn's Go function, settable, when fn is a native function
// of the layout found.
func (l nativeFuncLayout) funcOf(fn *goja.Object) (reflect.Value, bool) {
	if !l.found {
		return reflect.Value{}, false
	}
	impl := reflect.ValueOf(fn).Elem().Field(l.self).Elem()
	if !impl.IsValid() || impl.Type() != l.impl || impl.IsNil() {
		return reflect.Value{}, false
	}
	f := impl.Elem().FieldByIndex(l.f)
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem(), true
}

// jsNativeFuncLayout finds the native function layout once, in a VM of
// its own, and checks it: a swapped Array.prototype.join is the one a
// call of join, String of an array and Export reach. Where this goja's
// layout isn't that, the guard wraps the functions instead (guardJoins).
var jsNativeFuncLayout = sync.OnceValue(func() (l nativeFuncLayout) {
	defer func() {
		if recover() != nil {
			l = nativeFuncLayout{}
		}
	}()
	f, ok := reflect.TypeOf(goja.Object{}).FieldByName("self")
	if !ok {
		return
	}
	vm := goja.New()
	join, ok := vm.Get("Array").ToObject(vm).Get("prototype").ToObject(vm).Get("join").(*goja.Object)
	if !ok {
		return
	}
	impl := reflect.ValueOf(join).Elem().Field(f.Index[0]).Elem()
	if impl.Kind() != reflect.Pointer || impl.Type().Elem().Kind() != reflect.Struct {
		return
	}
	ff, ok := impl.Type().Elem().FieldByName("f")
	if !ok || ff.Type != reflect.TypeOf((func(goja.FunctionCall) goja.Value)(nil)) {
		return
	}
	try := nativeFuncLayout{self: f.Index[0], impl: impl.Type(), f: ff.Index, found: true}
	fv, ok := try.funcOf(join)
	if !ok {
		return
	}
	fv.Set(reflect.ValueOf(func(goja.FunctionCall) goja.Value { return vm.ToValue("swapped") }))
	v, err := vm.RunString(`[1].join() + String([2]) + [3].toString()`)
	if err != nil || v.String() != "swappedswappedswapped" {
		return
	}
	if e, ok := join.Export().(func(goja.FunctionCall) goja.Value); !ok || e(goja.FunctionCall{}).String() != "swapped" {
		return
	}
	return try
})

// jsParseHook is a goja parser option that hands check each source the
// VM is about to parse, before it parses it. goja has no hook for it:
// an option is a function of the parser's options, which are a field of
// the parser, whose first field is the source; where the options are
// in it is found once (jsParserLayout). Where this goja's layout isn't
// the one known, check isn't called, and a source isn't checked.
func jsParseHook(check func(src string)) parser.Option {
	return hookOption(parser.WithDisableSourceMaps, func(opts unsafe.Pointer) {
		l := jsParserLayout()
		if !l.found {
			return
		}
		if src, ok := parserSource(opts, l.off); ok {
			check(src)
		}
	})
}

// hookOption is an option of like's type (parser.Option, whose
// argument's type isn't exported) that calls f with its argument, the
// parser's options. like is only its type: it isn't called.
func hookOption[P any](like func(P), f func(unsafe.Pointer)) func(P) {
	_ = like
	return func(p P) { f(*(*unsafe.Pointer)(unsafe.Pointer(&p))) }
}

// parserSource is the parser's source, off bytes before its options:
// the string the parser's first two fields (str, length) hold, when
// they agree.
func parserSource(opts unsafe.Pointer, off uintptr) (string, bool) {
	p := unsafe.Add(opts, -int(off))
	src := *(*string)(p)
	if *(*int)(unsafe.Add(p, unsafe.Sizeof(src))) != len(src) {
		return "", false
	}
	return src, true
}

// jsParserLayout is how far before goja's parser options (_parser.opts)
// its source is (_parser.str, its first field, followed by its length),
// found once by parsing known sources: found is false when this goja's
// parser doesn't hold them so.
var jsParserLayout = sync.OnceValue(func() (l struct {
	off   uintptr
	found bool
}) {
	defer func() {
		if recover() != nil {
			l.found = false
		}
	}()
	word := unsafe.Sizeof(uintptr(0))
	find := func(known string) (uintptr, bool) {
		var off uintptr
		opt := hookOption(parser.WithDisableSourceMaps, func(opts unsafe.Pointer) {
			// The fields before the options are a few hundred bytes:
			// the source is the first, so the search stops at it, inside
			// the parser.
			for o := word; o <= 1024 && off == 0; o += word {
				p := unsafe.Add(opts, -int(o))
				// str's length, then length: both len(known), an odd size
				// nothing else in the parser has.
				if *(*int)(unsafe.Add(p, word)) != len(known) || *(*int)(unsafe.Add(p, 2*word)) != len(known) {
					continue
				}
				if *(*string)(p) == known {
					off = o
				}
			}
		})
		if _, err := goja.Parse("", known, parser.Option(opt)); err != nil {
			return 0, false
		}
		return off, off != 0
	}
	a, ok1 := find(strings.Repeat("/* gottp */ ", 341) + "0")
	b, ok2 := find("1;" + strings.Repeat(" ", 2999))
	l.off, l.found = a, ok1 && ok2 && a == b
	return
})
