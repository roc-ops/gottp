package parser_test

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// multiInputRouting is the folder of parsers that each break the
// input-routing rule one way.
const multiInputRouting = "testdata/parser-folders/multi-input-routing"

func routingFailures(fs []parser.Failure) []parser.Failure {
	var out []parser.Failure
	for _, f := range fs {
		if f.Rule == parser.RuleInputRouting {
			out = append(out, f)
		}
	}
	return out
}

// Each routing fixture fails gate 1 with exactly one input-routing
// failure, at the template line that breaks the rule (none for an unread
// input), even though its template is human-made.
func TestInputRoutingFixtures(t *testing.T) {
	cases := []struct {
		dir, want string
		line      int
	}{
		{"routing-group-without-input", `top-level group "clock" has no input=, so it parses every capture`, 7},
		{"routing-void-group-without-input", `top-level group (unnamed) has no input=`, 7},
		{"routing-undeclared-input", `input="clock", which isn't a declared input (declared: "interfaces", "version")`, 7},
		{"routing-two-inputs", `input="interfaces,version", which names more than one input`, 7},
		{"routing-unread-input", `declared input "clock" (show clock) is read by no top-level group`, 0},
		{"routing-nested-input", `nested group "v" has input="version", which TTP ignores`, 3},
		{"routing-input-tag", `an <input> tag in a multi-input parser's template`, 1},
	}
	for _, c := range cases {
		t.Run(c.dir, func(t *testing.T) {
			p, err := parser.Load(os.DirFS(multiInputRouting), "example-os/1-2-3-a/"+c.dir)
			if err != nil {
				t.Fatal(err)
			}
			if p.Manifest.Provenance.StrictAllowlist() {
				t.Fatal("fixture is strict; it should be human-made")
			}
			res, err := p.Gate1()
			if err != nil {
				t.Fatal(err)
			}
			got := routingFailures(res.Failures)
			if res.Passed || len(got) != 1 {
				t.Fatalf("input-routing failures:\n%s", describe(res.Failures))
			}
			f := got[0]
			if !strings.Contains(f.Message, c.want) || f.TemplateLine != c.line || f.Sample != "" {
				t.Errorf("failure = %+v\nwant %q at template line %d", f, c.want, c.line)
			}
			// It is a parser-level failure of the check, in the result
			// format.
			cr, err := p.Check()
			if err != nil {
				t.Fatal(err)
			}
			if len(routingFailures(cr.Failures)) != 1 || cr.Passed {
				t.Errorf("check failures:\n%s", describe(cr.Failures))
			}
			checkResultFits(t, cr)
		})
	}
}

// The routing library's single-command control keeps its pre-v3 verdict:
// an allowlist warning and an unmatched line, no input-routing failure.
func TestInputRoutingSingleCommandControl(t *testing.T) {
	p, err := parser.Load(os.DirFS(multiInputRouting), "example-os/1-2-3-a/show-version")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Gate1()
	if err != nil {
		t.Fatal(err)
	}
	if len(routingFailures(res.Failures)) != 0 || len(res.Failures) != 1 || res.Failures[0].Rule != parser.RuleUnmatchedLine || len(res.Warnings) != 1 || res.Warnings[0].Rule != parser.RuleAllowlist {
		t.Fatalf("failures:\n%s\nwarnings:\n%s", describe(res.Failures), describe(res.Warnings))
	}
}

// The good fixture routes every group: no input-routing failure.
func TestInputRoutingGood(t *testing.T) {
	res, err := loadMultiInput(t).Gate1()
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || len(res.Warnings) != 0 {
		t.Fatalf("gate 1:\n%s\nwarnings:\n%s", describe(res.Failures), describe(res.Warnings))
	}
}

// withProvenance returns the fixture parser with its provenance replaced.
func withProvenance(t *testing.T, f fstest.MapFS, prov string) fstest.MapFS {
	t.Helper()
	m := string(f["manifest.yaml"].Data)
	old := "provenance:\n  generator: human\n  created: 2026-12-03T10:00:00Z\n"
	if !strings.Contains(m, old) {
		t.Fatal("fixture provenance changed")
	}
	setManifest(f, strings.Replace(m, old, "provenance:\n"+prov, 1))
	return f
}

