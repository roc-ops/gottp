package library_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func TestLoadGoodLibrary(t *testing.T) {
	lib, err := library.Load(goodLibrary())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c := lib.Config
	if c.Name != "example-parsers" || c.ID != "5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69" || c.FormatVersion != 1 || c.Description == "" {
		t.Fatalf("config: %+v", c)
	}
	if c.NamespaceBase() != "urn:example:parsers" {
		t.Fatalf("namespace base: %q", c.NamespaceBase())
	}
	var dirs []string
	for _, p := range lib.Parsers {
		dirs = append(dirs, p.Dir)
	}
	want := "example-os/1-2-3-a/show-interfaces-brief example-os/1-2-3-a/show-version example-os/unknown/show-clock other-os/9-0/show-arp"
	if strings.Join(dirs, " ") != want {
		t.Fatalf("parsers = %v", dirs)
	}
	if len(lib.Platforms) != 2 || lib.Platforms[0].Dir != "example-os" || lib.Platforms[1].Config.Platform != "Other-OS" {
		t.Fatalf("platforms: %+v", lib.Platforms)
	}
	if got := lib.Platforms[0].NamespaceBase(lib.Config); got != "urn:example:os" {
		t.Fatalf("platform namespace base override: %q", got)
	}
	if got := lib.Platforms[1].NamespaceBase(lib.Config); got != "urn:example:parsers" {
		t.Fatalf("platform namespace base default: %q", got)
	}
	if got := lib.NamespaceBase(lib.Parsers[0]); got != "urn:example:os" {
		t.Fatalf("parser namespace base from platform.yaml: %q", got)
	}
	if got := lib.NamespaceBase(lib.Parsers[3]); got != "urn:example:parsers" {
		t.Fatalf("parser namespace base from library.yaml: %q", got)
	}
	if got := lib.Parsers[0].Samples[0].Path; got != "example-os/1-2-3-a/show-interfaces-brief/samples/edge-1.txt" {
		t.Fatalf("sample path not in the view: %q", got)
	}
	if got := lib.RealPath(lib.Parsers[0].Samples[0].Path); got != "example-os/commands/show-interfaces-brief/samples/1-2-3-a/edge-1.txt" {
		t.Fatalf("sample's library file: %q", got)
	}
}

func TestDefaultNamespaceBase(t *testing.T) {
	f := goodLibrary()
	replaceIn(f, "library.yaml", "schema:\n  namespace_base: urn:example:parsers\n", "")
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.Config.NamespaceBase(); got != "urn:gottp:parser" {
		t.Fatalf("default namespace base = %q", got)
	}
}

