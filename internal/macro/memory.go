package macro

import (
	"fmt"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/memlimit"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The parse's memory limit (#929, Limits.ParseMemory) in a macro: a
// parse's memlimit.Meter stops a macro that grows its values a step at a
// time, through the parse's context, but not one Starlark built-in that
// makes a huge value in one call ("a" * 900000000), which runs to the end
// before the macro can be stopped. So, under the Sandbox option, the
// rewrite (rewritePython) sends x * y, x *= y and the methods memMethods
// names through helpers that ask the Meter first, with the size the value
// would have; list(), tuple(), str(), repr(), pow(), % and format() ask it
// too, with or without the Sandbox option.

// pyMemMulName is the helper that x * y and x *= y become under the
// Sandbox option.
const pyMemMulName = "__gottp_memmul__"

var pyMemMul = starlark.NewBuiltin(pyMemMulName, pyMemMulBuiltin)

// pyMemAddName and pyMemIaddName are the helpers that x + y and x += y
// become under the Sandbox option: s = s + s doubles a string in one
// step, too few for the parse to stop between them.
const (
	pyMemAddName  = "__gottp_memadd__"
	pyMemIaddName = "__gottp_memiadd__"
)

var (
	pyMemAdd  = starlark.NewBuiltin(pyMemAddName, pyMemAddBuiltin(false))
	pyMemIadd = starlark.NewBuiltin(pyMemIaddName, pyMemAddBuiltin(true))
)

// pyMemAttrName is the helper that x.name becomes, outside a call, for
// a method memMethods names under the Sandbox option: j = "".join makes
// the method a value, which is called later without the rewrite seeing
// it, so the helper gives the method with its size check (memMethod).
const pyMemAttrName = "__gottp_memattr__"

var pyMemAttr = starlark.NewBuiltin(pyMemAttrName, func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyMemAttrName)
	}
	name, _ := starlark.AsString(args[1])
	v, err := getattr(args[0], name)
	if err != nil {
		return nil, err
	}
	return memMethod(args[0], name, v), nil
})

// memHelpers are the helpers the rewrite calls under the Sandbox option,
// and the built-ins that make a large list in one call (memSized) and
// getattr, with their size checks.
func memHelpers(d starlark.StringDict) {
	d[pyMemMulName], d[pyMemAddName], d[pyMemIaddName] = pyMemMul, pyMemAdd, pyMemIadd
	if d[pyMemAttrName] != nil {
		return // d has them already
	}
	d[pyMemAttrName] = pyMemAttr
	// d's own built-in, or else Starlark's (starlark.Universe).
	builtin := func(name string) (*starlark.Builtin, bool) {
		v := d[name]
		if v == nil {
			v = starlark.Universe[name]
		}
		b, ok := v.(*starlark.Builtin)
		return b, ok
	}
	for name, size := range memSized {
		if b, ok := builtin(name); ok {
			d[name] = sizedBuiltin(b, size)
		}
	}
	if b, ok := builtin("getattr"); ok {
		d["getattr"] = starlark.NewBuiltin(b.Name(), func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			v, err := b.CallInternal(thread, args, kwargs)
			if err != nil || len(args) < 2 {
				return v, err
			}
			name, _ := starlark.AsString(args[1])
			return memMethod(args[0], name, v), nil
		})
	}
}

// memSized are the built-ins that make a list from an iterable in one
// call, with the items of the list they would make from args (0 for
// arguments without a length) and the bytes of each item.
var memSized = map[string]func(args starlark.Tuple) (items, unit int64){
	// sorted keeps the items and their keys.
	"sorted":   func(args starlark.Tuple) (int64, int64) { return firstLen(args), 2 * elemSize },
	"reversed": func(args starlark.Tuple) (int64, int64) { return firstLen(args), elemSize },
	// An (index, item) pair for each item.
	"enumerate": func(args starlark.Tuple) (int64, int64) { return firstLen(args), 4 * elemSize },
	"zip": func(args starlark.Tuple) (int64, int64) {
		n := int64(-1)
		for _, a := range args {
			if k := lenOf(a); k >= 0 && (n < 0 || k < n) {
				n = k
			}
		}
		return max(n, 0), int64(len(args)+2) * elemSize
	},
}

