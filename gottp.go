package gottp

import (
	"fmt"

	"github.com/roc-ops/gottp/api/python"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/validator"
	"github.com/roc-ops/gottp/internal/yang"
)

// ValidateTemplate runs a basic check on a template string: it returns an
// error only when the text has no <template> or <group> tag (or <g> or
// <grp>, TTP's short names for <group>). It does not
// find the errors CompileTemplate finds (see issue #245); use
// CompileTemplate and GetWarnings to check a template.
func ValidateTemplate(templateStr string) error {
	v := validator.NewValidator()
	result := v.ValidateTemplateString(templateStr, "")
	if !result.Valid {
		if len(result.Errors) > 0 {
			return result.Errors[0]
		}
		return fmt.Errorf("template validation failed")
	}
	return nil
}

// CompileTemplate compiles a TTP template text into a CompiledTemplate.
//
// The compiled template is immutable and stateless, allowing it to be used
// repeatedly without reset. It can be safely shared across goroutines.
//
// Example:
//
//	template := `<group name="test">{{ value }}</group>`
//	compiled, err := gottp.CompileTemplate(template)
//	if err != nil {
//		// handle error
//	}
func CompileTemplate(templateText string) (*CompiledTemplate, error) {
	ct, err := compiler.CompileText(templateText)
	if err != nil {
		return nil, err
	}
	return newCompiledTemplate(ct), nil
}

// CompileOptions contains options for template compilation.
// Functions registered here are baked into the compiled template and available
// for all subsequent Parse() calls without needing to pass them in ParseOptions.
//
// Precedence: built-in functions < CompileOptions functions < ParseOptions functions
type CompileOptions struct {
	// Functions provides custom functions baked into the compiled template,
	// organized by scope. These functions are available for all Parse() calls
	// and can be overridden per-parse via ParseOptions.Functions.
	Functions *Functions
}

// CompileTemplateWithOptions compiles a TTP template text with compile-time options.
//
// Functions provided in CompileOptions are baked into the compiled template
// and available for all subsequent Parse() calls. They can be overridden
// per-parse via ParseOptions.Functions.
//
// Precedence for function resolution:
//   - built-in functions (lowest)
//   - CompileOptions.Functions (middle)
//   - ParseOptions.Functions (highest, per-parse)
//
// Example:
//
//	compiled, err := gottp.CompileTemplateWithOptions(template, &gottp.CompileOptions{
//		Functions: &gottp.Functions{
//			Match: map[string]gottp.MatchFunc{
//				"custom_transform": myTransformFunc,
//			},
//		},
//	})
func CompileTemplateWithOptions(templateText string, options *CompileOptions) (*CompiledTemplate, error) {
	ct, err := compiler.CompileText(templateText)
	if err != nil {
		return nil, err
	}

	result := newCompiledTemplate(ct)

	// Convert and store compile-time functions
	if options != nil && options.Functions != nil {
		result.compileFunctions = convertFunctions(options.Functions)
		if err := compiler.CheckCustomAttrCalls(ct, func(name string) bool {
			_, ok := result.compileFunctions.Group[name]
			return ok
		}); err != nil {
			return nil, fmt.Errorf("failed to compile template: %w", err)
		}
		if err := compiler.CheckCustomOutputAttrCalls(ct, func(name string) bool {
			_, ok := result.compileFunctions.Output[name]
			return ok
		}); err != nil {
			return nil, fmt.Errorf("failed to compile template: %w", err)
		}
		dropProvidedUnknownWarnings(ct, result.compileFunctions)
	}

	return result, nil
}

