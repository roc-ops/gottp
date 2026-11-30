package gottp

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// A value made during the parse, such as a recorded variable's list, is
// copied for each record that set() puts it in: its address keys no
// shared copy, since once it is garbage collected another list may take
// the address, and that list's records would get the old one's copy
// (#293). The parse forces collections between the records, so a list
// freed with an earlier input's results is likely to be reused.
func TestSharedCopiesNeverReuseAFreedValue(t *testing.T) {
	calls := 0
	fns := &Functions{Match: map[string]MatchFunc{
		"gcnow": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) {
			if calls++; calls%25 == 0 {
				runtime.GC()
			}
			return v, nil
		},
	}}
	ct, err := CompileTemplateWithOptions("<group name=\"g*\">\n"+
		"i {{ n | split(\",\") | record(\"cur\") | join(\",\") | gcnow }}\n"+
		"x {{ w | set(\"cur\") }}\n"+
		"</group>", &CompileOptions{Functions: fns})
	if err != nil {
		t.Fatal(err)
	}
	const inputs, lines = 150, 100
	in := Inputs{}
	for k := 0; k < inputs; k++ {
		var b strings.Builder
		for j := 0; j < lines; j++ {
			fmt.Fprintf(&b, "i %dx%d,%d\n", k, j, j)
		}
		fmt.Fprintf(&b, "i last%d,%d\nx\n", k, k)
		key := fmt.Sprintf("in%04d", k)
		in[key] = b.String()
	}
	res, err := ct.Parse(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	perInput, ok := res.([]interface{})
	if !ok || len(perInput) != inputs {
		t.Fatalf("results = %T of %d, want %d inputs'", res, len(perInput), inputs)
	}
	bad := 0
	for k, r := range perInput {
		g, _ := r.(map[string]interface{})["g"].([]interface{})
		if len(g) == 0 {
			t.Fatalf("input %d: no records", k)
		}
		last, _ := g[len(g)-1].(map[string]interface{})
		want := fmt.Sprint([]interface{}{fmt.Sprintf("last%d", k), fmt.Sprint(k)})
		if got := fmt.Sprint(last["w"]); got != want {
			if bad++; bad <= 3 {
				t.Errorf("input %d: x's w = %s, want %s: another input's list", k, got, want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d inputs have another input's list", bad, inputs)
	}
}

// A deepdiff add_field report that holds the results it is added to (the
// results of a per_template child, which TTP's report holds as
// new_value) is written with an anchor and an alias by the yaml formatter,
// as PyYAML writes TTP's, and the results Parse returns hold a copy of
// the results without the report there, so they have no cycle (#286).
func TestDeepdiffAddFieldCycle(t *testing.T) {
	tpl := func(output string) string {
		return "<template>\n<template name=\"before\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n</template>\n" +
			"<template name=\"after\" results=\"per_template\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n" +
			"<output deepdiff=\"template_before='before', add_field='diff'\"/>\n" + output + "</template>\n</template>"
	}
	in := Inputs{"Default_Input": "A 1\n"}

	ct, err := CompileTemplate(tpl(""))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[[{"a":[{"x":"1"}]}],{"a":[{"x":"1"}],"diff":{"type_changes":{"root":{"new_type":"\u003cclass 'dict'\u003e","new_value":{"a":[{"x":"1"}]},"old_type":"\u003cclass 'list'\u003e","old_value":[{"a":[{"x":"1"}]}]}}}}]`
	if got := mustJSON(t, res); got != want {
		t.Errorf("Parse = %s, want %s", got, want)
	}

	ct, err = CompileTemplate(tpl("<output format=\"yaml\"/>\n"))
	if err != nil {
		t.Fatal(err)
	}
	if res, err = ct.Parse(in, nil, nil); err != nil {
		t.Fatal(err)
	}
	text, _ := res.([]interface{})[1].(string)
	if wantYAML := "&id001\na:\n- x: '1'\ndiff:\n  type_changes:\n    root:\n      new_type: <class 'dict'>\n      new_value: *id001\n"; !strings.HasPrefix(text, wantYAML) {
		t.Errorf("yaml = %q, want it to start %q", text, wantYAML)
	}
}

// A list or dict literal that let() or set() puts in the records is the
// parse's copy: the records of one parse share it, as TTP's share the
// literal, and an edit to the results never reaches the template, which
// the next parse reads (#293).
func TestLiteralValuesAreCopiedPerParse(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"a*\">\ni {{ n | let(\"l\", [1]) }}\n</group>\n" +
		"<group name=\"b*\">\nj {{ m }}\n{{ s | set({\"k\": [2]}) }}\n</group>\n" +
		"<group name=\"c*\">\nk {{ o | let([3]) }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	in := Inputs{"Default_Input": "i a\ni b\nj c\nj d\nk e\nk f\n"}
	parse := func() map[string]interface{} {
		t.Helper()
		res, err := ct.Parse(in, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return res.([]interface{})[0].(map[string]interface{})
	}
	field := func(r map[string]interface{}, g string, i int, k string) interface{} {
		return r[g].([]interface{})[i].(map[string]interface{})[k]
	}
	r := parse()
	field(r, "a", 0, "l").([]interface{})[0] = "edited"
	field(r, "b", 0, "s").(map[string]interface{})["k"] = "edited"
	field(r, "c", 0, "o").([]interface{})[0] = "edited"
	for _, f := range []struct{ g, k string }{{"a", "l"}, {"b", "s"}, {"c", "o"}} {
		if got := mustJSON(t, field(r, f.g, 1, f.k)); !strings.Contains(got, "edited") {
			t.Errorf("%s: the other record's %s = %s, want the edit, as both hold one value in TTP", f.g, f.k, got)
		}
	}
	want := `{"a":[{"l":[1],"n":"a"},{"l":[1],"n":"b"}],"b":[{"m":"c","s":{"k":[2]}},{"m":"d","s":{"k":[2]}}],"c":[{"o":[3]},{"o":[3]}]}`
	if got := mustJSON(t, parse()); got != want {
		t.Errorf("next parse = %s, want %s: an edit reached the template", got, want)
	}
}