// firstLen is the length of args[0], 0 when it has none.
func firstLen(args starlark.Tuple) int64 {
	if len(args) == 0 {
		return 0
	}
	return max(lenOf(args[0]), 0)
}

// sizedBuiltin is b with the size of its list checked first.
func sizedBuiltin(b *starlark.Builtin, size func(starlark.Tuple) (int64, int64)) *starlark.Builtin {
	return starlark.NewBuiltin(b.Name(), func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if memOn(thread) {
			items, unit := size(args)
			if err := memCheck(thread, sat(items, unit), func() string { return fmt.Sprintf("%s() of %d items", b.Name(), items) }); err != nil {
				return nil, err
			}
		}
		return b.CallInternal(thread, args, kwargs)
	})
}

// memMethod is v, x's attribute name, with its size check when it is a
// method memMethods names.
func memMethod(x starlark.Value, name string, v starlark.Value) starlark.Value {
	if !memMethods[name] {
		return v
	}
	if _, ok := v.(starlark.Callable); !ok {
		return v
	}
	return starlark.NewBuiltin(name, func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if err := memMethodCheck(thread, x, name, args, len(kwargs)); err != nil {
			return nil, err
		}
		r, err := starlark.Call(thread, v, args, kwargs)
		return memResult(thread, x, name, r), err
	})
}

// memMethods are the methods that can make a large value from small
// ones, or copy one, which the rewrite sends through pyStrMethodName
// under the Sandbox option for a size check (memMethodCheck), and those
// whose result is sized for one (memResult).
var memMethods = map[string]bool{
	"extend": true, "replace": true, "join": true,
	"split": true, "rsplit": true, "splitlines": true,
	"keys": true, "values": true, "items": true, "copy": true, "update": true,
	"upper": true, "lower": true, "title": true, "capitalize": true,
	"codepoints": true, "codepoint_ords": true,
	"union": true, "intersection": true, "difference": true, "symmetric_difference": true,
}

// memResult is r, x.name(...)'s result: a string's codepoints() and
// codepoint_ords() iterators get the most items they give (sizedIter),
// so that a list() or a join of them is checked as a string's elems()
// is.
func memResult(thread *starlark.Thread, x starlark.Value, name string, r starlark.Value) starlark.Value {
	if name != "codepoints" && name != "codepoint_ords" || !memOn(thread) {
		return r
	}
	s, ok := x.(starlark.String)
	it, ok2 := r.(starlark.Iterable)
	if !ok || !ok2 {
		return r
	}
	unit := int64(elemSize)
	if name == "codepoints" {
		unit = boxedSize
	}
	// Items are characters, not bytes (#952 review r952e M4: a CJK
	// string's 3 bytes a character counted 3 items).
	return sizedIter{it, int64(utf8.RuneCountInString(string(s))), int64(len(s)), unit}
}

// caseSize is the bytes s.name() makes for a non-ASCII s (name is
// upper, lower, title or capitalize), and whether it is a new string:
// upper() and lower() give s itself when no character changes (Go's
// strings.Map), and a bad byte becomes U+FFFD's 3 bytes. title() and
// capitalize() take the larger of a character's title and lower case.
// A result longer than the buffer the method starts with (len(s), or
// len(s)+4 for strings.Map) grows it by doubling, so counts twice.
// That is the peak while the result is made, not the result: for a
// string that grows (ȿ's 2 bytes upper-cased are 3) the kept result is
// about half the count (#952 review r952f: 1.91x).
func caseSize(s, name string) (int64, bool) {
	var size int64
	changed := name == "title" || name == "capitalize"
	for i := 0; i < len(s); {
		c, w := utf8.DecodeRuneInString(s[i:])
		i += w
		if c == utf8.RuneError && w == 1 {
			changed = true
			size += 3
			continue
		}
		var r rune
		switch name {
		case "upper":
			r = unicode.ToUpper(c)
		case "lower":
			r = unicode.ToLower(c)
		default:
			r = unicode.ToTitle(c)
			if l := unicode.ToLower(c); utf8.RuneLen(l) > utf8.RuneLen(r) {
				r = l
			}
		}
		if r != c {
			changed = true
		}
		size += int64(utf8.RuneLen(r))
	}
	start := int64(len(s))
	if !(name == "title" || name == "capitalize") {
		start += utf8.UTFMax
	}
	if size > start {
		size *= 2
	} else {
		size = start
	}
	return size, changed
}

