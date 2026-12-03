package cli_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

var zipNameRe = regexp.MustCompile(`^example-parsers-([0-9a-f]{12})\.zip$`)

// zipsIn lists the .zip files in dir.
func zipsIn(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func folderDigest(t *testing.T, root string) string {
	t.Helper()
	d, err := library.Digest(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// zip export, run inside the library, writes <name>-<12 hex>.zip next to
// it, prints the digest, and leaves the library as it is.
func TestZipExportDefaultName(t *testing.T) {
	root := newLibrary(t)
	parent := filepath.Dir(root)
	before := treeSnapshot(t, root)
	r := run(t, filepath.Join(root, "example-os"), "zip", "export")
	if r.code != 0 {
		t.Fatalf("zip export: %+v", r)
	}
	d := folderDigest(t, root)
	zips := zipsIn(t, parent)
	if len(zips) != 1 {
		t.Fatalf("want one zip next to the library, got %v", zips)
	}
	m := zipNameRe.FindStringSubmatch(filepath.Base(zips[0]))
	if m == nil || !strings.HasPrefix(d, "sha256:"+m[1]) {
		t.Errorf("zip %s, want example-parsers-<first 12 hex of %s>.zip", zips[0], d)
	}
	if !strings.Contains(r.stdout, "digest "+d) || !strings.Contains(r.stdout, zips[0]) {
		t.Errorf("the digest and the file are printed: %s", r.stdout)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("zip export changed the library:\n%v\n%v", before, after)
	}
	data, _ := os.ReadFile(zips[0])
	back, err := library.ReadZip(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := library.Digest(back); got != d {
		t.Errorf("the zip's digest %s, the folder's %s", got, d)
	}

	// Never overwrites: a second export to the same name exits 2.
	if r := run(t, root, "zip", "export"); r.code != 2 || !strings.Contains(r.stderr, "refusing to overwrite") {
		t.Errorf("second export: %+v", r)
	}
	// From outside the library, the default goes in the working folder,
	// and the zip is byte-identical.
	other := t.TempDir()
	if r := run(t, other, "zip", "export", "--library", root); r.code != 0 {
		t.Fatalf("zip export --library: %+v", r)
	}
	again := zipsIn(t, other)
	if len(again) != 1 || filepath.Base(again[0]) != filepath.Base(zips[0]) {
		t.Fatalf("zips %v", again)
	}
	if b, _ := os.ReadFile(again[0]); !bytes.Equal(b, data) {
		t.Error("two exports of the same library differ")
	}
}

// --out names the file, or an existing folder to put the default name in;
// never a file inside the library.
func TestZipExportOut(t *testing.T) {
	root := newLibrary(t)
	out := filepath.Join(t.TempDir(), "my.zip")
	if r := run(t, root, "zip", "export", "--out", out); r.code != 0 {
		t.Fatalf("--out file: %+v", r)
	}
	if _, err := os.Stat(out); err != nil {
		t.Error(err)
	}
	dir := t.TempDir()
	if r := run(t, root, "zip", "export", "--out", dir); r.code != 0 || len(zipsIn(t, dir)) != 1 {
		t.Fatalf("--out folder: %+v %v", r, zipsIn(t, dir))
	}
	before := treeSnapshot(t, root)
	if r := run(t, root, "zip", "export", "--out", "inside.zip"); r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
		t.Errorf("--out inside the library: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("a refused export wrote something")
	}
}

func TestZipExportDryRunWritesNothing(t *testing.T) {
	root := newLibrary(t)
	parent := filepath.Dir(root)
	before := treeSnapshot(t, parent)
	r := run(t, root, "zip", "export", "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, "would write") || !strings.Contains(r.stdout, folderDigest(t, root)) {
		t.Fatalf("dry run: %+v", r)
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Error("--dry-run wrote something")
	}
}

// A guard block exits 3 and writes nothing, in text and in JSON.
func TestZipExportBlockedExits3(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	parent := filepath.Dir(root)
	before := treeSnapshot(t, parent)
	r := run(t, root, "zip", "export")
	if r.code != 3 || !strings.Contains(r.stderr, "nothing was written") {
		t.Fatalf("blocked export: %+v", r)
	}
	for _, v := range realValues {
		if strings.Contains(r.stdout+r.stderr, v) {
			t.Errorf("the output shows %s", v)
		}
	}
	r = run(t, root, "zip", "export", "--format", "json")
	var res library.ZipResult
	if r.code != 3 || json.Unmarshal([]byte(r.stdout), &res) != nil || res.Passed || res.Guard == nil || len(res.Guard.Findings) == 0 {
		t.Fatalf("blocked export, JSON: %+v", r)
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Error("a blocked export wrote something")
	}
}

// --anonymize exports a clean, anonymized copy with the library's key; the
// library is unchanged and the reverse mapping stays in the config folder.
func TestZipExportAnonymize(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	before := treeSnapshot(t, root)
	out := filepath.Join(t.TempDir(), "anon.zip")
	r := run(t, root, "zip", "export", "--anonymize", "--by", "Test Person", "--out", out)
	if r.code != 0 || !strings.Contains(r.stdout, "anonymized copy") {
		t.Fatalf("zip export --anonymize: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("--anonymize changed the library")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	back, err := library.ReadZip(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	fs.WalkDir(back, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(back, p)
		for _, v := range realValues {
			if strings.Contains(string(b), v) {
				t.Errorf("%s in the zip holds %s", p, v)
			}
		}
		return nil
	})
	// The zip imports, its tests pass and the guard passes it.
	into := filepath.Join(t.TempDir(), "imported")
	if r := run(t, t.TempDir(), "zip", "import", out, "--into", into); r.code != 0 {
		t.Fatalf("import of the anonymized zip: %+v", r)
	}
	if r := run(t, into, "test"); r.code != 0 {
		t.Errorf("the anonymized library's tests: %+v", r)
	}
	if r := run(t, into, "guard"); r.code != 0 {
		t.Errorf("the anonymized library's guard: %+v", r)
	}
	maps, _ := filepath.Glob(filepath.Join(cfg, "originals", libraryID(t, root), "*", "mapping.json"))
	if len(maps) != 1 {
		t.Errorf("want the reverse mapping in the config folder, got %v", maps)
	}
}

// --anonymize with no key fails loudly and writes nothing.
func TestZipExportAnonymizeWithoutKey(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	parent := filepath.Dir(root)
	before := treeSnapshot(t, parent)
	r := run(t, root, "zip", "export", "--anonymize", "--by", "Test Person")
	if r.code != 2 || !strings.Contains(r.stderr, "no anonymizer key") {
		t.Fatalf("no key: %+v", r)
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Error("wrote something")
	}
}

func exportedZip(t *testing.T, root string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "lib.zip")
	if r := run(t, root, "zip", "export", "--out", out); r.code != 0 {
		t.Fatalf("zip export: %+v", r)
	}
	return out
}

// libraryFiles lists the library's files with their hashes, leaving out
// dotfiles (which a zip leaves out).
func libraryFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for _, e := range treeSnapshot(t, root) {
		if !strings.Contains(e, " sha256:") || strings.HasPrefix(e, ".") || strings.Contains(e, "/.") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func TestZipImport(t *testing.T) {
	root := newLibrary(t)
	zipFile := exportedZip(t, root)
	into := filepath.Join(t.TempDir(), "a", "imported")
	r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", into)
	if r.code != 0 || !strings.Contains(r.stdout, folderDigest(t, root)) {
		t.Fatalf("zip import: %+v", r)
	}
	if got, want := libraryFiles(t, into), libraryFiles(t, root); !reflect.DeepEqual(got, want) {
		t.Errorf("imported\n%v\nwant\n%v", got, want)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(into), ".gottp-*")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}
	// An empty folder is a fine target; JSON names the library.
	empty := t.TempDir()
	r = run(t, t.TempDir(), "zip", "import", zipFile, "--into", empty, "--format", "json")
	var res library.ZipImportResult
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &res) != nil || res.Kind != library.KindZipImport || res.LibraryDigest != folderDigest(t, root) || len(res.Paths) == 0 {
		t.Fatalf("zip import --format json: %+v", r)
	}
	if got := libraryFiles(t, empty); !reflect.DeepEqual(got, libraryFiles(t, root)) {
		t.Errorf("import into an empty folder: %v", got)
	}
}

// Import refuses a folder that isn't empty, and changes nothing.
func TestZipImportRefusesNonEmptyFolder(t *testing.T) {
	zipFile := exportedZip(t, newLibrary(t))
	for name, files := range map[string]map[string]string{
		"a file":    {"notes.txt": "keep me\n"},
		"a dotfile": {".git/HEAD": "ref: refs/heads/main\n"},
	} {
		parent, cwd := t.TempDir(), t.TempDir()
		into := filepath.Join(parent, "lib")
		writeTree(t, into, files)
		before := treeSnapshot(t, parent)
		r := run(t, cwd, "zip", "import", zipFile, "--into", into)
		if r.code != 2 || !strings.Contains(r.stderr, "not empty") {
			t.Errorf("%s: %+v", name, r)
		}
		if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: a refused import changed something", name)
		}
	}
	// A target inside a library is refused too.
	root := newLibrary(t)
	if r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", filepath.Join(root, "sub")); r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
		t.Errorf("into a library: %+v", r)
	}
}

