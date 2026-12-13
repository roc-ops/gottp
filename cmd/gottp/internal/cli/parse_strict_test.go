package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// #903: gottp parse --strict exits 1 when a parse that passed has
// warnings, as gottp approve --strict refuses to approve one.

// --strict on a parse with a warning: the output and the warnings are
// printed as without it, then the refusal says why, and the exit is 1.
func TestParseStrictFailsOnWarnings(t *testing.T) {
	root := warnLibrary(t)
	sample := warnSampleFile(t, testSample)
	plain := run(t, root, "parse", tArp, sample)
	r := run(t, root, "parse", "--strict", tArp, sample)
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("--strict with a warning: want exit 1, got %+v", r)
	}
	if r.stdout != plain.stdout {
		t.Errorf("--strict changed the output:\n%s\nwant:\n%s", r.stdout, plain.stdout)
	}
	if !strings.HasPrefix(r.stderr, plain.stderr) {
		t.Errorf("--strict should add to what parse says, not change it:\n%s\nwant first:\n%s", r.stderr, plain.stderr)
	}
	for _, want := range []string{"WARN allowlist", "--strict: " + tArp + " passed on edge-1 with 1 warning (listed above)", "under --strict a parse with warnings fails"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("want %q in stderr:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(plain.stderr, "--strict") {
		t.Errorf("without --strict nothing is said about it:\n%s", plain.stderr)
	}
}

// Several warnings are counted in the plural.
func TestParseStrictCountsSeveralWarnings(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/template.ttp": warn2Vars + goodTmpl})
	r := run(t, root, "parse", "--format", "json", tArp, warnSampleFile(t, testSample))
	n := *decodeCounts(t, r.stdout).WarningCount
	if n < 2 {
		t.Fatalf("want at least 2 warnings, got %d", n)
	}
	r = run(t, root, "parse", "--strict", tArp, warnSampleFile(t, testSample))
	if want := "passed on edge-1 with " + itoa(n) + " warnings (listed above)"; r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "--strict: "+tArp+" "+want) {
		t.Fatalf("want exit 1 and %q: %+v", want, r)
	}
}

// --strict --format json prints the same result, then the refusal points
// at the JSON result's warnings.
func TestParseStrictJSON(t *testing.T) {
	root := warnLibrary(t)
	sample := warnSampleFile(t, testSample)
	plain := run(t, root, "parse", "--format", "json", tArp, sample)
	r := run(t, root, "parse", "--strict", "--format", "json", tArp, sample)
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("--strict --format json with a warning: want exit 1, got %+v", r)
	}
	if r.stdout != plain.stdout {
		t.Errorf("--strict changed the JSON result:\n%s\nwant:\n%s", r.stdout, plain.stdout)
	}
	v := decodeCounts(t, r.stdout)
	if !v.Passed || *v.WarningCount != 1 || !*v.PassedWithWarnings {
		t.Fatalf("result: %+v", v)
	}
	if !strings.Contains(r.stderr, "--strict: "+tArp+" passed on edge-1 with 1 warning (in the JSON result on stdout, under warnings)") || strings.Contains(r.stderr, "listed above") {
		t.Errorf("stderr should point at the JSON result:\n%s", r.stderr)
	}
}

// No warning: --strict changes nothing, text or JSON.
func TestParseStrictWithoutWarnings(t *testing.T) {
	root := testLibrary(t)
	sample := warnSampleFile(t, testSample)
	for _, args := range [][]string{nil, {"--format", "json"}} {
		plain := run(t, root, append(append([]string{"parse"}, args...), tArp, sample)...)
		r := run(t, root, append(append([]string{"parse", "--strict"}, args...), tArp, sample)...)
		if r.code != cli.ExitOK || r != plain {
			t.Fatalf("%v --strict without a warning: %+v\nwant %+v", args, r, plain)
		}
	}
}

// Without --strict a parse with warnings still exits 0 (#887's
// TestParseTextCountsWarnings and TestParseJSONCountsWarnings pin what it
// prints).
func TestParseWithoutStrictUnchanged(t *testing.T) {
	root := warnLibrary(t)
	sample := warnSampleFile(t, testSample)
	for _, args := range [][]string{nil, {"--format", "json"}} {
		if r := run(t, root, append(append([]string{"parse"}, args...), tArp, sample)...); r.code != cli.ExitOK {
			t.Fatalf("%v: want exit 0, got %+v", args, r)
		}
	}
}

