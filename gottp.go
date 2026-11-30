package gottp

import (
	"fmt"
	"slices"

	"github.com/roc-ops/gottp/api/python"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/sandbox"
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
// It is not safe for template text from an untrusted source: as in Python
// TTP, a template names files for gottp to read, with the process's
// permissions, relative paths from the working directory: the template
// an <extend template=...> names and the files <vars include=...> and
// <lookup include=...> name, read when it compiles, and the files an
// <input url=...> and a top-level group's input= name (a file, or each
// file in a directory), read each time it parses. So it can read any file
// the process can, and the file's text can show in GetWarnings, the
// results and errors; and its returner="file", returner="syslog" and
// returner="terminal" outputs write files, send packets and print when it
// is parsed. For template text from an untrusted source, compile with
// CompileOptions.Sandbox, which turns all of these off. Without a file
// system (GOOS=js, the browser editor) an <input url=...> fails the
// parse, and a group's input= reads nothing.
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

	// Sandbox turns off every side effect the template could cause, for
	// template text from an untrusted source. Python TTP has no such
	// option; without it gottp does what TTP does. With it, the compile
	// (or LoadCompiledTemplateWithOptions) fails, with an error that
	// matches ErrSandbox and names the tag, on the first of:
	//   - a file read: <extend template=...>, <vars include=...>,
	//     <lookup include=...> and <input url=...> (and so no
	//     TTP_TEMPLATES_DIR lookup either);
	//   - a file write: returner="file", and format="excel" with update,
	//     which reads the workbook it updates;
	//   - network use: returner="syslog" (UDP), and the dns and rdns match
	//     functions (DNS queries);
	//   - printing: returner="terminal", the print match function and the
	//     test input function;
	//   - a <macro language="python">, which runs CPython with the
	//     process's access to files and the network.
	// A top-level group's input= then names only an input passed to Parse,
	// never a file, as in the browser build, and a Starlark macro's print
	// prints nothing. JavaScript and Starlark macros have no other access
	// to the host. A custom function (Functions) is the caller's, so the
	// option allows it whatever its name; give one in Functions rather
	// than ParseOptions to override a refused built-in such as print.
	//
	// The option is saved with the template (SaveCompiledTemplate), and a
	// parse of a template compiled with it refuses any side effect it
	// still meets. Bytes from an untrusted source can say anything, so
	// load those with LoadCompiledTemplateWithOptions and Sandbox, which
	// checks the loaded template as the compile does.
	//
	// Sandbox doesn't bound the time or memory a parse takes.
	Sandbox bool
}

// ErrSandbox is the error (errors.Is) a template fails to compile, load or
// parse with when the Sandbox option refuses one of its side effects.
var ErrSandbox = sandbox.ErrDisallowed

// compilerOptions returns the internal compile options of options.
func compilerOptions(options *CompileOptions) compiler.Options {
	if options == nil {
		return compiler.Options{}
	}
	return compiler.Options{Sandbox: options.Sandbox, Custom: customFunctions(options.Functions)}
}

// customFunctions reports whether fns has a function of the name in scope;
// nil when fns is.
func customFunctions(fns *Functions) func(scope compiler.Scope, name string) bool {
	if fns == nil {
		return nil
	}
	return func(scope compiler.Scope, name string) bool {
		var ok bool
		switch scope {
		case compiler.ScopeMatch:
			_, ok = fns.Match[name]
		case compiler.ScopeGroup:
			_, ok = fns.Group[name]
		case compiler.ScopeInput:
			_, ok = fns.Input[name]
		case compiler.ScopeOutput:
			_, ok = fns.Output[name]
		}
		return ok
	}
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
	ct, err := compiler.CompileTextWithOptions(templateText, compilerOptions(options))
	if err != nil {
		return nil, err
	}
	return withCompileFunctions(newCompiledTemplate(ct), options)
}

// withCompileFunctions bakes options.Functions into result, checking the
// template's calls of them.
func withCompileFunctions(result *CompiledTemplate, options *CompileOptions) (*CompiledTemplate, error) {
	ct := result.compiled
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
	// children are the child templates a template with child <template>s
	// parses, each as a template of its own (compiled.ChildTemplates); nil
	// for a template without.
	children []*compiled.ChildTemplate
}

func newCompiledTemplate(ct *compiler.CompiledTemplate) *CompiledTemplate {
	return &CompiledTemplate{compiled: ct, pipelines: compiled.NewPipelineCache(), children: compiled.ChildTemplates(ct)}
}

