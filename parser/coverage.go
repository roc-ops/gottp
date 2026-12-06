package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/smhook"
)

// Coverage is what a parser's samples exercise (Parser.Coverage): each
// template line that can match, with how many sample lines it matched and
// in which samples; each sample's lines as matched, ignored or unmatched;
// and each leaf of the schema, with whether an approved output fills it.
//
// Every count comes from the engine's own matches (the source map of each
// sample's parse) and the approved outputs as they are stored: nothing is
// matched again apart. A Coverage holds sample names, line numbers and
// counts, never sample text. It also holds the template's group names and
// the schema's leaf paths, which a person wrote, not a sample.
type Coverage struct {
	Parser ParserRef `json:"parser"`
	// Unapproved is set for a model-made parser no person has approved
	// when its coverage wasn't computed (a front end serving the model
	// that made it): Inputs and Leaves are then empty and Summary zero.
	Unapproved bool `json:"unapproved,omitempty"`
	// Inputs holds one entry for a single-command parser (with no Input)
	// and one per declared input, in input name order, for a multi-input
	// parser.
	Inputs []InputCoverage `json:"inputs"`
	// Leaves are the schema's leaves and leaf-lists, sorted by path; empty
	// for a parser with no schema.
	Leaves []LeafCoverage `json:"leaves"`
	// LeavesError says why the schema's leaves can't be listed (the
	// schema doesn't parse); Leaves is then empty.
	LeavesError string          `json:"leaves_error,omitempty"`
	Summary     CoverageSummary `json:"summary"`
}

// InputCoverage is the coverage of one input: of a single-command
// parser's samples, or of one input's captures of a multi-input parser's
// sample sets.
type InputCoverage struct {
	// Input is the input's name; empty (and left out of JSON) for a
	// single-command parser.
	Input string `json:"input,omitempty"`
	// TemplateLines are the template lines that can match a line of this
	// input (the pattern lines of the groups that read it: not tags,
	// comments or set-only lines), in template order.
	TemplateLines []TemplateLineCoverage `json:"template_lines"`
	// Samples are the samples (a multi-input parser's sample sets: their
	// capture of this input), sorted by name.
	Samples []SampleCoverage `json:"samples"`
	Summary LineSummary      `json:"summary"`
}

// TemplateLineCoverage is one template line that can match.
type TemplateLineCoverage struct {
	// Line is the 1-based template line, as gate 1 counts them; left out
	// when it can't be found (a line an <extend> brought in).
	Line int `json:"line,omitempty"`
	// Group is the name of the line's group as the template writes it
	// ("interfaces*"); empty for an unnamed group.
	Group string `json:"group"`
	// PatternIndex is the line's index among its group's lines.
	PatternIndex int `json:"pattern_index"`
	// Void is set for a void group's line: what it matches is ignored.
	Void bool `json:"void,omitempty"`
	// Matches is how many sample lines it matched, over all samples; 0
	// is a gap: no sample exercises the line.
	Matches int `json:"matches"`
	// Samples names the samples it matched a line of, sorted.
	Samples []string `json:"samples"`
}

// SampleCoverage is how one sample's lines (one capture of a multi-input
// parser's sample set) were consumed. Whitespace-only lines are exempt, as
// gate 1 exempts them, and counted nowhere.
type SampleCoverage struct {
	Sample string `json:"sample"`
	// Lines counts the lines that aren't whitespace only: Matched +
	// Ignored + Unmatched.
	Lines int `json:"lines"`
	// Matched lines were matched by a data group's line, Ignored ones by
	// void groups' lines only, Unmatched ones by no template line.
	Matched   int `json:"matched"`
	Ignored   int `json:"ignored"`
	Unmatched int `json:"unmatched"`
	// UnmatchedLines are the unmatched lines' 1-based numbers.
	UnmatchedLines []int `json:"unmatched_lines"`
	// NotParsed is set when the sample's parse failed (a limit, an engine
	// error): none of its lines is counted.
	NotParsed bool `json:"not_parsed,omitempty"`
}

// LeafCoverage is one leaf or leaf-list of the schema.
type LeafCoverage struct {
	// Path is the leaf's data path from the module's top, without
	// prefixes, choices or cases: "/interfaces/interface/name".
	Path string `json:"path"`
	// Filled is set when an approved output holds a value for the leaf.
	Filled bool `json:"filled"`
	// Samples names the samples whose approved output fills it, sorted.
	Samples []string `json:"samples"`
}

