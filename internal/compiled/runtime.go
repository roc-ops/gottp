package compiled

import (
	"context"
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/variable"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/keyorder"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/pyre"

	"go.starlark.net/starlark"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/functions/input"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/returners"
	"github.com/roc-ops/gottp/internal/sandbox"
	"github.com/roc-ops/gottp/internal/yang"
)

// Runtime executes compiled templates
type Runtime struct {
	compiled          *compiler.CompiledTemplate
	sandboxed         bool // the Sandbox option, from the template or its root (NewChildRuntime)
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
	// yangCanon maps a map YANG validated (a copy, a merged dict's view)
	// to the map in the results it stands for (canonOf).
	yangCanon mapTable[map[string]interface{}]
	// yangRestored holds, per copy of a record YANG validates, the path
	// values put back into it, and yangDynKeys the maps a dynamic path
	// segment made (yang_pathvars.go).
	yangRestored mapTable[[]string]
	// yangHeld holds, per record YANG validates, the path values not put
	// back because it holds a field of that name (isHeldPathValue).
	yangHeld     mapTable[map[string]interface{}]
	yangDynKeys  mapTable[*dynKeyMap]
	yangDynEntry mapTable[*dynEntry]
	// yangPathKeys maps a bound group to its path variables that are the
	// key of a list above its node (yang.Validator.PathVarPlan).
	yangPathKeys map[*compiler.CompiledGroup]yang.PathKeys
	// yangFormed holds, per record YANG validates with path values put
	// back (by identity: the saved record, then its copy), the path it was
	// saved at, for RecordOptions.PathOf (noteFormed).
	yangFormed mapTable[[]yang.PathSeg]
	// yangPathLits maps a bound group to its literal path segments at a
	// single-key list's key, with their keys in the output (#740).
	yangPathLits map[*compiler.CompiledGroup][]yang.PathLit
	// yangStarKey maps a bound group whose path ends in the key segment of
	// the list it binds followed by one '*' (system.mport.1*) to the key
	// leaf's name (yang.Validator.OwnStarKey, #752).
	yangStarKey map[*compiler.CompiledGroup]string
	// yangStarLit is, for such a group whose key segment is a literal
	// (system.mport.1*), that segment as its own key (recordLits, #785).
	yangStarLit map[*compiler.CompiledGroup]yang.PathLit
	// yangBoundFull is every bound group with its full path, and
	// yangGroupTmpl the template of each group (boundFullPaths), worked
	// out once.
	yangBoundFull *[]boundFull
	yangAllFull   []boundFull
	yangGroupTmpl map[*compiler.CompiledGroup]int
	// yangLitLists is, by unbound group and path (litListKey), the list
	// each literal key segment unboundLitKeys placed beside a group bound
	// to that list is an entry of (dynKeyMap.list, #827).
	yangLitLists map[string]map[int]uintptr
	// yangOwnHeld is the own-map checks' findings left to another
	// group's check (restoreOwnDyn).
	yangOwnHeld []heldFinding
	// yangOwnSaved holds, per own map (noteOwnMap), the entries its group
	// saved, by label.
	yangOwnSaved map[ownDynKey]map[string]bool
	// yangOwnKeys maps a bound group to its path's dynamic segments at
	// the keys of the list it binds (ownKeySegs), once computed.
	yangOwnKeys map[*compiler.CompiledGroup][]ownKeySeg
	// yangPutBack holds, per copy of an output entry a check after the
	// save validates, the key leaves put back into it from its path
	// (putBackKeys).
	yangPutBack mapTable[[]string]
	// yangOwnLit caches, per bound group, whether its path ends in a
	// literal key of the list it binds (ownLitLast).
	yangOwnLit map[*compiler.CompiledGroup]bool
	// yangInputs is, with per_input results, the number of inputs parsed
	// (a count names its input when there are several).
	yangInputs int
	// yangOwnDyn holds the maps a bound group's last dynamic segment made,
	// checked as the bound list's entries once every group has saved
	// (checkOwnDyn), and yangOwnJobs each bound group's first results key.
	yangOwnDyn []ownDyn
	// yangOwnDynAt indexes yangOwnDyn by group and map, so noting one is
	// constant time (#749).
	yangOwnDynAt map[ownDynKey]bool
	yangOwnJobs  map[*compiler.CompiledGroup]ownJob
	// yangSavedIn holds, per bound group, the results roots it saved
	// records in (noteSavedIn).
	yangSavedIn map[*compiler.CompiledGroup]map[uintptr]bool
	// yangNull holds the dicts with a "_" key a null segment of a group's
	// path made, and nullChecks the checks of such keys pending
	// (yang_nullkey.go).
	yangNull mapTable[*nullKeyOwner]
	// yangW records the saves into the results and the checks of the
	// records, for the check after the save (yang_aftersave.go).
	yangW         *yangWrites
	yangWOff      bool // no group is bound: yangW records nothing
	nullChecks    []*nullCheck
	nullCheckSeen map[nullCheckKey]struct{}
	keyFields     map[string][]string    // group name -> key field names (from keys= attribute)
	recordedVars  map[string]interface{} // global recorded variables (from record() function)
	cerberus      *cerberusCache         // the Cerberus schemas this parse checked
	lookupOrders  *lookupOrderCache      // the lookups' written key orders, for rlookup and gpvlookup
	// saveDatumVars saves the <vars name> tags of the datum being parsed
	// in a results map; datumMatched calls it on the first match saved in
	// each results map of the datum while datumVarsPending is set.
	saveDatumVars    func(results map[string]interface{}) error
	datumVarsPending bool
	// runDefaultVars are the recorded variables group defaults resolve
	// against while a datum's records are made: recordedVars as they were
	// once every group of the datum had matched (TTP's update_groups_runs
	// with global_vars). Nil outside parseDatumGroups (ParseStream), where
	// recordedVars itself is used.
	runDefaultVars map[string]interface{}
	// runDefaultDatumVars are the datum's variables as they were when
	// every group of the datum matched, which group defaults resolve
	// against (TTP's update_groups_runs(self.vars)); nil outside
	// parseDatumGroups' finishing, when the datum's live variables are.
	runDefaultDatumVars map[string]interface{}
	// finishAfterAll is compiler.FinishAfterAllMatched for the template
	// and its compile-time group functions: parseDatumGroups matches every
	// group of an input before it finishes any. writesVars is whether a
	// group writes a variable (record or count), so per-parse custom
	// group functions need that too.
	finishAfterAll, writesVars bool

	runtimeLookups   map[string]map[string]interface{} // per-parse runtime lookup tables from ParseOptions
	runtimeOrders    map[string]LookupKeyOrder         // their key orders (ParseOptions.LookupKeyOrders)
	runtimeFunctions *RuntimeFunctions                 // per-parse custom function overrides from ParseOptions
	templateResults  TemplateResults                   // per-parse results of the templates parsed before (ParseOptions)
	lookupTemplates  LookupTemplates                   // per-parse ParseOptions.LookupTemplates, for lookup(template=...)
	// earlierResult returns item i of the template's results of earlier
	// parses and of the inputs parsed so far (TTP's template_obj.results),
	// for lookup(group=...) and lookup(template=...) of this template; ok
	// is false past the last. nil outside parseDatums.
	earlierResult    func(i int) (result interface{}, ok bool)
	clearedInputs    bool              // per-parse ParseOptions.ClearedInputs
	compileFunctions *RuntimeFunctions // compile-time custom function overrides from CompileOptions
	smObs            *smObserver       // source-map observer for this parse; nil when source maps are off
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
	// parseLateVars are ParseOptions.LateVars, and knownGetters
	// ParseOptions.KnownVariableGetters.
	parseLateVars map[string]interface{}
	knownGetters  map[string]bool
	// intKeys are ParseOptions.IntKeys: nil without
	// dynamic_path_key_to_int.
	intKeys *IntKeys
	// keyOrder is the key order of the dicts of the parse's results
	// (ParseOptions.KeyOrder, #414); nil records none.
	keyOrder *keyorder.Table
	// groupOutputs are the group-specific outputs of the template's top
	// groups (resolveGroupOutputs), and outputVars the variables output
	// functions resolve their arguments against; set by parseDatums.
	groupOutputs map[*compiler.CompiledGroup][]*compiler.CompiledOutput
	outputVars   map[string]interface{}
	// lastDatumVars are the variables of the input parsed last (or being
	// parsed), with its getters' values and recorded variables: TTP's
	// _ttp_["vars"], which returner="file" fills filename from.
	lastDatumVars map[string]interface{}
	// datumNames are the input names of the parse's datums, in order,
	// for the deepdiff output function's input_before and input_after.
	datumNames []string
	// raised holds the first Python exception a match variable's type
	// method raised in this parse, which fails the parse as it fails Python
	// TTP's; nil on a Runtime not made by beginParse.
	raised *methodRaise
	// starlarkModule is the parse's run of the template's Starlark macro
	// blocks (starlarkMacros); nil until a Starlark macro runs.
	starlarkModule *macro.StarlarkModule
	// pythonMacros are the names the template's <macro language="python">
	// blocks define at their top level (macro.PythonDefNames), and
	// hasPythonMacros whether it has such a block: gottp doesn't run them
	// (#104, pythonMacroCall and pythonNotFound).
	pythonMacros    map[string]bool
	hasPythonMacros bool
	// blockErr is the error of the first JavaScript <macro> block whose
	// top-level code failed as it was registered (a limit, a thrown
	// error, its 2 s): every parse, stream check and RunOutputs fails
	// with it, so the block's macros aren't left out silently (#970).
	blockErr error
	// macroLimits are the template's macro limits (SetMacroLimits), and
	// parseMacroLimits the parse's (ParseOptions.MacroLimits), unresolved
	// (macro.ResolveLimits; see callLimits).
	macroLimits, parseMacroLimits macro.Limits
	// parseBudget is the parse's context and macro step budget (#363), and
	// releaseParse releases a ParseShared the parse made itself; both nil
	// on a Runtime not made by beginParse, or a parse that has neither.
	parseBudget  *macro.ParseBudget
	releaseParse func()
	// parseShared is the ParseShared parseBudget is from, whose
	// ParseTimeout clock stops while a ParseStream callback runs.
	parseShared *ParseShared
	// dictOrders are the group macro dicts' key orders the parse recorded
	// (recordDictOrders); nil on a Runtime not made by beginParse.
	dictOrders *dictOrderSet
	// sharedCycle is set once a Starlark group macro made a dict the
	// records share hold itself (macro.Converter.Cyclic): from then on a
	// record that holds it fails the parse (checkSharedCycle). resultRoots
	// returns the results saved so far, to check them then; nil when
	// unknown.
	sharedCycle bool
	resultRoots func() []interface{}
	// afterRoots are the parse's results maps (one per input, per_input),
	// in input order, which checkAfterSave walks to the governed places
	// (yang_governed.go).
	afterRoots func() []afterRoot
	// sharedCopies are the parse's copies of lookup table values and
	// template variables' values, shared by every record that holds one
	// (match.SharedCopies, shareCopy); nil on a Runtime not made by
	// beginParse.
	sharedCopies *match.SharedCopies
	// templateVarsStable is the identities of the lists and dicts in the
	// compiled template's variables, which every parse's sharedCopies
	// shares (NewChildRuntime).
	templateVarsStable *match.StableSet
	// datumKey is the key of the datum being parsed (usePathResolverFor).
	datumKey string
	// outputCurrent, when set, is called with the template's results
	// before each of its outputs runs (PendingOutputs.Run).
	outputCurrent func(results interface{})
	// yangPlaces are the places in the results where groups saved
	// records, noted while a top yang= group's are counted, whose entries
	// are counted when the parse has saved everything (yang_counts.go),
	// in yangPlaceOrder; yangCounted holds the counted groups with
	// places, yangInput is the input being parsed with per_input results,
	// and yangListInfo is what the template's groups say about their
	// YANG lists.
	yangPlaces     map[yangPlaceKey]*yangPlace
	yangPlaceOrder []*yangPlace
	yangCounted    map[*compiler.CompiledGroup]bool
	yangInput      string
	yangListInfo   *yangLists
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
	return NewChildRuntime(compiled, compileFns, cache, false)
}

