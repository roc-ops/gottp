package compiler

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/call"
	macroengine "github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pyre"
	"github.com/roc-ops/gottp/internal/validator"
	"github.com/roc-ops/gottp/internal/variable"
)

// CompiledTemplate represents a compiled, immutable template ready for execution
type CompiledTemplate struct {
	// Template metadata
	Name          string
	BasePath      string
	ResultsMethod string
	PathChar      string
	Doc           string
	// Text is the template's text after its <extend> tags are expanded, as
	// Python TTP keeps it (parser.Template.Text), for
	// PythonParser.GetTemplate. SaveCompiledTemplate's JSON and YAML
	// leave it out.
	Text string `json:"-" yaml:"-"`

	// Compiled groups with their patterns
	Groups []*CompiledGroup

	// Input configurations
	Inputs []*CompiledInput

	// Output configurations
	Outputs []*CompiledOutput

	// Lookup tables
	Lookups []*CompiledLookup

	// Macros (stored as metadata, executed per-parse)
	Macros []*CompiledMacro

	// Child templates
	Templates []*CompiledTemplate

	// ChildrenNamedByIndex is set on a template with child templates
	// compiled since child templates got their own results (#77): a child
	// without a name attribute has its index ("0", "1", ...) as its Name,
	// as Python TTP names it. A template saved before named such a child
	// "_root_template_" (compiled.ChildTemplates gives it its index). It is
	// unset, and not saved, for a template without child templates.
	ChildrenNamedByIndex bool `json:",omitempty" yaml:",omitempty"`

	// Own is the template's own tags (its groups, inputs, outputs,
	// lookups, macros and vars, without its child templates') compiled as
	// a template of their own, for a template with child templates and
	// groups of its own; nil, and not saved, otherwise. Python TTP ignores
	// those tags when a template has child templates; gottp parses them,
	// after every child template (compiled.ChildTemplates), so their
	// records aren't lost (#77).
	Own *CompiledTemplate `json:",omitempty" yaml:",omitempty"`

	// Variables (pre-parsed)
	Vars map[string]interface{}

	// VarsKeyOrder is the written order of the dicts of the Vars, where
	// the <vars> loader knows it (variable.KeyOrder), and the marks of
	// their tuples: a Cerberus schema's rules run in that order, and
	// resuball's and replaceall's replacements (#336, #369), and the
	// results' copies of the dicts keep it (#414). A template saved by a
	// gottp before v0.3 has the order only of the variables a function
	// read it of (KeyOrderSaved), and one saved before v0.2 has none: a
	// schema whose rules order matters, or a resuball or replaceall whose
	// result does, fails its parse until the template is recompiled from
	// its text. A saved template holds it as VarsKeyOrderShared.
	VarsKeyOrder variable.VarsOrder `json:",omitempty" yaml:",omitempty"`
	// VarsKeyOrderShared is VarsKeyOrder as a template saved since v0.3
	// holds it, each distinct order once (SharedOrders); loading moves it
	// to VarsKeyOrder.
	VarsKeyOrderShared *variable.SharedOrders `json:",omitempty" yaml:",omitempty"`

	// Vars with name attribute (to be stored in result structure)
	VarsWithName []*CompiledVarsWithName

	// NamedVarsInVars is set when Vars holds the named <vars> tags'
	// variables too, in template order (TTP's parse_vars), as every
	// template compiled since v0.1.14 does. A template saved by v0.1.13 or
	// earlier doesn't have it, and loading one fills Vars in
	// (fillNamedVars).
	NamedVarsInVars bool

	// ReadsTemplateResults is set when a lookup() of the template (or of
	// a child template) reads a template's results (template=, #306): a
	// parse then keeps each child template's results as they were before
	// its outputs ran, as TTP runs outputs only after every template.
	ReadsTemplateResults bool `json:",omitempty" yaml:",omitempty"`
	// ConfigParserINI is set on every template compiled since v0.3, whose
	// ini loader follows Python's configparser (#307) and whose <vars>
	// loader fails on bytes (#242). A template saved before has the old
	// loaders' values; loading one fails when its ini data shows that
	// they differ, and warns about any other ini tag (checkOldLoaders).
	ConfigParserINI bool `json:",omitempty" yaml:",omitempty"`
	// KeyOrderSaved is set on every template compiled since v0.3, which
	// saves the written key order of every <vars> dict and <lookup>
	// table (VarsKeyOrder, CompiledLookup.KeyOrder), which their copies in
	// the results keep (#414). A template saved before has it only for
	// the variables and lookups a function read it of: the others' copies
	// walk their keys sorted, and loading one warns (checkKeyOrderSaved).
	KeyOrderSaved bool `json:",omitempty" yaml:",omitempty"`

	// Version for compatibility checking
	Version string

	// Compilation warnings (non-fatal issues like Python-specific syntax in Starlark macros)
	Warnings []string

	// VarsUnread are the statements of its python <vars> bodies gottp
	// doesn't run (parser.VarsUnread); not saved.
	VarsUnread []parser.VarsUnread `json:"-" yaml:"-"`

	// Streamable is true iff every top-level group is streamable.
	// Used by ParseStream to gate entry; false means ParseStream returns
	// *TemplateNotStreamableError without invoking the callback.
	Streamable bool

	// Sandbox is set for a template compiled or loaded with the Sandbox
	// option: the compile refused its side effects (CheckSandbox), and a
	// parse refuses any it still meets (a group's input= then names only
	// an input the caller passes, never a file).
	Sandbox bool `json:",omitempty" yaml:",omitempty"`
	// CompileVars are the variables the template was compiled with
	// (Options.Vars; gottp's CompileOptions.Vars), which every parse gets
	// under the template's <vars>. They are saved with the template, so
	// a loaded template parses with them too (#372); a template saved
	// before they were has none.
	CompileVars map[string]interface{} `json:",omitempty" yaml:",omitempty"`

	// unknownCalls are the unknown function names checkCalls found, and
	// callWarnings all its warnings (in Warnings too), which a parent
	// template takes over from a child.
	unknownCalls []UnknownCall
	callWarnings []string
	// cerberusVars are the variables checkCalls found a Cerberus
	// validation naming as its schema, orderVars the dict variables
	// resuball and replaceall name, and orderLookups the lookups rlookup
	// and gpvlookup name (keepReachableOrder).
	cerberusVars map[string]bool
	orderVars    map[string]bool
	orderLookups map[string]bool
	// loaded is set on a template LoadCompiledTemplate loaded (Loaded).
	loaded bool
}

