package cli_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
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
	if objs, _ := d["single_object_paths"].([]any); len(objs) != 1 || objs[0] != "/example-os-show-interface-brief:show-interface-brief/TABLE_interface" {
		t.Errorf("single_object_paths %v", d["single_object_paths"])
	}

	// The platform is matched by cleaned name; one the library lacks needs
	// namespace_base.
	for _, plat := range []string{"example-os", "EXAMPLE OS", "example os"} {
		r = call(t, cs, "infer_schema_json", map[string]any{"platform": plat, "command_stem": "c", "samples": map[string]any{"a": `{"m": 1}`}})
		if r.isError || r.data["namespace"] != "urn:example:os:example-os:c" {
			t.Errorf("platform %q: %+v", plat, r)
		}
	}
	r = call(t, cs, "infer_schema_json", map[string]any{"platform": "Other OS", "command_stem": "c", "samples": map[string]any{"a": `{"m": 1}`}})
	if !r.isError || !strings.Contains(r.text, "namespace_base") {
		t.Errorf("unknown platform: %+v", r)
	}
	r = call(t, cs, "infer_schema_json", map[string]any{"platform": "Other OS", "namespace_base": "urn:x", "command_stem": "c", "samples": map[string]any{"a": `{"m": 1}`}})
	if r.isError || r.data["namespace"] != "urn:x:other-os:c" {
		t.Errorf("namespace_base: %+v", r)
	}

	// The node bound: distinct keys past it are refused, quickly.
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < mcpserver.MaxJSONInferNodes+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"k%d": 1`, i)
	}
	b.WriteString("}")
	r = call(t, cs, "infer_schema_json", map[string]any{"platform": "Example OS", "command_stem": "c", "samples": map[string]any{"a": b.String()}})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.data["message"].(string), "schema nodes") || len(r.text) > 4096 {
		t.Errorf("node bound: isError %v, %d bytes", r.isError, len(r.text))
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
