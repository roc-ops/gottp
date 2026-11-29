package compiled

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"

	"go.starlark.net/starlark"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/yang"
)

// Runtime executes compiled templates
type Runtime struct {
	compiled          *compiler.CompiledTemplate
	matchRegistry     *match.Registry
	groupRegistry     *group.Registry
	inputRegistry     *input.Registry
	outputRegistry    *output.Registry
	macroRegistry     *macro.MacroRegistry
	pathResolver      *PathResolver            // active dynamic-path cache; per input during a parse (see usePathResolverFor)
	pathResolvers     map[string]*PathResolver // per-parse dynamic-path caches, keyed by input name
	lastParse         *lastParseResults        // outputs of the most recent parse, shared by every per-parse copy
	matchCollector    *MatchCollector
	yangValidator     *yang.Validator
	validationResults map[string]*yang.ValidationResult // group name -> validation result
	yangValidated     map[*compiler.CompiledGroup]bool  // groups with a validation result in this parse
	keyFields         map[string][]string               // group name -> key field names (from keys= attribute)
	recordedVars      map[string]interface{}            // global recorded variables (from record() function)
	runtimeLookups    map[string]map[string]interface{} // per-parse runtime lookup tables from ParseOptions
	runtimeFunctions  *RuntimeFunctions                 // per-parse custom function overrides from ParseOptions
	compileFunctions  *RuntimeFunctions                 // compile-time custom function overrides from CompileOptions
	smObs             *smObserver                       // source-map observer for this parse; nil when source maps are off
	// treeResults is the results map of the input being parsed, where a
	// child group with an absolute path outside its top group's saves its
	// records (tree.go); set by the orchestrator before each parseGroup.
	treeResults map[string]interface{}
	// pipelines holds each group's per-record steps for this parse
	// (pipeline.go), built on first use.
	pipelines map[*compiler.CompiledGroup]*groupPipeline
	// shared holds the pipelines built once for the template, shared by
	// every per-parse copy (and, through NewRuntimeWithCache, by every
	// Runtime of the template); nil for a Runtime not made by NewRuntime*.
	shared *PipelineCache
	// parseVars and parseOptVars are the vars passed to this parse (Parse's
	// vars argument and ParseOptions.Vars), which decide whether it can use
	// the shared pipelines.
	parseVars    map[string]interface{}
	parseOptVars map[string]interface{}
	// raised holds the first Python exception a match variable's type
	// method raised in this parse, which fails the parse as it fails Python
	// TTP's; nil on a Runtime not made by beginParse.
	raised *methodRaise
}

// methodRaise is the first Python exception a type method raised in a
// parse (matchTypeMethod). Groups may parse in parallel, so the first one
// set wins.
type methodRaise struct {
	err atomic.Pointer[error]
}

func (m *methodRaise) set(err error) {
	if m != nil {
		m.err.CompareAndSwap(nil, &err)
	}
}

// get returns the exception, or nil.
func (m *methodRaise) get() error {
	if m == nil {
		return nil
	}
	if p := m.err.Load(); p != nil {
		return *p
	}
	return nil
}

// NewRuntime creates a new runtime for a compiled template
func NewRuntime(compiled *compiler.CompiledTemplate) *Runtime {
	return NewRuntimeWithFunctions(compiled, nil)
}

// NewRuntimeWithFunctions creates a new runtime for a compiled template with compile-time functions.
// Compile-time functions sit between built-in functions and per-parse (runtime) functions in precedence:
//
//	built-ins < compileFunctions < runtimeFunctions (ParseOptions)
func NewRuntimeWithFunctions(compiled *compiler.CompiledTemplate, compileFns *RuntimeFunctions) *Runtime {
	return NewRuntimeWithCache(compiled, compileFns, nil)
}

// NewRuntimeWithCache is NewRuntimeWithFunctions with the template's
// PipelineCache, which every Runtime made for the same compiled template and
// compile-time functions may share; nil gives the Runtime its own.
func NewRuntimeWithCache(compiled *compiler.CompiledTemplate, compileFns *RuntimeFunctions, cache *PipelineCache) *Runtime {
	if cache == nil {
		cache = NewPipelineCache()
	}
	rt := &Runtime{
		compiled:          compiled,
		matchRegistry:     match.NewRegistry(),
		groupRegistry:     group.NewRegistry(),
		inputRegistry:     input.NewRegistry(),
		outputRegistry:    output.NewRegistry(),
		macroRegistry:     macro.NewMacroRegistry(),
		pathResolver:      NewPathResolver(),
		matchCollector:    NewMatchCollector(),
		validationResults: make(map[string]*yang.ValidationResult),
		keyFields:         make(map[string][]string),
		compileFunctions:  compileFns,
		lastParse:         &lastParseResults{},
		shared:            cache,
	}

	// Register macros from compiled template
	for _, m := range compiled.Macros {
		// Register macro source (functions will be extracted on execution)
		// Don't ignore errors - if macro registration fails, we should know about it
		if err := rt.macroRegistry.RegisterMacro(m.Language, "", m.Source); err != nil {
			// Log the error but don't fail - allow template to continue
			// This matches Python TTP behavior where macro errors are handled gracefully
			// The macro simply won't be available if registration fails
			// TODO: Consider adding a logger here for debugging
			_ = err
		}
	}

	// Register compile-time macro functions
	if compileFns != nil && compileFns.Macro != nil {
		for name, fn := range compileFns.Macro {
			rt.macroRegistry.RegisterGoMacro(name, fn)
		}
	}

	return rt
}

// SetYANGModuleSet sets the YANG module set for validation
func (r *Runtime) SetYANGModuleSet(moduleSet *yang.ModuleSet) {
	if moduleSet != nil {
		r.yangValidator = yang.NewValidator(moduleSet)
	} else {
		r.yangValidator = nil
	}
}

// GetValidationResults returns all validation results
func (r *Runtime) GetValidationResults() map[string]*yang.ValidationResult {
	validationResults, _ := r.lastParse.get()
	return validationResults
}

// YANGValidatedGroups returns the groups the most recent parse gave a
// validation result, so a caller can tell which group a result key belongs
// to when a top group and a nested group share a name.
func (r *Runtime) YANGValidatedGroups() map[*compiler.CompiledGroup]bool {
	r.lastParse.mu.Lock()
	defer r.lastParse.mu.Unlock()
	return r.lastParse.yangValidated
}

// GetYANGResults returns the most recent parse's validation results and the
// groups it validated, read together so both come from the same parse when
// one Runtime parses concurrently.
func (r *Runtime) GetYANGResults() (map[string]*yang.ValidationResult, map[*compiler.CompiledGroup]bool) {
	r.lastParse.mu.Lock()
	defer r.lastParse.mu.Unlock()
	results := r.lastParse.validationResults
	if results == nil {
		results = make(map[string]*yang.ValidationResult)
	}
	return results, r.lastParse.yangValidated
}

// GetKeyFields returns declared key fields for each group (from keys= attribute)
func (r *Runtime) GetKeyFields() map[string][]string {
	_, keyFields := r.lastParse.get()
	return keyFields
}

// collectGroupKeys recursively collects key fields from a group and all its
// nested sub-groups. This ensures DH's converter can resolve keys for nested
// lists (e.g., channel-entry inside qam-entry) via GetKeyFields().
func (r *Runtime) collectGroupKeys(group *compiler.CompiledGroup) {
	if keysAttr, ok := group.Attributes["keys"]; ok && keysAttr != "" {
		keys := strings.Split(keysAttr, ",")
		for i := range keys {
			keys[i] = strings.TrimSpace(keys[i])
		}
		groupName := strings.TrimSuffix(group.Name, "*")
		r.keyFields[groupName] = keys
	}
	for _, nested := range group.Groups {
		r.collectGroupKeys(nested)
	}
}

// GetMacroRegistry returns the macro registry for registering Go macros
func (r *Runtime) GetMacroRegistry() *macro.MacroRegistry {
	return r.macroRegistry
}

// getMatchFunc checks runtime overrides first, then compile-time overrides, then falls back to registry.
// Precedence: runtimeFunctions (ParseOptions) > compileFunctions (CompileOptions) > registry (built-ins)
func (r *Runtime) getMatchFunc(name string) (match.Function, bool) {
	var perParse, compileTime map[string]match.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Match
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Match
	}
	return call.Lookup(name, perParse, compileTime, r.matchRegistry.Get)
}

// getGroupFunc checks runtime overrides first, then compile-time overrides, then falls back to registry.
// Precedence: runtimeFunctions (ParseOptions) > compileFunctions (CompileOptions) > registry (built-ins)
func (r *Runtime) getGroupFunc(name string) (group.Function, bool) {
	var perParse, compileTime map[string]group.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Group
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Group
	}
	return call.Lookup(name, perParse, compileTime, r.groupRegistry.Get)
}

// getOutputFunc checks runtime overrides first, then compile-time overrides, then falls back to registry.
// Precedence: runtimeFunctions (ParseOptions) > compileFunctions (CompileOptions) > registry (built-ins)
func (r *Runtime) getOutputFunc(name string) (output.Function, bool) {
	var perParse, compileTime map[string]output.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Output
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Output
	}
	return call.Lookup(name, perParse, compileTime, r.outputRegistry.Get)
}

// getInputFunc checks runtime overrides first, then compile-time overrides, then falls back to registry.
// Precedence: runtimeFunctions (ParseOptions) > compileFunctions (CompileOptions) > registry (built-ins)
func (r *Runtime) getInputFunc(name string) (input.Function, bool) {
	var perParse, compileTime map[string]input.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Input
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Input
	}
	return call.Lookup(name, perParse, compileTime, r.inputRegistry.Get)
}

// RuntimeFunctions holds per-parse custom function overrides from ParseOptions.
type RuntimeFunctions struct {
	Match  map[string]match.Function
	Group  map[string]group.Function
	Output map[string]output.Function
	Input  map[string]input.Function
	Macro  map[string]macro.GoMacroFunc
}

// ParseOptions contains options for parsing
type ParseOptions struct {
	YANGModuleSet   *yang.ModuleSet                   // YANG modules for validation
	EnableSourceMap bool                              // Enable source map collection
	Lookups         map[string]map[string]interface{} // Runtime lookup tables
	Vars            map[string]interface{}            // Runtime variables
	Functions       *RuntimeFunctions                 // Custom function overrides
}

