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

// Approve then stamp a multi-input parser on the fixture library: one
// approved output per sample set, a test run that passes on the written
// files, and a stamp that changes only gottp_version.
func TestApproveAndStampMultiInput(t *testing.T) {
	f := multiInputFS(t)
	res, err := library.Approve(f, mustID(t, multiInputParser), library.ApproveOptions{GottpVersion: "v9.9.8", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	fitsResultSchema(t, res)
	// edge-1's approved output is already in approve's layout.
	want := []string{multiInputParser + "/expected/edge-2.json", multiInputParser + "/manifest.yaml"}
	if !res.Passed || !reflect.DeepEqual(filePaths(res.Files), want) || res.CaptureWarnings != nil {
		t.Fatalf("approve = %+v, files %v", res, filePaths(res.Files))
	}
	applyFiles(f, res.Files)
	test, err := library.Test(f, &library.TestOptions{Paths: []string{multiInputParser}, GottpVersion: "v9.9.8"})
	if err != nil || !test.Passed {
		t.Fatalf("test after approve = %+v, %v", test, err)
	}

	before := string(f[multiInputParser+"/manifest.yaml"].Data)
	st, err := library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9", Paths: []string{multiInputParser}})
	if err != nil {
		t.Fatal(err)
	}
	fitsResultSchema(t, st)
	if st.Refused || len(st.Files) != 1 || st.Files[0].Path != multiInputParser+"/manifest.yaml" {
		t.Fatalf("stamp = %+v", st)
	}
	after := string(st.Files[0].Data)
	if strings.Replace(before, "gottp_version: v9.9.8", "gottp_version: v9.9.9", 1) != after {
		t.Errorf("stamp changed more than gottp_version:\n%s\n---\n%s", before, after)
	}
	applyFiles(f, st.Files)
	if st, err = library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9"}); err != nil || st.Refused || len(st.Files) != 1 || !reflect.DeepEqual(st.Current, []string{multiInputParser}) {
		t.Errorf("stamp whole library = %+v, %v", st, err)
	}
}

// Stamp refuses a multi-input parser whose test doesn't pass (here, edge-2
// is unapproved), as any other.
func TestStampRefusesFailingMultiInput(t *testing.T) {
	f := multiInputFS(t)
	st, err := library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9", Paths: []string{multiInputParser}})
	if err != nil || !st.Refused || len(st.Files) != 0 {
		t.Errorf("stamp = %+v, %v", st, err)
	}
}

// A generated multi-input parser's approval warns about captured values
// the guard would miss in any capture of the set; the warning names the
// variable, never the value.
func TestApproveMultiInputCaptureWarnings(t *testing.T) {
	f := multiInputFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[m].Data), "  generator: human\n", "  generator: model\n  allowlist_version: 3\n", 1))}
	f[multiInputParser+"/samples/edge-1/version.txt"] = &fstest.MapFile{Data: []byte("Example OS Software, Version 1.2(3)A\nlab-rtr7 uptime is 3 days\n")}
	res, err := library.Approve(f, mustID(t, multiInputParser+"/samples/edge-1"), library.ApproveOptions{GottpVersion: "v9.9.8", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || !reflect.DeepEqual(res.CaptureWarnings, []parser.CaptureWarning{{Variable: "ver.dev", Kind: "hostname"}}) {
		t.Errorf("approve = %+v, warnings %+v", res, res.CaptureWarnings)
	}
}

// AddSample adds a sample set to a multi-input parser in the library: the
// captures and the manifest, which loads with the new set.
func TestAddSampleMultiInputInALibrary(t *testing.T) {
	f := multiInputFS(t)
	res, err := library.AddSample(f, mustID(t, multiInputParser), &parser.AddSampleRequest{
		Name:            "edge-3",
		Inputs:          map[string][]byte{"interfaces": []byte("Gi0/2 203.0.113.5 up\r\n"), "version": []byte("Example OS Software, Version 1.2(3)A\r\n")},
		SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput, VersionInput: "version",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{multiInputParser + "/manifest.yaml", multiInputParser + "/samples/edge-3/interfaces.txt", multiInputParser + "/samples/edge-3/version.txt"}
	if !reflect.DeepEqual(res.Paths, want) || res.Sample != "edge-3" {
		t.Fatalf("add = %+v", res)
	}
	applyFiles(f, res.Files)
	lib, err := library.Load(f)
	if err != nil || len(lib.Parsers[0].Samples) != 3 {
		t.Fatalf("load: %v", err)
	}
	// A capture file that exists already (a stray one) is refused.
	f = multiInputFS(t)
	f[multiInputParser+"/samples/edge-3/interfaces.txt"] = &fstest.MapFile{Data: []byte("x\n")}
	if _, err := library.AddSample(f, mustID(t, multiInputParser), &parser.AddSampleRequest{
		Name: "edge-3", Inputs: map[string][]byte{"interfaces": []byte("x\n"), "version": []byte("x\n")},
		SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown,
	}); err == nil {
		t.Error("a stray sample folder: no error")
	}
}

// NewParser makes a multi-input parser: format_version 2, name, inputs,
// the template and an optional first sample set.
func TestNewParserMultiInput(t *testing.T) {
	f := multiInputFS(t)
	tmpl := "<group name=\"arp*\" input=\"arp\">\n{{ ip }} {{ mac }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n</group>\n"
	req := func() *library.NewParserRequest {
		return &library.NewParserRequest{
			Platform: "Example OS", SoftwareVersion: "1.2(3)A", Name: "arp with version",
			Inputs:   map[string]string{"arp": "show arp", "version": "show version"},
			Template: tmpl, Created: stampAt,
		}
	}
	res, err := library.NewParser(f, req())
	if err != nil {
		t.Fatal(err)
	}
	dir := "example-os/1-2-3-a/arp-with-version"
	if res.Parser != dir || !reflect.DeepEqual(res.Paths, []string{dir + "/manifest.yaml", dir + "/template.ttp"}) {
		t.Fatalf("new = %+v", res)
	}
	wantManifest := "format_version: 2\nplatform: Example OS\nsoftware_version: 1.2(3)A\nname: arp with version\ncommand_stem: arp-with-version\ninputs:\n  arp: show arp\n  version: show version\nprovenance:\n  generator: human\n  created: 2026-12-02T09:30:00Z\n"
	if got := string(res.Files[0].Data); got != wantManifest {
		t.Errorf("manifest =\n%s\nwant\n%s", got, wantManifest)
	}

	// With a first sample set.
	r := req()
	r.Sample = &parser.AddSampleRequest{
		Name:            "lab-1",
		Inputs:          map[string][]byte{"arp": {}, "version": []byte("Example OS Software, Version 1.2(3)A\n")},
		SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput, VersionInput: "version", ExpectEmptyInputs: []string{"arp"},
	}
	res, err = library.NewParser(f, r)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{dir + "/manifest.yaml", dir + "/samples/lab-1/arp.txt", dir + "/samples/lab-1/version.txt", dir + "/template.ttp"}
	if !reflect.DeepEqual(res.Paths, want) || res.Sample != "lab-1" {
		t.Fatalf("new with a sample = %+v", res)
	}
	applyFiles(f, res.Files)
	test, err := library.Test(f, &library.TestOptions{Paths: []string{dir}})
	if err != nil || test.Summary.SamplesUnapproved != 1 || test.Summary.SamplesFailed != 0 {
		t.Errorf("test the new parser = %+v, %v", test.Summary, err)
	}

	// Refusals.
	cases := map[string]struct {
		change func(r *library.NewParserRequest)
		want   string
	}{
		"command and name":     {func(r *library.NewParserRequest) { r.Command = "show arp" }, "not both"},
		"no name":              {func(r *library.NewParserRequest) { r.Name = "" }, "needs a name"},
		"one input":            {func(r *library.NewParserRequest) { r.Inputs = map[string]string{"arp": "show arp"} }, "at least 2 inputs"},
		"name is a command":    {func(r *library.NewParserRequest) { r.Name = "Show  ARP" }, "the cleaned form of its own input arp's command"},
		"same command twice":   {func(r *library.NewParserRequest) { r.Inputs["version"] = "show  ARP" }, "same command once cleaned"},
		"bad input name":       {func(r *library.NewParserRequest) { r.Inputs["Ver"] = "show ver" }, `input name "Ver"`},
		"control in a command": {func(r *library.NewParserRequest) { r.Inputs["arp"] = "show\tarp" }, "control character"},
		"name has no letter":   {func(r *library.NewParserRequest) { r.Name = "--" }, "name \"--\" has no letter"},
		"exists":               {func(r *library.NewParserRequest) { r.Name = "Interfaces With Version" }, "exists already"},
		"routing": {func(r *library.NewParserRequest) {
			r.Inputs = map[string]string{"arp": "show arp", "ver": "show version"}
		}, ""},
		"bad sample": {func(r *library.NewParserRequest) {
			r.Sample = &parser.AddSampleRequest{Name: "lab-1", Inputs: map[string][]byte{"arp": []byte("x\n")}, SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown}
		}, "capture of version is missing"},
	}
	for name, c := range cases {
		r := req()
		c.change(r)
		_, err := library.NewParser(multiInputFS(t), r)
		if c.want == "" {
			// A template that routes to an undeclared input still makes
			// a parser: gate 1's input-routing reports it in the check.
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	// A single-command parser takes no first sample.
	if _, err := library.NewParser(multiInputFS(t), &library.NewParserRequest{
		Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show arp", Template: tmpl, Created: stampAt,
		Sample: &parser.AddSampleRequest{Name: "x"},
	}); err == nil {
		t.Error("single-command parser with a sample: no error")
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

// A zip export takes a multi-input parser's samples through the guard as
// any other's: the fixture's sets pass; a private address in one capture
// blocks the zip, and with a key the anonymized copy replaces it.
func TestExportZipMultiInputSamples(t *testing.T) {
	f := multiInputFS(t)
	res, err := library.ExportZip(f, nil)
	if err != nil || !res.Passed || res.Zip == nil {
		t.Fatalf("export of the fixture: %v %+v", err, res.Guard)
	}
	capture := multiInputParser + "/samples/edge-1/interfaces.txt"
	if !slicesContains(res.Files, capture) {
		t.Errorf("the zip lacks %s: %v", capture, res.Files)
	}

	f[capture].Data = bytes.Replace(f[capture].Data, []byte("192.0.2.1"), []byte("10.20.30.40"), 1)
	exp := multiInputParser + "/expected/edge-1.json"
	f[exp].Data = bytes.Replace(f[exp].Data, []byte("192.0.2.1"), []byte("10.20.30.40"), 1)
	res, err = library.ExportZip(f, nil)
	if _, blocked := guard.IsBlocked(err); !blocked || res.Zip != nil || res.Passed {
		t.Fatalf("export without key: err %v", err)
	}
	if len(res.Guard.Findings) != 2 || res.Guard.Findings[0].File != exp || res.Guard.Findings[1].File != capture || len(res.Guard.Problems) != 0 {
		t.Errorf("guard: %+v %+v", res.Guard.Findings, res.Guard.Problems)
	}
	res, err = library.ExportZip(f, &library.ZipOptions{Key: bytes.Repeat([]byte{7}, 32), By: "tester", At: "2026-12-03T10:00:00Z"})
	if err != nil || !res.Passed || !res.Anonymized || res.Zip == nil {
		t.Fatalf("export with key: err %v, result %+v", err, res.Anonymize)
	}
	zr, err := zip.NewReader(bytes.NewReader(res.Zip), int64(len(res.Zip)))
	if err != nil {
		t.Fatal(err)
	}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		rc.Close()
		if strings.Contains(b.String(), "10.20.30.40") {
			t.Errorf("%s holds the private address", zf.Name)
		}
	}
}

func slicesContains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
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