// CompiledVarsWithName represents compiled vars with name attribute
type CompiledVarsWithName struct {
	Name       string                 // name attribute (path in result structure)
	Vars       map[string]interface{} // parsed vars
	Attributes map[string]string      // all attributes
	// KeyOrder is the order the tag wrote Vars' names in, which TTP saves
	// them in (#414); nil when unknown or fewer than two.
	KeyOrder []string `json:",omitempty" yaml:",omitempty"`
}

// CompiledGroup represents a compiled group with compiled regex patterns
type CompiledGroup struct {
	Name       string
	Input      string
	Output     string
	Method     string
	Functions  string
	Chain      string
	Macro      string
	Patterns   []*pattern.CompiledPattern // compiled regex patterns for each line
	Groups     []*CompiledGroup           // nested groups
	Attributes map[string]string
	// AttrOrder lists Attributes' names in template order, the order TTP
	// runs the group's function attributes in. Nil (a group built by hand,
	// say) falls back to a fixed order.
	AttrOrder []string
	IsNested  bool                   // true if this group is nested (should not be processed as top-level)
	Defaults  map[string]interface{} // default values for variables (e.g., from unconditional set())
	// Template is the <template> a top-level group was written in: 0 for
	// the root template's own groups, i+1 for those hoisted from its i-th
	// child <template> (Templates[i]). Input routing (input=, groups=)
	// works within one template, as in Python TTP, where each child
	// template is a template of its own.
	Template int
	// PathChar is the pathchar of the <template> the group was written in:
	// the string its name= path is split on (TTP's _group_class.pathchar).
	// "" (a group built by hand or loaded from an older serialized
	// template) is ".".
	PathChar string

	// Streamability — set during compile by analyzeStreamability.
	// Streamable is true iff this group passed the strict streamability check.
	// NonStreamableReasons lists one human-readable explanation per failed
	// rule when Streamable is false; empty otherwise.
	// NormalizedPath is Name (split on PathChar and joined with "." when
	// PathChar isn't ".") with trailing "*" stripped, used as the
	// groupPath argument to the ParseStream callback.
	Streamable           bool
	NonStreamableReasons []string
	NormalizedPath       string

	// profile is the group's indicator profile (start/end/line patterns).
	// It is derived from Patterns and Method, never serialized: the compiler
	// builds it, LoadCompiledTemplate rebuilds it, and Profile builds it on
	// first use for groups assembled by hand.
	profile atomic.Pointer[IndicatorProfile]
}

// Profile returns the group's indicator profile, building it if needed.
func (g *CompiledGroup) Profile() *IndicatorProfile {
	if p := g.profile.Load(); p != nil {
		return p
	}
	p := BuildIndicatorProfile(g.Method, g.Patterns)
	if g.profile.CompareAndSwap(nil, p) {
		return p
	}
	return g.profile.Load()
}

// RebuildProfile recomputes the indicator profile of g and its nested groups.
func (g *CompiledGroup) RebuildProfile() {
	g.profile.Store(BuildIndicatorProfile(g.Method, g.Patterns))
	for _, child := range g.Groups {
		child.RebuildProfile()
	}
}

// CompiledInput represents a compiled input configuration
type CompiledInput struct {
	Name   string
	Groups []string
	Load   string
	// URL is the url parameter, its paths joined with ","; URLs lists
	// them (parser.Input). The input's data is read from the files they
	// name (compiled.Runtime loads them as each parse starts).
	URL             string
	URLs            []string
	Extensions      []string
	Filters         []string
	Functions       string   // pipe-separated list of input functions
	Macro           string   // comma-separated list of macro function names
	ExtractCommands []string // comma-separated list of commands to extract
	// FunctionAttrs: see parser.Input. Empty runs extract_commands, then
	// functions, then macro.
	FunctionAttrs []string
	Data          string // input content (for load="text")
	Attributes    map[string]string
	// Parameters is the tag's body as its loader loaded it (parser.Input):
	// Python TTP's input parameters, which ttp.get_input_load returns.
	Parameters map[string]interface{} `json:",omitempty" yaml:",omitempty"`
	// Template is the <template> the input was written in, as for
	// CompiledGroup.Template.
	Template int

	calls atomic.Pointer[[]*call.Call] // Functions read as calls (Calls)
}

// CompiledOutput represents a compiled output configuration
type CompiledOutput struct {
	Name      string
	Format    string
	Functions string
	Path      string
	Returner  string
	Headers   string
	// Macro and MacroBeforeFunctions: see parser.Output.
	Macro                string
	MacroBeforeFunctions bool
	// FuncAttrs and SettingOrder: see parser.Output.
	FuncAttrs    []string
	SettingOrder []string
	Attributes   map[string]string
	// Settings and TagLoad: see parser.Output.
	Settings map[string]interface{}
	TagLoad  interface{}

	calls     atomic.Pointer[[]*call.Call]    // Functions read as calls (Calls)
	condition atomic.Pointer[outputCondition] // condition= read (Condition)
}

// Setting returns the output's setting key: its value from Settings, or
// else its text from Attributes.
func (o *CompiledOutput) Setting(key string) (interface{}, bool) {
	if v, ok := o.Settings[key]; ok {
		return v, true
	}
	v, ok := o.Attributes[key]
	return v, ok
}

// setCompileVars sets the CompileVars of ct, its child templates and its
// own template (Own), which a parse runs as templates of their own: Python
// TTP gives each child template the parser's variables (ttp_vars), and a
// variable among them that names a getter is a getter in each (#399).
func (ct *CompiledTemplate) setCompileVars(vars map[string]interface{}) {
	ct.CompileVars = vars
	for _, child := range ct.Templates {
		child.setCompileVars(vars)
	}
	if ct.Own != nil {
		ct.Own.CompileVars = vars
	}
}

// CompiledLookup represents a compiled lookup table
type CompiledLookup struct {
	Name       string
	Load       string
	Include    string
	Key        string
	Data       interface{} // parsed lookup data
	Attributes map[string]string
	// PyKeys holds Data's dict keys that aren't Python strings (a python
	// or yaml table's 1: or True:), so a lookup finds a value by its
	// Python value. Nil when all keys are strings.
	PyKeys variable.PyKeys `json:",omitempty" yaml:",omitempty"`
	// KeyOrder is the written order of the dicts inside Data (a python,
	// yaml, json, ini or csv table's), which rlookup and gpvlookup take
	// their keys in (#328), and TopKeyOrder that of Data's own keys
	// (#370); the results' copies of its dicts keep them (#414). nil when
	// none is known. A template saved before v0.3 has them only for a
	// lookup that an rlookup or gpvlookup names (KeyOrderSaved).
	KeyOrder    variable.VarsOrder `json:",omitempty" yaml:",omitempty"`
	TopKeyOrder []string           `json:",omitempty" yaml:",omitempty"`
	// KeyOrderShared is KeyOrder as a template saved since v0.3 holds
	// it, each distinct order once (variable.SharedOrders), which a large
	// table's rows mostly share; loading moves it to KeyOrder.
	KeyOrderShared *variable.SharedOrders `json:",omitempty" yaml:",omitempty"`
}

