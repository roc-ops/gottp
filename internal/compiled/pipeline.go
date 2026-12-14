package compiled

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"go.starlark.net/starlark"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/cerberus"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/pattern"
)

// A group's records are processed one at a time, when the record assembler
// saves them, in the order of Python TTP 0.10.1's _results_class.processgrp
// (refactor E1, #149):
//
//  1. Defaults: every variable's default() value, the values of set() on a
//     line without other text, and the group's default= attribute, filled
//     in with setdefault. A merge_with_last record gets none (TTP clears its
//     DEFAULTS).
//  2. merge_with_last: the caller rebuilds the record on a copy of the
//     group's last record before running the steps (tree.go).
//  3. One list of group functions in template attribute order. TTP's
//     _group_class turns every attribute that is not an option (name,
//     input, output, method, default) into a function call, so macro=,
//     void=, record=, contains=, itemize=, custom attribute functions and
//     so on all run in that list, and functions=/chain= expand in place.
//     The first function that rejects the record drops it.
//  4. Path formation, done by whoever saves the record (Runtime.formPath,
//     tree.go): the record's path is formed from its own values, and a
//     path that can't be formed drops it.
//
// Parse (parseFlat, parseTree) and ParseStream (parseGroupStream) run the
// same steps. The steps of a group are built once per template, or once per
// parse when the parse's vars or functions change them (pipelineFor).

// stepKind says what a pipeline step runs.
type stepKind uint8

const (
	stepFunc    stepKind = iota // a group function from the registry
	stepMacro                   // macro= or macro(...): run macros by name
	stepVoid                    // void: reject the record
	stepItemize                 // itemize= or itemize(...)
	stepLookup                  // lookup= or lookup(...)
)

// groupStep is one function of a group's function list.
type groupStep struct {
	kind    stepKind
	name    string
	fn      group.Function
	args    []string
	builtin bool // a built-in group function: gets a group.Internal
	custom  bool // a custom attribute function (for its error message)
	// nonDict is set for a gottp built-in function that runs on a group
	// macro's result that is not a dict as TTP's does (nonDictGroupFunc),
	// rather than a function a parse or compile option overrides.
	nonDict bool
	// pyArgs are the arguments as Python values (group.Internal.Args), in the
	// order of the function's signature for a built-in one (bindGroupStep).
	pyArgs []interface{}
	// missing is the TypeError TTP raises calling the built-in function
	// with arguments its signature doesn't take (set="", itemize(path="x"),
	// equal("k", "v", "x"), to_int(foo=1)); the step fails with it when it
	// runs.
	missing error
	// intlist is to_int's intlist=True.
	intlist bool
	// callKwargs are the keyword arguments of a call of a custom function
	// (a parse or compile option's), as Python values; they go in its
	// kwargs over the template variables, as TTP calls
	// func(data, *args, **kwargs) and as custom match functions get them.
	callKwargs map[string]interface{}

	// itemize
	key  string
	path []string // nil: save the value at the group's path

	// macro
	macros []string

	// lookup
	lookup *groupLookup
}

// groupPipeline is a group's per-record processing.
type groupPipeline struct {
	// group is the group the pipeline is built for.
	group *compiler.CompiledGroup
	// defaultOrder is the order of the group's defaults, the order a
	// record's defaults are added in, after its matched values (#376):
	// TTP's group.defaults dict, the variables with a default of their own
	// (the group's default= string, default(), an unconditional set()) in
	// template order, then a default= dict's other keys in its order
	// (#414).
	defaultOrder []string
	// defaults are the values step 1 fills in; nil when there are none.
	defaults map[string]interface{}
	// defaultString is the group's default= attribute when it is a string,
	// and defaultVars the variables it applies to. A group that matched
	// nothing gets a record of them (finishFlat).
	defaultString string
	hasDefaultStr bool
	defaultVars   []string
	steps         []groupStep
	// itemizes is true when a step itemizes without a path, which makes the
	// group's result the list of itemized values.
	itemizes bool
	// macroLang is the template's macro language.
	macroLang string
	// defaultNames holds, for each default whose value is a string, that
	// string: TTP resolves it against the datum's variables when the datum
	// is parsed (update_groups_runs), so resolveRunDefaults can see a
	// getter's result or a count.
	defaultNames map[string]string
	// varDeps are the variable names the build looked up (default=, a
	// chain= naming a variable, default values naming a variable). A parse
	// that passes one of them can't use the template's shared pipeline.
	varDeps []string
}

// PipelineCache holds the group pipelines built from a template's own
// <vars> and compile-time functions, for every parse of the template to
// share. It is safe for concurrent use: a pipeline is read-only once built.
// One cache belongs to one compiled template and one set of compile-time
// functions.
type PipelineCache struct {
	m sync.Map // *compiler.CompiledGroup -> *groupPipeline
	// orders is the template's variables' and lookups' key order (#414).
	orders staticOrders
}

// NewPipelineCache returns an empty PipelineCache.
func NewPipelineCache() *PipelineCache {
	return &PipelineCache{}
}

// pipelineFor returns group's pipeline for this parse. vars are the parse's
// vars (template <vars> overridden by the passed ones), which a chain=
// naming a variable and default= resolve against.
//
// A parse without group functions in ParseOptions.Functions (macro
// overrides are looked up when the macros run) whose passed vars name none
// of the variables the pipeline depends on uses the pipeline built once for the
// template (r.shared, a PipelineCache); any other parse builds its own on
// first use.
func (r *Runtime) pipelineFor(group *compiler.CompiledGroup, vars map[string]interface{}) *groupPipeline {
	if pl, ok := r.pipelines[group]; ok {
		return pl
	}
	if pl := r.sharedPipeline(group); pl != nil {
		return pl
	}
	pl := r.buildPipeline(group, vars)
	if r.pipelines == nil {
		r.pipelines = make(map[*compiler.CompiledGroup]*groupPipeline)
	}
	r.pipelines[group] = pl
	return pl
}

