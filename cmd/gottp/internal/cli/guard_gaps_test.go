package cli_test

// #531 and #526 through the gottp command and plain gottp mcp. The host
// names are invented.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// #531: a capture's prompt names its device: plain gottp guard flags it as
// a host name, plain gottp mcp withholds the parser, and a guard.yaml
// acceptance clears both.
func TestPromptDeviceNameBlocksPlainExports(t *testing.T) {
	root := multiInputLibrary(t)
	capture := filepath.Join(root, filepath.FromSlash(miParser), "samples", "edge-1", "version.txt")
	b, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capture, append([]byte("kilo-core-5#show version\n"), b...), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "guard")
	if r.code == 0 || !strings.Contains(r.stdout, "hostname") || strings.Contains(r.stdout+r.stderr, "kilo-core-5") {
		t.Fatalf("gottp guard: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	if got := call(t, cs, "read_parser", map[string]any{"parser": miParser}); !got.isError || !strings.HasPrefix(got.text, mcpserver.GuardBlockMessage) || strings.Contains(got.text, "kilo-core-5") {
		t.Fatalf("read_parser: %+v", got)
	}
	if r := run(t, root, "guard", "accept", miParser+"/samples/edge-1/version.txt", "--value", "kilo-core-5", "--kind", "hostname", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("gottp guard after the acceptance: %+v", r)
	}
	cs = connect(t, cli.MCPConfig{Library: root})
	if got := call(t, cs, "read_parser", map[string]any{"parser": miParser}); got.isError {
		t.Fatalf("read_parser after the acceptance: %+v", got)
	}
}

// #526: a value a sensitive tag marks in a sample, typed into the
// template's literal text, blocks gottp guard and plain gottp mcp even
// where the samples' own findings are accepted for their files, until the
// copy is accepted too.
func TestTemplateCopyOfSampleValueBlocks(t *testing.T) {
	root := multiInputLibrary(t)
	dir := filepath.Join(root, filepath.FromSlash(miParser))
	appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
	for _, f := range []string{"samples/edge-1/version.txt", "expected/edge-1.json"} {
		if r := run(t, root, "guard", "accept", miParser+"/"+f, "--value", "lab-rtr-alpha", "--kind", "hostname", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
			t.Fatalf("accept %s: %+v", f, r)
		}
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("gottp guard with the samples' findings accepted: %+v", r)
	}
	appendFile(t, filepath.Join(dir, "template.ttp"), "<doc>\nCaptured on LAB-RTR-ALPHA.\n</doc>\n")
	r := run(t, root, "guard")
	if r.code == 0 || !strings.Contains(r.stdout, "template.ttp") || strings.Contains(strings.ToLower(r.stdout+r.stderr), "lab-rtr-alpha") {
		t.Fatalf("gottp guard: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	if got := call(t, cs, "read_parser", map[string]any{"parser": miParser}); !got.isError || !strings.HasPrefix(got.text, mcpserver.GuardBlockMessage) || strings.Contains(strings.ToLower(got.text), "lab-rtr-alpha") {
		t.Fatalf("read_parser: %+v", got)
	}
	if r := run(t, root, "guard", "accept", miParser+"/template.ttp", "--value", "lab-rtr-alpha", "--kind", "hostname", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept the template: %+v", r)
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("gottp guard after accepting the copy: %+v", r)
	}
}

// #543 round 1: a prompt's device name in a failing sample leaves in the
// failure report's input: gottp test --format json and --reports block
// (exit 3) and print or write nothing of it, until it is accepted for the
// sample; a multi-input parser's capture (inputs) too.
func TestFailureReportPromptNameBlocks(t *testing.T) {
	const name = "kilo-core-5"
	// --reports prints the text view too, which is local display and not
	// guarded: only its block message is checked.
	blocked := func(label string, r result) {
		t.Helper()
		shown := r.stdout + r.stderr
		if strings.Contains(label, "--reports") {
			shown = r.stderr
		}
		if r.code != 3 || strings.Contains(shown, name) {
			t.Fatalf("%s: want exit 3 without the name: %+v", label, r)
		}
	}
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: name + "#show interfaces brief\nGi0/0 198.51.100.9 up\n"})
	blocked("test --format json", runTest(t, root, "--format", "json"))
	out := filepath.Join(t.TempDir(), "reports.json")
	blocked("test --reports", runTest(t, root, "--reports", out))
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("blocked reports were written")
	}
	if r := run(t, root, "guard", "accept", gSample, "--value", name, "--kind", "hostname", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	if r := runTest(t, root, "--format", "json"); r.code != 1 {
		t.Fatalf("test --format json after the acceptance: %+v", r)
	}
	if r := runTest(t, root, "--reports", out); r.code != 1 {
		t.Fatalf("test --reports after the acceptance: %+v", r)
	}

	root = multiInputLibrary(t)
	writeTree(t, root, map[string]string{miParser + "/samples/edge-1/interfaces.txt": name + "#show interfaces brief\nGi0/0 192.0.2.1 down\nGi0/1 198.51.100.7 down\n"})
	blocked("multi-input test --format json", runTest(t, root, "--format", "json"))
	blocked("multi-input test --reports", runTest(t, root, "--reports", filepath.Join(t.TempDir(), "reports.json")))
}
