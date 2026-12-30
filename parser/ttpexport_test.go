package parser_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/parser"
)

// exportTTP runs parser.ExportTTP and fails the test on an error.
func exportTTP(t *testing.T, tmpl string) (string, []parser.TTPExportWarning) {
	t.Helper()
	out, ws, err := parser.ExportTTP([]byte(tmpl))
	if err != nil {
		t.Fatalf("ExportTTP: %v\ntemplate:\n%s", err, tmpl)
	}
	// Idempotent: the export of an export is itself, with no warning
	// but the notes of what it keeps (<extend>, column() in <vars>),
	// which come back.
	again, ws2, err := parser.ExportTTP(out)
	if err != nil {
		t.Fatalf("ExportTTP of the export: %v\n%s", err, out)
	}
	ws2 = slices.DeleteFunc(ws2, func(w parser.TTPExportWarning) bool {
		return w.Kind == parser.TTPExportExtend || w.Kind == parser.TTPExportColumnInVars || slices.Contains(parser.TTPExportHostKinds, w.Kind)
	})
	if string(again) != string(out) || len(ws2) != 0 {
		t.Fatalf("ExportTTP isn't idempotent:\nfirst:\n%s\nsecond:\n%s\nwarnings %v", out, again, ws2)
	}
	return string(out), ws
}

func TestExportTTPStripsColumn(t *testing.T) {
	tests := []struct {
		name, in, want string
		warnings       []parser.TTPExportWarning
	}{
		{
			name: "only function",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ st | column(\"Status\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ st }}\n</group>",
			warnings: []parser.TTPExportWarning{{Line: 2, Kind: "column", Name: "st", Values: []string{"Status"},
				Message: `variable st: removed column("Status"); Python TTP won't check that its value sits under that column's header`}},
		},
		{
			name: "between functions",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | column(\"A\") | upper }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x | upper }}\n</group>",
		},
		{
			name: "after functions, order kept",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | DIGIT | to_int | column(\"Age (sec)\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x | DIGIT | to_int }}\n</group>",
		},
		{
			name: "single quotes and extra spaces",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x   |   column( 'Name' )   |  lower }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x   |  lower }}\n</group>",
		},
		{
			name: "no spaces",
			in:   "<group name=\"r\">\n{{p|_start_}} {{x|column(\"A\")|upper}}\n</group>",
			want: "<group name=\"r\">\n{{p|_start_}} {{x|upper}}\n</group>",
		},
		{
			name: "several variables on one line, start indicator too",
			in:   "<group name=\"r\">\n{{ p | _start_ | column(\"Port\") }} {{ n | column(\"Name\") }}  {{ s | ORPHRASE | column(\"Status\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ n }}  {{ s | ORPHRASE }}\n</group>",
		},
		{
			name: "two column calls on one variable",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | column(\"A\") | column(\"B\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n</group>",
			warnings: []parser.TTPExportWarning{{Line: 2, Kind: "column", Name: "x", Values: []string{"A", "B"},
				Message: `variable x: removed column("A"), column("B"); Python TTP won't check that its value sits under that column's header`}},
		},
		{
			name: "joinmatches",
			in:   "<group name=\"r\">\n{{ p | _start_ }}\n {{ d | column(\"Desc\") | joinmatches(\",\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }}\n {{ d | joinmatches(\",\") }}\n</group>",
		},
		{
			name: "nested groups",
			in: "<group name=\"a\">\nhost {{ h | _start_ }}\n<group name=\"b\">\n{{ p | _start_ }} {{ st | column(\"Status\") }}\n" +
				"<group name=\"c\">\n  {{ q | _start_ }} {{ v | column(\"Val\") }}\n</group>\n</group>\n</group>",
			want: "<group name=\"a\">\nhost {{ h | _start_ }}\n<group name=\"b\">\n{{ p | _start_ }} {{ st }}\n" +
				"<group name=\"c\">\n  {{ q | _start_ }} {{ v }}\n</group>\n</group>\n</group>",
		},
		{
			name: "column with no argument",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | column }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n</group>",
			warnings: []parser.TTPExportWarning{{Line: 2, Kind: "column-invalid", Name: "x", Values: []string{"column"},
				Message: `variable x: removed column; gottp never matched this line: column() has no valid header argument; Python TTP will read it`}},
		},
		{
			name: "template with no tags",
			in:   "{{ p }} {{ x | column(\"A\") }}\n",
			want: "{{ p }} {{ x }}\n",
		},
		{
			name: "header written with XML entities",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | column(&quot;A &amp; B&quot;) }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n</group>",
			warnings: []parser.TTPExportWarning{{Line: 2, Kind: "column", Name: "x", Values: []string{"A & B"},
				Message: `variable x: removed column("A & B"); Python TTP won't check that its value sits under that column's header`}},
		},
		{
			name: "the same line twice in a group",
			in:   "<group name=\"r\">\n{{ p | _start_ }} {{ x | column(\"A\") }}\n{{ p | _start_ }} {{ x | column(\"A\") }}\n</group>",
			want: "<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n{{ p | _start_ }} {{ x }}\n</group>",
		},
		{
			name: "CRLF line ends and other lines kept",
			in:   "<doc>column(\"x\") here</doc>\r\n<group name=\"r\">\r\n{{ p | _start_ }} {{ x | column(\"A\") }}\r\n</group>\r\n",
			want: "<doc>column(\"x\") here</doc>\r\n<group name=\"r\">\r\n{{ p | _start_ }} {{ x }}\r\n</group>\r\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ws := exportTTP(t, tc.in)
			if got != tc.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tc.want)
			}
			if len(ws) == 0 {
				t.Fatalf("no warning")
			}
			if tc.warnings != nil && !reflect.DeepEqual(ws, tc.warnings) {
				t.Fatalf("warnings\n%#v\nwant\n%#v", ws, tc.warnings)
			}
		})
	}
}

