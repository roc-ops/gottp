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

// A test run checks a multi-input parser on the gates and the compare,
// like any other: the fixture's edge-1 passes and edge-2 has no approved
// output, so the parser fails as unapproved (and is unapproved when
// model-made); the rest of the library is tested as usual.
func TestTestChecksMultiInput(t *testing.T) {
	check := func(t *testing.T, f fstest.MapFS, opts *library.TestOptions, modelMade bool) {
		t.Helper()
		res, err := library.Test(f, opts)
		if err != nil {
			t.Fatal(err)
		}
		s := res.Summary
		// A person-made parser with an unapproved sample fails; a
		// model-made, unapproved one is unapproved, as are all its
		// samples.
		want := library.TestSummary{Parsers: 2, ParsersPassed: 1, ParsersFailed: 1, Samples: 3, SamplesPassed: 2, SamplesUnapproved: 1}
		if modelMade {
			want.ParsersFailed, want.ParsersUnapproved = 0, 1
			want.SamplesPassed, want.SamplesUnapproved = 1, 2
		}
		if res.Passed || !reflect.DeepEqual(s, want) || len(res.Problems) != 0 {
			t.Fatalf("summary = %+v, want %+v, problems %v", s, want, res.Problems)
		}
		c := res.Parsers[0]
		if c.Parser.Path != multiInputParser || c.Passed || len(c.Failures) != 0 || c.Unapproved != modelMade {
			t.Errorf("multi-input check = %+v", c)
		}
		if c.LibraryID == "" {
			t.Errorf("library not recorded")
		}
	}
	t.Run("person-made", func(t *testing.T) { check(t, multiInputFS(t), nil, false) })
	f := multiInputFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[m].Data), "  generator: human\n", "  generator: model\n  allowlist_version: 3\n", 1))}
	t.Run("model-made", func(t *testing.T) { check(t, f, nil, true) })

	// A routing failure fails the parser and every sample, with a report
	// carrying each sample set.
	f = multiInputFS(t)
	tm := multiInputParser + "/template.ttp"
	f[tm] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[tm].Data), ` input="version"`, "", 1))}
	res, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := res.Parsers[0]
	if res.Summary.ParsersFailed != 1 || c.Passed || len(c.Failures) != 2 || c.Failures[0].Rule != parser.RuleInputRouting || c.Failures[1].Rule != parser.RuleInputRouting || len(c.Reports) != 2 || len(c.Reports[0].Inputs) != 2 || c.Reports[0].LibraryID == "" {
		t.Errorf("check = %+v", c)
	}
}

// Stamp refuses a multi-input parser, which can't be approved yet, even
// when its test passes.
func TestStampRefusesMultiInput(t *testing.T) {
	f := multiInputFS(t)
	// Approve edge-2 by hand, so the test passes.
	f[multiInputParser+"/expected/edge-2.json"] = &fstest.MapFile{Data: []byte(`[{}, {"ver": {"version": "1.2(3)A"}}]`)}
	test, err := library.Test(f, &library.TestOptions{Paths: []string{multiInputParser}})
	if err != nil {
		t.Fatal(err)
	}
	if !test.Passed {
		t.Fatalf("test = %+v", test.Parsers)
	}
	res, err := library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9", Paths: []string{multiInputParser}})
	if !errors.Is(err, parser.ErrMultiInputUnsupported) || res != nil {
		t.Errorf("stamp = %+v, %v", res, err)
	}
	// The single-command parser alone still stamps.
	res, err = library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9", Paths: []string{singleParser}})
	if err != nil || res.Refused || len(res.Files) != 1 {
		t.Errorf("stamp single = %+v, %v", res, err)
	}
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
