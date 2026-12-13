package parser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// KindApprove is the kind of an ApproveResult document in the result
// format.
const KindApprove = "approve"

// Change statuses (Change.Status): how a file Approve returns differs from
// the one in the parser folder.
const (
	// ChangeNew: there is no such file yet (a sample with no approved
	// output).
	ChangeNew = "new"
	// ChangeChanged: the file exists, and its bytes differ.
	ChangeChanged = "changed"
	// ChangeUnchanged: the file exists with exactly these bytes, so it
	// isn't written.
	ChangeUnchanged = "unchanged"
)

// ApproveOptions are Approve's options.
type ApproveOptions struct {
	// Sample names the one sample to approve; empty approves every
	// sample of the parser.
	Sample string
	// GottpVersion is the version of the gottp approving, stamped as
	// provenance.gottp_version. Required.
	GottpVersion string
	// Accepted is when the person approved, stamped as
	// provenance.accepted (AcceptedTime). Required.
	Accepted time.Time
}

// ApproveResult is the outcome of Approve: the gates' verdict on the
// samples being approved and, when they passed, the diff against the
// current approved outputs and the files to write.
type ApproveResult struct {
	// Kind is KindApprove.
	Kind string `json:"kind"`
	// FormatVersion is ResultFormatVersion.
	FormatVersion int `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state when the
	// approval ran over a library; absent for a standalone parser.
	LibraryID     string    `json:"library_id,omitempty"`
	LibraryDigest string    `json:"library_digest,omitempty"`
	Parser        ParserRef `json:"parser"`
	// Sample is ApproveOptions.Sample; absent when every sample is
	// approved.
	Sample string `json:"sample,omitempty"`
	// GottpVersion and Accepted are the stamp written into provenance:
	// GottpVersion as provenance.gottp_version, unless StampKept says why
	// the parser keeps its old one, and Accepted as provenance.accepted.
	GottpVersion string `json:"gottp_version"`
	Accepted     string `json:"accepted"`
	// StampKept is set when one sample is approved and another sample of
	// the parser doesn't pass its full test (gates and compare, or has no
	// approved output): provenance.gottp_version keeps its old value, and
	// StampKept says why. Approving one sample never stamps a parser that
	// stamp would refuse to stamp.
	StampKept string `json:"stamp_kept,omitempty"`
	// Passed is true when the gates passed: no parser-level failure, and
	// every sample being approved passed gate 1 and gate 2. When false,
	// Changes and Files are empty.
	Passed bool `json:"passed"`
	// AllowlistVersion is the template allowlist version gate 1 checked
	// against.
	AllowlistVersion int `json:"allowlist_version"`
	// Failures are the parser-level failures, and Warnings gate 1's
	// warnings, as in CheckResult.
	Failures []Failure `json:"failures"`
	Warnings []Failure `json:"warnings"`
	// Samples are the gates' results on the samples being approved,
	// sorted by name. There is no compare: the output is what's being
	// approved.
	Samples []SampleResult `json:"samples"`
	// Reports holds a failure report for each failing sample, or one with
	// no sample when parser-level failures leave no sample to report
	// them on.
	Reports []FailureReport `json:"reports"`
	// Changes are, when the gates passed, each sample's approved output
	// (sorted by sample), then the manifest: what each file holds now and
	// what Approve would write.
	Changes []Change `json:"changes"`
	// CaptureWarnings warn, for a model-made template (provenance
	// generator heuristic, model or hybrid), about each captured variable
	// whose values look like ones the sample guard flags (a host name, an
	// address, a MAC, ...) but that has neither a name the guard's field
	// layer recognises nor a sensitive: tag: the guard and the anonymizer
	// would miss its values. Each names the variable and the kind, never a
	// value. They never block. Set by library.Approve (guard.CaptureWarnings)
	// when the gates passed; absent otherwise.
	CaptureWarnings []CaptureWarning `json:"capture_warnings,omitempty"`
	// Refused is set by gottp approve --strict when the gates passed with
	// a warning and so nothing was approved; absent otherwise. Approve
	// never sets it.
	Refused bool `json:"refused,omitempty"`
	// Files are the files to write: every change that isn't
	// ChangeUnchanged, approved outputs first, then the manifest. Empty
	// when the gates failed, or when the approved outputs and the stamp's
	// gottp version are already current.
	Files []File `json:"-"`
}

// CaptureWarning is one of ApproveResult.CaptureWarnings: a captured
// variable, by its path, and the kind of value it captures. It carries no
// value.
type CaptureWarning struct {
	Variable string `json:"variable"`
	Kind     string `json:"kind"`
}

// Change is one file Approve or stamp would write, against the file in the
// parser folder now.
type Change struct {
	// Path is the file's path (relative to the fs.FS root).
	Path string `json:"path"`
	// Sample is the sample whose approved output this is; absent for the
	// manifest.
	Sample string `json:"sample,omitempty"`
	// Status is ChangeNew, ChangeChanged or ChangeUnchanged.
	Status string `json:"status"`
	// Differences are, for a changed approved output, the differences
	// from the current approved output to the new one (Compare). Empty
	// when only the formatting changed, and when the current approved
	// output isn't JSON.
	Differences []Difference `json:"differences,omitempty"`
	// Previous is the file's current text; absent for ChangeNew.
	Previous string `json:"previous,omitempty"`
	// Data is the file's new text.
	Data string `json:"data"`
}

// ErrNoSuchSample is returned by Approve for an ApproveOptions.Sample the
// parser has no sample of.
var ErrNoSuchSample = errors.New("no such sample")

// SetLibrary records the library an approval ran over.
func (r *ApproveResult) SetLibrary(id, digest string) {
	r.LibraryID, r.LibraryDigest = id, digest
	for i := range r.Reports {
		r.Reports[i].LibraryID, r.Reports[i].LibraryDigest = id, digest
	}
}

// Approve is a person step: it must never be offered over MCP, to an LLM,
// or to anything else that isn't a person deciding (see library.PersonSteps).
//
// Approve runs gate 1 and gate 2 (when p has a schema) on the samples being
// approved: one sample, or every sample of p. If they pass, it returns the
// approved output of each sample, expected/<name>.json, and the manifest
// stamped with the gottp version and the accepted time (StampManifest),
// each with its diff against the file there now (or "new"). If they fail,
// it returns the failures and no file. It never compares the output with
// the approved output, since the output is what's being approved, and it
// never writes: the caller writes the files.
//
// An approved output is the parse's output as Python TTP's json formatter
// writes it (json.dumps with sort_keys=True and indent=4): keys sorted,
// four-space indentation, a whole float kept as 3.0, characters past
// U+007E as \u escapes and nothing HTML-escaped, then a newline. It is the
// same JSON the compare reads, so a test run straight after passes.
//
// Approving one sample (opts.Sample) writes its approved output and
// provenance.accepted, but sets provenance.gottp_version only when every
// other sample of p passes its full test (gates and compare); otherwise
// the old stamp stays and StampKept says why.
//
// Each approved sample's manifest entry records, in approved_with, the
// template's and schema's digests and opts.GottpVersion (RecordApprovals):
// what made its approved output, for the test runner's classification
// (Classify). It is set even when the stamp's gottp version is kept.
//
// Files lists only what changes: an approved output with exactly the bytes
// it would get isn't written, and when no approved output changes, every
// approved sample's approved_with is already current, and the stamp's
// gottp version is already opts.GottpVersion (or is kept), there is
// nothing to write.
//
// It returns an error when the options are incomplete, when opts.Sample
// isn't one of p's samples (ErrNoSuchSample), or when the gates can't run
// (see Gate1).
func (p *Parser) Approve(opts *ApproveOptions) (*ApproveResult, error) {
	if opts == nil || opts.GottpVersion == "" {
		return nil, errors.New("approve needs the gottp version to stamp")
	}
	if opts.Accepted.IsZero() {
		return nil, errors.New("approve needs the accepted time to stamp")
	}
	samples := p.Samples
	if opts.Sample != "" {
		samples = nil
		for _, s := range p.Samples {
			if s.Name == opts.Sample {
				samples = []Sample{s}
			}
		}
		if samples == nil {
			return nil, fmt.Errorf("%w %q in %s", ErrNoSuchSample, opts.Sample, p.Dir)
		}
	}
	g1, g, err := p.gate1()
	if err != nil {
		return nil, err
	}
	r := p.prepare()
	res := &ApproveResult{
		Kind: KindApprove, FormatVersion: ResultFormatVersion, Parser: p.ref(),
		Sample: opts.Sample, GottpVersion: opts.GottpVersion, Accepted: AcceptedTime(opts.Accepted),
		AllowlistVersion: g1.AllowlistVersion, Warnings: g1.Warnings,
		Samples: []SampleResult{}, Reports: []FailureReport{}, Changes: []Change{},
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
		res.Failures = append(res.Failures, Failure{Rule: RuleNoSamples, Message: "the parser has no samples, so there is no output to approve: add a sample first"})
	}
	if res.Failures == nil {
		res.Failures = []Failure{}
	}
	sortFailures(res.Failures)
	r.stamp(res.Failures)

	outputs := map[string][]byte{}
	for _, s := range samples {
		sr, run := r.sample(s, bySample[s.Name], false, len(res.Failures) > 0)
		res.Samples = append(res.Samples, sr)
		if sr.Status != StatusPass {
			res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, &s, sr, run, p.contextSamples(g, s.Name)))
			continue
		}
		outputs[s.Name] = run.output
	}
	if len(samples) == 0 && len(res.Failures) > 0 {
		res.Reports = append(res.Reports, r.report(g1.AllowlistVersion, res.Failures, nil, SampleResult{}, nil, nil))
	}
	res.Passed = len(res.Failures) == 0 && len(outputs) == len(samples)
	if !res.Passed {
		return res, nil
	}

	changed := false
	for _, s := range samples {
		data, err := ApprovedOutput(outputs[s.Name])
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", s.Name, err)
		}
		c := Change{Path: p.join(ExpectedDir + "/" + s.Name + ".json"), Sample: s.Name, Data: string(data)}
		switch {
		case s.Expected == nil:
			c.Status = ChangeNew
		case bytes.Equal(s.Expected, data):
			c.Status = ChangeUnchanged
		default:
			c.Status = ChangeChanged
			c.Previous = string(s.Expected)
			if ds, err := Compare(s.Expected, data); err == nil {
				c.Differences = ds
			}
		}
		if c.Status != ChangeUnchanged {
			changed = true
			res.Files = append(res.Files, File{Path: c.Path, Data: data})
		}
		res.Changes = append(res.Changes, c)
	}
	stampVersion := opts.GottpVersion
	if opts.Sample != "" && p.Manifest.Provenance.GottpVersion != opts.GottpVersion {
		if why := r.othersFailing(p, opts.Sample, bySample); why != "" {
			stampVersion = ""
			old := "unstamped"
			if v := p.Manifest.Provenance.GottpVersion; v != "" {
				old = "stamped by gottp " + v
			}
			res.StampKept = fmt.Sprintf("the parser stays %s, because not every other sample passes its test: %s", old, why)
		}
	}
	// Each approved sample records the template, schema and engine that
	// made its approved output, for the test runner's classification.
	records := map[string]SampleRecord{}
	now := recordOf(p, opts.GottpVersion)
	for _, s := range samples {
		if s.Meta.ApprovedWith == nil || *s.Meta.ApprovedWith != *now {
			records[s.Name] = *now
		}
	}
	if !changed && len(records) == 0 && (stampVersion == "" || p.Manifest.Provenance.GottpVersion == stampVersion) {
		return res, nil
	}
	m, err := StampManifest(p.ManifestData, stampVersion, res.Accepted)
	if err != nil {
		return nil, err
	}
	if len(records) > 0 {
		if m, err = RecordApprovals(m, records); err != nil {
			return nil, err
		}
	}
	res.Changes = append(res.Changes, Change{Path: p.join(ManifestFile), Status: ChangeChanged, Previous: string(p.ManifestData), Data: string(m)})
	res.Files = append(res.Files, File{Path: p.join(ManifestFile), Data: m})
	return res, nil
}

// othersFailing runs the full test (gates and compare) on every sample of p
// but the one named sample, and says which don't pass; empty when they
// all do.
func (r *engineRun) othersFailing(p *Parser, sample string, gate1 map[string][]Failure) string {
	var why []string
	for _, s := range p.Samples {
		if s.Name == sample {
			continue
		}
		sr, _ := r.sample(s, gate1[s.Name], true, false)
		switch sr.Status {
		case StatusFail:
			why = append(why, s.Name+" fails")
		case StatusUnapproved:
			why = append(why, s.Name+" has no approved output")
		}
	}
	return strings.Join(why, ", ")
}

// ApprovedOutput returns a parse's output (JSON, as Check's compare reads
// it) as an approved output file: indented with four spaces, as Python
// TTP's json formatter writes it, keeping every key, string escape and
// number exactly as output wrote it, then a newline. The output gate 2 and
// the compare read is already sorted and written by Python's rules, so the
// result is what json.dumps(data, sort_keys=True, indent=4) writes.
func ApprovedOutput(output []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := json.Indent(&b, output, "", "    "); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// join returns the fs.FS path of a parser-relative path.
func (p *Parser) join(rel string) string {
	if p.Dir == "." || p.Dir == "" {
		return rel
	}
	return p.Dir + "/" + rel
}
