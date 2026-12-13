package library

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/roc-ops/gottp/parser"
)

// KindTest is the kind of a TestResult document in the result format.
const KindTest = "test"

// InfoStamp is the Information kind for a parser last stamped by a
// different gottp version than the one running (or never stamped).
const InfoStamp = "stamp"

// TestOptions are Test's options. The zero value tests the whole library.
type TestOptions struct {
	// Paths selects what to test, each a platform,
	// "<platform>/<software_version>" or a parser id
	// ("<platform>/<software_version>/<command_stem>"), as the library's
	// view (Library.View) names them. Empty means the whole library.
	Paths []string
	// GottpVersion is the version of the gottp running the tests. A parser
	// whose stamp (its manifest's provenance.gottp_version) differs is
	// reported as information, never as a failure. Empty compares no
	// stamps. It is also the engine version each failing sample's
	// classification is judged with (parser.Classify): empty, no failure
	// is drift, and an engine change alone is no regression.
	GottpVersion string
	// Parallelism is how many parsers are checked at once; 0 or less means
	// runtime.GOMAXPROCS(0). It never changes the result.
	Parallelism int
	// Limits, when not nil, bound every parse the checks run (see
	// parser.Limits). A parse past a limit fails its sample.
	Limits *parser.Limits
	// SkipUnapproved reports a model-made parser no person has approved
	// (ModelMadeUnapproved) from its manifest alone, without running its
	// template: unapproved, with each of its samples unapproved and no
	// gate details, so the status and the counts are those of a run
	// without it. A front end that serves the result to the model that
	// made the template sets it: neither the run's time nor a limit's
	// error can then say anything of the samples. The default runs every
	// parser's checks, keeping the gates' details for the person who
	// approves it.
	SkipUnapproved bool
	// YANGDir, when not nil, is a module folder a person supplies for the
	// parsers bound to a standard YANG model: read after the library's
	// own yang/ folder (Library.SupplyModules), never written or
	// exported.
	YANGDirs []fs.FS
}

// TestResult is the outcome of a test run over a library: a check result
// for each selected parser that loaded, the library's problems, and
// information that isn't a failure. Results are sorted by parser path
// whatever the parallelism, so the same library gives the same result.
type TestResult struct {
	// Kind is KindTest.
	Kind string `json:"kind"`
	// FormatVersion is parser.ResultFormatVersion.
	FormatVersion int `json:"format_version"`
	// LibraryID is library.yaml's id; absent when library.yaml is broken.
	LibraryID string `json:"library_id,omitempty"`
	// LibraryDigest is the library digest of the very bytes the checks
	// read: the library is read once, into memory. Absent when it can't be
	// computed (a problem then says why).
	LibraryDigest string `json:"library_digest,omitempty"`
	// GottpVersion is TestOptions.GottpVersion, the version stamps were
	// compared with; absent when none was given.
	GottpVersion string `json:"gottp_version,omitempty"`
	// Paths is the selection, sorted; empty for the whole library.
	Paths []string `json:"paths"`
	// SelectionEmpty is true when Paths were given but no parser under
	// them was checked: there is none, or none that loads. Nothing was
	// checked that was asked for, so the run fails. A whole-library run is
	// never an empty selection, even over a library with no parsers.
	SelectionEmpty bool `json:"selection_empty"`
	// Passed is true when the library has no problem, every checked parser
	// passed (no sample failed and none is unapproved, and no parser is
	// model-made and unapproved), and the selection isn't empty.
	Passed  bool        `json:"passed"`
	Summary TestSummary `json:"summary"`
	// Parsers are the check results, sorted by parser path. Each carries
	// the library id and digest, as do its failure reports.
	Parsers []parser.CheckResult `json:"parsers"`
	// Problems are what makes the library broken: load problems (for the
	// whole library, whatever the selection) and parsers the checks
	// couldn't run on, sorted by path. Every parser that loaded was still
	// checked.
	Problems []parser.Problem `json:"problems"`
	// Information is what a person may want to act on but isn't a failure,
	// such as a stamp from another gottp version. Sorted by parser, then
	// kind.
	Information []Information `json:"information"`
	// Warnings are the library's load warnings (Library.Warnings), such
	// as a schema revision with no samples, sorted by path; absent when
	// there are none. A warning never fails the run.
	Warnings []parser.Problem `json:"warnings,omitempty"`
}

