package guard

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/parser"
)

// KindReduce is the kind of a ReduceResult document in the result format.
const KindReduce = "reduce"

// DefaultReduceBudget is the number of parses a reduction may run when
// ReduceOptions.Budget is 0.
const DefaultReduceBudget = 2000

// DefaultReduceName is the name a reduced sample gets when
// ReduceOptions.Name is empty.
const DefaultReduceName = "reduced"

// The reasons a reduction is refused (ReduceError.Check). A guard block is
// a *Blocked error instead (IsBlocked).
const (
	// ReduceCheckNoFailure: the input passes; there is nothing to reduce.
	ReduceCheckNoFailure = "no-failure"
	// ReduceCheckFingerprint: the fingerprint names no failure of the
	// input, or no fingerprint was given and the input has more than one.
	ReduceCheckFingerprint = "fingerprint"
	// ReduceCheckParserFailure: the failure is the parser's own (its
	// template or schema), which no sample shows.
	ReduceCheckParserFailure = "parser-failure"
	// ReduceCheckAnonymize: the anonymizer refused the reduced sample, or
	// the anonymized sample doesn't show the failure any more.
	ReduceCheckAnonymize = "anonymize"
	// ReduceCheckLeak: the anonymized sample would still hold a value the
	// guard finds in the input.
	ReduceCheckLeak = "leak"
)

// ReduceError is why Reduce refused: it returns no sample. Its message
// names no value.
type ReduceError struct {
	Check   string
	Message string
}

func (e *ReduceError) Error() string { return "reduce: " + e.Message }

// ReduceOptions are Reduce's options.
type ReduceOptions struct {
	// Parser is the parser's folder, relative to the root of the fs.FS
	// ("." for a standalone parser folder).
	Parser string
	// Name is the reduced sample's name (DefaultReduceName when empty): a
	// sample name the parser doesn't have.
	Name string
	// Text is a single-command parser's sample; Inputs a multi-input
	// parser's set of captures, one per declared input.
	Text   []byte
	Inputs map[string][]byte
	// ExpectEmpty and ExpectEmptyInputs mark the input as Parse and
	// ParseInputs take them (parser.ParseOptions).
	ExpectEmpty       bool
	ExpectEmptyInputs []string
	// Fingerprint picks the failure to reduce (Failure.Fingerprint). It
	// may be empty when the input has one failing fingerprint.
	Fingerprint string
	// Budget is the most parses the search may run, the first parse of
	// the whole input included; 0 is DefaultReduceBudget.
	Budget int
	// Key is the anonymizer key the fakes are made from (KeySize bytes).
	// nil makes a fresh random key for this one reduction, so its fakes
	// match no other run's.
	Key []byte
	// Limits, when not nil, bound every parse (parser.Limits).
	Limits *parser.Limits
}

// ReduceResult is a reduced, anonymized sample that reproduces a failure
// (Reduce). It holds the reduced sample and counts, never the text the
// reduction removed.
type ReduceResult struct {
	// Kind is KindReduce.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state, when
	// the caller sets them (SetLibrary).
	LibraryID     string           `json:"library_id,omitempty"`
	LibraryDigest string           `json:"library_digest,omitempty"`
	Parser        parser.ParserRef `json:"parser"`
	// Sample is the reduced sample's name.
	Sample string `json:"sample"`
	// Input is a single-command parser's reduced, anonymized sample, and
	// Inputs a multi-input parser's set (a dropped capture is "").
	Input  string            `json:"input,omitempty"`
	Inputs map[string]string `json:"inputs,omitempty"`
	// DroppedInputs are the inputs whose capture the failure doesn't need,
	// left empty, sorted.
	DroppedInputs []string `json:"dropped_inputs,omitempty"`
	// Failure is the failure the reduced sample reproduces, as its parse
	// reports it: the same fingerprint as the input's.
	Failure parser.Failure `json:"failure"`
	// LinesBefore and LinesAfter count the input's lines and the reduced
	// sample's (every capture's, for a set).
	LinesBefore int `json:"lines_before"`
	LinesAfter  int `json:"lines_after"`
	// ParseRuns is the number of parses the search ran; Budget its
	// budget. BudgetExhausted is true when the search wanted more: the
	// sample is the smallest reproduction found, not a minimal one.
	ParseRuns       int  `json:"parse_runs"`
	Budget          int  `json:"budget"`
	BudgetExhausted bool `json:"budget_exhausted"`
	// Report is the failure report of the reduced sample, with the
	// template and schema excerpts around the failure and no context
	// samples, approved output or classification.
	Report parser.FailureReport `json:"report"`

	// Files are the reduced sample as the parser would hold it: its
	// anonymized text (or captures), the parser's manifest with its entry
	// (marked anonymized) and the guard.yaml accepting the anonymizer's
	// fakes. OverlayFS(fsys, Files) is what the sample guard checked the
	// result against; a caller guarding the result again does it over
	// that. Reduce never writes them, and they are not meant to be.
	Files []parser.File `json:"-"`
}

