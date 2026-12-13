package cli_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

// bundleCLILibrary is testLibrary with a schema inferred for each parser,
// so every parser goes in a bundle.
func bundleCLILibrary(t *testing.T) string {
	t.Helper()
	root := testLibrary(t)
	for _, id := range []string{tArp, tInterfaces, tOther} {
		if r := run(t, root, "schema", "infer", "--revision", "2026-11-01", id); r.code != 0 {
			t.Fatalf("infer %s: %+v", id, r)
		}
	}
	if r := run(t, root, "test"); r.code != 0 {
		t.Fatalf("the library should pass: %+v", r)
	}
	return root
}

// runExport runs gottp export bundle with a fixed clock and checks it
// wrote nothing in the library.
func runExport(t *testing.T, root string, args ...string) result {
	t.Helper()
	before := treeSnapshot(t, root)
	r := runIn(t, root, "", append([]string{"export", "bundle"}, args...)...)
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("gottp export bundle changed the library:\nbefore %v\nafter  %v", before, after)
	}
	return r
}

func TestExportBundleWritesOutsideTheLibrary(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	got := listTree(t, out)
	want := []string{
		".", "example-os", "example-os/bundle.yaml", "example-os/templates", "example-os/templates/example-os",
		"example-os/templates/example-os/1-2-3-a", "example-os/templates/example-os/1-2-3-a/show-arp.ttp",
		"example-os/templates/example-os/1-2-3-a/show-interfaces-brief.ttp", "example-os/versions", "example-os/versions/1-2-3-a.json",
		"example-os/yang", "example-os/yang/example-os-show-arp@2026-12-02.yang", "example-os/yang/example-os-show-interfaces-brief@2026-12-02.yang",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("out:\n got %q\nwant %q", got, want)
	}
	if !strings.Contains(r.stdout, "  module example-os-show-arp: 1 revision\n    revision 2026-12-02 (1.0.0): 1-2-3-a\n") ||
		!strings.Contains(r.stdout, "  version list versions/1-2-3-a.json: software version 1.2(3)A, 2 modules\n") || !strings.Contains(r.stdout, "proved 2 parsers") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if bm := readFile(t, filepath.Join(out, "example-os", "bundle.yaml")); !strings.Contains(bm, "gottp_version: v0.5.0\n") {
		t.Errorf("bundle.yaml:\n%s", bm)
	}

	// The same library gives the same bytes; exporting over the previous
	// bundle replaces it with itself.
	first := treeSnapshot(t, out)
	if r := runExport(t, root, "--out", out, "example-os"); r.code != 0 {
		t.Fatalf("second export: %+v", r)
	}
	if again := treeSnapshot(t, out); !reflect.DeepEqual(first, again) {
		t.Fatalf("a second export differs:\n%v\n%v", first, again)
	}

	// Removing a command removes its module and files from the bundle.
	removeParser(t, root, tArp)
	r = runExport(t, root, "--out", out, "example-os")
	if r.code != 0 {
		t.Fatalf("export after a removal: %+v", r)
	}
	if !strings.Contains(r.stdout, "removed "+filepath.Join(out, "example-os", "yang", "example-os-show-arp@2026-12-02.yang")) ||
		!strings.Contains(r.stdout, "  module example-os-show-interfaces-brief: 1 revision\n") ||
		!strings.Contains(r.stdout, "modules removed since the previous bundle: example-os-show-arp") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	for _, gone := range []string{"example-os/yang/example-os-show-arp@2026-12-02.yang", "example-os/templates/example-os/1-2-3-a/show-arp.ttp"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("%s should be gone: %v", gone, err)
		}
	}
}

func TestExportBundleJSON(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--format", "json", "--out", out, "example-os", "other-os/")
	if r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	var res library.BundleResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if res.Kind != "bundle" || !res.Passed || len(res.Platforms) != 2 || len(res.Proof) != 3 || res.LibraryID == "" {
		t.Errorf("result: %s", r.stdout)
	}
}

func TestExportBundleDryRunWritesNothing(t *testing.T) {
	root := bundleCLILibrary(t) // a development build may dry-run
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--dry-run", "--out", out, "example-os")
	if r.code != 0 || !strings.Contains(r.stdout, "would write "+filepath.Join(out, "example-os", "bundle.yaml")) {
		t.Fatalf("dry run: %+v", r)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("a dry run created %s", out)
	}
	r = runExport(t, root, "--out", out, "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "development build") {
		t.Errorf("a development build should refuse: %+v", r)
	}
}