func TestExportTTPWarningPerVariable(t *testing.T) {
	in := "<group name=\"r\">\n{{ p | _start_ }} {{ n | column(\"Name\") }} {{ s | column(\"Status\") }} {{ d }}\n" +
		"{{ p | _start_ }} other {{ v | column(\"Vlan\") }}\n</group>"
	_, ws := exportTTP(t, in)
	var got []string
	for _, w := range ws {
		got = append(got, w.String())
	}
	want := []string{
		`template line 2: variable n: removed column("Name"); Python TTP won't check that its value sits under that column's header`,
		`template line 2: variable s: removed column("Status"); Python TTP won't check that its value sits under that column's header`,
		`template line 3: variable v: removed column("Vlan"); Python TTP won't check that its value sits under that column's header`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A template with nothing gottp-only comes back byte-identical, with no
// warning; so does text that only looks like a column() call.
func TestExportTTPNoOp(t *testing.T) {
	for name, in := range map[string]string{
		"plain":            "<group name=\"r\">\n{{ p | _start_ }} {{ st | upper }}\n</group>\n",
		"variable named":   "<group name=\"r\">\n{{ p | _start_ }} {{ column }}\n</group>",
		"name with call":   "<group name=\"r\">\n{{ p | _start_ }} {{ column(\"A\") }}\n</group>",
		"in a regex":       "<group name=\"r\">\n{{ p | _start_ }} {{ x | re(\"column\\(\\S+\\)\") }}\n</group>",
		"literal text":     "<group name=\"r\">\ncolumn(\"A\") {{ p | _start_ }} {{ x }}\n</group>",
		"a macro so named": "<macro>\ndef column(data):\n    return data\n</macro>\n<group name=\"r\">\n{{ p | _start_ }} {{ x | macro(\"column\") }}\n</group>",
		"comment":          "<!-- {{ x | column(\"A\") }} -->\n<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n</group>",
		"doc":              "<doc>\n{{ x | column(\"A\") }}\n</doc>\n<group name=\"r\">\n{{ p | _start_ }} {{ x }}\n</group>",
		"no tags":          "{{ p }} {{ x | upper }}\n",
		"CRLF, no newline": "<group name=\"r\">\r\n{{ p | _start_ }} {{ x }}\r\n</group>",
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, in)
			// A macro's warning (#930) is TestExportTTPHostAccess's.
			if got != in || len(withoutHost(ws)) != 0 {
				t.Fatalf("changed:\n%q\nto\n%q\nwarnings %v", in, got, ws)
			}
		})
	}
}

func TestExportTTPStripsYANG(t *testing.T) {
	in := "<group name=\"ifs\" yang=\"m:/interfaces/interface\" method=\"table\">\n{{ p | _start_ }} {{ st | column(\"Status\") }}\n" +
		"<group name=\"ip\"\n  yang='m:/interfaces/interface/ip'>\n  ip {{ ip }}\n</group>\n</group>\n<group name=\"other\">\n{{ x | _start_ }}\n</group>"
	want := "<group name=\"ifs\" method=\"table\">\n{{ p | _start_ }} {{ st }}\n" +
		"<group name=\"ip\"\n>\n  ip {{ ip }}\n</group>\n</group>\n<group name=\"other\">\n{{ x | _start_ }}\n</group>"
	got, ws := exportTTP(t, in)
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	var kinds []string
	for _, w := range ws {
		kinds = append(kinds, w.String())
	}
	wantWs := []string{
		`template line 1: group "ifs": removed yang="m:/interfaces/interface"; Python TTP stops on a yang= attribute, and has no schema binding to check its output against`,
		`template line 2: variable st: removed column("Status"); Python TTP won't check that its value sits under that column's header`,
		`template line 3: group "ip": removed yang="m:/interfaces/interface/ip"; Python TTP stops on a yang= attribute, and has no schema binding to check its output against`,
	}
	if !reflect.DeepEqual(kinds, wantWs) {
		t.Fatalf("warnings\n%s\nwant\n%s", strings.Join(kinds, "\n"), strings.Join(wantWs, "\n"))
	}
}

func TestExportTTPRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"chain of an included variable": {"<vars include=\"/nonexistent-dir/v.yaml\" load=\"yaml\"/>\n<group name=\"r\">\n{{ p | _start_ }} {{ x | chain(\"c\") }}\n</group>",
			`chain("c"), and the export doesn't read <vars include="/nonexistent-dir/v.yaml">`},
		"chain after an include, own <vars> too": {"<vars>c = \"upper\"</vars>\n<vars include=\"/nonexistent-dir/v.yaml\" load=\"yaml\"/>\n<group name=\"r\">\n{{ p | _start_ }} {{ x | chain(\"c\") }}\n</group>",
			`chain("c"), and the export doesn't read <vars include="/nonexistent-dir/v.yaml">`},
		"doesn't compile": {"<group name=\"r\">\n{{ x | column(\"A\") }}\n<group>", "gottp can't compile the template"},
		"column from a chain": {"<vars>\nc = \"column('A') | upper\"\n</vars>\n<group name=\"r\">\n{{ p | _start_ }} {{ x | chain(\"c\") }}\n</group>",
			"chain()"},
	} {
		t.Run(name, func(t *testing.T) {
			out, _, err := parser.ExportTTP([]byte(tc.in))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want one naming %q; out:\n%s", err, tc.want, out)
			}
		})
	}
}