// NewChildRuntime is NewRuntimeWithCache for a child template of a root
// template: with rootSandbox (the root's Sandbox) the Runtime refuses side
// effects whatever the child's own Sandbox says.
func NewChildRuntime(compiled *compiler.CompiledTemplate, compileFns *RuntimeFunctions, cache *PipelineCache, rootSandbox bool) *Runtime {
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
		sandboxed:         rootSandbox || (compiled != nil && compiled.Sandbox),
	}

	if compiled != nil {
		roots := []interface{}{compiled.Vars}
		for _, vw := range compiled.VarsWithName {
			roots = append(roots, vw.Vars)
		}
		rt.templateVarsStable = match.NewStableSet(roots...)
		rt.finishAfterAll = compiler.FinishAfterAllMatched(compiled, compileFns != nil && len(compileFns.Group) > 0)
		rt.writesVars = compiler.FinishAfterAllMatched(compiled, true)
	}

	if rt.sandboxed {
		rt.macroRegistry.SetSandbox()
	}

	// Register macros from compiled template
	for i, m := range compiled.Macros {
		if macro.IsPythonLanguage(m.Language) {
			// No engine runs it: its macros' calls fail the parse.
			rt.hasPythonMacros = true
			for _, name := range macro.PythonDefNames(m.Source) {
				if rt.pythonMacros == nil {
					rt.pythonMacros = map[string]bool{}
				}
				rt.pythonMacros[name] = true
			}
			continue
		}
		// Register macro source (functions will be extracted on execution)
		// Don't ignore errors - if macro registration fails, we should know about it
		var err error
		if b := m.Loaded(); b != nil {
			err = rt.macroRegistry.RegisterLoadedStarlark(b)
		} else {
			err = rt.macroRegistry.RegisterMacro(m.Language, "", m.Source)
		}
		if err != nil && rt.blockErr == nil && (m.Language == "javascript" || m.Language == "js") {
			rt.blockErr = fmt.Errorf("<macro language=%q> block %d of the template: its top-level code failed, so its macros can't run: %w", m.Language, i+1, err)
		}
		if err != nil {
			// A JavaScript block's error fails each parse (blockErr);
			// another language's is left as it was.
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
	builtin := r.matchRegistry.Get
	if r.policy().Enabled {
		builtin = r.sandboxedMatchFunc
	}
	return call.Lookup(name, perParse, compileTime, builtin)
}

// sandboxedMatchFunc is the built-in match function name for a template
// with the Sandbox option: one that fails with the option's refusal for a
// function with a side effect (sideEffectFunction).
func (r *Runtime) sandboxedMatchFunc(name string) (match.Function, bool) {
	if err := r.sideEffectFunction(compiler.ScopeMatch, name); err != nil {
		return func(interface{}, []string, map[string]interface{}) (interface{}, error) { return nil, err }, true
	}
	return r.matchRegistry.Get(name)
}

// policy is the template's side-effect policy: enabled for a template
// compiled or loaded with the Sandbox option.
func (r *Runtime) policy() sandbox.Policy {
	return sandbox.Policy{Enabled: r.sandboxed || (r.compiled != nil && r.compiled.Sandbox)}
}

// sideEffectFunction returns the Sandbox option's refusal of the built-in
// function name of scope when it has a side effect (print, dns, ...), and
// nil otherwise. The compile refuses these already; this guards a template
// loaded or built some other way. A custom function of the name is the
// caller's, and isn't refused.
func (r *Runtime) sideEffectFunction(scope compiler.Scope, name string) error {
	effect, ok := compiler.SideEffectFunction(scope, name)
	if !ok {
		return nil
	}
	return r.policy().For(fmt.Sprintf("%s function %s %s", scope, name, effect)).Check()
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

// getOutputFormatter looks up an output's format, checking runtime
// overrides (ParseOptions), then compile-time overrides (CompileOptions),
// then the built-in formatters: one of Python TTP's formatters
// (output.IsFormatter) or a custom function of that name.
// format="traverse" is not a formatter, as in TTP.
func (r *Runtime) getOutputFormatter(name string) (output.Function, bool) {
	if name == "" {
		return nil, false
	}
	var perParse, compileTime map[string]output.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Output
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Output
	}
	return call.Lookup(name, perParse, compileTime, func(name string) (output.Function, bool) {
		if !output.IsFormatter(name) {
			return nil, false
		}
		return r.outputRegistry.Get(name)
	})
}

// customOutputFunction reports whether name is a custom output function
// (ParseOptions or CompileOptions).
func (r *Runtime) customOutputFunction(name string) bool {
	if r.runtimeFunctions != nil {
		if _, ok := r.runtimeFunctions.Output[name]; ok {
			return true
		}
	}
	if r.compileFunctions != nil {
		if _, ok := r.compileFunctions.Output[name]; ok {
			return true
		}
	}
	return false
}

// getOutputFunction looks up an output function, as getOutputFormatter
// looks up a formatter: a built-in formatter isn't an output function
// (functions="json" is unknown in Python TTP, #145), but a custom function
// of that name is.
func (r *Runtime) getOutputFunction(name string) (output.Function, bool) {
	var perParse, compileTime map[string]output.Function
	if r.runtimeFunctions != nil {
		perParse = r.runtimeFunctions.Output
	}
	if r.compileFunctions != nil {
		compileTime = r.compileFunctions.Output
	}
	return call.Lookup(name, perParse, compileTime, func(name string) (output.Function, bool) {
		if output.IsFormatter(name) {
			return nil, false
		}
		return r.outputRegistry.Get(name)
	})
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
	builtin := r.inputRegistry.Get
	if r.policy().Enabled {
		builtin = r.sandboxedInputFunc
	}
	return call.Lookup(name, perParse, compileTime, builtin)
}

// sandboxedInputFunc is sandboxedMatchFunc for input functions.
func (r *Runtime) sandboxedInputFunc(name string) (input.Function, bool) {
	if err := r.sideEffectFunction(compiler.ScopeInput, name); err != nil {
		return func(string, []string, map[string]interface{}) (string, bool, error) { return "", false, err }, true
	}
	return r.inputRegistry.Get(name)
}

// RuntimeFunctions holds per-parse custom function overrides from ParseOptions.
type RuntimeFunctions struct {
	Match  map[string]match.Function
	Group  map[string]group.Function
	Output map[string]output.Function
	Input  map[string]input.Function
	Macro  map[string]macro.GoMacroFunc
	// Formatter, Returner and Variable are Python TTP's add_function
	// scopes formatters, returners and variable: an output's format=, an
	// output's returner= and a template variable getter.
	Formatter map[string]FormatterFunc
	Returner  map[string]ReturnerFunc
	Variable  map[string]VariableFunc
}

// FormatterFunc is a custom output formatter: it gets the output's data
// and its settings, as Python TTP calls formatter(data, **attributes), and
// returns the formatted value.
type FormatterFunc func(data interface{}, kwargs map[string]interface{}) (interface{}, error)

// ReturnerFunc is a custom output returner: it gets the output's value
// and its settings, as Python TTP calls returner(data, **attributes).
type ReturnerFunc func(data interface{}, kwargs map[string]interface{}) error

// VariableFunc is a custom template variable getter: it gets the datum's
// text (TTP's DATATEXT) and name (its file's path, or "text_data"), as
// Python TTP calls getter(DATATEXT, DATANAME), and returns the variable's
// value.
type VariableFunc func(data, name string) (interface{}, error)

// customFormatter returns the custom formatter name (ParseOptions over
// CompileOptions).
func (r *Runtime) customFormatter(name string) (FormatterFunc, bool) {
	if r.runtimeFunctions != nil {
		if f, ok := r.runtimeFunctions.Formatter[name]; ok {
			return f, true
		}
	}
	if r.compileFunctions != nil {
		if f, ok := r.compileFunctions.Formatter[name]; ok {
			return f, true
		}
	}
	return nil, false
}

// customReturner returns the custom returner name (ParseOptions over
// CompileOptions).
func (r *Runtime) customReturner(name string) (ReturnerFunc, bool) {
	if r.runtimeFunctions != nil {
		if f, ok := r.runtimeFunctions.Returner[name]; ok {
			return f, true
		}
	}
	if r.compileFunctions != nil {
		if f, ok := r.compileFunctions.Returner[name]; ok {
			return f, true
		}
	}
	return nil, false
}

// customVariable returns the custom variable getter name (ParseOptions
// over CompileOptions).
func (r *Runtime) customVariable(name string) (VariableFunc, bool) {
	if r.runtimeFunctions != nil {
		if f, ok := r.runtimeFunctions.Variable[name]; ok {
			return f, true
		}
	}
	if r.compileFunctions != nil {
		if f, ok := r.compileFunctions.Variable[name]; ok {
			return f, true
		}
	}
	return nil, false
}

// isVarGetter reports whether name is a template variable getter: a
// custom one the template knows (ParseOptions.KnownVariableGetters) or one
// of TTP's.
func (r *Runtime) isVarGetter(name string) bool {
	if _, ok := r.customVariable(name); ok && (r.knownGetters == nil || r.knownGetters[name]) {
		return true
	}
	return varGetters[name] != nil
}

// ParseOptions contains options for parsing
type ParseOptions struct {
	YANGModuleSet *yang.ModuleSet // YANG modules for validation
	// YANGStrictListKeys makes a missing list key an error, not a warning
	// (yang.Validator.StrictListKeys).
	YANGStrictListKeys bool
	EnableSourceMap    bool // Enable source map collection
	// (The bools sit together so the struct packs: a parse allocates it.)
	//
	// ClearedInputs parses as Python TTP does after clear_input: the
	// template's <input> tags and its groups' input= files give no data,
	// and an input passed under a tag's name gets none of the tag's
	// groups= or functions. A group's input= still picks the inputs that
	// group parses.
	ClearedInputs bool
	// SourceMapDetail, with EnableSourceMap, also records each match's
	// compiled group and dropped variables (SourceMap.Detail) and the matches no record took
	// (SourceMap.Unused), for gottp's
	// parser package (internal/smhook).
	SourceMapDetail bool
	Lookups         map[string]map[string]interface{} // Runtime lookup tables
	// LookupKeyOrders is the written key order of Lookups tables, by
	// name, where the caller loaded the table from text and knows it
	// (the Python-style API's AddLookup): rlookup and gpvlookup take a
	// table's keys in that order, as they take a <lookup> tag's (#370).
	LookupKeyOrders map[string]LookupKeyOrder
	Vars            map[string]interface{} // Runtime variables
	Functions       *RuntimeFunctions      // Custom function overrides
	// TemplateResults gives the results of the parse's other templates,
	// by name, for the deepdiff output function's template_before; nil
	// when there are none. With DeferOutputs it serves the group outputs
	// (output=), which run during the parse, and PendingOutputs.Run takes
	// the lookup the template's outputs use.
	TemplateResults TemplateResults
	// DeferOutputs, when set, leaves the template's outputs (not a group's
	// output=, which runs during the parse) to run later, as Python TTP
	// runs every template's outputs once all its templates are parsed:
	// the parse returns the results before them and passes what runs
	// them to DeferOutputs, which must call its Run or Discard. A
	// template without outputs doesn't call it.
	DeferOutputs func(*PendingOutputs)
	// LookupTemplates finds the template lookup(template=...) reads; nil
	// when there are no other templates (lookup then finds none).
	LookupTemplates LookupTemplates
	// PriorResults are a per_input template's results from earlier parses
	// (Python TTP's template.results, which each parse appends to until
	// clear_result): this parse's results are appended to them before the
	// template's outputs run, and the parse returns the whole list. nil
	// for none. A per_template template ignores it, as TTP replaces its
	// results on each parse.
	PriorResults []interface{}
	// FormedResults, when set, is called with the template's results
	// before its outputs run (PriorResults included): what a later parse
	// passes as PriorResults.
	FormedResults func(results interface{})
	// GlobalVars, when not nil, is the map the parse's record() and
	// count(globvar=) write and its functions and macros read (TTP's
	// _ttp_["global_vars"]) in place of a new one: the parses of a
	// template's child templates share one, as TTP's templates share its
	// global_vars (#339).
	GlobalVars map[string]interface{}
	// MacroLimits bound each macro call of the parse, over the template's
	// (Runtime.SetMacroLimits): see macro.Limits and macro.ResolveLimits.
	MacroLimits macro.Limits
	// LateVars are variables added after the template was compiled, as
	// Python TTP's add_vars after add_template adds them (the Python-style
	// API's AddVars): they override the template's <vars> and the vars
	// argument, and ParseOptions.Vars overrides them. Unlike those, they
	// don't stop a template variable getter of the same name: the getter
	// still runs on each datum, and the variable is the added value only
	// when the getter finds nothing, as in TTP, whose template picked its
	// getters before the value was added.
	LateVars map[string]interface{}
	// KnownVariableGetters, when not nil, are the custom variable getters
	// (Functions.Variable, RuntimeFunctions.Variable) the template knew
	// when it was added: a template variable naming any other custom
	// getter is plain text, as Python TTP's template picks its getters
	// when it is created (#400). The built-in getters are always getters.
	// Nil makes every custom getter of the parse a getter.
	KnownVariableGetters map[string]bool
	// IntKeys, when not nil, turns on Python TTP's
	// dynamic_path_key_to_int: the result path keys TTP makes ints (all
	// digits) are recorded in it, and the yaml and pprint formatters write
	// them as ints. The results keep them as strings, which json writes
	// as TTP's does. An output that would show them otherwise fails (see
	// IntKeys). Pass the same table to RunOutputs for the results the
	// parse returned.
	IntKeys *IntKeys
	// KeyOrder, when not nil, records the key order of the dicts of the
	// parse's results, the order Python TTP's dicts have their keys in
	// (#414); the parse's outputs print and walk dicts in it. Pass the same
	// table to RunOutputs for the results the parse returned.
	KeyOrder *keyorder.Table
	// Context, when not nil, stops the parse once it is done (#363): it is
	// checked between records and while a macro runs.
	Context context.Context
	// Shared, when not nil, is the context and step budget the parses of
	// one call share (a template's child templates, and its outputs run
	// after them), made by the first; the caller releases it. A parse
	// without one makes its own.
	Shared *ParseShared
}

// Parse executes the compiled template with given inputs and variables.
//
// This method can be called repeatedly without reset: per-parse state lives
// on a private copy of the Runtime (see beginParse), so nothing one call
// matches or caches is visible to the next.
//
// Thread-safety: concurrent calls on one Runtime do not share parse state,
// macros from ParseOptions.Functions.Macro and the globals of the Starlark
// macro blocks included (#85, #190). One caveat remains: GetValidationResults
// / GetKeyFields report whichever call finished last. Use one Runtime per
// goroutine if that matters.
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
	if err := r.staticStreamGate(); err != nil {
		return err
	}
	if r.blockErr != nil {
		return r.blockErr
	}

	// --- Setup: shared with Parse ---

	// Per-parse state lives on a private copy of the Runtime, so repeated and
	// concurrent calls on one Runtime never share it (#83).
	run := r.beginParse()
	defer r.finishParse(run)
	r = run

	vars = r.applyParseOptions(vars, options)
	if err := r.parseStreamGate(vars); err != nil {
		return err
	}
	// With ParseOptions.KeyOrder, or for the template's macros: the
	// order of each record, and of every map that left it, is dropped once
	// fn has had it (sweepStream).
	r.startKeyOrder(true)

	datums, err := r.mapDatums(inputs)
	if err != nil {
		return err
	}
	// Each datum's variables, kept across its groups (datumVars).
	dvarsOf := make(map[string]map[string]interface{}, len(datums))

	// A type method that raised fails the parse (as it fails Python
	// TTP's): no record is emitted after it.
	emit := func(record map[string]interface{}, srcRange [2]int, groupPath string) error {
		if err := r.raised.get(); err != nil {
			return err
		}
		// The caller's time with the record doesn't count against
		// ParseTimeout (#363).
		r.parseShared.pause()
		defer r.parseShared.resume()
		return fn(record, srcRange, groupPath)
	}

	// --- Drive parseGroupStream for each top-level group ---

	// Skip nested groups — they're processed within their parent group.
	// (Streamable templates have none, but guard for safety.)
	var tops []*compiler.CompiledGroup
	for _, g := range r.compiled.Groups {
		if !g.IsNested {
			tops = append(tops, g)
		}
	}
	// parsedBy[gi] lists the datums top group gi parses (routeDatums).
	parsedBy := make([][]inputDatum, len(tops))
	for di, idx := range r.routeDatums(tops, datums) {
		for _, gi := range idx {
			parsedBy[gi] = append(parsedBy[gi], datums[di])
		}
	}

	for gi, g := range tops {
		r.collectGroupKeys(g)

		for _, d := range parsedBy[gi] {
			r.usePathResolverFor(d.key)
			dvars, ok := dvarsOf[d.key]
			if !ok {
				var err error
				if dvars, err = r.datumVars(vars, d); err != nil {
					return err
				}
				dvarsOf[d.key] = dvars
			}
			r.lastDatumVars = dvars // _ttp_["vars"] (ttpVars)
			processedInputData, err := r.processInputFunctions(d.name, d.data, dvars)
			if err != nil {
				return fmt.Errorf("failed to process input functions for %s: %w", d.name, err)
			}
			// The datum's variables keep their order for all its records.
			r.keyOrder.Persist()

			err = r.parseGroupStream(g, processedInputData, dvars, emit)
			// What the datum's last records left (#414).
			r.sweepStream()
			if err != nil {
				return err
			}
			if err := r.raised.get(); err != nil {
				return err
			}
		}
	}

	return nil
}