// Allowlist version 3 allows input=; version 2 doesn't, so a generated
// multi-input template accepted under version 2 fails, and a human-made
// one only warns.
func TestAllowlistInputAttribute(t *testing.T) {
	for _, c := range []struct {
		prov   string
		breach string // "fail", "warn" or ""
	}{
		{"  generator: model\n  model_id: example-model\n  allowlist_version: 3\n", ""},
		{"  generator: model\n  model_id: example-model\n  allowlist_version: 2\n", "fail"},
		{"  generator: human\n  allowlist_version: 2\n", "warn"},
		{"  generator: human\n", ""},
	} {
		p, err := parser.Load(withProvenance(t, multiInputParser(t), c.prov), ".")
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Gate1()
		if err != nil {
			t.Fatal(err)
		}
		var fails, warns int
		for _, f := range res.Failures {
			if f.Rule == parser.RuleAllowlist && strings.Contains(f.Message, "group attribute input=") {
				fails++
			}
		}
		for _, f := range res.Warnings {
			if f.Rule == parser.RuleAllowlist && strings.Contains(f.Message, "group attribute input=") {
				warns++
			}
		}
		want := map[string][2]int{"": {0, 0}, "fail": {2, 0}, "warn": {0, 2}}[c.breach]
		if fails != want[0] || warns != want[1] || len(res.Failures) != want[0] {
			t.Errorf("%s: %d failing and %d warning breaches of input=, want %v\nfailures:\n%s", c.prov, fails, warns, want, describe(res.Failures))
		}
	}
}

// A generated single-command template accepted under version 2 gets the
// same verdict when checked against version 3: version 3 adds nothing a
// single-command parser may use.
func TestGeneratedV2StrictUnderV3(t *testing.T) {
	const generatedV3 = "  generator: model\n  model_id: example-model\n  allowlist_version: 3\n"
	templates := []string{
		tableTyped,
		"<group name=\"a\">\n{{ name }} {{ status }}\n</group>\n",
		"<group name=\"a\">\n{{ name | upper }} {{ status }}\n</group>\n",
		"<vars>\nx = 1\n</vars>\n<group name=\"a\" yang=\"m:x/y\" method=\"table\">\n{{ name | re(\"\\S+\") }} {{ status | to_int }}\n</group>\n",
	}
	samples := map[string]string{"edge-1": tableSample, "edge-2": "Gi0/0 up\n"}
	for _, tmpl := range templates {
		strip := func(fs []parser.Failure) string {
			return strings.ReplaceAll(strings.ReplaceAll(describe(fs), "version 2)", "version N)"), "version 3)", "version N)")
		}
		v2 := gate1(t, generatedV2, tmpl, samples)
		v3 := gate1(t, generatedV3, tmpl, samples)
		if v2.Passed != v3.Passed || strip(v2.Failures) != strip(v3.Failures) || len(v3.Warnings) != 0 {
			t.Errorf("%s: v2 and v3 differ:\n%s\n%s", tmpl, describe(v2.Failures), describe(v3.Failures))
		}
	}
}