// childTemplates returns ct's child templates (compiled.ChildTemplates),
// making them when ct was built by hand.
func (ct *CompiledTemplate) childTemplates() []*compiled.ChildTemplate {
	if ct.children == nil && ct.compiled != nil && len(ct.compiled.Templates) > 0 {
		return compiled.ChildTemplates(ct.compiled)
	}
	return ct.children
}

// HasChildTemplates reports whether the template has child <template>s.
// Python TTP parses each child as a template of its own, so Parse returns
// one result per child (see Parse) rather than the results of one
// template; both are an interface{}, so code that handles either shape
// checks this, or sets ParseOptions.Structure.
func (ct *CompiledTemplate) HasChildTemplates() bool {
	return ct.compiled != nil && len(ct.compiled.Templates) > 0
}

// TemplateNames returns the names of the templates a parse gives results
// for, in order: the template's name attribute ("_root_template_" when it
// has none) for a template without child templates, else each child's
// name attribute, or its index ("0", "1", ...) when it has none, and then,
// for a top template with groups of its own, the top template's name
// (its own results, which Python TTP doesn't have, come last). They are
// the keys of ParseOptions{Structure: "dictionary"}'s results, where the
// top template's own results never replace a child's of the same name.
func (ct *CompiledTemplate) TemplateNames() []string {
	if ct.compiled == nil {
		return nil
	}
	children := ct.childTemplates()
	if children == nil {
		return []string{ct.compiled.Name}
	}
	names := make([]string, len(children))
	for i, c := range children {
		names[i] = c.Name
	}
	return names
}

// parseTarget is one template a parse runs: the template itself, or one of
// its child templates.
type parseTarget struct {
	name   string
	rt     *compiled.Runtime
	groups []*compiler.CompiledGroup
	// own is set for the root template's own tags, parsed after the child
	// templates (compiled.ChildTemplate.Own).
	own bool
}

// targets returns the templates a parse of ct runs, with a new Runtime
// each, and whether they are ct's child templates.
func (ct *CompiledTemplate) targets() ([]parseTarget, bool) {
	children := ct.childTemplates()
	if children == nil {
		return []parseTarget{{
			name:   ct.compiled.Name,
			rt:     compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines),
			groups: ct.compiled.Groups,
		}}, false
	}
	targets := make([]parseTarget, len(children))
	for i, c := range children {
		targets[i] = parseTarget{
			name:   c.Name,
			rt:     compiled.NewChildRuntime(c.Compiled, ct.compileFunctions, c.Pipelines, ct.compiled.Sandbox),
			groups: c.Compiled.Groups,
			own:    c.Own,
		}
	}
	return targets, true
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
	// Inputs maps an input's name to its source map. When an input has
	// several datums (<input load="text"> tags that share a name or have
	// none, or the files an <input>'s url or a group's input= names),
	// each is an input of its own: the first is keyed by the name, the
	// i-th after it by the name, a NUL and i ("Default_Input\x001"). An
	// input's files come in name order.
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
	// Template is the name of the child template whose group matched
	// (CompiledTemplate.TemplateNames), or the top template's name for a
	// match of the top template's own groups, for a template with child
	// <template>s; ResultPath is then a path in that template's results for
	// the input. It is "" (and left out of JSON) for a template without
	// child templates.
	Template string `json:",omitempty"`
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
//   - For a template with child <template>s, a []interface{} with one
//     item per child template, in template order, each that child's
//     results shaped as above: Python TTP's result(), which parses each
//     child as a template of its own, with its own inputs, vars, lookups,
//     macros and outputs. The data passed in inputs goes to every child.
//     The top template's own tags don't reach the children. Without
//     groups of its own they are ignored, as in TTP; with groups of its
//     own, Python TTP ignores them too, and gottp parses them as a
//     template of their own (its <input> tags' data included), the last
//     item, after the children's, which stay TTP's. A compile warning
//     says which applies. HasChildTemplates tells the two shapes apart,
//     and ParseOptions.Structure picks another shape.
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
	targets, children := ct.targets()
	result, err := parseTargets(targets, children, inputs, vars, options, false)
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
	if _, err := structureOf(options); err != nil {
		return err
	}
	opts, err := internalParseOptions(options, false)
	if err != nil {
		return err
	}

	targets, children := ct.targets()
	if children {
		// Every child template must stream before any streams, so fn is
		// never called for a template that can't stream.
		var reasons []string
		for _, t := range targets {
			err := t.rt.CheckStream(varMap, opts)
			if r := compiled.StreamGateReasons(err); r != nil {
				reasons = append(reasons, r...)
			} else if err != nil {
				return err
			}
		}
		if len(reasons) > 0 {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
	}
	for _, t := range targets {
		err := t.rt.ParseStream(inputMap, varMap, opts, fn)
		// Translate the internal stream-gate error into the public one.
		if reasons := compiled.StreamGateReasons(err); reasons != nil {
			return &TemplateNotStreamableError{Reasons: reasons}
		}
		if err != nil {
			return err
		}
	}
	return nil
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
	targets, children := ct.targets()
	return parseTargets(targets, children, inputs, vars, options, true)
}

