package gottp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeInputFiles writes files (path: text) under a new temporary
// directory and makes it the working directory.
func writeInputFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	t.Setenv("TTP_TEMPLATES_DIR", "")
	return dir
}

// An <input>'s url and a group's input= load files through
// CompileTemplate and Parse too, as in Python TTP (#246, #94, #240):
// relative to the working directory or after the template's base_path,
// with the url, extensions and filters given as attributes or in the tag's
// body. getfilename gives each file's path.
func TestInputFilesLoad(t *testing.T) {
	dir := writeInputFiles(t, map[string]string{
		"a.txt":        "interface Lo1\n",
		"d/data_1.txt": "interface D1\n",
		"d/data_2.log": "interface D2\n",
		"d/other.txt":  "interface D3\n",
	})
	g := "<group name=\"i\">\ninterface {{ name }}\n</group>"
	gf := "<group name=\"i\">\ninterface {{ name }}\n{{ f | set(f) }}\n</group>"
	vars := "<vars>f = \"getfilename\"</vars>\n"
	for name, c := range map[string]struct {
		template string
		inputs   Inputs
		want     string
	}{
		"file":         {`<input name="c" url="a.txt"/>` + "\n" + g, nil, `[{"i":{"name":"Lo1"}}]`},
		"directory":    {`<input name="c" url="d"/>` + "\n" + g, nil, `[{"i":{"name":"D1"}},{"i":{"name":"D2"}},{"i":{"name":"D3"}}]`},
		"extensions":   {`<input name="c" url="d" extensions="log"/>` + "\n" + g, nil, `[{"i":{"name":"D2"}}]`},
		"filters":      {`<input name="c" url="d" filters="data_\d{1,2}"/>` + "\n" + g, nil, `[{"i":{"name":"D1"}},{"i":{"name":"D2"}}]`},
		"base_path":    {`<template base_path="` + dir + `/"><input name="c" url="a.txt"/>` + "\n" + g + "</template>", nil, `[{"i":{"name":"Lo1"}}]`},
		"python body":  {"<input name=\"c\">\nurl = \"d\"\nextensions = [\"txt\"]\nfilters = r\"other\"\n</input>\n" + g, nil, `[{"i":{"name":"D3"}}]`},
		"yaml body":    {"<input name=\"c\" load=\"yaml\">\nurl: [a.txt, d/data_2.log]\n</input>\n" + g, nil, `[{"i":{"name":"Lo1"}},{"i":{"name":"D2"}}]`},
		"json body":    {"<input name=\"c\" load=\"json\">\n{\"url\": \"a.txt\"}\n</input>\n" + g, nil, `[{"i":{"name":"Lo1"}}]`},
		"group input":  {`<group name="i" input="a.txt, d/other.txt">` + "\ninterface {{ name }}\n</group>", nil, `[{"i":{"name":"Lo1"}},{"i":{"name":"D3"}}]`},
		"group glob":   {`<group name="i" input="d/*.txt">` + "\ninterface {{ name }}\n</group>", nil, `[]`},
		"getfilename":  {vars + `<input name="c" url="d" filters="1"/>` + "\n" + gf, nil, `[{"i":{"f":"d/data_1.txt","name":"D1"}}]`},
		"per_template": {`<template results="per_template"><input name="c" url="d"/>` + "\n" + g + "</template>", nil, `{"i":[{"name":"D1"},{"name":"D2"},{"name":"D3"}]}`},
		"passed fills": {`<input name="c" url="a.txt"/>` + "\n" + g, Inputs{"c": "interface P"}, `[{"i":{"name":"P"}}]`},
		"other passed": {`<input name="c" url="a.txt" groups="i"/>` + "\n" + g, Inputs{"Default_Input": "interface P"}, `[{"i":{"name":"Lo1"}},{"i":{"name":"P"}}]`},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			if w := ct.GetWarnings(); len(w) > 0 {
				t.Errorf("warnings: %q", w)
			}
			res, err := ct.Parse(c.inputs, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(res)
			if string(got) != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

// A url that names no file or directory fails the parse: Python TTP would
// parse the path itself as text data.
func TestInputURLMissing(t *testing.T) {
	writeInputFiles(t, nil)
	ct, err := CompileTemplate("<template base_path=\"x\"><input name=\"c\" url=\"/a.txt\"/>\n<group name=\"i\">\ninterface {{ name }}\n</group></template>")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ct.Parse(nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `no file or directory at "x/a.txt"`) || !strings.Contains(err.Error(), "base_path") {
		t.Errorf("Parse error = %v, want a no-file error naming x/a.txt and base_path", err)
	}
}

// An <input> body that isn't input parameters is ignored with a warning,
// as Python TTP ignores it; load="text" makes it data.
func TestInputBodyNotParameters(t *testing.T) {
	ct, err := CompileTemplate("<input name=\"c\">\ninterface Lo1\n</input>\n<group name=\"i\">\ninterface {{ name }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, `load="text"`) {
		t.Errorf("warnings = %q, want one about the body", w)
	}
}

// A source map covers each file's lines, under keys of their own.
func TestInputFilesSourceMap(t *testing.T) {
	writeInputFiles(t, map[string]string{"d/a": "interface A\n", "d/b": "interface B\n"})
	ct, err := CompileTemplate("<input name=\"c\" url=\"d\"/>\n<group name=\"i\">\ninterface {{ name }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(nil, nil, &ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.SourceMap.Inputs); n != 2 {
		t.Errorf("source map has %d inputs, want 2", n)
	}
}
