package compiled

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"go.starlark.net/starlark"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/group"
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
)

// groupStep is one function of a group's function list.
type groupStep struct {
	kind    stepKind
	name    string
	fn      group.Function
	args    []string
	builtin bool // a built-in group function: gets _recorded_vars and _defaults
	custom  bool // a custom attribute function (for its error message)
	// nonDict is set for a gottp built-in function that runs on a group
	// macro's result that is not a dict as TTP's does (nonDictGroupFunc),
	// rather than a function a parse or compile option overrides.
	nonDict bool
	// pyArgs are the positional arguments as Python values, for equal,
	// which compares by type and value (kwargs["_args"]).
	pyArgs []interface{}

	// itemize
	key  string
	path []string // nil: save the value at the group's path

	// macro
	macros []string
}

// groupPipeline is a group's per-record processing.
type groupPipeline struct {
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
	if r.shared != nil && (r.runtimeFunctions == nil || len(r.runtimeFunctions.Group) == 0) {
		var pl *groupPipeline
		if v, ok := r.shared.m.Load(group); ok {
			pl = v.(*groupPipeline)
		} else {
			built := r.buildPipeline(group, r.compiled.Vars)
			v, _ := r.shared.m.LoadOrStore(group, built)
			pl = v.(*groupPipeline)
		}
		if !r.parseVarsOverride(pl.varDeps) {
			return pl
		}
	}
	pl := r.buildPipeline(group, vars)
	if r.pipelines == nil {
		r.pipelines = make(map[*compiler.CompiledGroup]*groupPipeline)
	}
	r.pipelines[group] = pl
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
	}
	return false
}

func (r *Runtime) buildPipeline(g *compiler.CompiledGroup, vars map[string]interface{}) *groupPipeline {
	pl := &groupPipeline{macroLang: "starlark"}
	for _, m := range r.compiled.Macros {
		if m.Language != "" {
			pl.macroLang = m.Language
			break
		}
	}
	r.buildDefaults(pl, g, vars)

	custom := r.customAttrGroupFunctions(g)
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
			if value != "" {
				if c, err := call.Parse("itemize(" + value + ")"); err == nil {
					pl.addItemize(c)
				}
			}
		default:
			builtin := isBuiltinAttrGroupFunc(name)
			if !builtin && !slices.Contains(custom, name) {
				return
			}
			// An empty attribute is a call without arguments, which TTP makes
			// for every function; gottp makes it only for expand and to_int
			// (every key), whose argument-less forms it ports.
			if builtin && value == "" && name != "expand" && name != "to_int" {
				return
			}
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
			pl.steps = append(pl.steps, groupStep{
				kind:    stepFunc,
				name:    name,
				fn:      fn,
				args:    groupArgs(c),
				builtin: slices.Contains(builtinAttrGroupFunctions, name),
				custom:  !builtin,
				pyArgs:  groupPyArgs(c),
				nonDict: r.portsNonDict(name),
			})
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
	for k, v := range dict {
		defaults[k] = v
	}
	for k, v := range defaults {
		if s, ok := v.(string); ok {
			pl.varDeps = append(pl.varDeps, s)
		}
		defaults[k] = r.resolveDefault(v, vars)
	}
	if len(defaults) > 0 {
		pl.defaults = defaults
	}
}

// resolveDefault is TTP's update_groups_runs (ttp.py:2616) for one default
// value: a value equal to the name of a template variable (or a variable
// passed to the parse, which overrides it) becomes that variable's value.
// The records the defaults fill and the _defaults that contains/exclude
// compare against both get the resolved value.
//
// TTP also resolves against _ttp_["global_vars"] first (values recorded by
// record() so far); that isn't ported.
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

// groupArgs returns a group function call's arguments in the form group
// functions take them: the positional arguments as strings, then each
// keyword argument as "key=value" (set's default=, to_int's intlist=).
// sformat gets its two arguments in the order of its signature,
// sformat(string, add_field). expand always gets a non-nil list.
func groupArgs(c *call.Call) []string {
	if c.Name == "sformat" {
		return sformatArgs(c)
	}
	args := c.ResolvedArgs(nil)
	if args == nil && c.Name == "expand" {
		return []string{}
	}
	return args
}

