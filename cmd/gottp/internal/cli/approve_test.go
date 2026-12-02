package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

var approveNow = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)

// runIn runs the CLI in-process with stdin and a fixed clock.
func runIn(t *testing.T, dir, stdin string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.Run(context.Background(), cli.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errb,
		Dir:    dir,
		Now:    func() time.Time { return approveNow },
	})
	return result{code, out.String(), errb.String()}
}

// released makes this test run as a released gottp.
func released(t *testing.T, v string) {
	t.Helper()
	old := cli.Version
	t.Cleanup(func() { cli.Version = old })
	cli.Version = v
}

// pythonApproved is testApproved as approve writes it: Python TTP's json
// formatter's layout.
const pythonApproved = `[
    {
        "interface": [
            {
                "ip": "192.0.2.1",
                "name": "Gi0/0",
                "status": "up"
            },
            {
                "ip": "198.51.100.2",
                "name": "Gi0/1",
                "status": "down"
            }
        ]
    }
]
`

// unapprovedLibrary is testLibrary with show-arp's sample unapproved.
func unapprovedLibrary(t *testing.T) string {
	t.Helper()
	root := testLibrary(t)
	if err := os.Remove(filepath.Join(root, tArp, "expected", "edge-1.json")); err != nil {
		t.Fatal(err)
	}
	return root
}

