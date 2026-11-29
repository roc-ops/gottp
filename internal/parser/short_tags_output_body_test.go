package parser

import (
	"reflect"
	"strings"
	"testing"
)

// TTP's short tag names (#262) are tags when they are well formed.
func TestShortTagNames(t *testing.T) {
	tmpl, err := ParseTemplate(`<v name="vv">
x = "1"
</v>
<i name="in1" load="text">
i z
</i>
<g name="a">
i {{ n }}
<grp name="b">
x {{ m }}
</grp>
</g>
<out format="json"/>
<o>
format = "csv"
</o>
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.VarsWithName) != 1 || tmpl.Vars["x"] != "1" {
		t.Errorf("vars = %v, %v", tmpl.Vars, tmpl.VarsWithName)
	}
	if len(tmpl.Inputs) != 1 || tmpl.Inputs[0].Name != "in1" {
		t.Errorf("inputs = %+v", tmpl.Inputs)
	}
	if len(tmpl.Groups) != 1 || tmpl.Groups[0].Name != "a" || len(tmpl.Groups[0].Groups) != 1 || tmpl.Groups[0].Groups[0].Name != "b" {
		t.Fatalf("groups = %+v", tmpl.Groups)
	}
	if len(tmpl.Outputs) != 2 || tmpl.Outputs[0].Format != "json" || tmpl.Outputs[1].Format != "csv" {
		t.Errorf("outputs = %+v", tmpl.Outputs)
	}
}

// A short name in a group's data line is text, as before #262 (Python
// TTP reads it as a tag, and fails or gives garbage), with a warning
// naming its line.
func TestShortTagNameInDataStaysText(t *testing.T) {
	tmpl, err := ParseTemplate(`<group name="a">
interface {{ n }} <g>
x <i> {{ m }} </o>
v <in>{{ k }}<out
</group>
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 {
		t.Fatalf("groups = %+v", tmpl.Groups)
	}
	p := tmpl.Groups[0].Pattern
	for _, want := range []string{"interface {{ n }} <g>", "x <i> {{ m }} </o>", "v <in>{{ k }}<out"} {
		if !strings.Contains(p, want) {
			t.Errorf("pattern %q lacks %q", p, want)
		}
	}
	if len(tmpl.Groups[0].Groups) != 0 || len(tmpl.Inputs) != 0 || len(tmpl.Outputs) != 0 {
		t.Errorf("short names in data became tags: %+v", tmpl)
	}
	wantWarnings(t, tmpl.Warnings,
		`short tag name <g> at line 2 is read as text, not as a tag, because its line has text besides tags`,
		`short tag name <i> at line 3 is read as text`,
		`short tag name <in> at line 4 is read as text`)
	if len(tmpl.Warnings) != 3 {
		t.Errorf("warnings = %q", tmpl.Warnings)
	}
}

// wantWarnings checks that each of wants is in one of warnings.
func wantWarnings(t *testing.T, warnings []string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		found := false
		for _, w := range warnings {
			if strings.Contains(w, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no warning has %q: %q", want, warnings)
		}
	}
}

// The short tags left once those in data are text pair with each other
// and with the long tags as XML nests them. If one doesn't nest, all are
// text, as before #262 (Python TTP fails: "mismatched tag").
func TestShortTagNamesThatDontNestAreText(t *testing.T) {
	// An unclosed <g>: the <out .../> is text too.
	tmpl, err := ParseTemplate("<g name=\"a\">\nx {{ n }}\n<group name=\"b\">\ny {{ m }}\n</group>\n<out format=\"json\"/>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 || tmpl.Groups[0].Name != "b" || len(tmpl.Outputs) != 0 {
		t.Errorf("groups %+v, outputs %+v", tmpl.Groups, tmpl.Outputs)
	}
	wantWarnings(t, tmpl.Warnings,
		"<g> at line 1 is never closed",
		"short tag name <g> at line 1 is read as text, not as a tag, because the short tags don't nest",
		"short tag name <out> at line 6 is read as text")

	// A stray </g>.
	tmpl, err = ParseTemplate("<group name=\"a\">\nx {{ n }}\n</g>\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 {
		t.Errorf("groups = %+v", tmpl.Groups)
	}
	wantWarnings(t, tmpl.Warnings, "</g> at line 3 closes <group> from line 1", "short tag name <g> at line 3 is read as text")
}

// Which short names are text, and the one warning each gets.
func TestShortTagTextRules(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		// <i>, <in>, <o>, <out> and <v> in a group; the closing tag is
		// named in its start tag's warning.
		{"<group name=\"g\">\n<i>\n<name>{{ name }}</name>\n</i>\n</group>",
			[]string{`<i> at line 2 is read as text, not as a tag, because it is inside a group, where Python TTP reads it as a child group (so is its </i> at line 4)`,
				`group "g": tag <name> is read as text, not as a tag: "<name>{{ name }}</name>"`}},
		{"<g name=\"g\">\n<out/>\nx {{ n }}\n</g>",
			[]string{`<out> at line 2 is read as text, not as a tag, because it is inside a group`}},
		// {{ in the attributes.
		{"<group name=\"s\">\n<g id=\"{{ id }}\">\nx {{ w }}\n</g>\n</group>",
			[]string{`<g> at line 2 is read as text, not as a tag, because its attribute id, which TTP doesn't read on <group>, holds {{ (so is its </g> at line 4)`}},
		{"<group name=\"s\">\n<i class=\"{{ c }}\">\nx {{ w }}\n</i>\n</group>",
			[]string{`<i> at line 2 is read as text, not as a tag, because its attribute class, which TTP doesn't read on <input>, holds {{`}},
		// {{ in a TTP attribute: a dynamic path, a tag (no warning).
		{"<g name=\"ifs.{{ ifname }}\">\ninterface {{ ifname }}\n</g>", nil},
		{"<group name=\"ifs\">\ninterface {{ ifname }}\n<g NAME=\"ips.{{ ip }}\" contains=\"ip\">\n ip {{ ip }}\n</g>\n</group>", nil},
		// A short group tag in markup (B2): its parent's lines, or the
		// top-level lines, have an unknown start tag.
		{"<group name=\"shapes\">\n<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>\n</group>",
			[]string{`<g> at line 3 is read as text, not as a tag, because it is inside markup (<svg> at line 2) (so is its </g> at line 5)`,
				`group "shapes": tag <svg> is read as text, not as a tag: "<svg id=\"{{ id }}\">" (and 1 more line)`}},
		{"<svg id=\"{{ id }}\">\n<g>\n<rect width=\"{{ w }}\"/>\n</g>\n</svg>",
			[]string{`<g> at line 2 is read as text, not as a tag, because it is inside markup (<svg> at line 1) (so is its </g> at line 4)`}},
		{"<group name=\"t\">\n<g>\nx {{ x }}\n</g>\n<td>{{ y }}</td>\n</group>",
			[]string{`<g> at line 2 is read as text, not as a tag, because the template text around it is markup (<td> at line 5) (so is its </g> at line 4)`,
				`group "t": tag <td> is read as text`}},
		// Nested markup groups are text, inner ones too (one warning per
		// tag).
		{"<svg>\n<g>\n<g>\n<rect/>\n</g>\n</g>\n</svg>",
			[]string{`<g> at line 2 is read as text`, `<g> at line 3 is read as text`}},
		// Plain text around <g>, and nested <g>: TTP's groups.
		{"<group name=\"g\">\nA {{ x }}\n<g>\nB {{ y }}\n</g>\n</group>", nil},
		{"<group name=\"g\">\nA {{ x }}\n<g name=\"h\">\nB {{ y }}\n<g name=\"k\">\n<rect {{ z }}/>\n</g>\n</g>\n</group>", nil},
		// Short names in an <input>, <vars> or <lookup> body are data (F1).
		{"<input name=\"i1\" load=\"text\">\nName ann\n<i>\nName joe\n</i>\n</input>",
			[]string{`<i> at line 3 is read as text, not as a tag, because it is in the body of <input>, which is data`}},
		{"<vars>\na = \"<v>\"\n</vars>\n<lookup name=\"l\" load=\"csv\">\nk,v\n<g>,1\n</lookup>",
			[]string{`<v> at line 2 is read as text, not as a tag, because it is in the body of <vars>`, `<g> at line 6 is read as text, not as a tag, because it is in the body of <lookup>`}},
		// Text on the line.
		{"<group name=\"g\">\n<td><i>{{ name }}</i></td>\n</group>",
			[]string{`<i> at line 2 is read as text, not as a tag, because its line has text besides tags`,
				`group "g": tag <td> is read as text`}},
		{"x <g name=\"a\">\ny {{ n }}\n</g>",
			[]string{`<g> at line 1 is read as text, not as a tag, because its line has text besides tags (so is its </g> at line 3)`}},
		// <macro> and <doc> bodies are text.
		{"<doc>\nsee <i>x</i>\n</doc>\n<macro>\ndef m(data):\n    data[\"h\"] = \"<i>\" + data[\"i\"] + \"</i>\"\n    return data\n</macro>\n<o/>", nil},
		// A quoted '>' doesn't end the tag (no warning).
		{"<g name=\"b\" x=\"1>0\">\nx {{ n }}\n</g>", nil},
	} {
		tmpl, err := ParseTemplate(c.text)
		if err != nil {
			t.Fatalf("%q: %v", c.text, err)
		}
		if len(tmpl.Warnings) != len(c.want) {
			t.Errorf("%q: warnings = %q, want %d", c.text, tmpl.Warnings, len(c.want))
			continue
		}
		wantWarnings(t, tmpl.Warnings, c.want...)
	}

	// The macro keeps its "<i>" text.
	tmpl, err := ParseTemplate("<macro>\ndef m(data):\n    data[\"h\"] = \"<i>\" + data[\"i\"] + \"</i>\"\n    return data\n</macro>\n<group name=\"a\" macro=\"m\">\nint {{ i }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Macros) != 1 || !strings.Contains(tmpl.Macros[0].Content, `"<i>" + data["i"] + "</i>"`) {
		t.Errorf("macros = %+v", tmpl.Macros)
	}

	// Short tags used as TTP means them aren't flagged.
	tmpl, err = ParseTemplate("<g name=\"a\">\ni {{ n }}\n<grp name=\"b\">\nx {{ m }}\n</grp>\n</g>\n<out format=\"json\"/>\n<v name=\"vv\">\nx = 1\n</v>\n<in load=\"text\">\ni z\n</in>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Warnings) != 0 || len(tmpl.Outputs) != 1 || len(tmpl.Inputs) != 1 || len(tmpl.Groups) != 1 {
		t.Errorf("warnings %q, outputs %d, inputs %d, groups %d", tmpl.Warnings, len(tmpl.Outputs), len(tmpl.Inputs), len(tmpl.Groups))
	}
}

