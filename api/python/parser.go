package python

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/input"
	"github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// Parser provides a Python-compatible API for TTP
type Parser struct {
	templates []*parserTemplate
	// inputs holds every AddInput call in order. A name may repeat: like
	// Python TTP's add_input, a second call with the same name adds one
	// more datum to that input instead of replacing it (#192).
	inputs  []compiled.Input
	vars    map[string]interface{}
	results []interface{}
	// sandbox is Options.Sandbox.
	sandbox bool
}

// Options are the options of NewParserWithOptions.
type Options struct {
	// Sandbox turns off every side effect a template could cause, for
	// templates from an untrusted source, as gottp.CompileOptions.Sandbox
	// does: AddTemplate reads its argument only as template text, never
	// as a path, and a template that would read or write files, send
	// packets, print or run Python fails to add (or, for what shows only
	// when it runs, to parse).
	Sandbox bool
}

// parserTemplate is one template a parse runs and the pipeline cache its
// parses share, as a gottp.CompiledTemplate's do: an added template, or
// one child template of an added template with child <template>s.
type parserTemplate struct {
	name      string
	compiled  *compiler.CompiledTemplate
	pipelines *compiled.PipelineCache
	// own is set for a root template's own tags, which Python TTP doesn't
	// parse (compiled.ChildTemplate.Own).
	own bool
}

// NewParser creates a new Python-compatible parser
func NewParser() *Parser {
	return NewParserWithOptions(nil)
}

// policy is the parser's side-effect policy (Options.Sandbox).
func (p *Parser) policy() sandbox.Policy {
	return sandbox.Policy{Enabled: p.sandbox}
}

// NewParserWithOptions creates a new Python-compatible parser with
// options; nil options are NewParser's.
func NewParserWithOptions(options *Options) *Parser {
	p := &Parser{
		vars:    make(map[string]interface{}),
		results: []interface{}{},
	}
	if options != nil {
		p.sandbox = options.Sandbox
	}
	return p
}

