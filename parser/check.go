package parser

import (
	"encoding/json"
	"fmt"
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
)

// Sample statuses (SampleResult.Status).
const (
	StatusPass = "pass"
	StatusFail = "fail"
	// StatusUnapproved: the gates passed but the sample has no approved
	// output. It counts as a failure, shown apart from real ones.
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
	Command         string `json:"command"`
	CommandStem     string `json:"command_stem"`
}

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
}

// CheckResult is the outcome of Check: gate 1, gate 2 when the parser has
// a schema, and the compare with the approved output, for each sample.
type CheckResult struct {
	// Kind is KindCheck.
	Kind string `json:"kind"`
	// FormatVersion is ResultFormatVersion.
	FormatVersion int       `json:"format_version"`
	Parser        ParserRef `json:"parser"`
	// Passed is true when every sample passed: none failed and none is
	// unapproved, and there is at least one.
	Passed bool `json:"passed"`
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
	Kind             string       `json:"kind"`
	FormatVersion    int          `json:"format_version"`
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
}

// FailureReport holds enough to reproduce a failure: the sample's text,
// the template, the schema, the approved output and the output, and every
// failing rule.
type FailureReport struct {
	// Kind is KindFailureReport.
	Kind          string    `json:"kind"`
	FormatVersion int       `json:"format_version"`
	Parser        ParserRef `json:"parser"`
	// Sample is the sample's name and Input its text; both empty when
	// the report is about the parser alone.
	Sample string `json:"sample,omitempty"`
	Input  string `json:"input,omitempty"`
	// Template is template.ttp, and Schema schema.yang (absent when the
	// parser has none).
	Template string `json:"template"`
	Schema   string `json:"schema,omitempty"`
	// AllowlistVersion is the template allowlist version gate 1 checked
	// against.
	AllowlistVersion int `json:"allowlist_version"`
	// ApprovedOutput is the sample's approved output (absent when it is
	// unapproved, or isn't JSON), and Output the parse's output (absent
	// when the parse failed).
	ApprovedOutput json.RawMessage `json:"approved_output,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	// Failures lists every failing rule: the parser-level failures, then
	// the sample's gate 1, gate 2 and compare failures.
	Failures []Failure `json:"failures"`
}

func (p *Parser) ref() ParserRef {
	m := p.Manifest
	return ParserRef{Path: p.Dir, Platform: m.Platform, SoftwareVersion: m.SoftwareVersion, Command: m.Command, CommandStem: m.CommandStem}
}

// Check checks every sample of p: gate 1, gate 2 when p has a schema, and
// the exact compare of the output with the approved output (Compare). A
// sample with no approved output is StatusUnapproved, and fails the check.
// Every failing sample gets a failure report. Check never writes.
//
// It returns an error only when the checks can't run (see Gate1).
func (p *Parser) Check() (*CheckResult, error) {
	g1, err := p.Gate1()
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

	for _, s := range p.Samples {
		sr, run := r.sample(s, bySample[s.Name], true, len(res.Failures) > 0)
		res.Samples = append(res.Samples, sr)
		if sr.Status == StatusFail {
			res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, &s, sr, run))
		}
	}
	if len(p.Samples) == 0 && len(res.Failures) > 0 {
		res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, nil, SampleResult{}, nil))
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
// It returns an error only when the gates can't run (see Gate1).
func (p *Parser) Parse(name string, text []byte) (*ParseResult, error) {
	q := *p
	s := Sample{Name: name, Path: name, Text: text}
	q.Samples = []Sample{s}
	g1, err := q.Gate1()
	if err != nil {
		return nil, err
	}
	r := q.prepare()
	res := &ParseResult{
		Kind: KindParse, FormatVersion: ResultFormatVersion, Parser: q.ref(),
		AllowlistVersion: g1.AllowlistVersion, Warnings: g1.Warnings,
	}
	var own []Failure
	for _, f := range g1.Failures {
		if f.Sample == "" {
			res.Failures = append(res.Failures, f)
		} else {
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
	}
	res.Passed = sr.Status == StatusPass
	if !res.Passed {
		rep := r.report(g1.AllowlistVersion, res.Failures, &s, sr, run)
		res.Report = &rep
	}
	return res, nil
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
	return out
}

// sample runs gate 2 and, with compare set, the compare on s. gate1 are
// its own gate 1 failures; parserFailed says parser-level failures fail
// it.
func (r *engineRun) sample(s Sample, gate1 []Failure, compare, parserFailed bool) (SampleResult, *sampleRun) {
	sr := SampleResult{Sample: s.Name, Gate1: step(gate1), Unapproved: compare && s.Expected == nil}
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
			st := step(compareFailures(s, run.output))
			sr.Compare = &st
		}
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
func (r *engineRun) report(allowlist int, parserFailures []Failure, s *Sample, sr SampleResult, run *sampleRun) FailureReport {
	rep := FailureReport{
		Kind: KindFailureReport, FormatVersion: ResultFormatVersion, Parser: r.p.ref(),
		Template: string(r.p.Template), Schema: string(r.p.Schema), AllowlistVersion: allowlist,
	}
	rep.Failures = append([]Failure{}, parserFailures...)
	if s != nil {
		rep.Sample, rep.Input = s.Name, string(s.Text)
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
	return rep
}