// A zip whose library doesn't load imports nothing: no target folder and
// no temporary files.
func TestZipImportBadZipLeavesNothing(t *testing.T) {
	root := newLibrary(t)
	writeTree(t, root, map[string]string{"example-os/stray.txt": "x\n"})
	// Build the zip of the broken library by hand: zip export refuses it.
	if r := run(t, root, "zip", "export"); r.code != 2 {
		t.Fatalf("zip export of a broken library must exit 2: %+v", r)
	}
	if err := removeFile(root, "example-os/stray.txt"); err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(exportedZip(t, root))
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, append([]byte(nil), good[:len(good)/2]...), 0o644)
	notZip := filepath.Join(t.TempDir(), "not.zip")
	os.WriteFile(notZip, []byte("not a zip\n"), 0o644)
	// A well-formed zip of a library that doesn't load.
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	zr, _ := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	for _, f := range zr.File {
		w, _ := zw.Create(f.Name)
		rc, _ := f.Open()
		io.Copy(w, rc)
		rc.Close()
	}
	w, _ := zw.Create("example-os/stray.txt")
	w.Write([]byte("x\n"))
	zw.Close()
	broken := filepath.Join(t.TempDir(), "broken.zip")
	os.WriteFile(broken, b.Bytes(), 0o644)

	for _, z := range []string{bad, notZip, broken} {
		parent := t.TempDir()
		into := filepath.Join(parent, "lib")
		r := run(t, t.TempDir(), "zip", "import", z, "--into", into)
		if r.code != 2 || !strings.Contains(r.stderr, "nothing was imported") {
			t.Errorf("%s: %+v", z, r)
		}
		if z == broken && !strings.Contains(r.stderr, "example-os/stray.txt") {
			t.Errorf("the loader's problems are listed: %s", r.stderr)
		}
		if got := listTree(t, parent); !reflect.DeepEqual(got, []string{"."}) {
			t.Errorf("%s: left %v", z, got)
		}
	}
}

