package parser_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// Version 4 of the template allowlist (#561): legend lookups and named
// regexes in <vars>.

const generatedV4 = "  generator: heuristic\n  allowlist_version: 4\n"

// A route table with its legend, as `show ip route` prints it.
const routeSample = `Codes: L - local, C - connected, S - static, R - RIP
       IA - OSPF inter area, + - replicated route
C        192.0.2.0/24 is directly connected, Gi0/0
L        192.0.2.1/32 is directly connected, Gi0/0
`

const routeLegend = `<group void="">
Codes: L - local, C - connected, S - static, R - RIP {{ _start_ }}
       IA - OSPF inter area, + - replicated route {{ _start_ }}
</group>
`

const routeRow = `<group name="routes*">
{{ code | re("[A-Z]+") | lookup("route_codes", add_field="protocol") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}
</group>
`

func routeLookup(table string) string {
	return "<lookup name=\"route_codes\" load=\"python\">\n" + table + "\n</lookup>\n"
}

// routeTemplate is the legend lookup template with the given table and
// data row.
func routeTemplate(table, row string) string { return routeLookup(table) + routeLegend + row }

func wantBreach(t *testing.T, res *parser.Gate1Result, mention string) {
	t.Helper()
	fs := wantFail(t, res, parser.RuleAllowlist)
	for _, f := range fs {
		if strings.Contains(f.Message, mention) {
			return
		}
	}
	t.Errorf("no allowlist failure mentions %q:\n%s", mention, describe(fs))
}

func TestGate1V4LegendLookup(t *testing.T) {
	samples := map[string]string{"r1": routeSample}
	full := `{"L": "local", "C": "connected", "S": "static", "R": "RIP", "IA": "OSPF inter area", "+": "replicated route"}`
	t.Run("every pair in an ignored legend line", func(t *testing.T) {
		res := gate1(t, generatedV4, routeTemplate(full, routeRow), samples)
		wantPass(t, res)
		if len(res.Warnings) > 0 {
			t.Errorf("warnings: %s", describe(res.Warnings))
		}
	})
	t.Run("json table", func(t *testing.T) {
		tmpl := strings.Replace(routeTemplate(`{"C": "connected", "L": "local"}`, routeRow), `load="python"`, `load="json"`, 1)
		wantPass(t, gate1(t, generatedV4, tmpl, samples))
	})
	t.Run("each pair in one sample or the other", func(t *testing.T) {
		other := strings.Replace(routeSample, "S - static", "B - BGP", 1)
		legend := routeLegend + "<group void=\"\">\nCodes: L - local, C - connected, B - BGP, R - RIP {{ _start_ }}\n</group>\n"
		tmpl := routeLookup(`{"S": "static", "B": "BGP"}`) + legend + routeRow
		wantPass(t, gate1(t, generatedV4, tmpl, map[string]string{"r1": routeSample, "r2": other}))
	})
	breaches := map[string]struct{ table, row, mention string }{
		"invented pair":          {`{"C": "connected", "B": "BGP"}`, routeRow, `"B" -> "BGP"`},
		"mistyped meaning":       {`{"C": "connected", "S": "statik"}`, routeRow, `"S" -> "statik"`},
		"truncated meaning":      {`{"C": "connect"}`, routeRow, `"C" -> "connect"`},
		"meaning of another key": {`{"C": "local"}`, routeRow, `"C" -> "local"`},
		"key with a space":       {`{"C x": "connected"}`, routeRow, "one word"},
		"nested table":           {`{"C": {"name": "connected"}}`, routeRow, "not text"},
		"number value":           {`{"C": 1}`, routeRow, "not text"},
		"empty table":            {`{}`, routeRow, "empty"},
		"replacing lookup":       {`{"C": "connected"}`, strings.Replace(routeRow, `, add_field="protocol"`, "", 1), "replaces the captured code"},
		"unquoted add_field":     {`{"C": "connected"}`, strings.Replace(routeRow, `add_field="protocol"`, `add_field=protocol`, 1), "quoted field name"},
		"dotted add_field":       {`{"C": "connected"}`, strings.Replace(routeRow, `"protocol"`, `"a.b"`, 1), "quoted field name"},
		"other keyword":          {`{"C": "connected"}`, strings.Replace(routeRow, `"route_codes", add_field="protocol"`, `"route_codes", add_field="protocol", group="x"`, 1), "group="},
		"template= lookup":       {`{"C": "connected"}`, strings.Replace(routeRow, `"route_codes", add_field`, `template="t", add_field`, 1), `lookup("NAME", add_field="FIELD")`},
		"unknown table":          {`{"C": "connected"}`, strings.Replace(routeRow, `"route_codes"`, `"codes"`, 1), `"codes" names no <lookup>`},
		"rlookup is not lookup":  {`{"C": "connected"}`, strings.Replace(routeRow, "| lookup(", "| rlookup(", 1), "rlookup is not on the template allowlist"},
		"unquoted table":         {`{"C": "connected"}`, strings.Replace(routeRow, `"route_codes"`, `route_codes`, 1), "one quoted <lookup> name"},
		"dotted table path":      {`{"C": "connected"}`, strings.Replace(routeRow, `"route_codes"`, `"route_codes.x"`, 1), "names no <lookup>"},
	}
	for name, c := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			wantBreach(t, gate1(t, generatedV4, routeTemplate(c.table, c.row), samples), c.mention)
		})
	}
	t.Run("lookup in a void group", func(t *testing.T) {
		// Gate 1's ignore-pattern rule fails it before the allowlist.
		tmpl := routeTemplate(`{"C": "connected"}`, routeRow+"<group void=\"\">\n{{ x | lookup(\"route_codes\", add_field=\"p\") }}\n</group>\n")
		wantFail(t, gate1(t, generatedV4, tmpl, samples), parser.RuleIgnorePattern)
	})
	t.Run("breach pair only on a line a data group matched", func(t *testing.T) {
		tmpl := routeTemplate(`{"C": "connected", "X": "extra"}`, routeRow+"<group name=\"notes\">\nNote: {{ note | ORPHRASE }}\n</group>\n")
		wantBreach(t, gate1(t, generatedV4, tmpl, map[string]string{"r1": routeSample + "Note: X - extra\n"}), `"X" -> "extra"`)
	})
	t.Run("breach lookup attributes", func(t *testing.T) {
		for attr, mention := range map[string]string{`load="yaml"`: `load="yaml"`, `load="python" key="x"`: "key=", `load="python" include="x.txt"`: "include="} {
			tmpl := strings.Replace(routeTemplate(`{"C": "connected"}`, routeRow), `load="python"`, attr, 1)
			ct := gateParser(t, generatedV4, tmpl, samples)
			res, err := ct.Gate1()
			if err != nil {
				t.Fatal(err)
			}
			if res.Passed {
				t.Errorf("%s: gate 1 passed", attr)
				continue
			}
			found := false
			for _, f := range res.Failures {
				found = found || strings.Contains(f.Message, mention)
			}
			if !found && !slices.Contains(rules(res.Failures), parser.RuleCompile) {
				t.Errorf("%s: no failure mentions %q:\n%s", attr, mention, describe(res.Failures))
			}
		}
	})
	t.Run("human-made: breaches are warnings", func(t *testing.T) {
		res := gate1(t, humanMade, routeTemplate(`{"C": "connected", "B": "BGP"}`, routeRow), samples)
		wantPass(t, res)
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0].Message, `"B" -> "BGP"`) || res.AllowlistVersion != parser.LatestAllowlistVersion() {
			t.Errorf("version %d, warnings %s", res.AllowlistVersion, describe(res.Warnings))
		}
	})
	t.Run("report lines", func(t *testing.T) {
		res := gate1(t, generatedV4, routeTemplate(`{"C": "connected", "B": "BGP"}`, routeRow), samples)
		fs := wantFail(t, res, parser.RuleAllowlist)
		if fs[0].TemplateLine != 1 || !strings.HasPrefix(fs[0].TemplateText, "<lookup") {
			t.Errorf("reported at %d %q", fs[0].TemplateLine, fs[0].TemplateText)
		}
	})
}

