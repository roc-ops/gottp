package macro

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// ErrMacroNotFound is the error, wrapped, of running a macro name that no
// macro block defines. Python TTP skips such a name; every other macro error
// is a real failure. Test for it with errors.Is (#146).
var ErrMacroNotFound = errors.New("macro not found")

// notFound returns ErrMacroNotFound for name.
func notFound(name string) error {
	return fmt.Errorf("macro %s: %w", name, ErrMacroNotFound)
}

// StarlarkEngine executes Starlark macros
type StarlarkEngine struct {
	predeclared starlark.StringDict
	mu          sync.RWMutex
	// globals holds every top-level name of the registered macro blocks, as
	// Python TTP's macro dict holds every name a block's exec defines; a
	// later block's name replaces an earlier one's.
	globals map[string]starlark.Value
	macros  map[string]string // name -> source, for RegisterMacro
}

// NewStarlarkEngine creates a new Starlark macro engine
func NewStarlarkEngine() *StarlarkEngine {
	predeclared := make(starlark.StringDict)
	// Add _ttp_ dictionary
	predeclared["_ttp_"] = starlark.NewDict(0)
	addPythonBuiltins(predeclared) // #203

	return &StarlarkEngine{
		predeclared: predeclared,
		globals:     make(map[string]starlark.Value),
		macros:      make(map[string]string),
	}
}

// LoadStarlarkSource runs a macro block's source with predeclared and
// returns its globals, as Python TTP's load_python_exec runs a <macro>
// block. Python resolves names only when a function runs, so a name the
// block uses but never defines is bound in predeclared to a value that
// raises NameError when the macro uses it, and the block's other functions
// still load. The error is a syntax.Error or resolve.ErrorList for source
// that doesn't compile (Python TTP's SyntaxError: it logs it and skips the
// block) and a *starlark.EvalError when the block's top-level code raises
// (Python TTP's parse fails).
func LoadStarlarkSource(source string, predeclared starlark.StringDict) (starlark.StringDict, error) {
	thread := &starlark.Thread{Name: "macro"}
	globals, err := starlark.ExecFileOptions(syntax.LegacyFileOptions(), thread, "<macro>", source, predeclared)
	var errs resolve.ErrorList
	if err == nil || !errors.As(err, &errs) {
		return globals, err
	}
	var undefined []string
	for _, e := range errs {
		name, ok := strings.CutPrefix(e.Msg, "undefined: ")
		if !ok {
			return nil, err
		}
		name, _, _ = strings.Cut(name, " ")
		undefined = append(undefined, name)
	}
	for _, name := range undefined {
		if _, ok := predeclared[name]; !ok {
			predeclared[name] = undefinedName(name)
		}
	}
	return starlark.ExecFileOptions(syntax.LegacyFileOptions(), thread, "<macro>", source, predeclared)
}

// CheckStarlarkSource loads a Starlark macro block on its own and returns
// its error, if any (see LoadStarlarkSource): raised reports whether the
// block's top-level code raised, which fails Python TTP's template load,
// rather than failing to compile, which TTP logs, skipping the block.
func CheckStarlarkSource(source string) (raised bool, err error) {
	predeclared := PythonBuiltins() // round, isinstance, ... (#203)
	predeclared["_ttp_"] = starlark.NewDict(0)
	_, err = LoadStarlarkSource(source, predeclared)
	var ee *starlark.EvalError
	return errors.As(err, &ee), err
}

// IsKeyError reports whether err, a macro's error, is Starlark's form of a
// Python KeyError: a missing dict key read with d[k] or d.pop(k). Python
// TTP's match variable functions catch a KeyError (ttp.py check_matches).
func IsKeyError(err error) bool {
	var ee *starlark.EvalError
	if !errors.As(err, &ee) {
		return false
	}
	if ee.Msg == "pop: missing key" {
		return true
	}
	return strings.HasPrefix(ee.Msg, "key ") && strings.HasSuffix(ee.Msg, " not in dict")
}

// undefinedName stands for a name a macro block uses but doesn't define:
// using it raises Python's NameError.
type undefinedName string

