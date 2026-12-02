package parser

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/smhook"
	"github.com/roc-ops/gottp/internal/yang"
)

// Gate 2 rule ids (Failure.Rule).
const (
	// RuleSchemaModule: schema.yang doesn't load on its own (a syntax
	// error, an import of a module it doesn't hold, an unknown type), or
	// holds other than exactly one module.
	RuleSchemaModule = "schema-module"
	// RuleSchemaBinding: no group of the template binds to schema.yang's
	// module with yang=, or a yang= names another module.
	RuleSchemaBinding = "schema-binding"
	// RuleYANGError: the output breaks the schema (a YANG error).
	RuleYANGError = "yang-error"
	// RuleYANGWarning: YANG validation warned about the output, such as
	// a field the schema doesn't define. Gate 2 counts a warning as a
	// failure.
	RuleYANGWarning = "yang-warning"
)

// Gate2Result is the outcome of gate 2 over every sample of a parser.
type Gate2Result struct {
	// Passed is true when there are no failures. Gate 2 has no warnings:
	// a YANG warning is a failure.
	Passed bool `json:"passed"`
	// Module is the name of the module schema.yang holds; empty when it
	// can't be read.
	Module string `json:"module,omitempty"`
	// Failures are sorted: schema failures (no sample) first, then by
	// sample, line and rule.
	Failures []Failure `json:"failures"`
}

// ErrNoSchema is returned by Gate2 for a parser without schema.yang.
var ErrNoSchema = errors.New("the parser has no " + SchemaFile + ", so gate 2 doesn't apply")

// Gate2 runs gate 2 over every sample of p: it parses each sample with the
// template compiled with CompileOptions.Sandbox and validates the output
// against p's standalone schema.yang, through the template's yang=
// bindings. A YANG error and a YANG warning are each a failure. It fails
// too when schema.yang doesn't load on its own, or when the template
// doesn't bind to its module. Gate 2 never writes.
//
// It returns ErrNoSchema for a parser without schema.yang.
func (p *Parser) Gate2() (*Gate2Result, error) {
	if p.Schema == nil {
		return nil, ErrNoSchema
	}
	r := p.prepare()
	res := &Gate2Result{Module: r.module, Failures: append([]Failure{}, r.schemaFailures...)}
	if r.ct != nil {
		for _, s := range p.Samples {
			out := r.run(s)
			res.Failures = append(res.Failures, out.gate2...)
			if out.parseFailure != nil {
				res.Failures = append(res.Failures, *out.parseFailure)
			}
		}
	} else if r.compileFailure != nil {
		res.Failures = append(res.Failures, *r.compileFailure)
	}
	sortFailures(res.Failures)
	res.Passed = len(res.Failures) == 0
	return res, nil
}

// engineRun holds what parsing p's samples needs: the compiled template
// and, with a schema, the YANG modules and the schema-level failures.
type engineRun struct {
	p              *Parser
	ct             *gottp.CompiledTemplate
	compileFailure *Failure
	info           *templateInfo
	module         string
	mods           *gottp.YANGModules
	// schemaFailures are gate 2 failures of the schema and template
	// alone; with any, gate 2 doesn't validate the samples.
	schemaFailures []Failure
	// unboundSchema is a check failure: a yang= binding with no schema.
	unboundSchema *Failure
}

func (p *Parser) prepare() *engineRun {
	r := &engineRun{p: p}
	text := string(p.Template)
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		r.compileFailure = &Failure{Rule: RuleCompile, Message: err.Error()}
	} else if cc := smhook.Compiled(ct); cc == nil {
		r.compileFailure = &Failure{Rule: RuleCompile, Message: "gottp can't read the compiled template"}
	} else {
		r.ct = ct
		r.info = analyzeTemplate(text, cc)
	}

	if p.Schema == nil {
		if r.info != nil {
			for _, b := range r.bindings() {
				r.unboundSchema = &Failure{Rule: RuleSchemaMissing, Message: fmt.Sprintf("the template binds group %s with yang=%q, but the parser has no %s to validate against: add the schema or remove the binding", b.group, b.value, SchemaFile), TemplateLine: b.line, TemplateText: r.templateLine(b.line)}
				break
			}
		}
		return r
	}
	name, err := schemaModuleName(p.Schema)
	if err != nil {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaModule, Message: err.Error(), Validation: &ValidationError{Severity: SeverityError, Message: err.Error()}})
		return r
	}
	r.module = name
	if err := CheckYANGModule(name, string(p.Schema), nil); err != nil {
		ve := err.(*ValidationError)
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaModule, Message: ve.Message + " (" + SchemaFile + " must stand alone: it can import no other module)", Validation: ve})
		return r
	}
	r.mods = &gottp.YANGModules{Modules: map[string]string{name: string(p.Schema)}}
	if r.info == nil {
		return r
	}
	bound := false
	for _, b := range r.bindings() {
		mod, _, _ := strings.Cut(b.value, ":")
		if mod == name {
			bound = true
			continue
		}
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("group %s binds yang=%q, which names module %q; the template can bind only to %s's module %q", b.group, b.value, mod, SchemaFile, name), TemplateLine: b.line, TemplateText: r.templateLine(b.line)})
	}
	if !bound && len(r.schemaFailures) == 0 {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("no group binds to %s's module %q: add yang=\"%s:<path to list>\" to the group whose records it describes", SchemaFile, name, name)})
	}
	return r
}

