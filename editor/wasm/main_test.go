package main

// Run with:
//   GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" .

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// The lookups and vars panes keep JSON integers as ints, so
// <output format="json"/> writes 5 and 7, as TTP does, not 5.0 and 7.0.
func TestPaneJSONKeepsInts(t *testing.T) {
	lookups, err := parseLookupsJSON(`{"lk": {"a": {"n": 5, "f": 2.0}}}`)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := parseVarsJSON(`{"vi": 7, "vf": 3.0}`)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := gottp.CompileTemplate("<group name=\"r\">\nkey {{ k | lookup(\"lk\", add_field=\"lv\") }}\n{{ vi | set(vi) }}\n{{ vf | set(vf) }}\n</group>\n<output format=\"json\"/>\n")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "key a\n"}, vars, &gottp.ParseOptions{Lookups: lookups})
	if err != nil {
		t.Fatal(err)
	}
	s := fmt.Sprint(res)
	for _, want := range []string{`"n": 5`, `"f": 2.0`, `"vi": 7`, `"vf": 3.0`} {
		if !strings.Contains(s, want) {
			t.Errorf("JSON output lacks %s: %s", want, s)
		}
	}
}

func TestPaneJSONErrors(t *testing.T) {
	if _, err := parseLookupsJSON(`{"lk": 5}`); err == nil {
		t.Error("a lookup that isn't an object should be an error")
	}
	if _, err := parseVarsJSON(`[1]`); err == nil {
		t.Error("vars that aren't an object should be an error")
	}
	if v, err := parseVarsJSON(`null`); err != nil || v != nil {
		t.Errorf("null vars: got %v, %v", v, err)
	}
}
