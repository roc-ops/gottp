package compiled

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/input"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// This file holds the one parse pipeline behind Parse and ParseWithSourceMap,
// and the setup and input-order helpers that ParseStream shares with it
// (refactor A, #60). Before, ParseWithSourceMap carried its own copy of the
// orchestration, and it drifted from Parse (#105, #106, #107, #108, #52).

// applyParseOptions installs the per-parse options on r (which must be the
// private copy returned by beginParse) and returns the merged variables:
// template <vars>, then the vars argument, then ParseOptions.Vars, each
// overriding the one before.
func (r *Runtime) applyParseOptions(vars map[string]interface{}, options *ParseOptions) map[string]interface{} {
	if options != nil && options.YANGModuleSet != nil {
		r.SetYANGModuleSet(options.YANGModuleSet)
		r.yangValidator.StrictListKeys = options.YANGStrictListKeys
	}
	if options != nil && options.Lookups != nil {
		r.runtimeLookups = options.Lookups
		r.runtimeOrders = options.LookupKeyOrders
	}
	if options != nil && options.Functions != nil {
		r.runtimeFunctions = options.Functions
	}
	r.parseVars = vars
	if options != nil {
		r.parseOptVars = options.Vars
		r.parseLateVars = options.LateVars
		r.knownGetters = options.KnownVariableGetters
		r.intKeys = options.IntKeys
		r.keyOrder = options.KeyOrder
		r.templateResults = options.TemplateResults
		r.lookupTemplates = options.LookupTemplates
		r.clearedInputs = options.ClearedInputs
		r.parseMacroLimits = options.MacroLimits
		if options.GlobalVars != nil {
			r.recordedVars = options.GlobalVars
		}
	}
	r.setParseBudget(options)

	// ParseOptions.Functions.Macro is looked up per parse (goMacro), not
	// registered on the shared macro registry (#85).

	// The records share their copies of the parse's template variables,
	// which nothing edits while it runs (match.SharedCopies): the compiled
	// template's (found once for every parse, templateVarsStable) and the
	// ones the parse passes.
	r.sharedCopies = match.NewSharedCopies(r.templateVarsStable, r.parseVars, r.parseOptVars, r.parseLateVars)

	// Template vars (from the <vars> tag) are the base; passed vars override them.
	if r.compiled.Vars != nil || vars != nil {
		mergedVars := make(map[string]interface{})
		for k, v := range r.compiled.Vars {
			mergedVars[k] = v
		}
		for k, v := range vars {
			mergedVars[k] = v
		}
		vars = mergedVars
	}
	// ParseOptions.LateVars come over them, and ParseOptions.Vars has the
	// highest precedence.
	if options != nil && options.LateVars != nil {
		if vars == nil {
			vars = make(map[string]interface{})
		}
		for k, v := range options.LateVars {
			vars[k] = v
		}
	}
	if options != nil && options.Vars != nil {
		if vars == nil {
			vars = make(map[string]interface{})
		}
		for k, v := range options.Vars {
			vars[k] = v
		}
	}
	// A chain= or functions= may name a variable the parse passes, so
	// whether the parse must match every group before it finishes any is
	// decided again with the parse's variables (#227).
	if len(r.parseVars) > 0 || len(r.parseOptVars) > 0 || len(r.parseLateVars) > 0 {
		compileGroupFns := r.compileFunctions != nil && len(r.compileFunctions.Group) > 0
		r.finishAfterAll = compiler.FinishAfterAllMatchedVars(r.compiled, compileGroupFns, vars)
		r.writesVars = compiler.FinishAfterAllMatchedVars(r.compiled, true, vars)
	}
	return vars
}

// groupInput is one name in a top-level group's input= attribute.
type groupInput struct {
	name     string
	template int // the group's <template> (CompiledGroup.Template)
}

// groupInputNames returns the names in the template's top-level groups'
// input= attributes, group by group. TTP adds each to the template's inputs
// dict at template load, after the <input> tags and before any add_input
// (_template_class.update_inputs_with_groups, ttp.py:1053), so they take
// their place in the input order there. A child group's input= is ignored,
// as TTP ignores it (_group_class extract_input checks self.top).
func (r *Runtime) groupInputNames() []groupInput {
	var names []groupInput
	for _, group := range r.compiled.Groups {
		if group.IsNested || group.Input == "" {
			continue
		}
		for _, name := range strings.Split(group.Input, ",") {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, groupInput{name, group.Template})
			}
		}
	}
	return names
}

// templateBasePath returns the base_path of template t (0 for
// the root, i for its i-th child <template>; CompiledGroup.Template). A
// child template parsed on its own (ChildTemplates) is r.compiled. A child
// without a base_path attribute has its parent's (parseChildTemplate).
func (r *Runtime) templateBasePath(t int) string {
	if t > 0 && t <= len(r.compiled.Templates) {
		return r.compiled.Templates[t-1].BasePath
	}
	return r.compiled.BasePath
}

// fileDatum is a file a template names, read as input data.
type fileDatum struct {
	path, data string
}

// readFiles reads the files paths names (input.ReadTextFile).
func readFiles(p sandbox.Policy, paths []string) ([]fileDatum, error) {
	out := make([]fileDatum, 0, len(paths))
	for _, path := range paths {
		data, err := input.ReadTextFile(p, path)
		if err != nil {
			return nil, err
		}
		out = append(out, fileDatum{path: path, data: data})
	}
	return out, nil
}

