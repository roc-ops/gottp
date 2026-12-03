package cli_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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
	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(tArp))); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(tInterfaces))); err != nil {
		t.Fatal(err)
	}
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
