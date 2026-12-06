package guard

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/parser"
)

// KindAnonymize is the kind of an AnonymizeResult document in the result
// format.
const KindAnonymize = "anonymize"

// The checks an anonymization can fail (AnonymizeFailure.Check).
const (
	// CheckSelection: the selection names no sample.
	CheckSelection = "selection"
	// CheckAlreadyAnonymized: a path named explicitly selects only samples
	// that are already anonymized; the anonymizer never anonymizes a
	// sample twice. (Already-anonymized samples selected otherwise are
	// skipped: AnonymizeResult.Skipped.)
	CheckAlreadyAnonymized = "already-anonymized"
	// CheckLoad: a selected sample's parser doesn't load.
	CheckLoad = "load"
	// CheckScan: the guard can't scan what is to be anonymized (a broken
	// guard.yaml, a file that isn't text, a template that can't parse a
	// sample).
	CheckScan = "scan"
	// CheckSharedEvidence: a selected sample's version evidence is also
	// another sample's, which isn't being anonymized.
	CheckSharedEvidence = "shared-evidence"
	// CheckBaseline: a selected sample doesn't pass its gates now, or
	// doesn't parse to its approved output, so nothing can prove the
	// anonymized one still does.
	CheckBaseline = "baseline"
	// CheckCollision: two different real values would get one fake. (Two
	// notations of one address are one value, and a fake equal to another
	// real value is allowed: that value is replaced too.)
	CheckCollision = "collision"
	// CheckUnchanged: a value's fake would be the value itself.
	CheckUnchanged = "unchanged"
	// CheckLeftover: a real value would still stand in a rewritten file
	// outside the replaced spans.
	CheckLeftover = "leftover"
	// CheckParse: the self-check's first step: the anonymized sample
	// doesn't pass its gates, or doesn't parse to the approved output (or,
	// unapproved, the output) with every replaced value substituted.
	CheckParse = "parse"
	// CheckRescan: the self-check's second step: the guard still flags
	// something in the anonymized files that no acceptance covers.
	CheckRescan = "rescan"
)

// AnonymizeOptions are Anonymize's options.
type AnonymizeOptions struct {
	// Key is the library's anonymizer key, KeySize bytes. Required. The
	// engine never stores it.
	Key []byte
	// Paths selects the samples to anonymize: files or folders relative
	// to the root, as Options.Paths selects files to scan. A sample is
	// selected when its samples/<name>.txt is; a multi-input parser's
	// sample set when its folder, samples/<name>/, or any of its captures
	// is (a set is anonymized whole). Empty selects every sample.
	Paths []string
	// By is the person anonymizing, recorded as accepted_by of the fakes'
	// entries in guard.yaml; At is when (RFC 3339). Both required.
	By string
	At string
	// Limits, when not nil, bound every parse the anonymizer runs (see
	// parser.Limits). A parse past a limit fails the sample's checks.
	Limits *parser.Limits
	// ValuesFrom selects more samples, as Paths does, whose values are
	// replaced in the selected samples' files without the samples
	// themselves being anonymized: their text, version evidence and
	// approved output are scanned for values (with their parser's template
	// and tags), and never rewritten or self-checked. A caller that leaves
	// a sample out of an anonymized copy (it can't be proved) names it
	// here, so a value of it standing in another sample's files is still
	// replaced. A sample selected by Paths too is anonymized.
	ValuesFrom []string
	// Values are more values to replace, found by the caller in files the
	// anonymizer doesn't read: the device names in the prompts
	// (PromptValues) of samples of a parser whose template must not run,
	// say. Each is replaced as a value of its kind found in the selected
	// samples is, unless it is a value found there already, one a
	// guard.yaml accepts every finding of, or one a guard.yaml accepts
	// for the file it was found in (its File).
	Values []PlacedValue
	// CheckOtherFiles, for a caller that writes the anonymized files over
	// the library or into a copy of it (`gottp anonymize --in-place` or
	// --out), refuses a run when a value it replaces still stands, as the
	// leftover rule counts a copy (HoldsCopy), in a file of an anonymized
	// sample's parser that it doesn't rewrite: its template, schema,
	// manifest (as it is now), notes, another sample's version evidence,
	// any other file in its folder but its samples, approved outputs and
	// guard.yaml. Once the samples hold fakes, the guard no longer knows
	// the real value, so a later scan wouldn't find the copy. A copy a
	// guard.yaml accepts for its file, the parser or the library (of the
	// value as the sample holds it, or as the copy is written) is allowed,
	// as the guard's own copy search allows it. A caller whose final check
	// covers those files already (`gottp mcp --anonymize`, zip export with
	// a key) leaves it off.
	CheckOtherFiles bool

	// reproduce, set by Reduce only, replaces the self-check's first step
	// (and the baseline before it): the anonymized sample (texts, in
	// sampleTexts' order) need not pass or match an output, only show the
	// failure being reduced; it returns why not, with no value, or "".
	reproduce func(s *parser.Sample, texts []parser.File) string
}

// PlacedValue is a value and the file it was found in.
type PlacedValue struct {
	Kind, Value, File string
}

// AnonymizeResult is the outcome of Anonymize. When the anonymization is
// refused, Files, Originals and Mapping are empty, and Report is the local
// failure report.
type AnonymizeResult struct {
	// Kind is KindAnonymize.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state, when the
	// caller sets them (SetLibrary).
	LibraryID     string `json:"library_id,omitempty"`
	LibraryDigest string `json:"library_digest,omitempty"`
	// Paths is the selection, sorted; empty for everything.
	Paths []string `json:"paths"`
	// RulesVersion is AnonymizerRulesVersion.
	RulesVersion int `json:"rules_version"`
	// Refused is true when any check failed: nothing is returned to write.
	Refused bool `json:"refused"`
	// Samples are the samples anonymized (or that would have been), sorted
	// by parser and name.
	Samples []AnonymizedSample `json:"samples"`
	// Skipped are the already-anonymized samples left out, sorted by parser
	// and name: with no paths, or selected through a folder that also
	// holds samples to anonymize.
	Skipped []SkippedSample `json:"skipped"`
	// Replaced is the number of different values replaced; Kept the
	// number of different flagged values left as they are because an
	// acceptance in guard.yaml covers every finding of them. Both are 0
	// when refused.
	Replaced int `json:"replaced"`
	Kept     int `json:"kept"`
	// Changed lists the files to write, sorted (Files' paths).
	Changed []string `json:"changed"`
	// Failures are why it was refused, sorted by path and check. Messages
	// mask the values they name, as findings do.
	Failures []AnonymizeFailure `json:"failures"`

	// Files are the files to write: the anonymized samples, version
	// evidence and approved outputs, the manifests with the samples marked
	// anonymized, and guard.yaml files accepting the fakes. Never a
	// template or schema.
	Files []parser.File `json:"-"`
	// Originals are the files Files replace, as they are now (Data nil for
	// a file that doesn't exist yet): the raw data, which never belongs in
	// the library or in anything that leaves the machine.
	Originals []parser.File `json:"-"`
	// Mapping is every replacement made, sorted by kind and original: the
	// reverse mapping. Like Originals, it holds the real values.
	Mapping []Replacement `json:"-"`
	// Report is the local failure report of a refusal, with the real
	// values: for the person's own machine only.
	Report *AnonymizeReport `json:"-"`
}

// SetLibrary records the library the anonymizer ran over.
func (r *AnonymizeResult) SetLibrary(id, digest string) {
	r.LibraryID, r.LibraryDigest = id, digest
	if r.Report != nil {
		r.Report.LibraryID, r.Report.LibraryDigest = id, digest
	}
}

// AnonymizedSample is one sample of an anonymization.
type AnonymizedSample struct {
	// Parser is the parser folder; Sample the sample's name.
	Parser string `json:"parser"`
	Sample string `json:"sample"`
	// Replaced is the number of different values replaced in the sample,
	// its version evidence and its approved output.
	Replaced int `json:"replaced"`
}

// SkippedSample is an already-anonymized sample the anonymizer left out.
type SkippedSample struct {
	Parser string `json:"parser"`
	Sample string `json:"sample"`
}

// AnonymizeFailure is one reason an anonymization was refused.
type AnonymizeFailure struct {
	// Path is the file or parser folder it is about.
	Path string `json:"path"`
	// Check is one of the Check* constants.
	Check string `json:"check"`
	// Message says what failed, with values masked.
	Message string `json:"message"`
}

// Replacement is one value the anonymizer replaced.
type Replacement struct {
	Kind     string `json:"kind"`
	Original string `json:"original"`
	Fake     string `json:"fake"`
}

