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
			ct := compileText(t, "<vars>\ns = \"set(True)\"\n</vars>\n<group name=\"g\">\nhead {{ h }}\n"+tt.line+"\n</group>")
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

// Text or a variable after a set() variable on a line with text is left out
// of the line's regex by TTP; gottp keeps matching it and warns once per
// template (#213, #338).
func TestAfterSetWarning(t *testing.T) {
	tests := []struct {
		name, line string
		warn       bool
	}{
		{"variable after set", ` state {{ s | set("on") }} {{ rest }}`, true},
		{"text after set", ` portfast {{ pf | set(True) }} edge`, true},
		{"set only", ` state {{ s | set("on") }}`, false},
		{"two sets", ` state {{ s | set("on") }} {{ t | set(1) }}`, false},
		{"exact after set", ` shutdown{{ s | set(down) }}{{ _exact_ }}`, false},
		{"start after set", ` shutdown {{ d | set(True) }} {{ _start_ }}`, false},
		{"end after set", ` exit {{ d | set(True) }} {{ _end_ }}`, false},
		{"text and start after set", ` portfast {{ pf | set(True) }} edge {{ _start_ }}`, true},
		{"chained set, text after", ` portfast {{ pf | chain("s") }} edge`, true},
		{"chained set only", ` portfast {{ pf | chain("s") }}`, false},
		{"variable before set", ` state {{ x }} {{ s | set("on") }}`, false},
		{"variable before and after set", `{{ id }}  UP {{ d | set("UP") }} {{ row | ROW }}`, true},
		{"ignore after set", ` state {{ s | set("on") }} {{ ignore }}`, true},
		{"ignore function after set", ` state {{ s | set("on") }} {{ x | ignore }}`, true},
		{"unconditional", `  {{ admin | set("up") }} {{ b | set("x") }}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, "<vars>\ns = \"set(True)\"\n</vars>\n<group name=\"g\">\nhead {{ h }}\n"+tt.line+"\n</group>")
			got := afterSetWarnings(ct.Warnings)
			if tt.warn != (len(got) == 1) || len(got) > 1 {
				t.Errorf("warnings %q, want warning: %v", got, tt.warn)
			}
		})
	}
	t.Run("once per template", func(t *testing.T) {
		ct := compileText(t, "<group name=\"g\">\nhead {{ h }}\n a {{ s | set(1) }} x\n b {{ t | set(1) }} {{ y }}\n</group>\n<group name=\"h\">\nc {{ u | set(1) }} z\n</group>")
		got := afterSetWarnings(ct.Warnings)
		if len(got) != 1 || !strings.Contains(got[0], "(and 2 more lines)") {
			t.Errorf("warnings %q, want one that counts 2 more lines", got)
		}
	})
}

func afterSetWarnings(warnings []string) []string {
	var got []string
	for _, w := range warnings {
		if strings.Contains(w, "not portable to Python TTP: gottp matches the text and variables after a set() variable") {
			got = append(got, w)
		}
	}
	return got
}

// A standalone {{ _exact_ }} or {{ _exact_space_ }} is an indicator in gottp
// and a variable in Python TTP (#160): the compiler warns once per template,
// however many lines have one, and not for the function form.
func TestExactVariableWarning(t *testing.T) {
	tests := []struct {
		name, text string
		want       int
		more       string
	}{
		{"function form", "<group name=\"g\">\nmtu {{ x | _exact_ }}\n</group>", 0, ""},
		{"one line", "<group name=\"g\">\nmtu {{ x }} {{ _exact_ }}\n</group>", 1, ""},
		{"after set", "<group name=\"g\">\nhead {{ h }}\n shutdown{{ s | set(down) }}{{ _exact_ }}\n</group>", 1, ""},
		{"several lines and groups", "<group name=\"g\">\nmtu {{ x }} {{ _exact_ }}\n a  {{ y }} {{ _exact_space_ }}\n</group>\n<group name=\"h\">\nv1 {{ z | set(1) }}{{ _exact_ }}\n</group>", 1, "(and 2 more lines)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct := compileText(t, tt.text)
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "standalone {{ _exact_ }}") {
					got = append(got, w)
				}
			}
			if len(got) != tt.want {
				t.Fatalf("got %d warnings, want %d: %q", len(got), tt.want, got)
			}
			if tt.more != "" && !strings.Contains(got[0], tt.more) {
				t.Errorf("warning %q doesn't say %q", got[0], tt.more)
			}
		})
	}
}