var (
	_ starlark.Callable  = undefinedName("")
	_ starlark.HasAttrs  = undefinedName("")
	_ starlark.Mapping   = undefinedName("")
	_ starlark.HasBinary = undefinedName("")
)

func (u undefinedName) err() error {
	return fmt.Errorf("NameError: name '%s' is not defined", string(u))
}
func (u undefinedName) String() string        { return string(u) }
func (u undefinedName) Type() string          { return "undefined" }
func (u undefinedName) Freeze()               {}
func (u undefinedName) Truth() starlark.Bool  { return starlark.True }
func (u undefinedName) Hash() (uint32, error) { return 0, u.err() }
func (u undefinedName) Name() string          { return string(u) }
func (u undefinedName) CallInternal(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return nil, u.err()
}
func (u undefinedName) Attr(string) (starlark.Value, error) { return nil, u.err() }
func (u undefinedName) AttrNames() []string                 { return nil }
func (u undefinedName) Get(starlark.Value) (starlark.Value, bool, error) {
	return nil, false, u.err()
}
func (u undefinedName) Binary(syntax.Token, starlark.Value, starlark.Side) (starlark.Value, error) {
	return nil, u.err()
}

// RegisterMacro registers a Starlark macro function
func (e *StarlarkEngine) RegisterMacro(name, source string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	globals, err := LoadStarlarkSource(source, e.predeclared)
	if err != nil {
		return fmt.Errorf("failed to compile Starlark macro %s: %w", name, err)
	}
	if _, ok := globals[name]; !ok && len(globals) > 0 {
		return fmt.Errorf("function %s not found in macro source", name)
	}
	for k, v := range globals {
		e.globals[k] = v
	}
	e.macros[name] = source
	return nil
}

// RegisterMacroSource registers a macro block: every name it defines can be
// run as a macro.
func (e *StarlarkEngine) RegisterMacroSource(source string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	globals, err := LoadStarlarkSource(source, e.predeclared)
	if err != nil {
		return fmt.Errorf("failed to validate Starlark macro source: %w", err)
	}
	for k, v := range globals {
		e.globals[k] = v
	}
	return nil
}

// ExecuteMacroStarlark executes a Starlark macro on already-converted Starlark data
// This avoids Go↔Starlark conversion overhead when chaining macros
func (e *StarlarkEngine) ExecuteMacroStarlark(name string, dataVal starlark.Value, ttpContext map[string]interface{}) (starlark.Value, error) {
	return e.ExecuteMacroStarlarkOn(nil, name, dataVal, ttpContext)
}

// ExecuteMacroStarlarkOn is ExecuteMacroStarlark on a given thread, so a
// caller running several macros on one record can reuse one thread (and
// its call stack) for all of them. A nil thread runs on a new one. A name
// no block defines fails with ErrMacroNotFound.
func (e *StarlarkEngine) ExecuteMacroStarlarkOn(thread *starlark.Thread, name string, dataVal starlark.Value, ttpContext map[string]interface{}) (starlark.Value, error) {
	if thread == nil {
		thread = &starlark.Thread{Name: "macro"}
	}
	if ttpContext != nil {
		e.SetTTPContext(ttpContext)
	}
	e.mu.RLock()
	fn, ok := e.globals[name]
	e.mu.RUnlock()
	if !ok {
		return nil, notFound(name)
	}
	callable, ok := fn.(starlark.Callable)
	if !ok {
		// Python TTP calls whatever the name holds.
		return nil, fmt.Errorf("TypeError: '%s' object is not callable", fn.Type())
	}
	result, err := starlark.Call(thread, callable, starlark.Tuple{dataVal}, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to call macro function %s: %w", name, err)
	}
	return result, nil
}

// ExecuteMacro executes a Starlark macro function
func (e *StarlarkEngine) ExecuteMacro(name string, data interface{}, ttpContext map[string]interface{}) (interface{}, error) {
	result, err := e.ExecuteMacroStarlarkOn(nil, name, e.goToStarlark(data), ttpContext)
	if err != nil {
		return nil, err
	}
	return e.starlarkToGo(result), nil
}