// sizedIter is an iterator, with the most items it gives (lenOf): it
// is the iterator in all else.
type sizedIter struct {
	starlark.Iterable
	n, text, unit int64 // items, the string's bytes, bytes an item takes
}

// boxedSize is the bytes a list's or tuple's item takes when it is a
// string made for it (a string's elems() or codepoints(): measured 32).
const boxedSize = 2 * elemSize

// itemSize is the bytes each item of list(v) or tuple(v) takes: a
// string's elems() and codepoints() give new one-char strings.
func itemSize(v starlark.Value) int64 {
	if s, ok := v.(sizedIter); ok {
		return s.unit
	}
	if x, ok := v.(starlark.Indexable); ok && v.Type() == "string.elems" && x.Len() > 0 {
		if _, ok := x.Index(0).(starlark.String); ok {
			return boxedSize
		}
	}
	return elemSize
}

// memLocal is the thread-local key of a call's memState.
const memLocal = "gottp.memory"

// memState is a macro call's Meter (its parse's) and the macro's name.
type memState struct {
	m    *memlimit.Meter
	name string
}

// setMemory sets the Meter, m, of thread's next call, of the macro name.
func setMemory(thread *starlark.Thread, m *memlimit.Meter, name string) {
	if m == nil {
		if thread.Local(memLocal) != nil {
			thread.SetLocal(memLocal, nil)
		}
		return
	}
	if st, ok := thread.Local(memLocal).(*memState); ok && st != nil && st.m == m {
		// The thread's earlier call's: reuse it.
		st.name = name
		return
	}
	thread.SetLocal(memLocal, &memState{m: m, name: name})
}

// memOn reports whether thread's macro call has a memory Meter.
func memOn(thread *starlark.Thread) bool {
	return thread != nil && thread.Local(memLocal) != nil
}

// memSmall is a size not worth checking (memlimit.Small).
const memSmall = memlimit.Small

// elemSize is the bytes a list or tuple element takes (a
// starlark.Value).
const elemSize = 16

// entrySize is the bytes a dict's or set's entry takes: measured 75 to
// 123 as its table fills, so that the count is within a third of it.
const entrySize = 96

// memCheck returns the error of a value of n bytes that would take the
// parse past its memory limit; what describes it ("a" * 900000000)
// and is formatted only then.
func memCheck(thread *starlark.Thread, n int64, what func() string) error {
	if n < memSmall || thread == nil {
		return nil
	}
	st, _ := thread.Local(memLocal).(*memState)
	if st == nil {
		return nil
	}
	if err := st.m.Check(n, func() string {
		return fmt.Sprintf("macro %s's %s would make %s", st.name, what(), memlimit.Size(n))
	}); err != nil {
		return memError(err)
	}
	return nil
}

// memGrow is memCheck for a value of full bytes made by adding growth
// bytes to one the macro has (memlimit.Meter.Grow): only growth counts.
func memGrow(thread *starlark.Thread, growth, full int64, what func() string) error {
	if full < memSmall || thread == nil {
		return nil
	}
	st, _ := thread.Local(memLocal).(*memState)
	if st == nil {
		return nil
	}
	if err := st.m.Grow(growth, full, func(n int64) string {
		return fmt.Sprintf("macro %s's %s would make %s", st.name, what(), memlimit.Size(n))
	}); err != nil {
		return memError(err)
	}
	return nil
}

// listGrowth is the bytes an item added to a list takes as the list
// grows: its own, and the arrays the list has grown out of (it grows by
// a quarter or so at a time) until they are collected (measured).
const listGrowth = 3 * elemSize

// memError is a memory limit error in a macro: it also matches
// ErrLimit, as a macro's other gottp limits do.
func memError(err error) error { return &memLimitError{err} }

type memLimitError struct{ err error }