// CompiledMacro represents a compiled macro (metadata only, source stored)
type CompiledMacro struct {
	Language   string // "starlark", "javascript", "python"
	Source     string // macro source code
	Attributes map[string]string
	// loaded is a Starlark block as the compile loaded it, for every
	// Runtime to register without running it again (Loaded). It isn't
	// serialized: a template loaded from its serialized form runs each
	// block again for each Runtime.
	loaded *macroengine.LoadedBlock
}

// Loaded returns the Starlark block as the compile loaded it, or nil (a
// block of another language, one that failed, or a template not compiled
// in this process).
func (m *CompiledMacro) Loaded() *macroengine.LoadedBlock { return m.loaded }

// Compiler compiles templates into CompiledTemplate structures
type Compiler struct {
	patternEngine *pattern.Engine
	// quiet is Options.Quiet.
	quiet bool
	// noRun is Options.NoRun.
	noRun bool
	// vars is Options.Vars.
	vars map[string]interface{}
	// mem bounds the <vars> and <lookup> bodies' loads (Options.Memory).
	mem *memlimit.Meter
	// warnings collects compileGroup's warnings for the template.
	warnings []string
}

// NewCompiler creates a new template compiler
func NewCompiler() *Compiler {
	return &Compiler{
		patternEngine: pattern.NewEngine(),
	}
}

// CompileText parses and compiles a template's text. It is the one compile
// path behind gottp.CompileTemplate and the Python-style API's AddTemplate,
// so both read every template form the same way (#147).
func CompileText(templateText string) (*CompiledTemplate, error) {
	return CompileTextWithOptions(templateText, Options{})
}

// Options are the options of CompileTextWithOptions.
type Options struct {
	// Sandbox refuses the template's side effects (CheckSandbox): the
	// compile fails on the first one.
	Sandbox bool
	// Custom reports whether the caller provides a function of the name
	// in scope (compile-time functions), which the Sandbox option allows
	// whatever its name; nil when it provides none.
	Custom func(scope Scope, name string) bool
	// Quiet makes the print of a Starlark macro block's top-level code,
	// which runs as the template compiles, print nothing, as the Sandbox
	// option does, for a compile that only checks the template. The
	// compiled template's macros then print nothing either.
	Quiet bool
	// Vars are variables the template gets besides its <vars>, which
	// override them: Python TTP's vars= and the variables add_vars added
	// before add_template. TTP builds a template with them, so a match
	// variable's chain() and re() can name them (#357).
	Vars map[string]interface{}
	// BasePath is the template's base_path when it has no base_path
	// attribute (parser.Options.BasePath).
	BasePath string
	// SkipFiles skips the file reads of the template's <extend> and
	// include= tags (parser.Options.SkipFiles).
	SkipFiles func(what string)
	// NoRun is for a compile whose template is never parsed (the Python
	// TTP export reads the compiled template only): an output's format
	// this program has no formatter for (format="excel" without the excel
	// package) is not refused, since no output runs.
	NoRun bool
	// Alloc and Memory, when > 0, bound what the compile's <vars> and
	// <lookup> bodies may take as they load (#929): MacroLimits
	// ParseAlloc and ParseMemory (memlimit.Start). Over either, the
	// compile fails with a *memlimit.Error.
	Alloc, Memory int64
}

// CompileTextWithOptions is CompileText with options.
func CompileTextWithOptions(templateText string, opts Options) (*CompiledTemplate, error) {
	mem := memlimit.Start(opts.Alloc, opts.Memory, func(error) {})
	defer mem.Stop()
	popts := parser.Options{Sandbox: opts.Sandbox, BasePath: opts.BasePath, SkipFiles: opts.SkipFiles, Mem: mem}
	if opts.Custom != nil {
		popts.GoMacro = func(name string) bool { return opts.Custom(ScopeMacro, name) }
	}
	tmpl, err := parser.ParseTemplateWithOptions(templateText, popts)
	if err != nil {
		return nil, fmt.Errorf("failed to parse template: %w", err)
	}
	c := NewCompiler()
	c.quiet = opts.Quiet
	c.noRun = opts.NoRun
	c.vars = opts.Vars
	c.mem = mem
	ct, err := c.CompileTemplate(tmpl)
	if err != nil {
		return nil, fmt.Errorf("failed to compile template: %w", err)
	}
	if err := mem.Poll(); err != nil {
		return nil, fmt.Errorf("failed to compile template: %w", err)
	}
	// Every variable's and lookup's written order is kept: the results
	// hold copies of their dicts, which keep it (#414).
	if len(opts.Vars) > 0 {
		ct.setCompileVars(maps.Clone(opts.Vars))
	}
	if opts.Sandbox {
		if err := CheckSandbox(ct, opts.Custom); err != nil {
			return nil, fmt.Errorf("failed to compile template: %w", err)
		}
		ct.SetSandbox()
	}
	if w := IgnoredRootTagsWarning(tmpl); w != "" {
		ct.Warnings = append(ct.Warnings, w)
	}
	return ct, nil
}

// IgnoredRootTagsWarning returns the compile warning for a template with
// child <template>s whose root also has <group>, <input>, <output>,
// <vars>, <lookup> or <macro> tags, or "" when it has none. Python TTP
// parses each child template as a template of its own and drops the root:
// its tags give no results and don't reach the children (#77, #281).
// gottp's children don't get them either, so their results are TTP's.
// With groups of its own, gottp parses the root's tags as a template of
// their own, after every child template (CompiledTemplate.Own), rather
// than lose their records; without, they are ignored, as in TTP.
func IgnoredRootTagsWarning(tmpl *parser.Template) string {
	if len(tmpl.Templates) == 0 {
		return ""
	}
	if len(tmpl.Groups) > 0 {
		return "the top <template> has child <template>s and <group>s of its own: Python TTP ignores the top template's own tags then; gottp parses them as a template of their own, the last item of the results, after the child templates' (which are Python TTP's), and its <input>, <vars>, <lookup>, <macro> and <output> tags don't reach the child templates"
	}
	var tags []string
	add := func(n int, tag string) {
		if n > 0 {
			tags = append(tags, tag)
		}
	}
	add(len(tmpl.Inputs), "<input>")
	add(len(tmpl.Outputs), "<output>")
	add(len(tmpl.Vars)+len(tmpl.VarsWithName), "<vars>")
	add(len(tmpl.Lookups), "<lookup>")
	add(len(tmpl.Macros), "<macro>")
	if len(tags) == 0 {
		return ""
	}
	return fmt.Sprintf("the top <template> has child <template>s and no <group>s of its own, so its own %s tags are ignored, as in Python TTP: each child template is parsed as a template of its own", strings.Join(tags, ", "))
}

