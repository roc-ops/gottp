package gottp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// include= on <output> adds a file's settings after the body's, as TTP's
// load_struct does; a path that names no file fails the compile, as for
// <vars> and <lookup> (#308).
func TestOutputInclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.ini"), []byte("[s]\nk = file\nj = file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out.txt"), []byte("format = \"json\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const group = "<group name=\"g\">\ni {{ n }}\n</group>\n"

	// ini: the file first, then the body's keys over it (configparser).
	ct, err := CompileTemplate("<output load=\"ini\" include=\"" + filepath.Join(dir, "out.ini") + "\" functions=\"is_equal\">\n[s]\nk = body\n</output>\n" + group)
	if err != nil {
		t.Fatal(err)
	}
	if got := ct.compiled.Outputs[0].TagLoad; mustJSONString(t, got) != `{"s":{"j":"file","k":"body"}}` {
		t.Errorf("ini tag_load = %s", mustJSONString(t, got))
	}

	// load="text" ignores include=, as TTP's load_text does.
	ct, err = CompileTemplate("<output load=\"text\" include=\"" + filepath.Join(dir, "out.txt") + "\"/>\n" + group)
	if err != nil {
		t.Fatal(err)
	}
	if f := ct.compiled.Outputs[0].Format; f != "" {
		t.Errorf("load=text: format = %q, want none", f)
	}

	_, err = CompileTemplate("<output include=\"" + filepath.Join(dir, "nosuch.txt") + "\"/>\n" + group)
	if err == nil || !strings.Contains(err.Error(), "<output include=") {
		t.Errorf("missing include: error = %v, want a compile error", err)
	}
}

func mustJSONString(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
