package parser

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	ttpparser "github.com/roc-ops/gottp/internal/parser"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/smhook"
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
	// separator regex (a pattern name such as WORD is neither).
	RuleIgnorePattern = "ignore-pattern"
	// RuleCatchAll: a template line whose captures are all catch-alls
	// (each one's regex fully matches a run of words and spaces, with or
	// without punctuation, or the empty string: ROW, PHRASE, ORPHRASE,
	// _line_ or a re() like them), with no anchor word: a literal word of
	// two or more letters, set apart from every variable by whitespace
	// and not between two captures.
	RuleCatchAll = "catch-all"
	// RuleUncapturedDigits: a digit-bearing token of a matched data line
	// with a digit that is not inside a captured variable. A digit the
	// matching template line writes as literal text, in a token with a
	// letter (a label word such as 802.1P), is covered when that template line matches two or more
	// sample lines, in one sample or across samples (#540): the word is
	// then the same on every line it matches, not a value baked in from
	// one line.
	RuleUncapturedDigits = "uncaptured-digits"
	// RuleOutsideGroup: a template line outside any group, which gottp and
	// Python TTP drop.
	RuleOutsideGroup = "outside-group"
	// RuleDoubleMatch: a sample line matched by more than one group, void
	// or data, such as the fake header record (a data row that also
	// matches a header a void group ignores). A match exclude drops
	// doesn't count.
	RuleDoubleMatch = "double-match"
	// RuleDroppedMatch: a sample line a data group matched whose captured
	// values never reach the output, such as a repeated line TTP keeps
	// only once per record.
	RuleDroppedMatch = "dropped-match"
	// RuleMergeDropped: a sample line a data group matched whose captured
	// value a "**" path's merge dropped: the record merged into a dict
	// that already held the field with a different value, which TTP
	// keeps (#708). Equal values (same type and value) are silent, and so
	// is a value no match captured (a default, set, let or macro value).
	RuleMergeDropped = "merge-dropped"
	// RuleMergeOverwritten: a sample line a data group matched whose
	// captured value a "_" path's merge replaced: another record merged
	// into the same dict with dict.update and set the field to a
	// different value, which TTP keeps (#715). Equal values (same type
	// and value) are silent, and so is a value no match captured (a
	// default, set, let or macro value) and one the output holds anyway.
	RuleMergeOverwritten = "merge-overwritten"
	// RuleMergeWithLast: a sample line a data group matched whose
	// captured value a merge_with_last merge replaced: a parent group's
	// line matched again after one of its child groups, and TTP merged
	// that record into the parent's last record, setting the field to a
	// different value (#719). Equal values (same type and value) are
	// silent, and so is a value no match captured (a default, set, let
	// or macro value), one the output holds anyway, and a value only the
	// group's functions changed when they ran again on the merged record.
	RuleMergeWithLast = "merge-with-last"
	// RuleAllowlist: a template feature outside the template allowlist. A
	// failure for a generated template, a warning for a human-made or
	// human-edited one.
	RuleAllowlist = "allowlist"
	// RuleInputRouting: the template's input= routing doesn't fit the
	// parser. In a multi-input parser every top-level group, void or
	// data, has exactly one input= naming a declared input, every
	// declared input is read by at least one top-level group, no nested
	// group has input= (TTP routes only top-level groups) and the template
	// has no <input> tag. It applies only to multi-input parsers (a
	// single-command parser's input= is an allowlist breach, as before
	// multi-input parsers), and fails every template, generated or not.
	RuleInputRouting = "input-routing"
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

// Failure is one broken rule of gate 1, gate 2 or the compare. Every
// result type and failure report uses it.
type Failure struct {
	// Rule is the rule id (RuleCompile, RuleUnmatchedLine, ...).
	Rule string `json:"rule"`
	// Message says what is wrong.
	Message string `json:"message"`
	// Sample is the sample's name, for a failure seen in a sample.
	Sample string `json:"sample,omitempty"`
	// Input is the input's name, for a failure seen in one capture of a
	// multi-input parser's sample (or in its part of the output); Lines
	// are then lines of that capture. Empty for a single-command parser.
	Input string `json:"input,omitempty"`
	// Lines are the 1-based sample line numbers.
	Lines []int `json:"lines,omitempty"`
	// TemplateLine is the 1-based line of template.ttp the failure is
	// about, and TemplateText its text; both empty when no template line
	// applies (an unmatched sample line) or it can't be found.
	TemplateLine int    `json:"template_line,omitempty"`
	TemplateText string `json:"template_text,omitempty"`
	// Validation is the YANG validation error behind a gate 2 failure.
	Validation *ValidationError `json:"validation,omitempty"`
	// Differences lists, for an output-mismatch failure, every difference
	// between the output and the approved output.
	Differences []Difference `json:"differences,omitempty"`
	// Fingerprint is a stable key for the problem, the same however
	// often and on whatever sample data it recurs: "fp1:" and 32 hex
	// digits of a SHA-256 over the parser's version-free identity, the
	// rule and where the problem is (the template line's group path and
	// text, a gate 2 schema node path, or an output mismatch's paths),
	// never a line number, the message, the sample or a value. See
	// docs/PARSER_LIBRARY.md, "Failure fingerprints".
	Fingerprint string `json:"fingerprint"`
}

