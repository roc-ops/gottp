package macro

import (
	"context"
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
)

// JavaScriptEngine executes JavaScript macros
type JavaScriptEngine struct {
	mu     sync.RWMutex
	macros map[string]string // macro name -> source code, for RegisterMacro
	// blocks are the sources RegisterMacroSource registered, in order.
	// A call runs them all in its VM, so every block's functions exist and
	// a later block's function replaces an earlier one's of the same name
	// (#366), as with Starlark blocks.
	blocks     []string
	ttpContext map[string]interface{}
}

// NewJavaScriptEngine creates a new JavaScript macro engine
func NewJavaScriptEngine() *JavaScriptEngine {
	return &JavaScriptEngine{
		macros:     make(map[string]string),
		ttpContext: make(map[string]interface{}),
	}
}

// RegisterMacro registers a JavaScript macro function
func (e *JavaScriptEngine) RegisterMacro(name, source string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Validate the JavaScript code
	if err := validateJS(source); err != nil {
		return fmt.Errorf("failed to validate JavaScript macro %s: %w", name, err)
	}

	// Store the source
	e.macros[name] = source
	return nil
}

// RegisterMacroSource registers a macro block: every function it defines
// can be run as a macro, with those of the blocks registered before it.
// The block is validated by running it after those blocks, as a call runs
// it, so a top-level let or const that an earlier block declared too
// fails here, not in every call.
func (e *JavaScriptEngine) RegisterMacroSource(source string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateJS(append(e.blocks[:len(e.blocks):len(e.blocks)], source)...); err != nil {
		return fmt.Errorf("failed to validate JavaScript macro source: %w", err)
	}
	e.blocks = append(e.blocks, source)
	return nil
}

// jsBlockTimeout is the longest a JavaScript block's top-level code may
// run when it is registered, as MaxBlockSteps bounds a Starlark block's.
const jsBlockTimeout = 2 * time.Second

