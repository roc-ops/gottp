package gottp

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/pyre"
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
// save the written order of its <vars> dicts (no VarsKeyOrderShared) fails the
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
	if _, ok := m["VarsKeyOrderShared"]; !ok {
		t.Fatal("the saved template has no VarsKeyOrderShared")
	}
	delete(m, "VarsKeyOrderShared")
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

// TestCerberusKeepsSchemaOrder: the variables keep their dicts' written
// order, a Cerberus schema's and every other's, whose dicts the results
// may hold copies of (#414).
func TestCerberusKeepsSchemaOrder(t *testing.T) {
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
	if !reflect.DeepEqual(got, []string{"lut", "osch", "other", "sch"}) {
		t.Errorf("root VarsKeyOrder variables %v, want [lut osch other sch]", got)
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

// Issue #231: a compiled template saved as YAML must load again whatever
// its strings hold. yaml.v3 writes a string that starts with a space or a
// line break (a <macro> source starts with the line break after <macro>) as
// a literal block with an indentation indicator it can't read back inside a
// sequence, and one whose first line starts with a tab as a block it
// rejects.

var serializeStringFormats = []string{"gob", "json", "yaml"}

// roundTrip saves ct in format and loads it again, and checks that a second
// save writes the same bytes.
func roundTrip(t *testing.T, ct *CompiledTemplate, format string) *CompiledTemplate {
	t.Helper()
	data, err := SaveCompiledTemplate(ct, format)
	if err != nil {
		t.Fatalf("%s save: %v", format, err)
	}
	loaded, err := LoadCompiledTemplate(data, format)
	if err != nil {
		t.Fatalf("%s load: %v\n%s", format, err, data)
	}
	if format != "gob" {
		data2, err := SaveCompiledTemplate(loaded, format)
		if err != nil {
			t.Fatalf("%s save again: %v", format, err)
		}
		if string(data2) != string(data) {
			t.Errorf("a second %s save differs from the first:\n%s\nfirst:\n%s", format, data2, data)
		}
	}
	return loaded
}

func parseResult(t *testing.T, ct *CompiledTemplate, input string) interface{} {
	t.Helper()
	res, err := ct.Parse(Inputs{"Default_Input": input}, nil, nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return res
}

// Macro sources that yaml.v3 wrote as text it couldn't read, and others
// near them.
var awkwardMacroSources = map[string]string{
	"leading newline (#231)":  "\ndef f(data):\n    data[\"y\"] = 1\n    return data\n",
	"leading blank lines":     "\n\n\ndef f(data):\n    data[\"y\"] = 1\n    return data\n",
	"leading spaces":          "  def f(data):\n      data[\"y\"] = 1\n      return data\n",
	"newline then spaces":     "\n    def f(data):\n        data[\"y\"] = 1\n        return data\n",
	"tab indentation":         "\ndef f(data):\n\tdata[\"y\"] = 1\n\treturn data\n",
	"leading tab":             "\tdef f(data):\n\t\tdata[\"y\"] = 1\n\t\treturn data\n",
	"trailing spaces":         "\ndef f(data):  \n    data[\"y\"] = 1   \n    return data \n",
	"trailing blank lines":    "\ndef f(data):\n    data[\"y\"] = 1\n    return data\n\n\n   \n",
	"CRLF":                    "\r\ndef f(data):\r\n    data[\"y\"] = 1\r\n    return data\r\n",
	"no trailing newline":     "def f(data):\n    data[\"y\"] = 1\n    return data",
	"newline, no trailing nl": "\ndef f(data):\n    data[\"y\"] = 1\n    return data",
	"unicode":                 "\n# é ✓ 日本 🙂\ndef f(data):\n    data[\"y\"] = \"é✓日本🙂\"\n    return data\n",
	"yaml-looking text":       "\n# key: value\n# - item\n# |4\ndef f(data):\n    data[\"y\"] = \"a: b # c\"\n    return data\n",
}

func TestSaveLoadAwkwardMacroSources(t *testing.T) {
	for name, src := range awkwardMacroSources {
		t.Run(name, func(t *testing.T) {
			tpl := "<macro>" + src + "</macro>\n" +
				"<doc>" + src + "</doc>\n" +
				"<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			// The compiler keeps the text as it is, except that CRLF
			// line ends are LF (the random-strings test keeps a CR).
			if got := ct.compiled.Macros; len(got) != 1 || got[0].Source != strings.ReplaceAll(src, "\r\n", "\n") {
				t.Fatalf("compiled macros: %+v", got)
			}
			src := ct.compiled.Macros[0].Source
			want := parseResult(t, ct, "x 1\nx 2\n")
			for _, format := range serializeStringFormats {
				t.Run(format, func(t *testing.T) {
					loaded := roundTrip(t, ct, format)
					if got := loaded.compiled.Macros[0].Source; got != src {
						t.Errorf("macro source %q, want %q", got, src)
					}
					if loaded.compiled.Doc != ct.compiled.Doc {
						t.Errorf("doc %q, want %q", loaded.compiled.Doc, ct.compiled.Doc)
					}
					if got := parseResult(t, loaded, "x 1\nx 2\n"); !reflect.DeepEqual(got, want) {
						t.Errorf("parse after %s round trip:\n%#v\nwant:\n%#v", format, got, want)
					}
				})
			}
		})
	}
}

// The issue's template, with nested and child templates, vars and a regex.
func TestSaveLoadMacroTemplateYAML(t *testing.T) {
	tpl := "<macro>\ndef f(data):\n    data[\"y\"] = 1\n    return data\n</macro>\n" +
		"<vars>\n  pat = \"\\\\d+\"\n</vars>\n" +
		"<group name=\"g\" macro=\"f\">\nx {{ x | re(\"\\\\d+\") }}\n<group name=\"c\">\n  c {{ c }}\n</group>\n</group>\n" +
		"<template name=\"t2\">\n<macro>\n  def h(data):\n      return data\n</macro>\n<group name=\"h\" macro=\"h\">\nh {{ h }}\n</group>\n</template>"
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	input := "x 1\n  c a\nh z\n"
	want := parseResult(t, ct, input)
	for _, format := range serializeStringFormats {
		t.Run(format, func(t *testing.T) {
			if got := parseResult(t, roundTrip(t, ct, format), input); !reflect.DeepEqual(got, want) {
				t.Errorf("parse after %s round trip:\n%#v\nwant:\n%#v", format, got, want)
			}
		})
	}
}

// A template without such strings is saved as YAML as it was before #231:
// no string is double-quoted, and block scalars keep their form.
func TestSaveYAMLKeepsPlainForm(t *testing.T) {
	tpl := "<macro>def f(data):\n    return data\n</macro>\n<doc>Interfaces.\nSecond line.\n</doc>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"source: |\n", "doc: |"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("saved YAML lacks %q:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "gottp-yaml-str-") {
		t.Errorf("saved YAML has a placeholder:\n%s", data)
	}
}

// Text a version before the fix saved for a macro whose source has no
// leading line break still loads.
func TestLoadYAMLSavedBeforeFix(t *testing.T) {
	ct, err := CompileTemplate("<macro>def f(data):\n    data[\"y\"] = 1\n    return data\n</macro>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "      source: |\n            def f(data):\n") &&
		!strings.Contains(string(data), "source: |\n") {
		t.Fatalf("unexpected form:\n%s", data)
	}
	loaded, err := LoadCompiledTemplate(data, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := parseResult(t, loaded, "x 1\n"), parseResult(t, ct, "x 1\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// Random strings in every kind of string slot round-trip exactly: the macro
// source, the doc, a var's value, a var name (a map key), strings in a
// var's list and dict, and warnings.
func TestSaveLoadRandomStrings(t *testing.T) {
	alphabet := []string{"a", "z", "0", " ", "  ", "\t", "\n", "\r", "\r\n", "#", ":", "- ", "|", ">", "\"", "'", "\\", "é", "日", "🙂", "\u0085", "\u2028", "\u2029", "\x00", "{{", "%"}
	rng := rand.New(rand.NewSource(231))
	randString := func() string {
		var b strings.Builder
		for n := rng.Intn(12); n >= 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		return b.String()
	}
	const tpl = "<macro>\ndef f(data):\n    return data\n</macro>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
	for i := 0; i < 300; i++ {
		ct, err := CompileTemplate(tpl)
		if err != nil {
			t.Fatal(err)
		}
		c := ct.compiled
		strs := []string{randString(), randString(), randString(), randString(), randString(), randString()}
		c.Macros[0].Source = strs[0]
		c.Doc = strs[1]
		c.Vars = map[string]interface{}{"v": strs[2], strs[3]: []interface{}{strs[4], map[string]interface{}{"k": strs[5]}}}
		c.Warnings = []string{strs[5], strs[0]}
		for _, format := range []string{"json", "yaml"} {
			loaded := roundTrip(t, ct, format)
			l := loaded.compiled
			if l.Macros[0].Source != strs[0] || l.Doc != strs[1] || !reflect.DeepEqual(l.Warnings, c.Warnings) {
				t.Fatalf("%s: strings %q came back as source %q, doc %q, warnings %q", format, strs, l.Macros[0].Source, l.Doc, l.Warnings)
			}
			if !reflect.DeepEqual(l.Vars, c.Vars) {
				t.Fatalf("%s: vars %#v came back as %#v", format, c.Vars, l.Vars)
			}
		}
	}
}

// A line's regex is saved as its Python source text (MarshalText), which
// needs quoting like any other string. Saving doesn't change the template.
func TestSaveLoadAwkwardRegexSource(t *testing.T) {
	for _, src := range []string{"\nx (\\S+)", "  x (\\S+)\n", "\tx\n(\\S+)", "x (\\S+)\n"} {
		ct, err := CompileTemplate("<group name=\"g\">\nx {{ x }}\n</group>")
		if err != nil {
			t.Fatal(err)
		}
		ct.compiled.Groups[0].Patterns[0].Regex = pyre.MustCompile(src)
		for _, format := range serializeStringFormats {
			loaded := roundTrip(t, ct, format)
			if got := loaded.compiled.Groups[0].Patterns[0].Regex.String(); got != src {
				t.Errorf("%s: regex %q came back as %q", format, src, got)
			}
			if got := ct.compiled.Groups[0].Patterns[0].Regex.String(); got != src {
				t.Fatalf("%s: saving changed the regex to %q", format, got)
			}
		}
	}
}

// A mapping with keys that need quoting is written in the byte order of its
// keys, so a save is repeatable whatever Go's map order.
func TestSaveYAMLQuotedKeysRepeatable(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"g\">\nx {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]interface{}{"a": 1, "zz": 3}
	for _, k := range "abcdefghij" {
		vars["\n k"+string(k)] = "\nv"
	}
	ct.compiled.Vars = vars
	first, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		data, err := SaveCompiledTemplate(ct, "yaml")
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(first) {
			t.Fatalf("save %d differs from the first:\n%s\nfirst:\n%s", i, data, first)
		}
	}
	text := string(first)
	ka, kj, a, zz := strings.Index(text, `"\n ka"`), strings.Index(text, `"\n kj"`), strings.Index(text, "a: 1"), strings.Index(text, "zz: 3")
	if !(ka >= 0 && ka < kj && kj < a && a < zz) {
		t.Errorf("keys not in byte order (\"\\n ka\" < \"\\n kj\" < a < zz):\n%s", text)
	}
	loaded := roundTrip(t, ct, "yaml")
	if !reflect.DeepEqual(loaded.compiled.Vars, vars) {
		t.Errorf("vars %#v came back as %#v", vars, loaded.compiled.Vars)
	}
}