// dropProvidedUnknownWarnings removes the compile warnings about unknown
// function names that fns provides.
func dropProvidedUnknownWarnings(ct *compiler.CompiledTemplate, fns *compiled.RuntimeFunctions) {
	provided := func(u compiler.UnknownCall) bool {
		var ok bool
		switch u.Scope {
		case compiler.ScopeMatch:
			_, ok = fns.Match[u.Name]
		case compiler.ScopeGroup:
			_, ok = fns.Group[u.Name]
		case compiler.ScopeInput:
			_, ok = fns.Input[u.Name]
		case compiler.ScopeOutput:
			_, ok = fns.Output[u.Name]
		}
		return ok
	}
	drop := make(map[string]bool)
	for _, u := range ct.UnknownCalls() {
		if provided(u) {
			drop[u.Warning] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	kept := ct.Warnings[:0]
	for _, w := range ct.Warnings {
		if !drop[w] {
			kept = append(kept, w)
		}
	}
	ct.Warnings = kept
}

// CompiledTemplate is a stateless, immutable compiled template.
//
// Once compiled, a template can be used to parse multiple inputs without
// any state resets. The Parse() method is safe for concurrent use from
// multiple goroutines, though each goroutine should create its own Runtime
// instance (which happens automatically in Parse()).
//
// Compiled templates can be saved with SaveCompiledTemplate and loaded
// again with LoadCompiledTemplate.
type CompiledTemplate struct {
	compiled         *compiler.CompiledTemplate
	compileFunctions *compiled.RuntimeFunctions // compile-time custom function overrides from CompileOptions
	// pipelines holds the group pipelines every parse of this template
	// shares (built on first use); nil (a CompiledTemplate built by hand)
	// gives every parse its own.
	pipelines *compiled.PipelineCache
}

func newCompiledTemplate(ct *compiler.CompiledTemplate) *CompiledTemplate {
	return &CompiledTemplate{compiled: ct, pipelines: compiled.NewPipelineCache()}
}

// GetWarnings returns the compile warnings: problems that don't stop the
// template from compiling, such as an unknown function name (skipped), a
// Python TTP function gottp doesn't support (skipped), a "|" inside quotes
// that splits a function chain, or a macro block that failed to compile as
// Starlark (skipped).
func (ct *CompiledTemplate) GetWarnings() []string {
	if ct.compiled == nil {
		return []string{}
	}
	return ct.compiled.Warnings
}

// ParseResult contains the parsed results and validation results
type ParseResult struct {
	Data             interface{}                          // Parsed data
	ValidationResults map[string]*yang.ValidationResult // YANG validation results by group name
	SourceMap        *SourceMap                          // Source map tracking input positions to results (optional)
	KeyFields        map[string][]string                // group name -> key field names (from keys= attribute on <group>)
}

// SourceMap tracks which parts of input text matched which template patterns
type SourceMap struct {
	// Inputs maps an input's name to its source map. When several
	// <input load="text"> tags share a name (or have none), each tag's
	// data is an input of its own: the first is keyed by the name, the
	// i-th after it by the name, a NUL and i ("Default_Input\x001").
	Inputs map[string]*InputSourceMap
}

// InputSourceMap contains source mapping for a single input
type InputSourceMap struct {
	Lines []*LineMapping // one entry per input line
}

// LineMapping represents the mapping for a single line of input
type LineMapping struct {
	LineNumber int            // 0-indexed line number
	Matched    bool           // whether this line matched
	Matches    []*MatchMapping // matches on this line
}

// MatchMapping represents a single match on a line
type MatchMapping struct {
	StartCol     int                    // start column (0-indexed)
	EndCol       int                    // end column (exclusive)
	GroupName    string                 // group name that matched
	PatternIndex int                    // pattern index within group
	Variables    map[string]*VarRange   // variable name -> character range
	// ResultPath is the path in the result structure (e.g., "interfaces[0]");
	// a ".", "*" or "\" inside a key is escaped with "\". A top group with
	// output= saves its records (and its child groups') in an item of its
	// own in the input's result, so their paths are relative to that item.
	// The path's first key, the top group's name, tells the items apart;
	// two top groups with the same name, only one with output=, both get
	// paths starting with that name.
	ResultPath string
}

// VarRange represents the character range for a variable within a match
type VarRange struct {
	StartCol int // start column (0-indexed)
	EndCol   int // end column (exclusive)
}

// Parse executes the compiled template with given inputs and variables.
//
// This method is stateless and can be called repeatedly without reset.
// It does not modify the CompiledTemplate instance, making it safe for
// concurrent use from several goroutines.
//
// Parse does not validate: options.YANGModules is ignored (the modules are
// not even loaded). Use ParseWithValidation for YANG validation results.
//
// Parameters:
//   - inputs: Map of input names to input data strings
//   - vars: Map of variable names to variable values (can be nil)
//   - options: Parse options (can be nil for defaults)
//
// Returns:
//   - Parsed results, shaped as Python TTP shapes one template's results:
//     a []interface{} with one item per input (TTP's per_input results),
//     or for a template with results="per_template" the merged map, or a
//     []interface{} when the results are a list (an anonymous group, or a
//     group with output=: the other groups' results first, then one item
//     per such group). With a global <output format=...> whose returner
//     list includes self (the default), the formatter's value replaces them: a string (json, yaml, csv, pprint, tabulate,
//     ...) or, for format="table", a []interface{} of rows, headers
//     first.
//   - error if parsing fails
//
// Example:
//
//	result, err := compiled.Parse(
//		gottp.Inputs{"Default_Input": "interface Loopback0\n ip address 1.1.1.1/24"},
//		gottp.Vars{"site": "datacenter1"},
//		nil,
//	)
func (ct *CompiledTemplate) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error) {
	rt := compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines)
	result, err := parseWith(rt, ct.compiled.Groups, inputs, vars, options, false)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// ParseStream invokes fn for each record produced by the streamable
// groups in this template, dropping intermediate state between records
// to bound peak heap usage.
//
// Returns *TemplateNotStreamableError (matches ErrTemplateNotStreamable via
// errors.Is) if any top-level group fails the streamability check; in
// that case fn is never invoked.
//
// Calling order: groups in template definition order; within a group,
// matches in input scan order. No cross-group ordering guarantee.
//
// ParseStream does not validate. When options.YANGModules is set and the
// template has a group with a yang= attribute, the template is not
// streamable (*TemplateNotStreamableError, naming each such group): use
// ParseWithValidation, or omit YANGModules to stream without validation.
//
// If fn returns non-nil, parsing aborts immediately: that error is
// returned; no further fn invocations occur.
func (ct *CompiledTemplate) ParseStream(
	inputs Inputs,
	vars map[string]interface{},
	options *ParseOptions,
	fn func(record map[string]interface{}, srcRange [2]int, groupPath string) error,
) error {
	if fn == nil {
		return fmt.Errorf("ParseStream: callback is nil")
	}

	r := compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines)

	// Convert Inputs to map[string]string
	inputMap := make(map[string]string)
	for k, v := range inputs {
		inputMap[k] = v
	}

	// Convert vars to map[string]interface{}
	varMap := make(map[string]interface{})
	for k, v := range vars {
		varMap[k] = v
	}

	// ParseStream does not validate: YANG validation needs a group's whole
	// result. A template whose yang= groups would be validated is not
	// streamable, as one whose custom group functions would be applied.
	if options != nil && options.YANGModules != nil {
		if reasons := yangStreamReasons(ct.compiled.Groups); len(reasons) > 0 {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
	}
	opts, err := internalParseOptions(options, false)
	if err != nil {
		return err
	}

	err = r.ParseStream(inputMap, varMap, opts, fn)

	// Translate the internal stream-gate error into the public one.
	if reasons := compiled.StreamGateReasons(err); reasons != nil {
		return &TemplateNotStreamableError{Reasons: reasons}
	}
	return err
}

// ParseWithValidation parses like Parse and, when options.YANGModules is
// set, validates the result of each group with a yang= attribute against
// those modules. Validation is the only difference from Parse: Parse
// neither loads the modules nor validates.
//
// ValidationResults has an entry for every yang= group, keyed by group
// name (a nested group's by name and parent record index, "name[0]"). A
// group that produced no records still gets one, so a yang= path that
// names no schema node is reported. With several inputs a group's results
// from each input are merged into its one entry. A nested group's index
// counts parent records per input, so with several inputs "name[0]" merges
// the first parent record of every input: it does not name one record.
// Without YANG modules ValidationResults is empty; an empty
// &YANGModules{} counts as modules set, so every yang= group gets an entry
// (a path error, with no modules to find the path in).
func (ct *CompiledTemplate) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error) {
	rt := compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines)
	return parseWith(rt, ct.compiled.Groups, inputs, vars, options, true)
}

