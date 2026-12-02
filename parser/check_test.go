package parser_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
	res, err := p.Parse("new-capture", []byte("Gi0/5 203.0.113.9 up\n"), nil)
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

	res, err = p.Parse("bad", []byte("Gi0/5 203.0.113.9 testing\nstray\n"), nil)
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

func parse(t *testing.T, p *parser.Parser, name, text string, opts *parser.ParseOptions) *parser.ParseResult {
	t.Helper()
	res, err := p.Parse(name, []byte(text), opts)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	checkResultJSON(t, "", res)
	if res.Report != nil {
		checkResultJSON(t, "", res.Report)
	}
	return res
}

func TestParseRejectsAnEmptySampleName(t *testing.T) {
	p := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	if _, err := p.Parse("", []byte(ifSample), nil); err == nil {
		t.Fatal("Parse accepted an empty sample name")
	}
}

// An ad-hoc sample has no manifest entry, so empty output fails gate 2
// unless the caller says it expects none.
func TestParseEmptyOutput(t *testing.T) {
	p := fixture{template: ifNoneTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	res := parse(t, p, "none", "No interfaces configured\n", nil)
	if res.Passed || res.Sample.Gate2 == nil || res.Sample.Gate2.Failures[0].Rule != parser.RuleEmptyOutput {
		t.Fatalf("want an empty-output failure: %+v", res.Sample)
	}
	if res := parse(t, p, "none", "No interfaces configured\n", &parser.ParseOptions{ExpectEmpty: true}); !res.Passed {
		t.Fatalf("ExpectEmpty: want pass: %+v", res.Sample)
	}
	if res := parse(t, p, "edge-2", ifSample, &parser.ParseOptions{ExpectEmpty: true}); res.Passed || res.Sample.Gate2.Failures[0].Rule != parser.RuleExpectEmpty {
		t.Fatalf("ExpectEmpty with records: want an expect-empty failure: %+v", res.Sample)
	}
}

// tableNoHeader is tableSample without its header line.
var tableNoHeader = strings.SplitN(tableSample, "\n", 2)[1]

// Parse checks the template-level gate 1 rules over the parser's own
// samples too: the exclude exception qualifies through a library sample
// with the header, so a header-less sample passes.
func TestParseUsesTheParsersSamplesForTemplateRules(t *testing.T) {
	p := gateParser(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample})
	res := parse(t, p, "new", tableNoHeader, nil)
	if !res.Passed {
		t.Fatalf("want pass, got failures:\n%s\nsample: %+v", describe(res.Failures), res.Sample)
	}
	// The ad-hoc name may equal a library sample's: only its own sample
	// failures are kept.
	if res := parse(t, p, "edge-1", tableNoHeader, nil); !res.Passed || res.Sample.Sample != "edge-1" {
		t.Fatalf("same name as a library sample: want pass, got %+v %s", res.Sample, describe(res.Failures))
	}
	// Another library sample's failures are not this sample's.
	q := gateParser(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample, "edge-2": tableSample + "stray line\n"})
	if res := parse(t, q, "new", tableNoHeader, nil); !res.Passed {
		t.Fatalf("a failing library sample failed the ad-hoc one:\n%s\n%+v", describe(res.Failures), res.Sample)
	}
}

// reproduce rebuilds a parser from a failure report alone (its template,
// schema, provenance, context samples and sample) and checks it again.
func reproduce(t *testing.T, r parser.FailureReport) []parser.Failure {
	t.Helper()
	prov := "  generator: " + r.Generator + "\n"
	if r.Generator != parser.GeneratorHuman || r.AllowlistVersion != parser.LatestAllowlistVersion() {
		prov += fmt.Sprintf("  allowlist_version: %d\n", r.AllowlistVersion)
	}
	if r.HumanEdited {
		prov += "  human_edited: true\n"
	}
	f := fixture{provenance: prov, template: r.Template, schema: r.Schema, samples: map[string]string{}, expected: map[string]string{}}
	for _, c := range r.ContextSamples {
		f.samples[c.Name] = c.Input
	}
	p := f.load(t)
	if p.Manifest.Provenance.StrictAllowlist() != r.StrictAllowlist {
		t.Fatalf("the report's provenance gives strict %v, the report says %v", p.Manifest.Provenance.StrictAllowlist(), r.StrictAllowlist)
	}
	res := parse(t, p, r.Sample, r.Input, &parser.ParseOptions{ExpectEmpty: r.ExpectEmpty})
	if res.Report == nil {
		t.Fatalf("re-running the report passed")
	}
	var out []parser.Failure
	for _, f := range res.Report.Failures {
		if f.Rule != parser.RuleOutputMismatch {
			out = append(out, f)
		}
	}
	return out
}