type binding struct {
	group, value string
	line         int
}

// bindings lists the template's yang= attributes, in template order.
func (r *engineRun) bindings() []binding {
	var out []binding
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, g := range gs {
			if v, ok := g.cg.Attributes["yang"]; ok {
				out = append(out, binding{group: groupLabel(g.cg), value: v, line: g.tagLine})
			}
			walk(g.children)
		}
	}
	walk(r.info.groups)
	return out
}

func groupLabel(cg *compiler.CompiledGroup) string {
	if n := cg.Attributes["name"]; n != "" {
		return fmt.Sprintf("%q", n)
	}
	return "(unnamed)"
}

func (r *engineRun) templateLine(n int) string {
	if r.info == nil || n < 1 || n > len(r.info.lines) {
		return ""
	}
	return strings.TrimSpace(r.info.lines[n-1])
}

// sampleRun is one sample parsed for gate 2 and the compare.
type sampleRun struct {
	// output is the parse's output as JSON; nil when the parse failed.
	output json.RawMessage
	// gate2 lists the sample's YANG failures (with a schema that loads).
	gate2 []Failure
	// parseFailure is set when the parse, or turning its output into
	// JSON, failed.
	parseFailure *Failure
}

// run parses s, validating against the schema when it loads and the
// template binds to it. r.ct must be set.
func (r *engineRun) run(s Sample) *sampleRun {
	out := &sampleRun{}
	opts := &gottp.ParseOptions{EnableSourceMap: true}
	validate := r.mods != nil && len(r.schemaFailures) == 0
	if validate {
		opts.YANGModules = r.mods
	}
	res, err := r.ct.ParseWithValidation(gottp.Inputs{sampleInput: string(s.Text)}, nil, opts)
	if err != nil {
		out.parseFailure = &Failure{Rule: RuleParse, Message: err.Error(), Sample: s.Name}
		return out
	}
	b, err := json.Marshal(res.Data)
	if err != nil {
		out.parseFailure = &Failure{Rule: RuleParse, Message: "the output can't be written as JSON: " + err.Error(), Sample: s.Name}
		return out
	}
	out.output = b
	if validate {
		out.gate2 = r.validationFailures(s.Name, res.ValidationResults)
	}
	return out
}

func (r *engineRun) validationFailures(sample string, results map[string]*yang.ValidationResult) []Failure {
	keys := make([]string, 0, len(results))
	for k := range results {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Failure
	for _, k := range keys {
		vr := results[k]
		if vr == nil {
			continue
		}
		add := func(errs []*yang.ValidationError, severity, rule string) {
			for _, e := range errs {
				ve := &ValidationError{Severity: severity, Message: e.Message, Module: r.module, Group: e.GroupName, Path: e.Path, Field: e.Field, Line: e.Line, Column: e.Column}
				if ve.Group == "" {
					ve.Group = k
				}
				f := Failure{Rule: rule, Message: ve.Error(), Sample: sample, Validation: ve}
				if e.Line > 0 {
					f.Lines = []int{e.Line}
				}
				if line := r.groupLine(ve.Group); line > 0 {
					f.TemplateLine, f.TemplateText = line, r.templateLine(line)
				}
				out = append(out, f)
			}
		}
		add(vr.Errors, SeverityError, RuleYANGError)
		add(vr.Warnings, SeverityWarning, RuleYANGWarning)
	}
	return out
}

// groupLine returns the <group> tag line of the yang= group named name
// (a validation result's group), or 0.
func (r *engineRun) groupLine(name string) int {
	name, _, _ = strings.Cut(name, "[")
	for _, b := range r.bindings() {
		if b.group == fmt.Sprintf("%q", name) || b.group == fmt.Sprintf("%q", name+"*") {
			return b.line
		}
	}
	return 0
}
