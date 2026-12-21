package macro

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/sandbox"
	"go.starlark.net/starlark"
)

// Limits bound each call of a macro in a parse (#330): a group, match,
// input or output macro, with what it calls. Python TTP has no such
// limits, except Python's recursion limit, which MaxDepth stands for.
//
// As a setting (CompileOptions and ParseOptions in package gottp), a zero
// field is unset, so it takes the default (ResolveLimits), and a negative
// one turns that limit off. Once resolved, a zero field is no limit.
type Limits struct {
	// MaxSteps is the most Starlark execution steps one call may take
	// (about 150 million a second). JavaScript macros have no step count.
	MaxSteps int64
	// Timeout is the longest one call may run, Starlark or JavaScript.
	// Starlark checks it between steps, so a call stuck in one long
	// built-in (sorting a huge list) is stopped only when that returns.
	Timeout time.Duration
	// MaxDepth is the deepest one call may nest Starlark or JavaScript
	// function calls: a deeper recursion fails with Python's
	// RecursionError. Starlark checks it every few hundred steps, so a
	// recursion may go a little deeper before it fails. An int32, so it
	// and the three flags after it fit where an int did: a Limits grown by a
	// word grew the parse's options and each Starlark module by 16 bytes
	// (DepthLimit converts an int).
	MaxDepth int32
	// Sandbox is whether these are a Sandbox's limits (ResolveLimits).
	Sandbox bool
	// SandboxDepth is whether MaxDepth is the Sandbox's own cap,
	// SandboxMaxDepth, because MaxDepth was set off or above it
	// (ResolveLimits): a recursion past it fails with the Sandbox's error.
	SandboxDepth bool
	// DepthLowered is whether SandboxDepth's cap took the place of a
	// MaxDepth set above it (not off), which its error says (#952 review
	// r952o N2).
	DepthLowered bool
	// ParseSteps is the most Starlark execution steps all the macro calls
	// of one parse may take together (#363). JavaScript macros have no
	// step count.
	ParseSteps int64
	// ParseTimeout is the longest one whole parse may run, with or without
	// macros: the parse checks it between records and its macro calls
	// while they run, as they check a cancelled ParseBudget context.
	ParseTimeout time.Duration
	// ParseAlloc is the most bytes the values a parse's macro built-ins
	// make may take together (#929): each value of 64 KiB or more that a
	// size-checked built-in would make ("a" * n, ''.join(l),
	// "a".repeat(n), new ArrayBuffer(n)) counts, of this parse alone, and
	// the built-in fails before it makes one that would go over (package
	// memlimit). The error matches memlimit.ErrLimit, ErrLimit and the
	// Sandbox error.
	ParseAlloc int64
	// ParseMemory is the most bytes the process's Go heap may grow by
	// while one parse runs (#929; package memlimit): a process-wide
	// measure, which other parses and other work in the process count
	// too. Off unless set.
	ParseMemory int64
}

// Default limits (ResolveLimits).
const (
	// DefaultMaxDepth is Python's default recursion limit, which stops a
	// TTP macro's recursion at about the same depth.
	DefaultMaxDepth = 1000
	// SandboxMaxSteps and SandboxTimeout are the step and time limits of
	// a macro call with the Sandbox option, which has no others: about
	// 0.7 s of Starlark computation, and 2 s.
	SandboxMaxSteps = 100_000_000
	SandboxTimeout  = 2 * time.Second
	// SandboxMaxDepth is the MaxDepth of a macro call with the Sandbox
	// option when MaxDepth is set off or above it (#952 review r952n S1):
	// the Sandbox never lets a recursion end the process on Go's stack
	// limit (1 GB), as one with no depth limit did, in 20 to 70 s.
	// 3 times DefaultMaxDepth. goja's way back out of an uncatchable error
	// re-panics at each built-in a recursion passes through (a toString
	// calling String on itself, a sort comparator), so its cost grows
	// with the square of the depth: 3,000 such calls take about 0.25 s,
	// and 10,000 took 2.5 s here and 10 s on CI (#952 round 16b). A plain
	// JavaScript recursion fails in a few milliseconds at either.
	SandboxMaxDepth = 3_000
	// SandboxParseTimeout is the ParseTimeout of a parse with the Sandbox
	// option.
	SandboxParseTimeout = 30 * time.Second
	// SandboxParseAlloc is the ParseAlloc of a parse with the Sandbox
	// option: 1 GiB. The Sandbox option sets no ParseMemory.
	SandboxParseAlloc = 1 << 30
)

