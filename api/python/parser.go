package python

import (
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/parser"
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
}

// parserTemplate is one added template and the pipeline cache its parses
// share, as a gottp.CompiledTemplate's do.
type parserTemplate struct {
	compiled  *compiler.CompiledTemplate
	pipelines *compiled.PipelineCache
}

// NewParser creates a new Python-compatible parser
func NewParser() *Parser {
	return &Parser{
		vars:    make(map[string]interface{}),
		results: []interface{}{},
	}
}

// AddTemplate adds a template to the parser. As Python TTP's add_template
// does, it reads template as the path of a template file when one is there
// (parser.ReadTemplateFile: a path absolute or relative to the working
// directory, then one inside TTP_TEMPLATES_DIR), and as template text
// otherwise. It compiles the template as gottp.CompileTemplate does
// (compiler.CompileText).
func (p *Parser) AddTemplate(template string) error {
	templateText := template
	content, found, err := parser.ReadTemplateFile(template)
	switch {
	case err != nil:
		return fmt.Errorf("template file %q: %w", template, err)
	case found:
		templateText = content
	case strings.HasPrefix(template, "ttp://"):
		// Python TTP reads it from the ttp_templates package.
		return fmt.Errorf("template %q: no file at path %q; gottp has no ttp_templates package, so it looks for the path without \"ttp://\" as a file", template, strings.TrimPrefix(template, "ttp://"))
	}
	ct, err := compiler.CompileText(templateText)
	if err != nil {
		return err
	}
	p.templates = append(p.templates, &parserTemplate{compiled: ct, pipelines: compiled.NewPipelineCache()})
	return nil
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
// first added (compiled.Runtime.ParseInputs).
func (p *Parser) Parse() error {
	p.results = []interface{}{}

	for _, t := range p.templates {
		runtime := compiled.NewRuntimeWithCache(t.compiled, nil, t.pipelines)
		result, err := runtime.ParseInputs(p.inputs, p.vars, nil)
		if err != nil {
			return fmt.Errorf("failed to parse with template: %w", err)
		}
		p.results = append(p.results, result)
	}

	return nil
}

// Result returns parsing results
func (p *Parser) Result() []interface{} {
	return p.results
}

// ClearInput clears all input data
func (p *Parser) ClearInput() {
	p.inputs = nil
}

// ClearResult clears all results
func (p *Parser) ClearResult() {
	p.results = []interface{}{}
}
