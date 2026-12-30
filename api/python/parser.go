// Package python is the stateful parser behind gottp.PythonParser, which
// works as Python TTP's ttp class (ttp/ttp.py) does.
package python

import (
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/input"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/sandbox"
	"github.com/roc-ops/gottp/internal/variable"
)

// Names Python TTP's ttp class gives by default.
const (
	// DefaultInputName is the name of an input added without one.
	DefaultInputName = "Default_Input"
	// RootTemplateName is the name of a template added without one and
	// without a name attribute, and the template an input is added to by
	// default.
	RootTemplateName = "_root_template_"
	// AllTemplates, as a template name an input is added to or cleared
	// from, names every template.
	AllTemplates = "_all_"
)

// Parser is a stateful parser that works as Python TTP's ttp class does:
// each template keeps its own inputs, variables, lookups and results.
//
//   - An input is added to the templates already added whose name is the
//     one given (RootTemplateName by default; AllTemplates for every one),
//     as TTP's add_input adds it, so an input added before any template,
//     or to a name no template has, is parsed by none.
//   - Variables added before a template is added are that template's
//     defaults, which its <vars> override; variables added after override
//     its <vars>, as TTP's add_vars does.
//   - A lookup is added to the templates already added, and overrides a
//     template's <lookup> of the name, as TTP's add_lookup does.
//   - Each Parse adds every input's results to the template's results, as
//     TTP's form_results does, until ClearResult (a template with
//     results="per_template" keeps the last parse's results only).
type Parser struct {
	templates []*parserTemplate
	// dictOrder is the key order of the dict dictionary returned last
	// (keyorder.Table.SetOnly): concurrent reads of the results record
	// into it under its lock.
	dictOrder *keyorder.Table
	// vars are the variables added (Options.Vars and AddVars), which a
	// template added later starts with: TTP's ttp.vars.
	vars map[string]interface{}
	// functions are the functions AddFunctions added, given to every
	// parse; nil for none.
	functions *compiled.RuntimeFunctions
	// warnings are the parser's own warnings (GetWarnings).
	warnings []string
	// compiledTemplates are the templates added, as compiled, whose
	// warnings GetWarnings gives.
	compiledTemplates []*compiler.CompiledTemplate
	// sandbox is Options.Sandbox.
	sandbox bool
	// basePath is Options.BasePath.
	basePath string
	// intKeys is Options.DynamicPathKeyToInt.
	intKeys bool
}

// Options are the options of NewParserWithOptions.
type Options struct {
	// Sandbox turns off every side effect a template could cause, for
	// templates from an untrusted source, as gottp.CompileOptions.Sandbox
	// does: AddTemplate reads its argument only as template text, never
	// as a path, AddInput takes its data only as text, AddLookup refuses
	// Include, Result refuses a returner other than "self", and a template
	// that would read or write files, send packets or print
	// fails to add (or, for what shows only when it runs, to parse).
	Sandbox bool
	// Vars are variables for every template added: Python TTP's
	// ttp(vars=...), the same as AddVars before the first AddTemplate.
	Vars map[string]interface{}
	// BasePath is the base_path of every template added that has no
	// base_path attribute: Python TTP's ttp(base_path=...). Like a
	// template's own base_path, it goes before each <input> url and group
	// input= path, joined as text (base_path + url). A template's child
	// <template>s get it from their parent.
	BasePath string
	// DynamicPathKeyToInt is Python TTP's
	// ttp(dynamic_path_key_to_int=True): each template records the result
	// path keys TTP makes ints (compiled.ParseOptions.IntKeys).
	DynamicPathKeyToInt bool
}

// TemplateOptions are the options of AddTemplateWithOptions: the
// template_name and filters of Python TTP's add_template.
type TemplateOptions struct {
	// Name is the template's name when it has no name attribute;
	// RootTemplateName when empty. Child <template>s are named by their
	// own name attribute, or else their index.
	Name string
	// Filters, when not empty, lists the names of the templates to load:
	// a template whose name isn't one of them loads no groups, inputs,
	// outputs or lookups, so it gives an empty result for each input;
	// and of its child <template>s only those whose name attribute is one
	// of them are loaded. When none is, the template is loaded without
	// its children.
	Filters []string
}

// InputOptions are the options of AddInputWithOptions and SetInput: the
// input_name, template_name and groups of Python TTP's add_input.
type InputOptions struct {
	// InputName is the input's name; DefaultInputName when empty.
	InputName string
	// TemplateName names the templates to add the input to: those with
	// the name, or every template for AllTemplates. RootTemplateName
	// when empty.
	TemplateName string
	// Groups are the names of the top-level groups that parse the input;
	// every group when empty (TTP's ["all"]).
	Groups []string
}

// LookupOptions are the options of AddLookup: the text_data, include,
// load and key of Python TTP's add_lookup.
type LookupOptions struct {
	// TextData is the lookup table's text.
	TextData string
	// Include is the path of a file to load the table from, absolute or
	// relative to the working directory, or inside TTP_TEMPLATES_DIR.
	Include string
	// Load is the loader: python (the default), yaml, json, ini or csv.
	Load string
	// Key is the column csv keys the table by; the first when empty.
	Key string
}

