package gottp

import (
	"strings"
	"testing"
)

// A named <vars> tag whose body Python TTP's load_struct loads as None
// fails the compile with TTP's AttributeError: parse_vars reads the keys
// of what a named tag loaded (#403). A body that loads {} saves nothing.
func TestNamedVarsLoadingNoneFailsCompile(t *testing.T) {
	const group = "\n<group name=\"g\">\nv {{ x }}\n</group>"
	for _, vars := range []string{
		`<vars name="v"></vars>`,
		`<vars name="v"/>`,
		`<vars name="v.{{ x }}"></vars>`,
		`<vars name="v" load="ini"></vars>`,
		`<vars name="v" load="csv"></vars>`,
		"<vars name=\"v\" load=\"json\">\n</vars>",
		`<vars name="v" load="json">{bad</vars>`,
		`<vars name="v" load="json">null</vars>`,
		"<vars name=\"v\" load=\"yaml\">\n</vars>",
		"<vars name=\"v\" load=\"yaml\">\n# c\n</vars>",
		"<vars name=\"v\" load=\"YAML\">\n---\n</vars>",
		"<vars name=\"v\">\n# only a comment\n\n# and another\n</vars>",
	} {
		_, err := CompileTemplate(vars + group)
		if err == nil || !strings.Contains(err.Error(), "AttributeError: 'NoneType' object has no attribute 'keys'") {
			t.Errorf("%s: err = %v, want AttributeError", vars, err)
		}
	}
	for _, vars := range []string{
		"<vars name=\"v\">\n</vars>",
		"<vars name=\"v\" load=\"python\">\n  \n</vars>",
		"<vars name=\"v\" load=\"ini\">\n</vars>",
		"<vars name=\"v\" load=\"csv\">\n</vars>",
		`<vars name="v" load="json">{}</vars>`,
		"<vars name=\"v\" load=\"yaml\">\na: [\n</vars>", // TTP's yaml loader gives {} on an error
		"<vars load=\"yaml\">\n# c\n</vars>",             // not named
		`<vars></vars>`,
	} {
		if _, err := CompileTemplate(vars + group); err != nil {
			t.Errorf("%s: err = %v, want none", vars, err)
		}
	}
}

// A named python <vars> body gottp can't read in full fails the compile
// (#413): Python TTP execs it, and a syntax error loads None, whose keys
// parse_vars then reads (AttributeError), while other code sets variables
// gottp would skip. A load="text" tag with a body raises ValueError in
// TTP's parse_vars (self.vars.update of a str), named or not.
func TestNamedVarsUnreadablePythonAndTextFailCompile(t *testing.T) {
	const group = "\n<group name=\"g\">\nv {{ x }}\n</group>"
	for _, tt := range []struct{ vars, want string }{
		{"<vars name=\"v\" load=\"python\">\nx = (\n</vars>", "AttributeError: 'NoneType' object has no attribute 'keys'"},
		{"<vars name=\"v\">\na = 1\nb = [1,\n</vars>", "AttributeError: 'NoneType' object has no attribute 'keys'"},
		{"<vars name=\"v\">\na = 1\nfoo bar\n</vars>", `line "foo bar" of its python body is not a name = value line`},
		{"<vars name=\"v\">\na, b = 1, 2\n</vars>", "its python body doesn't load"},
		{"<vars name=\"v\" load=\"text\">\n</vars>", "ValueError: dictionary update sequence element #0 has length 1; 2 is required"},
		{"<vars load=\"text\">ab</vars>", "ValueError: dictionary update sequence element #0 has length 1; 2 is required"},
		{"<vars load=\"TEXT\">\nk v\n</vars>", "ValueError"},
	} {
		_, err := CompileTemplate(tt.vars + group)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.vars, err, tt.want)
		}
	}
	// Not named: TTP logs the SyntaxError and loads nothing from the tag,
	// and so does gottp, with a warning. An empty text tag loads nothing.
	for _, vars := range []string{
		"<vars load=\"python\">\nx = (\n</vars>",
		"<vars>\na = 1\nb = [1,\n</vars>",
		"<vars load=\"text\"></vars>",
	} {
		ct, err := CompileTemplate(vars + group)
		if err != nil {
			t.Errorf("%s: err = %v, want none", vars, err)
			continue
		}
		res, err := ct.Parse(Inputs{"Default_Input": "v a\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); got != `[{"g":{"x":"a"}}]` {
			t.Errorf("%s: result %s", vars, got)
		}
	}
	ct, err := CompileTemplate("<vars>\na = 1\nb = [1,\n</vars>\n<group name=\"g\">\nv {{ x | set(\"a\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(Inputs{"Default_Input": "v\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// TTP 0.10.1: a = 1 isn't loaded, so set("a") sets the text.
	if got := mustJSON(t, res); got != `[{"g":{"x":"a"}}]` {
		t.Errorf("unclosed bracket: result %s, want the tag not loaded", got)
	}
}