// The legend pair match, case by case (gate 1 reads it from ignored
// lines).
func TestGate1V4LegendPairForms(t *testing.T) {
	cases := []struct {
		legend, table string
		ok            bool
	}{
		{"Codes: C - connected, L - local", `{"C": "connected", "L": "local"}`, true},
		{"Codes: C - connected   L - local", `{"C": "connected", "L": "local"}`, true},
		{"Codes: C - connected; L - local", `{"C": "connected", "L": "local"}`, true},
		{"Codes: C  -  connected  L - local", `{"C": "connected", "L": "local"}`, true},
		{"Codes: C  -  connected L - local", `{"C": "connected", "L": "local"}`, false},
		{"Codes: C-connected, L - local", `{"C": "connected"}`, false},
		{"Codes: C - connected route, L - local", `{"C": "connected"}`, false},
		{"Codes: XC - connected, L - local", `{"C": "connected"}`, false},
		{"Codes: C - connected, L - local", `{"c": "connected"}`, false},
		// A meaning ends where the legend's entry ends (#570 review).
		{"Codes: C - connected route - x, L - local", `{"C": "connected", "L": "local"}`, false},
		{"Codes: C - connected route - x, L - local", `{"C": "connected route - x", "L": "local"}`, true},
		{"Codes: C - connected, L - local", `{"C": "connected, L - local"}`, false},
		{"Codes: S - Switch - Layer 2, L - local", `{"S": "Switch - Layer 2", "L": "local"}`, true},
		{"Codes: S - Switch - Layer 2, L - local", `{"S": "Switch"}`, false},
		{"Flags:  U - in use      N - not in use, no aggregation", `{"U": "in use", "N": "not in use, no aggregation"}`, true},
		{"Flags:  U - in use      N - not in use, no aggregation", `{"N": "not in use"}`, false},
		{"        I - stand-alone s - suspended", `{"I": "stand-alone"}`, false},
		{"Codes: C - connected, L - local,", `{"L": "local"}`, true},
		{"Codes: C - connected; L - local", `{"C": "connected"}`, true},
		{"Codes: C - connected L - local", `{"C": "connected"}`, false},
	}
	for _, c := range cases {
		tmpl := routeLookup(c.table) + "<group void=\"\">\n" + c.legend + " {{ _start_ }}\n</group>\n" + routeRow
		res := gate1(t, generatedV4, tmpl, map[string]string{"s": c.legend + "\nC        192.0.2.0/24 is directly connected, Gi0/0\n"})
		if res.Passed != c.ok {
			t.Errorf("%q with %s: passed %v, want %v:\n%s", c.legend, c.table, res.Passed, c.ok, describe(res.Failures))
		}
	}
}

const stateSample = `Gi0/0 is up
Gi0/1 is administratively down
Gi0/2 is down
`

func stateTemplate(vars, row string) string {
	return "<vars>\n" + vars + "\n</vars>\n<group name=\"interfaces*\">\n" + row + "\n</group>\n"
}

const stateRow = `{{ name | re("Gi\\S+") }} is {{ state | re("STATE") }}`