// parseWith runs one parse on rt. With validate set and YANG modules
// supplied it loads them, validates the yang= groups and gives each of
// groups' yang= groups an entry in ValidationResults; without, the modules
// are not loaded.
func parseWith(rt *compiled.Runtime, groups []*compiler.CompiledGroup, inputs Inputs, vars Vars, options *ParseOptions, validate bool) (*ParseResult, error) {
	inputMap := make(map[string]string, len(inputs))
	for k, v := range inputs {
		inputMap[k] = v
	}
	varMap := make(map[string]interface{}, len(vars))
	for k, v := range vars {
		varMap[k] = v
	}

	opts, err := internalParseOptions(options, validate)
	if err != nil {
		return nil, err
	}

	data, internalSourceMap, err := rt.ParseWithSourceMap(inputMap, varMap, opts)
	if err != nil {
		return nil, err
	}

	validationResults, validated := rt.GetYANGResults()
	if opts != nil && opts.YANGModuleSet != nil {
		addMissingYANGEntries(groups, validated, yang.NewValidator(opts.YANGModuleSet), validationResults)
	}

	var sourceMap *SourceMap
	if internalSourceMap != nil {
		sourceMap = convertSourceMap(internalSourceMap)
	}

	keyFields := rt.GetKeyFields()
	if keyFields == nil {
		keyFields = make(map[string][]string)
	}

	return &ParseResult{
		Data:              data,
		ValidationResults: validationResults,
		SourceMap:         sourceMap,
		KeyFields:         keyFields,
	}, nil
}