// parseTargets runs one parse of each of targets, in order: the template,
// or, with children set, each of its child templates. With validate set
// and YANG modules supplied it loads them once, validates the yang= groups
// and gives each yang= group an entry in ValidationResults; without, the
// modules are not loaded.
//
// For child templates the results are one item per child (or, with
// ParseOptions.Structure "dictionary", keyed by child name), each child's
// ValidationResults keys are prefixed with its name and "/", its KeyFields
// are merged into one map, and its source map is merged into one, each
// match naming its child (MatchMapping.Template). Each child's deepdiff
// template_before can name an earlier child.
func parseTargets(targets []parseTarget, children bool, inputs Inputs, vars Vars, options *ParseOptions, validate bool) (*ParseResult, error) {
	inputMap := make(map[string]string, len(inputs))
	for k, v := range inputs {
		inputMap[k] = v
	}
	varMap := make(map[string]interface{}, len(vars))
	for k, v := range vars {
		varMap[k] = v
	}

	structure, err := structureOf(options)
	if err != nil {
		return nil, err
	}
	opts, err := internalParseOptions(options, validate)
	if err != nil {
		return nil, err
	}

	if !children {
		t := targets[0]
		data, sm, validationResults, keyFields, err := runParse(t, inputMap, varMap, opts)
		if err != nil {
			return nil, err
		}
		return &ParseResult{
			Data:              shapeResults(structure, false, targets, []interface{}{data}),
			ValidationResults: validationResults,
			SourceMap:         convertSourceMap(sm),
			KeyFields:         keyFields,
		}, nil
	}

	names := make([]string, len(targets))
	datas := make([]interface{}, len(targets))
	result := &ParseResult{
		ValidationResults: make(map[string]*yang.ValidationResult),
		KeyFields:         make(map[string][]string),
	}
	var merged *compiled.SourceMap
	for i, t := range targets {
		names[i] = t.name
		o := &compiled.ParseOptions{}
		if opts != nil {
			*o = *opts
		}
		o.TemplateResults = func(name string) (interface{}, bool) {
			for j := 0; j < i; j++ {
				if names[j] == name {
					return datas[j], true
				}
			}
			return nil, false
		}
		data, sm, validationResults, keyFields, err := runParse(t, inputMap, varMap, o)
		if err != nil {
			return nil, fmt.Errorf("template %q: %w", t.name, err)
		}
		datas[i] = data
		for key, v := range validationResults {
			result.ValidationResults[t.name+"/"+key] = v
		}
		for group, keys := range keyFields {
			for _, k := range keys {
				if !slices.Contains(result.KeyFields[group], k) {
					result.KeyFields[group] = append(result.KeyFields[group], k)
				}
			}
		}
		if sm != nil {
			if merged == nil {
				merged = &compiled.SourceMap{}
			}
			compiled.MergeSourceMap(merged, sm, t.name)
		}
	}
	result.Data = shapeResults(structure, true, targets, datas)
	result.SourceMap = convertSourceMap(merged)
	return result, nil
}

// runParse runs one parse of t's template and returns its data, source map
// (nil with source maps off), YANG validation results and key fields.
func runParse(t parseTarget, inputMap map[string]string, varMap map[string]interface{}, opts *compiled.ParseOptions) (interface{}, *compiled.SourceMap, map[string]*yang.ValidationResult, map[string][]string, error) {
	data, sourceMap, err := t.rt.ParseWithSourceMap(inputMap, varMap, opts)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	validationResults, validated := t.rt.GetYANGResults()
	if opts != nil && opts.YANGModuleSet != nil {
		addMissingYANGEntries(t.groups, validated, yang.NewValidator(opts.YANGModuleSet), validationResults)
	}

	keyFields := t.rt.GetKeyFields()
	if keyFields == nil {
		keyFields = make(map[string][]string)
	}
	return data, sourceMap, validationResults, keyFields, nil
}

