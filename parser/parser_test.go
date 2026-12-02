package parser_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

const goodManifest = `format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: human
  gottp_version: v0.3.0
  created: 2026-12-01T10:00:00Z
  human_edited: true
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: evidence
    version_evidence: evidence/edge-1.txt
  edge-2:
    software_version: unknown
    version_source: unknown
sensitive:
  interfaces.description: description
`

const template = `<group name="interfaces">
{{ name }} {{ ip }} {{ status }}
</group>
`

// goodParser is a standalone parser folder at the FS root.
func goodParser() fstest.MapFS {
	return fstest.MapFS{
		"manifest.yaml":         {Data: []byte(goodManifest)},
		"template.ttp":          {Data: []byte(template)},
		"schema.yang":           {Data: []byte("module example { }\n")},
		"guard.yaml":            {Data: []byte("accepted: []\n")},
		"README.md":             {Data: []byte("# notes\n")},
		".git/HEAD":             {Data: []byte("ref: refs/heads/main\n")},
		"samples/edge-1.txt":    {Data: []byte("Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 down\n")},
		"samples/edge-2.txt":    {Data: []byte("Gi0/0 203.0.113.9 up\n")},
		"samples/notes.md":      {Data: []byte("captured on edge-1.example.net\n")},
		"expected/edge-1.json":  {Data: []byte(`[{"interfaces":[{"name":"Gi0/0","ip":"192.0.2.1","status":"up"}]}]` + "\n")},
		"evidence/edge-1.txt":   {Data: []byte("Example OS Software, Version 1.2(3)A\n")},
		"samples/.DS_Store":     {Data: []byte{0}},
		"expected/.placeholder": {Data: nil},
	}
}

func TestLoadGoodParser(t *testing.T) {
	p, err := parser.Load(goodParser(), ".")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := p.Manifest
	if m.Platform != "Example OS" || m.SoftwareVersion != "1.2(3)A" || m.Command != "show interfaces brief" || m.CommandStem != "show-interfaces-brief" {
		t.Fatalf("identity: %+v", m)
	}
	if m.Provenance.Generator != parser.GeneratorHuman || !m.Provenance.HumanEdited || m.Provenance.GottpVersion != "v0.3.0" {
		t.Fatalf("provenance: %+v", m.Provenance)
	}
	if m.Sensitive["interfaces.description"] != "description" {
		t.Fatalf("sensitive: %+v", m.Sensitive)
	}
	if string(p.Template) != template || len(p.Schema) == 0 {
		t.Fatalf("template/schema not read")
	}
	if len(p.Samples) != 2 || p.Samples[0].Name != "edge-1" || p.Samples[1].Name != "edge-2" {
		t.Fatalf("samples: %+v", p.Samples)
	}
	s1, s2 := p.Samples[0], p.Samples[1]
	if s1.Path != "samples/edge-1.txt" || s1.ExpectedPath != "expected/edge-1.json" || len(s1.Expected) == 0 || len(s1.VersionEvidence) == 0 {
		t.Fatalf("sample 1: %+v", s1)
	}
	if s1.Meta.VersionSource != parser.VersionFromEvidence {
		t.Fatalf("sample 1 meta: %+v", s1.Meta)
	}
	if s2.Expected != nil || s2.ExpectedPath != "" {
		t.Fatalf("sample 2 should be unapproved: %+v", s2)
	}
}

func TestLoadParserInSubfolder(t *testing.T) {
	fsys := fstest.MapFS{}
	for k, v := range goodParser() {
		fsys["work/show-interfaces-brief/"+k] = v
	}
	p, err := parser.Load(fsys, "work/show-interfaces-brief")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p.Dir != "work/show-interfaces-brief" || p.Samples[0].Path != "work/show-interfaces-brief/samples/edge-1.txt" {
		t.Fatalf("paths not FS-relative: %q %q", p.Dir, p.Samples[0].Path)
	}
}

func TestLoadParserWithoutSchemaOrSamples(t *testing.T) {
	m := strings.Split(goodManifest, "samples:")[0]
	p, err := parser.Load(fstest.MapFS{
		"manifest.yaml": {Data: []byte(m)},
		"template.ttp":  {Data: []byte(template)},
	}, ".")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p.Schema != nil || len(p.Samples) != 0 {
		t.Fatalf("want no schema and no samples: %+v", p)
	}
}

