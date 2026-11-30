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

// A deepdiff add_field report whose comparison holds the results it is
// added to (here as type_changes' new_value) holds a deep copy of them, as
// they were before the report was added: TTP's holds the results
// themselves, so its results hold themselves. The results then have no
// cycle, so every later output (another deepdiff add_field, a macro, the
// csv, tabulate, jinja2, yaml, pprint and json formatters) and the caller
// can walk them; gottp overflowed the stack on them (#286). The texts are
// TTP 0.10.1's for the same template with the snapshot written where
// Python writes the results' recursion ({...}, [...], *id001,
// <Recursion on dict>), and with gottp's deepdiff types as text, keys
// sorted (KNOWN_DIFFERENCES.md).
func TestDeepdiffAddFieldSnapshot(t *testing.T) {
	tpl := func(output string) string {
		return "<template>\n<template name=\"before\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n</template>\n" +
			"<template name=\"after\" results=\"per_template\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n" +
			"<macro>\ndef m(data):\n    return data\n</macro>\n" +
			"<output deepdiff=\"template_before='before', add_field='diff1'\"/>\n" + output + "</template>\n</template>"
	}
	const (
		diff1 = `{"type_changes":{"root":{"new_type":"\u003cclass 'dict'\u003e","new_value":{"a":[{"x":"1"}]},"old_type":"\u003cclass 'list'\u003e","old_value":[{"a":[{"x":"1"}]}]}}}`
		plain = `[[{"a":[{"x":"1"}]}],{"a":[{"x":"1"}],"diff1":` + diff1 + `}]`
		// diff2 compares the results holding diff1, so its snapshot holds
		// diff1, as TTP's new_value does.
		two = `[[{"a":[{"x":"1"}]}],{"a":[{"x":"1"}],"diff1":` + diff1 + `,"diff2":{"type_changes":{"root":{"new_type":"\u003cclass 'dict'\u003e","new_value":{"a":[{"x":"1"}],"diff1":` + diff1 + `},"old_type":"\u003cclass 'list'\u003e","old_value":[{"a":[{"x":"1"}]}]}}}}]`
		// Python's str() quotes a string holding ' with " (#265).
		report = `{'type_changes': {'root': {'new_type': "<class 'dict'>", 'new_value': {'a': [{'x': '1'}]}, 'old_type': "<class 'list'>", 'old_value': [{'a': [{'x': '1'}]}]}}}`
	)
	in := Inputs{"Default_Input": "A 1\n"}
	for _, c := range []struct {
		name, output string
		data         string // the results as JSON, or
		text         string // the formatter's text
	}{
		{"no output", "", plain, ""},
		{"second add_field", "<output deepdiff=\"template_before='before', add_field='diff2'\"/>\n", two, ""},
		{"macro", "<output macro=\"m\"/>\n", plain, ""},
		{"csv", "<output format=\"csv\"/>\n", "", "\"a\",\"diff1\"\n\"[{'x': '1'}]\",\"" + report + "\""},
		{"tabulate", "<output format=\"tabulate\"/>\n", "",
			"a             diff1\n------------  " + strings.Repeat("-", len(report)) + "\n[{'x': '1'}]  " + report},
		{"jinja2", "<output format=\"jinja2\">\n{{ _data_ }}\n</output>\n", "",
			"\n{'a': [{'x': '1'}], 'diff1': {'type_changes': {'root': {'new_type': \"<class 'dict'>\", 'new_value': {'a': [{'x': '1'}]}, 'old_type': \"<class 'list'>\", 'old_value': [{'a': [{'x': '1'}]}]}}}}"},
		{"yaml", "<output format=\"yaml\"/>\n", "",
			"a:\n- x: '1'\ndiff1:\n  type_changes:\n    root:\n      new_type: <class 'dict'>\n      new_value:\n        a:\n        - x: '1'\n      old_type: <class 'list'>\n      old_value:\n      - a:\n        - x: '1'\n"},
		{"pprint", "<output format=\"pprint\"/>\n", "",
			"{   'a': [{'x': '1'}],\n    'diff1': {   'type_changes': {   'root': {   'new_type': \"<class 'dict'>\",\n" +
				"                                                 'new_value': {   'a': [   {   'x': '1'}]},\n" +
				"                                                 'old_type': \"<class 'list'>\",\n" +
				"                                                 'old_value': [   {   'a': [   {   'x': '1'}]}]}}}}"},
		// TTP's json formatter fails on the report's types; gottp's are
		// text, so it writes them.
		{"json", "<output format=\"json\"/>\n", "", ""},
	} {
		ct, err := CompileTemplate(tpl(c.output))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		res, err := ct.Parse(in, nil, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := mustJSON(t, res) // fails on a cycle
		if c.data != "" && got != c.data {
			t.Errorf("%s: Parse = %s, want %s", c.name, got, c.data)
		}
		if c.text != "" {
			if text, _ := res.([]interface{})[1].(string); text != c.text {
				t.Errorf("%s: text = %q, want %q", c.name, text, c.text)
			}
		}
	}
}

// The same when the results add_field adds the report to are a list
// (per_input): the report holds a copy of the list without the report,
// where TTP's holds the list it is appended to.
func TestDeepdiffAddFieldSnapshotList(t *testing.T) {
	tpl := func(output string) string {
		return "<template>\n<template name=\"before\" results=\"per_template\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n</template>\n" +
			"<template name=\"after\">\n<group name=\"a*\">\nA {{ x }}\n</group>\n" +
			"<output deepdiff=\"template_before='before', add_field='diff1'\"/>\n" + output + "</template>\n</template>"
	}
	report := func(newValue string) string {
		return `{"type_changes":{"root":{"new_type":"\u003cclass 'list'\u003e","new_value":` + newValue + `,"old_type":"\u003cclass 'dict'\u003e","old_value":{"a":[{"x":"1"}]}}}}`
	}
	diff1 := `{"diff1":` + report(`[{"a":[{"x":"1"}]}]`) + `}`
	for _, c := range []struct{ name, output, want string }{
		{"no output", "", `[{"a":[{"x":"1"}]},[{"a":[{"x":"1"}]},` + diff1 + `]]`},
		{"second add_field", "<output deepdiff=\"template_before='before', add_field='diff2'\"/>\n",
			`[{"a":[{"x":"1"}]},[{"a":[{"x":"1"}]},` + diff1 + `,{"diff2":` + report(`[{"a":[{"x":"1"}]},`+diff1+`]`) + `}]]`},
	} {
		ct, err := CompileTemplate(tpl(c.output))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		res, err := ct.Parse(Inputs{"Default_Input": "A 1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := mustJSON(t, res); got != c.want {
			t.Errorf("%s: Parse = %s, want %s", c.name, got, c.want)
		}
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
