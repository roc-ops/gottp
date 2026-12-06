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
		t.Fatalf("sample path not library-relative: %q", got)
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
	const ifBrief = "example-os/1-2-3-a/show-interfaces-brief"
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
		{"unclean empty version folder", func(f fstest.MapFS) {
			f["other-os/Not Clean/.keep"] = &fstest.MapFile{}
		}, "other-os/Not Clean", "not a cleaned name"},
		{"symlinked markdown file", func(f fstest.MapFS) {
			f["other-os/LINK.md"] = &fstest.MapFile{Mode: fs.ModeSymlink}
		}, "other-os/LINK.md", "not a regular file"},
		{"version folder name mismatch", func(f fstest.MapFS) {
			moveDir(f, "other-os/9-0", "other-os/9.0")
		}, "other-os/9.0/show-arp/manifest.yaml", `folder name "9.0" should be "9-0"`},
		{"command folder name mismatch", func(f fstest.MapFS) {
			moveDir(f, ifBrief, "example-os/1-2-3-a/show-int-brief")
		}, "example-os/1-2-3-a/show-int-brief/manifest.yaml", `folder name "show-int-brief" should be "show-interfaces-brief"`},
		{"platform mismatch", func(f fstest.MapFS) {
			replaceIn(f, "other-os/9-0/show-arp/manifest.yaml", "platform: Other-OS", "platform: Other OS")
		}, "other-os/9-0/show-arp/manifest.yaml", `platform "Other OS" differs from "Other-OS"`},
		{"parser in the wrong version folder", func(f fstest.MapFS) {
			moveDir(f, "example-os/unknown/show-clock", "example-os/1-2-3-a/show-clock")
		}, "example-os/1-2-3-a/show-clock/manifest.yaml", `folder name "1-2-3-a" should be "unknown"`},
		{"software version collision after cleanup", func(f fstest.MapFS) {
			replaceIn(f, "example-os/1-2-3-a/show-version/manifest.yaml", "software_version: 1.2(3)A", "software_version: 1.2.3.A")
		}, "example-os/1-2-3-a/show-version/manifest.yaml", `collision`},
		{"command_stem not the cleaned command", func(f fstest.MapFS) {
			addParser(f, parserSpec{"example-os/1-2-3-a/sh-int-br", "Example OS", "1.2(3)A", "Show Interfaces  Brief", "sh-int-br", "", ""})
		}, "example-os/1-2-3-a/sh-int-br/manifest.yaml", `command_stem "sh-int-br" should be "show-interfaces-brief"`},
		{"unexpected file at root", func(f fstest.MapFS) { f["stray.txt"] = &fstest.MapFile{Data: []byte("x")} }, "stray.txt", "unexpected file"},
		{"unexpected file in platform", func(f fstest.MapFS) { f["example-os/guard.yaml"] = &fstest.MapFile{Data: []byte("x")} }, "example-os/guard.yaml", "unexpected file"},
		{"unexpected file in version", func(f fstest.MapFS) { f["example-os/1-2-3-a/notes.yaml"] = &fstest.MapFile{Data: []byte("x")} }, "example-os/1-2-3-a/notes.yaml", "unexpected file"},
		{"unexpected file in parser", func(f fstest.MapFS) { f[ifBrief+"/output.json"] = &fstest.MapFile{Data: []byte("x")} }, ifBrief + "/output.json", "unexpected file"},
		{"confirmed sample version disagrees", func(f fstest.MapFS) {
			replaceIn(f, ifBrief+"/manifest.yaml", "  edge-1:\n    software_version: 1.2(3)A", "  edge-1:\n    software_version: 1.2(4)B")
		}, ifBrief + "/manifest.yaml", "disagrees"},
		{"bad manifest", func(f fstest.MapFS) { replaceIn(f, ifBrief+"/manifest.yaml", "command:", "comand:") }, ifBrief + "/manifest.yaml", `unknown field "comand"`},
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
	replaceIn(f, "other-os/9-0/show-arp/manifest.yaml", "command:", "comand:")
	f["example-os/1-2-3-a/stray.txt"] = &fstest.MapFile{Data: []byte("x")}
	lib, err := library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || len(le.Problems) != 2 {
		t.Fatalf("want 2 problems, got %v", err)
	}
	if le.Problems[0].Path != "example-os/1-2-3-a/stray.txt" || le.Problems[1].Path != "other-os/9-0/show-arp/manifest.yaml" {
		t.Fatalf("problems not sorted by path: %v", err)
	}
	if lib == nil || len(lib.Parsers) != 3 {
		t.Fatalf("want the 3 good parsers back, got %+v", lib)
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