// Structures ParseOptions.Structure accepts.
const (
	// StructureList gives a []interface{} with one item per template:
	// the template's results, or, for a template with child templates,
	// each child's (Python TTP's result(structure="list")), then the top
	// template's own for one with groups of its own.
	StructureList = "list"
	// StructureDictionary gives a map[string]interface{} from each
	// template's name to its results (TemplateNames; Python TTP's
	// result(structure="dictionary")): the template's name attribute
	// ("_root_template_" when it has none), or for a template with child
	// templates each child's name, or its index when it has none. Of two
	// children with one name the later one's results are kept, as in TTP.
	// A top template with groups of its own adds its own results under its
	// name, unless a child has that name: they never replace a child's.
	StructureDictionary = "dictionary"
)

// structureOf returns options' Structure, checked.
func structureOf(options *ParseOptions) (string, error) {
	if options == nil {
		return "", nil
	}
	switch options.Structure {
	case "", StructureList, StructureDictionary:
		return options.Structure, nil
	}
	return "", fmt.Errorf("unsupported ParseOptions.Structure %q (supported: %q, %q)", options.Structure, StructureList, StructureDictionary)
}

// shapeResults shapes the results of the templates a parse ran (targets
// and datas, one each) for structure (ParseOptions.Structure). With the
// default structure ("") one template without child templates gives its
// results as they are, and child templates give a list.
func shapeResults(structure string, children bool, targets []parseTarget, datas []interface{}) interface{} {
	switch structure {
	case StructureDictionary:
		m := make(map[string]interface{}, len(targets))
		for i, t := range targets {
			// TTP's result() skips a template whose name is empty. The
			// root's own results, which TTP doesn't have, never replace a
			// child's.
			if _, taken := m[t.name]; t.name != "" && !(t.own && taken) {
				m[t.name] = datas[i]
			}
		}
		return m
	case StructureList:
		return datas
	}
	if !children {
		return datas[0]
	}
	return datas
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

	// Structure shapes the results as Python TTP's result(structure=...)
	// does. "" (the default) gives the template's results as they are, or,
	// for a template with child <template>s, a []interface{} with one item
	// per child. StructureList ("list") gives that list for a template
	// without child templates too: one item. StructureDictionary
	// ("dictionary") gives a map[string]interface{} from each template's
	// name (TemplateNames) to its results. Any other value fails the parse.
	// ParseStream checks it and ignores it.
	Structure string
}

// Runtime provides access to the underlying runtime for advanced operations
// such as registering native Go macros before parsing
type Runtime struct {
	runtime *compiled.Runtime
	groups  []*compiler.CompiledGroup // the template's groups, for YANG entries
	name    string
	// children are the runtimes of the template's child templates, which
	// a parse runs instead of runtime (CompiledTemplate.Parse); nil for a
	// template without.
	children []parseTarget
}

// targets returns the templates a parse on r runs, and whether they are
// child templates.
func (r *Runtime) targets() ([]parseTarget, bool) {
	if r.children != nil {
		return r.children, true
	}
	return []parseTarget{{name: r.name, rt: r.runtime, groups: r.groups}}, false
}

// MacroRegistry provides access to register native Go macros
type MacroRegistry struct {
	registry *macro.MacroRegistry
	// children are the macro registries of the template's child templates,
	// which get each macro too.
	children []*macro.MacroRegistry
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
	for _, reg := range mr.children {
		reg.RegisterGoMacro(name, macro.GoMacroFunc(fn))
	}
}

// GetMacroRegistry returns the macro registry for registering Go macros
// This allows you to register native Go macros for high-performance execution
func (r *Runtime) GetMacroRegistry() *MacroRegistry {
	mr := &MacroRegistry{
		registry: r.runtime.GetMacroRegistry(),
	}
	for _, c := range r.children {
		mr.children = append(mr.children, c.rt.GetMacroRegistry())
	}
	return mr
}

// Parse executes the runtime with given inputs and variables. Like
// CompiledTemplate.Parse it does not validate.
func (r *Runtime) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error) {
	targets, children := r.targets()
	result, err := parseTargets(targets, children, inputs, vars, options, false)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// ParseWithValidation parses and returns both data and validation results,
// as CompiledTemplate.ParseWithValidation does.
func (r *Runtime) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error) {
	targets, children := r.targets()
	return parseTargets(targets, children, inputs, vars, options, true)
}

// NewRuntime creates a reusable Runtime instance for a compiled template.
// This allows you to register Go macros and reuse the runtime for multiple parses.
//
// Deprecated: For registering custom macros, use CompileTemplateWithOptions with
// CompileOptions.Functions.Macro instead, which provides a cleaner API and proper
// precedence handling. The RegisterGoMacro API continues to work for backward
// compatibility.
func (ct *CompiledTemplate) NewRuntime() *Runtime {
	r := &Runtime{
		runtime: compiled.NewRuntimeWithCache(ct.compiled, ct.compileFunctions, ct.pipelines),
		groups:  ct.compiled.Groups,
		name:    ct.compiled.Name,
	}
	if targets, children := ct.targets(); children {
		r.children = targets
	}
	return r
}

