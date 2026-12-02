package parser_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

var (
	resultSchemas   = map[string]*jsonschema.Schema{}
	resultSchemasMu sync.Mutex
)

// resultSchema compiles the published result schema, or (for a def name)
// a schema that applies one of its $defs.
func resultSchema(t *testing.T, def string) *jsonschema.Schema {
	t.Helper()
	resultSchemasMu.Lock()
	defer resultSchemasMu.Unlock()
	if s := resultSchemas[def]; s != nil {
		return s
	}
	raw := parser.ResultSchema()
	if def != "" {
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatalf("result schema: %v", err)
		}
		raw, _ = json.Marshal(map[string]any{"$defs": root["$defs"], "$ref": "#/$defs/" + def})
	}
	s, err := jsonschema.Compile(raw)
	if err != nil {
		t.Fatalf("compile result schema (%q): %v", def, err)
	}
	resultSchemas[def] = s
	return s
}

// checkResultJSON validates v's JSON against the published result schema:
// the whole schema for def "" (a check, parse or failure report), else its
// $defs entry def. Every result a test gets from the engine goes through
// it.
func checkResultJSON(t *testing.T, def string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := resultSchema(t, def).Validate(doc); err != nil {
		t.Fatalf("%T JSON doesn't fit the published result schema: %v\n%s", v, err, b)
	}
}

// The schema rejects documents that break it, so passing means something.
func TestResultSchemaRejects(t *testing.T) {
	bad := map[string]string{
		"unknown kind":     `{"kind": "other", "format_version": 1}`,
		"wrong version":    `{"kind": "check", "format_version": 2}`,
		"missing fields":   `{"kind": "check", "format_version": 1}`,
		"unknown rule":     `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "made-up", "message": "x"}]}`,
		"extra field":      `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [], "extra": 1}`,
		"bad pointer":      `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "output-mismatch", "message": "x", "differences": [{"path": "/a~2", "kind": "changed", "expected": 1, "actual": 2}]}]}`,
		"missing w/actual": `{"kind": "failure-report", "format_version": 1, "parser": {"path": ".", "platform": "p", "software_version": "1", "command": "c", "command_stem": "c"}, "template": "", "allowlist_version": 2, "failures": [{"rule": "output-mismatch", "message": "x", "differences": [{"path": "/a", "kind": "missing", "expected": 1, "actual": 2}]}]}`,
	}
	s := resultSchema(t, "")
	for name, doc := range bad {
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.Validate(v); err == nil {
			t.Errorf("%s: the schema accepted %s", name, doc)
		}
	}
}
