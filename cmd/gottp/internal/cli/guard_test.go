package cli_test

import (
	"encoding/json"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

const gSample = tInterfaces + "/samples/edge-1.txt"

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
	if !strings.Contains(r.stdout, "BLOCK "+gSample+":1:7 ipv4") {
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
	if r.code != 3 || !strings.Contains(r.stdout, gSample+":1:7") || !strings.Contains(r.stdout, "example-os/notes.md:1:6") {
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
	got, err := os.ReadFile(filepath.Join(root, tInterfaces, "guard.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := `format_version: 1
accepted:
  - value: 10.0.3.77
    kind: ipv4
    scope: samples/edge-1.txt
    reason: lab address
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
  - value: 10.0.3.78
    kind: ipv4
    scope: samples/edge-1.txt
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
	b, _ := os.ReadFile(filepath.Join(root, tInterfaces, "guard.yaml"))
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
		if r.code != 3 || !strings.Contains(r.stdout, tInterfaces+"/samples/.raw-capture.txt:1:21 ipv4") ||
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

// The CLI prints no JSON carrying failure reports except through the
// guard: a function that gets a result holding them (library.Test, a
// parser's Parse or Check) prints JSON with guardedJSON, never e.json.
func TestNoUnguardedJSON(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := goparser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			var producer, plain, guarded bool
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg := ""
				if id, ok := sel.X.(*ast.Ident); ok {
					pkg = id.Name
				}
				switch sel.Sel.Name {
				case "Test":
					producer = producer || pkg == "library"
				case "Check", "Parse":
					// A parser's, not time.Parse or a flag set's.
					producer = producer || (pkg != "time" && pkg != "fs" && pkg != "fl" && pkg != "url" && pkg != "netip")
				case "json":
					plain = true
				case "guardedJSON":
					guarded = true
				}
				return true
			})
			if producer && plain {
				t.Errorf("%s: %s prints JSON with e.json next to a result that carries failure reports", name, fd.Name.Name)
			}
			if producer && guarded {
				checked++
			}
		}
	}
	if checked < 2 {
		t.Fatalf("found %d commands printing failure reports through guardedJSON, want gottp test and gottp parse", checked)
	}
}
