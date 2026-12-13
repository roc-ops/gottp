package parser

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pyjson"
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
	// module with yang=, a yang= names another module, or a data group is
	// neither bound nor inside a bound group (void groups don't count), so
	// some output would go unchecked.
	RuleSchemaBinding = "schema-binding"
	// RuleYANGError: the output breaks the schema (a YANG error).
	RuleYANGError = "yang-error"
	// RuleYANGWarning: YANG validation warned about the output, such as
	// a field the schema doesn't define. Gate 2 counts a warning as a
	// failure.
	RuleYANGWarning = "yang-warning"
	// RuleEmptyOutput: no bound group made a record from the sample, so
	// nothing of it was checked against the schema, and the manifest
	// doesn't mark the sample expect_empty.
	RuleEmptyOutput = "empty-output"
	// RuleExpectEmpty: the sample is marked expect_empty, but the output
	// has records.
	RuleExpectEmpty = "expect-empty"
	// RuleInputGroupName: two top-level data groups of a multi-input
	// parser that read different inputs share a name (their first path
	// segment), so one name would stand for two inputs' records.
	RuleInputGroupName = "input-group-name"
	// RuleInputOutputShape: a multi-input parser's output for a sample
	// isn't one element per input (results="per_template", or an <input>
	// tag), so gate 2 can't judge each input's records.
	RuleInputOutputShape = "input-output-shape"
	// RuleNonFiniteNumber: the output holds NaN or an infinity, which JSON
	// can't hold (Python TTP writes them as NaN and Infinity, which aren't
	// JSON). A gate 2 failure when gate 2 runs, else a gate 1 failure.
	RuleNonFiniteNumber = "non-finite-number"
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

// ErrNoSchema is returned by Gate2 for a parser without schema.yang and
// without a binding to a standard YANG model.
var ErrNoSchema = errors.New("the parser has no " + SchemaFile + " and no binding, so gate 2 doesn't apply")

