package parser_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// Provenance blocks for gate 1 fixtures.
const (
	generatedV2 = "  generator: model\n  model_id: example-model\n  allowlist_version: 2\n"
	generatedV1 = "  generator: heuristic\n  allowlist_version: 1\n"
	humanMade   = "  generator: human\n"
	modelEdited = "  generator: model\n  allowlist_version: 2\n  human_edited: true\n"
)

// gateParser builds a standalone parser folder from a provenance block, a
// template and samples (name -> text), and loads it.
func gateParser(t *testing.T, provenance, tmpl string, samples map[string]string) *parser.Parser {
	t.Helper()
	var m strings.Builder
	m.WriteString("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n")
	m.WriteString(provenance)
	fsys := fstest.MapFS{"template.ttp": {Data: []byte(tmpl)}}
	if len(samples) > 0 {
		m.WriteString("samples:\n")
		names := make([]string, 0, len(samples))
		for name := range samples {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(&m, "  %s:\n    software_version: 1.2(3)A\n    version_source: asserted\n", name)
			fsys["samples/"+name+".txt"] = &fstest.MapFile{Data: []byte(samples[name])}
		}
	}
	fsys["manifest.yaml"] = &fstest.MapFile{Data: []byte(m.String())}
	p, err := parser.Load(fsys, ".")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return p
}

func gate1(t *testing.T, provenance, tmpl string, samples map[string]string) *parser.Gate1Result {
	t.Helper()
	res, err := gateParser(t, provenance, tmpl, samples).Gate1()
	if err != nil {
		t.Fatalf("Gate1: %v", err)
	}
	return res
}

func rules(fs []parser.Failure) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return out
}

func describe(fs []parser.Failure) string {
	b, _ := json.MarshalIndent(fs, "", "  ")
	return string(b)
}

func wantPass(t *testing.T, res *parser.Gate1Result) {
	t.Helper()
	if !res.Passed || len(res.Failures) > 0 {
		t.Fatalf("want pass, got failures:\n%s", describe(res.Failures))
	}
}

// wantFail checks that gate 1 failed with rule among its failures, and
// returns the failures with that rule.
func wantFail(t *testing.T, res *parser.Gate1Result, rule string) []parser.Failure {
	t.Helper()
	if res.Passed {
		t.Fatalf("want a %s failure, gate 1 passed (warnings: %s)", rule, describe(res.Warnings))
	}
	var out []parser.Failure
	for _, f := range res.Failures {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		t.Fatalf("want a %s failure, got:\n%s", rule, describe(res.Failures))
	}
	return out
}

// A table with a header line, as `show ip interface brief` prints it.
const tableSample = `Interface              IP-Address      OK? Method Status    Protocol
GigabitEthernet0/0     192.0.2.1       YES manual up        up
GigabitEthernet0/1     198.51.100.7    YES NVRAM  down      down

`

const voidHeader = `<group void="">
Interface              IP-Address      OK? Method Status    Protocol {{ _start_ }}
</group>
`

// The data row's first variable is a plain word, so without exclude it
// matches the header line too.
const tableExclude = voidHeader + `<group name="interfaces*">
{{ interface | exclude("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>
`

const tableNoExclude = voidHeader + `<group name="interfaces*">
{{ interface }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>
`

// ip is typed, so the data row can't match the header line.
const tableTyped = voidHeader + `<group name="interfaces*">
{{ interface }} {{ ip | IP }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>
`

func TestGate1PassesACleanGeneratedTemplate(t *testing.T) {
	res := gate1(t, generatedV2, tableTyped, map[string]string{"edge-1": tableSample})
	wantPass(t, res)
	if res.AllowlistVersion != 2 {
		t.Errorf("AllowlistVersion = %d, want 2", res.AllowlistVersion)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("unexpected warnings:\n%s", describe(res.Warnings))
	}
}

// Rule 1: the template compiles, with CompileOptions.Sandbox.
func TestGate1RuleCompile(t *testing.T) {
	samples := map[string]string{"s": "Gi0/0 up\n"}
	wantPass(t, gate1(t, generatedV2, "<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n", samples))

	f := wantFail(t, gate1(t, generatedV2, "<group name=\"a\">\n{{ name }} {{ status }}\n", samples), parser.RuleCompile)
	if f[0].Message == "" {
		t.Error("compile failure has no message")
	}
	// The same file returner compiles without Sandbox; gate 1 must refuse it.
	sandboxed := "<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n<output returner=\"file\" url=\"./out/\" filename=\"x.txt\"/>\n"
	wantFail(t, gate1(t, humanMade, sandboxed, samples), parser.RuleCompile)
}