// CompileTemplate compiles a parsed template into a CompiledTemplate. The
// parser has expanded its <extend> tags.
func (c *Compiler) CompileTemplate(tmpl *parser.Template) (*CompiledTemplate, error) {
	compiled := &CompiledTemplate{
		Name:            tmpl.Name,
		BasePath:        tmpl.BasePath,
		ResultsMethod:   tmpl.ResultsMethod,
		PathChar:        tmpl.PathChar,
		Doc:             tmpl.Doc,
		Text:            tmpl.Text,
		Version:         "1.0.0", // TODO: use actual version
		Vars:            make(map[string]interface{}),
		VarsWithName:    []*CompiledVarsWithName{},
		NamedVarsInVars: true,
		ConfigParserINI: true,
		KeyOrderSaved:   true,
		Sandbox:         tmpl.Sandbox,
		// Parse warnings, e.g. text outside any <group> that is ignored.
		Warnings:   append([]string{}, tmpl.Warnings...),
		VarsUnread: tmpl.VarsUnread,
	}

	// Parse and copy vars
	if tmpl.Vars != nil {
		// Check if vars need to be parsed from raw content
		if rawContent, hasRaw := tmpl.Vars["_raw_content_"]; hasRaw {
			load := "python" // default
			if loadVal, hasLoad := tmpl.Vars["_load_"]; hasLoad {
				if loadStr, ok := loadVal.(string); ok {
					load = loadStr
				}
			}

			// Parse vars using variable loader
			if contentStr, ok := rawContent.(string); ok && contentStr != "" {
				varLoader := variable.NewLoader()
				varLoader.Mem = c.mem
				parsedVars, err := varLoader.Load(contentStr, load)
				compiled.Warnings = append(compiled.Warnings, varLoader.Warnings...)
				if err := fatalVarsError(err); err != nil {
					return nil, err
				}
				if err == nil {
					// Merge parsed vars into compiled.Vars
					for k, v := range parsedVars {
						compiled.Vars[k] = v
					}
					compiled.addVarsKeyOrder(parsedVars, varLoader.KeyOrder(parsedVars))
				}
				// If parsing fails, we'll just skip it (vars might be empty or invalid)
			}
		} else {
			// Vars are already parsed, just copy them
			for k, v := range tmpl.Vars {
				compiled.Vars[k] = v
			}
			compiled.addVarsKeyOrder(tmpl.Vars, tmpl.VarsKeyOrder)
		}
	}

	// Parse and compile vars with name attribute
	if tmpl.VarsWithName != nil {
		for _, varsWithName := range tmpl.VarsWithName {
			compiledVarsWithName := &CompiledVarsWithName{
				Name:       varsWithName.Name,
				Attributes: varsWithName.Attributes,
				Vars:       make(map[string]interface{}),
			}

			// Check if vars need to be parsed from raw content
			if rawContent, hasRaw := varsWithName.Vars["_raw_content_"]; hasRaw {
				load := varsWithName.Load
				if load == "" {
					load = "python" // default
				}

				// Parse vars using variable loader
				if contentStr, ok := rawContent.(string); ok && contentStr != "" {
					varLoader := variable.NewLoader()
					varLoader.Mem = c.mem
					parsedVars, err := varLoader.Load(contentStr, load)
					compiled.Warnings = append(compiled.Warnings, varLoader.Warnings...)
					if err := fatalVarsError(err); err != nil {
						return nil, err
					}
					if err == nil {
						// Store parsed vars
						for k, v := range parsedVars {
							compiledVarsWithName.Vars[k] = v
						}
						compiledVarsWithName.KeyOrder = varLoader.TopKeyOrder(parsedVars)
					}
					// If parsing fails, we'll just skip it (vars might be empty or invalid)
				}
			} else {
				// Vars are already parsed, just copy them
				for k, v := range varsWithName.Vars {
					compiledVarsWithName.Vars[k] = v
				}
				compiledVarsWithName.KeyOrder = varsWithName.KeyOrder
			}

			compiled.VarsWithName = append(compiled.VarsWithName, compiledVarsWithName)
		}
	}

	// Compile groups (pass vars for chain() support)
	// Only add top-level groups to compiled.Groups - nested groups are stored in parent's Groups field
	// The groups see the variables the template is built with (Options.
	// Vars), which its <vars> override.
	groupVars := compiled.Vars
	if len(c.vars) > 0 {
		groupVars = make(map[string]interface{}, len(c.vars)+len(compiled.Vars))
		for k, v := range c.vars {
			groupVars[k] = v
		}
		for k, v := range compiled.Vars {
			groupVars[k] = v
		}
	}
	c.warnings = nil
	for _, group := range tmpl.Groups {
		compiledGroup, err := c.compileGroup(group, groupVars, false) // false = not nested (top-level)
		if err != nil {
			return nil, err
		}
		// Top-level groups should not be marked as nested
		compiledGroup.IsNested = false
		if err := setPathChar(compiledGroup, tmpl.PathChar); err != nil {
			return nil, err
		}
		compiled.Groups = append(compiled.Groups, compiledGroup)
	}
	compiled.Warnings = append(compiled.Warnings, c.warnings...)
	c.warnings = nil

	// Compile inputs
	for _, input := range tmpl.Inputs {
		compiledInput := &CompiledInput{
			Name:            input.Name,
			Groups:          input.Groups,
			Load:            input.Load,
			URL:             input.URL,
			URLs:            input.URLs,
			Extensions:      input.Extensions,
			Filters:         input.Filters,
			Functions:       input.Functions,
			Macro:           input.Macro,
			ExtractCommands: input.ExtractCommands,
			FunctionAttrs:   input.FunctionAttrs,
			Data:            input.Content, // Store input content for load="text"
			Attributes:      input.Attributes,
			Parameters:      input.Parameters,
		}
		compiled.Inputs = append(compiled.Inputs, compiledInput)
	}

	// Compile outputs
	for _, output := range tmpl.Outputs {
		compiledOutput := &CompiledOutput{
			Name:       output.Name,
			Format:     output.Format,
			Functions:  output.Functions,
			Path:       output.Path,
			Returner:   output.Returner,
			Headers:    output.Headers,
			Attributes: output.Attributes,
			Settings:   output.Settings,
			TagLoad:    output.TagLoad,

			Macro:                output.Macro,
			MacroBeforeFunctions: output.MacroBeforeFunctions,
			FuncAttrs:            output.FuncAttrs,
			SettingOrder:         output.SettingOrder,
		}
		compiled.Outputs = append(compiled.Outputs, compiledOutput)
	}

	// Read every function call once, now (package call).
	if err := checkCalls(compiled, c.vars, c.noRun); err != nil {
		return nil, err
	}

	// Compile lookups
	for _, lookup := range tmpl.Lookups {
		var lookupData interface{}
		var pyKeys variable.PyKeys
		var keyOrder variable.VarsOrder
		var topOrder []string
		var err error

		// Load the tag's text, and the files include= names, with the
		// load= loader, as Python TTP's load_struct does. A lookup with
		// neither isn't loaded.
		if lookup.Content != "" || lookup.Included != nil {
			loadType := lookup.Load
			if loadType == "" {
				loadType = "python" // Default loader
			}
			loader := variable.NewLoader()
			loader.Mem = c.mem
			lookupData, err = loader.LoadTag(lookup.Content, lookup.Included, loadType, lookup.Key)
			pyKeys = loader.PyKeys
			if m, ok := lookupData.(map[string]interface{}); ok && err == nil {
				keyOrder = loader.KeyOrder(m)
				topOrder = loader.TopKeyOrder(m)
			}
			for _, w := range loader.Warnings {
				compiled.Warnings = append(compiled.Warnings, strings.Replace(w, "<vars>", "<lookup>", 1))
			}
			compiled.Warnings = append(compiled.Warnings, parser.PythonLineWarnings("lookup", loader)...)
			if err != nil {
				// Unknown load types (e.g., "gnmi") compile with nil data.
				// The lookup can be populated at parse time via ParseOptions.Lookups.
				if errors.Is(err, memlimit.ErrLimit) {
					return nil, fmt.Errorf("failed to load lookup table %s: %w", lookup.Name, err)
				}
				if strings.Contains(err.Error(), "unsupported variable format") {
					lookupData = nil
					err = nil
				} else if strings.EqualFold(loadType, "python") && !errors.Is(err, variable.ErrBytesVar) {
					// Python TTP logs the error and loads no table.
					compiled.Warnings = append(compiled.Warnings, fmt.Sprintf("<lookup> %s not loaded: %v", lookup.Name, err))
					lookupData = nil
					err = nil
				} else {
					return nil, fmt.Errorf("failed to load lookup table %s: %w", lookup.Name, err)
				}
			}
		}
		// Unknown load types with no content (e.g., load="gnmi" with yang_path attrs)
		// compile with nil data — populated at parse time via ParseOptions.Lookups.

		compiledLookup := &CompiledLookup{
			Name:        lookup.Name,
			Load:        lookup.Load,
			Include:     lookup.Include,
			Key:         lookup.Key,
			Data:        lookupData,
			Attributes:  lookup.Attributes,
			PyKeys:      pyKeys,
			KeyOrder:    keyOrder,
			TopKeyOrder: topOrder,
		}
		compiled.Lookups = append(compiled.Lookups, compiledLookup)
	}

	// Compile macros and validate for Starlark compatibility
	for _, macro := range tmpl.Macros {
		compiledMacro := &CompiledMacro{
			Language:   macro.Language,
			Source:     macro.Content,
			Attributes: macro.Attributes,
		}
		compiled.Macros = append(compiled.Macros, compiledMacro)

		// A block whose top-level code raises fails Python TTP's template
		// load (load_python_exec catches only SyntaxError). The block is
		// loaded once here, and each Runtime registers it as loaded.
		var macroWarnings []string
		if macroengine.IsPythonLanguage(macro.Language) {
			// gottp has no Python engine (#104): a call of the block's
			// macros fails the parse. One warning for all the blocks.
			compiled.Warnings = appendPythonMacroWarning(compiled.Warnings)
		}
		if macro.Language == "javascript" || macro.Language == "js" {
			// gottp's own refusal: goja would overflow the host's stack
			// compiling it (#975).
			if err := macroengine.CheckJSSource(macro.Content); err != nil {
				return nil, fmt.Errorf("macro: %w", err)
			}
		}
		if macro.Language == "" || macro.Language == "starlark" {
			loaded, raised, err := macroengine.LoadStarlarkBlock(macro.Content, tmpl.Sandbox || c.quiet)
			if raised {
				return nil, fmt.Errorf("macro: %v; Python TTP fails to load the template with this exception", err)
			}
			if macroengine.IsGottpRefusal(err) {
				// gottp's own refusal, of a block Python TTP runs.
				return nil, fmt.Errorf("macro: %w", err)
			}
			compiledMacro.loaded = loaded
			// Validate macro source for Python-specific syntax that's not
			// compatible with Starlark, with the check's result, so the
			// block's top-level code runs once here.
			macroWarnings = validator.ValidateCheckedMacroSource(macro.Content, macro.Language, raised, err)
		}
		for _, warning := range macroWarnings {
			compiled.Warnings = append(compiled.Warnings, fmt.Sprintf("macro (language=%s): %s", macro.Language, warning))
		}
	}

	// Compile child templates. Python TTP parses each child template as a
	// template of its own, with its own results (#77); the parse runs each
	// one on its own (compiled.ChildTemplates). Their groups, inputs,
	// outputs, lookups, macros and vars are also hoisted into this
	// template, as they always were: the streamability gate and the YANG
	// and key-field walks look at every group through the root.
	for ti, childTmpl := range tmpl.Templates {
		compiledChild, err := c.CompileTemplate(childTmpl)
		if err != nil {
			return nil, err
		}
		compiled.Templates = append(compiled.Templates, compiledChild)
		compiled.ReadsTemplateResults = compiled.ReadsTemplateResults || compiledChild.ReadsTemplateResults
		// The child's compile warnings are the template's too: those after
		// its parse warnings, which the parser already gave this template
		// (parser.Template.Warnings), so its function-call, macro, lookup
		// and its own children's warnings.
		compiled.unknownCalls = append(compiled.unknownCalls, compiledChild.unknownCalls...)
		for _, w := range compiledChild.Warnings[min(len(childTmpl.Warnings), len(compiledChild.Warnings)):] {
			if w == PythonMacroWarning() {
				compiled.Warnings = appendPythonMacroWarning(compiled.Warnings)
				continue
			}
			compiled.Warnings = append(compiled.Warnings, w)
		}
		compiled.callWarnings = append(compiled.callWarnings, compiledChild.callWarnings...)

		// Hoist child template groups into root template for unified processing
		for _, childGroup := range compiledChild.Groups {
			// Mark as not nested (these are top-level groups from child templates)
			childGroup.IsNested = false
			childGroup.Template = ti + 1
			compiled.Groups = append(compiled.Groups, childGroup)
		}
		for _, childInput := range compiledChild.Inputs {
			childInput.Template = ti + 1
		}

		// Hoist child template inputs, outputs, lookups, macros, and vars
		compiled.Inputs = append(compiled.Inputs, compiledChild.Inputs...)
		compiled.Outputs = append(compiled.Outputs, compiledChild.Outputs...)
		compiled.Lookups = append(compiled.Lookups, compiledChild.Lookups...)
		compiled.Macros = append(compiled.Macros, compiledChild.Macros...)

		// Merge child template vars (child vars don't override root vars)
		for k, v := range compiledChild.Vars {
			if _, exists := compiled.Vars[k]; !exists {
				compiled.Vars[k] = v
				if sub := compiledChild.VarsKeyOrder.Var(k); sub != nil {
					if compiled.VarsKeyOrder == nil {
						compiled.VarsKeyOrder = variable.VarsOrder{}
					}
					compiled.VarsKeyOrder[k] = sub
				}
			}
		}

		// Merge child template VarsWithName
		compiled.VarsWithName = append(compiled.VarsWithName, compiledChild.VarsWithName...)
	}

	compiled.ChildrenNamedByIndex = len(tmpl.Templates) > 0

	// A template with child templates and groups of its own parses its own
	// tags as a template of their own (Own).
	if len(tmpl.Templates) > 0 && len(tmpl.Groups) > 0 {
		own := *tmpl
		own.Templates = nil
		own.Warnings = nil
		compiledOwn, err := c.CompileTemplate(&own)
		if err != nil {
			return nil, err
		}
		compiled.Own = compiledOwn
	}

	// Analyze streamability for all top-level groups (and their descendants),
	// then compute the template-level Streamable flag.
	for _, g := range compiled.Groups {
		analyzeStreamabilityRecursive(g, compiled.Vars)
	}
	markCountReaders(compiled.Groups, compiled.Vars)
	markGroupPathCollisions(compiled)
	computeTemplateStreamable(compiled)

	return compiled, nil
}

