package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
	return runWith(t, context.Background(), dir, strings.NewReader(stdin), args...)
}

// runWith runs the CLI in-process with a context, a stdin reader and a
// fixed clock.
func runWith(t *testing.T, ctx context.Context, dir string, stdin io.Reader, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.Run(ctx, cli.Invocation{
		Args:   args,
		Stdin:  stdin,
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
	if err := os.Remove(realFile(t, root, tArp, "expected", "edge-1.json")); err != nil {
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
		// The question goes to stderr; stdout holds only the diff.
		if !strings.Contains(r.stderr, "Type yes to approve") || strings.Contains(r.stdout, "Type yes") || !strings.Contains(r.stderr, "nothing was written") {
			t.Errorf("answer %q: want the question and a refusal on stderr: %+v", answer, r)
		}
		// The diff is shown before the question.
		if !strings.Contains(r.stdout, "new       "+arpExpected) || !strings.Contains(r.stdout, "+++ "+arpExpected) {
			t.Errorf("answer %q: want the diff of the new approved output:\n%s", answer, r.stdout)
		}
	}
	for _, answer := range []string{"yes\n", "YES", " yes \n"} {
		root := unapprovedLibrary(t)
		r := runIn(t, root, answer, "approve", tArp)
		if r.code != 0 {
			t.Fatalf("answer %q: want exit 0, got %+v", answer, r)
		}
		if got := viewRead(t, root, tArp, "expected", "edge-1.json"); got != pythonApproved {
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
		if strings.Contains(r.stdout+r.stderr, "Type yes") {
			t.Errorf("--yes must not ask: %+v", r)
		}
		approved := viewRead(t, root, tArp, "expected", "edge-1.json")
		manifest := viewRead(t, root, tArp, "manifest.yaml")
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
	for _, f := range []string{arpExpected, arpCmd + "/command.yaml", arpCmd + "/templates.yaml"} {
		if !strings.Contains(r.stdout, "would write "+filepath.Join(root, filepath.FromSlash(f))) {
			t.Errorf("--dry-run must list %s:\n%s", f, r.stdout)
		}
	}
	if strings.Contains(r.stdout+r.stderr, "Type yes") {
		t.Errorf("--dry-run must not ask: %+v", r)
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
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || r.code != 0 || res.Kind != "approve" || !res.Passed || len(res.Changes) != 3 || res.Changes[0].Status != "new" {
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
	before := viewRead(t, root, tInterfaces, "expected", "edge-1.json")
	r := runIn(t, root, "", "approve", "--yes", tInterfaces+"/samples/edge-2")
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	want := `--- example-os/commands/show-interfaces-brief/expected/1-2-3-a/edge-2.json
+++ example-os/commands/show-interfaces-brief/expected/1-2-3-a/edge-2.json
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
	if got := viewRead(t, root, tInterfaces, "expected", "edge-1.json"); got != before {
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
	for _, args := range [][]string{{"approve", "--yes", tArp}, {"stamp"}} {
		r := runIn(t, root, "yes\n", args...)
		// The hint is the -ldflags build that works; go install can't
		// while cmd/gottp's go.mod has a replace.
		hint := `go build -C cmd/gottp -ldflags "-X github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version=<version>" -o gottp .`
		if r.code != 2 || !strings.Contains(r.stderr, "development build") || !strings.Contains(r.stderr, hint) || strings.Contains(r.stderr, "go install") || !strings.Contains(r.stderr, "CONTRIBUTING.md") {
			t.Errorf("%v: a development build can't stamp, and says how to build one that can: %+v", args, r)
		}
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

// arpCmd is tArp's command folder, and arpExpected its approved output.
const (
	arpCmd      = "example-os/commands/show-arp"
	arpExpected = arpCmd + "/expected/1-2-3-a/edge-1.json"
)

func TestStamp(t *testing.T) {
	released(t, "v0.5.0")
	root := testLibrary(t)
	before := viewRead(t, root, tArp, "manifest.yaml")
	r := runIn(t, root, "", "stamp", "--dry-run", "example-os/")
	if r.code != 0 || !strings.Contains(r.stdout, "would stamp "+arpCmd+"/templates.yaml") || !strings.Contains(r.stdout, "would stamp example-os/commands/show-interfaces-brief/templates.yaml") || strings.Contains(r.stdout, "other-os") {
		t.Fatalf("dry run: %+v", r)
	}
	if got := viewRead(t, root, tArp, "manifest.yaml"); got != before {
		t.Fatalf("--dry-run wrote")
	}
	r = runIn(t, root, "", "stamp", "example-os")
	if r.code != 0 || !strings.Contains(r.stdout, "stamped "+arpCmd+"/templates.yaml (gottp v0.5.0)") {
		t.Fatalf("stamp: %+v", r)
	}
	if got, want := viewRead(t, root, tArp, "manifest.yaml"), strings.Replace(before, "gottp_version: v0.4.0", "gottp_version: v0.5.0", 1); got != want {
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
		"no parser":      {map[string]string{"example-os/versions/7-0.yaml": "software_version: \"7.0\"\n"}, []string{"example-os/7-0"}, 1},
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

// A development build may still --dry-run: it shows the diff with (devel)
// as the stamp, says so, and writes nothing.
func TestApproveAndStampDryRunInADevelopmentBuild(t *testing.T) {
	root := unapprovedLibrary(t)
	before := treeSnapshot(t, root)
	r := runIn(t, root, "", "approve", "--dry-run", tArp)
	if r.code != 0 || !strings.Contains(r.stdout, "gottp_version: (devel)") || !strings.Contains(r.stdout, "would write ") || !strings.Contains(r.stderr, "development build") {
		t.Errorf("approve --dry-run: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("approve --dry-run wrote:\nbefore %v\nafter  %v", before, after)
	}
	writeTree(t, root, map[string]string{tArp + "/expected/edge-1.json": testApproved + "\n"})
	before = treeSnapshot(t, root)
	if r := runIn(t, root, "", "stamp", "--dry-run"); r.code != 0 || !strings.Contains(r.stdout, "would stamp "+arpCmd+"/templates.yaml (gottp (devel))") {
		t.Errorf("stamp --dry-run: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("--dry-run wrote:\nbefore %v\nafter  %v", before, after)
	}
}

// Ctrl-C at the question is no approval: exit 1, nothing written, whether
// it came before the question or while it waits.
func TestApproveInterruptedAtTheQuestion(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	before := treeSnapshot(t, root)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := runWith(t, ctx, root, strings.NewReader("yes\n"), "approve", tArp); r.code != 1 || !strings.Contains(r.stderr, "not approved (interrupted): nothing was written") {
		t.Errorf("cancelled before the question: want exit 1, got %+v", r)
	}

	// stdin never answers; the cancel comes while the question waits.
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if r := runWith(t, ctx, root, pr, "approve", tArp); r.code != 1 || !strings.Contains(r.stderr, "interrupted") {
		t.Errorf("cancelled while waiting: want exit 1, got %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("an interrupted approve wrote:\nbefore %v\nafter  %v", before, after)
	}
}

// editingReader stands for a person editing a file while the question
// waits: the first Read changes the file, then answers.
type editingReader struct {
	edit   func()
	answer io.Reader
}

func (r *editingReader) Read(p []byte) (int, error) {
	if r.edit != nil {
		r.edit()
		r.edit = nil
	}
	return r.answer.Read(p)
}

// A file changed between the diff and the yes isn't overwritten: approve
// refuses, writes nothing and says to run it again.
func TestApproveRefusesWhenFilesChangeWhileItAsks(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	sample := realFile(t, root, tArp, "samples", "edge-1.txt")
	edited := testSample + "Gi0/2 203.0.113.3 up\n"
	stdin := &editingReader{edit: func() {
		if err := os.WriteFile(sample, []byte(edited), 0o644); err != nil {
			t.Error(err)
		}
	}, answer: strings.NewReader("yes\n")}
	before := treeSnapshot(t, root)
	r := runWith(t, context.Background(), root, stdin, "approve", tArp)
	if r.code != 1 || !strings.Contains(r.stderr, "changed since approve read them, so nothing was written: run gottp approve again") {
		t.Errorf("want a refusal, got %+v", r)
	}
	if _, err := os.Stat(realFile(t, root, tArp, "expected", "edge-1.json")); !os.IsNotExist(err) {
		t.Errorf("approve wrote the approved output after the sample changed: %v", err)
	}
	if got := viewRead(t, root, tArp, "manifest.yaml"); !strings.Contains(got, "gottp_version: v0.4.0") || strings.Contains(got, "accepted:") {
		t.Errorf("approve rewrote the manifest after the sample changed:\n%s", got)
	}
	if after := treeSnapshot(t, root); len(after) != len(before) {
		t.Errorf("approve added or removed files:\nbefore %v\nafter  %v", before, after)
	}
}

// readOnly makes dir read-only for the rest of the test.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder this user can't write")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// When a file can't be written, approve and stamp say what was and wasn't
// written; every file is written before any is renamed into place, so a
// folder that refuses one file leaves every file as it was.
func TestApproveAndStampReportPartialWrites(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	readOnly(t, filepath.Join(root, arpCmd))
	before := treeSnapshot(t, root)
	r := runIn(t, root, "", "approve", "--yes", tArp)
	if r.code != 2 || !strings.Contains(r.stderr, "nothing was written (not written: "+arpExpected+", "+arpCmd+"/command.yaml, "+arpCmd+"/templates.yaml)") {
		t.Errorf("approve into a read-only folder: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("approve wrote part of an approval:\nbefore %v\nafter  %v", before, after)
	}

	released(t, "v0.6.0")
	root = testLibrary(t)
	readOnly(t, filepath.Join(root, "example-os", "commands", "show-interfaces-brief"))
	before = treeSnapshot(t, root)
	r = runIn(t, root, "", "stamp")
	if r.code != 2 || !strings.Contains(r.stderr, "stamped: none; not stamped: "+arpCmd+"/templates.yaml, example-os/commands/show-interfaces-brief/templates.yaml, other-os/commands/show-interfaces-brief/templates.yaml") {
		t.Errorf("stamp into a read-only folder: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("stamp stamped some parsers and not others:\nbefore %v\nafter  %v", before, after)
	}
}

// Approving one sample keeps the parser's stamp when another sample fails
// its test, and says why; gottp test still shows the old stamp.
func TestApproveOneSampleKeepsTheStampWhenAnotherFails(t *testing.T) {
	released(t, "v0.5.0")
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tInterfaces + "/expected/edge-2.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)})
	r := runIn(t, root, "", "approve", "--yes", tInterfaces+"/samples/edge-1")
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	if !strings.Contains(r.stdout, "The stamp is kept: the parser stays stamped by gottp v0.4.0, because not every other sample passes its test: edge-2 fails.") || !strings.Contains(r.stdout, "the stamp was kept") {
		t.Errorf("want the reason the stamp is kept:\n%s", r.stdout)
	}
	m, err := parser.ParseManifest([]byte(viewRead(t, root, tInterfaces, "manifest.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if m.Provenance.GottpVersion != "v0.4.0" || m.Provenance.Accepted != "2026-12-02T09:30:00Z" {
		t.Errorf("provenance = %+v, want gottp_version v0.4.0 kept and accepted set", m.Provenance)
	}
	if got := viewRead(t, root, tInterfaces, "expected", "edge-1.json"); got != pythonApproved {
		t.Errorf("edge-1's approved output:\n%s", got)
	}
	test := runIn(t, root, "", "test", tInterfaces)
	if !strings.Contains(test.stdout, "last stamped by gottp v0.4.0; this is gottp v0.5.0") {
		t.Errorf("gottp test must still show the stamp note:\n%s", test.stdout)
	}

	r = runIn(t, root, "", "approve", "--format", "json", "--yes", tInterfaces+"/samples/edge-1")
	if r.code != 0 || !strings.Contains(r.stdout, `"stamp_kept": "the parser stays stamped by gottp v0.4.0`) {
		t.Errorf("json: %+v", r)
	}
}

// Approving a model-made template that captures host names into a
// variable the guard doesn't know warns on stderr, by variable and kind
// and with no value, before the question; the warning doesn't block.
func TestApproveWarnsAboutUnguardedCaptures(t *testing.T) {
	released(t, "v0.5.0")
	root := labLibrary(t, modelProvenance)
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": xTmpl("[a-z0-9-]+")})
	before := treeSnapshot(t, root)
	r := runIn(t, root, "no\n", "approve", hostsDir)
	if r.code != 1 {
		t.Fatalf("want exit 1 on no, got %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("approve wrote without a yes")
	}
	w := strings.Index(r.stderr, "warning: variable hosts.x captures values that look like a hostname")
	q := strings.Index(r.stderr, "Type yes to approve")
	if w < 0 || q < 0 || w > q {
		t.Fatalf("want the warning before the question on stderr:\n%s", r.stderr)
	}
	if holdsHostName(r.stderr) {
		t.Fatalf("the warning holds a value:\n%s", r.stderr)
	}
	r = runIn(t, root, "yes\n", "approve", hostsDir)
	if r.code != 0 || !strings.Contains(r.stderr, "warning: variable hosts.x") {
		t.Fatalf("the warning blocked the approval, or wasn't shown: %+v", r)
	}

	// A tag silences it.
	root = labLibrary(t, modelProvenance)
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": xTmpl("[a-z0-9-]+")})
	m := viewRead(t, root, hostsDir, "manifest.yaml")
	writeTree(t, root, map[string]string{hostsDir + "/manifest.yaml": strings.Replace(m, "samples:\n", "sensitive:\n  x: hostname\nsamples:\n", 1)})
	if r := runIn(t, root, "no\n", "approve", hostsDir); strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, "Type yes") {
		t.Fatalf("a tagged variable still warns: %+v", r)
	}

	// A person-made template doesn't warn.
	root = labLibrary(t, "  generator: human\n")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": xTmpl("[a-z0-9-]+")})
	if r := runIn(t, root, "no\n", "approve", hostsDir); strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, "Type yes") {
		t.Fatalf("a person-made template warns: %+v", r)
	}
}
