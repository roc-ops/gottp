package gottp_test

// Tests of gottp.PythonParser against Python TTP 0.10.1's ttp class
// (#198, #199, #311). Each case is a list of calls, run on a
// PythonParser; each "result" call records what it returns, and the
// records must be the ones TTP gives, written in the case. With
// GOTTP_PYTHON set, each case also runs through TTP's ttp class, which
// must give the same records, so the expectations are TTP's.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// apiCall is one call of a case: Op names the ttp method.
type apiCall struct {
	Op           string                 `json:"op"`
	Template     string                 `json:"template,omitempty"`
	Name         string                 `json:"name,omitempty"`
	Filters      []string               `json:"filters,omitempty"`
	Data         string                 `json:"data,omitempty"`
	InputName    string                 `json:"input_name,omitempty"`
	TemplateName string                 `json:"template_name,omitempty"`
	Groups       []string               `json:"groups,omitempty"`
	Vars         map[string]interface{} `json:"vars,omitempty"`
	TextData     string                 `json:"text_data,omitempty"`
	Load         string                 `json:"load,omitempty"`
	Key          string                 `json:"key,omitempty"`
	Templates    []string               `json:"templates,omitempty"`
	Structure    string                 `json:"structure,omitempty"`
	Format       string                 `json:"format,omitempty"`
	BasePath     string                 `json:"base_path,omitempty"`
}

// ttpCallsScript runs a case's calls on Python TTP's ttp class, in the
// working directory given, and prints the results of its "result" calls.
const ttpCallsScript = `
import json, os, sys
from ttp import ttp
spec = json.loads(sys.argv[1])
os.chdir(spec["cwd"])
p = ttp(log_level="CRITICAL", vars=spec.get("vars") or {})
out = []
for c in spec["calls"]:
    op = c["op"]
    if op == "add_template":
        kw = {}
        if c.get("name"): kw["template_name"] = c["name"]
        if c.get("filters"): kw["filters"] = c["filters"]
        p.add_template(c["template"], **kw)
    elif op in ("add_input", "set_input"):
        kw = {}
        if c.get("input_name"): kw["input_name"] = c["input_name"]
        if c.get("template_name"): kw["template_name"] = c["template_name"]
        if c.get("groups"): kw["groups"] = c["groups"]
        getattr(p, op)(c["data"], **kw)
    elif op == "clear_input":
        p.clear_input(**({"template_name": c["template_name"]} if c.get("template_name") else {}))
    elif op == "clear_result":
        p.clear_result(templates=c.get("templates"))
    elif op == "add_vars":
        p.add_vars(c["vars"])
    elif op == "add_lookup":
        p.add_lookup(c["name"], text_data=c.get("text_data", ""), load=c.get("load") or "python", key=c.get("key"))
    elif op == "init":
        p = ttp(log_level="CRITICAL", vars=c.get("vars") or {}, base_path=c.get("base_path") or "")
    elif op == "get_template":
        out.append(p.get_template())
    elif op == "get_input_load":
        out.append(json.loads(json.dumps(p.get_input_load())))
    elif op == "parse":
        p.parse()
    elif op == "result":
        kw = {}
        if c.get("templates"): kw["templates"] = c["templates"]
        if c.get("structure"): kw["structure"] = c["structure"]
        if c.get("format"): kw["format"] = c["format"]
        out.append(json.loads(json.dumps(p.result(**kw))))
print(json.dumps(out))
`

