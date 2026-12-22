package macro

import (
	"math"
	"reflect"
	"strings"
	"sync"
	"unsafe"

	"github.com/dop251/goja"
)

// jsIters is the Sandbox's count of what iterators make (#952 review
// r952h S3, S4): an array's, a Map's and a Set's iterators, and the
// next their prototypes share. They run for every for-of loop, spread
// and destructuring, so they are Go's: a script function the prelude
// wrapped them in would be a frame and a scope a call (a destructuring
// [x, y] = [i, 1] took 1.8 times as long; in Go 1.05).
//
// An iterator's unit is what each item it steps to makes past what its
// loop drops: kept in a WeakMap of the script's (units), as u, or -u
// for one whose {value, done} results a script may keep by hand, until
// its own [Symbol.iterator] is called (a for-of loop, a spread or
// Array.from, which never show them). The two iterators last made or
// stepped are kept with their units: a loop over pairs steps its own
// iterator and each pair's (a destructuring), so neither needs a lookup.
type jsIters struct {
	vm                   *goja.Runtime
	check, fits          goja.Callable // the prelude's: counted where the prelude counts
	units                goja.Value
	unitGet, unitSet     goja.Callable // the WeakMap's get and set
	small, grown, result float64
	budget               float64                      // the most one value may take
	made                 func(n float64, what string) // Meter.Made, past the prelude's count
	peak                 func(n float64, what string) // Meter.Peak
	room                 func() float64               // Meter.Room
	reserve              func(n float64)              // Meter.Reserve
	// charged is a WeakMap of the arrays whose items made counted (the
	// script's own, uncounted: a push loop's), to the bytes counted.
	charged        goja.Value
	last, prev     *goja.Object
	lastSt, prevSt *iterState
	pending        float64
	stack          []goja.StackFrame
	// args is whether the call whose spread stepBy last found (stepCall)
	// makes its items an arguments object (callArgs).
	args bool
	// callFn and bindFn are Function.prototype.call and bind, whose
	// callee is their this (makesArgs).
	callFn, bindFn *goja.Object
}

// newJSIters makes the prelude's iterator wrappers: its arguments are
// (check, fits, units, get, set, small, grown, result, charged); budget,
// made, peak, room and reserve are the Meter's.
func newJSIters(vm *goja.Runtime, call goja.FunctionCall, budget float64,
	made, peak func(float64, string), room func() float64, reserve func(float64)) goja.Value {
	fn := func(i int) goja.Callable { return fnArg(vm, call, i) }
	s := &jsIters{
		vm: vm, check: fn(0), fits: fn(1), units: call.Argument(2),
		unitGet: fn(3), unitSet: fn(4),
		small: call.Argument(5).ToFloat(), grown: call.Argument(6).ToFloat(), result: call.Argument(7).ToFloat(),
		charged: call.Argument(8),
		budget:  budget, made: made, peak: peak, room: room, reserve: reserve,
	}
	if fn, ok := vm.Get("Function").(*goja.Object); ok {
		if p, ok := fn.Get("prototype").(*goja.Object); ok {
			s.callFn, _ = p.Get("call").(*goja.Object)
			s.bindFn, _ = p.Get("bind").(*goja.Object)
		}
	}
	o := vm.NewObject()
	_ = o.Set("stepper", func(c goja.FunctionCall) goja.Value {
		return s.stepper(fnArg(vm, c, 0), c.Argument(1), c.Argument(2).ToFloat())
	})
	_ = o.Set("own", func(c goja.FunctionCall) goja.Value { return s.own(fnArg(vm, c, 0)) })
	_ = o.Set("arrayIter", func(c goja.FunctionCall) goja.Value {
		return s.arrayIter(fnArg(vm, c, 0), c.Argument(1), c.Argument(2).ToFloat(), c.Argument(3).ToBoolean())
	})
	_ = o.Set("items", func(c goja.FunctionCall) goja.Value {
		return s.items(c.Argument(0), c.Argument(1).ToFloat(), c.Argument(2).ToFloat(), c.Argument(3))
	})
	// has(a): the items a plain array has, not its holes, or its length
	// where goja's arrays can't be read (#959).
	_ = o.Set("has", func(c goja.FunctionCall) goja.Value {
		if a, ok := c.Argument(0).(*goja.Object); ok && jsKind(a) == 1 {
			if n := jsArrayHas(a); n >= 0 {
				return vm.ToValue(n)
			}
		}
		return vm.ToValue(c.Argument(1).ToFloat())
	})
	_ = o.Set("tag", func(c goja.FunctionCall) goja.Value {
		return s.tag(fnArg(vm, c, 0), fnArg(vm, c, 1), c.Argument(2).ToFloat(), c.Argument(3).ToBoolean(), c.Argument(4).ToBoolean(), c.Argument(5))
	})
	return o
}

