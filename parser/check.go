package parser

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// ResultFormatVersion is the version of the result format: the JSON of
// CheckResult, ParseResult and FailureReport, described by ResultSchema.
const ResultFormatVersion = 1

// Kinds of result document (the "kind" of CheckResult, ParseResult and
// FailureReport).
const (
	KindCheck         = "check"
	KindParse         = "parse"
	KindFailureReport = "failure-report"
)

// Check rule ids (Failure.Rule) beyond gate 1's and gate 2's.
const (
	// RuleNoSamples: the parser has no samples, so nothing shows it works.
	RuleNoSamples = "no-samples"
	// RuleSchemaMissing: the template binds a group with yang=, but the
	// parser has no schema.yang, so the binding can't be checked.
	RuleSchemaMissing = "schema-missing"
	// RuleOutputMismatch: the output differs from the approved output;
	// Failure.Differences lists how.
	RuleOutputMismatch = "output-mismatch"
	// RuleApprovedOutput: the approved output isn't one JSON value, or has
	// an object with a repeated key.
	RuleApprovedOutput = "approved-output"
	// RuleBindingChanged: in a library, the numbered binding a sample's
	// output was approved against has changed since (its approved_with
	// schema_digest is the digest of no binding or schema revision the
	// command has now): a binding number never changes once written, so
	// the edit moved every software version on it unseen.
	RuleBindingChanged = "binding-changed"
)

// ErrMultiInputUnsupported is the error of an engine step that can't run
// on a multi-input parser (Captures, which reads one text; use
// CaptureInputs).
var ErrMultiInputUnsupported = errors.New("this is a multi-input parser (format_version 2): its sample is a set of captures, not one text")

// ErrNotMultiInput is the error of ParseInputs on a single-command parser,
// and ErrMultiInputParse of Parse on a multi-input parser.
var (
	ErrNotMultiInput   = errors.New("this is a single-command parser: it parses one sample text (Parse), not a set of captures")
	ErrMultiInputParse = errors.New("this is a multi-input parser (format_version 2): it parses a set of captures, one per declared input (ParseInputs), not one text")
)

// Sample statuses (SampleResult.Status).
const (
	StatusPass = "pass"
	StatusFail = "fail"
	// StatusUnapproved: the gates passed but the sample has no approved
	// output, or (in a test run over a library) the parser's template is
	// model-made and not yet approved by a person, whatever the gates
	// said. It counts as a failure, shown apart from real ones.
	StatusUnapproved = "unapproved"
)

// ParserRef names the parser a result is about.
type ParserRef struct {
	// Path is the parser folder relative to the root of the fs.FS it was
	// loaded from: the library-relative path id in a library, "." for a
	// standalone parser.
	Path            string `json:"path"`
	Platform        string `json:"platform"`
	SoftwareVersion string `json:"software_version"`
	// Command is a single-command parser's command, and Name a
	// multi-input parser's name; each is absent for the other kind.
	Name        string `json:"name,omitempty"`
	Command     string `json:"command,omitempty"`
	CommandStem string `json:"command_stem"`
}

// MultiInput reports whether r names a multi-input parser (format version
// 2). A multi-input parser's ref always carries its Name, and a
// single-command parser's never does: the manifest refuses name on a
// single-command parser and requires it on a multi-input one.
func (r ParserRef) MultiInput() bool { return r.Name != "" }

// StepResult is the outcome of one check (gate 1, gate 2 or the compare)
// on one sample.
type StepResult struct {
	Passed   bool      `json:"passed"`
	Failures []Failure `json:"failures"`
}

