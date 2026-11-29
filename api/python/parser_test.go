package python

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AddTemplate reads a template given as a file path, as Python TTP's
// add_template does (load_files, #95): a file relative to the working
// directory or absolute, then one inside TTP_TEMPLATES_DIR. Anything else
// is template text.
func TestAddTemplateFromFile(t *testing.T) {
	dir := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tdir := filepath.Join(dir, "tdir")
	write(filepath.Join(tdir, "t.txt"), "<group name=\"from_dir\">\ni {{ n }}\n</group>\n")
	write(filepath.Join(tdir, "both.txt"), "<group name=\"dir_copy\">\ni {{ n }}\n</group>\n")
	write(filepath.Join(dir, "cwd", "both.txt"), "<group name=\"cwd_copy\">\ni {{ n }}\n</group>\n")
	write(filepath.Join(dir, "abs.txt"), "<group name=\"absolute\">\ni {{ n }}\n</group>\n")
	t.Chdir(filepath.Join(dir, "cwd"))
	t.Setenv("TTP_TEMPLATES_DIR", tdir)

	for _, c := range []struct {
		name, template, want string
	}{
		{"file in TTP_TEMPLATES_DIR", "t.txt", `[[{"from_dir":{"n":"z"}}]]`},
		{"working directory first", "both.txt", `[[{"cwd_copy":{"n":"z"}}]]`},
		{"absolute path", filepath.Join(dir, "abs.txt"), `[[{"absolute":{"n":"z"}}]]`},
		{"ttp:// path", "ttp://t.txt", `[[{"from_dir":{"n":"z"}}]]`},
		{"no such file is template text", "i {{ n }}", `[[{"n":"z"}]]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := NewParser()
			if err := p.AddTemplate(c.template); err != nil {
				t.Fatal(err)
			}
			p.AddInput("i z\n", "")
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(p.Result())
			if string(got) != c.want {
				t.Errorf("Result = %s, want %s", got, c.want)
			}
		})
	}

	// An absolute path is not looked for in TTP_TEMPLATES_DIR (Python's
	// os.path.join keeps it), so it is template text.
	p := NewParser()
	if err := p.AddTemplate("/t.txt"); err != nil {
		t.Fatal(err)
	}
	// TTP reads ttp:// paths from the ttp_templates package; gottp, which
	// has none, fails on one that names no file.
	if err := p.AddTemplate("ttp://nowhere/x.txt"); err == nil || !strings.Contains(err.Error(), "ttp_templates") {
		t.Errorf("AddTemplate(ttp://nowhere/x.txt) = %v, want an error naming ttp_templates", err)
	}
}

// A directory is an error until gottp loads a directory of templates
// (#296); Python TTP loads each file in it.
func TestAddTemplateDirectoryIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ttp"), []byte("<group name=\"x\">\ni {{ n }}\n</group>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("TTP_TEMPLATES_DIR", "")
	for _, template := range []string{dir, "."} {
		if err := NewParser().AddTemplate(template); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Errorf("AddTemplate(%q) = %v, want a directory error", template, err)
		}
	}
}