// fatalVarsError returns err when it fails the compile: a bytes value
// (b"x"), which Python TTP loads and gottp can't, and an ini interpolation
// error, which Python TTP raises; nil for any other error, which TTP logs.
func fatalVarsError(err error) error {
	var interp *variable.INIInterpolationError
	if errors.Is(err, variable.ErrBytesVar) || errors.As(err, &interp) || errors.Is(err, memlimit.ErrLimit) {
		return fmt.Errorf("<vars>: %w", err)
	}
	return nil
}

// addVarsKeyOrder records order, the written order of vars, variables
// just copied into Vars, replacing what was recorded for them.
func (t *CompiledTemplate) addVarsKeyOrder(vars map[string]interface{}, order variable.VarsOrder) {
	if len(order) == 0 && len(t.VarsKeyOrder) == 0 {
		return
	}
	if t.VarsKeyOrder == nil {
		t.VarsKeyOrder = variable.VarsOrder{}
	}
	t.VarsKeyOrder.SetVars(vars, order)
	if len(t.VarsKeyOrder) == 0 {
		t.VarsKeyOrder = nil
	}
}

// setPathChar sets the pathchar of g and its descendants: TTP passes the
// template's pathchar down to every child group.
// An empty pathchar fails a group with a name to split, as TTP's
// str.split("") raises "ValueError: empty separator".
func setPathChar(g *CompiledGroup, pathchar string) error {
	if pathchar == "" && g.Name != "" && g.Name != "/" {
		return fmt.Errorf("group %q: <template pathchar=\"\"> is empty; Python TTP fails with ValueError: empty separator", g.Name)
	}
	g.PathChar = pathchar
	for _, child := range g.Groups {
		if err := setPathChar(child, pathchar); err != nil {
			return err
		}
	}
	return nil
}