func TestGate1V4NamedRegexes(t *testing.T) {
	samples := map[string]string{"s": stateSample}
	t.Run("regex with alternation", func(t *testing.T) {
		res := gate1(t, generatedV4, stateTemplate(`STATE = "up|down|administratively down"`, stateRow), samples)
		wantPass(t, res)
		if len(res.Warnings) > 0 {
			t.Errorf("warnings: %s", describe(res.Warnings))
		}
	})
	t.Run("load=python", func(t *testing.T) {
		tmpl := strings.Replace(stateTemplate(`STATE = "up|down|administratively down"`, stateRow), "<vars>", `<vars load="python">`, 1)
		wantPass(t, gate1(t, generatedV4, tmpl, samples))
	})
	t.Run("a value the regex doesn't list fails loudly", func(t *testing.T) {
		res := gate1(t, generatedV4, stateTemplate(`STATE = "up|down"`, stateRow), samples)
		wantFail(t, res, parser.RuleUnmatchedLine)
	})
	breaches := map[string]struct{ vars, row, mention string }{
		"constant number":            {"STATE = \"up|down|administratively down\"\nMTU = 1500", stateRow, "constant"},
		"constant list":              {"STATE = \"up|down|administratively down\"\nL = [\"a\"]", stateRow, "constant"},
		"unused string":              {"STATE = \"up|down|administratively down\"\nSITE = \"lab\"", stateRow, `never used as re("SITE")`},
		"getter":                     {"STATE = \"up|down|administratively down\"\nhost = \"gethostname\"", stateRow, "getter"},
		"time getter":                {"STATE = \"up|down|administratively down\"\nnow = \"get_time\"", stateRow, "getter"},
		"var read by exclude":        {"STATE = \"up|down|administratively down\"\nX = \"Gi0/9\"", stateRow + "\n{{ name | exclude(\"X\") }} is {{ state | re(\"STATE\") }} {{ x | re(\"X\") }}", "reads a <vars> variable"},
		"pattern name":               {`WORD = "up|down|administratively down"`, `{{ name | re("Gi\\S+") }} is {{ state | re("WORD") }}`, "pattern or function name"},
		"go-only unicode class":      {`STATE = "\\pL+(?: \\pL+)?"`, stateRow, "does not compile in both"},
		"go-only end of text":        {`STATE = "(?:up|down|administratively down)\\z"`, stateRow, "does not compile in both"},
		"go-only named group":        {`STATE = "(?<s>up|down|administratively down)"`, stateRow, "named group"},
		"global flag mid-line":       {`STATE = "(?i)up|down|administratively down"`, stateRow, "does not compile in both"},
		"python-only lookahead":      {`STATE = "(?=[a-z])(?:up|down|administratively down)"`, stateRow, ""},
		"var used as a pattern name": {`STATE = "up|down|administratively down"`, `{{ name | re("Gi\\S+") }} is {{ state | STATE }}`, "STATE is not on the template allowlist"},
	}
	for name, c := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			res := gate1(t, generatedV4, stateTemplate(c.vars, c.row), samples)
			if c.mention == "" {
				// RE2 can't run it: the template doesn't compile in gottp.
				wantFail(t, res, parser.RuleCompile)
				return
			}
			wantBreach(t, res, c.mention)
		})
	}
	t.Run("breach ignore reads a var", func(t *testing.T) {
		tmpl := "<vars>\nSTATE = \"up|down|administratively down\"\nSEP = \"-+\"\n</vars>\n<group void=\"\">\n{{ ignore(\"SEP\") }}\n</group>\n<group name=\"interfaces*\">\n" + stateRow + "\n</group>\n"
		wantBreach(t, gate1(t, generatedV4, tmpl, map[string]string{"s": "-----\n" + stateSample}), "reads a <vars> variable")
	})
	t.Run("breach named vars", func(t *testing.T) {
		tmpl := `<vars name="info">` + "\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"interfaces*\">\n" + stateRow + "\n</group>\n"
		wantBreach(t, gate1(t, generatedV4, tmpl, samples), "adds its variables to the results")
	})
	t.Run("breach vars load=yaml", func(t *testing.T) {
		tmpl := `<vars load="yaml">` + "\nSTATE: \"up|down|administratively down\"\n</vars>\n<group name=\"interfaces*\">\n" + stateRow + "\n</group>\n"
		wantBreach(t, gate1(t, generatedV4, tmpl, samples), `load="yaml"`)
	})
	t.Run("breach set reads a var", func(t *testing.T) {
		wantBreach(t, gate1(t, generatedV4, stateTemplate("STATE = \"up|down|administratively down\"", stateRow+"\n{{ name }} {{ x | set(\"STATE\") }}"), samples), "set")
	})
}

// Templates accepted under versions 1 to 3 keep their verdicts: lookups
// and vars stay outside them.
func TestGate1V4OlderVersionsUnchanged(t *testing.T) {
	route := routeTemplate(`{"L": "local", "C": "connected"}`, routeRow)
	state := stateTemplate(`STATE = "up|down|administratively down"`, stateRow)
	for _, prov := range []string{generatedV1, generatedV2, "  generator: heuristic\n  allowlist_version: 3\n"} {
		res := gate1(t, prov, route, map[string]string{"r": routeSample})
		wantBreach(t, res, "<lookup>")
		wantBreach(t, res, "lookup is not on the template allowlist")
		wantBreach(t, gate1(t, prov, state, map[string]string{"s": stateSample}), "<vars>")
	}
	v3, _ := parser.TemplateAllowlist(3)
	v4, err := parser.TemplateAllowlist(4)
	if err != nil {
		t.Fatal(err)
	}
	w := *v4
	w.Version, w.Description = v3.Version, v3.Description
	w.Tags = slices.DeleteFunc(slices.Clone(w.Tags), func(s string) bool { return s == "lookup" || s == "vars" || s == "doc" })
	w.TagConditions = nil
	w.Functions = slices.DeleteFunc(slices.Clone(w.Functions), func(s string) bool { return s == "lookup" })
	w.Conditions = maps.Clone(w.Conditions)
	delete(w.Conditions, "lookup")
	if !reflect.DeepEqual(&w, v3) {
		t.Errorf("v4 is more than v3 plus lookup, vars and doc:\n%+v\n%+v", &w, v3)
	}
	if v4.TagConditions["lookup"] != "sample-legend" || v4.TagConditions["vars"] != "named-regexes" || v4.Conditions["lookup"] != "add-field" || v4.TagConditions["doc"] != "top-of-template" {
		t.Errorf("v4 conditions: tags %v, functions %v", v4.TagConditions, v4.Conditions)
	}
}

