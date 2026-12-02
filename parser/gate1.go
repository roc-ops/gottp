package parser

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/call"
)

// Gate 1 rule ids (Failure.Rule).
const (
	// RuleCompile: the template doesn't compile with
	// CompileOptions.Sandbox, or compiles with a warning.
	RuleCompile = "compile"
	// RuleParse: parsing a sample failed.
	RuleParse = "parse"
	// RuleUnmatchedLine: a non-blank sample line that nothing matched and
	// no void group ignored.
	RuleUnmatchedLine = "unmatched-line"
	// RuleIgnoreOutsideVoid: an ignore variable outside a void group; only
	// void groups may ignore lines.
	RuleIgnoreOutsideVoid = "ignore-outside-void"
	// RuleIgnorePattern: a void group line that carries no variable, or
	// whose variables are not indicators or ignore() of literal text or a
	// separator regex.
	RuleIgnorePattern = "ignore-pattern"
	// RuleCatchAll: _line_ outside a void group, or a template line whose
	// only capturing variable is ROW, PHRASE, ORPHRASE or a re() of
	// arbitrary text.
	RuleCatchAll = "catch-all"
	// RuleUncapturedDigits: a digit-bearing token of a matched data line
	// that is not inside a captured variable.
	RuleUncapturedDigits = "uncaptured-digits"
	// RuleOutsideGroup: a template line outside any group, which gottp and
	// Python TTP drop.
	RuleOutsideGroup = "outside-group"
	// RuleVoidAndData: a sample line matched by both a void group and a
	// data group (the fake header record).
	RuleVoidAndData = "void-and-data"
	// RuleAllowlist: a template feature outside the template allowlist. A
	// failure for a generated template, a warning for a human-made or
	// human-edited one.
	RuleAllowlist = "allowlist"
)

// Gate1Result is the outcome of gate 1 over every sample of a parser.
type Gate1Result struct {
	// Passed is true when there are no failures. Warnings don't fail.
	Passed bool `json:"passed"`
	// AllowlistVersion is the template allowlist version checked against.
	AllowlistVersion int `json:"allowlist_version"`
	// Failures and Warnings are sorted: template failures (no sample)
	// first by template line, then sample failures by sample, line and
	// rule.
	Failures []Failure `json:"failures"`
	Warnings []Failure `json:"warnings"`
}

// Failure is one broken gate rule.
type Failure struct {
	// Rule is the rule id (RuleCompile, RuleUnmatchedLine, ...).
	Rule string `json:"rule"`
	// Message says what is wrong.
	Message string `json:"message"`
	// Sample is the sample's name, for a failure seen in a sample.
	Sample string `json:"sample,omitempty"`
	// Lines are the 1-based sample line numbers.
	Lines []int `json:"lines,omitempty"`
	// TemplateLine is the 1-based line of template.ttp the failure is
	// about, and TemplateText its text; both empty when no template line
	// applies (an unmatched sample line) or it can't be found.
	TemplateLine int    `json:"template_line,omitempty"`
	TemplateText string `json:"template_text,omitempty"`
}

// sampleInput is the input name gate 1 parses each sample as.
const sampleInput = "Default_Input"

// Gate1 runs gate 1 over every sample of p, with the template allowlist
// version p's provenance records (the latest for a human-made parser that
// records none). An allowlist breach is a failure for a generated template
// and a warning for a human-made or human-edited one. Gate 1 never writes.
//
// It returns an error only when it cannot run: the allowlist version is
// missing for a generated template or unknown to this gottp.
func (p *Parser) Gate1() (*Gate1Result, error) {
	prov := p.Manifest.Provenance
	version := LatestAllowlistVersion()
	switch {
	case prov.AllowlistVersion != nil:
		version = *prov.AllowlistVersion
	case prov.Generated():
		return nil, fmt.Errorf("provenance.allowlist_version is missing: a generated template (generator %s) is checked against the allowlist version it was accepted under", prov.Generator)
	}
	allow, err := TemplateAllowlist(version)
	if err != nil {
		return nil, err
	}
	g := &gate1{p: p, allow: allow, strict: prov.StrictAllowlist()}
	g.run()
	res := &Gate1Result{AllowlistVersion: version, Failures: g.failures, Warnings: g.warnings}
	if res.Failures == nil {
		res.Failures = []Failure{}
	}
	if res.Warnings == nil {
		res.Warnings = []Failure{}
	}
	sortFailures(res.Failures)
	sortFailures(res.Warnings)
	res.Passed = len(res.Failures) == 0
	return res, nil
}

