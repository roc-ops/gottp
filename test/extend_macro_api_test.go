package test

import (
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// An <extend macro=...> naming a Go macro the caller provides fails the
// compile: Python TTP runs a macro added with add_function on the extended
// template's text, but a Go macro takes a dict (#295). A name no macro
// has is a warning, and the template is used as it is, as in TTP.
func TestExtendMacroFromAPI(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("ext.txt", []byte("<group name=\"a\">\na {{ x }}\n</group>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ren := func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
		return data, true, nil
	}
	tpl := `<extend template="ext.txt" macro="ren"/>`
	_, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Functions: &gottp.Functions{Macro: map[string]gottp.MacroFunc{"ren": ren}}})
	if err == nil || !strings.Contains(err.Error(), `"ren" is a Go macro`) {
		t.Errorf("CompileOptions: error = %v", err)
	}
	p := gottp.NewParser()
	if err := p.AddFunction(gottp.MacroFunc(ren), "macro", "ren"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTemplate(tpl); err == nil || !strings.Contains(err.Error(), `"ren" is a Go macro`) {
		t.Errorf("AddFunction: error = %v", err)
	}

	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range ct.GetWarnings() {
		found = found || strings.Contains(w, `<extend macro="ren">: no <macro> of the template that loads defines "ren"`)
	}
	if !found {
		t.Errorf("warnings %q", ct.GetWarnings())
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "a 1\n"}, nil, nil)
	if err != nil || mustJSON(t, res) != `[{"a":{"x":"1"}}]` {
		t.Errorf("result %v, %v", res, err)
	}
}