func TestShortTagStarts(t *testing.T) {
	cases := []struct {
		text string
		want []int
	}{
		{"<g name=\"a\">\nx\n</g>", []int{0, 15}},
		// A body on the tag's line is no text on the line.
		{`<g name="a">x</g>`, []int{0, 13}},
		// Text before the start tag or after the closing tag is.
		{`y <g name="a">x</g>`, nil},
		{`<g name="a">x</g> y`, nil},
		{`<o/>`, []int{0}},
		{`<o format="json" />`, []int{0}},
		{`<o format="a>b" />`, []int{0}},
		{`<g>`, nil},
		{`</g>`, nil},
		{`<gx>a</gx>`, nil},
		// The outer <g> is never closed, so none is a tag.
		{"<g>\n<g>\n</g>", nil},
		{"<g>\n<g>\n</g>\n</g>", []int{0, 4, 8, 13}},
		// Short and long tags nest on one stack.
		{"<g>\n<group>\n</g>\n</group>", nil},
		{"<group>\n<g>\n</g>\n</group>\n<o/>", []int{8, 12, 26}},
		{`</i>`, nil},
		{`<!-- <g>a</g> -->`, nil},
		{"<i>\na\n</i >", []int{0, 6}},
		{`<i a="<b>">`, nil},
		{`<i <b>`, nil},
	}
	for _, c := range cases {
		got := shortTagStarts(c.text)
		var offsets []int
		for i := range c.text {
			if got[i] {
				offsets = append(offsets, i)
			}
		}
		if !reflect.DeepEqual(offsets, c.want) {
			t.Errorf("shortTagStarts(%q) = %v, want %v", c.text, offsets, c.want)
		}
	}
}