// AnonymizeReport is the local failure report of a refused anonymization.
// It holds the real values, unmasked, so the person can see what went
// wrong: it must stay on their machine (the command line writes it to the
// user config folder), never in the library or anything that leaves.
type AnonymizeReport struct {
	LibraryID     string                 `json:"library_id,omitempty"`
	LibraryDigest string                 `json:"library_digest,omitempty"`
	RulesVersion  int                    `json:"rules_version"`
	Failures      []AnonymizeReportEntry `json:"failures"`
}

// AnonymizeReportEntry is one failure in full.
type AnonymizeReportEntry struct {
	Path    string `json:"path"`
	Check   string `json:"check"`
	Message string `json:"message"`
	// Original and Anonymized are the sample's text before and after,
	// Output the anonymized sample's output, and Differences how it
	// differs from what it must equal (check parse).
	Original   string `json:"original,omitempty"`
	Anonymized string `json:"anonymized,omitempty"`
	// OriginalInputs and AnonymizedInputs are a multi-input parser's
	// sample set before and after, input name to capture text, in place
	// of Original and Anonymized.
	OriginalInputs   map[string]string   `json:"original_inputs,omitempty"`
	AnonymizedInputs map[string]string   `json:"anonymized_inputs,omitempty"`
	Expected         json.RawMessage     `json:"expected,omitempty"`
	Output           json.RawMessage     `json:"output,omitempty"`
	Differences      []parser.Difference `json:"differences,omitempty"`
	// Findings are what the re-scan still flags (check rescan), with their
	// values.
	Findings []ReportFinding `json:"findings,omitempty"`
}

// ReportFinding is a finding with its value, for the local failure report
// only.
type ReportFinding struct {
	Finding
	Value string `json:"value"`
}

// selSample is one selected sample with its parser.
type selSample struct {
	p *parser.Parser
	s parser.Sample
}

// Anonymize is a person step (it is "anonymize" in library.PersonSteps):
// never offer it over MCP.
//
// Anonymize replaces the findings in the selected samples of fsys (a
// library or a standalone parser folder), their version evidence and their
// approved outputs with fakes made from opts.Key (see Anonymizer), the same
// fake for the same value everywhere: a multi-input parser's sample set is
// anonymized whole, so a host name in two of its captures gets one fake,
// and a version taken from one of its captures (version_source: input) is
// anonymized once, as that capture. It finds them as Scan does, by
// pattern and by sensitive variable; a value every finding of which an
// acceptance in guard.yaml covers is kept. Each value is replaced where it
// was found (in an approved output: at the JSON Pointer the guard flagged).
// A value of four or more characters that isn't all digits is also
// replaced wherever else it stands on its own in those files (not inside a
// longer word or number), in any case: a copy in another case gets the fake
// in the copy's case pattern (all upper, all lower or title case;
// otherwise the fake as it is), so "CORE-RTR1" becomes the fake in capitals.
// A shorter or all-digit one (an AS number "7") is replaced only where it
// was found, so "mtu 7" stays. Templates, manifests (beyond marking the
// samples) and schemas are never rewritten: fix or accept their findings by
// hand.
//
// With no paths, an already-anonymized sample is skipped (Skipped); so is
// one selected through a named folder that also selects samples still to
// anonymize. A named path that selects only already-anonymized samples is
// a refusal.
//
// Every anonymization is self-checked, and refused when a check fails:
//
//  1. each anonymized sample (a set: parsed as one, ParseInputs) must pass
//     its gates and parse to its approved output with every replaced value
//     substituted, numbers included (an unapproved sample: to its output
//     now, substituted the same way); and
//  2. the guard, re-run over the anonymized files, must find nothing that
//     an acceptance doesn't cover.
//
// It refuses, too: a named path selecting only already-anonymized samples
// (it never anonymizes twice), a sample that doesn't pass its gates or its
// compare now, two different real values that would get one fake, a fake
// that would be its value, or a real value left in a rewritten file
// outside the replaced spans: a host name, domain, email or secret glued to
// other letters or digits ("core-rtr1x"), in any case (see HoldsCopy). A
// username's or description's glued copy isn't one: they are often everyday
// words ("admin" in "administratively"). When a glued copy is a common word
// ("Router" in "routerboot"), the person accepts the value in guard.yaml. A fake equal to another real value of the
// run is allowed: that value is replaced too, so the fake's acceptance
// hides nothing.
//
// When it doesn't refuse it returns the files to write: the anonymized
// samples, version evidence and approved outputs (written from the
// anonymized sample's output, so a test run passes), each parser's
// manifest with the samples marked anonymized: true and the rules version,
// and each parser's guard.yaml accepting the fakes as kind anonymized, one
// entry per file. It returns, apart, the originals those files replace and
// the reverse mapping: they hold the real values, and its caller keeps them
// outside the library or drops them. When it refuses it returns none of
// these, the failures (masked) and a local failure report (Report, with
// the real values). It reads only and never writes, and stores neither the
// key nor the mapping.
//
// It returns an error for a missing or malformed option, a path in opts
// that names nothing, or a file system that can't be read; its messages
// never hold the key.
func Anonymize(fsys fs.FS, opts *AnonymizeOptions) (*AnonymizeResult, error) {
	if opts == nil {
		return nil, errors.New("anonymize needs options with the library's key")
	}
	an, err := NewAnonymizer(opts.Key)
	if err != nil {
		return nil, err
	}
	if !nonBlankRe.MatchString(opts.By) {
		return nil, errors.New("anonymize needs the name of the person anonymizing (recorded in guard.yaml)")
	}
	if _, err := time.Parse(time.RFC3339Nano, opts.At); err != nil || !timestampRe.MatchString(opts.At) {
		return nil, fmt.Errorf("anonymize needs the time as an RFC 3339 timestamp, not %q", opts.At)
	}
	res := &AnonymizeResult{
		Kind: KindAnonymize, FormatVersion: parser.ResultFormatVersion, RulesVersion: AnonymizerRulesVersion,
		Paths: []string{}, Samples: []AnonymizedSample{}, Skipped: []SkippedSample{}, Changed: []string{}, Failures: []AnonymizeFailure{},
	}
	var sel []string
	for _, p := range opts.Paths {
		c := path.Clean(strings.TrimPrefix(p, "./"))
		if !fs.ValidPath(c) {
			return nil, fmt.Errorf("%q is not a path relative to the root", p)
		}
		if _, err := fs.Stat(fsys, c); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
		sel = append(sel, c)
	}
	sort.Strings(sel)
	res.Paths = append(res.Paths, sel...)
	var from []string
	for _, p := range opts.ValuesFrom {
		c := path.Clean(strings.TrimPrefix(p, "./"))
		if !fs.ValidPath(c) {
			return nil, fmt.Errorf("%q is not a path relative to the root", p)
		}
		if _, err := fs.Stat(fsys, c); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
		from = append(from, c)
	}
	selected := func(file string) bool {
		if len(sel) == 0 {
			return true
		}
		for _, s := range sel {
			if s == "." || file == s || strings.HasPrefix(file, s+"/") {
				return true
			}
		}
		return false
	}

	r := &anonRun{an: an, fsys: fsys, opts: opts, res: res, report: &AnonymizeReport{RulesVersion: AnonymizerRulesVersion, Failures: []AnonymizeReportEntry{}}}
	r.scan = &scanner{fsys: fsys, res: &Result{Problems: []parser.Problem{}}, limits: opts.Limits}
	files, err := r.scan.walk(selected)
	if err != nil {
		return nil, err
	}
	r.scan.loadAcceptances(files)
	r.files = files

	samples := r.selectSamples(sel, selected)
	if r.refused() {
		return r.refuse(), nil
	}
	r.samples = samples
	r.selectSources(from)
	if r.refused() {
		return r.refuse(), nil
	}
	if !r.collect() {
		return r.refuse(), nil
	}
	if !r.selfCheck() {
		return r.refuse(), nil
	}
	return res, nil
}

type anonRun struct {
	an      *Anonymizer
	fsys    fs.FS
	opts    *AnonymizeOptions
	res     *AnonymizeResult
	report  *AnonymizeReport
	scan    *scanner
	files   []string
	samples []selSample
	// sources are the samples of opts.ValuesFrom not in samples: values
	// are collected from their files, which are never rewritten.
	sources []selSample
	// mapping is original -> fake; kinds original -> kind; where
	// original -> the first file it was found in.
	mapping map[string]string
	kinds   map[string]string
	where   map[string]string
	// labelOf is, for a label prefix the run replaces only as a prefix of
	// longer names (HostLabels: "corp-lab" of corp-lab.zulu-labs.net),
	// those names: a copy of it inside an accepted copy of one of them is
	// accepted too (otherFileCopies).
	labelOf map[string][]string
	// originals, longest first: the order rewrite tries them in.
	originals []string
	// at is, per text file, where each finding of a replaced value stands.
	at map[string][]occ
	// parsers are the loaded parsers by folder.
	parsers map[string]*parser.Parser
	// idx indexes the by-value originals and fakes, built on first use
	// once originals is set (valueIndexes).
	idx *anonIndexes
}

