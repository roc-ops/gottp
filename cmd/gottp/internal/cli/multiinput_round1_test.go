package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// approve withholds a multi-input parser's approved outputs from its JSON
// and its text output: they come from captures, which the guard can't
// check by variable yet, so a capture's host name would otherwise leave
// with exit 0. Approve still writes the files and exits as before.
func TestApproveMultiInputWithholdsOutputs(t *testing.T) {
	released(t, "v0.5.0")
	root := multiInputLibrary(t)
	// A new host name in edge-1's version capture: its approved output
	// changes, so a diff would show both the old and the new one.
	ver := filepath.Join(root, miParser, "samples", "edge-1", "version.txt")
	if err := os.WriteFile(ver, []byte("Example OS Software, Version 1.2(3)A\nlab-rtr-gamma uptime is 3 days\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hosts := []string{"lab-rtr-alpha", "lab-rtr-gamma"}
	leaks := func(name, out string) {
		t.Helper()
		for _, h := range hosts {
			if strings.Contains(out, h) {
				t.Errorf("%s prints the capture's host name %s:\n%s", name, h, out)
			}
		}
	}

	r := runIn(t, root, "", "approve", "--dry-run", "--format", "json", miParser)
	if r.code != 0 {
		t.Fatalf("approve --dry-run --format json: %+v", r)
	}
	leaks("approve --format json", r.stdout+r.stderr)
	var raw any
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(raw); err != nil {
		t.Errorf("the withheld approve result doesn't fit the published schema: %v", err)
	}
	var doc struct {
		GuardNote string           `json:"guard_note"`
		Passed    bool             `json:"passed"`
		Changes   []map[string]any `json:"changes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, r.stdout)
	}
	if doc.GuardNote != cli.MultiInputApproveNote(true) || !doc.Passed || len(doc.Changes) != 3 {
		t.Fatalf("json = %+v", doc)
	}
	for _, c := range doc.Changes {
		for _, k := range []string{"data", "previous", "differences"} {
			if _, ok := c[k]; ok {
				t.Errorf("change %v keeps %s", c["path"], k)
			}
		}
		if c["path"] == nil || c["status"] == nil || c["lines_added"] == nil || c["lines_removed"] == nil {
			t.Errorf("change %v: want path, status and counts", c)
		}
	}
	if c := doc.Changes[0]; c["path"] != miParser+"/expected/edge-1.json" || c["status"] != parser.ChangeChanged || c["lines_added"].(float64) < 1 || c["lines_removed"].(float64) < 1 {
		t.Errorf("edge-1's change = %v", c)
	}

	r = runIn(t, root, "", "approve", "--dry-run", miParser)
	if r.code != 0 || !strings.Contains(r.stdout, "changed   "+miParser+"/expected/edge-1.json") || !strings.Contains(r.stdout, "Note: "+cli.MultiInputApproveNote(true)) {
		t.Fatalf("approve --dry-run: %+v", r)
	}
	leaks("approve --dry-run", r.stdout+r.stderr)

	// Approve writes the files as before, and exits 0.
	r = runIn(t, root, "", "approve", "--yes", "--format", "json", miParser)
	if r.code != 0 {
		t.Fatalf("approve --yes --format json: %+v", r)
	}
	leaks("approve --yes --format json", r.stdout+r.stderr)
	doc.GuardNote = ""
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil || doc.GuardNote != cli.MultiInputApproveNote(false) {
		t.Errorf("approve --yes --format json: want the writing note: %s", r.stdout)
	}
	// The note says what each mode does with the files.
	if dry, wet := cli.MultiInputApproveNote(true), cli.MultiInputApproveNote(false); !strings.Contains(dry, "--dry-run writes nothing") || strings.Contains(dry, "still written") || !strings.Contains(wet, "approving writes the files") {
		t.Errorf("notes:\n%s\n%s", dry, wet)
	}
	got, err := os.ReadFile(filepath.Join(root, miParser, "expected", "edge-1.json"))
	if err != nil || !strings.Contains(string(got), "lab-rtr-gamma") {
		t.Errorf("edge-1.json = %q, %v", got, err)
	}
	p := loadParser(t, root, miParser)
	if p.Samples[1].Expected == nil {
		t.Errorf("edge-2 wasn't approved")
	}

	// Text, with the question answered.
	if err := os.WriteFile(ver, []byte("Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = runIn(t, root, "yes\n", "approve", miParser)
	if r.code != 0 || !strings.Contains(r.stdout, "approved "+miParser) || !strings.Contains(r.stdout, "Note: "+cli.MultiInputApproveNote(false)) {
		t.Fatalf("approve: %+v", r)
	}
	leaks("approve", r.stdout+r.stderr)

	// A failing approval: a capture value the schema refuses. The
	// failure's message quotes it, so text shows only where each failure
	// is, then the note.
	miYANG(t, root)
	intf := filepath.Join(root, miParser, "samples", "edge-1", "interfaces.txt")
	if err := os.WriteFile(intf, []byte("Gi0/0 192.0.2.1 zz-secret-status-9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hosts = append(hosts, "zz-secret-status-9")
	for _, args := range [][]string{{"approve", "--dry-run", miParser}, {"approve", "--yes", miParser}} {
		r = runIn(t, root, "", args...)
		if r.code != cli.ExitCheckFailed || !strings.Contains(r.stdout, "FAIL yang-error (set edge-1, input interfaces line 1, template line 1)\n") || !strings.Contains(r.stdout, "Note: "+cli.MultiInputFailureNote) {
			t.Errorf("%v: want the failure's location and the note: %+v", args, r)
		}
		if strings.Contains(r.stdout, "invalid value") {
			t.Errorf("%v prints a failure message: %s", args, r.stdout)
		}
		leaks(strings.Join(args, " "), r.stdout+r.stderr)
	}
}

// miYANG binds the multi-input parser's groups to a schema whose status
// leaf is an enumeration of up and down.
func miYANG(t *testing.T, root string) {
	t.Helper()
	writeTree(t, filepath.Join(root, miParser), map[string]string{
		"schema.yang": `module example-os-1-2-3-a-interfaces-with-version {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:interfaces-with-version";
  prefix iwv;
  container interfaces {
    config false;
    list interface {
      key name;
      leaf name { type string; }
      leaf ip { type string; }
      leaf status { type enumeration { enum up; enum down; } }
    }
  }
  container ver {
    config false;
    leaf version { type string; }
    leaf dev { type string; }
    leaf uptime { type string; }
  }
}
`,
		"template.ttp": `<group name="interface*" input="interfaces" yang="example-os-1-2-3-a-interfaces-with-version:interfaces/interface">
{{ name }} {{ ip }} {{ status }}
</group>
<group name="ver" input="version" yang="example-os-1-2-3-a-interfaces-with-version:ver">
Example OS Software, Version {{ version }}
{{ dev }} uptime is {{ uptime | ORPHRASE }}
</group>
`,
	})
}

// A single-command parser's approve output is as before: the data and the
// diff, with no note.
func TestApproveSingleCommandKeepsOutputs(t *testing.T) {
	released(t, "v0.5.0")
	root := multiInputLibrary(t)
	r := runIn(t, root, "", "approve", "--dry-run", "--format", "json", miSingle)
	if r.code != 0 || strings.Contains(r.stdout, "guard_note") || !strings.Contains(r.stdout, `"data"`) {
		t.Errorf("approve --format json on a single-command parser: %+v", r)
	}
}

// The note sample add prints for a multi-input parser stands in for the
// guard's multi-input problem only: a real finding in a capture, and any
// other problem, are shown, and the JSON keeps them.
func TestSampleAddMultiInputNoteHidesNothingElse(t *testing.T) {
	root := multiInputLibrary(t)
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")

	// (a) A non-documentation address in a capture.
	intf := sampleFile(t, "i.txt", "Gi0/2 10.20.30.40 up\n")
	r := run(t, root, "sample", "add", "--dry-run", miParser, "--name", "edge-5", "--input", "interfaces="+intf, "--input", "version="+ver)
	if r.code != 0 || !strings.Contains(r.stdout, "BLOCK "+miParser+"/samples/edge-5/interfaces.txt:1:") || !strings.Contains(r.stdout, "Note: "+cli.MultiInputGuardNote) {
		t.Errorf("text: want the finding and the note: %+v", r)
	}
	r = run(t, root, "sample", "add", "--dry-run", "--format", "json", miParser, "--name", "edge-5", "--input", "interfaces="+intf, "--input", "version="+ver)
	var doc struct {
		GuardNote string       `json:"guard_note"`
		Guard     guard.Result `json:"guard"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	if doc.GuardNote != cli.MultiInputGuardNote || doc.Guard.Passed || len(doc.Guard.Findings) != 1 || doc.Guard.Findings[0].Kind != guard.KindIPv4 {
		t.Errorf("json: want the finding kept, passed false: %+v", doc)
	}

	// (b) A problem other than the multi-input one: a guard.yaml in the
	// parser's folder that doesn't read.
	if err := os.WriteFile(filepath.Join(root, miParser, guard.FileName), []byte("accepted: [nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	intf = sampleFile(t, "i.txt", "Gi0/2 192.0.2.5 up\n")
	r = run(t, root, "sample", "add", "--dry-run", miParser, "--name", "edge-6", "--input", "interfaces="+intf, "--input", "version="+ver)
	if r.code != 0 || !strings.Contains(r.stdout, "PROBLEM "+miParser+"/"+guard.FileName+": yaml:") || !strings.Contains(r.stdout, "Note: "+cli.MultiInputGuardNote) {
		t.Errorf("text: want the other problem and the note: %+v", r)
	}
	r = run(t, root, "sample", "add", "--dry-run", "--format", "json", miParser, "--name", "edge-6", "--input", "interfaces="+intf, "--input", "version="+ver)
	doc.Guard = guard.Result{}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	other := false
	for _, p := range doc.Guard.Problems {
		other = other || p.Path == miParser+"/"+guard.FileName
	}
	if doc.Guard.Passed || !other {
		t.Errorf("json: want the other problem kept: %+v", doc.Guard)
	}
}

// --expect-empty is the plain boolean everywhere; a multi-input parser's
// captures are marked with --expect-empty-input <input>, as gottp parse
// takes it, even for an input named true.
func TestExpectEmptyInputFlag(t *testing.T) {
	root := multiInputLibrary(t)
	// A single-command sample, with the v1 boolean forms.
	for name, flag := range map[string]string{"quiet-1": "--expect-empty", "quiet-2": "--expect-empty=true"} {
		r := run(t, root, "sample", "add", miSingle, sampleFile(t, "q.txt", "nothing here\n"), "--name", name, flag)
		if r.code != 0 {
			t.Errorf("%s: %+v", flag, r)
		}
	}
	r := run(t, root, "sample", "add", miSingle, sampleFile(t, "q.txt", "Example OS Software, Version 1.2(3)A\n"), "--name", "loud-1", "--expect-empty=false")
	if r.code != 0 {
		t.Errorf("--expect-empty=false: %+v", r)
	}
	p := loadParser(t, root, miSingle)
	for _, s := range p.Samples {
		want := strings.HasPrefix(s.Name, "quiet-")
		if s.Meta.ExpectEmpty.All != want {
			t.Errorf("%s expect_empty = %+v, want %v", s.Name, s.Meta.ExpectEmpty, want)
		}
	}

	// A multi-input parser with an input named true.
	tmpl := "<group name=\"t*\" input=\"true\">\n{{ a }} {{ b }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n</group>\n"
	dir := "example-os/1-2-3-a/truth-with-version"
	r = run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "truth with version",
		"--input", "true=show truth", "--input", "version=show version", "--template", sampleFile(t, "t.ttp", tmpl),
		"--sample", "lab-1", "--sample-input", "true="+sampleFile(t, "e.txt", "\n"),
		"--sample-input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true")
	if r.code != 0 {
		t.Fatalf("parser new --expect-empty-input true: %+v", r)
	}
	r = run(t, root, "sample", "add", dir, "--name", "lab-2", "--input", "true="+sampleFile(t, "e.txt", "\n"),
		"--input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true", "--expect-empty-input=version")
	if r.code != 0 {
		t.Fatalf("sample add --expect-empty-input true: %+v", r)
	}
	p = loadParser(t, root, dir)
	if got := p.Samples[0].Meta.ExpectEmpty.Inputs; !reflect.DeepEqual(got, []string{"true"}) {
		t.Errorf("lab-1 expect_empty = %v", got)
	}
	if got := p.Samples[1].Meta.ExpectEmpty.Inputs; !reflect.DeepEqual(got, []string{"true", "version"}) {
		t.Errorf("lab-2 expect_empty = %v", got)
	}

	// The wrong flag for the parser's kind is a clear error.
	intf := sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n")
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")
	set := []string{"--input", "interfaces=" + intf, "--input", "version=" + ver}
	before := treeSnapshot(t, root)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"sample add: --expect-empty on a set":      {append([]string{"sample", "add", miParser, "--name", "x", "--expect-empty"}, set...), "use --expect-empty-input <input>"},
		"sample add: --expect-empty-input on a v1": {[]string{"sample", "add", miSingle, intf, "--expect-empty-input", "version"}, "--expect-empty-input marks a capture"},
		"parser new: --expect-empty":               {[]string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--template", sampleFile(t, "t.ttp", miTemplate), "--sample", "lab-1", "--sample-input", "arp=" + intf, "--sample-input", "version=" + ver, "--expect-empty"}, "use --expect-empty-input <input>"},
		"parser new: --expect-empty-input on a v1": {[]string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show arp", "--template", sampleFile(t, "t.ttp", miTemplate), "--expect-empty-input", "arp"}, "first sample set is for a multi-input parser"},
	} {
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: want exit 2 with %q: %+v", name, c.want, r)
		}
	}
	if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
		t.Errorf("a refusal wrote")
	}
}