// sharedPipeline returns the pipeline built once for the template's vars
// (r.shared) that group uses in this parse, or nil when the parse builds
// group's own from its vars (pipelineFor): with group functions of the
// parse's own, or passed vars naming one the pipeline depends on.
func (r *Runtime) sharedPipeline(group *compiler.CompiledGroup) *groupPipeline {
	if r.shared == nil || r.runtimeFunctions != nil && len(r.runtimeFunctions.Group) > 0 {
		return nil
	}
	var pl *groupPipeline
	if v, ok := r.shared.m.Load(group); ok {
		pl = v.(*groupPipeline)
	} else {
		built := r.buildPipeline(group, r.compiled.Vars)
		v, _ := r.shared.m.LoadOrStore(group, built)
		pl = v.(*groupPipeline)
	}
	if r.parseVarsOverride(pl.varDeps) {
		return nil
	}
	return pl
}

// parseVarsOverride reports whether the parse passed (as Parse's vars or
// ParseOptions.Vars) any of names.
func (r *Runtime) parseVarsOverride(names []string) bool {
	for _, name := range names {
		if _, ok := r.parseVars[name]; ok {
			return true
		}
		if _, ok := r.parseOptVars[name]; ok {
			return true
		}
		if _, ok := r.parseLateVars[name]; ok {
			return true
		}
	}
	return false
}

func (r *Runtime) buildPipeline(g *compiler.CompiledGroup, vars map[string]interface{}) *groupPipeline {
	pl := &groupPipeline{macroLang: r.macroLanguage(), group: g}
	r.buildDefaults(pl, g, vars)

	custom := r.customAttrGroupFunctions(g)
	// addFunc adds a group function given as the attribute name=value.
	addFunc := func(name, value string) {
		builtin := isBuiltinAttrGroupFunc(name)
		if !builtin && !slices.Contains(custom, name) {
			if compiler.UnknownGroupAttr(name) {
				// No group function has the name: TTP's parse fails
				// with KeyError when the group saves a record (#298).
				pl.steps = append(pl.steps, groupStep{kind: stepFunc, name: name, missing: compiler.UnknownGroupAttrError(name)})
			}
			return
		}
		// An empty attribute is a call without arguments, as in TTP:
		// contains="" drops every record, set="" raises TypeError (#194).
		fn, ok := r.getGroupFunc(name)
		if !ok {
			return
		}
		// TTP reads the attribute as the call name(value).
		c, err := call.Parse(name + "(" + value + ")")
		if err != nil {
			// The compiler rejects this for a built-in function; a
			// custom one is skipped.
			return
		}
		step := groupStep{
			kind:    stepFunc,
			name:    name,
			fn:      fn,
			builtin: slices.Contains(builtinAttrGroupFunctions, name),
			custom:  !builtin,
			nonDict: r.portsNonDict(name),
		}
		r.bindGroupStep(&step, c)
		pl.steps = append(pl.steps, step)
	}
	addAttr := func(name string) {
		value, ok := g.Attributes[name]
		if !ok {
			return
		}
		switch name {
		case "chain", "functions":
			// chain wins when both are set, as before.
			if name == "functions" && g.Chain != "" {
				return
			}
			pl.addChain(r, value, vars)
		case "macro":
			if c, err := call.Parse("macro(" + value + ")"); err == nil {
				pl.addMacro(r, splitMacroNames(c.Strs))
			}
		case "void":
			if isVoidGroup(g) {
				pl.steps = append(pl.steps, groupStep{kind: stepVoid, name: "void"})
			}
		case "itemize":
			if c, err := call.Parse("itemize(" + value + ")"); err == nil {
				pl.addItemize(c)
			}
		case "lookup":
			if r.groupFuncOverridden("lookup") {
				addFunc(name, value)
				return
			}
			if c, err := call.Parse("lookup(" + value + ")"); err == nil {
				pl.addLookup(c)
			}
		default:
			addFunc(name, value)
		}
	}

	if g.AttrOrder != nil {
		for _, name := range g.AttrOrder {
			addAttr(name)
		}
	} else {
		// A group without attribute order (built by hand, or loaded from an
		// old serialized template) keeps the order gottp used before: the
		// built-in attribute functions in builtinAttrGroupFunctions order,
		// the custom ones sorted, then chain/functions, the macro and void.
		for _, name := range builtinAttrGroupFunctions {
			addAttr(name)
		}
		for _, name := range custom {
			addAttr(name)
		}
		if g.Chain != "" {
			addAttr("chain")
		} else {
			addAttr("functions")
		}
		addAttr("macro")
		addAttr("void")
	}
	return pl
}

