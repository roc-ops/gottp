package parser_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// A check or parse result's warning_count and passed_with_warnings are
// derived from passed and warnings when it is encoded, so they can't
// disagree with them.
func TestResultWarningCounts(t *testing.T) {
	w := []parser.Failure{{Rule: "allowlist", Message: "a"}, {Rule: "allowlist", Message: "b"}}
	cases := []struct {
		name   string
		v      any
		count  float64
		passed bool
	}{
		{"check passed with warnings", parser.CheckResult{Passed: true, Warnings: w}, 2, true},
		{"check failed with warnings", parser.CheckResult{Passed: false, Warnings: w}, 2, false},
		{"check passed, no warning", &parser.CheckResult{Passed: true, Warnings: []parser.Failure{}}, 0, false},
		{"parse passed with warnings", &parser.ParseResult{Passed: true, Warnings: w[:1]}, 1, true},
		{"parse failed, no warning", parser.ParseResult{}, 0, false},
	}
	for _, c := range cases {
		b, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		if m["warning_count"] != c.count || m["passed_with_warnings"] != c.passed {
			t.Errorf("%s: %s", c.name, b)
		}
		if _, ok := m["kind"]; !ok {
			t.Errorf("%s: the result's own fields are gone: %s", c.name, b)
		}
	}
}

// The encoder that writes a result decides HTML escaping, as it did before
// the result had its own MarshalJSON.
func TestResultMarshalKeepsEscaping(t *testing.T) {
	c := parser.CheckResult{Warnings: []parser.Failure{{Rule: "allowlist", Message: "tag <vars> & more"}}}
	b, _ := json.Marshal(c)
	if !bytes.Contains(b, []byte(`\u003cvars\u003e \u0026`)) {
		t.Errorf("json.Marshal escapes: %s", b)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(c); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(buf.Bytes(), []byte(`tag <vars> & more`)) {
		t.Errorf("an encoder without escaping writes it as it is: %s", buf.Bytes())
	}
}