// A failure part way through writing, or at the final rename, leaves no
// partial files.
func TestZipImportFailureLeavesNoPartialFiles(t *testing.T) {
	zipFile := exportedZip(t, newLibrary(t))
	writeHalf := func(root string, files []library.File) error {
		if err := cli.WriteFiles(root, files[:len(files)/2]); err != nil {
			return err
		}
		return errors.New("disk full")
	}
	failRename := func(string, string) error { return errors.New("rename failed") }
	for name, restore := range map[string]func() func(){
		"write":  func() func() { return cli.SetImportHooks(writeHalf, nil) },
		"rename": func() func() { return cli.SetImportHooks(nil, failRename) },
	} {
		undo := restore()
		parent := t.TempDir()
		into := filepath.Join(parent, "lib")
		r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", into)
		undo()
		if r.code != 2 || !strings.Contains(r.stderr, "nothing was imported") {
			t.Errorf("%s: %+v", name, r)
		}
		if got := listTree(t, parent); !reflect.DeepEqual(got, []string{"."}) {
			t.Errorf("%s: left %v", name, got)
		}
	}
}

func TestZipInvocationErrorsExit2(t *testing.T) {
	root := newLibrary(t)
	for _, args := range [][]string{
		{"zip"},
		{"zip", "nope"},
		{"zip", "export", "extra"},
		{"zip", "export", "--by", "Test Person"},
		{"zip", "import"},
		{"zip", "import", "a.zip"},
		{"zip", "import", "a.zip", "b.zip", "--into", "x"},
	} {
		if r := run(t, root, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2: %+v", args, r.code, r)
		}
	}
	if r := run(t, root, "help"); !strings.Contains(r.stdout, "  zip ") {
		t.Errorf("help lists zip: %s", r.stdout)
	}
	for _, s := range []string{"zip export", "zip import"} {
		if !library.IsPersonStep(s) {
			t.Errorf("%s must be a person step", s)
		}
	}
}

