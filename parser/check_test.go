package parser_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

func check(t *testing.T, f fixture) *parser.CheckResult {
	t.Helper()
	res, err := f.load(t).Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	checkResultJSON(t, "", res)
	for _, r := range res.Reports {
		checkResultJSON(t, "", r)
	}
	return res
}

func statuses(res *parser.CheckResult) map[string]string {
	out := map[string]string{}
	for _, s := range res.Samples {
		out[s.Sample] = s.Status
	}
	return out
}

func TestCheckPasses(t *testing.T) {
	res := check(t, fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample},
		expected: map[string]string{"edge-1": ifOutput}})
	if !res.Passed || len(res.Reports) != 0 {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("want pass, got %s", b)
	}
	s := res.Samples[0]
	if s.Gate2 == nil || !s.Gate2.Passed || s.Compare == nil || !s.Compare.Passed || !s.Gate1.Passed {
		t.Errorf("want every check run and passed: %+v", s)
	}
	want := parser.ParserRef{Path: ".", Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show interfaces brief", CommandStem: "show-interfaces-brief"}
	if res.Parser != want || res.Kind != parser.KindCheck || res.FormatVersion != parser.ResultFormatVersion {
		t.Errorf("unexpected header: %+v", res)
	}
}

// Check reports each sample with its own status: a pass, a gate 1
// failure, a gate 2 failure, a compare failure and an unapproved sample.
func TestCheckReportsEachSample(t *testing.T) {
	res := check(t, fixture{template: ifTemplate, schema: ifSchema,
		samples: map[string]string{
			"a-pass":       ifSample,
			"b-gate1":      ifSample + "Total: 2 interfaces\n",
			"c-gate2":      "Gi0/0 192.0.2.1 testing\n",
			"d-compare":    ifSample,
			"e-unapproved": ifSample,
		},
		expected: map[string]string{
			"a-pass":    ifOutput,
			"b-gate1":   ifOutput,
			"c-gate2":   `[{"interface": [{"ip": "192.0.2.1", "name": "Gi0/0", "status": "testing"}]}]`,
			"d-compare": strings.Replace(ifOutput, "198.51.100.2", "198.51.100.3", 1),
		}})
	want := map[string]string{"a-pass": "pass", "b-gate1": "fail", "c-gate2": "fail", "d-compare": "fail", "e-unapproved": "unapproved"}
	if got := statuses(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses = %v, want %v", got, want)
	}
	if res.Passed {
		t.Fatal("a check with failing and unapproved samples passed")
	}
	byName := map[string]parser.SampleResult{}
	for _, s := range res.Samples {
		byName[s.Sample] = s
	}
	if g := byName["b-gate1"].Gate1; g.Passed || g.Failures[0].Rule != parser.RuleUnmatchedLine {
		t.Errorf("b-gate1: want an unmatched-line gate 1 failure, got %+v", g)
	}
	if g := byName["c-gate2"].Gate2; g == nil || g.Passed || g.Failures[0].Rule != parser.RuleYANGError {
		t.Errorf("c-gate2: want a yang-error gate 2 failure, got %+v", g)
	}
	if c := byName["c-gate2"].Compare; c == nil || !c.Passed {
		t.Errorf("c-gate2: its output matches its approved output, got %+v", c)
	}
	c := byName["d-compare"].Compare
	if c == nil || c.Passed || c.Failures[0].Rule != parser.RuleOutputMismatch {
		t.Fatalf("d-compare: want an output-mismatch, got %+v", c)
	}
	wantDiff := []parser.Difference{{Path: "/0/interface/1/ip", Kind: parser.DiffChanged, Expected: json.RawMessage(`"198.51.100.3"`), Actual: json.RawMessage(`"198.51.100.2"`)}}
	if !reflect.DeepEqual(c.Failures[0].Differences, wantDiff) {
		t.Errorf("d-compare differences = %+v", c.Failures[0].Differences)
	}
	u := byName["e-unapproved"]
	if !u.Unapproved || u.Compare != nil || !u.Gate1.Passed || u.Gate2 == nil || !u.Gate2.Passed {
		t.Errorf("e-unapproved: want gates run and passed, no compare: %+v", u)
	}

	// One failure report per failing sample, in sample order; none for
	// the unapproved one.
	var reported []string
	for _, r := range res.Reports {
		reported = append(reported, r.Sample)
	}
	if want := []string{"b-gate1", "c-gate2", "d-compare"}; !reflect.DeepEqual(reported, want) {
		t.Errorf("reports for %v, want %v", reported, want)
	}
}