// internalParseOptions converts options for the runtime, loading the YANG
// modules only when validate is set.
func internalParseOptions(options *ParseOptions, validate bool) (*compiled.ParseOptions, error) {
	if options == nil {
		return nil, nil
	}
	opts := &compiled.ParseOptions{
		EnableSourceMap: options.EnableSourceMap,
		Lookups:         options.Lookups,
		Vars:            options.Vars,
		Functions:       convertFunctions(options.Functions),
	}
	if validate && options.YANGModules != nil {
		moduleSet, err := loadYANGModules(options.YANGModules)
		if err != nil {
			return nil, fmt.Errorf("failed to load YANG modules: %w", err)
		}
		opts.YANGModuleSet = moduleSet
	}
	return opts, nil
}

// walkYANGGroups calls fn for each group in groups and their descendants
// that has a yang= attribute, in template order.
func walkYANGGroups(groups []*compiler.CompiledGroup, fn func(g *compiler.CompiledGroup, path string)) {
	seen := map[*compiler.CompiledGroup]bool{}
	var walk func(gs []*compiler.CompiledGroup)
	walk = func(gs []*compiler.CompiledGroup) {
		for _, g := range gs {
			if g == nil || seen[g] {
				continue
			}
			seen[g] = true
			if path := g.Attributes["yang"]; path != "" {
				fn(g, path)
			}
			walk(g.Groups)
		}
	}
	walk(groups)
}