// SetLibrary records the library the reduction ran over.
func (r *ReduceResult) SetLibrary(id, digest string) {
	r.LibraryID, r.LibraryDigest = id, digest
	r.Report.LibraryID, r.Report.LibraryDigest = id, digest
}

// Reduce cuts a failing sample of the parser at opts.Parser in fsys down
// to a small sample that still shows the same failure, anonymizes it and
// returns it, for filing in public or handing to a model. "The same
// failure" is the same fingerprint (parser.Failure.Fingerprint), which
// pins the rule and the template line or schema node by text; other
// failures may come and go.
//
// The search seeds from the failure's lines (alone, then with the lines
// the source map shows its groups matching), then runs delta debugging
// (ddmin) over lines, with the parser's gates as the test, one capture of
// a set after another: a capture the failure doesn't need is dropped
// (left empty). It stops when opts.Budget parses have run, returning the
// smallest reproduction found and saying so.
//
// The result is then anonymized with the anonymizer (Anonymize, the
// input's own values replaced in it too; in place of its self-check that
// the output stays the same, the fingerprint must still show), every word
// on a line no template line matches is replaced by a fake of its shape,
// vocabulary and template words kept (maskUnmatched), and it is parsed
// again to confirm the fingerprint still shows, checked for any value the guard finds in the
// input, and run through the sample guard (CheckOutput) with the fakes
// accepted. Any of these failing is an error and no sample: a
// *ReduceError, or a *Blocked error for a guard block. It never returns a
// sample that doesn't reproduce, nor one that isn't anonymized. It reads
// only and never writes.
func Reduce(fsys fs.FS, opts *ReduceOptions) (*ReduceResult, error) {
	if opts == nil {
		return nil, errors.New("reduce needs options")
	}
	key := opts.Key
	if key == nil {
		k, err := NewKey()
		if err != nil {
			return nil, err
		}
		key = k
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("reduce: the anonymizer key must be %d bytes", KeySize)
	}
	if opts.Budget < 0 {
		return nil, errors.New("reduce: the budget must be 0 (the default) or more")
	}
	budget := opts.Budget
	if budget == 0 {
		budget = DefaultReduceBudget
	}
	dir := path.Clean(strings.TrimPrefix(opts.Parser, "./"))
	if !fs.ValidPath(dir) {
		return nil, fmt.Errorf("reduce: %q is not a path relative to the root", opts.Parser)
	}
	p, err := parser.Load(fsys, dir)
	if err != nil {
		return nil, err
	}
	p.Limits = opts.Limits
	multi := p.Manifest.MultiInput()
	switch {
	case multi && opts.Inputs == nil:
		return nil, errors.New("reduce: a multi-input parser's sample is a set of captures: give Inputs")
	case !multi && opts.Inputs != nil:
		return nil, errors.New("reduce: a single-command parser's sample is one text: give Text")
	}
	name, err := reduceName(p, opts.Name)
	if err != nil {
		return nil, err
	}

	r := &reducer{p: p, name: name, multi: multi, budget: budget}
	r.try = r.shows
	if multi {
		r.popts = &parser.ParseOptions{ExpectEmptyInputs: opts.ExpectEmptyInputs}
		for _, n := range slices.Sorted(maps.Keys(opts.Inputs)) {
			r.caps = append(r.caps, newCapture(n, opts.Inputs[n]))
		}
	} else {
		r.popts = &parser.ParseOptions{ExpectEmpty: opts.ExpectEmpty}
		r.caps = []*capture{newCapture("", opts.Text)}
	}
	before := r.lines()

	// The whole input, with its source map for the seeds.
	r.runs++
	first, err := r.parse(r.texts(-1, nil), true)
	if err != nil {
		return nil, err
	}
	target, err := pickFailure(first, opts.Fingerprint)
	if err != nil {
		return nil, err
	}
	r.fp = target.Fingerprint
	r.search(target, first.SourceMap)
	if p.Limits.Exceeded() {
		return nil, errors.New("reduce: a parse ran past its limits")
	}

	// Anonymize the reduction, with the input's values found too.
	texts := r.texts(-1, nil)
	anonFiles, anonTexts, err := r.anonymize(fsys, key, texts, opts)
	if err != nil {
		return nil, err
	}
	res, err := r.parse(anonTexts, false)
	if err != nil {
		return nil, err
	}
	var got *parser.Failure
	for _, f := range sampleFailures(res) {
		if f.Fingerprint == r.fp {
			got = &f
			break
		}
	}
	if got == nil || res.Report == nil {
		return nil, &ReduceError{Check: ReduceCheckAnonymize, Message: "the anonymized sample doesn't show the failure any more: anonymizing changes how the template reads it, so there is no reduction to return"}
	}

	out := &ReduceResult{
		Kind: KindReduce, FormatVersion: parser.ResultFormatVersion, Parser: p.Ref(), Sample: name,
		Failure: *got, LinesBefore: before, LinesAfter: r.lines(), ParseRuns: r.runs, Budget: budget,
		BudgetExhausted: r.exhausted, Files: anonFiles,
	}
	if multi {
		out.Inputs = map[string]string{}
		for i, c := range r.caps {
			out.Inputs[c.input] = string(anonTexts[c.input])
			if len(c.keep) == 0 && len(c.lines) > 0 {
				out.DroppedInputs = append(out.DroppedInputs, r.caps[i].input)
			}
		}
	} else {
		out.Input = string(anonTexts[""])
	}
	rep := *res.Report
	rep.ContextSamples, rep.ApprovedOutput = nil, nil
	// The reduced sample is new and in no library's records, and no test
	// run judged it: it has no classification (parser.Classify), whatever
	// the sample it came from was classified as.
	rep.Classification = ""
	if got.TemplateLine > 0 {
		rep.TemplateExcerpt = parser.ExcerptAround(p.Template, got.TemplateLine)
	}
	if got.Validation != nil && len(p.Schema) > 0 {
		if n := parser.SchemaNodeLine(p.Schema, got.Validation); n > 0 {
			rep.SchemaExcerpt = parser.ExcerptAround(p.Schema, n)
		}
	}
	out.Report = rep

	// The guard, over the result as it leaves, with the fakes accepted.
	data, err := encodeJSON(out)
	if err != nil {
		return nil, err
	}
	if _, err := CheckOutputWithOptions(OverlayFS(fsys, anonFiles), "reduce", data, &Options{Limits: opts.Limits}); err != nil {
		return nil, err
	}
	return out, nil
}