// AddTemplate adds a template to the parser. As Python TTP's add_template
// does, it reads template as the path of a template file when one is there
// (parser.ReadTemplateFile: a path absolute or relative to the working
// directory, then one inside TTP_TEMPLATES_DIR), as the path of a
// directory of templates when one is there (each file in it is a template
// of its own, as below), and as template text otherwise. It compiles the
// template as gottp.CompileTemplate does (compiler.CompileText). Template
// text from an untrusted source is not safe here, nor in
// gottp.CompileTemplate: its <extend template=...>, <vars include=...>,
// <lookup include=...>, <input url=...> and group input= read any file the
// process can, and the text can show in errors, warnings and results. A
// parser made with Options.Sandbox reads template only as template text,
// and refuses those reads and the template's other side effects; it fails
// with an error matching sandbox.ErrDisallowed for a template that looks
// like a path (looksLikePath), which it doesn't read. A
// template with child <template>s adds each child as a template
// of its own, as Python TTP's add_template does (compiled.ChildTemplates):
// each gets its own item in Result. A root with groups of its own adds its
// own tags too, whose results Result gives after every template's.
//
// A directory adds each file in it (not its subdirectories) as a template,
// whatever its name: hidden files and files of any extension too, as in
// Python TTP. Python TTP takes them in os.listdir's order, which is the
// file system's; gottp sorts them by name. A file that fails to compile
// fails the call, and adds no template from the directory.
func (p *Parser) AddTemplate(template string) error {
	if p.sandbox {
		if looksLikePath(template) {
			return fmt.Errorf("%w: pass the template's text, as a parser made with Options.Sandbox reads its argument only as template text", &sandbox.Error{What: fmt.Sprintf("AddTemplate(%q) gives a path to read the template from", template)})
		}
		templates, err := p.compileTemplate(template)
		if err != nil {
			return err
		}
		p.templates = append(p.templates, templates...)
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
		return p.addTemplateDir(template)
	case p.isTemplatesDirDir(template):
		// Python TTP looks for a directory only as given, so it reads
		// the path as template text.
		return fmt.Errorf("template %q is a directory inside TTP_TEMPLATES_DIR: Python TTP loads a directory of templates only from a path absolute or relative to the working directory, and reads this one as template text; give the directory's path", template)
	case strings.HasPrefix(template, "ttp://"):
		// Python TTP reads it from the ttp_templates package.
		return fmt.Errorf("template %q: no file at path %q; gottp has no ttp_templates package, so it looks for the path without \"ttp://\" as a file", template, strings.TrimPrefix(template, "ttp://"))
	}
	templates, err := p.compileTemplate(templateText)
	if err != nil {
		return err
	}
	p.templates = append(p.templates, templates...)
	return nil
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
// the template, or each of its child templates (and its own tags).
func (p *Parser) compileTemplate(templateText string) ([]*parserTemplate, error) {
	ct, err := compiler.CompileTextWithOptions(templateText, compiler.Options{Sandbox: p.sandbox})
	if err != nil {
		return nil, err
	}
	if children := compiled.ChildTemplates(ct); children != nil {
		var templates []*parserTemplate
		for _, c := range children {
			templates = append(templates, &parserTemplate{name: c.Name, compiled: c.Compiled, pipelines: c.Pipelines, own: c.Own})
		}
		return templates, nil
	}
	return []*parserTemplate{{name: ct.Name, compiled: ct, pipelines: compiled.NewPipelineCache()}}, nil
}

// addTemplateDir adds each file in the directory dir as a template, in
// name order, as Python TTP's load_files(read=True) reads a directory.
func (p *Parser) addTemplateDir(dir string) error {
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
		t, err := p.compileTemplate(string(b))
		if err != nil {
			return fmt.Errorf("template file %q: %w", f, err)
		}
		templates = append(templates, t...)
	}
	p.templates = append(p.templates, templates...)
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

// AddInput adds input data to the parser, under inputName ("Default_Input"
// when empty). Adding data under a name already used keeps both: each is
// parsed, after the earlier ones of that name, as in Python TTP.
func (p *Parser) AddInput(data, inputName string) {
	if inputName == "" {
		inputName = "Default_Input"
	}
	p.inputs = append(p.inputs, compiled.Input{Name: inputName, Data: data})
}

// AddVars adds variables to the parser
func (p *Parser) AddVars(vars map[string]interface{}) {
	if p.vars == nil {
		p.vars = make(map[string]interface{})
	}
	for k, v := range vars {
		p.vars[k] = v
	}
}

// Parse parses all inputs with all templates. With results="per_input" a
// template's result has one item per datum, in Python TTP's order: the
// template's <input> tags first, then each input name in the order it was
// first added (compiled.Runtime.ParseInputs). Every input is parsed by
// every template, child templates included, as Python TTP's
// add_input(template_name="_all_") adds it. A template's deepdiff
// template_before can name a template added (or a child template) before
// it.
func (p *Parser) Parse() error {
	p.results = []interface{}{}

	for i, t := range p.templates {
		runtime := compiled.NewRuntimeWithCache(t.compiled, nil, t.pipelines)
		opts := &compiled.ParseOptions{TemplateResults: func(name string) (interface{}, bool) {
			for j := 0; j < i; j++ {
				if p.templates[j].name == name {
					return p.results[j], true
				}
			}
			return nil, false
		}}
		result, err := runtime.ParseInputs(p.inputs, p.vars, opts)
		if err != nil {
			return fmt.Errorf("failed to parse with template: %w", err)
		}
		p.results = append(p.results, result)
	}

	return nil
}

// Result returns parsing results, one item per template: Python TTP's
// result(), whose structure is "list". A template with child <template>s
// gives one item per child. The own results of root templates that have
// groups of their own, which Python TTP doesn't have, come after every
// other template's, so those keep TTP's positions.
func (p *Parser) Result() []interface{} {
	hasOwn := false
	for _, t := range p.templates {
		hasOwn = hasOwn || t.own
	}
	if !hasOwn {
		return p.results
	}
	out := make([]interface{}, 0, len(p.results))
	var own []interface{}
	for i, r := range p.results {
		if i < len(p.templates) && p.templates[i].own {
			own = append(own, r)
			continue
		}
		out = append(out, r)
	}
	return append(out, own...)
}

// ResultDictionary returns parsing results keyed by template name: Python
// TTP's result(structure="dictionary"). A template's name is its name
// attribute ("_root_template_" when it has none); a child template without
// one is named by its index among its parent's child templates ("0", "1",
// ...). Of two templates with one name the later one's results are kept,
// as in TTP, except that a root template's own results, which TTP doesn't
// have, never replace another template's.
func (p *Parser) ResultDictionary() map[string]interface{} {
	m := make(map[string]interface{}, len(p.results))
	for i, r := range p.results {
		if i >= len(p.templates) {
			continue
		}
		t := p.templates[i]
		if _, taken := m[t.name]; t.name != "" && !(t.own && taken) {
			m[t.name] = r
		}
	}
	return m
}

// ClearInput clears all input data
func (p *Parser) ClearInput() {
	p.inputs = nil
}

// ClearResult clears all results
func (p *Parser) ClearResult() {
	p.results = []interface{}{}
}