// #101: an <output>'s body holds settings with Python values, which
// override the tag's attributes.
func TestOutputBodySettings(t *testing.T) {
	tmpl, err := ParseTemplate(`<group name="a">
i {{ n }}
</group>
<output format="yaml" name="x">
format = "table"
strict = False
headers = ["n", "m"]
macro = "mm"
</output>
`)
	if err != nil {
		t.Fatal(err)
	}
	o := tmpl.Outputs[0]
	if o.Format != "table" || o.Name != "x" || o.Headers != "n,m" || o.Macro != "mm" {
		t.Errorf("output = %+v", o)
	}
	if o.Settings["strict"] != false {
		t.Errorf("strict = %#v, want false", o.Settings["strict"])
	}
	if !reflect.DeepEqual(o.Settings["headers"], []interface{}{"n", "m"}) {
		t.Errorf("headers = %#v", o.Settings["headers"])
	}
	if o.Attributes["strict"] != "False" || o.Attributes["format"] != "table" {
		t.Errorf("attributes = %v", o.Attributes)
	}
	if _, ok := o.TagLoad.(map[string]interface{}); !ok {
		t.Errorf("tag_load = %#v, want the body's dict", o.TagLoad)
	}
}

// The body isn't settings with load="text", or with format="jinja2" (the
// body is then the jinja2 template): it stays the tag_load text.
func TestOutputBodyNotSettings(t *testing.T) {
	for _, attrs := range []string{`load="text"`, `format="jinja2"`} {
		tmpl, err := ParseTemplate(`<group name="a">
i {{ n }}
</group>
<output ` + attrs + `>
format = "json"
</output>
`)
		if err != nil {
			t.Fatal(err)
		}
		o := tmpl.Outputs[0]
		if o.Format == "json" {
			t.Errorf("%s: body read as settings: %+v", attrs, o)
		}
		if o.TagLoad != "\nformat = \"json\"\n" {
			t.Errorf("%s: tag_load = %#v", attrs, o.TagLoad)
		}
	}
}

