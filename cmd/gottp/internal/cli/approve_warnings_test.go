package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// #887: gottp parse and gottp approve report the warning counts gottp
// test reports (#868), and gottp approve --strict approves nothing for a
// parser with warnings.

// warnSampleFile writes text to a sample file outside the library.
func warnSampleFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "edge-1.txt")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// countsJSON is the part of a parse or approve result the counts live in.
type countsJSON struct {
	Kind               string `json:"kind"`
	Passed             bool   `json:"passed"`
	Warnings           []any  `json:"warnings"`
	WarningCount       *int   `json:"warning_count"`
	PassedWithWarnings *bool  `json:"passed_with_warnings"`
	Refused            *bool  `json:"refused"`
}

func decodeCounts(t *testing.T, stdout string) countsJSON {
	t.Helper()
	var v countsJSON
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("not a result: %v\n%s", err, stdout)
	}
	if v.WarningCount == nil || v.PassedWithWarnings == nil {
		t.Fatalf("%s result without warning_count or passed_with_warnings:\n%s", v.Kind, stdout)
	}
	fitsResultSchema(t, stdout)
	return v
}

// fitsResultSchema fails unless stdout is a result the published result
// schema accepts.
func fitsResultSchema(t *testing.T, stdout string) {
	t.Helper()
	var raw any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(raw); err != nil {
		t.Errorf("doesn't fit the result schema: %v\n%s", err, stdout)
	}
}

// templateCountsJSON is the part of an approve-template result the counts
// live in.
type templateCountsJSON struct {
	Passed             bool  `json:"passed"`
	ParserWarnings     *int  `json:"parser_warnings"`
	PassedWithWarnings *bool `json:"passed_with_warnings"`
	Refused            *bool `json:"refused"`
	Parsers            []struct {
		WarningCount int `json:"warning_count"`
	} `json:"parsers"`
}

func decodeTemplateCounts(t *testing.T, stdout string) templateCountsJSON {
	t.Helper()
	var v templateCountsJSON
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("not a result: %v\n%s", err, stdout)
	}
	if v.ParserWarnings == nil || v.PassedWithWarnings == nil {
		t.Fatalf("approve-template result without parser_warnings or passed_with_warnings:\n%s", stdout)
	}
	fitsResultSchema(t, stdout)
	return v
}

// gottp parse says on stderr that the parse passed with warnings, and how
// many; the exit code is unchanged. Without a warning nothing is added.
func TestParseTextCountsWarnings(t *testing.T) {
	root := warnLibrary(t)
	r := run(t, root, "parse", tArp, warnSampleFile(t, testSample))
	if r.code != cli.ExitOK {
		t.Fatalf("warnings must not change the exit code: %+v", r)
	}
	for _, want := range []string{"WARN allowlist", "gottp parse: " + tArp + " passed on edge-1 with 1 warning (listed above)"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("want %q in stderr:\n%s", want, r.stderr)
		}
	}

	clean := run(t, testLibrary(t), "parse", tArp, warnSampleFile(t, testSample))
	if clean.code != cli.ExitOK || clean.stderr != "" {
		t.Fatalf("no warning, nothing on stderr: %+v", clean)
	}
}

// gottp parse --format json carries warning_count and passed_with_warnings.
func TestParseJSONCountsWarnings(t *testing.T) {
	root := warnLibrary(t)
	r := run(t, root, "parse", "--format", "json", tArp, warnSampleFile(t, testSample))
	v := decodeCounts(t, r.stdout)
	if r.code != cli.ExitOK || !v.Passed || *v.WarningCount != 1 || len(v.Warnings) != 1 || !*v.PassedWithWarnings {
		t.Fatalf("parse with a warning: %+v\n%+v", r, v)
	}
	r = run(t, testLibrary(t), "parse", "--format", "json", tArp, warnSampleFile(t, testSample))
	if v := decodeCounts(t, r.stdout); r.code != cli.ExitOK || *v.WarningCount != 0 || *v.PassedWithWarnings {
		t.Fatalf("parse without a warning: %+v", v)
	}
}

// warnUnapproved is warnLibrary with show-arp's sample unapproved: approve
// has something to write.
func warnUnapproved(t *testing.T) string {
	t.Helper()
	root := warnLibrary(t)
	if err := os.Remove(realFile(t, root, tArp, "expected", "edge-1.json")); err != nil {
		t.Fatal(err)
	}
	return root
}

// gottp approve lists the warnings of a parser whose gates passed and says
// how many; it still approves, with exit 0.
func TestApproveTextCountsWarnings(t *testing.T) {
	released(t, "v0.5.0")
	root := warnUnapproved(t)
	r := runIn(t, root, "", "approve", "--yes", tArp)
	if r.code != cli.ExitOK {
		t.Fatalf("warnings must not change approve's exit code: %+v", r)
	}
	for _, want := range []string{"WARN allowlist", tArp + " passed its gates with 1 warning"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("want %q in:\n%s", want, r.stdout)
		}
	}
	if got := viewRead(t, root, tArp, "expected", "edge-1.json"); got != pythonApproved {
		t.Errorf("without --strict a parser with warnings is approved as before:\n%s", got)
	}

	clean := unapprovedLibrary(t)
	r = runIn(t, clean, "", "approve", "--yes", tArp)
	if r.code != cli.ExitOK || strings.Contains(r.stdout+r.stderr, "warning") || strings.Contains(r.stdout, "WARN") {
		t.Fatalf("no warning, no count: %+v", r)
	}
}