// reduceName is the reduced sample's name: name, or DefaultReduceName (with
// a number when the parser has a sample of that name).
func reduceName(p *parser.Parser, name string) (string, error) {
	has := func(n string) bool {
		for _, s := range p.Samples {
			if s.Name == n || s.Name == n+"-input" {
				return true
			}
		}
		return false
	}
	if name != "" {
		if err := parser.CheckNewSampleName(name); err != nil {
			return "", fmt.Errorf("reduce: %w", err)
		}
		if has(name) {
			return "", fmt.Errorf("reduce: parser %s has a sample %s already: name the reduced sample otherwise", p.Dir, name)
		}
		return name, nil
	}
	name = DefaultReduceName
	for i := 2; has(name); i++ {
		name = DefaultReduceName + "-" + strconv.Itoa(i)
	}
	return name, nil
}

// pickFailure returns the sample failure of res with fingerprint fp, or
// with fp empty the one failing fingerprint.
func pickFailure(res *parser.ParseResult, fp string) (parser.Failure, error) {
	for _, f := range res.Failures {
		if fp != "" && f.Fingerprint == fp {
			return parser.Failure{}, &ReduceError{Check: ReduceCheckParserFailure, Message: fmt.Sprintf("failure %s (%s) is the parser's own, in its template or schema: no sample shows it, so there is nothing to reduce", fp, f.Rule)}
		}
	}
	own := sampleFailures(res)
	if fp != "" {
		for _, f := range own {
			if f.Fingerprint == fp {
				return f, nil
			}
		}
		return parser.Failure{}, &ReduceError{Check: ReduceCheckFingerprint, Message: fmt.Sprintf("the input has no failure with fingerprint %s%s", fp, listFingerprints(own))}
	}
	if len(own) == 0 {
		if len(res.Failures) > 0 {
			return parser.Failure{}, &ReduceError{Check: ReduceCheckParserFailure, Message: "the input fails only on the parser's own failures, in its template or schema: no sample shows them, so there is nothing to reduce"}
		}
		return parser.Failure{}, &ReduceError{Check: ReduceCheckNoFailure, Message: "the input passes its gates: there is no failure to reduce"}
	}
	for _, f := range own[1:] {
		if f.Fingerprint != own[0].Fingerprint {
			return parser.Failure{}, &ReduceError{Check: ReduceCheckFingerprint, Message: "the input has more than one failure: pick one by its fingerprint" + listFingerprints(own)}
		}
	}
	return own[0], nil
}