// loadInputURLs reads the files an <input>'s url parameter names, as
// Python TTP's _input_class.load_data does: each url, after basePath,
// its template's base_path (joined as text, base_path + url, as TTP joins
// them), is a file or a directory (input.ListFiles), filtered by the
// input's extensions and filters. A url that names neither is an error:
// Python TTP parses the path itself as text data, which no template means.
// An enabled policy (the Sandbox option, which also fails the compile of
// a template with an <input url=...>) refuses.
func loadInputURLs(p sandbox.Policy, in *compiler.CompiledInput, basePath string) ([]fileDatum, error) {
	var paths []string
	for _, url := range compiler.InputURLs(in) {
		path := basePath + url
		p := p.For(fmt.Sprintf("<input name=%q url=%q> reads files", in.Name, url))
		files, found, err := input.ListFiles(p, path, in.Extensions, in.Filters)
		if err != nil {
			return nil, fmt.Errorf("<input name=%q> url %q: %w", in.Name, url, err)
		}
		if !found {
			where := fmt.Sprintf("%q", path)
			if basePath != "" {
				where = fmt.Sprintf("%q (the template's base_path %q followed by the url, as Python TTP joins them)", path, basePath)
			}
			return nil, fmt.Errorf("<input name=%q> url %q: no file or directory at %s; Python TTP would parse the path itself as text data", in.Name, url, where)
		}
		paths = append(paths, files...)
	}
	files, err := readFiles(p.For(fmt.Sprintf("<input name=%q url=...> reads files", in.Name)), paths)
	if err != nil {
		return nil, fmt.Errorf("<input name=%q>: %w", in.Name, err)
	}
	return files, nil
}

// loadGroupInput reads the files a top-level group's input= name names,
// when it names no <input> tag of the group's template: Python TTP loads
// the template's base_path followed by the name as a file or a directory
// of files (_template_class.update_inputs_with_groups), with no
// extensions or filters. A name that is neither, a glob included, loads
// nothing: it names an input the caller passes data to. So does every
// name where gottp has no file system, and every name with the Sandbox
// option, which doesn't look for the file at all: the name is only the
// name of an input the caller passes.
func (r *Runtime) loadGroupInput(gi groupInput) ([]fileDatum, error) {
	if r.policy().Enabled {
		return nil, nil
	}
	for _, in := range r.compiled.Inputs {
		if in.Template == gi.template && in.Name == gi.name {
			return nil, nil
		}
	}
	p := r.policy().For(fmt.Sprintf("group input=%q reads files", gi.name))
	files, found, err := input.ListFiles(p, r.templateBasePath(gi.template)+gi.name, nil, nil)
	if errors.Is(err, input.ErrNoFileSystem) || !found {
		return nil, nil
	}
	if err == nil {
		var datums []fileDatum
		if datums, err = readFiles(p, files); err == nil {
			return datums, nil
		}
	}
	return nil, fmt.Errorf("group input %q: %w", gi.name, err)
}

// Input is one datum of a named input, as Python TTP's add_input adds it.
// Several may share a name: TTP appends each to that input's data
// (_template_class.update_input), and parses every one.
//
// File is the path Data was read from, when it was (Python TTP's
// add_input of a file or directory path): getfilename gives it, and two
// datums of one name and file are one. Groups are the input's groups=
// (add_input's groups): the names of the top-level groups that parse the
// datum, "all" (or none) for every group; the groups of a name's datums
// add up, as TTP adds them to the input's.
type Input struct {
	Name   string
	Data   string
	File   string
	Groups []string
}

// inputDatum is one datum a parse runs the groups on. name is its input's
// name, which group input= attributes and <input> tags refer to; key is
// unique to the datum and keys its results, dynamic-path cache and source
// map. For a map of inputs key is name.
type inputDatum struct {
	key, name, data string
	// file is the path of the file data was read from (an <input>'s url,
	// a group's input=), or "" for text data: TTP's DATANAME, which
	// getfilename gives, is the path, or "text_data".
	file string
	// passed is true for a datum the caller passed (rather than the data
	// of an <input load="text"> tag). Every <template> parses a passed
	// datum, as Python TTP adds an input to each child template, and it
	// adds "all" to its input's groups= there (add_input's default; see
	// routeDatums) unless fillsTag.
	passed bool
	// fillsTag is true for a datum passed through the map API: when its
	// name is one of a <template>'s <input> tags, the datum fills that tag
	// and keeps the tag's groups= (KNOWN_DIFFERENCES.md).
	fillsTag bool
	// groups are the groups= lists of the passed inputs that gave the
	// datum (Input.Groups), one per input.
	groups [][]string
	// tags lists the <template>s (CompiledInput.Template) whose <input>
	// tag supplied the datum: only they parse it, as in Python TTP a
	// template's inputs are its own.
	tags map[int]bool
}

// tagTemplates returns the templates whose <input> tags named name have
// data as their load="text" data.
func (r *Runtime) tagTemplates(name, data string) map[int]bool {
	var tags map[int]bool
	for _, in := range r.compiled.Inputs {
		if in.Name == name && in.Load == "text" && in.Data == data {
			if tags == nil {
				tags = make(map[int]bool)
			}
			tags[in.Template] = true
		}
	}
	return tags
}

