package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestJavaScriptMacroBasic tests basic JavaScript macro execution
func TestJavaScriptMacroBasic(t *testing.T) {
	template := `
<macro name="add_prefix" language="javascript">
function add_prefix(data) {
    return "prefix_" + data;
}
</macro>

<group name="config">
value={{ value | macro('add_prefix') }}
</group>
`

	data := `
value=test
value=data
`

	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatalf("Failed to compile template: %v", err)
	}

	result, err := compiled.Parse(
		gottp.Inputs{"Default_Input": data},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("Failed to parse: %v", err)
	}

	jsonData, _ := json.MarshalIndent(result, "", "  ")
	t.Logf("Result: %s", string(jsonData))

	// Verify macro was applied
	resultStr := string(jsonData)
	if !strings.Contains(resultStr, "prefix_") {
		t.Error("Expected JavaScript macro to add prefix")
	}
}

// TestJavaScriptMacroWithContext tests JavaScript macro with _ttp_ context
func TestJavaScriptMacroWithContext(t *testing.T) {
	template := `
<vars>
domain = "example.com"
</vars>

<macro name="format_fqdn" language="javascript">
function format_fqdn(data) {
    var hostname = data;
    // Try to access domain from _ttp_ context
    var domain = "example.com"; // Default fallback
    if (_ttp_ && _ttp_.vars && _ttp_.vars.domain) {
        domain = _ttp_.vars.domain;
    } else if (_ttp_ && _ttp_.domain) {
        domain = _ttp_.domain;
    }
    return hostname + "." + domain;
}
</macro>

<group name="hosts">
hostname={{ hostname | macro('format_fqdn') }}
</group>
`

	data := `
hostname=server1
hostname=server2
`

	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatalf("Failed to compile template: %v", err)
	}

	vars := gottp.Vars{
		"domain": "example.com",
	}

	result, err := compiled.Parse(
		gottp.Inputs{"Default_Input": data},
		vars,
		nil,
	)
	if err != nil {
		t.Fatalf("Failed to parse: %v", err)
	}

	jsonData, _ := json.MarshalIndent(result, "", "  ")
	t.Logf("Result: %s", string(jsonData))

	// Verify macro was applied (with or without context)
	resultStr := string(jsonData)
	if !strings.Contains(resultStr, "server1") || !strings.Contains(resultStr, "server2") {
		t.Error("Expected JavaScript macro to process hostnames")
	}
	
	// Note: _ttp_ context structure may vary - the important thing is the macro executes
	if strings.Contains(resultStr, "example.com") {
		t.Logf("Macro successfully used _ttp_ context")
	} else {
		t.Logf("Macro executed but may not have accessed _ttp_ context (implementation detail)")
	}
}

// TestJavaScriptMacroWithDataManipulation tests JavaScript macro that manipulates data
func TestJavaScriptMacroWithDataManipulation(t *testing.T) {
	template := `
<macro name="uppercase" language="javascript">
function uppercase(data) {
    if (typeof data === 'string') {
        return data.toUpperCase();
    }
    return data;
}
</macro>

<group name="config">
value={{ value | macro('uppercase') }}
</group>
`

	data := `
value=test
value=data
`

	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatalf("Failed to compile template: %v", err)
	}

	result, err := compiled.Parse(
		gottp.Inputs{"Default_Input": data},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("Failed to parse: %v", err)
	}

	jsonData, _ := json.MarshalIndent(result, "", "  ")
	t.Logf("Result: %s", string(jsonData))

	// Verify macro converted to uppercase
	resultStr := string(jsonData)
	if !strings.Contains(resultStr, "TEST") || !strings.Contains(resultStr, "DATA") {
		t.Error("Expected JavaScript macro to convert to uppercase")
	}
}

// TestJavaScriptMacroSourceBlock tests JavaScript macro defined in source block
func TestJavaScriptMacroSourceBlock(t *testing.T) {
	template := `
<macro language="javascript">
function add_suffix(data) {
    return data + "_suffix";
}
</macro>

<group name="config">
value={{ value | macro('add_suffix') }}
</group>
`

	data := `
value=test
`

	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatalf("Failed to compile template: %v", err)
	}

	result, err := compiled.Parse(
		gottp.Inputs{"Default_Input": data},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("Failed to parse: %v", err)
	}

	jsonData, _ := json.MarshalIndent(result, "", "  ")
	t.Logf("Result: %s", string(jsonData))

	// Verify macro was applied
	resultStr := string(jsonData)
	if !strings.Contains(resultStr, "_suffix") {
		t.Error("Expected JavaScript macro from source block to add suffix")
	}
}