// ResolveLimits returns the limits a parse's macro calls run with: each
// field from the last of layers that sets it (non-zero), else the
// default: DefaultMaxDepth always, and SandboxMaxSteps, SandboxTimeout and
// SandboxParseTimeout and SandboxParseAlloc with sandbox. A negative field turns the limit off
// (zero in the result).
func ResolveLimits(sandbox bool, layers ...Limits) Limits {
	l := Limits{MaxDepth: DefaultMaxDepth}
	if sandbox {
		l.MaxSteps, l.Timeout, l.ParseTimeout = SandboxMaxSteps, SandboxTimeout, SandboxParseTimeout
		l.ParseAlloc = SandboxParseAlloc
	}
	for _, x := range layers {
		if x.ParseSteps != 0 {
			l.ParseSteps = x.ParseSteps
		}
		if x.ParseTimeout != 0 {
			l.ParseTimeout = x.ParseTimeout
		}
		if x.ParseMemory != 0 {
			l.ParseMemory = x.ParseMemory
		}
		if x.ParseAlloc != 0 {
			l.ParseAlloc = x.ParseAlloc
		}
		if x.MaxSteps != 0 {
			l.MaxSteps = x.MaxSteps
		}
		if x.Timeout != 0 {
			l.Timeout = x.Timeout
		}
		if x.MaxDepth != 0 {
			l.MaxDepth = x.MaxDepth
		}
	}
	if l.MaxSteps < 0 {
		l.MaxSteps = 0
	}
	if l.Timeout < 0 {
		l.Timeout = 0
	}
	if l.MaxDepth < 0 {
		l.MaxDepth = 0
	}
	if sandbox {
		l.Sandbox = true
		if l.MaxDepth == 0 || l.MaxDepth > SandboxMaxDepth {
			l.DepthLowered = l.MaxDepth > SandboxMaxDepth
			l.MaxDepth, l.SandboxDepth = SandboxMaxDepth, true
		}
	}
	if l.ParseSteps < 0 {
		l.ParseSteps = 0
	}
	if l.ParseTimeout < 0 {
		l.ParseTimeout = 0
	}
	if l.ParseMemory < 0 {
		l.ParseMemory = 0
	}
	if l.ParseAlloc < 0 {
		l.ParseAlloc = 0
	}
	return l
}

// callLimits are a Limits' per-call limits, without the per-parse ones,
// which a ParseBudget enforces. A guard keeps these alone, so a guard
// (in every module) doesn't grow with Limits' per-parse fields.
type callLimits struct {
	MaxSteps     int64
	Timeout      time.Duration
	MaxDepth     int32
	SandboxDepth bool
	DepthLowered bool
}

