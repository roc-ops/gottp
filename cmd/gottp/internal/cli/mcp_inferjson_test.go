package cli_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

func TestMCPInferSchemaJSON(t *testing.T) {
	root := approvedLibrary(t)
	writeTree(t, root, map[string]string{"example-os/platform.yaml": "platform: Example OS\nschema:\n  namespace_base: urn:example:os\n"})
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "infer_schema_json", map[string]any{
		"platform": "Example OS", "command_stem": "show-interface-brief", "revision": "2026-12-06",
		"samples": map[string]any{"many": nxosMany, "one": nxosOne},
	})
	if r.isError {
		t.Fatalf("isError: %s", r.text)
	}
	d := r.data
	if d["kind"] != "infer-schema-json" || d["passed"] != true || d["module"] != "example-os-show-interface-brief" || d["namespace"] != "urn:example:os:example-os:show-interface-brief" {
		t.Fatalf("%v", d)
	}
	schema, _ := d["schema"].(string)
	if !strings.Contains(schema, "list ROW_interface {") || !strings.Contains(schema, "revision 2026-12-06;") || strings.Contains(schema, " key ") {
		t.Errorf("schema:\n%s", schema)
	}
	keys, _ := d["key_candidates"].([]any)
	if len(keys) != 1 {
		t.Errorf("key_candidates %v", d["key_candidates"])
	}

	// A refusal is an answer, not a failed call.
	r = call(t, cs, "infer_schema_json", map[string]any{
		"platform": "Example OS", "command_stem": "c", "samples": map[string]any{"a": `{"load": 0.5}`},
	})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.data["message"].(string), "/load") {
		t.Fatalf("%+v", r)
	}

	// Call failures.
	for _, args := range []map[string]any{
		{"command_stem": "c", "samples": map[string]any{"a": `{}`}},
		{"platform": "p", "command_stem": "c"},
		{"platform": "p", "command_stem": "c", "revision": "06-12-2026", "samples": map[string]any{"a": `{"m": 1}`}},
		{"platform": "p", "command_stem": "c", "samples": map[string]any{"a": strings.Repeat(" ", 1<<20+1)}},
	} {
		if r := call(t, cs, "infer_schema_json", args); !r.isError {
			t.Errorf("%v: not an error: %+v", args, r)
		}
	}
}
