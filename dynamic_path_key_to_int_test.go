package gottp

import (
	"strings"
	"testing"
)

const vlanTpl = "<group name=\"vlans.{{ vid }}\">\nvlan {{ vid }}\n name {{ name }}\n</group>\n"
const vlanData = "vlan 9\n name a\nvlan 10\n name b\nvlan 100\n name c\n"

// With ParseOptions.DynamicPathKeyToInt the Go results keep string keys,
// and the json, yaml and pprint formatters write the keys TTP makes ints
// as TTP 0.10.1 does (ttp(dynamic_path_key_to_int=True)), in numeric
// order (#385). The repros cover the Python-style API.
func TestDynamicPathKeyToIntCompiled(t *testing.T) {
	for _, tt := range []struct{ format, want string }{
		{"yaml", "- vlans:\n    9:\n      name: a\n    10:\n      name: b\n    100:\n      name: c\n"},
		{"pprint", "[{'vlans': {9: {'name': 'a'}, 10: {'name': 'b'}, 100: {'name': 'c'}}}]"},
		{"json", "[\n    {\n        \"vlans\": {\n            \"9\": {\n                \"name\": \"a\"\n            },\n            \"10\": {\n                \"name\": \"b\"\n            },\n            \"100\": {\n                \"name\": \"c\"\n            }\n        }\n    }\n]"},
	} {
		t.Run(tt.format, func(t *testing.T) {
			ct, err := CompileTemplate(vlanTpl + "<output format=\"" + tt.format + "\"/>")
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(Inputs{"Default_Input": vlanData}, nil, &ParseOptions{DynamicPathKeyToInt: true})
			if err != nil {
				t.Fatal(err)
			}
			if res != tt.want {
				t.Errorf("Parse = %q, want %q", res, tt.want)
			}
		})
	}
	// Without the option the keys are strings, as before.
	ct, err := CompileTemplate(vlanTpl + "<output format=\"pprint\"/>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(Inputs{"Default_Input": vlanData}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[{'vlans': {'10': {'name': 'b'}, '100': {'name': 'c'}, '9': {'name': 'a'}}}]"; res != want {
		t.Errorf("without the option: %q, want %q", res, want)
	}
}

// PythonParser.ResultWithOptions formats the results it kept with their int
// keys.
func TestDynamicPathKeyToIntResultWithOptions(t *testing.T) {
	p := NewParserWithOptions(&ParserOptions{DynamicPathKeyToInt: true})
	if err := p.AddTemplate(vlanTpl); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput(vlanData, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, err := p.ResultWithOptions(&ResultOptions{Format: "pprint"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "[{'vlans': {9: {'name': 'a'}, 10: {'name': 'b'}, 100: {'name': 'c'}}}]"; mustJSON(t, got) != mustJSON(t, []interface{}{want}) {
		t.Errorf("ResultWithOptions = %v, want [%q]", got, want)
	}
}

// Where gottp's string keys can't give TTP's results, the parse fails
// rather than give other results: two keys TTP merges into one int, a key
// int() can't read, a second record at a path with an int key (TTP drops
// the records there), a dict with int and str keys for json (TTP's
// TypeError) and yaml (PyYAML writes insertion order), and an output that
// would show the keys as strings. Checked against TTP 0.10.1.
func TestDynamicPathKeyToIntFails(t *testing.T) {
	for _, tt := range []struct{ name, tpl, data, want string }{
		{"keys TTP merges", vlanTpl, "vlan 01\n name a\nvlan 1\n name b\n", `are both the int 1`},
		{"key int() can't read", vlanTpl, "vlan ²\n name a\n", `ValueError: invalid literal for int() with base 10: '²'`},
		{"second record at an int key", "<group name=\"static.5\">\nstatic {{ x }}\n</group>\n", "static a\nstatic b\n", `sets "static" to None`},
		{"json with int and str keys", vlanTpl + "<output format=\"json\"/>", "vlan 1\n name a\nvlan a\n name b\n", `TypeError: '<' not supported between instances of 'str' and 'int'`},
		{"yaml with int and str keys", vlanTpl + "<output format=\"yaml\"/>", "vlan 1\n name a\nvlan a\n name b\n", `int keys (1) and str keys ('a')`},
		{"csv", vlanTpl + "<output format=\"csv\"/>", vlanData, `format "csv" with dynamic_path_key_to_int`},
		{"terminal without a text format", vlanTpl + "<output returner=\"terminal\"/>", vlanData, `returner "terminal" without a text format`},
		{"output function", vlanTpl + "<output dict_to_list=\"key_name='k'\" format=\"json\"/>", vlanData, `output function "dict_to_list"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := CompileTemplate(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ct.Parse(Inputs{"Default_Input": tt.data}, nil, &ParseOptions{DynamicPathKeyToInt: true})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}