type gate1 struct {
	p        *Parser
	allow    *Allowlist
	strict   bool
	info     *templateInfo
	failures []Failure
	warnings []Failure
	// ignored lists the text of every sample line only void groups
	// matched, for the exclude exception.
	ignored []string
}

func (g *gate1) fail(f Failure) { g.failures = append(g.failures, f) }

// breach records an allowlist breach at template line l (nil for none).
func (g *gate1) breach(l *tmplLine, line int, text, format string, args ...any) {
	if l != nil {
		line, text = l.number, l.text
	}
	f := Failure{Rule: RuleAllowlist, Message: fmt.Sprintf(format, args...) + fmt.Sprintf(" (template allowlist version %d)", g.allow.Version), TemplateLine: line, TemplateText: text}
	if g.strict {
		g.failures = append(g.failures, f)
	} else {
		g.warnings = append(g.warnings, f)
	}
}

func (g *gate1) templateLine(n int) string {
	if n < 1 || n > len(g.info.lines) {
		return ""
	}
	return strings.TrimSpace(g.info.lines[n-1])
}

func (g *gate1) run() {
	text := string(g.p.Template)
	// Rule 1: the template compiles with Sandbox.
	ct, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true})
	if err != nil {
		g.fail(Failure{Rule: RuleCompile, Message: err.Error()})
		return
	}
	info, err := analyzeTemplate(text)
	if err != nil {
		g.fail(Failure{Rule: RuleCompile, Message: err.Error()})
		return
	}
	g.info = info
	for _, w := range ct.GetWarnings() {
		if outsideWarning(w) {
			continue // rule 7 reports it
		}
		g.fail(Failure{Rule: RuleCompile, Message: "compile warning: " + w})
	}

	g.templateRules()
	g.allowlistStatic()
	for _, s := range g.p.Samples {
		g.sample(ct, s)
	}
	g.excludeCondition()
}

func outsideWarning(w string) bool {
	for _, prefix := range outsideWarningPrefixes {
		if strings.HasPrefix(w, prefix) {
			return true
		}
	}
	return false
}

// eachLine calls fn for every template line of every group, in template
// order.
func (g *gate1) eachLine(fn func(l *tmplLine)) {
	g.eachGroup(func(gr *tmplGroup) {
		for _, l := range gr.lines {
			fn(l)
		}
	})
}

func (g *gate1) eachGroup(fn func(gr *tmplGroup)) {
	var walk func(gs []*tmplGroup)
	walk = func(gs []*tmplGroup) {
		for _, gr := range gs {
			fn(gr)
			walk(gr.children)
		}
	}
	walk(g.info.groups)
}

// templateRules checks the rules read from the template alone: 3, 4, 5
// and 7.
func (g *gate1) templateRules() {
	if g.info.outsideText != "" {
		g.fail(Failure{Rule: RuleOutsideGroup, Message: "template line outside any <group>: gottp and Python TTP drop it", TemplateLine: g.info.outside, TemplateText: g.info.outsideText})
	}
	g.eachLine(func(l *tmplLine) {
		at := func(rule, format string, args ...any) {
			g.fail(Failure{Rule: rule, Message: fmt.Sprintf(format, args...), TemplateLine: l.number, TemplateText: l.text})
		}
		if l.group.void {
			// Rule 4: a void line carries a variable, and ignores only
			// literal text or separators.
			if len(l.vars) == 0 {
				at(RuleIgnorePattern, "void group line has no variable, so it never matches: end it with {{ _start_ }}")
				return
			}
			for _, v := range l.vars {
				if msg := ignorePatternProblem(v); msg != "" {
					at(RuleIgnorePattern, "%s", msg)
				}
			}
			return
		}
		var capturing []*tmplVar
		lineCatchAll := false
		for _, v := range l.vars {
			// Rule 3: only void groups ignore.
			if v.isIgnore() {
				at(RuleIgnoreOutsideVoid, "{{ %s }} ignores text outside a void group; put ignored lines in a <group void=\"\">", v.text)
			}
			// Rule 5: _line_ only in void groups.
			if v.has("_line_") {
				at(RuleCatchAll, "{{ %s }}: _line_ captures any line; it is allowed only in a void group", v.text)
				lineCatchAll = true
			}
			if v.captures() {
				capturing = append(capturing, v)
			}
		}
		// Rule 5: no lone catch-all capture.
		if !lineCatchAll && len(capturing) == 1 && capturing[0].catchAll() {
			at(RuleCatchAll, "{{ %s }} is the line's only capturing variable and captures arbitrary text", capturing[0].text)
		}
	})
}

