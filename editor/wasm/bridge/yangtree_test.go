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
		Text string `json:"text"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	if want := treeText(t, "ex-tree-shapes.tree"); res.Text != want {
		t.Fatalf("text =\n%s\nwant\n%s", res.Text, want)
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
