package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// treeData is internal/yang's tree fixtures: modules and the goldens
// `pyang -f tree` printed for them.
const treeData = "../../../../internal/yang/testdata/tree"

func treeFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(treeData, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// copyTreeModules copies the named fixtures into dir.
func copyTreeModules(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(treeFile(t, n)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var treeModules = []string{"ex-tree@2025-02-01.yang", "ex-tree-sub@2025-02-01.yang", "ex-tree-types@2025-01-01.yang"}

func TestYANGTreeOfAModuleFile(t *testing.T) {
	dir := t.TempDir()
	copyTreeModules(t, dir, treeModules...)
	r := run(t, dir, "yang", "tree", "ex-tree@2025-02-01.yang")
	if r.code != 0 {
		t.Fatalf("yang tree: %+v", r)
	}
	if want := treeFile(t, "ex-tree.tree"); r.stdout != want {
		t.Fatalf("yang tree =\n%s\nwant (pyang -f tree)\n%s", r.stdout, want)
	}
	r = run(t, dir, "yang", "tree", "ex-tree-sub@2025-02-01.yang")
	if want := treeFile(t, "ex-tree-sub.tree"); r.code != 0 || r.stdout != want {
		t.Fatalf("yang tree of a submodule: %+v\nwant\n%s", r, want)
	}
}

func TestYANGTreeByNameFromLibraryAndYANGDir(t *testing.T) {
	root := newLibrary(t)
	copyTreeModules(t, filepath.Join(root, "yang"), "ex-tree@2025-02-01.yang", "ex-tree-sub@2025-02-01.yang")
	extra := filepath.Join(t.TempDir(), "std")
	copyTreeModules(t, extra, "ex-tree-types@2025-01-01.yang")
	want := treeFile(t, "ex-tree.tree")
	for _, name := range []string{"ex-tree", "ex-tree@2025-02-01"} {
		r := run(t, root, "yang", "tree", "--yang-dir", extra, name)
		if r.code != 0 || r.stdout != want {
			t.Fatalf("yang tree %s: %+v\nwant\n%s", name, r, want)
		}
	}
	elsewhere := t.TempDir()
	r := run(t, elsewhere, "yang", "tree", "--library", root, "--yang-dir", extra, "ex-tree")
	if r.code != 0 || r.stdout != want {
		t.Fatalf("yang tree --library: %+v", r)
	}
	// Without the folder that holds an import: exit 2, naming it.
	r = run(t, root, "yang", "tree", "ex-tree")
	if r.code != 2 || !strings.Contains(r.stderr, "ex-tree-types") {
		t.Fatalf("missing import: want exit 2 naming ex-tree-types: %+v", r)
	}
	r = run(t, root, "yang", "tree", "--yang-dir", extra, "no-such-module")
	if r.code != 2 || !strings.Contains(r.stderr, "no-such-module") {
		t.Fatalf("unknown module: %+v", r)
	}
	r = run(t, root, "yang", "tree", "--yang-dir", extra, "ex-tree@1999-01-01")
	if r.code != 2 || !strings.Contains(r.stderr, "ex-tree@1999-01-01") {
		t.Fatalf("unknown revision: %+v", r)
	}
	// A module name with no library and no --yang-dir has nowhere to look.
	r = run(t, elsewhere, "yang", "tree", "ex-tree")
	if r.code != 2 {
		t.Fatalf("name without a library: %+v", r)
	}
}

// A name alone takes the latest revision in any folder, not the first
// folder's; an import's revision-date takes that revision (#870).
func TestYANGTreeRevisionAcrossFolders(t *testing.T) {
	root := newLibrary(t)
	copyTreeModules(t, filepath.Join(root, "yang"), "ex-tree@2025-02-01.yang", "ex-tree-sub@2025-02-01.yang")
	// An older ex-tree-types, without the grouping ex-tree uses, in the
	// library's folder (searched first); the latest in --yang-dir.
	old := strings.Replace(treeFile(t, "ex-tree-types@2025-01-01.yang"), "grouping", "grouping-gone", 1)
	if err := os.WriteFile(filepath.Join(root, "yang", "ex-tree-types@2024-01-01.yang"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(t.TempDir(), "std")
	copyTreeModules(t, extra, "ex-tree-types@2025-01-01.yang")
	if r := run(t, root, "yang", "tree", "--yang-dir", extra, "ex-tree"); r.code != 0 || r.stdout != treeFile(t, "ex-tree.tree") {
		t.Fatalf("yang tree ex-tree (latest ex-tree-types): %+v", r)
	}

	// ex-tree-shapes imports ex-tree-base revision-date 2025-01-01; a later
	// ex-tree-base without the notification it augments must not be used.
	dir := t.TempDir()
	copyTreeModules(t, dir, "ex-tree-shapes@2025-03-01.yang", "ex-tree-shapes-a@2025-03-01.yang",
		"ex-tree-shapes-b@2025-03-01.yang", "ex-tree-shapes-c@2025-03-01.yang", "ex-tree-base@2025-01-01.yang")
	later := strings.Replace(treeFile(t, "ex-tree-base@2025-03-01.yang"), "notification alarm", "notification alarm-gone", 1)
	if err := os.WriteFile(filepath.Join(dir, "ex-tree-base@2025-03-01.yang"), []byte(later), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, dir, "yang", "tree", "ex-tree-shapes@2025-03-01.yang"); r.code != 0 || r.stdout != treeFile(t, "ex-tree-shapes.tree") {
		t.Fatalf("yang tree ex-tree-shapes (import revision-date): %+v", r)
	}
	// The module named on the command line: the latest across folders too.
	if r := run(t, dir, "yang", "tree", "--yang-dir", dir, "ex-tree-base"); r.code != 0 || !strings.Contains(r.stdout, "alarm-gone") {
		t.Fatalf("yang tree ex-tree-base (latest): %+v", r)
	}
}

func TestYANGTreeOfAParserSchema(t *testing.T) {
	root := newLibrary(t)
	schema := filepath.Join(t.TempDir(), "schema.yang")
	if err := os.WriteFile(schema, []byte(`module example-os-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:example:show-interfaces-brief";
  prefix sib;
  container interfaces {
    config false;
    list interface {
      key "name";
      leaf name { type string; }
      leaf ip { type string; }
      leaf status { type string; }
    }
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "yang", "tree", schema)
	want := `module: example-os-show-interfaces-brief
  +--ro interfaces
     +--ro interface* [name]
        +--ro name      string
        +--ro ip?       string
        +--ro status?   string
`
	if r.code != 0 || r.stdout != want {
		t.Fatalf("yang tree schema.yang: %+v\nwant\n%s", r, want)
	}
}

func TestYANGTreePath(t *testing.T) {
	dir := t.TempDir()
	copyTreeModules(t, dir, treeModules...)
	for path, golden := range map[string]string{
		"/system/server":              "ex-tree-path-server.tree",
		"/et:system/et:transport/tcp": "ex-tree-path-case.tree",
		"system/restart/input":        "ex-tree-path-input.tree",
		"/reset":                      "ex-tree-path-rpc.tree",
		"/global":                     "ex-tree-path-augment.tree",
	} {
		r := run(t, dir, "yang", "tree", "--path", path, "ex-tree@2025-02-01.yang")
		if want := treeFile(t, golden); r.code != 0 || r.stdout != want {
			t.Errorf("--path %s: %+v\nwant\n%s", path, r, want)
		}
	}
	r := run(t, dir, "yang", "tree", "--path", "/system/nope", "ex-tree@2025-02-01.yang")
	if r.code != 2 || !strings.Contains(r.stderr, "/system/nope") {
		t.Fatalf("--path naming no node: %+v", r)
	}
}

func TestYANGTreeJSON(t *testing.T) {
	dir := t.TempDir()
	copyTreeModules(t, dir, treeModules...)
	r := run(t, dir, "yang", "tree", "--format", "json", "--path", "/system/server", "ex-tree@2025-02-01.yang")
	if r.code != 0 {
		t.Fatalf("yang tree json: %+v", r)
	}
	var got struct {
		Module string `json:"module"`
		Data   []struct {
			Name     string `json:"name"`
			Binding  string `json:"binding"`
			Children []struct {
				Name     string   `json:"name"`
				Keys     []string `json:"keys"`
				Line     int      `json:"line"`
				Binding  string   `json:"binding"`
				Children []struct {
					Name  string `json:"name"`
					Range string `json:"range"`
					Units string `json:"units"`
				} `json:"children"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if got.Module != "ex-tree" || len(got.Data) != 1 || len(got.Data[0].Children) != 1 {
		t.Fatalf("json = %s", r.stdout)
	}
	server := got.Data[0].Children[0]
	if server.Name != "server" || strings.Join(server.Keys, " ") != "name proto" || server.Line == 0 || server.Binding != "ex-tree:system/server" {
		t.Fatalf("server = %+v", server)
	}
	var weight bool
	for _, c := range server.Children {
		if c.Name == "weight" {
			weight = c.Range != "" && c.Units != ""
		}
	}
	if !weight {
		t.Fatalf("weight lacks its range and units:\n%s", r.stdout)
	}
}

func TestYANGUsage(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"yang"}, {"yang", "frob"}, {"yang", "tree"}, {"yang", "tree", "a", "b"}} {
		if r := run(t, dir, args...); r.code != 2 {
			t.Errorf("%v: %+v", args, r)
		}
	}
	bad := filepath.Join(dir, "bad.yang")
	if err := os.WriteFile(bad, []byte("module bad {"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, dir, "yang", "tree", bad); r.code != 2 || !strings.Contains(r.stderr, "bad") {
		t.Fatalf("unparsable module: %+v", r)
	}
}
