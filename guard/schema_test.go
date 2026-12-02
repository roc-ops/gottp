package guard_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/jsonschema"
)

const goodGuard = `format_version: 1
accepted:
  - value: 192.0.3.1
    kind: ipv4
    scope: library
    reason: Lab address, published on purpose.
    accepted_by: Test Person
    accepted_at: 2026-12-02T10:00:00Z
  - value: 02:00:00:aa:bb:01
    kind: anonymized
    scope: samples/edge-1.txt
    reason: anonymizer output
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00.5+01:00"
`

// The published JSON Schema accepts exactly what ParseFile accepts, over
// shared good and bad fixtures.
func TestGuardSchemaAgreesWithDecoder(t *testing.T) {
	schema, err := jsonschema.Compile(guard.Schema())
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}
	r := func(old, new string) string {
		if !strings.Contains(goodGuard, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		return strings.Replace(goodGuard, old, new, 1)
	}
	good := map[string]string{
		"good":         goodGuard,
		"empty":        "format_version: 1\naccepted: []\n",
		"parser scope": r("scope: library", "scope: parser"),
		"nested file":  r("scope: library", "scope: evidence/v.txt"),
		"dotted file":  r("scope: library", "scope: samples/.hidden.txt"),
		"every kind":   r("kind: ipv4", "kind: secret"),
	}
	bad := map[string]string{
		"unknown field":       goodGuard + "extra: 1\n",
		"unknown entry field": r("    kind: ipv4\n", "    kind: ipv4\n    note: x\n"),
		"format_version 2":    r("format_version: 1", "format_version: 2"),
		"missing value":       r("  - value: 192.0.3.1\n    kind: ipv4", "  - kind: ipv4"),
		"empty value":         r("value: 192.0.3.1", "value: ''"),
		"bad kind":            r("kind: ipv4", "kind: ip"),
		"none kind":           r("kind: ipv4", "kind: none"),
		"missing scope":       r("    scope: library\n", ""),
		"absolute scope":      r("scope: library", "scope: /etc/x"),
		"dotdot scope":        r("scope: library", "scope: ../x.txt"),
		"dot part":            r("scope: library", "scope: samples/./x.txt"),
		"empty part":          r("scope: library", "scope: samples//x.txt"),
		"backslash":           r("scope: library", `scope: 'samples\x.txt'`),
		"blank reason":        r("reason: Lab address, published on purpose.", "reason: '  '"),
		"missing by":          r("    accepted_by: Test Person\n    accepted_at: 2026-12-02T10:00:00Z\n", "    accepted_at: 2026-12-02T10:00:00Z\n"),
		"bad time":            r("accepted_at: 2026-12-02T10:00:00Z", "accepted_at: yesterday"),
		"date only":           r("accepted_at: 2026-12-02T10:00:00Z", "accepted_at: 2026-12-02"),
		"number value":        r("value: 192.0.3.1", "value: 65001"),
		"list not object":     "- value: x\n",
	}
	for name, doc := range good {
		if _, err := guard.ParseFile([]byte(doc)); err != nil {
			t.Errorf("good %q: decoder rejects: %v", name, err)
		}
		if err := validateYAML(schema, doc); err != nil {
			t.Errorf("good %q: schema rejects: %v", name, err)
		}
	}
	for name, doc := range bad {
		if _, err := guard.ParseFile([]byte(doc)); err == nil {
			t.Errorf("bad %q: decoder accepts", name)
		}
		if err := validateYAML(schema, doc); err == nil {
			t.Errorf("bad %q: schema accepts", name)
		}
	}
	// A repeated (scope, kind, value) is a decoder-only rule (a known gap
	// of the schema).
	dup := goodGuard + "  - value: 192.0.3.1\n    kind: ipv4\n    scope: library\n    reason: again\n    accepted_by: B\n    accepted_at: 2026-12-02T11:00:00Z\n"
	if _, err := guard.ParseFile([]byte(dup)); err == nil {
		t.Error("decoder accepts a repeated entry")
	}
}

func validateYAML(s *jsonschema.Schema, doc string) error {
	v, err := jsonschema.FromYAML([]byte(doc))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// The schema's kind enum is the accept kinds.
func TestGuardSchemaKinds(t *testing.T) {
	for _, k := range guard.AcceptKinds() {
		if !strings.Contains(string(guard.Schema()), `"`+k+`"`) {
			t.Errorf("schema lacks kind %q", k)
		}
	}
}