// mapDatums is the datums of a map of inputs (the map API), in
// collectDatums' order with the passed inputs sorted by name (Go maps have
// no order, so that keeps the result deterministic). Data passed under an
// <input> tag's name fills that tag (fillsTag): it replaces the tag's
// load="text" data, or the files its url names (which are then not read),
// and in every <template> with a tag of that name it is
// parsed by the tag's groups=. Each <input load="text"> tag whose name was
// not passed gives its own datum, parsed by its own template only, so two
// child templates' same-named tags each reach their own groups, and two
// same-named tags in one template are both parsed (#241). Every input
// gets a result entry, even one no group reads.
func (r *Runtime) mapDatums(inputs map[string]string) ([]inputDatum, error) {
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	list := make([]Input, len(names))
	for i, name := range names {
		list[i] = Input{Name: name, Data: inputs[name]}
	}
	return r.collectDatums(list, true)
}

// listDatums is the datums of a list of inputs in Python TTP's order (see
// collectDatums): data passed under an <input load="text"> tag's name is
// parsed after the tag's data.
func (r *Runtime) listDatums(inputs []Input) ([]inputDatum, error) {
	return r.collectDatums(inputs, false)
}

// collectDatums is the datums of the passed inputs, the template's
// <input> tags and its groups' input= paths, in Python TTP's order. A
// template's inputs dict holds, in insertion order:
//   - the template's <input> tags, in template order;
//   - then each name in a top-level group's input= attribute, group by
//     group, that isn't a tag (_template_class.update_inputs_with_groups,
//     ttp.py:1053, which runs at template load, before any add_input);
//   - then each other input name in the order it was first added.
//
// Each input's data lists its <input> tags' data (a load="text" tag's
// text, or the files its url names, loadInputURLs), the files a group's
// input= names when it names no tag (loadGroupInput), and then every datum
// passed under its name, in order, skipping one equal to a datum the input
// already holds (_template_class.update_input, ttp.py:1024, and
// _input_class.load_data's "if not d_item in self.data"; a file is equal
// to the same path). With fillTags (the map API), a passed name's tags give
// no data: the passed datum fills them instead. An input with no data is
// not parsed.
//
// The first datum of a name is keyed by the name and the i-th after it by
// name+"\x00"+i; the NUL keeps the key apart from real input names.
func (r *Runtime) collectDatums(inputs []Input, fillTags bool) ([]inputDatum, error) {
	// passed holds each passed datum, by input name.
	passed := make(map[string]map[string]bool, len(inputs))
	for i := range inputs {
		if passed[inputs[i].Name] == nil {
			passed[inputs[i].Name] = make(map[string]bool)
		}
		passed[inputs[i].Name][inputs[i].Data] = true
	}
	type entry struct {
		data, file string
		// tags are the templates whose tags or groups supplied a file.
		tags map[int]bool
		// passed is set for an entry an Input gave, and groups are the
		// groups= lists of the Inputs that gave it.
		passed bool
		groups [][]string
	}
	var order []string
	data := make(map[string][]*entry)
	add := func(name string, e *entry) {
		if _, ok := data[name]; !ok {
			order = append(order, name)
			data[name] = nil
		}
		if e == nil {
			return
		}
		for _, have := range data[name] {
			if have.file == e.file && (e.file != "" || have.data == e.data) {
				for t := range e.tags {
					if have.tags == nil {
						have.tags = make(map[int]bool)
					}
					have.tags[t] = true
				}
				have.passed = have.passed || e.passed
				have.groups = append(have.groups, e.groups...)
				return
			}
		}
		data[name] = append(data[name], e)
	}
	addFiles := func(name string, files []fileDatum, template int) {
		for _, f := range files {
			add(name, &entry{data: f.data, file: f.path, tags: map[int]bool{template: true}})
		}
	}
	tagInputs := r.compiled.Inputs
	if r.clearedInputs {
		tagInputs = nil
	}
	for _, in := range tagInputs {
		filled := fillTags && passed[in.Name] != nil
		switch {
		case in.Load == "text" && in.Data != "":
			// Python TTP's load_data takes a load="text" tag's body as
			// its data only when there is one; otherwise it loads the
			// tag's urls.
			if filled {
				add(in.Name, nil)
			} else {
				add(in.Name, &entry{data: in.Data})
			}
		case len(compiler.InputURLs(in)) > 0 && !filled:
			files, err := loadInputURLs(r.policy(), in, r.templateBasePath(in.Template))
			if err != nil {
				return nil, err
			}
			add(in.Name, nil)
			addFiles(in.Name, files, in.Template)
		default:
			add(in.Name, nil)
		}
	}
	var groupInputs []groupInput
	if !r.clearedInputs {
		groupInputs = r.groupInputNames()
	}
	for _, gi := range groupInputs {
		add(gi.name, nil)
		files, err := r.loadGroupInput(gi)
		if err != nil {
			return nil, err
		}
		addFiles(gi.name, files, gi.template)
	}
	for i := range inputs {
		groups := inputs[i].Groups
		if len(groups) == 0 {
			groups = []string{"all"}
		}
		add(inputs[i].Name, &entry{data: inputs[i].Data, file: inputs[i].File, passed: true, groups: [][]string{groups}})
	}
	var datums []inputDatum
	for _, name := range order {
		for i, e := range data[name] {
			key := name
			if i > 0 {
				key = name + "\x00" + strconv.Itoa(i)
			}
			datum := inputDatum{key: key, name: name, data: e.data, file: e.file, fillsTag: fillTags}
			switch {
			case e.passed:
				datum.passed = true
				datum.tags = e.tags
				datum.groups = e.groups
			case e.file != "":
				datum.tags = e.tags
			case passed[name][e.data]:
				datum.passed = true
				datum.groups = [][]string{{"all"}}
			default:
				datum.tags = r.tagTemplates(name, e.data)
			}
			datums = append(datums, datum)
		}
	}
	return datums, nil
}

