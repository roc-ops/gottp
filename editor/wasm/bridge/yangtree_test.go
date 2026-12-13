package bridge_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/parser"
)

const treeData = "../../../internal/yang/testdata/tree"

func treeText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(treeData, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The editor's tree of a module is the gottp command's: the same JSON, and
// the same text as `pyang -f tree`.
func TestYANGTreeMatchesPyang(t *testing.T) {
	// Modules by file name, as a library's yang/ folder or a module folder
	// holds them, and by module name, as the YANG modules list holds them.
	mods := map[string]string{
		"ex-tree-sub@2025-02-01.yang": treeText(t, "ex-tree-sub@2025-02-01.yang"),
		"ex-tree-types":               treeText(t, "ex-tree-types@2025-01-01.yang"),
	}
	r := bridge.YANGTree(treeText(t, "ex-tree@2025-02-01.yang"), mods)
	if r.Error != "" {
		t.Fatalf("YANGTree: %s", r.Error)
	}
	var res struct {
		Text string `json:"text"`
		Tree struct {
			Module string `json:"module"`
			Data   []struct {
				Name     string `json:"name"`
				Line     int    `json:"line"`
				Binding  string `json:"binding"`
				Children []struct {
					Name string `json:"name"`
				} `json:"children"`
			} `json:"data"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if want := treeText(t, "ex-tree.tree"); res.Text != want {
		t.Fatalf("text =\n%s\nwant\n%s", res.Text, want)
	}
	if res.Tree.Module != "ex-tree" || len(res.Tree.Data) != 3 || res.Tree.Data[1].Name != "system" || res.Tree.Data[1].Line != 34 || res.Tree.Data[1].Binding != "ex-tree:system" {
		t.Fatalf("tree = %+v", res.Tree)
	}
}

// An import's revision-date takes that revision, not the latest (#870).
func TestYANGTreeImportRevisionDate(t *testing.T) {
	later := strings.Replace(treeText(t, "ex-tree-base@2025-03-01.yang"), "notification alarm", "notification alarm-gone", 1)
	mods := map[string]string{
		"ex-tree-shapes-a@2025-03-01.yang": treeText(t, "ex-tree-shapes-a@2025-03-01.yang"),
		"ex-tree-shapes-b@2025-03-01.yang": treeText(t, "ex-tree-shapes-b@2025-03-01.yang"),
		"ex-tree-shapes-c@2025-03-01.yang": treeText(t, "ex-tree-shapes-c@2025-03-01.yang"),
		"ex-tree-base@2025-01-01.yang":     treeText(t, "ex-tree-base@2025-01-01.yang"),
		"ex-tree-base@2025-03-01.yang":     later,
	}
	r := bridge.YANGTree(treeText(t, "ex-tree-shapes@2025-03-01.yang"), mods)
	if r.Error != "" {
		t.Fatalf("YANGTree: %s", r.Error)
	}
	var res struct {
		Text    string            `json:"text"`
		Sources map[string]string `json:"sources"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if want := treeText(t, "ex-tree-shapes.tree"); res.Text != want {
		t.Fatalf("text =\n%s\nwant\n%s", res.Text, want)
	}
	// "Show in source" opens the revision the tree was built from, not
	// the latest (#883).
	if res.Sources["ex-tree-base"] != treeText(t, "ex-tree-base@2025-01-01.yang") {
		t.Error("sources: ex-tree-base is not the import's revision-date text")
	}
	if res.Sources["ex-tree-shapes"] != treeText(t, "ex-tree-shapes@2025-03-01.yang") || res.Sources["ex-tree-shapes-a"] == "" {
		t.Errorf("sources: want the module and its submodules, got keys %v", len(res.Sources))
	}
}

func TestYANGTreeLatestRevisionAndErrors(t *testing.T) {
	old := strings.Replace(treeText(t, "ex-tree-types@2025-01-01.yang"), "grouping", "grouping-gone", 1)
	mods := map[string]string{
		"ex-tree-sub@2025-02-01.yang":   treeText(t, "ex-tree-sub@2025-02-01.yang"),
		"ex-tree-types@2024-01-01.yang": old,
		"ex-tree-types@2025-01-01.yang": treeText(t, "ex-tree-types@2025-01-01.yang"),
	}
	if r := bridge.YANGTree(treeText(t, "ex-tree@2025-02-01.yang"), mods); r.Error != "" {
		t.Fatalf("the latest revision should be used: %s", r.Error)
	}
	delete(mods, "ex-tree-types@2025-01-01.yang")
	delete(mods, "ex-tree-types@2024-01-01.yang")
	r := bridge.YANGTree(treeText(t, "ex-tree@2025-02-01.yang"), mods)
	if !strings.Contains(r.Error, "ex-tree-types") {
		t.Fatalf("missing import: want an error naming it, got %+v", r)
	}
	if r := bridge.YANGTree("module bad {", nil); r.Error == "" {
		t.Fatal("an unparsable module should be an error")
	}
}

type bindingsResult struct {
	Bindings map[string]string `json:"bindings"`
	Errors   map[string]string `json:"errors"`
}

func bindingsOf(t *testing.T, r *bridge.Response) bindingsResult {
	t.Helper()
	if r.Error != "" {
		t.Fatalf("bindings: %s", r.Error)
	}
	var res bindingsResult
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// The viewer links a group only to what gottp's own path lookup binds it
// to, over the modules the template's check uses (#883).
func TestYANGBindings(t *testing.T) {
	mods := map[string]string{}
	for _, n := range []string{"ex-pd", "ex-pe"} {
		mods[n] = treeText(t, "bind/"+n+".yang")
	}
	res := bindingsOf(t, bridge.YANGBindings([]string{"pd:dev/id", "dev/id", "nope:x"}, mods))
	if got := res.Bindings["pd:dev/id"]; got != "ex-pd:dev/id" {
		t.Errorf("pd:dev/id binds %q, want ex-pd:dev/id", got)
	}
	for _, p := range []string{"dev/id", "nope:x"} {
		if _, ok := res.Bindings[p]; ok || res.Errors[p] == "" {
			t.Errorf("%s: want no binding and an error, got %q / %q", p, res.Bindings[p], res.Errors[p])
		}
	}

	none := bindingsOf(t, bridge.YANGBindings([]string{"pd:dev/extra"}, nil))
	if len(none.Bindings) != 0 || none.Errors["pd:dev/extra"] == "" {
		t.Errorf("no modules: want no bindings, got %v", none)
	}
}

// A library parser's paths resolve over its gate 2 modules: its schema.
func TestParserYANGBindings(t *testing.T) {
	// Gate 2 lets a binding name only the schema's module, by name: the
	// prefix (sib) and no module are refused, so they link to nothing.
	const mod = "example-os-show-interfaces-brief"
	paths := []string{mod + ":interfaces/interface", mod + ":interfaces/interface/ip", "sib:interfaces/interface/ip", "sib:interfaces/interface", "interfaces/interface", "ex-pd:dev/extra"}
	res := bindingsOf(t, bridge.ParserYANGBindings(only(files(t), pInterfaces), pInterfaces, paths))
	want := map[string]string{
		mod + ":interfaces/interface":    mod + ":interfaces/interface",
		mod + ":interfaces/interface/ip": mod + ":interfaces/interface/ip",
	}
	if !reflect.DeepEqual(res.Bindings, want) {
		t.Errorf("bindings %v, want %v (errors %v)", res.Bindings, want, res.Errors)
	}
	for _, p := range paths[2:] {
		if res.Errors[p] == "" {
			t.Errorf("%s: want an error, got none", p)
		}
	}
	// A parser with no schema binds nothing.
	none := bindingsOf(t, bridge.ParserYANGBindings(only(files(t), pArpPass), pArpPass, paths))
	if len(none.Bindings) != 0 {
		t.Errorf("a parser with no schema: got bindings %v", none.Bindings)
	}
}

// A bound parser binds a pinned module by name only, as gate 2 does
// (#883): not its prefix, not with no module.
func TestParserYANGBindingsBound(t *testing.T) {
	types, ifs := stdFile(t, "ex-types@2024-01-10.yang"), stdFile(t, "ex-interfaces@2024-02-01.yang")
	manifest := "format_version: 1\nplatform: Example OS\nsoftware_version: \"1.0\"\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: \"1.0\"\n    version_source: asserted\nbinding:\n" +
		"  - name: ex-interfaces\n    revision: 2024-02-01\n    sha256: " + parser.ModuleSHA256(ifs) + "\n" +
		"  - name: ex-types\n    revision: 2024-01-10\n    sha256: " + parser.ModuleSHA256(types) + "\n"
	fs := bridge.Files{
		"p/manifest.yaml":      []byte(manifest),
		"p/template.ttp":       []byte("<group name=\"interface*\" yang=\"ex-interfaces:interfaces/interface\">\nInterface {{ name }}\n</group>\n"),
		"p/samples/edge-1.txt": []byte("Interface eth0\n"),
	}
	mods := bridge.Files{"ex-types@2024-01-10.yang": types, "ex-interfaces@2024-02-01.yang": ifs}
	paths := []string{"ex-interfaces:interfaces/interface", "exif:interfaces/interface", "interfaces/interface"}
	res := bindingsOf(t, bridge.ParserYANGBindings(fs, "p", paths, mods))
	want := map[string]string{"ex-interfaces:interfaces/interface": "ex-interfaces:interfaces/interface"}
	if !reflect.DeepEqual(res.Bindings, want) {
		t.Errorf("bindings %v, want %v (errors %v)", res.Bindings, want, res.Errors)
	}
	for _, p := range paths[1:] {
		if res.Errors[p] == "" {
			t.Errorf("%s: want an error, got none", p)
		}
	}
}
