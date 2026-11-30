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

// A directory adds each file in it as a template of its own, as Python
// TTP's add_template does (load_files, #296): sorted by name, whatever
// the extension, hidden files too, and not its subdirectories. A child
// template inside a file adds its own template.
func TestAddTemplateDirectory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.ttp", "<group name=\"b\">\ni {{ n }}\n</group>\n")
	write("a.txt", "<template name=\"A\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>\n")
	write(".c", "<group name=\"c\">\ni {{ n }}\n</group>\n")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "d.ttp"), []byte("<group name=\"d\">\ni {{ n }}\n</group>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("TTP_TEMPLATES_DIR", "")
	for _, template := range []string{dir, ".", "./"} {
		p := NewParser()
		if err := p.AddTemplate(template); err != nil {
			t.Fatalf("AddTemplate(%q): %v", template, err)
		}
		if err := p.AddInputWithOptions("i 1", &InputOptions{TemplateName: AllTemplates}); err != nil {
			t.Fatal(err)
		}
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(p.Result())
		want := `[[{"c":{"n":"1"}}],[{"a":{"n":"1"}}],[{"b":{"n":"1"}}]]`
		if string(got) != want {
			t.Errorf("AddTemplate(%q): Result() = %s, want %s", template, got, want)
		}
	}
}

// A file of a directory that fails to compile fails AddTemplate, which
// then adds none of the directory's templates.
func TestAddTemplateDirectoryBadFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ttp"), []byte("<group name=\"a\">\ni {{ n }}\n</group>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.ttp"), []byte("<group name=\"b\" Name=\"c\">\ni {{ n }}\n</group>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewParser()
	err := p.AddTemplate(dir)
	if err == nil || !strings.Contains(err.Error(), "b.ttp") {
		t.Fatalf("AddTemplate = %v, want an error naming b.ttp", err)
	}
	if len(p.templates) != 0 {
		t.Errorf("AddTemplate added %d templates, want 0", len(p.templates))
	}
}

// A directory found only inside TTP_TEMPLATES_DIR is an error: Python TTP
// reads it as template text.
func TestAddTemplateTemplatesDirDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tpls"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("TTP_TEMPLATES_DIR", dir)
	if err := NewParser().AddTemplate("tpls"); err == nil || !strings.Contains(err.Error(), "TTP_TEMPLATES_DIR") {
		t.Errorf("AddTemplate = %v, want a TTP_TEMPLATES_DIR directory error", err)
	}
}

// The own results of a root with groups and child templates come after
// every added template's, so a template added later keeps TTP's position.
func TestResultOwnResultsLastAcrossTemplates(t *testing.T) {
	t1 := "<template>\n<group name=\"root_own\">\nhostname {{ host }}\n</group>\n<template>\n<group name=\"i\">\ninterface {{ name }}\n</group>\n</template>\n<template name=\"v\">\n<group name=\"vl\">\nvlan {{ id }}\n</group>\n</template>\n</template>"
	t6 := "<template>\n<template name=\"a\">\n<group name=\"i\">\ninterface {{ name }}\n</group>\n</template>\n<template>\n<group name=\"vl\">\nvlan {{ id }}\n</group>\n</template>\n</template>"
	p := NewParser()
	for _, tpl := range []string{t1, t6} {
		if err := p.AddTemplate(tpl); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.AddInputWithOptions("interface Gi1\nvlan 10\nhostname R1\n", &InputOptions{TemplateName: AllTemplates}); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(p.Result())
	want := `[[{"i":{"name":"Gi1"}}],[{"vl":{"id":"10"}}],[{"i":{"name":"Gi1"}}],[{"vl":{"id":"10"}}],[{"root_own":{"host":"R1"}}]]`
	if string(got) != want {
		t.Errorf("Result = %s\nwant     %s", got, want)
	}
}