// A yang= never takes a line break with it: every later line, and so
// every later warning's line number, stays where it was.
func TestExportTTPYANGKeepsLines(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"alone on its line, CRLF": {
			"<group name=\"t\"\r\n  yang=\"m:/p\">\r\n{{ a | _start_ }} {{ b | column(\"B\") }}\r\n</group>",
			"<group name=\"t\"\r\n>\r\n{{ a | _start_ }} {{ b }}\r\n</group>",
		},
		"first attribute, name on the next line": {
			"<group yang=\"m:/p\"\n name=\"t\">\n{{ a | _start_ }} {{ b | column(\"B\") }}\n</group>",
			"<group\n name=\"t\">\n{{ a | _start_ }} {{ b }}\n</group>",
		},
		"with others on its line": {
			"<group name=\"t\"\n  method=\"table\"   yang=\"m:/p\" >\n{{ a | _start_ }} {{ b | column(\"B\") }}\n</group>",
			"<group name=\"t\"\n  method=\"table\" >\n{{ a | _start_ }} {{ b }}\n</group>",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, tc.in)
			if got != tc.want {
				t.Fatalf("got\n%q\nwant\n%q", got, tc.want)
			}
			if strings.Count(got, "\n") != strings.Count(tc.in, "\n") {
				t.Fatalf("line count changed")
			}
			if len(ws) != 2 || ws[1].Kind != "column" || ws[1].Line != 3 {
				t.Fatalf("warnings %v: want the column() one on line 3", ws)
			}
		})
	}
}

// A column() in a comment on a pattern line is comment text: kept, with
// no warning.
func TestExportTTPCommentOnPatternLine(t *testing.T) {
	in := "<group name=\"r\">\n{{ a | _start_ | column(\"A\") }} {{ b }} <!-- was {{ c | column(\"C\") }} -->\n</group>"
	want := "<group name=\"r\">\n{{ a | _start_ }} {{ b }} <!-- was {{ c | column(\"C\") }} -->\n</group>"
	got, ws := exportTTP(t, in)
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if len(ws) != 1 || ws[0].Name != "a" {
		t.Fatalf("warnings %v: want one, for a", ws)
	}
}

// The warning names a variable as gottp names it, not as its name part
// is written.
func TestExportTTPWarningNamesVariable(t *testing.T) {
	in := "<group name=\"r\">\n{{ p | _start_ }} {{ ignore(\"\\\\S+\") | column(\"A\") }} {{ default(\"x\") | column(\"B\") }}\n</group>"
	_, ws := exportTTP(t, in)
	var names []string
	for _, w := range ws {
		names = append(names, w.Name)
	}
	if !reflect.DeepEqual(names, []string{"ignore", "default"}) {
		t.Fatalf("names %q", names)
	}
}

// A column() gottp reads no header from fails its line on every input:
// gottp never matched the line, and the export's warning says Python TTP
// will read it.
func TestExportTTPInvalidColumn(t *testing.T) {
	const data = "Port   Name\n1      alpha\n"
	for _, fn := range []string{`column(1)`, `column(name="Name")`, `column("Name", "Port")`, `column()`, `column`, `column(" Name")`} {
		t.Run(fn, func(t *testing.T) {
			in := "<group name=\"r*\">\n{{ port | DIGIT | _start_ }} {{ name | " + fn + " }}\n</group>"
			ct, err := gottp.CompileTemplate(in)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(fmtAny(res), "alpha") {
				t.Fatalf("gottp matched the line: %v", res)
			}
			got, ws := exportTTP(t, in)
			if strings.Contains(got, "column") {
				t.Fatalf("kept: %s", got)
			}
			if len(ws) != 1 || ws[0].Kind != parser.TTPExportColumnInvalid || !strings.Contains(ws[0].Message, "gottp never matched this line: column() has no valid header argument; Python TTP will read it") {
				t.Fatalf("warnings %v", ws)
			}
		})
	}
}

func fmtAny(v any) string { return fmt.Sprint(v) }

// Templates whose side effects run only when they are parsed (outputs,
// inputs, functions) export without running them; an <extend> and an
// include= are not read.
func TestExportTTPSideEffectTemplates(t *testing.T) {
	const grp = "<group name=\"t\">\n{{ a | _start_ | column(\"A\") }} {{ b }}\n</group>\n"
	const exported = "<group name=\"t\">\n{{ a | _start_ }} {{ b }}\n</group>\n"
	for name, tail := range map[string]string{
		"returner terminal":      "<output returner=\"terminal\"/>\n",
		"returner file":          "<output returner=\"file\" url=\"/nonexistent-dir/\" filename=\"x.txt\"/>\n",
		"returner syslog":        "<output returner=\"syslog\" servers=\"192.0.2.1\"/>\n",
		"validate_yangson":       "<output>\nvalidate_yangson=\"yang_mod_dir='/nonexistent-dir/', yang_mod_lib='/nonexistent-dir/lib.json'\"\n</output>\n",
		"input url":              "<input name=\"in\" load=\"python\">\nurl = \"/nonexistent-dir/\"\n</input>\n",
		"lookup include":         "<lookup name=\"l\" include=\"/nonexistent-dir/l.csv\" load=\"csv\"/>\n",
		"vars include":           "<vars include=\"/nonexistent-dir/v.yaml\" load=\"yaml\"/>\n",
		"output include":         "<output include=\"/nonexistent-dir/o.txt\"/>\n",
		"print and dns function": "<group name=\"u\">\nhost {{ h | print | dns }}\n</group>\n",
		"excel output":           "<output format=\"excel\" returner=\"file\" url=\"/nonexistent-dir/\" filename=\"x.xlsx\"/>\n",
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, grp+tail)
			if got != exported+tail {
				t.Fatalf("got\n%s\nwant\n%s", got, exported+tail)
			}
			// And what Python TTP does on the host (#930).
			if c := withoutHost(ws); len(c) != 1 || c[0].Kind != "column" || len(ws) < 2 {
				t.Fatalf("warnings %v", ws)
			}
		})
	}
}

