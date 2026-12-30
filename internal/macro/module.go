package macro

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"strings"

	"go.starlark.net/starlark"
)

// StarlarkModule is one parse's run of a StarlarkEngine's macro blocks.
// Python TTP runs a template's <macro> blocks once, and its macros may then
// change the blocks' globals: a counter, a cache, a shared default record
// (#190). A StarlarkEngine is shared by every parse of a compiled template,
// so its own globals stay frozen, and each parse runs the blocks again in a
// module of its own: the parse's macros change only the module's globals,
// never another parse's.
//
// A module belongs to one parse and is not safe for concurrent use.
type StarlarkModule struct {
	engine  *StarlarkEngine
	globals map[string]starlark.Value
	// limits bound each macro call (SetLimits), with guard.
	limits Limits
	budget *ParseBudget
	guard  guard
}

// SetLimits sets the limits of the module's macro calls, resolved
// (ResolveLimits). A new module has DefaultMaxDepth only.
func (m *StarlarkModule) SetLimits(l Limits) { m.limits = l }

// SetBudget sets the parse's budget, which the module's macro calls share
// (nil for none).
func (m *StarlarkModule) SetBudget(b *ParseBudget) { m.budget = b }

// starlarkBlock is a registered macro block: its program, and the globals
// of its run at registration when every parse may share them (shared).
type starlarkBlock struct {
	prog   *starlark.Program
	shared starlark.StringDict
}

// newStarlarkBlock returns the block of prog, compiled from source, whose
// run at registration gave globals. A parse can share those globals, and
// skip running the block again, when none of them can be changed: every
// one is a function, a built-in or an immutable value (not a dict, list or
// set, not a function with such a default or a closure), since Starlark,
// like Python without a global statement, gives a function no way to
// rebind a global. The block must not read _ttp_, which differs from parse
// to parse.
func newStarlarkBlock(prog *starlark.Program, source string, globals starlark.StringDict) starlarkBlock {
	b := starlarkBlock{prog: prog}
	if strings.Contains(source, "_ttp_") {
		return b
	}
	for _, v := range globals {
		if !immutable(v) {
			return b
		}
	}
	b.shared = globals
	return b
}

// immutable reports whether nothing can change v (see newStarlarkBlock).
func immutable(v starlark.Value) bool {
	switch v := v.(type) {
	case starlark.NoneType, starlark.Bool, starlark.Int, starlark.Float, starlark.String, starlark.Bytes, *starlark.Builtin, *pyTypeObj:
		return true
	case starlark.Tuple:
		for _, x := range v {
			if !immutable(x) {
				return false
			}
		}
		return true
	case *starlark.Function:
		if v.NumFreeVars() > 0 {
			return false
		}
		for i := 0; i < v.NumParams(); i++ {
			if d := v.ParamDefault(i); d != nil && !immutable(d) {
				return false
			}
		}
		return true
	}
	return false
}

// NewModule runs the engine's macro blocks, in the order they were
// registered, with ttp's value as their _ttp_ (an empty dict when ttp is
// nil; see NewTTPDict), and returns their globals as a module. A block
// whose globals every parse can share (newStarlarkBlock) isn't run again,
// and ttp is called only when a block is. The blocks' top-level code sees
// a _ttp_ from NewTTPDict as TTP's top-level code sees its _ttp_ when it
// loads the template, with empty vars, global_vars and macro; the macros
// see the parse's. A block's top-level code that raises fails it: it ran
// once already at the compile, with the same _ttp_, so this is code that
// differs from run to run.
func (e *StarlarkEngine) NewModule(ttp func() starlark.Value) (*StarlarkModule, error) {
	e.mu.RLock()
	blocks := e.blocks
	all := e.globals
	var predeclared starlark.StringDict
	for _, b := range blocks {
		if b.shared == nil {
			predeclared = make(starlark.StringDict, len(e.predeclared)+1)
			for k, v := range e.predeclared {
				predeclared[k] = v
			}
			break
		}
	}
	e.mu.RUnlock()
	if predeclared == nil {
		// Every block's globals can be shared: they are the engine's.
		return &StarlarkModule{engine: e, globals: all, limits: Limits{MaxDepth: DefaultMaxDepth}}, nil
	}
	var ttpValue starlark.Value = starlark.NewDict(0)
	if ttp != nil {
		ttpValue = ttp()
	}
	predeclared["_ttp_"] = ttpValue
	// The blocks' top-level code sees TTP's load-time _ttp_; the macros,
	// when they run, see the parse's.
	t, _ := ttpValue.(*ttpDict)
	if t != nil {
		t.loading = true
	}
	m := &StarlarkModule{engine: e, globals: make(map[string]starlark.Value), limits: Limits{MaxDepth: DefaultMaxDepth}}
	for _, b := range blocks {
		globals := b.shared
		if globals == nil {
			var err error
			e.runs.Add(1)
			if globals, err = initBlock(b.prog, predeclared); err != nil {
				return nil, fmt.Errorf("macro block failed: %w", err)
			}
		}
		for k, v := range globals {
			m.globals[k] = v
		}
	}
	if t != nil {
		t.loading = false
		t.setMacros(m.globals)
	}
	return m, nil
}