// ignorePatternProblem says what is wrong with v on a void group line, or
// returns "".
func ignorePatternProblem(v *tmplVar) string {
	switch {
	case v.name == "_start_" || v.name == "_end_" || v.name == "_exact_":
		return ""
	case v.isIgnore():
		if v.nameCall == nil || len(v.nameCall.Strs) != 1 {
			return fmt.Sprintf("{{ %s }} ignores any word: give ignore() literal text or a separator regex such as \"-+\"", v.text)
		}
		if arg := v.nameCall.Strs[0]; !literalRegex(arg) && !separatorRegex(arg) {
			return fmt.Sprintf("{{ %s }}: %q is neither literal text nor a separator regex", v.text, arg)
		}
		return ""
	default:
		return fmt.Sprintf("{{ %s }} matches any text on a void group line: write the text literally and end the line with {{ _start_ }}", v.text)
	}
}

// allowlistStatic checks the template's structure against the allowlist.
// The exclude exception's sample condition is checked after the samples
// (excludeCondition).
func (g *gate1) allowlistStatic() {
	ct := g.info.compiled
	tag := func(name string, present bool) {
		if present && !g.allow.allowsTag(name) {
			n := g.info.find(0, func(s string) bool {
				return strings.Contains(strings.ToLower(s), "<"+name)
			}) + 1
			g.breach(nil, n, g.templateLine(n), "tag <%s> is not on the template allowlist", name)
		}
	}
	tag("vars", len(ct.Vars) > 0 || len(ct.VarsWithName) > 0)
	tag("lookup", len(ct.Lookups) > 0)
	tag("input", len(ct.Inputs) > 0)
	tag("output", len(ct.Outputs) > 0)
	tag("macro", len(ct.Macros) > 0)
	tag("doc", ct.Doc != "")
	if len(ct.Templates) > 0 {
		n := 0
		if i := g.info.find(0, func(s string) bool { return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "<template") }); i >= 0 {
			if j := g.info.find(i+1, func(s string) bool { return strings.Contains(strings.ToLower(s), "<template") }); j >= 0 {
				n = j + 1
			}
		}
		g.breach(nil, n, g.templateLine(n), "a <template> inside a <template> is not on the template allowlist: use one optional <template> wrapper")
	}
	// The <template> wrapper's attributes.
	if i := g.info.find(0, func(s string) bool { return strings.TrimSpace(s) != "" }); i >= 0 {
		if m := templateTagRe.FindStringSubmatch(g.info.lines[i]); m != nil {
			for _, a := range attrRe.FindAllStringSubmatch(m[1], -1) {
				if !containsString(g.allow.TemplateAttributes, a[1]) {
					g.breach(nil, i+1, g.templateLine(i+1), "<template> attribute %s= is not on the template allowlist", a[1])
				}
			}
		}
	}

	g.eachGroup(func(gr *tmplGroup) {
		line, text := gr.tagLine, g.templateLine(gr.tagLine)
		names := gr.cg.AttrOrder
		if names == nil {
			names = sortedKeys(gr.cg.Attributes)
		}
		for _, name := range names {
			value := gr.cg.Attributes[name]
			allowed, ok := g.allow.GroupAttributes[name]
			switch {
			case !ok:
				g.breach(nil, line, text, "group attribute %s= is not on the template allowlist", name)
			case len(allowed) > 0 && !containsString(allowed, value):
				g.breach(nil, line, text, "group attribute %s=%q is not on the template allowlist (allowed: %s)", name, value, quoteAll(allowed))
			}
		}
		if gr.depth > g.allow.MaxGroupDepth {
			g.breach(nil, line, text, "group nesting depth %d is over the template allowlist's %d levels", gr.depth, g.allow.MaxGroupDepth)
		}
	})

	g.eachLine(func(l *tmplLine) {
		for _, v := range l.vars {
			fns := []string{}
			args := []*callArgs{}
			if v.nameCall != nil || indicatorNames[v.name] || v.isIgnore() {
				fns = append(fns, v.name)
				args = append(args, &callArgs{v.nameCall})
			}
			for _, c := range v.calls {
				fns = append(fns, c.Name)
				args = append(args, &callArgs{c})
			}
			for i, fn := range fns {
				if !g.allow.allowsFunction(fn) {
					g.breach(l, 0, "", "{{ %s }}: %s is not on the template allowlist", v.text, fn)
					continue
				}
				switch g.allow.Conditions[fn] {
				case conditionLiteralArgument:
					if !args[i].oneQuotedString() {
						g.breach(l, 0, "", "{{ %s }}: %s needs one quoted string argument written inline", v.text, fn)
					}
				case conditionIgnoredHeaderText:
					switch {
					case l.group.void:
						g.breach(l, 0, "", "{{ %s }}: %s is allowed only on a data-group variable, not in a void group", v.text, fn)
					case !args[i].oneQuotedString() || !literalText(args[i].c.Strs[0]):
						g.breach(l, 0, "", "{{ %s }}: %s needs one literal text argument, with no regex or wildcard", v.text, fn)
					}
				}
			}
		}
	})
}