// groupPyArgs returns the Python values of the arguments of an equal()
// call, which compares by type and value; nil for any other function.
func groupPyArgs(c *call.Call) []interface{} {
	if c.Name != "equal" {
		return nil
	}
	return c.Args
}

// sformatArgs puts sformat's arguments in the order of its signature,
// sformat(string, add_field): positional arguments fill the slots in order,
// and string=/add_field= keyword arguments go to their own slot.
func sformatArgs(c *call.Call) []string {
	var slots [2]string
	var set [2]bool
	for i, a := range c.Strs {
		if i < len(slots) {
			slots[i], set[i] = a, true
		}
	}
	for _, kw := range c.Kwargs {
		switch kw.Key {
		case "string":
			slots[0], set[0] = call.Str(kw.Value), true
		case "add_field":
			slots[1], set[1] = call.Str(kw.Value), true
		}
	}
	var args []string
	for i := range slots {
		if !set[i] {
			break
		}
		args = append(args, slots[i])
	}
	return args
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
			default:
				fn, ok := r.getGroupFunc(c.Name)
				if !ok {
					// Not a group function: skipped, as TTP does (the
					// compiler warned about the name).
					continue
				}
				pl.steps = append(pl.steps, groupStep{
					kind:    stepFunc,
					name:    c.Name,
					fn:      fn,
					args:    groupArgs(c),
					builtin: slices.Contains(builtinAttrGroupFunctions, c.Name),
					pyArgs:  groupPyArgs(c),
					nonDict: r.portsNonDict(c.Name),
				})
			}
		}
	}
}

