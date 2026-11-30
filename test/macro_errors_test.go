package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Macro errors and malformed macro() calls that Python TTP 0.10.1 raises on
// (#146). record.py can't record a raise, so these are Go tests; each case
// was checked against TTP 0.10.1. The non-raising cases are TTP-recorded
// repros (test/ttpsuite/testdata/gottp-repros/issue146_*).

const macroErrData = "interface e1\ninterface e2\n"

const macroErrGroup = `<group name="g">
interface {{ name }}
</group>`

// parseMacroErr compiles and parses template, returning whether the first
// error came from the compile, and the error.
func parseMacroErr(template string) (compile bool, err error) {
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		return true, err
	}
	_, err = ct.Parse(gottp.Inputs{"Default_Input": macroErrData}, nil, nil)
	return false, err
}

func TestMacroErrors_RuntimeErrorsFailTheParse(t *testing.T) {
	keyErr := "def m(data):\n    return data['route not found']\n"
	keyErrStr := "def m(data):\n    return {}['route not found']\n"
	nameErr := "def m(data):\n    return helper_missing(data)\n"
	indexErr := "def m(data):\n    return [][3]\n"
	tests := []struct {
		name, macro, body, want string
	}{
		// "route not found" used to be taken for a missing macro.
		{"group macro KeyError", keyErr, `<group name="g" macro="m">
interface {{ name }}
</group>`, `group macro m failed: failed to call macro function m: key "route not found" not in dict`},
		{"group macro NameError", nameErr, `<group name="g" macro="m">
interface {{ name }}
</group>`, "NameError: name 'helper_missing' is not defined"},
		{"group functions macro()", keyErr, `<group name="g" functions="macro('m')">
interface {{ name }}
</group>`, "group macro m failed"},
		{"group chain macro()", keyErr, `<vars>c = "macro('m')"</vars>
<group name="g" chain="c">
interface {{ name }}
</group>`, "group macro m failed"},
		{"group macro list, second fails", keyErr + "def ok(data):\n    return data\n", `<group name="g" macro="ok, m">
interface {{ name }}
</group>`, "group macro m failed"},
		// A match macro's KeyError is caught (a repro pins it); others raise.
		{"match macro NameError", nameErr, `<group name="g">
interface {{ name | macro('m') }}
</group>`, "NameError: name 'helper_missing' is not defined"},
		{"match macro IndexError", indexErr, `<group name="g">
interface {{ name | macro('m') }}
</group>`, "index 3 out of range"},
		{"output macro KeyError", keyErrStr, `<output macro="m"/>` + macroErrGroup, `output macro m failed`},
		{"output macro NameError", nameErr, `<output macro="m"/>` + macroErrGroup, "NameError: name 'helper_missing' is not defined"},
		{"output functions macro()", keyErrStr, `<output functions="macro('m')"/>` + macroErrGroup, `output macro m failed`},
		{"input macro KeyError", keyErrStr, `<input name="Default_Input" macro="m"/>` + macroErrGroup, `input macro m failed`},
		{"input functions macro()", keyErrStr, `<input name="Default_Input" functions="macro('m')"/>` + macroErrGroup, `input macro m failed`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compile, err := parseMacroErr("<macro>\n" + tt.macro + "</macro>\n" + tt.body)
			if err == nil || compile || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v (compile %v), want a parse error containing %q", err, compile, tt.want)
			}
		})
	}
}

func TestInputMacroRejectsNonTextResult(t *testing.T) {
	for _, attr := range []string{`macro="m"`, `functions="macro('m')"`} {
		for _, expr := range []string{"(data, True)", "[data]", "42"} {
			t.Run(attr+"/"+expr, func(t *testing.T) {
				template := "<macro>\ndef m(data):\n    return " + expr + "\n</macro>\n"
				template += `<input name="Default_Input" ` + attr + "/>\n" + macroErrGroup
				compile, err := parseMacroErr(template)
				if compile || err == nil || !strings.Contains(err.Error(), "TypeError: input macro m returned") {
					t.Fatalf("got %v (compile %v), want input macro type error", err, compile)
				}
			})
		}
	}
}

