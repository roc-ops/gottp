package gottp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The group functions validate and cerberus and the output function
// validate run Cerberus as Python TTP 0.10.1 does with Cerberus 1.3.8
// (#80, #114, #195, #259). The results they give are in the ttpsuite
// repros (issue80_*, issue114_*, issue195_*, issue259_*); these tests
// cover what a repro can't: compile and parse errors, and that nothing
// but the added fields changes.

const cerberusData = "interface Lo0\ninterface Lo1\n description d\n"

// TestCerberusSchemaErrorsFailTheCompile: a schema Cerberus rejects fails
// the compile, whichever form the call takes (Python TTP raises the
// SchemaError when the function first runs), and so does a schema that
// isn't a Python literal (gottp can't run the lambda in it).
func TestCerberusSchemaErrorsFailTheCompile(t *testing.T) {
	const bad = "<vars>\nsch = {'interface': {'type': 'foo'}}\n</vars>\n"
	group := func(attrs string) string {
		return bad + `<group name="g*" ` + attrs + ">\ninterface {{ interface }}\n</group>\n"
	}
	cases := []struct{ name, template, want string }{
		{"group validate attribute", group(`validate="sch"`), "SchemaError: {'interface': [{'type': ['Unsupported types: foo']}]}"},
		{"group cerberus attribute", group(`cerberus="sch"`), "Unsupported types: foo"},
		{"group functions", group(`functions="validate(schema='sch')"`), "Unsupported types: foo"},
		{"group chain var", strings.Replace(bad, "</vars>", "c = \"cerberus('sch')\"\n</vars>", 1) + `<group name="g*" chain="c">` + "\ninterface {{ interface }}\n</group>\n", "Unsupported types: foo"},
		{"output attribute", group("") + `<output validate="sch"/>`, "Unsupported types: foo"},
		{"output functions", group("") + `<output functions="validate('sch')"/>`, "Unsupported types: foo"},
		{"allow_unknown not a bool", strings.Replace(group(`validate="sch2, allow_unknown='False'"`), "</vars>", "sch2 = {'interface': {'type': 'string'}}\n</vars>", 1), "{'allow_unknown': ['must be of dict type']}"},
		{"lambda", "<vars>\nsch = {'interface': {'coerce': lambda v: v.lower()}}\n</vars>\n" + `<group name="g*" validate="sch">` + "\ninterface {{ interface }}\n</group>\n", "is not a Python literal gottp can read"},
		{"string rule", strings.Replace(group(`validate="sch"`), "'type': 'foo'", "'check_with': 'is_odd'", 1), "{'interface': [{'check_with': ['none or more than one rule validate'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := CompileTemplate(c.template)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("compile error %v, want one containing %q", err, c.want)
			}
		})
	}
}

