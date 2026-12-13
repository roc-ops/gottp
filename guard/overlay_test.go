package guard_test

// Fixtures are invented.

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// OverlayFS is base with files written over it and added, as a valid
// read-only fs.FS.
func TestOverlayFS(t *testing.T) {
	base := fstest.MapFS{
		"a.txt":     {Data: []byte("old")},
		"d/b.txt":   {Data: []byte("b")},
		"d/e/c.txt": {Data: []byte("c")},
	}
	o := guard.OverlayFS(base, []parser.File{{Path: "a.txt", Data: []byte("new")}, {Path: "d/n.txt", Data: []byte("n")}, {Path: "x/y/z.txt", Data: []byte("z")}})
	if err := fstest.TestFS(o, "a.txt", "d/b.txt", "d/e/c.txt", "d/n.txt", "x/y/z.txt"); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.ReadFile(o, "a.txt"); string(data) != "new" {
		t.Fatalf("a.txt %q", data)
	}
	if data, _ := fs.ReadFile(base, "a.txt"); string(data) != "old" {
		t.Fatal("the base changed")
	}
}