// Gate2 runs gate 2 over every sample of p: it parses each sample with the
// template compiled with CompileOptions.Sandbox and validates the output
// against p's standalone schema.yang, through the template's yang=
// bindings. A YANG error and a YANG warning are each a failure. It fails
// too when schema.yang doesn't load on its own, or when the template
// doesn't bind to its module. Gate 2 never writes.
//
// A parser bound to a standard YANG model (Manifest.Binding) is validated
// against the schema context of its pinned modules instead, read from
// p.StandardModules; a pinned module that is missing, in another
// revision, or with another SHA-256, and a module of the closure the
// binding doesn't pin, is each its own gate 2 failure
// (RuleStandardModuleMissing and the rules after it). Its result has no
// Module.
//
// It returns ErrNoSchema for a parser with neither.
func (p *Parser) Gate2() (*Gate2Result, error) {
	if p.Schema == nil && !p.Bound() {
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
	r.stamp(res.Failures)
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
	// bindsModule says whether a yang= binding may name module mod: the
	// one module-name rule gate 2 holds every binding to (bindable), set
	// with mods.
	bindsModule func(mod string) bool
	// schemaFailures are gate 2 failures of the schema and template
	// alone; with any, gate 2 doesn't validate the samples.
	schemaFailures []Failure
	// unboundSchema is a check failure: a yang= binding with no schema.
	unboundSchema *Failure
	// inputOrder names, for a multi-input parser, the input each element
	// of the output comes from (outputInputs); nil when it can't be told.
	inputOrder []string
	// fingerprints stamps failures with their fingerprints (stamp).
	fingerprints *fingerprinter
	// bindingsList caches bindings, built once (bindingsOnce).
	bindingsOnce sync.Once
	bindingsList []binding
}

// stamp sets the fingerprint of every failure of fs that has none.
func (r *engineRun) stamp(fs []Failure) {
	if r.fingerprints == nil {
		r.fingerprints = newFingerprinter(r.p, r.info)
	}
	r.fingerprints.stamp(fs)
}

// SchemaModules returns the YANG modules gate 2 checks the template's
// yang= bindings against: the schema, the bundle's files or the bound
// standard modules (name to text). It is nil when the parser has none
// gate 2 can load. binds reports whether gate 2 lets a yang= value name
// its module (the text before its first ":"): it is exactly the rule gate
// 2 refuses a binding by with schema-binding, before it resolves any
// path, so a value binds refuses is never resolved. With no modules,
// binds refuses every value.
func (p *Parser) SchemaModules() (modules map[string]string, binds func(yang string) bool) {
	r := p.prepare()
	if r.mods == nil {
		return nil, func(string) bool { return false }
	}
	out := make(map[string]string, len(r.mods.Modules))
	for k, v := range r.mods.Modules {
		out[k] = v
	}
	return out, func(v string) bool {
		_, ok := r.bindable(v)
		return ok
	}
}

// bindable cuts the module a yang= value v names (the text before its
// first ":", all of v when it has none) and says whether gate 2 lets a
// binding name it.
func (r *engineRun) bindable(v string) (mod string, ok bool) {
	mod, _, _ = strings.Cut(v, ":")
	return mod, r.bindsModule != nil && r.bindsModule(mod)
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
		if p.Manifest.MultiInput() {
			r.inputOrder = r.outputInputs()
		}
	}

	if p.bundle != nil {
		r.prepareBundle(p.bundle)
		return r
	}
	if p.Bound() {
		r.prepareStandard()
		return r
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
	r.bindsModule = func(mod string) bool { return mod == name }
	if r.info == nil {
		return r
	}
	bound := false
	for _, b := range r.bindings() {
		mod, ok := r.bindable(b.value)
		if ok {
			bound = true
			continue
		}
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: wrongModule(b, mod, fmt.Sprintf("the template can bind only to %s's module %q", SchemaFile, name), name), TemplateLine: b.line, TemplateText: r.templateLine(b.line)})
	}
	if !bound && len(r.schemaFailures) == 0 {
		r.schemaFailures = append(r.schemaFailures, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("no group binds to %s's module %q: add yang=\"%s:<path to list>\" to the group whose records it describes", SchemaFile, name, name)})
	}
	if bound {
		r.schemaFailures = append(r.schemaFailures, r.uncovered()...)
	}
	if p.Manifest.MultiInput() {
		r.schemaFailures = append(r.schemaFailures, r.sharedNames()...)
	}
	return r
}