// portsNonDict reports whether the group function name is gottp's built-in
// one, not overridden by a parse or compile option, and nonDictGroupFunc
// ports what TTP's does with a value that is not a dict.
func (r *Runtime) portsNonDict(name string) bool {
	if !nonDictFuncs[name] {
		return false
	}
	if r.runtimeFunctions != nil {
		if _, ok := r.runtimeFunctions.Group[name]; ok {
			return false
		}
	}
	if r.compileFunctions != nil {
		if _, ok := r.compileFunctions.Group[name]; ok {
			return false
		}
	}
	return true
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

// addItemize adds itemize(key, path="").
func (pl *groupPipeline) addItemize(c *call.Call) {
	var key, path string
	if len(c.Strs) > 0 {
		key = c.Strs[0]
	}
	if len(c.Strs) > 1 {
		path = c.Strs[1]
	}
	if v, ok := c.Kwarg("key"); ok {
		key = call.Str(v)
	}
	if v, ok := c.Kwarg("path"); ok {
		path = call.Str(v)
	}
	step := groupStep{kind: stepItemize, name: "itemize", key: key}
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
// template vars, then the parse's vars, then the recorded vars, each
// overriding the one before. Built-in functions also get the live recorded
// vars (_recorded_vars, so record() can save into them) and the record's
// defaults (_defaults, which contains and exclude compare against); custom
// functions get neither, so user code can't change gottp's state.
func (r *Runtime) groupKwargs(vars map[string]interface{}, builtin bool, defaults map[string]interface{}) map[string]interface{} {
	kwargs := make(map[string]interface{}, len(r.compiled.Vars)+len(vars)+len(r.recordedVars)+2)
	for k, v := range r.compiled.Vars {
		kwargs[k] = v
	}
	for k, v := range vars {
		kwargs[k] = v
	}
	for k, v := range r.recordedVars {
		kwargs[k] = v
	}
	if builtin {
		kwargs["_recorded_vars"] = r.recordedVars
		if defaults != nil {
			kwargs["_defaults"] = defaults
		}
	}
	return kwargs
}

// itemizeCtx is where itemize with a path saves its values: root is the
// input's results map (TTP's self.results) and dyn the dynamic-path cache.
type itemizeCtx struct {
	root map[string]interface{}
	dyn  map[string]interface{}
}

// runPipeline runs pl's steps 1 and 3 on one record. It returns the record
// (or, after itemize without a path, the itemized value) and whether it is
// kept; itemized reports that the value is an itemized value, which the
// caller saves as an item of a list at the group's path.
func (r *Runtime) runPipeline(pl *groupPipeline, rec map[string]interface{}, vars map[string]interface{}, mergeWithLast bool, ic *itemizeCtx) (value interface{}, keep, itemized bool, err error) {
	if rec == nil {
		rec = make(map[string]interface{})
	}
	defaults := pl.defaults
	if mergeWithLast {
		defaults = nil
	}
	for k, v := range defaults {
		if _, ok := rec[k]; !ok {
			rec[k] = v
		}
	}
	if len(pl.steps) == 0 {
		return rec, true, false, nil
	}

	value = rec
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
			kwargs := r.groupKwargs(vars, step.builtin, defaults)
			if step.pyArgs != nil && step.builtin {
				kwargs["_args"] = step.pyArgs
			}
			out, ok, err = step.fn(data, step.args, kwargs)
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
			v, ok, err = r.runMacros(pl, step.macros, value)
			if err != nil {
				return nil, false, false, err
			}
			if ok {
				value = v
				continue
			}
		case stepItemize:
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
	switch step.kind {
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
		kwargs := r.groupKwargs(vars, false, nil)
		keep, err := nonDictGroupFunc(step.name, value, step.args, kwargs, defaults)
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
	_, err := saveCurElements(ic.root, parts, value)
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
func (r *Runtime) runMacros(pl *groupPipeline, names []string, value interface{}) (interface{}, bool, error) {
	engine := r.macroRegistry.GetStarlarkEngine()
	useStarlark := pl.macroLang == "starlark" && engine != nil
	// sv holds the data as Starlark while Starlark macros run; nil when the
	// data is the Go value in value.
	var sv starlark.Value
	var svFrom string           // the macro that returned sv
	var thread *starlark.Thread // shared by this record's Starlark macros
	// toGo turns sv back into Go. A tuple is checked only here: between
	// Starlark macros it stays a real tuple, as in TTP, but gottp turns a
	// tuple into its text (#146), which would be saved, or fail, as a string.
	toGo := func() error {
		if hasStarlarkTuple(sv) {
			return fmt.Errorf("group macro %s failed: it returned a tuple, which gottp doesn't support yet as a group macro's result (#146); return a list instead", svFrom)
		}
		value, sv = engine.StarlarkToGo(sv), nil
		return nil
	}
	for _, name := range names {
		if r.macroRegistry.HasGoMacro(name) {
			if sv != nil {
				if err := toGo(); err != nil {
					return nil, false, err
				}
			}
			res, err := r.macroRegistry.ExecuteMacro("go", name, value, nil)
			if err != nil {
				if !macroErrorIsNotFound(err) {
					return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
				}
				continue
			}
			switch v := res.(type) {
			case bool:
				if !v {
					return nil, false, nil
				}
			case map[string]interface{}:
				if v != nil {
					value = v
				}
			}
			continue
		}
		if useStarlark {
			arg := sv
			if arg == nil {
				arg = engine.GoToStarlark(value)
			}
			if thread == nil {
				thread = &starlark.Thread{Name: "macro"}
			}
			res, err := engine.ExecuteMacroStarlarkOn(thread, name, arg, nil)
			if err != nil {
				if !macroErrorIsNotFound(err) {
					return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
				}
				// Not found: skipped, as in TTP. sv stays as it was, so a
				// record no macro ran on is returned as it came.
				continue
			}
			if b, ok := res.(starlark.Bool); ok && !bool(b) {
				return nil, false, nil
			}
			sv = arg
			if !starlarkKeepsData(res) {
				sv, svFrom = res, name
			}
			continue
		}
		res, err := r.macroRegistry.ExecuteMacro(pl.macroLang, name, value, nil)
		if err != nil {
			if !macroErrorIsNotFound(err) {
				return nil, false, fmt.Errorf("group macro %s failed: %w", name, err)
			}
			continue // not found: skipped, as in TTP
		}
		switch v := res.(type) {
		case nil:
		case bool:
			if !v {
				return nil, false, nil
			}
		case map[string]interface{}:
			if v != nil {
				value = v
			}
		default:
			value = v
		}
	}
	if sv != nil {
		if err := toGo(); err != nil {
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

// hasStarlarkTuple reports whether v, a group macro's result that is not a
// dict, is a tuple or a list holding one (at any depth).
func hasStarlarkTuple(v starlark.Value) bool {
	switch x := v.(type) {
	case starlark.Tuple:
		return true
	case *starlark.List:
		for i := 0; i < x.Len(); i++ {
			if hasStarlarkTuple(x.Index(i)) {
				return true
			}
		}
	}
	return false
}