// SampleResult is the outcome of the checks on one sample. Parser-level
// failures (CheckResult.Failures, ParseResult.Failures) fail every sample
// and are not repeated here.
type SampleResult struct {
	// Sample is the sample's name.
	Sample string `json:"sample"`
	// Hardware is the sample's hardware (SampleMeta.Hardware), for
	// information only; absent when it records none.
	Hardware string `json:"hardware,omitempty"`
	// Status is StatusPass, StatusFail or StatusUnapproved. A sample with
	// a failure is StatusFail whether or not it is approved.
	Status string `json:"status"`
	// Unapproved is true when the sample has no approved output.
	Unapproved bool `json:"unapproved,omitempty"`
	// Gate1 is the sample's own gate 1 failures.
	Gate1 StepResult `json:"gate1"`
	// Gate2 is absent when the parser has no schema, or its schema or
	// template failed (see the parser-level failures).
	Gate2 *StepResult `json:"gate2,omitempty"`
	// Compare is absent when there is nothing to compare: the sample is
	// unapproved (or gottp parse ran), or the parse failed.
	Compare *StepResult `json:"compare,omitempty"`
	// Classification is a failing sample's ClassRegression, ClassDrift or
	// ClassUnknown, set by a test run over a library (Classify); absent
	// for a sample that didn't fail, and outside a test run.
	Classification string `json:"classification,omitempty"`
}