// Each bad fixture is the good library with one change, and must give
// exactly one problem that names the file.
func TestLoadBadLibraries(t *testing.T) {
	const ifBrief = "example-os/commands/show-interfaces-brief"
	cases := []struct {
		name     string
		edit     func(fstest.MapFS)
		wantPath string
		wantMsg  string
	}{
		{"no library.yaml", func(f fstest.MapFS) { delete(f, "library.yaml") }, "library.yaml", "missing"},
		{"unknown library field", func(f fstest.MapFS) { replaceIn(f, "library.yaml", "name:", "version: 2\nname:") }, "library.yaml", `unknown field "version"`},
		{"bad library id", func(f fstest.MapFS) { replaceIn(f, "library.yaml", "id: 5f0c6a8e", "id: xx0c6a8e") }, "library.yaml", "id"},
		{"unknown platform field", func(f fstest.MapFS) { replaceIn(f, "other-os/platform.yaml", "platform:", "vendor: x\nplatform:") }, "other-os/platform.yaml", `unknown field "vendor"`},
		{"missing platform.yaml", func(f fstest.MapFS) { delete(f, "other-os/platform.yaml") }, "other-os/platform.yaml", "missing"},
		{"platform folder name mismatch", func(f fstest.MapFS) {
			moveDir(f, "other-os", "otheros")
		}, "otheros/platform.yaml", `folder name "otheros" should be "other-os"`},
		{"symlinked markdown file", func(f fstest.MapFS) {
			f["other-os/LINK.md"] = &fstest.MapFile{Mode: fs.ModeSymlink}
		}, "other-os/LINK.md", "not a regular file"},
		{"the old layout's software version folder", func(f fstest.MapFS) {
			f["other-os/9-0/show-arp/manifest.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\n")}
		}, "other-os/9-0", "unexpected folder in a platform folder (expected platform.yaml, commands/ and versions/): a folder per software version is the layout before ADR 0005, which this gottp no longer reads"},
		{"version list file name mismatch", func(f fstest.MapFS) {
			f["other-os/versions/9.1.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"9.1\"\n")}
		}, "other-os/versions/9.1.yaml", `file name "9.1.yaml" should be "9-1.yaml", the cleaned form of software_version "9.1"`},
		{"command folder name mismatch", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/command.yaml", "command_stem: show-interfaces-brief", "command_stem: show-int-brief")
		}, ifBrief + "/command.yaml", `folder name "show-interfaces-brief" should be "show-int-brief", the command_stem in command.yaml`},
		{"command_stem not the cleaned command", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/command.yaml", "command: show interfaces brief", "command: Show Interfaces  Brief Detail")
		}, ifBrief + "/command.yaml", `command_stem "show-interfaces-brief" should be "show-interfaces-brief-detail"`},
		{"software version collision after cleanup", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/command.yaml", "software_version: 1.2(3)A", "software_version: 1.2.3.A")
		}, ifBrief + "/command.yaml", `samples.1-2-3-a.edge-1: software_version "1.2.3.A" differs from "1.2(3)A" in example-os/versions/1-2-3-a.yaml, which cleans to the same folder (a collision after cleanup)`},
		{"unexpected file at root", func(f fstest.MapFS) { f["stray.txt"] = &fstest.MapFile{Data: []byte("x")} }, "stray.txt", "unexpected file"},
		{"unexpected file in platform", func(f fstest.MapFS) { f["example-os/guard.yaml"] = &fstest.MapFile{Data: []byte("x")} }, "example-os/guard.yaml", "unexpected file"},
		{"unexpected file in a command folder", func(f fstest.MapFS) { f[ifBrief+"/notes.yaml"] = &fstest.MapFile{Data: []byte("x")} }, ifBrief + "/notes.yaml", "unexpected file in a command folder"},
		{"unexpected file in samples", func(f fstest.MapFS) { f[ifBrief+"/samples/1-2-3-a/output.json"] = &fstest.MapFile{Data: []byte("x")} }, ifBrief + "/samples/1-2-3-a/output.json", "unexpected file"},
		{"a sample file straight under samples", func(f fstest.MapFS) { f[ifBrief+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("x")} }, ifBrief + "/samples/edge-2.txt", "samples/ holds one folder per software version"},
		{"sample without an entry", func(f fstest.MapFS) {
			f[ifBrief+"/samples/1-2-3-a/edge-2.txt"] = &fstest.MapFile{Data: []byte("Gi0/0 192.0.2.1 up\n")}
		}, ifBrief + "/samples/1-2-3-a/edge-2.txt", "sample has no entry under samples.1-2-3-a in command.yaml"},
		{"bad command.yaml", func(f fstest.MapFS) { replaceIn(f, ifBrief+"/command.yaml", "command:", "comand:") }, ifBrief + "/command.yaml", `unknown field "comand"`},
		{"bad provenance", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/templates.yaml", "generator: human", "generator: robot")
		}, ifBrief + "/templates.yaml", "templates.1.provenance.generator"},
		{"template without an entry", func(f fstest.MapFS) {
			f[ifBrief+"/templates/2.ttp"] = &fstest.MapFile{Data: []byte(templateText)}
		}, ifBrief + "/templates/2.ttp", "template has no entry under templates in templates.yaml"},
		{"entry without a template", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/templates.yaml", "templates:\n", "templates:\n  3:\n    provenance:\n      generator: human\n")
		}, ifBrief + "/templates.yaml", "templates.3: example-os/commands/show-interfaces-brief/templates/3.ttp not found"},
		{"badly numbered template", func(f fstest.MapFS) {
			f[ifBrief+"/templates/01.ttp"] = &fstest.MapFile{Data: []byte(templateText)}
		}, ifBrief + "/templates/01.ttp", "a template is templates/<n>.ttp, numbered from 1"},
		{"list names a missing command", func(f fstest.MapFS) {
			addToList(f, "other-os", "9-0", "9.0", "show-clock", "{template: 1}")
		}, "other-os/versions/9-0.yaml", "commands.show-clock: no such command (other-os/commands/show-clock/ not found)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := goodLibrary()
			tc.edit(f)
			_, err := library.Load(f)
			assertOneProblem(t, err, tc.wantPath, tc.wantMsg)
		})
	}
}

func assertOneProblem(t *testing.T, err error, path, msg string) {
	t.Helper()
	if err == nil {
		t.Fatalf("loaded without error")
	}
	var le *parser.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("error is %T, want *parser.LoadError: %v", err, err)
	}
	if len(le.Problems) != 1 {
		t.Fatalf("want 1 problem, got %d:\n%v", len(le.Problems), err)
	}
	p := le.Problems[0]
	if p.Path != path || !strings.Contains(p.Message, msg) {
		t.Fatalf("problem = %q: %q\nwant %q containing %q", p.Path, p.Message, path, msg)
	}
}

// A broken parser doesn't hide the others: Load still returns every parser
// that loads, with the error.
func TestLoadKeepsGoodParsersBesideBrokenOnes(t *testing.T) {
	f := goodLibrary()
	replaceIn(f, "other-os/commands/show-arp/command.yaml", "command:", "comand:")
	f["example-os/commands/show-version/stray.txt"] = &fstest.MapFile{Data: []byte("x")}
	lib, err := library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || len(le.Problems) != 2 {
		t.Fatalf("want 2 problems, got %v", err)
	}
	if le.Problems[0].Path != "example-os/commands/show-version/stray.txt" || le.Problems[1].Path != "other-os/commands/show-arp/command.yaml" {
		t.Fatalf("problems not sorted by path: %v", err)
	}
	if lib == nil || len(lib.Parsers) != 2 {
		t.Fatalf("want the 2 good parsers back, got %+v", lib)
	}
}

func TestLoadFromSubFS(t *testing.T) {
	f := fstest.MapFS{}
	for k, v := range goodLibrary() {
		f["work/lib/"+k] = v
	}
	sub, err := fs.Sub(f, "work/lib")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.Load(sub); err != nil {
		t.Fatalf("Load(sub): %v", err)
	}
}
