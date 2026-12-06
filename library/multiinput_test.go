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
	replaceInView(f, m, "  generator: human\n", "  generator: model\n  allowlist_version: 3\n")
	t.Run("model-made", func(t *testing.T) { check(t, f, nil, true) })

	// A routing failure fails the parser and every sample, with a report
	// carrying each sample set.
	f = multiInputFS(t)
	tm := multiInputParser + "/template.ttp"
	replaceInView(f, tm, ` input="version"`, "")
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
	const mic = "example-os/commands/interfaces-with-version"
	want := []string{mic + "/expected/1-2-3-a/edge-2.json", mic + "/command.yaml", mic + "/templates.yaml"}
	if !res.Passed || !reflect.DeepEqual(filePaths(res.Files), want) || res.CaptureWarnings != nil {
		t.Fatalf("approve = %+v, files %v", res, filePaths(res.Files))
	}
	applyFiles(f, res.Files)
	test, err := library.Test(f, &library.TestOptions{Paths: []string{multiInputParser}, GottpVersion: "v9.9.8"})
	if err != nil || !test.Passed {
		t.Fatalf("test after approve = %+v, %v", test, err)
	}

	before := string(f[mic+"/templates.yaml"].Data)
	st, err := library.Stamp(f, &library.StampOptions{GottpVersion: "v9.9.9", Paths: []string{multiInputParser}})
	if err != nil {
		t.Fatal(err)
	}
	fitsResultSchema(t, st)
	if st.Refused || len(st.Files) != 1 || st.Files[0].Path != mic+"/templates.yaml" {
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
	replaceInView(f, m, "  generator: human\n", "  generator: model\n  allowlist_version: 3\n")
	placeView(f, parser.File{Path: multiInputParser + "/samples/edge-1/version.txt", Data: []byte("Example OS Software, Version 1.2(3)A\nlab-rtr7 uptime is 3 days\n")})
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
	const mic = "example-os/commands/interfaces-with-version"
	want := []string{mic + "/command.yaml", mic + "/samples/1-2-3-a/edge-3/interfaces.txt", mic + "/samples/1-2-3-a/edge-3/version.txt"}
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
	f[mic+"/samples/1-2-3-a/edge-3/interfaces.txt"] = &fstest.MapFile{Data: []byte("x\n")}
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
	const awv = "example-os/commands/arp-with-version"
	if res.Parser != dir || !reflect.DeepEqual(res.Paths, []string{awv + "/command.yaml", awv + "/templates.yaml", awv + "/templates/1.ttp", "example-os/versions/1-2-3-a.yaml"}) {
		t.Fatalf("new = %+v", res.Paths)
	}
	files := map[string]string{}
	for _, f := range res.Files {
		files[f.Path] = string(f.Data)
	}
	if got, want := files[awv+"/command.yaml"], "command_stem: arp-with-version\ninputs:\n  arp: show arp\n  version: show version\nname: arp with version\n"; got != want {
		t.Errorf("command.yaml =\n%s\nwant\n%s", got, want)
	}
	if got, want := files[awv+"/templates.yaml"], "templates:\n  1:\n    provenance:\n      generator: human\n      created: \"2026-12-02T09:30:00Z\"\n"; got != want {
		t.Errorf("templates.yaml =\n%s\nwant\n%s", got, want)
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
	want := []string{awv + "/command.yaml", awv + "/samples/1-2-3-a/lab-1/arp.txt", awv + "/samples/1-2-3-a/lab-1/version.txt", awv + "/templates.yaml", awv + "/templates/1.ttp", "example-os/versions/1-2-3-a.yaml"}
	if !reflect.DeepEqual(res.Paths, want) || res.Sample != "lab-1" {
		t.Fatalf("new with a sample = %+v", res.Paths)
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

// A broken command.yaml fails only that command's parsers: the rest of
// the library loads.
func TestUnknownParserFormatVersionFailsOnlyThatParser(t *testing.T) {
	f := multiInputFS(t)
	m := "example-os/commands/interfaces-with-version/command.yaml"
	replaceIn(f, m, "name:", "format_version: 3\nname:")
	lib, err := library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || len(le.Problems) != 1 || le.Problems[0].Path != m || !strings.Contains(le.Problems[0].Message, `unknown field "format_version"`) {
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
	capture := "example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/interfaces.txt"
	if !slicesContains(res.Files, capture) {
		t.Errorf("the zip lacks %s: %v", capture, res.Files)
	}

	f[capture].Data = bytes.Replace(f[capture].Data, []byte("192.0.2.1"), []byte("10.20.30.40"), 1)
	exp := "example-os/commands/interfaces-with-version/expected/1-2-3-a/edge-1.json"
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
		if res == nil {
			t.Fatalf("export with key: err %v", err)
		}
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
	p := "example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/version.txt"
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

// multiInputBundleFS is the multi-input fixture library with every parser's
// schema inferred and every sample approved, through the public API, and a
// single-command parser of one of the multi-input parser's commands
// (show interfaces brief) in the same platform and software version.
func multiInputBundleFS(t *testing.T) fstest.MapFS {
	t.Helper()
	f := multiInputFS(t)
	addRaw(f, "example-os/1-2-3-a/show-interfaces-brief", "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, multiInputParser, "2026-11-20")
	inferAndApprove(t, f, singleParser, "2026-11-01")
	inferAndApprove(t, f, "example-os/1-2-3-a/show-interfaces-brief", "2026-11-10")
	return f
}

// A multi-input parser is one submodule "<module>-<command_stem>" of its
// software version's module, with its one container <command_stem>, exactly
// like a single-command parser (ADR 0002): it is bundled next to the
// single-command parsers of its platform and version, including one of its
// own commands, with no name clash; the bundle's YANG loads; and the proof
// validates each of its sample sets' approved output against the bundle.
// A multi-input parser is one module "<platform>-<command_stem>" (its
// command stem is its cleaned name), with its one container
// <command_stem>, exactly like a single-command parser (ADR 0004): it is
// bundled next to the single-command parsers of its platform, including one
// of its own commands, with no name clash; its module loads in its
// software version's schema context; and the proof validates each of its
// sample sets' approved output in it.
func TestExportBundleCarriesMultiInputParser(t *testing.T) {
	f := multiInputBundleFS(t)
	res := mustExport(t, f, exportOpts("example-os"))
	plat := res.Platforms[0]
	if len(plat.Skipped) != 0 {
		t.Errorf("skipped %+v", plat.Skipped)
	}
	wantIncluded := []library.BundleParser{
		{Module: "example-os-interfaces-with-version", Parser: multiInputParser, Revision: "2026-12-02", Template: "templates/" + multiInputParser + ".ttp",
			Name: "interfaces with version", Inputs: map[string]string{"interfaces": "show interfaces brief", "version": "show version"}},
		{Module: "example-os-show-interfaces-brief", Parser: "example-os/1-2-3-a/show-interfaces-brief", Revision: "2026-12-02", Template: "templates/example-os/1-2-3-a/show-interfaces-brief.ttp"},
		{Module: "example-os-show-version", Parser: singleParser, Revision: "2026-12-02", Template: "templates/" + singleParser + ".ttp"},
	}
	if !reflect.DeepEqual(plat.Included, wantIncluded) {
		t.Errorf("included:\n got %+v\nwant %+v", plat.Included, wantIncluded)
	}
	files := fileMap(res.Files)

	// bundle.yaml tells a consumer which command feeds each of the
	// multi-input parser's inputs (its template routes input=), and names
	// it; a single-command parser's entry has neither key.
	wantManifest := `included:
  - inputs:
      interfaces: show interfaces brief
      version: show version
    module: example-os-interfaces-with-version
    name: interfaces with version
    parser: example-os/1-2-3-a/interfaces-with-version
    revision: "2026-12-02"
    template: templates/example-os/1-2-3-a/interfaces-with-version.ttp
  - module: example-os-show-interfaces-brief
    parser: example-os/1-2-3-a/show-interfaces-brief
    revision: "2026-12-02"
    template: templates/example-os/1-2-3-a/show-interfaces-brief.ttp
  - module: example-os-show-version
    parser: example-os/1-2-3-a/show-version
    revision: "2026-12-02"
    template: templates/example-os/1-2-3-a/show-version.ttp
`
	if got := files["example-os/bundle.yaml"]; !strings.Contains(got, wantManifest) {
		t.Errorf("bundle.yaml:\n%s\nwant it to hold:\n%s", got, wantManifest)
	}
	// A bundle.yaml with these keys is a previous bundle the next export
	// reads (strictly): re-exporting over it changes nothing.
	prev := previousOf(res)
	if _, err := library.PreviousBundleFiles(prev, "example-os"); err != nil {
		t.Fatalf("PreviousBundleFiles: %v", err)
	}
	opts := exportOpts("example-os")
	opts.Previous = prev
	if again := mustExport(t, f, opts); !reflect.DeepEqual(again.Files, res.Files) {
		t.Errorf("re-exporting over the bundle changed it")
	}
	mod := files["example-os/yang/example-os-interfaces-with-version@2026-12-02.yang"]
	for _, want := range []string{
		"module example-os-interfaces-with-version {\n  yang-version 1.1;\n  namespace urn:gottp:parser:example-os:interfaces-with-version;\n  prefix example-os-interfaces-with-version;\n\n  revision 2026-12-02;\n",
		"\n  container interfaces-with-version {\n    config false;\n    list interfaces {\n",
		"\n    list ver {\n",
	} {
		if !strings.Contains(mod, want) {
			t.Errorf("module has no %q:\n%s", want, mod)
		}
	}
	tmpl := files["example-os/templates/"+multiInputParser+".ttp"]
	for _, want := range []string{
		`<group name="interfaces*" input="interfaces" yang="example-os-interfaces-with-version:interfaces-with-version/interfaces">`,
		`<group name="ver" input="version" yang="example-os-interfaces-with-version:interfaces-with-version/ver">`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("template has no %q:\n%s", want, tmpl)
		}
	}

	// The module loads on its own.
	if err := parser.CheckYANGModule("example-os-interfaces-with-version", mod, nil); err != nil {
		t.Errorf("the bundle module doesn't load: %v", err)
	}
	checkVersionList(t, files, "example-os", plat.Versions[0])

	// The proof ran every sample set of the multi-input parser against
	// the bundle: gate 2 and the compare with its approved output.
	var proof *parser.CheckResult
	for _, cr := range res.Proof {
		if cr.Parser.Path == multiInputParser {
			proof = cr
		}
	}
	if proof == nil || !proof.Passed || len(proof.Samples) != 2 {
		t.Fatalf("proof of %s: %+v", multiInputParser, proof)
	}
	for _, s := range proof.Samples {
		if s.Status != parser.StatusPass || s.Gate2 == nil || !s.Gate2.Passed || s.Compare == nil || !s.Compare.Passed {
			t.Errorf("proof of %s: %+v", s.Sample, s)
		}
	}
}

// A multi-input parser's name that equals a command stem of a
// single-command parser on the same platform would be one module (ADR
// 0004); in the layout by command they would be one command folder, so
// writing the one where the other is is refused.
func TestLoadRefusesMultiInputNameThatIsACommandStem(t *testing.T) {
	f := multiInputFS(t)
	_, err := library.Writeback(f, []parser.File{
		{Path: "example-os/2-0/interfaces-with-version/manifest.yaml", Data: []byte(bundleManifest("Example OS", "2.0", "interfaces with version", "interfaces-with-version"))},
		{Path: "example-os/2-0/interfaces-with-version/template.ttp", Data: []byte(tmplInterfaces)},
		{Path: "example-os/2-0/interfaces-with-version/samples/edge-1.txt", Data: []byte(sampleIfaces)}})
	if err == nil || !strings.Contains(err.Error(), `example-os/commands/interfaces-with-version/command.yaml is the command "interfaces with version", not "interfaces with version"`) && !strings.Contains(err.Error(), "a command folder holds one command") {
		t.Fatalf("want a refusal, got %v", err)
	}
	// On another platform the same stem is no clash.
	g := multiInputFS(t)
	g["other-os/platform.yaml"] = &fstest.MapFile{Data: []byte("platform: Other-OS\n")}
	placeView(g,
		parser.File{Path: "other-os/9-0/interfaces-with-version/manifest.yaml", Data: []byte(bundleManifest("Other-OS", "9.0", "interfaces with version", "interfaces-with-version"))},
		parser.File{Path: "other-os/9-0/interfaces-with-version/template.ttp", Data: []byte(tmplInterfaces)},
		parser.File{Path: "other-os/9-0/interfaces-with-version/samples/edge-1.txt", Data: []byte(sampleIfaces)})
	if _, err := library.Load(g); err != nil {
		t.Errorf("another platform's stem: %v", err)
	}
}

// The bundle proof catches a multi-input parser whose approved output for
// one sample set no longer fits: an export with it fails and writes nothing.
func TestExportBundleProvesMultiInputSets(t *testing.T) {
	f := multiInputBundleFS(t)
	exp := realPath(f, multiInputParser+"/expected/edge-1.json")
	f[exp] = &fstest.MapFile{Data: bytes.Replace(f[exp].Data, []byte(`"Gi0/0"`), []byte(`"Gi0/9"`), 1)}
	res, err := library.ExportBundle(f, exportOpts("example-os"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Files != nil {
		t.Fatalf("export passed with a changed approved output")
	}
	for _, cr := range res.Proof {
		if cr.Parser.Path == multiInputParser && cr.Passed {
			t.Errorf("proof of %s passed", multiInputParser)
		}
	}
}

// Gate 2 passes on every parser of the library after inference, the
// multi-input parser's sample sets included: its yang= coverage is judged
// over every input's top-level groups.
func TestGate2AfterInferMultiInputLibrary(t *testing.T) {
	f := multiInputBundleFS(t)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lib.Parsers {
		g2, err := p.Gate2()
		if err != nil || !g2.Passed {
			t.Errorf("%s: gate 2 after infer: %v %+v", p.Dir, err, g2)
		}
	}
}