// An <extend> is kept as written, not read: the template's own lines are
// exported, and each <extend> gets a warning naming it.
func TestExportTTPExtend(t *testing.T) {
	in := "<extend template=\"/nonexistent-dir/base.ttp\"/>\n" + "<group name=\"t\">\n{{ a | _start_ | column(\"A\") }} {{ b }}\n<extend template='/nonexistent-dir/inner.ttp'/>\n</group>\n"
	want := "<extend template=\"/nonexistent-dir/base.ttp\"/>\n" + "<group name=\"t\">\n{{ a | _start_ }} {{ b }}\n<extend template='/nonexistent-dir/inner.ttp'/>\n</group>\n"
	got, ws := exportTTP(t, in)
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	var lines []string
	for _, w := range withoutHost(ws) {
		lines = append(lines, w.Kind+" "+w.Name+" "+strings.Fields(w.String())[2])
	}
	wantWs := []string{"extend /nonexistent-dir/base.ttp 1:", "column a 3:", "extend /nonexistent-dir/inner.ttp 4:"}
	if !reflect.DeepEqual(lines, wantWs) {
		t.Fatalf("warnings %q\nwant %q", lines, wantWs)
	}
	// With nothing else to remove the text is byte-identical; the note
	// stays, since the extended template is not checked.
	only := "<extend template=\"/nonexistent-dir/base.ttp\"/>\n"
	got, ws = exportTTP(t, only)
	ws = withoutHost(ws)
	if got != only || len(ws) != 1 || ws[0].Kind != parser.TTPExportExtend {
		t.Fatalf("got %q, warnings %v", got, ws)
	}
}

// Any chain() of a template with an <extend> is refused: the export
// doesn't read the extended template, whose <vars> may define the
// variable with a column(), or redefine one the template's own <vars>
// define (review round 2, F1; round 3, item 1).
func TestExportTTPExtendChainRefused(t *testing.T) {
	for name, in := range map[string]string{
		// Not defined in the template's own <vars>.
		"e1": "<extend template=\"/nonexistent-dir/basevars.ttp\"/>\n<group name=\"t\">\n{{ a | chain(\"v\") }} {{ b }}\n</group>\n",
		// Defined, then the <extend>: its definition is read later and wins.
		"e2": "<vars>v = \"upper\"</vars>\n<extend template=\"/nonexistent-dir/basevars.ttp\"/>\n<group name=\"t\">\n{{ a | chain(\"v\") }} {{ b }}\n</group>\n",
		// The <extend> first: refused all the same (the rule doesn't go by
		// where a definition sits).
		"e2b": "<extend template=\"/nonexistent-dir/basevars.ttp\"/>\n<vars>v = \"upper\"</vars>\n<group name=\"t\">\n{{ a | chain(\"v\") }} {{ b }}\n</group>\n",
		// The chain() in a nested group, of an <extend> inside a group.
		"nested": "<vars>v = \"upper\"</vars>\n<group name=\"t\">\n{{ a }}\n<group name=\"u\">\n{{ c | chain(\"v\") }} {{ d }}\n</group>\n<extend template=\"/nonexistent-dir/inner.ttp\"/>\n</group>\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := parser.ExportTTP([]byte(in))
			if err == nil || !strings.Contains(err.Error(), `chain("v")`) || !strings.Contains(err.Error(), `<extend template="/nonexistent-dir/`) {
				t.Fatalf("err %v", err)
			}
		})
	}
	// No chain(): exported, with the <extend> warning.
	const none = "<vars>v = \"upper\"</vars>\n<extend template=\"/nonexistent-dir/base.ttp\"/>\n<group name=\"t\">\n{{ a | upper }} {{ b | column(\"B\") }}\n</group>\n"
	got, ws := exportTTP(t, none)
	ws = withoutHost(ws)
	if got != strings.Replace(none, ` | column("B")`, "", 1) || len(ws) != 2 || ws[0].Kind != "extend" || ws[1].Kind != "column" {
		t.Fatalf("got\n%s\nwarnings %v", got, ws)
	}
}