// Rule 2: zero unmatched non-blank lines; whitespace-only lines are exempt.
func TestGate1RuleUnmatchedLine(t *testing.T) {
	tmpl := "<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n"
	wantPass(t, gate1(t, generatedV2, tmpl, map[string]string{"s": "Gi0/0 up\n   \n\nGi0/1 down\n"}))

	res := gate1(t, generatedV2, tmpl, map[string]string{"s": "Gi0/0 up\nthree words here\nGi0/1 down\nanother odd line\n"})
	fs := wantFail(t, res, parser.RuleUnmatchedLine)
	var lines []int
	for _, f := range fs {
		if f.Sample != "s" {
			t.Errorf("Sample = %q, want s", f.Sample)
		}
		lines = append(lines, f.Lines...)
	}
	if !reflect.DeepEqual(lines, []int{2, 4}) {
		t.Errorf("unmatched lines = %v, want [2 4] (1-based)", lines)
	}
}

// Rule 3: ignored lines come only from void groups.
func TestGate1RuleIgnoreOutsideVoid(t *testing.T) {
	sample := "Gi0/0 up\n------\n"
	pass := "<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n<group void=\"\">\n{{ ignore(\"-+\") }}\n</group>\n"
	wantPass(t, gate1(t, generatedV2, pass, map[string]string{"s": sample}))

	fail := "<group name=\"a\">\n{{ name }} {{ status }}\n{{ ignore(\"-+\") }}\n</group>\n"
	fs := wantFail(t, gate1(t, generatedV2, fail, map[string]string{"s": sample}), parser.RuleIgnoreOutsideVoid)
	if fs[0].TemplateLine != 3 || fs[0].TemplateText != `{{ ignore("-+") }}` {
		t.Errorf("template line = %d %q, want 3 %q", fs[0].TemplateLine, fs[0].TemplateText, `{{ ignore("-+") }}`)
	}
}

// Rule 4: ignore lines are literal text or separator regexes and carry a
// variable.
func TestGate1RuleIgnorePattern(t *testing.T) {
	sample := "Port Status\n---- ------\nGi0/0 up\n"
	// status is typed, so the data row matches neither the header nor
	// the separator line.
	data := "<group name=\"a\">\n{{ name }} {{ status | re(\"up\") }}\n</group>\n"
	void := func(line string) string {
		return data + "<group void=\"\">\n" + line + "\nPort Status {{ _start_ }}\n---- ------ {{ _start_ }}\n</group>\n"
	}
	for name, line := range map[string]string{
		"literal header": "Port Status {{ _start_ }}",
		"separators":     `{{ ignore("-+") }} {{ ignore("-+") }}`,
		"literal ignore": `{{ ignore("Port") }} Status`,
		"escaped dot":    `{{ ignore("Port\\.") }} Status {{ _start_ }}`,
	} {
		t.Run("pass "+name, func(t *testing.T) {
			wantPass(t, gate1(t, generatedV2, void(line), map[string]string{"s": sample}))
		})
	}
	for name, line := range map[string]string{
		"no variable":      "Port Status",
		"bare ignore":      "{{ ignore }} Status",
		"wildcard ignore":  `{{ ignore(".*") }}`,
		"class ignore":     `{{ ignore("Stat\\w+") }} Port`,
		"word class regex": `Port {{ ignore("\\S+") }}`,
		"capture in void":  "{{ word }} Status",
		"_line_ in void":   "{{ x | _line_ }}",
	} {
		t.Run("fail "+name, func(t *testing.T) {
			fs := wantFail(t, gate1(t, generatedV2, void(line), map[string]string{"s": sample}), parser.RuleIgnorePattern)
			if fs[0].TemplateLine != 5 || fs[0].TemplateText != line {
				t.Errorf("template line = %d %q, want 5 %q", fs[0].TemplateLine, fs[0].TemplateText, line)
			}
		})
	}
}

