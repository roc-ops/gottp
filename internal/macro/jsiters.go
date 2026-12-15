package macro

import (
	"math"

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

	last, prev     *goja.Object
	lastSt, prevSt *iterState
	pending        float64
}

// newJSIters makes the prelude's iterator wrappers: its arguments are
// (check, fits, units, get, set, small, grown, result).
func newJSIters(vm *goja.Runtime, call goja.FunctionCall) goja.Value {
	fn := func(i int) goja.Callable { return fnArg(vm, call, i) }
	s := &jsIters{
		vm: vm, check: fn(0), fits: fn(1), units: call.Argument(2),
		unitGet: fn(3), unitSet: fn(4),
		small: call.Argument(5).ToFloat(), grown: call.Argument(6).ToFloat(), result: call.Argument(7).ToFloat(),
	}
	o := vm.NewObject()
	_ = o.Set("stepper", func(c goja.FunctionCall) goja.Value {
		return s.stepper(fnArg(vm, c, 0), c.Argument(1), c.Argument(2).ToFloat())
	})
	_ = o.Set("own", func(c goja.FunctionCall) goja.Value { return s.own(fnArg(vm, c, 0)) })
	_ = o.Set("arrayIter", func(c goja.FunctionCall) goja.Value {
		return s.arrayIter(fnArg(vm, c, 0), c.Argument(1), c.Argument(2).ToFloat(), c.Argument(3).ToFloat(), c.Argument(4).ToBoolean())
	})
	_ = o.Set("tag", func(c goja.FunctionCall) goja.Value {
		return s.tag(fnArg(vm, c, 0), c.Argument(1).ToFloat(), c.Argument(2).ToBoolean())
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
// results may be kept), left the items its array had when it was made
// (counted then), and extra what each item past them makes kept (#952
// review r952i 2: an iterator made before its array grows). One that
// counts nothing (u and extra 0) isn't kept: a plain array's own
// iterator, which every destructuring makes, is kept by the cache only.
type iterState struct {
	u, left, extra float64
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
	if st.left == 0 && st.extra == 0 {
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
	if st.u != 0 {
		s.keep(o, st)
	}
	s.seen(o, st)
}

// stepper is a prototype's next: the item it steps to counts its
// iterator's unit, and an array's iterator each item past those its
// array had when it was made (lost: an array iterator the cache has
// dropped and nothing in the WeakMap counts, lost an item), a batch
// (small) at a time.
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
		n := math.Abs(st.u)
		if st.left > 0 {
			st.left--
		} else {
			n += st.extra
		}
		if n == 0 {
			return r
		}
		if ro, ok := r.(*goja.Object); !ok || ro.Get("done").ToBoolean() {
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
			if st := s.stateOf(o); st != nil && st.u < 0 {
				st.u = math.Max(-st.u-s.result, 0)
				if st.left == 0 && st.extra == 0 {
					s.keep(o, st) // a number in the WeakMap, not st
				}
			}
		}
		return must(self(c.This))
	})
}

// arrayIter is an array's values, keys, entries or [Symbol.iterator]:
// the array a spread of it makes must fit (unit an item), kept the
// part a spread keeps, counted for each item past its length too.
func (s *jsIters) arrayIter(orig goja.Callable, what goja.Value, unit, kept float64, results bool) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		this := c.This
		l := s.length(this)
		if l*unit >= s.small {
			must(s.fits(goja.Undefined(), s.vm.ToValue(l*unit), what))
			if l*kept >= s.small {
				must(s.check(goja.Undefined(), s.vm.ToValue(l*kept), what))
			}
		}
		it := must(orig(this))
		st := &iterState{left: l, extra: kept}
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

// tag is a Map's, a Set's or a typed array's iterator: unit an item.
func (s *jsIters) tag(orig goja.Callable, unit float64, results bool) goja.Value {
	return s.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		it := must(orig(c.This))
		s.tagged(it, &iterState{u: unit}, results)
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