// CheckStream returns the stream-gate error (StreamGateReasons) ParseStream
// would return for vars and options before it emits any record, or nil
// when the template streams. It parses nothing. gottp.ParseStream checks
// every child template of a template with child templates before it
// streams any, so a child that can't stream stops the parse before the
// callback runs.
func (r *Runtime) CheckStream(vars map[string]interface{}, options *ParseOptions) error {
	if r.compiled == nil {
		return fmt.Errorf("ParseStream: compiled template is nil")
	}
	if err := r.staticStreamGate(); err != nil {
		return err
	}
	if r.blockErr != nil {
		return r.blockErr
	}
	run := r.beginParse()
	vars = run.applyParseOptions(vars, options)
	if run.releaseParse != nil {
		defer run.releaseParse()
	}
	return run.parseStreamGate(vars)
}

// staticStreamGate is the compile-time half of ParseStream's gate: every
// top-level group must be streamable.
func (r *Runtime) staticStreamGate() error {
	if r.compiled.Streamable {
		return nil
	}
	var reasons []string
	for _, g := range r.compiled.Groups {
		if !g.Streamable {
			reasons = append(reasons, g.NonStreamableReasons...)
		}
	}
	return wrapNotStreamableError(reasons)
}

// parseStreamGate is the parse-time half of ParseStream's gate, on a
// per-parse copy with the parse's vars.
func (r *Runtime) parseStreamGate(vars map[string]interface{}) error {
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
	// order is result's keys in the order TTP's has them, when a match
	// function added a field (extractMatchTTP); nil otherwise.
	order []string
	sm    *smMatchInfo // submatch indices, for the source map; nil when it is off
	// colReject: result is nil because the column check failed (#840).
	colReject bool
}

// groupFinish is the second half of parsing a top group: assembling the
// records its matches form and running each through the group's functions.
type groupFinish func() (interface{}, []yangJob, error)

// A top group is parsed in two halves, matchGroup and finishGroup: one
// without children with parseFlat, one with children with parseTree
// (tree.go). Either way each record runs the group's pipeline
// (pipeline.go) and is then saved at its own path in the input's results
// (r.treeResults), as TTP's processgrp and save_curelements do.
// parseDatumGroups matches every group of a datum before it finishes any.

// matchGroup is the first half of parsing a top group, TTP's run_re: it
// matches the group's patterns, running their match functions (whose
// side effects, count and record, every group of the datum then sees), and
// returns the rest of the parse. A nil groupFinish means there's nothing
// more to do (no patterns, or a raise, which r.raised holds). matched
// reports whether any of the group's patterns matched, which decides
// whether a group with a group-specific output adds an item to the
// datum's results (TTP checks run_re's results, #110).
func (r *Runtime) matchGroup(group *compiler.CompiledGroup, inputData string, vars map[string]interface{}) (finish groupFinish, matched bool, err error) {
	if len(group.Groups) > 0 {
		return r.parseTree(group, inputData, vars)
	}
	return r.parseFlat(group, inputData, vars)
}

// finishGroup runs finish, then the YANG validation of the group's
// records, which it returns (nil when the group saved none).
func (r *Runtime) finishGroup(finish groupFinish) (interface{}, error) {
	result, jobs, err := finish()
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
	// loc locates the records' fields in the input (nil when source maps
	// are off).
	loc yang.Locator
	// incomplete reports the records that hold only some of their data
	// (yang.Validator.ValidateRecords); nil when all are complete.
	incomplete func(item int) bool
	// secondary reports the fields whose findings may be dropped as
	// copies of another check's (yang.RecordOptions.Secondary); nil for
	// none.
	secondary func(item int, field string) bool
	// nesting is how deep the group is in its template
	// (yang.RecordOptions.Nesting).
	nesting int
}

// validateYANG runs the YANG validations of one top group's result. With
// several inputs a group's results merge into its one entry.
func (r *Runtime) validateYANG(jobs []yangJob) {
	if r.yangValidator == nil {
		return
	}
	for _, j := range jobs {
		if _, ok := r.yangOwnJobs[j.group]; !ok {
			if r.yangOwnJobs == nil {
				r.yangOwnJobs = map[*compiler.CompiledGroup]ownJob{}
			}
			r.yangOwnJobs[j.group] = ownJob{key: j.key, nesting: j.nesting}
		}
		// A top group's list entries are counted per place in the
		// results (yang_counts.go), not here.
		counted := j.key == j.group.Name && r.yangCounted[j.group]
		// A group whose path ends in a literal key of the list it binds:
		// the map holding its entries is counted once every group has
		// saved (checkOwnDyn), not its records here (#745).
		counted = counted || slices.ContainsFunc(r.yangPathLits[j.group], func(l yang.PathLit) bool { return l.Own })
		// So is one whose path ends in its list's key followed by one '*'
		// (system.mport.1*, #752).
		_, star := r.yangStarKey[j.group]
		counted = counted || star
		// A shaped group's container instances are checked in the
		// results, after merges (yang_counts.go), not by counting the
		// records; so are a child's of a bound group, in that group's
		// records. Any other group's records are counted.
		ls := r.yangListsOf()
		_, shaped := ls.shaped[j.group]
		shaped = shaped || ls.underBound[j.group]
		o := yang.RecordOptions{
			Loc: j.loc, Incomplete: j.incomplete, Dynamic: dynPathVarRe.MatchString(j.group.Name), Counted: counted, Shaped: shaped, Secondary: j.secondary, NullKey: r.nullKeyMessage, PathVar: r.isPathVar, HeldPathValue: r.heldPathValue, PathKeys: r.yangPathKeys[j.group], PathOf: r.formedPath, PathLits: r.recordLits(j.group), DynamicKeys: r.dynKeys, DynamicKeyList: r.dynKeyList, LocateIn: r.locateIn, Nesting: j.nesting, Shared: r.sharedNode(j.group)}
		r.checkOptions(&o, j.group)
		res := r.yangValidator.ValidateRecordsWith(j.data, j.path, j.name, o)
		if r.yangInput != "" && r.yangInputs > 1 {
			// A count has no line: it names the input (#750 round 2).
			for _, e := range res.Errors {
				if e.IsCount() {
					e.Message = countInput(e.Message, r.yangInput)
				}
			}
		}
		r.noteRecordCounts(res, j.data)
		r.validationResults[j.key] = yang.MergeResults(r.validationResults[j.key], res)
		if r.yangValidated != nil {
			r.yangValidated[j.group] = true
		}
	}
}

// parseFlat parses a top group without children, assembling its records
// with the TTP port in assembler.go and running each through the group's
// pipeline as it is saved.
func (r *Runtime) parseFlat(group *compiler.CompiledGroup, inputData string, vars map[string]interface{}) (groupFinish, bool, error) {
	// obs records the source map; nil (and every hook skipped) when source
	// maps are off.
	obs := r.smObs
	if len(group.Patterns) == 0 {
		return nil, false, nil
	}

	in := newInputLines(inputData)
	var allMatches []patternMatch
	prof := group.Profile()
	sc := newRunReScope(group)
	// The patterns run in run_re's order, start patterns, then end
	// patterns, then the others, and a match outside the region run_re
	// runs its pattern on is skipped before its functions run
	// (runReScope.evaluated), so their side effects (count, record) are
	// TTP's.
	for _, patternIdx := range sc.runReOrder() {
		if !prof.Matches(patternIdx) {
			continue // a line without variables: Python TTP skips it
		}
		allMatches = r.matchPattern(group, patternIdx, 0, in, 0, len(inputData)+1, vars, obs != nil, sc, nil, allMatches)
	}
	// A type method's raise on a match TTP evaluates fails the parse, before
	// any record is processed, as in TTP's run_re.
	if err := sc.err(); err != nil {
		r.raised.set(err)
		return nil, false, nil
	}
	// TTP's run_re gives a group a default record only when none of its
	// start lines matched (group_start_found), even if a condition rejected
	// the match.
	startFound := false
	for i := range allMatches {
		if prof.StartsRecord(allMatches[i].patternIdx) {
			startFound = true
			break
		}
	}
	// run_re narrows the region to the last end match: matches past it are
	// dropped (#139).
	if keep := sc.cutKeep(); keep != nil {
		allMatches = filterByLine(allMatches, func(m *patternMatch) bool {
			return keep(m.patternIdx, m.spanStart, m.spanEnd)
		})
	}
	return func() (interface{}, []yangJob, error) {
		return r.finishFlatMatches(group, inputData, vars, allMatches, startFound)
	}, len(allMatches) > 0, nil
}

// finishFlatMatches assembles the records of a top group without children
// from its matches and runs each through the group's pipeline as it is
// saved.
func (r *Runtime) finishFlatMatches(group *compiler.CompiledGroup, inputData string, vars map[string]interface{}, allMatches []patternMatch, startFound bool) (interface{}, []yangJob, error) {
	obs := r.smObs
	if len(allMatches) > 0 {
		if err := r.datumMatched(); err != nil {
			return nil, nil, err
		}
	}

	// Sort matches by position; at one position, in pattern order.
	sort.Slice(allMatches, func(i, j int) bool {
		if allMatches[i].spanStart == allMatches[j].spanStart {
			return allMatches[i].patternIdx < allMatches[j].patternIdx
		}
		return allMatches[i].spanStart < allMatches[j].spanStart
	})

	pl := r.pipelineFor(group, vars)
	fs := r.newFlatSaver(group, vars)
	ic := &itemizeCtx{root: r.treeResults, dyn: r.pathResolver.dynPathCache, keepRec: fs.yang}
	fr := &flatRecords{}
	// process runs the group's pipeline on one record and saves the result
	// (TTP's processgrp and save_curelements).
	process := func(rec map[string]interface{}, smr *smRecord, order []string) error {
		value, keep, itemized, err := r.runPipeline(pl, rec, vars, false, ic, order)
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
				fr.items = append(fr.items, value)
				if fs.yang && ic.rec != nil {
					fs.noteYANG(ic.rec, smr)
				}
			}
			return err
		}
		m, isMap := value.(map[string]interface{})
		if !isMap {
			// A group macro's result that is not a dict (#97).
			saved, err := fs.saveNonDict(value, smr)
			if saved {
				fr.keptNonDict = true
			}
			return err
		}
		saved, err := fs.save(m, smr)
		if saved {
			fr.records = append(fr.records, m)
		}
		return err
	}
	// With source map detail, used marks the matches a record took, so
	// the others are recorded as unused (SourceMap.Unused).
	var used []bool
	if obs != nil && obs.detail {
		used = make([]bool, len(allMatches))
	}
	asm := newAssembler(newAsmGroup(group), obs != nil, func(rec asmRecord) error {
		r.matchCollector.Clear()
		var smr *smRecord
		if obs != nil {
			smr = obs.recordTree(group, allMatches, rec.used, rec.dropped)
			for _, i := range rec.used {
				if used != nil {
					used[i] = true
				}
			}
		}
		return process(rec.result, smr, rec.order)
	})
	asm.allOrder = r.keyOrder != nil
	asm.trackDropped = obs != nil && obs.detail
	for i, m := range allMatches {
		if err := asm.add(asmMatch{idx: i, pattern: m.patternIdx, start: m.spanStart, end: m.spanEnd, result: m.result, order: m.order, colReject: m.colReject}); err != nil {
			return nil, nil, err
		}
	}
	if err := asm.finish(len(inputData)); err != nil {
		return nil, nil, err
	}
	for i, u := range used {
		if !u {
			obs.addUnused(group, &allMatches[i])
		}
	}
	if obs != nil {
		obs.headerRows(allMatches, func(*patternMatch) *compiler.CompiledGroup { return group })
	}
	return r.finishFlat(group, pl, fs, fr, startFound, process)
}

