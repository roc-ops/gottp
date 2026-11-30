package gottp_test

import (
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
