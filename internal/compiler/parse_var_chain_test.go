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