// CheckResult is the outcome of Check: gate 1, gate 2 when the parser has
// a schema, and the compare with the approved output, for each sample.
type CheckResult struct {
	// Kind is KindCheck.
	Kind string `json:"kind"`
	// FormatVersion is ResultFormatVersion.
	FormatVersion int `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state when the
	// result comes from a run over a library (SetLibrary); absent for a
	// standalone parser.
	LibraryID     string    `json:"library_id,omitempty"`
	LibraryDigest string    `json:"library_digest,omitempty"`
	Parser        ParserRef `json:"parser"`
	// Passed is true when every sample passed: none failed and none is
	// unapproved, and there is at least one.
	Passed bool `json:"passed"`
	// Unapproved is true when a test run over a library
	// (library.Test) found the parser's template model-made and not yet
	// approved by a person (library.ModelMadeUnapproved). The parser and
	// every sample are then unapproved, never pass or fail: Passed is
	// false, each sample's status is StatusUnapproved, and there is no
	// failure report. The gates' details stay, as evidence for the person
	// who approves it.
	Unapproved bool `json:"unapproved,omitempty"`
	// AllowlistVersion is the template allowlist version gate 1 checked
	// against.
	AllowlistVersion int `json:"allowlist_version"`
	// Failures are the parser-level failures, which fail every sample:
	// gate 1 template failures, gate 2 schema failures, and no samples.
	Failures []Failure `json:"failures"`
	// Warnings are gate 1 warnings (allowlist breaches of a human-made or
	// human-edited template); they don't fail.
	Warnings []Failure `json:"warnings"`
	// Samples are sorted by name.
	Samples []SampleResult `json:"samples"`
	// Reports holds a failure report for each failing sample (in sample
	// order), or one with no sample when parser-level failures leave no
	// sample to report them on. An unapproved sample with no failure has
	// none.
	Reports []FailureReport `json:"reports"`
}

// ParseResult is the outcome of Parse: gate 1 and gate 2 on one sample
// file, and its output. It never compares.
type ParseResult struct {
	// Kind is KindParse.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state when the
	// result comes from a run over a library (SetLibrary); absent for a
	// standalone parser.
	LibraryID        string       `json:"library_id,omitempty"`
	LibraryDigest    string       `json:"library_digest,omitempty"`
	Parser           ParserRef    `json:"parser"`
	Passed           bool         `json:"passed"`
	AllowlistVersion int          `json:"allowlist_version"`
	Failures         []Failure    `json:"failures"`
	Warnings         []Failure    `json:"warnings"`
	Sample           SampleResult `json:"sample"`
	// Output is the parse's output; absent when the template doesn't
	// compile or the parse failed.
	Output json.RawMessage `json:"output,omitempty"`
	// Report is the failure report when a gate failed.
	Report *FailureReport `json:"report,omitempty"`
	// SourceMap is the source map of the parse that gave Output, with
	// ParseOptions.SourceMap; absent without it, and when there is no
	// output.
	SourceMap *SourceMap `json:"source_map,omitempty"`
}

// FailureReport holds enough to reproduce a failure: the sample's text,
// the template, the schema, the approved output and the output, and every
// failing rule.
type FailureReport struct {
	// Kind is KindFailureReport.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state when the
	// result comes from a run over a library (SetLibrary); absent for a
	// standalone parser.
	LibraryID     string    `json:"library_id,omitempty"`
	LibraryDigest string    `json:"library_digest,omitempty"`
	Parser        ParserRef `json:"parser"`
	// Sample is the sample's name and Input its text; both empty when
	// the report is about the parser alone. A multi-input parser's sample
	// is a set of captures: Inputs maps each input's name to its capture
	// in place of Input (and an empty capture is kept, as "").
	Sample string            `json:"sample,omitempty"`
	Input  string            `json:"input,omitempty"`
	Inputs map[string]string `json:"inputs,omitempty"`
	// Template is template.ttp, and Schema schema.yang (absent when the
	// parser has none).
	Template string `json:"template"`
	Schema   string `json:"schema,omitempty"`
	// AllowlistVersion is the template allowlist version gate 1 checked
	// against.
	AllowlistVersion int `json:"allowlist_version"`
	// Generator and HumanEdited are the parser's provenance, which decide
	// StrictAllowlist: whether an allowlist breach failed (a generated
	// template nobody edited) or only warned. A re-run needs them to
	// reach the same verdict.
	Generator       string `json:"generator"`
	HumanEdited     bool   `json:"human_edited,omitempty"`
	StrictAllowlist bool   `json:"strict_allowlist"`
	// ExpectEmpty is true when the sample was marked as expecting output
	// with no record (the manifest's expect_empty, or
	// ParseOptions.ExpectEmpty).
	ExpectEmpty bool `json:"expect_empty,omitempty"`
	// ExpectEmptyInputs is a multi-input parser's sample's expect_empty:
	// the inputs whose capture was marked as expecting output with no
	// record (the manifest's list, or ParseOptions.ExpectEmptyInputs).
	ExpectEmptyInputs []string `json:"expect_empty_inputs,omitempty"`
	// ContextSamples are the parser's other samples whose lines a
	// template-level gate 1 rule needs to judge the template as this run
	// did: for each exclude() text the sample's own ignored lines don't
	// hold, one sample whose do. Re-run the report with them in the
	// parser.
	ContextSamples []ContextSample `json:"context_samples,omitempty"`
	// ApprovedOutput is the sample's approved output (absent when it is
	// unapproved, or isn't JSON), and Output the parse's output (absent
	// when the parse failed).
	ApprovedOutput json.RawMessage `json:"approved_output,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	// Failures lists every failing rule: the parser-level failures, then
	// the sample's gate 1, gate 2 and compare failures.
	Failures []Failure `json:"failures"`
	// Fingerprint combines the fingerprints of Failures: "fp1:" and 32
	// hex digits of a SHA-256 over their sorted, de-duplicated
	// fingerprints, so the same set of problems gets the same key in any
	// order. Empty when there are no failures.
	Fingerprint string `json:"fingerprint,omitempty"`
	// TemplateDigest is "sha256:" and the SHA-256 of template.ttp's
	// bytes, to count a problem's occurrences across template revisions.
	// It is part of no fingerprint.
	TemplateDigest string `json:"template_digest"`
	// Classification is ClassRegression, ClassDrift or ClassUnknown, as
	// the sample's result says, set by a test run over a library
	// (Classify); unknown for a report with no sample. Absent outside a
	// test run.
	Classification string `json:"classification,omitempty"`
	// TemplateExcerpt and SchemaExcerpt are set only on the report of a
	// reduced sample (guard.Reduce): the template's lines around the
	// reproduced failure's template line, and for a gate 2 failure the
	// schema's lines around the failing node (SchemaNodeLine), each when
	// it can be found. See ExcerptContext.
	TemplateExcerpt *Excerpt `json:"template_excerpt,omitempty"`
	SchemaExcerpt   *Excerpt `json:"schema_excerpt,omitempty"`
}