// DepthLimit is a MaxDepth given as an int: one past an int32's range
// is as good as no limit, and is the largest.
func DepthLimit(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

// callLimits are l's per-call limits.
func (l Limits) callLimits() callLimits {
	return callLimits{MaxSteps: l.MaxSteps, Timeout: l.Timeout, MaxDepth: l.MaxDepth, SandboxDepth: l.SandboxDepth, DepthLowered: l.DepthLowered}
}

// ParseBudget is what one parse's macro calls share (#363): the parse's
// context, which cancels a running call, and what is left of its
// ParseSteps. A nil ParseBudget bounds nothing. It is safe for concurrent
// use.
type ParseBudget struct {
	ctx     context.Context
	limited bool
	steps   atomic.Int64 // left, when limited
	max     int64
	mem     *memlimit.Meter // the parse's ParseAlloc and ParseMemory, or nil
	// released is set once the parse is over (Release): its context is
	// cancelled then, which stops no macro call that runs after it.
	released atomic.Bool
}

// Release marks the parse over, before its context is cancelled to free
// it: from then on the budget bounds nothing. Macro calls that run after
// the parse, as the PythonParser's output macros do, must not fail with
// "context canceled".
func (b *ParseBudget) Release() {
	if b != nil {
		b.released.Store(true)
	}
}

// live reports whether the budget's context still bounds its calls.
func (b *ParseBudget) live() bool {
	return b != nil && b.ctx != nil && !b.released.Load()
}

// Meter is the parse's memory Meter; nil for none, or once released.
func (b *ParseBudget) Meter() *memlimit.Meter {
	if b == nil || b.released.Load() {
		return nil
	}
	return b.mem
}

// CheckMemory checks the parse's heap now, as each tick of its memory
// Meter does, and returns the parse's memory error once the parse has
// gone over its ParseMemory (#929): a parse that ends between two ticks
// is checked once more before its results are returned. Nil without a
// ParseMemory.
func (b *ParseBudget) CheckMemory() error {
	if err := b.Meter().Poll(); err != nil {
		return memError(err)
	}
	return nil
}

// NewParseBudget returns the budget of a parse that ctx cancels (nil for
// none), whose macro calls may take steps Starlark steps together (0 for
// no limit) and whose memory mem limits (nil for none), or nil when none
// bounds anything.
func NewParseBudget(ctx context.Context, steps int64, mem *memlimit.Meter) *ParseBudget {
	if ctx != nil && ctx.Done() == nil {
		ctx = nil // context.Background(): never cancelled
	}
	if ctx == nil && steps <= 0 && mem == nil {
		return nil
	}
	b := &ParseBudget{ctx: ctx, limited: steps > 0, max: steps, mem: mem}
	b.steps.Store(steps)
	return b
}

// Err returns the error of the parse's context once it is done, else
// nil: it wraps ErrLimit and the context's error (context.Canceled or
// context.DeadlineExceeded), and its message is the context's cause.
func (b *ParseBudget) Err() error {
	if !b.live() {
		return nil
	}
	select {
	case <-b.ctx.Done():
		cause, err := context.Cause(b.ctx), b.ctx.Err()
		var t *parseTimeout
		var m *memlimit.Error
		if errors.As(cause, &m) {
			// Its memory Meter cancelled it.
			return memError(cause)
		}
		if errors.As(cause, &t) {
			// The parse's ParseTimeout timer (compiled.ParseShared)
			// cancelled it: a deadline.
			err = context.DeadlineExceeded
		}
		return &ctxError{cause: cause, err: err}
	default:
		return nil
	}
}

// ctxError is a ParseBudget's error for its done context.
type ctxError struct{ cause, err error }

func (e *ctxError) Error() string {
	if e.cause != nil && e.cause != e.err {
		return e.cause.Error()
	}
	return fmt.Sprintf("parse stopped: %v", e.err)
}

func (e *ctxError) Is(target error) bool {
	return target == ErrLimit || errors.Is(e.err, target)
}

func (e *ctxError) Unwrap() error { return e.err }

// ParseTimeoutError is the cause of a parse's context that ran past its
// ParseTimeout d (context.WithTimeoutCause), which wraps ErrLimit.
func ParseTimeoutError(d time.Duration) error {
	return &parseTimeout{limitError{fmt.Sprintf("parse ran for %s without finishing, gottp's limit (MacroLimits.ParseTimeout)", d), ErrLimit}}
}

// parseTimeout is ParseTimeoutError's error, which ParseBudget.Err reports
// as context.DeadlineExceeded.
type parseTimeout struct{ limitError }

func parseStepsError(n int64) error {
	return &limitError{fmt.Sprintf("the parse's macros ran %d Starlark steps without finishing, gottp's limit (MacroLimits.ParseSteps)", n), ErrLimit}
}

// compileLimits are the limits of a macro run at the compile (an
// <extend> macro): a block's top-level code's (MaxBlockSteps) and Python's
// recursion limit.
var compileLimits = Limits{MaxSteps: MaxBlockSteps, MaxDepth: DefaultMaxDepth}

// ErrLimit is the error, wrapped, of a macro call that ran past its
// MaxSteps or Timeout (Limits). Python TTP has no such limits, so this is
// always gottp's refusal; a recursion past MaxDepth is Python's
// RecursionError instead (ErrRecursion).
var ErrLimit = errors.New("macro exceeded gottp's limit")

// ErrRecursion is the error, wrapped, of a macro that recursed past
// MaxDepth, Python's RecursionError.
var ErrRecursion = errors.New("RecursionError: maximum recursion depth exceeded")

// limitError is a call's ErrLimit or ErrRecursion error.
type limitError struct {
	msg string
	is  error
}

func (e *limitError) Error() string        { return e.msg }
func (e *limitError) Is(target error) bool { return target == e.is }

func stepsError(n int64) error {
	return &limitError{fmt.Sprintf("macro ran %d Starlark steps without finishing, gottp's limit (MacroLimits.MaxSteps); a loop that never ends?", n), ErrLimit}
}

func timeoutError(d time.Duration) error {
	return &limitError{fmt.Sprintf("macro ran for %s without finishing, gottp's limit (MacroLimits.Timeout); a loop that never ends?", d), ErrLimit}
}

func depthError(n int) error {
	return &limitError{fmt.Sprintf("%v (gottp's limit: %d nested calls, MacroLimits.MaxDepth)", ErrRecursion, n), ErrRecursion}
}

// depthError is l's error of a recursion past MaxDepth: the Sandbox's
// own when MaxDepth is its cap (SandboxDepth).
func (l callLimits) depthError() error {
	if l.DepthLowered {
		return &capError{fmt.Sprintf("%v (the Sandbox's limit: %d nested calls; MacroLimits.MaxDepth is set above it, and the Sandbox lowers it to %d)", ErrRecursion, l.MaxDepth, l.MaxDepth)}
	}
	if l.SandboxDepth {
		return &capError{fmt.Sprintf("%v (the Sandbox's limit: %d nested calls, with MacroLimits.MaxDepth off or above it)", ErrRecursion, l.MaxDepth)}
	}
	return depthError(int(l.MaxDepth))
}

// ResultNest is how deep a macro's result (or its data, as it returns)
// may nest dicts, lists, tuples, arrays and objects: converting one to Go
// recursed once a level, and checked each level against those it was
// inside, so a result nested a million deep took time square in its depth
// (a JavaScript or Starlark macro ran for minutes after it returned) or
// overflowed a smaller stack than Go's default (PR #997 round 2). Past it
// the macro fails with RecursionError, with or without the Sandbox: Python
// TTP's json.dumps of a result nested about 1,000 deep raises one too. A
// variable for tests.
var ResultNest = 1_000

// resultNestError is the error of a macro's result nested past
// ResultNest.
func resultNestError() error {
	return &limitError{fmt.Sprintf("%v (gottp's limit: a macro's result nested %d deep, ResultNest)", ErrRecursion, ResultNest), ErrRecursion}
}

// nestError is the error of joins inside each other past JSJoinNest:
// the Sandbox's own with sandbox.
func nestError(n int, sandbox bool) error { return nestErrorOf("arrays joined", n, sandbox) }

// nestErrorOf is the error of what (arrays joined, arrays flattened,
// values stringified, JSON text nested) past n deep.
func nestErrorOf(what string, n int, sandbox bool) error {
	if sandbox {
		return &capError{fmt.Sprintf("%v (the Sandbox's limit: %s %d deep)", ErrRecursion, what, n)}
	}
	return &limitError{fmt.Sprintf("%v (gottp's limit: %s %d deep)", ErrRecursion, what, n), ErrRecursion}
}

// capError is a recursion past one of the Sandbox's own caps
// (SandboxMaxDepth, JSJoinNest): Python's RecursionError (ErrRecursion),
// gottp's limit (ErrLimit) and the Sandbox's (sandbox.ErrDisallowed).
type capError struct{ msg string }

func (e *capError) Error() string { return e.msg }
func (e *capError) Is(target error) bool {
	return target == ErrRecursion || target == ErrLimit || target == sandbox.ErrDisallowed
}

// guardEvery is how many Starlark steps pass between a guard's checks of
// MaxDepth and Timeout.
const guardEvery = 256

// timeEvery is how many checks pass between reads of the clock.
const timeEvery = 64

// guard enforces Limits on one call at a time on a Starlark thread,
// through the thread's OnMaxSteps hook. A guard may be armed again for
// the next call once done; it isn't safe for concurrent use.
type guard struct {
	l         callLimits
	b         *ParseBudget
	left      int64  // the budget's steps left when the call began
	base      uint64 // the thread's steps when the call began
	baseDepth int
	deadline  time.Time
	checks    int
	hit       error
	fn        func(*starlark.Thread) // check, as the hook
}

// arm sets l (its per-call limits) and b, the parse's budget (nil for
// none), on thread for one call; done must follow when it returns.
// Limits with no field set and no budget do nothing.
func (g *guard) arm(thread *starlark.Thread, l Limits, b *ParseBudget) {
	c := l.callLimits()
	g.l, g.b, g.hit, g.checks = c, b, nil, 0
	if c == (callLimits{}) && b == nil {
		return
	}
	if b != nil && b.limited {
		g.left = b.steps.Load()
	}
	g.base, g.baseDepth = thread.Steps, thread.CallStackDepth()
	if c.Timeout > 0 {
		g.deadline = time.Now().Add(c.Timeout)
	}
	if g.fn == nil {
		g.fn = g.check
	}
	thread.OnMaxSteps = g.fn
	thread.SetMaxExecutionSteps(g.next(thread))
}

// done clears the limits off thread, so it can run another call, and
// returns err, the call's error, or the limit's when the call hit one.
func (g *guard) done(thread *starlark.Thread, err error) error {
	if g.l == (callLimits{}) && g.b == nil {
		return err
	}
	if g.b != nil && g.b.limited {
		g.b.steps.Add(-int64(thread.Steps - g.base))
	}
	thread.OnMaxSteps = nil
	thread.SetMaxExecutionSteps(^uint64(0))
	thread.Uncancel()
	if g.hit != nil {
		return g.hit
	}
	return err
}

// next is the step count of the guard's next check.
func (g *guard) next(thread *starlark.Thread) uint64 {
	n := ^uint64(0)
	if g.l.MaxDepth > 0 || g.l.Timeout > 0 || g.b.live() {
		n = thread.Steps + guardEvery
	}
	if g.l.MaxSteps > 0 {
		if end := g.base + uint64(g.l.MaxSteps); end < n {
			n = end
		}
	}
	if g.b != nil && g.b.limited {
		left := g.left
		if left < 0 {
			left = 0
		}
		if end := g.base + uint64(left); end < n {
			n = end
		}
	}
	return n
}

func (g *guard) check(thread *starlark.Thread) {
	switch {
	case g.l.MaxSteps > 0 && thread.Steps-g.base >= uint64(g.l.MaxSteps):
		g.hit = stepsError(g.l.MaxSteps)
	case g.b != nil && g.b.limited && int64(thread.Steps-g.base) >= g.left:
		g.hit = parseStepsError(g.b.max)
	case g.l.MaxDepth > 0 && thread.CallStackDepth()-g.baseDepth > int(g.l.MaxDepth):
		g.hit = g.l.depthError()
	case g.b != nil && g.b.Err() != nil:
		g.hit = g.b.Err()
	case g.l.Timeout > 0:
		g.checks++
		if g.checks%timeEvery == 0 && time.Now().After(g.deadline) {
			g.hit = timeoutError(g.l.Timeout)
		}
	}
	if g.hit != nil {
		thread.Cancel(g.hit.Error())
		thread.SetMaxExecutionSteps(^uint64(0))
		return
	}
	thread.SetMaxExecutionSteps(g.next(thread))
}
