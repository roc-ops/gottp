package library

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// personSteps is the list PersonSteps returns a copy of.
var personSteps = []string{
	"anonymize", "approve", "export bundle", "guard accept", "init",
	"parser new", "sample add", "stamp", "zip export", "zip import",
}

// PersonSteps returns the names of the engine operations only a person may
// take, sorted; each call returns a new copy, so a caller can't change the
// list. A front end that serves an LLM or any other automated caller, the
// MCP server first of all, must never offer them: approving output,
// vouching for a parser with a stamp, accepting a finding and releasing
// data are a person's decisions. The command line and the editor offer
// them, and the editor asks before it acts.
func PersonSteps() []string { return slices.Clone(personSteps) }

// IsPersonStep reports whether the named operation is a person step
// (PersonSteps), such as "approve" or "stamp".
func IsPersonStep(name string) bool { return slices.Contains(personSteps, name) }

// ErrNoSuchParser is returned by Approve for an id naming no parser of the
// library.
var ErrNoSuchParser = errors.New("no such parser")

// ApproveOptions are Approve's options; the sample comes from the id.
type ApproveOptions struct {
	// GottpVersion is the version of the gottp approving, stamped as
	// provenance.gottp_version. Required.
	GottpVersion string
	// Accepted is when the person approved, stamped as
	// provenance.accepted. Required.
	Accepted time.Time
	// YANGDir is TestOptions.YANGDir: a module folder a person supplies
	// for parsers bound to a standard YANG model. Never written.
	YANGDirs []fs.FS
}

// Approve is a person step (PersonSteps): never offer it over MCP.
//
// Approve runs (*parser.Parser).Approve on the parser, or the one sample,
// that id names in the library at the root of fsys: the gates, then, if
// they pass, the diff against the current approved output and the files
// to write (approved outputs and the stamped manifest), library-relative.
// It reads only and never writes. For a model-made template it warns
// about captured values the guard would miss (guard.CaptureWarnings), in
// the result's CaptureWarnings; a warning never blocks.
//
// The library must load cleanly: a broken library returns its
// *parser.LoadError and nothing is approved. An id naming no parser
// returns ErrNoSuchParser, and one naming no sample of it
// parser.ErrNoSuchSample.
func Approve(fsys fs.FS, id ID, opts ApproveOptions) (*parser.ApproveResult, error) {
	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	lib.SupplyModules(opts.YANGDirs...)
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	if p == nil {
		return nil, fmt.Errorf("%w %s", ErrNoSuchParser, id.ParserDir())
	}
	res, err := p.Approve(&parser.ApproveOptions{Sample: id.Sample, GottpVersion: opts.GottpVersion, Accepted: opts.Accepted})
	if err != nil {
		return nil, err
	}
	if res.Passed {
		// A model-made template's variable names decide what the guard
		// and the anonymizer find: warn about values they would miss.
		if res.CaptureWarnings, err = guard.CaptureWarnings(p, id.Sample); err != nil {
			return nil, err
		}
	}
	if res.Files, res.Changes, err = realChanges(snap, lib, res.Files, res.Changes, WritebackOptions{YANGDirs: opts.YANGDirs}); err != nil {
		return nil, err
	}
	res.SetLibrary(lib.Config.ID, digest)
	return res, nil
}
