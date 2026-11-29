package parser

import (
	"strings"
	"testing"
)

// Tag names TTP reads in any case (#268): its collect_tags looks up
// child.tag.lower(). gottp reads a tag name not in lower case by the rules
// of the short tag names, so one that is data stays text.
func TestCaseTagNames(t *testing.T) {
	cases := []struct {
		name, tmpl string
		groups     []string // top group names
		outputs    int
		inputs     int
		macros     int
		warn       string // a warning that must be there
		noWarn     string // a warning that must not be there
	}{
		{name: "upper-case group and output", tmpl: "<GROUP name=\"a\">\ni {{ n }}\n</GROUP>\n<Output format=\"json\"/>\n", groups: []string{"a"}, outputs: 1},
		{name: "upper-case root template", tmpl: "<Template>\n<Group name=\"a\">\ni {{ n }}\n</Group>\n</Template>\n", groups: []string{"a"}},
		{name: "upper-case short names", tmpl: "<G name=\"a\">\ni {{ n }}\n</G>\n<I load=\"text\">i x</I>\n", groups: []string{"a"}, inputs: 1},
		{name: "end tag in another case", tmpl: "<GROUP name=\"a\">\ni {{ n }}\n</Group>\n",
			groups: []string{"_anonymous_"}, warn: "tag names not in lower case (<Group>, <OUTPUT>, ...) are all read as text"},
		{name: "unclosed upper-case name is text", tmpl: "<group name=\"a\">\ni {{ n }} <Output>\n</group>\n",
			groups: []string{"a"}, warn: "tag name <Output> at line 2 is read as text"},
		{name: "upper-case input in a group is text", tmpl: "<group name=\"a\">\ni {{ n }}\n<Input load=\"text\">i x</Input>\n</group>\n",
			groups: []string{"a"}, warn: "tag name <Input> at line 3 is read as text, not as a tag, because it is inside a group"},
		{name: "upper-case italic in a group line is text", tmpl: "<group name=\"a\">\n<I>{{ n }}</I>\n</group>\n",
			groups: []string{"a"}, warn: "tag name <I> at line 2 is read as text"},
		{name: "upper-case macro body is skipped", tmpl: "<MACRO>\ndef f(data):\n    return data if len(data) < 3 else '<G>'\n</MACRO>\n<group name=\"a\">\ni {{ n }}\n</group>\n",
			groups: []string{"a"}, macros: 1, noWarn: "<G>"},
		{name: "upper-case extend is no tag", tmpl: "<Extend template=\"nowhere.txt\"/>\n<group name=\"a\">\ni {{ n }}\n</group>\n",
			groups: []string{"a"}, warn: "top-level text outside any <group> is ignored"},
		// An unknown tag is text to gottp, but a tag to TTP, so the
		// template has no implicit group (TestUnknownTagIgnoresTopText).
		{name: "unknown upper-case markup stays text", tmpl: "<TD>{{ n }}</TD>\n", warn: "unknown tag <TD> is ignored"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmpl, err := ParseTemplate(c.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, g := range tmpl.Groups {
				names = append(names, g.Name)
			}
			if strings.Join(names, ",") != strings.Join(c.groups, ",") {
				t.Errorf("groups = %q, want %q", names, c.groups)
			}
			if len(tmpl.Outputs) != c.outputs || len(tmpl.Inputs) != c.inputs || len(tmpl.Macros) != c.macros {
				t.Errorf("outputs, inputs, macros = %d, %d, %d; want %d, %d, %d", len(tmpl.Outputs), len(tmpl.Inputs), len(tmpl.Macros), c.outputs, c.inputs, c.macros)
			}
			warnings := strings.Join(tmpl.Warnings, "\n")
			if c.warn != "" && !strings.Contains(warnings, c.warn) {
				t.Errorf("warnings %q lack %q", tmpl.Warnings, c.warn)
			}
			if c.noWarn != "" && strings.Contains(warnings, c.noWarn) {
				t.Errorf("warnings %q hold %q", tmpl.Warnings, c.noWarn)
			}
		})
	}
}

// Attribute names TTP reads in any case (#268, #288): the options of
// <group>, <input> and <output>. Other attribute names keep their case.
func TestCaseAttributeNames(t *testing.T) {
	tmpl, err := ParseTemplate(`<input Name="x" Load="text" Groups="g" Functions="test()">i z</input>
<group NAME="a" name="b" Default="d" Contains="n" Method="table">
i {{ n }}
</group>
<output Name="o" Format="json" Traverse="'a'" Returner="self">
Functions = "traverse('b')"
</output>
`)
	if err != nil {
		t.Fatal(err)
	}
	g := tmpl.Groups[0]
	// Of NAME= and name=, the later wins.
	if g.Name != "b" || g.Method != "table" || g.Attributes["default"] != "d" || g.Attributes["Contains"] != "n" {
		t.Errorf("group = name %q, method %q, attributes %v", g.Name, g.Method, g.Attributes)
	}
	if got := strings.Join(g.AttrOrder, ","); got != "name,default,Contains,method" {
		t.Errorf("group AttrOrder = %s", got)
	}
	in := tmpl.Inputs[0]
	// TTP's own load= and groups= defaults override Load= and Groups=.
	if in.Name != "x" || in.Load != "" || strings.Join(in.Groups, ",") != "all" || in.Functions != "test()" {
		t.Errorf("input = name %q, load %q, groups %q, functions %q", in.Name, in.Load, in.Groups, in.Functions)
	}
	o := tmpl.Outputs[0]
	if o.Name != "o" || o.Format != "" || o.Returner != "self" || o.Functions != "traverse('b')" || o.Attributes["Traverse"] != "'a'" {
		t.Errorf("output = name %q, format %q, returner %q, functions %q, attributes %v", o.Name, o.Format, o.Returner, o.Functions, o.Attributes)
	}
}