func fnArg(vm *goja.Runtime, c goja.FunctionCall, i int) goja.Callable {
	f, ok := goja.AssertFunction(c.Argument(i))
	if !ok {
		panic(vm.NewTypeError("memory prelude: argument %d is not a function", i))
	}
	return f
}

// must returns v, or throws err in the script (a built-in's own error,
// or the Meter's).
func must(v goja.Value, err error) goja.Value {
	if err != nil {
		panic(err)
	}
	return v
}

// iterState is an iterator's count: u its unit (an item, -u while its
// results may be kept), left the items its array had when it was made,
// each what a spread keeps of each of them (0 for an array too short
// to count), and extra what each item past them makes kept (#952
// review r952i 2: an iterator made before its array grows). One that
// counts nothing (u, each and extra 0) isn't kept: a plain array's own
// iterator, which every destructuring makes, is kept by the cache only.
//
// One whose peak a step would not fit waits (#959) to learn what steps
// it (stepBy); what is the built-in that made it.
type iterState struct {
	u, left, each, extra float64
	peak, call           float64 // what a spread and a call's spread of it would hold at once (ask)
	hold, holdCall       float64 // what of each is held past what is counted (ask)
	res                  float64 // what of it the Meter holds for this step (Reserve), till its last item
	wait                 int
	what                 goja.Value
	// argsOnly is whether only a call's spread that makes an arguments
	// object asks (ask: the rest fit).
	argsOnly bool
}

func (s *jsIters) seen(o *goja.Object, st *iterState) {
	s.prev, s.prevSt, s.last, s.lastSt = s.last, s.lastSt, o, st
}

// stateOf is o's count, nil for none.
func (s *jsIters) stateOf(o *goja.Object) *iterState {
	switch o {
	case s.last:
		return s.lastSt
	case s.prev:
		st := s.prevSt
		s.seen(o, st)
		return st
	}
	var st *iterState
	if v := must(s.unitGet(s.units, o)); !goja.IsUndefined(v) {
		if _, ok := v.(*goja.Object); ok {
			st, _ = v.Export().(*iterState)
		} else {
			st = &iterState{u: v.ToFloat()}
		}
	}
	s.seen(o, st)
	return st
}

// keep puts o's count in the WeakMap: a unit alone (a Map's, a Set's or
// a typed array's iterator, the most made) as a number, which costs a
// loop over small Maps less than a Go value the script holds.
func (s *jsIters) keep(o *goja.Object, st *iterState) {
	if st.left == 0 && st.extra == 0 && st.wait == 0 && st.res == 0 {
		must(s.unitSet(s.units, o, s.vm.ToValue(st.u)))
		return
	}
	must(s.unitSet(s.units, o, s.vm.ToValue(st)))
}

// tagged keeps it's count: in the WeakMap if it counts each item (u),
// else only in the cache, which a plain array's iterator seldom leaves
// before it is done. One the cache has dropped counts each item it
// steps to (the array iterator's stepper; lost).
func (s *jsIters) tagged(it goja.Value, st *iterState, results bool) {
	o, ok := it.(*goja.Object)
	if !ok {
		return
	}
	if results {
		st.u = -st.u
	}
	if st.u != 0 || st.each != 0 {
		s.keep(o, st)
	}
	s.seen(o, st)
}

