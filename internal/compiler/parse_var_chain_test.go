package compiler

import (
	"strings"
	"testing"
)

// A group chain= or functions= naming no group function and no <vars>
// variable may name a variable the parse passes (#227), so the warning says
// so instead of calling it an unknown function.
func TestParseVarChainWarning(t *testing.T) {
	tests := []struct {
		name, template, want string
	}{
		{"chain", "<group name=\"a\" chain=\"ch\">\na {{ x }}\n</group>", `group "a": chain="ch" is no group function and no <vars> variable: it is skipped unless the parse passes a variable "ch"`},
		{"functions", "<group name=\"a\" functions=\"ch\">\na {{ x }}\n</group>", `group "a": functions="ch" is no group function and no <vars> variable`},
		{"in vars", "<vars>\nch = \"contains('x')\"\n</vars>\n<group name=\"a\" chain=\"ch\">\na {{ x }}\n</group>", ""},
		{"known function", "<group name=\"a\" chain=\"void\">\na {{ x }}\n</group>", ""},
		{"call", "<group name=\"a\" chain=\"nosuch('x')\">\na {{ x }}\n</group>", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, tt.template)
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "is no group function and no <vars> variable") {
					got = append(got, w)
				}
			}
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("warnings %q, want none", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tt.want) {
				t.Errorf("warnings %q, want one with %q", got, tt.want)
			}
		})
	}
}

// A match variable's chain() that brings in nothing warns, naming the
// variable, and the match is kept (#843). Python TTP 0.10.1's extract_chain
// logs "chain var not found" for a variable the template doesn't have
// (also inside a chain() a variable brings in) and for one whose value is
// None; it fails to load the template for a value that is not a string or
// a list of strings (UnboundLocalError, or AttributeError for a list item).
func TestMatchChainVariableWarning(t *testing.T) {
	const line = "<group name=\"g\">\n{{ a | chain(\"v\") | upper }} {{ b }}\n</group>"
	vars := func(v string) string { return "<vars>\nv = " + v + "\n</vars>\n" + line }
	tests := []struct {
		name, template string
		want           []string
	}{
		{"not found", line, []string{`group "g", match variable "a": chain("v") names no variable the template is built with, so it is dropped, as in Python TTP`}},
		{"nested not found", vars(`"chain('missing') | lower"`), []string{`group "g", match variable "a": chain('missing'), which chain("v") brings in, names no variable the template is built with, so it is dropped, as in Python TTP`}},
		{"nested list not found", vars(`["lower", "chain('missing')"]`), []string{`chain('missing'), which chain("v") brings in, names no variable`}},
		{"two levels", "<vars>\nv = \"chain('w')\"\nw = \"chain('missing')\"\n</vars>\n" + line, []string{`chain('missing'), which chain("v") and chain('w') bring in, names no variable`}},
		{"none", vars("None"), []string{`group "g", match variable "a": chain("v") names variable "v", whose value is None, so it is dropped, as in Python TTP (which logs that the chain var is not found)`}},
		{"number", vars("5"), []string{`group "g", match variable "a": chain("v") names variable "v", whose value 5 is not a string or a list of strings, so it is dropped; Python TTP fails to load the template`}},
		{"bool", vars("True"), []string{`chain("v") names variable "v", whose value True is not a string or a list of strings`}},
		{"dict", vars(`{"x": 1}`), []string{`chain("v") names variable "v", whose value {'x': 1} is not a string or a list of strings`}},
		{"list item", vars(`["lower", 5]`), []string{`group "g", match variable "a": chain("v") names variable "v", whose item 2 (5) is not a string, so the item is dropped; Python TTP fails to load the template`}},
		{"string", vars(`"lower"`), nil},
		{"empty string", vars(`""`), nil},
		{"list", vars(`["lower", "strip"]`), nil},
		{"empty list", vars("[]"), nil},
		{"nested found", "<vars>\nv = \"chain('w')\"\nw = \"lower\"\n</vars>\n" + line, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, tt.template)
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "chain(") {
					got = append(got, w)
				}
			}
			if len(got) != len(tt.want) {
				t.Fatalf("chain warnings %q, want %d", got, len(tt.want))
			}
			for i, want := range tt.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("warning %q, want it to hold %q", got[i], want)
				}
			}
		})
	}
}