// SetLibrary records the library a check ran over, in the result and in
// each of its failure reports, so every one says which library state was
// tested: its id and its library digest.
func (r *CheckResult) SetLibrary(id, digest string) {
	r.LibraryID, r.LibraryDigest = id, digest
	for i := range r.Reports {
		r.Reports[i].LibraryID, r.Reports[i].LibraryDigest = id, digest
	}
}

// SetLibrary records the library a parse ran over, in the result and in
// its failure report.
func (r *ParseResult) SetLibrary(id, digest string) {
	r.LibraryID, r.LibraryDigest = id, digest
	if r.Report != nil {
		r.Report.LibraryID, r.Report.LibraryDigest = id, digest
	}
}

// ContextSample is a sample a failure report carries for its
// template-level rules: its text in Input, or a multi-input parser's
// sample's captures in Inputs (Input is then "").
type ContextSample struct {
	Name   string            `json:"name"`
	Input  string            `json:"input"`
	Inputs map[string]string `json:"inputs,omitempty"`
}

// ParseOptions are Parse's and ParseInputs' options.
type ParseOptions struct {
	// ExpectEmpty says the sample legitimately has nothing to record, as
	// the manifest's expect_empty says of a library sample: gate 2 then
	// wants output with no record. Without it, output with no record
	// fails gate 2. Parse only.
	ExpectEmpty bool
	// ExpectEmptyInputs lists the inputs whose capture legitimately has
	// nothing to record, as a multi-input parser's manifest lists them
	// under a sample's expect_empty: gate 2 wants no record from them,
	// and a record from every other input. ParseInputs only.
	ExpectEmptyInputs []string
	// SourceMap adds the source map of the parse that gives the output
	// to the result (ParseResult.SourceMap).
	SourceMap bool
}

func (p *Parser) ref() ParserRef { return p.Ref() }

// Ref names p in a result.
func (p *Parser) Ref() ParserRef {
	m := p.Manifest
	return ParserRef{Path: p.Dir, Platform: m.Platform, SoftwareVersion: m.SoftwareVersion, Name: m.Name, Command: m.Command, CommandStem: m.CommandStem}
}

// Check checks every sample of p: gate 1, gate 2 when p has a schema, and
// the exact compare of the output with the approved output (Compare). A
// sample with no approved output is StatusUnapproved, and fails the check.
// Every failing sample gets a failure report. Check never writes.
//
// It returns an error only when the checks can't run (see Gate1).
func (p *Parser) Check() (*CheckResult, error) {
	g1, g, err := p.gate1()
	if err != nil {
		return nil, err
	}
	r := p.prepare()
	res := &CheckResult{
		Kind: KindCheck, FormatVersion: ResultFormatVersion, Parser: p.ref(),
		AllowlistVersion: g1.AllowlistVersion, Warnings: g1.Warnings,
		Samples: []SampleResult{}, Reports: []FailureReport{},
	}
	bySample := map[string][]Failure{}
	for _, f := range g1.Failures {
		if f.Sample == "" {
			res.Failures = append(res.Failures, f)
		} else {
			bySample[f.Sample] = append(bySample[f.Sample], f)
		}
	}
	res.Failures = append(res.Failures, r.parserFailures()...)
	if len(p.Samples) == 0 {
		res.Failures = append(res.Failures, Failure{Rule: RuleNoSamples, Message: "the parser has no samples, so nothing shows it works: add a sample and approve its output"})
	}
	if res.Failures == nil {
		res.Failures = []Failure{}
	}
	sortFailures(res.Failures)
	r.stamp(res.Failures)

	for _, s := range p.Samples {
		sr, run := r.sample(s, bySample[s.Name], true, len(res.Failures) > 0)
		res.Samples = append(res.Samples, sr)
		if sr.Status == StatusFail {
			res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, &s, sr, run, p.contextSamples(g, s.Name)))
		}
	}
	if len(p.Samples) == 0 && len(res.Failures) > 0 {
		res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, nil, SampleResult{}, nil, nil))
	}
	res.Passed = len(res.Failures) == 0
	for _, sr := range res.Samples {
		res.Passed = res.Passed && sr.Status == StatusPass
	}
	return res, nil
}