// stepper is a prototype's next: the item it steps to counts its
// iterator's unit, and an array's iterator what a spread keeps of it
// (lost: an array iterator the cache has dropped and nothing in the
// WeakMap counts, lost an item past those its array had), a batch
// (small) at a time. One of the items its array had when it was made
// is an item, done or not: one taken off since counts as garbage.
func (s *jsIters) stepper(next goja.Callable, what goja.Value, lost float64) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		r := must(next(c.This))
		o, ok := c.This.(*goja.Object)
		if !ok {
			return r
		}
		st := s.stateOf(o)
		if st == nil {
			if lost == 0 {
				return r
			}
			st = &iterState{extra: lost}
			s.lastSt = st // stateOf made o the last
		}
		if st.wait == stepPattern {
			s.stepped(st)
		}
		n := math.Abs(st.u)
		if st.left > 0 {
			st.left--
			n += st.each
			if st.left == 0 && st.res > 0 {
				st.res = 0
				s.reserve(0)
			}
		} else {
			n += st.extra
			if n == 0 {
				return r
			}
			if ro, ok := r.(*goja.Object); !ok || ro.Get("done").ToBoolean() {
				return r
			}
		}
		if n == 0 {
			return r
		}
		s.pending += n
		if s.pending >= s.small {
			n := s.pending
			s.pending = 0
			must(s.check(goja.Undefined(), s.vm.ToValue(n), what))
		}
		return r
	})
}

// own is an iterator's [Symbol.iterator]: once a loop has the iterator,
// its results are the loop's, which keeps none.
func (s *jsIters) own(self goja.Callable) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		if o, ok := c.This.(*goja.Object); ok {
			st := s.stateOf(o)
			if st != nil && st.wait == stepLater {
				s.stepped(st)
			}
			if st != nil && st.u < 0 {
				st.u = math.Max(-st.u-s.result, 0)
				if st.left == 0 && st.extra == 0 && st.wait == 0 {
					s.keep(o, st) // a number in the WeakMap, not st
				}
			}
		}
		return must(self(c.This))
	})
}

// arrayIter is an array's values, keys, entries or [Symbol.iterator]:
// each item it steps to counts what a spread of it keeps (kept,
// measured), the items past its length too (#959). A for-of loop keeps
// none of them: what it counts is garbage a rebase finds, so it fails
// no budget its array fits in, where asking first that the whole
// spread fit (640 bytes an item, its growth's garbage included) failed
// one that left less than 40 times the array's slots. A spread keeps
// them, so it fails once they are more than is left, within the eighth
// past the budget a rebase allows. One that could never fit, more than
// the budget alone ([...Array(5e7).keys()]), fails at once.
func (s *jsIters) arrayIter(orig goja.Callable, what goja.Value, kept float64, results bool) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		this := c.This
		l := s.length(this)
		if o, ok := this.(*goja.Object); ok && l >= jsSourceMin {
			s.source(o, l, what)
		}
		st := s.sized(l, kept, what)
		it := must(orig(this))
		st.extra = kept
		if results {
			st.u = s.result
		}
		if o, ok := this.(*goja.Object); ok && jsKind(o) != 1 {
			st.u += s.grown
		}
		s.tagged(it, st, results)
		return it
	})
}

// sized is the count of an iterator over l items, kept bytes each: none
// for fewer than a batch's worth (a destructuring's), else each as it
// is stepped to.
//
// A spread of them, or an Array.from, grows its array as goja's slices
// grow, by a quarter at a time, and holds the old copy while it makes
// the new: at its last growth the heap holds the items, the old copy
// and the new, about kept+16 bytes an item where it keeps kept (#959
// review r1016a M3: [...Array(3e6)] at 64 MiB peaked at 1.57 times the
// budget while the count was under it). A for-of loop over them keeps
// none, and must not fail for what a spread would hold. When that peak
// (kept+peakSlack an item) is more than the count has room for, or the
// items alone are more than the budget, what steps the iterator decides
// (stepBy): a step that keeps its items asks that the peak fit
// (Meter.Peak); a for-of loop asks nothing. Which it is is the script's
// instruction, not the live heap: the process's heap holds other
// parses' work and the host's, which must not fail this one (#959
// review r1016b M1: three parses' spreads of 26 MiB beside each other
// at 64 MiB failed one in six). A peak under a 32nd of the budget is
// left to the eighth past it a rebase allows.
func (s *jsIters) sized(l, kept float64, what goja.Value) *iterState {
	st := &iterState{left: l}
	if l*kept < s.small {
		return st
	}
	st.each = kept
	s.ask(st, l, kept, peakSlack, what)
	return st
}