// TestSummary counts a test run. An unapproved sample counts as neither
// passed nor failed: it is counted on its own, and fails the run. So does
// a model-made parser no person has approved (ModelMadeUnapproved): it is
// counted in ParsersUnapproved, and its samples in SamplesUnapproved.
type TestSummary struct {
	Parsers           int `json:"parsers"`
	ParsersPassed     int `json:"parsers_passed"`
	ParsersFailed     int `json:"parsers_failed"`
	ParsersUnapproved int `json:"parsers_unapproved"`
	Samples           int `json:"samples"`
	SamplesPassed     int `json:"samples_passed"`
	SamplesFailed     int `json:"samples_failed"`
	SamplesUnapproved int `json:"samples_unapproved"`
	Problems          int `json:"problems"`
	Information       int `json:"information"`
	// ParserWarnings sums the checked parsers' gate 1 warnings
	// (CheckResult.Warnings), whether they passed or not. It is not
	// len(TestResult.Warnings): that is LibraryWarnings.
	ParserWarnings int `json:"parser_warnings"`
	// LibraryWarnings is len(TestResult.Warnings), the library's load
	// warnings.
	LibraryWarnings int `json:"library_warnings"`
	// ParsersPassedWithWarnings counts the parsers in ParsersPassed that
	// have a gate 1 warning.
	ParsersPassedWithWarnings int `json:"parsers_passed_with_warnings"`
}

// Information is a note on a parser that isn't a failure.
type Information struct {
	// Kind is InfoStamp.
	Kind string `json:"kind"`
	// Parser is the parser's library-relative path.
	Parser  string `json:"parser"`
	Message string `json:"message"`
	// Stamp is the gottp version the parser was last stamped by; absent
	// when it never was.
	Stamp string `json:"stamp,omitempty"`
	// GottpVersion is the version running the tests.
	GottpVersion string `json:"gottp_version,omitempty"`
}

// PathError is a selection path that names no platform, software
// version or parser of the library. It makes the invocation broken.
type PathError struct {
	Path   string
	Reason string
}

// PathHint is the form a selection path takes.
const PathHint = "a library-relative <platform>[/<software_version>[/<command_stem>]]"

func (e *PathError) Error() string {
	return fmt.Sprintf("%q: %s (want %s)", e.Path, e.Reason, PathHint)
}