func withoutCompare(fs []parser.Failure) []parser.Failure {
	var out []parser.Failure
	for _, f := range fs {
		if f.Rule != parser.RuleOutputMismatch && f.Rule != parser.RuleApprovedOutput {
			out = append(out, f)
		}
	}
	return out
}

// A report on a header-less sample carries the samples whose ignored
// lines qualify the exclude, so it re-runs to the same result.
func TestFailureReportCarriesExcludeContext(t *testing.T) {
	p := gateParser(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample, "edge-2": tableSample})
	res := parse(t, p, "new", tableNoHeader+"stray line\n", nil)
	if res.Passed || res.Report == nil {
		t.Fatalf("want a failure: %+v", res)
	}
	r := *res.Report
	if got := rules(r.Failures); !reflect.DeepEqual(got, []string{parser.RuleUnmatchedLine}) {
		t.Fatalf("want only the unmatched line, got:\n%s", describe(r.Failures))
	}
	if len(r.ContextSamples) != 1 || r.ContextSamples[0].Name != "edge-1" || r.ContextSamples[0].Input != tableSample {
		t.Fatalf("want edge-1 as context, got %+v", r.ContextSamples)
	}
	if got := reproduce(t, r); !reflect.DeepEqual(got, r.Failures) {
		t.Errorf("re-running the report gave other failures:\n%s\nwant:\n%s", describe(got), describe(r.Failures))
	}

	// A sample with the header needs no context; Check's reports carry
	// it too.
	if res := parse(t, p, "new", tableSample+"stray line\n", nil); len(res.Report.ContextSamples) != 0 {
		t.Errorf("a sample with the header needs no context: %+v", res.Report.ContextSamples)
	}
	q := gateParser(t, generatedV2, tableExclude, map[string]string{"edge-1": tableSample, "edge-2": tableNoHeader + "stray line\n"})
	cr, err := q.Check()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range cr.Reports {
		checkResultJSON(t, "", r)
		if r.Sample != "edge-2" {
			continue
		}
		if len(r.ContextSamples) != 1 || r.ContextSamples[0].Name != "edge-1" {
			t.Fatalf("check report context = %+v", r.ContextSamples)
		}
		if got, want := reproduce(t, r), withoutCompare(r.Failures); !reflect.DeepEqual(got, want) {
			t.Errorf("re-running the check report gave other failures:\n%s\nwant:\n%s", describe(got), describe(want))
		}
	}
}

// A report carries the provenance that makes an allowlist breach a
// failure rather than a warning, so a re-run decides the same way.
func TestFailureReportCarriesAllowlistStrictness(t *testing.T) {
	tmpl := "<group name=\"a\">\n{{ name | upper }} {{ status }}\n</group>\n"
	p := gateParser(t, generatedV2, tmpl, map[string]string{"s": "Gi0/0 up\n"})
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", res)
	if len(res.Reports) != 1 {
		t.Fatalf("want one report, got %+v", res.Reports)
	}
	r := res.Reports[0]
	checkResultJSON(t, "", r)
	if !r.StrictAllowlist || r.Generator != parser.GeneratorModel || r.HumanEdited || r.AllowlistVersion != 2 {
		t.Fatalf("report provenance: generator %q human_edited %v strict %v version %d", r.Generator, r.HumanEdited, r.StrictAllowlist, r.AllowlistVersion)
	}
	if got, want := reproduce(t, r), withoutCompare(r.Failures); !reflect.DeepEqual(got, want) || !slices.Contains(rules(got), parser.RuleAllowlist) {
		t.Errorf("re-running gave:\n%s\nwant:\n%s", describe(got), describe(want))
	}
}