// SetTTPContext sets the _ttp_ context dictionary
func (e *StarlarkEngine) SetTTPContext(context map[string]interface{}) {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Convert Go map to Starlark dict
	ttpDict := starlark.NewDict(len(context))
	for k, v := range context {
		key := starlark.String(k)
		value := e.goToStarlark(v)
		ttpDict.SetKey(key, value)
	}
	e.predeclared["_ttp_"] = ttpDict
}

// GoToStarlark converts a Go value to a Starlark value (public for optimization)
func (e *StarlarkEngine) GoToStarlark(v interface{}) starlark.Value {
	return e.goToStarlark(v)
}

// StarlarkToGo converts a Starlark value to a Go value (public for optimization)
func (e *StarlarkEngine) StarlarkToGo(v starlark.Value) interface{} {
	return e.starlarkToGo(v)
}

// goToStarlark converts a Go value to a Starlark value
func (e *StarlarkEngine) goToStarlark(v interface{}) starlark.Value {
	switch val := v.(type) {
	case string:
		return starlark.String(val)
	case int:
		return starlark.MakeInt(val)
	case int64:
		return starlark.MakeInt64(val)
	case float64:
		return starlark.Float(val)
	case bool:
		return starlark.Bool(val)
	case []interface{}:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = e.goToStarlark(item)
		}
		return starlark.NewList(list)
	case []map[string]interface{}:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = e.goToStarlark(item)
		}
		return starlark.NewList(list)
	case []string:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = starlark.String(item)
		}
		return starlark.NewList(list)
	case map[string]interface{}:
		dict := starlark.NewDict(len(val))
		for k, v := range val {
			dict.SetKey(starlark.String(k), e.goToStarlark(v))
		}
		return dict
	case nil:
		return starlark.None
	default:
		return starlark.String(fmt.Sprintf("%v", v))
	}
}

// starlarkToGo converts a Starlark value to a Go value
func (e *StarlarkEngine) starlarkToGo(v starlark.Value) interface{} {
	switch val := v.(type) {
	case starlark.String:
		return string(val)
	case starlark.Int:
		if i, ok := val.Int64(); ok {
			return i
		}
		return val.String()
	case starlark.Float:
		return float64(val)
	case starlark.Bool:
		return bool(val)
	case starlark.Tuple:
		// A tuple is a list in Python TTP's JSON results (#146).
		result := make([]interface{}, len(val))
		for i, item := range val {
			result[i] = e.starlarkToGo(item)
		}
		return result
	case *starlark.List:
		result := make([]interface{}, val.Len())
		iter := val.Iterate()
		defer iter.Done()
		var item starlark.Value
		i := 0
		for iter.Next(&item) {
			result[i] = e.starlarkToGo(item)
			i++
		}
		return result
	case *starlark.Dict:
		result := make(map[string]interface{})
		for _, item := range val.Items() {
			key, ok := item[0].(starlark.String)
			if !ok {
				key = starlark.String(item[0].String())
			}
			result[string(key)] = e.starlarkToGo(item[1])
		}
		return result
	case starlark.NoneType:
		return nil
	default:
		return val.String()
	}
}

// GoMacroFunc represents a native Go macro function
// Uses the same signature as group functions for consistency:
// - data: the match data to process
// - args: function arguments (currently unused for macros, but available for future use)
// - kwargs: keyword arguments including template variables (available via _ttp_ context)
// Returns: (processed data, keep flag, error)
//   - keep: false means filter out this match, true means keep it
type GoMacroFunc func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// MacroRegistry manages macros for different languages
type MacroRegistry struct {
	starlark   *StarlarkEngine
	javascript *JavaScriptEngine
	python     PythonEngineInterface
	goMacros   map[string]GoMacroFunc // native Go macros
	mu         sync.RWMutex
}