// A column() in a <vars> value is kept, with a warning naming the
// variable and its line, so exporting a template other templates extend
// isn't silent (review round 2, F1).
func TestExportTTPColumnInVars(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		line int
	}{
		"on the tag's line": {"<vars>v = \"upper | column(\\\"A\\\")\"</vars>\n", 1},
		"on its own line":   {"<group name=\"t\">\n{{ a }} {{ b }}\n</group>\n<vars>\nw = \"upper\"\nv = \"column('A') | upper\"\n</vars>\n", 6},
		// A list value, read as the engine reads it: each item split on "|".
		"a list": {"<vars>\nw = [\"upper\"]\nv = [\"upper\", \"lower | column('A')\"]\n</vars>\n", 3},
		// A CDATA body's lines count: the definition's own line.
		"in CDATA": {"<vars>\n<![CDATA[\nw = \"upper\"\nv = \"upper | column('A')\"\n]]>\n</vars>\n", 4},
		// A child template's <vars>.
		"a child template's": {"<template>\n<vars>\nv = \"column('Z')\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n</template>\n", 3},
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, tc.in)
			if got != tc.in {
				t.Fatalf("changed:\n%s", got)
			}
			if len(ws) != 1 || ws[0].Kind != parser.TTPExportColumnInVars || ws[0].Name != "v" || ws[0].Line != tc.line {
				t.Fatalf("warnings %+v", ws)
			}
		})
	}
	// A value naming column only as text isn't a call, and neither is a
	// column( the engine's "|" split cuts in two (gottp skips both halves
	// as unknown functions, with a warning, as Python TTP does).
	for _, in := range []string{
		"<vars>v = \"re('column')\"</vars>\n",
		"<vars>v = \"upper | re('column\\\\(x\\\\)')\"</vars>\n",
		"<vars>v = \"upper|column(\\\"A|B\\\")\"</vars>\n",
		"<vars>v = [1, 2]</vars>\n",
	} {
		if _, ws := exportTTP(t, in); len(ws) != 0 {
			t.Fatalf("%s: warnings %+v", in, ws)
		}
	}
}

// A column-in-vars warning sits on the line of the definition in the
// <vars> scope its value came from, one per definition: a child
// <template>'s variable named like the parent's isn't placed on the
// parent's line, and a name both scopes define with a column() gets a
// warning in each (#842).
func TestExportTTPColumnInVarsScopes(t *testing.T) {
	type want struct {
		line   int
		values []string
	}
	for name, tc := range map[string]struct {
		in   string
		want []want
	}{
		// The issue's example: the child's definition, line 6.
		"child named like the parent's": {
			"<vars>\nk = \"upper\"\n</vars>\n<template>\n<vars>\nk = \"column('A')\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n</template>\n",
			[]want{{6, []string{"column('A')"}}},
		},
		// Both scopes with a column(): one warning each, on its own line.
		"both scopes": {
			"<vars>\nk = \"column('A')\"\n</vars>\n<template>\n<vars>\nk = \"upper | column('B')\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n</template>\n",
			[]want{{2, []string{"column('A')"}}, {6, []string{"upper", "column('B')"}}},
		},
		// Sibling child templates, only the second's holding a column().
		"only the second child's": {
			"<template>\n<vars>\nk = \"upper\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n</template>\n<template>\n<vars>\nk = \"column('A')\"\n</vars>\n<group name=\"h\">\n{{ a }} {{ b }}\n</group>\n</template>\n",
			[]want{{11, []string{"column('A')"}}},
		},
		// Two sibling child templates, both with a column().
		"two children": {
			"<template>\n<vars>\nk = \"column('A')\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n</template>\n<template>\n<vars>\nk = \"column('B')\"\n</vars>\n<group name=\"h\">\n{{ a }} {{ b }}\n</group>\n</template>\n",
			[]want{{3, []string{"column('A')"}}, {11, []string{"column('B')"}}},
		},
		// Nested templates: a grandchild's definition on its own line,
		// the root's on its own.
		"nested": {
			"<template>\n<vars>\nk = \"column('A')\"\n</vars>\n<template>\n<vars>\nk = \"upper\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n<template>\n<vars>\nk = \"column('C')\"\n</vars>\n<group name=\"h\">\n{{ a }} {{ b }}\n</group>\n</template>\n</template>\n</template>\n",
			[]want{{3, []string{"column('A')"}}, {14, []string{"column('C')"}}},
		},
		// A later <vars> of the same template redefines the variable: the
		// definition the value comes from.
		"redefined later": {
			"<vars>\nk = \"upper\"\n</vars>\n<vars>\nk = \"column('A')\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n",
			[]want{{5, []string{"column('A')"}}},
		},
		// One redefined without a column() has none.
		"redefined without": {
			"<vars>\nk = \"column('A')\"\n</vars>\n<vars>\nk = \"upper\"\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n",
			nil,
		},
		// <variables> is <vars> too.
		"variables tag": {
			"<variables>\nk = \"column('A')\"\n</variables>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n",
			[]want{{2, []string{"column('A')"}}},
		},
		// A <vars> in a <doc> is documentation: no variable.
		"in a doc": {
			"<doc>\n<vars>\nk = \"column('A')\"\n</vars>\n</doc>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n",
			nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, tc.in)
			if got != tc.in {
				t.Fatalf("changed:\n%s", got)
			}
			if len(ws) != len(tc.want) {
				t.Fatalf("warnings %+v, want %+v", ws, tc.want)
			}
			for i, w := range ws {
				if w.Kind != parser.TTPExportColumnInVars || w.Name != "k" || w.Line != tc.want[i].line || !reflect.DeepEqual(w.Values, tc.want[i].values) {
					t.Fatalf("warning %d: %+v %q, want %+v", i, w, w.Values, tc.want[i])
				}
			}
		})
	}
}