// Gate 1 runs its line rules on each capture's own lines: a failure names
// the sample, the input and the line in that capture.
func TestGate1PerCapture(t *testing.T) {
	f := multiInputParser(t)
	f["samples/edge-1/interfaces.txt"].Data = []byte("Gi0/0 192.0.2.1 up\n\nodd line\n")
	f["samples/edge-2/version.txt"].Data = []byte("Example OS Software, Version 1.2(3)A\nmore\n")
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Gate1()
	if err != nil {
		t.Fatal(err)
	}
	want := []parser.Failure{
		{Rule: parser.RuleUnmatchedLine, Sample: "edge-1", Input: "interfaces", Lines: []int{3}},
		{Rule: parser.RuleUnmatchedLine, Sample: "edge-2", Input: "version", Lines: []int{2}},
	}
	if len(res.Failures) != len(want) {
		t.Fatalf("failures:\n%s", describe(res.Failures))
	}
	for i, w := range want {
		g := res.Failures[i]
		if g.Rule != w.Rule || g.Sample != w.Sample || g.Input != w.Input || !reflect.DeepEqual(g.Lines, w.Lines) {
			t.Errorf("failure %d = %+v, want %+v", i, g, w)
		}
	}
	checkResultJSON(t, "gate1_result", res)
	// The check's failure report carries the set.
	cr, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(cr.Reports) != 2 {
		t.Fatalf("reports = %+v", cr.Reports)
	}
	r := cr.Reports[0]
	if r.Sample != "edge-1" || r.Input != "" || !reflect.DeepEqual(r.Inputs, map[string]string{"interfaces": "Gi0/0 192.0.2.1 up\n\nodd line\n", "version": "Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n"}) {
		t.Errorf("report = %+v", r)
	}
	if r2 := cr.Reports[1]; r2.Sample != "edge-2" || r2.Inputs["interfaces"] != "" || len(r2.Inputs) != 2 || !reflect.DeepEqual(r2.ExpectEmptyInputs, []string{"interfaces"}) {
		t.Errorf("edge-2 report = %+v", r2)
	}
	data := checkResultFits(t, cr)
	if !strings.Contains(string(data), `"inputs":{"interfaces":"","version":`) {
		t.Errorf("an empty capture isn't kept in the report: %s", data)
	}
}

// miSchema describes the multi-input fixture's output.
const miSchema = `module example-os-1-2-3-a-interfaces-with-version {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:interfaces-with-version";
  prefix iwv;
  revision 2026-12-03;
  container interfaces-with-version {
    config false;
    list interfaces {
      key name;
      leaf name { type string; }
      leaf ip { type string; }
      leaf status { type string; }
    }
    container ver {
      leaf version { type string; }
      leaf dev { type string; }
      leaf uptime { type string; }
    }
  }
}
`

const (
	miModule  = "example-os-1-2-3-a-interfaces-with-version"
	miIfGroup = `<group name="interfaces*" input="interfaces" yang="` + miModule + `:interfaces-with-version/interfaces">`
	miVerTag  = `<group name="ver" input="version" yang="` + miModule + `:interfaces-with-version/ver">`
)

// withSchema returns the fixture parser with miSchema and both groups
// bound.
func withSchema(t *testing.T) fstest.MapFS {
	t.Helper()
	f := multiInputParser(t)
	tmpl := string(f["template.ttp"].Data)
	tmpl = strings.Replace(tmpl, `<group name="interfaces*" input="interfaces">`, miIfGroup, 1)
	tmpl = strings.Replace(tmpl, `<group name="ver" input="version">`, miVerTag, 1)
	f["template.ttp"].Data = []byte(tmpl)
	f["schema.yang"] = &fstest.MapFile{Data: []byte(miSchema)}
	return f
}

func gate2Of(t *testing.T, f fstest.MapFS) *parser.Gate2Result {
	t.Helper()
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	res, err := runGate2(t, p)
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "gate2_result", res)
	return res
}