func (e *memLimitError) Error() string        { return e.err.Error() }
func (e *memLimitError) Unwrap() error        { return e.err }
func (e *memLimitError) Is(target error) bool { return target == ErrLimit }

// sat multiplies a and b, both >= 0, saturating at 1<<62.
func sat(a, b int64) int64 {
	const max = 1 << 62
	if a == 0 || b == 0 {
		return 0
	}
	if a > max/b {
		return max
	}
	return a * b
}

// seqBytes is the bytes of a string, bytes, list or tuple of n elements,
// or -1 for any other value.
func seqBytes(v starlark.Value) (unit, n int64) {
	switch x := v.(type) {
	case starlark.String:
		return 1, int64(len(x))
	case starlark.Bytes:
		return 1, int64(len(x))
	case *starlark.List:
		return elemSize, int64(x.Len())
	case starlark.Tuple:
		return elemSize, int64(len(x))
	}
	return -1, 0
}

// repeatCount is n of seq * n, 0 for a count that isn't an int (or <= 0).
func repeatCount(v starlark.Value) int64 {
	var i starlark.Int
	switch x := v.(type) {
	case starlark.Int:
		i = x
	case starlark.Bool:
		if x {
			return 1
		}
		return 0
	default:
		return 0
	}
	if n, ok := i.Int64(); ok {
		return max(n, 0)
	}
	if i.Sign() > 0 {
		return 1 << 62
	}
	return 0
}

// x * y with the size of a repeated string, bytes, list or tuple checked
// first.
func pyMemMulBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyMemMulName)
	}
	x, y := args[0], args[1]
	seq, count := x, y
	if unit, _ := seqBytes(x); unit < 0 {
		seq, count = y, x
	}
	if unit, n := seqBytes(seq); unit > 0 && n > 0 {
		if c := repeatCount(count); c > 0 {
			size := sat(sat(unit, n), c)
			if err := memCheck(thread, size, func() string { return fmt.Sprintf("%s * %s", typeWord(seq), count.String()) }); err != nil {
				return nil, err
			}
		}
	}
	return starlark.Binary(syntax.STAR, x, y)
}

// x + y (or x += y, inplace, which extends a list x in place, as
// Starlark's does) with the size of a string, bytes, list or tuple
// checked first.
func pyMemAddBuiltin(inplace bool) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
		if len(args) != 2 {
			return nil, fmt.Errorf("%s: want 2 arguments", pyMemAddName)
		}
		x, y := args[0], args[1]
		ux, nx := seqBytes(x)
		if ux > 0 {
			uy, ny := seqBytes(y)
			if uy == ux && !(inplace && ux == elemSize && isList(x)) {
				// A new value of both sizes, and all of it counts: the
				// macro may keep it beside x and y. In s = s + t, where
				// it doesn't, the budget, once spent, is re-based on the
				// live heap (memlimit.Meter.Check), so a value grown a
				// little at a time doesn't run out of it.
				if err := memCheck(thread, sat(ux, nx+ny), func() string { return fmt.Sprintf("%s + %s", typeWord(x), typeWord(y)) }); err != nil {
					return nil, err
				}
			}
		}
		if _, iter := y.(starlark.Iterable); iter && inplace {
			l, ok := x.(*starlark.List)
			if !ok {
				return starlark.Binary(syntax.PLUS, x, y)
			}
			// Starlark's list += iterable: in place.
			if n := lenOf(y); n > 0 {
				if err := memGrow(thread, sat(n, listGrowth), sat(int64(l.Len())+n, elemSize), func() string { return fmt.Sprintf("list += of %d items", n) }); err != nil {
					return nil, err
				}
			}
			extend, err := l.Attr("extend")
			if err != nil {
				return nil, err
			}
			if _, err := starlark.Call(thread, extend, starlark.Tuple{y}, nil); err != nil {
				return nil, err
			}
			return l, nil
		}
		return starlark.Binary(syntax.PLUS, x, y)
	}
}

func isList(v starlark.Value) bool { _, ok := v.(*starlark.List); return ok }

