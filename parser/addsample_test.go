package parser_test

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

const addManifest = `# Interfaces on the lab edge.
format_version: 1
platform: Example OS
software_version: "9.0"
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: model
  model_id: example-model
  created: 2026-12-01T10:00:00Z
  allowlist_version: 2
samples:
  edge-1: # the first capture
    software_version: "9.0"
    version_source: asserted
  edge-3:
    software_version: unknown
    version_source: unknown
sensitive:
  interfaces.description: description
`

func addParserFS(manifest string) fstest.MapFS {
	return fstest.MapFS{
		"manifest.yaml":      {Data: []byte(manifest)},
		"template.ttp":       {Data: []byte("<group name=\"interfaces*\">\n{{ name }} {{ ip | IP }} {{ status }}\n</group>\n")},
		"samples/edge-1.txt": {Data: []byte("Gi0/0 192.0.2.1 up\n")},
		"samples/edge-3.txt": {Data: []byte("Gi0/1 198.51.100.2 down\n")},
	}
}

func TestAddSampleEntryKeepsOrderAndComments(t *testing.T) {
	out, err := parser.AddSampleEntry([]byte(addManifest), "edge-2", parser.SampleMeta{SoftwareVersion: "9.0", VersionSource: parser.VersionAsserted})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"# Interfaces on the lab edge.", "# the first capture"} {
		if !strings.Contains(s, want) {
			t.Errorf("comment %q lost:\n%s", want, s)
		}
	}
	// Top-level keys keep their order, and the new entry goes in sorted
	// place among the samples.
	order := []string{"format_version:", "platform:", "software_version:", "command:", "command_stem:", "provenance:", "samples:", "edge-1:", "edge-2:", "edge-3:", "sensitive:"}
	at := 0
	for _, k := range order {
		i := strings.Index(s[at:], k)
		if i < 0 {
			t.Fatalf("%s missing or out of order:\n%s", k, s)
		}
		at += i
	}
	m, err := parser.ParseManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := parser.ParseManifest([]byte(addManifest))
	before.Samples["edge-2"] = parser.SampleMeta{SoftwareVersion: "9.0", VersionSource: parser.VersionAsserted}
	if !reflect.DeepEqual(m, before) {
		t.Errorf("manifest changed beyond the new entry:\n got %+v\nwant %+v", m, before)
	}
}

