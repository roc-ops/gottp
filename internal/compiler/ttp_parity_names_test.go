package compiler

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/parser"
)

func compileErr(t *testing.T, text string) error {
	t.Helper()
	tmpl, err := parser.ParseTemplate(text)
	if err != nil {
		return err
	}
	_, err = NewCompiler().CompileTemplate(tmpl)
	return err
}

// A match variable named like a function of TTP's extract_functions table
// runs it, as in TTP, and the compile warns (#779).
func TestNameFunctionWarning(t *testing.T) {
	tests := []struct {
		variable, want string
	}{
		{"default", `match variable "default": a match variable named default runs default() in Python TTP`},
		{"default | upper", `the variable gets the group default "None"`},
		{`default("z")`, `runs default("z") in Python TTP, which looks the name up in its function table, and in gottp: the variable gets the group default default("z") gives; unlike a written default(), it doesn't change the variable's regex`},
		{`equal("z")`, `runs equal("z") in Python TTP, which looks the name up in its function table, and in gottp: it runs equal("z") before the functions written after it`},
		{`chain("cv")`, `it brings in the functions of the template variable it names, as a written chain("cv") does`},
		{"set", "where gottp keeps matching the whole line"},
		{"re", `the variable's regex is the text "re"`},
		{"contains", "rejects every value"},
		{"joinmatches", "joins the variable's matches"},
		{"equal", "equal() without an argument fails the parse (TypeError) when the line matches"},
		{"sformat", "sformat() without an argument fails the parse"},
		{"exclude_re", "exclude_re() without an argument"},
	}
	for _, tt := range tests {
		t.Run(tt.variable, func(t *testing.T) {
			ct := compileText(t, "<vars>\ncv = \"upper\"\n</vars>\n<group name=\"g\">\nvrf {{ name }} rd {{ "+tt.variable+" }}\n</group>")
			var got []string
			for _, w := range ct.Warnings {
				if strings.Contains(w, "looks the name up in its function table") {
					got = append(got, w)
				}
			}
			if len(got) != 1 || !strings.Contains(got[0], tt.want) {
				t.Errorf("warnings %q, want one with %q", got, tt.want)
			}
		})
	}
	for _, name := range []string{"name", "columns", "Default", "defaults", "ignore", "_line_"} {
		t.Run("no warning "+name, func(t *testing.T) {
			ct := compileText(t, "<group name=\"g\">\nvrf {{ x }} rd {{ "+name+" }}\n</group>")
			for _, w := range ct.Warnings {
				if strings.Contains(w, "function table") {
					t.Errorf("warning %q", w)
				}
			}
		})
	}
}

// chain() without a variable fails TTP's load with IndexError (#779).
func TestChainWithoutVariable(t *testing.T) {
	for _, v := range []string{"chain", "x | chain", "x | chain()", "chain | upper"} {
		t.Run(v, func(t *testing.T) {
			err := compileErr(t, "<vars>\nchain = \"upper\"\n</vars>\n<group name=\"g\">\nvrf {{ name }} rd {{ "+v+" }}\n</group>")
			if err == nil || !strings.Contains(err.Error(), "IndexError: list index out of range") {
				t.Errorf("error %v, want IndexError", err)
			}
		})
	}
	if err := compileErr(t, "<vars>\nc = \"upper\"\n</vars>\n<group name=\"g\">\nvrf {{ name }} rd {{ x | chain(\"c\") }}\n</group>"); err != nil {
		t.Errorf("chain(\"c\"): %v", err)
	}
}

// A line capturing a variable twice fails the compile, as Python's re
// fails TTP's parse (#781).
func TestRepeatedVariable(t *testing.T) {
	tests := []struct {
		line, want string // want "" for no error
	}{
		{"route {{ p }} via {{ hop }} or {{ hop }}", `group "g", line "route {{ p }} via {{ hop }} or {{ hop }}": variable "hop" captured twice on one line: Python TTP fails the parse with re.error: redefinition of group name 'hop'`},
		{"route {{ p }} via {{ hop | _start_ }} or {{ hop }}", "redefinition of group name 'hop'"},
		{"route {{ _line_ }} or {{ _line_ }}", "redefinition of group name '_line_'"},
		{"{{ x }} {{ x }}", "redefinition of group name 'x'"},
		{"route {{ a-b }} via {{ a_b }}", `variables "a-b" and "a_b" (both "a_b" in Python TTP's regex)`},
		{"route {{ 1a }} via {{ _1a }}", "redefinition of group name '_1a'"},
		{"route {{ default }} or {{ default }}", "redefinition of group name 'default'"},
		{"route {{ p }} via {{ ignore }} or {{ ignore }}", ""},
		{`route {{ p }} via {{ ignore("IP") }} or {{ ignore }}`, ""},
		{"route {{ _start_ }} {{ hop }} {{ hop }}", ""},
		{"route {{ p }} {{ _end_ }} {{ hop }} {{ hop }}", ""},
		{`route {{ p }} via {{ hop }} or {{ hop | set("a") }}`, ""},
		{`route {{ p }} via {{ hop | set("a") }} or {{ hop }}`, ""},
		{`{{ x | set("a") }} {{ x }}`, ""},
		{`{{ a }} {{ a }} {{ b | set("x") }}`, ""},
		{"route {{ p }} via {{ hop }} {{ _exact_ }} {{ _exact_ }}", ""},
		{"route {{ p }} via {{ hop }}", ""},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			err := compileErr(t, "<group name=\"g\">\nr {{ name }}\n"+tt.line+"\n</group>")
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("error %v, want none", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
	// at the top level too
	err := compileErr(t, "route {{ p }} via {{ hop }} or {{ hop }}")
	if err == nil || !strings.Contains(err.Error(), "redefinition of group name 'hop'") {
		t.Errorf("top level: error %v", err)
	}
}

func TestTTPGroupName(t *testing.T) {
	for in, want := range map[string]string{"a-b": "a_b", "a--b.c": "a_b_c", "1a": "_1a", "ä-x": "ä_x", "x": "x", "_line_": "_line_"} {
		if got := ttpGroupName(in); got != want {
			t.Errorf("ttpGroupName(%q) = %q, want %q", in, got, want)
		}
	}
}