// hasInputAttr reports whether a top-level group has an input= attribute.
// TTP reads even an empty one (input="") as a list of input names, [""],
// so such a group names no real input and never parses (#197).
func hasInputAttr(group *compiler.CompiledGroup) bool {
	if group.Input != "" {
		return true
	}
	_, ok := group.Attributes["input"]
	return ok
}

// inputNames returns the names in a group's comma-separated input=.
func inputNames(group *compiler.CompiledGroup) map[string]bool {
	names := make(map[string]bool)
	for _, name := range strings.Split(group.Input, ",") {
		names[strings.TrimSpace(name)] = true
	}
	return names
}

// ttpGroupName returns a top-level group's name as TTP's _group_class sets
// it (extract_name, set_anonymous_path), which an input's groups= matches:
// the path split on its template's pathchar and joined with ".", a leading
// "/" dropped, and "_anonymous_*" for a group without a name (or named
// "/").
func ttpGroupName(group *compiler.CompiledGroup) string {
	return strings.Join(topPathSegments(group), ".")
}

// routeDatums returns, for each datum, the indices into tops (the
// template's top-level groups, in template order) of the groups that parse
// it. Each <template> routes on its own, with only its own groups and
// <input> tags (CompiledGroup.Template, CompiledInput.Template), as each
// child template in Python TTP is a template of its own; a template
// without child templates is one. Within a template a datum is parsed by
// its input's groups as TTP's _input_class.extract_groups (ttp.py:1485)
// picks an input's groups_indexes:
//   - when any top-level group names the input in its input=, the input is
//     parsed by those groups only (group_inputs);
//   - otherwise by the groups its groups= names ("all" for every group)
//     among those without an input= (input_groups).
//
// The groups belong to the input, not to a datum: TTP builds an input
// object for each <input> tag and add_input call and, when the name is
// already taken, adds the new one's groups to the existing input's
// (_template_class.update_input). So an input's groups= lists are those of
// its <input> tags, plus "all" when a datum was passed under its name
// (inputDatum.passed): add_input's groups default to ["all"]. A datum from
// a template's <input> tag is parsed by that template only.
func (r *Runtime) routeDatums(tops []*compiler.CompiledGroup, datums []inputDatum) [][]int {
	byTemplate := make(map[int][]int)
	var templates []int
	for i, g := range tops {
		if _, ok := byTemplate[g.Template]; !ok {
			templates = append(templates, g.Template)
		}
		byTemplate[g.Template] = append(byTemplate[g.Template], i)
	}
	route := make([][]int, len(datums))
	for _, t := range templates {
		for di, idx := range r.routeTemplate(t, tops, byTemplate[t], datums) {
			route[di] = append(route[di], idx...)
		}
	}
	for _, idx := range route {
		sort.Ints(idx)
	}
	return route
}

// routeTemplate is routeDatums for template t, whose top-level groups are
// tops[i] for i in groups.
func (r *Runtime) routeTemplate(t int, tops []*compiler.CompiledGroup, groups []int, datums []inputDatum) [][]int {
	named := make(map[string][]int)
	var unnamed []int
	tagged := make(map[string]bool)
	for _, i := range groups {
		g := tops[i]
		if !hasInputAttr(g) {
			unnamed = append(unnamed, i)
			continue
		}
		for name := range inputNames(g) {
			named[name] = append(named[name], i)
		}
	}
	groupLists := make(map[string][][]string)
	for _, in := range r.compiled.Inputs {
		if in.Template != t || r.clearedInputs {
			continue
		}
		tagged[in.Name] = true
		groups := in.Groups
		if len(groups) == 0 {
			groups = []string{"all"}
		}
		groupLists[in.Name] = append(groupLists[in.Name], groups)
	}
	// Data passed by the caller adds "all" to the input's groups, as
	// TTP's add_input does.
	for _, d := range datums {
		if d.passed && !(d.fillsTag && tagged[d.name]) {
			groupLists[d.name] = append(groupLists[d.name], d.groups...)
		}
	}

	byName := make(map[string][]int)
	route := make([][]int, len(datums))
	for di, d := range datums {
		if !d.passed && !d.tags[t] {
			continue
		}
		if idx, ok := byName[d.name]; ok {
			route[di] = idx
			continue
		}
		var idx []int
		if gi := named[d.name]; len(gi) > 0 {
			idx = append(idx, gi...)
		} else {
			wanted := make(map[string]bool)
			all := false
			for _, list := range groupLists[d.name] {
				for _, name := range list {
					all = all || name == "all"
					wanted[name] = true
				}
			}
			for _, i := range unnamed {
				if all || wanted[ttpGroupName(tops[i])] {
					idx = append(idx, i)
				}
			}
		}
		byName[d.name] = idx
		route[di] = idx
	}
	return route
}

// isVoidGroup reports whether group has the void attribute (present and
// empty, or "true" in any of its usual spellings).
func isVoidGroup(group *compiler.CompiledGroup) bool {
	voidVal, ok := group.Attributes["void"]
	return ok && (voidVal == "" || voidVal == "true" || voidVal == "True" || voidVal == "TRUE")
}

// parse is the parse pipeline behind Parse and ParseWithSourceMap. With a
// non-nil sourceMap it also fills sourceMap; nothing else about the parse
// changes.
func (r *Runtime) parse(inputs map[string]string, vars map[string]interface{}, options *ParseOptions, sourceMap *SourceMap) (interface{}, error) {
	return r.parseDatums(func(r *Runtime) ([]inputDatum, error) { return r.mapDatums(inputs) }, vars, options, sourceMap)
}

