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

// MCP withholds a multi-input parser until it takes and returns sets of
// captures (#477 slice 6), whatever the guard says: the fixture's sets pass
// the guard, and still every call that would carry them gets the fixed
// reply, and a draft or a sample name on it is refused up front. The rest
// of the library is served.
func TestMCPWithholdsMultiInputParser(t *testing.T) {
	root := multiInputLibrary(t)
	if res, err := guard.Scan(os.DirFS(root), nil); err != nil || !res.Passed {
		t.Fatalf("the fixture doesn't pass the guard, so this test proves nothing: %v %+v", err, res)
	}
	cs := connect(t, cli.MCPConfig{Library: root})
	text := "Gi0/0 192.0.2.1 up\n"
	for _, c := range []struct {
		name  string
		args  map[string]any
		start string
	}{
		{"read_parser", map[string]any{"parser": miParser}, mcpserver.MultiInputMessage},
		{"read_parser", map[string]any{"parser": miParser + "/samples/edge-1"}, mcpserver.MultiInputMessage},
		{"read_parser", map[string]any{"parser": miParser + "/samples/nope"}, mcpserver.MultiInputMessage},
		{"check", map[string]any{"parser": miParser}, mcpserver.MultiInputMessage},
		{"infer_schema", map[string]any{"parser": miParser}, mcpserver.MultiInputMessage},
		{"parse", map[string]any{"parser": miParser, "text": text}, mcpserver.MultiInputMessage},
		{"parse", map[string]any{"parser": miParser, "sample": "edge-1"}, mcpserver.WithheldMessage},
		{"parse", map[string]any{"parser": miParser, "sample": "nope"}, mcpserver.WithheldMessage},
		{"check", map[string]any{"parser": miParser, "template": "<group name=\"ver\">\nExample OS Software, Version {{ version }}\n</group>\n"}, mcpserver.WithheldMessage},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError {
			t.Errorf("%s %v: not withheld:\n%s", c.name, c.args, r.text)
			continue
		}
		if !strings.HasPrefix(r.text, c.start) || !strings.HasSuffix(r.text, "(parser "+miParser+")") {
			t.Errorf("%s %v: not the fixed reply:\n%s", c.name, c.args, r.text)
		}
		if r.data != nil {
			t.Errorf("%s %v: a withheld reply carries structured content", c.name, c.args)
		}
		noCaptureText(t, c.name, r)
	}

	// The list and a test run carry no sample: they're served.
	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"name": "interfaces with version"`) || !strings.Contains(r.text, `"path": "`+miParser+`"`) || r.data["passed"] != false {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	noCaptureText(t, "list_parsers", r)
	// edge-1 passes and edge-2 is unapproved, so no failure report
	// carries a capture.
	r = call(t, cs, "run_tests", nil)
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, `"samples_unapproved": 1`) {
		t.Fatalf("run_tests:\n%s", r.text)
	}
	noCaptureText(t, "run_tests", r)

	// The single-command parser beside it is served as usual.
	if r := call(t, cs, "read_parser", map[string]any{"parser": miSingle}); r.isError || !strings.Contains(r.text, "Example OS Software, Version 1.2(3)A") {
		t.Fatalf("read_parser on the single-command parser:\n%s", r.text)
	}
}

// A multi-input parser's failure report carries its sample set, which MCP
// doesn't return yet: a test run whose reports hold one gets the fixed
// reply, though the guard now checks the set by variable and passes it (as
// gottp test --format json shows). A run of the rest is served.
func TestMCPWithholdsMultiInputFailureReports(t *testing.T) {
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
	if !r.isError || r.text != mcpserver.MultiInputReportsMessage+" (parser "+miParser+")" || r.data != nil {
		t.Fatalf("run_tests: not withheld:\n%s", r.text)
	}
	if r := call(t, cs, "run_tests", map[string]any{"paths": []string{miSingle}}); r.isError {
		t.Fatalf("run_tests of the single-command parser:\n%s", r.text)
	}
	// The CLI's --format json output goes through the guard, which
	// passes the set (its host name is under a neutral variable name).
	res := run(t, root, "test", "--format", "json")
	if res.code != 1 || !strings.Contains(res.stdout, `"inputs": {`) || !strings.Contains(res.stdout, "lab-rtr-alpha") {
		t.Fatalf("test --format json: %+v", res)
	}
}

// An --anonymize server anonymizes a multi-input parser's sets with the
// rest (it isn't left out), and still withholds the parser itself. A set
// one capture of which can't be anonymized (a glued copy of a value: a
// leftover) is withheld whole.
func TestMCPAnonymizeMultiInputParser(t *testing.T) {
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
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.Contains(r.text, mcpserver.MultiInputMessage) || strings.Contains(r.text, mcpserver.LeftOutMessage) {
			t.Errorf("%s: not the multi-input reply:\n%s", c.name, r.text)
		}
		noCaptureText(t, c.name, r)
	}
	r := call(t, cs, "list_parsers", nil)
	if r.isError || strings.Contains(r.text, `"left_out"`) || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, miParser) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	if r := call(t, cs, "read_parser", map[string]any{"parser": miSingle}); r.isError {
		t.Fatalf("read_parser on the single-command parser:\n%s", r.text)
	}
	if strings.Contains(mcpserver.LeftOutMessage, "multi-input") {
		t.Errorf("LeftOutMessage still gives multi-input as a reason: %s", mcpserver.LeftOutMessage)
	}

	// A host name, tagged sensitive, glued to a letter in the other
	// capture of the set: that capture can't be anonymized, so the set
	// (both captures, its approved output) is withheld.
	dir := filepath.Join(root, filepath.FromSlash(miParser))
	appendFile(t, filepath.Join(dir, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
	replaceIn(t, filepath.Join(dir, "samples", "edge-1", "interfaces.txt"), "Gi0/1 198.51.100.7 down", "Gi0/1 198.51.100.7 lab-rtr-alphax")
	replaceIn(t, filepath.Join(dir, "expected", "edge-1.json"), `"status": "down"`, `"status": "lab-rtr-alphax"`)
	cs = connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	r = call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"withheld": [`) || !strings.Contains(r.text, `"`+miParser+`/samples/edge-1"`) || strings.Contains(r.text, `"left_out"`) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	noCaptureText(t, "list_parsers", r)
}

func appendFile(t *testing.T, name, text string) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(b, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func replaceIn(t *testing.T, name, old, new string) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s doesn't hold %q", name, old)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}