// Parse runs gate 1 and gate 2 (when p has a schema) on text, as a sample
// named name that need not be one of p's, and returns the output. It never
// compares and never writes. A gate failure comes with a failure report.
//
// Gate 1's template-level rules (the exclude exception, which looks for
// the excluded text in lines the samples ignore) are judged over p's own
// samples and text together, as Check judges them; only text's own sample
// failures are kept, so another sample's failures never fail it. The
// sample has no manifest entry, so opts says whether it expects output
// with no record; nil means it doesn't.
//
// It returns an error when name is empty, when p is a multi-input parser
// (ErrMultiInputParse: use ParseInputs), or when the gates can't run (see
// Gate1).
func (p *Parser) Parse(name string, text []byte, opts *ParseOptions) (*ParseResult, error) {
	if name == "" {
		return nil, errors.New("the sample needs a name")
	}
	if p.Manifest.MultiInput() {
		return nil, ErrMultiInputParse
	}
	if opts == nil {
		opts = &ParseOptions{}
	}
	if len(opts.ExpectEmptyInputs) > 0 {
		return nil, errors.New("expect-empty inputs are for a multi-input parser's set of captures: a single-command parser's sample is marked with ExpectEmpty")
	}
	return p.parse(Sample{Name: name, Path: name, Text: text, Meta: SampleMeta{ExpectEmpty: ExpectEmpty{All: opts.ExpectEmpty}}}, opts.SourceMap)
}

// ParseInputs is Parse for a multi-input parser: it runs gate 1 and gate 2
// on a set of captures from one device, inputs mapping each declared
// input's name to its capture (one for every declared input, and no
// other; an empty capture is a command that printed nothing), as a sample
// named name. Gate 1's rules run on each capture's own lines, and the
// output is one document for the set. opts.ExpectEmptyInputs lists the
// inputs whose capture legitimately has nothing to record.
//
// It returns an error when name is empty, when p is a single-command
// parser (ErrNotMultiInput: use Parse), when the set doesn't hold exactly
// the declared inputs, when opts names an input that isn't declared, or
// when the gates can't run (see Gate1).
func (p *Parser) ParseInputs(name string, inputs map[string][]byte, opts *ParseOptions) (*ParseResult, error) {
	if name == "" {
		return nil, errors.New("the sample needs a name")
	}
	m := p.Manifest
	if !m.MultiInput() {
		return nil, ErrNotMultiInput
	}
	if opts == nil {
		opts = &ParseOptions{}
	}
	if opts.ExpectEmpty {
		return nil, errors.New("a multi-input parser's sample is marked expect-empty by input (ExpectEmptyInputs), not as a whole")
	}
	names := m.InputNames()
	var missing, extra []string
	for _, n := range names {
		if _, ok := inputs[n]; !ok {
			missing = append(missing, n)
		}
	}
	for n := range inputs {
		if m.Inputs[n] == "" {
			extra = append(extra, n)
		}
	}
	sort.Strings(extra)
	switch {
	case len(missing) > 0:
		return nil, fmt.Errorf("the set has no capture of input %s: give one capture per declared input (%s); a command that printed nothing is an empty capture", quoteAll(missing), quoteAll(names))
	case len(extra) > 0:
		return nil, fmt.Errorf("input %s isn't declared: give one capture per declared input (%s), and no other", quoteAll(extra), quoteAll(names))
	}
	var empty []string
	for _, n := range opts.ExpectEmptyInputs {
		if m.Inputs[n] == "" {
			return nil, fmt.Errorf("expect-empty input %q isn't declared (declared: %s)", n, quoteAll(names))
		}
		if !containsString(empty, n) {
			empty = append(empty, n)
		}
	}
	sort.Strings(empty)
	s := Sample{Name: name, Path: name, Meta: SampleMeta{ExpectEmpty: ExpectEmpty{Inputs: empty}}}
	for _, n := range names {
		s.Inputs = append(s.Inputs, SampleInput{Input: n, Path: name + "/" + n + ".txt", Text: inputs[n]})
	}
	return p.parse(s, opts.SourceMap)
}