// flatRecords is what a top group without children kept: its records, or
// its itemized values, and whether it kept a group macro's result that is
// not a dict.
type flatRecords struct {
	records     []map[string]interface{}
	items       []interface{}
	keptNonDict bool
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
	// counts is set when the places of its records are counted
	// (Runtime.countsPlaces), notes when the places are noted
	// (Runtime.notesPlaces), and placeholder while the record saved is
	// a default= record that matched no input.
	yang        bool
	counts      bool
	notes       bool
	placeholder bool
	pathVals    pathValues
	// pathVars is the path variables YANG validates with the records (see
	// takenPathValues).
	pathVars []string
	// litKeys is the key leaf each literal segment of the path fills
	// (noteDynKeys, #740).
	litKeys map[int]string
	// dynKeys is, for an unbound group, the key leaf each dynamic segment
	// of the path fills below a bound group's plain path (unboundDynKeys).
	dynKeys map[int]string
	// yangRecs are the records YANG validates: each saved record as it
	// was parsed, the map a "**" path merged records into as saved, once
	// (merged), and the record an itemized value came from. yangSM holds
	// their smRecords when source maps are on.
	yangRecs []map[string]interface{}
	yangSM   []*smRecord
	// merged holds the maps a "**" path merged records into, which YANG
	// validates in their place (#704).
	merged yangMerges
}

// noteYANG adds rec, whose smRecord is smr, to the records YANG validates.
func (fs *flatSaver) noteYANG(rec map[string]interface{}, smr *smRecord) {
	fs.yangRecs = append(fs.yangRecs, rec)
	if fs.obs != nil {
		fs.yangSM = append(fs.yangSM, smr)
	}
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
	if fs.yang {
		fs.pathVars = r.pathVarsChecked(group, fs.segs, group.Attributes["yang"])
		fs.litKeys = r.withStarKey(group, fs.segs, r.litKeysOf(r.yangPathLits[group]))
	} else if r.yangValidator != nil {
		// An unbound group's literal keys of a list a bound group keys
		// (#776 review, #777).
		fs.litKeys = r.unboundLitKeys(group, fs.segs)
		fs.dynKeys = r.unboundDynKeys(group, fs.segs)
	}
	fs.counts = r.countsPlaces(group, fs.segs)
	fs.notes = r.notesPlaces()
	return fs
}

// save saves the record m (smr is its smRecord, nil when source maps are
// off). It reports whether m's path could be formed: a record that is then
// not stored (an empty record a list leaves out) still counts as kept. It
// fails where TTP raises saving it (saveCurElementsAt).
func (fs *flatSaver) save(m map[string]interface{}, smr *smRecord) (bool, error) {
	parts := fs.static
	var dynVals map[string]interface{}
	if parts == nil {
		var taken map[string]interface{}
		if fs.yang {
			taken = takenPathValues(fs.segs, m, fs.pathVars)
		}
		if fs.r.yangValidator != nil {
			dynVals = fs.r.pathVarValues(fs.segs, m, fs.vars)
		}
		var ok bool
		if parts, ok = fs.r.formPath(fs.segs, m, fs.vars); !ok {
			if smr != nil {
				smr.dropped = true
			}
			return false, nil
		}
		fs.pathVals.note(m, taken)
		fs.r.noteFormed(m, taken, parts)
	}
	yrec := m
	merges := fs.yang && parts[len(parts)-1].formatter == "**"
	if merges {
		// The merge updates m with the values already at the path; when
		// the map it merges into can't be found, YANG validates the
		// record as it was parsed.
		yrec = copyRecord(m)
	}
	var snap mergeSnapshot
	if merges {
		snap = fs.merged.before(fs.group, lastMapAt(fs.results, parts))
	}
	pre := fs.r.nullKeysBefore(fs.results, parts, m)
	saved, err := saveAt(fs.results, parts, m, smr, fs.obs, fs.r.intKeys, fs.r.keyOrder, fs.r.writes(), fs.group)
	noteYANG := err == nil && fs.yang
	if noteYANG && merges && saved {
		// YANG validates the map the record merged into, as saved, once
		// (yangMerges, #704).
		if into := lastMapAt(fs.results, parts); into != nil {
			yrec, noteYANG = fs.merged.add(fs.group, into, snap, yrec, smr)
		}
	}
	if noteYANG {
		if merges {
			fs.pathVals.note(yrec, fs.pathVals.of(m))
			fs.r.yangFormed.copyTo(m, yrec)
		}
		fs.noteYANG(yrec, smr)
	}
	if saved {
		fs.r.noteNullKeys(fs.group, fs.group.Name, fs.group.Attributes["yang"], fs.results, parts, smr, pre)
		fs.r.noteAfterPlace(fs.group, fs.group.Name, fs.group.Attributes["yang"], 0, fs.results, fs.segs, parts)
		if fs.yang {
			fs.r.noteNullInto(fs.group, fs.results, parts, m, yrec)
		}
		var bound []boundPath
		if fs.yang {
			bound = []boundPath{{g: fs.group, n: len(fs.segs), key: fs.group.Name}}
			fs.r.noteSavedIn(fs.group, fs.results)
		}
		fs.r.noteDynKeys(fs.group, fs.results, fs.segs, parts, dynVals, smr, bound, fs.litKeys, fs.dynKeys)
	} else if err == nil && fs.yang && fs.r.yangStarKey[fs.group] != "" {
		// An empty record at a key followed by '*' leaves an empty list
		// there: the map is still the list's entries (#752).
		fs.r.noteDynKeys(fs.group, fs.results, fs.segs, parts, dynVals, smr, []boundPath{{g: fs.group, n: len(fs.segs), key: fs.group.Name}}, fs.litKeys, nil)
	}
	if saved && fs.notes {
		fs.r.noteYANGPlace(fs.group, fs.group.Name, fs.results, parts, fs.counts, fs.placeholder)
	}
	return err == nil, err
}

// copyRecord is a shallow copy of m.
func copyRecord(m map[string]interface{}) map[string]interface{} {
	c := make(map[string]interface{}, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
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
	_, err := saveAt(fs.results, parts, value, smr, fs.obs, fs.r.intKeys, fs.r.keyOrder, fs.r.writes(), fs.group)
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
	_, err := saveAt(fs.results, parts, value, smr, fs.obs, fs.r.intKeys, fs.r.keyOrder, fs.r.writes(), fs.group)
	if err == nil {
		fs.r.noteItem(fs.group, fs.results, parts, value)
	}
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
	// colIdx holds the header lines of each header set column() calls
	// name, built on first use (columnIndex).
	colIdx map[string]*columnIndex
	// colGroups holds each group's header indexes (groupColumns).
	colGroups map[*compiler.CompiledGroup]*groupColumns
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
//
// colScope gives a column() check the scope of the group (columnMatch):
// for a value at input offset off, the offset of the scope's first line;
// nil for the whole input.
func (r *Runtime) matchPattern(group *compiler.CompiledGroup, patternIdx, groupID int, in *inputLines, lo, hi int, vars map[string]interface{}, sm bool, sc *runReScope, colScope func(off int) int, dst []patternMatch) []patternMatch {
	compiledPattern := group.Patterns[patternIdx]
	// A line with column() reads its submatch offsets (ADR 0007).
	column := compiledPattern.ColumnHeaders != nil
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
			var cm *columnMatch
			if sm || column {
				if loc := compiledPattern.Matcher(line, in.ascii).FindStringSubmatchIndex(line); loc != nil {
					match = submatchStrings(line, loc)
					if sm {
						info = &smMatchInfo{idx: loc, base: in.offsets[lineIdx]}
					}
					if column {
						cm = lineColumnMatch(in, group, compiledPattern.ColumnHeaders, loc, in.offsets[lineIdx], colScope)
					}
				}
			} else {
				match = compiledPattern.Matcher(line, in.ascii).FindStringSubmatch(line)
			}
			if match == nil {
				continue
			}
			spanStart, spanEnd := in.offsets[lineIdx], in.offsets[lineIdx]+len(line)
			if sc != nil && !sc.evaluated(patternIdx, spanStart) {
				continue
			}
			result, order, raise := r.extractMatchTTP(match, compiledPattern, vars, cm)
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
				order:      order,
				sm:         info,
				colReject:  cm.colRejected(result),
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
	for _, indices := range compiledPattern.Matcher(region, in.ascii).FindAllStringSubmatchIndex(region, -1) {
		if len(indices) < 2 {
			continue
		}
		matchGroups := make([]string, len(indices)/2)
		for i := 0; i < len(indices); i += 2 {
			if indices[i] >= 0 && indices[i+1] >= 0 {
				matchGroups[i/2] = region[indices[i]:indices[i+1]]
			}
		}
		if sc != nil && !sc.evaluated(patternIdx, lo+indices[0]) {
			continue
		}
		var cm *columnMatch
		if column {
			cm = lineColumnMatch(in, group, compiledPattern.ColumnHeaders, indices, lo, colScope)
		}
		result, order, raise := r.extractMatchTTP(matchGroups, compiledPattern, vars, cm)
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
			order:      order,
			sm:         info,
			colReject:  cm.colRejected(result),
		})
	}
	return dst
}