// Test runs every test case of the selected parsers of the library at the
// root of fsys: for each parser, parser.Check (gate 1, gate 2 when it has a
// schema, and the exact compare of each sample's output with its approved
// output). It reads only and never writes. Each failing sample, and its
// failure report, is classified regression, drift or unknown
// ((*parser.Parser).Classify).
//
// A broken library doesn't stop the run: every parser that loads is
// checked, and the load problems are in the result's Problems. Test
// returns an error only for a selection path that isn't a folder of the
// library (a *PathError).
func Test(fsys fs.FS, opts *TestOptions) (*TestResult, error) {
	if opts == nil {
		opts = &TestOptions{}
	}
	// The library is read once: the checks and the digest see the same
	// bytes, even if the folder changes during the run.
	snap, digest, digestErr := snapshot(fsys)
	lib, loadErr := Load(snap)
	lib.SupplyModules(opts.YANGDirs...)
	paths, err := lib.commandSelection(opts.Paths)
	if err != nil {
		return nil, err
	}
	sel, err := selection(lib.selectable(), paths)
	if err != nil {
		return nil, err
	}
	res := &TestResult{
		Kind: KindTest, FormatVersion: parser.ResultFormatVersion,
		GottpVersion: opts.GottpVersion,
		Paths:        sel, Parsers: []parser.CheckResult{},
		Problems: []parser.Problem{}, Information: []Information{},
		LibraryDigest: digest,
	}
	err = loadErr
	if lib != nil && len(lib.Warnings) > 0 {
		res.Warnings = append([]parser.Problem{}, lib.Warnings...)
	}
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		for _, p := range le.Problems {
			res.Problems = append(res.Problems, *p)
		}
	case err != nil:
		res.Problems = append(res.Problems, parser.Problem{Path: ".", Message: err.Error()})
	}
	if lib != nil {
		res.LibraryID = lib.Config.ID
	}
	if digestErr != nil {
		res.Problems = append(res.Problems, parser.Problem{Path: ".", Message: "cannot compute the library digest: " + digestErr.Error()})
	}

	// Parsers under a broken platform.yaml are checked too: every parser
	// that loads is.
	var todo []*parser.Parser
	if lib != nil {
		for _, p := range append(append([]*parser.Parser(nil), lib.Parsers...), lib.unplaced...) {
			if selected(p.Dir, sel) {
				p.Limits = opts.Limits
				todo = append(todo, p)
			}
		}
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].Dir < todo[j].Dir })
	var run []*parser.Parser
	skipped := map[*parser.Parser]checked{}
	for _, p := range todo {
		if opts.SkipUnapproved && ModelMadeUnapproved(p.Manifest) {
			skipped[p] = unapprovedFromManifest(p)
		} else {
			run = append(run, p)
		}
	}
	ranChecks := checkAll(run, opts.Parallelism)
	checks := make([]checked, 0, len(todo))
	for _, p := range todo {
		if c, ok := skipped[p]; ok {
			checks = append(checks, c)
		} else {
			checks = append(checks, ranChecks[0])
			ranChecks = ranChecks[1:]
		}
	}
	for i, p := range todo {
		c := checks[i]
		if c.err != nil {
			res.Problems = append(res.Problems, parser.Problem{Path: p.Dir, Message: "the checks can't run: " + c.err.Error()})
			continue
		}
		if ModelMadeUnapproved(p.Manifest) {
			markUnapproved(c.res)
		}
		p.Classify(c.res, opts.GottpVersion)
		if lib.asm != nil {
			lib.asm.realCheck(c.res)
		}
		c.res.SetLibrary(res.LibraryID, res.LibraryDigest)
		res.Parsers = append(res.Parsers, *c.res)
		if opts.GottpVersion != "" {
			if info, ok := stampInfo(p, opts.GottpVersion); ok {
				res.Information = append(res.Information, info)
			}
		}
	}

	sort.SliceStable(res.Parsers, func(i, j int) bool { return res.Parsers[i].Parser.Path < res.Parsers[j].Parser.Path })
	sort.SliceStable(res.Problems, func(i, j int) bool {
		a, b := res.Problems[i], res.Problems[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
	sort.SliceStable(res.Information, func(i, j int) bool {
		a, b := res.Information[i], res.Information[j]
		if a.Parser != b.Parser {
			return a.Parser < b.Parser
		}
		return a.Kind < b.Kind
	})
	res.summarise()
	return res, nil
}

func (res *TestResult) summarise() {
	s := TestSummary{Parsers: len(res.Parsers), Problems: len(res.Problems), Information: len(res.Information), LibraryWarnings: len(res.Warnings)}
	for _, c := range res.Parsers {
		s.ParserWarnings += len(c.Warnings)
		switch {
		case c.Unapproved:
			s.ParsersUnapproved++
		case c.Passed:
			s.ParsersPassed++
			if len(c.Warnings) > 0 {
				s.ParsersPassedWithWarnings++
			}
		default:
			s.ParsersFailed++
		}
		for _, sr := range c.Samples {
			s.Samples++
			switch sr.Status {
			case parser.StatusPass:
				s.SamplesPassed++
			case parser.StatusUnapproved:
				s.SamplesUnapproved++
			default:
				s.SamplesFailed++
			}
		}
	}
	res.Summary = s
	res.SelectionEmpty = len(res.Paths) > 0 && s.Parsers == 0
	res.Passed = s.Problems == 0 && s.ParsersFailed == 0 && s.ParsersUnapproved == 0 && !res.SelectionEmpty
}

// ModelMadeUnapproved reports whether a parser's current template was
// generated (provenance.generator heuristic, model or hybrid: anything but
// human, and not edited by a person since: human_edited isn't true) and no
// person has approved it (provenance.accepted is empty: gottp approve sets
// it, and saving a generated parser clears it). Such a parser is reported
// as unapproved, never as passing or failing, until a person approves it.
// A heuristic template counts the same as a model's: every generated save
// needs a person's approval, so approved outputs from an earlier template
// never make it pass.
func ModelMadeUnapproved(m parser.Manifest) bool {
	pv := m.Provenance
	return pv.Generated() && !pv.HumanEdited && pv.Accepted == ""
}

// unapprovedFromManifest is the check result of a model-made, unapproved
// parser built from its manifest alone (TestOptions.SkipUnapproved): its
// template never runs. An allowlist version this gottp doesn't know is the
// error Check would give.
func unapprovedFromManifest(p *parser.Parser) checked {
	version := parser.LatestAllowlistVersion()
	if v := p.Manifest.Provenance.AllowlistVersion; v != nil {
		version = *v
	}
	if _, err := parser.TemplateAllowlist(version); err != nil {
		return checked{err: err}
	}
	c := &parser.CheckResult{
		Kind: parser.KindCheck, FormatVersion: parser.ResultFormatVersion,
		Parser:           p.Ref(),
		AllowlistVersion: version, Failures: []parser.Failure{}, Warnings: []parser.Failure{},
		Samples: []parser.SampleResult{}, Reports: []parser.FailureReport{},
	}
	for _, s := range p.Samples {
		c.Samples = append(c.Samples, parser.SampleResult{Sample: s.Name, Hardware: s.Meta.Hardware, Unapproved: s.ExpectedPath == "", Gate1: parser.StepResult{Failures: []parser.Failure{}}})
	}
	markUnapproved(c)
	return checked{res: c}
}

// markUnapproved turns a model-made, unapproved parser's check result into
// an unapproved one: no pass or fail for the parser or its samples, and no
// failure report. The gates' details stay, as evidence for the person who
// approves it.
func markUnapproved(c *parser.CheckResult) {
	c.Unapproved = true
	c.Passed = false
	c.Reports = []parser.FailureReport{}
	for i := range c.Samples {
		c.Samples[i].Status = parser.StatusUnapproved
	}
}

type checked struct {
	res *parser.CheckResult
	err error
}

// checkAll checks each parser, up to parallelism at once, and returns the
// results in the parsers' order.
func checkAll(ps []*parser.Parser, parallelism int) []checked {
	out := make([]checked, len(ps))
	if parallelism <= 0 {
		parallelism = runtime.GOMAXPROCS(0)
	}
	if parallelism > len(ps) {
		parallelism = len(ps)
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < parallelism; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				out[i] = checkOne(ps[i])
			}
		}()
	}
	for i := range ps {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

// checkOne checks one parser; a panic in the engine is that parser's
// problem, not the run's.
func checkOne(p *parser.Parser) (c checked) {
	defer func() {
		if r := recover(); r != nil {
			c = checked{err: fmt.Errorf("internal error: %v", r)}
		}
	}()
	res, err := p.Check()
	return checked{res: res, err: err}
}

func stampInfo(p *parser.Parser, running string) (Information, bool) {
	stamp := p.Manifest.Provenance.GottpVersion
	if stamp == running {
		return Information{}, false
	}
	info := Information{Kind: InfoStamp, Parser: p.Dir, Stamp: stamp, GottpVersion: running}
	if stamp == "" {
		info.Message = fmt.Sprintf("not stamped: no gottp version has vouched for this parser; this is gottp %s", running)
	} else {
		info.Message = fmt.Sprintf("last stamped by gottp %s; this is gottp %s", stamp, running)
	}
	return info, true
}

// selection checks the selection paths and returns them sorted, without
// duplicates.
func selection(fsys fs.FS, paths []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range paths {
		if err := checkPath(fsys, p); err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

func checkPath(fsys fs.FS, p string) error {
	if p == "" || p == "." || !fs.ValidPath(p) {
		return &PathError{p, "not a library path"}
	}
	parts := strings.Split(p, "/")
	if len(parts) > 3 {
		return &PathError{p, "not a platform, software version or parser folder"}
	}
	for _, part := range parts {
		if parser.CleanName(part) != part {
			return &PathError{p, fmt.Sprintf("%q is not a cleaned folder name", part)}
		}
	}
	fi, err := fs.Stat(fsys, p)
	if err != nil || !fi.IsDir() {
		return &PathError{p, "no such folder in the library"}
	}
	return nil
}

func selected(dir string, sel []string) bool {
	if len(sel) == 0 {
		return true
	}
	for _, s := range sel {
		if dir == s || strings.HasPrefix(dir, s+"/") {
			return true
		}
	}
	return false
}
