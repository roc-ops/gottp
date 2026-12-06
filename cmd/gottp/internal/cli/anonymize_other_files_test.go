package cli_test

// #544: `gottp anonymize` (in place, --out, and --dry-run reporting it)
// refuses when a value it replaces in the samples still stands, unaccepted,
// in a file of the parser it doesn't rewrite, and writes nothing.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

func TestAnonymizeRefusesCopyInTemplate(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	writeTree(t, root, map[string]string{
		aDir + "/template.ttp": aTmpl + "<doc>\nCaptured on core-rtr1.\n</doc>\n",
		aDir + "/notes.md":     "Lab switch EDGE-SW2.\n",
	})
	out := filepath.Join(t.TempDir(), "copy")
	for _, args := range [][]string{
		{"--in-place"},
		{"--in-place", "--dry-run"},
		{"--out", out},
		{"--out", out, "--dry-run"},
	} {
		r := runNoWrite(t, root, append([]string{"anonymize", "--by", "Test Person"}, args...)...)
		if r.code != 1 || !strings.Contains(r.stderr, "refused, nothing was written") {
			t.Fatalf("%v: %+v", args, r)
		}
		for _, want := range []string{
			"REFUSED example-os/commands/show-interfaces/templates/1.ttp (leftover): the hostname",
			"in the parser's template, which it doesn't rewrite",
			"REFUSED example-os/commands/show-interfaces/notes.md (leftover): the hostname",
			"in the parser's notes, which it doesn't rewrite",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Fatalf("%v: stdout lacks %q:\n%s", args, want, r.stdout)
			}
		}
		for _, v := range realValues {
			if strings.Contains(strings.ToLower(r.stdout+r.stderr), v) {
				t.Fatalf("%v: the output shows %s:\n%s\n%s", args, v, r.stdout, r.stderr)
			}
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatalf("%v: --out was written", args)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg, "originals")); err == nil {
		t.Fatal("a refusal stored originals")
	}
	// --format json: the failures name the files, masked.
	r := runNoWrite(t, root, "anonymize", "--in-place", "--by", "Test Person", "--format", "json")
	var res guard.AnonymizeResult
	if r.code != 1 || json.Unmarshal([]byte(r.stdout), &res) != nil || !res.Refused {
		t.Fatalf("json: %+v", r)
	}
	paths := map[string]bool{}
	for _, f := range res.Failures {
		paths[f.Path] = true
	}
	if !paths["example-os/commands/show-interfaces/templates/1.ttp"] || !paths["example-os/commands/show-interfaces/notes.md"] {
		t.Fatalf("json failures: %+v", res.Failures)
	}

	// Accepted for the template (as the sample holds it) and for the
	// parser (as the notes write it): anonymized, the copies kept.
	acc := func(value, scope string) guard.Acceptance {
		return guard.Acceptance{Value: value, Kind: guard.KindHostname, Scope: scope, Reason: "lab value", AcceptedBy: "Test Person", AcceptedAt: "2026-12-03T10:00:00Z"}
	}
	gf := &guard.GuardFile{FormatVersion: 1, Accepted: []guard.Acceptance{acc("core-rtr1", "template.ttp"), acc("EDGE-SW2", "parser")}}
	data, err := gf.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, map[string]string{aDir + "/guard.yaml": string(data)})
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accepted: %+v", r)
	}
	if !strings.Contains(string([]byte(viewRead(t, root, aDir, "template.ttp"))), "core-rtr1") {
		t.Fatal("the template was rewritten")
	}
	if strings.Contains(string([]byte(viewRead(t, root, aDir, "samples", "edge-1.txt"))), "core-rtr1") {
		t.Fatal("the sample wasn't anonymized")
	}
}