// caseInsensitive reports whether the file system holding dir finds a
// folder by another case of its name.
func caseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(filepath.Dir(dir), strings.ToUpper(filepath.Base(dir))))
	return err == nil
}

// The zip never goes inside the library, however the path reaches it: in
// another case on a case-insensitive file system, or through a symlink.
// "Inside" compares file identity, not names.
func TestZipExportRefusesTheLibraryByIdentity(t *testing.T) {
	root := newLibrary(t)
	parent := filepath.Dir(root)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	outs := map[string]string{
		"a symlink to the library":          link,
		"a file through the symlink":        filepath.Join(link, "x.zip"),
		"a file in a folder of the symlink": filepath.Join(link, "example-os", "x.zip"),
	}
	if caseInsensitive(t, root) {
		upper := filepath.Join(parent, strings.ToUpper(filepath.Base(root)))
		outs["the library in upper case"] = filepath.Join(upper, "x.zip")
		outs["a folder of the library in upper case"] = filepath.Join(upper, "example-os")
	} else {
		t.Log("case-sensitive file system: the upper-case cases are skipped")
	}
	for name, out := range outs {
		before := treeSnapshot(t, parent)
		r := run(t, t.TempDir(), "zip", "export", "--library", root, "--out", out)
		if r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
			t.Errorf("%s (--out %s): want exit 2 refusing, got %+v", name, out, r)
		}
		if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: a refused export wrote something", name)
		}
	}
}

// With no --out, a working folder inside the library by identity (another
// case of its name, or a symlink into it) falls back to the folder next to
// the library: nothing is written inside it.
func TestZipExportDefaultNameFallsBackByIdentity(t *testing.T) {
	root := newLibrary(t)
	parent := filepath.Dir(root)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "example-os"), link); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{"a symlink into the library": link}
	if caseInsensitive(t, root) {
		dirs["the library in upper case"] = filepath.Join(parent, strings.ToUpper(filepath.Base(root)), "example-os")
	} else {
		t.Log("case-sensitive file system: the upper-case case is skipped")
	}
	for name, dir := range dirs {
		before := treeSnapshot(t, root)
		r := run(t, dir, "zip", "export", "--library", root)
		if r.code != 0 {
			t.Fatalf("%s: %+v", name, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: the export wrote inside the library", name)
		}
		zips := zipsIn(t, parent)
		if len(zips) != 1 {
			t.Fatalf("%s: want the zip next to the library, got %v", name, zips)
		}
		os.Remove(zips[0])
	}
}