// Rule 5: no catch-all capture.
func TestGate1RuleCatchAll(t *testing.T) {
	sample := "Gi0/0 up uplink to core\n"
	wantPass(t, gate1(t, generatedV2, "<group name=\"a\">\n{{ name }} {{ status }} {{ description | ORPHRASE }}\n</group>\n", map[string]string{"s": sample}))
	wantPass(t, gate1(t, generatedV2, "<group name=\"a\">\n{{ name | re(\"Gi\\d+/\\d+\") }} {{ status }} {{ description | PHRASE }}\n</group>\n", map[string]string{"s": sample}))

	for name, line := range map[string]string{
		"_line_":          "{{ line | _line_ }}",
		"lone ROW":        "{{ row | ROW }}",
		"lone PHRASE":     "{{ text | PHRASE }}",
		"lone ORPHRASE":   "Gi0/0 {{ rest | ORPHRASE }}",
		"lone .* regex":   `{{ text | re(".*") }}`,
		"lone .+ regex":   `{{ text | re(".+") }}`,
		"lone [^] regex":  `{{ text | re("[^\\n]+") }}`,
		"named ROW in re": `{{ text | re("ROW") }}`,
	} {
		t.Run(name, func(t *testing.T) {
			fs := wantFail(t, gate1(t, generatedV2, "<group name=\"a\">\n"+line+"\n</group>\n", map[string]string{"s": sample}), parser.RuleCatchAll)
			if fs[0].TemplateLine != 2 || fs[0].TemplateText != line {
				t.Errorf("template line = %d %q, want 2 %q", fs[0].TemplateLine, fs[0].TemplateText, line)
			}
		})
	}
}

// Rule 6: every digit-bearing token on a data line is captured.
func TestGate1RuleUncapturedDigits(t *testing.T) {
	sample := "slot 1/0 up\nport 2 down\n"
	wantPass(t, gate1(t, generatedV2, "<group name=\"a\">\nslot {{ slot }} {{ status }}\nport {{ port }} {{ status }}\n</group>\n", map[string]string{"s": sample}))

	res := gate1(t, generatedV2, "<group name=\"a\">\nslot 1/0 {{ status }}\nport {{ port }} {{ status }}\n</group>\n", map[string]string{"s": sample})
	fs := wantFail(t, res, parser.RuleUncapturedDigits)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 2 || fs[0].TemplateText != "slot 1/0 {{ status }}" {
		t.Errorf("want one failure on sample line 1 from template line 2, got:\n%s", describe(fs))
	}
	if !strings.Contains(fs[0].Message, `"1/0"`) {
		t.Errorf("message %q doesn't name the token", fs[0].Message)
	}

	// A token only partly captured fails too.
	partial := gate1(t, generatedV2, "<group name=\"a\">\nport {{ port | DIGIT }}0 {{ status }}\n</group>\n", map[string]string{"s": "port 10 up\n"})
	wantFail(t, partial, parser.RuleUncapturedDigits)
}

// Rule 7: no template lines outside a group.
func TestGate1RuleOutsideGroup(t *testing.T) {
	sample := "Gi0/0 up\n"
	wantPass(t, gate1(t, generatedV2, "<template>\n<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n</template>\n", map[string]string{"s": sample}))

	fs := wantFail(t, gate1(t, generatedV2, "<group name=\"a\">\n{{ name }} {{ status }}\n</group>\nTotal: {{ total }}\n", map[string]string{"s": sample}), parser.RuleOutsideGroup)
	if fs[0].TemplateLine != 4 || fs[0].TemplateText != "Total: {{ total }}" {
		t.Errorf("template line = %d %q, want 4 %q", fs[0].TemplateLine, fs[0].TemplateText, "Total: {{ total }}")
	}
	// A template with no tags at all is one implicit group in TTP: its
	// lines are still outside any <group>.
	wantFail(t, gate1(t, generatedV2, "{{ name }} {{ status }}\n", map[string]string{"s": sample}), parser.RuleOutsideGroup)
}

// The fake header record: a line matched by both a void group and a data
// group fails.
func TestGate1RuleVoidAndData(t *testing.T) {
	wantPass(t, gate1(t, generatedV2, tableTyped, map[string]string{"edge-1": tableSample}))

	res := gate1(t, generatedV2, tableNoExclude, map[string]string{"edge-1": tableSample})
	fs := wantFail(t, res, parser.RuleVoidAndData)
	if !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 5 {
		t.Errorf("want sample line 1 and the data row (template line 5), got:\n%s", describe(fs))
	}
	// Named void groups count as void too.
	named := strings.Replace(tableNoExclude, `<group void="">`, `<group name="header" void="">`, 1)
	wantFail(t, gate1(t, generatedV2, named, map[string]string{"edge-1": tableSample}), parser.RuleVoidAndData)
}

