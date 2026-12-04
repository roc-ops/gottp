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