// JSON output is guarded before the zip is written: a block exits 3 and
// writes nothing, not even the reverse mapping of an anonymized copy.
func TestZipExportJSONBlockWritesNothing(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	undo := cli.SetCheckOutput(func(fs.FS, string, []byte) (*guard.Result, error) {
		res := &guard.Result{}
		return res, &guard.Blocked{Result: res}
	})
	defer undo()
	parent, cfgBefore := filepath.Dir(root), treeSnapshot(t, cfg)
	before := treeSnapshot(t, parent)
	// The anonymized copy passes the sample guard; only its JSON output
	// is blocked.
	if r := run(t, root, "zip", "export", "--format", "json", "--anonymize", "--by", "Test Person"); r.code != 3 || !strings.Contains(r.stderr, "nothing was written") {
		t.Errorf("--anonymize: want exit 3, got %+v", r)
	}
	// A clean library: the guard passes it, only its JSON output is
	// blocked.
	clean := newLibrary(t)
	cleanParent := filepath.Dir(clean)
	cleanBefore := treeSnapshot(t, cleanParent)
	if r := run(t, clean, "zip", "export", "--format", "json"); r.code != 3 || !strings.Contains(r.stderr, "nothing was written") {
		t.Errorf("clean library: want exit 3, got %+v", r)
	}
	if after := treeSnapshot(t, cleanParent); !reflect.DeepEqual(cleanBefore, after) {
		t.Error("a blocked JSON output wrote the zip")
	}
	if after := treeSnapshot(t, parent); !reflect.DeepEqual(before, after) {
		t.Error("a blocked JSON output wrote something")
	}
	if after := treeSnapshot(t, cfg); !reflect.DeepEqual(cfgBefore, after) {
		t.Error("a blocked JSON output stored the reverse mapping")
	}
}

// --into through a symlink into a library is inside it: refused, nothing
// written. gottp init refuses the same way.
func TestNewLibraryThroughASymlinkIntoALibrary(t *testing.T) {
	zipFile := exportedZip(t, newLibrary(t))
	root := newLibrary(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "example-os"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "example-os", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, into := range []string{filepath.Join(link, "new"), filepath.Join(link, "empty")} {
		before := treeSnapshot(t, root)
		if r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", into); r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
			t.Errorf("zip import --into %s: %+v", into, r)
		}
		if r := run(t, t.TempDir(), "init", into); r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
			t.Errorf("init %s: %+v", into, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: a refused import or init wrote into the library", into)
		}
	}
}

// A failed final rename never removes --into: an existing empty folder
// stays, and parent folders the import made are removed again.
func TestZipImportFailedRenameKeepsTheTarget(t *testing.T) {
	zipFile := exportedZip(t, newLibrary(t))
	undo := cli.SetImportHooks(nil, func(string, string) error { return errors.New("rename failed") })
	defer undo()
	parent := t.TempDir()
	into := filepath.Join(parent, "empty")
	if err := os.Mkdir(into, 0o750); err != nil {
		t.Fatal(err)
	}
	r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", into)
	if r.code != 2 || !strings.Contains(r.stderr, "nothing was imported") {
		t.Errorf("want exit 2, got %+v", r)
	}
	if fi, err := os.Lstat(into); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o750 {
		t.Errorf("--into must survive a failed import: %v %v", fi, err)
	}
	if got := listTree(t, parent); !reflect.DeepEqual(got, []string{".", "empty"}) {
		t.Errorf("left %v", got)
	}
	nested := filepath.Join(parent, "a", "b", "lib")
	if r := run(t, t.TempDir(), "zip", "import", zipFile, "--into", nested); r.code != 2 {
		t.Errorf("nested: want exit 2, got %+v", r)
	}
	if got := listTree(t, parent); !reflect.DeepEqual(got, []string{".", "empty"}) {
		t.Errorf("the parent folders an import made must go again: left %v", got)
	}
}
