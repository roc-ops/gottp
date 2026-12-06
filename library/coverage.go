package library

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"sort"
	"sync"

	"github.com/roc-ops/gottp/parser"
)

// KindCoverage is the kind of a CoverageResult document in the result
// format.
const KindCoverage = "coverage"

// CoverageOptions are Coverage's options. The zero value covers the whole
// library.
type CoverageOptions struct {
	// Paths selects the parsers, as TestOptions.Paths does.
	Paths []string
	// Parallelism is how many parsers are read at once; 0 or less means
	// runtime.GOMAXPROCS(0). It never changes the result.
	Parallelism int
	// Limits, when not nil, bound every parse (see parser.Limits). A
	// sample whose parse goes past a limit is counted as not parsed.
	Limits *parser.Limits
	// SkipUnapproved reports a model-made parser no person has approved
	// (ModelMadeUnapproved) as unapproved, without running its template
	// or reading its samples, as TestOptions.SkipUnapproved does. Its
	// counts are left out of the summary.
	SkipUnapproved bool
}

// CoverageResult is what the selected parsers' samples exercise: a
// parser.Coverage for each parser that loaded, sorted by path, the
// library's problems, and a summary that adds up the parsers'. It holds
// sample names, line numbers and counts, never sample text.
type CoverageResult struct {
	// Kind is KindCoverage.
	Kind string `json:"kind"`
	// FormatVersion is parser.ResultFormatVersion.
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id,omitempty"`
	LibraryDigest string `json:"library_digest,omitempty"`
	// Paths is the selection, sorted; empty for the whole library.
	Paths []string `json:"paths"`
	// SelectionEmpty is true when Paths were given but no parser under
	// them was read.
	SelectionEmpty bool            `json:"selection_empty"`
	Summary        CoverageSummary `json:"summary"`
	// Parsers are the parsers' coverage, sorted by path.
	Parsers []parser.Coverage `json:"parsers"`
	// Problems are the library's load problems and the parsers whose
	// coverage can't be computed (their template doesn't compile), sorted
	// by path.
	Problems []parser.Problem `json:"problems"`
}

// CoverageSummary adds up the parsers' summaries: each count is the sum
// of theirs, and each percentage is of the sums. Unapproved parsers (see
// CoverageOptions.SkipUnapproved) are counted in Parsers and
// ParsersUnapproved only.
type CoverageSummary struct {
	Parsers           int `json:"parsers"`
	ParsersUnapproved int `json:"parsers_unapproved"`
	parser.CoverageSummary
}

// Coverage reports what the samples of the selected parsers of the
// library at the root of fsys exercise (parser.Parser.Coverage). It reads
// only and never writes.
//
// A broken library doesn't stop it: every parser that loads is read, and
// the load problems are in the result's Problems. It returns an error only
// for a selection path that isn't a folder of the library (a *PathError).
func Coverage(fsys fs.FS, opts *CoverageOptions) (*CoverageResult, error) {
	if opts == nil {
		opts = &CoverageOptions{}
	}
	snap, digest, digestErr := snapshot(fsys)
	lib, loadErr := Load(snap)
	paths, err := lib.commandSelection(opts.Paths)
	if err != nil {
		return nil, err
	}
	sel, err := selection(lib.selectable(), paths)
	if err != nil {
		return nil, err
	}
	res := &CoverageResult{
		Kind: KindCoverage, FormatVersion: parser.ResultFormatVersion,
		Paths: sel, Parsers: []parser.Coverage{}, Problems: []parser.Problem{},
		LibraryDigest: digest,
	}
	err = loadErr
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
	covs := coverAll(todo, opts.Parallelism, opts.SkipUnapproved)
	for i, p := range todo {
		c := covs[i]
		if c.err != nil {
			res.Problems = append(res.Problems, parser.Problem{Path: p.Dir, Message: "coverage can't be computed: " + c.err.Error()})
			continue
		}
		res.Parsers = append(res.Parsers, *c.cov)
		res.Summary.Parsers++
		if c.cov.Unapproved {
			res.Summary.ParsersUnapproved++
			continue
		}
		res.Summary.Add(c.cov.Summary)
	}
	res.Summary.SetPercents()
	res.SelectionEmpty = len(sel) > 0 && res.Summary.Parsers == 0
	sort.SliceStable(res.Problems, func(i, j int) bool {
		a, b := res.Problems[i], res.Problems[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
	return res, nil
}

type covered struct {
	cov *parser.Coverage
	err error
}

// coverAll computes each parser's coverage, up to parallelism at once, in
// the parsers' order.
func coverAll(ps []*parser.Parser, parallelism int, skipUnapproved bool) []covered {
	out := make([]covered, len(ps))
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
				out[i] = coverOne(ps[i], skipUnapproved)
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

// coverOne computes one parser's coverage; a panic in the engine is that
// parser's problem, not the run's.
func coverOne(p *parser.Parser, skipUnapproved bool) (c covered) {
	if skipUnapproved && ModelMadeUnapproved(p.Manifest) {
		return covered{cov: &parser.Coverage{Parser: p.Ref(), Unapproved: true, Inputs: []parser.InputCoverage{}, Leaves: []parser.LeafCoverage{}}}
	}
	defer func() {
		if r := recover(); r != nil {
			c = covered{err: fmt.Errorf("internal error: %v", r)}
		}
	}()
	cov, err := p.Coverage()
	return covered{cov: cov, err: err}
}