// Each bad fixture is the good parser with one change, and must give exactly
// one problem that names the file.
func TestLoadBadParsers(t *testing.T) {
	cases := []struct {
		name     string
		edit     func(fstest.MapFS)
		wantPath string
		wantMsg  string
	}{
		{"unknown manifest field", func(f fstest.MapFS) { setManifest(f, goodManifest+"comand: x\n") }, "manifest.yaml", `unknown field "comand"`},
		{"unknown nested field", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "  human_edited: true\n", "  human_edited: true\n  modle_id: x\n", 1))
		}, "manifest.yaml", `unknown field "provenance.modle_id"`},
		{"unquoted number for a string", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "software_version: 1.2(3)A\ncommand", "software_version: 15.2\ncommand", 1))
		}, "manifest.yaml", "want a string"},
		{"unsupported format_version", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "format_version: 1", "format_version: 2", 1))
		}, "manifest.yaml", "format_version"},
		{"bad generator", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "generator: human", "generator: robot", 1))
		}, "manifest.yaml", "generator"},
		{"command_stem not the cleaned command", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "command_stem: show-interfaces-brief", "command_stem: show-int-brief", 1))
		}, "manifest.yaml", `command_stem "show-int-brief" should be "show-interfaces-brief"`},
		{"command_stem not clean", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "command_stem: show-interfaces-brief", "command_stem: Show_Int", 1))
		}, "manifest.yaml", "command_stem"},
		{"missing template", func(f fstest.MapFS) { delete(f, "template.ttp") }, "template.ttp", "missing"},
		{"missing manifest", func(f fstest.MapFS) { delete(f, "manifest.yaml") }, "manifest.yaml", "missing"},
		{"unexpected file", func(f fstest.MapFS) { f["notes.txt"] = &fstest.MapFile{Data: []byte("x")} }, "notes.txt", "unexpected file"},
		{"unexpected folder", func(f fstest.MapFS) { f["drafts/a.ttp"] = &fstest.MapFile{Data: []byte("x")} }, "drafts", "unexpected folder"},
		{"sample that isn't .txt", func(f fstest.MapFS) { f["samples/edge-3.log"] = &fstest.MapFile{Data: []byte("x")} }, "samples/edge-3.log", "unexpected file"},
		{"sample without manifest entry", func(f fstest.MapFS) { f["samples/edge-3.txt"] = &fstest.MapFile{Data: []byte("x")} }, "samples/edge-3.txt", "no entry"},
		{"manifest entry without sample", func(f fstest.MapFS) { delete(f, "samples/edge-2.txt"); delete(f, "expected/edge-2.json") }, "manifest.yaml", "samples/edge-2.txt"},
		{"approved output without sample", func(f fstest.MapFS) { f["expected/ghost.json"] = &fstest.MapFile{Data: []byte("[]")} }, "expected/ghost.json", "no sample"},
		{"unreferenced version evidence", func(f fstest.MapFS) { f["evidence/other.txt"] = &fstest.MapFile{Data: []byte("x")} }, "evidence/other.txt", "not referenced"},
		{"missing version evidence", func(f fstest.MapFS) { delete(f, "evidence/edge-1.txt") }, "manifest.yaml", "evidence/edge-1.txt"},
		{"confirmed sample version disagrees", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "  edge-1:\n    software_version: 1.2(3)A", "  edge-1:\n    software_version: 1.2(4)B", 1))
		}, "manifest.yaml", "disagrees"},
		{"evidence source without evidence file", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "    version_evidence: evidence/edge-1.txt\n", "", 1))
			delete(f, "evidence/edge-1.txt")
		}, "manifest.yaml", "version_evidence"},
		{"unknown source with a version", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "    software_version: unknown\n", "    software_version: 1.2(3)A\n", 1))
		}, "manifest.yaml", "unknown"},
		{"anonymized without rules version", func(f fstest.MapFS) {
			setManifest(f, strings.Replace(goodManifest, "    version_source: unknown\n", "    version_source: unknown\n    anonymized: true\n", 1))
		}, "manifest.yaml", "anonymizer_rules_version"},
		{"symlink", func(f fstest.MapFS) {
			f["link.ttp"] = &fstest.MapFile{Data: []byte("template.ttp"), Mode: 0o777 | fs.ModeSymlink}
		}, "link.ttp", "not a regular file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := goodParser()
			tc.edit(f)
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

func setManifest(f fstest.MapFS, m string) { f["manifest.yaml"] = &fstest.MapFile{Data: []byte(m)} }

func assertOneProblem(t *testing.T, err error, path, msg string) {
	t.Helper()
	var le *parser.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("error is %T, want *parser.LoadError: %v", err, err)
	}
	if len(le.Problems) != 1 {
		t.Fatalf("want 1 problem, got %d:\n%v", len(le.Problems), err)
	}
	p := le.Problems[0]
	if p.Path != path || !strings.Contains(p.Message, msg) {
		t.Fatalf("problem = %q: %q; want %q containing %q", p.Path, p.Message, path, msg)
	}
	if !strings.HasPrefix(err.Error(), path+": ") {
		t.Fatalf("error text doesn't start with the file: %q", err)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"15.2(4)M3":            "15-2-4-m3",
		"Cisco IOS-XE":         "cisco-ios-xe",
		"  show ip  int brief": "show-ip-int-brief",
		"--A__b--":             "a-b",
		"unknown":              "unknown",
		"Ünïcode":              "n-code",
		"!!!":                  "",
	} {
		if got := parser.CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A missing parser folder is one problem, not one per missing file.
func TestLoadMissingFolder(t *testing.T) {
	_, err := parser.Load(fstest.MapFS{}, "nope")
	assertOneProblem(t, err, "nope", "cannot read folder")
}