// addMissingYANGEntries gives each yang= group the parse did not validate
// (it produced no records) an entry under its name: its path validated with
// no data, which is valid when the path names a schema node. Groups are
// told apart by identity, not by name, so a group without records gets its
// entry even when a same-named group has one ("inner" beside "inner[0]");
// when the name's entry already exists the two merge.
func addMissingYANGEntries(groups []*compiler.CompiledGroup, validated map[*compiler.CompiledGroup]bool, v *yang.Validator, results map[string]*yang.ValidationResult) {
	walkYANGGroups(groups, func(g *compiler.CompiledGroup, path string) {
		if validated[g] {
			return
		}
		results[g.Name] = yang.MergeResults(results[g.Name], v.Validate([]map[string]interface{}{}, path, g.Name))
	})
}

// yangStreamReasons returns why a template is not streamable when YANG
// modules are supplied: each yang= group, which ParseStream would not
// validate, and the reasons the template fails the streamability check
// anyway. It returns nil when the template has no yang= group.
func yangStreamReasons(groups []*compiler.CompiledGroup) []string {
	var reasons []string
	walkYANGGroups(groups, func(g *compiler.CompiledGroup, _ string) {
		reasons = append(reasons, fmt.Sprintf("group %q has yang=, and YANG validation needs the whole parse result; use ParseWithValidation, or pass no YANGModules to stream without validation", g.Name))
	})
	if len(reasons) == 0 {
		return nil
	}
	for _, g := range groups {
		if !g.IsNested && !g.Streamable {
			reasons = append(reasons, g.NonStreamableReasons...)
		}
	}
	return reasons
}

// Inputs represents input data for parsing
type Inputs map[string]string

// Vars represents template variables
type Vars map[string]interface{}

// loadYANGModules loads YANG modules from YANGModules structure
// All modules are parsed first, then processed together to resolve dependencies
func loadYANGModules(yangMods *YANGModules) (*yang.ModuleSet, error) {
	moduleSet := yang.NewModuleSet()
	
	// First, parse all modules (don't process yet to allow dependencies to be added)
	// We'll collect parse errors but continue to parse all modules
	var parseErrors []error
	
	// Load modules from strings
	if yangMods.Modules != nil {
		for name, content := range yangMods.Modules {
			if err := moduleSet.AddModule(name, content); err != nil {
				// Continue parsing other modules even if one fails
				// We'll process all together at the end
				parseErrors = append(parseErrors, fmt.Errorf("failed to add module '%s': %w", name, err))
			}
		}
	}
	
	// Load modules from files
	if yangMods.Files != nil {
		for _, filePath := range yangMods.Files {
			content, err := yang.LoadModuleFromFile(filePath)
			if err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to load module from file '%s': %w", filePath, err))
				continue
			}
			// Extract module name from content
			moduleName, err := yang.ExtractModuleName(content)
			if err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to extract module name from file '%s': %w", filePath, err))
				continue
			}
			if err := moduleSet.AddModule(moduleName, content); err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to add module '%s' from file '%s': %w", moduleName, filePath, err))
			}
		}
	}
	
	// Load modules from URLs
	if yangMods.URLs != nil {
		for _, url := range yangMods.URLs {
			content, err := yang.LoadModuleFromURL(url)
			if err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to load module from URL '%s': %w", url, err))
				continue
			}
			// Extract module name from content
			moduleName, err := yang.ExtractModuleName(content)
			if err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to extract module name from URL '%s': %w", url, err))
				continue
			}
			if err := moduleSet.AddModule(moduleName, content); err != nil {
				parseErrors = append(parseErrors, fmt.Errorf("failed to add module '%s' from URL '%s': %w", moduleName, url, err))
			}
		}
	}
	
	// If we had parse errors, return them
	if len(parseErrors) > 0 {
		return nil, fmt.Errorf("failed to parse some YANG modules: %v", parseErrors)
	}
	
	// Now process all modules together to resolve dependencies
	// This ensures dependencies are available regardless of the order modules were added
	if err := moduleSet.ProcessAllModules(); err != nil {
		return nil, err
	}
	
	return moduleSet, nil
}

