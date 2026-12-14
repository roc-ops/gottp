package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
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
		_, err := gottp.CompileTemplate(vars + group)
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
		if _, err := gottp.CompileTemplate(vars + group); err != nil {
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
		// Python can't compile foo bar (#904: gottp checks the whole body).
		{"<vars name=\"v\">\na = 1\nfoo bar\n</vars>", "its python body has a SyntaxError: invalid syntax (line 3)"},
		{"<vars name=\"v\">\na = 1\nfoo(bar)\n</vars>", `line "foo(bar)" of its python body is not a name = value line`},
		// Python TTP sets a and b (#904: gottp no longer reads the
		// unpacking as one expression, which loaded nothing).
		{"<vars name=\"v\">\na, b = 1, 2\n</vars>", `line "a, b = 1, 2" of its python body is not a name = value line`},
		{"<vars name=\"v\" load=\"text\">\n</vars>", "ValueError: dictionary update sequence element #0 has length 1; 2 is required"},
		{"<vars load=\"text\">ab</vars>", "ValueError: dictionary update sequence element #0 has length 1; 2 is required"},
		{"<vars load=\"TEXT\">\nk v\n</vars>", "ValueError"},
	} {
		_, err := gottp.CompileTemplate(tt.vars + group)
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
		ct, err := gottp.CompileTemplate(vars + group)
		if err != nil {
			t.Errorf("%s: err = %v, want none", vars, err)
			continue
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "v a\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); got != `[{"g":{"x":"a"}}]` {
			t.Errorf("%s: result %s", vars, got)
		}
	}
	ct, err := gottp.CompileTemplate("<vars>\na = 1\nb = [1,\n</vars>\n<group name=\"g\">\nv {{ x | set(\"a\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "v\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// TTP 0.10.1: a = 1 isn't loaded, so set("a") sets the text.
	if got := mustJSON(t, res); got != `[{"g":{"x":"a"}}]` {
		t.Errorf("unclosed bracket: result %s, want the tag not loaded", got)
	}
}

// A named python <vars> body Python's compile rejects fails the compile
// with TTP's AttributeError; one with Python code gottp's reading doesn't
// run fails unless running it as a macro block gives
// the variables gottp reads (#413). TTP 0.10.1 gives the "loads" results
// and raises for the others.
func TestNamedVarsPythonCodeAndSyntaxErrors(t *testing.T) {
	const group = "\n<group name=\"g\">\nv {{ x }}\n</group>"
	for _, tt := range []struct{ body, want string }{
		{"\nx = )\n", "AttributeError: 'NoneType' object has no attribute 'keys': its python body has a SyntaxError: unmatched ')'"},
		{"\nx = 1\n  y = 2\n", "SyntaxError: unexpected indent (line 3)"},
		{"\n    x = 1\n    y = 2\n", "SyntaxError: unexpected indent (line 2)"},
		{"\nx = 1\nif x:\ny = 2\n", "SyntaxError: expected an indented block"},
		{"\nx = 'a\n", "SyntaxError: unterminated string literal"},
		{"\nx = 1 +\n", "its python body has a SyntaxError: invalid syntax (line 2)"},
		{"\nx = 1 - y\n", `the value of "x" in its python body, 1 - y, is not a Python literal, and running the body as Python code in gottp fails`},
		{"\ndef f():\n    return 1\nx = 1\n", `sets f to`},
	} {
		_, err := gottp.CompileTemplate("<vars name=\"v\">" + tt.body + "</vars>" + group)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: err = %v, want %q", tt.body, err, tt.want)
		}
	}
	for _, tt := range []struct{ body, want string }{
		{"\nx = 1\npass\n", `{"x":1}`},
		{"\nx = 1\nif x:\n    y = 2\n", `{"x":1,"y":2}`},
		{"\nx = 1\nif x:\n    pass\n", `{"x":1}`},
		{"\nx = 1\n\"\"\"doc\"\"\"\n", `{"x":1}`},
		{"\nx = 'a'\nx\n", `{"x":"a"}`},
		{"\nx = 1\ny = x\n", `{"x":1,"y":1}`},
		// gottp runs these statements as Python does (#904).
		{"\nx = 1\nx += 1\n", `{"x":2}`},
		{"\nx = 1\nif not x:\n    y = 2\n", `{"x":1}`},
		{"\nx = 1; y = 2\n", `{"x":1,"y":2}`},
		{"\nx = y = 1\n", `{"x":1,"y":1}`},
		{"\ns = \"\"\"a\nb\"\"\"\n", `{"s":"a\nb"}`},
	} {
		ct, err := gottp.CompileTemplate("<vars name=\"v\">" + tt.body + "</vars>" + group)
		if err != nil {
			t.Errorf("%q: err = %v, want it loaded", tt.body, err)
			continue
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "v a\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := mustJSON(t, res), `[{"g":{"x":"a"},"v":`+tt.want+`}]`; got != want {
			t.Errorf("%q: result %s, want %s", tt.body, got, want)
		}
	}
}