// LineSummary counts template and sample lines. A percentage is left out
// when there is nothing to count it over; each is rounded to 0.1.
type LineSummary struct {
	TemplateLines          int `json:"template_lines"`
	TemplateLinesExercised int `json:"template_lines_exercised"`
	// TemplateLinesPercent is TemplateLinesExercised of TemplateLines.
	TemplateLinesPercent *float64 `json:"template_lines_percent,omitempty"`
	SampleLines          int      `json:"sample_lines"`
	SampleLinesMatched   int      `json:"sample_lines_matched"`
	SampleLinesIgnored   int      `json:"sample_lines_ignored"`
	SampleLinesUnmatched int      `json:"sample_lines_unmatched"`
	// SampleLinesMatchedPercent and SampleLinesIgnoredPercent are of
	// SampleLines.
	SampleLinesMatchedPercent *float64 `json:"sample_lines_matched_percent,omitempty"`
	SampleLinesIgnoredPercent *float64 `json:"sample_lines_ignored_percent,omitempty"`
}

// CoverageSummary sums a parser's coverage (or, in a library's summary,
// its parsers'). A multi-input parser's template lines are counted once
// each, even when a group reads more than one input.
type CoverageSummary struct {
	LineSummary
	// Samples counts the samples (sample sets); SamplesNotParsed those
	// whose parse failed, and ApprovedOutputs those with an approved
	// output, which the leaves are judged on.
	Samples          int `json:"samples"`
	SamplesNotParsed int `json:"samples_not_parsed"`
	ApprovedOutputs  int `json:"approved_outputs"`
	Leaves           int `json:"leaves"`
	LeavesFilled     int `json:"leaves_filled"`
	// LeavesPercent is LeavesFilled of Leaves.
	LeavesPercent *float64 `json:"leaves_percent,omitempty"`
}

// Percent is n of d as a percentage rounded to 0.1, or nil when d is 0.
func Percent(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := math.Round(float64(n)*1000/float64(d)) / 10
	return &v
}

// SetPercents sets s's percentages from its counts.
func (s *LineSummary) SetPercents() {
	s.TemplateLinesPercent = Percent(s.TemplateLinesExercised, s.TemplateLines)
	s.SampleLinesMatchedPercent = Percent(s.SampleLinesMatched, s.SampleLines)
	s.SampleLinesIgnoredPercent = Percent(s.SampleLinesIgnored, s.SampleLines)
}

// SetPercents sets s's percentages from its counts.
func (s *CoverageSummary) SetPercents() {
	s.LineSummary.SetPercents()
	s.LeavesPercent = Percent(s.LeavesFilled, s.Leaves)
}

// Add adds o's counts to s's (not the percentages: SetPercents).
func (s *CoverageSummary) Add(o CoverageSummary) {
	s.TemplateLines += o.TemplateLines
	s.TemplateLinesExercised += o.TemplateLinesExercised
	s.SampleLines += o.SampleLines
	s.SampleLinesMatched += o.SampleLinesMatched
	s.SampleLinesIgnored += o.SampleLinesIgnored
	s.SampleLinesUnmatched += o.SampleLinesUnmatched
	s.Samples += o.Samples
	s.SamplesNotParsed += o.SamplesNotParsed
	s.ApprovedOutputs += o.ApprovedOutputs
	s.Leaves += o.Leaves
	s.LeavesFilled += o.LeavesFilled
}

