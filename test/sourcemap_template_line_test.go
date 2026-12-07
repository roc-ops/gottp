package test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// tlMatch is one match of a source map, for TemplateLine tests: its input,
// 0-indexed input line, group and template line.
type tlMatch struct {
	input string
	line  int
	group string
	tl    int
}

// templateLines parses inputs with template and returns every match's
// TemplateLine, by input and line, in order.
func templateLines(t *testing.T, ct *gottp.CompiledTemplate, inputs gottp.Inputs) []tlMatch {
	t.Helper()
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []tlMatch
	for _, name := range slices.Sorted(maps.Keys(res.SourceMap.Inputs)) {
		for _, lm := range res.SourceMap.Inputs[name].Lines {
			for _, m := range lm.Matches {
				out = append(out, tlMatch{name, lm.LineNumber, m.GroupName, m.TemplateLine})
			}
		}
	}
	return out
}

// #620: MatchMapping.TemplateLine is the 1-based template line whose
// pattern matched.
func TestSourceMapTemplateLine(t *testing.T) {
	tests := []struct {
		name     string
		template string
		inputs   gottp.Inputs
		want     []tlMatch
	}{
		{
			name: "single command, nested groups",
			template: `<doc>
Interfaces and their addresses.
</doc>

<group name="interfaces">
interface {{ name }}
 description {{ desc | ORPHRASE }}
<group name="ipv4*">
 ip address {{ ip }} {{ mask }}
</group>
 mtu {{ mtu | DIGIT }}
</group>`,
			inputs: gottp.Inputs{"Default_Input": "interface Gi0/1\n description uplink one\n ip address 192.0.2.1 255.255.255.0\n mtu 1500\n"},
			want: []tlMatch{
				{"Default_Input", 0, "interfaces", 6},
				{"Default_Input", 1, "interfaces", 7},
				{"Default_Input", 2, "ipv4*", 9},
				{"Default_Input", 3, "interfaces", 11},
			},
		},
		{
			// Two groups, each reading its own input (a multi-input
			// parser's template).
			name: "multi-input",
			template: `<group name="interfaces*" input="interfaces">
{{ name }} {{ ip }} {{ status }}
</group>
<group name="ver" input="version">
Example OS Software, Version {{ version }}
{{ dev }} uptime is {{ uptime | ORPHRASE }}
</group>`,
			inputs: gottp.Inputs{
				"interfaces": "Gi0/1 192.0.2.1 up\nGi0/2 192.0.2.2 down\n",
				"version":    "Example OS Software, Version 1.2(3)A\nrouter1 uptime is 2 weeks\n",
			},
			want: []tlMatch{
				{"interfaces", 0, "interfaces*", 2},
				{"interfaces", 1, "interfaces*", 2},
				{"version", 0, "ver", 5},
				{"version", 1, "ver", 6},
			},
		},
		{
			name: "_line_ and a void group",
			template: `<group void="">
! {{ _line_ }}
</group>
<group name="cfg">
hostname {{ host }}
{{ rest | _line_ | joinmatches }}
</group>`,
			inputs: gottp.Inputs{"Default_Input": "! a comment\nhostname r1\nntp server 192.0.2.5\n"},
			want: []tlMatch{
				{"Default_Input", 0, "", 2},
				{"Default_Input", 1, "cfg", 5},
				{"Default_Input", 2, "cfg", 6},
			},
		},
		{
			// The header row (#431) and the data rows map to the
			// _headers_ line.
			name: "_headers_",
			template: `<group name="ports*">
Port    Name    Status {{ _headers_ }}
</group>`,
			inputs: gottp.Inputs{"Default_Input": "Port    Name    Status\nGi0/1   up1     up\n"},
			want: []tlMatch{
				{"Default_Input", 0, "ports*", 2},
				{"Default_Input", 1, "ports*", 2},
			},
		},
		{
			// A line with an XML entity, and the same text on two lines
			// of different groups.
			name: "entities and repeated text",
			template: `<group name="a">
x &amp; {{ v }}
</group>
<group name="b">
x &amp; {{ v }}
end {{ e }}
</group>`,
			inputs: gottp.Inputs{"Default_Input": "x & 1\nend 2\n"},
			want: []tlMatch{
				{"Default_Input", 0, "a", 2},
				{"Default_Input", 0, "b", 5},
				{"Default_Input", 1, "b", 6},
			},
		},
		{
			name: "child templates",
			template: `<template>
<template name="one">
<group name="g">
one {{ x }}
</group>
</template>
<template name="two">
<group name="g">
two {{ x }}
</group>
</template>
</template>`,
			inputs: gottp.Inputs{"Default_Input": "one 1\ntwo 2\n"},
			want: []tlMatch{
				{"Default_Input", 0, "g", 4},
				{"Default_Input", 1, "g", 9},
			},
		},
		{
			// The root's own groups, parsed as a template of their own
			// (compiler.CompiledTemplate.Own) after the children.
			name: "root groups alongside child templates",
			template: `<template>
<group name="rg">
A {{ rg }}
</group>
<template name="t1">
<group name="c">
A {{ c }}
</group>
</template>
</template>`,
			inputs: gottp.Inputs{"Default_Input": "A 1\n"},
			want: []tlMatch{
				{"Default_Input", 0, "c", 7},
				{"Default_Input", 0, "rg", 3},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tt.template)
			if err != nil {
				t.Fatal(err)
			}
			got := templateLines(t, ct, tt.inputs)
			if len(got) != len(tt.want) {
				t.Fatalf("matches:\n%v\nwant\n%v", got, tt.want)
			}
			lines := strings.Split(tt.template, "\n")
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("match %d: %+v, want %+v", i, got[i], tt.want[i])
				} else if got[i].tl > 0 {
					t.Logf("%v -> %q", got[i], strings.TrimSpace(lines[got[i].tl-1]))
				}
			}
		})
	}
}