// PythonEngineInterface defines the interface for Python macro engines
// This allows for optional Python support via build tags
type PythonEngineInterface interface {
	RegisterMacro(name, source string) error
	RegisterMacroSource(source string) error
	ExecuteMacro(name string, data interface{}, ttpContext map[string]interface{}) (interface{}, error)
	SetTTPContext(context map[string]interface{})
}

// NewMacroRegistry creates a new macro registry
func NewMacroRegistry() *MacroRegistry {
	reg := &MacroRegistry{
		starlark:   NewStarlarkEngine(),
		javascript: NewJavaScriptEngine(),
		goMacros:   make(map[string]GoMacroFunc),
	}
	reg.initPythonEngine()
	return reg
}

// initPythonEngine initializes the Python engine if available
func (r *MacroRegistry) initPythonEngine() {
	// This will be set by build tag-specific code
	// For now, use stub if Python support not compiled in
	r.python = NewPythonEngineStub()
}

// RegisterMacro registers a macro in the specified language
func (r *MacroRegistry) RegisterMacro(language, name, source string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	switch language {
	case "starlark", "":
		// If name is empty, register as source block
		if name == "" {
			return r.starlark.RegisterMacroSource(source)
		}
		return r.starlark.RegisterMacro(name, source)
	case "javascript", "js":
		// If name is empty, register as source block
		if name == "" {
			return r.javascript.RegisterMacroSource(source)
		}
		return r.javascript.RegisterMacro(name, source)
	case "python", "py":
		// If name is empty, register as source block
		if name == "" {
			return r.python.RegisterMacroSource(source)
		}
		return r.python.RegisterMacro(name, source)
	default:
		return fmt.Errorf("unsupported macro language: %s", language)
	}
}

// RegisterGoMacro registers a native Go macro function
// This allows users to register Go functions as macros for high-performance execution
func (r *MacroRegistry) RegisterGoMacro(name string, fn GoMacroFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.goMacros[name] = fn
}

// HasGoMacro checks if a native Go macro exists
func (r *MacroRegistry) HasGoMacro(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.goMacros[name]
	return ok
}

// ExecuteMacro executes a macro in the specified language
func (r *MacroRegistry) ExecuteMacro(language, name string, data interface{}, ttpContext map[string]interface{}) (interface{}, error) {
	r.mu.RLock()

	// PRIORITY: Check native Go macros first (fastest, no conversion overhead)
	if goMacro, ok := r.goMacros[name]; ok {
		r.mu.RUnlock()

		// Convert data to map[string]interface{} if needed
		dataMap, ok := data.(map[string]interface{})
		if !ok {
			//lint:ignore ST1005 starts with a proper noun
			return nil, fmt.Errorf("Go macro %s requires map[string]interface{} data", name)
		}

		// Execute native Go macro (no conversion overhead!)
		result, keep, err := goMacro(dataMap, nil, ttpContext)
		if err != nil {
			//lint:ignore ST1005 starts with a proper noun
			return nil, fmt.Errorf("Go macro %s failed: %w", name, err)
		}

		// Handle keep flag (false means filter out this match)
		// Return false (bool) to signal filtering, matching Starlark macro behavior
		if !keep {
			return false, nil
		}

		return result, nil
	}

	r.mu.RUnlock()

	// Fall back to language-based macros (Starlark/Python/JS)
	switch language {
	case "starlark", "":
		return r.starlark.ExecuteMacro(name, data, ttpContext)
	case "javascript", "js":
		return r.javascript.ExecuteMacro(name, data, ttpContext)
	case "python", "py":
		return r.python.ExecuteMacro(name, data, ttpContext)
	default:
		return nil, fmt.Errorf("unsupported macro language: %s", language)
	}
}

// GetStarlarkEngine returns the Starlark engine for optimized macro chaining
func (r *MacroRegistry) GetStarlarkEngine() *StarlarkEngine {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.starlark
}

// SetTTPContext sets the _ttp_ context for all macro engines
func (r *MacroRegistry) SetTTPContext(context map[string]interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starlark.SetTTPContext(context)
	r.javascript.SetTTPContext(context)
	if r.python != nil {
		r.python.SetTTPContext(context)
	}
}
