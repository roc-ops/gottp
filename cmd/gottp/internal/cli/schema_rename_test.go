package cli_test

import (
	"encoding/json"
	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// renameLibrary copies the root module's shared library into a new
// temporary folder, with software version 1.1 on its own per-version copy
// of 1.0's template and revision (template 3, revision 3, module
// example-os-1-1-show-arp), and returns it.
func renameLibrary(t *testing.T) string {
	t.Helper()
	src := filepath.Join("..", "..", "..", "..", "library", "testdata", "shared-library")
	dst := filepath.Join(t.TempDir(), "lib")
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	cmd := filepath.Join(dst, "example-os", "commands", "show-arp")
	read := func(p string) string {
		data, err := os.ReadFile(filepath.Join(cmd, p))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(p, s string) {
		if err := os.WriteFile(filepath.Join(cmd, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("templates/3.ttp", strings.ReplaceAll(read("templates/1.ttp"), "example-os-1-0-show-arp", "example-os-1-1-show-arp"))
	write("schema/3.yang", strings.ReplaceAll(strings.ReplaceAll(read("schema/1.yang"), "example-os-1-0-show-arp", "example-os-1-1-show-arp"), ":1-0:", ":1-1:"))
	write("templates.yaml", read("templates.yaml")+"  3:\n    provenance:\n      generator: human\n      gottp_version: v0.5.0\n      accepted: \"2026-12-06T10:00:00Z\"\n    schema: 3\n")
	if err := os.WriteFile(filepath.Join(dst, "example-os", "versions", "1-1.yaml"), []byte("commands:\n  show-arp:\n    schema: 3\n    template: 3\nsoftware_version: \"1.1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, dst, "test"); r.code != 0 {
		t.Fatalf("fixture: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	return dst
}

func TestSchemaRenameModulesDryRunWritesNothing(t *testing.T) {
	lib := renameLibrary(t)
	before := treeSnapshot(t, lib)
	r := run(t, lib, "schema", "rename-modules", "--dry-run")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	for _, s := range []string{
		"example-os/commands/show-arp: module example-os-show-arp",
		"revision 3 renamed from example-os-1-1-show-arp",
		"template 3: binding rewritten in a human-made template; review it",
		"binding rewritten in a human-made template; review it: example-os/commands/show-arp/templates/1.ttp, example-os/commands/show-arp/templates/2.ttp",
		"revision 3 merged into revision 1",
		"template 3 merged into template 1",
		"software version 1-1 now uses template 1, revision 1",
		"would write " + filepath.Join(lib, "example-os", "versions", "1-1.yaml"),
		"would remove " + filepath.Join(lib, "example-os", "commands", "show-arp", "templates", "3.ttp"),
		"would remove " + filepath.Join(lib, "example-os", "commands", "show-arp", "schema", "3.yang"),
	} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("dry run lacks %q:\n%s", s, r.stdout)
		}
	}
	if got := treeSnapshot(t, lib); !slices.Equal(got, before) {
		t.Error("the dry run wrote")
	}
}

func TestSchemaRenameModulesWrites(t *testing.T) {
	lib := renameLibrary(t)
	r := run(t, lib, "schema", "rename-modules", "--format", "json")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	var out struct {
		Written bool     `json:"written"`
		Removed []string `json:"removed"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || !out.Written || len(out.Removed) != 2 {
		t.Fatalf("json %v:\n%s", err, r.stdout)
	}
	cmd := filepath.Join(lib, "example-os", "commands", "show-arp")
	for _, p := range []string{"templates/3.ttp", "schema/3.yang"} {
		if _, err := os.Lstat(filepath.Join(cmd, p)); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	if tr := run(t, lib, "test"); tr.code != 0 {
		t.Errorf("gottp test after the rename: exit %d\n%s%s", tr.code, tr.stdout, tr.stderr)
	}
	if again := run(t, lib, "schema", "rename-modules"); again.code != 0 || !strings.Contains(again.stdout, "nothing to rename") {
		t.Errorf("second rename: exit %d\n%s%s", again.code, again.stdout, again.stderr)
	}
}

// A rename whose results differ writes nothing and exits 1: here a guard
// finding on the line of a yang= binding moves with the shorter name.
func TestSchemaRenameModulesWritesNothingOnADifference(t *testing.T) {
	lib := renameLibrary(t)
	p := filepath.Join(lib, "example-os", "commands", "show-arp", "templates", "2.ttp")
	data, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), `show-arp/entries">`, `show-arp/entries"> <!-- 10.66.66.66 -->`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, lib)
	r := run(t, lib, "schema", "rename-modules")
	if r.code != 1 || !strings.Contains(r.stdout, "doesn't give the same results") || !strings.Contains(r.stdout, "Nothing was written.") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := treeSnapshot(t, lib); !slices.Equal(got, before) {
		t.Error("a rename with a difference wrote")
	}
}

func TestSchemaRenameModulesRefusesABrokenLibrary(t *testing.T) {
	lib := renameLibrary(t)
	if err := os.Remove(filepath.Join(lib, "example-os", "commands", "show-arp", "templates", "3.ttp")); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, lib)
	r := run(t, lib, "schema", "rename-modules")
	if r.code != 2 || !strings.Contains(r.stderr, "doesn't load") || !strings.Contains(r.stderr, "Nothing was written") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := treeSnapshot(t, lib); !slices.Equal(got, before) {
		t.Error("a refused rename wrote")
	}
}

// MCP infer_schema names the module <platform>-<command_stem>, with no
// software version (ADR 0004, #666).
func TestMCPInferSchemaNamesTheModuleWithoutAVersion(t *testing.T) {
	root := approvedLibrary(t)
	r := call(t, connect(t, cli.MCPConfig{Library: root}), "infer_schema", map[string]any{"parser": mcpParser})
	if r.isError {
		t.Fatal(r.text)
	}
	for _, s := range []string{"module example-os-show-interfaces-brief {", `urn:gottp:parser:example-os:show-interfaces-brief`, `yang=\"example-os-show-interfaces-brief:`} {
		if !strings.Contains(r.text, s) {
			t.Errorf("infer_schema lacks %s:\n%s", s, r.text)
		}
	}
	if strings.Contains(r.text, "1-2-3-a-show") || strings.Contains(r.text, ":1-2-3-a:") {
		t.Errorf("infer_schema names a software version:\n%s", r.text)
	}
}
