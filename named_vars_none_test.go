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
