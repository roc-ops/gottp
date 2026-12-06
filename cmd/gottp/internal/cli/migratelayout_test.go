package cli_test

// TEMPORARY (#661): tests of gottp library migrate-layout, deleted with
// migratelayout.go.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// oldLayoutLibrary copies the root module's old-layout fixture into a
// new temporary folder and returns it.
func oldLayoutLibrary(t *testing.T) string {
	t.Helper()
	src := filepath.Join("..", "..", "..", "..", "library", "testdata", "old-layout-library")
	dst := filepath.Join(t.TempDir(), "old")
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestMigrateLayoutIsHidden(t *testing.T) {
	r := run(t, t.TempDir(), "help")
	if strings.Contains(r.stdout, "\n  library ") || strings.Contains(r.stdout, "migrate") {
		t.Errorf("help lists the migration:\n%s", r.stdout)
	}
}

func TestMigrateLayoutWritesANewLibrary(t *testing.T) {
	old := oldLayoutLibrary(t)
	before := treeSnapshot(t, old)
	out := filepath.Join(t.TempDir(), "new")
	r := run(t, t.TempDir(), "library", "migrate-layout", "--out", out, old)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stdout, "example-os/commands/show-arp: 3 software versions, 2 templates, 2 schema revisions") || !strings.Contains(r.stdout, "migrated 3 parsers (3 samples)") {
		t.Errorf("output:\n%s", r.stdout)
	}
	if got := treeSnapshot(t, old); !slices.Equal(got, before) {
		t.Errorf("the old library changed:\n%v\nwas\n%v", got, before)
	}
	if tr := run(t, out, "test"); tr.code != 0 {
		t.Errorf("gottp test over the new library: exit %d\n%s%s", tr.code, tr.stdout, tr.stderr)
	}
	if g := run(t, out, "guard"); g.code != 0 {
		t.Errorf("gottp guard over the new library: exit %d\n%s%s", g.code, g.stdout, g.stderr)
	}
}

func TestMigrateLayoutRefusesAnExistingFolder(t *testing.T) {
	old := oldLayoutLibrary(t)
	out := t.TempDir() // exists, empty
	r := run(t, t.TempDir(), "library", "migrate-layout", "--out", out, old)
	if r.code != 2 || !strings.Contains(r.stderr, "already exists") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if names := listTree(t, out); len(names) != 1 {
		t.Errorf("wrote into the existing folder: %v", names)
	}
}

func TestMigrateLayoutRefusalWritesNothing(t *testing.T) {
	old := oldLayoutLibrary(t)
	m := filepath.Join(old, "example-os", "1-1", "show-arp", "manifest.yaml")
	data, _ := os.ReadFile(m)
	if err := os.WriteFile(m, append(data, "sensitive:\n  interface: description\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "new")
	r := run(t, t.TempDir(), "library", "migrate-layout", "--out", out, old)
	if r.code != 2 || !strings.Contains(r.stderr, "different sensitive tags") || !strings.Contains(r.stderr, "Nothing was written") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Error("the refused migration wrote its folder")
	}
}

func TestMigrateLayoutDifferenceExits1AndWritesNothing(t *testing.T) {
	// A note in a software version folder is left behind, and the guard
	// finding in it goes with it.
	old := oldLayoutLibrary(t)
	if err := os.WriteFile(filepath.Join(old, "example-os", "1-1", "notes.md"), []byte("Spare: 10.44.44.44\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "new")
	r := run(t, t.TempDir(), "library", "migrate-layout", "--out", out, old)
	if r.code != 1 || !strings.Contains(r.stdout, "doesn't give the same results") || !strings.Contains(r.stdout, "Nothing was written") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Error("a migration with differences wrote its folder")
	}
}

func TestMigrateLayoutDryRunWritesNothing(t *testing.T) {
	old := oldLayoutLibrary(t)
	out := filepath.Join(t.TempDir(), "new")
	r := run(t, t.TempDir(), "library", "migrate-layout", "--dry-run", "--out", out, old)
	if r.code != 0 || !strings.Contains(r.stdout, "would migrate 3 parsers") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Error("--dry-run wrote its folder")
	}
}
