package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

const markManifest = `format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces
command_stem: show-interfaces
provenance:
  generator: human # made by hand
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: asserted
    expect_empty: true
  edge-2:
    software_version: 1.2(3)A
    version_source: asserted
`

func TestMarkAnonymized(t *testing.T) {
	out, err := parser.MarkAnonymized([]byte(markManifest), []string{"edge-1"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(markManifest, "    version_source: asserted\n    expect_empty: true\n",
		"    version_source: asserted\n    anonymized: true\n    anonymizer_rules_version: 1\n    expect_empty: true\n", 1)
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	m, err := parser.ParseManifest(out)
	if err != nil || !m.Samples["edge-1"].Anonymized || m.Samples["edge-2"].Anonymized {
		t.Fatalf("%v %+v", err, m)
	}
	// Never twice, never an unknown sample, never nothing.
	if _, err := parser.MarkAnonymized(out, []string{"edge-1"}, 1); err == nil || !strings.Contains(err.Error(), "already anonymized") {
		t.Fatalf("marked twice: %v", err)
	}
	if _, err := parser.MarkAnonymized([]byte(markManifest), []string{"edge-9"}, 1); err == nil {
		t.Fatal("unknown sample marked")
	}
	if _, err := parser.MarkAnonymized([]byte(markManifest), nil, 1); err == nil {
		t.Fatal("nothing marked")
	}
	if _, err := parser.MarkAnonymized([]byte(markManifest), []string{"edge-2"}, 0); err == nil {
		t.Fatal("rules version 0")
	}
}
