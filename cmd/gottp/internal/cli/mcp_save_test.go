package cli_test

// save_parser: what it guards and what it keeps.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/parser"
)

// save_parser may only add sensitive tags: none, removing a tag or
// changing its kind are a person's.
func TestMCPSensitiveTagsAreAddOnly(t *testing.T) {
	// A parser whose samples MCP serves (save_parser refuses any other),
	// with a tag on a variable its samples have no value for.
	root := approvedLibrary(t)
	appendView(t, root, mcpParser+"/manifest.yaml", "sensitive:\n  serial: serial\n")
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	save := func(sensitive map[string]any) toolResult {
		return call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": goodTmpl, "sensitive": sensitive})
	}
	for why, tags := range map[string]map[string]any{
		"none":           {"serial": "serial", "status": "none"},
		"removing a tag": {"status": "hostname"},
		"no tags":        {},
		"another kind":   {"serial": "secret"},
	} {
		if r := save(tags); !r.isError || !strings.Contains(r.text, "sensitive") {
			t.Errorf("%s: not refused: %+v", why, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save wrote")
	}
	// Adding a tag, keeping the existing one, is the LLM's to do.
	if r := save(map[string]any{"serial": "serial", "x": "hostname"}); r.isError {
		t.Fatalf("adding a tag: %s", r.text)
	}
	got, err := viewParser(root, mcpParser)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"serial": "serial", "x": "hostname"}; !reflect.DeepEqual(got.Manifest.Sensitive, want) {
		t.Fatalf("sensitive: %v, want %v", got.Manifest.Sensitive, want)
	}
}

// save_parser guards its whole reply before it writes: a reply the guard
// would block refuses the save, and nothing is written.
func TestMCPSaveGuardsBeforeWriting(t *testing.T) {
	root := approvedLibrary(t)
	// A note in the parser folder holding an address: the guard finds it
	// in the folder read_parser returns, so the parser's samples are
	// withheld and the save is refused before any gate runs.
	writeTree(t, root, map[string]string{mcpParser + "/NOTES.md": "lab router at 10.0.3.77\n"})
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	// The gates pass, so without the guard the files would be written.
	r := call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief",
		"template": goodTmpl,
	})
	if !r.isError || r.text != mcpserver.SaveWithheldMessage || strings.Contains(r.text, "10.0.3.77") {
		t.Fatalf("save_parser: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a save whose reply was blocked wrote")
	}
}

// save_parser keeps what the library records of the parser but its
// template's provenance and the tags it adds: the sample entries stay, and
// the earlier provenance is kept as previous. (The manifest is put
// together from command.yaml and templates.yaml, ADR 0005: a comment in a
// manifest has nowhere to live.)
func TestMCPSaveKeepsManifestLayout(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	if r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": goodTmpl, "sensitive": map[string]any{"name": "hostname"}}); r.isError {
		t.Fatalf("save_parser: %s", r.text)
	}
	m, err := parser.ParseManifest([]byte(viewRead(t, root, mcpParser, "manifest.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Samples["edge-1"]; !ok || m.Provenance.Generator != parser.GeneratorModel || m.Provenance.Previous == nil || m.Provenance.Previous.Generator != parser.GeneratorHuman || m.Sensitive["name"] != "hostname" {
		t.Errorf("manifest after the save: %+v", m)
	}
}
