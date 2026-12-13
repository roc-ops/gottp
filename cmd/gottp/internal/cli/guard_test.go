package cli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
)

const gSample = tInterfaces + "/samples/edge-1.txt"

// gSampleReal is gSample's file in the library.
const gSampleReal = "example-os/commands/show-interfaces-brief/samples/1-2-3-a/edge-1.txt"

// hermeticGit makes git ignore the machine's and user's configuration, so
// tests never depend on them.
func hermeticGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// A git hook or a parent repository's environment must not point the
	// tests' git at another repository.
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Fixture Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "author@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "author@example.com")
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// runGuardCmd runs a command and checks it wrote nothing in root.
func runNoWrite(t *testing.T, root string, args ...string) result {
	t.Helper()
	before := treeSnapshot(t, root)
	r := run(t, root, args...)
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("gottp %v changed the library:\nbefore %v\nafter  %v", args, before, after)
	}
	return r
}

func TestGuardCleanLibraryExit0(t *testing.T) {
	root := testLibrary(t)
	r := runNoWrite(t, root, "guard")
	if r.code != 0 || !strings.Contains(r.stdout, "passes the library") {
		t.Fatalf("guard: %+v", r)
	}
}

func TestGuardBlocksExit3WithMaskedFindings(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: "Gi0/0 10.0.3.77 up\nGi0/1 198.51.100.2 down\n"})
	r := runNoWrite(t, root, "guard")
	if r.code != 3 {
		t.Fatalf("exit %d, want 3: %+v", r.code, r)
	}
	if !strings.Contains(r.stdout, "BLOCK "+gSampleReal+":1:7 ipv4") {
		t.Fatalf("finding not listed with file, line, column and kind:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, "10.0.3.77") {
		t.Fatalf("the value is echoed in full:\n%s", r.stdout)
	}
	r = runNoWrite(t, root, "guard", "--format", "json")
	if r.code != 3 {
		t.Fatalf("json exit %d", r.code)
	}
	var doc any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Fatalf("guard JSON doesn't fit the result schema: %v\n%s", err, r.stdout)
	}
	var res guard.Result
	json.Unmarshal([]byte(r.stdout), &res)
	if res.Kind != "guard" || res.LibraryID != libraryID(t, root) || res.LibraryDigest != digestOf(t, root) || len(res.Findings) != 1 {
		t.Fatalf("result: %+v", res)
	}
	if strings.Contains(r.stdout, "10.0.3.77") {
		t.Fatal("the JSON holds the value")
	}
	// A path selection that leaves the sample out passes.
	if r := runNoWrite(t, root, "guard", tArp); r.code != 0 {
		t.Fatalf("selection: %+v", r)
	}
}

// --staged scans exactly what git's index holds.
func TestGuardStagedScansOnlyStagedContent(t *testing.T) {
	hermeticGit(t)
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	// The library sits in a subfolder of the repository.
	root := filepath.Join(repo, "parsers", "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := map[string]string{"example-os/platform.yaml": "platform: Example OS\n"}
	for k, v := range testParserFiles(tInterfaces, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "edge-1") {
		files[k] = v
	}
	writeTree(t, root, files)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "clean library")

	if r := runNoWrite(t, root, "guard", "--staged"); r.code != 0 {
		t.Fatalf("clean index: %+v", r)
	}
	// Unstaged and untracked findings don't count.
	writeTree(t, root, map[string]string{
		gSample:               "Gi0/0 10.0.3.77 up\nGi0/1 198.51.100.2 down\n",
		"example-os/notes.md": "peer 10.0.3.78\n",
	})
	if r := runNoWrite(t, root, "guard", "--staged"); r.code != 0 || !strings.Contains(r.stdout, "passes the staged files") {
		t.Fatalf("unstaged findings blocked --staged: %+v", r)
	}
	if r := runNoWrite(t, root, "guard"); r.code != 3 {
		t.Fatalf("the working folder has findings: %+v", r)
	}
	// Staged findings do, even after the working folder is cleaned again.
	git(t, repo, "add", "-A")
	writeTree(t, root, map[string]string{gSample: testSample})
	os.Remove(filepath.Join(root, "example-os", "notes.md"))
	r := runNoWrite(t, root, "guard", "--staged")
	if r.code != 3 || !strings.Contains(r.stdout, gSampleReal+":1:7") || !strings.Contains(r.stdout, "example-os/notes.md:1:6") {
		t.Fatalf("staged findings not blocked: %+v", r)
	}
	if r := runNoWrite(t, root, "guard"); r.code != 0 {
		t.Fatalf("clean working folder: %+v", r)
	}
	// Outside a repository, --staged is an invocation error.
	if r := run(t, testLibrary(t), "guard", "--staged"); r.code != 2 {
		t.Fatalf("--staged outside git: %+v", r)
	}
}