// ResultOptions are the options of ResultWithOptions: the templates,
// structure and output keyword arguments of Python TTP's result.
type ResultOptions struct {
	// Templates, when not empty, are the names of the templates whose
	// results to return.
	Templates []string
	// Structure is "list" (the default), "dictionary" or "flat_list".
	Structure string
	// Format, Returner and Functions, and any other output attribute in
	// Attributes, run an output on each template's results, as an
	// <output> tag with those attributes does; returner is "self" unless
	// given. With none of them the results are returned as they are.
	Format    string
	Returner  string
	Functions string
	// Attributes are other <output> attributes (path, headers, ...).
	Attributes map[string]string
}

// parserTemplate is one template a parse runs, with its inputs, variables,
// lookups and results (Python TTP's _template_class): an added template,
// or one child template of an added template with child <template>s.
type parserTemplate struct {
	name      string
	compiled  *compiler.CompiledTemplate
	pipelines *compiled.PipelineCache
	// own is set for a root template's own tags, which Python TTP doesn't
	// parse (compiled.ChildTemplate.Own).
	own bool
	// inputs are the inputs added to the template, in order.
	inputs []compiled.Input
	// clearedInputs is set once ClearInput clears the template's inputs,
	// which drops its <input> tags' data too (compiled.ParseOptions).
	clearedInputs bool
	// varsBefore are the parser's variables when the template was added,
	// which the template's <vars> override; varsAfter are those added
	// after, which override its <vars>.
	varsBefore, varsAfter map[string]interface{}
	// knownGetters are the custom variable getters AddFunctions had added
	// when the template was added: the only custom getters the template
	// has, as Python TTP's template picks its getters when it is created
	// (#400).
	knownGetters map[string]bool
	// lookups are the lookups AddLookup added to the template.
	lookups map[string]map[string]interface{}
	// lookupOrders is the written key order of each of lookups, which
	// rlookup and gpvlookup take their keys in (#370).
	lookupOrders map[string]compiled.LookupKeyOrder
	// results are the template's results, after its outputs; formed are
	// they before its outputs, which the next parse adds to.
	results interface{}
	formed  []interface{}
	// lookupFormed are the template's results before its outputs, as
	// another template's lookup(template=...) reads them (#306).
	lookupFormed interface{}
	// intKeys are the int keys of the template's results, with
	// Options.DynamicPathKeyToInt; nil without.
	intKeys *compiled.IntKeys
	// keyOrder is the key order of the dicts of the template's results
	// (#414).
	keyOrder *keyorder.Table
}

// NewParser creates a new Python-compatible parser
func NewParser() *Parser {
	return NewParserWithOptions(nil)
}

// compileOptions are the compiler options of a template or output the
// parser compiles: with Options.Sandbox, the Sandbox's memory limits
// bound its <vars> and <lookup> bodies (#929), as gottp's
// CompileTemplateWithOptions bounds them.
func (p *Parser) compileOptions() compiler.Options {
	l := macro.ResolveLimits(p.sandbox)
	return compiler.Options{Sandbox: p.sandbox, Custom: p.customFunction, Alloc: l.ParseAlloc, Memory: l.ParseMemory}
}

// policy is the parser's side-effect policy (Options.Sandbox).
func (p *Parser) policy() sandbox.Policy {
	return sandbox.Policy{Enabled: p.sandbox}
}

// NewParserWithOptions creates a new Python-compatible parser with
// options; nil options are NewParser's.
func NewParserWithOptions(options *Options) *Parser {
	p := &Parser{vars: make(map[string]interface{}), dictOrder: keyorder.New()}
	if options != nil {
		p.sandbox = options.Sandbox
		p.basePath = options.BasePath
		p.intKeys = options.DynamicPathKeyToInt
		maps.Copy(p.vars, options.Vars)
	}
	return p
}

// AddTemplate is AddTemplateWithOptions with no options: the template is
// named RootTemplateName unless it has a name attribute.
func (p *Parser) AddTemplate(template string) error {
	return p.AddTemplateWithOptions(template, nil)
}

// AddTemplateWithOptions adds a template to the parser. As Python TTP's
// add_template does, it reads template as the path of a template file
// when one is there (parser.ReadTemplateFile: a path absolute or relative
// to the working directory, then one inside TTP_TEMPLATES_DIR), as the
// path of a directory of templates when one is there (each file in it is
// a template of its own, as below), and as template text otherwise. It
// compiles the template as gottp.CompileTemplate does
// (compiler.CompileText). Template text from an untrusted source is not
// safe here, nor in gottp.CompileTemplate: its <extend template=...>,
// <vars include=...>, <lookup include=...>, <input url=...> and group
// input= read any file the process can, and the text can show in errors,
// warnings and results. A parser made with Options.Sandbox reads template
// only as template text, and refuses those reads and the template's other
// side effects; it fails with an error matching sandbox.ErrDisallowed for
// a template that looks like a path (looksLikePath), which it doesn't
// read. A template with child <template>s adds each child as a template
// of its own, as Python TTP's add_template does (compiled.ChildTemplates):
// each gets its own item in Result. A root with groups of its own adds its
// own tags too, whose results Result gives after every template's.
//
// A directory adds each file in it (not its subdirectories) as a template,
// whatever its name: hidden files and files of any extension too, as in
// Python TTP. Python TTP takes them in os.listdir's order, which is the
// file system's; gottp sorts them by name. A file that fails to compile
// fails the call, and adds no template from the directory.
//
// The template starts with the parser's variables (AddVars) as defaults,
// which its <vars> override. Inputs and lookups added before it are not
// its own.
func (p *Parser) AddTemplateWithOptions(template string, options *TemplateOptions) error {
	var opts TemplateOptions
	if options != nil {
		opts = *options
	}
	if opts.Name == "" {
		opts.Name = RootTemplateName
	}
	if p.sandbox {
		if looksLikePath(template) {
			return fmt.Errorf("%w: pass the template's text, as a parser made with Options.Sandbox reads its argument only as template text", &sandbox.Error{What: fmt.Sprintf("AddTemplate(%q) gives a path to read the template from", template)})
		}
		templates, err := p.compileTemplate(template, opts)
		if err != nil {
			return err
		}
		p.addTemplates(templates)
		return nil
	}
	templateText := template
	content, found, err := parser.ReadTemplateFile(p.policy(), template)
	switch {
	case err != nil:
		return fmt.Errorf("template file %q: %w", template, err)
	case found:
		templateText = content
	case p.isTemplateDir(template):
		return p.addTemplateDir(template, opts)
	case p.isTemplatesDirDir(template):
		// Python TTP looks for a directory only as given, so it reads
		// the path as template text.
		return fmt.Errorf("template %q is a directory inside TTP_TEMPLATES_DIR: Python TTP loads a directory of templates only from a path absolute or relative to the working directory, and reads this one as template text; give the directory's path", template)
	case strings.HasPrefix(template, "ttp://"):
		// Python TTP reads it from the ttp_templates package.
		return fmt.Errorf("template %q: no file at path %q; gottp has no ttp_templates package, so it looks for the path without \"ttp://\" as a file", template, strings.TrimPrefix(template, "ttp://"))
	}
	templates, err := p.compileTemplate(templateText, opts)
	if err != nil {
		return err
	}
	p.addTemplates(templates)
	return nil
}

