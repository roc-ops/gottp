package test

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Child <template>s (#77, #281): Python TTP parses each child as a template
// of its own, with its own results, inputs, vars, lookups, macros and
// outputs. The ttpsuite repros (issue77_*, issue281_*) pin the results
// against TTP 0.10.1; these tests cover the Go API around them.

const twoChildren = `<template>
<template name="t1">
<group name="a">
A {{ x }}
</group>
</template>
<template>
<group name="b">
B {{ y }}
</group>
</template>
</template>`

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestChildTemplatesStructure(t *testing.T) {
	ct, err := gottp.CompileTemplate(twoChildren)
	if err != nil {
		t.Fatal(err)
	}
	if !ct.HasChildTemplates() {
		t.Error("HasChildTemplates = false")
	}
	if got := strings.Join(ct.TemplateNames(), ","); got != "t1,1" {
		t.Errorf("TemplateNames = %s, want t1,1 (an unnamed child is named by its index, as in TTP)", got)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\nB 2\n"}
	for _, tt := range []struct {
		structure string
		want      string
	}{
		// TTP: result() and result(structure="dictionary").
		{"", `[[{"a":{"x":"1"}}],[{"b":{"y":"2"}}]]`},
		{gottp.StructureList, `[[{"a":{"x":"1"}}],[{"b":{"y":"2"}}]]`},
		{gottp.StructureDictionary, `{"1":[{"b":{"y":"2"}}],"t1":[{"a":{"x":"1"}}]}`},
		// result(structure="flat_list") (#302).
		{gottp.StructureFlatList, `[{"a":{"x":"1"}},{"b":{"y":"2"}}]`},
	} {
		got, err := ct.Parse(inputs, nil, &gottp.ParseOptions{Structure: tt.structure})
		if err != nil {
			t.Fatal(err)
		}
		if s := mustJSON(t, got); s != tt.want {
			t.Errorf("Structure %q: Parse = %s, want %s", tt.structure, s, tt.want)
		}
	}
	if _, err := ct.Parse(inputs, nil, &gottp.ParseOptions{Structure: "flat"}); err == nil {
		t.Error("Structure \"flat\": no error")
	}
}

// A template without child templates keeps its result shape by default;
// Structure wraps it as TTP's result(structure=...) does.
func TestNoChildTemplatesStructure(t *testing.T) {
	ct, err := gottp.CompileTemplate("<template name=\"x\">\n<group name=\"a\">\nA {{ x }}\n</group>\n</template>")
	if err != nil {
		t.Fatal(err)
	}
	if ct.HasChildTemplates() {
		t.Error("HasChildTemplates = true")
	}
	if got := strings.Join(ct.TemplateNames(), ","); got != "x" {
		t.Errorf("TemplateNames = %s, want x", got)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\n"}
	for structure, want := range map[string]string{
		"":                        `[{"a":{"x":"1"}}]`,
		gottp.StructureList:       `[[{"a":{"x":"1"}}]]`,
		gottp.StructureDictionary: `{"x":[{"a":{"x":"1"}}]}`,
		gottp.StructureFlatList:   `[{"a":{"x":"1"}}]`,
	} {
		got, err := ct.Parse(inputs, nil, &gottp.ParseOptions{Structure: structure})
		if err != nil {
			t.Fatal(err)
		}
		if s := mustJSON(t, got); s != want {
			t.Errorf("Structure %q: Parse = %s, want %s", structure, s, want)
		}
	}
	unnamed, err := gottp.CompileTemplate("<group name=\"a\">\nA {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(unnamed.TemplateNames(), ","); got != "_root_template_" {
		t.Errorf("TemplateNames = %s, want _root_template_", got)
	}
}

// Vars passed to the parse reach every child template, as ttp(vars=...)
// does; the root's <vars> don't (#281), nor do another child's.
func TestChildTemplatesVars(t *testing.T) {
	tpl := `<template>
<vars>mode = "root"</vars>
<template name="c1">
<vars>site = "s1"</vars>
<group name="a">
A {{ x }}
{{ m | set("mode") }}
{{ s | set("site") }}
</group>
</template>
<template name="c2">
<group name="b">
B {{ y }}
{{ m | set("mode") }}
{{ s | set("site") }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, "its own <vars> tags are ignored") {
		t.Errorf("warnings = %q, want the ignored root <vars> warning", w)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\nB 2\n"}
	got, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[[{"a":{"m":"mode","s":"s1","x":"1"}}],[{"b":{"m":"mode","s":"site","y":"2"}}]]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse = %s, want %s", s, want)
	}
	got, err = ct.Parse(inputs, gottp.Vars{"mode": "passed"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = `[[{"a":{"m":"passed","s":"s1","x":"1"}}],[{"b":{"m":"passed","s":"site","y":"2"}}]]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse with vars = %s, want %s", s, want)
	}
	got, err = ct.Parse(inputs, nil, &gottp.ParseOptions{Vars: map[string]interface{}{"site": "opt"}})
	if err != nil {
		t.Fatal(err)
	}
	want = `[[{"a":{"m":"mode","s":"opt","x":"1"}}],[{"b":{"m":"mode","s":"opt","y":"2"}}]]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse with ParseOptions.Vars = %s, want %s", s, want)
	}
}

// A child template's chain() doesn't see its parent's <vars> (#843): as in
// Python TTP 0.10.1, it is dropped with a warning naming the variable and
// the match is kept. The [[]] of #843 is the input, not the chain():
// PythonParser.AddInput, like TTP's add_input, gives the data to the root
// template only, so the child parses nothing, with or without the chain().
// TTP's ttp(data=...) gives it to every template (AllTemplates).
func TestChildTemplatesChainParentVars(t *testing.T) {
	const chained = "<vars>\nv = \"upper\"\n</vars>\n<template>\n<group name=\"g\">\n{{ a | chain(\"v\") }} {{ b }}\n</group>\n</template>\n"
	plain := strings.Replace(chained, ` | chain("v")`, "", 1)
	const data = "foo bar\nbaz qux\n"
	// Python TTP 0.10.1, ttp(data=..., template=...).result() for both.
	const want = `[[{"g":[{"a":"foo","b":"bar"},{"a":"baz","b":"qux"}]}]]`
	for _, tc := range []struct {
		name, template string
		warn           bool
	}{{"chain", chained, true}, {"no chain", plain, false}} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.template)
			if err != nil {
				t.Fatal(err)
			}
			warned := strings.Contains(strings.Join(ct.GetWarnings(), "\n"), `match variable "a": chain("v") names no variable the template is built with`)
			if warned != tc.warn {
				t.Errorf("chain warning = %v, want %v: %q", warned, tc.warn, ct.GetWarnings())
			}
			got, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if s := mustJSON(t, got); s != want {
				t.Errorf("Parse = %s, want %s", s, want)
			}
			p := gottp.NewParser()
			if err := p.AddTemplate(tc.template); err != nil {
				t.Fatal(err)
			}
			if err := p.AddInputWithOptions(data, &gottp.InputOptions{TemplateName: gottp.AllTemplates}); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			if s := mustJSON(t, p.Result()); s != want {
				t.Errorf("AddInput to AllTemplates = %s, want %s", s, want)
			}
			// Python TTP 0.10.1, add_input(data) to the root template, logs
			// the missing chain var (for the chained template) but parses
			// nothing: [[]]. gottp's AddInput fails, saying so.
			p = gottp.NewParser()
			if err := p.AddTemplate(tc.template); err != nil {
				t.Fatal(err)
			}
			if err := p.AddInput(data, ""); err == nil || !strings.Contains(err.Error(), `AddInput: no template is named "_root_template_"`) {
				t.Errorf("AddInput to the root template: err = %v, want the no-template error", err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			if s := mustJSON(t, p.Result()); s != `[[]]` {
				t.Errorf("AddInput to the root template = %s, want [[]]", s)
			}
		})
	}
}

// ParseOptions.Lookups reach every child template, as ttp.add_lookup does.
func TestChildTemplatesRuntimeLookups(t *testing.T) {
	tpl := `<template>
<template name="c1">
<group name="a">
A {{ x | lookup("L", add_field="lk") }}
</group>
</template>
<template name="c2">
<group name="b">
A {{ x | lookup("L", add_field="lk") }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(gottp.Inputs{"Default_Input": "A 1\n"}, nil, &gottp.ParseOptions{
		Lookups: map[string]map[string]interface{}{"L": {"1": "one"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[[{"a":{"lk":"one","x":"1"}}],[{"b":{"lk":"one","x":"1"}}]]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse = %s, want %s", s, want)
	}
}

// ParseStream streams each child template in turn.
func TestChildTemplatesParseStream(t *testing.T) {
	tpl := `<template>
<template name="c1">
<group name="a">
A {{ x }}
</group>
</template>
<template name="c2">
<group name="b">
B {{ y }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]interface{}
	err = ct.ParseStream(gottp.Inputs{"Default_Input": "A 1\nB 2\n"}, nil, nil, func(record map[string]interface{}, _ [2]int, groupPath string) error {
		rows = append(rows, []interface{}{groupPath, record})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[["a",{"x":"1"}],["b",{"y":"2"}]]`
	if s := mustJSON(t, rows); s != want {
		t.Errorf("ParseStream = %s, want %s", s, want)
	}

	// A child that can't stream stops the parse before any record.
	notStreamable := strings.Replace(tpl, "B {{ y }}\n", "B {{ y }}\n<group name=\"c\">\nC {{ z }}\n</group>\n", 1)
	ct, err = gottp.CompileTemplate(notStreamable)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	err = ct.ParseStream(gottp.Inputs{"Default_Input": "A 1\nB 2\n"}, nil, nil, func(map[string]interface{}, [2]int, string) error {
		called = true
		return nil
	})
	if !errors.Is(err, gottp.ErrTemplateNotStreamable) {
		t.Errorf("ParseStream error = %v, want ErrTemplateNotStreamable", err)
	}
	if called {
		t.Error("the callback ran for a template with a child that can't stream")
	}
}

// The deprecated Runtime's Go macros reach every child template.
func TestChildTemplatesRuntimeGoMacro(t *testing.T) {
	tpl := `<template>
<template name="c1">
<group name="a" macro="mark">
A {{ x }}
</group>
</template>
<template name="c2">
<group name="b" macro="mark">
B {{ y }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	rt := ct.NewRuntime() //lint:ignore SA1019 tests the deprecated Runtime API with child templates
	//lint:ignore SA1019 tests the deprecated RegisterGoMacro API with child templates
	rt.GetMacroRegistry().RegisterGoMacro("mark", func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
		data["marked"] = true
		return data, true, nil
	})
	got, err := rt.Parse(gottp.Inputs{"Default_Input": "A 1\nB 2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[[{"a":{"marked":true,"x":"1"}}],[{"b":{"marked":true,"y":"2"}}]]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Runtime.Parse = %s, want %s", s, want)
	}
}

// deepdiff template_before can name a later child template: every child
// is parsed before any child's outputs run, as in Python TTP, so the
// comparison is with that child's results before its own outputs (#303;
// the repros issue303_* hold TTP's results for the Python-style API).
func TestChildTemplatesDeepdiffTemplateBefore(t *testing.T) {
	tpl := `<template>
<template name="after">
<group name="a*">
A {{ x }}
</group>
<output deepdiff="template_before='before', add_field='diff'"/>
</template>
<template name="before">
<group name="a*">
A {{ x | let("y", "z") }}
</group>
<output macro="replace"/>
<macro>
def replace(data):
    return "replaced"
</macro>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(gottp.Inputs{"Default_Input": "A 1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[[{"a":[{"x":"1"}]},{"diff":{"dictionary_item_removed":["root[0]['a'][0]['y']"]}}],"replaced"]`
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse = %s, want %s", s, want)
	}

	unknown := strings.Replace(tpl, "template_before='before'", "template_before='nosuch'", 1)
	ct, err = gottp.CompileTemplate(unknown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ct.Parse(gottp.Inputs{"Default_Input": "A 1\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), "names no template") {
		t.Errorf("Parse error = %v, want template_before naming no template to fail", err)
	}
}

// The source map of a template with child templates merges the children's
// matches, each naming its child; a template without keeps Template empty
// (and out of the JSON).
func TestChildTemplatesSourceMap(t *testing.T) {
	ct, err := gottp.CompileTemplate(twoChildren)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "A 1\nB 2"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	lines := res.SourceMap.Inputs["Default_Input"].Lines
	if len(lines) != 2 || len(lines[0].Matches) != 1 || len(lines[1].Matches) != 1 {
		t.Fatalf("source map lines = %s", mustJSON(t, lines))
	}
	if m := lines[0].Matches[0]; m.Template != "t1" || m.ResultPath != "a" {
		t.Errorf("line 0 match = %s, want Template t1, ResultPath a", mustJSON(t, m))
	}
	if m := lines[1].Matches[0]; m.Template != "1" || m.ResultPath != "b" {
		t.Errorf("line 1 match = %s, want Template 1, ResultPath b", mustJSON(t, m))
	}

	plain, err := gottp.CompileTemplate("<group name=\"a\">\nA {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err = plain.ParseWithValidation(gottp.Inputs{"Default_Input": "A 1"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, res.SourceMap); strings.Contains(s, `"Template":`) || strings.Contains(s, `"TemplateIndex":`) {
		t.Errorf("source map of a template without child templates names a template: %s", s)
	}
}

// Two child templates with one name are told apart by TemplateIndex, the
// child's position (and its item of the results); Template names both.
// An index of 0 is left out of the JSON.
func TestChildTemplatesSourceMapTemplateIndex(t *testing.T) {
	tpl := "<template name=\"t\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>\n" +
		"<template name=\"t\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "i x"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	ms := res.SourceMap.Inputs["Default_Input"].Lines[0].Matches
	if len(ms) != 2 {
		t.Fatalf("matches = %s, want one per child", mustJSON(t, ms))
	}
	for i, m := range ms {
		if m.Template != "t" || m.TemplateIndex != i || m.ResultPath != "a" {
			t.Errorf("match %d = %s, want Template t, TemplateIndex %d, ResultPath a", i, mustJSON(t, m), i)
		}
	}
	if s := mustJSON(t, ms[0]); strings.Contains(s, "TemplateIndex") {
		t.Errorf("first child's match has a TemplateIndex in JSON: %s", s)
	}
	if s := mustJSON(t, ms[1]); !strings.Contains(s, `"TemplateIndex":1`) {
		t.Errorf("second child's match JSON = %s, want TemplateIndex 1", s)
	}
}

// A saved and loaded template parses its child templates as the compiled
// one does.
func TestChildTemplatesSaveLoad(t *testing.T) {
	ct, err := gottp.CompileTemplate(twoChildren)
	if err != nil {
		t.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\nB 2\n"}
	want, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"gob", "json", "yaml"} {
		b, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := gottp.LoadCompiledTemplate(b, format)
		if err != nil {
			t.Fatal(err)
		}
		got, err := loaded.Parse(inputs, nil, &gottp.ParseOptions{Structure: gottp.StructureDictionary})
		if err != nil {
			t.Fatal(err)
		}
		if s := mustJSON(t, got); s != `{"1":[{"b":{"y":"2"}}],"t1":[{"a":{"x":"1"}}]}` {
			t.Errorf("%s: loaded Parse(dictionary) = %s", format, s)
		}
		got, err = loaded.Parse(inputs, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if mustJSON(t, got) != mustJSON(t, want) {
			t.Errorf("%s: loaded Parse = %s, want %s", format, mustJSON(t, got), mustJSON(t, want))
		}
	}
}

// The Python-style API gives one result per child template, and
// ResultDictionary keys them by name.
func TestChildTemplatesPythonParser(t *testing.T) {
	p := gottp.NewParser()
	if err := p.AddTemplate(twoChildren); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInputWithOptions("A 1\nB 2\n", &gottp.InputOptions{TemplateName: gottp.AllTemplates}); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, p.Result()); s != `[[{"a":{"x":"1"}}],[{"b":{"y":"2"}}]]` {
		t.Errorf("Result = %s", s)
	}
	if s := mustJSON(t, p.ResultDictionary()); s != `{"1":[{"b":{"y":"2"}}],"t1":[{"a":{"x":"1"}}]}` {
		t.Errorf("ResultDictionary = %s", s)
	}
}

// A top template with child templates and groups of its own: TTP ignores
// its own tags; gottp parses them as a template of their own, the last
// item of the results, after the children's (which stay TTP's, at TTP's
// positions), with its own vars and outputs, which don't reach the
// children (KNOWN_DIFFERENCES.md, "Child templates").
func TestChildTemplatesRootGroups(t *testing.T) {
	tpl := `<template name="top">
<vars>mode = "root"</vars>
<group name="r">
A {{ x }}
{{ m | set("mode") }}
</group>
<output condition="mode, root" format="json"/>
<template name="t1">
<group name="a">
A {{ x }}
{{ m | set("mode") }}
</group>
<output condition="mode, root" format="json"/>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, "parses them as a template of their own") {
		t.Errorf("warnings = %q, want the root groups warning", w)
	}
	if got := strings.Join(ct.TemplateNames(), ","); got != "t1,top" {
		t.Errorf("TemplateNames = %s, want t1,top", got)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\n"}
	want := `[[{"a":{"m":"mode","x":"1"}}],"[\n    {\n        \"r\": {\n            \"m\": \"root\",\n            \"x\": \"1\"\n        }\n    }\n]"]`
	got, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, got); s != want {
		t.Errorf("Parse = %s, want %s", s, want)
	}

	// A template saved before CompiledTemplate.Own existed (no "Own" key)
	// parses the same.
	b, err := gottp.SaveCompiledTemplate(ct, "json")
	if err != nil {
		t.Fatal(err)
	}
	var blob map[string]interface{}
	if err := json.Unmarshal(b, &blob); err != nil {
		t.Fatal(err)
	}
	if _, ok := blob["Own"]; !ok {
		t.Fatal("saved template has no Own")
	}
	delete(blob, "Own")
	b, _ = json.Marshal(blob)
	loaded, err := gottp.LoadCompiledTemplate(b, "json")
	if err != nil {
		t.Fatal(err)
	}
	got, err = loaded.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, got); s != want {
		t.Errorf("loaded without Own: Parse = %s, want %s", s, want)
	}
}

// The root's <input> data goes only to the root's own results (the last
// item), so the children's results are TTP's: [[{"c":{"c":"1"}}]].
func TestChildTemplatesRootInputGoesToOwn(t *testing.T) {
	tpl := `<template>
<input load="text">A root</input>
<group name="rg">
A {{ rg }}
</group>
<output format="json"/>
<template name="t1">
<group name="c">
A {{ c }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1"}
	got, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := got.([]interface{})
	if !ok || len(list) != 2 {
		t.Fatalf("Parse = %s, want two items", mustJSON(t, got))
	}
	if s := mustJSON(t, list[0]); s != `[{"c":{"c":"1"}}]` {
		t.Errorf("Parse[0] = %s, want TTP's [{\"c\":{\"c\":\"1\"}}]", s)
	}
	// (The map API's Default_Input fills the root's unnamed <input> tag.)
	if s, _ := list[1].(string); !strings.Contains(s, `"rg": "1"`) {
		t.Errorf("Parse[1] = %q, want the root's json", list[1])
	}
	p := gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInputWithOptions("A 1", &gottp.InputOptions{TemplateName: gottp.AllTemplates}); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	res := p.Result()
	if len(res) != 2 {
		t.Fatalf("NewParser = %s, want two items", mustJSON(t, res))
	}
	if s := mustJSON(t, res[0]); s != `[{"c":{"c":"1"}}]` {
		t.Errorf("NewParser[0] = %s, want TTP's", s)
	}
	if s, _ := res[1].(string); !strings.Contains(s, `"rg": "root"`) || !strings.Contains(s, `"rg": "1"`) {
		t.Errorf("NewParser[1] = %q, want the root's json with root and 1", res[1])
	}

	// Without groups of its own the root's <input> is ignored, as in TTP,
	// and the warning says so.
	noGroups, err := gottp.CompileTemplate(`<template>
<input load="text">A root</input>
<template name="t1">
<group name="c">
A {{ c }}
</group>
</template>
</template>`)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(noGroups.GetWarnings(), "\n"); !strings.Contains(w, "its own <input> tags are ignored") {
		t.Errorf("warnings = %q, want the ignored <input> warning", w)
	}
	got, err = noGroups.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, got); s != `[[{"c":{"c":"1"}}]]` {
		t.Errorf("no root groups: Parse = %s, want TTP's [[{\"c\":{\"c\":\"1\"}}]]", s)
	}
}

// Under Structure "dictionary" the root's own results, keyed by the
// root's name, never replace a child's of the same name.
func TestChildTemplatesRootOwnNameClash(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<template name="x">
<group name="r">
A {{ r }}
</group>
<template name="x">
<group name="c">
A {{ c }}
</group>
</template>
</template>`)
	if err != nil {
		t.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1"}
	got, err := ct.Parse(inputs, nil, &gottp.ParseOptions{Structure: gottp.StructureDictionary})
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, got); s != `{"x":[{"c":{"c":"1"}}]}` {
		t.Errorf("Parse = %s, want the child's results under x", s)
	}
	p := gottp.NewParser()
	if err := p.AddTemplate(`<template name="x">
<group name="r">
A {{ r }}
</group>
<template name="x">
<group name="c">
A {{ c }}
</group>
</template>
</template>`); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInputWithOptions("A 1", &gottp.InputOptions{TemplateName: gottp.AllTemplates}); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, p.ResultDictionary()); s != `{"x":[{"c":{"c":"1"}}]}` {
		t.Errorf("ResultDictionary = %s, want the child's results under x", s)
	}
}

// A template saved before child templates got their own results named an
// unnamed child "_root_template_" and had no ChildrenNamedByIndex. Loaded,
// such children are named by their index, as TTP names them, so two of
// them keep a result each under Structure "dictionary", and source map
// matches tell them apart.
func TestChildTemplatesOldSavedUnnamedChildren(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<template>
<template>
<group name="a">
A {{ x }}
</group>
</template>
<template>
<group name="b">
B {{ y }}
</group>
</template>
</template>`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := gottp.SaveCompiledTemplate(ct, "json")
	if err != nil {
		t.Fatal(err)
	}
	var blob map[string]interface{}
	if err := json.Unmarshal(b, &blob); err != nil {
		t.Fatal(err)
	}
	if blob["ChildrenNamedByIndex"] != true {
		t.Fatalf("saved template has ChildrenNamedByIndex = %v", blob["ChildrenNamedByIndex"])
	}
	// The old shape: no ChildrenNamedByIndex, unnamed children named
	// "_root_template_".
	delete(blob, "ChildrenNamedByIndex")
	for _, c := range blob["Templates"].([]interface{}) {
		c.(map[string]interface{})["Name"] = "_root_template_"
	}
	b, _ = json.Marshal(blob)
	loaded, err := gottp.LoadCompiledTemplate(b, "json")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(loaded.TemplateNames(), ","); got != "0,1" {
		t.Errorf("TemplateNames = %s, want 0,1", got)
	}
	inputs := gottp.Inputs{"Default_Input": "A 1\nB 2\n"}
	got, err := loaded.Parse(inputs, nil, &gottp.ParseOptions{Structure: gottp.StructureDictionary})
	if err != nil {
		t.Fatal(err)
	}
	if s := mustJSON(t, got); s != `{"0":[{"a":{"x":"1"}}],"1":[{"b":{"y":"2"}}]}` {
		t.Errorf("Parse = %s", s)
	}
	res, err := loaded.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, in := range res.SourceMap.Inputs {
		for _, line := range in.Lines {
			for _, m := range line.Matches {
				seen[m.Template] = true
			}
		}
	}
	if !seen["0"] || !seen["1"] || len(seen) != 2 {
		t.Errorf("MatchMapping.Template values = %v, want 0 and 1", seen)
	}
}

// A template without child templates saves as it did before child
// templates got their own results: no Own, no ChildrenNamedByIndex.
func TestNoChildTemplatesSaveShape(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"a\">\nA {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "yaml"} {
		b, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"Own", "own", "ChildrenNamedByIndex", "childrennamedbyindex"} {
			if strings.Contains(string(b), key+`"`) || strings.Contains(string(b), key+":") {
				t.Errorf("%s save has %s:\n%s", format, key, b)
			}
		}
	}
}

// Two child templates of one name, and a root whose own groups share a
// child's name, each keep their ValidationResults entries (#310).
func TestChildTemplatesValidationResultsKeysUnique(t *testing.T) {
	const tpl = `<template name="x">
<group name="r" yang="m:r">
R {{ v }}
</group>
<template name="x">
<group name="g" yang="m:a">
A {{ v }}
</group>
</template>
<template name="x">
<group name="g" yang="m:b">
B {{ v }}
</group>
</template>
<template name="y">
<group name="g" yang="m:c">
C {{ v }}
</group>
</template>
</template>`
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "A 1\nB 2\nC 3\nR 4\n"}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{}})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range res.ValidationResults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got, want := strings.Join(keys, ","), "x#1/g,x#3/r,x/g,y/g"; got != want {
		t.Errorf("ValidationResults keys = %s, want %s", got, want)
	}
}
