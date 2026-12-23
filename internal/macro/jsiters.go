package macro

import (
	"math"
	"reflect"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"unsafe"
	"weak"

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
	hold                 func(n float64) int64        // Meter.Hold
	unhold               func(n float64, gen int64)   // Meter.Unhold
	// holds are what the Meter holds for the calls whose spreads are
	// done and whose callees run (Hold), outermost first.
	holds []jsHold
	// call is the call whose spread stepBy last found (callArgs).
	call jsHold
	// charged is a WeakMap of the arrays whose items made counted (the
	// script's own, uncounted: a push loop's), to the bytes counted.
	charged goja.Value
	// walks are the arrays source last counted, each with its length
	// and the heap's allocations then (jsWalk).
	walks          map[weak.Pointer[goja.Object]]jsWalk
	allocs         []metrics.Sample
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
	// growers are Array.prototype's push, unshift and splice once the
	// prelude has wrapped them (grows), read at the first call's spread.
	growers []goja.Value
	// push and unshift are Array.prototype's, read at the start, and
	// bound the this each bound function made of one of the growers
	// was given (Function.prototype.bind: goja keeps it where it can't
	// be read), till the function is gone (growTarget).
	push, unshift *goja.Object
	bound         map[weak.Pointer[goja.Object]]weak.Pointer[goja.Object]
}

// newJSIters makes the prelude's iterator wrappers: its arguments are
// (check, fits, units, get, set, small, grown, result, charged); budget,
// made, peak, room, reserve, hold and unhold are the Meter's.
func newJSIters(vm *goja.Runtime, call goja.FunctionCall, budget float64,
	made, peak func(float64, string), room func() float64, reserve func(float64),
	hold func(float64) int64, unhold func(float64, int64)) goja.Value {
	fn := func(i int) goja.Callable { return fnArg(vm, call, i) }
	s := &jsIters{
		vm: vm, check: fn(0), fits: fn(1), units: call.Argument(2),
		unitGet: fn(3), unitSet: fn(4),
		small: call.Argument(5).ToFloat(), grown: call.Argument(6).ToFloat(), result: call.Argument(7).ToFloat(),
		charged: call.Argument(8),
		budget:  budget, made: made, peak: peak, room: room, reserve: reserve,
		hold: hold, unhold: unhold,
		walks: map[weak.Pointer[goja.Object]]jsWalk{}, allocs: []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}},
	}
	if fn, ok := vm.Get("Function").(*goja.Object); ok {
		if p, ok := fn.Get("prototype").(*goja.Object); ok {
			s.callFn, _ = p.Get("call").(*goja.Object)
			s.bindFn, _ = p.Get("bind").(*goja.Object)
		}
	}
	if a, ok := vm.Get("Array").(*goja.Object); ok {
		if p, ok := a.Get("prototype").(*goja.Object); ok {
			s.push, _ = p.Get("push").(*goja.Object)
			s.unshift, _ = p.Get("unshift").(*goja.Object)
		}
	}
	s.recordBinds()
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
	below                float64 // what of call a copy of goja's stack below its items holds (stackCopies)
	grow                 float64 // what a call's spread of it holds past call in the array its callee grows (grows)
	wait                 int
	what                 goja.Value
	// argsOnly is whether only a call's spread that makes an arguments
	// object asks (ask: the rest fit).
	argsOnly bool
	// src is the array a destructuring's iterator steps, whose items are
	// counted (source) once its rest element steps it (stepped).
	src *goja.Object
	// held is what the Meter holds for the call a call's spread of it
	// makes, from its last item till the callee returns (jsHold).
	held jsHold
}

