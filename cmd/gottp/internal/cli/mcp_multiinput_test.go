package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
)

const (
	miParser = "example-os/1-2-3-a/interfaces-with-version"
	miSingle = "example-os/1-2-3-a/show-version"
)

// miCaptureText are texts only the multi-input parser's captures and
// approved output hold: no reply may carry them.
var miCaptureText = []string{"lab-rtr-alpha", "198.51.100.7", "Gi0/1"}

// multiInputLibrary copies the multi-input fixture library to a temporary
// folder.
func multiInputLibrary(t *testing.T) string {
	t.Helper()
	src := filepath.FromSlash("../../../../testdata/multi-input-library")
	root := filepath.Join(t.TempDir(), "lib")
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(src), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(p)))
		files[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, files)
	return root
}

func noCaptureText(t *testing.T, what string, r toolResult) {
	t.Helper()
	for _, v := range miCaptureText {
		if strings.Contains(r.text, v) {
			t.Errorf("%s: the reply holds %q from a multi-input capture:\n%s", what, v, r.text)
		}
	}
}

// MCP withholds a multi-input parser: the guard can't check its sample
// sets by variable yet, so every reply that would carry them is blocked,
// and a draft or a sample name on it is refused up front. The rest of the
// library is served.
func TestMCPWithholdsMultiInputParser(t *testing.T) {
	root := multiInputLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	for _, c := range []struct {
		name  string
		args  map[string]any
		start string
	}{
		{"read_parser", map[string]any{"parser": miParser}, mcpserver.GuardBlockMessage},
		{"read_parser", map[string]any{"parser": miParser + "/samples/edge-1"}, mcpserver.GuardBlockMessage},
		{"check", map[string]any{"parser": miParser}, mcpserver.GuardBlockMessage},
		{"infer_schema", map[string]any{"parser": miParser}, ""},
		{"parse", map[string]any{"parser": miParser, "sample": "edge-1"}, mcpserver.WithheldMessage},
		{"parse", map[string]any{"parser": miParser, "sample": "nope"}, mcpserver.WithheldMessage},
		{"check", map[string]any{"parser": miParser, "template": "<group name=\"ver\">\nExample OS Software, Version {{ version }}\n</group>\n"}, mcpserver.WithheldMessage},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError {
			t.Errorf("%s %v: not withheld:\n%s", c.name, c.args, r.text)
			continue
		}
		if c.start != "" && !strings.HasPrefix(r.text, c.start) {
			t.Errorf("%s %v: not the fixed reply:\n%s", c.name, c.args, r.text)
		}
		if r.data != nil {
			t.Errorf("%s %v: a withheld reply carries structured content", c.name, c.args)
		}
		noCaptureText(t, c.name, r)
	}

	// The list and a test run carry no sample: they're served, with the
	// multi-input parser failing.
	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"name": "interfaces with version"`) || !strings.Contains(r.text, `"path": "`+miParser+`"`) || r.data["passed"] != false {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	noCaptureText(t, "list_parsers", r)
	// The multi-input parser is checked: edge-1 passes and edge-2 is
	// unapproved, so no failure report carries a capture.
	r = call(t, cs, "run_tests", nil)
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"samples_unapproved": 1`) || strings.Contains(r.text, "multi-input-unsupported") {
		t.Fatalf("run_tests:\n%s", r.text)
	}
	noCaptureText(t, "run_tests", r)

	// The single-command parser beside it is served as usual.
	if r := call(t, cs, "read_parser", map[string]any{"parser": miSingle}); r.isError || !strings.Contains(r.text, "Example OS Software, Version 1.2(3)A") {
		t.Fatalf("read_parser on the single-command parser:\n%s", r.text)
	}
}

// A multi-input parser's failure report carries its sample set, which the
// guard can't check by variable yet: a test run whose reports hold one is
// blocked, and no capture text leaves.
func TestMCPBlocksMultiInputFailureReports(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := filepath.Join(root, filepath.FromSlash(miParser), "template.ttp")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	// A routing failure fails every sample, with a report on each.
	if err := os.WriteFile(tmpl, []byte(strings.Replace(string(b), ` input="version"`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "run_tests", nil)
	// The fixture's dev variable has a neutral name, so only the
	// multi-input block keeps lab-rtr-alpha out of the reply. An MCP block
	// names only the files involved; the CLI below gives the reason.
	if !r.isError || !strings.HasPrefix(r.text, mcpserver.GuardBlockMessage) || r.data != nil {
		t.Fatalf("run_tests: not blocked:\n%s", r.text)
	}
	noCaptureText(t, "run_tests", r)
	// The CLI's --format json output is blocked the same way.
	res := run(t, root, "test", "--format", "json")
	if res.code != 3 || !strings.Contains(res.stdout+res.stderr, guard.MultiInputReportMessage) {
		t.Fatalf("test --format json: %+v", res)
	}
	for _, v := range miCaptureText {
		if strings.Contains(res.stdout, v) {
			t.Errorf("test --format json prints %q:\n%s", v, res.stdout)
		}
	}
}

// An --anonymize server leaves a multi-input parser out of its copy.
func TestMCPAnonymizeLeavesOutMultiInputParser(t *testing.T) {
	isolateConfig(t)
	root := multiInputLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"read_parser", map[string]any{"parser": miParser}},
		{"check", map[string]any{"parser": miParser}},
		{"parse", map[string]any{"parser": miParser, "sample": "edge-1"}},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.Contains(r.text, mcpserver.LeftOutMessage+" "+miParser+".") {
			t.Errorf("%s: not left out:\n%s", c.name, r.text)
		}
		noCaptureText(t, c.name, r)
	}
	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"left_out": [`) || !strings.Contains(r.text, miParser) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	if r := call(t, cs, "read_parser", map[string]any{"parser": miSingle}); r.isError {
		t.Fatalf("read_parser on the single-command parser:\n%s", r.text)
	}
}