// ParseInputs is Parse for a list of inputs, which may repeat a name, as
// Python TTP's add_input may (#192): every datum is parsed, in TTP's order
// (see listDatums), and with results="per_input" each gets its own result.
// A passed datum named like a template's <input load="text"> tag is parsed
// after the tag's data, where Parse's passed data replaces it. Source maps
// are not collected: they are keyed by input name.
func (r *Runtime) ParseInputs(inputs []Input, vars map[string]interface{}, options *ParseOptions) (interface{}, error) {
	return r.parseDatums(func(r *Runtime) ([]inputDatum, error) { return r.listDatums(inputs) }, vars, options, nil)
}

// parseDatums runs the parse pipeline on the datums datumsOf returns for
// the parse's private copy of the Runtime.
func (r *Runtime) parseDatums(datumsOf func(*Runtime) ([]inputDatum, error), vars map[string]interface{}, options *ParseOptions, sourceMap *SourceMap) (interface{}, error) {
	if r.blockErr != nil {
		return nil, r.blockErr
	}
	// Per-parse state lives on a private copy of the Runtime, so repeated and
	// concurrent calls on one Runtime never share it (#83).
	run := r.beginParse()
	deferred := false
	defer func() {
		r.publishParse(run)
		if !deferred {
			run.dictOrders.forget()
		}
	}()
	r = run

	vars = r.applyParseOptions(vars, options)
	r.startKeyOrder(false)
	datums, err := datumsOf(r)
	if err != nil {
		return nil, err
	}
	var obs *smObserver
	if sourceMap != nil {
		initSourceMapInputs(sourceMap, datums)
		obs = newSMObserver()
		obs.detail = options != nil && options.SourceMapDetail
		r.smObs = obs
	}

	// per_input keeps one results map per input; per_template one for all.
	perInput := r.compiled.ResultsMethod == "per_input"
	var results map[string]interface{}
	var resultsPerInput map[string]map[string]interface{}
	if perInput {
		resultsPerInput = make(map[string]map[string]interface{}, len(datums))
		for _, d := range datums {
			resultsPerInput[d.key] = make(map[string]interface{})
		}
	} else {
		results = make(map[string]interface{})
	}
	getResultsMap := func(key string) map[string]interface{} {
		if !perInput {
			return results
		}
		resultsMap, exists := resultsPerInput[key]
		if !exists {
			resultsMap = make(map[string]interface{})
			resultsPerInput[key] = resultsMap
		}
		return resultsMap
	}

	// Each datum is parsed by its groups in turn, as TTP's parse runs each
	// input datum through the template's groups, so with per_template the
	// records come in datum order, then group order.
	var tops []*compiler.CompiledGroup
	for _, group := range r.compiled.Groups {
		// Nested groups are parsed within their parent group.
		if group.IsNested {
			continue
		}
		// Collect key fields from keys= attribute (recursively includes nested groups)
		r.collectGroupKeys(group)
		tops = append(tops, group)
	}
	parsedBy := make([][]*compiler.CompiledGroup, len(datums))
	for i, idx := range r.routeDatums(tops, datums) {
		for _, gi := range idx {
			parsedBy[i] = append(parsedBy[i], tops[gi])
		}
	}

	// Group-specific outputs (output=) run on their groups' results as
	// each datum is parsed, and what they return is kept here, by datum
	// key; the template's other outputs run on the template's results at
	// the end (#110).
	var globalOutputs []*compiler.CompiledOutput
	r.groupOutputs, globalOutputs = resolveGroupOutputs(r.compiled)
	r.outputVars = vars
	r.datumNames = make([]string, len(datums))
	r.yangInputs = 0
	if perInput {
		r.yangInputs = len(datums)
	}
	for i, d := range datums {
		r.datumNames[i] = d.name
	}
	var groupItems map[string][]interface{}
	r.afterRoots = func() []afterRoot {
		var roots []afterRoot
		if !perInput {
			return append(roots, afterRoot{m: results})
		}
		for _, d := range datums {
			if m, ok := resultsPerInput[d.key]; ok {
				roots = append(roots, afterRoot{m: m, input: d.name})
			}
		}
		return roots
	}
	r.resultRoots = func() []interface{} {
		var roots []interface{}
		if perInput {
			for _, m := range resultsPerInput {
				roots = append(roots, m)
			}
		} else {
			roots = append(roots, results)
		}
		for _, items := range groupItems {
			roots = append(roots, items)
		}
		return roots
	}

	// TTP's template_obj.results while this template parses, for the
	// lookups' template= and group= sources (#306): a per_input
	// template's results of earlier parses, then of each input parsed so
	// far. Each input's is formed only when a lookup reaches it, from a
	// copy, and kept, so the results are formed once, at the end, as
	// before, and a lookup costs no more than the items it walks.
	done := 0
	if perInput {
		var prior []interface{}
		if options != nil {
			prior = options.PriorResults
		}
		var views []interface{}
		r.earlierResult = func(i int) (interface{}, bool) {
			if i < len(prior) {
				return prior[i], true
			}
			i -= len(prior)
			if i >= done {
				return nil, false
			}
			for len(views) <= i {
				d := datums[len(views)]
				views = append(views, formResultsView(resultsPerInput[d.key], groupItems[d.key]))
			}
			return views[i], true
		}
	}

	for i, d := range datums {
		done = i
		if len(parsedBy[i]) == 0 {
			continue
		}
		if err := r.parseErr(); err != nil {
			return nil, err
		}
		r.usePathResolverFor(d.key)
		dvars, err := r.datumVars(vars, d)
		if err != nil {
			return nil, err
		}
		r.lastDatumVars = dvars

		processedInputData, err := r.processInputFunctions(d.name, d.data, dvars)
		if err != nil {
			return nil, fmt.Errorf("failed to process input functions for %s: %w", d.name, err)
		}
		if obs != nil {
			obs.beginInput(d.key, processedInputData)
		}
		// Each record is saved at its own path in the input's results
		// as it is processed, as TTP's save_curelements saves it.
		resultsMap := getResultsMap(d.key)
		r.treeResults = resultsMap
		if perInput {
			r.yangInput = d.name
		}
		if len(r.compiled.VarsWithName) > 0 {
			r.saveDatumVars = func(m map[string]interface{}) error { return r.storeVarsWithName(m, dvars) }
			r.datumVarsPending = true
		}
		items, err := r.parseDatumGroups(parsedBy[i], processedInputData, dvars)
		r.treeResults = nil
		r.saveDatumVars, r.datumVarsPending = nil, false
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			if groupItems == nil {
				groupItems = make(map[string][]interface{})
			}
			groupItems[d.key] = append(groupItems[d.key], items...)
		}
	}

	r.earlierResult = nil
	// Every record is saved: count the entries of the yang= groups' lists.
	r.checkYANGCounts(nil)
	r.checkAfterSave(nil)
	r.checkNullKeys()
	// A parse that went over its ParseMemory between the Meter's last tick
	// and now fails here, not with its results (#929).
	if err := r.parseBudget.CheckMemory(); err != nil {
		return nil, err
	}
	if obs != nil {
		obs.build(sourceMap, getResultsMap)
		r.smObs = nil
	}

	// Form the result: one per input (per_input) or one for the template.
	// An anonymous group's results become the result (Python TTP form_results).
	var templateResults interface{}
	if perInput {
		var prior []interface{}
		if options != nil {
			prior = options.PriorResults
		}
		resultsList := make([]interface{}, 0, len(prior)+len(datums))
		resultsList = append(resultsList, prior...)
		for _, d := range datums {
			resultsList = append(resultsList, formResultsWithItems(resultsPerInput[d.key], groupItems[d.key]))
		}
		templateResults = resultsList
	} else {
		var items []interface{}
		for _, d := range datums {
			items = append(items, groupItems[d.key]...)
		}
		templateResults = formResultsWithItems(results, items)
	}
	if options != nil && options.FormedResults != nil {
		options.FormedResults(templateResults)
	}

	// The template's outputs replace its results with what they return: a
	// formatter's text is the template's result (#98).
	if len(globalOutputs) > 0 && options != nil && options.DeferOutputs != nil {
		deferred = true
		options.DeferOutputs(&PendingOutputs{run: r, outputs: globalOutputs, vars: vars})
		return templateResults, nil
	}
	if len(globalOutputs) > 0 {
		var err error
		if templateResults, err = r.runOutputs(globalOutputs, templateResults, vars); err != nil {
			return nil, fmt.Errorf("failed to process output functions: %w", err)
		}
	}
	return templateResults, nil
}

