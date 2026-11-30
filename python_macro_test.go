package gottp_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// gottp has no Python macro engine (#104): a <macro language="python">
// template compiles with a warning, also with Sandbox, and a parse that
// calls one of its macros fails, saying how to run the macro as Starlark.
func TestPythonMacroLanguage(t *testing.T) {
	for _, lang := range []string{"python", "py"} {
		tpl := "<macro language=\"" + lang + "\">\ndef up(data):\n    return data.upper()\n</macro>\n<group name=\"g\">\ni {{ n | macro('up') }}\n</group>"
		for _, sandbox := range []bool{false, true} {
			ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Sandbox: sandbox})
			if err != nil {
				t.Fatalf("%s sandbox=%v: %v", lang, sandbox, err)
			}
			warned := false
			for _, w := range ct.GetWarnings() {
				warned = warned || strings.Contains(w, "doesn't run Python macros")
			}
			if !warned {
				t.Errorf("%s sandbox=%v: warnings %q", lang, sandbox, ct.GetWarnings())
			}
			_, err = ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "leave the language attribute off") {
				t.Errorf("%s sandbox=%v: parse error %v", lang, sandbox, err)
			}
		}
	}
	// Without the language attribute the macro runs as Starlark.
	ct, err := gottp.CompileTemplate("<macro>\ndef up(data):\n    return data.upper()\n</macro>\n<group name=\"g\">\ni {{ n | macro('up') }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := got.([]interface{})[0].(map[string]interface{})["g"].(map[string]interface{}); m["n"] != "A" {
		t.Errorf("starlark: %v", got)
	}
}

// pythonBlock defines up, a match macro, and drop, a group macro, in a
// <macro language="python"> block, which gottp doesn't run (#104).
const pythonBlock = `<macro language="python">
def up(data):
    return data.upper()

def drop(data):
    return False
</macro>
`

// otherBlocks are blocks gottp runs, each defining ou (a match macro that
// upper-cases its value).
var otherBlocks = map[string]string{
	"plain":      "<macro>\ndef ou(data):\n    return data.upper()\n</macro>\n",
	"starlark":   "<macro language=\"starlark\">\ndef ou(data):\n    return data.upper()\n</macro>\n",
	"javascript": "<macro language=\"javascript\">\nfunction ou(data) {\n    return data.toUpperCase();\n}\n</macro>\n",
}

// A call of a Python block's macro fails the parse with ErrPythonMacro
// whichever block comes first and whatever language the other block is;
// so does a call of a macro no block defines while the template has a
// Python block. The other block's macros run.
func TestPythonMacroCallFailsWhateverTheBlockOrder(t *testing.T) {
	for lang, other := range otherBlocks {
		for _, order := range []string{"before", "after"} {
			blocks := other + pythonBlock
			if order == "after" {
				blocks = pythonBlock + other
			}
			parse := func(body string) (interface{}, error) {
				ct, err := gottp.CompileTemplate(blocks + body)
				if err != nil {
					t.Fatalf("%s %s: %v", lang, order, err)
				}
				return ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil)
			}
			for what, body := range map[string]string{
				"match macro":     "<group name=\"g\">\ni {{ n | macro('up') }}\n</group>",
				"group macro":     "<group name=\"g\" macro=\"drop\">\ni {{ n }}\n</group>",
				"group functions": "<group name=\"g\" functions=\"macro('drop')\">\ni {{ n }}\n</group>",
				"input macro":     "<input name=\"x\" macro=\"up\"/>\n<group name=\"g\">\ni {{ n }}\n</group>",
				"output macro":    "<group name=\"g\">\ni {{ n }}\n</group>\n<output macro=\"up\"/>",
				"undefined match": "<group name=\"g\">\ni {{ n | macro('nope') }}\n</group>",
				"undefined group": "<group name=\"g\" macro=\"nope\">\ni {{ n }}\n</group>",
			} {
				got, err := parse(body)
				if !errors.Is(err, gottp.ErrPythonMacro) {
					t.Errorf("%s block %s the python block, %s: got %v, %v; want ErrPythonMacro", lang, order, what, got, err)
				}
			}
			got, err := parse("<group name=\"g\">\ni {{ n | macro('ou') }}\n</group>")
			if err != nil {
				t.Errorf("%s %s, the other block's macro: %v", lang, order, err)
				continue
			}
			if m, _ := got.([]interface{})[0].(map[string]interface{})["g"].(map[string]interface{}); m["n"] != "A" {
				t.Errorf("%s %s, the other block's macro: %v", lang, order, got)
			}
		}
	}
}

// A child template's Python block fails its macro's call too, and its
// warning is the template's.
func TestPythonMacroInChildTemplate(t *testing.T) {
	tpl := "<template>\n<template name=\"c\">\n" + pythonBlock + "<group name=\"g\">\ni {{ n | macro('up') }}\n</group>\n</template>\n</template>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if n := countPythonWarnings(ct.GetWarnings()); n != 1 {
		t.Errorf("%d Python macro warnings in %q, want 1", n, ct.GetWarnings())
	}
	if got, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil); !errors.Is(err, gottp.ErrPythonMacro) {
		t.Errorf("got %v, %v; want ErrPythonMacro", got, err)
	}
}

// Several Python blocks, in the template and its children, give one
// warning.
func TestPythonMacroWarningOnce(t *testing.T) {
	for name, tpl := range map[string]string{
		"two blocks":  pythonBlock + strings.Replace(pythonBlock, "python", "py", 1) + "<group name=\"g\">\ni {{ n }}\n</group>",
		"child twice": "<template>\n" + pythonBlock + "<template name=\"a\">\n" + pythonBlock + "<group name=\"g\">\ni {{ n }}\n</group>\n</template>\n<template name=\"b\">\n" + pythonBlock + "<group name=\"h\">\ni {{ n }}\n</group>\n</template>\n</template>",
	} {
		ct, err := gottp.CompileTemplate(tpl)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := countPythonWarnings(ct.GetWarnings()); n != 1 {
			t.Errorf("%s: %d Python macro warnings in %q, want 1", name, n, ct.GetWarnings())
		}
	}
}

// A Go macro of a Python block's macro's name runs instead of it.
func TestPythonMacroGoMacroOfTheName(t *testing.T) {
	ct, err := gottp.CompileTemplateWithOptions(pythonBlock+"<group name=\"g\" macro=\"drop\">\ni {{ n }}\n</group>", &gottp.CompileOptions{Functions: &gottp.Functions{Macro: map[string]gottp.MacroFunc{
		"drop": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			data["go"] = true
			return data, true, nil
		},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ct.Parse(gottp.Inputs{"x": "i a"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := got.([]interface{})[0].(map[string]interface{})["g"].(map[string]interface{}); m["go"] != true {
		t.Errorf("got %v", got)
	}
}

func countPythonWarnings(warnings []string) int {
	n := 0
	for _, w := range warnings {
		if strings.Contains(w, "doesn't run Python macros") {
			n++
		}
	}
	return n
}