// gottp approve --format json carries warning_count and
// passed_with_warnings.
func TestApproveJSONCountsWarnings(t *testing.T) {
	released(t, "v0.5.0")
	r := runIn(t, warnUnapproved(t), "", "approve", "--dry-run", "--format", "json", tArp)
	v := decodeCounts(t, r.stdout)
	if r.code != cli.ExitOK || v.Kind != "approve" || !v.Passed || *v.WarningCount != 1 || !*v.PassedWithWarnings {
		t.Fatalf("approve with a warning: %+v\n%+v", r, v)
	}
	// Without --strict nothing is refused, and the result says nothing
	// about refusing.
	if strings.Contains(r.stdout, `"refused"`) {
		t.Errorf("approve without --strict names refused:\n%s", r.stdout)
	}
	r = runIn(t, unapprovedLibrary(t), "", "approve", "--dry-run", "--format", "json", tArp)
	if v := decodeCounts(t, r.stdout); r.code != cli.ExitOK || *v.WarningCount != 0 || *v.PassedWithWarnings {
		t.Fatalf("approve without a warning: %+v", v)
	}
	// A failing approval with warnings didn't pass with them.
	root := warnUnapproved(t)
	writeTree(t, root, map[string]string{tArp + "/samples/edge-1.txt": testSample + "Total: 2\n"})
	r = runIn(t, root, "", "approve", "--dry-run", "--format", "json", tArp)
	if v := decodeCounts(t, r.stdout); r.code != cli.ExitCheckFailed || v.Passed || *v.WarningCount != 1 || *v.PassedWithWarnings {
		t.Fatalf("failing approve: %+v\n%+v", r, v)
	}
}

// gottp approve --strict approves nothing for a parser with warnings, says
// why, and exits 1, in every mode; nothing is written.
func TestApproveStrictRefusesWarnings(t *testing.T) {
	released(t, "v0.5.0")
	for _, args := range [][]string{
		{"--yes"},
		{"--dry-run"},
		{"--yes", "--format", "json"},
		{"--dry-run", "--format", "json"},
		{},
	} {
		root := warnUnapproved(t)
		before := treeSnapshot(t, root)
		r := runIn(t, root, "yes\n", append(append([]string{"approve", "--strict"}, args...), tArp)...)
		if r.code != cli.ExitCheckFailed {
			t.Errorf("%v: want exit 1, got %+v", args, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Errorf("%v: --strict wrote over a parser with warnings", args)
		}
		for _, want := range []string{"--strict", "1 warning", "nothing was approved"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("%v: want %q in stderr:\n%s", args, want, r.stderr)
			}
		}
		if strings.Contains(r.stderr, "Type yes") {
			t.Errorf("%v: --strict refuses before it asks:\n%s", args, r.stderr)
		}
		asJSON := len(args) > 1 && args[1] == "--format"
		if asJSON {
			if !strings.Contains(r.stderr, "in the JSON result on stdout, under warnings") {
				t.Errorf("%v: stderr should point at the JSON result:\n%s", args, r.stderr)
			}
			// The JSON says itself that nothing was approved: a script
			// reading only stdout must not take it for an approval.
			if v := decodeCounts(t, r.stdout); v.Refused == nil || !*v.Refused {
				t.Errorf("%v: the JSON result doesn't say it was refused:\n%s", args, r.stdout)
			}
		} else if !strings.Contains(r.stderr, "listed above") || !strings.Contains(r.stdout, "WARN allowlist") {
			t.Errorf("%v: the warnings are listed: %+v", args, r)
		}
	}

	// Already current: --strict still refuses a parser with warnings.
	root := warnLibrary(t)
	if r := runIn(t, root, "", "approve", "--yes", tArp); r.code != cli.ExitOK {
		t.Fatalf("approve: %+v", r)
	}
	if r := runIn(t, root, "", "approve", "--yes", "--strict", tArp); r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "--strict") {
		t.Errorf("already current with warnings: %+v", r)
	}
}

// Without a warning, --strict approves as approve does.
func TestApproveStrictWithoutWarnings(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	j := runIn(t, root, "", "approve", "--dry-run", "--strict", "--format", "json", tArp)
	if v := decodeCounts(t, j.stdout); j.code != cli.ExitOK || v.Refused != nil {
		t.Fatalf("--strict --format json without a warning: %+v\n%+v", j, v)
	}
	r := runIn(t, root, "", "approve", "--yes", "--strict", tArp)
	if r.code != cli.ExitOK || strings.Contains(r.stderr, "--strict") {
		t.Fatalf("--strict without a warning: %+v", r)
	}
	if got := viewRead(t, root, tArp, "expected", "edge-1.json"); got != pythonApproved {
		t.Errorf("approved output:\n%s", got)
	}
}