// parse is Parse and ParseInputs on the ad-hoc sample s; with sourceMap
// the result carries the output's source map.
func (p *Parser) parse(s Sample, sourceMap bool) (*ParseResult, error) {
	name := s.Name
	// Gate 1 sees the sample under a name no sample can have (manifest
	// names start with a lowercase letter or digit), so it can't be
	// confused with one of p's samples.
	q := *p
	inner := s
	inner.Name = parseSampleName
	q.Samples = append(append([]Sample{}, p.Samples...), inner)
	g1, g, err := q.gate1()
	if err != nil {
		return nil, err
	}
	r := p.prepare()
	res := &ParseResult{
		Kind: KindParse, FormatVersion: ResultFormatVersion, Parser: p.ref(),
		AllowlistVersion: g1.AllowlistVersion, Warnings: g1.Warnings,
	}
	var own []Failure
	for _, f := range g1.Failures {
		switch f.Sample {
		case "":
			res.Failures = append(res.Failures, f)
		case parseSampleName:
			f.Sample = name
			own = append(own, f)
		}
	}
	res.Failures = append(res.Failures, r.parserFailures()...)
	if res.Failures == nil {
		res.Failures = []Failure{}
	}
	sortFailures(res.Failures)
	sr, run := r.sample(s, own, false, len(res.Failures) > 0)
	res.Sample = sr
	if run != nil {
		res.Output = run.output
		if sourceMap && run.output != nil {
			res.SourceMap = publishSourceMap(run.sourceMap, &s)
		}
	}
	res.Passed = sr.Status == StatusPass
	if !res.Passed {
		rep := r.report(g1.AllowlistVersion, res.Failures, &s, sr, run, q.contextSamples(g, parseSampleName))
		res.Report = &rep
	}
	return res, nil
}

// parseSampleName is the name Parse gives its sample in gate 1.
const parseSampleName = "<parse>"

// contextSamples are the samples a report on sample needs for its
// template-level rules (gate1.context).
func (p *Parser) contextSamples(g *gate1, sample string) []ContextSample {
	var out []ContextSample
	for _, name := range g.context(sample) {
		for _, s := range p.Samples {
			if s.Name == name {
				out = append(out, ContextSample{Name: s.Name, Input: string(s.Text), Inputs: s.inputTexts()})
			}
		}
	}
	return out
}

// parserFailures are the failures of the template and schema alone that
// gate 1 doesn't report: gate 2's schema failures, and a yang= binding
// with no schema.
func (r *engineRun) parserFailures() []Failure {
	var out []Failure
	out = append(out, r.schemaFailures...)
	if r.unboundSchema != nil {
		out = append(out, *r.unboundSchema)
	}
	r.stamp(out)
	return out
}

// sample runs gate 2 and, with compare set, the compare on s. gate1 are
// its own gate 1 failures; parserFailed says parser-level failures fail
// it.
func (r *engineRun) sample(s Sample, gate1 []Failure, compare, parserFailed bool) (SampleResult, *sampleRun) {
	sr := SampleResult{Sample: s.Name, Hardware: s.Meta.Hardware, Gate1: step(gate1), Unapproved: compare && s.Expected == nil}
	var run *sampleRun
	if r.ct != nil {
		run = r.run(s)
		if r.mods != nil && len(r.schemaFailures) == 0 {
			var g2 []Failure
			if run.parseFailure != nil && !hasRule(gate1, RuleParse) {
				g2 = append(g2, *run.parseFailure)
			}
			g2 = append(g2, run.gate2...)
			st := step(g2)
			sr.Gate2 = &st
		} else if run.parseFailure != nil && !hasRule(gate1, RuleParse) {
			// No gate 2 to report it: the parse that gives the output
			// failed where gate 1's didn't.
			sr.Gate1 = step(append(append([]Failure{}, gate1...), *run.parseFailure))
		}
		if compare && s.Expected != nil && run.output != nil {
			fs := compareFailures(s, run.output)
			if f := r.p.bindingChanged(s); f != nil {
				fs = append(fs, *f)
			}
			st := step(fs)
			sr.Compare = &st
		}
	}
	r.stamp(sr.Gate1.Failures)
	if sr.Gate2 != nil {
		r.stamp(sr.Gate2.Failures)
	}
	if sr.Compare != nil {
		r.stamp(sr.Compare.Failures)
	}
	failed := parserFailed || !sr.Gate1.Passed || (sr.Gate2 != nil && !sr.Gate2.Passed) || (sr.Compare != nil && !sr.Compare.Passed)
	switch {
	case failed:
		sr.Status = StatusFail
	case sr.Unapproved:
		sr.Status = StatusUnapproved
	default:
		sr.Status = StatusPass
	}
	return sr, run
}