// ask asks, for st, an iterator over l items that a spread would keep
// kept bytes of each (and hold slack more of at its peak), that the
// peak its step holds fit, once the step is known (stepBy; sized). A
// Map's, a Set's or a typed array's iterator (tag) asks it too: a
// spread of a Set of 500,000 numbers at 64 MiB peaked at 1.74 times
// the budget. Whether a call's spread makes an arguments object is
// known only with its step (callArgs): where all but that fit, only
// such a call's spread asks (#959 review r1016c SF: asking it of every
// spread made 10 to 15 times the collections).
func (s *jsIters) ask(st *iterState, l, kept, slack float64, what goja.Value) {
	st.peak, st.call = l*(kept+slack), l*callPeak
	st.hold, st.holdCall = l*slack, st.call
	fits := func(n float64) bool { return n < s.budget/32 || n <= s.room() }
	if l*kept <= s.budget && fits(max(st.peak, st.call)) {
		if fits(l * (callPeak + argsPeak)) {
			return
		}
		st.argsOnly = true
	}
	st.what = what
	switch by := s.stepBy(what); by {
	case stepKeeps, stepCall:
		s.asked(st, by)
	case stepLater, stepPattern:
		st.wait = by
	}
}

// asked asks the peak of st's step by. Once it fits, the Meter holds
// what the step holds past its count (Reserve) till its last item:
// what its garbage may take is what is left beside that (#959: a
// spread of 4.3 million items at 256 MiB, asked and fitting, made 535
// bytes of garbage an item through its steps, and the garbage's
// collections, spaced as for a heap whose live part stays put, let the
// heap reach 1.31 times the budget at its array's last growth).
func (s *jsIters) asked(st *iterState, by int) {
	if st.argsOnly && (by != stepCall || !s.args) {
		return
	}
	switch by {
	case stepKeeps:
		s.peak(st.peak, st.what.String())
		st.res = st.hold
	case stepCall:
		if s.args {
			st.call += st.call / callPeak * argsPeak
			st.holdCall = st.call
		}
		s.peak(st.call, st.what.String())
		st.res = st.holdCall
	default:
		return
	}
	if st.left > 0 && st.res > 0 {
		s.reserve(st.res)
	} else {
		st.res = 0
	}
}

// peakSlack is what a spread holds an item past what it keeps, at its
// array's last growth: the old copy's slot (16) and the new one's slack
// (a quarter of 16), less what the 10/11 of a measured peak a budget
// of 1.35 times it leaves room for (#959 review r1016a: a spread whose
// last growth was a quarter short of its end holds 16+20 bytes an item
// of the 1.25 times fewer it had then; 20 asks no more than such a
// spread needs, and lets one whose last growth came at its end go 36/32
// past what it asked, an eighth).
const peakSlack = 20

// tagSlack is peakSlack for a Map's or a Set's items: their values are
// made already (a typed array's are made at each step: peakSlack), and
// a spread keeps only its slots, so 1.35 times what it keeps (19 bytes
// an item of a Set of numbers) must pass (#959: 16+20 asked 1.9 times
// it), and the Map or the Set itself, 40 bytes an item or more, keeps
// what it holds past that within an eighth of the budget.
const tagSlack = 8

// callPeak is what a call's spread holds an item past its array, at
// most: goja pushes each on its stack, a slot of 16 bytes that grows by
// doubling, then copies them to the callee's arguments (#959: Math.max
// and a rest parameter peaked at 116 bytes an item over 1e6 numbers,
// the array's 32 and 84 more). A function that reads arguments makes
// that object's own items too (argsPeak).
const callPeak = 84

// argsPeak is what a call's spread holds an item past callPeak when its
// callee makes an arguments object of them (callArgs): a property of
// that object each (#959 review r1016b MF1: a spread of 559,000
// numbers into function f() { return arguments.length; } at 64 MiB,
// asking callPeak alone, passed with the heap at 1.81 times the budget,
// 217 bytes an item with the array's 16; 84+112 asks the 196 past it).
const argsPeak = 112

// What steps an iterator (stepBy): a step that keeps the items in an
// array, a call's spread, which keeps them on goja's stack, a for-of loop, which keeps none, a destructuring, whose rest
// element keeps what is left (known as it steps), a script's own call
// of values() or the like, known when its [Symbol.iterator] is called
// (own), or never, when the script steps it by hand, or a built-in that
// counts what it keeps itself.
const (
	stepKeeps = iota + 1
	stepCall
	stepLoop
	stepPattern
	stepLater
	stepOther
)