// Gate 2 judges each input's element of the output: an input listed
// under expect_empty must give no record, and every other input one.
func TestGate2PerInputEmpty(t *testing.T) {
	if res := gate2Of(t, withSchema(t)); !res.Passed {
		t.Fatalf("gate 2:\n%s", describe(res.Failures))
	}
	cases := []struct {
		name, old, new string
		want           parser.Failure
	}{
		{"unlisted empty input", "    expect_empty: [interfaces]\n", "", parser.Failure{Rule: parser.RuleEmptyOutput, Sample: "edge-2", Input: "interfaces"}},
		{"listed input with records", "expect_empty: [interfaces]", "expect_empty: [interfaces, version]", parser.Failure{Rule: parser.RuleExpectEmpty, Sample: "edge-2", Input: "version"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := withSchema(t)
			m := string(f["manifest.yaml"].Data)
			if !strings.Contains(m, c.old) {
				t.Fatal("fixture edit doesn't apply")
			}
			setManifest(f, strings.Replace(m, c.old, c.new, 1))
			res := gate2Of(t, f)
			if res.Passed || len(res.Failures) != 1 {
				t.Fatalf("gate 2:\n%s", describe(res.Failures))
			}
			g := res.Failures[0]
			if g.Rule != c.want.Rule || g.Sample != c.want.Sample || g.Input != c.want.Input || !strings.Contains(g.Message, `"`+c.want.Input+`"`) {
				t.Errorf("failure = %+v, want %+v", g, c.want)
			}
		})
	}
	// An empty version capture, unlisted, fails on its own input even
	// when the interfaces capture has records.
	f := withSchema(t)
	f["samples/edge-1/version.txt"].Data = nil
	res := gate2Of(t, f)
	if len(res.Failures) != 1 || res.Failures[0].Rule != parser.RuleEmptyOutput || res.Failures[0].Sample != "edge-1" || res.Failures[0].Input != "version" {
		t.Errorf("gate 2:\n%s", describe(res.Failures))
	}
}