// runAPICalls runs calls on a PythonParser made with vars and returns the
// records of its "result" calls.
func runAPICalls(t *testing.T, vars gottp.Vars, calls []apiCall) []interface{} {
	t.Helper()
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: vars})
	var out []interface{}
	for _, c := range calls {
		var err error
		switch c.Op {
		case "add_template":
			err = p.AddTemplateWithOptions(c.Template, &gottp.TemplateOptions{Name: c.Name, Filters: c.Filters})
		case "add_input":
			// TTP logs an input that goes to no template and goes on.
			if err = p.AddInputWithOptions(c.Data, &gottp.InputOptions{InputName: c.InputName, TemplateName: c.TemplateName, Groups: c.Groups}); errors.Is(err, gottp.ErrInputNotBound) {
				err = nil
			}
		case "set_input":
			err = p.SetInput(c.Data, &gottp.InputOptions{InputName: c.InputName, TemplateName: c.TemplateName, Groups: c.Groups})
		case "clear_input":
			if c.TemplateName != "" {
				p.ClearInput(c.TemplateName)
			} else {
				p.ClearInput()
			}
		case "clear_result":
			p.ClearResult(c.Templates...)
		case "add_vars":
			p.AddVars(c.Vars)
		case "add_lookup":
			err = p.AddLookup(c.Name, &gottp.LookupOptions{TextData: c.TextData, Load: c.Load, Key: c.Key})
		case "init":
			// ttp(vars=..., base_path=...): a new parser.
			p = gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: c.Vars, BasePath: c.BasePath})
		case "get_template":
			out = append(out, p.GetTemplate())
		case "get_input_load":
			out = append(out, p.GetInputLoad())
		case "parse":
			err = p.Parse()
		case "result":
			var r interface{}
			r, err = p.ResultWithOptions(&gottp.ResultOptions{Templates: c.Templates, Structure: c.Structure, Format: c.Format})
			out = append(out, r)
		default:
			t.Fatalf("unknown op %q", c.Op)
		}
		if err != nil {
			t.Fatalf("%s: %v", c.Op, err)
		}
	}
	return out
}

// runTTPCalls runs calls on Python TTP's ttp class in cwd.
func runTTPCalls(t *testing.T, py, cwd string, vars gottp.Vars, calls []apiCall) []interface{} {
	t.Helper()
	spec, _ := json.Marshal(map[string]interface{}{"cwd": cwd, "vars": vars, "calls": calls})
	cmd := exec.Command(py, "-I", "-c", ttpCallsScript, string(spec))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	var out []interface{}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("python output %q: %v", stdout.String(), err)
	}
	return out
}

// normJSON returns v as JSON values (maps, slices, float64s), to compare.
func normJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const (
	tplG  = "<group name=\"g\">\ni {{ n }}\n</group>"
	tplH  = "<group name=\"h\">\ni {{ n }}\n</group>"
	tplGH = "<group name=\"g\">\ni {{ n }}\n</group>\n<group name=\"h\">\nj {{ n }}\n</group>"
	tplV  = "<vars>v=\"T\"</vars>\n<group name=\"g.{{ v }}\">\ni {{ n }}\n</group>"
	// tplC has two child templates, one named.
	tplC = "<template>\n<template name=\"c1\">\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>\n<template>\n<group name=\"h\">\ni {{ n }}\n</group>\n</template>\n</template>"
	tplL = "<group name=\"g\">\ni {{ n | lookup(\"L\", add_field=\"v\") }}\n</group>"
	tplT = "<input name=\"I\" load=\"text\">\ni q\n</input>\n<group name=\"g\">\ni {{ n }}\n</group>"
	// tplF records getfilename.
	tplF = "<vars>fn=\"getfilename\"</vars>\n<group name=\"g\">\ni {{ n }}\n{{ fn | set(fn) }}\n</group>"
	// tplP has results="per_template".
	tplP = "<template results=\"per_template\">\n<group name=\"g*\">\ni {{ n }}\n</group>\n</template>"
)

var (
	addT   = func(tpl string) apiCall { return apiCall{Op: "add_template", Template: tpl} }
	addI   = func(data string) apiCall { return apiCall{Op: "add_input", Data: data} }
	parse  = apiCall{Op: "parse"}
	result = apiCall{Op: "result"}
)

type apiCase struct {
	name  string
	vars  gottp.Vars
	calls []apiCall
	want  string // the records, as JSON
}