// stepBy is what steps the iterator being made or stepped now: the
// instruction the script's frame is at, or the built-in whose frame is
// on top, past the prelude's own frames (its wrappers, the Go functions
// they call and the apply and call they call them with). A spread, a
// rest element and Array.from keep what they step to in an array, which
// is what kept counts; a for-of loop keeps none; new Map, new Set,
// Object.fromEntries and the like keep less than an array would (a Map
// none of the entries' arrays) and count it in their own wrappers;
// yield* hands each on. The prelude's array wrapper (named as what's
// last part) on top is the script's own values() call or the like. A
// script frame whose instruction can't be read keeps.
func (s *jsIters) stepBy(what goja.Value) int {
	s.stack = s.vm.CaptureCallStack(8, s.stack[:0])
	for i := range s.stack {
		f := &s.stack[i]
		in, script := jsInstr(f)
		if script {
			if f.SrcName() == jsMemSrc {
				if f.FuncName() == "from" {
					return stepKeeps // the prelude's Array.from
				}
				continue
			}
			switch in {
			case "_iterateP":
				return stepLoop
			case "_iterate", "iterGetNextOrUndef":
				return stepPattern
			case "", "_pushArraySpread", "_newArrayFromIter":
				return stepKeeps
			case "_pushSpread":
				s.args = s.callArgs(f)
				return stepCall
			}
			return stepOther
		}
		switch name := f.FuncName(); {
		case name == "apply" || name == "call" || strings.HasPrefix(name, jsGoPrefix):
			continue
		case name == "from":
			return stepKeeps // a typed array's
		case name != "" && strings.HasSuffix(what.String(), "."+name):
			return stepLater
		}
		return stepOther
	}
	return stepKeeps
}

// jsMemSrc is the prelude's source name.
const jsMemSrc = "gottp-memory"

// jsGoPrefix starts the name goja gives a Go function of this module's
// (the prelude's helpers).
const jsGoPrefix = "github.com/roc-ops/gottp/"

// jsInstr is the name of the type of the instruction f, a frame of
// goja's, is at, read with reflection (goja keeps it unexported), and
// whether f is a script's frame at all: a built-in's has no program.
// A script frame whose instruction can't be read is "", which keeps.
func jsInstr(f *goja.StackFrame) (string, bool) {
	code, pc, script := jsFrameCode(f)
	if !code.IsValid() {
		return "", script
	}
	return jsInstrName(code.Index(pc)), true
}

// jsFrameCode is the code of f, a frame of goja's, and the index of the
// instruction it is at, read with reflection; the code is the zero
// Value where it can't be read, and script is whether f is a script's
// frame at all (a built-in's has no program).
func jsFrameCode(f *goja.StackFrame) (code reflect.Value, pc int, script bool) {
	v := reflect.ValueOf(f).Elem()
	prg := v.FieldByName("prg")
	if !prg.IsValid() || prg.Kind() != reflect.Pointer {
		return reflect.Value{}, 0, true
	}
	if prg.IsNil() {
		return reflect.Value{}, 0, false
	}
	code = jsCode(prg)
	at := v.FieldByName("pc")
	if !code.IsValid() || !at.IsValid() || !at.CanInt() {
		return reflect.Value{}, 0, true
	}
	pc = int(at.Int())
	if pc < 0 || pc >= code.Len() {
		return reflect.Value{}, 0, true
	}
	return code, pc, true
}

// jsCode is the instructions of prg, a pointer to a goja Program, or the
// zero Value.
func jsCode(prg reflect.Value) reflect.Value {
	if prg.Kind() != reflect.Pointer || prg.IsNil() {
		return reflect.Value{}
	}
	code := prg.Elem().FieldByName("code")
	if !code.IsValid() || code.Kind() != reflect.Slice {
		return reflect.Value{}
	}
	return code
}

// jsInstrName is the name of the type of in, one of goja's instructions
// ("" for none).
func jsInstrName(in reflect.Value) string {
	if in.Kind() != reflect.Interface || in.IsNil() {
		return ""
	}
	return in.Elem().Type().Name()
}