// outputInputs names the input each element of a multi-input parser's
// output comes from. The engine gives one element per input, in the order
// the inputs are first named by the top-level groups' input= (group by
// group, a comma list in its order; a name that isn't a declared input
// gives no element), then the declared inputs no group names, sorted. An <input> tag adds and reorders inputs, so with one the order
// can't be told (nil; gate 1's input-routing rule fails it).
func (r *engineRun) outputInputs() []string {
	if len(r.info.compiled.Inputs) > 0 {
		return nil
	}
	var out []string
	for _, g := range r.info.groups {
		v, ok := inputAttr(g.cg)
		if !ok {
			continue
		}
		for _, n := range strings.Split(v, ",") {
			// Only passed inputs give an element: the declared ones.
			if n = strings.TrimSpace(n); r.p.Manifest.Inputs[n] != "" && !containsString(out, n) {
				out = append(out, n)
			}
		}
	}
	for _, n := range r.p.Manifest.InputNames() {
		if !containsString(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// sharedNames reports top-level data groups of a multi-input parser that
// read different inputs but share a name (the first segment of the group's
// path, without its "*"), which would stand for two inputs' records in
// the schema. Void groups make no output and don't count. Each name is
// reported once, at its second group.
func (r *engineRun) sharedNames() []Failure {
	type first struct {
		input string
		g     *tmplGroup
	}
	seen := map[string]first{}
	reported := map[string]bool{}
	var out []Failure
	for _, g := range r.info.groups {
		if g.void {
			continue
		}
		input, _ := inputAttr(g.cg)
		name := topName(g.cg)
		f, ok := seen[name]
		if !ok {
			seen[name] = first{input, g}
			continue
		}
		if f.input == input || reported[name] {
			continue
		}
		reported[name] = true
		out = append(out, Failure{Rule: RuleInputGroupName, Message: fmt.Sprintf("top-level groups %s (input=%q, template line %d) and %s (input=%q) share the name %q: two inputs' records may not share a top-level name, or one name in the schema stands for both; rename one", groupLabel(f.g.cg), f.input, f.g.tagLine, groupLabel(g.cg), input, name), TemplateLine: g.tagLine, TemplateText: r.templateLine(g.tagLine)})
	}
	return out
}

// topName is the name a top-level group's records get in the output: the
// first segment of its name's path, without "*"; "_anonymous_" for a
// group with no name.
func topName(cg *compiler.CompiledGroup) string {
	name := strings.TrimLeft(cg.Attributes["name"], "/")
	name, _, _ = strings.Cut(name, ".")
	name = strings.TrimRight(name, "*")
	if name == "" {
		return "_anonymous_"
	}
	return name
}

// uncovered reports each data group that is neither bound with yang= nor
// inside a bound group: its values would reach the output unchecked. Void
// groups make no output, so they don't count. Only the outermost such
// group is reported: everything inside it is below unchecked output.
func (r *engineRun) uncovered() []Failure {
	var out []Failure
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, g := range gs {
			if _, bound := g.cg.Attributes["yang"]; bound {
				continue
			}
			if g.void {
				walk(g.children)
				continue
			}
			out = append(out, Failure{Rule: RuleSchemaBinding, Message: fmt.Sprintf("group %s is a data group with no yang= binding and no bound group around it, so its output isn't checked against %s: bind it with yang=, or move it inside a bound group", groupLabel(g.cg), SchemaFile), TemplateLine: g.tagLine, TemplateText: r.templateLine(g.tagLine)})
		}
	}
	walk(r.info.groups)
	return out
}

type binding struct {
	group, value string
	line         int
	// input is the input= of the group's top-level group: the input whose
	// capture the group reads (empty for a single-command parser).
	input string
	// unnamed is, for a child group without a name=, the name its YANG
	// validation results have: its parent's and "(unnamed)" (#714).
	unnamed string
}

// bindings lists the template's yang= attributes, in template order,
// built once per run (groupBinding asks for them per finding). The list
// is shared: callers don't change it.
func (r *engineRun) bindings() []binding {
	r.bindingsOnce.Do(func() { r.bindingsList = r.buildBindings() })
	return r.bindingsList
}

func (r *engineRun) buildBindings() []binding {
	var out []binding
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, g := range gs {
			if v, ok := g.cg.Attributes["yang"]; ok {
				top := g
				for top.parent != nil {
					top = top.parent
				}
				input, _ := inputAttr(top.cg)
				out = append(out, binding{group: groupLabel(g.cg), value: v, line: g.tagLine, input: input, unnamed: unnamedLabel(g)})
			}
			walk(g.children)
		}
	}
	walk(r.info.groups)
	return out
}

// wrongModule says why binding b, whose path names module mod, is refused:
// can says which modules it may name. A path with no module prefix
// (#716) is told so, with example, a module it may name, as the prefix to
// add: which module an unprefixed path names isn't left to the module set.
func wrongModule(b binding, mod, can, example string) string {
	if !strings.Contains(b.value, ":") {
		return fmt.Sprintf("group %s binds yang=%q, which has no module prefix; %s: write yang=%q", b.group, b.value, can, example+":"+strings.TrimPrefix(b.value, "/"))
	}
	return fmt.Sprintf("group %s binds yang=%q, which names module %q; %s", b.group, b.value, mod, can)
}

// unnamedLabel is the name the YANG validation results of g, a child
// group without a name=, have (as the engine names it): its parent's name,
// or its parent's unnamedLabel, and "(unnamed)", or "(unnamed N)" when the
// parent has several, N counting them from 1. "" for any other group.
func unnamedLabel(g *tmplGroup) string {
	if !isUnnamed(g) {
		return ""
	}
	n, i := 0, 0
	for _, c := range g.parent.children {
		if isUnnamed(c) {
			n++
			if c == g {
				i = n
			}
		}
	}
	u := "(unnamed)"
	if n > 1 {
		u = fmt.Sprintf("(unnamed %d)", i)
	}
	p := unnamedLabel(g.parent)
	if p == "" {
		p = g.parent.cg.Name
	}
	if p == "" {
		return u
	}
	return p + " " + u
}

// isUnnamed reports whether g is a child group without a name=.
func isUnnamed(g *tmplGroup) bool {
	_, named := g.cg.Attributes["name"]
	return g.parent != nil && !named && g.cg.Name == ""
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
	// sourceMap is the parse's source map.
	sourceMap *gottp.SourceMap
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
	res, err := r.ct.ParseWithValidation(s.engineInputs(), nil, r.p.Limits.parseOptions(opts))
	if err != nil {
		r.p.Limits.note(err)
		out.parseFailure = &Failure{Rule: RuleParse, Message: err.Error(), Sample: s.Name}
		return out
	}
	if at, v, ok := nonFinite(res.Data, ""); ok {
		out.parseFailure = &Failure{Rule: RuleNonFiniteNumber, Message: fmt.Sprintf("the output holds %s at %q, which JSON can't hold (Python TTP writes it so, but that isn't JSON): capture the value with a pattern that can't match nan or inf, or don't convert it to a float", pyjson.FloatRepr(mustFloat(v)), at), Sample: s.Name}
		return out
	}
	b, err := pyjson.DumpsCompact(res.Data)
	if err != nil {
		out.parseFailure = &Failure{Rule: RuleParse, Message: "the output can't be written as JSON: " + err.Error(), Sample: s.Name}
		return out
	}
	out.output = json.RawMessage(b)
	out.sourceMap = res.SourceMap
	if validate {
		out.gate2 = r.validationFailures(s.Name, res.ValidationResults)
		if s.Inputs != nil {
			out.gate2 = append(out.gate2, r.emptyInputs(s, res.Data)...)
			return out
		}
		empty := emptyOutput(res.Data)
		switch {
		case empty && !s.Meta.ExpectEmpty.All:
			out.gate2 = append(out.gate2, Failure{Rule: RuleEmptyOutput, Message: "no bound group made a record from this sample, so nothing in it was checked against " + SchemaFile + ": fix the template, or, if the command legitimately prints nothing to record, mark the sample expect_empty: true in " + ManifestFile, Sample: s.Name})
		case !empty && s.Meta.ExpectEmpty.All:
			out.gate2 = append(out.gate2, Failure{Rule: RuleExpectEmpty, Message: "the sample is marked expect_empty in " + ManifestFile + ", but the output has records: remove the mark, or fix the template", Sample: s.Name})
		}
	}
	return out
}

// emptyInputs is gate 2's empty check on a multi-input parser's sample s,
// input by input: each input's element of the output (data) must have a
// record unless the sample lists the input under expect_empty, and must
// have none if it does. When the elements can't be told apart (an <input>
// tag, which gate 1 fails, or output of another shape, such as
// results="per_template") it fails RuleInputOutputShape rather than
// judging the output as a whole.
func (r *engineRun) emptyInputs(s Sample, data any) []Failure {
	listed := s.Meta.ExpectEmpty.Inputs
	elems, ok := data.([]any)
	if !ok || r.inputOrder == nil || len(elems) != len(r.inputOrder) {
		return []Failure{{Rule: RuleInputOutputShape, Message: fmt.Sprintf("the output isn't one element per input (%d declared), so gate 2 can't tell which input's capture made which records, or judge expect_empty: route each top-level group to one declared input, and drop results=\"per_template\" and any <input> tag", len(s.Inputs)), Sample: s.Name}}
	}
	var out []Failure
	for i, name := range r.inputOrder {
		empty := emptyOutput(elems[i])
		cmd := r.p.Manifest.Inputs[name]
		switch {
		case empty && !containsString(listed, name):
			out = append(out, Failure{Rule: RuleEmptyOutput, Message: fmt.Sprintf("no bound group made a record from this sample's %q capture (%s), so nothing in it was checked against %s: fix the template, or, if the command legitimately prints nothing to record, list %q under the sample's expect_empty in %s", name, cmd, SchemaFile, name, ManifestFile), Sample: s.Name, Input: name})
		case !empty && containsString(listed, name):
			out = append(out, Failure{Rule: RuleExpectEmpty, Message: fmt.Sprintf("the sample lists %q under expect_empty in %s, but the output from its %q capture (%s) has records: remove it from the list, or fix the template", name, ManifestFile, name, cmd), Sample: s.Name, Input: name})
		}
	}
	return out
}

// emptyOutput reports whether a parse's output holds no record: every
// result is an empty object (or an empty list of them).
func emptyOutput(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case []any:
		for _, e := range v {
			if !emptyOutput(e) {
				return false
			}
		}
		return true
	case map[string]any:
		return len(v) == 0
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if !emptyOutput(rv.Index(i).Interface()) {
				return false
			}
		}
		return true
	case reflect.Map:
		return rv.Len() == 0
	}
	return false
}

