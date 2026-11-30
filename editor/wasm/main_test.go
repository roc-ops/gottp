package main

// Run with:
//   GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" .

import (
	"fmt"
	"strings"
	"syscall/js"
	"testing"

	"github.com/roc-ops/gottp"
)

// The lookups and vars panes keep JSON integers as ints, so
// <output format="json"/> writes 5 and 7, as TTP does, not 5.0 and 7.0.
func TestPaneJSONKeepsInts(t *testing.T) {
	lookups, err := parseLookupsJSON(`{"lk": {"a": {"n": 5, "f": 2.0}}}`)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := parseVarsJSON(`{"vi": 7, "vf": 3.0}`)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := gottp.CompileTemplate("<group name=\"r\">\nkey {{ k | lookup(\"lk\", add_field=\"lv\") }}\n{{ vi | set(vi) }}\n{{ vf | set(vf) }}\n</group>\n<output format=\"json\"/>\n")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "key a\n"}, vars, &gottp.ParseOptions{Lookups: lookups})
	if err != nil {
		t.Fatal(err)
	}
	s := fmt.Sprint(res)
	for _, want := range []string{`"n": 5`, `"f": 2.0`, `"vi": 7`, `"vf": 3.0`} {
		if !strings.Contains(s, want) {
			t.Errorf("JSON output lacks %s: %s", want, s)
		}
	}
}

func TestPaneJSONErrors(t *testing.T) {
	if _, err := parseLookupsJSON(`{"lk": 5}`); err == nil {
		t.Error("a lookup that isn't an object should be an error")
	}
	if _, err := parseVarsJSON(`[1]`); err == nil {
		t.Error("vars that aren't an object should be an error")
	}
	if v, err := parseVarsJSON(`null`); err != nil || v != nil {
		t.Errorf("null vars: got %v, %v", v, err)
	}
}

// The output pane's YAML, table and CSV views are the formatters an
// <output format=...> runs (#284), on the data read with ints kept.
func TestFormatViews(t *testing.T) {
	data := js.ValueOf(`[[{"interfaces": [{"name": "Gi1", "mtu": 1500}]}]]`)
	get := func(fn func(js.Value, []js.Value) interface{}) string {
		t.Helper()
		res := fn(js.Null(), []js.Value{data}).(map[string]interface{})
		if res["error"] != nil {
			t.Fatal(res["error"])
		}
		return res["result"].(string)
	}
	if got, want := get(formatJSON), "[\n  [\n    {\n      \"interfaces\": [\n        {\n          \"mtu\": 1500,\n          \"name\": \"Gi1\"\n        }\n      ]\n    }\n  ]\n]"; got != want {
		t.Errorf("json:\n%s\nwant\n%s", got, want)
	}
	if got, want := get(formatYAML), "- - interfaces:\n    - mtu: 1500\n      name: Gi1\n"; got != want {
		t.Errorf("yaml:\n%q\nwant\n%q", got, want)
	}
	if got, want := get(formatTable), `[["interfaces"],["[{'mtu': 1500, 'name': 'Gi1'}]"]]`; got != want {
		t.Errorf("table: %s\nwant %s", got, want)
	}
	if got, want := get(formatCSV), "\"interfaces\"\n\"[{'mtu': 1500, 'name': 'Gi1'}]\""; got != want {
		t.Errorf("csv: %q\nwant %q", got, want)
	}
	res := formatYAML(js.Null(), []js.Value{js.ValueOf("{")}).(map[string]interface{})
	if res["error"] == nil {
		t.Error("bad JSON: no error")
	}
}

// Results that hold NaN can't go to the output pane as JSON: the parse
// fails saying so, and <output format="json"> shows them.
func TestMarshalResultsNaN(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"g\">\nv {{ x | to_float }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "v nan\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := marshalResults(res); err == nil || !strings.Contains(err.Error(), `<output format="json"/>`) {
		t.Errorf("marshalResults(%v) error %v", res, err)
	}
	ct, err = gottp.CompileTemplate("<group name=\"g\">\nv {{ x | to_float }}\n</group>\n<output format=\"json\"/>")
	if err != nil {
		t.Fatal(err)
	}
	if res, err = ct.Parse(gottp.Inputs{"Default_Input": "v nan\n"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := marshalResults(res); err != nil || !strings.Contains(string(b), "NaN") {
		t.Errorf("format=json: %s, %v", b, err)
	}
}

// A template with child templates gives the editor the children's names, so
// it can tell apart two children's matches with one ResultPath (#301).
func TestParseTemplateGivesTemplateNames(t *testing.T) {
	tpl := "<template name=\"t1\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>\n<template name=\"t2\">\n<group name=\"a\">\ni {{ n }}\n</group>\n</template>"
	for _, c := range []struct {
		tpl, want string
	}{
		{tpl, `["t1","t2"]`},
		{"<group name=\"a\">\ni {{ n }}\n</group>", ""},
	} {
		ct, err := gottp.CompileTemplate(c.tpl)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := gottp.SaveCompiledTemplate(ct, "json")
		if err != nil {
			t.Fatal(err)
		}
		res := parseTemplate(js.Null(), []js.Value{js.ValueOf(string(saved)), js.ValueOf(`{"Default_Input": "i x"}`), js.ValueOf("null"), js.ValueOf("null"), js.ValueOf("null"), js.ValueOf("true")}).(map[string]interface{})
		if res["error"] != nil {
			t.Fatal(res["error"])
		}
		got, _ := res["templateNames"].(string)
		if got != c.want {
			t.Errorf("templateNames = %q, want %q", got, c.want)
		}
		sm, ok := res["sourceMap"].(string)
		if !ok {
			t.Error("no source map")
		}
		// The second child's matches carry its position, which tells apart
		// two children with one name.
		if want := c.want != ""; strings.Contains(sm, `"TemplateIndex":1`) != want {
			t.Errorf("sourceMap = %s, want TemplateIndex 1: %v", sm, want)
		}
	}
}