// typeWord is how a message names a repeated value: "a str of 10
// characters", or its repr when that is short.
func typeWord(v starlark.Value) string {
	if s, ok := v.(starlark.String); ok && len(s) <= 20 {
		return s.String()
	}
	unit, n := seqBytes(v)
	if unit == 1 {
		return fmt.Sprintf("a %s of %d", pyTypeName(v), n)
	}
	return fmt.Sprintf("a %s of %d items", pyTypeName(v), n)
}

// lenOf is v's length when it has one (a range, a list, a dict), else -1.
func lenOf(v starlark.Value) int64 {
	if s, ok := v.(sizedIter); ok {
		return s.n
	}
	if s, ok := v.(starlark.Sequence); ok {
		return int64(s.Len())
	}
	if n := starlark.Len(v); n >= 0 {
		return int64(n)
	}
	return -1
}

// memMethodCheck checks the size of x.name(rest..., and nkw keyword
// arguments), a method memMethods names, before it runs.
func memMethodCheck(thread *starlark.Thread, x starlark.Value, name string, rest starlark.Tuple, nkw int) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	switch name {
	case "extend":
		if l, ok := x.(*starlark.List); ok && len(rest) == 1 {
			if n := lenOf(rest[0]); n > 0 {
				return memGrow(thread, sat(n, listGrowth), sat(int64(l.Len())+n, elemSize), func() string { return fmt.Sprintf("list.extend of %d items", n) })
			}
		}
	case "replace":
		s, ok := x.(starlark.String)
		if !ok || len(rest) < 2 {
			return nil
		}
		old, ok1 := rest[0].(starlark.String)
		repl, ok2 := rest[1].(starlark.String)
		if !ok1 || !ok2 || old == repl {
			return nil // s itself
		}
		// At most one replacement for each character of s, and one more.
		// A shorter or same-size replacement is a copy of s all the same
		// (#952 review r952d M2).
		most := int64(len(s))/int64(max(len(old), 1)) + 1
		if int64(len(s))+sat(most, int64(max(len(repl)-len(old), 0))) < memSmall {
			return nil
		}
		k := int64(strings.Count(string(s), string(old)))
		if len(rest) >= 3 {
			if c, ok := rest[2].(starlark.Int); ok {
				if c64, ok := c.Int64(); ok && c64 >= 0 && c64 < k {
					k = c64
				}
			}
		}
		if k == 0 {
			return nil // s itself
		}
		size := int64(len(s)) + sat(k, int64(max(len(repl)-len(old), 0))) - min(k*int64(max(len(old)-len(repl), 0)), int64(len(s)))
		return memCheck(thread, size, func() string { return fmt.Sprintf("str.replace of %d occurrences", k) })
	case "upper", "lower", "title", "capitalize":
		// A copy of s (#952 review r952d M2), but an ASCII s with no
		// letter to change is s itself.
		s, ok := x.(starlark.String)
		if !ok || len(s) < memSmall {
			return nil
		}
		n := int64(len(s))
		switch {
		case !isASCII(string(s)):
			// Its real size, from each character's case (#952 review
			// r952e M4): é stays 2 bytes, and a lower() of a lower-case
			// s is s itself.
			var changed bool
			n, changed = caseSize(string(s), name)
			if !changed {
				return nil
			}
		case name == "upper" && !strings.ContainsAny(string(s), "abcdefghijklmnopqrstuvwxyz"),
			name == "lower" && !strings.ContainsAny(string(s), "ABCDEFGHIJKLMNOPQRSTUVWXYZ"):
			return nil
		}
		return memCheck(thread, n, func() string { return fmt.Sprintf("str.%s of %d", name, len(s)) })
	case "union", "intersection", "difference", "symmetric_difference":
		// A new set (#952 review r952d M2).
		set, ok := x.(*starlark.Set)
		if !ok {
			return nil
		}
		n := int64(set.Len())
		for _, a := range rest {
			if k := lenOf(a); k > 0 && (name == "union" || name == "symmetric_difference") {
				n += k
			}
		}
		return memCheck(thread, sat(n, entrySize), func() string { return fmt.Sprintf("set.%s of %d items", name, n) })
	case "update":
		// The entries it adds, in place.
		var have int64
		switch c := x.(type) {
		case *starlark.Dict:
			have = int64(c.Len())
		case *starlark.Set:
			have = int64(c.Len())
		default:
			return nil
		}
		n := int64(nkw)
		for _, a := range rest {
			n += max(lenOf(a), 0)
		}
		if n == 0 {
			return nil
		}
		return memGrow(thread, sat(n, entrySize), sat(have+n, entrySize), func() string { return fmt.Sprintf("%s.update of %d items", pyTypeName(x), n) })
	case "split", "rsplit", "splitlines":
		s, ok := x.(starlark.String)
		if !ok || sat(int64(len(s))+1, 2*elemSize) < memSmall {
			return nil
		}
		k := splitCount(string(s), name, rest)
		return memCheck(thread, sat(k, 2*elemSize), func() string { return fmt.Sprintf("str.%s into %d parts", name, k) })
	case "keys", "values", "items", "copy":
		// A dict's, or a read-only mapping's (whose copy is a dict).
		if _, ok := x.(starlark.IterableMapping); !ok {
			return nil
		}
		n := lenOf(x)
		if n <= 0 {
			return nil
		}
		unit := int64(elemSize)
		switch name {
		case "items":
			unit = 72 // a 2-tuple and its slot (measured)
		case "copy":
			unit = entrySize
		}
		return memCheck(thread, sat(n, unit), func() string { return fmt.Sprintf("dict.%s of %d items", name, n) })
	case "join":
		sep, ok := x.(starlark.String)
		if !ok || len(rest) != 1 {
			return nil
		}
		if it, ok := rest[0].(sizedIter); ok {
			// A string's codepoints: its text, and a sep between each.
			size := it.text + sat(max(it.n-1, 0), int64(len(sep)))
			return memCheck(thread, size, func() string { return fmt.Sprintf("str.join of %d characters", it.n) })
		}
		seq, ok := rest[0].(starlark.Indexable)
		if !ok {
			return nil
		}
		n := seq.Len()
		size := sat(int64(max(n-1, 0)), int64(len(sep)))
		if n == 0 {
			return nil
		}
		if _, ok := seq.Index(0).(starlark.String); ok && seq.Type() == "string.elems" {
			// elems(): each item is one byte of the string, so no walk
			// (which would box every one of them). elem_ords() gives ints.
			return memCheck(thread, sat(size+int64(n), 2), func() string { return fmt.Sprintf("str.join of %d items", n) })
		}
		for i := 0; i < n && size < 1<<61; i++ {
			if s, ok := seq.Index(i).(starlark.String); ok {
				size += int64(len(s))
			}
		}
		// The text is built in a buffer that grows by doubling.
		return memCheck(thread, sat(size, 2), func() string { return fmt.Sprintf("str.join of %d items", n) })
	}
	return nil
}