// anonIndexes are the run's value indexes (#550): rewrite and guardFile
// look every original or fake up in a text in one pass.
type anonIndexes struct {
	// byValue are the by-value originals (byValue), in originals order;
	// orig indexes them in any case.
	byValue []string
	orig    *valueIndex
	// fakes are each original's fake and its case variants (caseVariants),
	// each once; fake indexes them byte for byte.
	fakes []string
	fake  *valueIndex
}

func (r *anonRun) valueIndexes() *anonIndexes {
	if r.idx != nil {
		return r.idx
	}
	x := &anonIndexes{}
	seen := map[string]bool{}
	for _, o := range r.originals {
		if byValue(o) {
			x.byValue = append(x.byValue, o)
		}
		for _, f := range caseVariants(r.mapping[o]) {
			if !seen[f] {
				seen[f] = true
				x.fakes = append(x.fakes, f)
			}
		}
	}
	x.orig = newValueIndex(x.byValue, true)
	x.fake = newValueIndex(x.fakes, false)
	r.idx = x
	return x
}

// occ is one place a value stands in a text: text[start:end] == orig.
type occ struct {
	start, end int
	orig       string
	// rep replaces it: the fake, in the copy's case pattern for a copy in
	// another case (exact false).
	rep   string
	exact bool
}

func (r *anonRun) fail(e AnonymizeReportEntry, masked string) {
	r.res.Failures = append(r.res.Failures, AnonymizeFailure{Path: e.Path, Check: e.Check, Message: masked})
	r.report.Failures = append(r.report.Failures, e)
}

func (r *anonRun) refused() bool { return len(r.res.Failures) > 0 }

func (r *anonRun) refuse() *AnonymizeResult {
	res := r.res
	res.Refused = true
	res.Files, res.Originals, res.Mapping, res.Changed = nil, nil, nil, []string{}
	res.Replaced, res.Kept = 0, 0
	sort.SliceStable(res.Failures, func(i, j int) bool {
		a, b := res.Failures[i], res.Failures[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Check < b.Check
	})
	res.Report = r.report
	return res
}

// selectSamples loads the parsers holding a selected sample and returns the
// selected samples, recording failures for a parser that doesn't load, an
// explicitly named path selecting only already-anonymized samples, an empty
// selection, a problem scanning, and shared version evidence. Other
// already-anonymized samples are skipped.
func (r *anonRun) selectSamples(sel []string, selected func(string) bool) []selSample {
	for _, p := range r.scan.res.Problems {
		r.fail(AnonymizeReportEntry{Path: p.Path, Check: CheckScan, Message: p.Message}, p.Message)
	}
	dirs := make([]string, 0, len(r.scan.parserDirs))
	for d := range r.scan.parserDirs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	r.parsers = map[string]*parser.Parser{}
	var loaded []*parser.Parser
	for _, dir := range dirs {
		any := false
		for _, f := range r.files {
			rel := relTo(dir, f)
			if selected(f) && r.scan.parserOf(f) == dir && strings.HasPrefix(rel, parser.SamplesDir+"/") && strings.HasSuffix(rel, ".txt") {
				any = true
			}
		}
		if !any {
			continue
		}
		p, err := parser.Load(r.fsys, dir)
		if p != nil {
			p.Limits = r.opts.Limits
		}
		if err != nil {
			msg := err.Error()
			var le *parser.LoadError
			if errors.As(err, &le) && len(le.Problems) > 0 {
				msg = le.Problems[0].Error()
				if len(le.Problems) > 1 {
					msg += fmt.Sprintf(" (and %d more)", len(le.Problems)-1)
				}
			}
			r.fail(AnonymizeReportEntry{Path: dir, Check: CheckLoad, Message: "the parser doesn't load: " + msg},
				"the parser doesn't load: "+maskQuoted(msg))
			continue
		}
		r.parsers[dir] = p
		loaded = append(loaded, p)
	}
	// A named path is "already anonymized" when every sample it selects
	// is: naming it is a mistake, and a refusal. Otherwise an
	// already-anonymized sample is skipped.
	under := func(name, file string) bool { return name == "." || file == name || strings.HasPrefix(file, name+"/") }
	onlyAnonymized := map[string]bool{}
	for _, name := range sel {
		n, anon := 0, 0
		for _, p := range loaded {
			for _, s := range p.Samples {
				if sampleIn(&s, func(f string) bool { return under(name, f) }) {
					n++
					if s.Meta.Anonymized {
						anon++
					}
				}
			}
		}
		onlyAnonymized[name] = n > 0 && n == anon
	}
	var out []selSample
	for _, p := range loaded {
		users := map[string][]string{} // evidence path -> samples using it
		for _, s := range p.Samples {
			if s.VersionEvidencePath != "" {
				users[s.VersionEvidencePath] = append(users[s.VersionEvidencePath], s.Name)
			}
		}
		chosen := map[string]bool{}
		for _, s := range p.Samples {
			if !sampleIn(&s, selected) {
				continue
			}
			if s.Meta.Anonymized {
				var named []string
				for _, name := range sel {
					if sampleIn(&s, func(f string) bool { return under(name, f) }) && onlyAnonymized[name] {
						named = append(named, name)
					}
				}
				if len(named) == 0 {
					r.res.Skipped = append(r.res.Skipped, SkippedSample{Parser: p.Dir, Sample: s.Name})
					continue
				}
				msg := fmt.Sprintf("sample %s is already anonymized (rules version %d), and %s names nothing else to anonymize; the anonymizer never anonymizes a sample twice: leave it out", s.Name, derefInt(s.Meta.AnonymizerRulesVersion), strings.Join(named, ", "))
				r.fail(AnonymizeReportEntry{Path: s.Path, Check: CheckAlreadyAnonymized, Message: msg}, msg)
				continue
			}
			chosen[s.Name] = true
			out = append(out, selSample{p: p, s: s})
		}
		for _, s := range p.Samples {
			if !chosen[s.Name] || s.VersionEvidencePath == "" {
				continue
			}
			for _, other := range users[s.VersionEvidencePath] {
				if !chosen[other] {
					msg := fmt.Sprintf("the version evidence of sample %s is also sample %s's, which isn't being anonymized: anonymize both together", s.Name, other)
					r.fail(AnonymizeReportEntry{Path: s.VersionEvidencePath, Check: CheckSharedEvidence, Message: msg}, msg)
					break
				}
			}
		}
	}
	if len(out) == 0 && !r.refused() {
		msg := "the selection names no sample to anonymize"
		if n := len(r.res.Skipped); n > 0 {
			msg += fmt.Sprintf(" (%d already-anonymized %s skipped)", n, plural(n, "sample", "samples"))
		}
		r.fail(AnonymizeReportEntry{Path: ".", Check: CheckSelection, Message: msg}, msg)
	}
	return out
}

// selectSources records, as r.sources, the samples under the paths in from
// that aren't selected to anonymize, loading their parsers.
func (r *anonRun) selectSources(from []string) {
	if len(from) == 0 {
		return
	}
	in := func(file string) bool {
		for _, s := range from {
			if s == "." || file == s || strings.HasPrefix(file, s+"/") {
				return true
			}
		}
		return false
	}
	chosen := map[string]bool{}
	for _, ss := range r.samples {
		chosen[ss.s.Path] = true
	}
	dirs := make([]string, 0, len(r.scan.parserDirs))
	for d := range r.scan.parserDirs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		any := false
		for _, f := range r.files {
			rel := relTo(dir, f)
			if in(f) && r.scan.parserOf(f) == dir && strings.HasPrefix(rel, parser.SamplesDir+"/") && strings.HasSuffix(rel, ".txt") {
				any = true
				break
			}
		}
		if !any {
			continue
		}
		p := r.parsers[dir]
		if p == nil {
			var err error
			p, err = parser.Load(r.fsys, dir)
			if err != nil {
				msg := "the parser doesn't load, so the values of its samples can't be found"
				r.fail(AnonymizeReportEntry{Path: dir, Check: CheckLoad, Message: msg + ": " + err.Error()}, msg)
				continue
			}
			p.Limits = r.opts.Limits
			r.parsers[dir] = p
		}
		for _, s := range p.Samples {
			if sampleIn(&s, in) && !chosen[s.Path] {
				r.sources = append(r.sources, selSample{p: p, s: s})
			}
		}
	}
}

// sampleIn reports whether in selects the sample s: its file, or for a
// multi-input parser its set's folder or any of its captures. A set is
// anonymized whole (one mapping over its captures, and the anonymized
// mark is the set's), so selecting one capture selects the set.
func sampleIn(s *parser.Sample, in func(string) bool) bool {
	if in(s.Path) {
		return true
	}
	for _, f := range s.Files() {
		if in(f) {
			return true
		}
	}
	return false
}

