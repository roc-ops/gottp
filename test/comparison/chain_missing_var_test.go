package comparison

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestChainVariableNotFound compares a match variable's chain() naming a
// variable its template doesn't have (#843). Python TTP 0.10.1's
// extract_chain logs "chain var 'v' not found" (also for a variable whose
// value is None), skips that chain and keeps the match. gottp must give the
// same results and warn, naming each variable TTP logs. A child template
// sees only its own <vars>, never its parent's or a sibling's, so a chain()
// there naming a parent's variable is not found in either.
//
// The data goes to every template, child templates included, as
// ttp(data=...) does: python_runner.py's add_input alone gives it only to
// the root template, so a child template parses nothing, and that, not the
// chain(), is the [[]] of #843.
func TestChainVariableNotFound(t *testing.T) {
	requirePythonTTP(t)
	const data = "foo bar\nbaz qux\n"
	const group = "<group name=\"g\">\n{{ a | chain(\"v\") | upper }} {{ b }}\n</group>\n"
	tests := []struct {
		name, template string
	}{
		{"parent_vars_child_template", "<vars>\nv = \"lower\"\n</vars>\n<template>\n" + group + "</template>\n"},
		{"top_template_vars_child_template", "<template>\n<vars>\nv = \"lower\"\n</vars>\n<template>\n" + group + "</template>\n</template>\n"},
		{"parent_and_child_vars", "<vars>\nv = \"lower\"\n</vars>\n<template>\n<vars>\nx = \"lower\"\n</vars>\n" + group + "</template>\n"},
		{"sibling_template_vars", "<template>\n<vars>\nv = \"lower\"\n</vars>\n</template>\n<template>\n" + group + "</template>\n"},
		{"no_vars", group},
		{"typo", "<vars>\nw = \"lower\"\n</vars>\n" + group},
		{"none_value", "<vars>\nv = None\n</vars>\n" + group},
		{"nested_chain", "<vars>\nv = \"chain('missing') | lower\"\n</vars>\n" + group},
		{"nested_chain_list", "<vars>\nv = [\"chain('missing')\", \"lower\"]\n</vars>\n" + group},
		{"two_missing", "<group name=\"g\">\n{{ a | chain(\"v\") | upper }} {{ b | chain(\"w\") }}\n</group>\n"},
		{"call_as_name", "<group name=\"g\">\n{{ chain(\"v\") }} {{ b }}\n</group>\n"},
		// Controls: the variable is found, so neither logs nor warns.
		{"child_template_own_vars", "<template>\n<vars>\nv = \"lower\"\n</vars>\n" + group + "</template>\n"},
		{"found", "<vars>\nv = \"lower\"\n</vars>\n" + group},
	}
	notFound := regexp.MustCompile(`chain var '([^']*)' not found`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, log := runPythonAllTemplates(t, tt.template, data)
			var py any
			if err := json.Unmarshal(out, &py); err != nil {
				t.Fatalf("Python TTP output: %v\n%s\n%s", err, out, log)
			}
			ct, err := gottp.CompileTemplate(tt.template)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !ct.HasChildTemplates() {
				res = []any{res}
			}
			if equal, diff := compareResults(py, res, false); !equal {
				t.Errorf("results differ:\n%s", diff)
			}
			warnings := strings.Join(ct.GetWarnings(), "\n")
			logged := notFound.FindAllStringSubmatch(log, -1)
			for _, m := range logged {
				if !strings.Contains(warnings, `chain("`+m[1]+`")`) && !strings.Contains(warnings, `chain('`+m[1]+`')`) {
					t.Errorf("Python TTP logs chain var %q not found; gottp gives no warning naming it. Warnings:\n%s", m[1], warnings)
				}
			}
			if len(logged) == 0 && strings.Contains(warnings, "chain(") {
				t.Errorf("Python TTP logs no missing chain var; gottp warns:\n%s", warnings)
			}
		})
	}
}

// runPythonAllTemplates runs python_runner.py with the data added to every
// template, and returns its stdout and its log (stderr).
func runPythonAllTemplates(t *testing.T, template, data string) ([]byte, string) {
	t.Helper()
	root, err := getProjectRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pythonBin(), filepath.Join(root, "test", "comparison", "python_runner.py"), "--template", template, "--data", data, "--all-templates")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python_runner.py: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	return stdout.Bytes(), stderr.String()
}