func hasRule(fs []Failure, rule string) bool {
	for _, f := range fs {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func step(fs []Failure) StepResult {
	if fs == nil {
		fs = []Failure{}
	}
	sortFailures(fs)
	return StepResult{Passed: len(fs) == 0, Failures: fs}
}

func compareFailures(s Sample, output []byte) []Failure {
	ds, err := Compare(s.Expected, output)
	if err != nil {
		return []Failure{{Rule: RuleApprovedOutput, Message: fmt.Sprintf("%s can't be compared: %v", s.ExpectedPath, err), Sample: s.Name}}
	}
	if len(ds) == 0 {
		return nil
	}
	return []Failure{{Rule: RuleOutputMismatch, Message: fmt.Sprintf("the output differs from the approved output %s in %d %s", s.ExpectedPath, len(ds), plural(len(ds), "place", "places")), Sample: s.Name, Differences: ds}}
}

// report builds the failure report of sample s (nil for the parser alone).
func (r *engineRun) report(allowlist int, parserFailures []Failure, s *Sample, sr SampleResult, run *sampleRun, context []ContextSample) FailureReport {
	prov := r.p.Manifest.Provenance
	rep := FailureReport{
		Kind: KindFailureReport, FormatVersion: ResultFormatVersion, Parser: r.p.ref(),
		Template: string(r.p.Template), Schema: string(r.p.Schema), AllowlistVersion: allowlist,
		Generator: prov.Generator, HumanEdited: prov.HumanEdited, StrictAllowlist: prov.StrictAllowlist(),
		ContextSamples: context,
	}
	rep.Failures = append([]Failure{}, parserFailures...)
	if s != nil {
		rep.Sample, rep.Input, rep.ExpectEmpty = s.Name, string(s.Text), s.Meta.ExpectEmpty.All
		rep.Inputs = s.inputTexts()
		if len(s.Meta.ExpectEmpty.Inputs) > 0 {
			rep.ExpectEmptyInputs = append([]string{}, s.Meta.ExpectEmpty.Inputs...)
		}
		if s.Expected != nil && json.Valid(s.Expected) {
			rep.ApprovedOutput = append(json.RawMessage(nil), s.Expected...)
		}
		if run != nil {
			rep.Output = run.output
		}
		rep.Failures = append(rep.Failures, sr.Gate1.Failures...)
		if sr.Gate2 != nil {
			rep.Failures = append(rep.Failures, sr.Gate2.Failures...)
		}
		if sr.Compare != nil {
			rep.Failures = append(rep.Failures, sr.Compare.Failures...)
		}
	}
	r.stamp(rep.Failures)
	rep.Fingerprint = combinedFingerprint(rep.Failures)
	rep.TemplateDigest = templateDigest(r.p.Template)
	return rep
}

// inputTexts maps each of a multi-input parser's sample's inputs to its
// capture's text; nil for a single-command parser's sample.
func (s *Sample) inputTexts() map[string]string {
	if s.Inputs == nil {
		return nil
	}
	out := make(map[string]string, len(s.Inputs))
	for _, in := range s.Inputs {
		out[in.Input] = string(in.Text)
	}
	return out
}