// nonFinite finds a NaN or infinite float in v, returning its JSON
// Pointer and the value.
func nonFinite(v any, at string) (string, any, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return at, x, true
		}
	case float32:
		if f := float64(x); math.IsNaN(f) || math.IsInf(f, 0) {
			return at, x, true
		}
	case []any:
		for i, e := range x {
			if p, f, ok := nonFinite(e, at+"/"+strconv.Itoa(i)); ok {
				return p, f, true
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if p, f, ok := nonFinite(x[k], at+"/"+EscapePointerToken(k)); ok {
				return p, f, true
			}
		}
	default:
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Slice, reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				if p, f, ok := nonFinite(rv.Index(i).Interface(), at+"/"+strconv.Itoa(i)); ok {
					return p, f, true
				}
			}
		case reflect.Map:
			if rv.Type().Key().Kind() != reflect.String {
				return "", nil, false
			}
			keys := make([]string, 0, rv.Len())
			for _, k := range rv.MapKeys() {
				keys = append(keys, k.String())
			}
			sort.Strings(keys)
			for _, k := range keys {
				if p, f, ok := nonFinite(rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key())).Interface(), at+"/"+EscapePointerToken(k)); ok {
					return p, f, true
				}
			}
		case reflect.Pointer, reflect.Interface:
			if !rv.IsNil() {
				return nonFinite(rv.Elem().Interface(), at)
			}
		}
	}
	return "", nil, false
}