// A macro block whose top-level code raises fails TTP's template load;
// a block with a syntax error is skipped (a repro pins it).
func TestMacroErrors_TopLevelRaiseFailsCompile(t *testing.T) {
	compile, err := parseMacroErr("<macro>\nx = {}['a']\ndef m(data):\n    return data\n</macro>\n" + macroErrGroup)
	if err == nil || !compile || !strings.Contains(err.Error(), `key "a" not in dict`) {
		t.Errorf("got error %v (compile %v), want a compile error", err, compile)
	}
}

func TestMacroErrors_MalformedCallsFailCompile(t *testing.T) {
	const missing = "macro() missing 1 required positional argument: 'macro_name'"
	const twoArgs = "macro() takes 2 positional arguments but 3 were given"
	tests := []struct {
		name, body, want string
	}{
		{"output macro empty", `<output macro=""/>` + macroErrGroup, missing},
		{"output macro list", `<output macro="m, m"/>` + macroErrGroup, twoArgs},
		{"output functions macro()", `<output functions="macro()"/>` + macroErrGroup, missing},
		{"output functions two names", `<output functions="macro('m', 'm')"/>` + macroErrGroup, twoArgs},
		{"output functions keyword", `<output functions="macro(name='m')"/>` + macroErrGroup, "macro() got an unexpected keyword argument 'name'"},
		{"input macro empty", `<input name="Default_Input" macro=""/>` + macroErrGroup, missing},
		{"input macro list", `<input name="Default_Input" macro="m, m"/>` + macroErrGroup, twoArgs},
		{"input functions macro()", `<input name="Default_Input" functions="macro()"/>` + macroErrGroup, missing},
		{"input functions keyword", `<input name="Default_Input" functions="macro(name='m')"/>` + macroErrGroup, "macro() got an unexpected keyword argument 'name'"},
		{"match macro()", `<group name="g">
interface {{ name | macro() }}
</group>`, missing},
		{"match macro two names", `<group name="g">
interface {{ name | macro('m', 'm') }}
</group>`, twoArgs},
		{"match macro name twice", `<group name="g">
interface {{ name | macro('m', macro_name='m') }}
</group>`, "macro() got multiple values for argument 'macro_name'"},
		{"match macro keyword", `<group name="g">
interface {{ name | macro(name='m') }}
</group>`, "macro() got an unexpected keyword argument 'name'"},
		{"group functions keyword", `<group name="g" functions="macro(name='m')">
interface {{ name }}
</group>`, "macro() got an unexpected keyword argument 'name'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compile, err := parseMacroErr("<macro>\ndef m(data):\n    return data\n</macro>\n" + tt.body)
			if err == nil || !compile || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v (compile %v), want a compile error containing %q", err, compile, tt.want)
			}
		})
	}
}

// A JavaScript macro name that isn't defined is skipped, and a JavaScript
// macro that throws fails the parse, as for Starlark.
func TestMacroErrors_JavaScript(t *testing.T) {
	body := `<group name="g" macro="nope">
interface {{ name }}
</group>`
	js := "<macro language=\"javascript\">\nfunction boom(data) { throw new Error('route not found'); }\n</macro>\n"
	if _, err := parseMacroErr(js + body); err != nil {
		t.Errorf("missing macro: got error %v, want none", err)
	}
	_, err := parseMacroErr(js + strings.Replace(body, "nope", "boom", 1))
	if err == nil || !strings.Contains(err.Error(), "group macro boom failed") {
		t.Errorf("throwing macro: got error %v, want it to fail the parse", err)
	}
}

