package test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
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
		inputs   gottp.Inputs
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
		"passed fills": {`<input name="c" url="a.txt"/>` + "\n" + g, gottp.Inputs{"c": "interface P"}, `[{"i":{"name":"P"}}]`},
		"other passed": {`<input name="c" url="a.txt" groups="i"/>` + "\n" + g, gottp.Inputs{"Default_Input": "interface P"}, `[{"i":{"name":"Lo1"}},{"i":{"name":"P"}}]`},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(c.template)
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
	ct, err := gottp.CompileTemplate("<template base_path=\"x\"><input name=\"c\" url=\"/a.txt\"/>\n<group name=\"i\">\ninterface {{ name }}\n</group></template>")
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
	ct, err := gottp.CompileTemplate("<input name=\"c\">\ninterface Lo1\n</input>\n<group name=\"i\">\ninterface {{ name }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, `load="text"`) {
		t.Errorf("warnings = %q, want one about the body", w)
	}
}

// A body that loads as a value that isn't a dict fails the compile, as
// Python TTP's get_attributes fails on it with an AttributeError; a falsy
// value, and a Python body that is one string literal (a docstring, which
// exec gives as {"__doc__": ...}), are ignored, as in TTP.
func TestInputBodyNotDict(t *testing.T) {
	g := "\n<group name=\"i\">\ninterface {{ name }}\n</group>"
	for _, body := range []string{
		"<input load=\"yaml\">\njust a string\n</input>",
		"<input load=\"yaml\">\n- a\n- b\n</input>",
		"<input load=\"yaml\">\n5\n</input>",
		"<input load=\"json\">\n[\"a\"]\n</input>",
		"<input>\n[1, 2]\n</input>",
		"<input>\nTrue\n</input>",
	} {
		_, err := gottp.CompileTemplate(body + g)
		if err == nil || !strings.Contains(err.Error(), "AttributeError") {
			t.Errorf("CompileTemplate(%q) error = %v, want an AttributeError", body, err)
		}
	}
	for _, body := range []string{
		"<input>\n\"abc\"\n</input>",
		"<input>\n[]\n</input>",
		"<input load=\"yaml\">\na: [\n</input>",
		"<input>\ninterface Lo1\n</input>",
	} {
		ct, err := gottp.CompileTemplate(body + g)
		if err != nil {
			t.Errorf("CompileTemplate(%q): %v", body, err)
			continue
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Lo1\n"}, nil, nil)
		got, _ := json.Marshal(res)
		if err != nil || string(got) != `[{"i":{"name":"Lo1"}}]` {
			t.Errorf("%q: Parse = %s, %v", body, got, err)
		}
	}
}

// A load="text" tag without a body reads its url, as Python TTP's
// load_data does; with a body, the body is its data. load is read without
// the spaces around it.
func TestInputLoadTextURL(t *testing.T) {
	writeInputFiles(t, map[string]string{"a.txt": "interface Lo1\n"})
	g := "\n<group name=\"i\">\ninterface {{ name }}\n</group>"
	for template, want := range map[string]string{
		`<input load="text" url="a.txt"/>` + g:                           `[{"i":{"name":"Lo1"}}]`,
		"<input load=\"text\" url=\"a.txt\">\ninterface B\n</input>" + g: `[{"i":{"name":"B"}}]`,
		"<input load=\"text \">\ninterface S\n</input>" + g:              `[{"i":{"name":"S"}}]`,
	} {
		ct, err := gottp.CompileTemplate(template)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.Parse(nil, nil, nil)
		got, _ := json.Marshal(res)
		if err != nil || string(got) != want {
			t.Errorf("%q: Parse = %s, %v; want %s", template, got, err, want)
		}
	}
}

// A child template has the top template's base_path unless it sets its
// own, as Python TTP passes base_path to its child templates.
func TestInputChildTemplateBasePath(t *testing.T) {
	dir := writeInputFiles(t, map[string]string{
		"a.txt":       "interface Lo1\n",
		"d/other.txt": "interface D3\n",
		"own/a.txt":   "interface Own\n",
	})
	g := "\n<group name=\"i\">\ninterface {{ name }}\n</group>"
	ct, err := gottp.CompileTemplate(`<template base_path="` + dir + `/">` +
		`<template name="t1"><input url="a.txt"/>` + g + `</template>` +
		`<template name="t2"><group name="i" input="d/other.txt">` + "\ninterface {{ name }}\n</group></template>" +
		`<template name="t3" base_path="` + dir + `/own/"><input url="a.txt"/>` + g + `</template>` +
		`</template>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(res)
	if want := `[[{"i":{"name":"Lo1"}}],[{"i":{"name":"D3"}}],[{"i":{"name":"Own"}}]]`; string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A source map covers each file's lines, under keys of their own.
func TestInputFilesSourceMap(t *testing.T) {
	writeInputFiles(t, map[string]string{"d/a": "interface A\n", "d/b": "interface B\n"})
	ct, err := gottp.CompileTemplate("<input name=\"c\" url=\"d\"/>\n<group name=\"i\">\ninterface {{ name }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(nil, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.SourceMap.Inputs); n != 2 {
		t.Errorf("source map has %d inputs, want 2", n)
	}
}