// SplitPath splits a group path (a name= value, without a leading "/") into
// its segments on the group's pathchar, as TTP's extract_name does.
func (g *CompiledGroup) SplitPath(path string) []string {
	pathchar := g.PathChar
	if pathchar == "" {
		pathchar = "."
	}
	return strings.Split(path, pathchar)
}

// compileGroup compiles a group with its patterns
// isNested indicates if this group is nested (not a top-level group)
func (c *Compiler) compileGroup(group *parser.Group, templateVars map[string]interface{}, isNested bool) (*CompiledGroup, error) {
	compiled := &CompiledGroup{
		Name:       group.Name,
		Input:      group.Input,
		Output:     group.Output,
		Method:     group.Method,
		Functions:  group.Functions,
		Chain:      group.Chain,
		Macro:      group.Macro,
		Attributes: group.Attributes,
		AttrOrder:  group.AttrOrder,
		IsNested:   isNested,                     // Mark as nested if it is
		Defaults:   make(map[string]interface{}), // Initialize defaults map
	}

	// Compile patterns from group pattern text
	if group.Pattern != "" {
		// lastDefault holds each variable's last set() (on a set-only line)
		// or default() value so far, in template order; setOnlyNames the
		// variables a set-only line sets or gives a default().
		lastDefault := make(map[string]interface{})
		setOnlyNames := make(map[string]bool)
		lines := splitLines(group.Pattern)
		lineStart := 0
		for _, line := range lines {
			// A line that starts at or after the first child group is a tail
			// line (Python TTP parses it with get_regexes(tail=True)).
			isTail := len(group.Groups) > 0 && group.TailStart >= 0 && lineStart >= group.TailStart
			lineStart += len(line) + 1
			if line == "" {
				continue
			}
			// Skip comments
			if strings.HasPrefix(strings.TrimSpace(line), "##") {
				continue
			}

			// Check for exact space/exact flags (before stripping trailing whitespace)
			exactSpace := strings.Contains(line, "_exact_space_")
			exact := strings.Contains(line, "_exact_")

			// Python TTP strips trailing whitespace from pattern lines
			// The pattern engine will handle matching optional trailing whitespace
			line = strings.TrimRight(line, " \t")

			re := regexp.MustCompile(`\{\{([\S\s]+?)\}\}`)

			// A chain() naming no variable the template is built with is
			// dropped, as TTP's extract_chain drops it (#357), at any
			// depth, and so is one whose variable holds nothing gottp can
			// read (#843); the match is kept, with a warning naming it.
			for _, varMatch := range re.FindAllStringSubmatch(line, -1) {
				varName := strings.TrimSpace(strings.Split(varMatch[1], "|")[0])
				if call.Name(varName) == "chain" {
					// {{ chain("v") }} runs chain("v") (#779).
					varName = "chain"
				}
				for _, p := range pattern.ChainProblems(varMatch[1], templateVars) {
					c.warnings = append(c.warnings, chainProblemWarning(group.Name, varName, p))
				}
				// A chain() expands the chain()s it brings in, at any
				// depth (#588); TTP fails to load a cycle of them.
				if cycle := pattern.ChainCycle(varMatch[1], templateVars); cycle != nil {
					return nil, fmt.Errorf("group %q, match variable %q: chain() brings in variable %q again (%s), so the chain never ends: Python TTP fails to load the template with RecursionError", group.Name, varName, cycle[len(cycle)-1], strings.Join(cycle, " -> "))
				}
			}

			// Compile pattern with access to template variables for chain() support
			pattern, uses, err := c.compilePatternWithVars(line, exactSpace, exact, templateVars)
			if err != nil {
				return nil, err
			}
			if err := chainWithoutVariable(group.Name, uses); err != nil {
				return nil, err
			}
			if !pattern.Headers {
				if err := repeatedVariable(group.Name, line, uses); err != nil {
					return nil, err
				}
			}
			if err := groupDefaults(group.Name, pattern, uses, lastDefault, setOnlyNames); err != nil {
				return nil, err
			}
			pattern.Tail = isTail
			compiled.Patterns = append(compiled.Patterns, pattern)
		}
		// TTP updates group.defaults with each set() and default() in
		// turn, so the last one wins (#580). A variable a set-only line
		// touches gets its winning value here; the other default()s are
		// read from the patterns (defaultsRecord in internal/compiled).
		for name := range setOnlyNames {
			compiled.Defaults[name] = lastDefault[name]
		}
	}

	// Compile nested groups (pass vars for chain() support)
	// Nested groups are stored in the parent group's Groups field (compiled.Groups), not in the top-level c.compiled.Groups
	// They are processed within their parent group's context, not as top-level groups
	for _, nestedGroup := range group.Groups {
		compiledNested, err := c.compileGroup(nestedGroup, templateVars, true) // true = nested
		if err != nil {
			return nil, err
		}
		// Ensure nested groups are marked (should already be set by compileGroup, but double-check)
		compiledNested.IsNested = true
		// Add nested groups to the parent group's Groups field (not to top-level c.compiled.Groups)
		compiled.Groups = append(compiled.Groups, compiledNested)
	}

	compiled.profile.Store(BuildIndicatorProfile(compiled.Method, compiled.Patterns))
	return compiled, nil
}

