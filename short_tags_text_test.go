package gottp

import (
	"encoding/json"
	"strings"
	"testing"
)

// #262: a short tag name in a group's data line, where its long form
// would make no sense, is text, as before gottp read short names, and a
// warning names its line. Python TTP reads each as a tag, and crashes or
// gives garbage.
func TestShortTagNamesInDataAreText(t *testing.T) {
	for name, c := range map[string]struct {
		template, input, want, warn string
	}{
		// <i> in a group: TTP raises AttributeError.
		"nested_in_line": {
			"<group name=\"g\">\n<i><b>{{ name }}</b></i>\n</group>",
			"<i><b>bob</b></i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		// <i> on its own lines in a group: TTP gives garbage.
		"own_lines_in_group": {
			"<group name=\"g\">\n<i>\n<name>{{ name }}</name>\n</i>\n</group>",
			"<i>\n<name>bob</name>\n</i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		// <g id="{{ id }}">: TTP raises TypeError.
		"svg_g": {
			"<group name=\"shapes\">\n<svg>\n<g id=\"{{ id }}\">\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>\n</group>",
			"<svg>\n<g id=\"a\">\n<rect width=\"5\"/>\n</g>\n</svg>",
			`[{"shapes":{"id":"a","w":"5"}}]`,
			"short tag name <g> at line 3 is read as text"},
		"text_before": {
			"<group name=\"g\">\nname <i>{{ name }}</i>\n</group>",
			"name <i>bob</i>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
		"td": {
			"<group name=\"g\">\n<td><i>{{ name }}</i></td>\n</group>",
			"<td><i>bob</i></td>",
			`[{"g":{"name":"bob"}}]`,
			"short tag name <i> at line 2 is read as text"},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ct.Parse(Inputs{"Default_Input": c.input}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(got)
			if string(data) != c.want {
				t.Errorf("Parse = %s, want %s", data, c.want)
			}
			n := 0
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, "short tag name") {
					n++
					if !strings.Contains(w, c.warn) {
						t.Errorf("warning %q lacks %q", w, c.warn)
					}
				}
			}
			if n != 1 {
				t.Errorf("want one short tag warning, got %q", ct.GetWarnings())
			}
		})
	}
}