// listFingerprints lists the fingerprints of fs and their rules, each once.
func listFingerprints(fs []parser.Failure) string {
	var out []string
	for _, f := range fs {
		s := f.Fingerprint + " (" + f.Rule + ")"
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	sort.Strings(out)
	return ": " + strings.Join(out, ", ")
}

// sampleFailures are res's sample's own failures: gate 1, then gate 2.
func sampleFailures(res *parser.ParseResult) []parser.Failure {
	out := append([]parser.Failure(nil), res.Sample.Gate1.Failures...)
	if res.Sample.Gate2 != nil {
		out = append(out, res.Sample.Gate2.Failures...)
	}
	return out
}

// capture is one text being reduced: its lines, and the indexes of those
// kept so far.
type capture struct {
	input string // "" for a single-command parser's text
	lines []string
	// nl is true when the text ended with a newline.
	nl   bool
	keep []int
}

func newCapture(input string, text []byte) *capture {
	c := &capture{input: input}
	s := string(text)
	if s != "" {
		c.nl = strings.HasSuffix(s, "\n")
		c.lines = strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	for i := range c.lines {
		c.keep = append(c.keep, i)
	}
	return c
}

// text is c with only the lines keep.
func (c *capture) text(keep []int) []byte {
	if len(keep) == 0 {
		return []byte{}
	}
	parts := make([]string, len(keep))
	for i, k := range keep {
		parts[i] = c.lines[k]
	}
	s := strings.Join(parts, "\n")
	if c.nl {
		s += "\n"
	}
	return []byte(s)
}

type reducer struct {
	p     *parser.Parser
	name  string
	multi bool
	popts *parser.ParseOptions
	caps  []*capture
	fp    string

	budget, runs int
	exhausted    bool
	// try is the search's test: shows, or a test's own.
	try func(texts map[string][]byte) bool

	// overlay is the fs the anonymizer ran over: fsys with the reduced
	// sample and the input as samples of the parser.
	overlay fs.FS
}

func (r *reducer) lines() int {
	n := 0
	for _, c := range r.caps {
		n += len(c.keep)
	}
	return n
}

// texts are the captures' texts as kept, capture ci with keep instead
// (ci -1 for none), by input.
func (r *reducer) texts(ci int, keep []int) map[string][]byte {
	out := map[string][]byte{}
	for i, c := range r.caps {
		k := c.keep
		if i == ci {
			k = keep
		}
		out[c.input] = c.text(k)
	}
	return out
}

func (r *reducer) parse(texts map[string][]byte, sourceMap bool) (*parser.ParseResult, error) {
	o := *r.popts
	o.SourceMap = sourceMap
	if r.multi {
		return r.p.ParseInputs(r.name, texts, &o)
	}
	return r.p.Parse(r.name, texts[""], &o)
}

// test reports whether capture ci with only the lines keep still shows the
// failure. It counts against the budget, and past it is false.
func (r *reducer) test(ci int, keep []int) bool {
	if r.runs >= r.budget {
		r.exhausted = true
		return false
	}
	if r.p != nil && r.p.Limits.Exceeded() {
		return false
	}
	r.runs++
	return r.try(r.texts(ci, keep))
}

// shows reports whether texts show the failure.
func (r *reducer) shows(texts map[string][]byte) bool {
	res, err := r.parse(texts, false)
	if err != nil {
		return false
	}
	for _, f := range sampleFailures(res) {
		if f.Fingerprint == r.fp {
			return true
		}
	}
	return false
}

// search reduces the captures: the seeds, then each capture, the failure's
// first.
func (r *reducer) search(f parser.Failure, sm *parser.SourceMap) {
	// ci is the failure's capture; -1 when a set's failure names none
	// (no seed then, and every capture is reduced alike).
	ci := -1
	for i, c := range r.caps {
		if c.input == f.Input {
			ci = i
		}
	}
	if ci >= 0 {
		r.seed(ci, f, sm)
	}
	var order []int
	if ci >= 0 {
		order = append(order, ci)
	}
	for i := range r.caps {
		if i != ci {
			order = append(order, i)
		}
	}
	for _, i := range order {
		if r.exhausted {
			return
		}
		if r.multi && i != ci && len(r.caps[i].keep) > 0 && r.test(i, nil) {
			r.caps[i].keep = nil
			continue
		}
		r.caps[i].keep = r.ddmin(i, r.caps[i].keep)
	}
}

// seed tries the failure's own lines of capture ci, then those with their
// groups' lines (contextLines), as the starting point of the search.
func (r *reducer) seed(ci int, f parser.Failure, sm *parser.SourceMap) {
	c := r.caps[ci]
	var seed []int
	for _, l := range f.Lines {
		if l >= 1 && l <= len(c.lines) && !slices.Contains(seed, l-1) {
			seed = append(seed, l-1)
		}
	}
	if f.Validation != nil && f.Validation.Line >= 1 && f.Validation.Line <= len(c.lines) && !slices.Contains(seed, f.Validation.Line-1) {
		seed = append(seed, f.Validation.Line-1)
	}
	sort.Ints(seed)
	if len(seed) > 0 && len(seed) < len(c.keep) {
		if r.test(ci, seed) {
			c.keep = seed
		} else if ctx := contextLines(sm, c.input, seed, f); len(ctx) > len(seed) && len(ctx) < len(c.keep) && r.test(ci, ctx) {
			c.keep = ctx
		}
	}
}

// contextLines are seed and the lines of input the source map shows
// matched by a group that matched a seed line, or that the failure names.
func contextLines(sm *parser.SourceMap, input string, seed []int, f parser.Failure) []int {
	if sm == nil {
		return nil
	}
	norm := func(g string) string {
		g, _, _ = strings.Cut(g, "[")
		return strings.TrimRight(g, "*")
	}
	groups := map[string]bool{}
	if f.Validation != nil && f.Validation.Group != "" {
		groups[norm(f.Validation.Group)] = true
	}
	for _, in := range sm.Inputs {
		if in.Input != input {
			continue
		}
		for _, l := range in.Lines {
			if slices.Contains(seed, l.Line-1) {
				for _, m := range l.Matches {
					groups[norm(m.Group)] = true
				}
			}
		}
		out := append([]int(nil), seed...)
		for _, l := range in.Lines {
			for _, m := range l.Matches {
				if groups[norm(m.Group)] && !slices.Contains(out, l.Line-1) {
					out = append(out, l.Line-1)
				}
			}
		}
		sort.Ints(out)
		return out
	}
	return nil
}

// ddmin is delta debugging's minimizing algorithm over the lines items of
// capture ci: it returns a subset that still shows the failure and from
// which no single chunk at the finest split it reached can go, within the
// budget.
func (r *reducer) ddmin(ci int, items []int) []int {
	n := 2
	for len(items) >= 2 && !r.exhausted {
		chunks := split(items, n)
		reduced := false
		for _, ch := range chunks {
			if r.test(ci, ch) {
				items, n, reduced = ch, 2, true
				break
			}
		}
		if !reduced && n > 2 {
			for i := range chunks {
				comp := complement(chunks, i)
				if r.test(ci, comp) {
					items, n, reduced = comp, max(n-1, 2), true
					break
				}
			}
		}
		if !reduced {
			if n >= len(items) {
				break
			}
			n = min(2*n, len(items))
		}
	}
	if len(items) == 1 && !r.exhausted && r.test(ci, nil) {
		items = nil
	}
	return items
}

func split(items []int, n int) [][]int {
	var out [][]int
	size, rest := len(items)/n, len(items)%n
	at := 0
	for i := 0; i < n; i++ {
		k := size
		if i < rest {
			k++
		}
		out = append(out, items[at:at+k])
		at += k
	}
	return out
}

func complement(chunks [][]int, skip int) []int {
	var out []int
	for i, c := range chunks {
		if i != skip {
			out = append(out, c...)
		}
	}
	return out
}

// anonymize anonymizes the reduced texts as a new sample of the parser,
// with the input as another (ValuesFrom), so a value the guard finds only
// through the whole input is replaced too. It returns the anonymizer's
// files and the anonymized texts by input.
func (r *reducer) anonymize(fsys fs.FS, key []byte, texts map[string][]byte, opts *ReduceOptions) ([]parser.File, map[string][]byte, error) {
	p := r.p
	source := r.name + "-input"
	meta := parser.SampleMeta{SoftwareVersion: "unknown", VersionSource: "unknown"}
	srcMeta := meta
	if r.multi {
		if len(opts.ExpectEmptyInputs) > 0 {
			meta.ExpectEmpty.Inputs = slices.Sorted(slices.Values(opts.ExpectEmptyInputs))
		}
	} else {
		meta.ExpectEmpty.All = opts.ExpectEmpty
	}
	manifest, err := parser.AddSampleEntry(p.ManifestData, r.name, meta)
	if err == nil {
		manifest, err = parser.AddSampleEntry(manifest, source, srcMeta)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reduce: %w", err)
	}
	files := []parser.File{{Path: path.Join(p.Dir, parser.ManifestFile), Data: manifest}}
	samplePath := func(sample, input string) string {
		if input == "" {
			return path.Join(p.Dir, parser.SamplesDir, sample+".txt")
		}
		return path.Join(p.Dir, parser.SamplesDir, sample, input+".txt")
	}
	for _, c := range r.caps {
		files = append(files,
			parser.File{Path: samplePath(r.name, c.input), Data: texts[c.input]},
			parser.File{Path: samplePath(source, c.input), Data: c.text(allLines(c))})
	}
	r.overlay = OverlayFS(fsys, files)
	sel := samplePath(r.name, "")
	from := samplePath(source, "")
	if r.multi {
		sel, from = path.Join(p.Dir, parser.SamplesDir, r.name), path.Join(p.Dir, parser.SamplesDir, source)
	}
	reproduce := func(s *parser.Sample, texts []parser.File) string {
		byInput := map[string][]byte{}
		if s.Inputs == nil {
			byInput[""] = texts[0].Data
		} else {
			for i, in := range s.Inputs {
				byInput[in.Input] = texts[i].Data
			}
		}
		res, err := r.parse(byInput, false)
		if err != nil {
			return "the parser can't run its gates on the anonymized sample"
		}
		for _, f := range sampleFailures(res) {
			if f.Fingerprint == r.fp {
				return ""
			}
		}
		return "the anonymized sample doesn't show the failure any more: anonymizing changes how the template reads it"
	}
	ar, err := Anonymize(r.overlay, &AnonymizeOptions{
		Key: key, Paths: []string{sel}, ValuesFrom: []string{from},
		By: "gottp reduce", At: "1970-01-01T00:00:00Z", Limits: opts.Limits, reproduce: reproduce,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reduce: can't anonymize the reduced sample: %w", err)
	}
	if ar.Refused {
		var why []string
		for _, f := range ar.Failures {
			why = append(why, f.Check+": "+f.Message)
		}
		return nil, nil, &ReduceError{Check: ReduceCheckAnonymize, Message: "the anonymizer refused the reduced sample, so there is no reduction to return (" + strings.Join(dedupe(why), "; ") + ")"}
	}
	anon := map[string][]byte{}
	for _, c := range r.caps {
		anon[c.input] = texts[c.input]
		want := samplePath(r.name, c.input)
		for _, f := range ar.Files {
			if f.Path == want {
				anon[c.input] = f.Data
			}
		}
	}
	// The lines no template line matches: the anonymizer sees no value
	// in them but what the pattern layer finds, so every other word goes.
	if err := r.maskUnmatched(key, anon); err != nil {
		return nil, nil, err
	}
	// No value the guard finds in the input may stand in the result.
	var srcFiles []string
	for _, c := range r.caps {
		srcFiles = append(srcFiles, samplePath(source, c.input))
	}
	_, values, err := ScanValues(r.overlay, &Options{Paths: srcFiles, Limits: opts.Limits})
	if err != nil {
		return nil, nil, fmt.Errorf("reduce: the guard can't scan the input: %w", err)
	}
	for _, c := range r.caps {
		if leaks(string(anon[c.input]), values) {
			return nil, nil, &ReduceError{Check: ReduceCheckLeak, Message: "the anonymized sample would still hold a value the guard finds in the input, which the anonymizer didn't replace there (a value shorter than four characters, or all digits, is replaced only where the template captures it, and a reduced sample keeps lines it doesn't), so there is no reduction to return"}
		}
	}
	// The files a caller guards the result over: the reduced sample as
	// anonymized, the manifest with only its entry added (marked
	// anonymized) and the anonymizer's guard.yaml accepting the fakes.
	out, err := parser.AddSampleEntry(p.ManifestData, r.name, meta)
	if err == nil {
		out, err = parser.MarkAnonymized(out, []string{r.name}, AnonymizerRulesVersion)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reduce: %w", err)
	}
	result := []parser.File{{Path: path.Join(p.Dir, parser.ManifestFile), Data: out}}
	for _, c := range r.caps {
		result = append(result, parser.File{Path: samplePath(r.name, c.input), Data: anon[c.input]})
	}
	for _, f := range ar.Files {
		if path.Base(f.Path) == FileName {
			result = append(result, f)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, anon, nil
}

func allLines(c *capture) []int {
	out := make([]int, len(c.lines))
	for i := range out {
		out[i] = i
	}
	return out
}

// leaks reports whether text holds a copy of a value of values: as
// HoldsAnyCopy counts one, or, stricter than it, a value shorter than four
// characters or all digits standing on its own in any case (an AS number
// of fewer than four digits excepted: such a number is everywhere). The
// anonymizer replaces such a value only where it was found, and a reduced
// sample keeps lines the template doesn't capture.
func leaks(text string, values []FoundValue) bool {
	if HoldsAnyCopy(text, values) {
		return true
	}
	ft := newFoldText(text)
	for _, v := range values {
		if byValue(v.Value) || v.Kind == KindASN || v.Value == "" {
			continue
		}
		for _, m := range ft.matches(v.Value) {
			if bounded(text, m[0], m[1]) {
				return true
			}
		}
	}
	return false
}

// maskUnmatched rewrites, in place, every line of texts that no template
// line matches in their parse (its source map shows no match): each run of
// letters and digits on it becomes a fake of the same shape made from key
// (Anonymizer.word: a letter stays a letter of its case, a digit a digit,
// the length kept), unless it is a word of the vocabulary (commonWord, in
// any case) or a word of the template, which the report carries anyway.
// Punctuation and whitespace stay, so "edge-rtr-denver" fakes each part.
// What the pattern layer reads (addresses, MACs, emails, secrets, and a
// value after a label naming a sensitive variable) stays as the anonymizer
// left it: replaced, accepted, or never flagged. The
// fingerprint must still reproduce on the result; if not, it is a
// ReduceError and there is no sample.
func (r *reducer) maskUnmatched(key []byte, texts map[string][]byte) error {
	res, err := r.parse(texts, true)
	if err != nil {
		return err
	}
	if res.SourceMap == nil {
		// No output, so no source map: every line counts as unmatched.
		res.SourceMap = &parser.SourceMap{}
	}
	an, err := NewAnonymizer(key)
	if err != nil {
		return err
	}
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(string(r.p.Template), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) }) {
		words[w] = true
	}
	keep := func(w string) bool { return words[w] || commonWord(w) }
	changed := false
	for _, c := range r.caps {
		matched := map[int]bool{}
		for _, in := range res.SourceMap.Inputs {
			if in.Input != c.input {
				continue
			}
			for _, l := range in.Lines {
				if l.Matched || len(l.Matches) > 0 {
					matched[l.Line] = true
				}
			}
		}
		lines := strings.Split(string(texts[c.input]), "\n")
		for i, l := range lines {
			if matched[i+1] || strings.TrimSpace(l) == "" {
				continue
			}
			if m := an.maskLine(l, keep); m != l {
				lines[i], changed = m, true
			}
		}
		texts[c.input] = []byte(strings.Join(lines, "\n"))
	}
	if !changed {
		return nil
	}
	if !r.shows(texts) {
		return &ReduceError{Check: ReduceCheckAnonymize, Message: "the sample with the words of its unmatched lines replaced by fakes doesn't show the failure any more, so there is no reduction to return"}
	}
	return nil
}

// maskLine replaces each run of letters and digits of line that keep
// doesn't keep by a fake of its shape (word), leaving what the pattern
// layer reads (a label's value too), and addresses it never flags, as they
// are.
func (a *Anonymizer) maskLine(line string, keep func(string) bool) string {
	var spans [][2]int
	for _, h := range patternHits(line) {
		spans = append(spans, [2]int{h.col, h.col + len(h.value)})
	}
	// A value after a label (lineLabels) is the anonymizer's too.
	for _, h := range lineLabels(line) {
		spans = append(spans, [2]int{h.col, h.col + len(h.value)})
	}
	for _, re := range []*regexp.Regexp{ipv4Re, ipv6Re, macColonRe, macDashRe, macDottedRe, macHuaweiRe, emailRe} {
		for _, m := range re.FindAllStringIndex(line, -1) {
			if keptAddress(line[m[0]:m[1]]) {
				spans = append(spans, [2]int{m[0], m[1]})
			}
		}
	}
	inSpan := func(i int) int {
		for _, sp := range spans {
			if i >= sp[0] && i < sp[1] {
				return sp[1]
			}
		}
		return -1
	}
	var b strings.Builder
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		if w := string(run); keep(w) {
			b.WriteString(w)
		} else {
			b.WriteString(a.word(run, false))
		}
		run = run[:0]
	}
	for i := 0; i < len(line); {
		if end := inSpan(i); end > i {
			flush()
			b.WriteString(line[i:end])
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			run = append(run, r)
		} else {
			flush()
			b.WriteRune(r)
		}
		i += size
	}
	flush()
	return b.String()
}
