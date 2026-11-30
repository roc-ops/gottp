package compiler

import (
	"strings"
	"testing"
)

// A set() on a line with text, after a capturing variable, is never set by
// TTP; gottp sets it and warns (#154).
func TestConditionalSetWarning(t *testing.T) {
	tests := []struct {
		name, line string
		warn       bool
	}{
		{"after a variable", `interface upstream {{ cn }} {{ lc | set("_physical_") }}`, true},
		{"line text only", `  shutdown {{ down | set(True) }}`, false},
		{"unconditional", `  {{ admin | set("up") }}`, false},
		{"after ignore", ` state {{ ignore }} {{ s | set("on") }}`, true},
		{"before a variable", `state {{ s | set("on") }} {{ rest }}`, false},
		{"after _start_", `interface {{ _start_ }} {{ s | set("on") }}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, "<group name=\"g\">\nhead {{ h }}\n"+tt.line+"\n</group>")
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "not portable to Python TTP: gottp sets") {
					got = append(got, w)
				}
			}
			if tt.warn != (len(got) == 1) || len(got) > 1 {
				t.Errorf("warnings %q, want warning: %v", got, tt.warn)
			}
		})
	}
}

// A capturing variable after a set() variable on a line with text is left out
// of the line's regex by TTP; gottp captures it and warns (#213).
// TestSetCutWarning: TTP cuts the regex of a line with text at its set()
// variable (#338), so a capturing variable after it gets nothing, and the
// compiler says so.
func TestSetCutWarning(t *testing.T) {
	tests := []struct {
		name, line string
		warn       bool
	}{
		{"variable after set", ` state {{ s | set("on") }} {{ rest }}`, true},
		{"set only", ` state {{ s | set("on") }}`, false},
		{"variable before set", ` state {{ x }} {{ s | set("on") }}`, false},
		{"ignore after set", ` state {{ s | set("on") }} {{ ignore }}`, false},
		{"ignore function after set", ` state {{ s | set("on") }} {{ x | ignore }}`, false},
		{"unconditional", `  {{ admin | set("up") }} {{ b | set("x") }}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, "<group name=\"g\">\nhead {{ h }}\n"+tt.line+"\n</group>")
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "comes after the set() variable") {
					got = append(got, w)
				}
			}
			if tt.warn != (len(got) == 1) || len(got) > 1 {
				t.Errorf("warnings %q, want warning: %v", got, tt.warn)
			}
		})
	}
}
