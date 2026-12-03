package library_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const (
	multiInputLibrary = "../testdata/multi-input-library"
	multiInputParser  = "example-os/1-2-3-a/interfaces-with-version"
	singleParser      = "example-os/1-2-3-a/show-version"
)

// multiInputFS reads the multi-input fixture library into memory, so a test
// can change it.
func multiInputFS(t *testing.T) fstest.MapFS {
	t.Helper()
	src := os.DirFS(multiInputLibrary)
	f := fstest.MapFS{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, p)
		f[p] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLoadLibraryWithMultiInputParser(t *testing.T) {
	lib, err := library.Load(multiInputFS(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(lib.Parsers) != 2 || lib.Parsers[0].Dir != multiInputParser || lib.Parsers[1].Dir != singleParser {
		t.Fatalf("parsers = %v", lib.Parsers)
	}
	if !lib.Parsers[0].Manifest.MultiInput() || lib.Parsers[1].Manifest.MultiInput() {
		t.Errorf("kinds wrong")
	}
	if lib.Config.FormatVersion != library.FormatVersion || library.FormatVersion != 1 {
		t.Errorf("library.yaml format_version = %d", lib.Config.FormatVersion)
	}
}

// A test run counts a multi-input parser as failed, never passed or
// approved, and its samples as failed; the rest of the library is tested
// as usual.
func TestTestCountsMultiInputAsFailed(t *testing.T) {
	check := func(t *testing.T, f fstest.MapFS, opts *library.TestOptions) {
		t.Helper()
		res, err := library.Test(f, opts)
		if err != nil {
			t.Fatal(err)
		}
		s := res.Summary
		if res.Passed || s.Parsers != 2 || s.ParsersPassed != 1 || s.ParsersFailed != 1 || s.ParsersUnapproved != 0 || s.SamplesFailed != 2 || s.SamplesPassed != 1 || s.SamplesUnapproved != 0 || len(res.Problems) != 0 {
			t.Fatalf("summary = %+v, problems %v", s, res.Problems)
		}
		c := res.Parsers[0]
		if c.Parser.Path != multiInputParser || c.Unapproved || c.Passed || c.Failures[0].Rule != parser.RuleMultiInputUnsupported {
			t.Errorf("multi-input check = %+v", c)
		}
		if c.LibraryID == "" || c.Reports[0].LibraryID == "" {
			t.Errorf("library not recorded")
		}
	}
	t.Run("person-made", func(t *testing.T) { check(t, multiInputFS(t), nil) })
	// A model-made, unapproved multi-input parser still fails: it is never
	// shown as merely unapproved.
	f := multiInputFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[m].Data), "  generator: human\n", "  generator: model\n  allowlist_version: 2\n", 1))}
	t.Run("model-made", func(t *testing.T) { check(t, f, nil) })
	t.Run("model-made, skip unapproved", func(t *testing.T) { check(t, f, &library.TestOptions{SkipUnapproved: true}) })
}

// An unknown parser format version fails only that parser: the rest of the
// library loads.
func TestUnknownParserFormatVersionFailsOnlyThatParser(t *testing.T) {
	f := multiInputFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[m].Data), "format_version: 2", "format_version: 3", 1))}
	lib, err := library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || len(le.Problems) != 1 || le.Problems[0].Path != m || !strings.Contains(le.Problems[0].Message, "format_version 3") {
		t.Fatalf("err = %v", err)
	}
	if len(lib.Parsers) != 1 || lib.Parsers[0].Dir != singleParser {
		t.Errorf("parsers = %v", lib.Parsers)
	}
}

// A zip export can't carry a multi-input parser's samples: the guard
// blocks them, and the anonymizer refuses them.
func TestExportZipBlocksMultiInputSamples(t *testing.T) {
	f := multiInputFS(t)
	res, err := library.ExportZip(f, nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Zip != nil || res.Passed {
		t.Fatalf("export without key: err %v", err)
	}
	found := false
	for _, p := range res.Guard.Problems {
		if p.Path == multiInputParser+"/samples/edge-1/interfaces.txt" && p.Message == guard.MultiInputMessage {
			found = true
		}
	}
	if !found {
		t.Errorf("no multi-input problem: %+v", res.Guard.Problems)
	}
	res, err = library.ExportZip(f, &library.ZipOptions{Key: make([]byte, 32), By: "tester", At: "2026-12-03T10:00:00Z"})
	if _, blocked := guard.IsBlocked(err); !blocked || res.Zip != nil || res.Anonymize == nil || !res.Anonymize.Refused {
		t.Fatalf("export with key: err %v, result %+v", err, res)
	}
}

// The library digest and the zip round trip hold sample folders like any
// other files.
func TestDigestCoversCaptures(t *testing.T) {
	f := multiInputFS(t)
	before, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	p := multiInputParser + "/samples/edge-1/version.txt"
	f[p] = &fstest.MapFile{Data: append(append([]byte{}, f[p].Data...), 'x')}
	after, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Error("a capture's change leaves the digest as it was")
	}
}

// A zip holding sample folders reads back and loads: the zip format holds
// a multi-input parser like any other files.
func TestReadZipWithSampleFolders(t *testing.T) {
	f := multiInputFS(t)
	var names []string
	for p := range f {
		names = append(names, p)
	}
	sort.Strings(names)
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, p := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: p, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f[p].Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zfs, err := library.ReadZip(b.Bytes(), nil)
	if err != nil {
		t.Fatalf("ReadZip: %v", err)
	}
	lib, err := library.Load(zfs)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(lib.Parsers) != 2 || len(lib.Parsers[0].Samples[0].Inputs) != 2 {
		t.Fatalf("parsers = %v", lib.Parsers)
	}
	want, _ := library.Digest(f)
	if got, _ := library.Digest(zfs); got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
}

// A multi-input parser with a schema.yang is left out of its platform's
// schema bundle, listed with SkipMultiInput, rather than blocking it.
func TestExportBundleSkipsMultiInputParser(t *testing.T) {
	f := multiInputFS(t)
	f[multiInputParser+"/schema.yang"] = &fstest.MapFile{Data: []byte("module interfaces-with-version {\n  yang-version 1.1;\n  namespace \"urn:example:interfaces-with-version\";\n  prefix iwv;\n}\n")}
	res := mustExport(t, f, exportOpts("example-os"))
	want := []library.BundleSkipped{
		{Parser: multiInputParser, Reason: library.SkipMultiInput},
		{Parser: singleParser, Reason: library.SkipNoSchema},
	}
	if got := res.Platforms[0].Skipped; !reflect.DeepEqual(got, want) {
		t.Errorf("skipped %+v, want %+v", got, want)
	}
}
