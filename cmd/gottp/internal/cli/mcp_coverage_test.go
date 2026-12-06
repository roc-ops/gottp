package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// The coverage tool serves the engine's coverage result, through the
// guard like every reply: per input for a multi-input parser, never
// sample text, and the library's keyed digest.
func TestMCPCoverage(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "coverage", nil)
	if r.isError || r.data["kind"] != "coverage" {
		t.Fatalf("coverage:\n%s", r.text)
	}
	noCaptureText(t, "coverage", r)
	for _, want := range []string{`"input": "interfaces"`, `"input": "version"`, `"template_lines_exercised": 3`, `"library_digest": "hmac-sha256:`} {
		if !strings.Contains(r.text, want) {
			t.Errorf("coverage lacks %s:\n%s", want, r.text)
		}
	}
	r = call(t, cs, "coverage", map[string]any{"paths": []string{"example-os/1-2-3-a/show-version"}})
	if r.isError || strings.Contains(r.text, miParser) {
		t.Errorf("coverage of a selection:\n%s", r.text)
	}
	if r = call(t, cs, "coverage", map[string]any{"paths": []string{"nope"}}); !r.isError {
		t.Errorf("a path that isn't a folder:\n%s", r.text)
	}
}

// A model-made parser no person has approved is reported unapproved only:
// its template isn't run, so nothing built from its samples is returned.
func TestMCPCoverageUnapprovedOnly(t *testing.T) {
	root := multiInputLibrary(t)
	m := filepath.Join(root, filepath.FromSlash(miParser), "manifest.yaml")
	b, err := os.ReadFile(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m, []byte(strings.Replace(string(b), "  generator: human\n", modelProvenance, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "coverage", map[string]any{"paths": []string{miParser}})
	if r.isError || !strings.Contains(r.text, `"unapproved": true`) || !strings.Contains(r.text, `"parsers_unapproved": 1`) || strings.Contains(r.text, `"template_lines": [`) || strings.Contains(r.text, "edge-1") {
		t.Fatalf("coverage of an unapproved parser:\n%s", r.text)
	}
}
