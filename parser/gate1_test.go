package parser_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
	checkResultJSON(t, "gate1_result", res)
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

// Rule parse: parsing a sample fails. Only a human-made template can get
// there (a macro is outside the allowlist), and the failure names the
// sample.
func TestGate1RuleParse(t *testing.T) {
	samples := map[string]string{"s": "Gi0/0 up\n"}
	macro := func(body string) string {
		return "<macro>\ndef m(data):\n    " + body + "\n</macro>\n<group name=\"a\" macro=\"m\">\n{{ name }} {{ status }}\n</group>\n"
	}
	res := gate1(t, humanMade, macro("return data"), samples)
	wantPass(t, res)

	fs := wantFail(t, gate1(t, humanMade, macro(`fail("boom")`), samples), parser.RuleParse)
	if fs[0].Sample != "s" || !strings.Contains(fs[0].Message, "boom") {
		t.Errorf("want a parse failure on sample s naming the error, got:\n%s", describe(fs))
	}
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

// Rule 3's one exception (#944): a data group line that only ends its
// group on a separator, {{ ignore("<separator>") }} {{ _end_ }}, captures
// nothing, so it passes; any other variable or text on such a line, or an
// ignore() of any word, still fails.
func TestGate1IgnoreOnClosingSeparator(t *testing.T) {
	sample := "| Fan    | Status |\n+========+========+\n| 1      | ok     |\n+--------+--------+\n"
	void := "<group void=\"\">\n{{ ignore(\"\\\\++=+\\\\++=+\\\\++\") }}\n{{ ignore(\"\\\\++-+\\\\++-+\\\\++\") }}\n</group>\n"
	tpl := func(end string) string {
		return "<group name=\"_\">\n| Fan | Status | {{ _start_ }}\n" + end + "\n<group name=\"fans*\">\n| {{ fan | DIGIT }} | {{ status }} |\n</group>\n</group>\n" + void
	}
	pass := tpl(`{{ ignore("\\++-+\\++-+\\++") }} {{ _end_ }}`)
	wantPass(t, gate1(t, generatedV2, pass, map[string]string{"s": sample}))
	for name, end := range map[string]string{
		"no _end_":      `{{ ignore("\\++-+\\++-+\\++") }}`,
		"a capture":     `{{ ignore("\\++-+\\++-+\\++") }} {{ edge }} {{ _end_ }}`,
		"other text":    `end {{ ignore("\\++-+\\++-+\\++") }} {{ _end_ }}`,
		"any word":      `{{ ignore }} {{ _end_ }}`,
		"a function":    `{{ ignore("\\++-+\\++-+\\++") | upper }} {{ _end_ }}`,
		"not separator": `{{ ignore("\\S+") }} {{ _end_ }}`,
	} {
		t.Run(name, func(t *testing.T) {
			wantFail(t, gate1(t, generatedV2, tpl(end), map[string]string{"s": sample}), parser.RuleIgnoreOutsideVoid)
		})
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
		// A pattern name is read as the named pattern by gottp and
		// Python TTP alike: a wildcard.
		"ignore DIGIT":    `Port {{ ignore("DIGIT") }} {{ _start_ }}`,
		"ignore WORD":     `{{ ignore("WORD") }} Status`,
		"ignore ORPHRASE": `{{ ignore("ORPHRASE") }}`,
		"ignore _line_":   `{{ ignore("_line_") }}`,
	} {
		t.Run("fail "+name, func(t *testing.T) {
			fs := wantFail(t, gate1(t, generatedV2, void(line), map[string]string{"s": sample}), parser.RuleIgnorePattern)
			if fs[0].TemplateLine != 5 || fs[0].TemplateText != line {
				t.Errorf("template line = %d %q, want 5 %q", fs[0].TemplateLine, fs[0].TemplateText, line)
			}
		})
	}
}

// Rule 5: no catch-all capture. A capture is a catch-all when its regex
// matches a run of words, spaces and punctuation, or the empty string; a
// line fails when all its captures are catch-alls and no literal word of
// two or more letters anchors it.
func TestGate1RuleCatchAll(t *testing.T) {
	sample := "Gi0/0 up uplink to core\n"
	for name, line := range map[string]string{
		"phrase beside a word":   "{{ name }} {{ status }} {{ description | ORPHRASE }}",
		"phrase beside a regex":  `{{ name | re("Gi\\d+/\\d+") }} {{ status }} {{ description | PHRASE }}`,
		"anchored by a word":     "description {{ d | ORPHRASE }}",
		"anchored ROW":           "Total: {{ rest | ROW }}",
		"typed regex":            `{{ name | re("[A-Za-z]+\\d+/\\d+") }} {{ rest | ORPHRASE }}`,
		"word default not catch": "{{ name }}",
		"typed WORD":             "{{ name | WORD }}",
		"typed DIGIT":            "{{ n | DIGIT }}",
		"typed IP":               "{{ ip | IP }}",
		"typed MAC":              "{{ mac | MAC }}",
		"name regex":             `{{ name | re("Gi\\S+") }}`,
	} {
		t.Run("pass "+name, func(t *testing.T) {
			res := gate1(t, generatedV2, "<group name=\"a\">\n"+line+"\n</group>\n", map[string]string{"s": sample})
			for _, f := range res.Failures {
				if f.Rule == parser.RuleCatchAll {
					t.Errorf("unexpected catch-all failure:\n%s", describe(res.Failures))
				}
			}
		})
	}

	for name, line := range map[string]string{
		"_line_":                  "{{ line | _line_ }}",
		"lone ROW":                "{{ row | ROW }}",
		"lone PHRASE":             "{{ text | PHRASE }}",
		"no word, only Gi0/0":     "Gi0/0 {{ rest | ORPHRASE }}",
		"two ORPHRASEs":           "{{ a | ORPHRASE }} {{ b | ORPHRASE }}",
		"ROW and empty regex":     `{{ a | ROW }}{{ b | re("\\s*") }}`,
		"word class with spaces":  `{{ a | re("[\\w /-]+") }}`,
		"repeated words":          `{{ a | re("(\\S+\\s?)+") }}`,
		"lone .* regex":           `{{ text | re(".*") }}`,
		"lone .+ regex":           `{{ text | re(".+") }}`,
		"lone [^] regex":          `{{ text | re("[^\\n]+") }}`,
		"named ROW in re":         `{{ text | re("ROW") }}`,
		"punctuation only around": `: {{ text | ORPHRASE }} ;`,
		// Catch-alls of words and spaces alone, with no punctuation.
		"word class and space":  `{{ a | re("[\\w ]+") }}`,
		"word and space class":  `{{ a | re("[\\w\\s]+") }}`,
		"alnum class and space": `{{ a | re("[A-Za-z0-9 ]+") }}`,
		"words joined by space": `{{ a | re("\\w+(?: \\w+)*") }}`,
		"word slash space":      `{{ a | re("[\\w/ ]+") }}`,
		"anything but a dash":   `{{ a | re("[^-]+") }}`,
		// The anchor word must stand apart from every variable and not
		// sit between two catch-alls (#41 addendum 2).
		"word glued to a ROW":       "Gi{{ a | ROW }}",
		"word between two phrases":  "{{ a | ORPHRASE }} up {{ b | ORPHRASE }}",
		"word glued after a phrase": "{{ a | ORPHRASE }}up",
	} {
		t.Run("fail "+name, func(t *testing.T) {
			// Each one fails on a sample of words and numbers too.
			for _, sample := range []string{sample, "uplink to core 7\nbackup link 12\n"} {
				fs := wantFail(t, gate1(t, generatedV2, "<group name=\"a\">\n"+line+"\n</group>\n", map[string]string{"s": sample}), parser.RuleCatchAll)
				if fs[0].TemplateLine != 2 || fs[0].TemplateText != line {
					t.Errorf("template line = %d %q, want 2 %q", fs[0].TemplateLine, fs[0].TemplateText, line)
				}
			}
		})
	}

	// A template line with an XML entity is still found in the template.
	fs := wantFail(t, gate1(t, generatedV2, "<group name=\"a\">\n&amp; {{ a | ROW }}\n</group>\n", map[string]string{"s": "& uplink to core\n"}), parser.RuleCatchAll)
	if fs[0].TemplateLine != 2 || fs[0].TemplateText != "&amp; {{ a | ROW }}" {
		t.Errorf("entity line: template line = %d %q, want 2 %q", fs[0].TemplateLine, fs[0].TemplateText, "&amp; {{ a | ROW }}")
	}
}

// Rule 6: every digit-bearing token on a data line is captured.
func TestGate1RuleUncapturedDigits(t *testing.T) {
	sample := "slot 1/0 up\nport 2 down\n"
	wantPass(t, gate1(t, generatedV2, "<group name=\"a\">\nslot {{ slot }} {{ status }}\n</group>\n<group name=\"b\">\nport {{ port }} {{ status }}\n</group>\n", map[string]string{"s": sample}))

	res := gate1(t, generatedV2, "<group name=\"a\">\nslot 1/0 {{ status }}\n</group>\n<group name=\"b\">\nport {{ port }} {{ status }}\n</group>\n", map[string]string{"s": sample})
	fs := wantFail(t, res, parser.RuleUncapturedDigits)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 2 || fs[0].TemplateText != "slot 1/0 {{ status }}" {
		t.Errorf("want one failure on sample line 1 from template line 2, got:\n%s", describe(fs))
	}
	if !strings.Contains(fs[0].Message, `"1/0"`) {
		t.Errorf("message %q doesn't name the token", fs[0].Message)
	}

	// Each uncaptured token on a line is a failure of its own, from the
	// template line that matched it.
	two := gate1(t, generatedV2, "<group name=\"a\">\nslot 1/0 port 2 {{ status }}\n{{ name }} {{ status }}\n</group>\n", map[string]string{"s": "slot 1/0 port 2 up\nGi0/0 up\n"})
	fs = wantFail(t, two, parser.RuleUncapturedDigits)
	if len(fs) != 2 {
		t.Fatalf("want two failures, got:\n%s", describe(fs))
	}
	for _, f := range fs {
		if !reflect.DeepEqual(f.Lines, []int{1}) || f.TemplateLine != 2 {
			t.Errorf("want sample line 1 from template line 2, got:\n%s", describe(fs))
		}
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
	// Every line outside a group is reported, not just the first.
	res := gate1(t, generatedV2, "Header {{ h }}\n<group name=\"a\">\n{{ name }} {{ status }}\n</group>\nTotal: {{ total }}\nEnd {{ e }}\n", map[string]string{"s": sample})
	fs = wantFail(t, res, parser.RuleOutsideGroup)
	var lines []int
	for _, f := range fs {
		lines = append(lines, f.TemplateLine)
	}
	if !reflect.DeepEqual(lines, []int{1, 5, 6}) {
		t.Errorf("outside-group template lines = %v, want [1 5 6]:\n%s", lines, describe(fs))
	}
	if got := rules(res.Failures); slices.Contains(got, parser.RuleCompile) {
		t.Errorf("the outside-group warning is also a compile failure:\n%s", describe(res.Failures))
	}
	// A template with no tags at all is one implicit group in TTP: its
	// lines are still outside any <group>.
	wantFail(t, gate1(t, generatedV2, "{{ name }} {{ status }}\n", map[string]string{"s": sample}), parser.RuleOutsideGroup)
}

// Double match: a sample line matched by more than one group fails. The
// fake header record is a line matched by both a void group and a data
// group.
func TestGate1RuleDoubleMatch(t *testing.T) {
	wantPass(t, gate1(t, generatedV2, tableTyped, map[string]string{"edge-1": tableSample}))

	res := gate1(t, generatedV2, tableNoExclude, map[string]string{"edge-1": tableSample})
	fs := wantFail(t, res, parser.RuleDoubleMatch)
	if !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 5 {
		t.Errorf("want sample line 1 and the data row (template line 5), got:\n%s", describe(fs))
	}
	// Named void groups count as void too.
	named := strings.Replace(tableNoExclude, `<group void="">`, `<group name="header" void="">`, 1)
	wantFail(t, gate1(t, generatedV2, named, map[string]string{"edge-1": tableSample}), parser.RuleDoubleMatch)

	// Void and data are told apart by the group that matched, never by
	// its name: an unnamed data group beside an unnamed void group, and
	// a data group with a void group's name, still make the fake header
	// record.
	unnamed := strings.Replace(tableNoExclude, `<group name="interfaces*">`, `<group>`, 1)
	fs = wantFail(t, gate1(t, generatedV2, unnamed, map[string]string{"edge-1": tableSample}), parser.RuleDoubleMatch)
	if !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 5 {
		t.Errorf("unnamed data group: want sample line 1 and template line 5, got:\n%s", describe(fs))
	}
	sameName := strings.Replace(strings.Replace(tableNoExclude, `<group void="">`, `<group name="x" void="">`, 1), `<group name="interfaces*">`, `<group name="x">`, 1)
	fs = wantFail(t, gate1(t, generatedV2, sameName, map[string]string{"edge-1": tableSample}), parser.RuleDoubleMatch)
	if !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 5 {
		t.Errorf("same-name groups: want sample line 1 and template line 5, got:\n%s", describe(fs))
	}

	// Any line more than one group matches fails, void or data (#41
	// addendum 2). A nested data row that also matches its parent's
	// start line makes a record of it.
	nested := `<group name="p">
Section {{ s | DIGIT }}
<group void="">
Header {{ _start_ }}
</group>
<group name="x*">
{{ a | WORD }} {{ b | DIGIT }}
</group>
</group>
`
	fs = wantFail(t, gate1(t, generatedV2, nested, map[string]string{"s": "Section 1\nHeader\nfoo 1\nbar 2\n"}), parser.RuleDoubleMatch)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{1}) || fs[0].TemplateLine != 7 {
		t.Errorf("nested: want one failure on sample line 1 from the child row (template line 7), got:\n%s", describe(fs))
	}
	// Two void groups matching one line fail too.
	wantFail(t, gate1(t, generatedV2, tableTyped+voidHeader, map[string]string{"edge-1": tableSample}), parser.RuleDoubleMatch)

	// No false failures: a table group, child groups and joinmatches.
	samples := map[string]string{"s": "Section 1\nfoo 1\nbar 2\nSection 2\nbaz 3\n"}
	for name, tmpl := range map[string]string{
		"table":       "<group name=\"t\" method=\"table\">\nSection {{ s | DIGIT }}\n{{ a | re(\"[a-z]+\") }} {{ b | DIGIT }}\n</group>\n",
		"child":       "<group name=\"p\">\nSection {{ s | DIGIT }}\n<group name=\"x*\">\n{{ a | re(\"[a-z]+\") }} {{ b | DIGIT }}\n</group>\n</group>\n",
		"joinmatches": "<group name=\"p\">\nSection {{ s | DIGIT }}\n{{ a | re(\"[a-z]+\") | joinmatches }} {{ b | DIGIT | joinmatches }}\n</group>\n",
	} {
		t.Run(name, func(t *testing.T) {
			res := gate1(t, generatedV2, tmpl, samples)
			if slices.Contains(rules(res.Failures), parser.RuleDoubleMatch) {
				t.Fatalf("unexpected double match:\n%s", describe(res.Failures))
			}
		})
	}
}

// A data group inside a void group is a data group: TTP outputs its data,
// so gate 1 checks its lines as data lines, not as void lines.
func TestGate1DataGroupInVoidGroup(t *testing.T) {
	tmpl := func(row string) string {
		return "<group void=\"\">\nPorts {{ _start_ }}\n<group name=\"port*\">\n" + row + "\n</group>\n</group>\n"
	}
	sample := map[string]string{"s": "Ports\nport 1 up\nport 2 down\n"}
	wantPass(t, gate1(t, generatedV2, tmpl("port {{ port | DIGIT }} {{ status }}"), sample))
	res := gate1(t, generatedV2, tmpl("port 1 {{ status }}"), sample)
	wantFail(t, res, parser.RuleUncapturedDigits)
	if slices.Contains(rules(res.Failures), parser.RuleIgnorePattern) {
		t.Errorf("the data child's line is checked as a void line:\n%s", describe(res.Failures))
	}
}

// Rule 8: a matched line whose captured values never reach the output
// fails, as an unmatched line does. TTP keeps the first value of a
// repeated line that isn't a start line, so the second ip address line is
// dropped (Python TTP 0.10.1 drops it too; see test/comparison).
func TestGate1RuleDroppedMatch(t *testing.T) {
	tmpl := "<group name=\"intf\">\ninterface {{ name }}\n ip address {{ ip | IP }} {{ mask | IP }}\n</group>\n"
	wantPass(t, gate1(t, generatedV2, tmpl, map[string]string{"s": "interface Gi0/0\n ip address 192.0.2.1 255.255.255.0\ninterface Gi0/1\n ip address 198.51.100.1 255.255.255.0\n"}))

	res := gate1(t, generatedV2, tmpl, map[string]string{"s": "interface Gi0/0\n ip address 192.0.2.1 255.255.255.0\n ip address 192.0.2.9 255.255.255.0\ninterface Gi0/1\n ip address 198.51.100.1 255.255.255.0\n"})
	fs := wantFail(t, res, parser.RuleDroppedMatch)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{3}) || fs[0].Sample != "s" || fs[0].TemplateLine != 3 {
		t.Errorf("want sample s line 3 from template line 3, got:\n%s", describe(fs))
	}
	if !strings.Contains(fs[0].Message, "ip") || !strings.Contains(fs[0].Message, "mask") {
		t.Errorf("message %q doesn't name the dropped variables", fs[0].Message)
	}
}