// A parse that fails keeps its own failure, with or without --strict:
// --strict adds nothing to it.
func TestParseStrictKeepsFailure(t *testing.T) {
	root := warnLibrary(t)
	sample := warnSampleFile(t, "nothing this template reads\n")
	plain := run(t, root, "parse", tArp, sample)
	if plain.code != cli.ExitCheckFailed {
		t.Fatalf("want the parse to fail: %+v", plain)
	}
	r := run(t, root, "parse", "--strict", tArp, sample)
	if r != plain {
		t.Fatalf("--strict on a failing parse: %+v\nwant %+v", r, plain)
	}
}

// headerTmpl keeps a table header off a row with exclude("Port"), which
// gate 1 lets through without a warning only when an ignored line of some
// sample holds the header (the exclude header exception).
const headerTmpl = "<group void=\"\">\nPort Address State {{ _start_ }}\n</group>\n<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") | exclude(\"Port\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"

// The library's samples lack the header, so approve --strict refuses the
// parser; a parsed sample that holds it hides the warning from the parse,
// but parse --strict still fails, naming the warning gate 1 gives on the
// library's samples alone (#903). Without --strict the parse is as before.
func TestParseStrictSeesLibrarySampleWarnings(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/template.ttp": headerTmpl})
	if r := run(t, root, "approve", "--strict", "--dry-run", tArp); r.code != cli.ExitCheckFailed || !strings.Contains(r.stdout, "WARN allowlist") {
		t.Fatalf("approve --strict should refuse: %+v", r)
	}
	sample := sampleFile(t, "hdr.txt", "Port Address State\n"+testSample)
	plain := run(t, root, "parse", tArp, sample)
	if plain.code != cli.ExitOK || strings.Contains(plain.stderr, "WARN") {
		t.Fatalf("the parsed sample's header should hide the warning from the parse: %+v", plain)
	}
	r := run(t, root, "parse", "--strict", tArp, sample)
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("parse --strict must fail where approve --strict refuses: %+v", r)
	}
	if r.stdout != plain.stdout || !strings.HasPrefix(r.stderr, plain.stderr) {
		t.Errorf("--strict changed what parse prints:\n%+v\nwant first:\n%+v", r, plain)
	}
	for _, want := range []string{"--strict: " + tArp + " has 1 warning on the library's samples", "WARN allowlist (template line 5)", "exclude"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("want %q in stderr:\n%s", want, r.stderr)
		}
	}
	j := run(t, root, "parse", "--strict", "--format", "json", tArp, sample)
	if j.code != cli.ExitCheckFailed || !strings.Contains(j.stderr, "WARN allowlist") {
		t.Fatalf("--strict --format json: %+v", j)
	}
	if v := decodeCounts(t, j.stdout); *v.WarningCount != 0 {
		t.Errorf("the JSON result is the parse's own: %+v", v)
	}
}

// A warning both the parse and the library's samples give is counted once.
func TestParseStrictCountsSharedWarningOnce(t *testing.T) {
	root := warnLibrary(t)
	r := run(t, root, "parse", "--strict", tArp, warnSampleFile(t, testSample))
	if r.code != cli.ExitCheckFailed || strings.Contains(r.stderr, "library's samples") || strings.Count(r.stderr, "WARN ") != 1 {
		t.Fatalf("one warning, listed once, none extra: %+v", r)
	}
}

// A multi-input parser's set: --strict fails on a warning, and without
// one it exits 0.
func TestParseStrictMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	set := []string{miParser, "--name", "lab",
		"--input", "interfaces=" + sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n"),
		"--input", "version=" + sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\nlab-rtr-beta uptime is 1 day\n")}
	if r := run(t, root, append([]string{"parse", "--strict"}, set...)...); r.code != cli.ExitOK || strings.Contains(r.stderr, "--strict") {
		t.Fatalf("no warning: %+v", r)
	}
	tmpl := realFile(t, root, filepath.FromSlash(miParser), "template.ttp")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, append([]byte(warnVars), b...), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, root, append([]string{"parse"}, set...)...); r.code != cli.ExitOK {
		t.Fatalf("without --strict: %+v", r)
	}
	r := run(t, root, append([]string{"parse", "--strict"}, set...)...)
	if r.code != cli.ExitCheckFailed || !strings.Contains(r.stderr, "--strict: "+miParser+" passed on lab with 1 warning (listed above)") {
		t.Fatalf("--strict with a warning: %+v", r)
	}
}