// Review of #570, round 1.
func TestGate1V4AddFieldNames(t *testing.T) {
	samples := map[string]string{"r1": routeSample}
	full := `{"L": "local", "C": "connected"}`
	row := func(field string) string {
		return strings.Replace(routeRow, `add_field="protocol"`, `add_field="`+field+`"`, 1)
	}
	for field, mention := range map[string]string{
		// TTP adds the field after the capture's value: add_field naming
		// the capture itself replaces the code with its meaning.
		"code":      "a variable of the group",
		"prefix":    "a variable of the group",
		"interface": "a variable of the group",
		"_line_":    "reserved",
		"_meaning":  "reserved",
	} {
		t.Run(field, func(t *testing.T) {
			wantBreach(t, gate1(t, generatedV4, routeTemplate(full, row(field)), samples), mention)
		})
	}
	t.Run("a child group's name", func(t *testing.T) {
		r := strings.Replace(row("hops"), "</group>", "<group name=\"hops\">\n via {{ hop | IP }}\n</group>\n</group>", 1)
		wantBreach(t, gate1(t, generatedV4, routeTemplate(full, r), samples), "a group of the group")
	})
	t.Run("a variable of another group is fine", func(t *testing.T) {
		r := row("note") + "<group name=\"notes\">\nNote: {{ note | ORPHRASE }}\n</group>\n"
		wantPass(t, gate1(t, generatedV4, routeTemplate(full, r), samples))
	})
}

func TestGate1V4NamedGroupsAndXML(t *testing.T) {
	samples := map[string]string{"s": stateSample}
	breaches := map[string]struct{ vars, row, mention string }{
		"named group in vars":           {`STATE = "(?P&lt;extra&gt;up)|down|administratively down"`, stateRow, "named group"},
		"named group reusing a capture": {`STATE = "(?P&lt;name&gt;up)|down|administratively down"`, stateRow, "named group"},
		"go named group in vars":        {`STATE = "(?&lt;s&gt;up)|down|administratively down"`, stateRow, "named group"},
		"named group in inline re":      {`STATE = "up|down|administratively down"`, stateRow + "\n{{ name | re(\"Gi\\\\S+\") }} was {{ old | re(\"(?P&lt;w&gt;[a-z]+)\") }}", "named group"},
		"raw < in vars":                 {`STATE = "up|down|administratively down|<3"`, stateRow, "raw <"},
		"raw < in inline re":            {`STATE = "up|down|administratively down"`, stateRow + "\n{{ name | re(\"Gi\\\\S+\") }} was {{ old | re(\"[a-z<]+\") }}", "raw <"},
		"var read through a group name": {`STATE = "up|down|administratively down"`, stateRow, "group attribute"},
	}
	for name, c := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			tmpl := stateTemplate(c.vars, c.row)
			if strings.Contains(name, "group name") {
				tmpl = strings.Replace(tmpl, `name="interfaces*"`, `name="{{ STATE }}*"`, 1)
			}
			wantBreach(t, gate1(t, generatedV4, tmpl, samples), c.mention)
		})
	}
	t.Run("lookbehind is no named group", func(t *testing.T) {
		res := gate1(t, generatedV4, stateTemplate(`STATE = "up|down|administratively down"`, stateRow+"\n{{ name | re(\"Gi\\\\S+\") }} was {{ old | re(\"(?&lt;=x)y\") }}"), samples)
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "named group") {
				t.Errorf("lookbehind read as a named group: %s", f.Message)
			}
		}
	})
	t.Run("raw > is fine", func(t *testing.T) {
		wantPass(t, gate1(t, generatedV4, stateTemplate(`STATE = "up|down|administratively down|->"`, stateRow), samples))
	})
	t.Run("v3 keeps its verdict on an inline named group", func(t *testing.T) {
		v3 := "  generator: heuristic\n  allowlist_version: 3\n"
		row := "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | re(\"(?P&lt;st&gt;[a-z]+(?: [a-z]+)?)\") }}\n</group>\n"
		res := gate1(t, v3, row, samples)
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "named group") || strings.Contains(f.Message, "raw <") {
				t.Errorf("v3 got a v4 rule: %s", f.Message)
			}
		}
	})
}

// An empty or comment-only <vars> keeps its version 1-3 verdict: no
// breach (it holds no variable).
func TestGate1V4EmptyVarsUnderV3(t *testing.T) {
	v3 := "  generator: heuristic\n  allowlist_version: 3\n"
	row := "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE }}\n</group>\n"
	for _, vars := range []string{"<vars>\n</vars>\n", "<vars>\n# nothing\n</vars>\n"} {
		wantPass(t, gate1(t, v3, vars+row, map[string]string{"s": stateSample}))
	}
}

// Review of #570, round 2.

// A raw & that starts no XML entity breaks Python TTP's parse of the
// whole template, as a raw < does.
func TestGate1V4RawAmpersand(t *testing.T) {
	samples := map[string]string{"s": stateSample}
	inline := func(re string) string {
		return stateRow + "\n{{ name | re(\"Gi\\\\S+\") }} was {{ old | re(\"" + re + "\") }}"
	}
	for name, c := range map[string]struct{ vars, row string }{
		"raw & in vars":         {`STATE = "up|down|administratively down|a&b"`, stateRow},
		"raw & in inline re":    {`STATE = "up|down|administratively down"`, inline("a&b")},
		"unknown entity":        {`STATE = "up|down|administratively down"`, inline("a&foo;b")},
		"unterminated entity":   {`STATE = "up|down|administratively down|a&amp"`, stateRow},
		"& at the end of vars":  {`STATE = "up|down|administratively down|&"`, stateRow},
		"bad numeric reference": {`STATE = "up|down|administratively down|&#x;"`, stateRow},
	} {
		t.Run("breach "+name, func(t *testing.T) {
			wantBreach(t, gate1(t, generatedV4, stateTemplate(c.vars, c.row), samples), "raw &")
		})
	}
	for name, c := range map[string]struct{ vars, row string }{
		"&amp; in vars":       {`STATE = "up|down|administratively down|a&amp;b"`, stateRow},
		"&#38; in inline re":  {`STATE = "up|down|administratively down"`, inline("a&#38;b")},
		"&#x26; in inline re": {`STATE = "up|down|administratively down"`, inline("a&#x26;b")},
	} {
		t.Run(name, func(t *testing.T) {
			res := gate1(t, generatedV4, stateTemplate(c.vars, c.row), samples)
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "raw &") {
					t.Errorf("an entity read as a raw &: %s", f.Message)
				}
			}
		})
	}
	t.Run("v3 keeps its verdict", func(t *testing.T) {
		v3 := "  generator: heuristic\n  allowlist_version: 3\n"
		row := "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | re(\"a&b\") }}\n</group>\n"
		for _, f := range gate1(t, v3, row, samples).Failures {
			if strings.Contains(f.Message, "raw &") {
				t.Errorf("v3 got a v4 rule: %s", f.Message)
			}
		}
	})
}