// Every evaluation of a name nothing defines raises NameError, as in
// Python, not just a call, index or attribute read: a truth test, ==,
// str(), len() and a plain assignment too. A name only another block
// defines is undefined in this one. Each case was checked against TTP
// 0.10.1. (An unexecuted use doesn't raise; a repro pins it.)
func TestMacroErrors_UndefinedNameRaisesWhenEvaluated(t *testing.T) {
	group := `<group name="g" macro="m">
interface {{ name }}
</group>`
	for name, macro := range map[string]string{
		"assign":      "def m(data):\n    y = missing\n    data['x'] = str(y)\n    return data\n",
		"compare":     "def m(data):\n    data['x'] = (missing == 1)\n    return data\n",
		"truth":       "def m(data):\n    if missing:\n        data['x'] = 1\n    return data\n",
		"str":         "def m(data):\n    data['x'] = str(missing)\n    return data\n",
		"len":         "def m(data):\n    data['x'] = len(missing)\n    return data\n",
		"operand":     "def m(data):\n    data['x'] = 1 + missing\n    return data\n",
		"in loop":     "def m(data):\n    data['x'] = [missing for q in [1]]\n    return data\n",
		"call":        "def m(data):\n    return missing(data)\n",
		"other block": "def m(data):\n    return missing(data)\n</macro>\n<macro>\ndef missing(data):\n    return data\n",
	} {
		t.Run(name, func(t *testing.T) {
			compile, err := parseMacroErr("<macro>\n" + macro + "</macro>\n" + group)
			if err == nil || compile || !strings.Contains(err.Error(), "NameError: name 'missing' is not defined") {
				t.Errorf("got error %v (compile %v), want a parse error with NameError", err, compile)
			}
		})
	}
	// A match variable macro's NameError isn't a KeyError: it raises too.
	compile, err := parseMacroErr("<macro>\ndef m(data):\n    if missing:\n        return 1\n    return data\n</macro>\n<group name=\"g\">\ninterface {{ name | macro('m') }}\n</group>")
	if err == nil || compile || !strings.Contains(err.Error(), "NameError: name 'missing' is not defined") {
		t.Errorf("match macro: got error %v (compile %v), want a parse error with NameError", err, compile)
	}
}

// A name a block's top-level code evaluates but nothing defines raises
// NameError when the block loads, which fails TTP's template load: a plain
// assignment, a default argument (evaluated when the def runs) and a global
// read before it is set.
func TestMacroErrors_TopLevelNameErrorFailsCompile(t *testing.T) {
	for name, macro := range map[string]string{
		"assign":        "x = missing\ndef m(data):\n    return data\n",
		"default arg":   "def m(data, x=missing):\n    return data\n",
		"before assign": "x = missing\nmissing = 1\ndef m(data):\n    return data\n",
	} {
		t.Run(name, func(t *testing.T) {
			compile, err := parseMacroErr("<macro>\n" + macro + "</macro>\n" + macroErrGroup)
			if err == nil || !compile || !strings.Contains(err.Error(), "NameError: name 'missing' is not defined") {
				t.Errorf("got error %v (compile %v), want a compile error with NameError", err, compile)
			}
		})
	}
}

// A macro name bound to a value that isn't a function raises TypeError, as
// TTP calls whatever the name holds; for JavaScript too.
func TestMacroErrors_NameNotAFunctionIsTypeError(t *testing.T) {
	group := `<group name="g" macro="m">
interface {{ name }}
</group>`
	for name, block := range map[string]string{
		"starlark":   "<macro>\nm = 5\n</macro>\n",
		"javascript": "<macro language=\"javascript\">\nvar m = 5;\n</macro>\n",
	} {
		_, err := parseMacroErr(block + group)
		if err == nil || !strings.Contains(err.Error(), "object is not callable") {
			t.Errorf("%s: got error %v, want TypeError", name, err)
		}
	}
}

// An input's extract_commands, functions and macro attributes run in the
// order the tag gives them, as in Python TTP (#146). extract_commands is
// replaced here so its effect shows.
func TestInputFunctionAttrsRunInAttributeOrder(t *testing.T) {
	opts := &gottp.CompileOptions{Functions: &gottp.Functions{Input: map[string]gottp.InputFunc{
		"extract_commands": func(data string, _ []string, _ map[string]interface{}) (string, bool, error) {
			return strings.ReplaceAll(data, "Gi", "X"), true, nil
		},
	}}}
	macros := "<macro>\ndef s(data):\n    return data.replace('X', 'Y')\n</macro>\n"
	for attrs, want := range map[string]string{
		`extract_commands="show run" macro="s"`:                    "Y1",
		`macro="s" extract_commands="show run"`:                    "X1",
		`functions="macro('s')" extract_commands="show run"`:       "X1",
		`extract_commands="show run" functions="macro('s')"`:       "Y1",
		`macro="s" functions="extract_commands('x') | macro('s')"`: "Y1",
	} {
		ct, err := gottp.CompileTemplateWithOptions(macros+`<input name="Default_Input" `+attrs+"/>\n"+macroErrGroup, opts)
		if err != nil {
			t.Fatalf("%s: %v", attrs, err)
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", attrs, err)
		}
		if got := fmt.Sprint(res); !strings.Contains(got, "name:"+want) {
			t.Errorf("%s: got %s, want name %s", attrs, got, want)
		}
	}
}