// callArgs reports whether the call the spread at f (a script's frame,
// at its _pushSpread) pushes its items for makes an arguments object of
// them too (argsPeak), now or later (makesArgs). goja keeps the callee
// on its stack past the marker a call's spread starts with, and the
// call that ends it is the first in f's code past its own spreads'
// calls: both are read with reflection. Where either can't be read, or
// the marker isn't found (it is goja's own symbol, not one a script
// named as it: #959 review r1016c MF-A), it does.
func (s *jsIters) callArgs(f *goja.StackFrame) bool {
	code, pc, _ := jsFrameCode(f)
	if !code.IsValid() {
		return true
	}
	kind, depth := "", 0
	for i := pc + 1; i < code.Len() && kind == ""; i++ {
		switch name := jsInstrName(code.Index(i)); {
		case name == "_startVariadic":
			depth++
		case name == "_endVariadic" || !strings.HasSuffix(name, "Variadic"):
		case depth == 0:
			kind = name
		default:
			depth--
		}
	}
	marker := jsMarker()
	stack, ok := jsVMStack(s.vm)
	if !ok || marker == nil {
		return true
	}
	at := len(stack) - 1
	for ; at >= 0 && stack[at] != marker; at-- {
	}
	switch {
	case at < 0 || kind == "" || kind == "_superCallVariadic":
		return true
	case kind == "_newVariadic": // the marker, the callee, its arguments
		return at+1 >= len(stack) || s.makesArgs(stack[at+1], nil, stack[at+2:], 0)
	}
	// A call's (or eval's): the marker, this, the callee, its arguments.
	return at+2 >= len(stack) || s.makesArgs(stack[at+2], stack[at+1], stack[at+3:], 0)
}

// jsVariadicMarker is the description of the symbol goja's stack holds
// where a call's spread starts.
const jsVariadicMarker = "[variadic marker]"

var (
	jsMarkerOnce sync.Once
	jsMarkerVal  goja.Value
)

// jsMarker is the symbol goja's stack holds where a call's spread starts
// (one value for every Runtime), found once on a Runtime of its own whose
// script makes no symbol of its own; nil where it can't be.
func jsMarker() goja.Value {
	jsMarkerOnce.Do(func() {
		vm := goja.New()
		_ = vm.Set("probe", func(goja.FunctionCall) goja.Value {
			stack, _ := jsVMStack(vm)
			for i := len(stack) - 1; i >= 0; i-- {
				if sym, ok := stack[i].(*goja.Symbol); ok && sym.String() == jsVariadicMarker {
					jsMarkerVal = sym
					break
				}
			}
			return goja.Undefined()
		})
		_, _ = vm.RunString("probe(...[0])")
	})
	return jsMarkerVal
}

// makesArgs reports whether a call of callee, with this and args (the
// items on the stack before the spread's), makes an arguments object of
// what it is given (callArgs), or a function it makes will: a script
// function whose code makes one, a bound function whose target does,
// Function.prototype.call of one, Function.prototype.bind of one (the
// bound function's call makes it of the spread's items: #959 review
// r1016c MF-A), or a callee this can't read (a Proxy; goja changed). A
// value the spread itself gives (nil: the args ran out) may be any, as
// may a bound function's this, which goja keeps where it can't be read:
// either makes one. depth counts the functions followed.
func (s *jsIters) makesArgs(callee, this goja.Value, args []goja.Value, depth int) bool {
	if callee == nil || depth > 8 {
		return true
	}
	o, ok := callee.(*goja.Object)
	if !ok {
		return false // the call throws
	}
	if o == s.callFn || o == s.bindFn {
		var next goja.Value
		if len(args) > 0 {
			next, args = args[0], args[1:]
		}
		return s.makesArgs(this, next, args, depth+1)
	}
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Kind() != reflect.Pointer || impl.IsNil() || impl.Elem().Kind() != reflect.Struct {
		return true
	}
	v := impl.Elem()
	if prg := v.FieldByName("prg"); prg.IsValid() {
		code := jsCode(prg)
		if !code.IsValid() {
			return true
		}
		for i := range code.Len() {
			if name := jsInstrName(code.Index(i)); name == "createArgsMapped" || name == "createArgsUnmapped" {
				return true
			}
		}
		return false
	}
	if w := v.FieldByName("wrapped"); w.IsValid() && w.Type() == reflect.TypeOf(o) { // a bound function
		w = reflect.NewAt(w.Type(), unsafe.Pointer(w.UnsafeAddr())).Elem()
		return s.makesArgs(w.Interface().(*goja.Object), nil, nil, depth+1)
	}
	// A built-in (a Go function) makes none; anything else may.
	return !v.FieldByName("f").IsValid()
}