// TTP merges a group named "_" into its parent's record, so its variables
// are the parent's keys: add_field may not name one.
func TestGate1V4AddFieldUnderscoreChild(t *testing.T) {
	samples := map[string]string{"r1": routeSample + " via 198.51.100.1\n"}
	full := `{"L": "local", "C": "connected"}`
	row := strings.Replace(routeRow, `add_field="protocol"`, `add_field="det"`, 1)
	for name, child := range map[string]string{
		"_ child's variable":        "<group name=\"_\">\n via {{ det | IP }}\n</group>\n",
		"nested _ child's variable": "<group name=\"_\">\n<group name=\"_\">\n via {{ det | IP }}\n</group>\n</group>\n",
		"_ child's group":           "<group name=\"_\">\n<group name=\"det\">\n via {{ hop | IP }}\n</group>\n</group>\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := strings.Replace(row, "</group>", child+"</group>", 1)
			wantBreach(t, gate1(t, generatedV4, routeTemplate(full, r), samples), `add_field="det"`)
		})
	}
	t.Run("a named child's variable is fine", func(t *testing.T) {
		r := strings.Replace(row, "</group>", "<group name=\"next\">\n via {{ det | IP }}\n</group>\n</group>", 1)
		for _, f := range gate1(t, generatedV4, routeTemplate(full, r), samples).Failures {
			if strings.Contains(f.Message, `add_field="det"`) {
				t.Errorf("a named child's variable read as the group's: %s", f.Message)
			}
		}
	})
}

// A meaning may not hold what reads as the next entry: a tab, or
// "<sep> KEY - " / "<sep> TWO WORDS - " after a , or ; (#570 review 2).
func TestGate1V4LegendSwallowedEntry(t *testing.T) {
	cases := []struct {
		legend, table string
		ok            bool
	}{
		{"Codes: B - BGP, B I - iBGP, B E - eBGP, O - OSPF", `{"B": "BGP, B I - iBGP, B E - eBGP"}`, false},
		{"Codes: B - BGP, B I - iBGP, B E - eBGP, O - OSPF", `{"O": "OSPF"}`, true},
		{"Codes: C-LST - Cluster List, LL Nexthop - Link Local Nexthop", `{"C-LST": "Cluster List, LL Nexthop - Link Local Nexthop"}`, false},
		{"Codes: L - local\tC - connected", `{"L": "local\tC - connected"}`, false},
		{"Codes: L - local; S E - static, C - connected", `{"L": "local; S E - static"}`, false},
		{"Codes: L - local; S E - static, C - connected", `{"C": "connected"}`, true},
		// Not entries: a phrase of three or more words, or no separator.
		{"Flags:  U - in use      N - not in use, no aggregation", `{"N": "not in use, no aggregation"}`, true},
		{"Codes: S - Switch - Layer 2, L - local", `{"S": "Switch - Layer 2"}`, true},
		{"Codes: P - per-hop, see below - long, L - local", `{"P": "per-hop, see below - long"}`, false},
		{"Codes: P - per-hop, see the note - long, L - local", `{"P": "per-hop, see the note - long"}`, true},
	}
	for _, c := range cases {
		tmpl := routeLookup(c.table) + "<group void=\"\">\n" + c.legend + " {{ _start_ }}\n</group>\n" + routeRow
		res := gate1(t, generatedV4, tmpl, map[string]string{"s": c.legend + "\nC        192.0.2.0/24 is directly connected, Gi0/0\n"})
		if res.Passed != c.ok {
			t.Errorf("%q with %s: passed %v, want %v:\n%s", c.legend, c.table, res.Passed, c.ok, describe(res.Failures))
		}
	}
}

func TestGate1V4AddFieldUnderscorePath(t *testing.T) {
	samples := map[string]string{"r1": routeSample + " via 198.51.100.1\n"}
	row := strings.Replace(routeRow, `add_field="protocol"`, `add_field="det"`, 1)
	r := strings.Replace(row, "</group>", "<group name=\"_.det\">\n via {{ hop | IP }}\n</group>\n</group>", 1)
	wantBreach(t, gate1(t, generatedV4, routeTemplate(`{"L": "local", "C": "connected"}`, r), samples), "a group of the group")
}

// Review of #570, round 3.