// NewParser creates a new Python-compatible parser (stateful API)
func NewParser() *PythonParser {
	return &PythonParser{
		parser: python.NewParser(),
	}
}

// ParserOptions are the options of NewParserWithOptions.
type ParserOptions struct {
	// Sandbox turns off every side effect the parser's templates could
	// cause, for templates from an untrusted source, as
	// CompileOptions.Sandbox does: AddTemplate reads its argument only as
	// template text, never as a file or directory path, and fails, with an
	// error that matches ErrSandbox, for a template that would read or
	// write files, send packets, print or run Python. It also fails, with
	// ErrSandbox, for an argument that looks like a path to a template:
	// one line with no tag or match variable that has a "/" or "\", ends
	// in .ttp or .txt, or starts with "ttp://". It decides from the text
	// alone and never looks at the file system.
	Sandbox bool
}

// NewParserWithOptions creates a new Python-compatible parser with
// options; nil options are NewParser's.
func NewParserWithOptions(options *ParserOptions) *PythonParser {
	var opts *python.Options
	if options != nil {
		opts = &python.Options{Sandbox: options.Sandbox}
	}
	return &PythonParser{
		parser: python.NewParserWithOptions(opts),
	}
}

// PythonParser provides Python-compatible API
type PythonParser struct {
	parser *python.Parser
}

// AddTemplate adds a template. As in Python TTP, template is the path of a
// template file when there is a file at it, absolute or relative to the
// working directory, or else inside the directory the TTP_TEMPLATES_DIR
// environment variable names; the path of a directory of templates when
// there is a directory at it, absolute or relative to the working
// directory, which adds each file in it as a template of its own, in name
// order (Python TTP takes the file system's order); otherwise it is the
// template text. CompileTemplate takes template text only, never a path.
//
// Neither is safe for template text from an untrusted source: a template's
// <extend template=...>, <vars include=...>, <lookup include=...>,
// <input url=...> and group input= read any file the process can, and the
// file's text can show in GetWarnings, the results and errors, as in
// Python TTP (see CompileTemplate). For such text, make the parser with
// NewParserWithOptions and ParserOptions.Sandbox (CompileTemplate:
// CompileOptions.Sandbox), which turns those reads, and the template's
// other side effects, off; AddTemplate then takes template text only.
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
// each holding that template's per-input results. A template with child
// <template>s gives one item per child template, as in TTP.
func (p *PythonParser) Result() []interface{} {
	return p.parser.Result()
}

// ResultDictionary returns the results keyed by template name, as Python
// TTP's result(structure="dictionary"): a template's name attribute
// ("_root_template_" when it has none), or for a child template without
// one its index among its parent's child templates ("0", "1", ...). A top
// template's own results (a template with child templates and groups of
// its own) never replace another template's under one name.
func (p *PythonParser) ResultDictionary() map[string]interface{} {
	return p.parser.ResultDictionary()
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

// LoadCompiledTemplate loads a compiled template from bytes in the specified
// format. The bytes say whether the template was compiled with the Sandbox
// option, so load bytes from an untrusted source with
// LoadCompiledTemplateWithOptions.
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

// LoadCompiledTemplateWithOptions loads a compiled template from bytes, as
// LoadCompiledTemplateFromBytes does, with compile-time options, as
// CompileTemplateWithOptions takes them. With options.Sandbox the loaded
// template is checked as the compile checks one (CompileOptions.Sandbox):
// a template with a side effect fails to load, with an error that matches
// ErrSandbox, and the template's parses refuse side effects, whatever
// the bytes say. Its <extend> and include= files, which the compile read,
// are in the bytes already.
func LoadCompiledTemplateWithOptions(data []byte, format SerializationFormat, options *CompileOptions) (*CompiledTemplate, error) {
	ct, err := compiler.LoadCompiledTemplateFromBytes(data, format)
	if err != nil {
		return nil, err
	}
	if opts := compilerOptions(options); opts.Sandbox {
		if err := compiler.CheckSandbox(ct, opts.Custom); err != nil {
			return nil, fmt.Errorf("failed to load template: %w", err)
		}
		ct.SetSandbox()
	}
	return withCompileFunctions(newCompiledTemplate(ct), options)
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
					Template:     internalMatch.Template,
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