func mustFloat(v any) float64 {
	if f, ok := v.(float32); ok {
		return float64(f)
	}
	return v.(float64)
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
				if ve.Module == "" {
					// A bound parser's groups may bind several modules.
					ve.Module, _, _ = strings.Cut(e.Path, ":")
				}
				if ve.Group == "" {
					ve.Group = k
				}
				f := Failure{Rule: rule, Message: ve.Error(), Sample: sample, Validation: ve}
				if e.Line > 0 {
					f.Lines = []int{e.Line}
				}
				if b := r.groupBinding(ve.Group); b != nil {
					if b.line > 0 {
						f.TemplateLine, f.TemplateText = b.line, r.templateLine(b.line)
					}
					// A multi-input parser's sample line is a line of
					// the bound group's input's capture.
					if r.p.Manifest.MultiInput() {
						f.Input = b.input
					}
				}
				out = append(out, f)
			}
		}
		add(vr.Errors, SeverityError, RuleYANGError)
		add(vr.Warnings, SeverityWarning, RuleYANGWarning)
	}
	return out
}

// groupBinding returns the binding of the yang= group named name (a
// validation result's group), or nil.
func (r *engineRun) groupBinding(name string) *binding {
	name, _, _ = strings.Cut(name, "[")
	for _, b := range r.bindings() {
		if b.group == fmt.Sprintf("%q", name) || b.group == fmt.Sprintf("%q", name+"*") || b.unnamed != "" && b.unnamed == name {
			return &b
		}
	}
	return nil
}