// formResultsWithItems is formResults for a datum whose groups with
// group-specific outputs added items (#110). TTP's parse turns the datum's
// results into a list then: the results of the other groups, as they are
// (an anonymous group's under "_anonymous_"), when there are any, then the
// items. Without items it is formResults.
//
// per_template is a documented difference: TTP keeps adding the next
// datum's records to that list's last item, a group output's result, so
// gottp keeps every datum's records in the first item and adds the items
// of every datum after it.
func formResultsWithItems(result map[string]interface{}, items []interface{}) interface{} {
	if len(items) == 0 {
		return formResults(result)
	}
	if a, ok := result["_anonymous_"].([]interface{}); ok && len(a) == 0 {
		// Python never has an empty "_anonymous_" list (formResults).
		delete(result, "_anonymous_")
	}
	datum := make([]interface{}, 0, len(items)+1)
	if len(result) > 0 {
		datum = append(datum, result)
	}
	return append(datum, items...)
}

// formResultsView is formResultsWithItems without changing result: it
// forms a shallow copy.
func formResultsView(result map[string]interface{}, items []interface{}) interface{} {
	cp := make(map[string]interface{}, len(result))
	for k, v := range result {
		cp[k] = v
	}
	return formResultsWithItems(cp, items)
}

// resolveGroupOutputs returns, for each top group with an output=
// attribute, the outputs it names, and the outputs that remain the
// template's, as TTP's update_groups_with_outputs does: an output a top
// group names is that group's, and runs only on its results; a name that no
// output has is ignored (TTP logs an error), and output= on a child group
// is ignored.
func resolveGroupOutputs(t *compiler.CompiledTemplate) (map[*compiler.CompiledGroup][]*compiler.CompiledOutput, []*compiler.CompiledOutput) {
	if len(t.Outputs) == 0 {
		return nil, nil
	}
	var byGroup map[*compiler.CompiledGroup][]*compiler.CompiledOutput
	claimed := make(map[*compiler.CompiledOutput]bool)
	for _, g := range t.Groups {
		attr, ok := g.Attributes["output"]
		if g.IsNested || !ok {
			continue
		}
		for _, name := range strings.Split(attr, ",") {
			name = strings.TrimSpace(name)
			for _, o := range t.Outputs {
				if o.Name == name && name != "" {
					if byGroup == nil {
						byGroup = make(map[*compiler.CompiledGroup][]*compiler.CompiledOutput)
					}
					byGroup[g] = append(byGroup[g], o)
					claimed[o] = true
					break
				}
			}
		}
	}
	if len(claimed) == 0 {
		return nil, t.Outputs
	}
	global := make([]*compiler.CompiledOutput, 0, len(t.Outputs)-len(claimed))
	for _, o := range t.Outputs {
		if !claimed[o] {
			global = append(global, o)
		}
	}
	return byGroup, global
}

