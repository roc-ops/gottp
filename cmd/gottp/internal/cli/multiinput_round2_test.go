package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// gottp test's text output for a failing multi-input parser shows where
// each failure is and how many lines its output diff adds and removes,
// never a failure's message or the diff itself: both can quote a capture's
// values, which the guard can't check by variable yet (#477 slice 4).
func TestTestMultiInputWithholdsValues(t *testing.T) {
	root := multiInputLibrary(t)
	miYANG(t, root)
	intf := filepath.Join(root, miParser, "samples", "edge-1", "interfaces.txt")
	if err := os.WriteFile(intf, []byte("Gi0/0 192.0.2.1 zz-secret-status-9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An allowlist warning (a human-made parser's breach only warns).
	tmpl := filepath.Join(root, miParser, "template.ttp")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, append([]byte("<doc>interfaces and version</doc>\n"), b...), 0o644); err != nil {
		t.Fatal(err)
	}

	r := run(t, root, "test")
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("test: %+v", r)
	}
	for _, leak := range []string{"zz-secret-status-9", "198.51.100.7", "Gi0/1", "lab-rtr-alpha", "invalid value", "not on the template allowlist", "@@", "samples/edge-1.txt"} {
		if strings.Contains(r.stdout+r.stderr, leak) {
			t.Errorf("test prints %q:\n%s", leak, r.stdout+r.stderr)
		}
	}
	for _, want := range []string{
		"FAIL " + miParser + "\n",
		"  FAIL yang-error (set edge-1, input interfaces line 1, template line 2)\n",
		"  FAIL output-mismatch (set edge-1)\n",
		"    " + miParser + "/expected/edge-1.json vs " + miParser + "/samples/edge-1/ (output): +",
		"  WARN allowlist (template line 1)\n",
		"  Note: " + cli.MultiInputFailureNote + "\n",
		// The single-command parser's output is as before.
		"ok   example-os/1-2-3-a/show-version (1 sample)\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("test: want %q in:\n%s", want, r.stdout)
		}
	}
}

// A single-command parser's compare failure still shows its diff, under a
// header naming its sample file.
func TestTestSingleCommandKeepsDiff(t *testing.T) {
	root := multiInputLibrary(t)
	exp := filepath.Join(root, miSingle, "expected", "core-1.json")
	b, err := os.ReadFile(exp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exp, []byte(strings.Replace(string(b), "1.2(3)A", "9.9(9)Z", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "test", miSingle)
	if r.code != cli.ExitCheckFailed || !strings.Contains(r.stdout, "+++ "+miSingle+"/samples/core-1.txt (output)") || !strings.Contains(r.stdout, "9.9(9)Z") || strings.Contains(r.stdout, "Note:") {
		t.Errorf("test: %+v", r)
	}
}

// --expect-empty-input with a sample file, on any parser, says how a set
// is given and how a single sample is marked, without telling a
// multi-input parser to use --expect-empty.
func TestExpectEmptyInputWithAFile(t *testing.T) {
	root := multiInputLibrary(t)
	f := sampleFile(t, "q.txt", "Gi0/0 192.0.2.1 up\n")
	for _, p := range []string{miParser, miSingle} {
		r := run(t, root, "sample", "add", p, f, "--expect-empty-input", "interfaces")
		if r.code != 2 || !strings.Contains(r.stderr, "--expect-empty-input marks a capture") || !strings.Contains(r.stderr, "--name <set> --input <input>=<file>") || strings.Contains(r.stderr, "use --expect-empty for") {
			t.Errorf("%s: %+v", p, r)
		}
	}
}
