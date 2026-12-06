package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// gottp schema infer infers a multi-input parser's schema, as for a
// single-command parser: schema.yang with one container holding every
// input's top-level groups, and the template bound with yang=. Then the
// parser passes gottp test once approved, its platform's bundle carries it
// as one submodule, and MCP's infer_schema infers it too.
func TestSchemaInferAndBundleMultiInputCLI(t *testing.T) {
	released(t, "v0.5.0")
	root := multiInputLibrary(t)
	r := run(t, root, "schema", "infer", "--revision", "2026-12-03", miParser)
	if r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	schema, err := os.ReadFile(filepath.Join(root, miParser, "schema.yang"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"container interfaces-with-version {", "list interfaces {", "list ver {"} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("schema.yang has no %q:\n%s", want, schema)
		}
	}
	tmpl, err := os.ReadFile(filepath.Join(root, miParser, "template.ttp"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tmpl), `input="version" yang="example-os-1-2-3-a-interfaces-with-version:interfaces-with-version/ver"`) {
		t.Errorf("template.ttp:\n%s", tmpl)
	}
	if r := run(t, root, "schema", "infer", "--revision", "2026-12-03", miSingle); r.code != 0 {
		t.Fatalf("schema infer %s: %+v", miSingle, r)
	}
	if r := runIn(t, root, "yes\n", "approve", miParser); r.code != 0 {
		t.Fatalf("approve: %+v", r)
	}
	if r := runIn(t, root, "yes\n", "approve", miSingle); r.code != 0 {
		t.Fatalf("approve %s: %+v", miSingle, r)
	}
	if r := run(t, root, "test"); r.code != 0 {
		t.Fatalf("test: %+v", r)
	}

	out := filepath.Join(t.TempDir(), "bundles")
	r = runExport(t, root, "--out", out, "example-os")
	if r.code != 0 {
		t.Fatalf("export bundle: %+v", r)
	}
	for _, f := range []string{
		// Dated with the export date, not the schema's 2026-12-03.
		"example-os/yang/example-os-interfaces-with-version@2026-12-02.yang",
		"example-os/versions/1-2-3-a.json",
		"example-os/templates/" + miParser + ".ttp",
	} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(f))); err != nil {
			t.Errorf("the bundle has no %s: %v", f, err)
		}
	}
	bundle, err := os.ReadFile(filepath.Join(out, "example-os", "bundle.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bundle), "    module: example-os-interfaces-with-version\n    name: interfaces with version\n") || strings.Contains(string(bundle), "multi-input") {
		t.Errorf("bundle.yaml:\n%s", bundle)
	}

	// MCP's infer_schema infers it too (slice 6), from the stored template
	// and from a draft.
	cs := connect(t, cli.MCPConfig{Library: root})
	for _, args := range []map[string]any{{"parser": miParser}, {"parser": miParser, "template": string(tmpl)}} {
		r := call(t, cs, "infer_schema", args)
		if r.isError || r.data["passed"] != true || !strings.Contains(r.text, "container interfaces-with-version") || !strings.Contains(r.text, `input=\"version\"`) {
			t.Errorf("infer_schema %v:\n%s", args, r.text)
		}
	}
}