func TestGuardAcceptWritesDeterministicGuardYAML(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: "Gi0/0 10.0.3.77 up\nGi0/1 10.0.3.78 down\n"})
	accept := func(value string, extra ...string) result {
		args := append([]string{"guard", "accept", gSample, "--value", value, "--kind", "ipv4", "--reason", "lab address", "--by", "Test Person", "--at", "2026-12-02T10:00:00Z"}, extra...)
		return run(t, root, args...)
	}
	// --dry-run writes nothing.
	if r := runNoWrite(t, root, "guard", "accept", gSample, "--value", "10.0.3.78", "--kind", "ipv4", "--reason", "lab", "--by", "Test Person", "--dry-run"); r.code != 0 || !strings.Contains(r.stdout, "would write") {
		t.Fatalf("dry run: %+v", r)
	}
	if r := accept("10.0.3.78"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	if r := accept("10.0.3.77"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	got, err := os.ReadFile(realFile(t, root, tInterfaces, "guard.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := `format_version: 1
accepted:
  - value: 10.0.3.77
    kind: ipv4
    scope: samples/1-2-3-a/edge-1.txt
    reason: lab address
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
  - value: 10.0.3.78
    kind: ipv4
    scope: samples/1-2-3-a/edge-1.txt
    reason: lab address
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
`
	if string(got) != want {
		t.Fatalf("guard.yaml:\n%s\nwant:\n%s", got, want)
	}
	if r := runNoWrite(t, root, "guard"); r.code != 0 {
		t.Fatalf("after accepting: %+v", r)
	}
	// The loader takes guard.yaml (the run fails only its compare).
	if r := runTest(t, root); r.code != 1 || r.stderr != "" {
		t.Fatalf("the library with guard.yaml doesn't load: %+v", r)
	}
	// A repeat is refused and changes nothing.
	if r := runNoWrite(t, root, "guard", "accept", gSample, "--value", "10.0.3.77", "--kind", "ipv4", "--reason", "again", "--by", "Test Person"); r.code != 2 || !strings.Contains(r.stderr, "already") {
		t.Fatalf("repeat: %+v", r)
	}
	// Library scope writes the root guard.yaml.
	if r := accept("10.0.3.77", "--scope", "library"); r.code != 0 {
		t.Fatalf("library scope: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "guard.yaml")); !strings.Contains(string(b), "scope: library") {
		t.Fatalf("root guard.yaml: %s", b)
	}
}

// Who accepted defaults to git config user.name; without it, --by is
// needed.
func TestGuardAcceptByFromGit(t *testing.T) {
	hermeticGit(t)
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: "Gi0/0 10.0.3.77 up\n"})
	args := []string{"guard", "accept", gSample, "--value", "10.0.3.77", "--kind", "ipv4", "--reason", "lab"}
	if r := runNoWrite(t, root, args...); r.code != 2 || !strings.Contains(r.stderr, "--by") {
		t.Fatalf("no git, no --by: %+v", r)
	}
	git(t, root, "init", "-q")
	if r := runNoWrite(t, root, args...); r.code != 2 {
		t.Fatalf("git without user.name: %+v", r)
	}
	git(t, root, "config", "user.name", "Repo Person")
	if r := run(t, root, args...); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	b, _ := os.ReadFile(realFile(t, root, tInterfaces, "guard.yaml"))
	if !strings.Contains(string(b), "accepted_by: Repo Person") {
		t.Fatalf("guard.yaml: %s", b)
	}
}

func TestGuardAcceptErrors(t *testing.T) {
	root := testLibrary(t)
	for _, args := range [][]string{
		{"guard", "accept"},
		{"guard", "accept", gSample, "--kind", "ipv4", "--reason", "r", "--by", "A"},
		{"guard", "accept", gSample, "--value", "x", "--kind", "ip", "--reason", "r", "--by", "A"},
		{"guard", "accept", gSample, "--value", "x", "--kind", "ipv4", "--by", "A"},
		{"guard", "accept", gSample, "--value", "x", "--kind", "ipv4", "--reason", "r", "--by", "A", "--scope", "world"},
		{"guard", "accept", "../outside.txt", "--value", "x", "--kind", "ipv4", "--reason", "r", "--by", "A"},
		{"guard", "accept", tInterfaces + "/samples/none.txt", "--value", "x", "--kind", "ipv4", "--reason", "r", "--by", "A"},
		{"guard", "accept", gSample, "--value", "x", "--kind", "ipv4", "--reason", "r", "--by", "A", "--at", "today"},
	} {
		if r := runNoWrite(t, root, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2 (%+v)", args, r.code, r)
		}
	}
}

// gottp test --reports writes failure reports only through the guard.
func TestTestReportsThroughTheGuard(t *testing.T) {
	root := testLibrary(t)
	// A compare failure whose sample holds a value the guard flags.
	writeTree(t, root, map[string]string{gSample: "Gi0/0 10.0.3.77 up\nGi0/1 198.51.100.2 down\n"})
	out := filepath.Join(t.TempDir(), "reports.json")
	r := runTest(t, root, "--reports", out)
	if r.code != 3 || !strings.Contains(r.stderr, "nothing was written") || !strings.Contains(r.stderr, "BLOCK reports.json:") {
		t.Fatalf("want exit 3: %+v", r)
	}
	if strings.Contains(r.stderr, "10.0.3.77") {
		t.Fatalf("the block echoes the value: %s", r.stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("blocked reports were written")
	}
	// Accepted for the sample, the reports are written; the run still
	// fails its check (exit 1).
	if r := run(t, root, "guard", "accept", gSample, "--value", "10.0.3.77", "--kind", "ipv4", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	r = runTest(t, root, "--reports", out)
	if r.code != 1 {
		t.Fatalf("want exit 1 after accepting: %+v", r)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var reports []map[string]any
	if err := json.Unmarshal(data, &reports); err != nil || len(reports) != 1 || reports[0]["kind"] != "failure-report" {
		t.Fatalf("reports file: %v %s", err, data)
	}
	// Never overwrites, and never writes inside the library.
	if r := runTest(t, root, "--reports", out); r.code != 2 || !strings.Contains(r.stderr, "overwrite") {
		t.Fatalf("overwrite: %+v", r)
	}
	if r := runTest(t, root, "--reports", filepath.Join(root, "reports.json")); r.code != 2 {
		t.Fatalf("inside the library: %+v", r)
	}
}

// JSON output that carries failure reports goes through the sample guard:
// on a block it is the guard's result (masked), with exit 3. The text view
// isn't guarded.
func TestJSONWithFailureReportsIsGuarded(t *testing.T) {
	const value = "10.0.3.77"
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: "Gi0/0 " + value + " up\nGi0/1 198.51.100.2 down\n"})
	checkBlocked := func(name string, r result) {
		t.Helper()
		if r.code != 3 {
			t.Fatalf("%s: exit %d, want 3: %+v", name, r.code, r)
		}
		if strings.Contains(r.stdout+r.stderr, value) {
			t.Fatalf("%s: the value is printed:\n%s\n%s", name, r.stdout, r.stderr)
		}
		var res guard.Result
		if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res.Kind != "guard" || res.Passed || len(res.Findings) == 0 {
			t.Fatalf("%s: stdout isn't the guard's result: %v\n%s", name, err, r.stdout)
		}
		var doc any
		json.Unmarshal([]byte(r.stdout), &doc)
		if err := testResultSchema(t).Validate(doc); err != nil {
			t.Fatalf("%s: guard JSON doesn't fit the result schema: %v", name, err)
		}
	}
	checkBlocked("test", runTest(t, root, "--format", "json"))

	// gottp parse of a sample file outside the library.
	outside := filepath.Join(t.TempDir(), "edge-9.txt")
	if err := os.WriteFile(outside, []byte("Gi0/0 "+value+" up\nTotal: 1 interface\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkBlocked("parse", runNoWrite(t, root, "parse", "--format", "json", tInterfaces, outside))

	// The text view is local display: exit 1, not guarded.
	if r := runTest(t, root); r.code != 1 {
		t.Fatalf("text view: %+v", r)
	}
	// Accepted, the JSON is the test result again (exit 1, a failure).
	if r := run(t, root, "guard", "accept", gSample, "--value", value, "--kind", "ipv4", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	r := runTest(t, root, "--format", "json")
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil || r.code != 1 || doc["kind"] == "guard" {
		t.Fatalf("accepted: %+v", r)
	}
}

// Dotfiles are scanned, in the working folder and with --staged.
func TestGuardScansDotfiles(t *testing.T) {
	hermeticGit(t)
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	root := filepath.Join(repo, "lib")
	if r := run(t, repo, "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := map[string]string{"example-os/platform.yaml": "platform: Example OS\n"}
	for k, v := range testParserFiles(tInterfaces, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "edge-1") {
		files[k] = v
	}
	files[tInterfaces+"/samples/.raw-capture.txt"] = "hostname core-rtr-1 10.1.2.3\n"
	files[".notes"] = "core 10.9.9.9 secret hunter2\n"
	writeTree(t, root, files)
	for _, args := range [][]string{{"guard"}, {"guard", "--staged"}} {
		if args[len(args)-1] == "--staged" {
			git(t, repo, "add", "-A")
		}
		r := runNoWrite(t, root, args...)
		if r.code != 3 || !strings.Contains(r.stdout, "example-os/commands/show-interfaces-brief/samples/1-2-3-a/.raw-capture.txt:1:21 ipv4") ||
			!strings.Contains(r.stdout, ".notes:1:6 ipv4") || !strings.Contains(r.stdout, ".notes:1:22 secret") {
			t.Fatalf("%v: %+v", args, r)
		}
		if strings.Contains(r.stdout, "hunter2") || strings.Contains(r.stdout, "10.9.9.9") {
			t.Fatalf("%v: values printed: %s", args, r.stdout)
		}
	}
}

// --staged reads the library's folder as a literal path: a folder named
// like a pathspec pattern doesn't pull in other files.
func TestGuardStagedLiteralPathspec(t *testing.T) {
	hermeticGit(t)
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	root := filepath.Join(repo, "lib*")
	if r := run(t, repo, "init", "--name", "example-parsers", "lib*"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	writeTree(t, filepath.Join(repo, "libx"), map[string]string{"notes.txt": "peer 10.0.3.9\n"})
	git(t, repo, "add", "-A")
	if r := runNoWrite(t, root, "guard", "--staged"); r.code != 0 {
		t.Fatalf("a file outside the library was scanned: %+v", r)
	}
}

// gottp approve and gottp stamp print their JSON through the guard: their
// results carry failure reports.
func TestApproveAndStampJSONGuarded(t *testing.T) {
	const value = "10.0.3.77"
	root := testLibrary(t)
	writeTree(t, root, map[string]string{gSample: "Gi0/0 " + value + " up\nTotal " + value + " zz\n"})
	for _, args := range [][]string{
		{"stamp", "--dry-run", "--format", "json"},
		{"approve", "--dry-run", "--format", "json", tInterfaces},
	} {
		r := runNoWrite(t, root, args...)
		if r.code != 3 {
			t.Fatalf("%v: exit %d, want 3: %+v", args, r.code, r)
		}
		if strings.Contains(r.stdout+r.stderr, value) {
			t.Fatalf("%v: the value is printed:\n%s\n%s", args, r.stdout, r.stderr)
		}
		var res guard.Result
		if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res.Kind != "guard" || res.Passed {
			t.Fatalf("%v: stdout isn't the guard's result: %v\n%s", args, err, r.stdout)
		}
	}
}

// The guard checks the exact JSON printed, not only its failure reports: a
// problem message quoting a manifest's text is masked too.
func TestJSONOutputGuardedWhole(t *testing.T) {
	const value = "10.0.3.99"
	root := testLibrary(t)
	cfg := "example-os/commands/show-interfaces-brief/command.yaml"
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, map[string]string{cfg: string(data) + value + ": x\n"})
	r := runTest(t, root, "--format", "json")
	if r.code != 3 {
		t.Fatalf("exit %d, want 3: %+v", r.code, r)
	}
	if strings.Contains(r.stdout+r.stderr, value) {
		t.Fatalf("the value is printed:\n%s\n%s", r.stdout, r.stderr)
	}
	var res guard.Result
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res.Kind != "guard" || len(res.Findings) == 0 || res.Findings[0].Preview != guard.Preview(value) {
		t.Fatalf("stdout isn't the guard's masked result: %v\n%s", err, r.stdout)
	}
	// gottp guard masks it the same way.
	g := runNoWrite(t, root, "guard")
	if g.code != 3 || strings.Contains(g.stdout+g.stderr, value) || !strings.Contains(g.stdout, guard.Preview(value)) {
		t.Fatalf("gottp guard: %+v", g)
	}
}

// A value in a file's name is flagged against the path, masked.
func TestGuardFlagsFileNames(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{"notes/core-10.0.3.9.txt": "clean\n", "notes/rtr1.corp-internal.zz.txt": "clean\n"})
	r := runNoWrite(t, root, "guard")
	if r.code != 3 || strings.Contains(r.stdout, "10.0.3.9") || strings.Contains(r.stdout, "corp-internal") ||
		!strings.Contains(r.stdout, "(name)") {
		t.Fatalf("%+v", r)
	}
}

// --staged works from a pre-commit hook in a linked worktree, where git
// exports GIT_DIR: the library folder is not taken for the repository's
// top.
func TestGuardStagedLinkedWorktreeHook(t *testing.T) {
	hermeticGit(t)
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	if r := run(t, repo, "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := map[string]string{"example-os/platform.yaml": "platform: Example OS\n"}
	for k, v := range testParserFiles(tInterfaces, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "edge-1") {
		files[k] = v
	}
	writeTree(t, filepath.Join(repo, "lib"), files)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "clean library")
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "worktree", "add", "-q", wt)
	root := filepath.Join(wt, "lib")
	writeTree(t, root, map[string]string{gSample: "Gi0/0 10.0.3.77 up\nGi0/1 198.51.100.2 down\n"})
	git(t, wt, "add", "-A")

	// What git exports to a hook in the linked worktree.
	gitDir, err := exec.Command("git", "-C", wt, "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSpace(string(gitDir))
	t.Setenv("GIT_DIR", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, "index"))
	for _, cwd := range []string{wt, root} {
		r := runNoWrite(t, cwd, "guard", "--staged", "--library", root)
		if r.code != 3 || !strings.HasPrefix(r.stdout, "BLOCK "+gSampleReal+":1:7 ipv4") || strings.Count(r.stdout, "BLOCK ") != 1 {
			t.Fatalf("from %s: %+v", cwd, r)
		}
	}
}

// #531: a capture's prompt names its device: plain gottp guard flags it as
// a host name, plain gottp mcp withholds the parser, and a guard.yaml
// acceptance clears both.
func TestPromptDeviceNameBlocksPlainExports(t *testing.T) {
	root := multiInputLibrary(t)
	capture := realFile(t, root, filepath.FromSlash(miParser), "samples", "edge-1", "version.txt")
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
	appendView(t, root, viewPath(miParser, "manifest.yaml"), "sensitive:\n  ver.dev: hostname\n")
	for _, f := range []string{"samples/edge-1/version.txt", "expected/edge-1.json"} {
		if r := run(t, root, "guard", "accept", miParser+"/"+f, "--value", "lab-rtr-alpha", "--kind", "hostname", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
			t.Fatalf("accept %s: %+v", f, r)
		}
	}
	if r := run(t, root, "guard"); r.code != 0 {
		t.Fatalf("gottp guard with the samples' findings accepted: %+v", r)
	}
	appendView(t, root, viewPath(miParser, "template.ttp"), "<doc>\nCaptured on LAB-RTR-ALPHA.\n</doc>\n")
	r := run(t, root, "guard")
	if r.code == 0 || !strings.Contains(r.stdout, "templates/1.ttp") || strings.Contains(strings.ToLower(r.stdout+r.stderr), "lab-rtr-alpha") {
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

// #507 round 2: a schema line "password: <value>" or "password:<value>"
// isn't a YANG extension statement (its prefix isn't declared), so gottp
// guard and a read_parser reply find the value; a declared extension is
// still syntax.
func TestGuardSchemaColonWordIsPlainText(t *testing.T) {
	const head = "module example-os-1-2-3-a-show-interfaces-brief {\n  yang-version 1.1;\n  namespace \"urn:example:sib\";\n  prefix sib;\n  import example-ext { prefix ext; }\n"
	for _, line := range []string{"  password: hunter2Secret\n", "  password:hunter2Secret\n", "  password: hunter2Secret;\n"} {
		root := testLibrary(t)
		writeTree(t, root, map[string]string{tInterfaces + "/schema.yang": head + line + "}\n"})
		r := runNoWrite(t, root, "guard")
		if r.code != 3 || !strings.Contains(r.stdout, "BLOCK example-os/commands/show-interfaces-brief/schema/1.yang:6:") || !strings.Contains(r.stdout, "secret") {
			t.Errorf("%q: guard exit %d:\n%s", line, r.code, r.stdout)
		}
		if strings.Contains(r.stdout+r.stderr, "hunter2Secret") {
			t.Errorf("%q: the value is echoed:\n%s", line, r.stdout)
		}
		cs := connect(t, cli.MCPConfig{Library: root})
		rp := call(t, cs, "read_parser", map[string]any{"parser": tInterfaces})
		if !rp.isError || !strings.HasPrefix(rp.text, mcpserver.GuardBlockMessage) || strings.Contains(rp.text, "hunter2Secret") {
			t.Errorf("%q: read_parser not blocked:\n%s", line, rp.text)
		}
	}
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tInterfaces + "/schema.yang": head + "  ext:secret-hint password;\n  sib:key-name key;\n}\n"})
	if r := runNoWrite(t, root, "guard"); r.code != 0 {
		t.Errorf("declared extensions blocked: %+v", r)
	}
	rp := call(t, connect(t, cli.MCPConfig{Library: root}), "read_parser", map[string]any{"parser": tInterfaces})
	if rp.isError {
		t.Errorf("read_parser of declared extensions blocked:\n%s", rp.text)
	}
}
