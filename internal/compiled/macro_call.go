package compiled

import (
	"fmt"

	"github.com/roc-ops/gottp/internal/macro"
	"go.starlark.net/starlark"
)

// Macro lookup for one parse.
//
// A Runtime's macro registry is shared by every parse of the template, so
// nothing a single parse brings is put on it: the parse's own Go macros
// (ParseOptions.Functions.Macro, #85) are looked up first, by goMacro, and
// the Starlark macros run in a module of the parse's own (starlarkMacros,
// #190), with the parse's _ttp_ (#206).

// goMacro returns the native Go macro name: the parse's
// (ParseOptions.Functions.Macro) first, then the registry's
// (CompileOptions.Functions.Macro and GetMacroRegistry().RegisterGoMacro).
func (r *Runtime) goMacro(name string) (macro.GoMacroFunc, bool) {
	if r.runtimeFunctions != nil {
		if fn, ok := r.runtimeFunctions.Macro[name]; ok {
			return fn, true
		}
	}
	return r.macroRegistry.GoMacro(name)
}

// starlarkMacros returns the parse's Starlark macros: the template's macro
// blocks, run for this parse on first use (macro.StarlarkModule), so the
// parse's macros may change the blocks' globals without another parse
// seeing it. A Runtime not made by beginParse gets a new module each call.
func (r *Runtime) starlarkMacros() (*macro.StarlarkModule, error) {
	if r.starlarkModule != nil {
		return r.starlarkModule, nil
	}
	ttp := func() starlark.Value { return macro.NewTTPDict(r.ttpData()) }
	m, err := r.macroRegistry.GetStarlarkEngine().NewModule(ttp)
	if err != nil {
		return nil, err
	}
	m.SetLimits(r.callLimits())
	m.SetBudget(r.parseBudget)
	if r.raised != nil { // a per-parse copy (beginParse)
		r.starlarkModule = m
	}
	return m, nil
}

// ttpData is the data of a parse's macros' _ttp_ (#206, #331).
func (r *Runtime) ttpData() macro.TTPData {
	return macro.TTPData{
		Vars:       r.ttpVars,
		GlobalVars: func() map[string]interface{} { return r.recordedVars },
	}
}

// SetMacroLimits sets the template's macro limits (CompileOptions
// MacroLimits), unresolved: each macro call of a parse runs with them,
// under the parse's ParseOptions.MacroLimits (callLimits). Call it before
// the Runtime parses.
func (r *Runtime) SetMacroLimits(l macro.Limits) { r.macroLimits = l }

// callLimits are the limits of the parse's macro calls (#330): the
// parse's, over the template's, over the defaults (macro.ResolveLimits),
// which the Sandbox option tightens.
func (r *Runtime) callLimits() macro.Limits {
	return macro.ResolveLimits(r.policy().Enabled, r.macroLimits, r.parseMacroLimits)
}

// ttpVars are a macro's _ttp_["vars"], as TTP's parser vars: the variables
// of the input being parsed (or parsed last), else the parse's merged vars.
func (r *Runtime) ttpVars() map[string]interface{} {
	if r.lastDatumVars != nil {
		return r.lastDatumVars
	}
	if r.outputVars != nil {
		return r.outputVars
	}
	if r.compiled != nil {
		return r.compiled.Vars
	}
	return nil
}

// execMacro runs macro name of language lang on data and returns its
// result and its argument as the macro left it (#188): a Go macro of the
// name first (goMacro), then the template's macro of the language.
func (r *Runtime) execMacro(lang, name string, data interface{}) (result, arg interface{}, err error) {
	if fn, ok := r.goMacro(name); ok {
		result, err = macro.RunGoMacro(name, fn, data, nil)
		return result, data, err
	}
	if lang == "starlark" || lang == "" {
		m, err := r.starlarkMacros()
		if err != nil {
			return nil, nil, err
		}
		sv := m.GoToStarlark(data)
		res, err := m.ExecuteMacroStarlarkOn(nil, name, sv)
		if err != nil {
			return nil, nil, err
		}
		if result, err = m.StarlarkToGo(res); err != nil {
			return nil, nil, fmt.Errorf("macro %s: %w", name, err)
		}
		if arg, err = m.StarlarkToGo(sv); err != nil {
			return nil, nil, fmt.Errorf("macro %s: %w", name, err)
		}
		return result, arg, nil
	}
	return r.macroRegistry.ExecuteMacroCall(lang, name, data, r.ttpData(), r.callLimits(), r.parseBudget)
}

// pythonMacroCall returns the error of a call of macro name, which a
// <macro language="python"> block defines (#104): gottp can't run it, so
// the call fails the parse, whichever block comes first and whichever
// engine runs the template's other macros. A Go macro of the name runs
// instead (goMacro), as it does over any macro block's, so a Go port of a
// Python macro may keep its name.
func (r *Runtime) pythonMacroCall(name string) error {
	if !r.pythonMacros[name] {
		return nil
	}
	if _, ok := r.goMacro(name); ok {
		return nil
	}
	return fmt.Errorf("macro %s is defined in a <macro language=\"python\"> block: %w", name, macro.ErrPythonMacro)
}

// pythonNotFound returns err, the error of running macro name, as it fails
// the parse while the template has a <macro language="python"> block: a
// name no block gottp runs defines (macro.ErrMacroNotFound, which a parse
// otherwise skips, as TTP does) might be one the Python block binds in a
// way PythonDefNames doesn't see (f = lambda ...), so it fails with
// macro.ErrPythonMacro rather than being skipped silently.
func (r *Runtime) pythonNotFound(name string, err error) error {
	if r.hasPythonMacros && macroErrorIsNotFound(err) {
		return fmt.Errorf("no macro block gottp runs defines macro %s, and the template has a <macro language=\"python\"> block, which may: %w", name, macro.ErrPythonMacro)
	}
	return err
}

// macroKeepsData reports whether a group macro's result, as a Go value,
// keeps the data it got, as TTP's `res in [True, None]` does
// (starlarkKeepsData).
func macroKeepsData(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return x
	case int:
		return x == 1
	case int64:
		return x == 1
	case float64:
		return x == 1
	}
	return false
}
