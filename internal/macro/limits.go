package macro

import (
	"errors"
	"fmt"
	"time"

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
	// recursion may go a little deeper before it fails.
	MaxDepth int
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
)

// ResolveLimits returns the limits a parse's macro calls run with: each
// field from the last of layers that sets it (non-zero), else the
// default: DefaultMaxDepth always, and SandboxMaxSteps and SandboxTimeout
// with sandbox. A negative field turns the limit off (zero in the result).
func ResolveLimits(sandbox bool, layers ...Limits) Limits {
	l := Limits{MaxDepth: DefaultMaxDepth}
	if sandbox {
		l.MaxSteps, l.Timeout = SandboxMaxSteps, SandboxTimeout
	}
	for _, x := range layers {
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
	return l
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

// guardEvery is how many Starlark steps pass between a guard's checks of
// MaxDepth and Timeout.
const guardEvery = 256

// timeEvery is how many checks pass between reads of the clock.
const timeEvery = 64

// guard enforces Limits on one call at a time on a Starlark thread,
// through the thread's OnMaxSteps hook. A guard may be armed again for
// the next call once done; it isn't safe for concurrent use.
type guard struct {
	l         Limits
	base      uint64 // the thread's steps when the call began
	baseDepth int
	deadline  time.Time
	checks    int
	hit       error
	fn        func(*starlark.Thread) // check, as the hook
}

// arm sets l on thread for one call; done must follow when it returns.
// Limits with no field set do nothing.
func (g *guard) arm(thread *starlark.Thread, l Limits) {
	g.l, g.hit, g.checks = l, nil, 0
	if l == (Limits{}) {
		return
	}
	g.base, g.baseDepth = thread.Steps, thread.CallStackDepth()
	if l.Timeout > 0 {
		g.deadline = time.Now().Add(l.Timeout)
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
	if g.l == (Limits{}) {
		return err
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
	if g.l.MaxDepth > 0 || g.l.Timeout > 0 {
		n = thread.Steps + guardEvery
	}
	if g.l.MaxSteps > 0 {
		if end := g.base + uint64(g.l.MaxSteps); end < n {
			n = end
		}
	}
	return n
}

func (g *guard) check(thread *starlark.Thread) {
	switch {
	case g.l.MaxSteps > 0 && thread.Steps-g.base >= uint64(g.l.MaxSteps):
		g.hit = stepsError(g.l.MaxSteps)
	case g.l.MaxDepth > 0 && thread.CallStackDepth()-g.baseDepth > g.l.MaxDepth:
		g.hit = depthError(g.l.MaxDepth)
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
