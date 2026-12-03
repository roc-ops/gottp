package parser_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

// multiInputDir is the multi-input fixture parser, in a library of
// invented parsers.
const (
	multiInputLibrary = "../testdata/multi-input-library"
	multiInputDir     = "example-os/1-2-3-a/interfaces-with-version"
)

// multiInputParser is the fixture parser's folder as a MapFS rooted at the
// parser, so a test can change it.
func multiInputParser(t *testing.T) fstest.MapFS {
	t.Helper()
	src := os.DirFS(multiInputLibrary + "/" + multiInputDir)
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

func multiInputManifest(t *testing.T) string {
	t.Helper()
	return string(multiInputParser(t)["manifest.yaml"].Data)
}

func TestLoadMultiInputParser(t *testing.T) {
	p, err := parser.Load(os.DirFS(multiInputLibrary), multiInputDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := p.Manifest
	if !m.MultiInput() || m.FormatVersion != parser.MultiInputFormatVersion {
		t.Fatalf("not a multi-input manifest: %+v", m)
	}
	if m.Name != "interfaces with version" || m.Command != "" || m.CommandStem != "interfaces-with-version" || m.Title() != m.Name {
		t.Errorf("identity: name %q command %q stem %q", m.Name, m.Command, m.CommandStem)
	}
	if want := map[string]string{"interfaces": "show interfaces brief", "version": "show version"}; !reflect.DeepEqual(m.Inputs, want) {
		t.Errorf("inputs = %v", m.Inputs)
	}
	if got := m.InputNames(); !reflect.DeepEqual(got, []string{"interfaces", "version"}) {
		t.Errorf("input names = %v", got)
	}
	if len(p.Samples) != 2 {
		t.Fatalf("samples = %d", len(p.Samples))
	}
	e1, e2 := p.Samples[0], p.Samples[1]
	if e1.Name != "edge-1" || e1.Path != multiInputDir+"/samples/edge-1" || e1.Text != nil {
		t.Errorf("edge-1: name %q path %q text %q", e1.Name, e1.Path, e1.Text)
	}
	if len(e1.Inputs) != 2 || e1.Inputs[0].Input != "interfaces" || e1.Inputs[1].Input != "version" {
		t.Fatalf("edge-1 inputs = %+v", e1.Inputs)
	}
	if e1.Inputs[1].Path != multiInputDir+"/samples/edge-1/version.txt" || !strings.Contains(string(e1.Inputs[1].Text), "Version 1.2(3)A") {
		t.Errorf("edge-1 version capture = %+v", e1.Inputs[1])
	}
	if got := e1.Files(); !reflect.DeepEqual(got, []string{multiInputDir + "/samples/edge-1/interfaces.txt", multiInputDir + "/samples/edge-1/version.txt"}) {
		t.Errorf("edge-1 files = %v", got)
	}
	if e1.Meta.VersionSource != parser.VersionFromInput || e1.Meta.VersionInput != "version" || e1.VersionEvidencePath != "" {
		t.Errorf("edge-1 version: %+v, evidence %q", e1.Meta, e1.VersionEvidencePath)
	}
	if e1.ExpectedPath != multiInputDir+"/expected/edge-1.json" || e1.Expected == nil {
		t.Errorf("edge-1 approved output: %q", e1.ExpectedPath)
	}
	if !reflect.DeepEqual(e2.Meta.ExpectEmpty.Inputs, []string{"interfaces"}) || e2.Meta.ExpectEmpty.All || len(e2.Inputs[0].Text) != 0 {
		t.Errorf("edge-2: expect_empty %+v, interfaces %q", e2.Meta.ExpectEmpty, e2.Inputs[0].Text)
	}
	if e2.Expected != nil {
		t.Errorf("edge-2 should be unapproved")
	}
}

// A single-command parser's sample reads as one file, with no inputs.
func TestSingleCommandSampleFiles(t *testing.T) {
	p, err := parser.Load(goodParser(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if s := p.Samples[0]; s.Inputs != nil || !reflect.DeepEqual(s.Files(), []string{s.Path}) || p.Manifest.MultiInput() || p.Manifest.Title() != p.Manifest.Command {
		t.Errorf("sample %+v", s)
	}
}

// Each bad multi-input fixture is the good one with one change, and gives
// exactly one problem naming the file.
func TestLoadBadMultiInputParsers(t *testing.T) {
	r := func(t *testing.T, f fstest.MapFS, old, new string) {
		t.Helper()
		m := string(f["manifest.yaml"].Data)
		if !strings.Contains(m, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		setManifest(f, strings.Replace(m, old, new, 1))
	}
	cases := []struct {
		name     string
		edit     func(*testing.T, fstest.MapFS)
		wantPath string
		wantMsg  string
	}{
		{"missing capture", func(t *testing.T, f fstest.MapFS) { delete(f, "samples/edge-1/version.txt") }, "samples/edge-1/version.txt", "missing: every sample has a capture of every declared input"},
		{"extra capture", func(t *testing.T, f fstest.MapFS) { f["samples/edge-1/arp.txt"] = &fstest.MapFile{Data: []byte("x")} }, "samples/edge-1/arp.txt", "capture of no declared input"},
		{"capture that isn't .txt", func(t *testing.T, f fstest.MapFS) {
			f["samples/edge-1/version.log"] = &fstest.MapFile{Data: []byte("x")}
		}, "samples/edge-1/version.log", "unexpected file"},
		{"folder in a sample folder", func(t *testing.T, f fstest.MapFS) {
			f["samples/edge-1/old/version.txt"] = &fstest.MapFile{Data: []byte("x")}
		}, "samples/edge-1/old", "unexpected folder"},
		{"single-command sample file", func(t *testing.T, f fstest.MapFS) { f["samples/edge-3.txt"] = &fstest.MapFile{Data: []byte("x")} }, "samples/edge-3.txt", "is a folder samples/<name>/"},
		{"sample folder without manifest entry", func(t *testing.T, f fstest.MapFS) {
			f["samples/edge-3/interfaces.txt"] = &fstest.MapFile{Data: []byte("x")}
			f["samples/edge-3/version.txt"] = &fstest.MapFile{Data: []byte("x")}
		}, "samples/edge-3", "no entry"},
		{"manifest entry without sample folder", func(t *testing.T, f fstest.MapFS) {
			delete(f, "samples/edge-2/interfaces.txt")
			delete(f, "samples/edge-2/version.txt")
		}, "manifest.yaml", "samples/edge-2 not found"},
		{"approved output without sample", func(t *testing.T, f fstest.MapFS) { f["expected/ghost.json"] = &fstest.MapFile{Data: []byte("[]")} }, "expected/ghost.json", "no sample samples/ghost/"},
		{"command_stem not the cleaned name", func(t *testing.T, f fstest.MapFS) {
			r(t, f, "command_stem: interfaces-with-version", "command_stem: interfaces-and-version")
		}, "manifest.yaml", `the cleaned form of name "interfaces with version"`},
		{"confirmed sample version disagrees", func(t *testing.T, f fstest.MapFS) {
			r(t, f, "  edge-1:\n    software_version: 1.2(3)A", "  edge-1:\n    software_version: 1.2(4)B")
		}, "manifest.yaml", "disagrees"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := multiInputParser(t)
			tc.edit(t, f)
			p, err := parser.Load(f, ".")
			if err == nil {
				t.Fatalf("loaded without error")
			}
			if p != nil {
				t.Errorf("returned a parser with an error")
			}
			assertOneProblem(t, err, tc.wantPath, tc.wantMsg)
		})
	}
}

// A single-command parser's samples are files: a sample folder is a
// problem, as before.
func TestLoadSingleCommandRefusesSampleFolder(t *testing.T) {
	f := goodParser()
	f["samples/edge-3/interfaces.txt"] = &fstest.MapFile{Data: []byte("x")}
	_, err := parser.Load(f, ".")
	assertOneProblem(t, err, "samples/edge-3", "a sample must be samples/<name>.txt")
}

// The manifest decoder and the published JSON Schema agree on multi-input
// manifests, where the schema can say it; the rest the decoder alone
// refuses.
func TestMultiInputManifests(t *testing.T) {
	schema, err := jsonschema.Compile(parser.ManifestSchema())
	if err != nil {
		t.Fatal(err)
	}
	good := multiInputManifest(t)
	r := func(doc, old, new string) string {
		if !strings.Contains(doc, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		return strings.Replace(doc, old, new, 1)
	}
	edge2 := "    version_source: unknown\n    expect_empty: [interfaces]\n"
	goods := map[string]string{
		"fixture":                good,
		"both inputs empty":      r(good, "expect_empty: [interfaces]", "expect_empty: [interfaces, version]"),
		"evidence still works":   r(good, "    version_source: input\n    version_input: version\n", "    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n"),
		"three inputs":           r(good, "  version: show version\n", "  version: show version\n  arp: show arp\n"),
		"no samples":             strings.Split(good, "samples:")[0],
		"no expect_empty at all": r(good, edge2, "    version_source: unknown\n"),
	}
	both := map[string]string{ // refused by the decoder and the schema
		"command instead of name":   r(good, "name: interfaces with version\n", "command: show interfaces brief\n"),
		"command and name":          r(good, "name: interfaces with version\n", "name: interfaces with version\ncommand: show interfaces brief\n"),
		"no name":                   r(good, "name: interfaces with version\n", ""),
		"no inputs":                 r(good, "inputs:\n  interfaces: show interfaces brief\n  version: show version\n", ""),
		"one input":                 r(good, "  version: show version\n", ""),
		"bad input name":            r(good, "  interfaces: show", "  Interfaces: show"),
		"input command no alnum":    r(good, "version: show version", "version: '***'"),
		"expect_empty true":         r(good, "expect_empty: [interfaces]", "expect_empty: true"),
		"expect_empty false":        r(good, "expect_empty: [interfaces]", "expect_empty: false"),
		"expect_empty empty list":   r(good, "expect_empty: [interfaces]", "expect_empty: []"),
		"expect_empty listed twice": r(good, "expect_empty: [interfaces]", "expect_empty: [interfaces, interfaces]"),
		"expect_empty number":       r(good, "expect_empty: [interfaces]", "expect_empty: [1]"),
		"version_input missing":     r(good, "    version_input: version\n", ""),
		"version_input not input":   r(good, "    version_source: unknown\n    expect_empty", "    version_source: unknown\n    version_input: version\n    expect_empty"),
		"format_version 3":          r(good, "format_version: 2", "format_version: 3"),
		"empty command":             r(good, "name: interfaces with version\n", "name: interfaces with version\ncommand: \"\"\n"),
	}
	decoderOnly := map[string]string{ // the schema can't compare fields
		"name cleans to an input's command": r(good, "name: interfaces with version\ncommand_stem: interfaces-with-version", "name: Show Version\ncommand_stem: show-version"),
		"two inputs, one command":           r(good, "version: show version", "version: show interfaces brief"),
		"expect_empty unknown input":        r(good, "expect_empty: [interfaces]", "expect_empty: [arp]"),
		"version_input unknown input":       r(good, "version_input: version", "version_input: arp"),
		"two inputs, one cleaned command":   r(good, "version: show version", "version: Show  Interfaces-Brief"),
	}
	for name, doc := range goods {
		if _, err := parser.ParseManifest([]byte(doc)); err != nil {
			t.Errorf("good %q: decoder rejects: %v", name, err)
		}
		if err := validateYAML(schema, doc); err != nil {
			t.Errorf("good %q: schema rejects: %v", name, err)
		}
	}
	for name, doc := range both {
		if _, err := parser.ParseManifest([]byte(doc)); err == nil {
			t.Errorf("bad %q: decoder accepts", name)
		}
		if err := validateYAML(schema, doc); err == nil {
			t.Errorf("bad %q: schema accepts", name)
		}
	}
	for name, doc := range decoderOnly {
		if _, err := parser.ParseManifest([]byte(doc)); err == nil {
			t.Errorf("bad %q: decoder accepts", name)
		}
	}
}

// A single-command manifest refuses the multi-input forms.
func TestSingleCommandManifestRefusesMultiInputForms(t *testing.T) {
	schema, err := jsonschema.Compile(parser.ManifestSchema())
	if err != nil {
		t.Fatal(err)
	}
	r := func(old, new string) string {
		if !strings.Contains(goodManifest, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		return strings.Replace(goodManifest, old, new, 1)
	}
	bad := map[string]string{
		"expect_empty list":    r("    version_source: unknown\n", "    version_source: unknown\n    expect_empty: [interfaces]\n"),
		"expect_empty []":      r("    version_source: unknown\n", "    version_source: unknown\n    expect_empty: []\n"),
		"version_source input": r("    software_version: unknown\n    version_source: unknown\n", "    software_version: 1.2(3)A\n    version_source: input\n    version_input: version\n"),
		"name":                 r("command: show interfaces brief\n", "command: show interfaces brief\nname: interfaces\n"),
		"inputs":               r("command: show interfaces brief\n", "command: show interfaces brief\ninputs:\n  a: show a\n  b: show b\n"),
		"empty name":           r("command: show interfaces brief\n", "command: show interfaces brief\nname: \"\"\n"),
		"empty inputs":         r("command: show interfaces brief\n", "command: show interfaces brief\ninputs: {}\n"),
		"empty version_input":  r("    version_source: unknown\n", "    version_source: unknown\n    version_input: \"\"\n"),
	}
	for name, doc := range bad {
		_, err := parser.ParseManifest([]byte(doc))
		if err == nil {
			t.Errorf("bad %q: decoder accepts", name)
		}
		if err := validateYAML(schema, doc); err == nil {
			t.Errorf("bad %q: schema accepts", name)
		}
	}
}

// A quoted format_version is one clear problem, whichever version it
// quotes: the manifest isn't judged under either layout.
func TestQuotedFormatVersion(t *testing.T) {
	for _, q := range []string{`"2"`, `'1'`} {
		good := multiInputManifest(t)
		doc := strings.Replace(good, "format_version: 2", "format_version: "+q, 1)
		_, err := parser.ParseManifest([]byte(doc))
		if err == nil || !strings.Contains(err.Error(), "format_version is the string") || !strings.Contains(err.Error(), "without quotes") {
			t.Errorf("%s: err = %v", q, err)
		}
		f := multiInputParser(t)
		f["manifest.yaml"] = &fstest.MapFile{Data: []byte(doc)}
		_, err = parser.Load(f, ".")
		var le *parser.LoadError
		if !errors.As(err, &le) || len(le.Problems) != 1 || !strings.Contains(le.Problems[0].Message, "format_version is the string") {
			t.Errorf("%s: load err = %v", q, err)
		}
	}
}

// The decoder's messages say which form fits which parser.
func TestExpectEmptyFormMessages(t *testing.T) {
	good := multiInputManifest(t)
	_, err := parser.ParseManifest([]byte(strings.Replace(good, "expect_empty: [interfaces]", "expect_empty: true", 1)))
	if err == nil || !strings.Contains(err.Error(), "lists the inputs") {
		t.Errorf("true in a multi-input manifest: %v", err)
	}
	_, err = parser.ParseManifest([]byte(strings.Replace(goodManifest, "    version_source: unknown\n", "    version_source: unknown\n    expect_empty: [interfaces]\n", 1)))
	if err == nil || !strings.Contains(err.Error(), "writes true") {
		t.Errorf("a list in a single-command manifest: %v", err)
	}
	_, err = parser.ParseManifest([]byte(strings.Replace(good, "name: interfaces with version\ncommand_stem: interfaces-with-version", "name: Show Version\ncommand_stem: show-version", 1)))
	if err == nil || !strings.Contains(err.Error(), `the cleaned form of its own input version's command "show version"`) {
		t.Errorf("name equal to an input's command: %v", err)
	}
}

func loadMultiInput(t *testing.T) *parser.Parser {
	t.Helper()
	p, err := parser.Load(multiInputParser(t), ".")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Check runs on a multi-input parser: each sample set through gate 1 and
// the compare with its one approved output. The fixture's edge-1 passes
// and edge-2 is unapproved.
func TestCheckMultiInput(t *testing.T) {
	p := loadMultiInput(t)
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Unapproved || len(res.Failures) != 0 || len(res.Reports) != 0 || res.AllowlistVersion != 3 {
		t.Fatalf("check = %+v", res)
	}
	if len(res.Samples) != 2 {
		t.Fatalf("samples = %+v", res.Samples)
	}
	e1, e2 := res.Samples[0], res.Samples[1]
	if e1.Sample != "edge-1" || e1.Status != parser.StatusPass || e1.Compare == nil || !e1.Compare.Passed || e1.Gate2 != nil {
		t.Errorf("edge-1 = %+v", e1)
	}
	if e2.Sample != "edge-2" || e2.Status != parser.StatusUnapproved || !e2.Unapproved || e2.Compare != nil {
		t.Errorf("edge-2 = %+v", e2)
	}
	if res.Parser.Name != "interfaces with version" || res.Parser.Command != "" || res.Parser.CommandStem != "interfaces-with-version" {
		t.Errorf("parser ref = %+v", res.Parser)
	}
	data := checkResultFits(t, res)
	if strings.Contains(string(data), `"command":`) {
		t.Errorf("a multi-input parser's ref carries a command: %s", data)
	}
}

// checkResultFits checks that v is in the result format, and returns its
// JSON.
func checkResultFits(t *testing.T, v any) []byte {
	t.Helper()
	schema, err := jsonschema.Compile(parser.ResultSchema())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(v)
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Errorf("result doesn't fit the result schema: %v\n%s", err, data)
	}
	return data
}

// Approve runs over a multi-input parser's sample sets: one approved
// output per set, the diff against the current one, and the stamped
// manifest. Parse wants a set of captures (ParseInputs).
func TestApproveMultiInput(t *testing.T) {
	// edge-1's approved output in a hand-written layout, not approve's.
	src := multiInputParser(t)
	src["expected/edge-1.json"] = &fstest.MapFile{Data: []byte("[\n  {\"interfaces\": [\n    {\"ip\": \"192.0.2.1\", \"name\": \"Gi0/0\", \"status\": \"up\"},\n    {\"ip\": \"198.51.100.7\", \"name\": \"Gi0/1\", \"status\": \"down\"}\n  ]},\n  {\"ver\": {\"dev\": \"lab-rtr-alpha\", \"uptime\": \"3 days\", \"version\": \"1.2(3)A\"}}\n]\n")}
	p, err := parser.Load(src, ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse("x", []byte("Gi0/0 192.0.2.1 up\n"), nil); !errors.Is(err, parser.ErrMultiInputParse) {
		t.Errorf("Parse: err = %v", err)
	}
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	ar, err := p.Approve(&parser.ApproveOptions{GottpVersion: "v0.0.0-test", Accepted: at})
	if err != nil {
		t.Fatal(err)
	}
	if !ar.Passed || len(ar.Failures) != 0 || len(ar.Samples) != 2 || len(ar.Reports) != 0 {
		t.Fatalf("approve = %+v", ar)
	}
	// edge-1's hand-written approved output is reformatted (changed, with
	// no difference); edge-2 is new; then the manifest.
	var got []string
	for _, c := range ar.Changes {
		got = append(got, c.Path+" "+c.Status)
		if c.Status == parser.ChangeChanged && c.Sample != "" && len(c.Differences) != 0 {
			t.Errorf("%s: differences %+v", c.Path, c.Differences)
		}
	}
	want := []string{"expected/edge-1.json changed", "expected/edge-2.json new", "manifest.yaml changed"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	edge2 := "[\n    {},\n    {\n        \"ver\": {\n            \"version\": \"1.2(3)A\"\n        }\n    }\n]\n"
	if ar.Changes[1].Data != edge2 {
		t.Errorf("edge-2.json = %q", ar.Changes[1].Data)
	}
	checkResultFits(t, ar)

	// Write the files: the parser now checks clean.
	f := multiInputParser(t)
	for _, file := range ar.Files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	q, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	if q.Manifest.Provenance.GottpVersion != "v0.0.0-test" || q.Manifest.Provenance.Accepted != "2026-12-03T10:00:00Z" {
		t.Errorf("provenance = %+v", q.Manifest.Provenance)
	}
	cr, err := q.Check()
	if err != nil || !cr.Passed {
		t.Fatalf("check after approve = %+v, %v", cr, err)
	}
	// Approving again changes nothing.
	ar, err = q.Approve(&parser.ApproveOptions{GottpVersion: "v0.0.0-test", Accepted: at})
	if err != nil || !ar.Passed || len(ar.Files) != 0 {
		t.Errorf("approve again = %+v, %v", ar, err)
	}
}

// Approving one sample set of a multi-input parser judges only that set,
// and keeps the old stamp while another set has no approved output.
func TestApproveOneMultiInputSample(t *testing.T) {
	p := loadMultiInput(t)
	ar, err := p.Approve(&parser.ApproveOptions{Sample: "edge-2", GottpVersion: "v0.0.0-test", Accepted: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if !ar.Passed || len(ar.Samples) != 1 || ar.Samples[0].Sample != "edge-2" || len(ar.Files) != 2 || ar.StampKept != "" {
		t.Errorf("approve edge-2 = %+v", ar)
	}
	// With edge-1's capture broken, approving edge-2 keeps the old stamp.
	f := multiInputParser(t)
	f["samples/edge-1/version.txt"] = &fstest.MapFile{Data: []byte("Example OS Software, Version 1.2(3)A\nsomething else\n")}
	q, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	ar, err = q.Approve(&parser.ApproveOptions{Sample: "edge-2", GottpVersion: "v0.0.0-test", Accepted: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)})
	if err != nil || !ar.Passed || !strings.Contains(ar.StampKept, "edge-1 fails") {
		t.Errorf("approve edge-2 beside a failing edge-1 = %+v, %v", ar, err)
	}
	// Approving the failing set itself fails, with its capture named and
	// no file.
	ar, err = q.Approve(&parser.ApproveOptions{Sample: "edge-1", GottpVersion: "v0.0.0-test", Accepted: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)})
	if err != nil || ar.Passed || len(ar.Files) != 0 || len(ar.Reports) != 1 || ar.Reports[0].Inputs["version"] == "" {
		t.Fatalf("approve failing edge-1 = %+v, %v", ar, err)
	}
	if f := ar.Samples[0].Gate1.Failures; len(f) == 0 || f[0].Input != "version" {
		t.Errorf("failures = %+v", f)
	}
}

// CaptureInputs parses a set of captures once and labels each value with
// its input.
func TestCaptureInputs(t *testing.T) {
	p := loadMultiInput(t)
	caps, err := p.CaptureInputs(map[string][]byte{
		"interfaces": []byte("Gi0/0 192.0.2.1 up\r\n"),
		"version":    []byte("Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range caps {
		got = append(got, fmt.Sprintf("%s:%d:%d %s=%s", c.Input, c.Line, c.Column, c.Variable, c.Value))
	}
	want := []string{
		"interfaces:1:1 interfaces.name=Gi0/0",
		"interfaces:1:7 interfaces.ip=192.0.2.1",
		"interfaces:1:17 interfaces.status=up",
		"version:1:30 ver.version=1.2(3)A",
		"version:2:1 ver.dev=lab-rtr-alpha",
		"version:2:25 ver.uptime=3 days",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("captures =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for name, set := range map[string]map[string][]byte{
		"missing": {"interfaces": nil},
		"extra":   {"interfaces": nil, "version": nil, "arp": nil},
	} {
		if _, err := p.CaptureInputs(set); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	single, err := parser.Load(os.DirFS(multiInputLibrary+"/example-os/1-2-3-a/show-version"), ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := single.CaptureInputs(map[string][]byte{"a": nil}); !errors.Is(err, parser.ErrNotMultiInput) {
		t.Errorf("single-command parser: err = %v", err)
	}
}

// The engine steps that can't run over sets yet refuse a multi-input
// parser with ErrMultiInputUnsupported. Gate 1 and gate 2 run.
func TestEngineStepsRefuseMultiInput(t *testing.T) {
	p := loadMultiInput(t)
	steps := map[string]func() error{
		"Captures": func() error { _, err := p.Captures([]byte("x\n")); return err },
		"InferSchema": func() error {
			_, err := p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example:parsers"})
			return err
		},
	}
	for name, step := range steps {
		if err := step(); !errors.Is(err, parser.ErrMultiInputUnsupported) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if g1, err := p.Gate1(); err != nil || !g1.Passed {
		t.Errorf("Gate1: %+v, %v", g1, err)
	}
	if _, err := p.Gate2(); !errors.Is(err, parser.ErrNoSchema) {
		t.Errorf("Gate2: err = %v", err)
	}
}

// AddSample adds a multi-input parser's sample set: one capture per
// declared input, byte for byte (CRLF and a BOM kept), with the manifest
// entry last in the files' order and loading back as the same set.
func TestAddSampleMultiInput(t *testing.T) {
	p := loadMultiInput(t)
	intf := []byte("\xef\xbb\xbfGi0/2 203.0.113.5 up\r\nGi0/3 203.0.113.6 down\r\n")
	ver := []byte("Example OS Software, Version 1.2(3)A\r\nlab-rtr-beta uptime is 1 day\r\n")
	files, err := p.AddSample(&parser.AddSampleRequest{
		Name: "edge-3", Inputs: map[string][]byte{"interfaces": intf, "version": ver},
		SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput, VersionInput: "version",
	})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	want := []string{"manifest.yaml", "samples/edge-3/interfaces.txt", "samples/edge-3/version.txt"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("files = %v", paths)
	}
	if string(files[1].Data) != string(intf) || string(files[2].Data) != string(ver) {
		t.Errorf("captures not byte for byte: %q %q", files[1].Data, files[2].Data)
	}
	if !strings.Contains(string(files[0].Data), "  edge-3:\n    software_version: 1.2(3)A\n    version_source: input\n    version_input: version\n") {
		t.Errorf("manifest:\n%s", files[0].Data)
	}
	f := multiInputParser(t)
	for _, file := range files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	q, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	s := q.Samples[2]
	if s.Name != "edge-3" || len(s.Inputs) != 2 || string(s.Inputs[0].Text) != string(intf) || s.Expected != nil {
		t.Errorf("sample = %+v", s)
	}

	// An empty capture listed as expect-empty, and an asserted version.
	files, err = p.AddSample(&parser.AddSampleRequest{
		Name: "edge-4", Inputs: map[string][]byte{"interfaces": {}, "version": []byte("Example OS Software, Version 9.9\n")},
		SoftwareVersion: "9.9", VersionSource: parser.VersionAsserted, ExpectEmptyInputs: []string{"interfaces"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files[0].Data), "  edge-4:\n    software_version: \"9.9\"\n    version_source: asserted\n    expect_empty:\n      - interfaces\n") || len(files[1].Data) != 0 {
		t.Errorf("manifest:\n%s", files[0].Data)
	}
}

// AddSample refuses a bad multi-input sample set, as it refuses a bad
// single sample, capture by capture.
func TestAddSampleMultiInputRefusals(t *testing.T) {
	p := loadMultiInput(t)
	good := func() *parser.AddSampleRequest {
		return &parser.AddSampleRequest{
			Name:            "edge-3",
			Inputs:          map[string][]byte{"interfaces": []byte("Gi0/2 203.0.113.5 up\n"), "version": []byte("Example OS Software, Version 1.2(3)A\n")},
			SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput, VersionInput: "version",
		}
	}
	if _, err := p.AddSample(good()); err != nil {
		t.Fatalf("good: %v", err)
	}
	cases := map[string]struct {
		change func(r *parser.AddSampleRequest)
		want   string
	}{
		"missing capture":       {func(r *parser.AddSampleRequest) { delete(r.Inputs, "interfaces") }, "capture of interfaces is missing: a sample set has every declared input (interfaces, version); a command that printed nothing is an empty capture listed in the set's expect_empty (--expect-empty-input <input> on the command line)"},
		"undeclared capture":    {func(r *parser.AddSampleRequest) { r.Inputs["arp"] = []byte("x\n") }, `"arp" is not one of the parser's inputs`},
		"one text":              {func(r *parser.AddSampleRequest) { r.Text = []byte("x\n") }, "not one text"},
		"expect_empty true":     {func(r *parser.AddSampleRequest) { r.ExpectEmpty = true }, "rather than expect_empty true"},
		"empty capture":         {func(r *parser.AddSampleRequest) { r.Inputs["interfaces"] = []byte(" \r\n") }, "capture of input interfaces is empty: give its text, or list interfaces in the set's expect_empty (--expect-empty-input interfaces on the command line)"},
		"NUL":                   {func(r *parser.AddSampleRequest) { r.Inputs["interfaces"] = []byte("a\x00b\n") }, "capture of input interfaces holds a NUL"},
		"not UTF-8":             {func(r *parser.AddSampleRequest) { r.Inputs["version"] = []byte("\xff\n") }, "capture of input version is not valid UTF-8"},
		"unknown expect-empty":  {func(r *parser.AddSampleRequest) { r.ExpectEmptyInputs = []string{"arp"} }, `expect-empty "arp"`},
		"expect-empty twice":    {func(r *parser.AddSampleRequest) { r.ExpectEmptyInputs = []string{"interfaces", "interfaces"} }, "twice"},
		"no version input":      {func(r *parser.AddSampleRequest) { r.VersionInput = "" }, "needs the version input"},
		"unknown version input": {func(r *parser.AddSampleRequest) { r.VersionInput = "arp" }, `version input "arp" is not one`},
		"empty version input": {func(r *parser.AddSampleRequest) {
			r.Inputs["version"] = []byte{}
			r.ExpectEmptyInputs = []string{"version"}
		}, "can't show the version"},
		"other version":           {func(r *parser.AddSampleRequest) { r.SoftwareVersion = "2.0" }, "confirmed by input version but the parser is for"},
		"evidence with input":     {func(r *parser.AddSampleRequest) { r.Evidence = []byte("v\n") }, "capture of the version input is the evidence"},
		"version input, asserted": {func(r *parser.AddSampleRequest) { r.VersionSource = parser.VersionAsserted }, "version_input version is given but version_source is asserted"},
		"name clash":              {func(r *parser.AddSampleRequest) { r.Name = "edge-1" }, "already has a sample edge-1"},
		"bad name":                {func(r *parser.AddSampleRequest) { r.Name = "Edge" }, "sample name"},
	}
	for name, c := range cases {
		r := good()
		c.change(r)
		if files, err := p.AddSample(r); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: files %d, err = %v, want %q", name, len(files), err, c.want)
		}
	}
	// A single-command parser refuses the set's fields.
	single, err := parser.Load(os.DirFS(multiInputLibrary+"/example-os/1-2-3-a/show-version"), ".")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]*parser.AddSampleRequest{
		"inputs":        {Name: "x", Inputs: map[string][]byte{"a": nil}, SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown},
		"version input": {Name: "x", Text: []byte("a\n"), VersionInput: "a", SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput},
		"source input":  {Name: "x", Text: []byte("a\n"), SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromInput},
	} {
		if _, err := single.AddSample(r); err == nil {
			t.Errorf("single-command %s: no error", name)
		}
	}
}