// --strict on approval that fails its gates keeps that failure's message.
func TestApproveStrictKeepsGateFailure(t *testing.T) {
	released(t, "v0.5.0")
	root := warnUnapproved(t)
	writeTree(t, root, map[string]string{tArp + "/samples/edge-1.txt": testSample + "Total: 2\n"})
	r := runIn(t, root, "", "approve", "--yes", "--strict", tArp)
	if r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "fails its gates") {
		t.Fatalf("failing gates under --strict: %+v", r)
	}
}

// Approving a template with --strict approves nothing when a software
// version that uses it has warnings; without --strict it approves, and
// says how many.
func TestApproveTemplateStrict(t *testing.T) {
	released(t, "v0.6.0")
	const ref = "example-os/commands/show-arp/templates/1"
	tmpl := "example-os/commands/show-arp/templates/1.ttp"

	root := sharedCopy(t)
	writeTree(t, root, map[string]string{tmpl: warnVars + readFile(t, filepath.Join(root, tmpl))})
	before := treeSnapshot(t, root)
	for _, args := range [][]string{{"--yes"}, {"--yes", "--format", "json"}, {"--dry-run"}} {
		r := runIn(t, root, "", append(append([]string{"approve", "--strict"}, args...), ref)...)
		if r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "--strict") || !strings.Contains(r.stderr, "nothing was approved") {
			t.Errorf("%v: --strict over a template with warnings: %+v", args, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Fatalf("%v: --strict wrote", args)
		}
		if len(args) > 1 && args[1] == "--format" {
			if v := decodeTemplateCounts(t, r.stdout); v.Refused == nil || !*v.Refused {
				t.Errorf("%v: the JSON result doesn't say it was refused:\n%s", args, r.stdout)
			}
		}
	}
	j := runIn(t, root, "", "approve", "--dry-run", "--format", "json", ref)
	v := decodeTemplateCounts(t, j.stdout)
	sum := 0
	for _, p := range v.Parsers {
		sum += p.WarningCount
	}
	if j.code != cli.ExitOK || !v.Passed || len(v.Parsers) != 2 || sum != 2 || *v.ParserWarnings != sum || !*v.PassedWithWarnings {
		t.Fatalf("approve-template counts: %+v\n%+v", j, v)
	}
	if strings.Contains(j.stdout, `"refused"`) {
		t.Errorf("approve-template without --strict names refused:\n%s", j.stdout)
	}
	r := runIn(t, root, "", "approve", "--yes", ref)
	if r.code != cli.ExitOK || !strings.Contains(r.stdout, "WARN allowlist") || !strings.Contains(r.stdout, "passed its gates with 1 warning") {
		t.Fatalf("without --strict: %+v", r)
	}

	clean := sharedCopy(t)
	j = runIn(t, clean, "", "approve", "--dry-run", "--format", "json", ref)
	if v := decodeTemplateCounts(t, j.stdout); j.code != cli.ExitOK || *v.ParserWarnings != 0 || *v.PassedWithWarnings {
		t.Fatalf("approve-template without a warning: %+v", v)
	}
	if r := runIn(t, clean, "", "approve", "--yes", "--strict", ref); r.code != cli.ExitOK || strings.Contains(r.stdout+r.stderr, "warning") {
		t.Fatalf("--strict without a warning: %+v", r)
	}
}

// With a new output to approve as well, --strict --yes refuses in one
// step for the real reason (the warnings, exit 1), not for --yes.
func TestApproveTemplateStrictNewOutput(t *testing.T) {
	released(t, "v0.6.0")
	const ref = "example-os/commands/show-arp/templates/1"
	tmpl := "example-os/commands/show-arp/templates/1.ttp"
	root := sharedCopy(t)
	writeTree(t, root, map[string]string{tmpl: warnVars + readFile(t, filepath.Join(root, tmpl))})
	if err := os.Remove(filepath.Join(root, "example-os/commands/show-arp/expected/1-1/lab-1.json")); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, root)
	for _, args := range [][]string{{"--yes"}, {"--yes", "--format", "json"}} {
		r := runIn(t, root, "", append(append([]string{"approve", "--strict"}, args...), ref)...)
		if r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "--strict") || strings.Contains(r.stderr, "without --yes") {
			t.Errorf("%v: --strict with a new output: %+v", args, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Fatalf("%v: --strict wrote", args)
		}
	}
	// Without --strict the new output still needs a person.
	if r := runIn(t, root, "", "approve", "--yes", ref); r.code != 2 || !strings.Contains(r.stderr, "new outputs") {
		t.Errorf("--yes with a new output, no --strict: %+v", r)
	}
}
