package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// The column-in-vars check reads each variable's final value as Python
// TTP 0.10.1 runs the <vars> body (#904): an assignment in a triple-quoted
// string or a dead if block is no definition, and +=, ;, a \ continuation
// and a conditional expression give the value Python gives.
func TestExportTTPColumnInVarsPythonShapes(t *testing.T) {
	group := "<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	for name, tc := range map[string]struct {
		vars   string
		values []string // nil: no warning
	}{
		"triple-quoted string hides a later k": {"k = \"column('A')\"\ndoc = \"\"\"\nk = \"upper\"\n\"\"\"\n", []string{"column('A')"}},
		"triple-quoted string hides a column":  {"k = \"upper\"\ndoc = \"\"\"\nk = \"column('A')\"\n\"\"\"\n", nil},
		"same-line triple quotes":              {"k = \"column('A')\"\ndoc = \"\"\"k = 'upper'\"\"\"\n", []string{"column('A')"}},
		"dict value in triple quotes":          {"k = \"column('A')\"\nd = {\"x\": \"\"\"\nk = 'upper'\n\"\"\"}\n", []string{"column('A')"}},
		"if False keeps the column":            {"k = \"column('A')\"\nif False:\n    k = \"upper\"\n", []string{"column('A')"}},
		"if False hides a column":              {"k = \"upper\"\nif False:\n    k = \"column('A')\"\n", nil},
		"+= adds a column":                     {"k = \"upper | \"\nk += \"column('A')\"\n", []string{"upper", "column('A')"}},
		"; on one line":                        {"k = \"upper\"; k = \"column('A')\"\n", []string{"column('A')"}},
		"; on one line, column replaced":       {"k = \"column('A')\"; k = \"upper\"\n", nil},
		"\\ continuation":                      {"k = \"upper | \" \\\n    \"column('A')\"\n", []string{"upper", "column('A')"}},
		"conditional expression":               {"k = \"upper\" if False else \"column('A')\"\n", []string{"column('A')"}},
		"conditional expression, no column":    {"k = \"column('A')\" if False else \"upper\"\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			in := "<vars>\n" + tc.vars + "</vars>\n" + group
			_, ws := exportTTP(t, in)
			var got []parser.TTPExportWarning
			for _, w := range ws {
				if w.Kind == parser.TTPExportColumnInVars && w.Name == "k" {
					got = append(got, w)
				}
			}
			if tc.values == nil {
				if len(got) != 0 {
					t.Fatalf("warnings %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0].Values, tc.values) {
				t.Fatalf("warnings %+v, want one with %q", ws, tc.values)
			}
		})
	}
}

// A <vars> statement gottp doesn't run (a for loop, an if whose condition
// it can't evaluate) may give a variable a column() gottp doesn't see: a
// chain() of that variable fails the export, and with no chain() a
// statement holding column is a column-in-vars warning (#904).
func TestExportTTPVarsNotRun(t *testing.T) {
	loop := "k = \"upper\"\nfor i in [1]:\n    k = \"column('A')\"\n"
	in := "<vars>\n" + loop + "</vars>\n<group name=\"g\">\n{{ a | chain(\"k\") }} {{ b }}\n</group>\n"
	if _, _, err := parser.ExportTTP([]byte(in)); err == nil || !strings.Contains(err.Error(), `chain("k")`) || !strings.Contains(err.Error(), "doesn't run the <vars> statement") {
		t.Fatalf("err = %v, want the chain() refused", err)
	}
	// A chain() of a variable it doesn't set exports.
	other := "<vars>\nj = \"upper\"\n" + loop + "</vars>\n<group name=\"g\">\n{{ a | chain(\"j\") }} {{ b }}\n</group>\n"
	if _, _, err := parser.ExportTTP([]byte(other)); err != nil {
		t.Fatalf("chain of another variable: %v", err)
	}
	// No chain(): a warning on the statement's line.
	plain := "<vars>\n" + loop + "</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	_, ws := exportTTP(t, plain)
	if !hasKind(ws, parser.TTPExportPythonCode) {
		t.Fatalf("no python-code warning: %+v", ws)
	}
	ws = withoutHost(ws)
	if len(ws) != 1 || ws[0].Kind != parser.TTPExportColumnInVars || ws[0].Line != 3 || !strings.Contains(ws[0].Message, "doesn't run the <vars> statement") {
		t.Fatalf("warnings %+v", ws)
	}
	// A statement gottp doesn't run with no column in it: no column
	// warning, only that Python TTP runs it as code (#930).
	quiet := "<vars>\nk = 1\nfor i in [1]:\n    k = 2\n</vars>\n<group name=\"g\">\n{{ a }} {{ b }}\n</group>\n"
	if _, ws := exportTTP(t, quiet); len(withoutHost(ws)) != 0 || !hasKind(ws, parser.TTPExportPythonCode) {
		t.Fatalf("warnings %+v, want none", ws)
	}
}

// Review r928a: a chain() of a variable a statement gottp doesn't run may
// set is refused at export, when the statement sets it with := (in an
// assignment's value or on its own), or a chained assignment gottp reads
// as text sets it, or a call may set any variable.
func TestExportTTPVarsNotRunReview928a(t *testing.T) {
	for name, vars := range map[string]string{
		"walrus in a value":   "x = (b := \"colu\" + \"mn('A')\")\n",
		"walrus statement":    "b = 'upper'\n(b := \"column('A')\")\n",
		"chained, as text":    "m = b = upper\n",
		"chained, first name": "b = m = upper\n",
		"method call alias":   "l = []\nb = l\nl.append(\"column('A')\")\n",
	} {
		t.Run(name, func(t *testing.T) {
			in := "<vars>\n" + vars + "</vars>\n<group name=\"g\">\n{{ a | chain(\"b\") }} {{ c }}\n</group>\n"
			_, _, err := parser.ExportTTP([]byte(in))
			if err == nil || !strings.Contains(err.Error(), `chain("b")`) {
				t.Fatalf("err = %v, want the chain() refused", err)
			}
		})
	}
}

// TestExportTTPVarsNotRunReview928b: a name set from a value gottp can't
// tell (read from a name a skipped statement may set, or read as text) is
// unread too: a chain() of it fails the export (review r928b of #928).
func TestExportTTPVarsNotRunReview928b(t *testing.T) {
	loop := "m = \"upper\"\nfor i in [1]:\n    m = \"col\" + \"umn(\\\"A\\\")\"\n"
	for name, c := range map[string]struct{ vars, chained string }{
		"read from a skipped name": {loop + "k = m\n", "k"},
		"conditional":              {loop + "k = upper if 0 else m\n", "k"},
		"chained, first":           {loop + "k = n = m\n", "k"},
		"chained, second":          {loop + "k = n = m\n", "n"},
		"condition":                {loop + "k = \"a\" if m else \"b\"\n", "k"},
		"read from text":           {"m = upper\nk = m\n", "k"},
		"+=":                       {loop + "k = \"\"\nk += m\n", "k"},
		"list += alias":            {loop + "k = []\nj = k\nk += [m]\n", "j"},
		"def in an if":             {"if 1 == 1:\n    def f(): pass\n", "k"},
	} {
		t.Run(name, func(t *testing.T) {
			in := "<vars>\n" + c.vars + "</vars>\n<group name=\"g\">\n{{ a | chain(\"" + c.chained + "\") }} {{ b }}\n</group>\n"
			_, _, err := parser.ExportTTP([]byte(in))
			if err == nil || !strings.Contains(err.Error(), `chain("`+c.chained+`")`) {
				t.Fatalf("err = %v, want the chain() refused", err)
			}
		})
	}
}