// sampleInput is the input name a single-command parser's sample is
// parsed as.
const sampleInput = DefaultInput

// sampleCapture is one text of a sample the engine parses: a
// single-command parser's one text (input sampleInput, label ""), or one
// capture of a multi-input parser's sample (label the input's name, which
// failures carry in Failure.Input).
type sampleCapture struct {
	input, label string
	text         []byte
}

// captures lists the texts the engine parses s as, in input name order.
func (s *Sample) captures() []sampleCapture {
	if s.Inputs == nil {
		return []sampleCapture{{input: sampleInput, text: s.Text}}
	}
	out := make([]sampleCapture, len(s.Inputs))
	for i, in := range s.Inputs {
		out[i] = sampleCapture{input: in.Input, label: in.Input, text: in.Text}
	}
	return out
}

// engineInputs is the gottp.Inputs the engine parses s as: one text for a
// single-command parser's sample, each capture under its input's name for
// a multi-input parser's.
func (s *Sample) engineInputs() gottp.Inputs {
	in := gottp.Inputs{}
	for _, c := range s.captures() {
		in[c.input] = string(c.text)
	}
	return in
}

// Gate1 runs gate 1 over every sample of p, with the template allowlist
// version p's provenance records (the latest for a human-made parser that
// records none). An allowlist breach is a failure for a generated template
// and a warning for a human-made or human-edited one. Gate 1 never writes.
//
// It returns an error only when it cannot run: the allowlist version is
// missing for a generated template or unknown to this gottp.
func (p *Parser) Gate1() (*Gate1Result, error) {
	res, _, err := p.gate1()
	return res, err
}

// gate1 is Gate1, also returning the run, which knows the lines each
// sample ignored.
func (p *Parser) gate1() (*Gate1Result, *gate1, error) {
	prov := p.Manifest.Provenance
	version := LatestAllowlistVersion()
	switch {
	case prov.AllowlistVersion != nil:
		version = *prov.AllowlistVersion
	case prov.Generated():
		// Load's decoder already rejects a generated template without an
		// allowlist version; this guards a Parser built by hand.
		return nil, nil, fmt.Errorf("provenance.allowlist_version is missing: a generated template (generator %s) is checked against the allowlist version it was accepted under", prov.Generator)
	}
	allow, err := TemplateAllowlist(version)
	if err != nil {
		return nil, nil, err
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
	fp := newFingerprinter(p, g.info)
	fp.stamp(res.Failures)
	fp.stamp(res.Warnings)
	res.Passed = len(res.Failures) == 0
	return res, g, nil
}

type gate1 struct {
	p        *Parser
	allow    *Allowlist
	strict   bool
	info     *templateInfo
	failures []Failure
	warnings []Failure
	// ignored lists every sample line only void groups matched, for the
	// exclude exception.
	ignored []ignoredLine
	// matched counts, by data template line, the sample lines it matched
	// (each line once), over every sample and capture; literal holds the
	// digit-bearing tokens only literal template text covers, judged
	// against matched once every sample is read (literalDigits).
	matched      map[*tmplLine]int
	literal      []literalToken
	literalForms map[*tmplLine]literalShape
}

// literalToken is a digit-bearing token whose uncaptured digits are all
// literal text of a template line that matched it: covered when one of
// lines matched two or more sample lines, else f fails.
type literalToken struct {
	lines []*tmplLine
	f     Failure
}

type ignoredLine struct{ sample, text string }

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
	cc := smhook.Compiled(ct)
	if cc == nil {
		g.fail(Failure{Rule: RuleCompile, Message: "gate 1 can't read the compiled template"})
		return
	}
	g.info = analyzeTemplate(text, cc)
	for _, w := range ct.GetWarnings() {
		if ttpparser.IsTextOutsideGroupWarning(w) {
			continue // rule 7 reports every such line
		}
		g.fail(Failure{Rule: RuleCompile, Message: "compile warning: " + w})
	}

	g.templateRules()
	g.inputRouting()
	g.allowlistStatic()
	g.matched = map[*tmplLine]int{}
	g.literalForms = map[*tmplLine]literalShape{}
	for _, s := range g.p.Samples {
		g.sample(ct, s)
	}
	g.literalDigits()
	g.excludeCondition()
	g.legendCondition()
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
	for _, n := range g.info.outside {
		g.fail(Failure{Rule: RuleOutsideGroup, Message: "template line outside any <group>: gottp and Python TTP drop it", TemplateLine: n, TemplateText: g.info.line(n)})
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
			if l.cp.UnconditionalSet {
				// No text and a set() variable: TTP gives the line no
				// regex, so it ignores nothing (#580).
				advice := "drop the set() variable, write the text to ignore literally and end the line with {{ _start_ }}"
				for _, v := range l.vars {
					if v.name == "_start_" {
						advice = "drop the set() variable and write the text to ignore literally before {{ _start_ }}"
						break
					}
				}
				at(RuleIgnorePattern, "void group line has no text and a set() variable, so it never matches: %s", advice)
				return
			}
			for _, v := range l.vars {
				if msg := ignorePatternProblem(v); msg != "" {
					at(RuleIgnorePattern, "%s", msg)
				}
			}
			return
		}
		if l.cp.UnconditionalSet {
			// A line with no text and a set() variable has no regex
			// in TTP: it matches no input, and its set() values are
			// group defaults, so it captures nothing (#565). set()
			// is still off the allowlist (allowlistStatic).
			return
		}
		var capturing []string
		allCatchAll := true
		closing := closingSeparator(l)
		for _, v := range l.vars {
			// Rule 3: only void groups ignore, save a line that only
			// ends its group on a separator (closingSeparator).
			if v.isIgnore() && !closing {
				at(RuleIgnoreOutsideVoid, "{{ %s }} ignores text outside a void group; put ignored lines in a <group void=\"\">", v.text)
			}
			if v.captures() || v.has("_line_") {
				capturing = append(capturing, "{{ "+v.text+" }}")
				allCatchAll = allCatchAll && l.catchAll(v)
			}
		}
		// Rule 5: a line of catch-all captures needs an anchor word.
		if len(capturing) > 0 && allCatchAll && !l.hasAnchorWord() {
			at(RuleCatchAll, "%s captures arbitrary text (a run of words, spaces and punctuation, or nothing) and no literal word anchors the line: capture with a typed pattern (DIGIT, IP, a re() of the value's shape) or keep a literal word of two or more letters on the line, set apart from every variable by spaces and not between two catch-alls", strings.Join(capturing, " and "))
		}
	})
}

