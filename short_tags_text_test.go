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

// Short tag names that TTP reads as tags and gottp now reads the same way,
// or reads as text with one warning where TTP's reading drops data (#262,
// the third review of #269).
func TestShortTagReviewCases(t *testing.T) {
	for name, c := range map[string]struct {
		template, input, want, warn string
	}{
		// B1: {{ in a TTP attribute is TTP's dynamic path. TTP 0.10.1:
		// [[{"ifs": {"Gi1": {"desc": "up"}, "Gi2": {"desc": "down"}}}]].
		"dynamic_path": {
			"<g name=\"ifs.{{ ifname }}\">\ninterface {{ ifname }}\n description {{ desc }}\n</g>",
			"interface Gi1\n description up\ninterface Gi2\n description down",
			`[{"ifs":{"Gi1":{"desc":"up"},"Gi2":{"desc":"down"}}}]`, ""},
		"nested_dynamic_path": {
			"<group name=\"ifs\">\ninterface {{ ifname }}\n<g name=\"ips.{{ ip }}\">\n ip address {{ ip }} {{ mask }}\n</g>\n</group>",
			"interface Gi1\n ip address 1.1.1.1 255.0.0.0\n ip address 2.2.2.2 255.0.0.0\ninterface Gi2\n ip address 3.3.3.3 255.0.0.0",
			`[{"ifs":[{"ifname":"Gi1","ips":{"1.1.1.1":{"mask":"255.0.0.0"},"2.2.2.2":{"mask":"255.0.0.0"}}},{"ifname":"Gi2","ips":{"3.3.3.3":{"mask":"255.0.0.0"}}}]}]`, ""},
		// B2: a <g> in markup is text, as on main. TTP raises TypeError.
		"g_in_markup": {
			"<group name=\"shapes\">\n<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>\n</group>",
			"<svg id=\"s1\">\n<g>\n<rect width=\"5\"/>\n<rect width=\"6\"/>\n</g>\n</svg>\n<svg id=\"s2\">\n<g>\n<rect width=\"7\"/>\n</g>\n</svg>",
			`[{"shapes":[{"id":"s1","w":"5"},{"id":"s2","w":"7"}]}]`,
			"short tag name <g> at line 3 is read as text, not as a tag, because it is inside markup (<svg> at line 2)"},
		"g_in_markup_headless": {
			"<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>",
			"<svg id=\"s1\">\n<g>\n<rect width=\"5\"/>\n<rect width=\"6\"/>\n</g>\n</svg>\n<svg id=\"s2\">\n<g>\n<rect width=\"7\"/>\n</g>\n</svg>",
			`[[{"id":"s1","w":"5"},{"id":"s2","w":"7"}]]`,
			"short tag name <g> at line 2 is read as text, not as a tag, because it is inside markup (<svg> at line 1)"},
		// A <g> between plain lines is TTP's child group:
		// [[{"g": [{"x": "1"}, {"y": "2"}, {"y": "3"}]}]].
		"g_between_text": {
			"<group name=\"g\">\nA {{ x }}\n<g>\nB {{ y }}\n</g>\n</group>",
			"A 1\nB 2\nB 3",
			`[{"g":[{"x":"1"},{"y":"2"},{"y":"3"}]}]`, ""},
		// Nested <g> groups: [[{"g": {"x": "1", "h": [{"y": "2", "k":
		// {"z": "3"}}, {"y": "4"}]}}]].
		"nested_g": {
			"<group name=\"g\">\nA {{ x }}\n<g name=\"h\">\nB {{ y }}\n<g name=\"k\">\nC {{ z }}\n</g>\n</g>\n</group>",
			"A 1\nB 2\nC 3\nB 4",
			`[{"g":{"h":[{"k":{"z":"3"},"y":"2"},{"y":"4"}],"x":"1"}}]`, ""},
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
			var short []string
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, "short tag name") {
					short = append(short, w)
				}
			}
			switch {
			case c.warn == "" && len(short) != 0:
				t.Errorf("unexpected warnings %q", short)
			case c.warn != "" && (len(short) != 1 || !strings.Contains(short[0], c.warn)):
				t.Errorf("want one warning with %q, got %q", c.warn, short)
			}
		})
	}
}

// F1: a short name in an <input> body is the input's text, as on main,
// with a warning; TTP reads <i> as a tag and drops "Name joe".
func TestShortTagInInputBodyIsData(t *testing.T) {
	p := NewParser()
	if err := p.AddTemplate("<input name=\"i1\" load=\"text\">\nName ann\n<i>\nName joe\n</i>\n</input>\n<group name=\"g\" input=\"i1\">\nName {{ name }}\n</group>"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(p.Result())
	if want := `[[{"g":[{"name":"ann"},{"name":"joe"}]}]]`; string(data) != want {
		t.Errorf("Result = %s, want %s", data, want)
	}
	ct, err := CompileTemplate("<input name=\"i1\" load=\"text\">\nName ann\n<i>\nName joe\n</i>\n</input>")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "short tag name <i> at line 3 is read as text, not as a tag, because it is in the body of <input>") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("warnings = %q", ct.GetWarnings())
	}
}

// F2: an <output> python body value that isn't a Python literal is kept
// as text with a warning naming the line; one with quotes or ';' that
// don't make a literal is skipped with a warning.
func TestOutputBodyNotLiteralWarns(t *testing.T) {
	for name, c := range map[string]struct {
		line, want, warn string
	}{
		"bare_text": {"missing = not valid python", "not valid python",
			`<output> body line "missing = not valid python" has a value that is not a Python literal; gottp reads it as the text "not valid python"`},
		"semicolon": {`missing = "-"; sep = ";"`, "",
			`<output> body line "missing = \"-\"; sep = \";\"" has a value that is not a Python literal; gottp can't read it, so it skips the line`},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate("<group name=\"g\">\nName {{ name }}\n</group>\n<output>\nformat = \"csv\"\n" + c.line + "\n</output>")
			if err != nil {
				t.Fatal(err)
			}
			outs := ct.compiled.Outputs
			if len(outs) != 1 {
				t.Fatalf("outputs = %+v", outs)
			}
			got, _ := outs[0].Settings["missing"].(string)
			if got != c.want || outs[0].Format != "csv" {
				t.Errorf("missing = %q, format = %q; want %q, csv", got, outs[0].Format, c.want)
			}
			n := 0
			for _, w := range ct.GetWarnings() {
				if strings.Contains(w, c.warn) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("want one warning with %q, got %q", c.warn, ct.GetWarnings())
			}
		})
	}
}