// finishFlat finishes a top group without children after its records were
// saved: a group whose start lines matched nothing gets a record from
// default= or its start
// line's default() values, which runs the group's functions and macros like
// any other record (process, #191), and the
// group's YANG validation is set up. It returns the group's result: its
// itemized values when it itemizes without a path, else its records.
func (r *Runtime) finishFlat(group *compiler.CompiledGroup, pl *groupPipeline, fs *flatSaver, fr *flatRecords, startFound bool, process func(map[string]interface{}, *smRecord, []string) error) (interface{}, []yangJob, error) {
	obs := r.smObs
	saveDefault := func(m map[string]interface{}) error {
		if err := r.datumMatched(); err != nil {
			return err
		}
		var smr *smRecord
		if obs != nil {
			smr = obs.newRecord(group)
		}
		return process(m, smr, nil)
	}

	// A group whose start lines matched nothing gets one default record when
	// it has a default= string or default() on its start line (TTP's
	// has_start_re_default): an empty record, which the pipeline's first
	// step fills with the group's defaults, as processgrp fills TTP's.
	if !startFound && (pl.hasDefaultStr && len(pl.defaultVars) > 0 || startLineDefaultsRecord(group) != nil) {
		fs.placeholder = true
		err := saveDefault(map[string]interface{}{})
		fs.placeholder = false
		if err != nil {
			return nil, nil, err
		}
	}

	var jobs []yangJob
	if fs.yang && len(fs.yangRecs) > 0 {
		fs.merged.finish(r)
		jobs = append(jobs, yangJob{key: group.Name, path: group.Attributes["yang"], name: group.Name, group: group,
			data: oneMerged(r, fs.merged, group, r.restoreAll(fs.pathVals, fs.yangRecs), fs.yangRecs), loc: yangLocator(fs.yangSM), secondary: fs.merged.secondary(r, group, fs.yangRecs)})
	}

	if pl.itemizes {
		// The group's result is the list of itemized values (TTP's itemize
		// makes the record's path end in "*").
		if len(fr.items) == 0 {
			return nil, jobs, nil
		}
		return fr.items, jobs, nil
	}
	if len(fr.records) == 0 {
		return nil, jobs, nil
	}
	return fr.records, jobs, nil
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
	pl := r.pipelineFor(group, vars)
	sc := newRunReScope(group)
	startFound := false

	// After fn has a record (or a group function dropped it), the key
	// order of the maps that left the parse is dropped (sweepStream):
	// every map but those of the matches
	// the assembler holds (pending, and the one being added, inflight) and
	// of its current record (#414).
	var asm *assembler
	var inflight map[string]interface{}
	sweep := func() {
		if !r.keyOrder.InSession() {
			return
		}
		live := make([]interface{}, 0, len(asm.pending)+2)
		for _, m := range asm.pending {
			if m.result != nil {
				live = append(live, m.result)
			}
		}
		if inflight != nil {
			live = append(live, inflight)
		}
		if asm.rec != nil {
			live = append(live, asm.rec.result)
		}
		r.sweepStream(live...)
	}
	asm = newAssembler(newAsmGroup(group), false, func(rec asmRecord) error {
		// Also after a record a group function dropped.
		defer sweep()
		if sc.certain {
			// A raise that fails the parse was seen: emit nothing more.
			return nil
		}
		r.matchCollector.Clear()
		// The same per-record steps Parse runs (pipeline.go). The
		// streamability gate keeps out itemize, whose result is not a
		// stream of records.
		value, keep, itemized, err := r.runPipeline(pl, rec.result, vars, false, nil, rec.order)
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
	asm.allOrder = r.keyOrder != nil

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

	// The header line of each column() header set, followed as the
	// lines are read (ADR 0007); nil when no line has column().
	cols := newColumnTracker(group.Patterns)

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
		if cols != nil {
			cols.read(line)
		}

		for patternIdx, compiledPattern := range group.Patterns {
			if !prof.Matches(patternIdx) {
				continue // a line without variables: Python TTP skips it
			}

			// Skip a blank line when the pattern's regex can't match one,
			// as matchPattern does (#162).
			if blank && !prof.MatchesBlank(patternIdx) {
				continue
			}

			var match []string
			var cm *columnMatch
			if compiledPattern.ColumnHeaders != nil {
				if loc := compiledPattern.Matcher(line, allASCII).FindStringSubmatchIndex(line); loc != nil {
					match = submatchStrings(line, loc)
					cm = cols.match(compiledPattern.ColumnHeaders, line, lineStartOffset, loc)
				}
			} else {
				match = compiledPattern.Matcher(line, allASCII).FindStringSubmatch(line)
			}
			if match == nil {
				continue
			}

			result, order, raise := r.extractMatchTTP(match, compiledPattern, vars, cm)
			sc.observe(patternIdx, lineStartOffset, lineStartOffset+len(line), lineStartOffset+len(rawLine), raise)
			if result == nil && !prof.StartsRecord(patternIdx) {
				continue
			}
			if prof.StartsRecord(patternIdx) {
				startFound = true
			}
			lineEnd := lineStartOffset + len(line)
			if keep != nil && !keep(patternIdx, lineStartOffset, lineEnd) {
				continue
			}
			inflight = result
			err := asm.add(asmMatch{
				idx:       matchIdx,
				pattern:   patternIdx,
				start:     lineStartOffset,
				end:       lineEnd,
				result:    result,
				order:     order,
				colReject: cm.colRejected(result),
			})
			inflight = nil
			if err != nil {
				return err
			}
			matchIdx++
		}
		if cols != nil {
			cols.next()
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

	// Parse gives a record of defaults when no start line matched (see
	// finishFlat), run through the group's functions and macros. That
	// record covers no input text, so its srcRange is the empty range
	// [0, 0] at the start of the input (the same range whether or not the
	// input is empty); groupPath is the group's path, as for any record.
	if !startFound && (pl.hasDefaultStr && len(pl.defaultVars) > 0 || startLineDefaultsRecord(group) != nil) {
		value, keep, _, err := r.runPipeline(pl, map[string]interface{}{}, vars, false, nil, nil)
		if err != nil {
			return err
		}
		if m, isMap := value.(map[string]interface{}); keep && isMap && len(m) > 0 {
			if err := fn(m, [2]int{0, 0}, group.NormalizedPath); err != nil {
				return err
			}
		} else if keep && !isMap {
			return fmt.Errorf("group %q: a macro returned a value of type %s, which ParseStream can't emit as a record (Parse saves it as TTP does)", group.Name, pyTypeName(value))
		}
	}

	return nil
}

// namesVar reports whether name is a template variable resub would read.
func (r *Runtime) namesVar(name string, vars map[string]interface{}) bool {
	if _, ok := vars[name]; ok {
		return true
	}
	_, ok := r.recordedVars[name]
	return ok
}

// templateVars returns the template variables resub and resuball read:
// the datum's, over the parse-wide recorded ones.
func (r *Runtime) templateVars(vars map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(vars)+len(r.recordedVars))
	for k, v := range r.recordedVars {
		out[k] = v
	}
	for k, v := range vars {
		out[k] = v
	}
	return out
}

// processFunctions runs a match variable's function calls on value. The
// calls were read when the template compiled (MatchVariable.Calls), so
// nothing is parsed per match.
// Returns an error with message "condition_failed" if a condition function returns false
//
// newFields collects the fields a macro adds to the match by returning a
// (value, dict) tuple; the caller adds them after the variable's value, as
// TTP's check_matches does; newOrder gets their names in the order they
// were added (#376).
//
// bound holds each call bound to its built-in function's Python signature
// (match.Bind), done when the calls were read: a call Python's binding
// rejects raises its TypeError when a match reaches it, as TTP's call
// does, and a built-in function gets the bound call. A function a parse or
// compile option overrides gets the call as written.
//
// setUncalled is true on a line whose set() TTP never calls
// (pattern.CompiledPattern.SetUncalled): a set() call Python's binding
// rejects is skipped there, as TTP never makes it (#352).
//
// setLine is the line's pattern.CompiledPattern.SetMatchLine: on a line of
// text whose only variables are set() variables, each set() checks what
// reaches it against the line's text, as TTP's set_func does with
// data.rstrip() == match_line, so a function before set() that changes
// the text, or a second set(), drops the match (#394).
func (r *Runtime) processFunctions(value interface{}, calls []*call.Call, bound []*match.Binding, vars map[string]interface{}, matchData map[string]interface{}, varName string, defaultFallback, setUncalled bool, setLine string, colFail bool, newFields *map[string]interface{}, newOrder *[]string) (interface{}, error) {
	result := value

	// Pre-allocate kwargs map only if needed (for functions that require vars)
	// Most functions don't need vars, so we avoid the allocation overhead
	var kwargs map[string]interface{}
	needsVars := false
	// chainOrder holds the key order of the dicts this chain's built-in
	// functions return (ip_info's) when the parse records none, so a
	// later to_str in the chain writes them in TTP's order (#382).
	var chainOrder *keyorder.Table
	noteDictOrder := func(funcName string, m map[string]interface{}) {
		keys := match.DictKeyOrder(funcName, m)
		if keys == nil {
			return
		}
		if r.keyOrder != nil {
			r.keyOrder.Set(m, keys)
			return
		}
		if chainOrder == nil {
			chainOrder = keyorder.New()
		}
		chainOrder.Set(m, keys)
	}

	// lookupFields collects the field a built-in lookup's add_field adds.
	var lookupFields map[string]interface{}
	for i, c := range calls {
		funcName := c.Name
		builtin := false
		if funcName == pattern.ColumnFunction && !r.matchFuncOverridden(funcName) {
			// gottp's column check (ADR 0007): extractMatchTTP placed
			// the value; a value not under its header fails the match,
			// as a condition does.
			if colFail {
				return nil, fmt.Errorf("condition_failed")
			}
			continue
		}
		if i < len(bound) && bound[i] != nil && !r.matchFuncOverridden(funcName) {
			if err := bound[i].Err; err != nil {
				if funcName == "set" && setUncalled {
					continue
				}
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
			}
			c = bound[i].Call
			builtin = true
		}
		// TTP reads the positional string arguments of only some of its
		// functions as template variables (get_arg_from_vars, #327);
		// gottp also does for greaterthan, lessthan and the lookups'
		// table names, and for every function that isn't TTP's or that
		// an option overrides. The functions that look a parameter up
		// themselves (append, cidr_match, resub, set, ...) get it as
		// written.
		args := c.Strs
		pyArgs := c.Args
		if !builtin || match.ArgFromVars(funcName) {
			args = c.ResolvedStrs(vars)
			if builtin {
				pyArgs = resolvedArgs(c, vars)
			}
		}
		hasKeywordArgs := len(c.Kwargs) > 0
		keywordArgs := c.KwargStrs

		if funcName == "set" && setLine != "" && builtin {
			// TTP's set_func(data, value, match_line): data is the
			// matched text ("\n" and the line) after the functions before
			// it, and a data that isn't the line's text returns False,
			// which drops the match (#394). A value with no rstrip
			// raises AttributeError, as in TTP.
			s, isStr := result.(string)
			if !isStr {
				err := pymethod.Raise("AttributeError", "'%s' object has no attribute 'rstrip'", pymethod.TypeName(result))
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
			}
			if !strings.HasPrefix(s, "\n") || !pattern.SetLineMatches(s[1:], setLine) {
				return nil, fmt.Errorf("condition_failed")
			}
		}

		if funcName == "macro" && !r.matchFuncOverridden(funcName) {
			// A macro gets an ipaddress object as its text (#324); the
			// object stays when the macro keeps the value.
			in := result
			text, isIP := match.IPText(result)
			if isIP {
				in = text
			}
			v, keep, fields, fieldOrder, err := r.runMatchMacro(in, c, varName)
			if s, isStr := v.(string); err == nil && keep && isIP && isStr && s == text {
				v = result
			}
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
				for _, k := range fieldOrder {
					if !slices.Contains(*newOrder, k) {
						*newOrder = append(*newOrder, k)
					}
				}
			}
			continue
		}

		// default() is no match function in TTP: its value is the group's
		// default for a record without the variable. A matched value is
		// kept as it is, an empty or blank one too (#165). gottp's one
		// extension: the .*? the engine gives a default() variable without
		// a pattern of its own (#64) matches a missing last column, and
		// that empty capture takes the default. The default is then the
		// value as it is, as for a record without the line, which TTP
		// doesn't run the variable's functions on either: the functions
		// after default() are skipped (#219).
		if funcName == "default" && !r.matchFuncOverridden(funcName) {
			if defaultFallback && strings.TrimSpace(fmt.Sprintf("%v", result)) == "" {
				return defaultOf(c), nil
			}
			continue
		}

		if funcName == "count" && !r.matchFuncOverridden(funcName) {
			// count updates the datum's variables (vars) and keeps the
			// value.
			if err := r.countMatch(c, vars); err != nil {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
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
				if funcName == "let" && field == "" {
					// let(value): the template's literal, as below.
					result = r.sharedCopies.Share(nil, v)
				}
				if field != "" {
					if *newFields == nil {
						*newFields = make(map[string]interface{}, 1)
					}
					if funcName == "let" {
						// A list or dict let() gives is the template's
						// own, which every parse shares: the records of
						// one parse share a copy, as TTP's share the
						// literal (#293). copy() made its own.
						fieldValue = r.sharedCopies.Share(nil, fieldValue)
					}
					(*newFields)[field] = fieldValue
					if !slices.Contains(*newOrder, field) {
						*newOrder = append(*newOrder, field)
					}
				}
				continue
			}
		}

		// Get function from registry (checks runtime overrides first)
		fn, ok := r.getMatchFunc(funcName)
		if ok && builtin && (funcName == "lookup" || funcName == "rlookup" || funcName == "gpvlookup") {
			// A table name that isn't a string, or a list or dict value
			// for lookup, raises in TTP before the table is read.
			if err := match.LookupArgError(funcName, match.BoundArgs(c), result); err != nil {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
			}
		}
		if ok && builtin {
			// TTP's function on a value or arguments that aren't strings,
			// as Python runs it (#326), and the functions PyCall ports
			// entirely (to_ip, to_net, cidr_match, ...).
			callArgs := pyArgs
			switch funcName {
			case "contains", "exclude", "sformat":
				// Their errors name a tuple argument's type (#412).
				callArgs = c.TupleArgs(pyArgs)
			}
			env := match.Env{Vars: vars, Global: r.recordedVars}
			switch funcName {
			case "to_str", "sformat":
				// str() of a dict in its key order (#382, #414): the
				// parse's, or that of the dicts this chain's functions
				// returned (ip_info's) when it records none.
				if ko := r.keyOrder; ko != nil {
					env.Keys = ko.Func()
				} else if chainOrder != nil {
					env.Keys = chainOrder.Func()
				}
			}
			res, handled, err := match.PyCall(funcName, result, callArgs, env)
			if errors.Is(err, match.ErrNotPorted) {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w", varName, c.Text, err)}
			}
			if err != nil {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
			}
			if handled {
				if cr, isCond := res.(*match.ConditionResult); isCond {
					if !cr.Condition {
						return nil, fmt.Errorf("condition_failed")
					}
					res = cr.Value
				}
				if m, isMap := res.(map[string]interface{}); isMap {
					// ip_info's dict, in TTP's key order (#414).
					noteDictOrder(funcName, m)
				}
				result = res
				continue
			}
		}
		if !ok {
			newResult, handled, err := r.matchTypeMethod(result, c)
			if errors.Is(err, pymethod.ErrNotPorted) {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w", varName, c.Text, err)}
			}
			if err != nil {
				// The caller decides whether TTP evaluates this match
				// at all (runReScope), and so whether the parse fails.
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, c.Text, err, raiseNote(err))}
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
		needsKwargs := matchCallGetsKwargs(funcName, c)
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

			// The parse-wide recorded variables (TTP's global_vars, which
			// record() and count's globvar write) fill in a name the
			// datum's variables lack, as TTP's string functions read
			// global_vars first and _ttp_["vars"] over them.
			for k, v := range r.recordedVars {
				if _, ok := vars[k]; !ok {
					kwargs[k] = v
				}
			}
			// record() saves into both the datum's variables and the
			// recorded ones, as TTP's record does.
			kwargs["_recorded_vars"] = r.recordedVars
			kwargs["_datum_vars"] = vars
			if funcName == "replaceall" {
				kwargs[match.VarOrderKey] = match.VarOrder(r.varKeyOrder)
			}
			if funcName == "record" {
				// record's argument is the variable to write, never a
				// variable's value.
				args = c.Strs
			}

			// set() sets its argument as Python reads it: set(True) is a
			// bool. A string argument may name a template variable, which
			// set() looks up itself.
			if funcName == "set" {
				delete(kwargs, "_set_value")
				if len(c.Args) > 0 {
					if name, isStr := c.Args[0].(string); !isStr {
						// A list or dict literal is the template's own:
						// the parse's copy, as for let().
						kwargs["_set_value"] = r.sharedCopies.Share(nil, c.Args[0])
					} else if v, ok := kwargs[name]; ok {
						// A variable's own value, so a dict or list stays
						// one (#169); args hold it formatted as a string.
						kwargs["_set_value"] = r.shareCopy(v)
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
					if s, isStr := v.(string); isStr && c.Resolvable(0) {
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
				// The keys of each table that aren't Python strings.
				lookupKeys := make(map[string]variable.PyKeys)
				if r.compiled.Lookups != nil {
					for _, lookup := range r.compiled.Lookups {
						if lookup.Data != nil {
							// Type assert lookup.Data to map[string]interface{}
							if dataMap, ok := lookup.Data.(map[string]interface{}); ok {
								lookupTables[lookup.Name] = dataMap
								lookupKeys[lookup.Name] = lookup.PyKeys
							}
						}
					}
				}
				// Merge runtime lookups (from ParseOptions) - these override compiled lookups
				if r.runtimeLookups != nil {
					for name, data := range r.runtimeLookups {
						lookupTables[name] = data
						delete(lookupKeys, name)
					}
				}
				kwargs["_lookup_tables"] = lookupTables
				kwargs["_lookup_keys"] = lookupKeys
				kwargs["_lookup_copies"] = r.sharedCopies
				if funcName == "lookup" {
					setLookupCallArgs(kwargs, c, args)
					delete(kwargs, match.ResultsTableKey)
					if name, src := matchLookupSource(c); src.active(name) && !r.matchFuncOverridden(funcName) {
						// template= or group= reads parse results (#306).
						table, get, err := r.resultsLookupData(src, false)
						if err != nil {
							return nil, &pyRaise{fmt.Errorf("match variable %q: lookup: %w", varName, err)}
						}
						kwargs[match.ResultsTableKey] = match.ResultsTable{Data: table, Get: get}
					}
				} else {
					// rlookup and gpvlookup take their keys in the
					// table's written order (#328), and their arguments
					// as Python reads them.
					orders := r.lookupKeyOrders()
					kwargs["_lookup_orders"] = orders.sub
					kwargs["_lookup_top_orders"] = orders.top
					delete(kwargs, "_lookup_args")
					if bound := match.BoundArgs(c); bound != nil {
						if len(c.Args) > 0 && len(args) > 0 {
							// A table name naming a template variable is
							// its value (gottp's extension, #327).
							bound["name"] = args[0]
						}
						kwargs["_lookup_args"] = bound
					}
				}
				// add_field: the function writes its field into
				// _match_data. A built-in lookup gets a map of its own,
				// whose field is added after the variable's value, as
				// TTP's new_field is: add_field naming the variable
				// itself gives the table's value (#561).
				delete(kwargs, "_match_data")
				if builtin && !r.matchFuncOverridden(funcName) {
					lookupFields = map[string]interface{}{}
					kwargs["_match_data"] = lookupFields
				} else if matchData != nil {
					kwargs["_match_data"] = matchData
				}
			}
		} else if !hasKeywordArgs {
			// Most functions don't need kwargs, pass nil to avoid allocation
			// But if we parsed keyword args above, we need to keep the kwargs map
			kwargs = nil
		}

		// An argument of a type TTP's function rejects (greaterthan(5),
		// append(1), truncate("2")): args hold its text.
		if len(c.Args) > 0 && argTypeChecked[funcName] && !r.matchFuncOverridden(funcName) {
			if err := matchArgTypeError(funcName, c.Args, result); err != nil {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, funcName, err, raiseNote(err))}
			}
		}

		// resub and resuball look a name up only among the template
		// variables (TTP's _ttp_["vars"]), never among keyword arguments,
		// this call's or an earlier one's left in kwargs.
		fnKwargs := kwargs
		if (funcName == "resub" || funcName == "resuball") && !r.matchFuncOverridden(funcName) {
			fnKwargs = nil
			if funcName == "resuball" || (len(c.Strs) > 0 && r.namesVar(c.Strs[0], vars)) {
				fnKwargs = r.templateVars(vars)
				if funcName == "resuball" {
					fnKwargs[match.VarOrderKey] = match.VarOrder(r.varKeyOrder)
				}
			}
		}

		// Execute function. Any function PyCall left to it gets an
		// ipaddress object as its text: the lookups, record, macro and
		// the DNS functions read the value as text, as they did before
		// to_ip returned objects (#324).
		newResult, err := fn(match.Textify(result), args, fnKwargs)
		if len(lookupFields) > 0 && err == nil {
			if *newFields == nil {
				*newFields = make(map[string]interface{}, len(lookupFields))
			}
			for k, fv := range lookupFields {
				(*newFields)[k] = lookupField{fv}
				if !slices.Contains(*newOrder, k) {
					*newOrder = append(*newOrder, k)
				}
			}
		}
		lookupFields = nil
		if err != nil {
			// A side effect the Sandbox option refuses fails the parse
			// (sideEffectFunction), as does a case gottp can't do as TTP.
			if errors.Is(err, sandbox.ErrDisallowed) || errors.Is(err, match.ErrNotPorted) {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %w", varName, err)}
			}
			// A regex the function can't compile: Python raises re.error,
			// which fails TTP's parse (#151).
			var rerr *pyre.Error
			if errors.As(err, &rerr) {
				if rerr.Unsupported {
					return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w", varName, funcName, err)}
				}
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, funcName, err, raiseNote(err))}
			}
			// A Python exception TTP's function raises (to_int of a
			// list, join of a list of ints): check_matches doesn't catch
			// it, so it fails TTP's parse.
			var perr *pymethod.Error
			if errors.As(err, &perr) && !r.matchFuncOverridden(funcName) {
				return nil, &pyRaise{fmt.Errorf("match variable %q: %s: %w%s", varName, funcName, err, raiseNote(err))}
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
		if m, ok := result.(map[string]interface{}); ok && !r.matchFuncOverridden(funcName) {
			// A built-in function's dict has the keys in TTP's order
			// (ip_info's, #414).
			noteDictOrder(funcName, m)
		}
	}

	return result, nil
}

// lookupField marks a field a built-in lookup's add_field added in
// processFunctions' newFields: the table's value, which isn't textified.
type lookupField struct{ v interface{} }

// textify is match.Textify, for extractMatchTTP, whose parameter match
// hides the package.
var textify = match.Textify

// resolvedArgs returns c's positional arguments with each string that
// names one of vars (c.Resolvable) replaced by that variable's value, as
// TTP's get_arg_from_vars reads them; c.Args itself when none does.
func resolvedArgs(c *call.Call, vars map[string]interface{}) []interface{} {
	var out []interface{}
	for i, a := range c.Args {
		s, isStr := a.(string)
		if !isStr || !c.Resolvable(i) {
			continue
		}
		v, ok := vars[s]
		if !ok {
			continue
		}
		if out == nil {
			out = append([]interface{}(nil), c.Args...)
		}
		out[i] = v
	}
	if out == nil {
		return c.Args
	}
	return out
}

// argTypeChecked are the functions matchArgTypeError checks.
var argTypeChecked = map[string]bool{"greaterthan": true, "lessthan": true, "truncate": true, "resub": true}

// matchArgTypeError is the Python exception TTP's built-in match function
// name raises on the value for an argument of a type it can't use, or nil
// (args are the bound call's positional arguments, as Python values):
//
//   - greaterthan/lessthan(5): value.strip() raises AttributeError on the
//     int once data.strip().isdigit() passes;
//   - append/prepend(1): str + int raises TypeError (a list or dict is
//     first looked up in the variables, which raises unhashable type);
//   - truncate("2"): len(words) >= "2" raises TypeError; a float compares
//     but can't slice;
//   - resub(old, new, "2"): re.sub's count must be an int.
func matchArgTypeError(name string, args []interface{}, value interface{}) error {
	arg := args[0]
	argType := pymethod.TypeName(arg)
	s, isStr := value.(string)
	switch name {
	case "greaterthan", "lessthan":
		if _, ok := arg.(string); !ok && isStr && pymethod.StripIsDigit(s) {
			return pymethod.Raise("AttributeError", "'%s' object has no attribute 'strip'", argType)
		}
	case "append", "prepend":
		switch arg.(type) {
		case string:
			return nil
		case []interface{}, map[string]interface{}:
			return pymethod.Raise("TypeError", "unhashable type: '%s'", argType)
		}
		if !isStr {
			return nil
		}
		if name == "append" {
			return pymethod.Raise("TypeError", "can only concatenate str (not \"%s\") to str", argType)
		}
		return pymethod.Raise("TypeError", "unsupported operand type(s) for +: '%s' and 'str'", argType)
	case "truncate":
		if !isStr {
			return nil // truncate raises AttributeError on the value
		}
		switch a := arg.(type) {
		case float64:
			if float64(strings.Count(s, " ")+1) >= a {
				return pymethod.Raise("TypeError", "slice indices must be integers or None or have an __index__ method")
			}
		case string, nil, []interface{}, map[string]interface{}:
			return pymethod.Raise("TypeError", "'>=' not supported between instances of 'int' and '%s'", argType)
		}
	case "resub":
		if len(args) > 2 {
			switch args[2].(type) {
			case string, float64, nil, []interface{}, map[string]interface{}:
				return pymethod.Raise("TypeError", "'%s' object cannot be interpreted as an integer", pymethod.TypeName(args[2]))
			}
		}
	}
	return nil
}

// extractMatchTTP extracts a match's values with Python TTP's
// check_matches semantics: a condition that rejects any variable rejects the
// whole match (nil), and a joinmatches variable keeps its value as is, so
// the assembler's join can tell a list value from a single one. raise is
// the first Python exception a type method raised (the variable is then
// left out); whether it fails the parse is the caller's to decide.
//
// order is result's keys in the order TTP's check_matches adds them, when a
// match function added a field: each variable's value, then the fields its
// functions added (#376). It is nil when there is none, the order then
// being the line's variables'.
//
// cm places the line's values for their column() checks (ADR 0007); nil
// when the line has none.
func (r *Runtime) extractMatchTTP(match []string, compiledPattern *pattern.CompiledPattern, vars map[string]interface{}, cm *columnMatch) (result map[string]interface{}, order []string, raise error) {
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
	// A line of text with only set() variables matches, as TTP's
	// conditional set() (set_func) does, only when the data line is the
	// template line's text; set_func's False flag rejects the match
	// otherwise (#291).
	if compiledPattern.SetMatchLine != "" && !pattern.SetLineMatches(match[0], compiledPattern.SetMatchLine) {
		return nil, nil, nil
	}
	// A line where a name's last use has set() and an earlier use
	// captures: set_func rejects the captured value, so TTP rejects every
	// match (#588).
	if compiledPattern.SetRejects {
		return nil, nil, nil
	}

	result = make(map[string]interface{}, len(varNames))
	varIndex := 1 // First capture group is at index 1 (index 0 is full match)

	// account notes the keys the last variable added, when a function of
	// it added a field: order then lists every key (see order above).
	// newOrder is the fields a macro, let or copy added, in that order;
	// a field a function wrote into result itself (lookup's add_field)
	// comes before them, sorted with the others such.
	var (
		known    int // len(result) when the last variable was noted
		done     int // varNames started
		newOrder []string
	)
	account := func() {
		processed := varNames[:done]
		if order == nil && len(newOrder) == 0 && len(result)-known <= 1 {
			known = len(result)
			return
		}
		if order == nil {
			order = make([]string, 0, len(result)+len(varNames))
			for _, v := range processed[:len(processed)-1] {
				if _, ok := result[v]; ok && !slices.Contains(order, v) {
					order = append(order, v)
				}
			}
		}
		if v := processed[len(processed)-1]; !slices.Contains(order, v) {
			if _, ok := result[v]; ok {
				order = append(order, v)
			}
		}
		if n := len(order) + len(newOrder); n < len(result) {
			var direct []string
			for k := range result {
				if !slices.Contains(order, k) && !slices.Contains(newOrder, k) {
					direct = append(direct, k)
				}
			}
			slices.Sort(direct)
			order = append(order, direct...)
		}
		for _, k := range newOrder {
			if _, ok := result[k]; ok && !slices.Contains(order, k) {
				order = append(order, k)
			}
		}
		known = len(result)
		newOrder = newOrder[:0]
	}

	// Extract values in order
	for _, varName := range varNames {
		if done > 0 {
			account()
		}
		done++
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
		} else if variable.HasIgnore {
			// {{ v | ignore }}: TTP leaves v out of the line's variables
			// but its regex still has the group v, so check_matches
			// raises KeyError on it (#243), unless a variable before it
			// rejected the match.
			if raise == nil {
				err := pymethod.Raise("KeyError", "%s", call.Repr(varName))
				raise = &pyRaise{fmt.Errorf("match variable %q: ignore: %w (Python TTP's parse fails with this exception)", varName, err)}
			}
			return nil, nil, raise
		} else if pattern.IsNonCapturingVar(varName) {
			// Skip special variables that don't save values
			// Note: _line_ should NOT be skipped - it captures the line content when used with joinmatches
			// A standalone _exact_ has no capture group to skip.
			if !pattern.IsExactIndicator(varName) {
				varIndex++
			}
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
		vc := variable.Calls()
		calls, bound := vc.All, vc.AllBound
		if variable.HasJoinMatches {
			calls, bound = vc.NoJoin, vc.NoJoinBound
		}
		if compiledPattern.UnconditionalSet {
			// TTP calls no function of the line (its set() is a default).
			bound = nil
		}
		var newFields map[string]interface{}
		newOrder = newOrder[:0]
		// A default() after set() keeps the set value, empty or not, as
		// in TTP, where default() is no function of the chain: the empty
		// capture default() takes (#64) is never a set() variable's value.
		defaultFallback := variable.DefaultFallback && !variable.HasSet
		if compiledPattern.SetMatchLine != "" && variable.HasSet {
			// TTP's set_func gets the matched text, "\n" first (#394).
			value = "\n" + match[0]
		}
		// column(): whether the value sits under its header (ADR 0007),
		// a filter at the call's place in the chain.
		colFail := (len(variable.Columns) > 0 || variable.ColumnBad) && !cm.pass(variable, varIndex, compiledPattern.WholeMatch)
		processedValue, err = r.processFunctions(value, calls, bound, vars, result, variable.Name, defaultFallback, compiledPattern.SetUncalled, compiledPattern.SetMatchLine, colFail, &newFields, &newOrder)
		// An ipaddress object a function left (to_ip, to_net, ...) is
		// kept as its text (#324), in the fields a function added too.
		processedValue = textify(processedValue)
		for k, v := range newFields {
			if lf, ok := v.(lookupField); ok {
				// A table's value holds no ipaddress object, and may
				// be a dict a macro made cyclic: kept as it is.
				newFields[k] = lf.v
				continue
			}
			newFields[k] = textify(v)
		}
		if err != nil {
			// Check if it's a condition failure
			if strings.Contains(err.Error(), "condition_failed") {
				// On gottp's set() extension lines (a set() after a
				// capturing variable, #154, or with text after it, #338)
				// TTP never sets the variable, so a failing filter in
				// its chain leaves only that variable out; the line's
				// captured values are kept, as in TTP.
				if variable.HasSet && setExtensionLine(compiledPattern) {
					delete(result, variable.Name)
					varIndex++
					continue
				}
				// Reject entire match
				return nil, nil, raise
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
			// set() wrote its value into result (_match_data). TTP runs
			// the functions after set() on that value and saves what they
			// return (#380), on a line of text whose only variables are
			// set() variables. gottp's extension lines (#154, #338) do
			// the same, filters and transforms alike.
			if !compiledPattern.UnconditionalSet {
				if _, set := result[variable.Name]; set {
					result[variable.Name] = processedValue
				}
			}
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

	if done > 0 {
		account()
	}
	return result, order, raise
}

// setExtensionLine reports whether cp is one of gottp's set() extension
// lines: a set() after a capturing variable (#154) or with text after it
// (#338), where TTP never sets the variable.
func setExtensionLine(cp *pattern.CompiledPattern) bool {
	return cp.SetMatchLine == "" && !cp.UnconditionalSet
}

// matchCallGetsKwargs reports whether the match function name, called as
// c, gets the keyword map, which carries the datum's vars
// (kwargs["_datum_vars"]): the functions that read the vars, by name, and
// any call with keyword arguments. The YANG must check reads it too
// (customMatchWrites).
func matchCallGetsKwargs(name string, c *call.Call) bool {
	switch name {
	case "equal", "notequal", "macro", "lookup", "gpvlookup", "rlookup", "let", "record", "set", "replaceall", "resuball", "unrange":
		return true
	}
	return len(c.Kwargs) > 0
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
//
// fieldOrder is fields' keys in the order the macro's dict has them.
func (r *Runtime) runMatchMacro(value interface{}, c *call.Call, varName string) (result interface{}, keep bool, fields map[string]interface{}, fieldOrder []string, err error) {
	name := strings.TrimSpace(compiler.MacroName(c))
	if name == "" {
		return value, true, nil, nil, nil
	}
	fail := func(err error) error {
		return &pyRaise{fmt.Errorf("match variable %q: macro %s failed: %w%s", varName, name, err, raiseNote(err))}
	}
	lang := r.macroLanguage()
	_, isGo := r.goMacro(name)
	if isGo {
		// A Go macro takes a map, and a match value isn't one.
		fail = func(err error) error {
			return &pyRaise{fmt.Errorf("match variable %q: macro %s failed: %w", varName, name, err)}
		}
	}
	if err := r.pythonMacroCall(name); err != nil {
		return nil, false, nil, nil, fail(err)
	}
	if lang != "starlark" || isGo {
		res, _, err := r.execMacro(lang, name, value)
		if err != nil {
			err = r.pythonNotFound(name, err)
			if macroErrorIsNotFound(err) || macro.IsKeyError(err) {
				return value, true, nil, nil, nil
			}
			return nil, false, nil, nil, fail(err)
		}
		switch v := res.(type) {
		case nil:
			return value, true, nil, nil, nil
		case bool:
			return value, v, nil, nil, nil
		}
		return res, true, nil, nil, nil
	}
	engine, err := r.starlarkMacros()
	if err != nil {
		return nil, false, nil, nil, fail(err)
	}
	res, err := engine.ExecuteMacroStarlarkOn(nil, name, engine.GoToStarlarkOrdered(value, r.keyOrder))
	if err != nil {
		err = r.pythonNotFound(name, err)
		if macroErrorIsNotFound(err) || macro.IsKeyError(err) {
			return value, true, nil, nil, nil
		}
		return nil, false, nil, nil, fail(err)
	}
	switch v := res.(type) {
	case starlark.NoneType:
		return value, true, nil, nil, nil
	case starlark.Bool:
		return value, bool(v), nil, nil, nil
	case starlark.Tuple:
		if len(v) == 2 {
			if d, ok := v[1].(*starlark.Dict); ok {
				f, err := engine.StarlarkToGoOrdered(d, r.keyOrder)
				if err != nil {
					return nil, false, nil, nil, fail(err)
				}
				fields, _ := f.(map[string]interface{})
				x, err := engine.StarlarkToGoOrdered(v[0], r.keyOrder)
				if err != nil {
					return nil, false, nil, nil, fail(err)
				}
				for _, k := range d.Keys() {
					if ks, ok := k.(starlark.String); ok {
						fieldOrder = append(fieldOrder, string(ks))
					}
				}
				return x, true, fields, fieldOrder, nil
			}
		}
	}
	x, err := engine.StarlarkToGoOrdered(res, r.keyOrder)
	if err != nil {
		return nil, false, nil, nil, fail(err)
	}
	return x, true, nil, nil, nil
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

	if inputConfig == nil || r.clearedInputs {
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
	if err := r.pythonMacroCall(name); err != nil {
		return "", false, fmt.Errorf("input macro %s failed: %w", name, err)
	}
	var res interface{}
	typeName := ""
	if _, isGo := r.goMacro(name); !isGo && r.macroLanguage() == "starlark" {
		// Run on the Starlark value, which knows a tuple from a list.
		m, err := r.starlarkMacros()
		if err != nil {
			return "", false, fmt.Errorf("input macro %s failed: %w", name, err)
		}
		sv, err := m.ExecuteMacroStarlarkOn(nil, name, m.GoToStarlarkOrdered(data, r.keyOrder))
		if err != nil {
			err = r.pythonNotFound(name, err)
			if macroErrorIsNotFound(err) {
				return data, false, nil
			}
			return "", false, fmt.Errorf("input macro %s failed: %w", name, err)
		}
		switch sv.(type) {
		case starlark.String, starlark.Bool, starlark.NoneType:
			res, _ = m.StarlarkToGoOrdered(sv, r.keyOrder) // a scalar: no error
		default:
			typeName = macro.PyTypeName(sv)
		}
	} else {
		var err error
		res, _, err = r.execMacro(r.macroLanguage(), name, data)
		if err != nil {
			err = r.pythonNotFound(name, err)
			if macroErrorIsNotFound(err) {
				return data, false, nil
			}
			return "", false, fmt.Errorf("input macro %s failed: %w", name, err)
		}
	}
	switch v := res.(type) {
	case nil:
		if typeName == "" {
			return data, false, nil
		}
	case bool:
		return data, !v, nil
	case string:
		return v, false, nil
	default:
		typeName = pyTypeName(v)
	}
	return "", false, fmt.Errorf("input macro %s returned a %s, not the input's text: %w (Python TTP's parse fails with this exception)", name, typeName, inputMacroResultError(typeName))
}

// inputMacroResultError is the exception Python TTP's parse raises for an
// input macro's result of Python type typeName that isn't the text (a str)
// or True, False or None (#340): TTP parses the result as the input's
// text, and its first use of it raises.
func inputMacroResultError(typeName string) error {
	switch typeName {
	case "int", "float":
		return pyExc("TypeError", "'%s' object is not subscriptable", typeName)
	case "dict":
		return pyExc("KeyError", "slice(0, -1, None)")
	case "bytes":
		return pyExc("TypeError", "cannot use a string pattern on a bytes-like object")
	}
	return pyExc("TypeError", "expected string or bytes-like object, got '%s'", typeName)
}

// macroLanguage is the template's macro language: the first macro block's
// that names one, else Starlark. A <macro language="python"> block doesn't
// count, as no engine runs it (#104): a call of its macros fails
// (pythonMacroCall), whichever block comes first.
func (r *Runtime) macroLanguage() string {
	for _, m := range r.compiled.Macros {
		if m.Language != "" && !macro.IsPythonLanguage(m.Language) {
			return m.Language
		}
	}
	return "starlark"
}

// runOutputs runs outputs, in order, on results, the template's results,
// as Python TTP's template.run_outputs does: each output gets what the one
// before it returned.
func (r *Runtime) runOutputs(outputs []*compiler.CompiledOutput, results interface{}, vars map[string]interface{}) (interface{}, error) {
	var err error
	for _, o := range outputs {
		if r.outputCurrent != nil {
			r.outputCurrent(results)
		}
		if results, err = r.runOutput(o, results, vars); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// runOutput runs one output on data the way Python TTP's
// _outputter_class.run does (ttp/ttp.py): the output's functions (the
// functions attribute and the output functions written as attributes,
// traverse= or macro=, in attribute order: outputSteps), then its
// formatter, on the data as a whole. A format that names no formatter is
// skipped, as TTP logs a warning and skips it. The formatter's value
// replaces data, so with a format the template's result is the formatted
// text itself (#98).
//
// data is the template's results for a global output (per_input: the list
// of each input's results) and one group's results for a group-specific
// output (#110).
//
// The returner attribute is a comma-separated list, as in TTP, run in
// order on the value: "terminal" prints it (see printTerminal), "file"
// writes it to a file (returners.File) and "syslog" sends it to syslog
// servers (returners.Syslog). A returner that fails fails the parse, as
// TTP's exceptions do. In the js/wasm build, which has no filesystem or
// UDP, "file" and "syslog" do nothing (the compiler warns). The value is
// returned only when the list includes "self" (the default); otherwise
// data is returned as it came in, before the output's functions, as TTP
// does. Unknown returners are ignored, so returner="bogus" returns data
// too.
//
// A filename setting's strftime directives (%Y) are applied when the
// output starts, before its formatter runs, as TTP applies them when the
// template loads (the excel formatter reads filename too).
//
// An output whose condition= doesn't hold is skipped: it returns data
// before any of this runs (outputConditionHolds).
func (r *Runtime) runOutput(o *compiler.CompiledOutput, data interface{}, vars map[string]interface{}) (result interface{}, err error) {
	if run, err := r.outputConditionHolds(o, vars); err != nil || !run {
		return data, err
	}
	if err := compiler.UnportedOutput(o); err != nil {
		return nil, err
	}
	if r.intKeys.Len() > 0 {
		fmtName := o.Format
		if fmtName == "" {
			fmtName = "raw"
		}
		_, customFormat := r.customFormatter(fmtName)
		isCustomReturner := func(name string) bool { _, ok := r.customReturner(name); return ok }
		if err := r.intKeys.checkIntKeyOutput(outputLabel(o), o.Format, customFormat, r.outputSteps(o), outputReturners(o.Returner, returnerAttrSet(o)), isCustomReturner, data); err != nil {
			return nil, err
		}
	}
	result = data
	for _, step := range r.outputSteps(o) {
		switch step {
		case "functions":
			result, err = r.runOutputCalls(o, result, vars)
		case "macro":
			result, err = r.runOutputMacroAttr(o.Macro, result)
		default:
			// An output function written as a setting,
			// traverse="x" as traverse(x), a custom one too.
			var c *call.Call
			if c, err = compiler.OutputAttrCall(o, step); err == nil {
				result, err = r.runOutputCall(o, c, result, vars)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	// The formatter and returners get the output's settings, with the
	// values the tag's body gave them (strict = False is a bool, #101).
	now := time.Now()
	kwargs := make(map[string]interface{})
	if o.Settings != nil {
		maps.Copy(kwargs, o.Settings)
	} else {
		for k, v := range o.Attributes {
			kwargs[k] = v
		}
		if o.Path != "" {
			kwargs["path"] = o.Path
		}
		if o.Headers != "" {
			kwargs["headers"] = o.Headers
		}
	}
	if fn, ok := kwargs["filename"].(string); ok {
		kwargs["filename"] = returners.Strftime(fn, now)
	}
	// A custom formatter or returner gets TTP's **self.attributes.
	var ttpAttrs map[string]interface{}
	customAttrs := func() (map[string]interface{}, error) {
		if ttpAttrs == nil {
			a, err := ttpOutputAttributes(o, kwargs)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
			}
			ttpAttrs = a
		}
		return deepCopyValue(ttpAttrs).(map[string]interface{}), nil
	}
	// An unknown format is skipped, as Python TTP logs a warning and
	// skips it (the compiler warned, #273).
	format := o.Format
	if format == "" {
		format = "raw" // TTP's default, which a custom "raw" replaces
	}
	if custom, ok := r.customFormatter(format); ok {
		// A custom formatter (Python TTP's add_function scope
		// "formatters") replaces a built-in one of the name.
		attrs, err := customAttrs()
		if err != nil {
			return nil, err
		}
		formatted, err := custom(result, attrs)
		if err != nil {
			return nil, fmt.Errorf("custom output format %s failed: %w", format, err)
		}
		result = formatted
	} else if formatFn, ok := r.getOutputFormatter(o.Format); ok && o.Format != "raw" {
		// The excel formatter reads the workbook it updates. The
		// Sandbox option fails the compile of such an output; this
		// guards a template loaded or built some other way.
		if o.Format == "excel" && !r.customOutputFunction("excel") && !output.PythonFalsy(kwargs["update"]) {
			if err := r.policy().For(`format="excel" with update reads a workbook file`).Check(); err != nil {
				return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
			}
		}
		// The formatter gets the results' key order (#414).
		fkwargs := maps.Clone(kwargs)
		fkwargs[output.KeyOrderArg] = r.keyOrder
		if o.Format == "jinja2" {
			fkwargs["_template_content"] = o.JinjaTemplate()
		}
		if r.intKeys.Len() > 0 && intKeyFormats[o.Format] {
			fkwargs[output.IntKeyArg] = r.intKeys.Lookup
		}
		formatted, err := formatFn(result, nil, fkwargs)
		if err != nil {
			return nil, fmt.Errorf("output format %s failed: %w", o.Format, err)
		}
		// TTP's table formatter returns a list of rows.
		if rows, ok := formatted.([][]interface{}); ok {
			list := make([]interface{}, len(rows))
			for i, row := range rows {
				list[i] = row
			}
			formatted = list
		}
		result = formatted
	}
	returnValue := false
	_, returnerSet := o.Setting("returner")
	for _, returner := range outputReturners(o.Returner, returnerSet) {
		if custom, ok := r.customReturner(returner); ok {
			// A custom returner (Python TTP's add_function scope
			// "returners") replaces a built-in one of the name; "self"
			// still returns the value.
			attrs, err := customAttrs()
			if err != nil {
				return nil, err
			}
			if err := custom(result, attrs); err != nil {
				return nil, fmt.Errorf("%s: custom returner %s failed: %w", outputLabel(o), returner, err)
			}
			if returner == "self" {
				returnValue = true
			}
			continue
		}
		switch returner {
		case "terminal":
			// The Sandbox option fails the compile of a template with
			// returner="terminal"; this guards a template loaded or
			// built some other way.
			if err := r.policy().For(`returner="terminal" prints to stdout`).Check(); err != nil {
				return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
			}
			printTerminal(result, r.keyOrder, r.intKeys)
		case "file":
			if !returners.Supported {
				// The Sandbox option refuses the returner here too, as
				// returners.File does where it's supported.
				if err := r.policy().For(`returner="file" writes a file`).Check(); err != nil {
					return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
				}
				continue
			}
			var name interface{} // TTP's None
			if n, ok := o.Setting("name"); ok {
				name = n
			}
			dv := r.lastDatumVars
			if dv == nil {
				dv = vars
			}
			fileValue := result
			if r.intKeys.Len() > 0 {
				if _, isStr := result.(string); !isStr {
					// Python's str() of the value, its int keys ints.
					fileValue = output.PythonStrIntKeys(result, r.keyOrder, r.intKeys.Lookup)
				}
			}
			if err := returners.File(r.policy(), fileValue, r.returnerKwargs(kwargs), returners.FileOutput{Name: name, Vars: dv, Now: now}); err != nil {
				return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
			}
		case "syslog":
			if !returners.Supported {
				// The Sandbox option refuses the returner here too, as
				// returners.Syslog does where it's supported.
				if err := r.policy().For(`returner="syslog" sends UDP packets`).Check(); err != nil {
					return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
				}
				continue
			}
			if err := returners.Syslog(r.policy(), result, r.returnerKwargs(kwargs)); err != nil {
				return nil, fmt.Errorf("%s: %w", outputLabel(o), err)
			}
		case "self":
			returnValue = true
		}
	}
	if !returnValue {
		return data, nil
	}
	return result, nil
}

// outputSteps returns the function settings of o in the order Python TTP
// runs them, the order its get_attributes reads the settings
// (parser.Output.SettingOrder): "functions" (the functions attribute),
// "macro" (the macro attribute), the other built-in output functions
// written as settings ("traverse", "deepdiff", ...) and the settings that
// name a custom output function (CompileOptions or ParseOptions), which
// TTP runs too, as add_function(scope="output") adds them to the output
// functions it reads settings as. A template built without SettingOrder
// runs its FuncAttrs, or else the functions and macro attributes in the
// order MacroBeforeFunctions gives.
func (r *Runtime) outputSteps(o *compiler.CompiledOutput) []string {
	order := o.SettingOrder
	if len(order) == 0 {
		order = o.FuncAttrs
	}
	if len(order) > 0 {
		steps := make([]string, 0, len(o.FuncAttrs))
		for _, a := range order {
			switch {
			case parser.OutputFuncAttrs[a]:
				if a != "macro" || o.Macro != "" {
					steps = append(steps, a)
				}
			case compiler.CustomOutputSetting(a) && r.customOutputFunction(a):
				steps = append(steps, a)
			}
		}
		return steps
	}
	switch {
	case o.Macro == "":
		return []string{"functions"}
	case o.MacroBeforeFunctions:
		return []string{"macro", "functions"}
	}
	return []string{"functions", "macro"}
}

// runOutputCalls runs the calls of o's functions attribute, read when the
// template compiled, on result in turn.
func (r *Runtime) runOutputCalls(o *compiler.CompiledOutput, result interface{}, vars map[string]interface{}) (interface{}, error) {
	var err error
	for _, c := range o.Calls() {
		if result, err = r.runOutputCall(o, c, result, vars); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// runOutputCall runs output function call c of output o on result, as
// Python TTP's _outputter_class.run runs each of its funcs.
func (r *Runtime) runOutputCall(o *compiler.CompiledOutput, c *call.Call, result interface{}, vars map[string]interface{}) (interface{}, error) {
	funcName := c.Name
	// Positional arguments, then keyword arguments as "key=value", as
	// output functions have always taken them; the keyword arguments are
	// also in kwargs, as Python values. The arguments are passed as
	// written, as TTP passes them: a string that names a template variable
	// stays that string (traverse("x") with a <vars> x is the key "x").
	args := c.ResolvedArgs(nil)
	// Get function from registry (checks runtime overrides first)
	fn, ok := r.getOutputFunction(funcName)
	if !ok {
		switch funcName {
		case "deepdiff":
			// Python TTP's deepdiff, run by the runtime, which has the
			// inputs and the template variables it reads.
			return r.runDeepdiff(c, result, vars)
		case "validate":
			// Python TTP's validate (Cerberus), which reads the
			// template variables.
			return r.runOutputValidate(c, result, vars)
		case "validate_yangson":
			// Python TTP's validate_yangson (YANG validation with
			// yangson), which reads the output's tag text.
			return r.runValidateYangson(o, c, result)
		case "macro":
			// Python TTP's macro(data, macro_name): one name, as written
			// (the compiler checked the call, #146; TTP doesn't read the
			// name as a template variable, #147).
			return r.runOutputMacro(strings.TrimSpace(compiler.MacroName(c)), result)
		}
		// Other unknown functions are skipped (Python TTP logs an error
		// and skips them; the compiler warned about the name).
		return result, nil
	}
	kwargs := c.KwargValues()
	if kwargs == nil {
		kwargs = make(map[string]interface{})
	}
	if !r.customOutputFunction(funcName) {
		// A built-in output function gets its arguments as TTP's def
		// binds them: every parameter in kwargs, as a Python value (a
		// quoted 'False' is a string), and Python's TypeError for
		// arguments the def doesn't take. A custom function of the
		// name takes whatever it is given, as in TTP.
		bound, checked, err := output.BindArgs(funcName, c.Args, c.Kwargs)
		if err != nil {
			return nil, fmt.Errorf("output function %s failed: Python TTP fails with %q", funcName, err.Error())
		}
		if checked {
			kwargs = bound
		}
		// The results' key order (#414).
		kwargs[output.KeyOrderArg] = r.keyOrder
		if funcName == "is_equal" {
			// TTP's is_equal reads the output object: its tag_load,
			// name and description attribute.
			kwargs["_expected_data"] = o.TagLoad
			if o.Name != "" {
				kwargs["_output_name"] = o.Name
			}
			kwargs["_output_description"] = "None"
			if d, ok := o.Setting("description"); ok {
				kwargs["_output_description"] = d
			}
		}
	}
	processed, err := fn(result, args, kwargs)
	if err != nil {
		return nil, fmt.Errorf("output function %s failed: %w", funcName, err)
	}
	return processed, nil
}

// outputConditionHolds reports whether output o runs: an output with a
// condition= runs only when the template variable it names equals the
// value it gives, as in Python TTP's _outputter_class.run, which compares
// template_obj.vars.get(name, "_undef_") == value. Those vars are the
// template's <vars> and the vars passed in, without the <vars> variables
// whose value names a getter (TTP's get_var_functions moves them out), so
// such a variable is "_undef_". A var passed to Parse is plain text even
// when it names a getter, as with TTP's add_vars.
func (r *Runtime) outputConditionHolds(o *compiler.CompiledOutput, vars map[string]interface{}) (bool, error) {
	name, want, ok, err := o.Condition()
	if err != nil || !ok {
		return err == nil, err
	}
	var got interface{} = "_undef_"
	if key, isStr := name.(string); isStr {
		if v, found := vars[key]; found {
			// A template variable that is a getter is undefined here,
			// as TTP moved it out of the template's vars, unless a
			// value was added after (LateVars) or passed to Parse.
			if _, getter := r.templateGetter(key); !getter {
				got = v
			} else if _, late := r.parseLateVars[key]; late {
				got = v
			}
		}
	}
	return call.Equal(got, want), nil
}

// outputLabel names an output in a returner's error, which names the
// returner itself: `output "name"`, or "output" when it has no name.
func outputLabel(o *compiler.CompiledOutput) string {
	if o.Name != "" {
		return fmt.Sprintf("output %q", o.Name)
	}
	return "output"
}

// outputReturners splits an output's returner attribute on commas, as TTP's
// extract_returner does. Without the attribute (set is false) it is the
// default, "self"; returner="" is TTP's [""], which names no returner, so
// the output returns the results it got, not its formatted text.
// returnerAttrSet reports whether the output has a returner attribute.
func returnerAttrSet(o *compiler.CompiledOutput) bool {
	_, set := o.Setting("returner")
	return set
}

func outputReturners(attr string, set bool) []string {
	if !set {
		return []string{"self"}
	}
	parts := strings.Split(attr, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// printTerminal is TTP's terminal returner: print(value) for a string, and
// print(str(value).replace("\\n", "\n")) for anything else, so the line
// ends with a newline. str(value) is Python's repr of the value; gottp
// prints its Python-style form (output.PythonStrOrdered), with each dict's
// keys in ko's order, TTP's (#414), and the results' int keys
// (dynamic_path_key_to_int, ik; nil for none) written as ints among them
// (#406). The colour attributes are ignored.
func printTerminal(value interface{}, ko *keyorder.Table, ik *IntKeys) {
	switch v := value.(type) {
	case string:
		fmt.Println(v)
	case []byte:
		fmt.Println(string(v))
	default:
		s := output.PythonStrOrdered(v, ko)
		if ik.Len() > 0 {
			s = output.PythonStrIntKeys(v, ko, ik.Lookup)
		}
		fmt.Println(strings.ReplaceAll(s, `\n`, "\n"))
	}
}

// returnerKwargs is kwargs, the output's settings, with the results' key
// order for a built-in returner (output.KeyOrderArg, #414).
func (r *Runtime) returnerKwargs(kwargs map[string]interface{}) map[string]interface{} {
	rk := maps.Clone(kwargs)
	rk[output.KeyOrderArg] = r.keyOrder
	return rk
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
// per_template: the combined result; for a group-specific output, the
// group's results), and its return value replaces them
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
	if fn, ok := r.goMacro(name); ok {
		res, err := macro.RunGoMacro(name, fn, data, nil)
		if err != nil {
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		if m, ok := res.(map[string]interface{}); ok && m == nil {
			return data, nil
		}
		return res, nil
	}

	if err := r.pythonMacroCall(name); err != nil {
		return nil, fmt.Errorf("output macro %s failed: %w", name, err)
	}
	macroLang := r.macroLanguage()
	if macroLang == "starlark" {
		engine, err := r.starlarkMacros()
		if err != nil {
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		dataVal := engine.GoToStarlarkOrdered(data, r.keyOrder)
		res, err := engine.ExecuteMacroStarlarkOn(nil, name, dataVal)
		if err != nil {
			err = r.pythonNotFound(name, err)
			if macroErrorIsNotFound(err) {
				return data, nil
			}
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		if res == starlark.None {
			// The macro may have changed its argument in place.
			res = dataVal
		}
		out, err := engine.StarlarkToGoOrdered(res, r.keyOrder)
		if err != nil {
			return nil, fmt.Errorf("output macro %s failed: %w", name, err)
		}
		return out, nil
	}

	res, arg, err := r.execMacro(macroLang, name, data)
	if err != nil {
		err = r.pythonNotFound(name, err)
		if macroErrorIsNotFound(err) {
			return data, nil
		}
		return nil, fmt.Errorf("output macro %s failed: %w", name, err)
	}
	if res == nil {
		// The macro may have changed its argument in place (#188).
		return arg, nil
	}
	return res, nil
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
func deepCopyValue(v interface{}) interface{} { return match.DeepCopyValue(v) }

// setLookupCallArgs passes lookup() its name and add_field arguments as
// Python reads the call lookup(name=None, template=None, group=None,
// add_field=False): by position or by keyword, add_field with its Python
// type (add_field=False is no add_field). args are the positional
// arguments as strings, a template variable's value for its name.
func setLookupCallArgs(kwargs map[string]interface{}, c *call.Call, args []string) {
	delete(kwargs, "_lookup_name")
	var addField interface{} = false
	if len(args) > 0 {
		kwargs["_lookup_name"] = args[0]
	}
	if len(c.Args) > 3 {
		addField = c.Args[3]
	}
	for _, kw := range c.Kwargs {
		switch kw.Key {
		case "name":
			if s, ok := kw.Value.(string); ok {
				kwargs["_lookup_name"] = s
			}
		case "add_field":
			addField = kw.Value
		}
	}
	kwargs["_lookup_add_field"] = addField
}

// ttpOutputAttributes returns an output's settings as Python TTP's
// _outputter_class keeps them in self.attributes, which it passes to a
// formatter and to each returner as **self.attributes: the defaults
// returner="self", format="raw" and load="python" (load="text" with
// format="jinja2"), the tag's attributes and its body's settings, then
// get_attributes' conversions: returner is a list of names, path a list
// of keys, headers a list (of a string), format_attributes a dict of
// "args" and "kwargs" and condition its list of arguments. settings is
// the output's settings with filename already formatted by strftime.
func ttpOutputAttributes(o *compiler.CompiledOutput, settings map[string]interface{}) (map[string]interface{}, error) {
	attrs := map[string]interface{}{"returner": "self", "format": "raw", "load": "python"}
	for k, v := range settings {
		attrs[k] = deepCopyValue(v)
	}
	if o.Settings != nil {
		if f, _ := o.Settings["format"].(string); f == "jinja2" {
			attrs["load"] = "text"
		}
	}
	splitStrip := func(s, sep string) []interface{} {
		parts := strings.Split(s, sep)
		out := make([]interface{}, len(parts))
		for i, p := range parts {
			out[i] = strings.TrimSpace(p)
		}
		return out
	}
	if s, ok := attrs["returner"].(string); ok {
		attrs["returner"] = splitStrip(s, ",")
	}
	if s, ok := attrs["path"].(string); ok {
		attrs["path"] = splitStrip(s, ".")
	}
	if s, ok := attrs["headers"].(string); ok {
		attrs["headers"] = splitStrip(s, ",")
	}
	if s, ok := attrs["format_attributes"].(string); ok {
		// The compiler read it (an output built by hand is read here).
		c, err := compiler.ReadFormatAttributes(s)
		if err != nil {
			return nil, err
		}
		args, kwargs := append([]interface{}{}, c.Args...), map[string]interface{}{}
		for _, kw := range c.Kwargs {
			kwargs[kw.Key] = kw.Value
		}
		attrs["format_attributes"] = map[string]interface{}{"args": args, "kwargs": kwargs}
	}
	if s, ok := attrs["condition"].(string); ok {
		args := []interface{}{}
		if c, err := call.Parse("condition(" + s + ")"); err == nil {
			args = append(args, c.Args...)
		}
		attrs["condition"] = args
	}
	return attrs, nil
}