// Coverage parses every sample of p, as gate 1 parses it, and reads the
// engine's source map of each parse: which template lines matched which
// sample lines. The leaves come from the approved outputs, not from these
// parses: a leaf is filled when an approved output holds a value for it
// where a yang= bound group's records are. It never writes.
//
// It returns an error only when the template doesn't compile.
func (p *Parser) Coverage() (*Coverage, error) {
	text := string(p.Template)
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		return nil, fmt.Errorf("the template doesn't compile: %w", err)
	}
	cc := smhook.Compiled(ct)
	if cc == nil {
		return nil, fmt.Errorf("gottp can't read the compiled template")
	}
	info := analyzeTemplate(text, cc)

	cov := &Coverage{Parser: p.Ref(), Inputs: []InputCoverage{}, Leaves: []LeafCoverage{}}
	samples := append([]Sample(nil), p.Samples...)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Name < samples[j].Name })

	// The template lines that can match, in template order, and the
	// inputs each reads.
	var lines []*tmplLine
	var top *tmplGroup
	readsOf := map[*tmplLine][]string{}
	inputNames := []string{sampleInput}
	if p.Manifest.MultiInput() {
		inputNames = p.Manifest.InputNames()
	}
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, g := range gs {
			if g.depth == 1 {
				top = g
			}
			prof := g.cg.Profile()
			for i, l := range g.lines {
				if i < len(g.cg.Patterns) && !prof.Matches(i) {
					continue // a set-only line: TTP has no regex for it
				}
				lines = append(lines, l)
				readsOf[l] = groupInputs(top, inputNames, p.Manifest.MultiInput(), p.Manifest.Inputs)
			}
			walk(g.children)
		}
	}
	walk(info.groups)

	type lineCount struct {
		matches int
		samples map[string]bool
	}
	// counts[input][line]
	counts := map[string]map[*tmplLine]*lineCount{}
	sampleCovs := map[string][]SampleCoverage{}
	for _, in := range inputNames {
		counts[in] = map[*tmplLine]*lineCount{}
	}
	for _, s := range samples {
		cov.Summary.Samples++
		sm, err := smhook.Parse(ct, map[string]string(s.engineInputs()), p.Limits.parseOptions(nil))
		if err != nil {
			p.Limits.note(err)
			cov.Summary.SamplesNotParsed++
		}
		for _, c := range s.captures() {
			sc := SampleCoverage{Sample: s.Name, UnmatchedLines: []int{}}
			if err != nil {
				sc.NotParsed = true
				sampleCovs[c.input] = append(sampleCovs[c.input], sc)
				continue
			}
			var lms []*compiled.LineMapping
			if in := sm.Inputs[c.input]; in != nil {
				lms = in.Lines
			}
			for i, raw := range strings.Split(string(c.text), "\n") {
				if strings.TrimSpace(strings.TrimSuffix(raw, "\r")) == "" {
					continue // whitespace-only lines are exempt
				}
				sc.Lines++
				var lm *compiled.LineMapping
				if i < len(lms) {
					lm = lms[i]
				}
				if lm == nil || !lm.Matched || len(lm.Matches) == 0 {
					sc.Unmatched++
					sc.UnmatchedLines = append(sc.UnmatchedLines, i+1)
					continue
				}
				data := false
				seen := map[*tmplLine]bool{}
				for _, m := range lm.Matches {
					var d *compiled.MatchDetail
					if sm.Detail != nil {
						d = sm.Detail[m]
					}
					var tl *tmplLine
					if d != nil {
						tl = info.lineOf(d.Group, m.PatternIndex)
					}
					// A match is void or data by the compiled group that
					// made it, as gate 1 tells them.
					if tl == nil || !tl.group.void {
						data = true
					}
					if tl == nil || seen[tl] {
						continue
					}
					seen[tl] = true
					lc := counts[c.input][tl]
					if lc == nil {
						lc = &lineCount{samples: map[string]bool{}}
						if counts[c.input] == nil {
							counts[c.input] = map[*tmplLine]*lineCount{}
						}
						counts[c.input][tl] = lc
					}
					lc.matches++
					lc.samples[s.Name] = true
				}
				if data {
					sc.Matched++
				} else {
					sc.Ignored++
				}
			}
			sampleCovs[c.input] = append(sampleCovs[c.input], sc)
		}
	}

	exercised := map[*tmplLine]bool{}
	counted := map[*tmplLine]bool{}
	for _, in := range inputNames {
		ic := InputCoverage{TemplateLines: []TemplateLineCoverage{}, Samples: []SampleCoverage{}}
		if in != sampleInput {
			ic.Input = in
		}
		for _, l := range lines {
			lc := counts[in][l]
			if lc == nil && !containsString(readsOf[l], in) {
				continue
			}
			tc := TemplateLineCoverage{Line: l.number, Group: l.group.cg.Name, PatternIndex: lineIndex(l), Void: l.group.void, Samples: []string{}}
			if lc != nil {
				tc.Matches = lc.matches
				for n := range lc.samples {
					tc.Samples = append(tc.Samples, n)
				}
				sort.Strings(tc.Samples)
			}
			ic.TemplateLines = append(ic.TemplateLines, tc)
			ic.Summary.TemplateLines++
			if tc.Matches > 0 {
				ic.Summary.TemplateLinesExercised++
				exercised[l] = true
			}
			counted[l] = true
		}
		ic.Samples = append(ic.Samples, sampleCovs[in]...)
		for _, sc := range ic.Samples {
			ic.Summary.SampleLines += sc.Lines
			ic.Summary.SampleLinesMatched += sc.Matched
			ic.Summary.SampleLinesIgnored += sc.Ignored
			ic.Summary.SampleLinesUnmatched += sc.Unmatched
		}
		ic.Summary.SetPercents()
		cov.Inputs = append(cov.Inputs, ic)

		s := &cov.Summary
		s.SampleLines += ic.Summary.SampleLines
		s.SampleLinesMatched += ic.Summary.SampleLinesMatched
		s.SampleLinesIgnored += ic.Summary.SampleLinesIgnored
		s.SampleLinesUnmatched += ic.Summary.SampleLinesUnmatched
	}
	// A template line is counted once for the parser, whatever the inputs
	// its group reads.
	cov.Summary.TemplateLines = len(counted)
	cov.Summary.TemplateLinesExercised = len(exercised)

	for _, s := range samples {
		if s.Expected != nil {
			cov.Summary.ApprovedOutputs++
		}
	}
	if p.Schema != nil {
		leaves, err := schemaLeaves(p.Schema, info, samples)
		if err != nil {
			cov.LeavesError = err.Error()
		} else {
			cov.Leaves = leaves
		}
	}
	for _, l := range cov.Leaves {
		cov.Summary.Leaves++
		if l.Filled {
			cov.Summary.LeavesFilled++
		}
	}
	cov.Summary.SetPercents()
	return cov, nil
}

