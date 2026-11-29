package parser

import (
	"strings"
	"testing"
)

// Python TTP runs an output's macro and functions attributes in attribute
// order (#142), so the parser records which comes first.
func TestParseOutput_MacroOrder(t *testing.T) {
	tests := []struct {
		output     string
		wantMacro  string
		wantBefore bool
	}{
		{`<output macro="m"/>`, "m", true},
		{`<output macro="m" functions="macro('x')"/>`, "m", true},
		{`<output functions="macro('x')" macro="m"/>`, "m", false},
		{`<output format="json" functions="macro('x')" macro="m"/>`, "m", false},
		{`<output functions="macro('x')"/>`, "", false},
	}
	for _, tt := range tests {
		tmpl, err := ParseTemplate("<template>\n" + tt.output + "\n</template>")
		if err != nil {
			t.Fatalf("%s: %v", tt.output, err)
		}
		if len(tmpl.Outputs) != 1 {
			t.Fatalf("%s: got %d outputs", tt.output, len(tmpl.Outputs))
		}
		o := tmpl.Outputs[0]
		if o.Macro != tt.wantMacro || o.MacroBeforeFunctions != tt.wantBefore {
			t.Errorf("%s: got Macro=%q MacroBeforeFunctions=%v, want %q %v", tt.output, o.Macro, o.MacroBeforeFunctions, tt.wantMacro, tt.wantBefore)
		}
	}
}

// Python TTP runs an input's function attributes (extract_commands,
// functions, macro) in attribute order (#146), so the parser records it.
func TestParseInput_FunctionAttrOrder(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`<input name="a" macro="m" functions="macro('x')"/>`, "macro functions"},
		{`<input name="a" functions="macro('x')" macro="m"/>`, "functions macro"},
		{`<input name="a" extract_commands="show run" load="text" macro="m" functions="x"/>`, "extract_commands macro functions"},
		{`<input name="a" load="text"/>`, ""},
	}
	for _, tt := range tests {
		tmpl, err := ParseTemplate("<template>\n" + tt.input + "\n</template>")
		if err != nil {
			t.Fatalf("%s: %v", tt.input, err)
		}
		if len(tmpl.Inputs) != 1 {
			t.Fatalf("%s: got %d inputs", tt.input, len(tmpl.Inputs))
		}
		if got := strings.Join(tmpl.Inputs[0].FunctionAttrs, " "); got != tt.want {
			t.Errorf("%s: got FunctionAttrs %q, want %q", tt.input, got, tt.want)
		}
	}
}

// Python TTP runs every output function written as an attribute, and the
// functions attribute, in the order of its attributes: the tag's, then the
// new keys of its body (#266).
func TestParseOutput_FuncAttrsOrder(t *testing.T) {
	tests := []struct {
		output string
		want   string
	}{
		{`<output format="csv" traverse="x"/>`, "traverse"},
		{`<output traverse="x" functions="f" macro="m" dict_to_list=""/>`, "traverse functions macro dict_to_list"},
		{`<output is_equal="" deepdiff="a" validate="s" name="o"/>`, "is_equal deepdiff validate"},
		{"<output traverse=\"x\">\ndict_to_list = \"\"\nmacro = \"m\"\n</output>", "traverse dict_to_list macro"},
		{"<output macro=\"m\" traverse=\"x\">\nmacro = \"n\"\n</output>", "macro traverse"},
		{`<output format="json"/>`, ""},
	}
	for _, tt := range tests {
		tmpl, err := ParseTemplate("<template>\n" + tt.output + "\n</template>")
		if err != nil {
			t.Fatalf("%s: %v", tt.output, err)
		}
		if got := strings.Join(tmpl.Outputs[0].FuncAttrs, " "); got != tt.want {
			t.Errorf("%s: FuncAttrs %q, want %q", tt.output, got, tt.want)
		}
	}
}
