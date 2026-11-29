package parser

import (
	"strings"
	"testing"
)

// A well-formed unknown tag counts as a tag for the implicit-group rule, as
// in Python TTP (#31 review); a bare '<' in template text does not.
func TestUnknownTagIgnoresTopText(t *testing.T) {
	cases := []struct {
		name, tmpl string
		implicit   bool
		warnTag    string
	}{
		{"paired", "<foo>bar</foo>\ninterface {{ name }}\n", false, "foo"},
		{"self-closing", "<foo/>\ninterface {{ name }}\n", false, "foo"},
		{"bare angle", "IPv4 for <{{ vr }}> x\ninterface {{ name }}\n", true, ""},
		{"mismatched", "<foo>bar</baz>\ninterface {{ name }}\n", true, ""},
		{"no tags", "interface {{ name }}\n", true, ""},
	}
	for _, c := range cases {
		tmpl, err := ParseTemplate(c.tmpl)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := len(tmpl.Groups) > 0; got != c.implicit {
			t.Errorf("%s: implicit group = %v, want %v", c.name, got, c.implicit)
		}
		warned := strings.Contains(strings.Join(tmpl.Warnings, "\n"), "unknown tag <"+c.warnTag+">")
		if c.warnTag != "" && !warned {
			t.Errorf("%s: warnings %q lack unknown tag <%s>", c.name, tmpl.Warnings, c.warnTag)
		}
	}
}

// Every child element of a group is a child group, as in TTP's
// get_children (#305): <output>, <input>, <macro> and the other lower-case
// TTP tags too, with their name= as the child's name.
func TestTagsInGroupAreChildGroups(t *testing.T) {
	tmpl, err := ParseTemplate(`<group name="i">
interface {{ name }}
<output name="o"> description {{ d }}</output>
<input name="in">
 mtu {{ mtu }}
</input>
<macro>
 speed {{ s }}
</macro>
 tail {{ t }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 || len(tmpl.Outputs)+len(tmpl.Inputs)+len(tmpl.Macros) != 0 {
		t.Fatalf("groups %d, outputs %d, inputs %d, macros %d", len(tmpl.Groups), len(tmpl.Outputs), len(tmpl.Inputs), len(tmpl.Macros))
	}
	g := tmpl.Groups[0]
	var names []string
	for _, c := range g.Groups {
		names = append(names, c.Name+":"+strings.TrimSpace(c.Pattern))
	}
	if got := strings.Join(names, "|"); got != "o:description {{ d }}|in:mtu {{ mtu }}|:speed {{ s }}" {
		t.Errorf("child groups = %s", got)
	}
	if g.TailStart < 0 || !strings.Contains(g.Pattern[g.TailStart:], "tail {{ t }}") {
		t.Errorf("TailStart %d in %q", g.TailStart, g.Pattern)
	}
	for _, w := range tmpl.Warnings {
		t.Errorf("unexpected warning %q", w)
	}
}

// A tag TTP doesn't know inside a group is text, with one warning per group
// naming its first line (#305); a '<' that starts no element (a {{ }} in the
// tag, a bare '<', a start tag without its end tag) gets none.
func TestUnknownTagInGroupWarning(t *testing.T) {
	for _, c := range []struct {
		tmpl, want string
	}{
		{"<group name=\"r\">\n<td>{{ v }}</td>\n</group>", `group "r": tag <td> is read as text, not as a tag: "<td>{{ v }}</td>" (Python TTP reads every tag inside a group as a child group`},
		{"<group name=\"r\">\n<b>\n x {{ v }}\n</b>\n<br/>\n<p class=\"a\">{{ w }}</p>\n</group>", `group "r": tag <b> is read as text, not as a tag: "<b>" (and 2 more lines)`},
		{"<group name=\"r\">\nfor <{{ vr }}> x\n<rect {{ z }}/>\n<td>{{ v }}\n</group>", ""},
	} {
		tmpl, err := ParseTemplate(c.tmpl)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(tmpl.Warnings, "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%q: warnings %q, want %q", c.tmpl, got, c.want)
		}
	}
}

// A tag closed by an ancestor's end tag, or never closed, fails the
// compile, as Python TTP fails to load the template ("mismatched tag").
// The XML decoder isn't strict, so it closed such a tag at the ancestor's
// end tag, and the lines after it went into it with no warning.
func TestUnclosedTagFailsCompile(t *testing.T) {
	cases := []struct{ name, tmpl, want string }{
		{"child input", "<group name=\"i\">\ninterface {{ n }}\n<input>\n desc {{ d }}\n</group>\n",
			"<input> at line 3 is not closed before </group> at line 5"},
		{"child group", "<group name=\"i\">\ninterface {{ n }}\n<group name=\"d\">\n desc {{ d }}\n</group>\n<group name=\"v\">\nvlan {{ v }}\n</group>\n",
			"<group> at line 1 is never closed"},
		{"unclosed template", "<template>\n<group name=\"i\">\ninterface {{ n }}\n</group>\n",
			"<template> at line 1 is never closed"},
		{"stray end tag", "<group name=\"i\">\ninterface {{ n }}\n</input>\n</group>\n",
			"<group> at line 1 is not closed before </input> at line 3"},
	}
	for _, c := range cases {
		_, err := ParseTemplate(c.tmpl)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "mismatched tag") {
			t.Errorf("%s: error %v, want %q", c.name, err, c.want)
		}
	}
	// Self-closing and properly closed tags are fine.
	for _, ok := range []string{
		"<group name=\"i\">\ninterface {{ n }}\n<group name=\"x\"/>\n</group>\n",
		"<group name=\"i\">\ninterface {{ n }}\n<input name=\"x\">\n desc {{ d }}\n</input >\n</group>\n",
		"<template>\n<group name=\"i\">\ninterface {{ n }}\n</group>\n</template>\n",
	} {
		if _, err := ParseTemplate(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}