// The header exception: exclude("<literal>") on a data-group variable is
// allowed when its text is in a line a void group ignores.
func TestGate1ExcludeHeaderException(t *testing.T) {
	t.Run("fails without exclude", func(t *testing.T) {
		wantFail(t, gate1(t, generatedV2, tableNoExclude, map[string]string{"edge-1": tableSample}), parser.RuleDoubleMatch)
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
	t.Run("classifies lines by the group that matched", func(t *testing.T) {
		// A void group and a data group share the name x: the header is
		// still ignored (so the exclude qualifies), and the data lines are
		// still data (so an exclude of their text doesn't).
		sameName := func(tmpl string) string {
			return strings.Replace(strings.Replace(tmpl, `<group void="">`, `<group name="x" void="">`, 1), `<group name="interfaces*">`, `<group name="x">`, 1)
		}
		wantPass(t, gate1(t, generatedV2, sameName(tableExclude), map[string]string{"edge-1": tableSample}))
		dataText := sameName(strings.Replace(tableTyped, "{{ interface }}", `{{ interface | exclude("Gigabit") }}`, 1))
		fs := wantFail(t, gate1(t, generatedV2, dataText, map[string]string{"edge-1": tableSample}), parser.RuleAllowlist)
		if !strings.Contains(fs[0].Message, "exclude") {
			t.Errorf("want an exclude breach, got:\n%s", describe(fs))
		}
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
		"wrapper":                 "<template>\n" + group("", row) + "</template>\n",
		"commented-out attribute": "<template>\n<!-- <template results=\"per_template\"> -->\n" + group("", row) + "</template>\n",
		"table method":            group(` method="table"`, row),
		"yang binding":            group(` yang="example:a"`, row),
		"to_float":                group("", "{{ name }} {{ status }} {{ mtu | to_float }}"),
		"patterns":                group("", "{{ name | WORD }} {{ status | re(\"up\") }} {{ mtu | DIGIT | to_int }}"),
		"joinmatches":             group("", "{{ name | joinmatches(\",\") }} {{ status | to_list }} {{ mtu | DIGIT }}"),
		"indicators":              group("", "{{ name | _start_ }} {{ status | _exact_ }} {{ mtu }}"),
		"three levels":            "<group name=\"a\">\n<group name=\"b\">\n<group name=\"c\">\n" + row + "\n</group>\n</group>\n</group>\n",
	}
	for name, tmpl := range allowed {
		t.Run("allowed "+name, func(t *testing.T) {
			wantPass(t, gate1(t, generatedV2, tmpl, samples))
		})
	}
	breaches := map[string]struct{ tmpl, mention string }{
		"vars tag":                       {"<vars>\nx = 1\n</vars>\n" + group("", row), "<vars>"},
		"lookup tag":                     {"<lookup name=\"l\" load=\"python\">\nx = 1\n</lookup>\n" + group("", row), "<lookup>"},
		"macro tag":                      {"<macro>\ndef m(data):\n    return data\n</macro>\n" + group("", row), "<macro>"},
		"output tag":                     {group("", row) + "<output format=\"json\"/>\n", "<output>"},
		"input tag":                      {"<input load=\"text\">\nGi0/0 up 10\n</input>\n" + group("", row), "<input>"},
		"doc tag":                        {"<doc>\nnotes\n</doc>\n" + group("", row), "<doc>"},
		"template attr":                  {"<template results=\"per_template\">\n" + group("", row) + "</template>\n", "results"},
		"template attr on a second line": {"<template\n results=\"per_template\">\n" + group("", row) + "</template>\n", "results"},
		"template attr after a comment":  {"<!-- a parser -->\n<template results=\"per_template\">\n" + group("", row) + "</template>\n", "results"},
		"child templates":                {"<template>\n<template name=\"t1\">\n" + group("", row) + "</template>\n</template>\n", "<template>"},
		"group macro attr":               {group(` macro="m"`, row), "macro"},
		"group del attr":                 {group(` del="mtu"`, row), "del"},
		"other method":                   {group(` method="other"`, row), "method"},
		"void false":                     {group(` void="false"`, row), "void"},
		"void true":                      {group(` void="true"`, row), "void"}, // Python TTP raises TypeError on it
		"four levels":                    {"<group name=\"a\">\n<group name=\"b\">\n<group name=\"c\">\n<group name=\"d\">\n" + row + "\n</group>\n</group>\n</group>\n</group>\n", "nest"},
		"replace":                        {group("", "{{ name | replace(\"Gi\", \"G\") }} {{ status }} {{ mtu | to_int }}"), "replace"},
		"set":                            {group("", "{{ name }} {{ status }} {{ mtu | to_int }} {{ x | set(\"y\") }}"), "set"},
		"contains":                       {group("", "{{ name | contains(\"Gi\") }} {{ status }} {{ mtu | to_int }}"), "contains"},
		"equal":                          {group("", "{{ name }} {{ status | equal(\"up\") }} {{ mtu | to_int }}"), "equal"},
		"headers":                        {group("", "Name   Status  Mtu  {{ _headers_ }}"), "_headers_"},
		"_line_ (version 2)":             {group("", row) + "<group void=\"\">\n{{ x | _line_ }}\n</group>\n", "_line_"},
		"re non-literal":                 {group("", "{{ name | re(NAME) }} {{ status }} {{ mtu | to_int }}"), "re"},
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

// Failures marshal to stable JSON with the rule, sample, line numbers,
// template line and fingerprint (#621).
func TestGate1ResultJSON(t *testing.T) {
	res := gate1(t, generatedV2, "<group name=\"a\">\nslot 1/0 {{ status }}\n</group>\n", map[string]string{"s": "slot 1/0 up\n"})
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"passed":false,"allowlist_version":2,"failures":[{"rule":"uncaptured-digits","message":"digit-bearing token \"1/0\" is not inside a captured variable","sample":"s","lines":[1],"template_line":2,"template_text":"slot 1/0 {{ status }}","fingerprint":"fp1:1e123353c8590445116d325190fb3045"}],"warnings":[]}`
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
	if got := parser.AllowlistVersions(); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("AllowlistVersions() = %v, want [1 2 3 4 5 6]", got)
	}
	if parser.LatestAllowlistVersion() != 6 {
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
	// _line_ was removed in version 2 (roc-ops/gottp#42): gate 1's ignore
	// line rule forbade it everywhere anyway.
	if !has(v1, "_line_") || has(v2, "_line_") {
		t.Errorf("_line_: in v1 %v, in v2 %v; want only in v1", has(v1, "_line_"), has(v2, "_line_"))
	}
	if _, ok := v2.Conditions["_line_"]; ok {
		t.Error("v2 still has a condition for _line_")
	}
	// Version 3 is version 2 plus input= (roc-ops/gottp#477), which gate
	// 1's input-routing rule polices.
	v3, err := parser.TemplateAllowlist(3)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v2.GroupAttributes["input"]; ok {
		t.Error("v2 allows input=")
	}
	if got := v3.GroupAttributes["input"]; got == nil || len(got) != 0 || v3.GroupAttributeConditions["input"] != "input-routing" {
		t.Errorf("v3 input=: values %v, condition %q", got, v3.GroupAttributeConditions["input"])
	}
	w := *v3
	w.Version, w.Description = v2.Version, v2.Description
	delete(w.GroupAttributes, "input")
	w.GroupAttributeConditions = nil
	if !reflect.DeepEqual(&w, v2) {
		t.Errorf("v3 is more than v2 plus input=:\n%+v\n%+v", &w, v2)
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

// Rule 6's literal exception (#540): a digit-bearing word written as
// literal text on a template line is covered when that template line
// matches two or more sample lines (in one sample or across samples), so
// the word is the same on every line it matches. A literal that matches
// one sample line only is a value baked into the template and still fails.
func TestGate1UncapturedDigitsLiteralWord(t *testing.T) {
	tmpl := "<group name=\"ports*\">\nInterface :{{ name | _start_ }}\n802.1P    :{{ prio | DIGIT }}\n</group>\n"
	two := "Interface :eth0/1\n802.1P    :5\nInterface :eth0/2\n802.1P    :0\n"
	wantPass(t, gate1(t, generatedV2, tmpl, map[string]string{"s": two}))

	// One matched line in each of two samples counts as two.
	one := "Interface :eth0/1\n802.1P    :5\n"
	wantPass(t, gate1(t, generatedV2, tmpl, map[string]string{"a": one, "b": strings.ReplaceAll(one, "5", "7")}))

	// One matched line only: the literal fails, naming the condition.
	res := gate1(t, generatedV2, tmpl, map[string]string{"s": one})
	fs := wantFail(t, res, parser.RuleUncapturedDigits)
	if len(fs) != 1 || fs[0].TemplateLine != 3 || !reflect.DeepEqual(fs[0].Lines, []int{2}) {
		t.Fatalf("want one failure on sample line 2 from template line 3, got:\n%s", describe(fs))
	}
	if !strings.Contains(fs[0].Message, `"802.1P"`) || !strings.Contains(fs[0].Message, "matched this text on one sample line only") {
		t.Errorf("message %q doesn't name the token and the condition", fs[0].Message)
	}

	// A digit in a literal glued to a capture is covered too
	// ("Gi0/{{ port }}"), and a digit the line neither captures nor writes
	// literally still fails, however many lines it matches.
	wantPass(t, gate1(t, generatedV2, "<group name=\"p*\">\nGi0/{{ port | DIGIT }} {{ status }}\n</group>\n", map[string]string{"s": "Gi0/1 up\nGi0/2 down\n"}))
	partial := gate1(t, generatedV2, "<group name=\"p*\">\nport {{ port | DIGIT }}0 {{ status }}\n</group>\n", map[string]string{"s": "port 10 up\nport 20 down\n"})
	wantFail(t, partial, parser.RuleUncapturedDigits) // "10" has no letter: a number, not a word

	// A digit matched by ignore() is not literal text: rule 3 and rule 6
	// both fail.
	ign := gate1(t, generatedV2, "<group name=\"p*\">\nport {{ ignore(\"\\\\d+\") }} {{ status }}\n</group>\n", map[string]string{"s": "port 1 up\nport 2 down\n"})
	wantFail(t, ign, parser.RuleUncapturedDigits)
	wantFail(t, ign, parser.RuleIgnoreOutsideVoid)

	// TTP matches a literal digit run as any digits, so "802.1P" also
	// matches "803.1P" and "ONT IP1" matches "ONT IP10": gate 1 compares
	// the text. The line that differs fails, and the other then matched
	// the literal once only, so it fails too.
	diff := gate1(t, generatedV2, tmpl, map[string]string{"s": "Interface :eth0/1\n802.1P    :5\nInterface :eth0/2\n803.1P    :0\n"})
	if fs := wantFail(t, diff, parser.RuleUncapturedDigits); len(fs) != 2 || !strings.Contains(fs[1].Message, "not inside a captured variable") {
		t.Errorf("want two failures, the second not literal, got:\n%s", describe(fs))
	}
	ten := gate1(t, generatedV2, "<group name=\"o*\">\nONT IP1 :{{ ip | IP }}\n</group>\n", map[string]string{"s": "ONT IP1 :192.0.2.1\nONT IP10 :192.0.2.2\nONT IP1 :192.0.2.3\n"})
	if fs := wantFail(t, ten, parser.RuleUncapturedDigits); len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{2}) {
		t.Errorf("want one failure on line 2, got:\n%s", describe(fs))
	}

	// A template line that differs per line is two template lines, each
	// matching one line: both fail ("ONT IP 0" / "ONT IP 1" stay captures).
	ont := gate1(t, generatedV2, "<group name=\"o\">\nONT IP 0 :{{ ip0 | IP }}\nONT IP 1 :{{ ip1 | IP }}\n</group>\n", map[string]string{"s": "ONT IP 0 :192.0.2.1\nONT IP 1 :192.0.2.2\n"})
	if fs := wantFail(t, ont, parser.RuleUncapturedDigits); len(fs) != 2 {
		t.Errorf("want two failures, got:\n%s", describe(fs))
	}
}

// The literal exception covers words only: each uncaptured digit must sit in
// a word (a run of letters, digits, "." and "-") with a letter that isn't a
// dotted MAC or 0x number (802.1P, v6Data, IPv4, TR069, 3DES). Digits and
// punctuation alone, or a value glued to a label (MTU:1500, Gi0/1, an IPv6
// address, a MAC), are values however many lines repeat them, so they stay
// uncaptured-digits failures with the plain message (#540 review).
func TestGate1UncapturedDigitsLiteralNumber(t *testing.T) {
	cases := []struct {
		name, tmpl string
		samples    map[string]string
	}{
		{"constant column", "<group name=\"r*\">\n{{ name }} 1500 {{ status }}\n</group>\n", map[string]string{"s": "eth0 1500 up\neth1 1500 down\n"}},
		{"slot", "<group name=\"r*\">\nslot 1/0 {{ status }}\n</group>\n", map[string]string{"s": "slot 1/0 up\nslot 1/0 down\n"}},
		{"repeated address", "<group name=\"r*\">\nneighbor 192.0.2.1 remote-as {{ as | DIGIT }}\n</group>\n", map[string]string{"s": "neighbor 192.0.2.1 remote-as 64500\nneighbor 192.0.2.1 remote-as 64501\n"}},
		{"table row", "<group name=\"r*\" method=\"table\">\n{{ name }} 1 {{ status }}\n</group>\n", map[string]string{"s": "eth0 1 up\neth1 1 down\n"}},
		{"one line as two samples", "<group name=\"r*\">\nslot 1/0 {{ status }}\n</group>\n", map[string]string{"a": "slot 1/0 up\n", "b": "slot 1/0 up\n"}},
		{"Layer 2", "<group name=\"r*\">\nLayer 2 {{ status }}\n</group>\n", map[string]string{"s": "Layer 2 up\nLayer 2 down\n"}},
		{"glued key value", "<group name=\"r*\">\n{{ name }} MTU:1500 {{ status }}\n</group>\n", map[string]string{"s": "eth0 MTU:1500 up\neth1 MTU:1500 down\n"}},
		{"glued assignment", "<group name=\"r*\">\n{{ name }} ip=192.0.2.1 {{ status }}\n</group>\n", map[string]string{"s": "eth0 ip=192.0.2.1 up\neth1 ip=192.0.2.1 down\n"}},
		{"interface", "<group name=\"r*\">\n{{ name }} Gi0/1 {{ status }}\n</group>\n", map[string]string{"s": "eth0 Gi0/1 up\neth1 Gi0/1 down\n"}},
		{"long interface", "<group name=\"r*\">\n{{ name }} Te1/0/1 {{ status }}\n</group>\n", map[string]string{"s": "eth0 Te1/0/1 up\neth1 Te1/0/1 down\n"}},
		{"IPv6", "<group name=\"r*\">\n{{ name }} 2001:db8::1 {{ status }}\n</group>\n", map[string]string{"s": "eth0 2001:db8::1 up\neth1 2001:db8::1 down\n"}},
		{"dotted MAC", "<group name=\"r*\">\n{{ name }} 001b.ed6b.2000 {{ status }}\n</group>\n", map[string]string{"s": "eth0 001b.ed6b.2000 up\neth1 001b.ed6b.2000 down\n"}},
		{"colon MAC", "<group name=\"r*\">\n{{ name }} aa:bb:cc:00:11:22 {{ status }}\n</group>\n", map[string]string{"s": "eth0 aa:bb:cc:00:11:22 up\neth1 aa:bb:cc:00:11:22 down\n"}},
		{"hex number", "<group name=\"r*\">\n{{ name }} 0x1F {{ status }}\n</group>\n", map[string]string{"s": "eth0 0x1F up\neth1 0x1F down\n"}},
		{"version", "<group name=\"r*\">\n{{ name }} 15.2(4)M3 {{ status }}\n</group>\n", map[string]string{"s": "eth0 15.2(4)M3 up\neth1 15.2(4)M3 down\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := wantFail(t, gate1(t, generatedV2, c.tmpl, c.samples), parser.RuleUncapturedDigits)
			for _, f := range fs {
				if !strings.Contains(f.Message, "not inside a captured variable") {
					t.Errorf("message %q: want the plain uncaptured-digits message", f.Message)
				}
			}
		})
	}
	// Words with a letter on two lines still pass.
	for _, w := range []string{"v6Data", "IPv4", "TR069", "3DES", "802.1P", "Encryption-3DES-AES", "TR-069", "Option60"} {
		tmpl := "<group name=\"r*\">\nName :{{ name | _start_ }}\n" + w + " :{{ v | DIGIT }}\n</group>\n"
		wantPass(t, gate1(t, generatedV2, tmpl, map[string]string{"s": "Name :a\n" + w + " :1\nName :b\n" + w + " :2\n"}))
	}
}