// splitCount is the most parts s.name(rest...) gives (split, rsplit or
// splitlines).
func splitCount(s, name string, rest starlark.Tuple) int64 {
	var k int64
	switch {
	case name == "splitlines":
		k = int64(strings.Count(s, "\n")+strings.Count(s, "\r")) + 1
	case len(rest) > 0 && rest[0] != starlark.None:
		sep, ok := rest[0].(starlark.String)
		if !ok || sep == "" {
			return 0
		}
		k = int64(strings.Count(s, string(sep))) + 1
	default:
		// Runs of non-space characters.
		in := false
		for _, r := range s {
			sp := unicode.IsSpace(r)
			if !sp && !in {
				k++
			}
			in = !sp
		}
	}
	if name != "splitlines" && len(rest) > 1 {
		if m, ok := rest[1].(starlark.Int); ok {
			if m64, ok := m.Int64(); ok && m64 >= 0 && m64+1 < k {
				k = m64 + 1
			}
		}
	}
	return k
}

// ctorCheck checks the size of list(x), tuple(x), set(x), dict(x, and
// nkw keyword arguments), str(x) and bytes(x), a type object's call,
// before it runs.
func ctorCheck(thread *starlark.Thread, pyName string, args starlark.Tuple, nkw int) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	if pyName == "dict" && len(args) <= 1 {
		// A copy of x's entries (#952 review r952d M2).
		n := int64(nkw)
		if len(args) == 1 {
			n += max(lenOf(args[0]), 0)
		}
		return memCheck(thread, sat(n, entrySize), func() string { return fmt.Sprintf("dict() of %d items", n) })
	}
	if len(args) != 1 {
		return nil
	}
	switch pyName {
	case "list", "tuple", "set":
		if n := lenOf(args[0]); n > 0 {
			unit := itemSize(args[0])
			if pyName == "set" {
				unit = entrySize
			}
			return memCheck(thread, sat(n, unit), func() string { return fmt.Sprintf("%s() of %d items", pyName, n) })
		}
	case "str", "bytes":
		if _, ok := args[0].(starlark.String); ok && pyName == "str" {
			return nil // str(s) is s
		}
		if pyName == "bytes" {
			// bytes(s) of valid UTF-8, and bytes(b), are s or b itself
			// (#952 review r952e).
			switch x := args[0].(type) {
			case starlark.Bytes:
				return nil
			case starlark.String:
				if utf8.ValidString(string(x)) {
					return nil
				}
			}
		}
		if n := reprSize(args[0], 1<<62); n > 0 {
			switch args[0].(type) {
			case starlark.String, starlark.Bytes:
			default:
				n = sat(n, 3) // built as repr is: see reprCheck
			}
			return memCheck(thread, n, func() string { return fmt.Sprintf("%s() of a %s", pyName, pyTypeName(args[0])) })
		}
	}
	return nil
}