// A lookup() in a "_" group adds its field to the record "_" merges
// into: the nearest ancestor not named "_". add_field may not name a key
// of that record: the ancestor's variables and groups, and those of all
// its "_" descendants (Python TTP 0.10.1 gives prefix "local" for the
// first case).
func TestGate1V4AddFieldFromUnderscoreChild(t *testing.T) {
	samples := map[string]string{"s": routeSample + " via 198.51.100.1 L\n"}
	lk := routeLookup(`{"L": "local", "C": "connected"}`) + routeLegend
	parent := "<group name=\"routes*\">\n{{ code | re(\"[A-Z]+\") }} {{ prefix | PREFIX }} is directly connected, {{ interface }}\n"
	child := func(field string) string {
		return " via {{ hop | IP }} {{ c2 | re(\"[A-Z]\") | lookup(\"route_codes\", add_field=\"" + field + "\") }}\n"
	}
	for name, c := range map[string]struct{ tmpl, field string }{
		"parent's variable":                 {parent + "<group name=\"_\">\n" + child("prefix") + "</group>\n</group>\n", "prefix"},
		"parent's variable from a _*":       {parent + "<group name=\"_*\">\n" + child("interface") + "</group>\n</group>\n", "interface"},
		"parent's variable from a nested _": {parent + "<group name=\"_\">\n<group name=\"_\">\n" + child("code") + "</group>\n</group>\n</group>\n", "code"},
		"sibling _'s variable":              {parent + "<group name=\"_\">\n" + child("note") + "</group>\n<group name=\"_\">\n Note {{ note }}\n</group>\n</group>\n", "note"},
		"parent's group":                    {parent + "<group name=\"_\">\n" + child("hops") + "</group>\n<group name=\"hops\">\n Hop {{ h }}\n</group>\n</group>\n", "hops"},
	} {
		t.Run(name, func(t *testing.T) {
			wantBreach(t, gate1(t, generatedV4, lk+c.tmpl, samples), `add_field="`+c.field+`"`)
		})
	}
	t.Run("a new field is fine", func(t *testing.T) {
		tmpl := lk + parent + "<group name=\"_\">\n" + child("meaning") + "</group>\n</group>\n"
		for _, f := range gate1(t, generatedV4, tmpl, samples).Failures {
			if strings.Contains(f.Message, "add_field") {
				t.Errorf("a new field refused: %s", f.Message)
			}
		}
	})
	t.Run("a named ancestor's variable is fine", func(t *testing.T) {
		tmpl := lk + parent + "<group name=\"next\">\n" + child("prefix") + "</group>\n</group>\n"
		for _, f := range gate1(t, generatedV4, tmpl, samples).Failures {
			if strings.Contains(f.Message, "add_field") {
				t.Errorf("a named child's record read as its parent's: %s", f.Message)
			}
		}
	})
}