// TemplateLine is in the source map's JSON as "TemplateLine", and left out
// for a template loaded from a save, which keeps no template text.
func TestSourceMapTemplateLineJSONAndSaved(t *testing.T) {
	const tmpl = "<group name=\"g\">\nv {{ x }}\n</group>"
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "v 1\n"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.SourceMap)
	if !strings.Contains(string(b), `"TemplateLine":2`) {
		t.Errorf("JSON has no TemplateLine 2: %s", b)
	}
	data, err := gottp.SaveCompiledTemplateToBytes(ct, gottp.FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := gottp.LoadCompiledTemplateFromBytes(data, gottp.FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	res, err = loaded.ParseWithValidation(gottp.Inputs{"Default_Input": "v 1\n"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(res.SourceMap)
	if strings.Contains(string(b), "TemplateLine") {
		t.Errorf("a loaded template's source map has TemplateLine: %s", b)
	}
	// A Runtime gives it too.
	//lint:ignore SA1019 tests the Runtime API, deprecated only for registering macros
	res, err = ct.NewRuntime().ParseWithValidation(gottp.Inputs{"Default_Input": "v 1\n"}, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.SourceMap.Inputs["Default_Input"].Lines[0].Matches[0].TemplateLine; got != 2 {
		t.Errorf("Runtime: TemplateLine %d, want 2", got)
	}
}

// TemplateLine is never a wrong line: a commented-out copy of a line is
// not the line, and a line an <extend> brought in takes no line of the
// template's own text (#630 review).
func TestSourceMapTemplateLineCommentsAndExtend(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"i\">\ninterface {{ name }}\n<!--\n mtu {{ mtu }}\n-->\n mtu {{ mtu }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	got := templateLines(t, ct, gottp.Inputs{"Default_Input": "interface Gi0/1\n mtu 1500\n"})
	if want := []tlMatch{{"Default_Input", 0, "i", 2}, {"Default_Input", 1, "i", 6}}; !slices.Equal(got, want) {
		t.Errorf("commented-out copy: %v, want %v", got, want)
	}

	dir := t.TempDir()
	ext := filepath.Join(dir, "ext.txt")
	if err := os.WriteFile(ext, []byte("interface {{ name }}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ct, err = gottp.CompileTemplate("<group name=\"a\">\n<extend template=\"" + filepath.ToSlash(ext) + "\"/>\n</group>\n<group name=\"b\">\ninterface {{ name }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	got = templateLines(t, ct, gottp.Inputs{"Default_Input": "interface Gi0/1\n"})
	if want := []tlMatch{{"Default_Input", 0, "a", 0}, {"Default_Input", 0, "b", 5}}; !slices.Equal(got, want) {
		t.Errorf("extend: %v, want %v", got, want)
	}
}

// TemplateLine reads a line's text as the compiler reads it: &nbsp; and an
// &lt with no semicolon stay as they are, a comment is no text, a CDATA
// section is; a template with a lone carriage return, whose lines the
// XML reader counts apart from the text's, gets no lines (#630 review 2).
func TestSourceMapTemplateLineEntitiesAndCR(t *testing.T) {
	for name, c := range map[string]struct {
		template, input string
		want            []tlMatch
	}{
		"&nbsp; beside a comment": {
			"<group name=\"g\">\n{{ a }} &nbsp; x\n{{ a }}   x<!-- n -->\n</group>", "5 &nbsp; x\n6   x\n",
			[]tlMatch{{"Default_Input", 0, "g", 2}, {"Default_Input", 1, "g", 3}},
		},
		"&lt beside CDATA": {
			"<group name=\"g\">\n{{ a }} &lt x\n<![CDATA[{{ a }} < x]]>\n</group>", "5 &lt x\n6 < x\n",
			[]tlMatch{{"Default_Input", 0, "g", 2}, {"Default_Input", 1, "g", 3}},
		},
		"&lt beside a comment": {
			"<group name=\"g\">\n{{ a }} &lt x\n{{ a }} < x<!-- note -->\n</group>", "5 &lt x\n6 < x\n",
			[]tlMatch{{"Default_Input", 0, "g", 2}, {"Default_Input", 1, "g", 3}},
		},
		"lone carriage return": {
			"<group name=\"g\">\r{{ a }} x\r</group>\n{{ a }} x\n", "5 x\n",
			[]tlMatch{{"Default_Input", 0, "g", 0}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(c.template)
			if err != nil {
				t.Fatal(err)
			}
			if got := templateLines(t, ct, gottp.Inputs{"Default_Input": c.input}); !slices.Equal(got, c.want) {
				t.Errorf("%v, want %v", got, c.want)
			}
		})
	}
}