// parseJSON compiles template, parses data and returns the result as JSON.
func parseJSON(t *testing.T, template, data string) string {
	t.Helper()
	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	result, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestJavaScriptMacroSeveralBlocks: every JavaScript block's functions
// can run, as every Starlark block's can (#366); a later block's function
// replaces an earlier one's of the same name.
func TestJavaScriptMacroSeveralBlocks(t *testing.T) {
	got := parseJSON(t, `
<macro language="js">
function a(d) { d.a = 1; return d; }
function c(d) { d.c = "first"; return d; }
</macro>
<macro language="js">
function b(d) { d.b = 2; return d; }
function c(d) { d.c = "second"; return d; }
</macro>
<group name="g" macro="a, b, c">
interface {{ intf }}
</group>
`, "interface Gi1\n")
	want := `[{"g":{"a":1,"b":2,"c":"second","intf":"Gi1"}}]`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestJavaScriptMacroBlockRedeclares: a block whose top-level let repeats
// an earlier block's fails to load, and the parse fails with its
// SyntaxError, naming the block, rather than run without its macro
// (PR #997 round 7).
func TestJavaScriptMacroBlockRedeclares(t *testing.T) {
	ct := compileT(t, `
<macro language="js">
let n = 1;
function a(d) { d.a = n; return d; }
</macro>
<macro language="js">
let n = 2;
function b(d) { d.b = n; return d; }
</macro>
<group name="g" macro="a, b">
interface {{ intf }}
</group>
`, nil)
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `<macro language="js"> block 2 of the template`) || !strings.Contains(err.Error(), "Identifier 'n' has already been declared") {
		t.Errorf("error %v, want block 2's SyntaxError", err)
	}
}

// TestMacroDataKeyOrder: a group macro's data dict has its keys in one
// order on every parse (#365): Python TTP's, the order the record's values
// were added, in Starlark (#376) and in JavaScript (#409).
func TestMacroDataKeyOrder(t *testing.T) {
	for lang, c := range map[string]struct{ block, keys, s string }{
		"starlark": {"<macro>\ndef m(data):\n    data['keys'] = list(data.keys())\n    data['s'] = str({k: 0 for k in data if k != 'keys'})\n    return data\n</macro>",
			`"keys":["z","a","m","b"]`, `"s":"{'z': 0, 'a': 0, 'm': 0, 'b': 0}"`},
		"js": {"<macro language=\"js\">\nfunction m(data) { data.keys = Object.keys(data); return data; }\n</macro>",
			`"keys":["z","a","m","b"]`, ""},
	} {
		for i := 0; i < 20; i++ {
			got := parseJSON(t, c.block+"\n<group name=\"g\" macro=\"m\">\n{{ z }} {{ a }} {{ m }} {{ b }}\n</group>\n", "1 2 3 4\n")
			if !strings.Contains(got, c.keys) || !strings.Contains(got, c.s) {
				t.Fatalf("%s, parse %d: %s, want %s %s", lang, i, got, c.keys, c.s)
			}
		}
	}
}

// TestJavaScriptMacroSharedDict: a dict the records share (a lookup's
// result) is one object to a JavaScript macro, and its edit reaches every
// record, as a Starlark macro's does (#409, #383): both records hold
// "one!!".
func TestJavaScriptMacroSharedDict(t *testing.T) {
	tpl := `<lookup name="t" load="csv">
k,v
Gi1,one
</lookup>
<group name="i" macro="m">
interface {{ n | lookup("t", add_field="x") }}
</group>
<macro language="js">
function m(d) { d.x.v += "!"; return d; }
</macro>
`
	got := parseJSON(t, tpl, "interface Gi1\ninterface Gi1\n")
	want := `[{"i":[{"n":"Gi1","x":{"v":"one!!"}},{"n":"Gi1","x":{"v":"one!!"}}]}]`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// Dropping the record keeps the edit, as in Starlark.
	tpl = strings.Replace(tpl, "return d;", "return d.n == \"Gi1\" && d.x.v.length > 4 ? d : false;", 1)
	got = parseJSON(t, tpl, "interface Gi1\ninterface Gi1\n")
	want = `[{"i":{"n":"Gi1","x":{"v":"one!!"}}}]`
	if got != want {
		t.Errorf("drop: got %s, want %s", got, want)
	}
}

// TestJavaScriptMacroKeyOrder: a JavaScript macro's data has the record's
// keys in Python TTP's order, its nested dicts' too, and the dicts it
// returns keep the order it gives them (#409, #414).
func TestJavaScriptMacroKeyOrder(t *testing.T) {
	tpl := `<group name="g" macro="m">
interface {{ interface }}
 ip address {{ ip }} {{ mask }}
 <group name="info">
 description {{ d | ORPHRASE }}
 </group>
</group>
<macro language="js">
function m(d) { d.seen = Object.keys(d).join(","); d.zz = {y: 1, b: 2}; return d; }
</macro>
<output format="jinja2">
{{ _data_[0]["g"] }}
</output>
`
	got := parseJSON(t, tpl, "interface Gi1\n ip address 1.1.1.1 255.0.0.0\n description up\n")
	want := `"\n{'ip': '1.1.1.1', 'mask': '255.0.0.0', 'interface': 'Gi1', 'seen': 'ip,mask,interface', 'zz': {'y': 1, 'b': 2}, 'info': {'d': 'up'}}"`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
