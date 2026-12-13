package cli_test

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// zipText returns the text of every file of the zip at name, by path.
func zipText(t *testing.T, name string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

// A zip export carries a multi-input parser's sets through the guard as it
// carries single samples: the fixture exports; a private address in one
// capture blocks the zip (exit 3, nothing written); --anonymize exports a
// copy with the address replaced in the capture and its approved output,
// the set marked anonymized.
func TestZipExportMultiInput(t *testing.T) {
	isolateConfig(t)
	root := multiInputLibrary(t)
	out := filepath.Join(t.TempDir(), "lib.zip")
	if r := run(t, root, "zip", "export", "--out", out); r.code != 0 {
		t.Fatalf("zip export: %+v", r)
	}
	if files := zipText(t, out); files[miCmd+"/samples/1-2-3-a/edge-1/version.txt"] == "" {
		t.Fatalf("the zip lacks the set's capture: %v", files)
	}

	replaceIn(t, realFile(t, root, miParser, "samples", "edge-1", "interfaces.txt"), "192.0.2.1", "10.20.30.40")
	replaceIn(t, realFile(t, root, miParser, "expected", "edge-1.json"), "192.0.2.1", "10.20.30.40")
	out2 := filepath.Join(t.TempDir(), "lib.zip")
	r := run(t, root, "zip", "export", "--out", out2)
	if r.code != 3 || !strings.Contains(r.stdout+r.stderr, miCmd+"/samples/1-2-3-a/edge-1/interfaces.txt:1:") || strings.Contains(r.stdout+r.stderr, "10.20.30.40") {
		t.Fatalf("zip export with a private address: %+v", r)
	}
	if _, err := os.Stat(out2); err == nil {
		t.Fatal("a blocked zip was written")
	}

	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	if r := run(t, root, "zip", "export", "--anonymize", "--by", "Test Person", "--out", out2); r.code != 0 {
		t.Fatalf("zip export --anonymize: %+v", r)
	}
	files := zipText(t, out2)
	for p, text := range files {
		if strings.Contains(text, "10.20.30.40") {
			t.Errorf("%s holds the private address", p)
		}
	}
	if !strings.Contains(files[miCmd+"/command.yaml"], "anonymized: true") {
		t.Errorf("the set isn't marked anonymized:\n%s", files[miCmd+"/command.yaml"])
	}
	// The library itself is unchanged.
	if b, _ := os.ReadFile(realFile(t, root, miParser, "samples", "edge-1", "interfaces.txt")); !strings.Contains(string(b), "10.20.30.40") {
		t.Error("zip export --anonymize changed the library")
	}
}

// gottp test --reports writes a multi-input parser's failure reports,
// which carry its sets, through the guard: they go out when the guard
// passes them, and a private address in one capture blocks them (exit 3,
// nothing written).
func TestTestReportsMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := realFile(t, root, miParser, "template.ttp")
	replaceIn(t, tmpl, ` input="version"`, "")
	out := filepath.Join(t.TempDir(), "reports.json")
	r := run(t, root, "test", "--reports", out)
	if r.code != 1 {
		t.Fatalf("test --reports: %+v", r)
	}
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), `"inputs": {`) || !strings.Contains(string(b), `"version": "Example OS Software`) {
		t.Fatalf("reports = %s, %v", b, err)
	}

	replaceIn(t, realFile(t, root, miParser, "samples", "edge-2", "version.txt"), "1.2(3)A", "1.2(3)A 10.20.30.40")
	out2 := filepath.Join(t.TempDir(), "reports.json")
	r = run(t, root, "test", "--reports", out2)
	if r.code != 3 || strings.Contains(r.stdout+r.stderr, "10.20.30.40") {
		t.Fatalf("test --reports with a private address: %+v", r)
	}
	if _, err := os.Stat(out2); err == nil {
		t.Fatal("blocked reports were written")
	}
}

// sample add prints the guard's findings and problems for a multi-input
// parser's new files as for a single sample's, in text and JSON.
func TestSampleAddMultiInputGuardFindings(t *testing.T) {
	root := multiInputLibrary(t)
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")

	// (a) A non-documentation address in a capture.
	intf := sampleFile(t, "i.txt", "Gi0/2 10.20.30.40 up\n")
	r := run(t, root, "sample", "add", "--dry-run", miParser, "--name", "edge-5", "--input", "interfaces="+intf, "--input", "version="+ver)
	if r.code != 0 || !strings.Contains(r.stdout, "BLOCK "+miCmd+"/samples/unknown/edge-5/interfaces.txt:1:") || !strings.Contains(r.stdout, "anonymize them (gottp anonymize)") || strings.Contains(r.stdout, "Note:") {
		t.Errorf("text: want the finding: %+v", r)
	}
	r = run(t, root, "sample", "add", "--dry-run", "--format", "json", miParser, "--name", "edge-5", "--input", "interfaces="+intf, "--input", "version="+ver)
	var doc struct {
		Guard guard.Result `json:"guard"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	if strings.Contains(r.stdout, "guard_note") || doc.Guard.Passed || len(doc.Guard.Findings) != 1 || doc.Guard.Findings[0].Kind != guard.KindIPv4 || len(doc.Guard.Problems) != 0 {
		t.Errorf("json: want the finding, passed false: %+v", doc)
	}

	// (b) A problem: a guard.yaml in the parser's folder that doesn't
	// read.
	if err := os.WriteFile(realFile(t, root, miParser, guard.FileName), []byte("accepted: [nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	intf = sampleFile(t, "i.txt", "Gi0/2 192.0.2.5 up\n")
	r = run(t, root, "sample", "add", "--dry-run", miParser, "--name", "edge-6", "--input", "interfaces="+intf, "--input", "version="+ver)
	if r.code != 0 || !strings.Contains(r.stdout, "PROBLEM "+miCmd+"/"+guard.FileName+": yaml:") {
		t.Errorf("text: want the problem: %+v", r)
	}
}