// xmlBreakCases are templates whose only possible XML defect is a raw
// "<", "&", "]]>" or character, or a character reference, anywhere
// outside comments and CDATA. broken says whether Python's XML parser
// (which TTP reads a template with) rejects it.
var xmlBreakCases = []struct {
	name, tmpl string
	broken     bool
}{
	{"text line &", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"interfaces*\">\nR&D " + stateRow + "\n</group>\n", true},
	{"text line &amp;", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"interfaces*\">\nR&amp;D " + stateRow + "\n</group>\n", false},
	{"void legend &", routeLookup(`{"L": "local", "C": "connected"}`) + "<group void=\"\">\nCodes: L - local, C - connected, R&D - x {{ _start_ }}\n</group>\n" + routeRow, true},
	{"group attribute &", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"a&b*\">\n" + stateRow + "\n</group>\n", true},
	{"group attribute <", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"a<b*\">\n" + stateRow + "\n</group>\n", true},
	{"group attribute &amp;", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"a&amp;b*\">\n" + stateRow + "\n</group>\n", false},
	{"doc &", "<doc>\nR&D\n</doc>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"& after </vars>", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars> & \n<group name=\"interfaces*\">\n" + stateRow + "\n</group>\n", true},
	{"< before a letter inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a<b\") }}"), true},
	{"< before a letter in vars", stateTemplate(`STATE = "up|down|administratively down|a<b"`, stateRow), true},
	{"text line <", "<vars>\nSTATE = \"up|down|administratively down\"\n</vars>\n<group name=\"interfaces*\">\n<3 " + stateRow + "\n</group>\n", true},
	{"&#99999999; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#99999999;b\") }}"), true},
	{"&#xD800; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#xD800;b\") }}"), true},
	{"&#xFFFE; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#xFFFE;b\") }}"), true},
	{"&#x110000; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#x110000;b\") }}"), true},
	{"&#0; in vars", stateTemplate(`STATE = "up|down|administratively down|a&#0;b"`, stateRow), true},
	{"&#x1; in vars", stateTemplate(`STATE = "up|down|administratively down|a&#x1;b"`, stateRow), true},
	{"&#XA; in vars", stateTemplate(`STATE = "up|down|administratively down|a&#XA;b"`, stateRow), true},
	{"&#x9; in vars", stateTemplate(`STATE = "up|down|administratively down|a&#x9;b"`, stateRow), false},
	{"&#x1F600; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#x1F600;b\") }}"), false},
	{"&#0065; inline", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"a&#0065;b\") }}"), false},
	{"raw control character", stateTemplate(`STATE = "up|down|administratively down"`, "\x01"+stateRow), true},
	{"]]> in a line", stateTemplate(`STATE = "up|down|administratively down"`, stateRow+" {{ x | re(\"[]]>\") }}"), true},
	{"& in a comment", "<!-- R&D <notes> -->\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), false},
	{"& in CDATA", "<vars><![CDATA[\nSTATE = \"up|down|administratively down|a&b<c\"\n]]></vars>\n<group name=\"interfaces*\">\n" + stateRow + "\n</group>\n", false},
	{"> in a line", stateTemplate(`STATE = "up|down|administratively down|->"`, stateRow), false},
	{"processing instruction", "<?note R&D?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), false},
	// #577: an XML declaration, and characters XML doesn't allow inside
	// a comment, a processing instruction or CDATA.
	{"XML declaration", "<?xml version=\"1.0\"?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"XML declaration with encoding", "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"PI named xml:", "<?xml:foo a?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"xml processing instruction, upper case", "<?XML foo?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"xml processing instruction, mixed case, no data", "<?xMl?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"xml-stylesheet processing instruction", "<?xml-stylesheet href=\"a\"?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), false},
	{"xmlx processing instruction", "<?xmlx a?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), false},
	{"control character in a comment", "<!-- a\x01b -->\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"U+FFFE in a comment", "<!-- a\uFFFEb -->\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"control character in a processing instruction", "<?x a\x0Bb ?>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"control character in CDATA", "<doc><![CDATA[a\x01b]]></doc>\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), true},
	{"tab, U+FFFD and U+1F600 in a comment", "<!-- a\tb \uFFFD \U0001F600 -->\n" + stateTemplate(`STATE = "up|down|administratively down"`, stateRow), false},
}

// Under version 4, a raw "<", "&", "]]>" or character, or a character
// reference XML doesn't allow, anywhere in the template but a comment or
// CDATA breaks Python TTP's XML parse of the template. (gottp's own XML
// reading already refuses a raw character XML doesn't allow and "]]>".)
func TestGate1V4XMLText(t *testing.T) {
	samples := map[string]string{"s": stateSample + "R&D Gi0/0 is up\n"}
	for _, c := range xmlBreakCases {
		t.Run(c.name, func(t *testing.T) {
			res := gate1(t, generatedV4, c.tmpl, samples)
			got := false
			for _, f := range res.Failures {
				// gottp's own XML reading refuses some (rule compile).
				if strings.Contains(f.Message, "breaks Python TTP's XML parse") || f.Rule == parser.RuleCompile {
					got = true
				}
			}
			if got != c.broken {
				t.Errorf("XML breach %v, want %v:\n%s", got, c.broken, describe(res.Failures))
			}
		})
	}
	t.Run("v3 keeps its verdict", func(t *testing.T) {
		v3 := "  generator: heuristic\n  allowlist_version: 3\n"
		row := "<group name=\"interfaces*\">\nR&D {{ name | re(\"Gi\\\\S+\") }} is {{ state | re(\"a&#xD800;b\") }}\n</group>\n"
		for _, f := range gate1(t, v3, row, samples).Failures {
			if strings.Contains(f.Message, "breaks Python TTP's XML parse") {
				t.Errorf("v3 got a v4 rule: %s", f.Message)
			}
		}
	})
}

// TestGate1V4XMLTextDifferential checks xmlBreakCases' broken against
// Python's XML parser, reading each template as TTP does (with
// GOTTP_PYTHON).
func TestGate1V4XMLTextDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	script := `import json, sys
import xml.etree.ElementTree as ET
out = []
for t in json.load(sys.stdin):
    try:
        ET.XML("<template>\n{}\n</template>".format(t))
        out.append(False)
    except ET.ParseError:
        out.append(True)
print(json.dumps(out))
`
	var tmpls []string
	for _, c := range xmlBreakCases {
		tmpls = append(tmpls, c.tmpl)
	}
	in, _ := json.Marshal(tmpls)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var broken []bool
	if err := json.Unmarshal(out, &broken); err != nil {
		t.Fatalf("python output %q: %v", out, err)
	}
	for i, c := range xmlBreakCases {
		if broken[i] != c.broken {
			t.Errorf("%s: Python's XML parser rejects it: %v, the case says %v", c.name, broken[i], c.broken)
		}
	}
}

// A meaning holding two or more blanks then "KEY - " holds the next
// entry, as legendEntries reads it.
func TestGate1V4LegendSwallowedAfterBlanks(t *testing.T) {
	legend := "Codes: L - local  S E - static, C - connected"
	tmpl := routeLookup(`{"L": "local  S E - static"}`) + "<group void=\"\">\n" + legend + " {{ _start_ }}\n</group>\n" + routeRow
	res := gate1(t, generatedV4, tmpl, map[string]string{"s": legend + "\nC        192.0.2.0/24 is directly connected, Gi0/0\n"})
	wantBreach(t, res, "next entry")
}

// pythonTTP runs Python TTP 0.10.1 (GOTTP_PYTHON) with script, which reads
// the JSON of in from stdin and prints JSON into out.
func pythonTTP(t *testing.T, script string, in, out any) {
	t.Helper()
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	b, _ := json.Marshal(in)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(b)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	res, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	if err := json.Unmarshal(res, out); err != nil {
		t.Fatalf("python output %q: %v", res, err)
	}
}

// xmlBreach reports whether gate 1 refused the template as breaking
// Python TTP's XML parse (or gottp couldn't compile it).
func xmlBreach(res *parser.Gate1Result) bool {
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "breaks Python TTP's XML parse") || f.Rule == parser.RuleCompile {
			return true
		}
	}
	return false
}

// #577 items 1 and 2: gate 1 refuses a template iff Python TTP itself (not
// just its XML parser) can't load it. The one deliberate difference: a
// declaration before a <template> root, which TTP loads and gate 1 still
// refuses.
func TestGate1V4XMLGapsAgreeWithTTP(t *testing.T) {
	body := stateTemplate(`STATE = "up|down|administratively down"`, stateRow)
	cases := []struct {
		name, tmpl string
		refuse     bool // gate 1's verdict
	}{
		{"declaration", "<?xml version=\"1.0\"?>\n" + body, true},
		{"declaration, upper case", "<?XML foo?>\n" + body, true},
		{"xml-stylesheet", "<?xml-stylesheet href=\"a\"?>\n" + body, false},
		{"control character in a comment", "<!-- a\x01b -->\n" + body, true},
		{"U+FFFE in a comment", "<!-- a\uFFFEb -->\n" + body, true},
		{"control character in a processing instruction", "<?x a\x0Bb ?>\n" + body, true},
		{"tab and U+FFFD in a comment", "<!-- a\tb \uFFFD -->\n" + body, false},
		{"declaration before a <template> root", "<?xml version=\"1.0\"?>\n<template>\n" + body + "</template>\n", true},
	}
	const deliberate = "declaration before a <template> root"
	script := `import json, sys, logging
logging.disable(logging.CRITICAL)
from ttp import ttp
out = []
for t in json.load(sys.stdin):
    try:
        p = ttp(data="Gi0/0 is up\n", template=t)
        p.parse()
        out.append(True)
    except Exception:
        out.append(False)
print(json.dumps(out))
`
	var tmpls []string
	for _, c := range cases {
		tmpls = append(tmpls, c.tmpl)
	}
	var loads []bool
	pythonTTP(t, script, tmpls, &loads)
	samples := map[string]string{"s": stateSample}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := xmlBreach(gate1(t, generatedV4, c.tmpl, samples))
			if got != c.refuse {
				t.Errorf("gate 1 refuses it: %v, want %v", got, c.refuse)
			}
			if agree := got == !loads[i]; agree == (c.name == deliberate) {
				t.Errorf("Python TTP loads it: %v; gate 1 refuses it: %v (deliberate difference: %v)", loads[i], got, c.name == deliberate)
			}
		})
	}
	t.Run("v3 keeps its verdict", func(t *testing.T) {
		v3 := "  generator: heuristic\n  allowlist_version: 3\n"
		row := "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | re(\"up|down\") }}\n</group>\n"
		for _, pre := range []string{"<?xml version=\"1.0\"?>\n", "<!-- a\x01b -->\n", "<?x a\x0Bb ?>\n"} {
			for _, f := range gate1(t, v3, pre+row, samples).Failures {
				if strings.Contains(f.Message, "breaks Python TTP's XML parse") {
					t.Errorf("v3 got a v4 rule for %q: %s", pre, f.Message)
				}
			}
		}
	})
}

