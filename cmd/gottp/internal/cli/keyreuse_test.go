package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// copyLibrary copies a library folder to a new one: the same id, another
// library (as a zip import, or a crafted copy, would be).
func copyLibrary(t *testing.T, from string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "copy")
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return to
}

// The key is looked up by the id in library.yaml, which any library (a
// zip import, a crafted copy) can claim. gottp refuses to anonymize
// another library with that key unless --reuse-key says it is the same
// one, and then records it as the key's library.
func TestAnonymizeKeyReuseNeedsTheFlag(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	rec := filepath.Join(cfg, "keys", libraryID(t, root)+".library")
	if data, err := os.ReadFile(rec); err != nil || strings.TrimSpace(string(data)) != canon(t, root) {
		t.Fatalf("the key's library record: %v %q, want %s", err, data, canon(t, root))
	}
	other := copyLibrary(t, root)
	before := treeSnapshot(t, other)
	anonOut := filepath.Join(t.TempDir(), "anon")
	zipOut := filepath.Join(t.TempDir(), "x.zip")
	for _, args := range [][]string{
		{"anonymize", "--in-place", "--by", "Test Person"},
		{"anonymize", "--out", anonOut, "--by", "Test Person"},
		{"zip", "export", "--anonymize", "--by", "Test Person", "--out", zipOut},
	} {
		r := run(t, other, args...)
		if r.code != 2 || !strings.Contains(r.stderr, "--reuse-key") || !strings.Contains(r.stderr, canon(t, root)) || !strings.Contains(r.stderr, "chose") {
			t.Fatalf("%v on another library with the id: want a refusal naming --reuse-key, got %+v", args, r)
		}
	}
	for _, p := range []string{anonOut, zipOut} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("a refusal wrote %s", p)
		}
	}
	if !reflect.DeepEqual(before, treeSnapshot(t, other)) {
		t.Fatal("a refused anonymize changed the library")
	}
	// A dry run with the flag records nothing.
	if r := run(t, other, "anonymize", "--in-place", "--by", "Test Person", "--reuse-key", "--dry-run"); r.code != 0 {
		t.Fatalf("dry run: %+v", r)
	}
	if data, _ := os.ReadFile(rec); strings.TrimSpace(string(data)) != canon(t, root) {
		t.Fatal("a dry run moved the key's library record")
	}
	// The flag uses the key and records this library as the key's.
	if r := run(t, other, "anonymize", "--in-place", "--by", "Test Person", "--reuse-key"); r.code != 0 {
		t.Fatalf("--reuse-key: %+v", r)
	}
	if data, _ := os.ReadFile(rec); strings.TrimSpace(string(data)) != canon(t, other) {
		t.Fatalf("record %q, want %s", data, canon(t, other))
	}
	// Now the first library is the other one.
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person"); r.code != 2 || !strings.Contains(r.stderr, "--reuse-key") {
		t.Fatalf("the first library after confirming another: %+v", r)
	}
}

// A key with no record of its library (made before gottp kept one) is
// refused too, until --reuse-key or a key import records it.
func TestAnonymizeKeyWithNoRecordNeedsTheFlag(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	rec := filepath.Join(cfg, "keys", libraryID(t, root)+".library")
	if err := os.Remove(rec); err != nil {
		t.Fatal(err)
	}
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person", "--dry-run"); r.code != 2 || !strings.Contains(r.stderr, "no record") {
		t.Fatalf("no record: %+v", r)
	}
	export := filepath.Join(t.TempDir(), "k.key")
	if r := run(t, root, "anonymize", "key", "export", export); r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	if r := run(t, root, "anonymize", "key", "import", export); r.code != 0 {
		t.Fatalf("import: %+v", r)
	}
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person", "--dry-run"); r.code != 0 {
		t.Fatalf("after importing the key for this library: %+v", r)
	}
}

func canon(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
