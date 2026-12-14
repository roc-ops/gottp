package macro

import (
	"fmt"
	"math/big"
	"strings"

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

// memHelpers are the helpers the rewrite calls under the Sandbox option.
func memHelpers(d starlark.StringDict) {
	d[pyMemMulName], d[pyMemAddName], d[pyMemIaddName] = pyMemMul, pyMemAdd, pyMemIadd
}

// memMethods are the methods that can make a large value from small
// ones, which the rewrite sends through pyStrMethodName under the
// Sandbox option for a size check (memMethodCheck).
var memMethods = map[string]bool{"extend": true, "replace": true, "join": true}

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

// memSmall is a size not worth checking: well under any limit, and a
// macro can't make one that large in one call fast enough to matter.
const memSmall = 1 << 16

// elemSize is the bytes a list or tuple element takes (a
// starlark.Value).
const elemSize = 16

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
	if err := st.m.Err(); err != nil {
		// Over the limit already (the Meter's last poll).
		return memError(err)
	}
	if st.m.Check(n, "") != nil {
		return memError(&memlimit.Error{Limit: st.m.Limit(), What: fmt.Sprintf("macro %s's %s would make %s", st.name, what(), memlimit.Size(n))})
	}
	return nil
}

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
			if uy == ux {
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
				if err := memCheck(thread, sat(int64(l.Len())+n, elemSize), func() string { return fmt.Sprintf("list += of %d items", n) }); err != nil {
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
	if s, ok := v.(starlark.Sequence); ok {
		return int64(s.Len())
	}
	if n := starlark.Len(v); n >= 0 {
		return int64(n)
	}
	return -1
}

// memMethodCheck checks the size of x.name(rest...), a method memMethods
// names, before it runs.
func memMethodCheck(thread *starlark.Thread, x starlark.Value, name string, rest starlark.Tuple) error {
	if thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	switch name {
	case "extend":
		if _, ok := x.(*starlark.List); ok && len(rest) == 1 {
			if n := lenOf(rest[0]); n > 0 {
				return memCheck(thread, sat(n, elemSize), func() string { return fmt.Sprintf("list.extend of %d items", n) })
			}
		}
	case "replace":
		s, ok := x.(starlark.String)
		if !ok || len(rest) < 2 {
			return nil
		}
		old, ok1 := rest[0].(starlark.String)
		repl, ok2 := rest[1].(starlark.String)
		if !ok1 || !ok2 || len(repl) <= len(old) {
			return nil
		}
		// At most one replacement for each character of s, and one more.
		most := int64(len(s))/int64(max(len(old), 1)) + 1
		if int64(len(s))+sat(most, int64(len(repl)-len(old))) < memSmall {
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
		size := int64(len(s)) + sat(k, int64(len(repl)-len(old)))
		return memCheck(thread, size, func() string { return fmt.Sprintf("str.replace of %d occurrences", k) })
	case "join":
		sep, ok := x.(starlark.String)
		if !ok || len(rest) != 1 {
			return nil
		}
		seq, ok := rest[0].(starlark.Indexable)
		if !ok {
			return nil
		}
		n := seq.Len()
		size := sat(int64(max(n-1, 0)), int64(len(sep)))
		for i := 0; i < n; i++ {
			if s, ok := seq.Index(i).(starlark.String); ok {
				size += int64(len(s))
			}
		}
		return memCheck(thread, size, func() string { return fmt.Sprintf("str.join of %d items", n) })
	}
	return nil
}

// ctorCheck checks the size of list(x), tuple(x), set(x), str(x) and
// bytes(x), a type object's call, before it runs.
func ctorCheck(thread *starlark.Thread, pyName string, args starlark.Tuple) error {
	if len(args) != 1 || thread == nil || thread.Local(memLocal) == nil {
		return nil
	}
	switch pyName {
	case "list", "tuple", "set":
		if n := lenOf(args[0]); n > 0 {
			return memCheck(thread, sat(n, elemSize), func() string { return fmt.Sprintf("%s() of %d items", pyName, n) })
		}
	case "str", "bytes":
		if n := reprSize(args[0], 1<<62); n > 0 {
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
	return memCheck(thread, size, func() string { return what })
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
	return memCheck(thread, int64(len(format))+sat(fields, size), func() string { return what })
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