// buildDefaults collects TTP's group defaults (group.defaults): the group's
// default= string for every variable, overridden by default() values and
// unconditional set() values, and a default= dict over all of them.
func (r *Runtime) buildDefaults(pl *groupPipeline, g *compiler.CompiledGroup, vars map[string]interface{}) {
	defaults := make(map[string]interface{})
	var dict map[string]interface{}
	if attr, ok := g.Attributes["default"]; ok && attr != "" {
		pl.varDeps = append(pl.varDeps, attr)
		var value interface{} = attr
		if v, ok := vars[attr]; ok {
			value = v
		} else if v, ok := r.compiled.Vars[attr]; ok {
			value = v
		}
		switch v := value.(type) {
		case map[string]interface{}:
			dict = v
		case string:
			pl.defaultString = v
			pl.hasDefaultStr = true
			seen := make(map[string]bool)
			for _, cp := range g.Patterns {
				for _, name := range cp.VariableOrder {
					if pattern.IsIndicatorVar(name) || seen[name] {
						continue
					}
					seen[name] = true
					pl.defaultVars = append(pl.defaultVars, name)
					defaults[name] = v
				}
				// Variables missing from VariableOrder (hand-built patterns).
				for name := range cp.Variables {
					if pattern.IsIndicatorVar(name) || seen[name] {
						continue
					}
					seen[name] = true
					pl.defaultVars = append(pl.defaultVars, name)
					defaults[name] = v
				}
			}
		}
	}
	for k, v := range defaultsRecord(g) {
		defaults[k] = v
	}
	for k, v := range g.Defaults {
		defaults[k] = v
	}
	// TTP's group.defaults gets a variable's default where the template
	// defines it: at the variable's first occurrence with the group's
	// default= string, else at the first one with default() or an
	// unconditional set(). A default= dict's keys go in after the group's
	// own text, before the lines after a child group (tail lines): TTP's
	// get_regexes updates group.defaults with the dict at the end of each
	// call, the first for the group's text, the others for the tails.
	var dictOrder []string
	if len(dict) > 0 {
		dictOrder = r.keyOrder.Keys(dict)
		if r.keyOrder == nil {
			dictOrder = r.shared.staticKeyOrder(r.compiled).Keys(dict)
		}
	}
	dictAdded := false
	addDict := func() {
		if !dictAdded {
			dictAdded = true
			pl.defaultOrder = appendMissing(pl.defaultOrder, dictOrder)
		}
	}
	for _, cp := range g.Patterns {
		if cp.Tail {
			addDict()
		}
		for _, name := range cp.VariableOrder {
			if _, ok := defaults[name]; !ok || slices.Contains(pl.defaultOrder, name) || pattern.IsIndicatorVar(name) {
				continue
			}
			defines := pl.hasDefaultStr
			if v := cp.Variables[name]; v != nil && !defines {
				for _, c := range v.Calls().All {
					if c.Name == "default" || (c.Name == "set" && cp.UnconditionalSet) {
						defines = true
						break
					}
				}
			}
			if defines {
				pl.defaultOrder = append(pl.defaultOrder, name)
			}
		}
	}
	addDict()
	{
		// Defaults of variables outside VariableOrder (hand-built
		// patterns), sorted.
		var rest []string
		for k := range defaults {
			if !slices.Contains(pl.defaultOrder, k) {
				rest = append(rest, k)
			}
		}
		slices.Sort(rest)
		pl.defaultOrder = append(pl.defaultOrder, rest...)
	}
	for k, v := range dict {
		defaults[k] = v
	}
	for k, v := range defaults {
		if s, ok := v.(string); ok {
			pl.varDeps = append(pl.varDeps, s)
			if pl.defaultNames == nil {
				pl.defaultNames = make(map[string]string)
			}
			pl.defaultNames[k] = s
		}
		defaults[k] = r.resolveDefault(v, vars)
	}
	if len(defaults) > 0 {
		pl.defaults = defaults
	}
}

// resolveDefault is TTP's update_groups_runs (ttp.py:2616) for one default
// value, as the pipeline is built: a value equal to the name of a template
// variable (or a variable passed to the parse, which overrides it) becomes
// that variable's value. The records the defaults fill and the _defaults
// that contains/exclude compare against both get the resolved value.
// resolveRunDefaults resolves them again for each datum.
func (r *Runtime) resolveDefault(v interface{}, vars map[string]interface{}) interface{} {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if rv, ok := vars[s]; ok {
		return rv
	}
	if rv, ok := r.compiled.Vars[s]; ok {
		return rv
	}
	return v
}

// resolveRunDefaults returns pl's defaults resolved for the datum being
// parsed, as TTP's update_groups_runs resolves them: a default whose value
// names a recorded variable (TTP's global_vars, which count's globvar adds
// to as well) takes its value, and then one that names a variable of the
// datum (dv: a getter's result, a count) takes that. The recorded variables
// are those every group of the datum's matches left (r.runDefaultVars), so a
// group function's record() is seen only by later datums. It returns
// pl.defaults itself when that changes nothing, which is the usual case.
func (r *Runtime) resolveRunDefaults(pl *groupPipeline, dv map[string]interface{}) map[string]interface{} {
	var out map[string]interface{}
	recorded := r.runDefaultVars
	if recorded == nil {
		recorded = r.recordedVars
	}
	if r.runDefaultDatumVars != nil {
		dv = r.runDefaultDatumVars
	}
	for k, name := range pl.defaultNames {
		var v interface{} = name
		if gv, ok := recorded[name]; ok {
			v = gv
		}
		if s, ok := v.(string); ok {
			if dvv, ok := dv[s]; ok {
				v = dvv
			}
		}
		if sameScalar(v, pl.defaults[k]) {
			continue
		}
		if out == nil {
			out = make(map[string]interface{}, len(pl.defaults))
			for dk, dvv := range pl.defaults {
				out[dk] = dvv
			}
		}
		out[k] = v
	}
	if out == nil {
		return pl.defaults
	}
	return out
}

