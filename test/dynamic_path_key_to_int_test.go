package test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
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
			ct, err := gottp.CompileTemplate(vlanTpl + "<output format=\"" + tt.format + "\"/>")
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": vlanData}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true})
			if err != nil {
				t.Fatal(err)
			}
			if res != tt.want {
				t.Errorf("Parse = %q, want %q", res, tt.want)
			}
		})
	}
	// Without the option the keys are strings, as before.
	ct, err := gottp.CompileTemplate(vlanTpl + "<output format=\"pprint\"/>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": vlanData}, nil, nil)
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
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{DynamicPathKeyToInt: true})
	if err := p.AddTemplate(vlanTpl); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput(vlanData, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	got, err := p.ResultWithOptions(&gottp.ResultOptions{Format: "pprint"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "[{'vlans': {9: {'name': 'a'}, 10: {'name': 'b'}, 100: {'name': 'c'}}}]"; mustJSON(t, got) != mustJSON(t, []interface{}{want}) {
		t.Errorf("ResultWithOptions = %v, want [%q]", got, want)
	}
}

// Where gottp's string keys can't give TTP's results, the parse fails
// rather than give other results: a key int() can't read, a second record
// at a path with an int key (TTP drops the records there, also for "01"
// then "1", one int), a str key saved beside an int key of the same text
// (TTP keeps 5 and '5' apart: a parent's line after its child group, a
// "**" path, and the other order), a dict with int and str keys for json
// (TTP's TypeError), an output
// that would show the keys as strings, and a lookup of another template's
// results, whose keys of digits gottp can't tell are ints. TTP raises the
// KeyError for an int key after a null path. Checked against TTP 0.10.1.
func TestDynamicPathKeyToIntFails(t *testing.T) {
	for _, tt := range []struct{ name, tpl, data, want string }{
		// TTP: {'vlans': None}.
		{"keys TTP makes one int", vlanTpl, "vlan 01\n name a\nvlan 1\n name b\n", `sets "vlans" to None`},
		// TTP: {'x': {5: {'v': 'z'}, '5': 'Q', 'h': 'a'}}.
		{"str key merged beside an int key", "<group name=\"x\">\nhdr {{ h }}\n <group name=\"{{k}}\">\n k {{k}} {{v}}\n </group>\ntail {{ 5 }}\n</group>\n", "hdr a\n k 5 z\ntail Q\n", `the key "5" and the result path key 5 are two keys`},
		// TTP: {'x': {5: {'w': 'z'}, '5': '1'}}.
		{"str key at a ** path beside an int key", "<group name=\"x.{{n}}\">\nn {{n}} {{w}}\n</group>\n<group name=\"x**\">\nkey {{ 5 }}\n</group>\n", "n 5 z\nkey 1\n", `the key "5" and the result path key 5 are two keys`},
		// TTP: {'x': {'5': '1', 5: {'w': 'z'}}}.
		{"int key beside a str key", "<group name=\"x**\">\nkey {{ 5 }}\n</group>\n<group name=\"x.{{n}}\">\nn {{n}} {{w}}\n</group>\n", "key 1\nn 5 z\n", `the result path key 5 and the key "5" are two keys`},
		{"int key after a null path", "<group name=\"_.{{k}}\">\nk {{k}} {{v}}\n</group>\n", "k 1 a\n", `KeyError: '1'`},
		{"int key after an inner null path", "<group name=\"a._.{{k}}\">\nk {{k}} {{v}}\n</group>\n", "k 1 a\n", `KeyError: '1'`},
		// The key 1 under x is an int: dict_by_path looks up the str '1'.
		{"int key after a null path, the int there", "<group name=\"x\">\nk {{ h }}\n<group name=\"1\">\nw {{ w }}\n</group>\n</group>\n<group name=\"x._.{{n}}\">\nz {{ n }} {{ z }}\n</group>\n", "k a\nw b\nz 1 q\n", `KeyError: '1'`},
		{"key int() can't read", vlanTpl, "vlan ²\n name a\n", `ValueError: invalid literal for int() with base 10: '²'`},
		{"second record at an int key", "<group name=\"static.5\">\nstatic {{ x }}\n</group>\n", "static a\nstatic b\n", `sets "static" to None`},
		{"json with int and str keys", vlanTpl + "<output format=\"json\"/>", "vlan 1\n name a\nvlan a\n name b\n", `TypeError: '<' not supported between instances of 'str' and 'int'`},
		{"jinja2", vlanTpl + "<output format=\"jinja2\">{{ _data_ }}</output>", vlanData, `format "jinja2" with dynamic_path_key_to_int`},
		{"syslog without a text format", vlanTpl + "<output returner=\"syslog\" servers=\"192.0.2.1\"/>", vlanData, `returner "syslog" without a text format`},
		// TTP's csv formatter: sep.join(table[0]) of int headers (#406).
		{"csv with int headers", vlanTpl + "<output format=\"csv\" path=\"vlans\"/>", vlanData, `TypeError: sequence item 0: expected str instance, int found`},
		// TTP's table formatter: sorted() of int and str headers.
		{"table with int and str headers", "<group name=\"{{ vid }}\">\nvlan {{ vid }}\n name {{ name }}\n</group>\n<group name=\"x\">\nx {{ y }}\n</group>\n<output format=\"table\"/>", "vlan 9\n name a\nx z\n", `TypeError: '<' not supported between instances of 'str' and 'int'`},
		{"output function", vlanTpl + "<output dict_to_list=\"key_name='k'\" format=\"json\"/>", vlanData, `output function "dict_to_list"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ct.Parse(gottp.Inputs{"Default_Input": tt.data}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// A key TTP makes an int is the int's decimal text in the Go results, what
// TTP's json writes for it (#385); TTP 0.10.1 gives {7: ...} and {10: ...}.
func TestDynamicPathKeyToIntKeyText(t *testing.T) {
	for _, tt := range []struct{ name, data, want string }{
		{"leading zeros", "vlan 007\n name a\n", `[{"vlans":{"7":{"name":"a"}}}]`},
		{"Unicode digits", "vlan ١٠\n name a\n", `[{"vlans":{"10":{"name":"a"}}}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(vlanTpl)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": tt.data}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := mustJSON(t, res); got != tt.want {
				t.Errorf("results = %s, want %s", got, tt.want)
			}
		})
	}
}

// A lookup(template=...) of another template's results fails on a key of
// digits, which may be an int there (TTP's lookup of the str '10' misses
// the key 10; here TTP gives the ports no info). A key of other text is
// found as before.
func TestDynamicPathKeyToIntTemplateLookup(t *testing.T) {
	t1 := "<template name=\"t1\">\n<group name=\"vl.{{vid}}\">\nvlan {{vid}} {{name}}\n</group>\n</template>"
	t2 := "<template name=\"t2\">\n<group name=\"ports\" lookup=\"vid, template='t1.vl', add_field='info'\">\nport {{p}} {{vid}}\n</group>\n</template>"
	for _, tt := range []struct{ name, data, want, wantErr string }{
		{"int key", "vlan 10 data\nport 1 10\n", "", `may be an int in Python TTP`},
		{"str key", "vlan x data\nport 1 x\n", `[[{"vl":{"x":{"name":"data"}}}],[{"ports":{"info":{"name":"data"},"p":"1","vid":"x"}}]]`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := gottp.NewParserWithOptions(&gottp.ParserOptions{DynamicPathKeyToInt: true})
			for _, tpl := range []string{t1, t2} {
				if err := p.AddTemplate(tpl); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.AddInputWithOptions(tt.data, &gottp.InputOptions{TemplateName: "_all_"}); err != nil {
				t.Fatal(err)
			}
			err := p.Parse()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := mustJSON(t, p.Result()); got != tt.want {
				t.Errorf("results = %s, want %s", got, tt.want)
			}
		})
	}
}

// The terminal and file returners write Python's str() of the results with
// the int keys as ints, as TTP prints them (#406). TTP 0.10.1 writes
// [{'vlans': {9: {'name': 'a'}, 10: {'name': 'b'}, 100: {'name': 'c'}}}].
func TestDynamicPathKeyToIntFileReturner(t *testing.T) {
	dir := t.TempDir()
	tpl := vlanTpl + "<output returner=\"file\" url=\"" + dir + "/\" filename=\"r.txt\"/>\n" +
		"<output format=\"table\" path=\"vlans\" key=\"vid\" returner=\"file\" url=\"" + dir + "/\" filename=\"t.txt\"/>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": vlanData}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"r.txt": "[{'vlans': {9: {'name': 'a'}, 10: {'name': 'b'}, 100: {'name': 'c'}}}]",
		"t.txt": "[['name', 'vid'], ['a', 9], ['b', 10], ['c', 100]]",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
}