var apiCases = []apiCase{
	// #198: results add up across parses until clear_result.
	{"results add up", nil, []apiCall{addT(tplG), addI("i a"), parse, parse, result},
		`[[[{"g":{"n":"a"}},{"g":{"n":"a"}}]]]`},
	{"clear_input keeps results", nil, []apiCall{addT(tplG), addI("i a"), parse, {Op: "clear_input"}, addI("i b"), parse, result, {Op: "clear_result"}, result},
		`[[[{"g":{"n":"a"}},{"g":{"n":"b"}}]],[[]]]`},
	{"per_template replaces", nil, []apiCall{addT(tplP), addI("i a"), addI("i b"), parse, parse, result, addI("i c"), parse, result},
		`[[{"g":[{"n":"a"},{"n":"b"}]}],[{"g":[{"n":"a"},{"n":"b"},{"n":"c"}]}]]`},
	{"template input tag adds up", nil, []apiCall{addT(tplT), parse, parse, result},
		`[[[{"g":{"n":"q"}},{"g":{"n":"q"}}]]]`},
	{"clear_input clears input tags", nil, []apiCall{addT(tplT), {Op: "clear_input"}, parse, result},
		`[[[]]]`},
	{"input tag then added input", nil, []apiCall{addT(tplT), {Op: "add_input", Data: "i r", InputName: "I"}, parse, result},
		`[[[{"g":{"n":"q"}},{"g":{"n":"r"}}]]]`},
	// #198: an input is bound to the templates already added.
	{"input before template", nil, []apiCall{addI("i a"), addT(tplG), parse, result},
		`[[[]]]`},
	{"input to templates added before it", nil, []apiCall{addT(tplG), addI("i a"), addT(tplH), parse, result},
		`[[[{"g":{"n":"a"}}],[]]]`},
	{"same text once", nil, []apiCall{addT(tplF), addI("i x"), addI("i x"), parse, result},
		`[[[{"g":{"fn":"text_data","n":"x"}}]]]`},
	// #198: variables added before a template are its defaults.
	{"vars before template", nil, []apiCall{{Op: "add_vars", Vars: map[string]interface{}{"v": "X"}}, addT(tplV), addI("i a"), parse, result},
		`[[[{"g":{"T":{"n":"a"}}}]]]`},
	{"vars after template", nil, []apiCall{addT(tplV), {Op: "add_vars", Vars: map[string]interface{}{"v": "X"}}, addI("i a"), parse, result},
		`[[[{"g":{"X":{"n":"a"}}}]]]`},
	{"vars before and after", nil, []apiCall{{Op: "add_vars", Vars: map[string]interface{}{"v": "X"}}, addT(tplV), {Op: "add_vars", Vars: map[string]interface{}{"v": "Y"}}, addI("i a"), parse, result},
		`[[[{"g":{"Y":{"n":"a"}}}]]]`},
	{"constructor vars", gottp.Vars{"w": "X"}, []apiCall{addT("<group name=\"g.{{ w }}\">\ni {{ n }}\n</group>"), addI("i a"), parse, result},
		`[[[{"g":{"X":{"n":"a"}}}]]]`},
	{"constructor vars under template vars", gottp.Vars{"v": "X"}, []apiCall{addT(tplV), addI("i a"), parse, result},
		`[[[{"g":{"T":{"n":"a"}}}]]]`},
	// #199: template names and child templates.
	{"named template gets no default input", nil, []apiCall{addT("<template name=\"N\">\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>"), addI("i a"), parse, result},
		`[[[]]]`},
	{"template_name", nil, []apiCall{{Op: "add_template", Template: tplG, Name: "X"}, addI("i a"), {Op: "add_input", Data: "i b", TemplateName: "X"}, parse, result, {Op: "result", Structure: "dictionary"}},
		`[[[{"g":{"n":"b"}}]],{"X":[{"g":{"n":"b"}}]}]`},
	{"child templates get no default input", nil, []apiCall{addT(tplC), addI("i a"), parse, result, {Op: "result", Structure: "dictionary"}},
		`[[[],[]],{"1":[],"c1":[]}]`},
	{"input to every template", nil, []apiCall{addT(tplC), {Op: "add_input", Data: "i a", TemplateName: "_all_"}, parse, result},
		`[[[{"g":{"n":"a"}}],[{"h":{"n":"a"}}]]]`},
	{"inputs to child templates by name", nil, []apiCall{addT(tplC), {Op: "add_input", Data: "i a", TemplateName: "1"}, {Op: "add_input", Data: "i b", TemplateName: "c1"}, parse,
		result, {Op: "result", Templates: []string{"c1"}}, {Op: "result", Structure: "flat_list"}},
		`[[[{"g":{"n":"b"}}],[{"h":{"n":"a"}}]],[[{"g":{"n":"b"}}]],[{"g":{"n":"b"}},{"h":{"n":"a"}}]]`},
	{"clear_result of one template", nil, []apiCall{addT(tplC), {Op: "add_input", Data: "i a", TemplateName: "_all_"}, parse, {Op: "clear_result", Templates: []string{"c1"}}, result},
		`[[[],[{"h":{"n":"a"}}]]]`},
	{"clear_input of one template", nil, []apiCall{addT(tplC), {Op: "add_input", Data: "i a", TemplateName: "_all_"}, {Op: "clear_input", TemplateName: "c1"}, parse, result},
		`[[[],[{"h":{"n":"a"}}]]]`},
	{"set_input", nil, []apiCall{addT(tplC), {Op: "add_input", Data: "i a", TemplateName: "_all_"}, {Op: "set_input", Data: "i z", TemplateName: "c1"}, parse, result},
		`[[[{"g":{"n":"z"}}],[{"h":{"n":"a"}}]]]`},
	{"filters leave out the root", nil, []apiCall{{Op: "add_template", Template: tplC, Filters: []string{"c1"}}, {Op: "add_input", Data: "i a", TemplateName: "_all_"}, parse, result},
		`[[[{}]]]`},
	{"filters name the root and a child", nil, []apiCall{{Op: "add_template", Template: tplC, Filters: []string{"_root_template_", "c1"}}, {Op: "add_input", Data: "i a", TemplateName: "_all_"}, parse, result},
		`[[[{"g":{"n":"a"}}]]]`},
	{"filters without the template", nil, []apiCall{{Op: "add_template", Template: tplG, Filters: []string{"zz"}}, addI("i a"), parse, result},
		`[[[{}]]]`},
	// #199: groups.
	{"groups", nil, []apiCall{addT(tplGH), {Op: "add_input", Data: "i a\nj b", Groups: []string{"h"}}, parse, result},
		`[[[{"h":{"n":"b"}}]]]`},
	{"groups of an input name add up", nil, []apiCall{addT(tplGH), {Op: "add_input", Data: "i a\nj b", Groups: []string{"h"}}, {Op: "add_input", Data: "i c\nj d", Groups: []string{"g"}}, parse, result},
		`[[[{"g":{"n":"a"},"h":{"n":"b"}},{"g":{"n":"c"},"h":{"n":"d"}}]]]`},
	{"groups of two inputs", nil, []apiCall{addT(tplGH), {Op: "add_input", Data: "i a\nj b", InputName: "x", Groups: []string{"h"}}, {Op: "add_input", Data: "i c\nj d", Groups: []string{"g"}}, parse, result},
		`[[[{"h":{"n":"b"}},{"g":{"n":"c"}}]]]`},
	// #199: result's format.
	{"result format", nil, []apiCall{addT(tplG), addI("i a"), parse, {Op: "result", Format: "json"}, {Op: "result", Format: "json", Structure: "dictionary"}, {Op: "result", Format: "yaml", Structure: "flat_list"}},
		`[["[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]"],{"_root_template_":"[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]"},["- g:\n    n: a\n"]]`},
	// #199: add_lookup goes to the templates already added.
	{"lookup after template", nil, []apiCall{addT(tplL), {Op: "add_lookup", Name: "L", TextData: "a = \"AA\""}, addI("i a"), parse, result},
		`[[[{"g":{"n":"a","v":"AA"}}]]]`},
	{"lookup before template", nil, []apiCall{{Op: "add_lookup", Name: "L", TextData: "a = \"AA\""}, addT(tplL), addI("i a"), parse, result},
		`[[[{"g":{"n":"a"}}]]]`},
	{"lookup replaces the template's", nil, []apiCall{addT("<lookup name=\"L\" load=\"python\">\na = \"T\"\n</lookup>\n" + tplL), {Op: "add_lookup", Name: "L", TextData: "a = \"AA\""}, addI("i a"), parse, result},
		`[[[{"g":{"n":"a","v":"AA"}}]]]`},
	{"csv lookup", nil, []apiCall{addT(tplL), {Op: "add_lookup", Name: "L", TextData: "k,v\na,AA", Load: "csv", Key: "k"}, addI("i a"), parse, result},
		`[[[{"g":{"n":"a","v":{"v":"AA"}}}]]]`},
	// #347: get_template and get_input_load.
	{"get_template", nil, []apiCall{addT(tplT), addT("<vars>\na = 1\n</vars>\n<group name=\"x&amp;&quot;\ty\" contains=\"a\" method='table'>\nint {{ x }}\n</group>\n<output\nreturner=\"self\"/>\n<!-- c -->\n<lookup name=\"l\"></lookup>"),
		addT("interface {{ x }}\n description \"q\" &amp; &lt;b&gt; > 's'"), addT(tplC), {Op: "get_template"}},
		`["<template>\n<input name=\"I\" load=\"text\">\ni q\n</input>\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>\n<template>\n<vars>\na = 1\n</vars>\n<group name=\"x&amp;&quot; y\" contains=\"a\" method=\"table\">\nint {{ x }}\n</group>\n<output returner=\"self\" />\n\n<lookup name=\"l\" />\n</template>\n<template><group name=\"_anonymous_\">\ninterface {{ x }}\n description \"q\" &amp; &lt;b&gt; &gt; 's'\n</group></template>\n<template name=\"c1\">\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>\n<template>\n<group name=\"h\">\ni {{ n }}\n</group>\n</template>"]`},
	{"get_input_load", nil, []apiCall{addT("<input name=\"I\" load=\"yaml\">\nk: 1\nl: [a, b]\n</input>\n<input name=\"T\" load=\"text\">\ni x\n</input>\n<input name=\"P\">\nurl = \"/nonexistent\"\nextensions = [\"txt\"]\n</input>\n<group name=\"g\" input=\"I\">\ni {{ n }}\n</group>"),
		addI("i X"), addT("<template name=\"a\"><input load=\"yaml\">x: 1</input><group>i {{ i }}</group></template>\n<template><group>j {{ j }}</group></template>"), {Op: "get_input_load"}},
		`[{"_root_template_":{"Default_Input":{},"I":{"k":1,"l":["a","b"]},"P":{"extensions":["txt"],"url":"/nonexistent"},"T":{}},"a":{"Default_Input":{"x":1}},"1":{}}]`},
	{"get_input_load of group input paths", nil, []apiCall{addT("<input name=\"I\" load=\"yaml\">\nk: 1\n</input>\n<group name=\"g\" input=\"some/path, I\">\ni {{ n }}\n<group name=\"c\" input=\"other/path\">\nx {{ x }}\n</group>\n</group>\n<group name=\"z\" input=\"dir/\">\nz {{ n }}\n</group>"), {Op: "get_input_load"}},
		`[{"_root_template_":{"I":{"k":1},"some/path":{},"dir/":{}}}]`},
	// #370: rlookup takes an added table's keys in their written order.
	{"rlookup takes an added ini section's order", nil, []apiCall{addT("<group name=\"g\">\n{{ x | rlookup(\"aux.s\", \"t\") }} b\n</group>"), {Op: "add_lookup", Name: "aux", TextData: "[s]\nsw = Switch\ncore = Core\n", Load: "ini"}, addI("core-sw b"), parse, result},
		`[[[{"g":{"t":"Switch","x":"core-sw"}}]]]`},
	{"rlookup takes an added table's top-level order", nil, []apiCall{addT("<group name=\"g\">\n{{ x | rlookup(\"aux\", \"t\") }} b\n</group>"), {Op: "add_lookup", Name: "aux", TextData: "sw = \"Switch\"\ncore = \"Core\"\n"}, addI("core-sw b"), parse, result},
		`[[[{"g":{"t":"Switch","x":"core-sw"}}]]]`},
}