// YANGModules represents YANG modules for validation. Each source may hold
// modules or submodules. A submodule is registered under the module named
// by its belongs-to statement, so that module's include statements resolve
// and yang= paths into the submodule's content validate under the module's
// name or prefix ("parent:container/..."). Load the parent module together
// with all the submodules it includes.
//
// As in YANG 1.1, a submodule may use the top-level typedefs and groupings
// of its module and of the module's other submodules without including
// them. goyang, which gottp uses, does not support this, and gottp links
// them in before processing. Identities, features and extensions are not
// linked: a submodule that uses one from its module or a sibling it does
// not include fails to load. A prefix that several loaded modules claim
// (as their own prefix, or as their submodules' belongs-to prefix) resolves
// to none of them: a yang= path using it is an error.
type YANGModules struct {
	Modules map[string]string // name -> content of a module or submodule
	Files   []string          // file paths
	URLs    []string          // URLs to fetch
}

// MatchFunc is the signature for custom match functions.
// Matches internal/functions/match.Function.
type MatchFunc func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// GroupFunc is the signature for custom group functions.
// Matches internal/functions/group.Function.
type GroupFunc func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// OutputFunc is the signature for custom output functions.
// Matches internal/functions/output.Function.
type OutputFunc func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

// InputFunc is the signature for custom input functions.
// Matches internal/functions/input.Function.
type InputFunc func(data string, args []string, kwargs map[string]interface{}) (string, bool, error)

// MacroFunc is the signature for custom Go macro functions.
// Matches internal/macro.GoMacroFunc.
type MacroFunc func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)

// Functions contains custom functions organized by scope.
type Functions struct {
	Match  map[string]MatchFunc
	Group  map[string]GroupFunc
	Output map[string]OutputFunc
	Input  map[string]InputFunc
	Macro  map[string]MacroFunc
}

// ParseOptions represents options for parsing
type ParseOptions struct {
	// YANGModules are the YANG modules (and submodules) that
	// ParseWithValidation validates yang= groups against. Parse ignores
	// them; ParseStream refuses a template with yang= groups when they are
	// set.
	YANGModules     *YANGModules
	EnableSourceMap bool          // Enable source map collection (zero overhead when false)

	// Lookups provides runtime lookup tables merged with compiled lookups at parse time.
	// Runtime lookups override compiled lookups with the same name.
	Lookups map[string]map[string]interface{}

	// Vars provides runtime variables merged with compiled template vars and Parse() vars.
	// Precedence: compiled vars < Parse() vars < ParseOptions.Vars.
	Vars map[string]interface{}

	// Functions provides custom functions injected at parse time, organized by scope.
	// Custom functions override built-in functions with the same name.
	Functions *Functions
}

// Runtime provides access to the underlying runtime for advanced operations
// such as registering native Go macros before parsing
type Runtime struct {
	runtime *compiled.Runtime
	groups  []*compiler.CompiledGroup // the template's groups, for YANG entries
}

// MacroRegistry provides access to register native Go macros
type MacroRegistry struct {
	registry *macro.MacroRegistry
}

// RegisterGoMacro registers a native Go macro function.
// This allows high-performance macro execution without conversion overhead.
// The function signature matches group functions:
//
//	func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
//
// Deprecated: Use CompileTemplateWithOptions with CompileOptions.Functions.Macro instead,
// which provides a cleaner API and proper precedence handling. RegisterGoMacro continues
// to work for backward compatibility.
func (mr *MacroRegistry) RegisterGoMacro(name string, fn func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)) {
	mr.registry.RegisterGoMacro(name, macro.GoMacroFunc(fn))
}

// GetMacroRegistry returns the macro registry for registering Go macros
// This allows you to register native Go macros for high-performance execution
func (r *Runtime) GetMacroRegistry() *MacroRegistry {
	return &MacroRegistry{
		registry: r.runtime.GetMacroRegistry(),
	}
}