// #577 item 3: a top-level "_" group's results merge into the results'
// top level, with every other top-level group's. add_field may not name
// a key there. Python TTP decides which cases collide: the field
// collides iff the results differ from the same template's with the
// field renamed to a new name (then renamed back).
func TestGate1V4AddFieldTopLevelUnderscoreAgreesWithTTP(t *testing.T) {
	const legend = "Codes: L - local, C - connected"
	lk := "<lookup name=\"t\" load=\"python\">\n{\"L\": \"local\", \"C\": \"connected\"}\n</lookup>\n<group void=\"\">\n" + legend + " {{ _start_ }}\n</group>\n"
	row := func(field string) string {
		return "{{ code | re(\"[A-Z]\") | lookup(\"t\", add_field=\"" + field + "\") }} {{ prefix | PREFIX }} is up\n"
	}
	data := legend + "\nC 192.0.2.0/24 is up\n via 198.51.100.1 L\n"
	cases := []struct{ name, field, tmpl string }{
		{"two top-level _, the other's variable", "hop", "<group name=\"_\">\n" + row("hop") + "</group>\n<group name=\"_\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"two top-level _, a new field", "pm", "<group name=\"_\">\n" + row("pm") + "</group>\n<group name=\"_\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"top-level _, a top-level group's name", "routes", "<group name=\"_\">\n" + row("routes") + "</group>\n<group name=\"routes\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"top-level _, a top-level list group's name", "routes", "<group name=\"_\">\n" + row("routes") + "</group>\n<group name=\"routes*\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"top-level _, a variable of a named top-level group", "hop", "<group name=\"_\">\n" + row("hop") + "</group>\n<group name=\"r\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"top-level _, its own variable", "prefix", "<group name=\"_\">\n" + row("prefix") + "</group>\n"},
		{"top-level _ in a _, the other top-level _'s variable", "hop", "<group name=\"_\">\n{{ x | re(\"Codes:\") }} {{ y | ORPHRASE }}\n<group name=\"_\">\n" + row("hop") + "</group>\n</group>\n<group name=\"_\">\n via {{ hop }} {{ c2 }}\n</group>\n"},
		{"top-level _, a variable of the <template> wrapper's other _", "hop", "<template>\n<group name=\"_\">\n" + row("hop") + "</group>\n<group name=\"_\">\n via {{ hop }} {{ c2 }}\n</group>\n</template>\n"},
	}
	script := `import json, sys, logging
logging.disable(logging.CRITICAL)
from ttp import ttp
def run(t, d):
    p = ttp(data=d, template=t)
    p.parse()
    return p.result()[0][0]
out = []
for c in json.load(sys.stdin):
    got = run(c["tmpl"], c["data"])
    fresh = run(c["tmpl"].replace('add_field="%s"' % c["field"], 'add_field="zzfresh"'), c["data"])
    if c["field"] in fresh:
        out.append(True)
        continue
    fresh[c["field"]] = fresh.pop("zzfresh")
    out.append(got != fresh)
print(json.dumps(out))
`
	var in []map[string]string
	for _, c := range cases {
		in = append(in, map[string]string{"tmpl": lk + c.tmpl, "field": c.field, "data": data})
	}
	var collides []bool
	pythonTTP(t, script, in, &collides)
	samples := map[string]string{"s": data}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refused := false
			for _, f := range gate1(t, generatedV4, lk+c.tmpl, samples).Failures {
				if strings.Contains(f.Message, `add_field="`+c.field+`"`) {
					refused = true
					t.Log(f.Message)
				}
			}
			if refused != collides[i] {
				t.Errorf("gate 1 refuses add_field=%q: %v; in Python TTP it collides: %v", c.field, refused, collides[i])
			}
		})
	}
}

// #577 item 4: a raw < in a {{ ... }} is reported as that variable's, on
// its line.
func TestGate1V4RawLessThanInVariable(t *testing.T) {
	tmpl := "<group name=\"g\">\n{{ a | re(\"x<y\") }} z\n</group>\n"
	res := gate1(t, generatedV4, tmpl, map[string]string{"s": "xy z\n"})
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "breaks Python TTP's XML parse") {
			if !strings.Contains(f.Message, `{{ a | re("x<y") }} has a raw <`) || f.TemplateLine != 2 {
				t.Errorf("line %d: %s", f.TemplateLine, f.Message)
			}
			if strings.Contains(f.Message, "attribute value") {
				t.Errorf("read as an attribute value: %s", f.Message)
			}
			return
		}
	}
	t.Errorf("no XML breach:\n%s", describe(res.Failures))
}