// Parse executes the compiled template with given inputs and variables.
//
// This method can be called repeatedly without reset: per-parse state lives
// on a private copy of the Runtime (see beginParse), so nothing one call
// matches or caches is visible to the next.
//
// Thread-safety: concurrent calls on one Runtime do not share parse state.
// Two caveats remain: macros from ParseOptions.Functions.Macro are registered
// on the shared macro registry, and GetValidationResults / GetKeyFields
// report whichever call finished last. Use one Runtime per goroutine if
// either matters.
func (r *Runtime) Parse(inputs map[string]string, vars map[string]interface{}, options *ParseOptions) (interface{}, error) {
	return r.parse(inputs, vars, options, nil)
}

// formResults turns one input's results map (or, for per_template, the
// combined results map) into that input's result, the way Python TTP's
// template.form_results does (ttp/ttp.py:989-1003 in TTP 0.10.1). Results of
// top-level anonymous groups are stored under "_anonymous_"; when present,
// that value becomes the result, and anything else in the map is appended to
// it as one more item. Without anonymous results the map is the result.
//
// Python never has an empty "_anonymous_" list (it only creates the key on a
// match); gottp can, so an empty one counts as absent. When "_anonymous_" is a
// single dict (the implicit group of a template without tags, matched once)
// and other results exist, Python raises AttributeError; gottp merges the
// dict into the rest instead, as it did before.
func formResults(result map[string]interface{}) interface{} {
	anonymous, ok := result["_anonymous_"]
	if !ok {
		return result
	}
	delete(result, "_anonymous_")
	switch a := anonymous.(type) {
	case []interface{}:
		if len(a) == 0 {
			return result
		}
		if len(result) == 0 {
			return a
		}
		datum := make([]interface{}, 0, len(a)+1)
		datum = append(datum, a...)
		return append(datum, result)
	case map[string]interface{}:
		if len(result) == 0 {
			return a
		}
		for k, v := range a {
			result[k] = v
		}
		return result
	case nil:
		return result
	default:
		if len(result) == 0 {
			return anonymous
		}
		return result
	}
}

// errStreamGate is the sentinel matched by errors.Is when the gate fires.
// The public TemplateNotStreamableError wraps this.
var errStreamGate = errors.New("template not streamable (internal sentinel)")

// streamGateError carries the per-group reasons through the package
// boundary. The public gottp wrapper translates this into
// *gottp.TemplateNotStreamableError in the next task.
type streamGateError struct {
	Reasons []string
}

func (e *streamGateError) Error() string        { return errStreamGate.Error() }
func (e *streamGateError) Is(target error) bool { return target == errStreamGate }
func (e *streamGateError) Unwrap() error        { return errStreamGate }

func wrapNotStreamableError(reasons []string) error {
	return &streamGateError{Reasons: reasons}
}

// StreamGateReasons returns the per-group reasons if err is a streamGateError,
// or nil otherwise. Used by the public wrapper to translate the internal
// sentinel into *gottp.TemplateNotStreamableError.
func StreamGateReasons(err error) []string {
	var e *streamGateError
	if errors.As(err, &e) {
		return e.Reasons
	}
	return nil
}

// ParseStream is the streaming counterpart to Parse. For each top-level
// group in the compiled template, it drives the streaming runtime and
// invokes fn once per completed record, in (group, scan) order.
//
// Returns a streamGateError (which the public wrapper translates to
// *gottp.TemplateNotStreamableError) without invoking fn if any top-level
// group is not streamable. Returning a non-nil error from fn aborts the
// parse and returns that error.
func (r *Runtime) ParseStream(
	inputs map[string]string,
	vars map[string]interface{},
	options *ParseOptions,
	fn func(record map[string]interface{}, srcRange [2]int, groupPath string) error,
) error {
	if r.compiled == nil {
		return fmt.Errorf("ParseStream: compiled template is nil")
	}
	if !r.compiled.Streamable {
		var reasons []string
		for _, g := range r.compiled.Groups {
			if !g.Streamable {
				reasons = append(reasons, g.NonStreamableReasons...)
			}
		}
		return wrapNotStreamableError(reasons)
	}

	// --- Setup: shared with Parse ---

	// Per-parse state lives on a private copy of the Runtime, so repeated and
	// concurrent calls on one Runtime never share it (#83).
	run := r.beginParse()
	defer r.finishParse(run)
	r = run

	vars = r.applyParseOptions(vars, options)

	// Custom group functions given as group attributes are known only now
	// (compile-time or per-parse functions), as are the parse's vars a chain
	// can name; streaming does not apply functions outside the allowlist.
	var reasons []string
	for _, g := range r.compiled.Groups {
		if g.IsNested {
			continue
		}
		for _, attr := range r.customAttrGroupFunctions(g) {
			reasons = append(reasons, fmt.Sprintf("group %q uses the custom group function attribute %s=, which streaming does not apply", g.Name, attr))
		}
		// A chain= naming a template variable was checked at compile time
		// against the template's <vars>; the parse's vars can override it.
		reasons = append(reasons, compiler.NonStreamableChainReasons(g, vars)...)
	}
	if len(reasons) > 0 {
		return wrapNotStreamableError(reasons)
	}

	datums := r.mapDatums(inputs)

	// A type method that raised fails the parse (as it fails Python
	// TTP's): no record is emitted after it.
	emit := func(record map[string]interface{}, srcRange [2]int, groupPath string) error {
		if err := r.raised.get(); err != nil {
			return err
		}
		return fn(record, srcRange, groupPath)
	}

	// --- Drive parseGroupStream for each top-level group ---

	for _, g := range r.compiled.Groups {
		// Skip nested groups — they're processed within their parent group.
		// (Streamable templates have none, but guard for safety.)
		if g.IsNested {
			continue
		}

		r.collectGroupKeys(g)

		for _, d := range groupDatums(g, datums) {
			r.usePathResolverFor(d.key)
			processedInputData, err := r.processInputFunctions(d.name, d.data, vars)
			if err != nil {
				return fmt.Errorf("failed to process input functions for %s: %w", d.name, err)
			}

			if err := r.parseGroupStream(g, processedInputData, vars, emit); err != nil {
				return err
			}
			if err := r.raised.get(); err != nil {
				return err
			}
		}
	}

	return nil
}

// ParseWithSourceMap executes the compiled template and returns both data and
// source map. With source maps off it is Parse. With them on it runs the same
// pipeline as Parse and also records the source map, so the data, errors and
// key fields are the same either way.
func (r *Runtime) ParseWithSourceMap(inputs map[string]string, vars map[string]interface{}, options *ParseOptions) (interface{}, *SourceMap, error) {
	if options == nil || !options.EnableSourceMap {
		data, err := r.Parse(inputs, vars, options)
		return data, nil, err
	}
	sourceMap := &SourceMap{Inputs: make(map[string]*InputSourceMap)}
	data, err := r.parse(inputs, vars, options, sourceMap)
	if err != nil {
		return nil, nil, err
	}
	return data, sourceMap, nil
}

// patternMatch is one regex match of a group's pattern, as the record
// assembler takes it.
type patternMatch struct {
	group      int // the group's id in its tree (tree.go); 0 for a group without children
	patternIdx int
	spanStart  int
	spanEnd    int
	result     map[string]interface{}
	sm         *smMatchInfo // submatch indices, for the source map; nil when it is off
}

// parseGroup parses a top group: one without children with parseFlat, one
// with children with parseTree (tree.go). Either way each record runs the
// group's pipeline (pipeline.go) and is then saved at its own path in the
// input's results (r.treeResults), as TTP's processgrp and save_curelements
// do. YANG validation then runs once on the group's records, which
// parseGroup returns (nil when it saved none).
func (r *Runtime) parseGroup(group *compiler.CompiledGroup, inputData string, vars map[string]interface{}) (interface{}, error) {
	var result interface{}
	var jobs []yangJob
	var err error
	if len(group.Groups) > 0 {
		result, jobs, err = r.parseTree(group, inputData, vars)
	} else {
		result, jobs, err = r.parseFlat(group, inputData, vars)
	}
	if err != nil {
		return nil, err
	}
	r.validateYANG(jobs)
	return result, nil
}

// yangJob is one YANG validation of a group's records: data validated
// against path and stored in the validation results under key.
type yangJob struct {
	key, path, name string
	group           *compiler.CompiledGroup
	data            interface{}
}

// validateYANG runs the YANG validations of one top group's result. With
// several inputs a group's results merge into its one entry.
func (r *Runtime) validateYANG(jobs []yangJob) {
	if r.yangValidator == nil {
		return
	}
	for _, j := range jobs {
		r.validationResults[j.key] = yang.MergeResults(r.validationResults[j.key], r.yangValidator.Validate(j.data, j.path, j.name))
		if r.yangValidated != nil {
			r.yangValidated[j.group] = true
		}
	}
}