// Parse executes the runtime with given inputs and variables. Like
// CompiledTemplate.Parse it does not validate.
func (r *Runtime) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error) {
	result, err := parseWith(r.runtime, r.groups, inputs, vars, options, false)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// ParseWithValidation parses and returns both data and validation results,
// as CompiledTemplate.ParseWithValidation does.
func (r *Runtime) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error) {
	return parseWith(r.runtime, r.groups, inputs, vars, options, true)
}

// NewRuntime creates a reusable Runtime instance for a compiled template.
// This allows you to register Go macros and reuse the runtime for multiple parses.
//
// Deprecated: For registering custom macros, use CompileTemplateWithOptions with
// CompileOptions.Functions.Macro instead, which provides a cleaner API and proper
// precedence handling. The RegisterGoMacro API continues to work for backward
// compatibility.
func (ct *CompiledTemplate) NewRuntime() *Runtime {
	return &Runtime{
		runtime: compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines),
		groups:  ct.compiled.Groups,
	}
}

// NewParser creates a new Python-compatible parser (stateful API)
func NewParser() *PythonParser {
	return &PythonParser{
		parser: python.NewParser(),
	}
}

// PythonParser provides Python-compatible API
type PythonParser struct {
	parser *python.Parser
}

// AddTemplate adds a template. As in Python TTP, template is the path of a
// template file when there is a file at it, absolute or relative to the
// working directory, or else inside the directory the TTP_TEMPLATES_DIR
// environment variable names; otherwise it is the template text.
// CompileTemplate takes template text only: use it for template text from
// an untrusted source, which AddTemplate would let read any file the
// process can (and quote it in errors and warnings). A directory is an
// error (#296).
func (p *PythonParser) AddTemplate(template string) error {
	return p.parser.AddTemplate(template)
}

// AddInput adds input data under inputName. Note the order: the data comes
// first. Adding a second input under the same name keeps both, as TTP does.
func (p *PythonParser) AddInput(data, inputName string) {
	p.parser.AddInput(data, inputName)
}

// AddVars adds variables
func (p *PythonParser) AddVars(vars Vars) {
	p.parser.AddVars(map[string]interface{}(vars))
}

// Parse parses all inputs
func (p *PythonParser) Parse() error {
	return p.parser.Parse()
}

// Result returns the results in Python TTP's shape: one item per template,
// each holding that template's per-input results.
func (p *PythonParser) Result() []interface{} {
	return p.parser.Result()
}

// ClearInput clears inputs
func (p *PythonParser) ClearInput() {
	p.parser.ClearInput()
}

// ClearResult clears results
func (p *PythonParser) ClearResult() {
	p.parser.ClearResult()
}

// SaveCompiledTemplate saves a compiled template to bytes in the specified format
// Supported formats: "gob", "json", "yaml"
func SaveCompiledTemplate(ct *CompiledTemplate, format string) ([]byte, error) {
	var f compiler.SerializationFormat
	switch format {
	case "gob":
		f = compiler.FormatGob
	case "json":
		f = compiler.FormatJSON
	case "yaml":
		f = compiler.FormatYAML
	default:
		return nil, fmt.Errorf("unsupported format: %s (supported: gob, json, yaml)", format)
	}
	return compiler.SaveCompiledTemplateToBytes(ct.compiled, f)
}

// LoadCompiledTemplate loads a compiled template from bytes in the specified format
func LoadCompiledTemplate(data []byte, format string) (*CompiledTemplate, error) {
	var f compiler.SerializationFormat
	switch format {
	case "gob":
		f = compiler.FormatGob
	case "json":
		f = compiler.FormatJSON
	case "yaml":
		f = compiler.FormatYAML
	default:
		return nil, fmt.Errorf("unsupported format: %s (supported: gob, json, yaml)", format)
	}
	compiled, err := compiler.LoadCompiledTemplateFromBytes(data, f)
	if err != nil {
		return nil, err
	}
	return newCompiledTemplate(compiled), nil
}

