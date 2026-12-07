package cli_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// The standard model of these tests is the invented, OpenConfig-style
// module set of parser/testdata/standard.
const stdModulesDir = "../../../../parser/testdata/standard"

const stdParserID = "example-os/1-0/show-interfaces"

const stdTemplate = `<group name="interface*" yang="ex-interfaces:interfaces/interface">
Interface {{ name }}
<group name="config">
  config name {{ name }} mtu {{ mtu | to_int }}
</group>
<group name="state">
  state name {{ name }} {{ oper-status }} mtu {{ mtu | to_int }} address {{ address }}
<group name="counters">
  counters in {{ in-octets | to_int }} out {{ out-octets | to_int }}
</group>
</group>
</group>
`

const stdSample = `Interface eth0
  config name eth0 mtu 1500
  state name eth0 UP mtu 1500 address 192.0.2.1
  counters in 1234 out 5678
`

// stdLibrary makes a library with one unbound parser whose template fills
// ex-interfaces, and a module folder outside it with the model's modules.
func stdLibrary(t *testing.T) (root, yangDir string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	dir := stdParserID + "/"
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		dir + "manifest.yaml":      "format_version: 1\nplatform: Example OS\nsoftware_version: \"1.0\"\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: \"1.0\"\n    version_source: asserted\n",
		dir + "template.ttp":       stdTemplate,
		dir + "samples/edge-1.txt": stdSample,
	})
	yangDir = filepath.Join(t.TempDir(), "modules")
	if err := os.MkdirAll(yangDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ex-types@2024-01-10.yang", "ex-interfaces@2024-02-01.yang", "ex-interfaces-dev@2024-03-01.yang"} {
		b, err := os.ReadFile(filepath.Join(stdModulesDir, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(yangDir, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, yangDir
}

func TestSchemaBindAndCheck(t *testing.T) {
	released(t, "v0.3.0")
	root, yangDir := stdLibrary(t)

	r := run(t, root, "schema", "bind", "--yang-dir", yangDir, stdParserID, "ex-interfaces")
	if r.code != 0 {
		t.Fatalf("schema bind: %+v", r)
	}
	if !strings.Contains(r.stdout, "new binding 1") || !strings.Contains(r.stdout, "ex-types@2024-01-10") {
		t.Errorf("want the new binding and its import listed:\n%s", r.stdout)
	}
	cdir := filepath.Join(root, "example-os", "commands", "show-interfaces")
	if b := readFile(t, filepath.Join(cdir, "bindings.yaml")); !strings.Contains(b, "ex-interfaces") {
		t.Errorf("bindings.yaml:\n%s", b)
	}
	if l := readFile(t, filepath.Join(root, "example-os", "versions", "1-0.yaml")); !strings.Contains(l, "binding: 1") {
		t.Errorf("version list:\n%s", l)
	}
	if _, err := os.Stat(filepath.Join(root, "yang")); err == nil {
		t.Error("bind without --store wrote the library's yang/ folder")
	}

	// Without the modules, gate 2 says which one is missing.
	r = run(t, root, "test")
	if r.code != 1 || !strings.Contains(r.stdout+r.stderr, "standard-module-missing") {
		t.Fatalf("want test to fail with standard-module-missing: %+v", r)
	}
	// With them, it approves and passes.
	if r = run(t, root, "approve", "--yes", "--yang-dir", yangDir, stdParserID); r.code != 0 {
		t.Fatalf("approve: %+v", r)
	}
	if r = run(t, root, "test", "--yang-dir", yangDir); r.code != 0 {
		t.Fatalf("test --yang-dir: %+v", r)
	}
	if r = run(t, root, "parse", "--yang-dir", yangDir, stdParserID, filepath.Join(root, "example-os", "commands", "show-interfaces", "samples", "1-0", "edge-1.txt")); r.code != 0 {
		t.Fatalf("parse --yang-dir: %+v", r)
	}

	// The schema inferrer refuses a bound parser, naming the binding.
	for _, format := range []string{"text", "json"} {
		r = run(t, root, "schema", "infer", "--format", format, stdParserID)
		if r.code != 2 || !strings.Contains(r.stderr, "bound to a standard YANG model") || !strings.Contains(r.stderr, "ex-interfaces@2024-02-01") ||
			!strings.Contains(r.stderr, "binding 1 in example-os/commands/show-interfaces/bindings.yaml") || strings.Contains(r.stderr, "command.yaml") {
			t.Errorf("--format %s: want schema infer refused naming the binding: %+v", format, r)
		}
	}

	// --store puts the modules in yang/; then no --yang-dir is needed.
	if r = run(t, root, "schema", "bind", "--store", "--yang-dir", yangDir, stdParserID, "ex-interfaces"); r.code != 0 {
		t.Fatalf("schema bind --store: %+v", r)
	}
	if !strings.Contains(r.stdout, "now uses binding 1") {
		t.Errorf("want the same binding number:\n%s", r.stdout)
	}
	if _, err := os.Stat(filepath.Join(root, "yang", "ex-interfaces@2024-02-01.yang")); err != nil {
		t.Errorf("--store didn't write the module: %v", err)
	}
	if r = run(t, root, "test"); r.code != 0 {
		t.Fatalf("test with the library's own modules: %+v", r)
	}
}

func TestSchemaBindRefuses(t *testing.T) {
	root, yangDir := stdLibrary(t)
	if r := run(t, root, "schema", "bind", stdParserID, "ex-interfaces"); r.code != 2 || !strings.Contains(r.stderr, "--yang-dir is required") {
		t.Errorf("want --yang-dir required: %+v", r)
	}
	if err := os.Remove(filepath.Join(yangDir, "ex-types@2024-01-10.yang")); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, root)
	if r := run(t, root, "schema", "bind", "--yang-dir", yangDir, stdParserID, "ex-interfaces"); r.code != 2 || !strings.Contains(r.stderr, "holds no ex-types@") {
		t.Errorf("want an unpinnable import refused: %+v", r)
	}
	if after := treeSnapshot(t, root); strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Error("a refused bind wrote the library")
	}
}

// TestMCPStandardBinding: the MCP server checks a bound parser against a
// module folder the person who started it supplied, and has no tool that
// binds.
func TestMCPStandardBinding(t *testing.T) {
	root, yangDir := stdLibrary(t)
	if r := run(t, root, "schema", "bind", "--yang-dir", yangDir, stdParserID, "ex-interfaces"); r.code != 0 {
		t.Fatalf("schema bind: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	res := call(t, cs, "check", map[string]any{"parser": stdParserID})
	if res.isError || !strings.Contains(res.text, "standard-module-missing") {
		t.Fatalf("want standard-module-missing without a module folder: %+v", res)
	}
	cs = connect(t, cli.MCPConfig{Library: root, YANGDirs: []fs.FS{os.DirFS(yangDir)}})
	res = call(t, cs, "check", map[string]any{"parser": stdParserID})
	if res.isError || strings.Contains(res.text, "standard-module") {
		t.Fatalf("want the check to find the modules in the supplied folder: %+v", res)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "bind") {
			t.Errorf("the MCP server offers %s: it never writes a binding", tool.Name)
		}
	}
}

// S1: save_parser over a bound parser keeps its binding, and refuses a
// schema for it.
func TestMCPSaveParserBound(t *testing.T) {
	root, yangDir := stdLibrary(t)
	if r := run(t, root, "schema", "bind", "--store", "--yang-dir", yangDir, stdParserID, "ex-interfaces"); r.code != 0 {
		t.Fatalf("schema bind: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	args := map[string]any{"platform": "Example OS", "software_version": "1.0", "command": "show interfaces", "template": stdTemplate + "\n", "schema": "module x { }\n"}
	if r := call(t, cs, "save_parser", args); !r.isError || !strings.Contains(r.text, "bound to a standard YANG model") {
		t.Errorf("want a schema for a bound version refused: %+v", r)
	}
	delete(args, "schema")
	if r := call(t, cs, "save_parser", args); r.isError || r.data["saved"] != true {
		t.Fatalf("a template-only save of a bound parser: %+v", r)
	}
	if l := readFile(t, filepath.Join(root, "example-os", "versions", "1-0.yaml")); !strings.Contains(l, "binding: 1") {
		t.Errorf("the save moved the binding:\n%s", l)
	}
}

// N3: --store runs the sample guard over the modules it writes into yang/
// and reports its findings, as other writers do.
func TestSchemaBindStoreGuard(t *testing.T) {
	root, yangDir := stdLibrary(t)
	p := filepath.Join(yangDir, "ex-types@2024-01-10.yang")
	b := strings.Replace(readFile(t, p), "Initial revision.", "Initial revision. Lab server 10.20.30.40.", 1)
	if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "schema", "bind", "--store", "--yang-dir", yangDir, stdParserID, "ex-interfaces")
	if r.code != 0 {
		t.Fatalf("schema bind --store: %+v", r)
	}
	if !strings.Contains(r.stdout, "yang/ex-types@2024-01-10.yang") || !strings.Contains(r.stdout, "The sample guard finds 1 value") {
		t.Errorf("want the guard's finding in the stored module reported:\n%s", r.stdout)
	}
}

// N4, N6: --yang-dir may be given more than once; sample add starting a
// new software version from a bound one notes its inherited deviation
// modules.
func TestSampleAddBoundNotesDeviations(t *testing.T) {
	root, yangDir := stdLibrary(t)
	if r := run(t, root, "schema", "bind", "--yang-dir", yangDir, stdParserID, "ex-interfaces", "ex-interfaces-dev"); r.code != 0 {
		t.Fatalf("schema bind: %+v", r)
	}
	// The modules split over two folders.
	second := filepath.Join(t.TempDir(), "second")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	dev := "ex-interfaces-dev@2024-03-01.yang"
	if err := os.Rename(filepath.Join(yangDir, dev), filepath.Join(second, dev)); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(t.TempDir(), "edge-2.txt")
	if err := os.WriteFile(sample, []byte(stdSample), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "sample", "add", "--yang-dir", yangDir, "--yang-dir", second, "--version", "2.0", "--asserted", "--name", "edge-2", stdParserID, sample)
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	if !strings.Contains(r.stdout, "note: example-os/2-0/show-interfaces inherits binding 1") || !strings.Contains(r.stdout, "ex-interfaces-dev@2024-03-01") {
		t.Errorf("want a note naming the inherited deviation module:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "FAIL ") {
		t.Errorf("the new version's tests didn't read both module folders:\n%s", r.stdout)
	}
}