// sameScalar reports whether a and b are the same value of a comparable
// type; values of a type that isn't comparable (a dict, a list) count as
// the same when their types are, since only a getter or a count (a string
// or a number) changes a default.
func sameScalar(a, b interface{}) bool {
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if ta != nil && !ta.Comparable() {
		return true
	}
	return a == b
}

// groupArgs returns a group function call's arguments in the form a group
// function a parse or compile option overrides takes them: the positional
// arguments as strings, then each keyword argument as "key=value". expand
// always gets a non-nil list.
func groupArgs(c *call.Call) []string {
	args := c.ResolvedArgs(nil)
	if args == nil && c.Name == "expand" {
		return []string{}
	}
	return args
}

// groupFuncSig is a built-in group function's Python name (for its
// TypeError messages) and signature after data (ttp/group/*.py).
type groupFuncSig struct {
	py  string
	sig call.Signature
}

var (
	varArgs  = call.Signature{VarArgs: true}
	keyValue = call.Signature{Params: []string{"key", "value"}}
)

// groupSignatures are TTP's built-in group functions whose arguments
// bindGroupStep binds as Python's call does (#261).
var groupSignatures = map[string]groupFuncSig{
	"contains":     {"contains", varArgs},
	"containsall":  {"containsall", varArgs},
	"exclude":      {"exclude", varArgs},
	"excludeall":   {"excludeall", varArgs},
	"del":          {"delete_func", varArgs},
	"delete":       {"delete_func", varArgs},
	"equal":        {"equal", keyValue},
	"contains_val": {"contains_val", keyValue},
	"exclude_val":  {"exclude_val", keyValue},
	"set":          {"set_func", call.Signature{Params: []string{"source", "target", "default"}, Defaults: []interface{}{"_use_source_", "_no_default_value_"}}},
	"record":       {"record", call.Signature{Params: []string{"source", "target"}, Defaults: []interface{}{"_use_source_"}}},
	"sformat":      {"sformat", call.Signature{Params: []string{"string", "add_field"}}},
	"items2dict":   {"items2dict", call.Signature{Params: []string{"key_name", "value_name"}}},
	"to_ip":        {"to_ip", call.Signature{Params: []string{"ip_key", "mask_key"}}},
	"to_int":       {"to_int", call.Signature{VarArgs: true, KwOnly: []string{"intlist"}, KwOnlyDefaults: []interface{}{false}}},
	"expand":       {"expand", call.Signature{}},
	"validate":     {"validate", cerberus.GroupValidateSignature},
	"cerberus":     {"cerberus_validate", cerberus.GroupCerberusSignature},
	"itemize":      {"itemize", call.Signature{Params: []string{"key", "path"}, Defaults: []interface{}{""}}},
	// lookup is a stepLookup (addLookup), not a stepFunc, unless a parse
	// or compile option overrides it; newGroupLookup binds with this.
	"lookup": {"lookup", call.Signature{Params: compiler.GroupLookupParams, Defaults: []interface{}{nil, nil, nil, false, true, false}}},
}

// bindGroupStep sets step's arguments from the call c. A built-in function
// that no parse or compile option overrides gets them bound to its Python
// signature (groupSignatures): args holds each parameter's value as a
// string in the signature's order, the defaults filled in, followed by
// the *args, and pyArgs the same values as Python values; to_int's
// keyword-only intlist goes in kwInt. A call Python's binding rejects
// sets step.missing to its TypeError, which the step fails with when it
// runs, as TTP's call raises then. Any other function gets groupArgs.
func (r *Runtime) bindGroupStep(step *groupStep, c *call.Call) {
	if r.groupFuncOverridden(c.Name) {
		// A custom function takes the positional arguments as args and
		// the keyword ones in kwargs (#349).
		step.args = append([]string{}, c.Strs...)
		step.callKwargs = c.KwargValues()
		if c.Name == "equal" || c.Name == "exclude_val" {
			step.pyArgs = c.Args
		}
		return
	}
	fs, ok := groupSignatures[c.Name]
	if !ok {
		step.args = groupArgs(c)
		if c.Name == "equal" || c.Name == "exclude_val" {
			step.pyArgs = c.Args
		}
		return
	}
	bound, extra, err := fs.sig.Bind(fs.py, c.Args, c.Kwargs)
	if err != nil {
		step.missing = fmt.Errorf("TypeError: %w", err)
		return
	}
	vals := make([]interface{}, 0, len(fs.sig.Params)+len(extra))
	for _, p := range fs.sig.Params {
		vals = append(vals, bound[p])
	}
	vals = append(vals, extra...)
	args := make([]string, len(vals))
	for i, v := range vals {
		args[i] = call.Str(v)
	}
	step.args, step.pyArgs = args, vals
	// TTP's _ttp_["vars"].get(value, value) and set's "source in
	// _ttp_["vars"]" and data.update({target: ...}) hash the argument, so
	// a list or dict raises TypeError when a record reaches the function.
	for _, p := range unhashableParams[c.Name] {
		if t := unhashableArg(c, fs.sig, p); t != "" {
			step.missing = fmt.Errorf("TypeError: unhashable type: '%s'", t)
			break
		}
	}
	if c.Name == "to_int" {
		// intlist is True: only the bool, as TTP's "intlist is True".
		b, _ := bound["intlist"].(bool)
		step.intlist = b
	}
}

// unhashableParams are the parameters of the built-in group functions
// that TTP's code uses as a dict key or looks up in a dict.
var unhashableParams = map[string][]string{
	"equal":        {"value"},
	"contains_val": {"value"},
	"exclude_val":  {"value"},
	"set":          {"source", "target"},
	"validate":     {"schema"},
	"cerberus":     {"schema"},
}

