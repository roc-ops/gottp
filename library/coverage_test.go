package library_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const coverageParser = "example-os/1-2-3-a/show-interfaces-brief"

// coverageMarker and coverageName are sample text that must never reach a
// coverage result: the unmatched line's text and a captured value.
const (
	coverageMarker = "zq-marker-7781"
	coverageName   = "Tunnelzq9381"
)

// coverageLibrary has one parser with a schema: template line 3 matches no
// sample, edge-1's line 1 is ignored by a void group and its line 4 is
// unmatched, and the schema's description and mtu leaves are filled by no
// approved output (edge-2 has none: it is unapproved).
func coverageLibrary() fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
	}
	d := coverageParser + "/"
	v := fstest.MapFS{}
	v[d+"manifest.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n  generator: human\n" +
		"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  edge-2:\n    software_version: 1.2(3)A\n    version_source: asserted\n")}
	v[d+"template.ttp"] = &fstest.MapFile{Data: []byte(`<group name="interfaces*" yang="ex-sib:interfaces/interface">
{{ name }} {{ ip | IP }} {{ status }}
Description: {{ description | ORPHRASE }}
</group>
<group void="">
Interface IP Status {{ _start_ }}
</group>
`)}
	v[d+"schema.yang"] = &fstest.MapFile{Data: []byte(`module ex-sib {
  yang-version 1.1;
  namespace "urn:example:parsers:ex-sib";
  prefix sib;
  container interfaces {
    config false;
    list interface {
      key name;
      leaf name { type string; }
      leaf ip { type string; }
      leaf status { type string; }
      leaf description { type string; }
      container counters {
        leaf mtu { type uint32; }
      }
    }
  }
}
`)}
	v[d+"samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("Interface IP Status\n" + coverageName + " 192.0.2.1 up\nGi0/1 198.51.100.2 down\n%% " + coverageMarker + " %%\n\n")}
	v[d+"expected/edge-1.json"] = &fstest.MapFile{Data: []byte(`[{"interfaces": [{"ip": "192.0.2.1", "name": "` + coverageName + `", "status": "up"}, {"ip": "198.51.100.2", "name": "Gi0/1", "status": "down"}]}]` + "\n")}
	v[d+"samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("Gi0/2 203.0.113.9 up\n")}
	placeAll(f, v)
	return f
}

func runCoverage(t *testing.T, f fstest.MapFS, opts *library.CoverageOptions) (*library.CoverageResult, []byte) {
	t.Helper()
	res, err := library.Coverage(f, opts)
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	testSchemaOnce.Do(func() { testSchemaOnce.s, testSchemaOnce.err = jsonschema.Compile(parser.ResultSchema()) })
	if testSchemaOnce.err != nil {
		t.Fatal(testSchemaOnce.err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := testSchemaOnce.s.Validate(doc); err != nil {
		t.Fatalf("coverage result doesn't fit the published result schema: %v\n%s", err, b)
	}
	return res, b
}

func pct(v float64) *float64 { return &v }

func TestCoverageReportsGapsExactly(t *testing.T) {
	res, b := runCoverage(t, coverageLibrary(), nil)
	if len(res.Problems) != 0 || len(res.Parsers) != 1 {
		t.Fatalf("problems %v, parsers %d", res.Problems, len(res.Parsers))
	}
	c := res.Parsers[0]
	if c.Parser.Path != coverageParser || len(c.Inputs) != 1 || c.Inputs[0].Input != "" {
		t.Fatalf("parser %+v, inputs %+v", c.Parser, c.Inputs)
	}
	in := c.Inputs[0]
	wantLines := []parser.TemplateLineCoverage{
		{Line: 2, Group: "interfaces*", PatternIndex: 0, Matches: 3, Samples: []string{"edge-1", "edge-2"}},
		{Line: 3, Group: "interfaces*", PatternIndex: 1, Matches: 0, Samples: []string{}},
		{Line: 6, Group: "", PatternIndex: 0, Void: true, Matches: 1, Samples: []string{"edge-1"}},
	}
	if !reflect.DeepEqual(in.TemplateLines, wantLines) {
		t.Errorf("template lines = %+v\nwant %+v", in.TemplateLines, wantLines)
	}
	wantSamples := []parser.SampleCoverage{
		{Sample: "edge-1", Lines: 4, Matched: 2, Ignored: 1, Unmatched: 1, UnmatchedLines: []int{4}},
		{Sample: "edge-2", Lines: 1, Matched: 1, UnmatchedLines: []int{}},
	}
	if !reflect.DeepEqual(in.Samples, wantSamples) {
		t.Errorf("samples = %+v\nwant %+v", in.Samples, wantSamples)
	}
	wantLeaves := []parser.LeafCoverage{
		{Path: "/interfaces/interface/counters/mtu", Samples: []string{}},
		{Path: "/interfaces/interface/description", Samples: []string{}},
		{Path: "/interfaces/interface/ip", Filled: true, Samples: []string{"edge-1"}},
		{Path: "/interfaces/interface/name", Filled: true, Samples: []string{"edge-1"}},
		{Path: "/interfaces/interface/status", Filled: true, Samples: []string{"edge-1"}},
	}
	if !reflect.DeepEqual(c.Leaves, wantLeaves) {
		t.Errorf("leaves = %+v\nwant %+v", c.Leaves, wantLeaves)
	}
	want := parser.CoverageSummary{
		LineSummary: parser.LineSummary{
			TemplateLines: 3, TemplateLinesExercised: 2, TemplateLinesPercent: pct(66.7),
			SampleLines: 5, SampleLinesMatched: 3, SampleLinesIgnored: 1, SampleLinesUnmatched: 1,
			SampleLinesMatchedPercent: pct(60), SampleLinesIgnoredPercent: pct(20),
		},
		Samples: 2, ApprovedOutputs: 1, Leaves: 5, LeavesFilled: 3, LeavesPercent: pct(60),
	}
	if !reflect.DeepEqual(c.Summary, want) {
		t.Errorf("summary = %s\nwant %s", js(c.Summary), js(want))
	}
	if !reflect.DeepEqual(in.Summary, want.LineSummary) {
		t.Errorf("input summary = %s\nwant %s", js(in.Summary), js(want.LineSummary))
	}
	wantLib := library.CoverageSummary{Parsers: 1, CoverageSummary: want}
	if !reflect.DeepEqual(res.Summary, wantLib) {
		t.Errorf("library summary = %s\nwant %s", js(res.Summary), js(wantLib))
	}
	// Names, line numbers and counts only: never sample text.
	for _, s := range []string{coverageMarker, coverageName, "192.0.2.1", "198.51.100.2", "203.0.113.9"} {
		if strings.Contains(string(b), s) {
			t.Errorf("the result quotes sample text %q:\n%s", s, b)
		}
	}
}

// A parser with no schema reports no leaves, and no leaf percentage.
func TestCoverageNoSchemaNoLeaves(t *testing.T) {
	f := coverageLibrary()
	placeView(f, parser.File{Path: coverageParser + "/schema.yang"}) // no schema
	replaceInView(f, coverageParser+"/template.ttp", ` yang="ex-sib:interfaces/interface"`, "")
	res, _ := runCoverage(t, f, nil)
	c := res.Parsers[0]
	if len(c.Leaves) != 0 || c.Summary.Leaves != 0 || c.Summary.LeavesPercent != nil || res.Summary.LeavesPercent != nil {
		t.Errorf("leaves %+v, summary %s", c.Leaves, js(c.Summary))
	}
	if c.Summary.TemplateLinesExercised != 2 {
		t.Errorf("summary %s", js(c.Summary))
	}
}

// A multi-input parser reports template and sample lines per input, and
// the library summary adds up from the parsers'.
func TestCoverageMultiInput(t *testing.T) {
	res, b := runCoverage(t, multiInputFS(t), nil)
	if len(res.Problems) != 0 || len(res.Parsers) != 2 {
		t.Fatalf("problems %v, parsers %d", res.Problems, len(res.Parsers))
	}
	c := res.Parsers[0]
	if c.Parser.Path != multiInputParser {
		t.Fatalf("first parser %s", c.Parser.Path)
	}
	want := []parser.InputCoverage{
		{
			Input: "interfaces",
			TemplateLines: []parser.TemplateLineCoverage{
				{Line: 2, Group: "interfaces*", Matches: 2, Samples: []string{"edge-1"}},
			},
			Samples: []parser.SampleCoverage{
				{Sample: "edge-1", Lines: 2, Matched: 2, UnmatchedLines: []int{}},
				{Sample: "edge-2", UnmatchedLines: []int{}},
			},
			Summary: parser.LineSummary{TemplateLines: 1, TemplateLinesExercised: 1, TemplateLinesPercent: pct(100), SampleLines: 2, SampleLinesMatched: 2, SampleLinesMatchedPercent: pct(100), SampleLinesIgnoredPercent: pct(0)},
		},
		{
			Input: "version",
			TemplateLines: []parser.TemplateLineCoverage{
				{Line: 5, Group: "ver", Matches: 2, Samples: []string{"edge-1", "edge-2"}},
				{Line: 6, Group: "ver", PatternIndex: 1, Matches: 1, Samples: []string{"edge-1"}},
			},
			Samples: []parser.SampleCoverage{
				{Sample: "edge-1", Lines: 2, Matched: 2, UnmatchedLines: []int{}},
				{Sample: "edge-2", Lines: 1, Matched: 1, UnmatchedLines: []int{}},
			},
			Summary: parser.LineSummary{TemplateLines: 2, TemplateLinesExercised: 2, TemplateLinesPercent: pct(100), SampleLines: 3, SampleLinesMatched: 3, SampleLinesMatchedPercent: pct(100), SampleLinesIgnoredPercent: pct(0)},
		},
	}
	if !reflect.DeepEqual(c.Inputs, want) {
		t.Errorf("inputs = %s\nwant %s", js(c.Inputs), js(want))
	}
	if len(c.Leaves) != 0 || c.Summary.TemplateLines != 3 || c.Summary.TemplateLinesExercised != 3 || c.Summary.SampleLines != 5 || c.Summary.Samples != 2 || c.Summary.ApprovedOutputs != 1 {
		t.Errorf("summary %s, leaves %v", js(c.Summary), c.Leaves)
	}

	// The library's counts are the sums of its parsers'.
	var sum library.CoverageSummary
	for _, p := range res.Parsers {
		s := p.Summary
		sum.Parsers++
		sum.TemplateLines += s.TemplateLines
		sum.TemplateLinesExercised += s.TemplateLinesExercised
		sum.SampleLines += s.SampleLines
		sum.SampleLinesMatched += s.SampleLinesMatched
		sum.SampleLinesIgnored += s.SampleLinesIgnored
		sum.SampleLinesUnmatched += s.SampleLinesUnmatched
		sum.Samples += s.Samples
		sum.SamplesNotParsed += s.SamplesNotParsed
		sum.ApprovedOutputs += s.ApprovedOutputs
		sum.Leaves += s.Leaves
		sum.LeavesFilled += s.LeavesFilled
	}
	got := res.Summary
	got.TemplateLinesPercent, got.SampleLinesMatchedPercent, got.SampleLinesIgnoredPercent, got.LeavesPercent = nil, nil, nil, nil
	if !reflect.DeepEqual(got, sum) || sum.Parsers != 2 {
		t.Errorf("library summary = %s\nsum of parsers = %s", js(got), js(sum))
	}
	if res.Summary.TemplateLinesPercent == nil || *res.Summary.TemplateLinesPercent != percentOf(sum.TemplateLinesExercised, sum.TemplateLines) {
		t.Errorf("library template percent = %v", res.Summary.TemplateLinesPercent)
	}
	for _, s := range []string{"lab-rtr-alpha", "198.51.100.7", "3 days"} {
		if strings.Contains(string(b), s) {
			t.Errorf("the result quotes sample text %q", s)
		}
	}
}

func percentOf(n, d int) float64 {
	v := float64(n) * 1000 / float64(d)
	return float64(int64(v+0.5)) / 10
}

// A selection works as gottp test's does.
func TestCoverageSelection(t *testing.T) {
	res, _ := runCoverage(t, multiInputFS(t), &library.CoverageOptions{Paths: []string{singleParser}})
	if len(res.Parsers) != 1 || res.Parsers[0].Parser.Path != singleParser || res.SelectionEmpty {
		t.Fatalf("parsers %+v", res.Parsers)
	}
	if _, err := library.Coverage(multiInputFS(t), &library.CoverageOptions{Paths: []string{"nope"}}); err == nil {
		t.Errorf("a path that isn't a folder is accepted")
	}
}

// SkipUnapproved reports a model-made, unapproved parser without running
// its template: unapproved, with no details, and out of the summary.
func TestCoverageSkipUnapproved(t *testing.T) {
	f := coverageLibrary()
	replaceInView(f, coverageParser+"/manifest.yaml", "  generator: human\n", "  generator: model\n  model_id: example-model\n  created: 2026-12-01T10:00:00Z\n  allowlist_version: 2\n")
	res, _ := runCoverage(t, f, &library.CoverageOptions{SkipUnapproved: true})
	c := res.Parsers[0]
	if !c.Unapproved || len(c.Inputs) != 0 || len(c.Leaves) != 0 || c.Summary != (parser.CoverageSummary{}) {
		t.Errorf("unapproved parser = %s", js(c))
	}
	if res.Summary.Parsers != 1 || res.Summary.ParsersUnapproved != 1 || res.Summary.TemplateLines != 0 {
		t.Errorf("summary = %s", js(res.Summary))
	}
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Leaves are found through a bound container's nested groups, by the
// keys the approved output holds where the bound group's records are.
func TestCoverageLeavesThroughNestedGroups(t *testing.T) {
	f := coverageLibrary()
	d := coverageParser + "/"
	v := fstest.MapFS{}
	v[d+"template.ttp"] = &fstest.MapFile{Data: []byte(`<group name="system" yang="ex-sib:system">
hostname {{ hostname }}
<group name="users*">
user {{ uname }}
</group>
</group>
`)}
	v[d+"schema.yang"] = &fstest.MapFile{Data: []byte(`module ex-sib {
  yang-version 1.1;
  namespace "urn:example:parsers:ex-sib";
  prefix sib;
  container system {
    config false;
    leaf hostname { type string; }
    list users {
      key uname;
      leaf uname { type string; }
      leaf role { type string; }
    }
  }
}
`)}
	v[d+"samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("hostname lab-zq1\nuser ops\n")}
	v[d+"expected/edge-1.json"] = &fstest.MapFile{Data: []byte(`[{"system": {"hostname": "lab-zq1", "users": [{"uname": "ops"}]}}]` + "\n")}
	v[d+"samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("hostname lab-zq2\n")}
	placeAll(f, v)
	res, _ := runCoverage(t, f, nil)
	want := []parser.LeafCoverage{
		{Path: "/system/hostname", Filled: true, Samples: []string{"edge-1"}},
		{Path: "/system/users/role", Samples: []string{}},
		{Path: "/system/users/uname", Filled: true, Samples: []string{"edge-1"}},
	}
	if got := res.Parsers[0].Leaves; !reflect.DeepEqual(got, want) {
		t.Errorf("leaves = %s\nwant %s", js(got), js(want))
	}
}