func TestAddSampleEntryWithoutSamples(t *testing.T) {
	in := strings.Replace(addManifest, `samples:
  edge-1: # the first capture
    software_version: "9.0"
    version_source: asserted
  edge-3:
    software_version: unknown
    version_source: unknown
`, "", 1)
	out, err := parser.AddSampleEntry([]byte(in), "edge-1", parser.SampleMeta{SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown, ExpectEmpty: parser.ExpectEmpty{All: true}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if i, j := strings.Index(s, "samples:"), strings.Index(s, "sensitive:"); i < 0 || j < i {
		t.Errorf("samples: should come before sensitive:\n%s", s)
	}
	m, err := parser.ParseManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Samples["edge-1"]; !got.ExpectEmpty.All || got.VersionSource != "unknown" {
		t.Errorf("entry = %+v", got)
	}
}

func TestAddSampleEntryRefusesAnExistingName(t *testing.T) {
	if _, err := parser.AddSampleEntry([]byte(addManifest), "edge-1", parser.SampleMeta{SoftwareVersion: "9.0", VersionSource: parser.VersionAsserted}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("want a clash, got %v", err)
	}
}

func loadAdd(t *testing.T, fsys fstest.MapFS) *parser.Parser {
	t.Helper()
	p, err := parser.Load(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAddSampleReturnsTheFiles(t *testing.T) {
	p := loadAdd(t, addParserFS(addManifest))
	files, err := p.AddSample(&parser.AddSampleRequest{
		Name: "edge-2", Text: []byte("Gi0/2 203.0.113.9 up\n"),
		SoftwareVersion: "9.0", VersionSource: parser.VersionFromEvidence,
		Evidence: []byte("Example OS Software, Version 9.0\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	got := fstest.MapFS{}
	for k, v := range addParserFS(addManifest) {
		got[k] = v
	}
	for _, f := range files {
		paths = append(paths, f.Path)
		got[f.Path] = &fstest.MapFile{Data: f.Data}
	}
	want := []string{"evidence/edge-2-version.txt", "manifest.yaml", "samples/edge-2.txt"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("files = %v, want %v", paths, want)
	}
	q := loadAdd(t, got)
	if len(q.Samples) != 3 || q.Samples[1].Name != "edge-2" || q.Samples[1].Meta.VersionEvidence != "evidence/edge-2-version.txt" {
		t.Errorf("samples after = %+v", q.Samples)
	}
	if !reflect.DeepEqual(q.Manifest.Provenance, p.Manifest.Provenance) {
		t.Errorf("provenance changed: %+v", q.Manifest.Provenance)
	}
	if q.Samples[1].Expected != nil {
		t.Errorf("an added sample must be unapproved")
	}
}

func TestAddSampleInASubfolder(t *testing.T) {
	f := fstest.MapFS{}
	for k, v := range addParserFS(addManifest) {
		f["p/"+k] = v
	}
	p, err := parser.Load(f, "p")
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.AddSample(&parser.AddSampleRequest{Name: "edge-2", Text: []byte("x 192.0.2.7 up\n"), SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown})
	if err != nil {
		t.Fatal(err)
	}
	for _, fl := range files {
		if !strings.HasPrefix(fl.Path, "p/") {
			t.Errorf("%s is outside the parser folder", fl.Path)
		}
	}
}

func TestAddSampleRefusals(t *testing.T) {
	ok := func() *parser.AddSampleRequest {
		return &parser.AddSampleRequest{Name: "edge-2", Text: []byte("Gi0/2 203.0.113.9 up\n"), SoftwareVersion: "9.0", VersionSource: parser.VersionAsserted}
	}
	withEvidenceOf := func(sample, file string) fstest.MapFS {
		f := addParserFS(strings.Replace(addManifest, "  edge-1: # the first capture\n    software_version: \"9.0\"\n    version_source: asserted\n",
			"  edge-1:\n    software_version: \"9.0\"\n    version_source: evidence\n    version_evidence: "+file+"\n", 1))
		f[file] = &fstest.MapFile{Data: []byte("Version 9.0\n")}
		return f
	}
	cases := []struct {
		name string
		fsys fstest.MapFS
		edit func(r *parser.AddSampleRequest)
		want string
	}{
		{"uppercase name", nil, func(r *parser.AddSampleRequest) { r.Name = "Edge-2" }, "sample name"},
		{"dot dot", nil, func(r *parser.AddSampleRequest) { r.Name = "../edge" }, "sample name"},
		{"separator", nil, func(r *parser.AddSampleRequest) { r.Name = "a/b" }, "sample name"},
		{"backslash", nil, func(r *parser.AddSampleRequest) { r.Name = `a\b` }, "sample name"},
		{"empty name", nil, func(r *parser.AddSampleRequest) { r.Name = "" }, "sample name"},
		{"non-ascii", nil, func(r *parser.AddSampleRequest) { r.Name = "édge" }, "sample name"},
		{"txt suffix", nil, func(r *parser.AddSampleRequest) { r.Name = "edge.txt" }, ".txt"},
		{"too long", nil, func(r *parser.AddSampleRequest) { r.Name = strings.Repeat("a", 201) }, "long"},
		{"existing", nil, func(r *parser.AddSampleRequest) { r.Name = "edge-1" }, "already"},
		{"evidence clash", withEvidenceOf("edge-1", "evidence/edge-2-version.txt"), func(r *parser.AddSampleRequest) {
			r.VersionSource, r.Evidence = parser.VersionFromEvidence, []byte("Version 9.0\n")
		}, "already"},
		{"empty text", nil, func(r *parser.AddSampleRequest) { r.Text = nil }, "empty"},
		{"blank text", nil, func(r *parser.AddSampleRequest) { r.Text = []byte(" \n\t\n") }, "empty"},
		{"not utf-8", nil, func(r *parser.AddSampleRequest) { r.Text = []byte("Gi0/0 \xff up\n") }, "UTF-8"},
		{"nul", nil, func(r *parser.AddSampleRequest) { r.Text = []byte("Gi0/0 \x00 up\n") }, "NUL"},
		{"evidence not utf-8", nil, func(r *parser.AddSampleRequest) {
			r.VersionSource, r.Evidence = parser.VersionFromEvidence, []byte("\xfe")
		}, "UTF-8"},
		{"evidence nul", nil, func(r *parser.AddSampleRequest) {
			r.VersionSource, r.Evidence = parser.VersionFromEvidence, []byte("v\x00")
		}, "NUL"},
		{"evidence empty", nil, func(r *parser.AddSampleRequest) {
			r.VersionSource, r.Evidence = parser.VersionFromEvidence, []byte("  \n")
		}, "evidence"},
		{"evidence missing", nil, func(r *parser.AddSampleRequest) { r.VersionSource = parser.VersionFromEvidence }, "evidence"},
		{"evidence with asserted", nil, func(r *parser.AddSampleRequest) { r.Evidence = []byte("Version 9.0\n") }, "evidence"},
		{"evidence other version", nil, func(r *parser.AddSampleRequest) {
			r.VersionSource, r.Evidence, r.SoftwareVersion = parser.VersionFromEvidence, []byte("Version 9.1\n"), "9.1"
		}, "9.0"},
		{"unknown with a version", nil, func(r *parser.AddSampleRequest) { r.VersionSource = parser.VersionUnknown }, "unknown"},
		{"asserted unknown", nil, func(r *parser.AddSampleRequest) { r.SoftwareVersion = "unknown" }, "unknown"},
		{"bad source", nil, func(r *parser.AddSampleRequest) { r.VersionSource = "guess" }, "version_source"},
		{"no version", nil, func(r *parser.AddSampleRequest) { r.SoftwareVersion = "" }, "software_version"},
		{"newline in version", nil, func(r *parser.AddSampleRequest) { r.SoftwareVersion = "9.0\nprovenance: x" }, "control character"},
		{"tab in version", nil, func(r *parser.AddSampleRequest) { r.SoftwareVersion = "9.0\t" }, "control character"},
		{"zero-width space in version", nil, func(r *parser.AddSampleRequest) { r.SoftwareVersion = "1\u200b" }, "isn't printable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.fsys
			if f == nil {
				f = addParserFS(addManifest)
			}
			r := ok()
			c.edit(r)
			files, err := loadAdd(t, f).AddSample(r)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want an error with %q, got %v (files %d)", c.want, err, len(files))
			}
			if files != nil {
				t.Errorf("a refusal returns no files")
			}
		})
	}
}

// Text with expect_empty may be empty: a command that prints nothing.
func TestAddSampleEmptyWithExpectEmpty(t *testing.T) {
	files, err := loadAdd(t, addParserFS(addManifest)).AddSample(&parser.AddSampleRequest{Name: "none", SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown, ExpectEmpty: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[1].Path != "samples/none.txt" || len(files[1].Data) != 0 {
		t.Errorf("files = %+v", files)
	}
}

// #662: a sample's hardware is set (or removed) in its entry alone, as
// information; the rest of the manifest stays.
func TestSetSampleHardware(t *testing.T) {
	out, err := parser.SetSampleHardware([]byte(addManifest), "edge-1", "EX-48P rev B")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"# Interfaces on the lab edge.", "# the first capture", "hardware: EX-48P rev B"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q missing:\n%s", want, s)
		}
	}
	m, err := parser.ParseManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := parser.ParseManifest([]byte(addManifest))
	e := want.Samples["edge-1"]
	e.Hardware = "EX-48P rev B"
	want.Samples["edge-1"] = e
	if !reflect.DeepEqual(m, want) {
		t.Errorf("manifest changed beyond the hardware:\n got %+v\nwant %+v", m, want)
	}
	// Empty removes it again.
	back, err := parser.SetSampleHardware(out, "edge-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(back), "hardware") {
		t.Errorf("hardware not removed:\n%s", back)
	}
	// Unchanged is returned as it is.
	if same, err := parser.SetSampleHardware([]byte(addManifest), "edge-1", ""); err != nil || string(same) != addManifest {
		t.Errorf("unchanged: %v\n%s", err, same)
	}
	for name, c := range map[string]struct{ sample, hw, want string }{
		"no such sample":    {"edge-9", "X", "has no sample edge-9"},
		"control character": {"edge-1", "X\x1b[31m", "control"},
	} {
		if _, err := parser.SetSampleHardware([]byte(addManifest), c.sample, c.hw); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAddSampleRecordsHardware(t *testing.T) {
	p := loadAdd(t, addParserFS(addManifest))
	files, err := p.AddSample(&parser.AddSampleRequest{Name: "edge-2", Text: []byte("Gi0/2 203.0.113.9 up\n"), SoftwareVersion: "9.0", VersionSource: parser.VersionAsserted, Hardware: "EX-24T"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "manifest.yaml" {
			m, err := parser.ParseManifest(f.Data)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Samples["edge-2"].Hardware; got != "EX-24T" {
				t.Errorf("hardware = %q", got)
			}
			return
		}
	}
	t.Fatal("no manifest written")
}