// TestCerberusSchemaFromParseVars: a schema passed to the parse is
// checked when the function runs: Cerberus's SchemaError fails the parse.
func TestCerberusSchemaFromParseVars(t *testing.T) {
	ct, err := CompileTemplate(`<group name="g*" validate="sch, errors='e'">
interface {{ interface }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(Inputs{"Default_Input": cerberusData}, Vars{"sch": map[string]interface{}{"interface": map[string]interface{}{"allowed": []interface{}{"Lo1"}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"g":[{"e":{"interface":["unallowed value Lo0"]},"interface":"Lo0","valid":false},{"e":{},"interface":"Lo1","valid":true}]}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("result %s, want %s", b, want)
	}
	_, err = ct.Parse(Inputs{"Default_Input": cerberusData}, Vars{"sch": map[string]interface{}{"interface": map[string]interface{}{"minlength": "2"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "SchemaError: {'interface': [{'minlength': ['must be of integer type']}]}") {
		t.Errorf("parse error %v, want Cerberus's SchemaError", err)
	}
}

// TestCerberusChangesNothingElse: validation reads a copy. The schema
// variable keeps its anyof_type (Cerberus expands it in place in Python),
// and the record keeps its values; only the validate fields are added.
func TestCerberusChangesNothingElse(t *testing.T) {
	schema := map[string]interface{}{
		"interface": map[string]interface{}{"anyof_type": []interface{}{"string", "integer"}, "default": "x"},
		"missing":   map[string]interface{}{"default": "filled", "rename": "renamed"},
	}
	before, _ := json.Marshal(schema)
	ct, err := CompileTemplate(`<group name="g*" validate="sch">
interface {{ interface }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(Inputs{"Default_Input": "interface Lo0\n"}, Vars{"sch": schema}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(schema); string(after) != string(before) {
		t.Errorf("the schema variable changed: %s, was %s", after, before)
	}
	want := []interface{}{map[string]interface{}{"g": []interface{}{map[string]interface{}{"interface": "Lo0", "valid": true}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result %#v, want %#v (normalization must not reach the record)", got, want)
	}
}

// TestCerberusUnderSandbox: validation has no side effects, so the
// Sandbox option allows it.
func TestCerberusUnderSandbox(t *testing.T) {
	ct, err := CompileTemplateWithOptions(`<vars>
sch = {'description': {'required': True}}
</vars>
<group name="g*" validate="sch" cerberus="sch, add_errors=True">
interface {{ interface }}
 description {{ description }}
</group>
<output validate="sch, errors='errors'"/>`, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(Inputs{"Default_Input": cerberusData}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"errors":{"description":["required field"]},"valid":false}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("result %s, want %s", b, want)
	}
}

// ruleOrderTemplate validates against a schema whose result depends on
// its rules' written order: the schema rule stops maxlength (Cerberus
// gives only "must be of dict type").
const ruleOrderTemplate = `<vars>
sch = {'a': {'schema': {'type': 'string'}, 'maxlength': 1}}
</vars>
<macro>
def shape(data):
    data["a"] = {"x": 1, "y": 2}
    return data
</macro>
<group name="g*" macro="shape" validate="sch, errors='errors'">
item {{ n }}
</group>`

const ruleOrderWant = `[{"g":[{"a":{"x":1,"y":2},"errors":{"a":["must be of dict type"]},"n":"one","valid":false}]}]`

// TestCerberusRuleOrderSurvivesSaving: a schema's rules run in their
// written order in <vars>, also in a template saved and loaded again,
// in each format.
func TestCerberusRuleOrderSurvivesSaving(t *testing.T) {
	ct, err := CompileTemplate(ruleOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, ct *CompiledTemplate) {
		got, err := ct.Parse(Inputs{"Default_Input": "item one\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b, _ := json.Marshal(got); string(b) != ruleOrderWant {
			t.Errorf("%s: result %s, want %s", name, b, ruleOrderWant)
		}
	}
	check("compiled", ct)
	for _, f := range []SerializationFormat{FormatJSON, FormatYAML, FormatGob} {
		data, err := SaveCompiledTemplateToBytes(ct, f)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		check(fmt.Sprintf("saved as %v", f), loaded)
	}
}

// TestCerberusOldSaveFailsLoudly: a template saved by a gottp that didn't
// save the written order of its <vars> dicts (no VarsKeyOrder) fails the
// parse when a schema's rules order matters, telling to recompile it.
func TestCerberusOldSaveFailsLoudly(t *testing.T) {
	ct, err := CompileTemplate(ruleOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["VarsKeyOrder"]; !ok {
		t.Fatal("the saved template has no VarsKeyOrder")
	}
	delete(m, "VarsKeyOrder")
	data, _ = json.Marshal(m)
	old, err := LoadCompiledTemplateFromBytes(data, FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Parse(Inputs{"Default_Input": "item one\n"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "it was saved by an older gottp") || !strings.Contains(err.Error(), "recompile the template from its text") || strings.Contains(err.Error(), "passed to Parse") {
		t.Errorf("parse error %v, want one telling to recompile the saved template", err)
	}
}

// TestCerberusKeepsOnlySchemaOrder: only the variables a Cerberus
// validation names as its schema keep their dicts' written order, so a
// large lookup dict in <vars> adds nothing to the saved template.
func TestCerberusKeepsOnlySchemaOrder(t *testing.T) {
	ct, err := CompileTemplate(`<template>
<template>
<vars>
sch = {'interface': {'type': 'string', 'regex': 'Lo.*'}}
lut = {'k1': {'a': 1, 'b': 2}, 'k2': {'a': 3, 'b': 4}}
</vars>
<group name="g*" validate="sch">
interface {{ interface }}
</group>
</template>
<template>
<vars>
osch = {'g': {'type': 'list', 'minlength': 1}}
other = {'x': 1, 'y': 2}
</vars>
<group name="h*">
interface {{ interface }}
</group>
<output validate="osch"/>
</template>
</template>`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range ct.compiled.VarsKeyOrder {
		got = append(got, k)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"osch", "sch"}) {
		t.Errorf("root VarsKeyOrder variables %v, want [osch sch]", got)
	}
	for i, child := range ct.compiled.Templates {
		for name := range child.VarsKeyOrder {
			if name != "sch" && name != "osch" {
				t.Errorf("child template %d keeps the order of %q", i, name)
			}
		}
	}
}

// TestCerberusOrderSensitiveSchemas: a schema whose result depends on an
// order gottp doesn't have fails loudly. A rename collision (or chain)
// compiles, and records with one of its fields validate as in Python TTP,
// but a record with two of them fails the parse, naming them: Cerberus
// renames a record's fields in the record's order, which gottp's records
// don't keep. A dict passed to Parse, whose rules order is unknown, fails
// the parse when a rule can stop the field's others.
func TestCerberusOrderSensitiveSchemas(t *testing.T) {
	ct, err := CompileTemplate(`<vars>
sch = {'desc': {'rename': 'description'}, 'descr': {'rename': 'description'}}
</vars>
<group name="g*" validate="sch, errors='e'">
interface {{ interface }}
 desc {{ desc }}
 descr {{ descr }}
</group>`)
	if err != nil {
		t.Fatalf("rename collision: compile error %v", err)
	}
	// Python TTP 0.10.1 with Cerberus 1.3.8 gives these results.
	got, err := ct.Parse(Inputs{"Default_Input": "interface Lo0\n desc one\ninterface Lo1\n descr two\n"}, nil, nil)
	if err != nil {
		t.Fatalf("rename collision, one field a record: %v", err)
	}
	want := `[{"g":[{"desc":"one","e":{},"interface":"Lo0","valid":true},{"descr":"two","e":{},"interface":"Lo1","valid":true}]}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("rename collision, one field a record: %s, want %s", b, want)
	}
	_, err = ct.Parse(Inputs{"Default_Input": "interface Lo0\n desc one\n descr two\n"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "the record {'desc': 'one', 'descr': 'two', 'interface': 'Lo0'} has both 'desc' and 'descr', which the Cerberus schema renames to 'description'") {
		t.Errorf("rename collision, both fields in a record: parse error %v", err)
	}
	ct, err = CompileTemplate(`<group name="g*" validate="sch, errors='e'">
interface {{ interface }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	sch := map[string]interface{}{"interface": map[string]interface{}{"dependencies": "x", "regex": "L.*"}}
	_, err = ct.Parse(Inputs{"Default_Input": cerberusData}, Vars{"sch": sch}, nil)
	if err == nil || !strings.Contains(err.Error(), "the rules dependencies, regex run in the order they were written") {
		t.Errorf("unordered Parse vars: parse error %v", err)
	}
	// A Parse vars dict replaces the template's ordered one.
	ct, err = CompileTemplate(ruleOrderTemplate)
	if err != nil {
		t.Fatal(err)
	}
	sch = map[string]interface{}{"a": map[string]interface{}{"schema": map[string]interface{}{"type": "string"}, "maxlength": 1}}
	_, err = ct.Parse(Inputs{"Default_Input": "item one\n"}, Vars{"sch": sch}, nil)
	if err == nil || !strings.Contains(err.Error(), "the rules maxlength, schema run in the order they were written") {
		t.Errorf("Parse vars over <vars>: parse error %v", err)
	}
}

// TestCerberusRegexFailsTheCompile: a regex rule gottp can't run fails
// the compile, before a value reaches it.
func TestCerberusRegexFailsTheCompile(t *testing.T) {
	for pattern, want := range map[string]string{
		`Lo(?=0)`: "lookahead (?=...) at position 2 is not supported",
		`(L)\\1`:  "backreference",
		`L[`:      "is not a valid Python regex",
	} {
		_, err := CompileTemplate("<vars>\nsch = {'interface': {'regex': '" + pattern + "'}}\n</vars>\n" + `<group name="g*" validate="sch">` + "\ninterface {{ interface }}\n</group>\n")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("regex %s: compile error %v, want one containing %q", pattern, err, want)
		}
	}
}

// TestCerberusTupleSurvivesSaving: a <vars> tuple stays a tuple for
// Cerberus in a saved template (#355).
func TestCerberusTupleSurvivesSaving(t *testing.T) {
	ct, err := CompileTemplate(`<vars>
sch = {'interface': {'type': ('boolean', 'dict')}}
</vars>
<group name="g" validate="sch, errors='e'">
interface {{ interface }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"g":{"e":{"interface":["must be of ('boolean', 'dict') type"]},"interface":"Lo0","valid":false}}]`
	check := func(name string, ct *CompiledTemplate) {
		got, err := ct.Parse(Inputs{"Default_Input": "interface Lo0\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b, _ := json.Marshal(got); string(b) != want {
			t.Errorf("%s: result %s, want %s", name, b, want)
		}
	}
	check("compiled", ct)
	for _, f := range []SerializationFormat{FormatJSON, FormatYAML, FormatGob} {
		data, err := SaveCompiledTemplateToBytes(ct, f)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		check(fmt.Sprintf("saved as %v", f), loaded)
	}
}