// The header exception: exclude("<literal>") on a data-group variable is
// allowed when its text is in a line a void group ignores.
func TestGate1ExcludeHeaderException(t *testing.T) {
	t.Run("fails without exclude", func(t *testing.T) {
		wantFail(t, gate1(t, generatedV2, tableNoExclude, map[string]string{"edge-1": tableSample}), parser.RuleVoidAndData)
	})
	t.Run("passes with a qualifying exclude", func(t *testing.T) {
		res := gate1(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample})
		wantPass(t, res)
		if len(res.Warnings) != 0 {
			t.Errorf("unexpected warnings:\n%s", describe(res.Warnings))
		}
	})
	t.Run("qualifies when one sample has the ignored line", func(t *testing.T) {
		noHeader := strings.SplitN(tableSample, "\n", 2)[1]
		wantPass(t, gate1(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample, "edge-2": noHeader}))
	})
	t.Run("fails the allowlist when its text is in no ignored line", func(t *testing.T) {
		tmpl := strings.Replace(tableTyped, "{{ interface }}", `{{ interface | exclude("Loopback") }}`, 1)
		fs := wantFail(t, gate1(t, generatedV2, tmpl, map[string]string{"edge-1": tableSample}), parser.RuleAllowlist)
		if fs[0].TemplateLine != 5 || !strings.Contains(fs[0].Message, "exclude") {
			t.Errorf("want an exclude failure on template line 5, got:\n%s", describe(fs))
		}
	})
	t.Run("fails the allowlist with a regex argument", func(t *testing.T) {
		tmpl := strings.Replace(tableExclude, `exclude("Interface")`, `exclude("Interf.*")`, 1)
		wantFail(t, gate1(t, generatedV2, tmpl, map[string]string{"edge-1": tableSample}), parser.RuleAllowlist)
	})
	t.Run("fails the allowlist in a void group", func(t *testing.T) {
		tmpl := tableTyped + "<group void=\"\">\n{{ ignore(\"-+\") | exclude(\"Interface\") }}\n</group>\n"
		wantFail(t, gate1(t, generatedV2, tmpl, map[string]string{"edge-1": tableSample}), parser.RuleAllowlist)
	})
	t.Run("is a warning for a human-edited template", func(t *testing.T) {
		tmpl := strings.Replace(tableTyped, "{{ interface }}", `{{ interface | exclude("Loopback") }}`, 1)
		res := gate1(t, modelEdited, tmpl, map[string]string{"edge-1": tableSample})
		wantPass(t, res)
		if got := rules(res.Warnings); !reflect.DeepEqual(got, []string{parser.RuleAllowlist}) {
			t.Errorf("warnings = %v, want [%s]", got, parser.RuleAllowlist)
		}
	})
	t.Run("re-check under allowlist version 1 fails", func(t *testing.T) {
		res := gate1(t, generatedV1, tableExclude, map[string]string{"edge-1": tableSample})
		fs := wantFail(t, res, parser.RuleAllowlist)
		if res.AllowlistVersion != 1 || !strings.Contains(fs[0].Message, "exclude") {
			t.Errorf("want an exclude breach under version 1, got version %d:\n%s", res.AllowlistVersion, describe(fs))
		}
	})
}

// Safety net: a real data line holding the excluded text is not captured
// by the data row, so it must show as an unmatched line and fail gate 1.
func TestGate1ExcludeSafetyNet(t *testing.T) {
	sample := tableSample + "InterfaceVlan10        203.0.113.1     YES NVRAM  up        up\n"
	res := gate1(t, generatedV2, tableExclude, map[string]string{"edge-1": sample})
	fs := wantFail(t, res, parser.RuleUnmatchedLine)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{5}) || fs[0].Sample != "edge-1" {
		t.Errorf("want sample edge-1 line 5 unmatched, got:\n%s", describe(fs))
	}
}

