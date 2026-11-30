package gottp_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// ParserOptions.BasePath is ttp(base_path=...): it goes before every
// template's <input> url and group input= path, unless the template sets
// its own base_path, and child templates get it from their parent (#348).
func TestPythonParserBasePath(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"sub/a.txt":   "i A\n",
		"other/a.txt": "i O\n",
		"a.txt":       "i ROOT\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	calls := []apiCall{
		{Op: "init", BasePath: "sub/"},
		addT("<input url=\"a.txt\"/>\n" + tplG),
		addT("<template base_path=\"other/\">\n<input url=\"a.txt\"/>\n" + tplG + "\n</template>"),
		addT("<group name=\"g\" input=\"a.txt\">\ni {{ n }}\n</group>"),
		addT("<template>\n<template name=\"c\">\n<input url=\"a.txt\"/>\n" + tplG + "\n</template>\n</template>"),
		parse, result,
	}
	want := `[[[[{"g":{"n":"A"}}],[{"g":{"n":"O"}}],[{"g":{"n":"A"}}],[{"g":{"n":"A"}}]]]]`
	got, _ := json.Marshal(normJSON(t, []interface{}{runAPICalls(t, nil, calls)}))
	if string(got) != want {
		t.Errorf("gottp: %s\nwant:  %s", got, want)
	}
	if py := os.Getenv("GOTTP_PYTHON"); py != "" {
		ttp, _ := json.Marshal(normJSON(t, []interface{}{runTTPCalls(t, py, dir, nil, calls)}))
		if string(ttp) != want {
			t.Errorf("TTP:  %s\nwant: %s", ttp, want)
		}
	}

	// Sandbox refuses the read whatever the base path.
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true, BasePath: "sub/"})
	if err := p.AddTemplate("<input url=\"a.txt\"/>\n" + tplG); !errors.Is(err, gottp.ErrSandbox) {
		t.Errorf("sandbox <input url> with BasePath = %v, want ErrSandbox", err)
	}
}

// ttpCustomScopesScript runs TTP's add_function with the scopes
// formatters, returners and variable on the template and data given, and
// prints the result and what the returner got.
const ttpCustomScopesScript = `
import json, sys
from ttp import ttp
template, data = sys.argv[1], sys.argv[2]
got = []
def fmt(data, **kwargs):
    return "F:" + json.dumps(data, sort_keys=True) + ":" + str(kwargs.get("tag"))
def ret(data, **kwargs):
    got.append([data, kwargs.get("tag")])
def var(text, name):
    return name + ":" + str(len(text))
p = ttp(log_level="CRITICAL")
p.add_function(fmt, scope="formatters", name="myfmt")
p.add_function(ret, scope="returners", name="myret")
p.add_function(var, scope="variable", name="myvar")
p.add_template(template)
p.add_input(data)
p.parse()
print(json.dumps({"result": p.result(), "returned": got}))
`

// AddFunction's formatters, returners and variable scopes are TTP's
// (#347): a formatter replaces the output's data with what it returns, a
// returner gets the formatted value and the output's attributes, and a
// variable getter gets the datum's text and name.
func TestPythonParserCustomFormatterReturnerVariable(t *testing.T) {
	const tpl = "<vars>v = \"myvar\"</vars>\n<group name=\"g\">\ni {{ n }}\n{{ v | set(v) }}\n</group>\n<output format=\"myfmt\" returner=\"self, myret\" tag=\"T\"/>"
	const data = "i a\ni b"
	var returned [][]interface{}
	p := gottp.NewParser()
	fmtFn := func(data interface{}, kwargs map[string]interface{}) (interface{}, error) {
		b, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		tag, _ := kwargs["tag"].(string)
		return "F:" + pyJSON(string(b)) + ":" + tag, nil
	}
	if err := p.AddFunction(fmtFn, "formatters", "myfmt"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddFunction(gottp.ReturnerFunc(func(data interface{}, kwargs map[string]interface{}) error {
		returned = append(returned, []interface{}{data, kwargs["tag"]})
		return nil
	}), "returners", "myret"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddFunction(func(text, name string) (interface{}, error) {
		return name + ":" + strconv.Itoa(len(text)), nil
	}, "variable", "myvar"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	for _, w := range p.GetWarnings() {
		if strings.Contains(w, "myfmt") {
			t.Errorf("warning about an added formatter: %s", w)
		}
	}
	if err := p.AddInput(data, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(map[string]interface{}{"result": p.Result(), "returned": returned})
	const want = `{"result":["F:[{\"g\": [{\"n\": \"a\", \"v\": \"text_data:10\"}, {\"n\": \"b\", \"v\": \"text_data:10\"}]}]:T"],"returned":[["F:[{\"g\": [{\"n\": \"a\", \"v\": \"text_data:10\"}, {\"n\": \"b\", \"v\": \"text_data:10\"}]}]:T","T"]]}`
	if string(got) != want {
		t.Errorf("gottp: %s\nwant:  %s", got, want)
	}
	if py := os.Getenv("GOTTP_PYTHON"); py != "" {
		out, err := exec.Command(py, "-I", "-c", ttpCustomScopesScript, tpl, data).Output()
		if err != nil {
			t.Fatalf("python: %v", err)
		}
		if ttp := strings.TrimSpace(string(out)); normJSONString(t, ttp) != normJSONString(t, want) {
			t.Errorf("TTP:  %s\nwant: %s", ttp, want)
		}
	}
}

// pyJSON rewrites compact JSON as Python's json.dumps(sort_keys=True)
// writes it: ", " and ": " separators.
func pyJSON(s string) string {
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	b, _ := json.MarshalIndent(v, "", "")
	out := strings.ReplaceAll(string(b), "\n", "")
	out = strings.ReplaceAll(out, ",", ", ")
	return out
}

func normJSONString(t *testing.T, s string) string {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