// unhashableArg returns Python's type name of c's argument for the
// parameter p of sig when it is a list or a dict, which Python can't hash;
// "" otherwise. A tuple, which is hashable, is a []interface{} too: a
// positional one is told apart (call.IsTuple), a keyword one is taken as
// a list.
func unhashableArg(c *call.Call, sig call.Signature, p string) string {
	var v interface{}
	tuple := false
	if i := slices.Index(sig.Params, p); i >= 0 && i < len(c.Args) {
		v, tuple = c.Args[i], c.IsTuple(i)
	} else if kv, ok := c.Kwarg(p); ok {
		v = kv
	}
	switch v.(type) {
	case map[string]interface{}:
		return "dict"
	case []interface{}:
		if !tuple {
			return "list"
		}
	}
	return ""
}

// addChain expands a chain=/functions= attribute in place: the attribute
// names a variable holding a "|"-separated string or a list of them, or is
// itself the "|"-separated chain (TTP's extract_chain).
func (pl *groupPipeline) addChain(r *Runtime, chain string, vars map[string]interface{}) {
	items := []string{chain}
	pl.varDeps = append(pl.varDeps, chain)
	if v, ok := vars[chain]; ok {
		switch val := v.(type) {
		case string:
			items = []string{val}
		case []interface{}:
			items = items[:0]
			for _, item := range val {
				if s, ok := item.(string); ok {
					items = append(items, s)
				}
			}
		}
	}
	for _, item := range items {
		for _, part := range call.Split(item) {
			c, err := call.Parse(part)
			if err != nil {
				// The compiler rejects this for the template's own vars; a
				// chain from a parse's vars skips it.
				continue
			}
			switch c.Name {
			case "macro":
				pl.addMacro(r, splitMacroNames(c.Strs))
			case "void":
				pl.steps = append(pl.steps, groupStep{kind: stepVoid, name: "void"})
			case "itemize":
				pl.addItemize(c)
			case "lookup":
				if !r.groupFuncOverridden("lookup") {
					pl.addLookup(c)
					continue
				}
				fallthrough
			default:
				fn, ok := r.getGroupFunc(c.Name)
				if !ok {
					// Not a group function: skipped, as TTP does (the
					// compiler warned about the name).
					continue
				}
				step := groupStep{
					kind:    stepFunc,
					name:    c.Name,
					fn:      fn,
					builtin: slices.Contains(builtinAttrGroupFunctions, c.Name),
					nonDict: r.portsNonDict(c.Name),
				}
				r.bindGroupStep(&step, c)
				pl.steps = append(pl.steps, step)
			}
		}
	}
}

// portsNonDict reports whether the group function name is gottp's built-in
// one, not overridden by a parse or compile option, and nonDictGroupFunc
// ports what TTP's does with a value that is not a dict.
func (r *Runtime) portsNonDict(name string) bool {
	return nonDictFuncs[name] && !r.groupFuncOverridden(name)
}

// groupFuncOverridden reports whether a parse or compile option overrides
// the group function name.
func (r *Runtime) groupFuncOverridden(name string) bool {
	if r.runtimeFunctions != nil {
		if _, ok := r.runtimeFunctions.Group[name]; ok {
			return true
		}
	}
	if r.compileFunctions != nil {
		if _, ok := r.compileFunctions.Group[name]; ok {
			return true
		}
	}
	return false
}