// The output is written as Python TTP writes it: a whole float keeps
// ".0", and nothing is HTML-escaped. NaN and Infinity fail loudly.
func TestParseOutputIsPythonJSON(t *testing.T) {
	load := func(conv string) *parser.Parser {
		tmpl := "<group name=\"g\">\nload {{ v | re(\"\\S+\")" + conv + " }}\n</group>\n"
		return fixture{template: tmpl, samples: map[string]string{"s": "load 3\n"}}.load(t)
	}
	asFloat := parse(t, load(" | to_float"), "x", "load 3\n", nil)
	asInt := parse(t, load(" | to_int"), "x", "load 3\n", nil)
	if string(asFloat.Output) != `[{"g":{"v":3.0}}]` || string(asInt.Output) != `[{"g":{"v":3}}]` {
		t.Fatalf("float output %s, int output %s", asFloat.Output, asInt.Output)
	}
	ds, err := parser.Compare(asFloat.Output, asInt.Output)
	if err != nil || len(ds) != 1 || ds[0].Path != "/0/g/v" || string(ds[0].Expected) != "3.0" || string(ds[0].Actual) != "3" {
		t.Errorf("compare must tell 3.0 from 3: %+v %v", ds, err)
	}
	f := fixture{template: "<group name=\"g\">\nload {{ v | re(\"\\S+\") | to_float }}\n</group>\n",
		samples: map[string]string{"s": "load 3\n"}, expected: map[string]string{"s": `[{"g": {"v": 3.0}}]`}}
	if res := check(t, f); !res.Passed {
		t.Fatalf("approved 3.0 must match: %+v", res.Samples)
	}
	f.expected["s"] = `[{"g": {"v": 3}}]`
	if res := check(t, f); res.Passed {
		t.Fatalf("approved 3 must not match 3.0")
	}

	for _, in := range []string{"nan", "inf", "-inf"} {
		res := parse(t, load(" | to_float"), "x", "load "+in+"\n", nil)
		if res.Passed || res.Output != nil {
			t.Fatalf("%s: want a failure and no output: %+v", in, res)
		}
		fs := res.Sample.Gate1.Failures
		if len(fs) != 1 || fs[0].Rule != parser.RuleNonFiniteNumber || !strings.Contains(fs[0].Message, "/0/g/v") {
			t.Errorf("%s: want one %s failure naming /0/g/v, got:\n%s", in, parser.RuleNonFiniteNumber, describe(fs))
		}
	}

	html := parse(t, load(""), "x", "load <a&b>\n", nil)
	if string(html.Output) != `[{"g":{"v":"<a&b>"}}]` {
		t.Errorf("want <a&b> written as it is, got %s", html.Output)
	}
}

// SetLibrary names the library a result was run over, in the result and in
// every failure report it holds.
func TestSetLibrary(t *testing.T) {
	const id, digest = "5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69", "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	res := check(t, fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample, "edge-2": ifSample},
		expected: map[string]string{"edge-1": strings.Replace(ifOutput, `"up"`, `"down"`, 1), "edge-2": ifOutput + " x"}})
	if len(res.Reports) != 2 || res.LibraryID != "" || res.Reports[0].LibraryDigest != "" {
		t.Fatalf("a standalone check has no library: %+v", res)
	}
	res.SetLibrary(id, digest)
	checkResultJSON(t, "", res)
	if res.LibraryID != id || res.LibraryDigest != digest {
		t.Errorf("check result: want library %s %s, got %q %q", id, digest, res.LibraryID, res.LibraryDigest)
	}
	for _, r := range res.Reports {
		if r.LibraryID != id || r.LibraryDigest != digest {
			t.Errorf("want library %s %s, got %q %q", id, digest, r.LibraryID, r.LibraryDigest)
		}
		checkResultJSON(t, "failure_report", r)
	}

	p := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	pr := parse(t, p, "bad", "stray\n", nil)
	pr.SetLibrary(id, digest)
	checkResultJSON(t, "", pr)
	if pr.LibraryID != id || pr.Report == nil || pr.Report.LibraryDigest != digest {
		t.Errorf("parse result: %+v", pr)
	}
}