// parseDatumGroups parses one datum with each of groups, as TTP's parse
// does: every group's patterns are matched first (run_re, whose match
// functions record and count variables), then the group defaults are
// resolved once against the variables as they stand (update_groups_runs),
// and only then is each group's records formed and run through its
// functions (make_results). So a default sees a variable a match of any
// group of the datum recorded or counted, and not one a group function
// records while the datum's results are made: that is seen by the next
// datum.
//
// Holding every group's matches until the last group matched costs memory
// on a large input, so that is done only when it can change the output
// (compiler.FinishAfterAllMatched). Otherwise each group is finished right
// after it is matched, which gives the same output.
//
// A group with a group-specific output (output=, #110) saves its records
// in a results map of its own, as TTP's parse makes each such group's
// results separately (main_results={}), after every other group's; the
// group's outputs then run on that map. parseDatumGroups returns what they
// returned, one item per such group that matched, in group order.
func (r *Runtime) parseDatumGroups(groups []*compiler.CompiledGroup, data string, dvars map[string]interface{}) ([]interface{}, error) {
	var own []map[string]interface{} // each group's own results map, for groups with outputs
	for i, group := range groups {
		if len(r.groupOutputs[group]) == 0 {
			continue
		}
		if own == nil {
			own = make([]map[string]interface{}, len(groups))
		}
		own[i] = make(map[string]interface{})
	}
	if own != nil {
		return r.parseDatumGroupsWithOutputs(groups, own, data, dvars)
	}
	if !r.finishAfterAll && !(r.writesVars && r.runtimeFunctions != nil && len(r.runtimeFunctions.Group) > 0) {
		for _, group := range groups {
			finish, _, err := r.matchGroup(group, data, dvars)
			if err != nil {
				return nil, fmt.Errorf("failed to parse group %s: %w", group.Name, err)
			}
			if err := r.raised.get(); err != nil {
				return nil, err
			}
			if finish == nil {
				continue
			}
			if _, err := r.finishGroup(finish); err != nil {
				return nil, fmt.Errorf("failed to parse group %s: %w", group.Name, err)
			}
			if err := r.raised.get(); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	finishes := make([]groupFinish, len(groups))
	for i, group := range groups {
		finish, _, err := r.matchGroup(group, data, dvars)
		if err != nil {
			return nil, fmt.Errorf("failed to parse group %s: %w", group.Name, err)
		}
		if err := r.raised.get(); err != nil {
			return nil, err
		}
		finishes[i] = finish
	}
	r.runDefaultVars = make(map[string]interface{}, len(r.recordedVars))
	for k, v := range r.recordedVars {
		r.runDefaultVars[k] = v
	}
	r.runDefaultDatumVars = make(map[string]interface{}, len(dvars))
	for k, v := range dvars {
		r.runDefaultDatumVars[k] = v
	}
	defer func() { r.runDefaultVars, r.runDefaultDatumVars = nil, nil }()
	for i, group := range groups {
		if finishes[i] == nil {
			continue
		}
		// Each finished group's matches are dropped once its records
		// are made.
		finish := finishes[i]
		finishes[i] = nil
		if _, err := r.finishGroup(finish); err != nil {
			return nil, fmt.Errorf("failed to parse group %s: %w", group.Name, err)
		}
		if err := r.raised.get(); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// parseDatumGroupsWithOutputs is parseDatumGroups for a datum some of
// whose groups have group-specific outputs; own holds those groups'
// results maps (nil for the others). As in TTP's parse, every group is
// matched first, in order, then the records of the groups without outputs
// are made, then each group with outputs makes its records in its own map,
// which its outputs run on.
func (r *Runtime) parseDatumGroupsWithOutputs(groups []*compiler.CompiledGroup, own []map[string]interface{}, data string, dvars map[string]interface{}) ([]interface{}, error) {
	main := r.treeResults
	defer func() { r.treeResults = main }()
	finishes := make([]groupFinish, len(groups))
	matched := make([]bool, len(groups))
	for i, group := range groups {
		// A group with children saves into the results map it was
		// matched with (parseTree), so that is its own map.
		r.treeResults = main
		if own[i] != nil {
			r.treeResults = own[i]
			if r.smObs != nil {
				r.smObs.ownResults(group, own[i])
			}
		}
		finish, m, err := r.matchGroup(group, data, dvars)
		if err != nil {
			return nil, fmt.Errorf("failed to parse group %s: %w", group.Name, err)
		}
		if err := r.raised.get(); err != nil {
			return nil, err
		}
		finishes[i], matched[i] = finish, m
	}
	r.runDefaultVars = make(map[string]interface{}, len(r.recordedVars))
	for k, v := range r.recordedVars {
		r.runDefaultVars[k] = v
	}
	r.runDefaultDatumVars = make(map[string]interface{}, len(dvars))
	for k, v := range dvars {
		r.runDefaultDatumVars[k] = v
	}
	defer func() { r.runDefaultVars, r.runDefaultDatumVars = nil, nil }()
	finish := func(i int) error {
		if finishes[i] == nil {
			return nil
		}
		f := finishes[i]
		finishes[i] = nil
		if _, err := r.finishGroup(f); err != nil {
			return fmt.Errorf("failed to parse group %s: %w", groups[i].Name, err)
		}
		return r.raised.get()
	}
	r.treeResults = main
	for i := range groups {
		if own[i] == nil {
			if err := finish(i); err != nil {
				return nil, err
			}
		}
	}
	var items []interface{}
	for i, group := range groups {
		if own[i] == nil {
			continue
		}
		r.treeResults = own[i]
		// TTP's make_results saves the <vars name> tags in each group
		// output's results map too, when the group matched (#264).
		r.datumVarsPending = r.saveDatumVars != nil
		if err := finish(i); err != nil {
			return nil, err
		}
		// The group's results are saved; its outputs replace them.
		r.checkYANGCounts(own[i])
		r.checkAfterSave(own[i])
		r.checkNullKeys()
		// TTP adds an item for a group whose patterns matched, even when
		// its records were all filtered out.
		if !matched[i] && len(own[i]) == 0 {
			continue
		}
		item, err := r.runOutputs(r.groupOutputs[group], own[i], r.outputVars)
		if err != nil {
			return nil, fmt.Errorf("failed to process output functions: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

// initSourceMapInputs gives every input an InputSourceMap with one
// unmatched LineMapping per line of its data.
func initSourceMapInputs(sourceMap *SourceMap, datums []inputDatum) {
	for _, d := range datums {
		lines := strings.Split(d.data, "\n")
		inputSourceMap := &InputSourceMap{Lines: make([]*LineMapping, len(lines)), File: d.file, data: d.data}
		for i := range lines {
			inputSourceMap.Lines[i] = &LineMapping{
				LineNumber: i,
				Matches:    make([]*MatchMapping, 0),
			}
		}
		sourceMap.Inputs[d.key] = inputSourceMap
	}
}

// builtinAttrGroupFunctions are the group functions parseGroup applies when
// given as group attributes (compiler.BuiltinAttrGroupFunctions).
var builtinAttrGroupFunctions = compiler.BuiltinAttrGroupFunctions

// nonFunctionGroupAttrs are group attributes parseGroup never treats as a
// custom group function.
var nonFunctionGroupAttrs = compiler.NonFunctionGroupAttrs

func isBuiltinAttrGroupFunc(name string) bool {
	for _, b := range builtinAttrGroupFunctions {
		if name == b {
			return true
		}
	}
	return false
}

// customAttrGroupFunctions returns, sorted, the attributes of group that
// parseGroup applies as custom group functions: with compile-time or
// per-parse group functions present, any other attribute that names a group
// function. The compiler's streamability check can't see these, so
// ParseStream rejects them itself (#130).
func (r *Runtime) customAttrGroupFunctions(group *compiler.CompiledGroup) []string {
	if group.Attributes == nil || !(r.runtimeFunctions != nil && r.runtimeFunctions.Group != nil || r.compileFunctions != nil && r.compileFunctions.Group != nil) {
		return nil
	}
	var names []string
	for attrName := range group.Attributes {
		if nonFunctionGroupAttrs[attrName] {
			continue
		}
		if isBuiltinAttrGroupFunc(attrName) {
			continue
		}
		if _, ok := r.getGroupFunc(attrName); ok {
			names = append(names, attrName)
		}
	}
	sort.Strings(names)
	return names
}

// PendingOutputs are a template's outputs that a parse with
// ParseOptions.DeferOutputs left to run.
type PendingOutputs struct {
	run     *Runtime
	outputs []*compiler.CompiledOutput
	vars    map[string]interface{}
	done    bool
}

// Run runs the outputs, in order, on results, the results the parse
// returned, and returns what the last one returns. lookup is what the
// deepdiff output function's template_before reads, and current, when
// not nil, is called with the results before each output runs, as Python
// TTP's template.results holds them while its outputs run. Run (or
// Discard) must be called once.
func (p *PendingOutputs) Run(results interface{}, lookup TemplateResults, current func(results interface{})) (interface{}, error) {
	defer p.Discard()
	p.run.templateResults = lookup
	p.run.outputCurrent = current
	out, err := p.run.runOutputs(p.outputs, results, p.vars)
	p.run.outputCurrent = nil
	if err != nil {
		return nil, fmt.Errorf("failed to process output functions: %w", err)
	}
	return out, nil
}

// Discard drops what the parse kept for the outputs, without running
// them.
func (p *PendingOutputs) Discard() {
	if !p.done {
		p.done = true
		p.run.dictOrders.forget()
	}
}

// RunOutputs runs outputs, in order, on results, as the template's own
// outputs run at the end of a parse, with the template's macros, lookups
// and functions and vars (merged with options as a parse merges them):
// Python TTP's result(**kwargs), whose outputter runs on a template's
// results with the template's macros.
func (r *Runtime) RunOutputs(outputs []*compiler.CompiledOutput, results interface{}, vars map[string]interface{}, options *ParseOptions) (interface{}, error) {
	if r.blockErr != nil {
		return nil, r.blockErr
	}
	run := r.beginParse()
	vars = run.applyParseOptions(vars, options)
	if run.releaseParse != nil {
		defer run.releaseParse()
	}
	run.outputVars = vars
	return run.runOutputs(outputs, results, vars)
}
