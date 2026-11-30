package input

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/sandbox"
)

// ListFiles finds files as Python TTP's load_files(read=False) does.
func TestListFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("d/data_2.txt", "x")
	write("d/data_1.log", "x")
	write("d/other.txt", "x")
	write("d/noext", "x")
	write("d/sub/data_3.txt", "x")
	write("tpl/in.txt", "x")
	t.Chdir(dir)
	t.Setenv("TTP_TEMPLATES_DIR", filepath.Join(dir, "tpl"))

	for _, c := range []struct {
		path        string
		ext, filter []string
		want        []string
		found       bool
	}{
		{"d/other.txt", nil, nil, []string{"d/other.txt"}, true},
		// A directory: its files, by name, joined as os.path.join.
		{"d", nil, nil, []string{"d/data_1.log", "d/data_2.txt", "d/noext", "d/other.txt"}, true},
		{"./d/", nil, nil, []string{"./d/data_1.log", "./d/data_2.txt", "./d/noext", "./d/other.txt"}, true},
		{"d", []string{"txt"}, nil, []string{"d/data_2.txt", "d/other.txt"}, true},
		// The last "." part; a name without one is its own extension.
		{"d", []string{"noext"}, nil, []string{"d/noext"}, true},
		// re.search on the file name, every filter.
		{"d", nil, []string{`data_\d`}, []string{"d/data_1.log", "d/data_2.txt"}, true},
		{"d", nil, []string{`data_\d`, `txt$`}, []string{"d/data_2.txt"}, true},
		{"d", []string{"log"}, []string{`2`}, nil, true},
		// TTP_TEMPLATES_DIR is searched for files.
		{"in.txt", nil, nil, []string{filepath.Join(dir, "tpl", "in.txt")}, true},
		// Joined as os.path.join: "./" stays, as getfilename gives it.
		{"./in.txt", nil, nil, []string{dir + "/tpl/./in.txt"}, true},
		{"nope", nil, nil, nil, false},
		{"d/*.txt", nil, nil, nil, false},
	} {
		got, found, err := ListFiles(sandbox.Policy{}, c.path, c.ext, c.filter)
		if err != nil {
			t.Errorf("ListFiles(%q): %v", c.path, err)
			continue
		}
		if found != c.found || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ListFiles(%q, %v, %v) = %q, %v; want %q, %v", c.path, c.ext, c.filter, got, found, c.want, c.found)
		}
	}
	// ListDir is the directory part of ListFiles.
	if got, err := ListDir(sandbox.Policy{}, "d", []string{"txt"}, nil); err != nil || !reflect.DeepEqual(got, []string{"d/data_2.txt", "d/other.txt"}) {
		t.Errorf("ListDir(d, txt) = %q, %v", got, err)
	}
	if _, _, err := ListFiles(sandbox.Policy{}, "d", nil, []string{"("}); err == nil {
		t.Error("ListFiles with an invalid filter: no error")
	}
}

// ReadTextFile reads universal newlines, and rejects text that isn't UTF-8.
func TestReadTextFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	if err := os.WriteFile(p, []byte("a\r\nb\rc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadTextFile(sandbox.Policy{}, p); err != nil || got != "a\nb\nc\n" {
		t.Errorf("ReadTextFile = %q, %v", got, err)
	}
	if err := os.WriteFile(p, []byte("a\xff"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTextFile(sandbox.Policy{}, p); err == nil {
		t.Error("ReadTextFile of invalid UTF-8: no error")
	}
}

// TestFilesSandbox: an enabled policy refuses before it looks at
// anything, a path that names nothing too, and TTP_TEMPLATES_DIR isn't
// read.
func TestFilesSandbox(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("a.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TTP_TEMPLATES_DIR", dir)
	on := sandbox.Policy{Enabled: true}
	for _, path := range []string{"a.txt", ".", "missing"} {
		if _, _, err := ListFiles(on, path, nil, nil); !errors.Is(err, sandbox.ErrDisallowed) {
			t.Errorf("ListFiles(%q) = %v", path, err)
		}
	}
	if _, err := ListDir(on, ".", nil, nil); !errors.Is(err, sandbox.ErrDisallowed) {
		t.Errorf("ListDir = %v", err)
	}
	if _, err := ReadTextFile(on, "a.txt"); !errors.Is(err, sandbox.ErrDisallowed) {
		t.Errorf("ReadTextFile = %v", err)
	}
}