func TestPythonParserMatchesTTP(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	for _, c := range apiCases {
		t.Run(c.name, func(t *testing.T) {
			got := normJSON(t, runAPICalls(t, c.vars, c.calls))
			var want interface{}
			if err := json.Unmarshal([]byte(c.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				g, _ := json.Marshal(got)
				t.Errorf("gottp: %s\nwant:  %s", g, c.want)
			}
			if py == "" {
				return
			}
			ttp := normJSON(t, runTTPCalls(t, py, t.TempDir(), c.vars, c.calls))
			if !reflect.DeepEqual(ttp, want) {
				g, _ := json.Marshal(ttp)
				t.Errorf("TTP:  %s\nwant: %s", g, c.want)
			}
		})
	}
}

// AddInput reads a file or directory path given as data, as TTP's
// add_input does (#311). TTP takes a directory's files in the file
// system's order, gottp by name, so the directory holds one file here and
// the order is checked on gottp alone.
func TestPythonParserInputPaths(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("one/a.txt", "i A\n")
	write("two/b.txt", "i B\n")
	write("two/a.txt", "i A\n")
	write("f.txt", "i F\n")
	t.Chdir(dir)

	calls := []apiCall{addT(tplF), addI("one"), addI("f.txt"), addI("f.txt"), addI("one/a.txt"), parse, result}
	want := `[[[{"g":{"fn":"one/a.txt","n":"A"}},{"g":{"fn":"f.txt","n":"F"}}]]]`
	got, _ := json.Marshal(normJSON(t, runAPICalls(t, nil, calls)))
	if string(got) != want {
		t.Errorf("gottp: %s\nwant:  %s", got, want)
	}
	if py := os.Getenv("GOTTP_PYTHON"); py != "" {
		ttp, _ := json.Marshal(normJSON(t, runTTPCalls(t, py, dir, nil, calls)))
		if string(ttp) != want {
			t.Errorf("TTP:  %s\nwant: %s", ttp, want)
		}
	}

	// A directory's files, by name.
	got, _ = json.Marshal(normJSON(t, runAPICalls(t, nil, []apiCall{addT(tplF), addI("two"), parse, result})))
	if want := `[[[{"g":{"fn":"two/a.txt","n":"A"}},{"g":{"fn":"two/b.txt","n":"B"}}]]]`; string(got) != want {
		t.Errorf("directory: %s\nwant:       %s", got, want)
	}

	// With Sandbox the data is text, and no file is read.
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	if err := p.AddTemplate(tplF); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput("f.txt", ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, _ = json.Marshal(p.Result())
	if want := `[[{}]]`; string(got) != want {
		t.Errorf("sandbox: %s, want %s", got, want)
	}
	if err := p.AddLookup("L", &gottp.LookupOptions{Include: "f.txt"}); !errors.Is(err, gottp.ErrSandbox) {
		t.Errorf("sandbox AddLookup with Include = %v, want ErrSandbox", err)
	}
	if _, err := p.ResultWithOptions(&gottp.ResultOptions{Format: "json", Returner: "terminal"}); !errors.Is(err, gottp.ErrSandbox) {
		t.Errorf("sandbox returner=terminal = %v, want ErrSandbox", err)
	}
}

// AddFunction adds a custom function, called whether it was added before
// or after the template, as TTP's add_function.
func TestPythonParserAddFunction(t *testing.T) {
	upper := func(v interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
		return strings.ToUpper(v.(string)), nil
	}
	for _, before := range []bool{true, false} {
		p := gottp.NewParser()
		if before {
			if err := p.AddFunction(upper, "match", "myup"); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.AddTemplate("<group name=\"g\">\ni {{ n | myup }}\n</group>"); err != nil {
			t.Fatal(err)
		}
		if !before {
			if err := p.AddFunction(gottp.MatchFunc(upper), "match", "myup"); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.AddInput("i a", ""); err != nil {
			t.Fatal(err)
		}
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(p.Result())
		if want := `[[{"g":{"n":"A"}}]]`; string(got) != want {
			t.Errorf("before=%v: %s, want %s", before, got, want)
		}
		for _, w := range p.GetWarnings() {
			if strings.Contains(w, "myup") {
				t.Errorf("before=%v: warning about an added function: %s", before, w)
			}
		}
	}

	// TTP's add_function example: a group function called as a group
	// attribute.
	p := gottp.NewParser()
	err := p.AddFunction(func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
		data["description"] = strings.ToUpper(data["description"].(string))
		return data, true, nil
	}, "group", "myFun")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AddTemplate("<input load=\"text\">\ninterface Lo1\n description this interface has description\n</input>\n<group myFun=\"upper=True\">\ninterface {{ interface }}\n description {{ description | ORPHRASE }}\n</group>"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(p.Result())
	if want := `[[[{"description":"THIS INTERFACE HAS DESCRIPTION","interface":"Lo1"}]]]`; string(got) != want {
		t.Errorf("group attribute function: %s, want %s", got, want)
	}

	for _, c := range []struct {
		fn           interface{}
		scope, name  string
		errSubstring string
	}{
		{upper, "match", "", "name is required"},
		{upper, "returners", "r", "ReturnerFunc"},
		{upper, "bogus", "r", "scope"},
		{upper, "group", "g", "GroupFunc"},
	} {
		if err := gottp.NewParser().AddFunction(c.fn, c.scope, c.name); err == nil || !strings.Contains(err.Error(), c.errSubstring) {
			t.Errorf("AddFunction(%s, %q) = %v, want an error with %q", c.scope, c.name, err, c.errSubstring)
		}
	}
}

// An input added to no template is reported, as TTP logs it.
func TestPythonParserWarnsUnboundInput(t *testing.T) {
	p := gottp.NewParser()
	_ = p.AddInput("i a", "")
	if err := p.AddTemplate("<template name=\"N\">\n" + tplG + "\n</template>"); err != nil {
		t.Fatal(err)
	}
	_ = p.AddInput("i a", "")
	w := strings.Join(p.GetWarnings(), "\n")
	if !strings.Contains(w, "no templates to add the input to") || !strings.Contains(w, `no template is named "_root_template_"`) {
		t.Errorf("warnings = %q", w)
	}
}

// A template's outputs run on all its results, those of earlier parses
// included (TTP fails on a second parse when an output formats them).
func TestPythonParserOutputsOnAllResults(t *testing.T) {
	p := gottp.NewParser()
	if err := p.AddTemplate(tplG + "\n<output format=\"json\"/>"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"i a", "i b"} {
		if err := p.SetInput(d, nil); err != nil {
			t.Fatal(err)
		}
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
	}
	got := p.Result()
	if s, _ := got[0].(string); !strings.Contains(s, `"a"`) || !strings.Contains(s, `"b"`) {
		t.Errorf("Result = %q, want both parses' results formatted", got)
	}
}

// AddInput reports an input that goes to no template with
// ErrInputNotBound, and AddFunction refuses a nil function.
func TestPythonParserInputNotBoundAndNilFunction(t *testing.T) {
	p := gottp.NewParser()
	if err := p.AddInput("i a", ""); !errors.Is(err, gottp.ErrInputNotBound) {
		t.Errorf("AddInput before AddTemplate: %v, want ErrInputNotBound", err)
	}
	if err := p.AddTemplate("<template name=\"t\">\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput("i a", ""); !errors.Is(err, gottp.ErrInputNotBound) {
		t.Errorf("AddInput to a named template: %v, want ErrInputNotBound", err)
	}
	if err := p.AddInputWithOptions("i a", &gottp.InputOptions{TemplateName: "t"}); err != nil {
		t.Errorf("AddInputWithOptions to t: %v", err)
	}
	if err := p.AddFunction(gottp.MatchFunc(nil), "match", "f"); err == nil {
		t.Error("AddFunction(nil) succeeded")
	}
}
