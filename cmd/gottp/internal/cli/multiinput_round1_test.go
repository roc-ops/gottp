package cli_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// approve shows a multi-input parser's approved outputs as it shows a
// single-command parser's: in JSON, through the sample guard (which now
// checks the sets by variable), and in text as a diff. A failing approval
// prints each failure in full, naming the set and the capture's input.
func TestApproveMultiInputShowsOutputs(t *testing.T) {
	released(t, "v0.5.0")
	root := multiInputLibrary(t)
	// A new host name in edge-1's version capture: its approved output
	// changes, so the diff shows both the old and the new one.
	ver := realFile(t, root, miParser, "samples", "edge-1", "version.txt")
	if err := os.WriteFile(ver, []byte("Example OS Software, Version 1.2(3)A\nlab-rtr-gamma uptime is 3 days\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := runIn(t, root, "", "approve", "--dry-run", "--format", "json", miParser)
	if r.code != 0 || strings.Contains(r.stdout, "guard_note") || strings.Contains(r.stdout, "lines_added") {
		t.Fatalf("approve --dry-run --format json: %+v", r)
	}
	var raw any
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(raw); err != nil {
		t.Errorf("the approve result doesn't fit the published schema: %v", err)
	}
	var doc struct {
		Passed  bool             `json:"passed"`
		Changes []map[string]any `json:"changes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, r.stdout)
	}
	if !doc.Passed || len(doc.Changes) != 4 {
		t.Fatalf("json = %+v", doc)
	}
	if c := doc.Changes[0]; c["path"] != miCmd+"/expected/1-2-3-a/edge-1.json" || c["status"] != parser.ChangeChanged ||
		!strings.Contains(c["data"].(string), "lab-rtr-gamma") || !strings.Contains(c["previous"].(string), "lab-rtr-alpha") || c["differences"] == nil {
		t.Errorf("edge-1's change = %v", c)
	}

	r = runIn(t, root, "", "approve", "--dry-run", miParser)
	if r.code != 0 || !strings.Contains(r.stdout, "changed   "+miCmd+"/expected/1-2-3-a/edge-1.json") || !strings.Contains(r.stdout, `-            "dev": "lab-rtr-alpha",`) ||
		!strings.Contains(r.stdout, `+            "dev": "lab-rtr-gamma",`) || strings.Contains(r.stdout, "Note:") {
		t.Fatalf("approve --dry-run: %+v", r)
	}

	// Approve writes the files, and exits 0.
	r = runIn(t, root, "yes\n", "approve", miParser)
	if r.code != 0 || !strings.Contains(r.stdout, "approved "+miParser) || strings.Contains(r.stdout, "Note:") {
		t.Fatalf("approve: %+v", r)
	}
	got, err := os.ReadFile(realFile(t, root, miParser, "expected", "edge-1.json"))
	if err != nil || !strings.Contains(string(got), "lab-rtr-gamma") {
		t.Errorf("edge-1.json = %q, %v", got, err)
	}

	// The JSON gets the guard's check as a single-command parser's does:
	// a private address in a capture blocks it (exit 3), after writing
	// with --yes.
	intf := realFile(t, root, miParser, "samples", "edge-1", "interfaces.txt")
	if err := os.WriteFile(intf, []byte("Gi0/0 10.20.30.40 up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = runIn(t, root, "", "approve", "--dry-run", "--format", "json", miParser)
	if r.code != 3 || strings.Contains(r.stdout, "10.20.30.40") || !strings.Contains(r.stdout, `"kind": "guard"`) {
		t.Fatalf("approve --format json with a private address: %+v", r)
	}

	// A failing approval: a capture value the schema refuses. Text
	// shows each failure in full.
	miYANG(t, root)
	if err := os.WriteFile(intf, []byte("Gi0/0 192.0.2.1 zz-secret-status-9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"approve", "--dry-run", miParser}, {"approve", "--yes", miParser}} {
		r = runIn(t, root, "", args...)
		if r.code != cli.ExitCheckFailed || !strings.Contains(r.stdout, "FAIL yang-error (set edge-1, input interfaces line 1, template line 1): ") ||
			!strings.Contains(r.stdout, "zz-secret-status-9") || strings.Contains(r.stdout, "Note:") {
			t.Errorf("%v: want the failure in full: %+v", args, r)
		}
	}
}

// miYANG binds the multi-input parser's groups to a schema whose status
// leaf is an enumeration of up and down.
func miYANG(t *testing.T, root string) {
	t.Helper()
	writeTree(t, root, map[string]string{
		miParser + "/schema.yang": `module example-os-1-2-3-a-interfaces-with-version {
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
		miParser + "/template.ttp": `<group name="interface*" input="interfaces" yang="example-os-1-2-3-a-interfaces-with-version:interfaces/interface">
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
		"--sample-input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true", "--asserted")
	if r.code != 0 {
		t.Fatalf("parser new --expect-empty-input true: %+v", r)
	}
	r = run(t, root, "sample", "add", dir, "--name", "lab-2", "--input", "true="+sampleFile(t, "e.txt", "\n"),
		"--input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true", "--expect-empty-input=version", "--version", "1.2(3)A", "--asserted")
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