// A failure report holds enough to reproduce the failure: the sample's
// text, the template, the schema, both outputs and the failing rule.
func TestFailureReportReproduces(t *testing.T) {
	approved := strings.Replace(ifOutput, `"up"`, `"down"`, 1)
	res := check(t, fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample},
		expected: map[string]string{"edge-1": approved}})
	if len(res.Reports) != 1 {
		t.Fatalf("want one report, got %d", len(res.Reports))
	}
	r := res.Reports[0]
	if r.Kind != parser.KindFailureReport || r.Sample != "edge-1" || r.Input != ifSample || r.Template != ifTemplate || r.Schema != ifSchema || r.AllowlistVersion != parser.LatestAllowlistVersion() {
		t.Fatalf("report is missing what reproduces it: %+v", r)
	}
	if ds, err := parser.Compare(r.ApprovedOutput, []byte(approved)); err != nil || len(ds) != 0 {
		t.Errorf("approved_output isn't the approved output: %v %v", ds, err)
	}
	if ds, err := parser.Compare(r.Output, []byte(ifOutput)); err != nil || len(ds) != 0 {
		t.Errorf("output isn't the output: %v %v", ds, err)
	}
	if len(r.Failures) != 1 || r.Failures[0].Rule != parser.RuleOutputMismatch || r.Failures[0].Differences[0].Path != "/0/interface/0/status" {
		t.Errorf("want the output-mismatch rule with its difference, got:\n%s", describe(r.Failures))
	}

	// Re-running the report's inputs reproduces its failure.
	again := check(t, fixture{template: r.Template, schema: r.Schema,
		samples:  map[string]string{r.Sample: r.Input},
		expected: map[string]string{r.Sample: string(r.ApprovedOutput)}})
	if !reflect.DeepEqual(again.Reports[0].Failures, r.Failures) {
		t.Errorf("re-running the report gave other failures:\n%s", describe(again.Reports[0].Failures))
	}
}

// Parser-level failures (here a template line outside any group) fail
// every sample and lead every report.
func TestCheckParserLevelFailures(t *testing.T) {
	tmpl := "Total: {{ total | DIGIT }}\n" + ifTemplate
	res := check(t, fixture{template: tmpl, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample},
		expected: map[string]string{"edge-1": ifOutput}})
	if res.Passed || len(res.Failures) == 0 || res.Failures[0].Rule != parser.RuleOutsideGroup {
		t.Fatalf("want an outside-group parser failure, got:\n%s", describe(res.Failures))
	}
	if res.Samples[0].Status != parser.StatusFail || !res.Samples[0].Gate1.Passed {
		t.Errorf("want the sample failed by the parser failure alone: %+v", res.Samples[0])
	}
	if len(res.Reports) != 1 || res.Reports[0].Failures[0].Rule != parser.RuleOutsideGroup {
		t.Errorf("want the report to carry the parser failure: %+v", res.Reports)
	}
}

func TestCheckWithoutSamplesFails(t *testing.T) {
	res := check(t, fixture{template: ifTemplate, schema: ifSchema})
	if res.Passed || len(res.Failures) != 1 || res.Failures[0].Rule != parser.RuleNoSamples {
		t.Fatalf("want a no-samples failure, got:\n%s", describe(res.Failures))
	}
	if len(res.Reports) != 1 || res.Reports[0].Sample != "" {
		t.Errorf("want one parser report: %+v", res.Reports)
	}
}