// lineIndex is l's index among its group's lines.
func lineIndex(l *tmplLine) int {
	for i, o := range l.group.lines {
		if o == l {
			return i
		}
	}
	return -1
}

// groupInputs names the inputs whose captures the lines of top-level group
// top may match: for a single-command parser, its one input; for a
// multi-input parser, the declared inputs its input= names, or, when it
// names none of them (gate 1's input-routing rule fails it), every input.
func groupInputs(top *tmplGroup, names []string, multi bool, declared map[string]string) []string {
	if !multi || top == nil {
		return names
	}
	v, ok := inputAttr(top.cg)
	if !ok {
		return names
	}
	var out []string
	for _, n := range strings.Split(v, ",") {
		if n = strings.TrimSpace(n); declared[n] != "" && !containsString(out, n) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return names
	}
	return out
}

// schemaLeaves lists the leaves and leaf-lists of schema, each with the
// samples whose approved output fills it. The output is read where each
// yang= bound group saves its records: the group's path, following every
// item of a list and every key of a dynamic path segment ({{ name }}). A
// value there for a key that names a leaf of the bound node (a leaf below
// it, through containers and lists) fills that leaf. An output a group
// reshapes past its path (output=, itemize and such) fills nothing.
func schemaLeaves(schema []byte, info *templateInfo, samples []Sample) (out []LeafCoverage, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("the schema can't be read: %v", r)
		}
	}()
	name, err := schemaModuleName(schema)
	if err != nil {
		return nil, err
	}
	ms := yang.NewModules()
	if err := ms.Parse(string(schema), SchemaFile); err != nil {
		return nil, fmt.Errorf("syntax error in %s: %v", SchemaFile, err)
	}
	if errs := ms.Process(); len(errs) > 0 {
		return nil, fmt.Errorf("%s doesn't process: %v", SchemaFile, errs[0])
	}
	mod := ms.Modules[name]
	if mod == nil {
		return nil, fmt.Errorf("%s has no module %q", SchemaFile, name)
	}
	root := yang.ToEntry(mod)

	filled := map[string]map[string]bool{}
	var leaves []string
	var list func(e *yang.Entry, path string)
	list = func(e *yang.Entry, path string) {
		for _, c := range dataChildren(e) {
			p := path + "/" + c.Name
			if c.IsLeaf() || c.IsLeafList() {
				leaves = append(leaves, p)
				filled[p] = map[string]bool{}
				continue
			}
			list(c, p)
		}
	}
	list(root, "")

	// The bound groups: the schema node each binds, and where its records
	// are in the output.
	type bound struct {
		entry *yang.Entry
		path  string
		at    []string
	}
	var binds []bound
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, g := range gs {
			if v, ok := g.cg.Attributes["yang"]; ok {
				mod, rel, found := strings.Cut(v, ":")
				if found && mod == name {
					if e, p := schemaEntry(root, rel); e != nil {
						binds = append(binds, bound{e, p, groupResultPath(g)})
					}
				}
			}
			walk(g.children)
		}
	}
	walk(info.groups)

	for _, s := range samples {
		if s.Expected == nil {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(s.Expected))
		dec.UseNumber()
		var doc any
		if dec.Decode(&doc) != nil {
			continue // a broken approved output fills nothing
		}
		for _, b := range binds {
			var recs []map[string]any
			collectRecords(doc, b.at, &recs)
			for _, r := range recs {
				fillLeaves(b.entry, b.path, r, func(leaf string) {
					if f := filled[leaf]; f != nil {
						f[s.Name] = true
					}
				})
			}
		}
	}
	sort.Strings(leaves)
	out = []LeafCoverage{}
	for _, l := range leaves {
		lc := LeafCoverage{Path: l, Samples: []string{}}
		for n := range filled[l] {
			lc.Samples = append(lc.Samples, n)
		}
		sort.Strings(lc.Samples)
		lc.Filled = len(lc.Samples) > 0
		out = append(out, lc)
	}
	return out, nil
}

