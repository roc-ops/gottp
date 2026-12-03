package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/library"
)

// A folder on the way that is a symlink is refused, and nothing is
// written through it.
func TestCreateFilesRefusesASymlinkOnTheWay(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "p", "samples")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	err := createFiles(root, "p", []library.File{{Path: "p/samples/x.txt", Data: []byte("x\n")}}, nil, nil)
	if err == nil {
		t.Fatal("want a refusal")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("wrote through the symlink: %v", ents)
	}
}

// A symlink to a folder inside the library is refused too: os.Root would
// follow it, so the check, not the root, keeps the write where it says.
func TestCreateFilesRefusesASymlinkToAFolderInside(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "p", "evidence")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("evidence", filepath.Join(root, "p", "samples")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	err := createFiles(root, "p", []library.File{{Path: "p/samples/x.txt", Data: []byte("x\n")}}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "symlinks are not allowed") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if ents, _ := os.ReadDir(inside); len(ents) != 0 {
		t.Errorf("wrote through the symlink: %v", ents)
	}
}

func TestCreateFilesRefusesPathsOutside(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"../x.txt", "q/x.txt", "p/../q/x.txt", "/p/x.txt", "p/./x.txt"} {
		if err := createFiles(root, "p", []library.File{{Path: p, Data: []byte("x\n")}}, nil, nil); err == nil {
			t.Errorf("%s: want a refusal", p)
		}
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("wrote: %v", ents)
	}
}