// closingSeparator says whether data group line l only ends its group on
// a separator line, "{{ ignore("\\++-+\\++") }} {{ _end_ }}" (#944):
// its variables are {{ _end_ }} and ignore()s of literal text or a
// separator regex, no other text. It captures nothing and makes no
// record: it only ends the group, as an _end_ on a literal line does.
func closingSeparator(l *tmplLine) bool {
	end, ign := false, false
	for _, v := range l.vars {
		switch {
		case v.name == "_end_" && v.text == "_end_":
			end = true
		case v.isIgnore() && len(v.calls) == 0 && ignorePatternProblem(v) == "":
			ign = true
		default:
			return false
		}
	}
	if !end || !ign {
		return false
	}
	return strings.TrimSpace(varText.ReplaceAllString(l.src, "")) == ""
}

// varText is a {{ ... }} on a template line.
var varText = regexp.MustCompile(`\{\{.*?\}\}`)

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
		arg := v.nameCall.Strs[0]
		if isPatternName(arg) {
			return fmt.Sprintf("{{ %s }}: %q is a pattern name, which gottp and Python TTP read as that pattern: a wildcard; write the text literally", v.text, arg)
		}
		if !literalRegex(arg) && !separatorRegex(arg) {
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
	// Under version 4 a <vars> holding no variable is checked too
	// (varsStatic); versions 1-3 keep their verdict on it (#570 review).
	tag("vars", len(ct.Vars) > 0 || len(ct.VarsWithName) > 0 || (g.allow.Version >= 4 && len(g.info.xml.Vars) > 0))
	tag("lookup", len(ct.Lookups) > 0)
	g.lookupStatic()
	g.varsStatic()
	g.docStatic()
	g.regexStaticV4()
	tag("input", len(ct.Inputs) > 0)
	tag("output", len(ct.Outputs) > 0)
	tag("macro", len(ct.Macros) > 0)
	tag("doc", ct.Doc != "")
	x := g.info.xml
	if x.Err != nil {
		g.breach(nil, 0, "", "the template's tags can't be read as XML, so they can't be checked: %v", x.Err)
	}
	nested := false
	for i, tag := range x.Templates {
		if (tag.Nested || i > 0) && !nested {
			nested = true
			g.breach(nil, tag.Line, g.templateLine(tag.Line), "a <template> inside a <template> is not on the template allowlist: use one optional <template> wrapper")
		}
		for _, a := range tag.Attrs {
			if !containsString(g.allow.TemplateAttributes, a) {
				g.breach(nil, tag.Line, g.templateLine(tag.Line), "<template> attribute %s= is not on the template allowlist", a)
			}
		}
	}
	if len(ct.Templates) > 0 && !nested {
		g.breach(nil, 0, "", "a <template> inside a <template> is not on the template allowlist: use one optional <template> wrapper")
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
			case g.allow.GroupAttributeConditions[name] == conditionInputRouting && !g.p.Manifest.MultiInput():
				// input= is allowed only to route a multi-input parser's
				// groups; a single-command parser keeps the verdict of
				// the versions before it was allowed.
				g.breach(nil, line, text, "group attribute %s= is not on the template allowlist for a single-command parser (only a multi-input parser's top-level groups route to inputs)", name)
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
			// A name that runs its function (pattern.NameFunction) has it
			// among its calls.
			if (v.nameCall != nil && !pattern.NameFunction(v.name)) || indicatorNames[v.name] || v.isIgnore() {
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
				case conditionAfterMACPattern:
					if !afterMACPattern(fns, i) {
						g.breach(l, 0, "", "{{ %s }}: %s is allowed only directly after the MAC pattern, as the variable's only pattern ({{ %s | MAC | %s }}): there it only rewrites a MAC the sample holds, and after any other text it can pad that text out to a MAC the sample never held", v.text, fn, v.name, fn)
					}
				case conditionAddField:
					if msg := g.addFieldProblem(args[i].c, l.group); msg != "" {
						g.breach(l, 0, "", "{{ %s }}: %s %s", v.text, fn, msg)
					}
				case conditionIgnoredHeaderText:
					switch {
					case l.group.void:
						g.breach(l, 0, "", "{{ %s }}: %s is allowed only on a data-group variable, not in a void group", v.text, fn)
					case (fn == pattern.ColumnFunction || fn == notequalFunction) && !args[i].headerText(fn):
						g.breach(l, 0, "", "{{ %s }}: %s needs one quoted header text argument: not empty, no tab or line break, no space at either end and no two spaces in a row", v.text, fn)
					case !args[i].headerText(fn):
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

// afterMACPattern reports whether fns[i] (mac_eui) comes directly after
// the MAC pattern, and MAC is the only pattern among fns (a variable's
// functions, in order): no other pattern name and no re(), each of which
// would let the variable capture text that isn't a MAC (#869).
func afterMACPattern(fns []string, i int) bool {
	if i == 0 || fns[i-1] != macPatternName {
		return false
	}
	for _, fn := range fns {
		if fn != macPatternName && (fn == "re" || isPatternName(fn)) {
			return false
		}
	}
	return true
}

// headerText reports whether the call has the one argument the
// ignored-header-text condition allows function fn: a quoted header text
// for column() and notequal() (pattern.ValidColumnHeader: matched as
// plain text, never as a regex, so "Age (sec)" is fine), and a literal
// text with no regex metacharacter for any other function.
func (a *callArgs) headerText(fn string) bool {
	if !a.oneQuotedString() {
		return false
	}
	if fn == pattern.ColumnFunction || fn == notequalFunction {
		return pattern.ValidColumnHeader(a.c.Strs[0])
	}
	return literalText(a.c.Strs[0])
}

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

var tokenRe = regexp.MustCompile(`\S+`)

// sample checks the rules seen in one sample's source map: 2, 6, 8 and
// the double match. A multi-input parser's sample is parsed as one set
// (each capture under its input's name), and the rules run on each
// capture's own lines.
func (g *gate1) sample(ct *gottp.CompiledTemplate, s Sample) {
	sm, err := smhook.Parse(ct, map[string]string(s.engineInputs()), g.p.Limits.parseOptions(nil))
	if err != nil {
		g.p.Limits.note(err)
		g.fail(Failure{Rule: RuleParse, Message: err.Error(), Sample: s.Name})
		return
	}
	for _, c := range s.captures() {
		g.capture(sm, s.Name, c)
	}
}

// capture checks one capture c of sample against the source map sm.
func (g *gate1) capture(sm *compiled.SourceMap, sample string, c sampleCapture) {
	var lines []*compiled.LineMapping
	if in := sm.Inputs[c.input]; in != nil {
		lines = in.Lines
	}
	// unused holds, by line, the matches no record took (TTP drops them):
	// they don't make a line matched, but their groups matched it.
	unused := map[int][]compiled.UnusedMatch{}
	for _, u := range sm.Unused[c.input] {
		unused[u.Line] = append(unused[u.Line], u)
	}
	text := strings.Split(string(c.text), "\n")
	for i, raw := range text {
		line := strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue // whitespace-only lines are exempt
		}
		n := i + 1
		var lm *compiled.LineMapping
		if i < len(lines) {
			lm = lines[i]
		}
		if lm == nil || !lm.Matched || len(lm.Matches) == 0 {
			g.fail(Failure{Rule: RuleUnmatchedLine, Message: "no template line matches this sample line and no void group ignores it", Sample: sample, Input: c.label, Lines: []int{n}})
			continue
		}
		// A match is void or data by the compiled group that made it,
		// never by its name.
		var data []*compiled.MatchMapping
		var dataLines []*tmplLine
		var dropped [][]string
		var mergeDropped [][]compiled.MergeDrop
		var overwritten [][]compiled.MergeOverwrite
		var voidLines []*tmplLine
		groups := map[*compiler.CompiledGroup]bool{}
		for _, m := range lm.Matches {
			var d *compiled.MatchDetail
			if sm.Detail != nil {
				d = sm.Detail[m]
			}
			if d == nil {
				d = &compiled.MatchDetail{}
			}
			groups[d.Group] = true
			tl := g.info.lineOf(d.Group, m.PatternIndex)
			if tl != nil && tl.group.void {
				voidLines = append(voidLines, tl)
				continue
			}
			data = append(data, m)
			dataLines = append(dataLines, tl)
			dropped = append(dropped, d.Dropped)
			mergeDropped = append(mergeDropped, d.MergeDropped)
			overwritten = append(overwritten, d.MergeOverwritten)
		}
		var others []*tmplLine
		for _, u := range unused[i] {
			if !groups[u.Group] {
				groups[u.Group] = true
				others = append(others, g.info.lineOf(u.Group, u.PatternIndex))
			}
		}
		at := func(tl *tmplLine, rule, msg string) {
			f := Failure{Rule: rule, Message: msg, Sample: sample, Input: c.label, Lines: []int{n}}
			if tl != nil {
				f.TemplateLine, f.TemplateText = tl.number, tl.text
			}
			g.fail(f)
		}
		if len(groups) > 1 {
			// A group whose only match here is an _end_ that took effect
			// ends a record and makes none: beside another group's match
			// it is no double match (#920), so one header line can be
			// one table's _start_ and another's _end_.
			vl, dl, ol := voidLines, dataLines, others
			ends := g.endOnly(lm.Matches, unused[i], sm.Detail)
			if len(ends) > 0 && len(ends) < len(groups) {
				keep := func(ls []*tmplLine) []*tmplLine {
					return slices.DeleteFunc(slices.Clone(ls), func(l *tmplLine) bool { return l != nil && ends[l.group.cg] })
				}
				vl, dl, ol = keep(vl), keep(dl), keep(ol)
			} else {
				ends = nil
			}
			if len(groups)-len(ends) > 1 {
				g.doubleMatch(at, vl, dl, ol)
			}
		}
		if len(data) == 0 {
			g.ignored = append(g.ignored, ignoredLine{sample, line})
			continue
		}
		// literal[k] is whether data[k] matched its template line's literal
		// text exactly: TTP matches a literal digit run as any digits (\d+),
		// so "802.1P" also matches "803.2P", which it is not.
		literal := make([]bool, len(data))
		counted := map[*tmplLine]bool{}
		for k, m := range data {
			tl := dataLines[k]
			literal[k] = tl != nil && literalMatch(line, m, g.literalFormOf(tl))
			if literal[k] && !counted[tl] {
				counted[tl] = true
				g.matched[tl]++
			}
		}
		// Rule 8: every captured value reaches the output.
		for k, drop := range dropped {
			if len(drop) > 0 {
				at(dataLines[k], RuleDroppedMatch, fmt.Sprintf("the %s %s captured on this line never %s the output: the record already had %s from an earlier line (TTP keeps the first), or the record was dropped; start a new record on this line or capture it in a group of its own", plural(len(drop), "value of", "values of"), quoteAll(drop), plural(len(drop), "reaches", "reach"), plural(len(drop), "it", "them")))
			}
		}
		// Rule 8 for a "**" path (#708): a record's captured value that
		// the merge into the dict at the path dropped, because the dict
		// already held a different one.
		for k, drops := range mergeDropped {
			for _, d := range drops {
				at(dataLines[k], RuleMergeDropped, mergeDroppedMessage(d, capturedText(line, data[k], d.Var)))
			}
		}
		// Rule 8 for a "_" path (#715): a record's captured value that
		// another record's merge into the same dict replaced.
		for k, ows := range overwritten {
			for _, o := range ows {
				if o.WithLast {
					// #719: a merge_with_last merge replaced it.
					at(dataLines[k], RuleMergeWithLast, mergeWithLastMessage(o, capturedText(line, data[k], o.Var)))
					continue
				}
				at(dataLines[k], RuleMergeOverwritten, mergeOverwrittenMessage(o, capturedText(line, data[k], o.Var)))
			}
		}
		// Rule 6: every digit inside a digit-bearing token is captured, or
		// is literal text of the template line that matched it.
		for _, loc := range tokenRe.FindAllStringIndex(line, -1) {
			tok := line[loc[0]:loc[1]]
			if !strings.ContainsAny(tok, "0123456789") {
				continue
			}
			var free []int // the token's uncaptured digits
			for p := loc[0]; p < loc[1]; p++ {
				if line[p] >= '0' && line[p] <= '9' && !captured(data, p) {
					free = append(free, p)
				}
			}
			if len(free) == 0 {
				continue
			}
			// Report the template line whose match holds the token.
			tl := dataLines[0]
			for k, m := range data {
				if m.StartCol <= loc[0] && loc[1] <= m.EndCol && dataLines[k] != nil {
					tl = dataLines[k]
					break
				}
			}
			// Only a word (a token with a letter: 802.1P, IPv4, 3DES) may be
			// literal; digits and punctuation alone (1500, 1/0, 192.0.2.1)
			// are a value however often they repeat.
			var lits []*tmplLine
			for k, m := range data {
				if literal[k] && m.StartCol <= free[0] && free[len(free)-1] < m.EndCol {
					lits = append(lits, dataLines[k])
				}
			}
			if len(lits) > 0 && literalWordFree(line, loc, free) {
				f := Failure{Rule: RuleUncapturedDigits, Message: fmt.Sprintf("digit-bearing token %q is literal text of a template line that matched this text on one sample line only, so it may be a value written into the template: capture it, or give a sample where the line matches again with the same text", tok), Sample: sample, Input: c.label, Lines: []int{n}, TemplateLine: lits[0].number, TemplateText: lits[0].text}
				g.literal = append(g.literal, literalToken{lits, f})
				continue
			}
			at(tl, RuleUncapturedDigits, fmt.Sprintf("digit-bearing token %q is not inside a captured variable", tok))
		}
	}
}

// mergeDroppedMessage says what a "**" merge dropped: the line's text the
// value was captured from (text, "" when unknown), the field's path, the
// value kept and the value dropped (the record's, after any function or
// macro).
func mergeDroppedMessage(d compiled.MergeDrop, text string) string {
	src := fmt.Sprintf("%s captured on this line", d.Var)
	if text != "" {
		src = fmt.Sprintf("the text %s captured as %s on this line", valueText(text), d.Var)
	}
	return fmt.Sprintf("%s gives the record %s: %s, which never reaches the output: the group's path ends in \"**\", so its records merge into one dict, where %s already holds %s from an earlier record, and TTP keeps the first (kept %s, dropped %s); end the path in \"*\" to keep every record as a list item, give each record its own key with a dynamic path, or fix the sample if these values shouldn't differ",
		src, d.Field, valueText(d.Dropped), d.Path, valueText(d.Kept), valueText(d.Kept), valueText(d.Dropped))
}

// mergeOverwrittenMessage says what a "_" merge replaced: the line's text
// the value was captured from (text, "" when unknown), the field's path,
// the value lost (the record's, after any function or macro), the value
// that replaced it and, when another record changed it again, the
// output's.
func mergeOverwrittenMessage(o compiled.MergeOverwrite, text string) string {
	src := fmt.Sprintf("%s captured on this line", o.Var)
	if text != "" {
		src = fmt.Sprintf("the text %s captured as %s on this line", valueText(text), o.Var)
	}
	output := ""
	if valueText(o.Output) != valueText(o.By) {
		output = fmt.Sprintf(", and the output has %s", valueText(o.Output))
	}
	return fmt.Sprintf("%s gives the record %s: %s, which never reaches the output: another record of a group whose path ends in \"_\" merged into the same dict, which keeps the last value, and replaced it at %s (lost %s, replaced by %s%s); give the group a name other than \"_\" so each record keeps its values (a name ending in \"*\" keeps a list of them; \"_*\" still merges), or a dynamic path, capture the field under another name, or fix the sample if these values shouldn't differ",
		src, o.Field, valueText(o.Lost), o.Path, valueText(o.Lost), valueText(o.By), output)
}

// mergeWithLastMessage is merge-with-last's message for o (#719), in
// mergeOverwrittenMessage's form.
func mergeWithLastMessage(o compiled.MergeOverwrite, text string) string {
	src := fmt.Sprintf("%s captured on this line", o.Var)
	if text != "" {
		src = fmt.Sprintf("the text %s captured as %s on this line", valueText(text), o.Var)
	}
	output := ""
	if valueText(o.Output) != valueText(o.By) {
		output = fmt.Sprintf(", and the output has %s", valueText(o.Output))
	}
	return fmt.Sprintf("%s gives the record %s: %s, which never reaches the output: a later line of a parent group matched again after one of that group's child groups, so TTP merged that line's record into the dict holding this value (merge_with_last), which keeps the last value, and replaced it at %s (lost %s, replaced by %s%s); capture the later line under another name or in a group of its own, start a new record on it, or fix the sample if these values shouldn't differ",
		src, o.Field, valueText(o.Lost), o.Path, valueText(o.Lost), valueText(o.By), output)
}

// capturedText is the text of line that m captured as variable name, or
// "" when m has no span for it.
func capturedText(line string, m *compiled.MatchMapping, name string) string {
	r := m.Variables[name]
	if r == nil || r.StartCol < 0 || r.EndCol > len(line) || r.StartCol > r.EndCol {
		return ""
	}
	return line[r.StartCol:r.EndCol]
}

// valueText is v as Python's json.dumps writes it, which tells a string
// from a number ("5" and 5) and a whole float from an int (5.0 and 5), or
// as Go prints it when it has no JSON form.
func valueText(v interface{}) string {
	s, err := pyjson.Dumps(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return s
}

// literalMatch reports whether match m of line holds its template line's
// literal text (want) exactly: m's text outside its captured variables is
// the template line's text outside its variables, digits included,
// whitespace aside (the match already had the line's structure; only its
// digit runs, \d+ in TTP's regex, and its runs of blanks could differ). A
// line with ignore(), which consumes text without capturing it, never
// does.
func literalMatch(line string, m *compiled.MatchMapping, want literalShape) bool {
	if want.ignore || m.StartCol < 0 || m.EndCol > len(line) || m.StartCol > m.EndCol {
		return false
	}
	ranges := make([]*compiled.VarRange, 0, len(m.Variables))
	for _, r := range m.Variables {
		ranges = append(ranges, r)
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].StartCol < ranges[j].StartCol })
	var b strings.Builder
	at := m.StartCol
	for _, r := range ranges {
		if r.StartCol > at {
			b.WriteString(line[at:min(r.StartCol, m.EndCol)])
		}
		b.WriteByte(0)
		at = max(at, r.EndCol)
	}
	if at < m.EndCol {
		b.WriteString(line[at:m.EndCol])
	}
	return literalForm(b.String()) == want.form
}

// literalShape is a data template line's literal text in literalForm, and
// whether the line has ignore() (then it never matches literally).
type literalShape struct {
	form   string
	ignore bool
}

// literalFormOf is tl's literalShape, computed once per template line.
func (g *gate1) literalFormOf(tl *tmplLine) literalShape {
	if lt, ok := g.literalForms[tl]; ok {
		return lt
	}
	lt := literalShape{ignore: slices.ContainsFunc(tl.vars, (*tmplVar).isIgnore)}
	if !lt.ignore {
		lt.form = literalForm(tl.literalText())
	}
	g.literalForms[tl] = lt
	return lt
}

// hasLetter reports whether s has an ASCII letter.
func hasLetter(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) >= 0
}

// literalForm is s without whitespace, each run of NULs (variables) one
// NUL.
func literalForm(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
		case r == 0 && strings.HasSuffix(b.String(), "\x00"):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// literalDigits fails each token only literal text covers whose template
// lines all matched one sample line only.
func (g *gate1) literalDigits() {
	for _, t := range g.literal {
		if !slices.ContainsFunc(t.lines, func(l *tmplLine) bool { return g.matched[l] >= 2 }) {
			g.fail(t.f)
		}
	}
}

// endOnly is the set of groups whose every match on a line (matches, and
// the unused ones TTP dropped) is an _end_ line (#920), when either one of
// them took effect, or none did and no line of the group's own top group
// matches there (the group was not open: TTP drops its _end_, which does
// nothing). Such a group ends its record on the line, or nothing, and
// makes none. An _end_ a start or row line of its own top group shadowed
// (TTP prefers those) is unused and never counts: that line is read as a
// record, and the group isn't ended.
func (g *gate1) endOnly(matches []*compiled.MatchMapping, unused []compiled.UnusedMatch, detail map[*compiled.MatchMapping]*compiled.MatchDetail) map[*compiler.CompiledGroup]bool {
	isEnd := func(cg *compiler.CompiledGroup, idx int) bool {
		return cg != nil && cg.Profile().Pattern(idx).Action == compiler.ActionEnd
	}
	// top is cg's top-level group (cg itself when the template doesn't
	// place it).
	top := func(cg *compiler.CompiledGroup) *compiler.CompiledGroup {
		tg := g.info.byGroup[cg]
		if tg == nil {
			return cg
		}
		for tg.parent != nil {
			tg = tg.parent
		}
		return tg.cg
	}
	ended := map[*compiler.CompiledGroup]bool{}
	dropped := map[*compiler.CompiledGroup]bool{}
	other := map[*compiler.CompiledGroup]bool{}
	busy := map[*compiler.CompiledGroup]bool{} // top groups with a line other than an _end_ matching
	for _, m := range matches {
		var cg *compiler.CompiledGroup
		if d := detail[m]; d != nil {
			cg = d.Group
		}
		if isEnd(cg, m.PatternIndex) {
			ended[cg] = true
		} else {
			other[cg] = true
			busy[top(cg)] = true
		}
	}
	for _, u := range unused {
		if isEnd(u.Group, u.PatternIndex) {
			dropped[u.Group] = true
		} else {
			other[u.Group] = true
			busy[top(u.Group)] = true
		}
	}
	for cg := range dropped {
		if !ended[cg] && !busy[top(cg)] {
			ended[cg] = true
		}
	}
	for cg := range ended {
		if other[cg] {
			delete(ended, cg)
		}
	}
	return ended
}

// doubleMatch reports a sample line more than one group matched, at the
// template line that also matched it: the first data line beside a void
// group (the fake header record), else the last in the template. others
// are the lines of matches TTP dropped.
func (g *gate1) doubleMatch(at func(*tmplLine, string, string), voidLines, dataLines, others []*tmplLine) {
	if len(voidLines) > 0 && len(dataLines) > 0 {
		at(dataLines[0], RuleDoubleMatch, "a void group and a data group both match this line: the data group makes a record of an ignored line (exclude its text on the data row, or use a pattern it can't match)")
		return
	}
	var tl *tmplLine
	for _, l := range append(append(append([]*tmplLine{}, voidLines...), dataLines...), others...) {
		if l != nil && (tl == nil || l.number > tl.number) {
			tl = l
		}
	}
	at(tl, RuleDoubleMatch, "more than one group matches this line: each sample line must be matched by one group only (give the rows patterns that can't match each other's lines)")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// captured reports whether column col is inside a variable of a match.
func captured(matches []*compiled.MatchMapping, col int) bool {
	for _, m := range matches {
		for _, r := range m.Variables {
			if r.StartCol <= col && col < r.EndCol {
				return true
			}
		}
	}
	return false
}

// excludeTexts lists the text of every exclude(), notequal() or column() the header
// exception may allow (on a data-group variable, one literal text
// argument), in template order; a breach of its form is reported
// elsewhere.
func (g *gate1) excludeTexts(fn func(l *tmplLine, v *tmplVar, name, text string)) {
	g.eachLine(func(l *tmplLine) {
		if l.group.void {
			return
		}
		for _, v := range l.vars {
			for _, c := range v.calls {
				if g.allow.Conditions[c.Name] != conditionIgnoredHeaderText {
					continue
				}
				if !(&callArgs{c}).headerText(c.Name) {
					continue // already a breach
				}
				fn(l, v, c.Name, c.Strs[0])
			}
		}
	})
}

// ignoredIn reports whether a line sample ignored holds text; any sample
// for "".
func (g *gate1) ignoredIn(sample, text string) bool {
	for _, ig := range g.ignored {
		if (sample == "" || ig.sample == sample) && strings.Contains(ig.text, text) {
			return true
		}
	}
	return false
}

// excludeCondition checks the header exception of exclude(), notequal()
// and column():
// its text must be in a line a void group ignores, in at least one sample.
func (g *gate1) excludeCondition() {
	g.excludeTexts(func(l *tmplLine, v *tmplVar, name, text string) {
		if !g.ignoredIn("", text) {
			use := "drop"
			if name == pattern.ColumnFunction {
				use = "name"
			}
			g.breach(l, 0, "", "{{ %s }}: %s(%q) is allowed only to %s a header a void group ignores, and no ignored line of any sample holds %q", v.text, name, text, use, text)
		}
	})
}

// context lists the other samples whose ignored lines a template-level
// rule needs to judge the template as it does with sample in it: for
// each exclude text or legend pair sample's own ignored lines don't hold, the first
// other sample (by name) whose do. Sorted by name.
func (g *gate1) context(sample string) []string {
	if g == nil || g.info == nil {
		return nil
	}
	var out []string
	g.ignoredNeeds(func(in func(string) bool) {
		if in(sample) {
			return
		}
		for _, s := range g.p.Samples {
			if s.Name != sample && in(s.Name) {
				if !containsString(out, s.Name) {
					out = append(out, s.Name)
				}
				return
			}
		}
	})
	sort.Strings(out)
	return out
}

func sortFailures(fs []Failure) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Sample != b.Sample {
			return a.Sample < b.Sample
		}
		if a.Input != b.Input {
			return a.Input < b.Input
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

// inputAttr returns a group's input= value, and whether it has one.
func inputAttr(cg *compiler.CompiledGroup) (string, bool) {
	if v, ok := cg.Attributes["input"]; ok {
		return v, true
	}
	return cg.Input, cg.Input != ""
}

// inputRouting checks RuleInputRouting: a multi-input parser's template
// routes every top-level group to exactly one declared input and reads
// every declared input. It doesn't apply to a single-command parser.
func (g *gate1) inputRouting() {
	m := g.p.Manifest
	at := func(gr *tmplGroup, format string, args ...any) {
		g.fail(Failure{Rule: RuleInputRouting, Message: fmt.Sprintf(format, args...), TemplateLine: gr.tagLine, TemplateText: g.templateLine(gr.tagLine)})
	}
	if !m.MultiInput() {
		// A single-command parser's input= is an allowlist breach
		// (allowlistStatic), as it was before multi-input parsers.
		return
	}
	names := m.InputNames()
	declared := quoteAll(names)
	// loose is set when a top-level group may parse more than one input
	// (an <input> tag, a group with no input=, or a list), so an input no
	// group names may still be parsed.
	loose := false
	if len(g.info.compiled.Inputs) > 0 {
		loose = true
		n := g.info.find(0, func(s string) bool { return strings.Contains(strings.ToLower(s), "<input") }) + 1
		g.fail(Failure{Rule: RuleInputRouting, Message: "an <input> tag in a multi-input parser's template adds or reorders inputs: a multi-input parser's inputs are the manifest's declared inputs (" + declared + "); remove the tag", TemplateLine: n, TemplateText: g.templateLine(n)})
	}
	read := map[string]bool{}
	for _, gr := range g.info.groups {
		v, ok := inputAttr(gr.cg)
		switch {
		case !ok:
			loose = true
			at(gr, "top-level group %s has no input=, so it parses every capture of the sample set: route it to one declared input with input=\"<name>\" (declared: %s)", groupLabel(gr.cg), declared)
		case strings.Contains(v, ","):
			loose = true
			at(gr, "top-level group %s has input=%q, which names more than one input: route each top-level group to exactly one declared input (declared: %s), with a group per input", groupLabel(gr.cg), v, declared)
		case m.Inputs[v] == "":
			at(gr, "top-level group %s has input=%q, which isn't a declared input (declared: %s)", groupLabel(gr.cg), v, declared)
		default:
			read[v] = true
		}
		var nested func(gs []*tmplGroup)
		nested = func(gs []*tmplGroup) {
			for _, c := range gs {
				if v, ok := inputAttr(c.cg); ok {
					at(c, "nested group %s has input=%q, which TTP ignores: only a top-level group routes to an input, and its nested groups parse the same capture; remove it", groupLabel(c.cg), v)
				}
				nested(c.children)
			}
		}
		nested(gr.children)
	}
	for _, name := range names {
		switch {
		case read[name]:
		case loose:
			g.fail(Failure{Rule: RuleInputRouting, Message: fmt.Sprintf("declared input %q (%s) is named by no top-level group's input=: route a group to it with input=%q, or remove the input from %s", name, m.Inputs[name], name, ManifestFile)})
		default:
			g.fail(Failure{Rule: RuleInputRouting, Message: fmt.Sprintf("declared input %q (%s) is read by no top-level group, so its captures are never parsed: route a group to it with input=%q, or remove the input from %s", name, m.Inputs[name], name, ManifestFile)})
		}
	}
}

var wordSepRe = regexp.MustCompile(`[^A-Za-z0-9.\-]+`)
var macDotRe = regexp.MustCompile(`^[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}$|^0[xX][0-9A-Fa-f]+$`)

// literalWordFree: each uncaptured digit sits in a word (a run of letters,
// digits, "." and "-") that has a letter and is not a MAC or 0x number.
func literalWordFree(line string, loc []int, free []int) bool {
	tok := line[loc[0]:loc[1]]
	seps := wordSepRe.FindAllStringIndex(tok, -1)
	start := 0
	bounds := [][2]int{}
	for _, sp := range seps {
		bounds = append(bounds, [2]int{start, sp[0]})
		start = sp[1]
	}
	bounds = append(bounds, [2]int{start, len(tok)})
	for _, f := range free {
		at := f - loc[0]
		for _, b := range bounds {
			if b[0] <= at && at < b[1] {
				w := tok[b[0]:b[1]]
				if !hasLetter(w) || macDotRe.MatchString(w) {
					return false
				}
			}
		}
	}
	return true
}