// jsVMStack is the values goja's stack holds now, read with reflection
// (false where it can't be).
func jsVMStack(r *goja.Runtime) ([]goja.Value, bool) {
	vm := reflect.ValueOf(r).Elem().FieldByName("vm")
	if !vm.IsValid() || vm.Kind() != reflect.Pointer || vm.IsNil() {
		return nil, false
	}
	st, sp := vm.Elem().FieldByName("stack"), vm.Elem().FieldByName("sp")
	t := reflect.TypeOf([]goja.Value(nil))
	if !st.IsValid() || !st.Type().ConvertibleTo(t) || !sp.IsValid() || !sp.CanInt() {
		return nil, false
	}
	vs := reflect.NewAt(st.Type(), unsafe.Pointer(st.UnsafeAddr())).Elem().Convert(t).Interface().([]goja.Value)
	n := int(sp.Int())
	if n < 0 || n > len(vs) {
		return nil, false
	}
	return vs[:n], true
}

// stepped decides a waiting iterator's count when it is stepped (a
// destructuring's: its rest element keeps what is left) or its
// [Symbol.iterator] called (own: a script's own values() call, which
// a destructuring may then step).
func (s *jsIters) stepped(st *iterState) {
	by := s.stepBy(st.what)
	if by == stepPattern {
		st.wait = stepPattern // the pattern's elements before its rest
		return
	}
	st.wait = 0
	if st.each > 0 { // an array's: what is left of it
		st.peak, st.call = st.left*(st.each+peakSlack), st.left*callPeak
		st.hold, st.holdCall = st.left*peakSlack, st.call
	}
	s.asked(st, by)
}

// jsSourceMin is the least length of an array whose items source
// samples.
const jsSourceMin = 1024

// source counts what the items of o, an array a script iterates, take
// (Meter.Made), past what it counted before (charged): a script's own
// push loop or index assignments made them, and no check counted them,
// so a step that keeps more of them (new Map(pairs), a spread) went on
// past the budget with the heap already over it (#959 review r1016a M2:
// a Map of 400,000 pushed pairs at 64 MiB passed with the heap at 4.4
// times the budget). Made fails only when a collection finds the live
// heap past the budget, so an array the parse's checks counted already
// costs a collection, not a failure. Each iteration samples the whole
// array again, so items a script gave it after it was first iterated
// (a[i] = [i, i] past a for-of) count too, as what they add to what it
// counted (#959 review r1016b MF2: a Map of 200,000 such pairs passed at
// 1.8 times the budget when only the items pushed since counted).
func (s *jsIters) source(o *goja.Object, l float64, what goja.Value) {
	vs, ok := jsDense(o)
	if !ok || len(vs) < jsSourceMin {
		return
	}
	var was float64
	if v := must(s.unitGet(s.charged, o)); !goja.IsUndefined(v) {
		was = v.ToFloat()
	}
	if n := jsItemsBytes(vs); n-was >= s.small {
		s.made(n-was, what.String())
		must(s.unitSet(s.charged, o, s.vm.ToValue(n)))
	}
}

// The bytes goja takes for a value an array holds, past its 16-byte
// slot, measured on goja (#959 review r1016a M2: the live heap an item
// of arrays a push loop made): a number 16 (32.5 an item kept); a
// string 24 and its chars ("k" + i, 48.5); an array jsArrBytes and its
// items' slots and values ([i] 641, [i, i] 657, ["k" + i, i] 689);
// another object jsObjBytes and jsPropBytes a property ({i: i} 545).
const (
	jsNumBytes  = 16
	jsStrBytes  = 24
	jsArrBytes  = 590
	jsObjBytes  = 450
	jsPropBytes = 80
)

// jsItemsBytes is what the items vs take: their slots and a sample of
// them (jsSample: 64 to 256, one for each 64 items), as a share of all.
// An object the sample finds twice is one object many items hold (a
// fill's), counted once: the sample's objects count as many as its
// share of different ones.
func jsItemsBytes(vs []goja.Value) float64 {
	n := len(vs)
	if n == 0 {
		return 0
	}
	k := min(n, max(64, min(n/64, 256)))
	step := jsSample(n)
	var prim, objs float64
	var seen map[*goja.Object]struct{}
	m, u := 0, 0
	for i := range k {
		v := vs[i*step%n]
		o, ok := v.(*goja.Object)
		if !ok {
			prim += jsValueBytes(v)
			continue
		}
		m++
		if seen == nil {
			seen = make(map[*goja.Object]struct{}, k)
		}
		if _, dup := seen[o]; dup {
			continue
		}
		seen[o] = struct{}{}
		u++
		objs += jsObjectBytes(o, true)
	}
	scale := float64(n) / float64(k)
	total := 16*float64(n) + prim*scale
	if u > 0 {
		// Of the n*m/k items that are objects, as many are different as
		// the sample's share of different ones (all, when it found none
		// twice; one, when it found one object only).
		all, diff := float64(n)*float64(m)/float64(k), 1.0
		if m > 1 {
			diff = 1 + (all-1)*float64(u-1)/float64(m-1)
		}
		total += objs / float64(u) * diff
	}
	return total
}