// parseFlat parses a top group without children, assembling its records
// with the TTP port in assembler.go and running each through the group's
// pipeline as it is saved.
func (r *Runtime) parseFlat(group *compiler.CompiledGroup, inputData string, vars map[string]interface{}) (interface{}, []yangJob, error) {
	// obs records the source map; nil (and every hook skipped) when source
	// maps are off.
	obs := r.smObs
	if len(group.Patterns) == 0 {
		return nil, nil, nil
	}

	in := newInputLines(inputData)
	var allMatches []patternMatch
	prof := group.Profile()
	sc := newRunReScope(group)
	for patternIdx := range group.Patterns {
		if !prof.Matches(patternIdx) {
			continue // a line without variables: Python TTP skips it
		}
		allMatches = r.matchPattern(group, patternIdx, 0, in, 0, len(inputData)+1, vars, obs != nil, sc, allMatches)
	}
	// A type method's raise on a match TTP evaluates fails the parse, before
	// any record is processed, as in TTP's run_re.
	if err := sc.err(); err != nil {
		r.raised.set(err)
		return nil, nil, nil
	}
	// run_re narrows the region to the last end match: matches past it are
	// dropped (#139).
	if keep := sc.cutKeep(); keep != nil {
		kept := allMatches[:0]
		for _, m := range allMatches {
			if keep(m.patternIdx, m.spanStart, m.spanEnd) {
				kept = append(kept, m)
			}
		}
		allMatches = kept
	}

	// Sort matches by position; at one position, in pattern order.
	sort.Slice(allMatches, func(i, j int) bool {
		if allMatches[i].spanStart == allMatches[j].spanStart {
			return allMatches[i].patternIdx < allMatches[j].patternIdx
		}
		return allMatches[i].spanStart < allMatches[j].spanStart
	})

	pl := r.pipelineFor(group, vars)
	ic := &itemizeCtx{root: r.treeResults, dyn: r.pathResolver.dynPathCache}
	fs := r.newFlatSaver(group, vars)
	var records []map[string]interface{}
	var items []interface{}
	keptNonDict := false
	asm := newAssembler(newAsmGroup(group), obs != nil, func(rec asmRecord) error {
		r.matchCollector.Clear()
		var smr *smRecord
		if obs != nil {
			smr = obs.recordTree(group, allMatches, rec.used)
		}
		value, keep, itemized, err := r.runPipeline(pl, rec.result, vars, false, ic)
		if err != nil {
			return err
		}
		if !keep {
			if smr != nil {
				smr.dropped = true
			}
			return nil
		}
		if itemized {
			saved, err := fs.saveItem(value, smr)
			if saved {
				items = append(items, value)
			}
			return err
		}
		m, isMap := value.(map[string]interface{})
		if !isMap {
			// A group macro's result that is not a dict (#97).
			saved, err := fs.saveNonDict(value, smr)
			if saved {
				keptNonDict = true
			}
			return err
		}
		saved, err := fs.save(m, smr)
		if saved {
			records = append(records, m)
		}
		return err
	})
	for i, m := range allMatches {
		if err := asm.add(asmMatch{idx: i, pattern: m.patternIdx, start: m.spanStart, end: m.spanEnd, result: m.result}); err != nil {
			return nil, nil, err
		}
	}
	if err := asm.finish(len(inputData)); err != nil {
		return nil, nil, err
	}

	if pl.itemizes {
		// The group's result is the list of itemized values (TTP's itemize
		// makes the record's path end in "*").
		if len(items) == 0 {
			return nil, nil, nil
		}
		return items, nil, nil
	}
	return r.finishFlat(group, pl, fs, records, keptNonDict)
}

// flatSaver saves the records of a top group without children, each at its
// own path in the input's results as TTP's processgrp and save_curelements
// save them: the group's path is formed from the record's values (form_path,
// which drops a record whose path variable has no value), and the record is
// then stored there, made into a list, or merged (a "**" path).
type flatSaver struct {
	r       *Runtime
	vars    map[string]interface{}
	results map[string]interface{}
	obs     *smObserver
	group   *compiler.CompiledGroup
	segs    []string
	// static is the formed path when it has no variables, formed once.
	static []pathPart
	// yang is set when the group's records are YANG-validated; pathVals
	// then holds the path values forming each record's path removed.
	yang     bool
	pathVals pathValues
}

func (r *Runtime) newFlatSaver(group *compiler.CompiledGroup, vars map[string]interface{}) *flatSaver {
	fs := &flatSaver{r: r, vars: vars, results: r.treeResults, obs: r.smObs, group: group, segs: topPathSegments(group)}
	if fs.results == nil {
		fs.results = make(map[string]interface{})
	}
	if !strings.Contains(group.Name, "{{") {
		fs.static, _ = r.formPath(fs.segs, nil, vars)
	}
	fs.yang = r.yangValidator != nil && group.Attributes["yang"] != ""
	return fs
}

// save saves the record m (smr is its smRecord, nil when source maps are
// off). It reports whether m's path could be formed: a record that is then
// not stored (an empty record a list leaves out) still counts as kept. It
// fails where TTP raises saving it (saveCurElementsAt).
func (fs *flatSaver) save(m map[string]interface{}, smr *smRecord) (bool, error) {
	parts := fs.static
	if parts == nil {
		var taken map[string]interface{}
		if fs.yang {
			taken = takenPathValues(fs.segs, m)
		}
		var ok bool
		if parts, ok = fs.r.formPath(fs.segs, m, fs.vars); !ok {
			if smr != nil {
				smr.dropped = true
			}
			return false, nil
		}
		fs.pathVals.note(m, taken)
	}
	_, err := saveAt(fs.results, parts, m, smr, fs.obs)
	return err == nil, err
}

// saveNonDict saves a group macro's result that is not a dict (#97) as TTP
// saves it: form_path looks for the path's variables in it, then
// save_curelements adds it to a list like a record, or raises
// (nonDictPathCheck, saveCurElementsAt). It reports whether the value's
// path could be formed.
func (fs *flatSaver) saveNonDict(value interface{}, smr *smRecord) (bool, error) {
	parts := fs.static
	if parts == nil {
		if err := fs.r.nonDictPathCheck(fs.segs, value, fs.vars); err != nil {
			return false, err
		}
		var ok bool
		if parts, ok = fs.r.formPath(fs.segs, nil, fs.vars); !ok {
			if smr != nil {
				smr.dropped = true
			}
			return false, nil
		}
	}
	_, err := saveAt(fs.results, parts, value, smr, fs.obs)
	return err == nil, err
}

// saveItem saves an itemized value: TTP's itemize makes the path's last
// segment end in a single "*", so the values form a list there. It reports
// whether the value's path could be formed.
func (fs *flatSaver) saveItem(value interface{}, smr *smRecord) (bool, error) {
	parts, ok := fs.r.formPath(fs.segs, nil, fs.vars)
	if !ok {
		if smr != nil {
			smr.dropped = true
		}
		return false, nil
	}
	parts[len(parts)-1].formatter = "*"
	_, err := saveAt(fs.results, parts, value, smr, fs.obs)
	return err == nil, err
}

// inputLines is one input's data split into lines, with each line's offset
// (and a sentinel).
type inputLines struct {
	data    string
	lines   []string
	offsets []int
	// ascii is true when data is all ASCII: a regex then runs its ASCII
	// form on every line without scanning it (pyre.Regexp.ForText).
	ascii bool
}

func newInputLines(data string) *inputLines {
	lines := strings.Split(data, "\n")
	offsets := make([]int, len(lines)+1)
	offset := 0
	for i, line := range lines {
		offsets[i] = offset
		offset += len(line) + 1
	}
	offsets[len(lines)] = offset
	return &inputLines{data: data, lines: lines, offsets: offsets, ascii: pyre.IsASCII(data)}
}

// matchPattern appends the matches of one pattern of group (whose tree id is
// groupID) in the region [lo, hi) of the input to dst: a line-anchored
// pattern matches the lines that start in the region and end before hi, any
// other pattern the region's text. A line ending at hi or later is outside
// because TTP's line regexes need the newline after the line, and run_re's
// region ends just before the newline of the line it narrows to (the last
// end match). As in TTP's check_matches, a match that a condition
// rejects is dropped unless it is a start pattern's (its result is then
// nil), and a match that captures nothing is kept. With sm, each match keeps
// its submatch indices for the source map.
//
// With sc nil, a type method's raise fails the parse (r.raised): the region
// is the one run_re runs the pattern on (tree.go). Otherwise sc sees every
// match and raise and decides later (runReScope).
func (r *Runtime) matchPattern(group *compiler.CompiledGroup, patternIdx, groupID int, in *inputLines, lo, hi int, vars map[string]interface{}, sm bool, sc *runReScope, dst []patternMatch) []patternMatch {
	compiledPattern := group.Patterns[patternIdx]
	prof := group.Profile()
	startsRecord := prof.StartsRecord(patternIdx)
	if compiledPattern.HasAnchors {
		matchesBlank := prof.MatchesBlank(patternIdx)
		first := sort.SearchInts(in.offsets[:len(in.lines)], lo)
		for lineIdx := first; lineIdx < len(in.lines) && in.offsets[lineIdx]+len(in.lines[lineIdx]) < hi; lineIdx++ {
			// Trim only \r: Python TTP keeps leading and trailing spaces
			// and tabs, and the line regex allows trailing [\t ]* (#33).
			line := strings.TrimRight(in.lines[lineIdx], "\r")
			// Skip a blank line (empty, or only spaces and tabs) when the
			// pattern's regex can't match one (#162).
			if !matchesBlank && isBlank(line) {
				continue
			}
			var match []string
			var info *smMatchInfo
			if sm {
				if loc := compiledPattern.Regex.ForText(line, in.ascii).FindStringSubmatchIndex(line); loc != nil {
					match = submatchStrings(line, loc)
					info = &smMatchInfo{idx: loc, base: in.offsets[lineIdx]}
				}
			} else {
				match = compiledPattern.Regex.ForText(line, in.ascii).FindStringSubmatch(line)
			}
			if match == nil {
				continue
			}
			result, raise := r.extractMatchTTP(match, compiledPattern, vars)
			spanStart, spanEnd := in.offsets[lineIdx], in.offsets[lineIdx]+len(line)
			if sc != nil {
				sc.observe(patternIdx, spanStart, spanEnd, in.offsets[lineIdx]+len(in.lines[lineIdx]), raise)
			} else if raise != nil {
				r.raised.set(raise)
			}
			if result == nil && !startsRecord {
				continue
			}
			dst = append(dst, patternMatch{
				group:      groupID,
				patternIdx: patternIdx,
				spanStart:  spanStart,
				spanEnd:    spanEnd,
				result:     result,
				sm:         info,
			})
		}
		return dst
	}

	if lo < 0 {
		lo = 0
	}
	if hi > len(in.data) {
		hi = len(in.data)
	}
	if lo >= hi {
		return dst
	}
	region := in.data[lo:hi]
	for _, indices := range compiledPattern.Regex.ForText(region, in.ascii).FindAllStringSubmatchIndex(region, -1) {
		if len(indices) < 2 {
			continue
		}
		matchGroups := make([]string, len(indices)/2)
		for i := 0; i < len(indices); i += 2 {
			if indices[i] >= 0 && indices[i+1] >= 0 {
				matchGroups[i/2] = region[indices[i]:indices[i+1]]
			}
		}
		result, raise := r.extractMatchTTP(matchGroups, compiledPattern, vars)
		if sc != nil {
			sc.observe(patternIdx, lo+indices[0], lo+indices[1], lo+indices[1], raise)
		} else if raise != nil {
			r.raised.set(raise)
		}
		if result == nil && !startsRecord {
			continue
		}
		var info *smMatchInfo
		if sm {
			info = &smMatchInfo{idx: indices, base: lo}
		}
		dst = append(dst, patternMatch{
			group:      groupID,
			patternIdx: patternIdx,
			spanStart:  lo + indices[0],
			spanEnd:    lo + indices[1],
			result:     result,
			sm:         info,
		})
	}
	return dst
}