func TestExportBundleRefusesToWriteInsideTheLibrary(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "example-os"), link); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{
		filepath.Join(root, "bundles"), // inside
		root,                           // the library itself
		filepath.Join(link, "out"),     // inside, through a symlink
	} {
		r := runExport(t, root, "--out", out, "example-os")
		if r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
			t.Errorf("--out %s: want exit 2 refusing, got %+v", out, r)
		}
	}
	// A bundle folder that would hold the library.
	parent := filepath.Dir(root)
	lib2 := filepath.Join(parent, "example-os")
	if err := os.Rename(root, lib2); err != nil {
		t.Fatal(err)
	}
	r := runExport(t, lib2, "--out", parent, "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "would hold the library") {
		t.Errorf("want exit 2 refusing, got %+v", r)
	}
	// --out is required.
	if r := runExport(t, lib2, "example-os"); r.code != 2 || !strings.Contains(r.stderr, "--out is required") {
		t.Errorf("no --out: %+v", r)
	}
}

func TestExportBundleRefusesAFolderThatIsNotABundle(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	out := t.TempDir()
	writeTree(t, out, map[string]string{"example-os/notes.txt": "mine\n"})
	before := treeSnapshot(t, out)
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "isn't a previous bundle") {
		t.Fatalf("want exit 2, got %+v", r)
	}
	if after := treeSnapshot(t, out); !reflect.DeepEqual(before, after) {
		t.Errorf("the refusal wrote: %v", after)
	}
}