// Without --yes, approve writes only on a "yes" typed on stdin.
func TestApproveAsksBeforeWriting(t *testing.T) {
	released(t, "v0.5.0")
	for _, answer := range []string{"", "no\n", "y\n", "yes please\n", "\n"} {
		root := unapprovedLibrary(t)
		before := treeSnapshot(t, root)
		r := runIn(t, root, answer, "approve", tArp)
		if r.code != 1 {
			t.Errorf("answer %q: want exit 1, got %+v", answer, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Errorf("answer %q: approve wrote without a yes:\nbefore %v\nafter  %v", answer, before, after)
		}
		if !strings.Contains(r.stdout, "Type yes to approve") || !strings.Contains(r.stderr, "nothing was written") {
			t.Errorf("answer %q: want the question and a refusal: %+v", answer, r)
		}
		// The diff is shown before the question.
		if !strings.Contains(r.stdout, "new       "+tArp+"/expected/edge-1.json") || !strings.Contains(r.stdout, "+++ "+tArp+"/expected/edge-1.json") {
			t.Errorf("answer %q: want the diff of the new approved output:\n%s", answer, r.stdout)
		}
	}
	for _, answer := range []string{"yes\n", "YES", " yes \n"} {
		root := unapprovedLibrary(t)
		r := runIn(t, root, answer, "approve", tArp)
		if r.code != 0 {
			t.Fatalf("answer %q: want exit 0, got %+v", answer, r)
		}
		if got := readFile(t, filepath.Join(root, tArp, "expected", "edge-1.json")); got != pythonApproved {
			t.Errorf("answer %q: approved output:\n%s", answer, got)
		}
	}
}

// With --yes, approve writes deterministic output: sorted keys, Python
// TTP's layout, the same bytes every time. Approving again changes
// nothing, and gottp test then passes with no stamp information.
func TestApproveYesWritesDeterministicOutput(t *testing.T) {
	released(t, "v0.5.0")
	var outputs []string
	for i := 0; i < 2; i++ {
		root := unapprovedLibrary(t)
		r := runIn(t, root, "", "approve", "--yes", "./"+tArp+"/")
		if r.code != 0 {
			t.Fatalf("want exit 0, got %+v", r)
		}
		if strings.Contains(r.stdout, "Type yes") {
			t.Errorf("--yes must not ask:\n%s", r.stdout)
		}
		approved := readFile(t, filepath.Join(root, tArp, "expected", "edge-1.json"))
		manifest := readFile(t, filepath.Join(root, tArp, "manifest.yaml"))
		if approved != pythonApproved {
			t.Errorf("approved output:\n%s\nwant:\n%s", approved, pythonApproved)
		}
		m, err := parser.ParseManifest([]byte(manifest))
		if err != nil {
			t.Fatal(err)
		}
		if m.Provenance.GottpVersion != "v0.5.0" || m.Provenance.Accepted != "2026-12-02T09:30:00Z" || m.Provenance.Generator != "human" {
			t.Errorf("stamped provenance: %+v", m.Provenance)
		}
		outputs = append(outputs, approved+manifest)

		before := treeSnapshot(t, root)
		again := runIn(t, root, "", "approve", "--yes", tArp)
		if again.code != 0 || !strings.Contains(again.stdout, "Nothing to approve") {
			t.Errorf("approving again: %+v", again)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Errorf("approving again rewrote files:\nbefore %v\nafter  %v", before, after)
		}
		test := runIn(t, root, "", "test", tArp)
		if test.code != 0 || strings.Contains(test.stdout, "Information") {
			t.Errorf("approve then test must pass with no stamp information: %+v", test)
		}
	}
	if outputs[0] != outputs[1] {
		t.Errorf("two approvals differ:\n%s\n%s", outputs[0], outputs[1])
	}
}

func TestApproveDryRunListsFiles(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	before := treeSnapshot(t, root)
	r := runIn(t, root, "yes\n", "approve", "--dry-run", tArp)
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("--dry-run wrote:\nbefore %v\nafter  %v", before, after)
	}
	for _, f := range []string{tArp + "/expected/edge-1.json", tArp + "/manifest.yaml"} {
		if !strings.Contains(r.stdout, "would write "+filepath.Join(root, filepath.FromSlash(f))) {
			t.Errorf("--dry-run must list %s:\n%s", f, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "Type yes") {
		t.Errorf("--dry-run must not ask:\n%s", r.stdout)
	}

	r = runIn(t, root, "", "approve", "--dry-run", "--format", "json", tArp)
	var res struct {
		Kind    string `json:"kind"`
		Passed  bool   `json:"passed"`
		Changes []struct {
			Path   string `json:"path"`
			Status string `json:"status"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || r.code != 0 || res.Kind != "approve" || !res.Passed || len(res.Changes) != 2 || res.Changes[0].Status != "new" {
		t.Fatalf("json dry run: %v %+v", err, r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("--dry-run --format json wrote")
	}
	if r := runIn(t, root, "yes\n", "approve", "--format", "json", tArp); r.code != 2 {
		t.Errorf("--format json without --yes or --dry-run: want exit 2, got %+v", r)
	}
}

// Approving one sample shows its diff against the current approved output.
func TestApproveOneSampleShowsTheDiff(t *testing.T) {
	released(t, "v0.5.0")
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tInterfaces + "/expected/edge-2.json": strings.Replace(pythonApproved, `"up"`, `"down"`, 1)})
	before := readFile(t, filepath.Join(root, tInterfaces, "expected", "edge-1.json"))
	r := runIn(t, root, "", "approve", "--yes", tInterfaces+"/samples/edge-2")
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	want := `--- ` + tInterfaces + `/expected/edge-2.json
+++ ` + tInterfaces + `/expected/edge-2.json
@@ -4,7 +4,7 @@
             {
                 "ip": "192.0.2.1",
                 "name": "Gi0/0",
-                "status": "down"
+                "status": "up"
             },
             {
                 "ip": "198.51.100.2",
`
	if !strings.Contains(unindent(r.stdout), want) {
		t.Errorf("want the diff\n%s\ngot:\n%s", want, r.stdout)
	}
	if got := readFile(t, filepath.Join(root, tInterfaces, "expected", "edge-1.json")); got != before {
		t.Errorf("approving edge-2 must leave edge-1 alone")
	}
}

func TestApproveRefusesOnFailingGates(t *testing.T) {
	released(t, "v0.5.0")
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/samples/edge-1.txt": testSample + "Total: 2\n"})
	before := treeSnapshot(t, root)
	r := runIn(t, root, "yes\n", "approve", "--yes", tArp)
	if r.code != 1 || !strings.Contains(r.stdout, "FAIL unmatched-line") || !strings.Contains(r.stderr, "nothing was approved") {
		t.Errorf("want exit 1 with the failures: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("approve wrote on failing gates")
	}
}

func TestApproveInvocationErrors(t *testing.T) {
	root := unapprovedLibrary(t)
	before := treeSnapshot(t, root)
	if r := runIn(t, root, "yes\n", "approve", "--yes", tArp); r.code != 2 || !strings.Contains(r.stderr, "development build") {
		t.Errorf("a development build can't stamp: %+v", r)
	}
	released(t, "v0.5.0")
	for _, args := range [][]string{
		{"approve"},
		{"approve", "--yes", "example-os/1-2-3-a/show-nothing"},
		{"approve", "--yes", tArp + "/samples/edge-9"},
		{"approve", "--yes", "not/a/real/path/here"},
		{"approve", "--yes", tArp, tOther},
	} {
		if r := runIn(t, root, "", args...); r.code != 2 {
			t.Errorf("%v: want exit 2, got %+v", args, r)
		}
	}
	writeTree(t, root, map[string]string{"stray.txt": "x\n"})
	if r := runIn(t, root, "", "approve", "--yes", tArp); r.code != 2 || !strings.Contains(r.stderr, "stray.txt") {
		t.Errorf("broken library: want exit 2, got %+v", r)
	}
	os.Remove(filepath.Join(root, "stray.txt"))
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("a failed invocation wrote")
	}
}

func TestStamp(t *testing.T) {
	released(t, "v0.5.0")
	root := testLibrary(t)
	before := readFile(t, filepath.Join(root, tArp, "manifest.yaml"))
	r := runIn(t, root, "", "stamp", "--dry-run", "example-os/")
	if r.code != 0 || !strings.Contains(r.stdout, "would stamp "+tArp) || !strings.Contains(r.stdout, "would stamp "+tInterfaces) || strings.Contains(r.stdout, tOther) {
		t.Fatalf("dry run: %+v", r)
	}
	if got := readFile(t, filepath.Join(root, tArp, "manifest.yaml")); got != before {
		t.Fatalf("--dry-run wrote")
	}
	r = runIn(t, root, "", "stamp", "example-os")
	if r.code != 0 || !strings.Contains(r.stdout, "stamped "+tArp+" (gottp v0.5.0)") {
		t.Fatalf("stamp: %+v", r)
	}
	if got, want := readFile(t, filepath.Join(root, tArp, "manifest.yaml")), strings.Replace(before, "gottp_version: v0.4.0", "gottp_version: v0.5.0", 1); got != want {
		t.Errorf("stamped manifest:\n%s\nwant:\n%s", got, want)
	}
	if r := runIn(t, root, "", "stamp", "--format", "json"); r.code != 0 || !strings.Contains(r.stdout, `"kind": "stamp"`) || !strings.Contains(r.stdout, `"current": [`) {
		t.Errorf("json: %+v", r)
	}
	if r := runIn(t, root, "", "stamp"); r.code != 0 || !strings.Contains(r.stdout, "0 parsers stamped, 3 already current") {
		t.Errorf("stamping again: %+v", r)
	}
}

// Stamp refuses, and writes nothing, when any selected test fails, with
// the runner's exit codes.
func TestStampRefusesWhenATestFails(t *testing.T) {
	released(t, "v0.5.0")
	cases := map[string]struct {
		edit  map[string]string
		paths []string
		code  int
	}{
		"compare":        {map[string]string{tArp + "/expected/edge-1.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)}, nil, 1},
		"broken library": {map[string]string{"stray.txt": "x\n"}, nil, 2},
		"no parser":      {map[string]string{"example-os/7-0/.keep": ""}, []string{"example-os/7-0"}, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := testLibrary(t)
			writeTree(t, root, c.edit)
			before := treeSnapshot(t, root)
			r := runIn(t, root, "", append([]string{"stamp"}, c.paths...)...)
			if r.code != c.code {
				t.Fatalf("want exit %d, got %+v", c.code, r)
			}
			if !strings.Contains(r.stdout, "Refusing to stamp") {
				t.Errorf("want a refusal:\n%s", r.stdout)
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Fatalf("stamp wrote after a failing test")
			}
		})
	}
	root := unapprovedLibrary(t)
	if r := runIn(t, root, "", "stamp"); r.code != 1 || !strings.Contains(r.stdout, "Unapproved") {
		t.Errorf("unapproved: %+v", r)
	}
	if r := runIn(t, root, "", "stamp", "no-such-os"); r.code != 2 {
		t.Errorf("bad path: %+v", r)
	}
}

// approve and stamp are person steps: the engine names them so, so no
// front end serving an LLM offers them.
func TestApproveAndStampArePersonSteps(t *testing.T) {
	r := run(t, t.TempDir(), "help")
	for _, name := range []string{"approve", "stamp"} {
		if !strings.Contains(r.stdout, "  "+name+" ") {
			t.Errorf("help must list %s:\n%s", name, r.stdout)
		}
		if !library.IsPersonStep(name) {
			t.Errorf("%s must be a person step", name)
		}
	}
}