// SerializationFormat represents the format for serialization
type SerializationFormat = compiler.SerializationFormat

const (
	FormatGob  SerializationFormat = compiler.FormatGob
	FormatJSON SerializationFormat = compiler.FormatJSON
	FormatYAML SerializationFormat = compiler.FormatYAML
)

// SaveCompiledTemplateToBytes saves a compiled template to bytes
func SaveCompiledTemplateToBytes(ct *CompiledTemplate, format SerializationFormat) ([]byte, error) {
	return compiler.SaveCompiledTemplateToBytes(ct.compiled, format)
}

// LoadCompiledTemplateFromBytes loads a compiled template from bytes
func LoadCompiledTemplateFromBytes(data []byte, format SerializationFormat) (*CompiledTemplate, error) {
	compiled, err := compiler.LoadCompiledTemplateFromBytes(data, format)
	if err != nil {
		return nil, err
	}
	return newCompiledTemplate(compiled), nil
}

// convertFunctions converts public Functions to internal RuntimeFunctions.
func convertFunctions(fns *Functions) *compiled.RuntimeFunctions {
	if fns == nil {
		return nil
	}
	rf := &compiled.RuntimeFunctions{}
	if fns.Match != nil {
		rf.Match = make(map[string]match.Function, len(fns.Match))
		for name, fn := range fns.Match {
			rf.Match[name] = match.Function(fn)
		}
	}
	if fns.Group != nil {
		rf.Group = make(map[string]group.Function, len(fns.Group))
		for name, fn := range fns.Group {
			rf.Group[name] = group.Function(fn)
		}
	}
	if fns.Output != nil {
		rf.Output = make(map[string]output.Function, len(fns.Output))
		for name, fn := range fns.Output {
			rf.Output[name] = output.Function(fn)
		}
	}
	if fns.Input != nil {
		rf.Input = make(map[string]input.Function, len(fns.Input))
		for name, fn := range fns.Input {
			rf.Input[name] = input.Function(fn)
		}
	}
	if fns.Macro != nil {
		rf.Macro = make(map[string]macro.GoMacroFunc, len(fns.Macro))
		for name, fn := range fns.Macro {
			rf.Macro[name] = macro.GoMacroFunc(fn)
		}
	}
	return rf
}

// convertSourceMap converts internal source map to public source map
func convertSourceMap(internal *compiled.SourceMap) *SourceMap {
	if internal == nil {
		return nil
	}

	public := &SourceMap{
		Inputs: make(map[string]*InputSourceMap),
	}

	for inputName, internalInput := range internal.Inputs {
		publicInput := &InputSourceMap{
			Lines: make([]*LineMapping, len(internalInput.Lines)),
		}

		for i, internalLine := range internalInput.Lines {
			publicLine := &LineMapping{
				LineNumber: internalLine.LineNumber,
				Matched:    internalLine.Matched,
				Matches:    make([]*MatchMapping, len(internalLine.Matches)),
			}

			for j, internalMatch := range internalLine.Matches {
				publicMatch := &MatchMapping{
					StartCol:     internalMatch.StartCol,
					EndCol:       internalMatch.EndCol,
					GroupName:    internalMatch.GroupName,
					PatternIndex: internalMatch.PatternIndex,
					ResultPath:   internalMatch.ResultPath,
					Variables:    make(map[string]*VarRange),
				}

				for varName, internalVarRange := range internalMatch.Variables {
					publicMatch.Variables[varName] = &VarRange{
						StartCol: internalVarRange.StartCol,
						EndCol:   internalVarRange.EndCol,
					}
				}

				publicLine.Matches[j] = publicMatch
			}

			publicInput.Lines[i] = publicLine
		}

		public.Inputs[inputName] = publicInput
	}

	return public
}