// finishFlat finishes a top group without children after its records were
// saved: a group that kept no record gets one from default= or its start
// line's default() values (saved like any other, unless the group is void),
// and the group's YANG validation is set up. It returns the group's records.
func (r *Runtime) finishFlat(group *compiler.CompiledGroup, pl *groupPipeline, fs *flatSaver, records []map[string]interface{}, keptNonDict bool) (interface{}, []yangJob, error) {
	obs := r.smObs
	void := isVoidGroup(group)
	var saveErr error
	saveDefault := func(m map[string]interface{}) {
		if void || saveErr != nil {
			return
		}
		var smr *smRecord
		if obs != nil {
			smr = obs.newRecord(group)
		}
		saved, err := fs.save(m, smr)
		if saved {
			records = append(records, m)
		}
		saveErr = err
	}

	// A group that kept no record, with a default= string, gives a record
	// of every variable set to it (Python TTP's default start).
	// A macro's result that is not a dict counts as a kept record.
	if len(records) == 0 && !keptNonDict && pl.hasDefaultStr && len(pl.defaultVars) > 0 {
		m := make(map[string]interface{}, len(pl.defaultVars))
		for _, name := range pl.defaultVars {
			m[name] = pl.defaultString
		}
		saveDefault(m)
	}

	var jobs []yangJob
	if r.yangValidator != nil && records != nil {
		if yangPath, ok := group.Attributes["yang"]; ok && yangPath != "" {
			jobs = append(jobs, yangJob{key: group.Name, path: yangPath, name: group.Name, group: group, data: fs.pathVals.restoreAll(records)})
		}
	}

	// A group that kept no record, with default() on its start line, gives
	// a record of those defaults (TTP's has_start_re_default).
	if len(records) == 0 && !keptNonDict {
		if defaultMatch := startLineDefaultsRecord(group); defaultMatch != nil {
			saveDefault(defaultMatch)
		}
	}
	if saveErr != nil {
		return nil, nil, saveErr
	}
	if len(records) == 0 {
		return nil, jobs, nil
	}
	return records, jobs, nil
}

// startLineDefaultsRecord returns the record Parse gives for a group that
// matched nothing when its start line (first pattern) has a variable with
// default(): every variable of the group with default(), set to its default
// value (the first pattern's value wins for a name used on several lines).
// It returns nil when the start line has no default().
func startLineDefaultsRecord(group *compiler.CompiledGroup) map[string]interface{} {
	if len(group.Patterns) == 0 {
		return nil
	}
	hasStartDefault := false
	defaultValues := make(map[string]interface{})
	for pi, cp := range group.Patterns {
		for varName, variable := range cp.Variables {
			if pattern.IsIndicatorVar(varName) {
				continue
			}
			for _, c := range variable.Calls().All {
				if c.Name != "default" {
					continue
				}
				if pi == 0 {
					hasStartDefault = true
				}
				// The first pattern takes precedence.
				if _, exists := defaultValues[varName]; !exists {
					defaultValues[varName] = defaultOf(c)
				}
				break
			}
		}
		if pi == 0 && !hasStartDefault {
			return nil
		}
	}
	if len(defaultValues) == 0 {
		return nil
	}
	return defaultValues
}

// parseGroupStream is the streaming variant of parseGroup. It matches the
// input a line at a time and feeds the matches to the same record assembler
// parseGroup uses for a group without children (assembler.go), invoking fn
// for each finished record instead of collecting them. The assembler holds
// only the current line's matches and the current record, so memory stays
// bounded however large the input is. In a group with an end line, a first
// pass (scanCut) finds run_re's cut, so the matches past it are dropped as
// they come (#139).
//
// Caller must verify group.Streamable == true. parseGroupStream does not
// re-check (entry gate is in Runtime.ParseStream).
//
// Streamability guarantees simplify the body:
//   - No nested groups → no recursion needed
//   - No aggregating group functions (itemize, expand, ...)
//   - Group chain functions are from the per-record allowlist
//   - Every pattern is line-anchored, so a line's matches share a position
func (r *Runtime) parseGroupStream(
	group *compiler.CompiledGroup,
	inputData string,
	vars map[string]interface{},
	fn func(record map[string]interface{}, srcRange [2]int, groupPath string) error,
) error {
	if len(group.Patterns) == 0 {
		return nil
	}
	prof := group.Profile()

	// kept is set once a record survives the chain and macro. If none does,
	// Parse gives a record of start-line defaults (see the end of this
	// function).
	kept := false
	pl := r.pipelineFor(group, vars)
	sc := newRunReScope(group)

	asm := newAssembler(newAsmGroup(group), false, func(rec asmRecord) error {
		if sc.certain {
			// A raise that fails the parse was seen: emit nothing more.
			return nil
		}
		r.matchCollector.Clear()
		// The same per-record steps Parse runs (pipeline.go). The
		// streamability gate keeps out itemize, whose result is not a
		// stream of records.
		value, keep, itemized, err := r.runPipeline(pl, rec.result, vars, false, nil)
		if err != nil {
			return err
		}
		if !keep {
			return nil // dropped by a group function
		}
		if itemized {
			return fmt.Errorf("parseGroupStream: group %q itemizes its records; streamability classifier bug", group.Name)
		}
		filtered, isMap := value.(map[string]interface{})
		// The record survived the chain and macro, so Parse would not make
		// its record of start-line defaults, even if the record is empty.
		kept = true
		if !isMap {
			// A group macro's result that is not a dict (#97). Parse saves
			// it as TTP does, in a list of the group's records or failing
			// where TTP raises; a stream emits dicts, so it fails. That
			// includes an empty string or list and 0: where Parse puts
			// one depends on the records around it (TTP's value_to_list
			// adds it to a list without checking it is truthy).
			return fmt.Errorf("group %q: a macro returned a value of type %s, which ParseStream can't emit as a record (Parse saves it as TTP does)", group.Name, pyTypeName(value))
		}
		if len(filtered) == 0 {
			// Parse keeps an empty record only where TTP's
			// save_curelements does; a stream has no use for one.
			return nil
		}
		return fn(filtered, rec.srcRange, group.NormalizedPath)
	})

	// Streamability rule 4: every pattern must be line-anchored (or the group
	// must have _start_; in practice the engine auto-anchors). Enforce
	// HasAnchors here so we can iterate line-major. If a non-anchored pattern
	// slips through, treat it as a streamability classifier bug.
	for patternIdx, p := range group.Patterns {
		if !p.HasAnchors {
			return fmt.Errorf(
				"parseGroupStream: pattern %d in group %q is not line-anchored; "+
					"streamability classifier bug",
				patternIdx, group.Name)
		}
	}

	// Line-major, pattern-major iteration: the matches of a line share its
	// start offset, which is the position the assembler resolves them at, and
	// come in pattern order, as in parseGroup's sorted matches.
	//
	// We walk the input as a single string with manual newline scanning
	// (instead of strings.Split) to avoid materializing a slice of ~256K
	// string headers (~4 MB for the phy fixture).
	totalLen := len(inputData)
	matchIdx := 0
	allASCII := pyre.IsASCII(inputData)

	// run_re's cut, known up front, drops the matches past the last end
	// match (#139); nil keeps every match.
	var keep func(pi, start, end int) bool
	if prof.HasEnd() {
		keep = scanCut(group, inputData)
	}

	pos := 0
	for pos <= totalLen {
		// Find next newline (or end of input).
		nl := strings.IndexByte(inputData[pos:], '\n')
		var rawLine string
		var lineStartOffset = pos
		if nl < 0 {
			rawLine = inputData[pos:]
			pos = totalLen + 1 // terminate loop
		} else {
			rawLine = inputData[pos : pos+nl]
			pos = pos + nl + 1
		}

		// Trim only \r, as matchPattern does (#33). scanCut (ttp_scope.go)
		// repeats these line rules for the _end_ cut; keep the two in step.
		line := strings.TrimRight(rawLine, "\r")
		blank := isBlank(line)

		for patternIdx, compiledPattern := range group.Patterns {
			if !prof.Matches(patternIdx) {
				continue // a line without variables: Python TTP skips it
			}

			// Skip a blank line when the pattern's regex can't match one,
			// as matchPattern does (#162).
			if blank && !prof.MatchesBlank(patternIdx) {
				continue
			}

			match := compiledPattern.Regex.ForText(line, allASCII).FindStringSubmatch(line)
			if match == nil {
				continue
			}

			result, raise := r.extractMatchTTP(match, compiledPattern, vars)
			sc.observe(patternIdx, lineStartOffset, lineStartOffset+len(line), lineStartOffset+len(rawLine), raise)
			if result == nil && !prof.StartsRecord(patternIdx) {
				continue
			}
			lineEnd := lineStartOffset + len(line)
			if keep != nil && !keep(patternIdx, lineStartOffset, lineEnd) {
				continue
			}
			if err := asm.add(asmMatch{
				idx:     matchIdx,
				pattern: patternIdx,
				start:   lineStartOffset,
				end:     lineEnd,
				result:  result,
			}); err != nil {
				return err
			}
			matchIdx++
		}
		sc.compact()
	}

	// A type method's raise on a match TTP evaluates fails the parse. The
	// records after a raise known to count were not emitted.
	if err := sc.err(); err != nil {
		r.raised.set(err)
		return err
	}

	// The last record ends at the end of the input.
	if err := asm.finish(totalLen); err != nil {
		return err
	}

	// Parse gives a record of defaults when nothing survived and the start
	// line has default(). That record covers no input text, so its srcRange
	// is the empty range [0, 0] at the start of the input (the same range
	// whether or not the input is empty); groupPath is the group's path, as
	// for any record. Like parseGroup, it is not passed through the chain or
	// the macro.
	if !kept {
		if defaults := startLineDefaultsRecord(group); defaults != nil {
			if err := fn(defaults, [2]int{0, 0}, group.NormalizedPath); err != nil {
				return err
			}
		}
	}

	return nil
}