// A name one <vars> body defines twice has the value of its last
// definition, in gottp and in Python TTP 0.10.1 (exec of the body, or
// its YAML read as annotations: a later line replaces an earlier one), so
// the column-in-vars warning sits on that definition's line, not the
// first's; a column() only an earlier, replaced definition has gets none
// (#888).
func TestExportTTPColumnInVarsDuplicate(t *testing.T) {
	group := "<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	type want struct {
		line   int
		values []string
	}
	for name, tc := range map[string]struct {
		in   string
		want []want
	}{
		// The issue's shape: the second definition has the column().
		"the second has it": {
			"<vars>\nk = \"upper\"\nk = \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		// Both have one: the value is the second's, on its line.
		"both have one": {
			"<vars>\nk = \"column('A')\"\nk = \"upper | column('B')\"\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('B')"}}},
		},
		// Only the first, replaced, has one: no warning.
		"only the replaced one": {
			"<vars>\nk = \"column('A')\"\nk = \"upper\"\n</vars>\n" + group,
			nil,
		},
		// Other definitions between them, and the first on the tag's line.
		"on the tag's line first": {
			"<vars>k = \"upper\"\nw = \"lower\"\nk = \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		// A YAML body, "name:" (PyYAML keeps the last of a key, as
		// gottp does).
		"yaml": {
			"<vars load=\"yaml\">\nk: \"upper\"\nk: \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		// <variables> and <v> are <vars> too.
		"variables tag": {
			"<variables>\nk = \"upper\"\nk = \"column('A')\"\n</variables>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		"v tag": {
			"<v>\nk = \"upper\"\nk = \"column('A')\"\n</v>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		// A CDATA body's lines count.
		"in CDATA": {
			"<vars>\n<![CDATA[\nk = \"upper\"\nk = \"column('A')\"\n]]>\n</vars>\n" + group,
			[]want{{4, []string{"column('A')"}}},
		},
		// A list value over several lines.
		"a list over lines": {
			"<vars>\nk = \"upper\"\nk = [\n  \"lower\",\n  \"column('A')\",\n]\nw = \"upper\"\n</vars>\n" + group,
			[]want{{3, []string{"lower", "column('A')"}}},
		},
		// A child template's <vars> is read as its own (#842): the
		// parent's same-named definition gets nothing, the child's
		// second definition the warning.
		"a child template's": {
			"<vars>\nk = \"upper\"\n</vars>\n<template>\n<vars>\nk = \"lower\"\nk = \"column('A')\"\n</vars>\n" + group + "</template>\n",
			[]want{{7, []string{"column('A')"}}},
		},
		// Both scopes with a duplicate and a column() in each: one each.
		"both scopes": {
			"<vars>\nk = \"upper\"\nk = \"column('A')\"\n</vars>\n<template>\n<vars>\nk = \"column('B')\"\nk = \"upper | column('C')\"\n</vars>\n" + group + "</template>\n",
			[]want{{3, []string{"column('A')"}}, {8, []string{"upper", "column('C')"}}},
		},
		// A line of another variable's value that reads like a
		// definition of the name isn't one: the warning stays on the
		// definition the value comes from.
		"a nested key": {
			"<vars load=\"yaml\">\nk: \"column('A')\"\nd:\n  k: 1\n</vars>\n" + group,
			[]want{{2, []string{"column('A')"}}},
		},
		// A nested key or a block scalar's line with the definition's
		// own value isn't the definition either (#894 review).
		"a nested key, same value": {
			"<vars load=\"yaml\">\nk: \"column('A')\"\nd:\n  k: \"column('A')\"\n</vars>\n" + group,
			[]want{{2, []string{"column('A')"}}},
		},
		"a block scalar's line": {
			"<vars load=\"yaml\">\nk: \"column('A')\"\ndoc: |\n  k: \"column('A')\"\n</vars>\n" + group,
			[]want{{2, []string{"column('A')"}}},
		},
		"redefined, then a nested key": {
			"<vars load=\"yaml\">\nk: \"upper\"\nk: \"column('A')\"\nd:\n  k: \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		"between flow mappings": {
			"<vars load=\"yaml\">\nd: {\n  k: upper}\nk: \"column('A')\"\ne: {\n  k: \"column('A')\"}\n</vars>\n" + group,
			[]want{{4, []string{"column('A')"}}},
		},
		// The value comes from another variable's.
		"from another variable": {
			"<vars>\nk = \"upper\"\na = \"column('A')\"\nk = a\n</vars>\n" + group,
			[]want{{4, []string{"column('A')"}}},
		},
		// An indented definition, under an if.
		"under an if": {
			"<vars>\nk = \"upper\"\nif True:\n    k = \"column('A')\"\n</vars>\n" + group,
			[]want{{4, []string{"column('A')"}}},
		},
		// Layouts where no definition line gives the value with the
		// others renamed, or where the live definition isn't a line that
		// reads like one: the warning is on the statement that last sets
		// the name when gottp runs the body (#907).
		"redefined from itself": {
			"<vars>\nk = \"upper\"\nk = k + \" | column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('A')"}}},
		},
		"redefined from itself, then kept": {
			"<vars>\nk = \"upper\"\nk = k + \" | column('A')\"\nk = k\nw = \"lower\"\n</vars>\n" + group,
			[]want{{4, []string{"upper", "column('A')"}}},
		},
		"a later call": {
			"<vars>\nk = \"upper\"\nk = k + \" | column('A')\"\nw = len(k)\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('A')"}}},
		},
		"kept from an earlier one": {
			"<vars>\nk = \"column('A')\"\nk = k\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		"an augmented assignment": {
			"<vars>\nk = \"upper\"\nk += \" | column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('A')"}}},
		},
		"an if on one line": {
			"<vars>\nk = \"upper\"\nif True: k = \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		"after a semicolon": {
			"<vars>\nk = \"upper\"\nw = 1; k = \"column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"column('A')"}}},
		},
		"in CDATA, redefined from itself": {
			"<vars>\n<![CDATA[\nk = \"upper\"\nk = k + \" | column('A')\"\n]]>\n</vars>\n" + group,
			[]want{{4, []string{"upper", "column('A')"}}},
		},
		"load python, an augmented assignment": {
			"<vars load=\"python\">\nk = \"upper\"\nk += \" | column('A')\"\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('A')"}}},
		},
		// A later statement gottp doesn't run may set any name (a
		// call), so running the body can't tell which statement set it
		// last, and with the other lines renamed, none gives the value:
		// the warning, still given, is on the last line that reads like a
		// definition (#907).
		"a later call: the last such line": {
			"<vars>\nk = \"upper\"\nk = k + \" | column('A')\"\nprint(k)\n</vars>\n" + group,
			[]want{{3, []string{"upper", "column('A')"}}},
		},
		// There, a += is no line that reads like a definition: the
		// warning is on the one that does.
		"a later call, an augmented assignment": {
			"<vars>\nk = \"upper\"\nk += \" | column('A')\"\nprint(k)\n</vars>\n" + group,
			[]want{{2, []string{"upper", "column('A')"}}},
		},
		"a later call, kept: the last such line": {
			"<vars>\nk = \"upper\"\nk = k + \" | column('A')\"\nk = k\nprint(k)\n</vars>\n" + group,
			[]want{{4, []string{"upper", "column('A')"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, ws := exportTTP(t, tc.in)
			if got != tc.in {
				t.Fatalf("changed:\n%s", got)
			}
			// Only k's: another variable's is its own (a, "from another
			// variable").
			ws = slices.DeleteFunc(ws, func(w parser.TTPExportWarning) bool { return w.Name != "k" })
			if len(ws) != len(tc.want) {
				t.Fatalf("warnings %+v, want %+v", ws, tc.want)
			}
			for i, w := range ws {
				if w.Kind != parser.TTPExportColumnInVars || w.Name != "k" || w.Line != tc.want[i].line || !reflect.DeepEqual(w.Values, tc.want[i].values) {
					t.Fatalf("warning %d: %+v %q, want %+v", i, w, w.Values, tc.want[i])
				}
			}
		})
	}
}