// The elements of the output follow the template's top-level groups, not
// the input names: per-input empty checks follow the same order.
func TestGate2PerInputEmptyFollowsTemplateOrder(t *testing.T) {
	f := withSchema(t)
	tmpl := string(f["template.ttp"].Data)
	i := strings.Index(tmpl, "<group name=\"ver\"")
	f["template.ttp"].Data = []byte(tmpl[i:] + tmpl[:i])
	if res := gate2Of(t, f); !res.Passed {
		t.Fatalf("gate 2:\n%s", describe(res.Failures))
	}
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	pr, err := p.ParseInputs("x", map[string][]byte{"interfaces": []byte("Gi0/0 192.0.2.1 up\n"), "version": nil}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(pr.Output) != `[{},{"interfaces":[{"ip":"192.0.2.1","name":"Gi0/0","status":"up"}]}]` {
		t.Errorf("output = %s", pr.Output)
	}
	g2 := pr.Sample.Gate2
	if g2 == nil || len(g2.Failures) != 1 || g2.Failures[0].Input != "version" || g2.Failures[0].Rule != parser.RuleEmptyOutput {
		t.Errorf("gate 2 = %+v", g2)
	}
}

// Two inputs' top-level data groups may not share a name; groups of one
// input may, and void groups don't count.
func TestGate2InputGroupName(t *testing.T) {
	f := withSchema(t)
	tmpl := strings.Replace(string(f["template.ttp"].Data), `<group name="ver" input="version"`, `<group name="interfaces.ver" input="version"`, 1)
	f["template.ttp"].Data = []byte(tmpl)
	res := gate2Of(t, f)
	var got []parser.Failure
	for _, g := range res.Failures {
		if g.Rule == parser.RuleInputGroupName {
			got = append(got, g)
		}
	}
	if len(got) != 1 || got[0].TemplateLine != 4 || !strings.Contains(got[0].Message, `share the name "interfaces"`) || got[0].Sample != "" {
		t.Errorf("failures:\n%s", describe(res.Failures))
	}

	// Two groups of one input share a name; a void group of the other
	// input shares it too.
	f = withSchema(t)
	tmpl = string(f["template.ttp"].Data) + `<group name="interfaces*" input="interfaces" yang="` + miModule + `:interfaces-with-version/interfaces">
{{ name }} {{ ip }} {{ status }} extra
</group>
<group name="interfaces" void="" input="version">
never {{ _start_ }}
</group>
`
	f["template.ttp"].Data = []byte(tmpl)
	for _, g := range gate2Of(t, f).Failures {
		if g.Rule == parser.RuleInputGroupName {
			t.Errorf("unexpected: %+v", g)
		}
	}
}

// yang= binding coverage is judged over every top-level group, whatever
// its input: an unbound group of one input fails.
func TestGate2BindingCoverageAcrossInputs(t *testing.T) {
	f := withSchema(t)
	f["template.ttp"].Data = []byte(strings.Replace(string(f["template.ttp"].Data), miVerTag, `<group name="ver" input="version">`, 1))
	res := gate2Of(t, f)
	if len(res.Failures) != 1 || res.Failures[0].Rule != parser.RuleSchemaBinding || !strings.Contains(res.Failures[0].Message, `group "ver" is a data group with no yang= binding`) {
		t.Errorf("failures:\n%s", describe(res.Failures))
	}
}

// ParseInputs runs gate 1 and gate 2 on a set of captures and returns one
// output document.
func TestParseInputs(t *testing.T) {
	p, err := parser.Load(withSchema(t), ".")
	if err != nil {
		t.Fatal(err)
	}
	set := map[string][]byte{"interfaces": []byte("Gi0/3 203.0.113.9 up\n"), "version": []byte("Example OS Software, Version 1.2(3)A\n")}
	pr, err := p.ParseInputs("lab", set, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !pr.Passed || pr.Report != nil || pr.Sample.Sample != "lab" || string(pr.Output) != `[{"interfaces":[{"ip":"203.0.113.9","name":"Gi0/3","status":"up"}]},{"ver":{"version":"1.2(3)A"}}]` {
		t.Errorf("parse = %+v, output %s", pr, pr.Output)
	}
	checkResultFits(t, pr)

	// expect-empty by input.
	set["interfaces"] = nil
	if pr, err = p.ParseInputs("lab", set, nil); err != nil || pr.Passed || pr.Sample.Gate2.Failures[0].Input != "interfaces" {
		t.Errorf("empty unlisted: %+v, %v", pr, err)
	}
	if pr.Report == nil || pr.Report.Inputs["interfaces"] != "" || len(pr.Report.Inputs) != 2 || pr.Report.ExpectEmptyInputs != nil {
		t.Errorf("report = %+v", pr.Report)
	}
	pr, err = p.ParseInputs("lab", set, &parser.ParseOptions{ExpectEmptyInputs: []string{"interfaces", "interfaces"}})
	if err != nil || !pr.Passed {
		t.Errorf("empty listed: %+v, %v", pr, err)
	}

	// A gate 1 failure is reported on its capture.
	set["version"] = []byte("Example OS Software, Version 1.2(3)A\nodd\n")
	pr, err = p.ParseInputs("lab", set, &parser.ParseOptions{ExpectEmptyInputs: []string{"interfaces"}})
	if err != nil {
		t.Fatal(err)
	}
	if f := pr.Sample.Gate1.Failures; pr.Passed || len(f) != 1 || f[0].Sample != "lab" || f[0].Input != "version" || f[0].Lines[0] != 2 {
		t.Errorf("gate 1 = %+v", pr.Sample.Gate1)
	}
	if pr.Report == nil || !reflect.DeepEqual(pr.Report.ExpectEmptyInputs, []string{"interfaces"}) || pr.Report.Input != "" {
		t.Errorf("report = %+v", pr.Report)
	}
	data := checkResultFits(t, pr)
	if strings.Contains(string(data), `"input":"`) && !strings.Contains(string(data), `"input":"version"`) {
		t.Errorf("a set's report carries input text: %s", data)
	}

	refusals := []struct {
		name  string
		set   map[string][]byte
		opts  *parser.ParseOptions
		want  string
		isErr error
	}{
		{"missing input", map[string][]byte{"interfaces": nil}, nil, `no capture of input "version"`, nil},
		{"extra input", map[string][]byte{"interfaces": nil, "version": nil, "clock": nil}, nil, `input "clock" isn't declared`, nil},
		{"undeclared expect-empty", map[string][]byte{"interfaces": nil, "version": nil}, &parser.ParseOptions{ExpectEmptyInputs: []string{"clock"}}, `expect-empty input "clock" isn't declared`, nil},
		{"whole expect-empty", map[string][]byte{"interfaces": nil, "version": nil}, &parser.ParseOptions{ExpectEmpty: true}, "by input", nil},
	}
	for _, c := range refusals {
		if _, err := p.ParseInputs("lab", c.set, c.opts); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	if _, err := p.ParseInputs("", set, nil); err == nil {
		t.Error("no name: no error")
	}
	single, err := parser.Load(goodParser(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := single.ParseInputs("x", set, nil); !errors.Is(err, parser.ErrNotMultiInput) {
		t.Errorf("single-command ParseInputs: err = %v", err)
	}
	if _, err := single.Parse("x", []byte("x\n"), &parser.ParseOptions{ExpectEmptyInputs: []string{"a"}}); err == nil {
		t.Error("single-command Parse with expect-empty inputs: no error")
	}
}

// A failure report's context samples are sample sets: the exclude
// exception judged over another sample's ignored header carries that
// sample's captures.
func TestContextSamplesAreSets(t *testing.T) {
	f := multiInputParser(t)
	f["template.ttp"].Data = []byte(`<group void="" input="interfaces">
Interface IP Status {{ _start_ }}
</group>
<group name="interfaces*" input="interfaces">
{{ name | exclude("Interface") }} {{ ip }} {{ status }}
</group>
<group name="ver" input="version">
Example OS Software, Version {{ version }}
{{ dev }} uptime is {{ uptime | ORPHRASE }}
</group>
`)
	f["samples/edge-1/interfaces.txt"].Data = []byte("Interface IP Status\nGi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 down\n")
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	if g1, err := p.Gate1(); err != nil || !g1.Passed {
		t.Fatalf("gate 1: %v\n%s", err, describe(g1.Failures))
	}
	pr, err := p.ParseInputs("lab", map[string][]byte{"interfaces": []byte("Gi0/3 203.0.113.9 up\n"), "version": []byte("odd\n")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Passed || pr.Report == nil || len(pr.Report.ContextSamples) != 1 {
		t.Fatalf("parse = %+v", pr)
	}
	cs := pr.Report.ContextSamples[0]
	if cs.Name != "edge-1" || cs.Input != "" || cs.Inputs["interfaces"] != "Interface IP Status\nGi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 down\n" || len(cs.Inputs) != 2 {
		t.Errorf("context sample = %+v", cs)
	}
	checkResultFits(t, pr)
	b, _ := json.Marshal(pr.Report)
	if !strings.Contains(string(b), `"context_samples":[{"name":"edge-1","input":"","inputs":{`) {
		t.Errorf("report JSON: %s", b)
	}
}

// A single-command parser's input= keeps its pre-v3 verdict: an allowlist
// breach, failing a generated template and warning on a person-made one,
// and no input-routing failure. input="Default_Input" names the one
// capture, so a person-made template passes.
func TestSingleCommandInputAttribute(t *testing.T) {
	const tmpl = "<group name=\"ver\" input=\"Default_Input\">\nExample OS Software, Version {{ version }}\n</group>\n"
	samples := map[string]string{"core-1": "Example OS Software, Version 1.2(3)A\n"}
	for _, c := range []struct {
		name, prov string
		strict     bool
	}{
		{"person-made", humanMade, false},
		{"person-made v2", "  generator: human\n  allowlist_version: 2\n", false},
		{"generated v2", generatedV2, true},
		{"generated v3", "  generator: model\n  model_id: example-model\n  allowlist_version: 3\n", true},
		{"generated v1", generatedV1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := gate1(t, c.prov, tmpl, samples)
			breaches := res.Warnings
			if c.strict {
				breaches = res.Failures
			}
			if len(routingFailures(res.Failures)) != 0 {
				t.Fatalf("input-routing failure on a single-command parser:\n%s", describe(res.Failures))
			}
			if len(breaches) != 1 || breaches[0].Rule != parser.RuleAllowlist || !strings.Contains(breaches[0].Message, "group attribute input= is not on the template allowlist") || breaches[0].TemplateLine != 1 {
				t.Fatalf("breaches:\n%s\nfailures:\n%s", describe(breaches), describe(res.Failures))
			}
			if c.strict {
				if res.Passed || len(res.Failures) != 1 || len(res.Warnings) != 0 {
					t.Errorf("generated: failures %s warnings %s", describe(res.Failures), describe(res.Warnings))
				}
			} else if !res.Passed || len(res.Failures) != 0 {
				t.Errorf("person-made: want pass with a warning, failures:\n%s", describe(res.Failures))
			}
		})
	}
	// input= naming no capture: the group parses nothing, so the line is
	// unmatched, as before; still no input-routing failure.
	res := gate1(t, humanMade, strings.Replace(tmpl, "Default_Input", "version", 1), samples)
	if len(routingFailures(res.Failures)) != 0 || len(res.Warnings) != 1 {
		t.Fatalf("input=\"version\": failures %s warnings %s", describe(res.Failures), describe(res.Warnings))
	}
	wantFail(t, res, parser.RuleUnmatchedLine)
}

// An input no group names is "never parsed" only when every top-level
// group routes to one input; beside a group with no input= (which parses
// every capture) the failure says only that no group names it.
func TestInputRoutingUnnamedInput(t *testing.T) {
	f := multiInputParser(t)
	f["template.ttp"].Data = []byte("<group name=\"interfaces*\" input=\"interfaces\">\n{{ name }} {{ ip }} {{ status }}\n</group>\n<group name=\"ver\">\nExample OS Software, Version {{ version }}\n</group>\n")
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Gate1()
	if err != nil {
		t.Fatal(err)
	}
	got := routingFailures(res.Failures)
	if len(got) != 2 || !strings.Contains(got[0].Message, `declared input "version" (show version) is named by no top-level group's input=`) {
		t.Fatalf("input-routing failures:\n%s", describe(got))
	}
	for _, f := range got {
		if strings.Contains(f.Message, "never pars") {
			t.Errorf("claims an input is never parsed: %s", f.Message)
		}
	}
}

// Output that isn't one element per input (results="per_template", which
// a person-made template may use with an allowlist warning) can't be
// judged input by input: gate 2 fails it loudly with input-output-shape,
// rather than judging the output as a whole.
func TestGate2PerInputShape(t *testing.T) {
	f := withSchema(t)
	f["template.ttp"].Data = []byte("<template results=\"per_template\">\n" + string(f["template.ttp"].Data) + "</template>\n")
	res := gate2Of(t, f)
	if res.Passed {
		t.Fatalf("gate 2 passed per_template output")
	}
	var shape []parser.Failure
	for _, g := range res.Failures {
		if g.Rule == parser.RuleInputOutputShape {
			shape = append(shape, g)
		}
	}
	if len(shape) != 2 || shape[0].Sample != "edge-1" || shape[1].Sample != "edge-2" || !strings.Contains(shape[0].Message, "one element per input") {
		t.Fatalf("gate 2:\n%s", describe(res.Failures))
	}
}

// A YANG failure on a multi-input parser's sample names the input whose
// capture holds its line: the bound group's input.
func TestGate2YANGErrorNamesInput(t *testing.T) {
	f := withSchema(t)
	schema := strings.Replace(miSchema, "leaf status { type string; }", "leaf status { type enumeration { enum up; enum down; } }", 1)
	schema = strings.Replace(schema, "leaf dev { type string; }", "leaf dev { type int32; }", 1)
	f["schema.yang"].Data = []byte(schema)
	f["samples/edge-1/interfaces.txt"].Data = []byte("Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.7 testing\n")
	res := gate2Of(t, f)
	type at struct {
		input string
		line  int
	}
	var got []at
	for _, g := range res.Failures {
		if g.Rule != parser.RuleYANGError || g.Sample != "edge-1" || len(g.Lines) != 1 {
			t.Fatalf("gate 2:\n%s", describe(res.Failures))
		}
		got = append(got, at{g.Input, g.Lines[0]})
	}
	// dev's string gets its type finding only, no range finding (#762).
	if want := []at{{"interfaces", 2}, {"version", 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("failures at %v, want %v:\n%s", got, want, describe(res.Failures))
	}
}
