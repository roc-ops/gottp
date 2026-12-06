package compiled

import (
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
)

// ChildTemplate is one child <template> of a template, made ready to parse
// as a template of its own, as Python TTP parses it (#77).
type ChildTemplate struct {
	// Name is the child's name attribute, or its index among the
	// template's child <template>s ("0", "1", ...) when it has none: the
	// name Python TTP's result(structure="dictionary") keys its results by.
	// For the root's own tags (Own) it is the root's name.
	Name string
	// Compiled is the child template to parse: its own groups, inputs,
	// outputs, lookups, macros and vars, and none of the root template's
	// (#281).
	Compiled *compiler.CompiledTemplate
	// Pipelines is the pipeline cache every parse of Compiled shares.
	Pipelines *PipelineCache
	// Own is set for the root template's own tags (compiler.CompiledTemplate.Own),
	// which Python TTP doesn't parse: they come after every child, and
	// their results never replace a child's under one name.
	Own bool
}

// ChildTemplates returns the templates Python TTP parses for ct when ct has
// child <template>s: one per child, in template order. It returns nil when
// ct has none, and then ct is parsed as it is.
//
// Python TTP drops the root template when it has child templates
// (ttp.add_template keeps template_obj.templates): the root's groups,
// inputs, outputs, vars, lookups and macros give no results and don't
// reach the children, which get only the data and vars passed to the
// parser. gottp's children don't get them either, so each child's results
// are TTP's, at TTP's position, with these differences
// (KNOWN_DIFFERENCES.md):
//   - a root with groups of its own is parsed as a template of its own,
//     with its own tags (its <input> tags included), after every child
//     (compiler.CompiledTemplate.Own), so its records aren't lost;
//   - a child's own child templates stay hoisted into it, so their
//     groups' results are part of the child's, where TTP drops them.
func ChildTemplates(ct *compiler.CompiledTemplate) []*ChildTemplate {
	if ct == nil || len(ct.Templates) == 0 {
		return nil
	}
	var templates []*ChildTemplate
	for i, child := range ct.Templates {
		run := *child
		// The child's groups and inputs keep the index the hoisting into ct
		// gave them (CompiledGroup.Template, i+1). Templates is cleared:
		// the child's own child templates are among its groups already,
		// and templatePathChar must find the child's pathchar.
		run.Templates = nil
		templates = append(templates, &ChildTemplate{Name: childName(ct, i), Compiled: &run, Pipelines: NewPipelineCache()})
	}
	if own := ownTemplate(ct); own != nil {
		templates = append(templates, &ChildTemplate{Name: ct.Name, Compiled: own, Pipelines: NewPipelineCache(), Own: true})
	}
	return templates
}

// childName returns the name of ct's i-th child template. A template
// saved by gottp v0.1.14 or earlier (ChildrenNamedByIndex unset) named an
// unnamed child "_root_template_", as it named every template without a
// name attribute; such a child gets its index, as Python TTP names it, so
// two of them keep a result each.
func childName(ct *compiler.CompiledTemplate, i int) string {
	name := ct.Templates[i].Name
	if !ct.ChildrenNamedByIndex && name == "_root_template_" {
		return strconv.Itoa(i)
	}
	return name
}

// ownTemplate returns ct's own tags as a template of their own (ct.Own),
// or nil when ct has no groups of its own. A template saved before Own
// existed (gottp v0.1.14 and earlier) gets one made from ct's layout: the
// hoisting appends each child's tags after ct's own, so ct's own groups
// and inputs have Template 0 and its own outputs, lookups, macros and
// named vars come first. Its vars are ct's, which hold the children's too
// where ct has no var of the name.
func ownTemplate(ct *compiler.CompiledTemplate) *compiler.CompiledTemplate {
	if ct.Own != nil {
		return ct.Own
	}
	own := *ct
	own.Templates = nil
	own.Groups = nil
	for _, g := range ct.Groups {
		if g.Template == 0 {
			own.Groups = append(own.Groups, g)
		}
	}
	if len(own.Groups) == 0 {
		return nil
	}
	own.Inputs = nil
	for _, in := range ct.Inputs {
		if in.Template == 0 {
			own.Inputs = append(own.Inputs, in)
		}
	}
	var outputs, lookups, macros, named int
	for _, child := range ct.Templates {
		outputs += len(child.Outputs)
		lookups += len(child.Lookups)
		macros += len(child.Macros)
		named += len(child.VarsWithName)
	}
	own.Outputs = ct.Outputs[:max(len(ct.Outputs)-outputs, 0)]
	own.Lookups = ct.Lookups[:max(len(ct.Lookups)-lookups, 0)]
	own.Macros = ct.Macros[:max(len(ct.Macros)-macros, 0)]
	own.VarsWithName = ct.VarsWithName[:max(len(ct.VarsWithName)-named, 0)]
	return &own
}

// TemplateResults looks up the results of one of the parse's templates,
// by name, for the deepdiff output function's template_before: Python TTP
// compares with the results of the first template of that name. ok is
// false when no template has the name.
type TemplateResults func(name string) (results interface{}, ok bool)

// DeferredTemplates runs the parses of several templates (a template's
// child templates, or the templates of the Python-style API) as Python
// TTP's parse does: every template is parsed first, then each template's
// outputs run, in template order. So deepdiff's template_before can name
// any of them (#303): an earlier template's results after its outputs, a
// later one's before them, and the output's own template's as they are
// when that output runs (TTP's template.results). A group's output=
// runs during its template's parse, when an earlier template has its
// results before its outputs and a later one those Initial gives.
type DeferredTemplates struct {
	names   []string
	initial func(j int) interface{}
	results []interface{}
	pending []*PendingOutputs
}