// Without a schema there is no gate 2; a yang= binding then fails loudly.
func TestCheckWithoutSchema(t *testing.T) {
	plain := strings.Replace(ifTemplate, ` yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface"`, "", 1)
	res := check(t, fixture{template: plain, samples: map[string]string{"edge-1": ifSample}, expected: map[string]string{"edge-1": ifOutput}})
	if !res.Passed || res.Samples[0].Gate2 != nil {
		t.Fatalf("want pass with no gate 2: %+v", res)
	}
	res = check(t, fixture{template: ifTemplate, samples: map[string]string{"edge-1": ifSample}, expected: map[string]string{"edge-1": ifOutput}})
	if res.Passed || len(res.Failures) != 1 || res.Failures[0].Rule != parser.RuleSchemaMissing {
		t.Fatalf("want a schema-missing failure, got:\n%s", describe(res.Failures))
	}
}

func TestCheckApprovedOutputNotJSON(t *testing.T) {
	res := check(t, fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample},
		expected: map[string]string{"edge-1": `[[{"interface": `}})
	c := res.Samples[0].Compare
	if c == nil || c.Passed || c.Failures[0].Rule != parser.RuleApprovedOutput {
		t.Fatalf("want an approved-output failure, got %+v", c)
	}
	if res.Reports[0].ApprovedOutput != nil {
		t.Errorf("a report must stay JSON: approved_output should be left out")
	}
}

func TestCheckTemplateThatDoesNotCompile(t *testing.T) {
	res := check(t, fixture{template: "<group name=\"x\">\n{{ a | re(\"[\") }}\n</group>\n",
		samples: map[string]string{"edge-1": "a\n"}, expected: map[string]string{"edge-1": "[]"}})
	if res.Passed || res.Failures[0].Rule != parser.RuleCompile {
		t.Fatalf("want a compile failure, got:\n%s", describe(res.Failures))
	}
	if s := res.Samples[0]; s.Status != parser.StatusFail || s.Compare != nil || res.Reports[0].Output != nil {
		t.Errorf("a template that doesn't compile has no output to compare: %+v", s)
	}
}

func TestCheckIsDeterministic(t *testing.T) {
	f := fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"a": ifSample, "b": "Gi0/0 192.0.2.1 testing\nstray line\n"},
		expected: map[string]string{"a": `{"x": 1}`}}
	first, _ := json.Marshal(check(t, f))
	for i := 0; i < 5; i++ {
		again, _ := json.Marshal(check(t, f))
		if string(again) != string(first) {
			t.Fatalf("run %d differs:\n%s\n%s", i, first, again)
		}
	}
}

func TestParse(t *testing.T) {
	p := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	res, err := p.Parse("new-capture", []byte("Gi0/5 203.0.113.9 up\n"))
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", res)
	if !res.Passed || res.Report != nil || res.Sample.Sample != "new-capture" || res.Sample.Compare != nil || res.Sample.Gate2 == nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if ds, _ := parser.Compare([]byte(`[{"interface": [{"ip": "203.0.113.9", "name": "Gi0/5", "status": "up"}]}]`), res.Output); len(ds) != 0 {
		t.Errorf("output %s: %+v", res.Output, ds)
	}

	res, err = p.Parse("bad", []byte("Gi0/5 203.0.113.9 testing\nstray\n"))
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", res)
	if res.Passed || res.Report == nil || res.Sample.Status != parser.StatusFail {
		t.Fatalf("want a failure with a report: %+v", res)
	}
	if got := rules(res.Report.Failures); !reflect.DeepEqual(got, []string{parser.RuleUnmatchedLine, parser.RuleYANGError}) {
		t.Errorf("report rules = %v", got)
	}
	if res.Report.Input != "Gi0/5 203.0.113.9 testing\nstray\n" || res.Output == nil {
		t.Errorf("report input %q, output %s", res.Report.Input, res.Output)
	}
}
