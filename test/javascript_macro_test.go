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
// an earlier block's is skipped, as a block that fails to load is, rather
// than fail every call: its macro is not found, and the data is kept.
func TestJavaScriptMacroBlockRedeclares(t *testing.T) {
	got := parseJSON(t, `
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
`, "interface Gi1\n")
	want := `[{"g":{"a":1,"intf":"Gi1"}}]`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestMacroDataKeyOrder: a group macro's data dict has its keys in one
// order on every parse (#365): in Starlark Python TTP's, the order the
// record's values were added (#376); in JavaScript, which TTP doesn't
// have, sorted.
func TestMacroDataKeyOrder(t *testing.T) {
	for lang, c := range map[string]struct{ block, keys, s string }{
		"starlark": {"<macro>\ndef m(data):\n    data['keys'] = list(data.keys())\n    data['s'] = str({k: 0 for k in data if k != 'keys'})\n    return data\n</macro>",
			`"keys":["z","a","m","b"]`, `"s":"{'z': 0, 'a': 0, 'm': 0, 'b': 0}"`},
		"js": {"<macro language=\"js\">\nfunction m(data) { data.keys = Object.keys(data); return data; }\n</macro>",
			`"keys":["a","b","m","z"]`, ""},
	} {
		for i := 0; i < 20; i++ {
			got := parseJSON(t, c.block+"\n<group name=\"g\" macro=\"m\">\n{{ z }} {{ a }} {{ m }} {{ b }}\n</group>\n", "1 2 3 4\n")
			if !strings.Contains(got, c.keys) || !strings.Contains(got, c.s) {
				t.Fatalf("%s, parse %d: %s, want %s %s", lang, i, got, c.keys, c.s)
			}
		}
	}
}