// compilePatternWithVars compiles a pattern with access to template variables (for chain() support)
// It returns the pattern and every {{ variable }} of the line in template
// order, a name used twice once per use.
func (c *Compiler) compilePatternWithVars(line string, exactSpace, exact bool, vars map[string]interface{}) (*pattern.CompiledPattern, []*pattern.MatchVariable, error) {
	// Extract variables with vars access
	variables := c.patternEngine.ExtractVariablesWithVars(line, vars)

	// A {{ _headers_ }} line captures its columns by position (#68).
	regexStr, headerVars, isHeaders, err := c.patternEngine.HeadersLine(line, variables)
	if err != nil {
		return nil, nil, err
	}
	if isHeaders {
		variables = headerVars
	} else {
		regexStr, err = c.patternEngine.GenerateRegexFromVariables(line, variables, exactSpace, exact)
		if err != nil {
			return nil, nil, err
		}
	}

	// Compile regex: TTP's regexes are Python's (#151).
	compiled, err := pyre.Compile(regexStr)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to compile regex: %w", err)
	}

	// Create variable map and preserve order
	varMap := make(map[string]*pattern.MatchVariable)
	varOrder := make([]string, len(variables))
	for i, v := range variables {
		varMap[v.Name] = v
		varOrder[i] = v.Name
	}

	cp := &pattern.CompiledPattern{
		Regex:         compiled,
		Variables:     varMap,
		VariableOrder: varOrder,
		Original:      line,
		Headers:       isHeaders,
	}
	cp.PopulateFlagsWithUses(variables)
	return cp, variables, nil
}

// chainProblemWarning is the compile warning for a match variable's chain()
// that brings in nothing, or drops a list item (#357, #843).
func chainProblemWarning(group, varName string, p pattern.ChainProblem) string {
	what := p.Call
	if n := len(p.Via); n > 0 {
		verb := "brings"
		if n > 1 {
			verb = "bring"
		}
		via := strings.Join(p.Via[:n-1], ", ")
		if via != "" {
			via += " and "
		}
		what = fmt.Sprintf("%s, which %s%s %s in,", p.Call, via, p.Via[n-1], verb)
	}
	prefix := fmt.Sprintf("group %q, match variable %q: %s", group, varName, what)
	switch p.Kind {
	case pattern.ChainNone:
		return fmt.Sprintf("%s names variable %q, whose value is None, so it is dropped, as in Python TTP (which logs that the chain var is not found)", prefix, p.Var)
	case pattern.ChainNotText:
		return fmt.Sprintf("%s names variable %q, whose value %s is not a string or a list of strings, so it is dropped; Python TTP fails to load the template", prefix, p.Var, call.Repr(p.Value))
	case pattern.ChainItemNotText:
		return fmt.Sprintf("%s names variable %q, whose item %d (%s) is not a string, so the item is dropped; Python TTP fails to load the template", prefix, p.Var, p.Item, call.Repr(p.Value))
	}
	return prefix + " names no variable the template is built with, so it is dropped, as in Python TTP: give the variable in <vars>, or with the Python-style API as ParserOptions.Vars or AddVars before AddTemplate (TTP's vars= and add_vars before add_template); a variable passed only when parsing comes too late"
}

// chainWithoutVariable fails the compile on a chain() without a
// positional argument, written ({{ x | chain }}) or implied by a variable
// named chain ({{ chain }}, #779): TTP's extract_chain reads its first
// argument when it loads the template, and fails with IndexError.
func chainWithoutVariable(group string, uses []*pattern.MatchVariable) error {
	for _, v := range uses {
		for _, f := range v.Functions {
			if pattern.FunctionName(f) != "chain" {
				continue
			}
			if cl, err := call.Parse(f); err != nil || len(cl.Args) > 0 {
				continue
			}
			named := ""
			if v.Name == "chain" {
				named = "; a match variable named chain runs chain() in Python TTP, so rename it"
			}
			return fmt.Errorf("group %q, match variable %q: %s: IndexError: list index out of range (Python TTP fails to load the template with this exception: chain() takes the name of a template variable%s)", group, v.Name, strings.TrimSpace(f), named)
		}
	}
	return nil
}

