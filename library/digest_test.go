package library_test

import (
	"regexp"
	"sort"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
)

func digest(t *testing.T, f fstest.MapFS) string {
	t.Helper()
	d, err := library.Digest(f)
	if err != nil {
		t.Fatalf("Digest: %v", err)
	}
	return d
}

func TestDigestIsStableAndWellFormed(t *testing.T) {
	a, b := digest(t, goodLibrary()), digest(t, goodLibrary())
	if a != b {
		t.Fatalf("two runs differ: %s vs %s", a, b)
	}
	if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(a) {
		t.Fatalf("digest %q is not sha256:<hex>", a)
	}
}

// Changing any byte of any included file changes the digest.
func TestDigestChangesWithAnyByte(t *testing.T) {
	base := digest(t, goodLibrary())
	files, err := library.FileSet(goodLibrary())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("empty file set")
	}
	seen := map[string]string{base: "base"}
	for _, name := range files {
		data := goodLibrary()[name].Data
		positions := []int{0, len(data) / 2, len(data) - 1}
		if len(data) == 0 {
			positions = nil
		}
		for _, i := range positions {
			f := goodLibrary()
			changed := append([]byte(nil), data...)
			changed[i] ^= 0x01
			f[name] = &fstest.MapFile{Data: changed}
			d := digest(t, f)
			if prev, dup := seen[d]; dup {
				t.Errorf("flipping byte %d of %s gives the same digest as %s", i, name, prev)
			}
			seen[d] = name
		}
		f := goodLibrary()
		f[name] = &fstest.MapFile{Data: append(append([]byte(nil), data...), '\n')}
		if digest(t, f) == base {
			t.Errorf("appending a byte to %s doesn't change the digest", name)
		}
	}
}

func TestDigestCoversPathsNotJustBytes(t *testing.T) {
	base := digest(t, goodLibrary())
	f := goodLibrary()
	moveDir(f, "other-os/commands/show-arp", "other-os/commands/show-arp-2")
	if digest(t, f) == base {
		t.Fatal("renaming a parser folder doesn't change the digest")
	}
	// Moving bytes from the end of one file to the start of the next must
	// change the digest too.
	g := fstest.MapFS{"a": {Data: []byte("xy")}, "b": {Data: []byte("z")}}
	h := fstest.MapFS{"a": {Data: []byte("x")}, "b": {Data: []byte("yz")}}
	if digest(t, g) == digest(t, h) {
		t.Fatal("entry boundaries are not part of the digest")
	}
}

// The file set is what a zip export holds: dotfiles and dot folders are
// left out; everything else, notes included, is in.
func TestFileSet(t *testing.T) {
	files, err := library.FileSet(goodLibrary())
	if err != nil {
		t.Fatal(err)
	}
	if !sort.StringsAreSorted(files) {
		t.Fatalf("file set not sorted: %v", files)
	}
	has := map[string]bool{}
	for _, f := range files {
		has[f] = true
	}
	for _, want := range []string{"library.yaml", "guard.yaml", "README.md", "example-os/platform.yaml", "example-os/NOTES.md", "other-os/commands/show-arp/USE.md", "other-os/commands/show-arp/expected/9-0/edge-1.json", "other-os/versions/9-0.yaml"} {
		if !has[want] {
			t.Errorf("file set lacks %s", want)
		}
	}
	for _, not := range []string{".git/HEAD", ".gitignore", "example-os/versions/.keep", "example-os/commands/.DS_Store"} {
		if has[not] {
			t.Errorf("file set holds %s", not)
		}
	}
	base := digest(t, goodLibrary())
	f := goodLibrary()
	f[".git/HEAD"] = &fstest.MapFile{Data: []byte("ref: refs/heads/other\n")}
	f[".DS_Store"] = &fstest.MapFile{Data: []byte{1}}
	if digest(t, f) != base {
		t.Fatal("dotfiles change the digest")
	}
}
