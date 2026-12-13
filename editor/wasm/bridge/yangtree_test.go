package bridge_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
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
	paths := []string{"example-os-show-interfaces-brief:interfaces/interface", "sib:interfaces/interface/ip", "ex-pd:dev/extra"}
	res := bindingsOf(t, bridge.ParserYANGBindings(only(files(t), pInterfaces), pInterfaces, paths))
	want := map[string]string{
		"example-os-show-interfaces-brief:interfaces/interface": "example-os-show-interfaces-brief:interfaces/interface",
		"sib:interfaces/interface/ip":                           "example-os-show-interfaces-brief:interfaces/interface/ip",
	}
	for p, w := range want {
		if res.Bindings[p] != w {
			t.Errorf("%s binds %q, want %q (errors %v)", p, res.Bindings[p], w, res.Errors)
		}
	}
	if _, ok := res.Bindings["ex-pd:dev/extra"]; ok {
		t.Error("a module outside the parser's schema got a binding")
	}
	// A parser with no schema binds nothing.
	none := bindingsOf(t, bridge.ParserYANGBindings(only(files(t), pArpPass), pArpPass, paths))
	if len(none.Bindings) != 0 {
		t.Errorf("a parser with no schema: got bindings %v", none.Bindings)
	}
}
