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

// A short name that isn't a well-formed tag is text, as before #262:
// Python TTP fails to parse such a template (an unclosed tag), and
// gottp keeps the line as pattern text rather than dropping it.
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
		"read as text, not as tags, because they don't nest",
		`short tag name <g> at line 2 is read as text`,
		`short tag name <i> at line 3 is read as text`,
		`short tag name <in> at line 4 is read as text`)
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

// Short names pair with each other and with the long tags as XML nests
// them. A <i> data line closed by </group>, and a </i> in another group,
// don't pair: all short names are text, as before #262, so the template
// keeps both groups (Python TTP fails: "mismatched tag").
func TestShortTagNamesThatDontNestAreText(t *testing.T) {
	tmpl, err := ParseTemplate("<group name=\"g\">\n<i> {{ n }}\n</group>\n<group name=\"h\">\nx {{ m }} </i>\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 2 || len(tmpl.Inputs) != 0 {
		t.Fatalf("groups %+v, inputs %+v", tmpl.Groups, tmpl.Inputs)
	}
	if !strings.Contains(tmpl.Groups[0].Pattern, "<i> {{ n }}") || !strings.Contains(tmpl.Groups[1].Pattern, "x {{ m }} </i>") {
		t.Errorf("patterns %q, %q", tmpl.Groups[0].Pattern, tmpl.Groups[1].Pattern)
	}
	wantWarnings(t, tmpl.Warnings,
		"<i> at line 2 is not closed before </group> at line 3",
		`short tag name <i> at line 2 is read as text, not as a tag: "<i> {{ n }}"`,
		`short tag name <i> at line 5 is read as text, not as a tag: "x {{ m }} </i>"`)

	// An unclosed outer <g>: the inner <g> isn't paired with </g> either.
	tmpl, err = ParseTemplate("<g name=\"a\">\nx <g> {{ n }}\n</g>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 0 {
		t.Errorf("groups = %+v", tmpl.Groups)
	}
	wantWarnings(t, tmpl.Warnings, "<g> at line 1 is never closed", "short tag name <g> at line 2 is read as text")
}

// A short tag that is read as a tag but looks like text is flagged: one
// that shares its line with text, and one in <macro> or <doc> text.
func TestShortTagLooksLikeTextWarning(t *testing.T) {
	tmpl, err := ParseTemplate("<doc>\nsee <i>x</i>\n</doc>\n<macro>\n<o/>\ndef f(d):\n    return d\n</macro>\n<group name=\"a\">\nx {{ n }} <i>b</i>\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	wantWarnings(t, tmpl.Warnings,
		`<i> at line 2 in <doc> text is read as a tag`,
		`<o> at line 5 in <macro> text is read as a tag`,
		`<i> at line 10 shares its line with text but is read as a tag`)

	// Well-placed short tags aren't flagged.
	tmpl, err = ParseTemplate("<g name=\"a\">\ni {{ n }}\n<grp name=\"b\">\nx {{ m }}\n</grp>\n</g>\n<out format=\"json\"/>")
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Warnings) != 0 {
		t.Errorf("warnings = %q", tmpl.Warnings)
	}
}

func TestShortTagStarts(t *testing.T) {
	cases := []struct {
		text string
		want []int
	}{
		{`<g name="a">x</g>`, []int{0, 13}},
		{`<o/>`, []int{0}},
		{`<o format="json" />`, []int{0}},
		{`<g>`, nil},
		{`</g>`, nil},
		{`<gx>a</gx>`, nil},
		// The outer <g> is never closed, so none is a tag.
		{`<g><g>a</g>`, nil},
		{`<g><g>a</g></g>`, []int{0, 3, 7, 11}},
		// Short and long tags nest on one stack.
		{"<group>\n<i> a\n</group>\n<group>\nx </i>\n</group>", nil},
		{"<g>\n<group>\n</g>\n</group>", nil},
		{"<group>\n<g>\n</g>\n</group>\n<o/>", []int{8, 12, 26}},
		{`</i>`, nil},
		{`<!-- <g>a</g> -->`, nil},
		{`<i>a</i >`, []int{0, 4}},
		{`<i a="<b>">`, nil},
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