// repeatedVariable fails the compile on a template line that captures the
// same variable twice (#781): Python TTP gives each capture a named group
// of the variable's name, and Python's re fails the parse with
// "redefinition of group name". uses are the line's variables in template
// order, a name used twice once per use. As in TTP:
//   - ignore captures with no named group;
//   - the line's regex is cut at the first _start_ or _end_ variable and at
//     the first set() variable (regex_deleteVar), so the variables from
//     there on have none;
//   - TTP makes no regex for a line without text that has a set()
//     variable anywhere on it (get_regexes; its set() is a group default,
//     #588), so nothing on such a line counts;
//   - TTP names the group after the variable's name with each run of
//     non-word characters made "_" (and "_" before a leading digit), so
//     "a-b" and "a_b" clash.
//
// A standalone {{ _exact_ }} or {{ _exact_space_ }} is an indicator in
// gottp (#160), so it doesn't count.
func repeatedVariable(group, line string, uses []*pattern.MatchVariable) error {
	hasSet := func(v *pattern.MatchVariable) bool {
		return v != nil && slices.ContainsFunc(v.Functions, func(f string) bool { return pattern.FunctionName(f) == "set" })
	}
	text := strings.TrimSpace(variableSyntax.ReplaceAllString(line, ""))
	if text == "" && slices.ContainsFunc(uses, hasSet) {
		// TTP's get_regexes makes no regex for a line without text that
		// has an unconditional set() anywhere on it (ttp.py:1829).
		return nil
	}
	seen := make(map[string]string, len(uses))
	for _, v := range uses {
		if v == nil {
			continue
		}
		if v.Name == pattern.IndicatorStart || v.Name == pattern.IndicatorEnd || hasSet(v) {
			return nil
		}
		if v.Name == pattern.VarIgnore || pattern.IsExactIndicator(v.Name) {
			continue
		}
		key := ttpGroupName(v.Name)
		if first, ok := seen[key]; ok {
			what := fmt.Sprintf("variable %q", v.Name)
			if first != v.Name {
				what = fmt.Sprintf("variables %q and %q (both %q in Python TTP's regex)", first, v.Name, key)
			}
			return fmt.Errorf("group %q, line %q: %s captured twice on one line: Python TTP fails the parse with re.error: redefinition of group name '%s'; capture it once, or give the second capture another name", group, strings.TrimSpace(line), what, key)
		}
		seen[key] = v.Name
	}
	return nil
}

// ttpNameChars are the runs of characters Python's \W (Unicode) matches,
// and a leading digit.
var ttpNameChars = regexp.MustCompile(`[^\p{L}\p{N}_]+|^\p{Nd}`)

// ttpGroupName is the name Python TTP gives a variable's named group:
// re.sub(r"\W+|^(?=\d)", "_", name).
func ttpGroupName(name string) string {
	return ttpNameChars.ReplaceAllStringFunc(name, func(m string) string {
		if r, _ := utf8.DecodeRuneInString(m); unicode.IsDigit(r) {
			return "_" + m
		}
		return "_"
	})
}

// groupDefaults records the group defaults of a compiled line in last, as
// TTP's extract_set and extract_default do, each call replacing the one
// before: on a line with no text (cp.UnconditionalSet) a set() makes its
// argument, as Python reads it, the variable's default, so set(True) is a
// bool; a default() makes its one argument the default ("None" for any
// other number). It goes through every use of every variable in template
// order, a name used twice once per use, and the functions a chain()
// brings in (#580). setOnly gets each variable a set-only line sets or
// gives a default(): CompiledPattern.Variables keeps only a name's last
// use, so those defaults can't be read from the patterns later.
func groupDefaults(group string, cp *pattern.CompiledPattern, uses []*pattern.MatchVariable, last map[string]interface{}, setOnly map[string]bool) error {
	for _, v := range uses {
		for _, f := range v.Functions {
			switch pattern.FunctionName(f) {
			case "default":
				// extract_default skips these names (skip_defaults).
				switch v.Name {
				case pattern.IndicatorStart, pattern.IndicatorEnd, pattern.IndicatorLine, pattern.VarIgnore:
				default:
					var val interface{} = "None"
					if cl, err := call.Parse(f); err == nil && len(cl.Args) == 1 {
						val = cl.Args[0]
					}
					last[v.Name] = val
					if cp.UnconditionalSet {
						setOnly[v.Name] = true
					}
				}
			case "set":
				if !cp.UnconditionalSet {
					continue // a conditional set(): a function of the line
				}
				cl, err := call.Parse(f)
				if err != nil {
					continue
				}
				if len(cl.Args) == 0 {
					// extract_set reads data["args"][0] (#329): a
					// tuple when get_attributes evaluated text in the
					// parentheses, the empty list it starts with for a
					// bare name or set().
					kind := "list"
					if open := strings.Index(cl.Text, "("); open >= 0 && strings.HasSuffix(cl.Text, ")") && len(cl.Text)-open > 2 {
						kind = "tuple"
					}
					return fmt.Errorf("group %q, match variable %q: %s: IndexError: %s index out of range (Python TTP fails to load the template with this exception: a set() on a line without text takes its value as a positional argument)", group, v.Name, cl.Text, kind)
				}
				last[v.Name] = cl.Args[0]
				setOnly[v.Name] = true
			}
		}
	}
	return nil
}

// splitLines splits text into lines, preserving empty lines
func splitLines(text string) []string {
	// Use strings.Split to preserve empty lines
	return strings.Split(text, "\n")
}

// PythonMacroWarning is the compile warning of a template with a <macro
// language="python"> block, given once however many it has: gottp doesn't
// run Python macros, so a parse fails (macro.ErrPythonMacro) when it calls
// a macro such a block defines, or, while the template has one, a macro no
// block gottp runs defines (the Python block might).
func PythonMacroWarning() string {
	return `<macro language="python">: gottp doesn't run Python macros, so a parse fails when it calls a macro a Python block defines, or, while the template has a Python block, a macro no other block defines; leave the language attribute off to run the block as Starlark, which has Python's built-ins and runs most TTP macros as they are, or write the macro in Go (CompileOptions.Functions.Macro)`
}

// appendPythonMacroWarning appends PythonMacroWarning to warnings unless it
// is there already.
func appendPythonMacroWarning(warnings []string) []string {
	w := PythonMacroWarning()
	for _, have := range warnings {
		if have == w {
			return warnings
		}
	}
	return append(warnings, w)
}
