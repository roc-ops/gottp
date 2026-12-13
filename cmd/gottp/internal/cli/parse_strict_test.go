package cli_test

import (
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