// dataChildren are e's data children: its containers, lists, leaves and
// leaf-lists, with choices and cases looked through (they aren't data
// nodes), sorted by name. RPCs, actions and notifications aren't data.
func dataChildren(e *yang.Entry) []*yang.Entry {
	var out []*yang.Entry
	for _, c := range e.Dir {
		switch {
		case c.RPC != nil, c.Kind == yang.NotificationEntry, c.Kind == yang.InputEntry, c.Kind == yang.OutputEntry:
			continue
		case c.IsChoice(), c.IsCase():
			out = append(out, dataChildren(c)...)
		case c.Kind == yang.LeafEntry, c.Kind == yang.DirectoryEntry:
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// schemaEntry finds the data node a yang= path names below the module's
// top ("interfaces/interface", each step with or without a prefix), and
// its data path ("/interfaces/interface"); nil when there is none.
func schemaEntry(root *yang.Entry, rel string) (*yang.Entry, string) {
	e, path := root, ""
	for _, step := range strings.Split(strings.Trim(rel, "/"), "/") {
		if i := strings.LastIndex(step, ":"); i >= 0 {
			step = step[i+1:]
		}
		var next *yang.Entry
		for _, c := range dataChildren(e) {
			if c.Name == step {
				next = c
			}
		}
		if next == nil {
			return nil, ""
		}
		e, path = next, path+"/"+step
	}
	return e, path
}

// fillLeaves calls fill with the path of every leaf of e that record r
// holds a value for (not null), through its containers and lists.
func fillLeaves(e *yang.Entry, path string, r map[string]any, fill func(string)) {
	for _, c := range dataChildren(e) {
		v, ok := r[c.Name]
		if !ok {
			continue
		}
		p := path + "/" + c.Name
		switch {
		case v == nil:
		case c.IsLeaf() || c.IsLeafList():
			fill(p)
		default:
			var recs []map[string]any
			collectRecords(v, nil, &recs)
			for _, rec := range recs {
				fillLeaves(c, p, rec, fill)
			}
		}
	}
}

// groupResultPath is where group g saves its records in the results, as
// the engine forms it (TTP's extract_name): its path's keys, without
// their "*" formatters; a dynamic segment ({{ name }}) is "" and matches
// any key. It follows the engine's tree (internal/compiled/tree.go).
func groupResultPath(g *tmplGroup) []string {
	var segs []string
	cg := g.cg
	_, named := cg.Attributes["name"]
	switch {
	case g.parent == nil:
		if cg.Name == "" || cg.Name == "/" {
			segs = []string{"_anonymous_"}
		} else {
			segs = cg.SplitPath(strings.TrimLeft(cg.Name, "/"))
		}
	case cg.Name == "" && !named:
		return groupResultPath(g.parent)
	case strings.HasPrefix(cg.Name, "/"):
		parent := groupResultPath(g.parent)
		abs := cg.SplitPath(strings.TrimLeft(cg.Name, "/"))
		switch {
		case containsString(parent, "_anonymous_"):
			segs = append([]string{"_anonymous_"}, abs...)
		case cg.Name == "/":
			segs = []string{"_anonymous_"}
		default:
			segs = abs
		}
	default:
		segs = append(append([]string(nil), groupResultPath(g.parent)...), cg.SplitPath(cg.Name)...)
	}
	out := make([]string, len(segs))
	for i, s := range segs {
		if strings.Contains(s, "{{") {
			out[i] = ""
		} else {
			out[i] = strings.TrimRight(s, "*")
		}
	}
	return out
}

// collectRecords appends the objects at path below v to out, following
// every item of a list on the way; "" matches every key. The results'
// "_anonymous_" key may be absent: an anonymous group's records then sit
// where it would be.
func collectRecords(v any, path []string, out *[]map[string]any) {
	switch v := v.(type) {
	case []any:
		for _, it := range v {
			collectRecords(it, path, out)
		}
	case map[string]any:
		if len(path) == 0 {
			*out = append(*out, v)
			return
		}
		seg := path[0]
		if seg == "" {
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				collectRecords(v[k], path[1:], out)
			}
			return
		}
		if next, ok := v[seg]; ok {
			collectRecords(next, path[1:], out)
		} else if seg == "_anonymous_" {
			collectRecords(v, path[1:], out)
		}
	}
}