// Python TTP's attribute order: the tag's attributes, then new body keys
// in body order; macro and functions run in that order.
func TestOutputBodyMacroFunctionsOrder(t *testing.T) {
	for _, c := range []struct {
		tag         string
		macroBefore bool
	}{
		{"<output>\nmacro = \"m\"\nfunctions = \"f\"\n</output>", true},
		{"<output>\nfunctions = \"f\"\nmacro = \"m\"\n</output>", false},
		{"<output functions=\"f\">\nmacro = \"m\"\n</output>", false},
		{"<output macro=\"x\" functions=\"f\">\nmacro = \"m\"\n</output>", true},
	} {
		tmpl, err := ParseTemplate("<group name=\"a\">\ni {{ n }}\n</group>\n" + c.tag)
		if err != nil {
			t.Fatal(err)
		}
		o := tmpl.Outputs[0]
		if o.Macro != "m" || o.MacroBeforeFunctions != c.macroBefore {
			t.Errorf("%q: macro %q, MacroBeforeFunctions %v, want %v", c.tag, o.Macro, o.MacroBeforeFunctions, c.macroBefore)
		}
	}
}

// ShortTagSpans gives the editor the short tags the parser reads as tags,
// with their ends, and none when they don't nest.
func TestShortTagSpans(t *testing.T) {
	got := ShortTagSpans("<g name=\"a\">\ni {{ n }}\n</g>\n<o/>")
	want := [][2]int{{0, 12}, {23, 27}, {28, 32}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ShortTagSpans = %v, want %v", got, want)
	}
	if got := ShortTagSpans("<group name=\"g\">\n<i> {{ n }}\n</group>"); len(got) != 0 {
		t.Errorf("ShortTagSpans = %v, want none", got)
	}
}

// #101: a python <output> body line that isn't name = value is skipped,
// as in <vars>, with a warning naming it (Python TTP can't run the body).
func TestOutputBodyNotPythonWarning(t *testing.T) {
	tmpl, err := ParseTemplate("<group name=\"g\">\ni {{ n }}\n</group>\n<output>\nformat = \"json\"\nthis is not python\n</output>")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl.Outputs[0].Format != "json" {
		t.Errorf("format = %q", tmpl.Outputs[0].Format)
	}
	wantWarnings(t, tmpl.Warnings, `<output> body line "this is not python" is not a Python name = value line`)
	if len(tmpl.Warnings) != 1 {
		t.Errorf("warnings = %q", tmpl.Warnings)
	}
}