// The terminal and file returners and a key= column write the int keys in
// the order they were added, as Python's dict keeps them, not sorted
// (#406), among the str keys (the results' key order, #414). TTP 0.10.1 gives the strings below for this input.
func TestDynamicPathKeyToIntInsertionOrder(t *testing.T) {
	const data = "vlan 100\n name a\nvlan 9\n name b\nvlan 10\n name c\n"
	dir := t.TempDir()
	tpl := vlanTpl + "<output returner=\"file\" url=\"" + dir + "/\" filename=\"r.txt\"/>\n" +
		"<output format=\"table\" path=\"vlans\" key=\"vid\" returner=\"file\" url=\"" + dir + "/\" filename=\"t.txt\"/>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"r.txt": "[{'vlans': {100: {'name': 'a'}, 9: {'name': 'b'}, 10: {'name': 'c'}}}]",
		"t.txt": "[['name', 'vid'], ['a', 100], ['b', 9], ['c', 10]]",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}

	ct, err = gottp.CompileTemplate(vlanTpl + "<output returner=\"terminal\"/>")
	if err != nil {
		t.Fatal(err)
	}
	var perr error
	stdout, _ := captureOutput(t, func() {
		_, perr = ct.Parse(gottp.Inputs{"Default_Input": data}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true})
	})
	if perr != nil {
		t.Fatal(perr)
	}
	if want := "[{'vlans': {100: {'name': 'a'}, 9: {'name': 'b'}, 10: {'name': 'c'}}}]\n"; runtime.GOOS != "js" && stdout != want {
		t.Errorf("terminal printed %q, want %q", stdout, want)
	}

	// A dict with int and str keys has them in the order TTP's results
	// added them, int and str alike (#414), in str(), a key= column and
	// yaml. TTP 0.10.1 gives these.
	const mixed = "vlan 100\n name a\nvlan blue\n name b\nvlan 9\n name c\n"
	stdout, _ = captureOutput(t, func() {
		_, perr = ct.Parse(gottp.Inputs{"Default_Input": mixed}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true})
	})
	if perr != nil {
		t.Fatalf("mixed keys on the terminal: %v", perr)
	}
	if want := "[{'vlans': {100: {'name': 'a'}, 'blue': {'name': 'b'}, 9: {'name': 'c'}}}]\n"; runtime.GOOS != "js" && stdout != want {
		t.Errorf("mixed keys: terminal printed %q, want %q", stdout, want)
	}
	ct, err = gottp.CompileTemplate(vlanTpl + "<output format=\"table\" path=\"vlans\" key=\"vid\" returner=\"file\" url=\"" + dir + "/\" filename=\"m.txt\"/>\n" +
		"<output format=\"yaml\" returner=\"file\" url=\"" + dir + "/\" filename=\"m.yaml\"/>")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": mixed}, nil, &gottp.ParseOptions{DynamicPathKeyToInt: true}); err != nil {
		t.Fatalf("mixed keys in a key= column: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "m.txt")); err != nil {
		t.Fatal(err)
	} else if want := "[['name', 'vid'], ['a', 100], ['b', 'blue'], ['c', 9]]"; string(got) != want {
		t.Errorf("mixed keys: m.txt = %s, want %s", got, want)
	}
	// PyYAML can't sort the keys, so it writes them in the dict's order.
	// The table's key= added vid to the results' dicts, an int where the
	// key is one, as TTP's dict_to_list does (#414).
	if got, err := os.ReadFile(filepath.Join(dir, "m.yaml")); err != nil {
		t.Fatal(err)
	} else if want := "- vlans:\n    100:\n      name: a\n      vid: 100\n    blue:\n      name: b\n      vid: blue\n    9:\n      name: c\n      vid: 9\n"; string(got) != want {
		t.Errorf("mixed keys: m.yaml = %q, want %q", got, want)
	}
}