// An allowlist breach is a failure for a generated template and a warning
// for a human-made or human-edited one.
func TestGate1AllowlistStrictnessFollowsProvenance(t *testing.T) {
	tmpl := "<group name=\"a\">\n{{ name | upper }} {{ status }}\n</group>\n"
	samples := map[string]string{"s": "Gi0/0 up\n"}
	for _, prov := range []string{generatedV2, generatedV1, "  generator: hybrid\n  allowlist_version: 2\n"} {
		res := gate1(t, prov, tmpl, samples)
		fs := wantFail(t, res, parser.RuleAllowlist)
		if fs[0].TemplateLine != 2 || !strings.Contains(fs[0].Message, "upper") {
			t.Errorf("want a breach naming upper on template line 2, got:\n%s", describe(fs))
		}
	}
	for _, prov := range []string{humanMade, modelEdited} {
		res := gate1(t, prov, tmpl, samples)
		wantPass(t, res)
		if got := rules(res.Warnings); !reflect.DeepEqual(got, []string{parser.RuleAllowlist}) {
			t.Errorf("%q: warnings = %v, want [%s]", prov, got, parser.RuleAllowlist)
		}
	}
	// A human-made parser with no allowlist_version is checked against the
	// latest allowlist.
	if res := gate1(t, humanMade, tmpl, samples); res.AllowlistVersion != parser.LatestAllowlistVersion() {
		t.Errorf("AllowlistVersion = %d, want latest %d", res.AllowlistVersion, parser.LatestAllowlistVersion())
	}
	// Gate 1 rules themselves never soften for a human-edited template.
	wantFail(t, gate1(t, humanMade, tmpl, map[string]string{"s": "Gi0/0 up\nodd line here\n"}), parser.RuleUnmatchedLine)
}

func TestGate1AllowlistBreaches(t *testing.T) {
	samples := map[string]string{"s": "Gi0/0 up 10\n"}
	row := "{{ name }} {{ status }} {{ mtu | to_int }}"
	group := func(attrs, body string) string { return "<group name=\"a\"" + attrs + ">\n" + body + "\n</group>\n" }
	allowed := map[string]string{
		"wrapper":      "<template>\n" + group("", row) + "</template>\n",
		"table method": group(` method="table"`, row),
		"yang binding": group(` yang="example:a"`, row),
		"to_float":     group("", "{{ name }} {{ status }} {{ mtu | to_float }}"),
		"patterns":     group("", "{{ name | WORD }} {{ status | re(\"up\") }} {{ mtu | DIGIT | to_int }}"),
		"joinmatches":  group("", "{{ name | joinmatches(\",\") }} {{ status | to_list }} {{ mtu | DIGIT }}"),
		"indicators":   group("", "{{ name | _start_ }} {{ status | _exact_ }} {{ mtu }}"),
		"three levels": "<group name=\"a\">\n<group name=\"b\">\n<group name=\"c\">\n" + row + "\n</group>\n</group>\n</group>\n",
	}
	for name, tmpl := range allowed {
		t.Run("allowed "+name, func(t *testing.T) {
			wantPass(t, gate1(t, generatedV2, tmpl, samples))
		})
	}
	breaches := map[string]struct{ tmpl, mention string }{
		"vars tag":         {"<vars>\nx = 1\n</vars>\n" + group("", row), "<vars>"},
		"lookup tag":       {"<lookup name=\"l\" load=\"python\">\nx = 1\n</lookup>\n" + group("", row), "<lookup>"},
		"macro tag":        {"<macro>\ndef m(data):\n    return data\n</macro>\n" + group("", row), "<macro>"},
		"output tag":       {group("", row) + "<output format=\"json\"/>\n", "<output>"},
		"input tag":        {"<input load=\"text\">\nGi0/0 up 10\n</input>\n" + group("", row), "<input>"},
		"doc tag":          {"<doc>\nnotes\n</doc>\n" + group("", row), "<doc>"},
		"template attr":    {"<template results=\"per_template\">\n" + group("", row) + "</template>\n", "results"},
		"child templates":  {"<template>\n<template name=\"t1\">\n" + group("", row) + "</template>\n</template>\n", "<template>"},
		"group macro attr": {group(` macro="m"`, row), "macro"},
		"group del attr":   {group(` del="mtu"`, row), "del"},
		"other method":     {group(` method="other"`, row), "method"},
		"void false":       {group(` void="false"`, row), "void"},
		"void true":        {group(` void="true"`, row), "void"}, // Python TTP raises TypeError on it
		"four levels":      {"<group name=\"a\">\n<group name=\"b\">\n<group name=\"c\">\n<group name=\"d\">\n" + row + "\n</group>\n</group>\n</group>\n</group>\n", "nest"},
		"replace":          {group("", "{{ name | replace(\"Gi\", \"G\") }} {{ status }} {{ mtu | to_int }}"), "replace"},
		"set":              {group("", "{{ name }} {{ status }} {{ mtu | to_int }} {{ x | set(\"y\") }}"), "set"},
		"contains":         {group("", "{{ name | contains(\"Gi\") }} {{ status }} {{ mtu | to_int }}"), "contains"},
		"equal":            {group("", "{{ name }} {{ status | equal(\"up\") }} {{ mtu | to_int }}"), "equal"},
		"headers":          {group("", "Name   Status  Mtu  {{ _headers_ }}"), "_headers_"},
		"re non-literal":   {group("", "{{ name | re(NAME) }} {{ status }} {{ mtu | to_int }}"), "re"},
	}
	for name, c := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			res := gate1(t, generatedV2, c.tmpl, samples)
			fs := wantFail(t, res, parser.RuleAllowlist)
			found := false
			for _, f := range fs {
				if strings.Contains(f.Message, c.mention) {
					found = true
				}
			}
			if !found {
				t.Errorf("no allowlist failure mentions %q:\n%s", c.mention, describe(fs))
			}
		})
	}
}