// The column-in-vars warning's line counts the lines before a <vars>
// body the way the line of the statement in it is counted, and as the
// export's other warnings count lines: by "\n" (#953). A body whose
// lines end in a lone "\r" is one line there, as the whole template is;
// one with CRLF or LF endings has the statement's own line.
func TestExportTTPColumnInVarsLineEnds(t *testing.T) {
	group := "<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	for name, tc := range map[string]struct {
		in   string
		line int
	}{
		"LF":      {"<x/>\n<vars>\nk = 'y'\nk += \" | column('A')\"\n</vars>\n" + group, 4},
		"CRLF":    {"<x/>\r\n<vars>\r\nk = 'y'\r\nk += \" | column('A')\"\r\n</vars>\r\n" + strings.ReplaceAll(group, "\n", "\r\n"), 4},
		"lone CR": {"<vars>\rk = 'y'\rk += \" | column('A')\"\r</vars>\n" + group, 1},
		// Lone CRs in the body, after LF lines above it: the "\n" lines.
		"lone CR after LF lines": {"<x/>\n\n<vars>\rk = 'y'\rk += \" | column('A')\"\r</vars>\n" + group, 3},
		// A mix: the statement after a lone CR is on the line the "\n"s
		// before it give.
		"lone CR inside LF lines": {"<vars>\nk = 'y'\rw = 1\nk += \" | column('A')\"\n</vars>\n" + group, 3},
		// The same in CDATA.
		"lone CR in CDATA": {"<vars><![CDATA[\rk = 'y'\rk += \" | column('A')\"\r]]></vars>\n" + group, 1},
	} {
		t.Run(name, func(t *testing.T) {
			out, ws := exportTTP(t, tc.in)
			if out != tc.in {
				t.Fatalf("changed:\n%q", out)
			}
			ws = slices.DeleteFunc(ws, func(w parser.TTPExportWarning) bool { return w.Name != "k" })
			if len(ws) != 1 || ws[0].Kind != parser.TTPExportColumnInVars || ws[0].Line != tc.line {
				t.Fatalf("warnings %+v, want k at line %d", ws, tc.line)
			}
		})
	}
}

// A template gottp compiles though its XML isn't well formed (a tag
// never closed) keeps every column-in-vars
// warning: when the scoped reading misses a variable the compile has with
// a column(), the export reads every <vars> as one scope (#881 review).
// <variables> and <v> are <vars> there too.
func TestExportTTPColumnInVarsMalformed(t *testing.T) {
	body := "k = \"column('A')\"\n"
	group := "<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	for name, tc := range map[string]struct {
		in   string
		line int
	}{
		"an unclosed tag before":   {"<x>\n<vars>\n" + body + "</vars>\n" + group, 3},
		"a stray unclosed tag":     {"<t>\n<vars>\n" + body + "</vars>\n" + group, 3},
		"one after a group":        {group + "<t>\n<vars>\n" + body + "</vars>\n", 6},
		"<variables> unclosed tag": {"<x>\n<variables>\n" + body + "</variables>\n" + group, 3},
		"<v> unclosed tag":         {"<x>\n<v>\n" + body + "</v>\n" + group, 3},
		// A name the body defines twice: the second definition's line
		// (#888).
		"a duplicate, unclosed tag": {"<x>\n<vars>\nk = \"upper\"\n" + body + "</vars>\n" + group, 4},
		"<v> duplicate":             {"<x>\n<v>\nk = \"upper\"\n" + body + "</v>\n" + group, 4},
		// The statement that last sets it, when the line that reads
		// like a definition isn't it (#907).
		"an augmented assignment": {"<x>\n<vars>\nk = \"\"\nk += \"column('A')\"\n</vars>\n" + group, 4},
		// The first <vars> defines the name twice, never with the value:
		// the next one's definition (#894 review).
		"a later <vars>": {"<x>\n<vars>\nk = \"lower\"\nk = \"upper\"\n</vars>\n<vars>\nk = \"x\"\n" + body + "</vars>\n" + group, 8},
	} {
		t.Run(name, func(t *testing.T) {
			out, ws := exportTTP(t, tc.in)
			if out != tc.in {
				t.Fatalf("changed:\n%s", out)
			}
			if len(ws) != 1 || ws[0].Kind != parser.TTPExportColumnInVars || ws[0].Name != "k" || ws[0].Line != tc.line {
				t.Fatalf("warnings %+v", ws)
			}
		})
	}
}

