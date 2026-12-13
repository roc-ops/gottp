package cli_test

// How approve and test show a multi-input parser's outputs and failures,
// and a single-command parser's as before.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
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

// gottp test's text output for a failing multi-input parser is a single
// command parser's: each failure with its message (naming the set and
// the capture's input) and the output diff, under a header naming the
// set's folder. Text is local display; nothing is withheld.
func TestTestMultiInputShowsFailures(t *testing.T) {
	root := multiInputLibrary(t)
	miYANG(t, root)
	intf := realFile(t, root, miParser, "samples", "edge-1", "interfaces.txt")
	if err := os.WriteFile(intf, []byte("Gi0/0 192.0.2.1 zz-secret-status-9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An allowlist warning (a human-made parser's breach only warns).
	tmpl := realFile(t, root, miParser, "template.ttp")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, append([]byte("<vars>note = \"interfaces and version\"</vars>\n"), b...), 0o644); err != nil {
		t.Fatal(err)
	}

	r := run(t, root, "test")
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("test: %+v", r)
	}
	for _, gone := range []string{"Note:", "samples/edge-1.txt", "withheld"} {
		if strings.Contains(r.stdout+r.stderr, gone) {
			t.Errorf("test prints %q:\n%s", gone, r.stdout+r.stderr)
		}
	}
	for _, want := range []string{
		"FAIL " + miParser + "\n",
		"  FAIL yang-error (set edge-1, input interfaces line 1, template line 2): ",
		"zz-secret-status-9",
		"  FAIL output-mismatch (set edge-1): ",
		"    --- " + miParser + "/expected/edge-1.json\n",
		"    +++ " + miParser + "/samples/edge-1/ (output)\n",
		"@@",
		"198.51.100.7",
		"  WARN allowlist (template line 1): ",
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
	exp := realFile(t, root, miSingle, "expected", "core-1.json")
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
