package gottp_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// CompileOptions.Vars are variables the template compiles with, so a match
// variable's chain() and re() can name them, as ParserOptions.Vars and TTP's
// ttp(vars=...) (#372). The template's <vars> override them; the vars
// passed to Parse override both.
func TestCompileOptionsVars(t *testing.T) {
	const tpl = "<vars>\nsite = \"tplsite\"\n</vars>\n<group name=\"i\">\ninterface {{ name | chain(\"fns\") }}\n descr {{ d | re(\"DESC\") }}\n {{ s | set(\"site\") }}\n {{ o | set(\"other\") }}\n</group>\n"
	const data = "interface Gi1\n descr hello\n"
	vars := gottp.Vars{"fns": "upper | append('X')", "DESC": `h\w+`, "site": "varsite", "other": "o1"}
	ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	if w := ct.GetWarnings(); len(w) > 0 {
		t.Errorf("warnings: %q", w)
	}
	got, err := ct.Parse(gottp.Inputs{"x": data}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"i":{"d":"hello","name":"GI1X","o":"o1","s":"tplsite"}}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("got %s\nwant %s", b, want)
	}
	// The same as ParserOptions.Vars, TTP's ttp(vars=...).
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: vars})
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput(data, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p.Result()[0]); string(b) != want {
		t.Errorf("PythonParser: %s\nwant %s", b, want)
	}
	// Parse's vars override them.
	got, err = ct.Parse(gottp.Inputs{"x": data}, gottp.Vars{"other": "o2"}, &gottp.ParseOptions{Vars: map[string]interface{}{"site": "optsite"}})
	if err != nil {
		t.Fatal(err)
	}
	want = `[{"i":{"d":"hello","name":"GI1X","o":"o2","s":"optsite"}}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("parse vars: %s\nwant %s", b, want)
	}
	// Without them the compile warns and chain() is dropped.
	plain, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.GetWarnings()) == 0 {
		t.Error("no warning without CompileOptions.Vars")
	}
	// Child templates get them too.
	child, err := gottp.CompileTemplateWithOptions("<template>\n<template name=\"c\">\n"+tpl+"</template>\n</template>", &gottp.CompileOptions{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	got, err = child.Parse(gottp.Inputs{"x": data}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(got); string(b) != `[[{"i":{"d":"hello","name":"GI1X","o":"o1","s":"tplsite"}}]]` {
		t.Errorf("child: %s", b)
	}
}

// A source map's input read from a file says which file (#312).
func TestSourceMapInputFile(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("i "+f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tpl := "<input name=\"devices\" url=\"" + dir + "\"/>\n<group name=\"g\">\ni {{ n }}\n</group>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"text": "i t"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for key, in := range res.SourceMap.Inputs {
		files[strings.ReplaceAll(key, "\x00", "#")] = in.File
	}
	want := map[string]string{
		"devices":   filepath.Join(dir, "a.txt"),
		"devices#1": filepath.Join(dir, "b.txt"),
		"text":      "",
	}
	if !reflect.DeepEqual(files, want) {
		t.Errorf("files = %v, want %v", files, want)
	}
	b, _ := json.Marshal(res.SourceMap.Inputs["text"])
	if strings.Contains(string(b), `"File"`) {
		t.Errorf("text input's JSON has File: %s", b)
	}
}

// Functions.Formatter, Returner and Variable work through CompileOptions
// and ParseOptions, and the Sandbox option allows a custom returner, even
// one named as a built-in it refuses.
func TestCustomFormatterReturnerVariableFunctions(t *testing.T) {
	const tpl = "<vars>h = \"gethostname\"</vars>\n<group name=\"g\">\ni {{ n }}\n{{ h | set(h) }}\n</group>\n<output format=\"up\" returner=\"terminal, self\"/>"
	var printed []interface{}
	fns := &gottp.Functions{
		Formatter: map[string]gottp.FormatterFunc{"up": func(data interface{}, kwargs map[string]interface{}) (interface{}, error) {
			b, _ := json.Marshal(data)
			return strings.ToUpper(string(b)), nil
		}},
		Returner: map[string]gottp.ReturnerFunc{"terminal": func(data interface{}, kwargs map[string]interface{}) error {
			printed = append(printed, data)
			return nil
		}},
		Variable: map[string]gottp.VariableFunc{"gethostname": func(text, name string) (interface{}, error) {
			return "host-" + name, nil
		}},
	}
	want := `[{"G":{"H":"HOST-TEXT_DATA","N":"A"}}]`
	for _, where := range []string{"compile", "parse"} {
		printed = nil
		opts := &gottp.CompileOptions{Sandbox: true}
		var popts *gottp.ParseOptions
		if where == "compile" {
			opts.Functions = fns
		} else {
			popts = &gottp.ParseOptions{Functions: fns}
		}
		ct, err := gottp.CompileTemplateWithOptions(tpl, opts)
		if where == "parse" {
			// The compile doesn't know the parse's returner.
			if !errors.Is(err, gottp.ErrSandbox) {
				t.Fatalf("parse: compile = %v, want ErrSandbox", err)
			}
			ct, err = gottp.CompileTemplate(tpl)
		}
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		for _, w := range ct.GetWarnings() {
			if strings.Contains(w, `"up"`) && where == "compile" {
				t.Errorf("%s: warning about a custom formatter: %s", where, w)
			}
		}
		got, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, popts)
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		if got != want || len(printed) != 1 || printed[0] != want {
			t.Errorf("%s: got %v, returned %v; want %s", where, got, printed, want)
		}
	}

	// An error fails the parse.
	boom := errors.New("boom")
	for name, f := range map[string]*gottp.Functions{
		"formatter": {Formatter: map[string]gottp.FormatterFunc{"up": func(interface{}, map[string]interface{}) (interface{}, error) { return nil, boom }}},
		"returner":  {Returner: map[string]gottp.ReturnerFunc{"terminal": func(interface{}, map[string]interface{}) error { return boom }}},
		"variable":  {Variable: map[string]gottp.VariableFunc{"gethostname": func(string, string) (interface{}, error) { return nil, boom }}},
	} {
		ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Functions: f})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil); !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want boom", name, err)
		}
	}
}

// CompileOptions.Vars are saved with the compiled template, so a template
// loaded from a save parses with them as the compiled one does (#372).
func TestCompileOptionsVarsSaveLoad(t *testing.T) {
	const tpl = "<group name=\"i\">\ninterface {{ name | chain(\"fns\") }}\n {{ s | set(\"site\") }}\n</group>\n"
	vars := gottp.Vars{"fns": "upper", "site": "varsite", "n": []interface{}{1, map[string]interface{}{"k": "v"}}}
	ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"i":{"name":"GI1","s":"varsite"}}]`
	for _, format := range []string{"gob", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			b, err := gottp.SaveCompiledTemplate(ct, format)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := gottp.LoadCompiledTemplate(b, format)
			if err != nil {
				t.Fatal(err)
			}
			got, err := loaded.Parse(gottp.Inputs{"x": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := json.Marshal(got); string(b) != want {
				t.Errorf("got %s\nwant %s", b, want)
			}
			// A load's options.Vars are added over the saved ones.
			loaded, err = gottp.LoadCompiledTemplateWithOptions(b, gottp.SerializationFormat(format), &gottp.CompileOptions{Vars: gottp.Vars{"site": "loadsite"}})
			if err != nil {
				t.Fatal(err)
			}
			got, err = loaded.Parse(gottp.Inputs{"x": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := json.Marshal(got); string(b) != `[{"i":{"name":"GI1","s":"loadsite"}}]` {
				t.Errorf("with load vars: got %s", b)
			}
		})
	}
}

// A group chain= naming a CompileOptions.Vars or ParserOptions.Vars
// variable reads the chain from it without a warning (#372). TTP 0.10.1
// gives [[{"g": {"n": "a", "y": "x"}}]] for ttp(vars=...).
func TestGroupChainCompileVarNoWarning(t *testing.T) {
	const tpl = "<group name=\"g\" chain=\"c1\">\ni {{ n }}\n</group>"
	vars := gottp.Vars{"c1": "contains('n') | set('x', 'y')"}
	ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	if w := ct.GetWarnings(); len(w) > 0 {
		t.Errorf("CompileOptions.Vars warnings: %q", w)
	}
	got, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(got); string(b) != `[{"g":{"n":"a","y":"x"}}]` {
		t.Errorf("got %s", b)
	}
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: vars})
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	if w := p.GetWarnings(); len(w) > 0 {
		t.Errorf("ParserOptions.Vars warnings: %q", w)
	}
}