// reprSize estimates the bytes of v's repr, stopping once past limit. A
// value reached twice counts twice, as its repr shows it twice.
func reprSize(v starlark.Value, limit int64) int64 {
	var n int64
	var walk func(v starlark.Value, depth int)
	walk = func(v starlark.Value, depth int) {
		if n > limit || depth > 100 {
			return
		}
		switch x := v.(type) {
		case starlark.String:
			n += int64(len(x)) + 2
		case starlark.Bytes:
			n += int64(len(x)) + 3
		case starlark.Int:
			n += int64(x.BigInt().BitLen())/3 + 1
		case starlark.Indexable:
			k := x.Len()
			n += int64(k)*2 + 2
			for i := 0; i < k && n <= limit; i++ {
				walk(x.Index(i), depth+1)
			}
		case starlark.IterableMapping:
			for _, kv := range x.Items() {
				if n > limit {
					return
				}
				n += 4
				walk(kv[0], depth+1)
				walk(kv[1], depth+1)
			}
		default:
			n += 8
		}
	}
	walk(v, 0)
	return n
}

// reprCheck checks the size of repr(x), "%s" % x or "{}".format(x).
func reprCheck(thread *starlark.Thread, what string, args ...starlark.Value) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	var size int64
	for _, a := range args {
		size += reprSize(a, 1<<62)
	}
	// The text is built in a buffer that grows by doubling: as it grows,
	// the old buffer and the new one are both held, and a walk's garbage
	// too (measured: about 3.5 times the text at the peak).
	return memCheck(thread, sat(size, 3), func() string { return what })
}

// formatCheck checks the size of format's formatting with args, whose
// fields start with mark ('%' or '{'): each field may show all of args.
func formatCheck(thread *starlark.Thread, what, format string, mark byte, args ...starlark.Value) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	var size int64
	for _, a := range args {
		size += reprSize(a, 1<<62)
	}
	fields := int64(max(strings.Count(format, string(mark)), 1))
	size = int64(len(format)) + sat(fields, size)
	if mark == '%' {
		size = min(size+percentWidths(format), 1<<62)
	}
	// The text is built in a buffer that grows by doubling.
	return memCheck(thread, sat(size, 2), func() string { return what })
}

// percentWidths is the sum of the widths and precisions of format's
// %-fields ("%800000000d"), each of which pads its field to that size.
func percentWidths(format string) int64 {
	var total int64
	num := func(i int) (int64, int) {
		var n int64
		for i < len(format) && format[i] >= '0' && format[i] <= '9' {
			n = min(sat(n, 10)+int64(format[i]-'0'), 1<<62)
			i++
		}
		return n, i
	}
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i < len(format) && format[i] == '(' {
			if j := strings.IndexByte(format[i:], ')'); j >= 0 {
				i += j + 1
			}
		}
		for i < len(format) && strings.IndexByte("-+ #0", format[i]) >= 0 {
			i++
		}
		w, j := num(i)
		var p int64
		if j < len(format) && format[j] == '.' {
			p, j = num(j + 1)
		}
		total = min(total+max(w, p), 1<<62)
		i = j - 1
	}
	return total
}

