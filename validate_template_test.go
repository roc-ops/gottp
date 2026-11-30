package gottp_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// ValidateTemplate compiles the template, so it fails where CompileTemplate
// fails (#245), and ValidateTemplateWithOptions gives the warnings too.
func TestValidateTemplateCompiles(t *testing.T) {
	for _, tpl := range []string{
		"<group name=\"g\"\ns {{ s }}\n</group>",          // malformed XML
		"<group name=\"g\">\ns {{ s | re(\"x) }}\n</group>", // unterminated string
		"<group name=\"g\">\ns {{ s | f(a,,b) }}\n</group>", // empty argument
	} {
		_, cerr := gottp.CompileTemplate(tpl)
		verr := gottp.ValidateTemplate(tpl)
		if cerr == nil || verr == nil || cerr.Error() != verr.Error() {
			t.Errorf("%q: ValidateTemplate = %v, want CompileTemplate's error %v", tpl, verr, cerr)
		}
	}
	for _, tpl := range []string{
		"<g name=\"a\">\ni {{ n }}\n</g>",
		"<grp>\ni {{ n }}\n</grp>",
		"i {{ n }}", // top-level match variables are a template too
	} {
		if err := gottp.ValidateTemplate(tpl); err != nil {
			t.Errorf("%q: %v", tpl, err)
		}
	}

	warnings, err := gottp.ValidateTemplateWithOptions("<group name=\"g\">\ni {{ n | nosuchfunction }}\n</group>", nil)
	if err != nil || !strings.Contains(strings.Join(warnings, "\n"), "nosuchfunction") {
		t.Errorf("warnings = %q, err = %v, want a warning naming nosuchfunction", warnings, err)
	}
	// A function the options provide is no warning.
	warnings, err = gottp.ValidateTemplateWithOptions("<group name=\"g\">\ni {{ n | myfn }}\n</group>", &gottp.CompileOptions{Functions: &gottp.Functions{
		Match: map[string]gottp.MatchFunc{"myfn": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) { return v, nil }},
	}})
	if err != nil || strings.Contains(strings.Join(warnings, "\n"), "myfn") {
		t.Errorf("warnings = %q, err = %v, want none about myfn", warnings, err)
	}
	// Sandbox refuses the template's side effects.
	if _, err := gottp.ValidateTemplateWithOptions("<group name=\"g\">\ni {{ n }}\n</group>\n<output returner=\"terminal\"/>", &gottp.CompileOptions{Sandbox: true}); !errors.Is(err, gottp.ErrSandbox) {
		t.Errorf("sandbox: %v, want ErrSandbox", err)
	}
}

// A Starlark macro block's top-level print prints nothing when a template
// is only checked.
func TestValidateTemplateQuiet(t *testing.T) {
	tpl := "<macro>\nprint(\"loaded\")\ndef f(data):\n    return data\n</macro>\n<group name=\"g\" macro=\"f\">\ni {{ n }}\n</group>"
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	verr := gottp.ValidateTemplate(tpl)
	os.Stdout = stdout
	w.Close()
	b := make([]byte, 64)
	n, _ := r.Read(b)
	if verr != nil || n > 0 {
		t.Errorf("ValidateTemplate = %v, printed %q", verr, b[:n])
	}
}