// sampleTexts are the text files of a sample (its one file, or each
// capture of a set) with their data.
func sampleTexts(s *parser.Sample) []parser.File {
	if s.Inputs == nil {
		return []parser.File{{Path: s.Path, Data: s.Text}}
	}
	out := make([]parser.File, len(s.Inputs))
	for i, in := range s.Inputs {
		out[i] = parser.File{Path: in.Path, Data: in.Text}
	}
	return out
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// kindRank orders kinds for a value found as more than one: the first
// decides its fake.
var kindRank = map[string]int{
	KindIPv4: 0, KindIPv6: 1, KindMAC: 2, KindEmail: 3, KindASN: 4, KindSecret: 5,
	KindDomain: 6, KindHostname: 7, KindSerial: 8, KindUsername: 9, KindDescription: 10,
}

// collect finds the values to replace in the selected samples, their
// version evidence and approved outputs, and makes their fakes, checking
// for collisions.
func (r *anonRun) collect() bool {
	s := r.scan
	seen := map[string]bool{}
	byDir := map[string][]string{}
	for _, ss := range append(append([]selSample(nil), r.samples...), r.sources...) {
		files := append(sampleTexts(&ss.s), parser.File{Path: ss.s.ExpectedPath, Data: ss.s.Expected}, parser.File{Path: ss.s.VersionEvidencePath, Data: ss.s.VersionEvidence})
		for _, f := range files {
			if f.Path == "" || seen[f.Path] {
				continue
			}
			seen[f.Path] = true
			s.patternFile(f.Path, f.Data)
			// A value after a label in a sample's text or version
			// evidence (labelFindings) is replaced where it stands.
			if f.Path != ss.s.ExpectedPath {
				s.labelFindings(f.Path, f.Data)
			}
		}
		byDir[ss.p.Dir] = append(byDir[ss.p.Dir], ss.s.Files()...)
		if ss.s.ExpectedPath != "" {
			byDir[ss.p.Dir] = append(byDir[ss.p.Dir], ss.s.ExpectedPath)
		}
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		s.fieldParser(d, byDir[d])
	}
	s.flushLabels()
	for _, p := range s.res.Problems {
		r.fail(AnonymizeReportEntry{Path: p.Path, Check: CheckScan, Message: p.Message}, p.Message)
	}
	if r.refused() {
		return false
	}

	open := map[string]string{} // unaccepted value -> kind
	accepted := map[string]bool{}
	r.where = map[string]string{}
	for i := range s.findings {
		f := s.findings[i]
		if s.accepted(&f) {
			accepted[f.value] = true
			continue
		}
		if k, ok := open[f.value]; !ok || kindRank[f.Kind] < kindRank[k] {
			open[f.value] = f.Kind
		}
		if _, ok := r.where[f.value]; !ok {
			r.where[f.value] = f.File
		}
	}
	// A host-shaped word of a description or username ("core-rtr1" in
	// "uplink to core-rtr1") is a host name value of its own, replaced
	// wherever it stands on its own, unless it is a value already or
	// accepted.
	for _, v := range sortedStrings(open) {
		if k := open[v]; k != KindDescription && k != KindUsername {
			continue
		}
		for _, w := range hostShapedWords(v) {
			if _, ok := open[w]; ok || accepted[w] {
				continue
			}
			open[w] = KindHostname
			r.where[w] = r.where[v]
		}
	}
	// The device names in the prompts of the samples' text and version
	// evidence (PromptHosts: "core-rtr1" of "core-rtr1#show version") are
	// host name values, though no template captures them, unless a
	// guard.yaml accepts them for the file; so are the caller's values.
	idx, err := acceptanceIndex(r.fsys)
	if err != nil {
		r.fail(AnonymizeReportEntry{Path: ".", Check: CheckScan, Message: "can't read the guard.yaml files"}, "can't read the guard.yaml files")
		return false
	}
	for _, ss := range append(append([]selSample(nil), r.samples...), r.sources...) {
		for _, f := range append(sampleTexts(&ss.s), parser.File{Path: ss.s.VersionEvidencePath, Data: ss.s.VersionEvidence}) {
			if f.Path == "" {
				continue
			}
			for _, w := range PromptHosts(string(f.Data)) {
				if _, ok := open[w]; ok || accepted[w] || idx.valueAccepted(w, f.Path) {
					continue
				}
				open[w] = KindHostname
				r.where[w] = f.Path
			}
		}
	}
	for _, v := range r.opts.Values {
		if _, ok := open[v.Value]; ok || accepted[v.Value] || v.Value == "" || idx.valueAccepted(v.Value, v.File) {
			continue
		}
		open[v.Value] = v.Kind
		r.where[v.Value] = "."
	}
	// The first label (and the other label prefixes, HostLabels) of a
	// fully-qualified host name ("core-rtr1" of
	// core-rtr1.corp-example.net) is a host name value of its own too: a
	// bare copy elsewhere names the same device.
	r.labelOf = map[string][]string{}
	for _, v := range sortedStrings(open) {
		for _, w := range HostLabels(open[v], v) {
			if _, ok := open[w]; ok || accepted[w] {
				if r.labelOf[w] != nil {
					r.labelOf[w] = append(r.labelOf[w], v)
				}
				continue
			}
			open[w] = KindHostname
			r.where[w] = r.where[v]
			r.labelOf[w] = []string{v}
		}
	}
	kept := 0
	for v := range accepted {
		if _, ok := open[v]; !ok {
			kept++
		}
	}
	values := make([]string, 0, len(open))
	for v := range open {
		values = append(values, v)
	}
	sort.Strings(values)
	r.mapping, r.kinds = map[string]string{}, map[string]string{}
	for _, v := range values {
		kind := open[v]
		f, ok := r.an.fake(kind, v)
		if !ok {
			// Nothing the anonymizer replaces (no letter or digit, a
			// reserved AS number): the re-scan says whether it blocks.
			continue
		}
		if sameAsValue(f, v) {
			msg := fmt.Sprintf("the %s fake of %q would be the value itself", kind, PreviewKind(kind, v))
			r.fail(AnonymizeReportEntry{Path: r.where[v], Check: CheckUnchanged, Message: fmt.Sprintf("the %s fake of %q would be the value itself", kind, v)}, msg+"; accept it in guard.yaml if it is safe, or replace it by hand")
			continue
		}
		r.mapping[v], r.kinds[v] = f, kind
	}
	// Collisions: two different real values with one fake. Notations of
	// one address are one value (and their fakes one address). A fake
	// equal to another real value is allowed: that value is replaced too,
	// and a real value left behind is refused when the files are rewritten.
	byFake := map[string]string{}
	for _, v := range values {
		f, ok := r.mapping[v]
		if !ok {
			continue
		}
		id := identity(r.kinds[v], v)
		for _, fk := range []string{"raw:" + f, identity(r.kinds[v], f)} {
			other, dup := byFake[fk]
			if !dup {
				byFake[fk] = v
				continue
			}
			if identity(r.kinds[other], other) == id {
				continue
			}
			msg := fmt.Sprintf("two values (%s %q and %s %q) would get the same fake %q", r.kinds[other], PreviewKind(r.kinds[other], other), r.kinds[v], PreviewKind(r.kinds[v], v), PreviewKind(r.kinds[v], f))
			full := fmt.Sprintf("two values (%s %q and %s %q) would get the same fake %q", r.kinds[other], other, r.kinds[v], v, f)
			r.fail(AnonymizeReportEntry{Path: r.where[v], Check: CheckCollision, Message: full}, msg+"; accept one of them in guard.yaml if it is safe, or replace it by hand (the library's key can't change once anything is anonymized with it)")
			break
		}
	}
	if r.refused() {
		return false
	}
	for v, f := range r.mapping {
		r.originals = append(r.originals, v)
		r.res.Mapping = append(r.res.Mapping, Replacement{Kind: r.kinds[v], Original: v, Fake: f})
	}
	sort.SliceStable(r.originals, func(i, j int) bool {
		a, b := r.originals[i], r.originals[j]
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	sort.Slice(r.res.Mapping, func(i, j int) bool {
		a, b := r.res.Mapping[i], r.res.Mapping[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Original < b.Original
	})
	// Where each finding of a replaced value stands in a text file: the
	// places it is replaced at, whatever its length.
	r.at = map[string][]occ{}
	data := map[string][]byte{}
	for _, ss := range r.samples {
		for _, f := range sampleTexts(&ss.s) {
			data[f.Path] = f.Data
		}
		if ss.s.VersionEvidencePath != "" {
			data[ss.s.VersionEvidencePath] = ss.s.VersionEvidence
		}
	}
	starts := map[string][]int{}
	for i := range s.findings {
		f := s.findings[i]
		text, ok := data[f.File]
		if _, mapped := r.mapping[f.value]; !ok || !mapped || f.Line == 0 {
			continue
		}
		ls, ok := starts[f.File]
		if !ok {
			ls = newPositions(text).starts
			starts[f.File] = ls
		}
		if f.Line > len(ls) {
			continue
		}
		off := ls[f.Line-1] + f.Column - 1
		if off >= 0 && off+len(f.value) <= len(text) && string(text[off:off+len(f.value)]) == f.value {
			r.at[f.File] = append(r.at[f.File], occ{start: off, end: off + len(f.value), orig: f.value, exact: true})
		}
	}
	r.res.Replaced, r.res.Kept = len(r.mapping), kept
	return true
}

// sortedStrings returns the keys of m, sorted.
func sortedStrings(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// identity names the value a string is, so notations of one value are
// one: an IPv6 address in any notation or case, a MAC in any notation, an
// IPv4 address with or without leading zeros.
func identity(kind, v string) string {
	switch kind {
	case KindIPv6:
		if a, err := netip.ParseAddr(v); err == nil {
			return "ipv6:" + a.String()
		}
	case KindMAC:
		b := macBytes(v)
		return "mac:" + hex.EncodeToString(b[:])
	case KindIPv4:
		parts := strings.Split(v, ".")
		for i, p := range parts {
			if t := strings.TrimLeft(p, "0"); t != "" {
				parts[i] = t
			} else {
				parts[i] = "0"
			}
		}
		return "ipv4:" + strings.Join(parts, ".")
	}
	return "raw:" + v
}

// byValue reports whether a value is replaced wherever it stands on its own,
// not only where it was found: four or more characters, not all digits.
// A short or all-digit value ("7", an AS number) is too likely to stand for
// something else elsewhere ("mtu 7").
func byValue(v string) bool {
	if utf8.RuneCountInString(v) < 4 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if !isDigit(v[i]) {
			return true
		}
	}
	return false
}

// glueChecked are the kinds whose copies glued to other letters or digits
// ("core-rtr1x") still count as the real value. A username or description
// is often an everyday word ("admin" in "administratively", "Management"
// in "vrf management"), so its glued copies don't, unless it is shaped
// like a host name (GlueChecked).
var glueChecked = map[string]bool{KindHostname: true, KindDomain: true, KindEmail: true, KindSecret: true}

// GlueChecked reports whether a value's copies glued to other letters or
// digits ("core-rtr1x") count as the value: for the glueChecked kinds, and
// for any value shaped like a host name (letters and digits joined by "-",
// "." or "_", with a digit), whatever its kind, so a description
// "core-rtr1" gets the check too. "admin" and "Management" don't.
func GlueChecked(kind, value string) bool {
	return glueChecked[kind] || hostShaped(value)
}

// rewrite replaces in text the values at the given places, and every
// by-value original (byValue) wherever it stands on its own, in any case: a
// copy in another case gets the fake in its case pattern (caseLike). At
// each place the longest wins, and an exact copy before one in another
// case. It returns the new text, the originals replaced, and the by-value
// originals still in the text outside the replaced spans (a real value
// left behind): a copy standing on its own, or, for the glueChecked kinds
// and host-shaped values (GlueChecked), one glued to other letters or digits ("core-rtr1x"), in any case.
func (r *anonRun) rewrite(text string, at []occ) (string, map[string]bool, []string) {
	var occs []occ
	for _, o := range at {
		if f, ok := r.mapping[o.orig]; ok {
			o.rep, o.exact = f, true
			occs = append(occs, o)
		}
	}
	x := r.valueIndexes()
	// The by-value copies standing on their own, in originals order, then in
	// text order: the order ties are settled in below.
	type hit struct{ v, s, e int }
	var hits []hit
	x.orig.each(text, func(v, s, e int) {
		if bounded(text, s, e) {
			hits = append(hits, hit{v, s, e})
		}
	})
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].v != hits[j].v {
			return hits[i].v < hits[j].v
		}
		return hits[i].s < hits[j].s
	})
	for _, h := range hits {
		o := x.byValue[h.v]
		fake := r.mapping[o]
		seg := text[h.s:h.e]
		if seg == o {
			occs = append(occs, occ{start: h.s, end: h.e, orig: o, rep: fake, exact: true})
		} else {
			occs = append(occs, occ{start: h.s, end: h.e, orig: o, rep: caseLike(seg, fake)})
		}
	}
	sort.SliceStable(occs, func(i, j int) bool {
		if occs[i].start != occs[j].start {
			return occs[i].start < occs[j].start
		}
		if occs[i].end != occs[j].end {
			return occs[i].end > occs[j].end
		}
		return occs[i].exact && !occs[j].exact
	})
	used := map[string]bool{}
	var b strings.Builder
	var keptSpans [][2]int // the output's spans copied from text
	pos := 0
	keep := func(to int) {
		if to > pos {
			keptSpans = append(keptSpans, [2]int{b.Len(), b.Len() + to - pos})
			b.WriteString(text[pos:to])
		}
	}
	for _, o := range occs {
		if o.start < pos {
			continue
		}
		keep(o.start)
		b.WriteString(o.rep)
		used[o.orig] = true
		pos = o.end
	}
	keep(len(text))
	out := b.String()
	// A by-value original is left when a copy of it in any case stands
	// within a span copied from text: any copy when GlueChecked, else one
	// standing on its own in out.
	isLeft := map[int]bool{}
	x.orig.each(out, func(v, s, e int) {
		if isLeft[v] {
			return
		}
		// The last kept span starting at or before s.
		k := sort.Search(len(keptSpans), func(i int) bool { return keptSpans[i][0] > s }) - 1
		if k < 0 || e > keptSpans[k][1] {
			return
		}
		o := x.byValue[v]
		if GlueChecked(r.kinds[o], o) || bounded(out, s, e) {
			isLeft[v] = true
		}
	})
	var left []string
	for _, v := range sortedKeys(isLeft) {
		left = append(left, x.byValue[v])
	}
	return out, used, left
}

// HoldsCopy reports whether text holds a copy of a value of the given kind
// that the anonymizer's leftover rule counts as the value: one in any case
// standing on its own, or, for a host name, domain, email or secret, or a
// value of any kind shaped like a host name (GlueChecked), one glued to
// other letters or digits too ("CORE-RTR1", "core-rtr1x"). A value
// shorter than four characters, or all digits, is never counted (it is too
// likely to stand for something else), except an AS number of four
// digits or more (asnCounted): a copy of it is the same number standing
// on its own among digits, right after "AS" or a BGP keyword ("AS65001",
// "remote-as 65001", "router bgp 65001"; not "165001", "10.65001.1",
// "1:65001", "mtu 9000" or a counter).
func HoldsCopy(text, kind, value string) bool {
	return HoldsAnyCopy(text, []FoundValue{{Kind: kind, Value: value}})
}

// HoldsAnyCopy reports whether text holds a copy of any of values, as
// HoldsCopy counts one.
func HoldsAnyCopy(text string, values []FoundValue) bool {
	ft := newFoldText(text)
	for _, v := range values {
		if v.Kind == KindASN && asnCounted(v.Value) {
			if holdsNumber(text, v.Value) {
				return true
			}
			continue
		}
		if !byValue(v.Value) {
			continue
		}
		for _, m := range ft.matches(v.Value) {
			if GlueChecked(v.Kind, v.Value) || bounded(text, m[0], m[1]) {
				return true
			}
		}
	}
	return false
}

// caseLike returns fake in the case pattern of copy, a copy of its value in
// another case: all upper case, all lower case, or title case (the first
// letter upper and the others lower); a copy of any other pattern gets the
// fake as it is.
func caseLike(copy, fake string) string {
	letters, upper, lower, title := 0, true, true, true
	for _, c := range copy {
		if !unicode.IsLetter(c) {
			continue
		}
		if !unicode.IsUpper(c) {
			upper = false
		}
		if !unicode.IsLower(c) {
			lower = false
		}
		if letters == 0 {
			title = unicode.IsUpper(c)
		} else if !unicode.IsLower(c) {
			title = false
		}
		letters++
	}
	switch {
	case letters == 0:
		return fake
	case upper:
		return strings.ToUpper(fake)
	case lower:
		return strings.ToLower(fake)
	case title:
		return titleCase(fake)
	}
	return fake
}

// titleCase is s with its first letter upper case and its other letters
// lower case.
func titleCase(s string) string {
	var b strings.Builder
	first := true
	for _, c := range s {
		if unicode.IsLetter(c) {
			if first {
				c = unicode.ToUpper(c)
				first = false
			} else {
				c = unicode.ToLower(c)
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

// caseVariants are the forms of a fake caseLike can write, the fake first,
// each once.
func caseVariants(fake string) []string {
	return dedupe([]string{fake, strings.ToUpper(fake), strings.ToLower(fake), titleCase(fake)})
}

// foldText is a text to search in any case; lower is its ASCII lower case
// when the text is ASCII.
type foldText struct {
	s, lower string
	ascii    bool
}

func newFoldText(s string) foldText {
	ft := foldText{s: s, ascii: isASCII(s)}
	if ft.ascii {
		ft.lower = strings.ToLower(s)
	}
	return ft
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// matches returns where sub stands in the text in any case (Unicode simple
// case folding), as [start, end) byte offsets, overlapping ones included.
func (ft foldText) matches(sub string) [][2]int {
	var out [][2]int
	if sub == "" {
		return nil
	}
	if ft.ascii && isASCII(sub) {
		ls := strings.ToLower(sub)
		for from := 0; from < len(ft.lower); {
			i := strings.Index(ft.lower[from:], ls)
			if i < 0 {
				break
			}
			out = append(out, [2]int{from + i, from + i + len(sub)})
			from += i + 1
		}
		return out
	}
	s := ft.s
	n := utf8.RuneCountInString(sub)
	for i := 0; i < len(s); {
		j, k := i, 0
		for k < n && j < len(s) {
			_, w := utf8.DecodeRuneInString(s[j:])
			j += w
			k++
		}
		if k < n {
			break
		}
		if strings.EqualFold(s[i:j], sub) {
			out = append(out, [2]int{i, j})
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return out
}

// containsFold reports whether s holds sub in any case (Unicode simple case
// folding).
func containsFold(s, sub string) bool {
	return len(newFoldText(s).matches(sub)) > 0
}

// bounded reports whether text[s:e] stands on its own: a letter or digit
// at either end isn't glued to another.
func bounded(text string, s, e int) bool {
	alnum := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	first, _ := utf8.DecodeRuneInString(text[s:e])
	last, _ := utf8.DecodeLastRuneInString(text[s:e])
	if s > 0 && alnum(first) {
		if before, _ := utf8.DecodeLastRuneInString(text[:s]); alnum(before) {
			return false
		}
	}
	if e < len(text) && alnum(last) {
		if after, _ := utf8.DecodeRuneInString(text[e:]); alnum(after) {
			return false
		}
	}
	return true
}

// hitOccs returns where the pattern layer finds each value in a text (as
// Scan reads a plain file or a JSON string), so a value is replaced where
// the guard flags it even when glued to a word ("ip10.0.3.77").
func hitOccs(text string) []occ {
	var out []occ
	off := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		body := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		for _, h := range lineHits(body, false) {
			if h.col >= 0 && h.col+len(h.value) <= len(body) && body[h.col:h.col+len(h.value)] == h.value {
				out = append(out, occ{start: off + h.col, end: off + h.col + len(h.value), orig: h.value, exact: true})
			}
		}
		off += len(line)
	}
	return out
}

// fieldPointers returns, for a JSON document of the parser in dir, the
// values the field layer flags at each JSON Pointer (a string, number or
// key): the places a short or all-digit value is replaced at.
func (r *anonRun) fieldPointers(dir string, data []byte) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	p := r.parsers[dir]
	leaves, err := walkJSON(data)
	if p == nil || err != nil {
		return out
	}
	s := &scanner{fsys: r.fsys, res: &Result{Problems: []parser.Problem{}}, limits: r.opts.Limits}
	s.fieldJSON("", data, leaves, 0, p.Manifest.Sensitive, dynamicKeysOf(string(p.Template)), nil)
	for _, f := range s.findings {
		if out[f.Pointer] == nil {
			out[f.Pointer] = map[string]bool{}
		}
		out[f.Pointer][f.value] = true
	}
	return out
}

// mapJSON applies the mapping to a JSON document of the parser in dir: a
// string, number or key the field layer flags is replaced whole when it is
// a replaced value (a number only by a fake that is a JSON number too);
// every other string and key is rewritten as text (rewrite), at the places
// the pattern layer finds values, and by value. It returns the originals
// replaced and those left behind.
func (r *anonRun) mapJSON(dir string, data []byte) ([]byte, map[string]bool, []string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, nil, err
	}
	flagged := r.fieldPointers(dir, data)
	used := map[string]bool{}
	var left []string
	str := func(ptr, v string) string {
		if flagged[ptr][v] {
			if f, ok := r.mapping[v]; ok {
				used[v] = true
				return f
			}
		}
		out, u, l := r.rewrite(v, hitOccs(v))
		for k := range u {
			used[k] = true
		}
		left = append(left, l...)
		return out
	}
	esc := strings.NewReplacer("~", "~0", "/", "~1")
	var walk func(ptr string, v any) any
	walk = func(ptr string, v any) any {
		switch v := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, c := range v {
				kp := ptr + "/" + esc.Replace(k)
				out[str(kp, k)] = walk(kp, c)
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, c := range v {
				out[i] = walk(ptr+"/"+strconv.Itoa(i), c)
			}
			return out
		case string:
			return str(ptr, v)
		case json.Number:
			f, ok := r.mapping[string(v)]
			if ok && (flagged[ptr][string(v)] || byValue(string(v))) && json.Valid([]byte(f)) {
				if _, err := json.Number(f).Float64(); err == nil {
					used[string(v)] = true
					return json.Number(f)
				}
			}
			return v
		}
		return v
	}
	out, err := json.Marshal(walk("", doc))
	return out, used, dedupe(left), err
}

// selfCheck anonymizes the selected samples, checks each one parses as it
// must, builds the files, and re-runs the guard over them.
func (r *anonRun) selfCheck() bool {
	type anonSample struct {
		ss selSample
		// texts are the anonymized sample texts, as sampleTexts lists
		// the originals: its one text, or each capture of a set.
		texts    []parser.File
		evidence []byte
		used     map[string]bool
		output   json.RawMessage
	}
	var all []*anonSample
	if r.opts.CheckOtherFiles {
		r.otherFileCopies()
	}
	// The anonymized parsers, with every selected sample replaced, so
	// gate 1's template-level rules judge the anonymized samples together.
	anonParsers := map[string]*parser.Parser{}
	leftover := func(file string, left []string) {
		for _, v := range left {
			kind := r.kinds[v]
			const what = "the %s %q would still stand in the rewritten file outside the replaced values (inside a longer word, in any case)"
			msg := fmt.Sprintf(what, kind, PreviewKind(kind, v))
			full := fmt.Sprintf(what, kind, v)
			r.fail(AnonymizeReportEntry{Path: file, Check: CheckLeftover, Message: full}, msg+": if it is a common word there (a host named \"Switch\" inside \"switchport\"), accept the value in guard.yaml, which keeps it as it is wherever the acceptance covers; otherwise replace it by hand")
		}
	}
	for _, ss := range r.samples {
		// One mapping over the whole set: a value in two captures gets
		// one fake.
		a := &anonSample{ss: ss, used: map[string]bool{}}
		for _, f := range sampleTexts(&ss.s) {
			text, used, left := r.rewrite(string(f.Data), r.at[f.Path])
			leftover(f.Path, left)
			a.texts = append(a.texts, parser.File{Path: f.Path, Data: []byte(text)})
			for k := range used {
				a.used[k] = true
			}
		}
		used := a.used
		if ss.s.VersionEvidencePath != "" {
			ev, u, left := r.rewrite(string(ss.s.VersionEvidence), r.at[ss.s.VersionEvidencePath])
			leftover(ss.s.VersionEvidencePath, left)
			a.evidence = []byte(ev)
			for k := range u {
				used[k] = true
			}
		}
		all = append(all, a)
		q, ok := anonParsers[ss.p.Dir]
		if !ok {
			c := *ss.p
			c.Samples = append([]parser.Sample(nil), ss.p.Samples...)
			q = &c
			anonParsers[ss.p.Dir] = q
		}
		for i := range q.Samples {
			if q.Samples[i].Name != ss.s.Name {
				continue
			}
			if q.Samples[i].Inputs == nil {
				q.Samples[i].Text = a.texts[0].Data
				continue
			}
			inputs := append([]parser.SampleInput(nil), q.Samples[i].Inputs...)
			for j := range inputs {
				inputs[j].Text = a.texts[j].Data
			}
			q.Samples[i].Inputs = inputs
		}
	}
	for _, a := range all {
		s := a.ss.s
		if r.opts.reproduce != nil {
			if msg := r.opts.reproduce(&s, a.texts); msg != "" {
				r.fail(AnonymizeReportEntry{Path: s.Path, Check: CheckParse, Message: msg}, msg)
			}
			continue
		}
		orig, err := parseSample(a.ss.p, &s, sampleTexts(&s))
		if err != nil {
			msg := "the parser can't run its gates: " + err.Error()
			r.fail(AnonymizeReportEntry{Path: s.Path, Check: CheckBaseline, Message: msg}, maskQuoted(msg))
			continue
		}
		if !orig.Passed || orig.Output == nil {
			msg := "the sample doesn't pass its gates now, so nothing can prove the anonymized one still parses the same: fix the parser first (gottp parse shows why)"
			e := AnonymizeReportEntry{Path: s.Path, Check: CheckBaseline, Message: msg, Output: orig.Output}
			e.setTexts(&s, sampleTexts(&s), nil)
			r.fail(e, msg)
			continue
		}
		want := []byte(orig.Output)
		if s.Expected != nil {
			if ds, err := parser.Compare(s.Expected, orig.Output); err != nil || len(ds) > 0 {
				msg := "the sample doesn't parse to its approved output now, so nothing can prove the anonymized one does: fix it or approve it first (gottp test shows the difference)"
				e := AnonymizeReportEntry{Path: s.Path, Check: CheckBaseline, Message: msg, Expected: jsonOrNil(s.Expected), Output: orig.Output, Differences: ds}
				e.setTexts(&s, sampleTexts(&s), nil)
				r.fail(e, msg)
				continue
			}
			want = s.Expected
		}
		mapped, used, left, err := r.mapJSON(a.ss.p.Dir, want)
		for k := range used {
			a.used[k] = true
		}
		if s.Expected != nil {
			leftover(s.ExpectedPath, left)
		}
		if err != nil {
			msg := "can't substitute the replaced values in the output: " + err.Error()
			r.fail(AnonymizeReportEntry{Path: s.Path, Check: CheckParse, Message: msg}, maskQuoted(msg))
			continue
		}
		an, err := parseSample(anonParsers[a.ss.p.Dir], &s, a.texts)
		if err != nil {
			msg := "the parser can't run its gates on the anonymized sample: " + err.Error()
			r.fail(AnonymizeReportEntry{Path: s.Path, Check: CheckParse, Message: msg}, maskQuoted(msg))
			continue
		}
		entry := AnonymizeReportEntry{Path: s.Path, Check: CheckParse, Expected: mapped, Output: an.Output}
		entry.setTexts(&s, sampleTexts(&s), a.texts)
		if !an.Passed || an.Output == nil {
			var rules []string
			for _, f := range append(append([]parser.Failure(nil), an.Failures...), an.Sample.Gate1.Failures...) {
				rules = append(rules, f.Rule)
			}
			if an.Sample.Gate2 != nil {
				for _, f := range an.Sample.Gate2.Failures {
					rules = append(rules, f.Rule)
				}
			}
			entry.Message = "the anonymized sample fails its gates (" + strings.Join(dedupe(rules), ", ") + "): anonymizing changes how the template reads it"
			r.fail(entry, entry.Message)
			continue
		}
		ds, err := parser.Compare(mapped, an.Output)
		if err != nil || len(ds) > 0 {
			entry.Differences = ds
			entry.Message = fmt.Sprintf("the anonymized sample doesn't parse to the approved output with the replaced values substituted (%d %s): anonymizing changes the parse", len(ds), plural(len(ds), "difference", "differences"))
			r.fail(entry, entry.Message+"; the local failure report has the differences")
			continue
		}
		a.output = an.Output
	}
	if r.refused() {
		return false
	}

	// The files.
	newFiles := map[string][]byte{}
	counts := map[string]int{}
	byDir := map[string][]string{}
	for _, a := range all {
		s := a.ss.s
		for i, f := range sampleTexts(&s) {
			if !bytes.Equal(a.texts[i].Data, f.Data) {
				newFiles[f.Path] = a.texts[i].Data
			}
		}
		if s.VersionEvidencePath != "" && !bytes.Equal(a.evidence, s.VersionEvidence) {
			newFiles[s.VersionEvidencePath] = a.evidence
		}
		if s.Expected != nil {
			data, err := parser.ApprovedOutput(a.output)
			if err != nil {
				msg := "can't write the approved output: " + err.Error()
				r.fail(AnonymizeReportEntry{Path: s.ExpectedPath, Check: CheckParse, Message: msg}, maskQuoted(msg))
				continue
			}
			if !bytes.Equal(data, s.Expected) {
				newFiles[s.ExpectedPath] = data
			}
		}
		counts[s.Path] = len(a.used)
		byDir[a.ss.p.Dir] = append(byDir[a.ss.p.Dir], s.Name)
	}
	if r.refused() {
		return false
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		p := anonParsers[dir]
		m, err := parser.MarkAnonymized(p.ManifestData, byDir[dir], AnonymizerRulesVersion)
		if err != nil {
			msg := err.Error()
			r.fail(AnonymizeReportEntry{Path: path.Join(dir, parser.ManifestFile), Check: CheckLoad, Message: msg}, maskQuoted(msg))
			continue
		}
		newFiles[path.Join(dir, parser.ManifestFile)] = m
		g, err := r.guardFile(dir, sampleFiles(dir, newFiles))
		if err != nil {
			msg := err.Error()
			r.fail(AnonymizeReportEntry{Path: path.Join(dir, FileName), Check: CheckLoad, Message: msg}, maskQuoted(msg))
			continue
		}
		if g != nil {
			newFiles[path.Join(dir, FileName)] = g
		}
	}
	if r.refused() {
		return false
	}

	// Self-check, step 2: the guard over the anonymized files.
	overlay := newOverlayFS(r.fsys, newFiles)
	var scope []string
	for _, a := range all {
		s := a.ss.s
		for _, p := range append(s.Files(), s.ExpectedPath, s.VersionEvidencePath) {
			if p != "" {
				scope = append(scope, p)
			}
		}
	}
	again, err := Scan(overlay, &Options{Paths: dedupe(scope)})
	if err != nil {
		msg := "the guard can't re-scan the anonymized files: " + err.Error()
		r.fail(AnonymizeReportEntry{Path: ".", Check: CheckRescan, Message: msg}, maskQuoted(msg))
		return false
	}
	if !again.Passed {
		// Re-run the finish step's view with values for the local report.
		withValues := r.rescanValues(overlay, dedupe(scope))
		for _, f := range again.Findings {
			msg := "after anonymizing, the guard still flags " + f.String() + ": accept it, or fix it by hand"
			e := AnonymizeReportEntry{Path: f.File, Check: CheckRescan, Message: msg}
			for _, w := range withValues {
				if w.File == f.File && w.Line == f.Line && w.Column == f.Column && w.Kind == f.Kind && w.Pointer == f.Pointer {
					e.Findings = append(e.Findings, w)
				}
			}
			r.fail(e, msg)
		}
		for _, p := range again.Problems {
			msg := "after anonymizing, the guard can't check: " + p.Message
			r.fail(AnonymizeReportEntry{Path: p.Path, Check: CheckRescan, Message: msg}, msg)
		}
		return false
	}

	// Done: the files, the originals, the samples.
	paths := make([]string, 0, len(newFiles))
	for p := range newFiles {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		r.res.Files = append(r.res.Files, parser.File{Path: p, Data: newFiles[p]})
		r.res.Changed = append(r.res.Changed, p)
		prev, err := fs.ReadFile(r.fsys, p)
		if err != nil {
			prev = nil
		}
		r.res.Originals = append(r.res.Originals, parser.File{Path: p, Data: prev})
	}
	for _, a := range all {
		r.res.Samples = append(r.res.Samples, AnonymizedSample{Parser: a.ss.p.Dir, Sample: a.ss.s.Name, Replaced: counts[a.ss.s.Path]})
	}
	sort.Slice(r.res.Samples, func(i, j int) bool {
		a, b := r.res.Samples[i], r.res.Samples[j]
		if a.Parser != b.Parser {
			return a.Parser < b.Parser
		}
		return a.Sample < b.Sample
	})
	return true
}

// parseSample runs p's gates on the sample s with texts in place of its
// own (sampleTexts' order): Parse for a single text, ParseInputs for a
// multi-input parser's set, each with the sample's expect-empty marks.
func parseSample(p *parser.Parser, s *parser.Sample, texts []parser.File) (*parser.ParseResult, error) {
	if s.Inputs == nil {
		return p.Parse(s.Name, texts[0].Data, &parser.ParseOptions{ExpectEmpty: s.Meta.ExpectEmpty.All})
	}
	set := make(map[string][]byte, len(s.Inputs))
	for i, in := range s.Inputs {
		set[in.Input] = texts[i].Data
	}
	return p.ParseInputs(s.Name, set, &parser.ParseOptions{ExpectEmptyInputs: s.Meta.ExpectEmpty.Inputs})
}

// setTexts records the sample s's texts before (orig) and after (anon,
// nil when there is none), as sampleTexts lists them, in the local report
// entry: Original and Anonymized for a single text, or by input for a
// multi-input parser's set (each capture's file is named for its input).
func (e *AnonymizeReportEntry) setTexts(s *parser.Sample, orig, anon []parser.File) {
	if s.Inputs == nil {
		e.Original = string(orig[0].Data)
		if anon != nil {
			e.Anonymized = string(anon[0].Data)
		}
		return
	}
	byInput := func(files []parser.File) map[string]string {
		out := make(map[string]string, len(files))
		for _, f := range files {
			out[strings.TrimSuffix(path.Base(f.Path), ".txt")] = string(f.Data)
		}
		return out
	}
	e.OriginalInputs = byInput(orig)
	if anon != nil {
		e.AnonymizedInputs = byInput(anon)
	}
}

// sampleFiles returns the anonymized samples, version evidence and approved
// outputs of a parser folder among the new files.
func sampleFiles(dir string, newFiles map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for p, data := range newFiles {
		if path.Base(p) == parser.ManifestFile || path.Base(p) == FileName {
			continue
		}
		if dir == "." || strings.HasPrefix(p, dir+"/") {
			out[p] = data
		}
	}
	return out
}

// guardFile returns the parser's guard.yaml with an entry of kind
// anonymized for each fake in each anonymized file (scope: that file), or
// nil when there is none to add.
func (r *anonRun) guardFile(dir string, files map[string][]byte) ([]byte, error) {
	gpath := path.Join(dir, FileName)
	gf := &GuardFile{FormatVersion: FormatVersion}
	if data, err := fs.ReadFile(r.fsys, gpath); err == nil {
		if gf, err = ParseFile(data); err != nil {
			return nil, fmt.Errorf("%s: %w", gpath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", gpath, err)
	}
	have := map[[3]string]bool{}
	for _, a := range gf.Accepted {
		have[[3]string{a.Scope, a.Kind, a.Value}] = true
	}
	added := false
	names := make([]string, 0, len(files))
	for p := range files {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		// Each fake, and each case variant of one written for a copy in
		// another case, the file holds: in originals order, a fake's
		// variants in caseVariants order.
		for _, fake := range r.fakesIn(files[p], strings.HasSuffix(p, ".json")) {
			k := [3]string{relTo(dir, p), KindAnonymized, fake}
			if have[k] {
				continue
			}
			have[k] = true
			added = true
			gf.Accepted = append(gf.Accepted, Acceptance{
				Value: fake, Kind: KindAnonymized, Scope: k[0],
				Reason:     fmt.Sprintf("Fake value made by the anonymizer (rules version %d).", AnonymizerRulesVersion),
				AcceptedBy: r.opts.By, AcceptedAt: r.opts.At,
			})
		}
	}
	if !added {
		return nil, nil
	}
	return gf.Encode()
}

// fakesIn returns the fakes (and case variants of them) a file holds, in
// its text or, for a JSON file, in a decoded string or key: each once, in
// the order of anonIndexes.fakes.
func (r *anonRun) fakesIn(data []byte, isJSON bool) []string {
	x := r.valueIndexes()
	found := map[int]bool{}
	add := func(v, _, _ int) { found[v] = true }
	x.fake.each(string(data), add)
	if isJSON {
		leaves, _ := walkJSON(data)
		for _, l := range leaves {
			x.fake.each(l.value, add)
		}
	}
	var out []string
	for _, v := range sortedKeys(found) {
		out = append(out, x.fakes[v])
	}
	return out
}

// sortedKeys returns the keys of m, in order.
func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// rescanValues runs the re-scan again and returns its unaccepted findings
// with their values, for the local failure report.
func (r *anonRun) rescanValues(fsys fs.FS, paths []string) []ReportFinding {
	// Scan's result drops values: scan by hand to keep them.
	s := &scanner{fsys: fsys, res: &Result{Problems: []parser.Problem{}}, limits: r.opts.Limits}
	selected := func(f string) bool {
		for _, p := range paths {
			if f == p {
				return true
			}
		}
		return false
	}
	files, err := s.walk(selected)
	if err != nil {
		return nil
	}
	s.loadAcceptances(files)
	byDir := map[string][]string{}
	for _, f := range files {
		if !selected(f) {
			continue
		}
		data, _ := fs.ReadFile(fsys, f)
		s.patternFile(f, data)
		if sampleOrEvidenceFile(f) {
			s.promptFindings(f, data)
			s.labelFindings(f, data)
		}
		if d := s.parserOf(f); d != "" {
			byDir[d] = append(byDir[d], f)
		}
	}
	for d, want := range byDir {
		s.fieldParser(d, want)
	}
	s.flushLabels()
	var out []ReportFinding
	for i := range s.findings {
		f := s.findings[i]
		if s.accepted(&f) {
			continue
		}
		out = append(out, ReportFinding{Finding: f, Value: f.value})
	}
	return out
}

func jsonOrNil(b []byte) json.RawMessage {
	if json.Valid(b) {
		return b
	}
	return nil
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// asnCounted reports whether an AS number value counts as a copy wherever
// it stands (HoldsCopy, the final check): plain digits, four or more. A
// shorter one ("7", "100") stands for too many other numbers, and an
// asdot one ("1.10") for a version.
func asnCounted(v string) bool {
	if len(v) < 4 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if !isDigit(v[i]) {
			return false
		}
	}
	return true
}

// asnContextRe is what comes right before an AS number standing in text:
//
//   - a BGP keyword: "remote-as", "local-as", "peer-as", "neighbor-as",
//     "router bgp", "autonomous-system", "asn", "as-number", the same
//     glued or in camelCase (NX-OS "localas", "neighboras"; "peerAs",
//     "remoteAs") and the field names of an approved output ("remote_as",
//     "peer_asn"); then any run of spaces and line breaks, quotes, ":",
//     "=", ">", "[", "{" and the word "data", up to asnSepMax characters, so
//     an XML element ("<peer-as>65001"), a padded column ("remote-as
//     65001") and Junos JSON ("peer-as" : [{"data" : "65001"}]) count;
//   - "AS" ("AS65001", "AS 65001", "AS-65001"), then at most a few spaces,
//     quotes, ":" or "=" on the same line: "as" is also an English word;
//   - "bgp" at the start of a line (Huawei VRP's "bgp 65001").
var asnContextRe = regexp.MustCompile(`(?i)(?:` +
	`(?:^|[^A-Za-z0-9])(?:asn|as[-_ ]?number|(?:remote|local|peer|neighbor|neighbour|bgp|origin)[-_]?asn?|router[ \t]{1,3}bgp|autonomous[-_ ]system)` +
	`(?:[\s"':=>\[{]|data){0,` + strconv.Itoa(asnSepMax) + `}` +
	`|(?:^|[^A-Za-z0-9])as-?[ \t"':=]{0,4}` +
	`|(?:\A|\n)[ \t]*bgp[ \t]+` +
	`)$`)

// asnSepMax is how many separator characters asnContextRe takes between a
// BGP keyword and its AS number.
const asnSepMax = 64

// asnContext reports whether the text before an AS number's place is "AS"
// or a BGP keyword (asnContextRe).
func asnContext(before string) bool {
	lo := max(0, len(before)-(asnSepMax+40))
	// Start the window at a word's start.
	for lo > 0 && lo < len(before) && isAlnum(before[lo-1]) {
		lo++
	}
	w := before[lo:]
	if lo > 0 {
		// Not the text's start, so not a line's start either.
		w = "\x00" + w
	}
	return asnContextRe.MatchString(w)
}

// holdsNumber reports whether text holds the digits n as an AS number of
// its own: not glued to another digit, not one part of a dotted or
// colon-separated number ("10.65001.1", "1:65001", an address or a time),
// and right after "AS" or a BGP keyword (asnContext: "AS65001",
// "remote-as 65001", "router bgp 65001"), so a counter, an MTU or a year
// that happens to be the same number isn't a copy of it.
func holdsNumber(text, n string) bool {
	return len(numberAt(text, n)) > 0
}

// numberAt returns where text holds the digits n as an AS number of its
// own (holdsNumber), as byte offsets.
func numberAt(text, n string) []int {
	var out []int
	for from := 0; ; {
		i := strings.Index(text[from:], n)
		if i < 0 {
			return out
		}
		s, e := from+i, from+i+len(n)
		from = s + 1
		if numberHere(text, s, e) {
			out = append(out, s)
		}
	}
}

// numberHere reports whether the number at text[s:e] is an AS number as
// numberAt counts one: not part of a longer number or an address, and
// after "AS" or a BGP keyword (asnContext).
func numberHere(text string, s, e int) bool {
	if s > 0 && isDigit(text[s-1]) || e < len(text) && isDigit(text[e]) {
		return false
	}
	if s >= 2 && (text[s-1] == '.' || text[s-1] == ':') && isHex(text[s-2]) {
		return false
	}
	if e+1 < len(text) && (text[e] == '.' || text[e] == ':') && isHex(text[e+1]) {
		return false
	}
	return asnContext(text[:s])
}
