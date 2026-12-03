package library

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/roc-ops/gottp/parser"
)

// KindStamp is the kind of a StampResult document in the result format.
const KindStamp = "stamp"

// StampOptions are Stamp's options.
type StampOptions struct {
	// Paths selects the parsers to stamp, as TestOptions.Paths does. Empty
	// means the whole library.
	Paths []string
	// GottpVersion is the version of the gottp stamping, written as each
	// parser's provenance.gottp_version. Required.
	GottpVersion string
	// Parallelism is TestOptions.Parallelism.
	Parallelism int
}

// StampResult is the outcome of Stamp: the test run it rests on and, when
// that passed, the manifests to write.
type StampResult struct {
	// Kind is KindStamp.
	Kind string `json:"kind"`
	// FormatVersion is parser.ResultFormatVersion.
	FormatVersion int `json:"format_version"`
	// GottpVersion is StampOptions.GottpVersion.
	GottpVersion string `json:"gottp_version"`
	// Refused is true when the test run didn't pass (a check failed, a
	// sample is unapproved, the library is broken or the selection is
	// empty), so nothing is stamped and Files is empty.
	Refused bool `json:"refused"`
	// Test is the test run over the selection, with the same paths and
	// gottp version.
	Test *TestResult `json:"test"`
	// Changes are the manifests of the parsers whose stamp changes, sorted
	// by path; empty when Refused.
	Changes []parser.Change `json:"changes"`
	// Current are the selected parsers already stamped with GottpVersion,
	// sorted; nothing is written for them.
	Current []string `json:"current"`
	// Files are the manifests to write, in Changes' order.
	Files []parser.File `json:"-"`
}

// Stamp is a person step (PersonSteps): never offer it over MCP.
//
// Stamp re-stamps the selected parsers of the library at the root of fsys
// with opts.GottpVersion, after a test run (Test) over the same selection
// shows that every test case still passes unchanged. If anything fails (a
// check, an unapproved sample, a library problem, or a selection with no
// parser), it refuses and returns no file. Otherwise it returns the
// manifest of each parser whose provenance.gottp_version differs, with only
// that value changed (parser.StampManifest): the accepted time stays, as
// no output is newly approved. It reads the library once and never writes.
//
// It returns an error for a selection path that isn't a folder of the
// library (a *PathError), or when there is no version to stamp.
func Stamp(fsys fs.FS, opts *StampOptions) (*StampResult, error) {
	if opts == nil || opts.GottpVersion == "" {
		return nil, errors.New("stamp needs the gottp version to stamp")
	}
	// The manifests written are the very ones the test run checked.
	snap, _, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	test, err := Test(snap, &TestOptions{Paths: opts.Paths, GottpVersion: opts.GottpVersion, Parallelism: opts.Parallelism})
	if err != nil {
		return nil, err
	}
	res := &StampResult{
		Kind: KindStamp, FormatVersion: parser.ResultFormatVersion, GottpVersion: opts.GottpVersion,
		Test: test, Changes: []parser.Change{}, Current: []string{},
	}
	// A multi-input parser can't be approved yet (#477), so it can't be
	// stamped either, whatever its test says.
	for _, c := range test.Parsers {
		if c.Parser.Name != "" {
			return nil, fmt.Errorf("%s: %w", c.Parser.Path, parser.ErrMultiInputUnsupported)
		}
	}
	if !test.Passed {
		res.Refused = true
		return res, nil
	}
	for _, c := range test.Parsers {
		dir := c.Parser.Path
		path := join(dir, parser.ManifestFile)
		data, err := fs.ReadFile(snap, path)
		if err != nil {
			return nil, err
		}
		m, err := parser.ParseManifest(data)
		if err != nil {
			return nil, err
		}
		if m.Provenance.GottpVersion == opts.GottpVersion {
			res.Current = append(res.Current, dir)
			continue
		}
		stamped, err := parser.StampManifest(data, opts.GottpVersion, "")
		if err != nil {
			return nil, err
		}
		res.Changes = append(res.Changes, parser.Change{Path: path, Status: parser.ChangeChanged, Previous: string(data), Data: string(stamped)})
		res.Files = append(res.Files, parser.File{Path: path, Data: stamped})
	}
	return res, nil
}
