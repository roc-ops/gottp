package parser_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// Version 5 of the template allowlist (#836): column("HDR"), under the
// ignored-header-text condition.

const generatedV5 = "  generator: heuristic\n  allowlist_version: 5\n"

const portSample = `Port      Speed  Age (sec)  State
eth0      1000   12         up
eth1      100    7          down
`

const portHeader = `<group void="">
Port      Speed  Age (sec)  State {{ _start_ }}
</group>
`

const portRow = `<group name="ports*">
{{ port | column("Port") }} {{ speed | DIGIT | column("Speed") }} {{ age | DIGIT | column("Age (sec)") }} {{ state | column("State") }}
</group>
`

func TestGate1V5Column(t *testing.T) {
	samples := map[string]string{"s1": portSample}
	t.Run("headers in an ignored line", func(t *testing.T) {
		res := gate1(t, generatedV5, portHeader+portRow, samples)
		wantPass(t, res)
		if res.AllowlistVersion != 5 || len(res.Warnings) > 0 {
			t.Errorf("version %d, warnings: %s", res.AllowlistVersion, describe(res.Warnings))
		}
	})
	t.Run("a header in one sample's ignored line", func(t *testing.T) {
		other := strings.Replace(portSample, "eth0", "eth7", 1)
		wantPass(t, gate1(t, generatedV5, portHeader+portRow, map[string]string{"s1": portSample, "s2": other}))
	})
	t.Run("a header in no ignored line", func(t *testing.T) {
		tmpl := portHeader + strings.Replace(portRow, `column("State")`, `column("Status")`, 1)
		wantBreach(t, gate1(t, generatedV5, tmpl, samples), `column("Status") is allowed only to name a header a void group ignores`)
	})
	t.Run("a header no void group ignores", func(t *testing.T) {
		// The header line is read by no void group: its text is in no
		// ignored line, though it is in the sample.
		res := gate1(t, generatedV5, portRow, samples)
		wantBreach(t, res, `column("Port") is allowed only to name a header a void group ignores`)
	})
	breaches := map[string]struct{ row, mention string }{
		"unquoted":        {`{{ port | column(Port) }} {{ speed | DIGIT }} {{ age | DIGIT }} {{ state }}`, "column needs one quoted header text argument"},
		"two arguments":   {`{{ port | column("Port", "Speed") }} {{ speed | DIGIT }} {{ age | DIGIT }} {{ state }}`, "column needs one quoted header text argument"},
		"a double space":  {`{{ port | column("Port  Speed") }} {{ speed | DIGIT }} {{ age | DIGIT }} {{ state }}`, "column needs one quoted header text argument"},
		"an outer space":  {`{{ port | column(" Port") }} {{ speed | DIGIT }} {{ age | DIGIT }} {{ state }}`, "column needs one quoted header text argument"},
		"an empty header": {`{{ port | column("") }} {{ speed | DIGIT }} {{ age | DIGIT }} {{ state }}`, "column needs one quoted header text argument"},
	}
	for name, c := range breaches {
		t.Run(name, func(t *testing.T) {
			tmpl := portHeader + "<group name=\"ports*\">\n" + c.row + "\n</group>\n"
			wantBreach(t, gate1(t, generatedV5, tmpl, samples), c.mention)
		})
	}
	t.Run("in a void group", func(t *testing.T) {
		tmpl := strings.Replace(portHeader, "State {{ _start_ }}", "{{ state | _start_ | column(\"State\") }}", 1) + portRow
		wantBreach(t, gate1(t, generatedV5, tmpl, samples), "column is allowed only on a data-group variable")
	})
	t.Run("a breach under version 4", func(t *testing.T) {
		res := gate1(t, generatedV4, portHeader+portRow, samples)
		wantBreach(t, res, "column is not on the template allowlist")
		if res.AllowlistVersion != 4 {
			t.Errorf("version %d, want 4", res.AllowlistVersion)
		}
	})
	t.Run("a sample with no header line", func(t *testing.T) {
		// Rows with no header line above them fail the check: they
		// are unmatched lines, not quietly read.
		noHeader := strings.SplitN(portSample, "\n", 2)[1]
		res := gate1(t, generatedV5, portHeader+portRow, map[string]string{"s1": portSample, "s2": noHeader})
		fs := wantFail(t, res, parser.RuleUnmatchedLine)
		var lines []int
		for _, f := range fs {
			if f.Sample != "s2" {
				t.Errorf("unmatched line in %s", f.Sample)
			}
			lines = append(lines, f.Lines...)
		}
		if !reflect.DeepEqual(lines, []int{1, 2}) {
			t.Errorf("want s2 lines 1 and 2 unmatched, got:\n%s", describe(fs))
		}
	})
	t.Run("a shifted value", func(t *testing.T) {
		// eth1's speed sits under Age (sec): the row fails, so the line
		// is unmatched.
		shifted := portSample + "eth2             10   9          up\n"
		fs := wantFail(t, gate1(t, generatedV5, portHeader+portRow, map[string]string{"s1": shifted}), parser.RuleUnmatchedLine)
		if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{4}) {
			t.Errorf("want s1 line 4 unmatched, got:\n%s", describe(fs))
		}
	})
}

// Version 5 is version 4 plus column, under ignored-header-text.
func TestAllowlistV5IsV4PlusColumn(t *testing.T) {
	v4, err := parser.TemplateAllowlist(4)
	if err != nil {
		t.Fatal(err)
	}
	v5, err := parser.TemplateAllowlist(5)
	if err != nil {
		t.Fatal(err)
	}
	if v5.Conditions["column"] != "ignored-header-text" {
		t.Errorf("v5 column condition %q", v5.Conditions["column"])
	}
	w := *v5
	w.Version, w.Description = v4.Version, v4.Description
	w.Functions = slices.DeleteFunc(slices.Clone(w.Functions), func(f string) bool { return f == "column" })
	w.Conditions = maps.Clone(w.Conditions)
	delete(w.Conditions, "column")
	if !reflect.DeepEqual(&w, v4) {
		t.Errorf("v5 is more than v4 plus column:\n%+v\n%+v", &w, v4)
	}
}

// TestGate1ColumnHeaderWithPipe (#844): column() whose header holds "|"
// is dropped (the "|" splits the chain), and gate 1 reports the compile
// warning that says so as a compile failure, which the editor shows.
func TestGate1ColumnHeaderWithPipe(t *testing.T) {
	tmpl := "<group name=\"r*\">\n{{ port }} {{ rx | column(\"Rx|Tx\") }}\n</group>\n"
	res := gate1(t, humanMade, tmpl, map[string]string{"s1": "Port  Rx|Tx\neth0  12\n"})
	found := false
	for _, f := range wantFail(t, res, parser.RuleCompile) {
		if strings.Contains(f.Message, `column() is dropped because its header "Rx|Tx" contains "|"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("no compile failure names the dropped column():\n%s", describe(res.Failures))
	}
}
