package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// exportTTP runs parser.ExportTTP and fails the test on an error.
func exportTTP(t *testing.T, tmpl string) (string, []parser.TTPExportWarning) {
	t.Helper()
	out, ws, err := parser.ExportTTP([]byte(tmpl))
	if err != nil {
		t.Fatalf("ExportTTP: %v\ntemplate:\n%s", err, tmpl)
	}
	// Idempotent: the export of an export is itself, with no warning.
	again, ws2, err := parser.ExportTTP(out)
	if err != nil {
		t.Fatalf("ExportTTP of the export: %v\n%s", err, out)
	}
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
			warnings: []parser.TTPExportWarning{{Line: 2, Kind: "column", Name: "x", Values: []string{"column"},
				Message: `variable x: removed column; Python TTP won't check that its value sits under that column's header`}},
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
			if got != in || len(ws) != 0 {
				t.Fatalf("changed:\n%q\nto\n%q\nwarnings %v", in, got, ws)
			}
		})
	}
}

func TestExportTTPStripsYANG(t *testing.T) {
	in := "<group name=\"ifs\" yang=\"m:/interfaces/interface\" method=\"table\">\n{{ p | _start_ }} {{ st | column(\"Status\") }}\n" +
		"<group name=\"ip\"\n  yang='m:/interfaces/interface/ip'>\n  ip {{ ip }}\n</group>\n</group>\n<group name=\"other\">\n{{ x | _start_ }}\n</group>"
	want := "<group name=\"ifs\" method=\"table\">\n{{ p | _start_ }} {{ st }}\n" +
		"<group name=\"ip\">\n  ip {{ ip }}\n</group>\n</group>\n<group name=\"other\">\n{{ x | _start_ }}\n</group>"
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
		"doesn't compile": {"<group name=\"r\">\n{{ x | column(\"A\") }}\n<group>", "doesn't compile"},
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