// NewDeferredTemplates returns the DeferredTemplates of templates named
// names, in order. initial gives template j's results before its parse:
// Python TTP's template.results then ([] for a template not parsed
// before).
func NewDeferredTemplates(names []string, initial func(j int) interface{}) *DeferredTemplates {
	return &DeferredTemplates{
		names:   names,
		initial: initial,
		results: make([]interface{}, len(names)),
		pending: make([]*PendingOutputs, len(names)),
	}
}

func (d *DeferredTemplates) first(name string) int {
	for j, n := range d.names {
		if n == name {
			return j
		}
	}
	return -1
}

// SetParseOptions sets o's DeferOutputs and TemplateResults for the parse
// of template i.
func (d *DeferredTemplates) SetParseOptions(i int, o *ParseOptions) {
	o.DeferOutputs = func(p *PendingOutputs) { d.pending[i] = p }
	o.TemplateResults = func(name string) (interface{}, bool) {
		switch j := d.first(name); {
		case j < 0 || j == i:
			// Template i's own results grow as its inputs are
			// parsed; gottp doesn't keep them part-way.
			return nil, false
		case j < i:
			return d.results[j], true
		default:
			return d.initial(j), true
		}
	}
}

// Parsed records the results template i's parse returned.
func (d *DeferredTemplates) Parsed(i int, results interface{}) {
	d.results[i] = results
}

// RunOutputs runs each template's outputs, in order, and returns every
// template's results after them. On an error it returns the index of the
// template whose output failed, and drops the outputs not run.
func (d *DeferredTemplates) RunOutputs() ([]interface{}, int, error) {
	for i, p := range d.pending {
		if p == nil {
			continue
		}
		d.pending[i] = nil
		lookup := func(name string) (interface{}, bool) {
			if j := d.first(name); j >= 0 {
				return d.results[j], true
			}
			return nil, false
		}
		out, err := p.Run(d.results[i], lookup, func(r interface{}) { d.results[i] = r })
		if err != nil {
			d.Discard()
			return nil, i, err
		}
		d.results[i] = out
	}
	return d.results, -1, nil
}

// Results returns every template's results as they are: after its outputs
// for a template whose outputs ran, part-way through them for one whose
// output failed (TTP's template.results), the results its parse returned
// for one parsed whose outputs didn't run, and nil for one not parsed.
func (d *DeferredTemplates) Results() []interface{} {
	return d.results
}

// Discard drops the outputs not run, after a parse fails.
func (d *DeferredTemplates) Discard() {
	for i, p := range d.pending {
		if p != nil {
			p.Discard()
			d.pending[i] = nil
		}
	}
}

// MergeSourceMap adds src, the source map of child template template's
// parse, the index-th child, to dst, the source map of the whole parse,
// and tags each of src's matches with template and index
// (MatchMapping.Template, TemplateIndex). An input of src whose key
// dst has with the same text (data passed by the caller, which every child
// parses, or two children's equal <input> tags) adds its matches to that
// input's lines, after those already there. One whose key dst has with
// other text (two children's <input> tags of one name) is added under the
// next key of its input name that dst doesn't use, as the i-th datum of a
// name is keyed (name, a NUL and i).
func MergeSourceMap(dst, src *SourceMap, template string, index int) {
	if dst.Inputs == nil {
		dst.Inputs = make(map[string]*InputSourceMap)
	}
	if src.Detail != nil {
		if dst.Detail == nil {
			dst.Detail = make(map[*MatchMapping]*MatchDetail, len(src.Detail))
		}
		for m, d := range src.Detail {
			dst.Detail[m] = d
		}
	}
	keys := make([]string, 0, len(src.Inputs))
	for key := range src.Inputs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		in := src.Inputs[key]
		for _, line := range in.Lines {
			for _, m := range line.Matches {
				m.Template = template
				m.TemplateIndex = index
			}
		}
		name := key
		if i := strings.IndexByte(key, 0); i >= 0 {
			name = key[:i]
		}
		target, have := key, dst.Inputs[key]
		for n := 1; have != nil && (have.data != in.data || have.File != in.File); n++ {
			target = name + "\x00" + strconv.Itoa(n)
			have = dst.Inputs[target]
		}
		if u := src.Unused[key]; u != nil {
			if dst.Unused == nil {
				dst.Unused = make(map[string][]UnusedMatch)
			}
			dst.Unused[target] = append(dst.Unused[target], u...)
		}
		if have == nil {
			dst.Inputs[target] = in
			continue
		}
		for i, line := range in.Lines {
			if i >= len(have.Lines) {
				break
			}
			have.Lines[i].Matched = have.Lines[i].Matched || line.Matched
			have.Lines[i].Matches = append(have.Lines[i].Matches, line.Matches...)
		}
	}
}

// FlatList is Python TTP's result(structure="flat_list") of the list of
// each template's results: a template's result that is a list adds its
// items, each item that is a list adding its own items in turn, and any
// other result is added as it is.
func FlatList(results []interface{}) []interface{} {
	flat := []interface{}{}
	for _, r := range results {
		items, ok := r.([]interface{})
		if !ok {
			flat = append(flat, r)
			continue
		}
		for _, item := range items {
			if sub, ok := item.([]interface{}); ok {
				flat = append(flat, sub...)
			} else {
				flat = append(flat, item)
			}
		}
	}
	return flat
}
