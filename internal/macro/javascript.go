package macro

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"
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
func validateJS(sources ...string) error {
	vm := goja.New()
	vm.SetMaxCallStackSize(DefaultMaxDepth)
	timer := time.AfterFunc(jsBlockTimeout, func() {
		vm.Interrupt(fmt.Errorf("%w: it ran for %s, gottp's limit, perhaps in a loop that never ends", ErrBlockSteps, jsBlockTimeout))
	})
	defer timer.Stop()
	if err := vm.Set("_ttp_", jsLoadTimeTTP(vm)); err != nil {
		return err
	}
	for _, source := range sources {
		if _, err := vm.RunString(source); err != nil {
			return err
		}
	}
	return nil
}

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
	}, compileLimits, nil)
}

// ExecuteMacroCall is ExecuteMacroArg for a parse's macro call (#331):
// the macro's _ttp_ holds d's vars and global_vars, read-only, as a
// Starlark macro's do, python_major_version (3) and macro, the block's
// functions; and the call runs with limits, resolved (ResolveLimits).
func (e *JavaScriptEngine) ExecuteMacroCall(name string, data interface{}, d TTPData, limits Limits, b *ParseBudget) (result, arg interface{}, err error) {
	return e.call(name, data, func(vm *goja.Runtime, macros *goja.Object) (goja.Value, error) {
		return jsTTP(vm, e, d, macros)
	}, limits, b)
}

// call runs macro name on data in a new VM: the blocks' sources run, in
// order, with the load-time _ttp_ (empty vars, global_vars and macro, as a
// Starlark block's top-level code sees), then the macro with the _ttp_
// ttp makes, given the blocks' functions. A macro RegisterMacro registered
// by name runs its own source instead.
func (e *JavaScriptEngine) call(name string, data interface{}, ttp func(vm *goja.Runtime, macros *goja.Object) (goja.Value, error), limits Limits, b *ParseBudget) (result, arg interface{}, err error) {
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

	// A new VM for each call: nothing is shared between calls or parses.
	vm := goja.New()
	if limits.MaxDepth > 0 {
		vm.SetMaxCallStackSize(limits.MaxDepth)
	}
	if limits.Timeout > 0 {
		timer := time.AfterFunc(limits.Timeout, func() { vm.Interrupt(timeoutError(limits.Timeout)) })
		defer timer.Stop()
	}
	// The parse's context stops the call too (#363).
	if err := b.Err(); err != nil {
		return nil, nil, fmt.Errorf("failed to call macro function %s: %w", name, err)
	}
	if b != nil && b.ctx != nil {
		stop := context.AfterFunc(b.ctx, func() { vm.Interrupt(b.Err()) })
		defer stop()
	}
	limitErr := func(err error) error {
		var so *goja.StackOverflowError
		if errors.As(err, &so) {
			return depthError(limits.MaxDepth)
		}
		var ie *goja.InterruptedError
		if errors.As(err, &ie) {
			if le, ok := ie.Value().(error); ok {
				return le
			}
		}
		return err
	}

	if err := vm.Set("_ttp_", jsLoadTimeTTP(vm)); err != nil {
		return nil, nil, err
	}
	for _, source := range sources {
		if _, err := vm.RunString(source); err != nil {
			return nil, nil, fmt.Errorf("failed to execute JavaScript macro: %w", limitErr(err))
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

	// Convert data to JS value
	dataVal := e.goToJS(vm, data)

	// Call the function
	res, err := fn(goja.Undefined(), dataVal)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to call macro function %s: %w", name, limitErr(err))
	}

	// Convert result back to Go value. goja exports an object that holds
	// itself as a Go map that holds itself, which a result can't (#396).
	result, arg = e.jsToGo(res), e.jsToGo(dataVal)
	if holdsItself(result) || holdsItself(arg) {
		return nil, nil, fmt.Errorf("macro %s: %w", name, ErrCyclicResult)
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

// goToJS converts a Go value to a JavaScript value
func (e *JavaScriptEngine) goToJS(vm *goja.Runtime, v interface{}) goja.Value {
	switch val := v.(type) {
	case string:
		return vm.ToValue(val)
	case int:
		return vm.ToValue(val)
	case int64:
		return vm.ToValue(val)
	case float64:
		return vm.ToValue(val)
	case uint64:
		// A counter above int64 (to_int): a number, rounded beyond 2**53.
		return vm.ToValue(float64(val))
	case *big.Int:
		// An int beyond int64 (a JSON var or lookup, a template literal)
		// is a JS number, rounded to the nearest float64, as it was when
		// gottp read such ints as float64. Not a BigInt: JS arithmetic
		// mixing a BigInt with a number throws.
		f, _ := new(big.Float).SetInt(val).Float64()
		return vm.ToValue(f)
	case bool:
		return vm.ToValue(val)
	case []interface{}:
		arr := vm.NewArray()
		for i, item := range val {
			arr.Set(fmt.Sprintf("%d", i), e.goToJS(vm, item))
		}
		return arr
	case []string:
		arr := vm.NewArray()
		for i, item := range val {
			arr.Set(fmt.Sprintf("%d", i), vm.ToValue(item))
		}
		return arr
	case map[string]interface{}:
		// Sorted, as a Starlark macro's dict, so that Object.keys and
		// for...in give one order every time (#365).
		obj := vm.NewObject()
		for _, k := range sortedKeys(val) {
			obj.Set(k, e.goToJS(vm, val[k]))
		}
		return obj
	case nil:
		return goja.Undefined()
	default:
		return vm.ToValue(fmt.Sprintf("%v", v))
	}
}

// jsToGo converts a JavaScript value to a Go value
func (e *JavaScriptEngine) jsToGo(v goja.Value) interface{} {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}

	exported := v.Export()

	// Handle common types
	switch val := exported.(type) {
	case string, int, int64, float64, bool, nil:
		return val
	case []interface{}:
		return val
	case map[string]interface{}:
		return val
	case map[interface{}]interface{}:
		// Convert map[interface{}]interface{} to map[string]interface{}
		result := make(map[string]interface{})
		for k, v := range val {
			result[fmt.Sprintf("%v", k)] = v
		}
		return result
	default:
		return exported
	}
}

// SetTTPContext sets the _ttp_ context dictionary
func (e *JavaScriptEngine) SetTTPContext(context map[string]interface{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ttpContext = context
}