// ExecuteMacroStarlarkOn is StarlarkEngine.ExecuteMacroStarlarkOn on the
// module's globals, with the module's limits.
func (m *StarlarkModule) ExecuteMacroStarlarkOn(thread *starlark.Thread, name string, dataVal starlark.Value) (starlark.Value, error) {
	return callMacro(thread, name, m.globals[name], dataVal, m.limits, m.budget, &m.guard)
}

// ExecuteMacro runs macro name on data, a Go value, and returns its result
// as a Go value.
func (m *StarlarkModule) ExecuteMacro(name string, data interface{}) (interface{}, error) {
	res, err := m.ExecuteMacroStarlarkOn(nil, name, m.engine.goToStarlark(data))
	if err != nil {
		return nil, err
	}
	return macroResult(name, res)
}

// GoToStarlark converts a Go value to a Starlark value.
func (m *StarlarkModule) GoToStarlark(v interface{}) starlark.Value { return m.engine.goToStarlark(v) }

// GoToStarlarkOrdered is GoToStarlark with each map's keys in ko's order
// (#414).
func (m *StarlarkModule) GoToStarlarkOrdered(v interface{}, ko *keyorder.Table) starlark.Value {
	c := Converter{orders: ko}
	return c.ToStarlark(v)
}

// StarlarkToGoOrdered is StarlarkToGo recording each dict's key order in
// ko (#414).
func (m *StarlarkModule) StarlarkToGoOrdered(v starlark.Value, ko *keyorder.Table) (interface{}, error) {
	c := Converter{orders: ko}
	return c.ToGo(v)
}

// StarlarkToGo converts a Starlark value to a Go value. A value that holds
// itself fails with ErrCyclicResult.
func (m *StarlarkModule) StarlarkToGo(v starlark.Value) (interface{}, error) {
	return m.engine.starlarkToGo(v)
}

// callMacro calls fn, the value of the macro name (nil when no block
// defines it, which fails with ErrMacroNotFound), on dataVal, on thread (a
// new one when nil), with limits (resolved) and the parse's budget b (nil
// for none), enforced by g (a new guard when nil).
func callMacro(thread *starlark.Thread, name string, fn starlark.Value, dataVal starlark.Value, limits Limits, b *ParseBudget, g *guard) (starlark.Value, error) {
	if fn == nil {
		return nil, notFound(name)
	}
	if err := b.Err(); err != nil {
		return nil, fmt.Errorf("failed to call macro function %s: %w", name, err)
	}
	if thread == nil {
		thread = &starlark.Thread{Name: "macro"}
	}
	callable, ok := fn.(starlark.Callable)
	if !ok {
		// Python TTP calls whatever the name holds.
		return nil, notCallable(fn.Type())
	}
	if g == nil {
		g = &guard{}
	}
	g.arm(thread, limits, b)
	setMemory(thread, b.Meter(), name)
	result, err := starlark.Call(thread, callable, starlark.Tuple{dataVal}, nil)
	if err = g.done(thread, err); err != nil {
		return nil, fmt.Errorf("failed to call macro function %s: %w", name, nameError(err))
	}
	return result, nil
}