// jsHold is a call's while its callee runs: the stack's marker at at,
// the callee at callee (callArgs), what the Meter holds for it (n,
// Meter.Hold) and the count's generation then. top is the stack's
// length past the spread's items: a later spread of the same call finds
// the stack at least that long. grow is what the array the callee grows
// with the items holds past them at its growth (grows). prior is what
// the same call's earlier spreads held (callArgs), and more whether a
// later spread of it follows this one.
type jsHold struct {
	at, calleeAt, top int
	callee            goja.Value
	n, grow, prior    float64
	len               float64 // the length of the array the callee grows (grows)
	items             float64 // the items of this spread and the call's earlier ones
	native, more      bool
	gen               int64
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
	if st.u != 0 || st.each != 0 || st.wait != 0 {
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
			st = s.lostAt(o, lost, what)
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
			if st.left == 0 && st.held.n > 0 {
				h := st.held
				st.held.n = 0
				h.gen = s.hold(h.n)
				s.holds = append(s.holds, h)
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

// lostAt is the count of o, an array iterator stepped first that none
// of the prelude's made (the one an arguments object's own
// [Symbol.iterator] makes, goja's own values) or one the cache has
// dropped: lost an item past those its array had, and at its first step
// sized as arrayIter sizes one (#959 review r1016d MUST-1: a callee's
// f(...arguments) asked nothing, and three calls deep passed at 2.85
// times the budget).
func (s *jsIters) lostAt(o *goja.Object, lost float64, what goja.Value) *iterState {
	arr, idx, ok := jsIterOf(o)
	if !ok || idx != 1 || arr == nil {
		return &iterState{extra: lost}
	}
	l := s.length(arr)
	st := s.sized(l, lost, what)
	st.left++ // the step this is, which it counts
	st.extra = lost
	s.tagged(o, st, false)
	return st
}

// jsIterOf is the array o, one of goja's array iterators, steps and the
// index of its next item; false for any other object.
func jsIterOf(o *goja.Object) (*goja.Object, int64, bool) {
	if jsTypes.arrayIter == nil {
		return nil, 0, false
	}
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Type() != jsTypes.arrayIter {
		return nil, 0, false
	}
	v := impl.Elem()
	obj := v.FieldByIndex(jsTypes.iterObj)
	obj = reflect.NewAt(obj.Type(), unsafe.Pointer(obj.UnsafeAddr())).Elem()
	arr, _ := obj.Interface().(*goja.Object)
	return arr, v.FieldByIndex(jsTypes.iterIdx).Int(), true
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
// the budget alone ([...Array(5e7).keys()]), fails at once. Its array's
// items are counted (source) when it is made, or, for a destructuring,
// which steps a few of them, once its rest element steps it: counting
// each of a large array's items for every [x, y] = a in a loop would
// cost the loop that many steps.
func (s *jsIters) arrayIter(orig goja.Callable, what goja.Value, kept float64, results bool) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		this := c.This
		l := s.length(this)
		var src *goja.Object
		if o, ok := this.(*goja.Object); ok && l >= jsSourceMin {
			if s.stepBy(what) == stepPattern {
				src = o
			} else {
				s.source(o, l, what)
			}
		}
		st := s.sized(l, kept, what)
		if src != nil {
			st.src, st.what, st.wait = src, what, stepPattern
		}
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
	st.below = s.stackCopies(l)
	st.peak, st.call = l*(kept+slack), l*callPeak+st.below
	st.hold, st.holdCall = l*slack, st.call
	by := 0
	if l*(callHold+argsPeak) >= s.budget/32 {
		if by = s.stepBy(what); by == stepCall {
			s.callHeld(st, l)
		}
	}
	s.unheld()
	fits := func(n float64) bool { return n < s.budget/32 || n <= s.room() }
	if l*kept <= s.budget && fits(max(st.peak, st.call+st.grow)) {
		if fits(l*(callPeak+argsPeak) + st.below + st.grow) {
			return
		}
		st.argsOnly = true
	}
	st.what = what
	if by == 0 {
		by = s.stepBy(what)
	}
	switch by {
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
			st.call += (st.call - st.below) / callPeak * argsPeak
			st.holdCall = st.call
		}
		s.peak(st.call+st.grow, st.what.String())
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

// callHeld has st, an iterator over l items a call's spread steps
// (stepBy found the call: s.call), hold for the call from its last item
// till its callee returns what goja's stack and the callee hold of them
// (callHold an item, and argsPeak for an arguments object), which a
// spread the callee makes (f(...arguments)) holds its own peak beside:
// asked against a Room that left them out, three calls deep spread
// passed at 2.85 times the budget (#959 review r1016d MUST-1). A
// built-in's call (Math.max) returns before any spread of the script's
// can run: it holds only till a later spread of the same call, which
// asks what the earlier ones hold beside its own (#959 review r1016g
// M2: ten spreads into push, each asked as the call's only one, passed
// at 2.04 times the budget). The array a grower grows (grows) holds
// the earlier spreads' share of its growth too.
func (s *jsIters) callHeld(st *iterState, l float64) {
	if s.call.grow > 0 {
		past := s.call.len / 4 // the call's items past it leave growth copies
		s.call.grow += l*peakSlack + (max(s.call.items+l-past, 0)-max(s.call.items-past, 0))*growCopies
		st.each += roomSlack
	}
	st.grow = s.call.grow + s.call.prior
	if s.call.native && !s.call.more {
		s.call.prior = 0
		return
	}
	st.held = s.call
	st.held.top = s.call.at + int(l)
	st.held.items = s.call.items + l
	st.held.n = s.call.prior + l*callHold
	if s.args {
		st.held.n += l * argsPeak
	}
	if s.call.more && s.call.len > 0 {
		st.held.n += l * peakSlack // its items in the array's new copy
	}
	s.call.prior = 0
}

// unheld lets go of what the Meter holds for calls whose callees have
// returned: goja's stack no longer has the call's marker and callee
// where they were.
func (s *jsIters) unheld() {
	if len(s.holds) == 0 {
		return
	}
	stack, _ := jsVMStack(s.vm)
	marker := jsMarker()
	for len(s.holds) > 0 {
		h := s.holds[len(s.holds)-1]
		// A script callee's call swaps it with its this (goja's vmCall),
		// so it sits one slot down while it runs.
		if h.calleeAt < len(stack) && stack[h.at] == marker &&
			(stack[h.calleeAt] == h.callee || stack[h.calleeAt-1] == h.callee) {
			return // its callee runs, and the calls it is in
		}
		s.unhold(h.n, h.gen)
		s.holds = s.holds[:len(s.holds)-1]
	}
}

// stackCopies is what goja's stack holds past its items while a call's
// spread of l items grows it, for the items already on it: each growth
// copies them, a slot an item, and the copy it leaves is garbage (old)
// beside the new (#959 review r1016e M2: a rest parameter forwarded
// twice, asked its own items' callPeak alone, passed at 1.19 times the
// budget, its first two calls' items copied at its spread). None when
// the stack has room for l more.
func (s *jsIters) stackCopies(l float64) float64 {
	stack, ok := jsVMStack(s.vm)
	if !ok || float64(len(stack))+l < float64(cap(stack)) {
		return 0
	}
	return float64(len(stack)) * stackCopy
}

// stackCopy is what a copy of goja's stack holds an item already on it
// when a call's spread grows it: the old copy's slot and the new one's.
const stackCopy = 32

// callHold is what a call's spread holds an item while its callee runs,
// past an arguments object: its slot on goja's stack and a rest
// parameter's (#959 review r1016d: 16 and 32 bytes an item live in the
// callee; an arguments object 141 with its slot).
const callHold = 32

// peakSlack is what a spread holds an item past what it keeps, at its
// array's last growth: the old copy's slot (16) and the new one's slack
// (a quarter of 16), less what the 10/11 of a measured peak a budget
// of 1.35 times it leaves room for (#959 review r1016a: a spread whose
// last growth was a quarter short of its end holds 16+20 bytes an item
// of the 1.25 times fewer it had then; 20 asks no more than such a
// spread needs, and lets one whose last growth came at its end go 36/32
// past what it asked, an eighth).
const peakSlack = 20

// roomSlack is what an array push, unshift or splice grows keeps an
// item past its value once grown: the room goja's growth leaves (a
// quarter of a value at most), live while the array is, which a count
// of its items alone leaves for garbage (#959 review r1016g M1).
const roomSlack = 4

// growCopies is what each item a call gives an array past a quarter of
// its length leaves by the end of the call, beside peakSlack: the copies
// its growths, a quarter at a time, left behind (16 bytes a slot, four
// copies), garbage no check between them measures. Counted over the
// call's spreads together (#959 review r1016g M1: sixteen fresh arrays
// a push each filled, asked the last growth alone, passed at 1.24 times
// the budget; four spreads pushed four times, each counted alone, at
// 1.30 times it).
const growCopies = 64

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
	old := s.call
	s.call = jsHold{}
	code, pc, _ := jsFrameCode(f)
	if !code.IsValid() {
		return true
	}
	kind, depth, more := "", 0, false
	for i := pc + 1; i < code.Len() && kind == ""; i++ {
		switch name := jsInstrName(code.Index(i)); {
		case name == "_startVariadic":
			depth++
		case name == "_pushSpread" && depth == 0:
			more = true // a later spread of the same call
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
	if at < 0 {
		return true
	}
	// A call that starts where another's marker was is past that one's
	// return (unheld), but a later spread of the same call finds its
	// marker, its callee and its earlier spreads' items still on the
	// stack, which the holds of those spreads stay for (#959 review
	// r1016f M2: f(...a, ...a, ...a), each spread asked as the call's
	// only one, passed at 1.64 times the budget).
	// The later spread asks and holds what the earlier ones held, in its
	// own Peak: a rebase that Peak makes counts from the live heap, which
	// a hold left out, and the arguments object of them all is made only
	// once the last is done.
	prior, items := 0.0, 0.0
	for len(s.holds) > 0 {
		h := s.holds[len(s.holds)-1]
		if h.at < at {
			break
		}
		s.unhold(h.n, h.gen)
		s.holds = s.holds[:len(s.holds)-1]
		if h.at == at && len(stack) >= h.top && h.calleeAt < len(stack) && stack[h.calleeAt] == h.callee {
			prior, items = h.n, h.items
			break
		}
	}
	callee := at + 2 // a call's (or eval's): the marker, this, the callee, its arguments
	if kind == "_newVariadic" {
		callee = at + 1 // the marker, the callee, its arguments
	}
	if callee < len(stack) {
		if prior == 0 && old.prior > 0 && old.at == at && old.calleeAt == callee && old.callee == stack[callee] {
			prior, items = old.prior, old.items // popped by this spread's first look (arrayIter's source)
		}
		s.call = jsHold{at: at, calleeAt: callee, callee: stack[callee], native: jsNative(stack[callee], s), prior: prior, items: items, more: more}
		if kind != "_newVariadic" {
			s.call.grow, s.call.len = s.grows(s.growTarget(stack[callee], stack[at+1], stack[min(at+3, len(stack)):]))
		}
	}
	switch {
	case kind == "" || kind == "_superCallVariadic":
		return true
	case kind == "_newVariadic":
		return at+1 >= len(stack) || s.makesArgs(stack[at+1], nil, stack[at+2:], 0)
	}
	return at+2 >= len(stack) || s.makesArgs(stack[at+2], stack[at+1], stack[at+3:], 0)
}

// grows is what an array this, which callee (push, unshift or splice)
// grows with a call's spread, holds past the items at its growth, but
// for the spread's own items' share (callHeld): goja grows it a copy at
// a time, by a quarter, and the old copy is garbage beside the new
// (peakSlack an item it has). 0 for any other call. The items it keeps
// are counted as the spread steps them (#959 review r1016f M1: sixteen
// chunks of a spread pushed onto one array, asked the call's own peak
// alone, passed at 1.99 times the budget).
func (s *jsIters) grows(callee, this goja.Value) (float64, float64) {
	if s.growers == nil {
		s.growers = []goja.Value{}
		if a, ok := s.vm.Get("Array").(*goja.Object); ok {
			if p, ok := a.Get("prototype").(*goja.Object); ok {
				for _, name := range []string{"push", "unshift", "splice"} {
					if f, ok := p.Get(name).(*goja.Object); ok {
						s.growers = append(s.growers, f)
					}
				}
			}
		}
	}
	o, ok := this.(*goja.Object)
	if !ok || !slices.Contains(s.growers, callee) {
		return 0, 0
	}
	n := s.length(o)
	return max(n, 1) * peakSlack, n
}

// growTarget is the function a call of callee with this and args (the
// values on the stack before the spread's) runs, and the this it runs
// with, through Function.prototype.call and bound functions (#959
// review r1016g M1: push reached as p.call(a, ...b) or a bound push,
// asked as some other call, passed at 2 times the budget). A bound
// function's this is the one Function.prototype.bind was given
// (recordBinds); where it can't be known, nor can the this (nil).
func (s *jsIters) growTarget(callee, this goja.Value, args []goja.Value) (goja.Value, goja.Value) {
	for range 8 {
		o, ok := callee.(*goja.Object)
		if !ok {
			break
		}
		if o == s.callFn {
			if len(args) == 0 {
				return this, nil
			}
			callee, this, args = this, args[0], args[1:]
			continue
		}
		w := jsBoundTarget(o)
		if w == nil {
			break
		}
		this = nil
		if t, ok := s.bound[weak.Make(o)]; ok {
			if v := t.Value(); v != nil {
				this = v
			}
		}
		callee = w
	}
	return callee, this
}

// jsBoundTarget is the function o, a bound function, calls, read with
// reflection; nil for any other o.
func jsBoundTarget(o *goja.Object) *goja.Object {
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Kind() != reflect.Pointer || impl.IsNil() || impl.Elem().Kind() != reflect.Struct {
		return nil
	}
	w := impl.Elem().FieldByName("wrapped")
	if !w.IsValid() || w.Type() != reflect.TypeOf(o) {
		return nil
	}
	t, _ := reflect.NewAt(w.Type(), unsafe.Pointer(w.UnsafeAddr())).Elem().Interface().(*goja.Object)
	return t
}

// recordBinds has Function.prototype.bind record, for each bound
// function it makes of push, unshift or splice (growTarget), the this
// it is given, which goja keeps where it can't be read.
func (s *jsIters) recordBinds() {
	if s.bindFn == nil {
		return
	}
	f, ok := jsNativeFuncLayout().funcOf(s.bindFn)
	if !ok || f.IsNil() {
		return
	}
	orig, ok := f.Interface().(func(goja.FunctionCall) goja.Value)
	if !ok {
		return
	}
	f.Set(reflect.ValueOf(func(c goja.FunctionCall) goja.Value {
		r := orig(c)
		fn, ok := c.This.(*goja.Object)
		this, ok2 := c.Argument(0).(*goja.Object)
		b, ok3 := r.(*goja.Object)
		if !ok || !ok2 || !ok3 || !s.grower(fn) {
			return r
		}
		if s.bound == nil {
			s.bound = map[weak.Pointer[goja.Object]]weak.Pointer[goja.Object]{}
		}
		if len(s.bound) >= jsWalksMax {
			for k := range s.bound {
				if k.Value() == nil {
					delete(s.bound, k)
				}
			}
		}
		s.bound[weak.Make(b)] = weak.Make(this)
		return r
	}))
}

// grower reports whether fn is Array.prototype's push, unshift or
// splice (the prelude's, once it has wrapped it).
func (s *jsIters) grower(fn *goja.Object) bool {
	if fn == s.push || fn == s.unshift {
		return fn != nil
	}
	if s.growers != nil {
		return slices.Contains(s.growers, goja.Value(fn))
	}
	if a, ok := s.vm.Get("Array").(*goja.Object); ok {
		if p, ok := a.Get("prototype").(*goja.Object); ok {
			return p.Get("splice") == goja.Value(fn)
		}
	}
	return false
}

// jsNative reports whether v is a built-in (a Go function) a call of
// which runs no script: not Function.prototype.call or bind, nor a
// bound function, nor one this can't read.
func jsNative(v goja.Value, s *jsIters) bool {
	o, ok := v.(*goja.Object)
	if !ok || o == s.callFn || o == s.bindFn {
		return false
	}
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	if impl.Kind() != reflect.Pointer || impl.IsNil() || impl.Elem().Kind() != reflect.Struct {
		return false
	}
	v2 := impl.Elem()
	return v2.FieldByName("f").IsValid() && !v2.FieldByName("prg").IsValid() && !v2.FieldByName("wrapped").IsValid()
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
	if st.src != nil {
		s.source(st.src, s.length(st.src), st.what)
		st.src = nil
	}
	if st.each > 0 { // an array's: what is left of it
		st.below = s.stackCopies(st.left)
		st.peak, st.call = st.left*(st.each+peakSlack), st.left*callPeak+st.below
		st.hold, st.holdCall = st.left*peakSlack, st.call
	}
	if by == stepCall {
		s.callHeld(st, st.left)
		s.unheld()
	}
	s.asked(st, by)
}

// jsSourceMin is the least length of an array whose items source
// counts.
const jsSourceMin = 1024

// source counts what the items of o, an array a script iterates, take
// (Meter.Made), past what it counted before (charged): a script's own
// push loop or index assignments made them, and no check counted them,
// so a step that keeps more of them (new Map(pairs), a spread) went on
// past the budget with the heap already over it (#959 review r1016a M2:
// a Map of 400,000 pushed pairs at 64 MiB passed with the heap at 4.4
// times the budget). Made fails only when a collection finds the live
// heap past the budget, so an array the parse's checks counted already
// costs a collection, not a failure. Each iteration counts the whole
// array again (jsItemsBytes), so items a script gave it after it was first iterated
// (a[i] = [i, i] past a for-of) count too, as what they add to what it
// counted (#959 review r1016b MF2: a Map of 200,000 such pairs passed at
// 1.8 times the budget when only the items pushed since counted). The
// count stops past twice the budget, which has the Meter measure.
//
// What a script gives an array's items, the heap allocates, unless it
// is a value made before. So an array of the same length is counted
// again only once the heap has allocated, since its last count, the
// larger of small and a sixteenth of that count (fresh): a loop over
// it that starts over walked all its items at each start (#959 review
// r1016e S1: 100 loops over 100,000 rows of 24 took 1.30 seconds, 0.43
// before the count). What it may have missed in between, the garbage
// measures have counted as allocated (Meter.Garbage).
func (s *jsIters) source(o *goja.Object, l float64, what goja.Value) {
	vs, ok := jsDense(o)
	if !ok || len(vs) < jsSourceMin {
		return
	}
	key := weak.Make(o)
	metrics.Read(s.allocs)
	at := s.allocs[0].Value.Uint64()
	if w, ok := s.walks[key]; ok && w.fresh(len(vs), at, s.small) {
		return
	}
	var was float64
	if v := must(s.unitGet(s.charged, o)); !goja.IsUndefined(v) {
		was = v.ToFloat()
	}
	n := jsItemsBytes(vs, 2*s.budget, true)
	if len(s.walks) >= jsWalksMax {
		for k := range s.walks {
			if k.Value() == nil {
				delete(s.walks, k)
			}
		}
	}
	s.walks[key] = jsWalk{n: n, l: len(vs), allocs: at}
	if n-was >= s.small {
		s.made(n-was, what.String())
		must(s.unitSet(s.charged, o, s.vm.ToValue(n)))
	}
}

// jsWalk is an array's last count by source: n bytes over l items, with
// the heap's allocations then.
type jsWalk struct {
	n      float64
	l      int
	allocs uint64
}

// fresh reports whether the count still stands for the array's l items
// with the heap's allocations at: the same length, and less allocated
// since than the larger of small and a sixteenth of the count.
func (w jsWalk) fresh(l int, at uint64, small float64) bool {
	return l == w.l && at >= w.allocs && float64(at-w.allocs) < max(small, w.n/16)
}

// jsWalksMax is how many counts source keeps before it drops those of
// arrays collected since.
const jsWalksMax = 256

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

// jsItemsBytes is what the items vs take, each of them counted (#959
// review r1016d MUST-2: a sample of 64 to 256 of them, spread over the
// array, missed records of 24 fields and blocks of 656, whose spreads
// passed at 1.6 and 5.6 times the budget): its slot, a value's bytes,
// and an object's (jsObjectBytes, deep) once for a run of items that
// hold the same one (a fill's); not deep, an object's slots or
// properties only. It stops once the count is past most: a count that
// large has the Meter measure the heap (Made), which counts an object
// many items hold once.
func jsItemsBytes(vs []goja.Value, most float64, deep bool) float64 {
	total := 16 * float64(len(vs))
	var last *goja.Object
	for _, v := range vs {
		o, ok := v.(*goja.Object)
		if !ok {
			total += jsValueBytes(v)
			continue
		}
		if o == last {
			continue
		}
		last = o
		left := 0.0
		if deep {
			left = most - total
		}
		if total += jsObjectBytes(o, left); total > most {
			break
		}
	}
	return total
}

// jsValueBytes is what v, not an object, takes past its slot.
func jsValueBytes(v goja.Value) float64 {
	if v == nil {
		return 0
	}
	if t := reflect.TypeOf(v); t == jsTypes.ints || t == jsTypes.floats {
		return jsNumBytes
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

// jsObjectBytes is what o takes: an array its slots and, with most past
// 0, each of its items as jsItemsBytes counts them (not deep), up to
// most; a plain object its own properties at jsPropBytes each, whatever
// their values; a typed array its items' bytes; any other object (a Map,
// a Set) its own properties at jsPropBytes each, not its entries (none
// read for a Proxy, whose keys are a trap's). An array that isn't dense
// counts as an empty one.
func jsObjectBytes(o *goja.Object, most float64) float64 {
	impl := reflect.ValueOf(o).Elem().Field(jsNativeFuncLayout().self).Elem()
	switch t := impl.Type(); {
	case t == jsTypes.array && jsTypes.values != nil:
		items := *(*[]goja.Value)(unsafe.Pointer(impl.Elem().FieldByIndex(jsTypes.values).UnsafeAddr()))
		if most <= 0 {
			return jsArrBytes + 16*float64(len(items))
		}
		return jsArrBytes + jsItemsBytes(items, most-jsArrBytes, false)
	case t == jsTypes.plain && jsTypes.propNames != nil:
		return jsObjBytes + jsPropBytes*float64(impl.Elem().FieldByIndex(jsTypes.propNames).Len())
	case t == jsTypes.typed && jsTypes.typed != nil:
		// Its items' bytes, not a property each: Keys lists every index
		// (#959 review r1016e S2: counted 9 times what it takes).
		e := impl.Elem()
		return jsObjBytes + float64(e.FieldByIndex(jsTypes.typedLen).Int()*e.FieldByIndex(jsTypes.typedElem).Int())
	}
	switch jsKind(o) {
	case 1:
		return jsArrBytes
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