// validateJS runs blocks' sources, in order, in a new VM, with the
// load-time _ttp_ (jsLoadTimeTTP) that their top-level code sees when a
// macro call runs them, and returns the first error.
func validateJS(sources ...string) (err error) {
	defer func() {
		if x := recover(); x != nil {
			err = enginePanic(x)
		}
	}()
	vm := goja.New()
	vm.SetMaxCallStackSize(DefaultMaxDepth)
	timer := time.AfterFunc(jsBlockTimeout, func() {
		vm.Interrupt(fmt.Errorf("%w: it ran for %s, gottp's limit, perhaps in a loop that never ends", ErrBlockSteps, jsBlockTimeout))
	})
	defer timer.Stop()
	if err := checkSources(sources...); err != nil {
		return err
	}
	g := newJSGuard(vm, false)
	defer g.release()
	if err := g.guardJoins(); err != nil {
		return err
	}
	if err := vm.Set("_ttp_", jsLoadTimeTTP(vm)); err != nil {
		return err
	}
	for _, source := range sources {
		_, err := g.run(source)
		if e := g.err(); e != nil {
			return e
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// enginePanic is the error of x, a Go panic that came out of goja where
// gottp runs JavaScript (a macro call and a block's validation, which
// recover it), matching ErrEnginePanic: a value goja panics with, not a JavaScript exception a
// script can catch. goja panics so when it compiles a
// pattern its Go regexp took again with regexp2, for a match from past
// 0 or of a string that isn't ASCII, and regexp2 rejects it ([!-[a]):
// the panic ended the host process, with or without the Sandbox
// (PR #997 round 8 M1). The panic's error, if it is one, is wrapped.
//
// The VM isn't used again: each call and each validation makes its own,
// and its guard (release) and the call's memory checks (stops.done) and
// timers are deferred, so they end as on a return. The state goja shares
// between VMs is its built-ins' templates, which a script can't change.
// runtime.Goexit isn't a panic recover sees, and a fatal error (Go's
// stack exhausted, memory) isn't recoverable: the depth limits keep the
// stack from that.
func enginePanic(x any) error {
	if e, ok := x.(error); ok {
		return fmt.Errorf("%w: %w", ErrEnginePanic, e)
	}
	return fmt.Errorf("%w: %v", ErrEnginePanic, x)
}

// ErrEnginePanic is the error (errors.Is) a JavaScript macro call, or a
// block's validation, fails with when goja panics with a Go value
// (enginePanic) rather than throwing (PR #997 round 9 N1).
var ErrEnginePanic = errors.New("goja, the JavaScript engine, panicked")

// ExecuteMacro executes a JavaScript macro function
func (e *JavaScriptEngine) ExecuteMacro(name string, data interface{}, ttpContext map[string]interface{}) (interface{}, error) {
	res, _, err := e.ExecuteMacroArg(name, data, ttpContext)
	return res, err
}

// ExecuteMacroArg is ExecuteMacro that also returns the macro's argument
// as the macro left it, so a caller can keep what a macro changed in place
// and returned nothing for (#188), as a Starlark macro's change is kept.
// ttpContext, or else SetTTPContext's, is the macro's _ttp_ object, as it
// is; it runs with compileLimits.
func (e *JavaScriptEngine) ExecuteMacroArg(name string, data interface{}, ttpContext map[string]interface{}) (result, arg interface{}, err error) {
	e.mu.RLock()
	if ttpContext == nil {
		ttpContext = e.ttpContext
	}
	e.mu.RUnlock()
	return e.call(name, data, func(vm *goja.Runtime, _ *goja.Object) (goja.Value, error) {
		ttpObj := vm.NewObject()
		for k, v := range ttpContext {
			if err := ttpObj.Set(k, e.goToJS(vm, v)); err != nil {
				return nil, fmt.Errorf("failed to set _ttp_ context: %w", err)
			}
		}
		return ttpObj, nil
	}, compileLimits, nil, nil)
}

// ExecuteMacroCall is ExecuteMacroArg for a parse's macro call (#331):
// the macro's _ttp_ holds d's vars and global_vars, read-only, as a
// Starlark macro's do, python_major_version (3) and macro, the block's
// functions; and the call runs with limits, resolved (ResolveLimits).
func (e *JavaScriptEngine) ExecuteMacroCall(name string, data interface{}, d TTPData, limits Limits, b *ParseBudget) (result, arg interface{}, err error) {
	return e.call(name, data, func(vm *goja.Runtime, macros *goja.Object) (goja.Value, error) {
		return jsTTP(vm, e, d, macros)
	}, limits, b, d.KeyOrder)
}

// call runs macro name on data in a new VM: the blocks' sources run, in
// order, with the load-time _ttp_ (empty vars, global_vars and macro, as a
// Starlark block's top-level code sees), then the macro with the _ttp_
// ttp makes, given the blocks' functions. A macro RegisterMacro registered
// by name runs its own source instead.
//
// orders gives the data's dicts their key order and records that of the
// dicts the macro returns (#414); nil sorts.
func (e *JavaScriptEngine) call(name string, data interface{}, ttp func(vm *goja.Runtime, macros *goja.Object) (goja.Value, error), limits Limits, b *ParseBudget, orders *keyorder.Table) (result, arg interface{}, err error) {
	// Find macro source
	e.mu.RLock()
	sources := e.blocks
	if source, ok := e.macros[name]; ok {
		sources = []string{source}
	}
	e.mu.RUnlock()
	if len(sources) == 0 {
		return nil, nil, notFound(name)
	}
	defer func() {
		if x := recover(); x != nil {
			result, arg = nil, nil
			err = fmt.Errorf("failed to call macro function %s: %w", name, enginePanic(x))
		}
	}()

	// A new VM for each call: nothing is shared between calls or parses.
	vm := goja.New()
	// The guard against recursing on Go's stack (#970, #975), first:
	// the memory checks' setup reads built-ins it guards. Each source
	// the call compiles is checked, and without the memory checks its
	// joins are counted.
	g := newJSGuard(vm, limits.Sandbox)
	defer g.release()
	// stops is the memory checks' (jsMemChecks): hit is a limit their
	// joins hit, which fails the call even if the script caught it, and
	// interrupt stops the call through the joins running.
	// With no memory checks, stops is nil (jsStops).
	var stops *jsStops
	if m := b.Meter(); m != nil {
		s, err := jsMemChecks(vm, m, name, limits.Sandbox)
		if err != nil {
			return nil, nil, err
		}
		stops = s
	}
	// The call depth is set once the checks are in: their own setup
	// takes a few calls, and with a MaxDepth under about 10 it overflowed
	// the stack, a call that failed with no message at all (#952 review
	// r952o S2).
	g.stops = stops
	if stops == nil {
		if err := g.guardJoins(); err != nil {
			return nil, nil, err
		}
	}
	if limits.MaxDepth > 0 {
		vm.SetMaxCallStackSize(int(limits.MaxDepth))
	}
	// With the memory checks, the timers and the context reach the VM
	// through ref, which the call clears as it ends: a stopped timer
	// stays in the runtime's timer heap until that is next tidied, and
	// its function held the VM, so all the call made stayed live through
	// the next collection, where a later call's ParseAlloc check took it
	// for its own (#952 round 17). Without them nothing counts what a
	// finished call leaves, and the timers hold the VM as they did
	// before, at no cost of their own (#952 review r952p M3).
	defer stops.done()
	stops.start()
	// The parse's context stops the call too (#363).
	if err := b.Err(); err != nil {
		return nil, nil, fmt.Errorf("failed to call macro function %s: %w", name, err)
	}
	if stops == nil {
		if limits.Timeout > 0 {
			timer := time.AfterFunc(limits.Timeout, func() { vm.Interrupt(timeoutError(limits.Timeout)) })
			defer timer.Stop()
		}
		if b.live() {
			stop := context.AfterFunc(b.ctx, func() { vm.Interrupt(b.Err()) })
			defer stop()
		}
	} else {
		ref := &atomic.Pointer[jsCallRef]{}
		ref.Store(&jsCallRef{vm, stops})
		defer ref.Store(nil)
		if limits.Timeout > 0 {
			timer := time.AfterFunc(limits.Timeout, func() { jsInterrupt(ref, timeoutError(limits.Timeout)) })
			defer timer.Stop()
		}
		if b.live() {
			stop := context.AfterFunc(b.ctx, func() { jsInterrupt(ref, b.Err()) })
			defer stop()
		}
	}
	limitErr := func(err error) error {
		if e := g.err(); e != nil {
			return e
		}
		var so *goja.StackOverflowError
		if errors.As(err, &so) {
			return limits.callLimits().depthError()
		}
		var ie *goja.InterruptedError
		if errors.As(err, &ie) {
			if le, ok := ie.Value().(error); ok {
				return le
			}
		}
		var ex *goja.Exception
		if errors.As(err, &ex) {
			var me *memLimitError
			if errors.As(ex.Unwrap(), &me) {
				return me
			}
			var ce *capError
			if errors.As(ex.Unwrap(), &ce) {
				return ce
			}
		}
		return err
	}

	if err := vm.Set("_ttp_", jsLoadTimeTTP(vm)); err != nil {
		return nil, nil, err
	}
	for _, source := range sources {
		if _, err := g.run(source); err != nil {
			return nil, nil, fmt.Errorf("failed to execute JavaScript macro: %w", limitErr(err))
		}
		if err := stops.err(); err != nil {
			return nil, nil, fmt.Errorf("failed to execute JavaScript macro: %w", err)
		}
		if err := g.err(); err != nil {
			return nil, nil, fmt.Errorf("failed to execute JavaScript macro: %w", err)
		}
	}

	// Get the function. A name the source doesn't define is skipped, as
	// Python TTP skips it; one bound to a value that isn't a function is
	// Python's TypeError, as TTP calls whatever the name holds.
	val := vm.Get(name)
	if val == nil {
		return nil, nil, notFound(name)
	}
	fn, ok := goja.AssertFunction(val)
	if !ok {
		return nil, nil, notCallable(jsTypeName(val))
	}

	ttpVal, err := ttp(vm, jsMacros(vm))
	if err != nil {
		return nil, nil, err
	}
	if err := vm.Set("_ttp_", ttpVal); err != nil {
		return nil, nil, err
	}

	// Convert data to JS value: in the results' key order, a Go map
	// reached twice one object (#409).
	conv := newJSConverter(vm, orders)
	dataVal := conv.toJS(data)
	conv.root, _ = dataVal.(*goja.Object)

	// Call the function
	res, err := fn(goja.Undefined(), dataVal)
	if err == nil {
		err = stops.err()
	}
	if err == nil {
		err = g.err()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to call macro function %s: %w", name, limitErr(err))
	}

	// Convert result back to Go value, writing the objects of Go maps
	// back into them (#409). A value that holds itself fails (#396).
	cyclic := func(err error) error {
		return fmt.Errorf("macro %s: %w", name, err)
	}
	if result, err = conv.toGo(res, false); err != nil {
		return nil, nil, cyclic(err)
	}
	keep := jsKeepsData(result)
	if arg, err = conv.toGo(dataVal, keep); err != nil {
		return nil, nil, cyclic(err)
	}
	if err := conv.flush(); err != nil {
		return nil, nil, cyclic(err)
	}
	if holdsItself(result) || holdsItself(arg) {
		return nil, nil, cyclic(ErrCyclicResult)
	}
	for _, e := range conv.entries {
		if holdsItself(e.m) {
			return nil, nil, cyclic(ErrCyclicResult)
		}
	}
	return result, arg, nil
}

// jsTypeName is the JavaScript type of v, as typeof gives it.
func jsTypeName(v goja.Value) string {
	switch {
	case goja.IsUndefined(v):
		return "undefined"
	case goja.IsNull(v):
		return "null"
	}
	switch v.Export().(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case int64, float64:
		return "number"
	}
	return "object"
}

// goToJS converts a Go value to a JavaScript value, a map's keys sorted
// (#365).
func (e *JavaScriptEngine) goToJS(vm *goja.Runtime, v interface{}) goja.Value {
	return newJSConverter(vm, nil).toJS(v)
}

// SetTTPContext sets the _ttp_ context dictionary
func (e *JavaScriptEngine) SetTTPContext(context map[string]interface{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ttpContext = context
}