// callArgs is one function call of a variable (nil c for a bare
// indicator or {{ ignore }}).
type callArgs struct{ c *call.Call }

// oneQuotedString reports whether the call has exactly one argument, a
// quoted string.
func (a *callArgs) oneQuotedString() bool {
	c := a.c
	if c == nil || len(c.Args) != 1 || len(c.Kwargs) != 0 || len(c.BareWords) != 0 {
		return false
	}
	if _, ok := c.Args[0].(string); !ok {
		return false
	}
	// Written inline in quotes: TTP reads a bare word re(NAME) as the
	// string "NAME", a <vars> name.
	_, arg, _ := strings.Cut(c.Text, "(")
	arg = strings.TrimSpace(arg)
	return strings.HasPrefix(arg, `"`) || strings.HasPrefix(arg, `'`)
}

var (
	templateTagRe = regexp.MustCompile(`(?i)^\s*<template\b([^>]*)>`)
	attrRe        = regexp.MustCompile(`([A-Za-z_][\w.-]*)\s*=`)
	tokenRe       = regexp.MustCompile(`\S+`)
)

// sample checks the rules seen in one sample's source map: 2, 6 and the
// void/data double match.
func (g *gate1) sample(ct *gottp.CompiledTemplate, s Sample) {
	res, err := ct.ParseWithValidation(gottp.Inputs{sampleInput: string(s.Text)}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		g.fail(Failure{Rule: RuleParse, Message: err.Error(), Sample: s.Name})
		return
	}
	var lines []*gottp.LineMapping
	if res.SourceMap != nil && res.SourceMap.Inputs[sampleInput] != nil {
		lines = res.SourceMap.Inputs[sampleInput].Lines
	}
	text := strings.Split(string(s.Text), "\n")
	for i, raw := range text {
		line := strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue // whitespace-only lines are exempt
		}
		n := i + 1
		var lm *gottp.LineMapping
		if i < len(lines) {
			lm = lines[i]
		}
		if lm == nil || !lm.Matched || len(lm.Matches) == 0 {
			g.fail(Failure{Rule: RuleUnmatchedLine, Message: "no template line matches this sample line and no void group ignores it", Sample: s.Name, Lines: []int{n}})
			continue
		}
		var void, data []*gottp.MatchMapping
		var dataLines []*tmplLine
		for _, m := range lm.Matches {
			tl := g.info.resolve(m, line)
			if tl != nil && tl.group.void {
				void = append(void, m)
				continue
			}
			data = append(data, m)
			dataLines = append(dataLines, tl)
		}
		if len(data) == 0 {
			g.ignored = append(g.ignored, line)
			continue
		}
		first := dataLines[0]
		at := func(rule, msg string) {
			f := Failure{Rule: rule, Message: msg, Sample: s.Name, Lines: []int{n}}
			if first != nil {
				f.TemplateLine, f.TemplateText = first.number, first.text
			}
			g.fail(f)
		}
		if len(void) > 0 {
			at(RuleVoidAndData, "a void group and a data group both match this line: the data group makes a record of an ignored line (exclude its text on the data row, or use a pattern it can't match)")
		}
		// Rule 6: every digit inside a digit-bearing token is captured.
		for _, loc := range tokenRe.FindAllStringIndex(line, -1) {
			tok := line[loc[0]:loc[1]]
			if !strings.ContainsAny(tok, "0123456789") {
				continue
			}
			for p := loc[0]; p < loc[1]; p++ {
				if line[p] < '0' || line[p] > '9' || captured(data, p) {
					continue
				}
				// Report the template line whose match holds the token.
				for k, m := range data {
					if m.StartCol <= loc[0] && loc[1] <= m.EndCol && dataLines[k] != nil {
						first = dataLines[k]
						break
					}
				}
				at(RuleUncapturedDigits, fmt.Sprintf("digit-bearing token %q is not inside a captured variable", tok))
				break
			}
		}
	}
}