// Failures marshal to stable JSON with the rule, sample, line numbers and
// template line.
func TestGate1ResultJSON(t *testing.T) {
	res := gate1(t, generatedV2, "<group name=\"a\">\nslot 1/0 {{ status }}\n</group>\n", map[string]string{"s": "slot 1/0 up\n"})
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"passed":false,"allowlist_version":2,"failures":[{"rule":"uncaptured-digits","message":"digit-bearing token \"1/0\" is not inside a captured variable","sample":"s","lines":[1],"template_line":2,"template_text":"slot 1/0 {{ status }}"}],"warnings":[]}`
	if string(b) != want {
		t.Errorf("JSON:\n got %s\nwant %s", b, want)
	}
}

// Failures come out in a fixed order: template rules first, then by
// sample, line and rule.
func TestGate1Deterministic(t *testing.T) {
	tmpl := "<group name=\"a\">\nslot 1/0 {{ status }}\n{{ x | upper }} {{ y }} {{ z }}\n</group>\nTotal {{ t }}\n"
	samples := map[string]string{"b": "slot 1/0 up\nodd\n", "a": "x\nslot 1/0 down\n"}
	first, _ := json.Marshal(gate1(t, generatedV2, tmpl, samples))
	for i := 0; i < 5; i++ {
		again, _ := json.Marshal(gate1(t, generatedV2, tmpl, samples))
		if string(again) != string(first) {
			t.Fatalf("run %d differs:\n%s\n%s", i, first, again)
		}
	}
}

func TestAllowlistVersions(t *testing.T) {
	if got := parser.AllowlistVersions(); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("AllowlistVersions() = %v, want [1 2]", got)
	}
	if parser.LatestAllowlistVersion() != 2 {
		t.Fatalf("LatestAllowlistVersion() = %d", parser.LatestAllowlistVersion())
	}
	v1, err := parser.TemplateAllowlist(1)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := parser.TemplateAllowlist(2)
	if err != nil {
		t.Fatal(err)
	}
	if v1.Version != 1 || v2.Version != 2 {
		t.Errorf("versions %d, %d", v1.Version, v2.Version)
	}
	has := func(a *parser.Allowlist, fn string) bool {
		for _, f := range a.Functions {
			if f == fn {
				return true
			}
		}
		return false
	}
	if has(v1, "exclude") || !has(v2, "exclude") {
		t.Errorf("exclude: in v1 %v, in v2 %v; want only in v2", has(v1, "exclude"), has(v2, "exclude"))
	}
	if _, err := parser.TemplateAllowlist(99); err == nil {
		t.Error("TemplateAllowlist(99) succeeds")
	}
	// Callers get a copy: changing it changes nothing.
	v2.Functions[0] = "upper"
	again, _ := parser.TemplateAllowlist(2)
	if again.Functions[0] == "upper" {
		t.Error("TemplateAllowlist returns shared data")
	}
}
