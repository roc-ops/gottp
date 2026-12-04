package parser_test

import (
	"maps"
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
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0].Message, `"B" -> "BGP"`) || res.AllowlistVersion != 4 {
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
	w.Tags = slices.DeleteFunc(slices.Clone(w.Tags), func(s string) bool { return s == "lookup" || s == "vars" })
	w.TagConditions = nil
	w.Functions = slices.DeleteFunc(slices.Clone(w.Functions), func(s string) bool { return s == "lookup" })
	w.Conditions = maps.Clone(w.Conditions)
	delete(w.Conditions, "lookup")
	if !reflect.DeepEqual(&w, v3) {
		t.Errorf("v4 is more than v3 plus lookup and vars:\n%+v\n%+v", &w, v3)
	}
	if v4.TagConditions["lookup"] != "sample-legend" || v4.TagConditions["vars"] != "named-regexes" || v4.Conditions["lookup"] != "add-field" {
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