// splitMacroNames splits macro arguments into names: TTP's macro() takes
// several arguments, each of them comma-separated names.
func splitMacroNames(args []string) []string {
	var names []string
	for _, arg := range args {
		for _, name := range strings.Split(arg, ",") {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

func (pl *groupPipeline) addMacro(r *Runtime, names []string) {
	if len(names) == 0 {
		return
	}
	pl.steps = append(pl.steps, groupStep{kind: stepMacro, name: "macro", macros: names})
}

// addLookup adds lookup(key, name=None, ...), TTP's group function (see
// groupLookup). A call Python can't bind fails when it runs on a record.
func (pl *groupPipeline) addLookup(c *call.Call) {
	lk, err := newGroupLookup(c)
	pl.steps = append(pl.steps, groupStep{kind: stepLookup, name: "lookup", lookup: lk, missing: err})
}

// addItemize adds itemize(key, path="").
func (pl *groupPipeline) addItemize(c *call.Call) {
	step := groupStep{kind: stepItemize, name: "itemize"}
	fs := groupSignatures["itemize"]
	bound, _, err := fs.sig.Bind(fs.py, c.Args, c.Kwargs)
	var path string
	if err != nil {
		step.missing = fmt.Errorf("TypeError: %w", err)
	} else {
		step.key, path = call.Str(bound["key"]), call.Str(bound["path"])
	}
	if path != "" {
		for _, seg := range strings.Split(path, ".") {
			step.path = append(step.path, strings.TrimSpace(seg))
		}
	} else {
		pl.itemizes = true
	}
	pl.steps = append(pl.steps, step)
}

// groupKwargs builds the keyword arguments of one group function call:
// template vars (but a variable getter's, which only the datum's vars
// hold), then the datum's vars, each overriding the one before, as
// TTP's group functions read _ttp_["vars"] (equal, contains_val,
// exclude_val, validate). Built-in functions get gottp's own arguments as
// a *group.Internal under group.InternalKey, which no template variable's
// name collides with: the parse-wide recorded vars (TTP's global_vars),
// which set and sformat read under the datum's vars and record() saves
// into, the datum's vars (record() saves into those too), the record's
// defaults (which contains and exclude compare against) and step's bound
// arguments. Custom functions get the recorded vars under the datum's vars
// and no Internal, so user code can't change gottp's state.
func (r *Runtime) groupKwargs(vars map[string]interface{}, builtin bool, defaults map[string]interface{}, step *groupStep) map[string]interface{} {
	n := len(r.compiled.Vars) + len(vars) + 1
	if !builtin {
		n += len(r.recordedVars)
	}
	kwargs := make(map[string]interface{}, n)
	// A custom function gets its own copy of each list or dict value: the
	// compiled template's variables are shared by concurrent parses, and
	// the others by the records after this one (#349).
	own := func(v interface{}) interface{} {
		if builtin {
			return v
		}
		return deepCopyValue(v)
	}
	for k, v := range r.compiled.Vars {
		if name, isStr := v.(string); isStr && vars != nil && r.isVarGetter(name) && !r.parseVarsOverride([]string{k}) {
			// A getter's result is in the datum's vars, or, when it
			// found nothing, the variable is undefined (datumVars), as
			// in TTP's _ttp_["vars"]: not the getter's name.
			continue
		}
		kwargs[k] = own(v)
	}
	if !builtin {
		for k, v := range r.recordedVars {
			kwargs[k] = own(v)
		}
	}
	for k, v := range vars {
		kwargs[k] = own(v)
	}
	if builtin {
		in := &group.Internal{RecordedVars: r.recordedVars, DatumVars: vars, Defaults: defaults, CerberusSchema: r.cerberusSchema, KeyOrder: r.keyOrder}
		if step != nil && step.pyArgs != nil {
			in.Args = step.pyArgs
			if step.name == "to_int" {
				in.Intlist, in.HasIntlist = step.intlist, true
			}
		}
		kwargs[group.InternalKey] = in
	}
	return kwargs
}

// itemizeCtx is where itemize with a path saves its values: root is the
// input's results map (TTP's self.results) and dyn the dynamic-path cache.
type itemizeCtx struct {
	root map[string]interface{}
	dyn  map[string]interface{}
	// keepRec asks runPipeline to keep in rec, after itemize without a
	// path, a copy of the record the itemized value came from, for YANG
	// validation; rec is nil otherwise.
	keepRec bool
	rec     map[string]interface{}
}

// runPipeline runs pl's steps 1 and 3 on one record. It returns the record
// (or, after itemize without a path, the itemized value) and whether it is
// kept; itemized reports that the value is an itemized value, which the
// caller saves as an item of a list at the group's path.
//
// order is rec's keys in the order TTP's record has them (asmRecord.order,
// #376, #414), which the parse records (setRecordOrder); nil for none.
func (r *Runtime) runPipeline(pl *groupPipeline, rec map[string]interface{}, vars map[string]interface{}, mergeWithLast bool, ic *itemizeCtx, order []string) (value interface{}, keep, itemized bool, err error) {
	value, keep, itemized, err = r.runPipelineSteps(pl, rec, vars, mergeWithLast, ic, order)
	if err == nil && keep && r.sharedCycle && macro.HoldsItself(value) {
		// A dict a macro made hold itself (noteSharedCycle) reaches a
		// result.
		return nil, false, false, fmt.Errorf("group %s: a record holds a dict a macro made hold itself: %w", pl.group.Name, macro.ErrCyclicResult)
	}
	return value, keep, itemized, err
}

func (r *Runtime) runPipelineSteps(pl *groupPipeline, rec map[string]interface{}, vars map[string]interface{}, mergeWithLast bool, ic *itemizeCtx, order []string) (value interface{}, keep, itemized bool, err error) {
	if ic != nil {
		ic.rec = nil
	}
	if err := r.parseErr(); err != nil {
		return nil, false, false, err
	}
	if rec == nil {
		rec = make(map[string]interface{})
	}
	r.setRecordOrder(rec, order, pl)
	defaults := pl.defaults
	if pl.defaultNames != nil {
		defaults = r.resolveRunDefaults(pl, vars)
	}
	if mergeWithLast {
		defaults = nil
	}
	for k, v := range defaults {
		if _, ok := rec[k]; !ok {
			// A dict or list default is a template variable's value,
			// which every parse shares: the record gets a copy.
			var raw interface{} = v
			if name, ok := pl.defaultNames[k]; ok {
				raw = name
			}
			rec[k] = r.shareDefault(pl.group, v, raw)
		}
	}
	if len(pl.steps) == 0 {
		return rec, true, false, nil
	}

	value = rec
	// The record's keys that set wrote from a Python value that isn't a
	// string (#322).
	var pyKeys map[string]interface{}
	for i := range pl.steps {
		step := &pl.steps[i]
		data, isMap := value.(map[string]interface{})
		if !isMap && !itemized && step.kind != stepVoid && step.kind != stepMacro {
			// A group macro's result that is not a dict (#97): TTP passes it
			// as it is to the functions after the macro.
			keep, err := r.runNonDictStep(step, value, vars, defaults, ic)
			if err != nil {
				return nil, false, false, err
			}
			if !keep {
				return nil, false, false, nil
			}
			continue
		}
		if !isMap {
			// After itemize without a path the record is the itemized value;
			// the functions after it can only reject it.
			data = map[string]interface{}{}
		}
		var out map[string]interface{}
		ok := true
		switch step.kind {
		case stepVoid:
			ok = false
		case stepFunc:
			if step.missing != nil {
				return nil, false, false, fmt.Errorf("group function %s failed: %w", step.name, step.missing)
			}
			kwargs := r.groupKwargs(vars, step.builtin, defaults, step)
			for k, v := range step.callKwargs {
				// step is cached and shared by concurrent parses: each
				// call gets its own copy of a list or dict argument
				// (#349).
				kwargs[k] = deepCopyValue(v)
			}
			args := step.args
			if !step.builtin {
				args = append([]string{}, args...)
			}
			in, _ := kwargs[group.InternalKey].(*group.Internal)
			if in != nil {
				in.PyKeys = pyKeys
			}
			out, ok, err = step.fn(data, args, kwargs)
			if in != nil {
				pyKeys = in.PyKeys
			}
			if err != nil {
				if step.custom {
					return nil, false, false, fmt.Errorf("custom group function %s failed: %w", step.name, err)
				}
				return nil, false, false, fmt.Errorf("group function %s failed: %w", step.name, err)
			}
		case stepMacro:
			// A macro gets the value itself, which may not be a map: a
			// macro's result is the next macro's data, whatever its type.
			var v interface{}
			v, ok, err = r.runMacros(pl, step.macros, value, order)
			if err != nil {
				return nil, false, false, err
			}
			if ok {
				value = v
				continue
			}
		case stepLookup:
			if step.missing != nil {
				return nil, false, false, fmt.Errorf("group function lookup failed: %w", step.missing)
			}
			out, err = step.lookup.run(r, data)
			if err != nil {
				return nil, false, false, fmt.Errorf("group function lookup failed: %w", err)
			}
		case stepItemize:
			if step.missing != nil {
				return nil, false, false, fmt.Errorf("group function itemize failed: %w", step.missing)
			}
			v, found := data[step.key]
			if !found || step.key == "" {
				ok = false
				break
			}
			if !isMap {
				break
			}
			if ic != nil {
				for k, dv := range data {
					ic.dyn[k] = dv
				}
			}
			if step.path == nil {
				if ic != nil && ic.keepRec && !itemized {
					ic.rec = copyRecord(data)
				}
				delete(data, step.key)
				value = v
				itemized = true
				continue
			}
			if ic == nil {
				return nil, false, false, fmt.Errorf("itemize with a path is not supported here")
			}
			if err := r.itemizeToPath(ic, step.path, data, v, vars); err != nil {
				return nil, false, false, err
			}
			out = data
		}
		if !ok {
			return nil, false, false, nil
		}
		if isMap && step.kind != stepItemize {
			if out == nil {
				out = map[string]interface{}{}
			}
			// The keys a function adds go after the record's, sorted
			// (#414).
			r.keyOrder.Carry(out, data)
			value = out
		}
	}
	// A macro's result that is not a dict is saved as it is, as TTP saves
	// it (saveCurElementsAt).
	return value, true, itemized, nil
}

// runNonDictStep runs one step on value, a group macro's result that is not
// a dict (#97), as TTP runs it: it reports whether the value is kept, or
// fails with the Python exception TTP raises. gottp's own group functions
// take a dict, so a custom function or one an option overrides fails.
func (r *Runtime) runNonDictStep(step *groupStep, value interface{}, vars, defaults map[string]interface{}, ic *itemizeCtx) (bool, error) {
	if step.missing != nil && (step.kind == stepItemize || step.kind == stepFunc || step.kind == stepLookup) {
		return false, fmt.Errorf("group function %s failed: %w", step.name, step.missing)
	}
	switch step.kind {
	case stepLookup:
		return false, fmt.Errorf("group function lookup failed: a group macro returned a value of type %s, and gottp passes only a dict to this function", pyTypeName(value))
	case stepItemize:
		if step.key == "" {
			return false, nil
		}
		var dyn map[string]interface{}
		if ic != nil {
			dyn = ic.dyn
		}
		keep, err := nonDictItemize(value, step.key, step.path != nil, dyn)
		if err != nil {
			return false, fmt.Errorf("group function itemize failed: %w", err)
		}
		return keep, nil
	case stepFunc:
		if !step.nonDict {
			kind := "group function"
			if step.custom {
				kind = "custom group function"
			}
			return false, fmt.Errorf("%s %s failed: a group macro returned a value of type %s, and gottp passes only a dict to this function", kind, step.name, pyTypeName(value))
		}
		kwargs := r.groupKwargs(vars, false, nil, nil)
		keep, err := nonDictGroupFunc(step.name, value, step.args, step.pyArgs, kwargs, defaults, r.cerberusSchema)
		if err != nil {
			return false, fmt.Errorf("group function %s failed: %w", step.name, err)
		}
		return keep, nil
	}
	return true, nil
}

// itemizeToPath saves an itemized value at path in the input's results, as
// TTP's itemize does with a path: the path's last segment ends in a single
// "*", and its {{ variables }} are formed as any record's path is
// (Runtime.formPath: the record's values, removed from the record, else the
// dynamic-path cache's, the recorded vars' or the parse's vars'). A path
// that can't be formed saves nothing.
func (r *Runtime) itemizeToPath(ic *itemizeCtx, path []string, rec map[string]interface{}, value interface{}, vars map[string]interface{}) error {
	if ic.root == nil || len(path) == 0 {
		return nil
	}
	segs := append([]string(nil), path...)
	segs[len(segs)-1] = strings.TrimRight(segs[len(segs)-1], "*") + "*"
	parts, ok := r.formPath(segs, rec, vars)
	if !ok {
		return nil
	}
	_, err := saveCurElements(ic.root, parts, value, r.intKeys, r.keyOrder)
	return err
}

// runMacros runs the named macros on one record, as TTP's group macro()
// (ttp/group/macro.py) does: a name not in the macro registry is skipped,
// False drops the record, True or None (or anything equal to True, such as
// 1) keeps the data as it is, in-place changes included, and any other
// value replaces the data the next macro gets. Names are looked up in the
// macro registry directly, never resolved as variables (#147).
//
// Starlark macros share one Starlark copy of the data, converted back to Go
// only after the last of them or before a Go macro, so a macro that changes
// its argument in place and returns None keeps the change (#97). A Go macro
// gets the Go map; it may change it in place and return nil to keep it.
//
// order is the record's keys in TTP's order (runPipeline): a Starlark
// macro's data dict has them in that order, then any others, sorted.
func (r *Runtime) runMacros(pl *groupPipeline, names []string, value interface{}, order []string) (interface{}, bool, error) {
	useStarlark := pl.macroLang == "starlark"
	var engine *macro.StarlarkModule
	// sv holds the data as Starlark while Starlark macros run; nil when the
	// data is the Go value in value.
	var sv starlark.Value
	var thread *starlark.Thread // shared by this record's Starlark macros
	// conv converted value to sv, keeping identity, so a dict the record
	// shares with others is one dict to the macros, and their edits of it
	// are written back to the Go map every record holds (#383).
	var conv *macro.Converter
	// toGo turns sv back into Go. Between Starlark macros a tuple stays a
	// real tuple, as in TTP; in Go it is a list, as in TTP's JSON results,
	// and is saved like one (#146).
	toGo := func(name string) error {
		v, err := conv.ToGo(sv)
		if err == nil {
			err = conv.Flush()
		}
		if err != nil {
			return fmt.Errorf("group macro %s failed: %w", name, err)
		}
		if conv.Cyclic() {
			if err := r.noteSharedCycle(name); err != nil {
				return err
			}
		}
		value = v
		r.recordDictOrders(sv, value)
		sv, conv = nil, nil
		return nil
	}
	last := ""
	for _, name := range names {
		if fn, ok := r.goMacro(name); ok {
			if sv != nil {
				if err := toGo(last); err != nil {
					return nil, false, err
				}
			}
			res, err := macro.RunGoMacro(name, fn, value, nil)
			if err != nil {
				return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
			}
			switch v := res.(type) {
			case bool:
				if !v {
					return nil, false, nil
				}
			case map[string]interface{}:
				if v != nil {
					if in, ok := value.(map[string]interface{}); ok {
						r.keyOrder.Carry(v, in)
					}
					value = v
				}
			}
			continue
		}
		if err := r.pythonMacroCall(name); err != nil {
			return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
		}
		if useStarlark {
			if engine == nil {
				m, err := r.starlarkMacros()
				if err != nil {
					return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
				}
				engine = m
			}
			arg, argConv := sv, conv
			if arg == nil {
				argConv = macro.NewSharingConverter()
				if r.keyOrder != nil {
					// Every dict's keys in TTP's order (#376, #410, #414);
					// the dicts the macros return get theirs recorded.
					argConv.SetKeyOrder(r.keyOrder)
					arg = argConv.ToStarlark(value)
				} else {
					// The record's keys in TTP's order: its matched
					// values, then its defaults; any others come after,
					// sorted.
					arg = argConv.ToStarlarkOrdered(value, order, pl.defaultOrder)
				}
			}
			if thread == nil {
				thread = &starlark.Thread{Name: "macro"}
			}
			res, err := engine.ExecuteMacroStarlarkOn(thread, name, arg)
			if err != nil {
				err = r.pythonNotFound(name, err)
				if !macroErrorIsNotFound(err) {
					return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
				}
				// Not found: skipped, as in TTP. sv stays as it was, so a
				// record no macro ran on is returned as it came.
				continue
			}
			if b, ok := res.(starlark.Bool); ok && !bool(b) {
				// Dropped; what the macros changed in a shared dict stays
				// changed, as in TTP.
				if err := argConv.Flush(); err != nil {
					return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
				}
				if argConv.Cyclic() {
					if err := r.noteSharedCycle(name); err != nil {
						return nil, false, err
					}
				}
				return nil, false, nil
			}
			sv, conv, last = arg, argConv, name
			if !starlarkKeepsData(res) {
				sv = res
			}
			continue
		}
		res, arg, err := r.execMacro(pl.macroLang, name, value)
		if err != nil {
			err = r.pythonNotFound(name, err)
			if !macroErrorIsNotFound(err) {
				return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
			}
			continue // not found: skipped, as in TTP
		}
		if b, ok := res.(bool); ok && !b {
			return nil, false, nil
		}
		if macroKeepsData(res) {
			// Kept, with what the macro changed in place (#188).
			value = arg
			continue
		}
		if m, ok := res.(map[string]interface{}); !ok || m != nil {
			value = res
		}
	}
	if sv != nil {
		if err := toGo(last); err != nil {
			return nil, false, err
		}
	}
	return value, true, nil
}

// starlarkKeepsData reports whether a group macro's result keeps the data
// it got, as TTP's `res in [True, None]` does: None, True, and the numbers
// Python counts as equal to True (1 and 1.0).
func starlarkKeepsData(v starlark.Value) bool {
	switch x := v.(type) {
	case starlark.NoneType:
		return true
	case starlark.Bool:
		return bool(x)
	case starlark.Int:
		i, ok := x.Int64()
		return ok && i == 1
	case starlark.Float:
		return x == 1
	}
	return false
}