// captured reports whether column col is inside a variable of a match.
func captured(matches []*gottp.MatchMapping, col int) bool {
	for _, m := range matches {
		for _, r := range m.Variables {
			if r.StartCol <= col && col < r.EndCol {
				return true
			}
		}
	}
	return false
}

// excludeCondition checks the exclude exception: its text must be in a
// line a void group ignores, in at least one sample.
func (g *gate1) excludeCondition() {
	g.eachLine(func(l *tmplLine) {
		if l.group.void {
			return
		}
		for _, v := range l.vars {
			for _, c := range v.calls {
				if g.allow.Conditions[c.Name] != conditionIgnoredHeaderText {
					continue
				}
				a := &callArgs{c}
				if !a.oneQuotedString() || !literalText(c.Strs[0]) {
					continue // already a breach
				}
				found := false
				for _, ig := range g.ignored {
					if strings.Contains(ig, c.Strs[0]) {
						found = true
						break
					}
				}
				if !found {
					g.breach(l, 0, "", "{{ %s }}: %s(%q) is allowed only to drop a header a void group ignores, and no ignored line of any sample holds %q", v.text, c.Name, c.Strs[0], c.Strs[0])
				}
			}
		}
	})
}

// resolve returns the template line a source map match came from: the
// group of that name with that pattern, picking by the pattern's regex
// when several groups share the name. nil when none fits.
func (t *templateInfo) resolve(m *gottp.MatchMapping, line string) *tmplLine {
	var fit []*tmplLine
	for _, gr := range t.byName[m.GroupName] {
		if m.PatternIndex >= 0 && m.PatternIndex < len(gr.lines) && gr.lines[m.PatternIndex] != nil {
			fit = append(fit, gr.lines[m.PatternIndex])
		}
	}
	if len(fit) > 1 {
		for _, l := range fit {
			if l.cp.Regex != nil && l.cp.Regex.MatchString(line) {
				return l
			}
		}
	}
	if len(fit) > 0 {
		return fit[0]
	}
	return nil
}

func sortFailures(fs []Failure) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Sample != b.Sample {
			return a.Sample < b.Sample
		}
		al, bl := firstLine(a), firstLine(b)
		if al != bl {
			return al < bl
		}
		if a.TemplateLine != b.TemplateLine {
			return a.TemplateLine < b.TemplateLine
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Message < b.Message
	})
}

func firstLine(f Failure) int {
	if len(f.Lines) == 0 {
		return 0
	}
	return f.Lines[0]
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func quoteAll(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(q, ", ")
}