// jsSample is the step a sample of n items takes, wrapping past the
// last (item i*step%n): the integer nearest n/φ that shares no factor
// with n. Its items fall on every residue of any period that divides n
// in turn, and spread over the array as evenly as a golden-ratio
// sequence does, so no layout repeating every few items keeps the
// sample to one kind of them (#959 review r1016c MF-B: a step of n/64,
// even for n a multiple of 128, sampled an array of alternating
// numbers and arrays at its numbers only).
func jsSample(n int) int {
	if n < 3 {
		return 1
	}
	step := int(float64(n) * 0.6180339887498949)
	for jsGCD(step, n) != 1 {
		step++
	}
	return step
}

func jsGCD(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// jsValueBytes is what v, not an object, takes past its slot.
func jsValueBytes(v goja.Value) float64 {
	if v == nil {
		return 0
	}
	if str, ok := v.(goja.String); ok {
		w := 2.0
		if reflect.ValueOf(str).Kind() == reflect.String {
			w = 1
		}
		return jsStrBytes + float64(str.Length())*w
	}
	switch v.ExportType().Kind() {
	case reflect.Int64, reflect.Float64:
		return jsNumBytes
	}
	return 0
}

// jsObjectBytes is what o takes: an array its items' slots and (deep) a
// sample of up to 16 of them (jsSample), any other object its own properties
// (none read for a Proxy, whose keys are a trap's).
func jsObjectBytes(o *goja.Object, deep bool) float64 {
	switch jsKind(o) {
	case 1:
		vs, ok := jsDense(o)
		if !ok {
			return jsArrBytes
		}
		n := jsArrBytes + 16*float64(len(vs))
		if !deep || len(vs) == 0 {
			return n
		}
		k, step := min(len(vs), 16), jsSample(len(vs))
		var items float64
		for i := range k {
			v := vs[i*step%len(vs)]
			if c, ok := v.(*goja.Object); ok {
				items += jsObjectBytes(c, false)
			} else {
				items += jsValueBytes(v)
			}
		}
		return n + items*float64(len(vs))/float64(k)
	case 2:
		return jsObjBytes
	}
	return jsObjBytes + jsPropBytes*float64(len(o.Keys()))
}

// items is a string's [Symbol.iterator] (it, an iterator its prelude
// made over l chars): each char it steps to counts kept.
func (s *jsIters) items(it goja.Value, l, kept float64, what goja.Value) goja.Value {
	st := s.sized(l, kept, what)
	if st.each != 0 {
		s.tagged(it, st, false)
	}
	return it
}

// tag is a Map's, a Set's or a typed array's iterator: unit an item,
// and a step that keeps them asks its peak (ask) over the size the
// prelude's size gives of its this. held is a Map's or a Set's: the
// values its items are, it holds already (tagSlack).
func (s *jsIters) tag(orig, size goja.Callable, unit float64, results, held bool, what goja.Value) goja.Value {
	slack := float64(peakSlack)
	if held {
		slack = tagSlack
	}
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		it := must(orig(c.This))
		st := &iterState{u: unit}
		kept := unit
		if results {
			kept -= s.result
		}
		if l := must(size(goja.Undefined(), c.This)).ToFloat(); l*kept >= s.small {
			st.left = l // its items, for the release of what it reserves
			s.ask(st, l, kept, slack, what)
		}
		s.tagged(it, st, results)
		return it
	})
}

// length is the prelude's len: v.length as an integer, 0 for none.
func (s *jsIters) length(v goja.Value) float64 {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return 0
	}
	l := v.ToObject(s.vm).Get("length")
	if l == nil {
		return 0
	}
	f := math.Trunc(l.ToFloat())
	if f != f || f < 0 {
		return 0
	}
	return f
}