// addTemplates adds templates to the parser, each starting with the
// parser's variables, as Python TTP's _template_class gets ttp_vars.
func (p *Parser) addTemplates(templates []*parserTemplate) {
	known := make(map[string]bool)
	if p.functions != nil {
		for name := range p.functions.Variable {
			known[name] = true
		}
	}
	for _, t := range templates {
		t.varsBefore = maps.Clone(p.vars)
		t.knownGetters = known
		t.results = []interface{}{}
		if p.intKeys {
			t.intKeys = compiled.NewIntKeys()
		}
		t.keyOrder = keyorder.New()
	}
	p.templates = append(p.templates, templates...)
}

// looksLikePath reports whether template, given to a parser made with
// Options.Sandbox, is most likely a path to a template rather than its
// text: one line with no tag and no match variable that has a path
// separator, ends in .ttp or .txt, or starts with "ttp://". As template
// text it would parse to nothing. It looks at the text only, never at the
// file system, so the answer says nothing about which files exist.
func looksLikePath(template string) bool {
	t := strings.TrimSpace(template)
	if t == "" || strings.ContainsAny(t, "\r\n<>") || strings.Contains(t, "{{") {
		return false
	}
	lower := strings.ToLower(t)
	return strings.ContainsAny(t, `/\`) || strings.HasSuffix(lower, ".ttp") || strings.HasSuffix(lower, ".txt") ||
		strings.HasPrefix(lower, "ttp://")
}

// compileTemplate compiles template text into the templates a parse runs:
// the template, or each of its child templates (and its own tags), with
// opts' name and filters applied as Python TTP's _template_class applies
// them.
func (p *Parser) compileTemplate(templateText string, opts TemplateOptions) ([]*parserTemplate, error) {
	// TTP builds the template with the parser's variables, so a match
	// variable's chain() can name them (#357).
	copts := p.compileOptions()
	copts.Vars, copts.BasePath = maps.Clone(p.vars), p.basePath
	ct, err := compiler.CompileTextWithOptions(templateText, copts)
	if err != nil {
		return nil, err
	}
	p.compiledTemplates = append(p.compiledTemplates, ct)
	name := ct.Name
	if name == "" || name == RootTemplateName {
		name = opts.Name
	}
	if len(opts.Filters) > 0 && !slices.Contains(opts.Filters, name) {
		// TTP loads nothing of a template its filters don't name.
		empty, err := compiler.CompileText("")
		if err != nil {
			return nil, err
		}
		return []*parserTemplate{{name: name, compiled: empty, pipelines: compiled.NewPipelineCache()}}, nil
	}
	if children := compiled.ChildTemplates(ct); children != nil {
		var templates []*parserTemplate
		var own *compiled.ChildTemplate
		for _, c := range children {
			if c.Own {
				own = c
				continue
			}
			if len(opts.Filters) > 0 && !slices.Contains(opts.Filters, c.Name) {
				continue
			}
			templates = append(templates, &parserTemplate{name: c.Name, compiled: c.Compiled, pipelines: c.Pipelines})
		}
		if len(templates) == 0 {
			// TTP keeps the root when no child is loaded: its own tags.
			if own != nil {
				return []*parserTemplate{{name: name, compiled: own.Compiled, pipelines: own.Pipelines}}, nil
			}
			empty, err := compiler.CompileText("")
			if err != nil {
				return nil, err
			}
			return []*parserTemplate{{name: name, compiled: empty, pipelines: compiled.NewPipelineCache()}}, nil
		}
		if own != nil {
			templates = append(templates, &parserTemplate{name: name, compiled: own.Compiled, pipelines: own.Pipelines, own: true})
		}
		return templates, nil
	}
	return []*parserTemplate{{name: name, compiled: ct, pipelines: compiled.NewPipelineCache()}}, nil
}

// customFunction reports whether AddFunctions added a function of the name
// in scope, for the compiler (compiler.Options.Custom).
func (p *Parser) customFunction(scope compiler.Scope, name string) bool {
	f := p.functions
	if f == nil {
		return false
	}
	var ok bool
	switch scope {
	case compiler.ScopeMatch:
		_, ok = f.Match[name]
	case compiler.ScopeGroup:
		_, ok = f.Group[name]
	case compiler.ScopeOutput:
		_, ok = f.Output[name]
	case compiler.ScopeInput:
		_, ok = f.Input[name]
	case compiler.ScopeFormatter:
		_, ok = f.Formatter[name]
		if !ok {
			_, ok = f.Output[name]
		}
	case compiler.ScopeReturner:
		_, ok = f.Returner[name]
	case compiler.ScopeVariable:
		_, ok = f.Variable[name]
	case compiler.ScopeMacro:
		_, ok = f.Macro[name]
	}
	return ok
}

// addTemplateDir adds each file in the directory dir as a template, in
// name order, as Python TTP's load_files(read=True) reads a directory.
func (p *Parser) addTemplateDir(dir string, opts TemplateOptions) error {
	files, err := input.ListDir(p.policy(), dir, nil, nil)
	if err != nil {
		return fmt.Errorf("template directory %q: %w", dir, err)
	}
	var templates []*parserTemplate
	for _, f := range files {
		b, err := p.policy().ReadFile(f)
		if err != nil {
			return fmt.Errorf("template directory %q: %w", dir, err)
		}
		t, err := p.compileTemplate(string(b), opts)
		if err != nil {
			return fmt.Errorf("template file %q: %w", f, err)
		}
		templates = append(templates, t...)
	}
	p.addTemplates(templates)
	return nil
}

// isTemplateDir reports whether template, a one-line string, names a
// directory, absolute or relative to the working directory.
func (p *Parser) isTemplateDir(template string) bool {
	if template == "" || strings.ContainsAny(template, "\r\n") {
		return false
	}
	info, err := p.policy().Stat(template)
	return err == nil && info.IsDir()
}

// isTemplatesDirDir reports whether template, a one-line relative path,
// names a directory inside TTP_TEMPLATES_DIR.
func (p *Parser) isTemplatesDirDir(template string) bool {
	dir := p.policy().Getenv("TTP_TEMPLATES_DIR")
	if dir == "" || template == "" || filepath.IsAbs(template) || strings.ContainsAny(template, "\r\n") {
		return false
	}
	info, err := p.policy().Stat(filepath.Join(dir, template))
	return err == nil && info.IsDir()
}

// AddInput is AddInputWithOptions with the input name inputName
// (DefaultInputName when empty) and the other options' defaults: the
// input is added to the templates named RootTemplateName.
func (p *Parser) AddInput(data, inputName string) error {
	return p.AddInputWithOptions(data, &InputOptions{InputName: inputName})
}

// AddInputWithOptions adds data as an input to the templates already
// added whose name is options.TemplateName, as Python TTP's add_input
// does. Data added under an input name a template already has is parsed
// after the earlier data of that name, unless it is the same text (or
// file), which is parsed once; the groups of a name's inputs add up.
//
// As in Python TTP, data that is the path of a file (absolute or relative
// to the working directory, or else inside TTP_TEMPLATES_DIR) adds the
// file's text, and the path of a directory adds the text of each file in
// it (not its subdirectories), sorted by name, each a datum of its own;
// getfilename gives the file's path. Other data is text. So data from an
// untrusted source can read any file the process can, which can show in
// the results. A parser made with Options.Sandbox takes data only as
// text and never looks at the file system.
//
// The input goes only to templates added before it: with none added, or
// none of the name, nothing parses it, and GetWarnings says so.
func (p *Parser) AddInputWithOptions(data string, options *InputOptions) error {
	in, err := p.inputData(data, options)
	if err != nil {
		return err
	}
	if !p.bindInput(in, inputOptions(options)) {
		return fmt.Errorf("%w: %s", ErrInputNotBound, p.warnings[len(p.warnings)-1])
	}
	return nil
}

// ErrInputNotBound is the error AddInputWithOptions wraps when the input
// goes to no template (the warning GetWarnings also gives).
var ErrInputNotBound = errors.New("input added to no template")

// bindInput adds in to the templates opts.TemplateName names, and
// reports whether any took it (else it adds a warning).
func (p *Parser) bindInput(in []compiled.Input, opts InputOptions) bool {
	if len(p.templates) == 0 {
		p.warnings = append(p.warnings, "AddInput: no templates to add the input to, add templates first (Python TTP: \"ttp.add_input: no TTP templates to associate input data with, load template(s) first.\")")
		return false
	}
	added := false
	for _, t := range p.templates {
		if opts.TemplateName == AllTemplates || t.name == opts.TemplateName {
			t.inputs = append(t.inputs, in...)
			added = true
		}
	}
	if !added {
		p.warnings = append(p.warnings, fmt.Sprintf("AddInput: no template is named %q, so the input %q is added to none (give the template's name, or AllTemplates)", opts.TemplateName, opts.InputName))
	}
	return added
}

// inputOptions returns options with their defaults filled in.
func inputOptions(options *InputOptions) InputOptions {
	var opts InputOptions
	if options != nil {
		opts = *options
	}
	if opts.InputName == "" {
		opts.InputName = DefaultInputName
	}
	if opts.TemplateName == "" {
		opts.TemplateName = RootTemplateName
	}
	return opts
}

// maxPathLen bounds the data inputData looks for as a path: Python TTP
// looks at its first 5000 characters only.
const maxPathLen = 4096

// inputData returns the inputs data adds (see AddInputWithOptions): one
// for text or a file, one per file for a directory.
func (p *Parser) inputData(data string, options *InputOptions) ([]compiled.Input, error) {
	opts := inputOptions(options)
	text := []compiled.Input{{Name: opts.InputName, Data: data, Groups: opts.Groups}}
	if p.sandbox || data == "" || len(data) > maxPathLen || strings.ContainsAny(data, "\r\n\x00") {
		return text, nil
	}
	files, found, err := input.ListFiles(p.policy(), data, nil, nil)
	if errors.Is(err, input.ErrNoFileSystem) || (err == nil && !found) {
		return text, nil
	}
	if err != nil {
		return nil, fmt.Errorf("input %q: %w", data, err)
	}
	ins := make([]compiled.Input, 0, len(files))
	for _, f := range files {
		s, err := input.ReadTextFile(p.policy(), f)
		if err != nil {
			return nil, fmt.Errorf("input %q: %w", data, err)
		}
		ins = append(ins, compiled.Input{Name: opts.InputName, Data: s, File: f, Groups: opts.Groups})
	}
	return ins, nil
}

// SetInput replaces the inputs of the templates named
// options.TemplateName with data: ClearInput, then AddInputWithOptions,
// as Python TTP's set_input does.
func (p *Parser) SetInput(data string, options *InputOptions) error {
	in, err := p.inputData(data, options)
	if err != nil {
		return err
	}
	opts := inputOptions(options)
	p.ClearInput(opts.TemplateName)
	p.bindInput(in, opts)
	return nil
}

// AddVars adds variables, as Python TTP's add_vars does: to every template
// added, where they override the template's <vars>, and to the defaults
// of every template added later, whose <vars> override them.
func (p *Parser) AddVars(vars map[string]interface{}) {
	if p.vars == nil {
		p.vars = make(map[string]interface{})
	}
	maps.Copy(p.vars, vars)
	for _, t := range p.templates {
		if t.varsAfter == nil {
			t.varsAfter = make(map[string]interface{})
		}
		maps.Copy(t.varsAfter, vars)
	}
}

// AddLookup adds the lookup table name to every template added, as Python
// TTP's add_lookup does: it replaces a template's <lookup> of the name. A
// template added later doesn't get it. The table is loaded as a <lookup>
// tag's body is (options.Load, python by default), from options.TextData
// and the file options.Include names. A parser made with Options.Sandbox
// refuses Include.
func (p *Parser) AddLookup(name string, options *LookupOptions) error {
	var opts LookupOptions
	if options != nil {
		opts = *options
	}
	if opts.Load == "" {
		opts.Load = "python"
	}
	var included []string
	if opts.Include != "" {
		policy := p.policy().For(fmt.Sprintf("AddLookup(%q) with Include reads a file", name))
		content, found, err := parser.ReadTemplateFile(policy, opts.Include)
		if err != nil {
			return fmt.Errorf("lookup %q include %q: %w", name, opts.Include, err)
		}
		if !found {
			return fmt.Errorf("lookup %q include %q: no such file", name, opts.Include)
		}
		included = []string{content}
	}
	loader := variable.NewLoader()
	l := macro.ResolveLimits(p.sandbox)
	loader.Mem = memlimit.Start(l.ParseAlloc, l.ParseMemory, func(error) {})
	defer loader.Mem.Stop()
	table, err := loader.LoadTag(opts.TextData, included, opts.Load, opts.Key)
	p.warnings = append(p.warnings, loader.Warnings...)
	if err != nil {
		return fmt.Errorf("lookup %q: %w", name, err)
	}
	order := compiled.LookupKeyOrder{Sub: loader.KeyOrder(table), Top: loader.TopKeyOrder(table)}
	for _, t := range p.templates {
		if t.lookups == nil {
			t.lookups = make(map[string]map[string]interface{})
			t.lookupOrders = make(map[string]compiled.LookupKeyOrder)
		}
		t.lookups[name] = table
		t.lookupOrders[name] = order
	}
	return nil
}

// AddFunctions adds custom functions, which every parse can call, as
// Python TTP's add_function adds one. A function of a name already added
// in its scope replaces it. A function added before a template is added
// is also known when the template compiles, so it can replace a built-in
// that Options.Sandbox refuses.
func (p *Parser) AddFunctions(fns *compiled.RuntimeFunctions) {
	if fns == nil {
		return
	}
	if p.functions == nil {
		p.functions = &compiled.RuntimeFunctions{}
	}
	f := p.functions
	f.Match = mergeFuncs(f.Match, fns.Match)
	f.Group = mergeFuncs(f.Group, fns.Group)
	f.Output = mergeFuncs(f.Output, fns.Output)
	f.Input = mergeFuncs(f.Input, fns.Input)
	f.Macro = mergeFuncs(f.Macro, fns.Macro)
	f.Formatter = mergeFuncs(f.Formatter, fns.Formatter)
	f.Returner = mergeFuncs(f.Returner, fns.Returner)
	f.Variable = mergeFuncs(f.Variable, fns.Variable)
}

func mergeFuncs[F any](dst, src map[string]F) map[string]F {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]F, len(src))
	}
	maps.Copy(dst, src)
	return dst
}

// Parse parses each template's inputs with it, as Python TTP's parse
// does, and adds their results to the template's (see Parser). With
// results="per_input" a template's result has one item per datum, in
// Python TTP's order: the template's <input> tags first, then each input
// name in the order it was first added (compiled.Runtime.ParseInputs). A
// template's outputs run on all its results, those of earlier parses
// included. Every template is parsed before any template's outputs run,
// as in Python TTP, so a deepdiff template_before can name any template
// (compiled.DeferredTemplates).
//
// When a template's parse or output fails, the templates TTP's parse had
// stored results for keep them, as in TTP: those parsed before it, with
// their outputs run when an output failed, and on an output's error every
// template. A template whose parse failed keeps its results from before
// this parse; TTP's has the inputs it parsed before the error.
func (p *Parser) Parse() error {
	// Every template's parse shares one global_vars, as TTP's templates
	// share _ttp_["global_vars"] (#339).
	globalVars := make(map[string]interface{})
	// Every template is parsed before any template's outputs run, as in
	// Python TTP (#303). A template not parsed yet has [] as its results.
	names := make([]string, len(p.templates))
	for i, t := range p.templates {
		names[i] = t.name
	}
	deferred := compiled.NewDeferredTemplates(names, func(j int) interface{} {
		if r := p.templates[j].results; r != nil {
			return r
		}
		return []interface{}{}
	})
	defer deferred.Discard()
	formed := make([]interface{}, len(p.templates))
	// Copy a template's results before its outputs run only when a
	// lookup(template=...) reads them (#306).
	reads := false
	for _, t := range p.templates {
		reads = reads || t.compiled.ReadsTemplateResults
	}
	for _, t := range p.templates {
		if t.compiled.ResultsMethod != "per_input" {
			// This parse's results replace the last parse's.
			t.keyOrder = keyorder.New()
		}
	}
	// A template's lookup(template=...) and deepdiff read the other
	// templates' results, in their order.
	tables := make([]*keyorder.Table, len(p.templates))
	for i, t := range p.templates {
		tables[i] = t.keyOrder
	}
	for _, t := range p.templates {
		t.keyOrder.SetParents(tables...)
	}
	for i, t := range p.templates {
		runtime := compiled.NewRuntimeWithCache(t.compiled, nil, t.pipelines)
		opts := p.parseOptions(i)
		opts.GlobalVars = globalVars
		if t.compiled.ResultsMethod == "per_input" {
			opts.PriorResults = t.formed
		}
		opts.FormedResults = func(r interface{}) {
			formed[i] = r
			t.lookupFormed = r
			if reads {
				t.lookupFormed = runtime.KeepFormed(r, t.keyOrder)
			}
		}
		deferred.SetParseOptions(i, opts)
		result, err := runtime.ParseInputs(t.inputs, p.templateVars(t), opts)
		if err != nil {
			p.keepResults(deferred.Results(), formed, i)
			return fmt.Errorf("failed to parse with template: %w", err)
		}
		deferred.Parsed(i, result)
	}
	_, _, err := deferred.RunOutputs()
	p.keepResults(deferred.Results(), formed, len(p.templates))
	if err != nil {
		return fmt.Errorf("failed to parse with template: %w", err)
	}
	return nil
}

// keepResults stores the results of the first n templates, which Parse
// parsed: results are their results now, formed those their parses
// formed. Each template's key order then keeps only the maps those hold
// (#414): not a dict a macro replaced, a dropped record, or the results
// an output replaced.
func (p *Parser) keepResults(results, formed []interface{}, n int) {
	for i, t := range p.templates[:n] {
		t.results = results[i]
		t.formed, _ = formed[i].([]interface{})
		t.keyOrder.Retain(t.results, t.formed, t.lookupFormed)
	}
}

// parseOptions returns the options template i parses with.
func (p *Parser) parseOptions(i int) *compiled.ParseOptions {
	t := p.templates[i]
	return &compiled.ParseOptions{
		Lookups:         t.lookups,
		LookupKeyOrders: t.lookupOrders,
		Functions:       p.functions,
		ClearedInputs:   t.clearedInputs,
		// Variables added after the template override its <vars> but
		// not its getters, which TTP picked when the template was added.
		LateVars:             t.varsAfter,
		KnownVariableGetters: t.knownGetters,
		IntKeys:              t.intKeys,
		KeyOrder:             t.keyOrder,
		// lookup(template=...) reads the first template of that name in
		// TTP's _templates (#306): an earlier one's results of this
		// parse, a per_input template's own results so far, or else the
		// results of the last parse (none before the first).
		LookupTemplates: func(name string) (interface{}, bool, bool) {
			for j, other := range p.templates {
				if other.own || other.name != name {
					continue
				}
				if j == i && other.compiled.ResultsMethod == "per_input" {
					return nil, true, true
				}
				return other.lookupFormed, false, true
			}
			return nil, false, false
		},
	}
}

// templateVars returns the variables to parse t with, which the parse
// puts over t's <vars>: the parser's variables when t was added, but not
// those t's <vars> sets. The variables added since go over them as
// ParseOptions.LateVars (parseOptions).
func (p *Parser) templateVars(t *parserTemplate) map[string]interface{} {
	vars := make(map[string]interface{}, len(t.varsBefore))
	for k, v := range t.varsBefore {
		if _, ok := t.compiled.Vars[k]; !ok {
			vars[k] = v
		}
	}
	return vars
}

// selected reports whether t is one of the templates names names (all
// templates when names is empty).
func selected(t *parserTemplate, names []string) bool {
	return len(names) == 0 || slices.Contains(names, t.name)
}

// Result returns parsing results, one item per template: Python TTP's
// result(), whose structure is "list". A template with child <template>s
// gives one item per child. The own results of root templates that have
// groups of their own, which Python TTP doesn't have, come after every
// other template's, so those keep TTP's positions.
func (p *Parser) Result() []interface{} {
	out, _ := p.list(nil, nil)
	return out
}

// list is Result for the templates names names, each template's results
// passed through run when it isn't nil.
func (p *Parser) list(names []string, run func(i int) (interface{}, error)) ([]interface{}, error) {
	out := make([]interface{}, 0, len(p.templates))
	var own []interface{}
	for i, t := range p.templates {
		if !selected(t, names) {
			continue
		}
		r := t.results
		if run != nil {
			var err error
			if r, err = run(i); err != nil {
				return nil, err
			}
		}
		if t.own {
			own = append(own, r)
			continue
		}
		out = append(out, r)
	}
	return append(out, own...), nil
}

// ResultDictionary returns parsing results keyed by template name: Python
// TTP's result(structure="dictionary"). A template's name is its name
// attribute (or the name it was added with, RootTemplateName by default);
// a child template without one is named by its index among its parent's
// child templates ("0", "1", ...). Of two templates with one name the
// later one's results are kept, as in TTP, except that a root template's
// own results, which TTP doesn't have, never replace another template's.
func (p *Parser) ResultDictionary() map[string]interface{} {
	m, _ := p.dictionary(nil, nil)
	return m
}

// dictionary is ResultDictionary for the templates names names, each
// template's results passed through run when it isn't nil.
func (p *Parser) dictionary(names []string, run func(i int) (interface{}, error)) (map[string]interface{}, error) {
	m := make(map[string]interface{}, len(p.templates))
	order := make([]string, 0, len(p.templates))
	for i, t := range p.templates {
		if !selected(t, names) {
			continue
		}
		if _, taken := m[t.name]; t.name == "" || (t.own && taken) {
			continue
		}
		r := t.results
		if run != nil {
			var err error
			if r, err = run(i); err != nil {
				return nil, err
			}
		}
		if _, ok := m[t.name]; !ok {
			order = append(order, t.name)
		}
		m[t.name] = r
	}
	// Reading the results changes nothing of the parser's but this
	// table, which is locked.
	p.dictOrder.SetOnly(m, order)
	return m, nil
}

// KeyOrder returns the key order of the dicts of the results (#414): each
// template's, and that of the dict ResultDictionary or
// ResultWithOptions("dictionary") returned last.
func (p *Parser) KeyOrder() []*keyorder.Table {
	tables := make([]*keyorder.Table, 0, len(p.templates)+1)
	for _, t := range p.templates {
		if t.keyOrder != nil {
			tables = append(tables, t.keyOrder)
		}
	}
	if p.dictOrder != nil {
		tables = append(tables, p.dictOrder)
	}
	return tables
}

// ResultWithOptions returns parsing results as Python TTP's result does:
// of the templates options.Templates names (every template when empty),
// in options.Structure, and run through an output when options give one
// (ResultOptions.Format and the others), as an <output> tag with those
// attributes runs, with the template's macros and functions. The result is
// a []interface{} for "list" and "flat_list" and a map[string]interface{}
// for "dictionary". "flat_list" joins each template's results into one
// list: a list's items (an item that is a list adds its items), or the
// result itself.
//
// The output may not do what Options.Sandbox refuses: a returner other
// than "self" fails then.
func (p *Parser) ResultWithOptions(options *ResultOptions) (interface{}, error) {
	var opts ResultOptions
	if options != nil {
		opts = *options
	}
	run, err := p.resultOutput(opts)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(opts.Structure) {
	case "", "list":
		return p.list(opts.Templates, run)
	case "dictionary":
		return p.dictionary(opts.Templates, run)
	case "flat_list":
		list, err := p.list(opts.Templates, run)
		if err != nil {
			return nil, err
		}
		return compiled.FlatList(list), nil
	default:
		return nil, fmt.Errorf("unknown result structure %q: want \"list\", \"dictionary\" or \"flat_list\"", opts.Structure)
	}
}

// resultOutput returns what runs opts' output on template i's results, or
// nil when opts give no output.
func (p *Parser) resultOutput(opts ResultOptions) (func(i int) (interface{}, error), error) {
	attrs := make(map[string]string, len(opts.Attributes)+3)
	maps.Copy(attrs, opts.Attributes)
	for k, v := range map[string]string{"format": opts.Format, "returner": opts.Returner, "functions": opts.Functions} {
		if v != "" {
			attrs[k] = v
		}
	}
	if len(attrs) == 0 {
		return nil, nil
	}
	if _, ok := attrs["returner"]; !ok {
		attrs["returner"] = "self"
	}
	keys := slices.Sorted(maps.Keys(attrs))
	var b strings.Builder
	b.WriteString("<output")
	for _, k := range keys {
		if !validAttrName(k) {
			return nil, fmt.Errorf("result output attribute %q is not a valid attribute name", k)
		}
		fmt.Fprintf(&b, ` %s="%s"`, k, xmlEscape(attrs[k]))
	}
	b.WriteString("/>")
	ct, err := compiler.CompileTextWithOptions(b.String(), p.compileOptions())
	if err != nil {
		return nil, fmt.Errorf("result output: %w", err)
	}
	return func(i int) (interface{}, error) {
		t := p.templates[i]
		runtime := compiled.NewRuntimeWithCache(t.compiled, nil, t.pipelines)
		o := p.parseOptions(i)
		// The output's own dicts that it doesn't return are dropped
		// from the template's key order.
		sess := t.keyOrder.Session()
		o.KeyOrder = sess
		r, err := runtime.RunOutputs(ct.Outputs, t.results, p.templateVars(t), o)
		if err != nil {
			sess.Sweep(nil)
			return nil, fmt.Errorf("result output: %w", err)
		}
		sess.Sweep(nil, r)
		return r, nil
	}, nil
}

// validAttrName reports whether name is a plain XML attribute name.
func validAttrName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '.')) {
			return false
		}
	}
	return true
}

// xmlEscape escapes s for a double-quoted XML attribute value.
func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// ClearInput clears the inputs of the templates names names (every
// template when names is empty, or names AllTemplates), as Python TTP's
// clear_input does: the inputs added, and the data of the template's
// <input> tags and group input= files, which no later parse reads.
func (p *Parser) ClearInput(names ...string) {
	all := len(names) == 0 || slices.Contains(names, AllTemplates)
	for _, t := range p.templates {
		if all || slices.Contains(names, t.name) {
			t.inputs = nil
			t.clearedInputs = true
		}
	}
}

// ClearResult clears the results of the templates names names (every
// template when names is empty), as Python TTP's clear_result does.
func (p *Parser) ClearResult(names ...string) {
	for _, t := range p.templates {
		if !selected(t, names) {
			continue
		}
		t.formed = nil
		if t.intKeys != nil {
			t.intKeys = compiled.NewIntKeys()
		}
		t.keyOrder = keyorder.New()
		if _, ok := t.results.(map[string]interface{}); ok {
			// A per_template result is a dict, which clear() empties.
			t.results = map[string]interface{}{}
		} else {
			t.results = []interface{}{}
		}
		// TTP's lookup(template=...) reads the cleared results too: a
		// later Parse's lookup finds no table in them (#306).
		if _, ok := t.lookupFormed.(map[string]interface{}); ok {
			t.lookupFormed = map[string]interface{}{}
		} else if t.lookupFormed != nil {
			t.lookupFormed = []interface{}{}
		}
	}
}

// TemplateNames returns the name of each template, in Result's order.
func (p *Parser) TemplateNames() []string {
	var names, own []string
	for _, t := range p.templates {
		if t.own {
			own = append(own, t.name)
		} else {
			names = append(names, t.name)
		}
	}
	return append(names, own...)
}

// GetWarnings returns the warnings of the templates added (as
// gottp.CompiledTemplate.GetWarnings gives them), then the parser's own,
// such as an input that no template was added to.
//
// A warning about a function the template calls that AddFunctions has
// added is left out.
func (p *Parser) GetWarnings() []string {
	var out []string
	for _, ct := range p.compiledTemplates {
		drop := make(map[string]bool)
		for _, u := range ct.UnknownCalls() {
			if p.customFunction(u.Scope, u.Name) {
				drop[u.Warning] = true
			}
		}
		for _, w := range ct.Warnings {
			if !drop[w] {
				out = append(out, w)
			}
		}
	}
	return append(out, p.warnings...)
}

// GetTemplate returns the text of every template, after its <extend> tags
// are expanded, joined with "\n", as Python TTP's get_template does: each
// template as Python's ElementTree writes it (attributes in double quotes,
// an empty tag as "<tag />", comments dropped), a template without tags in
// an _anonymous_ group, and a template with child <template>s as its
// children's texts. A root template's own tags, which Python TTP doesn't
// parse, are left out.
func (p *Parser) GetTemplate() string {
	texts := make([]string, 0, len(p.templates))
	for _, t := range p.templates {
		if !t.own {
			texts = append(texts, t.compiled.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// GetInputLoad returns, for each template by name, each of its inputs by
// name with the parameters its <input> tag's body loaded as, as Python
// TTP's get_input_load does: {"_root_template_": {"I": {"k": 1}}} for
// <input name="I" load="yaml">k: 1</input>. An input whose tag has no
// such body (load="text", or no tag: one AddInput added) has an empty
// map, and so has a path a top-level group's input= names (TTP adds it as
// an input). Of two templates of one name, or two inputs of one name in a
// template, the later one's are kept, as in TTP. A root template's own
// tags are left out. The maps are copies.
func (p *Parser) GetInputLoad() map[string]map[string]interface{} {
	out := make(map[string]map[string]interface{}, len(p.templates))
	for _, t := range p.templates {
		if t.own {
			continue
		}
		inputs := make(map[string]interface{})
		for _, in := range t.compiled.Inputs {
			params := map[string]interface{}{}
			if in.Parameters != nil {
				// A copy: the caller may change it.
				params = copyValue(in.Parameters).(map[string]interface{})
			}
			inputs[in.Name] = params
		}
		for _, in := range t.inputs {
			if _, ok := inputs[in.Name]; !ok {
				inputs[in.Name] = map[string]interface{}{}
			}
		}
		// A top-level group's input= that names no input is a path the
		// group reads, which TTP adds as an input of that name
		// (update_inputs_with_groups).
		for _, g := range t.compiled.Groups {
			for _, name := range strings.Split(g.Input, ",") {
				if name = strings.TrimSpace(name); name != "" {
					if _, ok := inputs[name]; !ok {
						inputs[name] = map[string]interface{}{}
					}
				}
			}
		}
		out[t.name] = inputs
	}
	return out
}

// copyValue returns a copy of v with its maps and slices copied too.
func copyValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{}, len(t))
		for k, e := range t {
			m[k] = copyValue(e)
		}
		return m
	case []interface{}:
		l := make([]interface{}, len(t))
		for i, e := range t {
			l[i] = copyValue(e)
		}
		return l
	}
	return v
}