func TestExportBundleProofFailureExits1(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	writeTree(t, root, map[string]string{tArp + "/expected/edge-1.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)})
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 1 || !strings.Contains(r.stdout, "FAIL "+tArp+" (against the bundle)") || !strings.Contains(r.stdout, "output-mismatch") {
		t.Fatalf("want exit 1 with the proof failure, got %+v", r)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("a failed proof wrote %s", out)
	}
	// JSON carries the failure reports, so it goes through the guard.
	r = runExport(t, root, "--format", "json", "--out", out, "example-os")
	var res library.BundleResult
	if r.code != 1 || json.Unmarshal([]byte(r.stdout), &res) != nil || res.Passed || len(res.Proof) != 2 {
		t.Fatalf("json: %+v", r)
	}
}

func TestExportBundleGuardBlockExits3(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	schema := realFile(t, root, filepath.FromSlash(tArp), "schema.yang")
	s := readFile(t, schema)
	s = strings.Replace(s, "  container show-arp {\n", "  container show-arp {\n    description \"seen on edge 10.20.30.40\";\n", 1)
	writeTree(t, root, map[string]string{tArp + "/schema.yang": s})
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 3 || !strings.Contains(r.stdout, "BLOCK example-os/yang/example-os-show-arp@2026-12-02.yang:") || strings.Contains(r.stdout, "10.20.30.40") {
		t.Fatalf("want exit 3 with masked findings, got %+v", r)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("a guard block wrote %s", out)
	}
	r = runExport(t, root, "--format", "json", "--out", out, "example-os")
	if r.code != 3 || !strings.Contains(r.stdout, `"kind": "guard"`) || strings.Contains(r.stdout, "10.20.30.40") {
		t.Fatalf("json: want exit 3 with the guard result, got %+v", r)
	}
}

func TestExportBundleInvocationErrors(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	out := filepath.Join(t.TempDir(), "bundles")
	for _, args := range [][]string{
		{"--out", out},            // no platform
		{"--out", out, "nope"},    // no such platform
		{"--out", out, "--bogus"}, // unknown flag
	} {
		if r := runExport(t, root, args...); r.code != 2 {
			t.Errorf("%v: want exit 2, got %+v", args, r)
		}
	}
	if r := runIn(t, root, "", "export"); r.code != 2 {
		t.Errorf("no subcommand: %+v", r)
	}
	if r := run(t, t.TempDir(), "help"); !strings.Contains(r.stdout, "  export ") || !library.IsPersonStep("export bundle") {
		t.Errorf("help must list export, a person step:\n%s", r.stdout)
	}
}

// A bundle warning is printed on stderr and doesn't stop the export.
func TestExportBundlePrintsWarnings(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	schema := realFile(t, root, filepath.FromSlash(tArp), "schema.yang")
	s := strings.Replace(readFile(t, schema), "\n  revision ", "\n  description \"ARP on 1.2(3)A\";\n\n  revision ", 1)
	writeTree(t, root, map[string]string{tArp + "/schema.yang": s})
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 0 || !strings.Contains(r.stderr, "warning: "+tArp+`/schema.yang: the description of module example-os-show-arp names software version "1.2(3)A"`) {
		t.Fatalf("want a warning on stderr and exit 0, got %+v", r)
	}
}

// With --format json the output is guarded before anything is written: a
// blocked JSON output exits 3 and writes no file.
func TestExportBundleJSONBlockWritesNothing(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	undo := cli.SetCheckOutput(func(fs.FS, string, []byte) (*guard.Result, error) {
		res := &guard.Result{}
		return res, &guard.Blocked{Result: res}
	})
	defer undo()
	out := filepath.Join(t.TempDir(), "bundles")
	r := runExport(t, root, "--format", "json", "--out", out, "example-os")
	if r.code != 3 || !strings.Contains(r.stderr, "nothing was written") {
		t.Errorf("want exit 3 and nothing written, got %+v", r)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("a blocked JSON output wrote %s", out)
	}
}

func TestExportBundleRefusesTheLibraryUnderAnotherCase(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	parent, base := filepath.Dir(root), filepath.Base(root)
	upper := filepath.Join(parent, strings.ToUpper(base))
	ri, err1 := os.Stat(root)
	ui, err2 := os.Stat(upper)
	if err1 != nil || err2 != nil || !os.SameFile(ri, ui) {
		t.Skip("the filesystem is case-sensitive: the upper-cased name is another folder")
	}
	before := treeSnapshot(t, parent)
	r := runExport(t, root, "--out", filepath.Join(upper, "out"), "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
		t.Fatalf("want exit 2 refusing, got %+v", r)
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Errorf("the refusal wrote:\nbefore %v\nafter  %v", before, after)
	}

	// The bundle folder would hold the library, named in another case.
	lib2 := filepath.Join(parent, "example-os")
	if err := os.Rename(root, lib2); err != nil {
		t.Fatal(err)
	}
	upperParent := filepath.Join(filepath.Dir(parent), strings.ToUpper(filepath.Base(parent)))
	before = treeSnapshot(t, parent)
	r = runExport(t, lib2, "--out", upperParent, "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "would hold the library") {
		t.Errorf("want exit 2 refusing, got %+v", r)
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Errorf("the refusal wrote:\nbefore %v\nafter  %v", before, after)
	}
}

func TestExportBundleRemovesOnlyWhatThePreviousBundleListed(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	out := filepath.Join(t.TempDir(), "bundles")
	if r := runExport(t, root, "--out", out, "example-os"); r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	writeTree(t, out, map[string]string{"example-os/yang/my-notes.yang": "// mine\n"})
	if err := os.Mkdir(filepath.Join(out, "example-os", "keep-me"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, out)
	r := runExport(t, root, "--out", out, "example-os")
	if r.code != 2 || !strings.Contains(r.stderr, "yang/my-notes.yang") || !strings.Contains(r.stderr, "previous bundle's bundle.yaml doesn't list") {
		t.Fatalf("want exit 2 refusing, got %+v", r)
	}
	if after := treeSnapshot(t, out); !reflect.DeepEqual(before, after) {
		t.Errorf("the refusal changed the folder:\nbefore %v\nafter  %v", before, after)
	}

	// With only the empty folder of the person's left, a removal keeps
	// it and removes the folders the old bundle had.
	if err := os.Remove(filepath.Join(out, "example-os", "yang", "my-notes.yang")); err != nil {
		t.Fatal(err)
	}
	removeParser(t, root, tArp)
	removeParser(t, root, tInterfaces)
	if r := runExport(t, root, "--out", out, "example-os"); r.code != 0 {
		t.Fatalf("export after removing every command: %+v", r)
	}
	if fi, err := os.Stat(filepath.Join(out, "example-os", "keep-me")); err != nil || !fi.IsDir() {
		t.Errorf("keep-me should be kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "example-os", "templates")); !os.IsNotExist(err) {
		t.Errorf("the old bundle's templates folder should be gone: %v", err)
	}
}

func TestExportBundleValidatesPlatformNames(t *testing.T) {
	released(t, "v0.5.0")
	root := bundleCLILibrary(t)
	tmp := t.TempDir()
	out := filepath.Join(tmp, "bundles")
	// A sibling of out holding a bundle.yaml that would fail to parse if
	// it were read.
	writeTree(t, tmp, map[string]string{"sibling/bundle.yaml": "not: [a bundle\n", "sibling/x.txt": "x\n"})
	before := treeSnapshot(t, tmp)
	for _, p := range []string{"../sibling", "example-os/../../sibling", "/abs", "Example OS", "."} {
		r := runExport(t, root, "--out", out, p)
		if r.code != 2 || !strings.Contains(r.stderr, "is not a platform folder name") {
			t.Errorf("%q: want exit 2 with a clear message, got %+v", p, r)
		}
	}
	if after := treeSnapshot(t, tmp); !reflect.DeepEqual(before, after) {
		t.Errorf("wrote: %v", after)
	}

	// The same platform named twice is exported once.
	r := runExport(t, root, "--out", out, "example-os", "example-os/", "./example-os")
	if r.code != 0 || strings.Count(r.stdout, "wrote "+filepath.Join(out, "example-os", "bundle.yaml")) != 1 {
		t.Errorf("duplicates: %+v", r)
	}
}
