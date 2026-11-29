package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Group macros that change their data in place (#97). The Starlark cases
// are recorded against TTP in test/ttpsuite/testdata/gottp-repros
// (issue97_*); these cover what TTP can't record: Go macros, mixing Go and
// Starlark macros, and results TTP fails on.

func parseGroupMacro(t *testing.T, template, data string, macros map[string]gottp.MacroFunc) (string, error) {
	t.Helper()
	opts := &gottp.CompileOptions{}
	if macros != nil {
		opts.Functions = &gottp.Functions{Macro: macros}
	}
	compiled, err := gottp.CompileTemplateWithOptions(template, opts)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	res, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b), nil
}

func TestGroupMacroInPlace_GoMacroReturnsNil(t *testing.T) {
	// A Go macro that changes the map and returns nil keeps the change, as
	// a Starlark macro returning None does.
	got, err := parseGroupMacro(t, `<group name="g" macro="f">
i {{ n }}
</group>`, "i a\n", map[string]gottp.MacroFunc{
		"f": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			data["x"] = "1"
			return nil, true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"n":"a","x":"1"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroInPlace_StarlarkThenGoThenStarlark(t *testing.T) {
	// Starlark's in-place change reaches the Go macro, and the Go macro's
	// reaches the next Starlark macro.
	got, err := parseGroupMacro(t, `<macro>
def s1(data):
    data["a"] = "1"

def s2(data):
    data["c"] = data["b"] + "3"
</macro>
<group name="g" macro="s1, go1, s2">
i {{ n }}
</group>`, "i a\n", map[string]gottp.MacroFunc{
		"go1": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			data["b"] = data["a"].(string) + "2"
			return nil, true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"a":"1","b":"12","c":"123","n":"a"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroInPlace_GoMacroFalseDrops(t *testing.T) {
	got, err := parseGroupMacro(t, `<group name="g" macro="f">
i {{ n }}
</group>`, "i a\ni b\n", map[string]gottp.MacroFunc{
		"f": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			return nil, data["n"] != "a", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"n":"b"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroNonDict_RaisesWhereTTPDoes(t *testing.T) {
	// A group macro's result that is not a dict is saved as TTP's
	// save_curelements saves it (#97). It raises, failing the parse, where
	// TTP calls a dict method on it; each case was checked against TTP
	// 0.10.1, which raises too (record.py can't record a raise, so these
	// are Go tests). The kept cases are the issue97_group_macro_nondict_*
	// repros.
	tests := []struct {
		name, ret, path, data, want string
	}{
		{"first string at a path", `"s"`, "g", "i a\ni b\n", "ValueError"},
		{"first list at a path", `[data]`, "g", "i a\n", "ValueError"},
		{"first number at a path", `5`, "g", "i a\n", "TypeError: 'int' object is not iterable"},
		{"first zero at a path", `0`, "g", "i a\n", "TypeError: 'int' object is not iterable"},
		{"first float at a path", `2.5`, "g", "i a\n", "TypeError: 'float' object is not iterable"},
		{"later string at the null path", `"s" if data["n"] == "b" else data`, "_", "i a\ni b\n", "ValueError"},
		{"empty string at a ** path", `""`, "g**", "i a\n", "AttributeError: 'str' object has no attribute 'update'"},
		{"empty list at a ** path", `[]`, "g**", "i a\n", "AttributeError: 'list' object has no attribute 'update'"},
		{"string at a dynamic path, cached value", `"s" if data["n"] == "b" else data`, "g.{{ n }}", "i a\ni b\n", "ValueError"},
		{"number at a dynamic path", `5 if data["n"] == "b" else data`, "g.{{ n }}", "i a\ni b\n", "TypeError: argument of type 'int' is not iterable"},
		{"string holding the path variable", `"n.x" if data["n"] == "b" else data`, "g.{{ n }}", "i a\ni b\n", "TypeError: string indices must be integers"},
		{"pair of the wrong length", `[["k", "v", "w"]]`, "g", "i a\n", "ValueError: dictionary update sequence element #0 has length 3; 2 is required"},
		{"unhashable key", `[[["k"], "v"]]`, "g", "i a\n", "TypeError: unhashable type: 'list'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseGroupMacro(t, `<macro>
def f(data):
    return `+tt.ret+`
</macro>
<group name="`+tt.path+`" macro="f">
i {{ n }}
</group>`, tt.data, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestGroupMacroNonDict_TailMatchRaises(t *testing.T) {
	// A tail match (merge_with_last) after a record that is a macro's
	// string: TTP's reconstruct_last_element calls copy() on the string.
	_, err := parseGroupMacro(t, `<macro>
def f(data):
    return "s" if data.get("n") == "b" else data
</macro>
<group name="g" macro="f">
i {{ n }}
<group name="c">
 c {{ c }}
</group>
x {{ x }}
</group>`, "i a\n c 1\nx 1\ni b\n c 2\nx 2\n", nil)
	if err == nil || !strings.Contains(err.Error(), "'str' object has no attribute 'copy'") {
		t.Errorf("got error %v, want an AttributeError", err)
	}
}

func TestGroupMacroNonDict_PerTemplateAcrossInputs(t *testing.T) {
	// With results="per_template" the inputs share one result, so a string
	// from the second input's macro joins the first input's record, as in
	// TTP; the other way round it is the first record at the path and
	// raises.
	tpl := `<template results="per_template">
<macro>
def f(data):
    return "s" if data["n"] == "b" else data
</macro>
<group name="g" macro="f">
i {{ n }}
</group>
</template>`
	p := gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	p.AddInput("i a\n", "one")
	p.AddInput("i b\n", "two")
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Result())
	if want := `[{"g":[{"n":"a"},"s"]}]`; string(b) != want {
		t.Errorf("got %s, want %s", b, want)
	}

	p = gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	p.AddInput("i b\n", "one")
	p.AddInput("i a\n", "two")
	if err := p.Parse(); err == nil || !strings.Contains(err.Error(), "ValueError") {
		t.Errorf("got error %v, want a ValueError", err)
	}
}

func TestGroupMacroNonDict_SourceMap(t *testing.T) {
	// The source map gives a macro's string the index it has in the
	// group's list, and a list of pairs that filled the empty path the
	// index it has once a later record turns the path into a list.
	for _, tt := range []struct{ ret, data, want string }{
		{`"s" if data["n"] == "b" else data`, `[{"g":[{"n":"a"},"s",{"n":"c"}]}]`, "g[0] g[1] g[2]"},
		{`[["k", "v"]] if data["n"] == "a" else data`, `[{"g":[{"k":"v"},{"n":"b"},{"n":"c"}]}]`, "g[0] g[1] g[2]"},
	} {
		ct, err := gottp.CompileTemplate(`<macro>
def f(data):
    return ` + tt.ret + `
</macro>
<group name="g" macro="f">
i {{ n }}
</group>`)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "i a\ni b\ni c\n"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(res.Data)
		if string(b) != tt.data {
			t.Errorf("data %s, want %s", b, tt.data)
		}
		var paths []string
		for _, line := range res.SourceMap.Inputs["Default_Input"].Lines {
			for _, m := range line.Matches {
				paths = append(paths, m.ResultPath)
			}
		}
		if got := strings.Join(paths, " "); got != tt.want {
			t.Errorf("result paths %q, want %q", got, tt.want)
		}
	}
}

func TestGroupMacroNonDict_ParseStream(t *testing.T) {
	// ParseStream emits dict records, so a macro's result that is not a
	// dict fails the stream, falsy ones too: Parse keeps "", [] and 0 in
	// the group's list when the path already holds a record (TTP's
	// value_to_list doesn't check that the value is truthy), and the
	// stream can't know where the value would land.
	for _, ret := range []string{`"s"`, `""`, `[]`, `0`} {
		ct, err := gottp.CompileTemplate(`<macro>
def f(data):
    return ` + ret + ` if data["n"] == "b" else data
</macro>
<group name="g" macro="f">
i {{ n }}
</group>`)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		err = ct.ParseStream(gottp.Inputs{"Default_Input": "i a\ni b\ni c\n"}, nil, nil, func(m map[string]interface{}, _ [2]int, _ string) error {
			got = append(got, m["n"].(string))
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "ParseStream can't emit") {
			t.Errorf("%s: got error %v, want a ParseStream error", ret, err)
		}
		if strings.Join(got, ",") != "a" {
			t.Errorf("%s: emitted %v before the error, want [a]", ret, got)
		}
	}
}

func TestGroupMacroNonDict_GroupFunctionsRaiseWhereTTPDoes(t *testing.T) {
	// A group function after the macro gets the macro's result as it is,
	// as in TTP (#97 review). Where TTP's function raises on it, the parse
	// fails with Python's error; each case was checked against TTP 0.10.1.
	// The cases TTP keeps are issue97_group_macro_nondict_func_* repros.
	tests := []struct {
		ret, attrs, want string
	}{
		{`"xnx"`, `del="n"`, "group function del failed: AttributeError: 'str' object has no attribute 'pop'"},
		{`["n"]`, `del="n"`, "TypeError: 'str' object cannot be interpreted as an integer"},
		{`0`, `contains="n"`, "group function contains failed: TypeError: argument of type 'int' is not iterable"},
		{`1.5`, `exclude="n"`, "TypeError: argument of type 'float' is not iterable"},
		{`"str"`, `set="n"`, "AttributeError: 'str' object has no attribute 'update'"},
		{`"str"`, `to_int="n"`, "TypeError: string indices must be integers, not 'str'"},
		{`[1]`, `to_int="n"`, "TypeError: list indices must be integers or slices, not str"},
		{`5`, `to_int="n"`, "TypeError: 'int' object is not subscriptable"},
		{`"str"`, `to_int=""`, "AttributeError: 'str' object has no attribute 'keys'"},
		{`[]`, `equal="n, b"`, "AttributeError: 'list' object has no attribute 'get'"},
		{`""`, `contains_val="n, b"`, "AttributeError: 'str' object has no attribute 'get'"},
		{`""`, `exclude_val="n, b"`, "TypeError: string indices must be integers, not 'str'"},
		{`0`, `sformat="'x{n}', add_field='y'"`, "TypeError: str.format() argument after ** must be a mapping, not int"},
		{`"xnx"`, `record="n"`, "TypeError: string indices must be integers, not 'str'"},
		{`"xnx"`, `to_ip="n, n"`, "TypeError: string indices must be integers, not 'str'"},
		{`"kv"`, `items2dict="k, v"`, "AttributeError: 'str' object has no attribute 'pop'"},
		{`"xnx"`, `itemize="n"`, "ValueError: dictionary update sequence element #0 has length 1; 2 is required"},
		{`0`, `itemize="n"`, "TypeError: argument of type 'int' is not iterable"},
		{`"xnx"`, `contains="n" default="z"`, "TypeError: string indices must be integers, not 'str'"},
		{`"xnx"`, `functions="macro('f') | cerberus('S')"`, "DocumentError: 'xnx' is not a document, must be a dict"},
		{`[1, "a"]`, `functions="macro('f') | validate('S')"`, "DocumentError: '[1, 'a']' is not a document, must be a dict"},
	}
	for _, tt := range tests {
		t.Run(tt.ret+" "+tt.attrs, func(t *testing.T) {
			attrs := tt.attrs
			if !strings.HasPrefix(attrs, "functions=") {
				attrs = `macro="f" ` + attrs
			}
			_, err := parseGroupMacro(t, `<vars>
S = {"n": {"type": "string"}}
</vars>
<macro>
def f(data):
    return `+tt.ret+` if data["n"] == "b" else data
</macro>
<group name="g" `+attrs+`>
i {{ n }}
</group>`, "i a\ni b\ni c\n", nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestGroupMacroNonDict_CustomGroupFunctionFails(t *testing.T) {
	// gottp's custom group functions take a dict, so one after a macro
	// whose result isn't a dict fails rather than getting an empty dict.
	tpl := `<macro>
def f(data):
    return "s" if data["n"] == "b" else data
</macro>
<group name="g" macro="f" myfn="">
i {{ n }}
</group>`
	ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Functions: &gottp.Functions{
		Group: map[string]gottp.GroupFunc{
			"myfn": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
				return data, true, nil
			},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ct.Parse(gottp.Inputs{"Default_Input": "i a\ni b\n"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "custom group function myfn failed: a group macro returned a value of type str") {
		t.Errorf("got error %v, want a custom group function error", err)
	}
}

// A Starlark tuple is a list once the macros are done, as in TTP's JSON
// results (#146): as the first record, ("k", "v") raises TTP's ValueError
// from dict.update, and [("k", "v")] fills the dict.
func TestGroupMacroNonDict_Tuple(t *testing.T) {
	tpl := func(ret string) string {
		return `<macro>
def f(data):
    return ` + ret + `
</macro>
<group name="g" macro="f">
i {{ n }}
</group>`
	}
	_, err := parseGroupMacro(t, tpl(`("k", "v")`), "i a\n", nil)
	if err == nil || !strings.Contains(err.Error(), "ValueError: dictionary update sequence element #0 has length 1; 2 is required") {
		t.Errorf(`("k", "v"): got error %v, want the ValueError`, err)
	}
	got, err := parseGroupMacro(t, tpl(`[("k", "v")]`), "i a\n", nil)
	if err != nil || got != `[{"g":{"k":"v"}}]` {
		t.Errorf(`[("k", "v")]: got %s, %v; want [{"g":{"k":"v"}}]`, got, err)
	}
}