// A CDATA section's text is template text: a column() there is removed
// like any other (review round 2, F2).
func TestExportTTPCDATA(t *testing.T) {
	in := "<group name=\"t\">\n<![CDATA[{{ a | column(\"A\") }} {{ b }}]]>\n</group>\n"
	want := "<group name=\"t\">\n<![CDATA[{{ a }} {{ b }}]]>\n</group>\n"
	got, ws := exportTTP(t, in)
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if len(ws) != 1 || ws[0].Kind != "column" || ws[0].Line != 2 || ws[0].Name != "a" {
		t.Fatalf("warnings %+v", ws)
	}
	// A comment inside a CDATA section is text too; one outside is kept.
	in = "<group name=\"t\">\n<![CDATA[{{ a | column(\"A\") }} <!-- {{ b }} -->]]> <!-- {{ c | column(\"C\") }} -->\n</group>\n"
	got, ws = exportTTP(t, in)
	if got != strings.Replace(in, `{{ a | column("A") }}`, "{{ a }}", 1) || len(ws) != 1 {
		t.Fatalf("got\n%s\nwarnings %+v", got, ws)
	}
}

// Same-named sibling groups whose lines column() told apart (Generate's
// pinned table, one group per line, #838) get one template-level
// warning: Python TTP reads a row with each of them. Groups of other
// names, a lone group, and same-named groups with no column() get none.
func TestExportTTPColumnGroups(t *testing.T) {
	split := "<group void=\"\">\nNAME RX TX STATE {{ _start_ }}\n</group>\n" +
		"<group name=\"names*\">\n{{ name | _start_ | column(\"NAME\") }} {{ tx | DIGIT | column(\"TX\") }} {{ state | column(\"STATE\") }}\n</group>\n" +
		"<group name=\"names*\">\n{{ name | _start_ | column(\"NAME\") }} {{ rx | DIGIT | column(\"RX\") }} {{ state | column(\"STATE\") }}\n</group>\n"
	groupsOf := func(ws []parser.TTPExportWarning) []parser.TTPExportWarning {
		return slices.DeleteFunc(slices.Clone(ws), func(w parser.TTPExportWarning) bool { return w.Kind != parser.TTPExportColumnGroups })
	}
	_, ws := exportTTP(t, split)
	got := groupsOf(ws)
	if len(got) != 1 || got[0].Line != 4 || got[0].Name != "names*" || !reflect.DeepEqual(got[0].Values, []string{"names*"}) {
		t.Fatalf("column-groups warnings %+v", got)
	}
	if want := `template line 4: groups of the same name ("names*") had their lines told apart by the removed column(): Python TTP reads a row with every line that matches it, so it will return such rows more than once, with values under another column's name`; got[0].String() != want {
		t.Fatalf("got %s\nwant %s", got[0], want)
	}
	// Nested: siblings under one parent.
	nested := "<group name=\"top\">\nT {{ t | _start_ }}\n" +
		"<group name=\"r*\">\n{{ a | _start_ | column(\"A\") }}\n</group>\n" +
		"<group name=\"r*\">\n{{ b | _start_ | column(\"B\") }}\n</group>\n</group>\n"
	if _, ws := exportTTP(t, nested); len(groupsOf(ws)) != 1 || groupsOf(ws)[0].Line != 3 {
		t.Fatalf("nested: %+v", groupsOf(ws))
	}
	for name, in := range map[string]string{
		"one group":    "<group name=\"r*\">\n{{ a | _start_ | column(\"A\") }}\n{{ b | _start_ | column(\"B\") }}\n</group>\n",
		"other names":  "<group name=\"r*\">\n{{ a | _start_ | column(\"A\") }}\n</group>\n<group name=\"s*\">\n{{ b | _start_ | column(\"B\") }}\n</group>\n",
		"no column":    "<group name=\"r*\">\n{{ a | _start_ }}\n</group>\n<group name=\"r*\">\n{{ b | _start_ }} x\n</group>\n",
		"not siblings": "<group name=\"p\">\nP {{ p | _start_ }}\n<group name=\"r*\">\n{{ a | _start_ | column(\"A\") }}\n</group>\n</group>\n<group name=\"r*\">\n{{ b | _start_ | column(\"B\") }}\n</group>\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, ws := exportTTP(t, in); len(groupsOf(ws)) != 0 {
				t.Fatalf("warned: %+v", groupsOf(ws))
			}
		})
	}
}