// processFunctions runs a match variable's function calls on value. The
// calls were read when the template compiled (MatchVariable.Calls), so
// nothing is parsed per match.
// Returns an error with message "condition_failed" if a condition function returns false
//
// newFields collects the fields a macro adds to the match by returning a
// (value, dict) tuple; the caller adds them after the variable's value, as
// TTP's check_matches does.
func (r *Runtime) processFunctions(value interface{}, calls []*call.Call, vars map[string]interface{}, matchData map[string]interface{}, varName string, defaultFallback bool, newFields *map[string]interface{}) (interface{}, error) {
	result := value

	// Pre-allocate kwargs map only if needed (for functions that require vars)
	// Most functions don't need vars, so we avoid the allocation overhead
	var kwargs map[string]interface{}
	needsVars := false

	for _, c := range calls {
		funcName := c.Name
		// A string argument naming a template variable is that variable's
		// value.
		args := c.ResolvedStrs(vars)
		hasKeywordArgs := len(c.Kwargs) > 0
		keywordArgs := c.KwargStrs

		if funcName == "macro" && !r.matchFuncOverridden(funcName) {
			v, keep, fields, err := r.runMatchMacro(result, c, varName)
			if err != nil {
				return nil, err
			}
			if !keep {
				return nil, fmt.Errorf("condition_failed")
			}
			result = v
			if len(fields) > 0 {
				if *newFields == nil {
					*newFields = make(map[string]interface{}, len(fields))
				}
				for k, fv := range fields {
					(*newFields)[k] = fv
				}
			}
			continue
		}

		// default() is no match function in TTP: its value is the group's
		// default for a record without the variable. A matched value is
		// kept as it is, an empty or blank one too (#165). gottp's one
		// extension: the .*? the engine gives a default() variable without
		// a pattern of its own (#64) matches a missing last column, and
		// that empty capture takes the default.
		if funcName == "default" && !r.matchFuncOverridden(funcName) {
			if defaultFallback && strings.TrimSpace(fmt.Sprintf("%v", result)) == "" {
				result = defaultOf(c)
			}
			continue
		}

		// let and copy add a field as TTP's new_field does: after the
		// variable's own value, so a field of the variable's name wins.
		// Their arguments are Python values, not read as template
		// variables (TTP's let and copy aren't in get_arg_from_vars).
		if (funcName == "let" || funcName == "copy") && !r.matchFuncOverridden(funcName) {
			v, field, fieldValue, ok := letOrCopy(funcName, result, c)
			if ok {
				result = v
				if field != "" {
					if *newFields == nil {
						*newFields = make(map[string]interface{}, 1)
					}
					(*newFields)[field] = fieldValue
				}
				continue
			}
		}

		// Get function from registry (checks runtime overrides first)
		fn, ok := r.getMatchFunc(funcName)
		if !ok {
			newResult, handled, err := r.matchTypeMethod(result, c)
			if err != nil {
				// The caller decides whether TTP evaluates this match
				// at all (runReScope), and so whether the parse fails.
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w (Python TTP's parse fails with this exception)", varName, c.Text, err)}
			}
			if !handled {
				// Not a function, nor a method of the value's type: skipped,
				// keeping the value, as TTP does (the compiler warned about
				// a name that is a method of no type).
				continue
			}
			if b, isBool := newResult.(bool); isBool {
				// True or False is a filter.
				if !b {
					return nil, fmt.Errorf("condition_failed")
				}
				continue
			}
			result = newResult
			continue
		}

		// Only create kwargs map if function needs it (chain, a user macro function, or functions that use vars)
		// This avoids unnecessary map creation and copying for most functions
		needsKwargs := funcName == "equal" || funcName == "notequal" || funcName == "macro" || funcName == "lookup" || funcName == "gpvlookup" || funcName == "rlookup" || funcName == "let" || funcName == "record" || funcName == "set" || funcName == "replaceall" || funcName == "resuball" || funcName == "unrange" || hasKeywordArgs
		if needsKwargs {
			if !needsVars {
				kwargs = make(map[string]interface{}, len(vars)+len(keywordArgs)+3) // Pre-allocate with capacity
				// Copy template variables only when needed
				for k, v := range vars {
					kwargs[k] = v
				}
				needsVars = true
			}
			// Merge keyword arguments into kwargs (override template vars)
			for k, v := range keywordArgs {
				kwargs[k] = v
			}

			// Add recorded vars (from record() function) - these override template vars
			if r.recordedVars != nil {
				for k, v := range r.recordedVars {
					kwargs[k] = v
				}
			}
			// Pass r.recordedVars to record() function so it can store values globally
			kwargs["_recorded_vars"] = r.recordedVars

			// set() sets its argument as Python reads it: set(True) is a
			// bool. A string argument may name a template variable, which
			// set() looks up itself.
			if funcName == "set" {
				delete(kwargs, "_set_value")
				if len(c.Args) > 0 {
					if _, isStr := c.Args[0].(string); !isStr {
						kwargs["_set_value"] = c.Args[0]
					}
				}
			}

			// equal() and notequal() compare with their argument as Python
			// reads it, by type and value (TTP's data == value), so "True"
			// doesn't equal True. A string naming a template variable is
			// that variable's value, as for every argument.
			if funcName == "equal" || funcName == "notequal" {
				delete(kwargs, "_equal_value")
				if len(c.Args) > 0 {
					v := c.Args[0]
					if s, isStr := v.(string); isStr {
						if vv, ok := vars[s]; ok {
							v = vv
						}
					}
					kwargs["_equal_value"] = v
				}
			}

			// Pass match result data structure to let and set functions so they can set additional fields
			if funcName == "let" || funcName == "set" {
				if matchData != nil {
					kwargs["_match_data"] = matchData
				}
				if varName != "" {
					kwargs["_var_name"] = varName
				}
			}

			// Pass lookup tables to lookup functions
			if funcName == "lookup" || funcName == "gpvlookup" || funcName == "rlookup" {
				// Build lookup tables map from compiled lookups
				lookupTables := make(map[string]map[string]interface{})
				if r.compiled.Lookups != nil {
					for _, lookup := range r.compiled.Lookups {
						if lookup.Data != nil {
							// Type assert lookup.Data to map[string]interface{}
							if dataMap, ok := lookup.Data.(map[string]interface{}); ok {
								lookupTables[lookup.Name] = dataMap
							}
						}
					}
				}
				// Merge runtime lookups (from ParseOptions) - these override compiled lookups
				if r.runtimeLookups != nil {
					for name, data := range r.runtimeLookups {
						lookupTables[name] = data
					}
				}
				kwargs["_lookup_tables"] = lookupTables
				// Also pass match data for add_field support
				if matchData != nil {
					kwargs["_match_data"] = matchData
				}
			}
		} else if !hasKeywordArgs {
			// Most functions don't need kwargs, pass nil to avoid allocation
			// But if we parsed keyword args above, we need to keep the kwargs map
			kwargs = nil
		}

		// Execute function
		newResult, err := fn(result, args, kwargs)
		if err != nil {
			// A regex the function can't compile: Python raises re.error,
			// which fails TTP's parse (#151).
			var rerr *pyre.Error
			if errors.As(err, &rerr) {
				if rerr.Unsupported {
					return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w", varName, funcName, err)}
				}
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w (Python TTP's parse fails with this exception)", varName, funcName, err)}
			}
			return nil, fmt.Errorf("function %s failed: %w", funcName, err)
		}

		// Check if result is a ConditionResult
		if condResult, ok := newResult.(*match.ConditionResult); ok {
			// If condition is false, reject the match
			if !condResult.Condition {
				return nil, fmt.Errorf("condition_failed")
			}
			// Condition passed, use the value
			result = condResult.Value
		} else {
			result = newResult
		}
	}

	return result, nil
}

// extractMatchTTP extracts a match's values with Python TTP's
// check_matches semantics: a condition that rejects any variable rejects the
// whole match (nil), and a joinmatches variable keeps its value as is, so
// the assembler's join can tell a list value from a single one. raise is
// the first Python exception a type method raised (the variable is then
// left out); whether it fails the parse is the caller's to decide.
func (r *Runtime) extractMatchTTP(match []string, compiledPattern *pattern.CompiledPattern, vars map[string]interface{}) (result map[string]interface{}, raise error) {
	// Use the preserved variable order from the pattern
	varNames := compiledPattern.VariableOrder
	if len(varNames) == 0 {
		// Fallback: iterate through map (order not guaranteed)
		for varName := range compiledPattern.Variables {
			varNames = append(varNames, varName)
		}
	}

	// Pre-size result map: most variables produce a single key, so VariableOrder
	// length is a tight upper bound and avoids map growth/rehash for wide patterns.
	result = make(map[string]interface{}, len(varNames))
	varIndex := 1 // First capture group is at index 1 (index 0 is full match)

	// Extract values in order
	for _, varName := range varNames {
		variable, ok := compiledPattern.Variables[varName]
		if !ok {
			continue
		}

		var value interface{}
		if compiledPattern.WholeMatch {
			// The line's regex was cut at _start_/_end_ and has no capture
			// left: as TTP's check_matches does with an empty groupdict,
			// every variable (the indicator too) gets the whole match,
			// which in TTP starts with the line's "\n" anchor. A variable
			// with ignore saves nothing in TTP.
			if varName == pattern.VarIgnore || hasIgnoreFunction(variable) {
				continue
			}
			value = "\n" + match[0]
		} else if pattern.IsNonCapturingVar(varName) {
			// Skip special variables that don't save values
			// Note: _line_ should NOT be skipped - it captures the line content when used with joinmatches
			varIndex++
			continue
		} else if varIndex < len(match) {
			// For variables with set(), we need to process them even if they don't match (varIndex >= len(match))
			// The set() function will set the value regardless of what was matched
			value = match[varIndex]
		} else if variable.HasSet {
			// Variable with set() didn't match - use empty string as value
			// The set() function will set the actual value
			value = ""
		} else {
			// Variable didn't match and doesn't have set() - skip it
			varIndex++
			continue
		}

		// Apply functions if any (but handle joinmatches specially).
		// Pass result + variable.Name as explicit matchData/varName so we
		// avoid cloning vars per variable just to inject _match_data/_var_name.
		var processedValue interface{}
		var err error
		// A joinmatches variable runs its other functions; the assembler
		// joins the values.
		calls := variable.Calls().All
		if variable.HasJoinMatches {
			calls = variable.Calls().NoJoin
		}
		var newFields map[string]interface{}
		processedValue, err = r.processFunctions(value, calls, vars, result, variable.Name, variable.DefaultFallback, &newFields)
		if err != nil {
			// Check if it's a condition failure
			if strings.Contains(err.Error(), "condition_failed") {
				// Reject entire match
				return nil, raise
			}
			if raise == nil {
				raise = asPyRaise(err)
			}
			// Other error, log but continue
			continue
		}

		// If variable has set() function, it should set a value in the match result
		// The set function should have already set it via _match_data
		// For set(), we don't save the processedValue - the set function sets the value directly
		if variable.HasSet {
			// The set function should have already set the value in result via _match_data
			// Don't overwrite it with processedValue - set() handles the value setting
			// Just skip saving processedValue - the value is already set by set()
			for k, v := range newFields {
				result[k] = v
			}
			varIndex++
			continue
		}

		// For joinmatches, we still need to add the value to result
		// so it can be collected during merging
		// Store the processed value as-is (to_list will have already wrapped it if needed)
		// The value will be collected during the merging phase
		// A joinmatches value is stored as is; the assembler joins it.
		result[variable.Name] = processedValue
		// Fields a macro added, after the value, as TTP adds them.
		for k, v := range newFields {
			result[k] = v
		}
		varIndex++
	}

	return result, raise
}

// matchFuncOverridden reports whether a parse or compile option replaces
// the match function name.
func (r *Runtime) matchFuncOverridden(name string) bool {
	if r.runtimeFunctions != nil {
		if _, ok := r.runtimeFunctions.Match[name]; ok {
			return true
		}
	}
	if r.compileFunctions != nil {
		if _, ok := r.compileFunctions.Match[name]; ok {
			return true
		}
	}
	return false
}

// runMatchMacro runs a match variable's macro(name) on value, as Python
// TTP's match macro() (ttp/match/macro.py) and check_matches do:
//
//   - a name no macro block defines is skipped;
//   - True and None keep the value, False drops the match (keep false);
//   - a two-item tuple whose second item is a dict gives the value and
//     fields to add to the match (fields);
//   - anything else replaces the value (a tuple is a list, #146);
//   - a KeyError inside the macro keeps the value: check_matches catches
//     it, finds no method "macro" on the value and logs an error;
//   - any other error fails the parse (a pyRaise).
//
// The name is the call's argument as written: TTP doesn't read it as a
// template variable (#147).
func (r *Runtime) runMatchMacro(value interface{}, c *call.Call, varName string) (result interface{}, keep bool, fields map[string]interface{}, err error) {
	name := strings.TrimSpace(compiler.MacroName(c))
	if name == "" {
		return value, true, nil, nil
	}
	fail := func(err error) error {
		return &pyRaise{fmt.Errorf("match variable %q: macro %s failed: %w (Python TTP's parse fails with this exception)", varName, name, err)}
	}
	lang := r.macroLanguage()
	if r.macroRegistry.HasGoMacro(name) {
		// A Go macro takes a map, and a match value isn't one.
		fail = func(err error) error {
			return &pyRaise{fmt.Errorf("match variable %q: macro %s failed: %w", varName, name, err)}
		}
	}
	if lang != "starlark" || r.macroRegistry.HasGoMacro(name) {
		res, err := r.macroRegistry.ExecuteMacro(lang, name, value, nil)
		if err != nil {
			if macroErrorIsNotFound(err) || macro.IsKeyError(err) {
				return value, true, nil, nil
			}
			return nil, false, nil, fail(err)
		}
		switch v := res.(type) {
		case nil:
			return value, true, nil, nil
		case bool:
			return value, v, nil, nil
		}
		return res, true, nil, nil
	}
	engine := r.macroRegistry.GetStarlarkEngine()
	res, err := engine.ExecuteMacroStarlark(name, engine.GoToStarlark(value), nil)
	if err != nil {
		if macroErrorIsNotFound(err) || macro.IsKeyError(err) {
			return value, true, nil, nil
		}
		return nil, false, nil, fail(err)
	}
	switch v := res.(type) {
	case starlark.NoneType:
		return value, true, nil, nil
	case starlark.Bool:
		return value, bool(v), nil, nil
	case starlark.Tuple:
		if len(v) == 2 {
			if d, ok := v[1].(*starlark.Dict); ok {
				fields, _ := engine.StarlarkToGo(d).(map[string]interface{})
				return engine.StarlarkToGo(v[0]), true, fields, nil
			}
		}
	}
	return engine.StarlarkToGo(res), true, nil, nil
}

// hasIgnoreFunction reports whether v has an ignore function.
func hasIgnoreFunction(v *pattern.MatchVariable) bool {
	for _, f := range v.Functions {
		if pattern.FunctionName(f) == pattern.VarIgnore {
			return true
		}
	}
	return false
}

// matchTypeMethod is the fallback for a match function name that isn't a
// match function: Python TTP then runs the value's own method or attribute
// of that name (getattr(data, name), ttp.py:2464), a Python 3.12 method of
// str, int, float, bool, list or dict ported by package pymethod. handled
// is false when the value's type has no such method (TTP's AttributeError,
// which keeps the value). A bool result is a filter. err is a Python
// exception, which fails TTP's parse. The arguments are the call's Python
// values, as TTP passes them (template variables don't replace them).
func (r *Runtime) matchTypeMethod(value interface{}, c *call.Call) (result interface{}, handled bool, err error) {
	return pymethod.Call(value, c)
}

// macroErrorIsNotFound reports whether err is the error of running a macro
// name no macro block defines, which Python TTP skips, as opposed to a real
// failure of a macro that exists: a runtime error, or a NameError for a name
// the macro uses but its block never defines (#26, #146). Only the former is
// swallowed. The macro engines return macro.ErrMacroNotFound for it, so an
// error that merely mentions "not found" (a KeyError for the key
// "route not found") is not mistaken for it.
func macroErrorIsNotFound(err error) bool {
	return errors.Is(err, macro.ErrMacroNotFound)
}

// processInputFunctions processes input functions for a given input
func (r *Runtime) processInputFunctions(inputName string, data string, vars map[string]interface{}) (string, error) {
	// Find the input configuration
	var inputConfig *compiler.CompiledInput
	for _, input := range r.compiled.Inputs {
		if input.Name == inputName {
			inputConfig = input
			break
		}
	}

	if inputConfig == nil {
		// No input config found, return data as-is
		return data, nil
	}

	result := data

	// TTP runs the function attributes in the order the tag gives them.
	attrs := inputConfig.FunctionAttrs
	if len(attrs) == 0 {
		attrs = []string{"extract_commands", "functions", "macro"}
	}
	for _, attr := range attrs {
		var stop bool
		var err error
		switch attr {
		case "extract_commands":
			result, stop, err = r.runInputExtractCommands(inputConfig, result)
		case "functions":
			result, stop, err = r.runInputCalls(inputConfig, result, vars)
		case "macro":
			// TTP reads the attribute as the call macro(value), one name
			// (the compiler rejects macro="" and macro="a, b", #146).
			if inputConfig.Macro != "" {
				result, stop, err = r.runInputMacro(compiler.MacroAttrName(inputConfig.Macro), result)
			}
		}
		if err != nil {
			return "", err
		}
		if stop {
			return result, nil
		}
	}
	return result, nil
}

// runInputExtractCommands runs the input's extract_commands attribute.
func (r *Runtime) runInputExtractCommands(inputConfig *compiler.CompiledInput, data string) (result string, stop bool, err error) {
	if len(inputConfig.ExtractCommands) == 0 {
		return data, false, nil
	}
	fn, ok := r.getInputFunc("extract_commands")
	if !ok {
		return data, false, nil
	}
	processed, shouldContinue, err := fn(data, inputConfig.ExtractCommands, nil)
	if err != nil {
		return "", false, err
	}
	if !shouldContinue {
		return "", true, nil // Condition failed, stop processing
	}
	return processed, false, nil
}

// runInputCalls runs the input's functions attribute, read when the
// template compiled.
func (r *Runtime) runInputCalls(inputConfig *compiler.CompiledInput, data string, vars map[string]interface{}) (result string, stop bool, err error) {
	result = data
	for _, c := range inputConfig.Calls() {
		// Get function from registry (checks runtime overrides first)
		fn, ok := r.getInputFunc(c.Name)
		if !ok && c.Name == "macro" {
			if result, stop, err = r.runInputMacro(compiler.MacroName(c), result); err != nil || stop {
				return result, stop, err
			}
			continue
		}
		if !ok {
			// Not an input function: skipped, as TTP does (the compiler
			// warned about the name).
			continue
		}
		processed, shouldContinue, err := fn(result, c.ResolvedArgs(vars), nil)
		if err != nil {
			return "", false, fmt.Errorf("input function %s failed: %w", c.Name, err)
		}
		if !shouldContinue {
			return "", true, nil // Condition failed, stop processing
		}
		result = processed
	}
	return result, false, nil
}

// runInputMacro runs macro name on an input's text, as Python TTP's input
// macro() (ttp/input/macro.py) does: a name no macro block defines is
// skipped, True and None keep the text, and False keeps it but stops the
// input's other functions (stop). Any other result replaces the text. A
// macro that fails fails the parse, as in TTP (#146). The name is looked up
// as written, never as a template variable (#147).
func (r *Runtime) runInputMacro(name, data string) (result string, stop bool, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return data, false, nil
	}
	res, err := r.macroRegistry.ExecuteMacro(r.macroLanguage(), name, data, nil)
	if err != nil {
		if macroErrorIsNotFound(err) {
			return data, false, nil
		}
		return "", false, fmt.Errorf("input macro %s failed: %w", name, err)
	}
	switch v := res.(type) {
	case nil:
		return data, false, nil
	case bool:
		return data, !v, nil
	case string:
		return v, false, nil
	default:
		return fmt.Sprintf("%v", v), false, nil
	}
}

// macroLanguage is the template's macro language: the first macro block's
// that names one, else Starlark.
func (r *Runtime) macroLanguage() string {
	for _, m := range r.compiled.Macros {
		if m.Language != "" {
			return m.Language
		}
	}
	return "starlark"
}

// processOutputFunctions processes output functions for results.
//
// formatted reports whether the final value is a formatter's output (the
// last output that changed the results had a format). The caller uses it
// to keep the per_input list wrap for formatter output (#98) without
// wrapping a value an output macro or function returned.
func (r *Runtime) processOutputFunctions(results interface{}, vars map[string]interface{}) (result interface{}, formatted bool, err error) {
	result = results

	// Process each output configuration
	for _, outputConfig := range r.compiled.Outputs {
		// Python TTP runs an output's functions (the functions attribute
		// and the macro attribute, in attribute order) before its
		// formatter (ttp/ttp.py _outputter_class.run).
		if outputConfig.Macro != "" && outputConfig.MacroBeforeFunctions {
			if result, err = r.runOutputMacroAttr(outputConfig.Macro, result); err != nil {
				return nil, false, err
			}
			formatted = false
		}
		// The functions attribute, read when the template compiled.
		for _, c := range outputConfig.Calls() {
			funcName := c.Name
			// Positional arguments, then keyword arguments as "key=value",
			// as output functions have always taken them; the keyword
			// arguments are also in kwargs, as Python values.
			args := c.ResolvedArgs(vars)
			// Get function from registry (checks runtime overrides first)
			fn, ok := r.getOutputFunc(funcName)
			if !ok {
				if funcName == "macro" {
					// Python TTP's macro(data, macro_name): one name, as
					// written (the compiler checked the call, #146; TTP
					// doesn't read the name as a template variable, #147).
					if result, err = r.runOutputMacro(strings.TrimSpace(compiler.MacroName(c)), result); err != nil {
						return nil, false, err
					}
					formatted = false
				}
				// Other unknown functions are skipped (Python TTP logs an
				// error and skips them; the compiler warned about the name).
				continue
			}

			kwargs := c.KwargValues()
			if kwargs == nil {
				kwargs = make(map[string]interface{})
			}

			// Execute function
			processed, err := fn(result, args, kwargs)
			if err != nil {
				return nil, false, fmt.Errorf("output function %s failed: %w", funcName, err)
			}
			result = processed
			formatted = false
		}
		if outputConfig.Macro != "" && !outputConfig.MacroBeforeFunctions {
			if result, err = r.runOutputMacroAttr(outputConfig.Macro, result); err != nil {
				return nil, false, err
			}
			formatted = false
		}

		// Apply format conversion if format is specified
		if outputConfig.Format != "" && outputConfig.Format != "raw" {
			// Get format function from registry (checks runtime overrides first)
			formatFn, ok := r.getOutputFunc(outputConfig.Format)
			if !ok {
				return nil, false, fmt.Errorf("unknown output format: %s", outputConfig.Format)
			}

			// Prepare kwargs from output config attributes
			kwargs := make(map[string]interface{})
			if outputConfig.Attributes != nil {
				for k, v := range outputConfig.Attributes {
					kwargs[k] = v
				}
			}

			// Add path if specified
			if outputConfig.Path != "" {
				kwargs["path"] = outputConfig.Path
			}

			// Add headers if specified
			if outputConfig.Headers != "" {
				kwargs["headers"] = outputConfig.Headers
			}

			// Check if returner is "terminal"
			// When returner="terminal", Python TTP outputs formatted data to stdout
			// but still returns the original parsed data structure
			// We need to output formatted data but keep original data for return value
			returnerIsTerminal := outputConfig.Returner == "terminal"
			var originalResult interface{} // Will save original result before formatting

			// Save original result before formatting (for terminal returner)
			if returnerIsTerminal {
				originalResult = result
			}

			// For per_input results, format each input's results separately
			// Python TTP applies formatters to each input's results individually
			// Exception: JSON and some formatters format the entire result list
			if resultList, ok := result.([]interface{}); ok {
				// For JSON formatter, format the entire list (not each item)
				if outputConfig.Format == "json" || outputConfig.Format == "yaml" || outputConfig.Format == "pprint" {
					formatted, err := formatFn(result, nil, kwargs)
					if err != nil {
						return nil, false, fmt.Errorf("output format %s failed: %w", outputConfig.Format, err)
					}
					result = formatted
				} else {
					// For other formatters, format each input's results separately
					// BUT: Python TTP's table formatter takes the whole results
					// list and flattens each input's result into one table. An
					// input's result is a dict, or a list of matches when the
					// template has a top-level anonymous group (#62).
					if outputConfig.Format == "table" {
						allTableable := true
						for _, item := range resultList {
							switch item.(type) {
							case map[string]interface{}, []interface{}:
							default:
								allTableable = false
							}
							if !allTableable {
								break
							}
						}
						if allTableable {
							// Anonymous group results - combine into single table
							formatted, err := formatFn(resultList, nil, kwargs)
							if err != nil {
								return nil, false, fmt.Errorf("output format %s failed: %w", outputConfig.Format, err)
							}
							// formatTable returns [][]interface{} (table structure: [[headers], [row1], [row2], ...])
							// For per_input, Python TTP wraps it once: [[headers, row1, row2, ...]]
							// So we need to convert [][]interface{} to []interface{} and wrap it
							if tableResult, ok := formatted.([][]interface{}); ok {
								// Convert table to list of rows: [[headers], [row1], [row2], ...] -> [headers, row1, row2, ...]
								tableList := make([]interface{}, len(tableResult))
								for i, row := range tableResult {
									tableList[i] = row
								}
								result = []interface{}{tableList}
							} else {
								result = formatted
							}
						} else {
							// Not anonymous group - format each input separately
							formattedList := make([]interface{}, len(resultList))
							for i, inputResult := range resultList {
								formatted, err := formatFn(inputResult, nil, kwargs)
								if err != nil {
									return nil, false, fmt.Errorf("output format %s failed: %w", outputConfig.Format, err)
								}
								formattedList[i] = formatted
							}
							result = formattedList
						}
					} else {
						// Other formatters - format each input separately
						formattedList := make([]interface{}, len(resultList))
						for i, inputResult := range resultList {
							formatted, err := formatFn(inputResult, nil, kwargs)
							if err != nil {
								return nil, false, fmt.Errorf("output format %s failed: %w", outputConfig.Format, err)
							}
							formattedList[i] = formatted
						}
						result = formattedList
					}
				}
			} else {
				// Execute format function
				formatted, err := formatFn(result, nil, kwargs)
				if err != nil {
					return nil, false, fmt.Errorf("output format %s failed: %w", outputConfig.Format, err)
				}
				result = formatted
			}

			// If returner is "terminal", output formatted data to stdout
			// but return the original parsed data structure (Python TTP behavior)
			if returnerIsTerminal {
				// Output formatted data to stdout
				if formattedStr, ok := result.(string); ok {
					fmt.Print(formattedStr)
				} else if formattedBytes, ok := result.([]byte); ok {
					fmt.Print(string(formattedBytes))
				} else {
					// Convert to string and output
					fmt.Printf("%v", result)
				}
				// Return original parsed data structure (not formatted)
				result = originalResult
			} else {
				formatted = true
			}
		}
	}

	return result, formatted, nil
}

// runOutputMacroAttr runs an output's macro attribute, which Python TTP
// reads as the call macro(value): one macro name (the compiler rejects
// macro="" and macro="a, b", which raise TypeError in TTP, #146).
func (r *Runtime) runOutputMacroAttr(attr string, data interface{}) (interface{}, error) {
	return r.runOutputMacro(strings.TrimSpace(compiler.MacroAttrName(attr)), data)
}

// runOutputMacro runs macro name on the whole results structure, like
// Python TTP's output macro() function (ttp/output/macro.py): the macro
// gets the results (per_input: the list of per-input results;
// per_template: the combined result), and its return value replaces them
// unless it is None. False and True replace the results too. A macro that
// is not defined leaves the results unchanged. A Starlark macro that
// mutates its argument in place and returns None keeps the mutation, as it
// would in Python.
//
// A native Go macro takes a map, so it can run on per_template results of
// named groups but not on a list: the per_input results, or per_template
// results with an anonymous group. Use a custom output function for that.
func (r *Runtime) runOutputMacro(name string, data interface{}) (interface{}, error) {
	if name == "" {
		return data, nil
	}
	if r.macroRegistry.HasGoMacro(name) {
		res, err := r.macroRegistry.ExecuteMacro("go", name, data, nil)
		if err != nil {
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		if m, ok := res.(map[string]interface{}); ok && m == nil {
			return data, nil
		}
		return res, nil
	}

	macroLang := r.macroLanguage()
	if macroLang == "starlark" {
		engine := r.macroRegistry.GetStarlarkEngine()
		dataVal := engine.GoToStarlark(data)
		res, err := engine.ExecuteMacroStarlark(name, dataVal, nil)
		if err != nil {
			if macroErrorIsNotFound(err) {
				return data, nil
			}
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		if res == starlark.None {
			// The macro may have changed its argument in place.
			return engine.StarlarkToGo(dataVal), nil
		}
		return engine.StarlarkToGo(res), nil
	}

	res, err := r.macroRegistry.ExecuteMacro(macroLang, name, data, nil)
	if err != nil {
		if macroErrorIsNotFound(err) {
			return data, nil
		}
		return nil, fmt.Errorf("output macro %s failed: %w", name, err)
	}
	if res == nil {
		return data, nil
	}
	return res, nil
}

// storeAtPath stores a value at a path, creating nested structures as needed
// Paths with dots (e.g., "show.cable.modem*") are split and nested structures are created
// Path formatters (* and **) are handled per path segment, not just at the end
// This matches Python TTP's behavior where each path segment is processed separately
func (r *Runtime) storeAtPath(results map[string]interface{}, path string, value interface{}) {
	if path == "" {
		return
	}

	// Split path by dots FIRST (before handling formatters)
	// This is important because formatters apply to each segment, not the whole path
	rawParts := strings.Split(path, ".")

	// Process each part to extract formatter and value
	type pathPart struct {
		key       string
		formatter string // "", "*", or "**"
	}

	parts := make([]pathPart, 0, len(rawParts))
	for _, rawPart := range rawParts {
		if rawPart == "" {
			continue // Skip empty parts
		}

		part := pathPart{}
		// Extract formatter from the end of the part
		if strings.HasSuffix(rawPart, "**") {
			part.key = strings.TrimSuffix(rawPart, "**")
			part.formatter = "**"
		} else if strings.HasSuffix(rawPart, "*") {
			part.key = strings.TrimSuffix(rawPart, "*")
			part.formatter = "*"
		} else {
			part.key = rawPart
			part.formatter = ""
		}
		parts = append(parts, part)
	}

	if len(parts) == 0 {
		return
	}

	// Navigate/create the nested structure
	current := results
	for _, part := range parts[:len(parts)-1] {
		key := part.key
		formatter := part.formatter

		// Handle formatter for this intermediate segment
		if formatter == "**" {
			// ** means this segment should be a dictionary
			// Ensure it exists as a map
			if _, exists := current[key]; !exists {
				current[key] = make(map[string]interface{})
			}
			next, ok := current[key].(map[string]interface{})
			if !ok {
				current[key] = make(map[string]interface{})
				next = current[key].(map[string]interface{})
			}
			current = next
		} else if formatter == "*" {
			// * means this segment should be a list
			// Create a list containing a single object for the nested structure
			if _, exists := current[key]; !exists {
				// Create a list with a single empty map for the nested structure
				nestedMap := make(map[string]interface{})
				current[key] = []interface{}{nestedMap}
			}
			// Navigate into the first (and only) item in the list
			list, ok := current[key].([]interface{})
			if !ok || len(list) == 0 {
				// If not a list or empty, create a new list with a single map
				nestedMap := make(map[string]interface{})
				current[key] = []interface{}{nestedMap}
				current = nestedMap
			} else {
				// Navigate into the first item
				next, ok := list[0].(map[string]interface{})
				if !ok {
					// First item is not a map, replace with a map
					next = make(map[string]interface{})
					list[0] = next
				}
				current = next
			}
		} else {
			// No formatter - create nested map
			if _, exists := current[key]; !exists {
				current[key] = make(map[string]interface{})
			}
			next, ok := current[key].(map[string]interface{})
			if !ok {
				current[key] = make(map[string]interface{})
				next = current[key].(map[string]interface{})
			}
			current = next
		}
	}

	// Set the final value
	finalPart := parts[len(parts)-1]
	finalKey := finalPart.key
	finalFormatter := finalPart.formatter

	if finalKey == "" {
		return
	}

	if finalFormatter == "**" {
		// ** on final segment means: the finalKey itself becomes a key in the parent dictionary
		// For example: `neighbors**.{{ neighbor }}**` resolves to `neighbors**.10.100.100.212**`
		// This means: store value at `neighbors["10.100.100.212"]`
		// So we need to check if the previous segment had ** formatter
		// If so, use finalKey as the dictionary key in the parent
		if len(parts) > 1 {
			// Check if previous segment had ** formatter
			prevPart := parts[len(parts)-2]
			if prevPart.formatter == "**" {
				// Previous segment is a dict - use finalKey as key in that dict
				// current already points to the dict from previous segment
				if valueMap, ok := value.(map[string]interface{}); ok {
					// Value is a map - store it directly at finalKey
					current[finalKey] = valueMap
				} else {
					// Value is not a map - store it directly
					current[finalKey] = value
				}
				return
			}
		}

		// No previous ** segment - create dict at finalKey and store value
		// This handles cases like `interfaces.**` where we create a dict with numeric keys
		if _, exists := current[finalKey]; !exists {
			current[finalKey] = make(map[string]interface{})
		}
		dict, ok := current[finalKey].(map[string]interface{})
		if !ok {
			current[finalKey] = make(map[string]interface{})
			dict = current[finalKey].(map[string]interface{})
		}

		// For ** without previous **, we need to generate a key
		// But actually, if we're here, the finalKey should be used as the dict key
		// This is a fallback case
		if valueMap, ok := value.(map[string]interface{}); ok {
			// Merge map values into dict
			for k, v := range valueMap {
				dict[k] = v
			}
		} else {
			// Store value directly - this shouldn't happen in normal cases
			dict[finalKey] = value
		}
	} else if finalFormatter == "*" {
		// * means store as list
		if existingList, ok := current[finalKey].([]interface{}); ok {
			// Append to existing list
			if valueList, ok := value.([]interface{}); ok {
				current[finalKey] = append(existingList, valueList...)
			} else if valueMapList, ok := value.([]map[string]interface{}); ok {
				// Flatten []map[string]interface{} into []interface{}
				for _, v := range valueMapList {
					existingList = append(existingList, v)
				}
				current[finalKey] = existingList
			} else {
				current[finalKey] = append(existingList, value)
			}
		} else {
			// Create new list
			if valueList, ok := value.([]interface{}); ok {
				current[finalKey] = valueList
			} else if valueMapList, ok := value.([]map[string]interface{}); ok {
				// Flatten []map[string]interface{} into []interface{}
				newList := make([]interface{}, len(valueMapList))
				for i, v := range valueMapList {
					newList[i] = v
				}
				current[finalKey] = newList
			} else {
				current[finalKey] = []interface{}{value}
			}
		}
	} else {
		// No formatter - store as single value (but if it's a list and key already exists as list, merge)
		if existingList, ok := current[finalKey].([]interface{}); ok {
			// Key already exists as list - check if it was created by intermediate segment with *
			// If the list contains only one item and it's an empty map, replace it instead of appending
			// Also check if the list contains an empty map that should be removed
			if len(existingList) == 1 {
				if existingMap, ok := existingList[0].(map[string]interface{}); ok && len(existingMap) == 0 {
					// List contains only an empty map - this was created by intermediate segment with *
					// Replace the empty map with the actual value
					current[finalKey] = []interface{}{value}
					return
				}
			} else if len(existingList) == 2 {
				// Check if list contains one actual value and one empty map
				// This can happen if the empty map was created first, then the actual value was stored
				emptyMapIdx := -1
				hasValue := false
				for i, item := range existingList {
					if itemMap, ok := item.(map[string]interface{}); ok {
						if len(itemMap) == 0 {
							emptyMapIdx = i
						} else {
							hasValue = true
						}
					} else {
						hasValue = true
					}
				}
				if emptyMapIdx >= 0 && hasValue {
					// List contains both an empty map and a value - remove the empty map
					newList := make([]interface{}, 0, len(existingList)-1)
					for i, item := range existingList {
						if i != emptyMapIdx {
							newList = append(newList, item)
						}
					}
					current[finalKey] = newList
					return
				}
			}
			// Otherwise, append to existing list
			if valueList, ok := value.([]interface{}); ok {
				current[finalKey] = append(existingList, valueList...)
			} else if valueMapList, ok := value.([]map[string]interface{}); ok {
				// Flatten []map[string]interface{} into []interface{}
				for _, v := range valueMapList {
					existingList = append(existingList, v)
				}
				current[finalKey] = existingList
			} else {
				current[finalKey] = append(existingList, value)
			}
		} else {
			// Store as single value
			current[finalKey] = value
		}
	}
}

// resolveGetterFunction resolves special getter function strings like "gethostname"
// to their actual values based on the input data
func (r *Runtime) resolveGetterFunction(value string, inputData string) interface{} {
	if value == "gethostname" {
		// Try to find hostname pattern: word characters followed by # or >
		re := regexp.MustCompile(`(\w+)[#>]`)
		matches := re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// If not found, try other patterns from Python TTP
		// Juniper: some.user@hostname>
		re = regexp.MustCompile(`\S+@(\S+)>`)
		matches = re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// Huawei: <hostname>
		re = regexp.MustCompile(`<(\S+)>`)
		matches = re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// Cisco IOS XR: RP/0/4/CPU0:hostname#
		re = regexp.MustCompile(`\S+:(\S+)#`)
		matches = re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// Fortigate: hostname (context) #
		re = regexp.MustCompile(`(\S+ \(\S+\)) #`)
		matches = re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// Nokia (ALU) SROS: A:hostname>, *A:hostname#, etc.
		re = regexp.MustCompile(`\n\S{1,2}:(\S+?)[>#]`)
		matches = re.FindStringSubmatch(inputData)
		if len(matches) > 1 {
			return matches[1]
		}
		// If no pattern matches, return False (Python TTP behavior)
		return false
	}
	// Not a getter function, return as-is
	return value
}

// isBlank reports whether line is empty or only spaces and tabs.
func isBlank(line string) bool {
	for i := 0; i < len(line); i++ {
		if c := line[i]; c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

// letOrCopy runs TTP's let (ttp/match/let.py) or copy (ttp/match/copy_.py)
// on value. let(value) replaces the value with value; let(name, value) and
// copy(name) keep it and add the field name, with value or a deep copy of
// the value. The arguments keep their Python types, so let("a", 5) is an
// int and let("a", "5") a string. ok is false when the call has arguments
// TTP's function doesn't take (the registry's function then runs).
func letOrCopy(name string, value interface{}, c *call.Call) (result interface{}, field string, fieldValue interface{}, ok bool) {
	args := c.Args
	kw := func(key string) (interface{}, bool) { return c.Kwarg(key) }
	if name == "copy" {
		var n interface{}
		switch {
		case len(args) == 1 && len(c.Kwargs) == 0:
			n = args[0]
		case len(args) == 0 && len(c.Kwargs) == 1:
			v, found := kw("name")
			if !found {
				return nil, "", nil, false
			}
			n = v
		default:
			return nil, "", nil, false
		}
		return value, call.Str(n), deepCopyValue(value), true
	}
	// let(name_or_value, var_value="__Undefined_Var_Value__")
	var first, second interface{}
	haveFirst, haveSecond := false, false
	if len(args) > 2 {
		return nil, "", nil, false
	}
	if len(args) >= 1 {
		first, haveFirst = args[0], true
	}
	if len(args) == 2 {
		second, haveSecond = args[1], true
	}
	for _, k := range c.Kwargs {
		switch {
		case k.Key == "name_or_value" && !haveFirst:
			first, haveFirst = k.Value, true
		case k.Key == "var_value" && !haveSecond:
			second, haveSecond = k.Value, true
		default:
			return nil, "", nil, false
		}
	}
	if !haveFirst {
		return nil, "", nil, false
	}
	if !haveSecond {
		return first, "", nil, true
	}
	return value, call.Str(first), second, true
}

// deepCopyValue copies the lists and dicts in v, as Python's deepcopy does.
func deepCopyValue(v interface{}) interface{} {
	switch t := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = deepCopyValue(x)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, x := range t {
			out[k] = deepCopyValue(x)
		}
		return out
	case []string:
		return append([]string(nil), t...)
	}
	return v
}