// specWidth is the larger of a format spec's width and precision
// (">800000000", ".5f"), 0 for none.
func specWidth(spec string) int64 {
	i := 0
	if len(spec) >= 2 && strings.IndexByte("<>=^", spec[1]) >= 0 {
		i = 2
	} else if len(spec) >= 1 && strings.IndexByte("<>=^", spec[0]) >= 0 {
		i = 1
	}
	for i < len(spec) && strings.IndexByte("+- z#0", spec[i]) >= 0 {
		i++
	}
	num := func() int64 {
		var n int64
		for i < len(spec) && spec[i] >= '0' && spec[i] <= '9' {
			n = min(sat(n, 10)+int64(spec[i]-'0'), 1<<62)
			i++
		}
		return n
	}
	w := num()
	for i < len(spec) && (spec[i] == ',' || spec[i] == '_') {
		i++
	}
	var p int64
	if i < len(spec) && spec[i] == '.' {
		i++
		p = num()
	}
	return max(w, p)
}

// powCheck checks the size of x ** y, ints.
func powCheck(thread *starlark.Thread, x, y starlark.Int) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	bx := x.BigInt()
	if bx.CmpAbs(big.NewInt(1)) <= 0 {
		return nil
	}
	bits := int64(bx.BitLen())
	e, ok := y.Int64()
	if !ok {
		e = 1 << 62
	}
	size := sat(bits, e) / 8
	return memCheck(thread, size, func() string { return fmt.Sprintf("%s ** %s", x.String(), y.String()) })
}

// setOpCheck checks the size of a op b, a new set or dict, before it is
// made (#952 review r952d M2).
func setOpCheck(thread *starlark.Thread, op syntax.Token, a, b starlark.Value) error {
	if !memOn(thread) {
		return nil
	}
	var na, nb int64
	switch x := a.(type) {
	case *starlark.Set:
		y, ok := b.(*starlark.Set)
		if !ok {
			return nil
		}
		na, nb = int64(x.Len()), int64(y.Len())
	case *starlark.Dict:
		y, ok := b.(*starlark.Dict)
		if !ok || op != syntax.PIPE {
			return nil
		}
		na, nb = int64(x.Len()), int64(y.Len())
	default:
		return nil
	}
	n := na + nb
	switch op {
	case syntax.MINUS:
		n = na
	case syntax.AMP:
		n = min(na, nb)
	}
	return memCheck(thread, sat(n, entrySize), func() string { return fmt.Sprintf("%s %s %s", typeWord(a), op, typeWord(b)) })
}

// sliceCheck checks the size of x[start:end:step] (as Slice takes them)
// before it is made (#952 review r952d M2): a list's slice is a copy,
// and so is an ASCII string's, bytes' or tuple's with a step other than
// 1 (with 1, it is a part of x). runeSlice checks a non-ASCII string's.
func sliceCheck(thread *starlark.Thread, x starlark.Value, start, end, step int) error {
	if !memOn(thread) {
		return nil
	}
	var count int64
	if step > 0 && end > start {
		count = int64((end - start + step - 1) / step)
	} else if step < 0 && start > end {
		count = int64((start - end - step - 1) / -step)
	}
	var size int64
	switch x.(type) {
	case *starlark.List:
		size = sat(count, elemSize)
	case starlark.Tuple:
		if step != 1 {
			size = sat(count, elemSize)
		}
	case starlark.Bytes:
		if step != 1 {
			size = count
		}
	case starlark.String:
		// ASCII (runeSlice checks the rest): s itself's bytes, shared
		// when step is 1.
		if step != 1 {
			size = count
		}
	}
	return memCheck(thread, size, func() string { return fmt.Sprintf("a slice of %s", typeWord(x)) })
}
