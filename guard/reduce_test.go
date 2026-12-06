package guard_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// Reduction fixtures use documentation-range addresses (never findings, so
// never replaced) and invented host names (found through the hostname
// variable, so replaced).

const (
	redLibrary = "format_version: 1\nid: 4d3c2b1a-0f9e-4d8c-b7a6-5f4e3d2c1b0a\nname: lab\n"
	redNbrDir  = "example-os/1-2-3-a/show-neighbors"
	redIfDir   = "example-os/1-2-3-a/show-interfaces-brief"
	redSetDir  = "example-os/1-2-3-a/interfaces-with-version"

	// redNbrTmpl's second group matches the first group's lines whose
	// state is Idle: a double match.
	redNbrTmpl = "<group name=\"neighbors*\">\nneighbor {{ ip | IP }} host {{ hostname | re(\"[a-z0-9.-]+\") }} state {{ state | WORD }}\n</group>\n" +
		"<group name=\"idle*\">\nneighbor {{ peer | IP }} host {{ hostname | re(\"[a-z0-9.-]+\") }} state Idle\n</group>\n"

	redIfSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  container interfaces {
    config false;
    list interface {
      key name;
      leaf name { type string; }
      leaf ip { type string; mandatory true; }
      leaf status { type enumeration { enum up; enum down; } }
    }
  }
}
`
	redIfTmpl = "<group name=\"interface*\" yang=\"example-os-1-2-3-a-show-interfaces-brief:interfaces/interface\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"

	redSetTmpl = "<group name=\"interfaces*\" input=\"interfaces\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n" +
		"<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n{{ hostname }} uptime is {{ uptime | ORPHRASE }}\n</group>\n"
)

func redManifest(stem, command string, samples ...string) string {
	return anonManifest(stem, command, samples...)
}

const redSetManifest = "format_version: 2\nplatform: Example OS\nsoftware_version: 1.2(3)A\nname: interfaces with version\ncommand_stem: interfaces-with-version\n" +
	"inputs:\n  interfaces: show interfaces brief\n  version: show version\nprovenance:\n  generator: human\n"

// redLib is a library with the three reduction parsers, each with one
// passing sample, and extra files as they are.
func redLib(t *testing.T, extra map[string]string) fstest.MapFS {
	t.Helper()
	f := fstest.MapFS{
		"library.yaml":                   {Data: []byte(redLibrary)},
		"example-os/platform.yaml":       {Data: []byte("platform: Example OS\n")},
		redNbrDir + "/manifest.yaml":     {Data: []byte(redManifest("show-neighbors", "show neighbors", "lab-1"))},
		redNbrDir + "/template.ttp":      {Data: []byte(redNbrTmpl)},
		redNbrDir + "/samples/lab-1.txt": {Data: []byte("neighbor 192.0.2.200 host lab-core1 state Established\n")},
		redIfDir + "/manifest.yaml":      {Data: []byte(redManifest("show-interfaces-brief", "show interfaces brief", "lab-1"))},
		redIfDir + "/template.ttp":       {Data: []byte(redIfTmpl)},
		redIfDir + "/schema.yang":        {Data: []byte(redIfSchema)},
		redIfDir + "/samples/lab-1.txt":  {Data: []byte("Gi0/0 192.0.2.1 up\n")},
		redSetDir + "/manifest.yaml":     {Data: []byte(redSetManifest)},
		redSetDir + "/template.ttp":      {Data: []byte(redSetTmpl)},
	}
	for k, v := range extra {
		f[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return f
}

// redHosts are the invented host names of redNeighbors.
func redHosts(n int) []string {
	var out []string
	for i := 1; i <= n; i++ {
		out = append(out, fmt.Sprintf("lab-sw%02d", i))
	}
	return out
}

// redNeighbors is n neighbor lines, the i-th (1-based) of which is
// replaced by special[i] when set.
func redNeighbors(n int, special map[int]string) string {
	var b strings.Builder
	for i, h := range redHosts(n) {
		if s, ok := special[i+1]; ok {
			b.WriteString(s + "\n")
			continue
		}
		fmt.Fprintf(&b, "neighbor 198.51.100.%d host %s state Established\n", i+1, h)
	}
	return b.String()
}

func reduce(t *testing.T, fsys fstest.MapFS, opts guard.ReduceOptions) *guard.ReduceResult {
	t.Helper()
	if opts.Key == nil {
		opts.Key = testKey
	}
	res, err := guard.Reduce(fsys, &opts)
	if err != nil {
		t.Fatalf("Reduce: %v", err)
	}
	checkReduce(t, fsys, &opts, res)
	return res
}

// checkReduce checks what every reduction must hold: the result fits the
// result schema, its sample reproduces its failure's fingerprint on the
// parser, it is no larger than the input, and it holds no host name of the
// input.
func checkReduce(t *testing.T, fsys fstest.MapFS, opts *guard.ReduceOptions, res *guard.ReduceResult) {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	json.Unmarshal(data, &doc)
	if err := resultSchema(t).Validate(doc); err != nil {
		t.Fatalf("reduce result doesn't fit the result schema: %v\n%s", err, data)
	}
	if res.Kind != guard.KindReduce || res.Failure.Fingerprint == "" || res.Report.Kind != parser.KindFailureReport {
		t.Fatalf("bad result: %s", data)
	}
	if res.LinesAfter > res.LinesBefore {
		t.Fatalf("the reduction grew: %d -> %d", res.LinesBefore, res.LinesAfter)
	}
	p, err := parser.Load(fsys, opts.Parser)
	if err != nil {
		t.Fatal(err)
	}
	var pr *parser.ParseResult
	if res.Inputs != nil {
		in := map[string][]byte{}
		for k, v := range res.Inputs {
			in[k] = []byte(v)
		}
		pr, err = p.ParseInputs("check", in, nil)
	} else {
		pr, err = p.Parse("check", []byte(res.Input), nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	found := false
	if pr.Report != nil {
		for _, f := range pr.Report.Failures {
			found = found || f.Fingerprint == res.Failure.Fingerprint
		}
	}
	if !found {
		t.Fatalf("the reduced sample doesn't reproduce %s: %s", res.Failure.Fingerprint, data)
	}
	all := string(opts.Text)
	for _, v := range opts.Inputs {
		all += string(v)
	}
	for _, h := range append(redHosts(20), "lab-rtr-alpha", "core-rtr9") {
		if strings.Contains(all, h) && strings.Contains(string(data), h) {
			t.Fatalf("the result holds the input's host name %q:\n%s", h, data)
		}
	}
}

func failureOf(t *testing.T, fsys fstest.MapFS, dir, text, rule string) parser.Failure {
	t.Helper()
	p, err := parser.Load(fsys, dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Parse("x", []byte(text), nil)
	if err != nil || r.Report == nil {
		t.Fatalf("parse: %v %+v", err, r)
	}
	for _, f := range r.Report.Failures {
		if f.Rule == rule {
			return f
		}
	}
	t.Fatalf("no %s failure in %+v", rule, r.Report.Failures)
	return parser.Failure{}
}

func TestReduceUnmatchedLine(t *testing.T) {
	f := redLib(t, nil)
	// An unmatched line naming a host the sample's other lines capture:
	// only the input as a whole tells the anonymizer it is a host name.
	text := redNeighbors(12, map[int]string{9: "% flap from lab-sw07 at 203.0.113.9"})
	want := failureOf(t, f, redNbrDir, text, parser.RuleUnmatchedLine)
	res := reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text)})
	if res.Failure.Rule != parser.RuleUnmatchedLine || res.Failure.Fingerprint != want.Fingerprint {
		t.Fatalf("reproduces %+v, want %s", res.Failure, want.Fingerprint)
	}
	if res.LinesBefore != 12 || res.LinesAfter != 1 || res.BudgetExhausted || res.ParseRuns < 2 {
		t.Fatalf("counts: %+v", res)
	}
	if strings.Count(res.Input, "\n") != 1 || !strings.HasPrefix(res.Input, "% ") || !strings.Contains(res.Input, " from ") || !strings.HasSuffix(res.Input, " 203.0.113.9\n") || len(res.Input) != len("% flap from lab-sw07 at 203.0.113.9\n") {
		t.Fatalf("reduced input %q", res.Input)
	}
	if res.Report.Classification != "" {
		t.Errorf("a reduced report has classification %q, want none", res.Report.Classification)
	}
	if res.Report.Input != res.Input || res.Report.Sample != res.Sample || res.Report.ContextSamples != nil {
		t.Fatalf("report: %+v", res.Report)
	}
}

func TestReduceDoubleMatch(t *testing.T) {
	f := redLib(t, nil)
	text := redNeighbors(15, map[int]string{11: "neighbor 192.0.2.11 host lab-sw11 state Idle"})
	want := failureOf(t, f, redNbrDir, text, parser.RuleDoubleMatch)
	res := reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text)})
	if res.Failure.Rule != parser.RuleDoubleMatch || res.Failure.Fingerprint != want.Fingerprint {
		t.Fatalf("reproduces %+v, want %s", res.Failure, want.Fingerprint)
	}
	if res.LinesAfter != 1 || !strings.HasSuffix(res.Input, " state Idle\n") {
		t.Fatalf("reduced input %q (%d lines)", res.Input, res.LinesAfter)
	}
	// The report has the template and its excerpt around the line.
	ex := res.Report.TemplateExcerpt
	if ex == nil || ex.Line != res.Failure.TemplateLine || !strings.Contains(ex.Text, res.Failure.TemplateText) || ex.StartLine < 1 {
		t.Fatalf("template excerpt %+v for %+v", ex, res.Failure)
	}
	if res.Report.Template != redNbrTmpl || res.Report.SchemaExcerpt != nil {
		t.Fatalf("report: %+v", res.Report)
	}
}

func TestReduceGate2(t *testing.T) {
	f := redLib(t, nil)
	var b strings.Builder
	for i := 0; i < 14; i++ {
		status := "up"
		if i == 9 {
			status = "testing"
		}
		fmt.Fprintf(&b, "Gi0/%d 192.0.2.%d %s\n", i, i+1, status)
	}
	text := b.String()
	p, _ := parser.Load(f, redIfDir)
	r, err := p.Parse("x", []byte(text), nil)
	if err != nil || r.Sample.Gate2 == nil || r.Sample.Gate2.Passed {
		t.Fatalf("fixture should fail gate 2: %v %+v", err, r)
	}
	want := r.Sample.Gate2.Failures[0]
	res := reduce(t, f, guard.ReduceOptions{Parser: redIfDir, Text: []byte(text)})
	if res.Failure.Fingerprint != want.Fingerprint || res.Failure.Validation == nil {
		t.Fatalf("reproduces %+v, want %+v", res.Failure, want)
	}
	if res.LinesAfter != 1 || res.Input != "Gi0/9 192.0.2.10 testing\n" {
		t.Fatalf("reduced input %q", res.Input)
	}
	ex := res.Report.SchemaExcerpt
	if ex == nil || !strings.Contains(ex.Text, "leaf status") {
		t.Fatalf("schema excerpt %+v", ex)
	}
	if res.Report.Schema != redIfSchema {
		t.Fatal("the report lacks the schema")
	}
}

func TestReduceMultiInputDropsACapture(t *testing.T) {
	f := redLib(t, nil)
	var b strings.Builder
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&b, "Gi0/%d 192.0.2.%d up\n", i, i+1)
		if i == 5 {
			b.WriteString("truncated\n")
		}
	}
	inputs := map[string][]byte{
		"interfaces": []byte(b.String()),
		"version":    []byte("Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n"),
	}
	res := reduce(t, f, guard.ReduceOptions{Parser: redSetDir, Inputs: inputs})
	if res.Failure.Rule != parser.RuleUnmatchedLine || res.Failure.Input != "interfaces" {
		t.Fatalf("reproduces %+v", res.Failure)
	}
	if len(res.Inputs["interfaces"]) != len("truncated\n") || strings.Contains(res.Inputs["interfaces"], "truncated") || res.Inputs["version"] != "" || len(res.Inputs) != 2 {
		t.Fatalf("reduced inputs %q", res.Inputs)
	}
	if len(res.DroppedInputs) != 1 || res.DroppedInputs[0] != "version" {
		t.Fatalf("dropped %v", res.DroppedInputs)
	}
	if res.LinesBefore != 11 || res.LinesAfter != 1 || res.Input != "" {
		t.Fatalf("counts %+v", res)
	}
	if res.Report.Inputs == nil || res.Report.Inputs["interfaces"] != res.Inputs["interfaces"] {
		t.Fatalf("report inputs %q", res.Report.Inputs)
	}
}

func TestReduceRefusesWhenAnonymizingLosesTheFailure(t *testing.T) {
	// A second group matches only host names starting "core-": the double
	// match is on the real name, and its fake doesn't start so.
	tmpl := redNbrTmpl + "<group name=\"core*\">\nneighbor {{ peer | IP }} host {{ hostname | re(\"core-[a-z0-9]+\") }} state {{ state | WORD }}\n</group>\n"
	f := redLib(t, map[string]string{redNbrDir + "/template.ttp": tmpl})
	text := redNeighbors(10, map[int]string{4: "neighbor 192.0.2.4 host core-rtr9 state Established"})
	failureOf(t, f, redNbrDir, text, parser.RuleDoubleMatch)
	res, err := guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Key: testKey})
	var re *guard.ReduceError
	if res != nil || !errors.As(err, &re) || re.Check != guard.ReduceCheckAnonymize {
		t.Fatalf("want an anonymize refusal and no sample, got %+v, %v", res, err)
	}
	if strings.Contains(err.Error(), "core-rtr9") {
		t.Fatalf("the error holds the value: %v", err)
	}
}

func TestReduceRefusesWhenTheGuardBlocks(t *testing.T) {
	// The template (in the report, never anonymized) holds an address
	// no guard.yaml accepts.
	tmpl := "<!-- copied from 10.20.30.40 -->\n" + redNbrTmpl
	f := redLib(t, map[string]string{redNbrDir + "/template.ttp": tmpl})
	text := redNeighbors(6, map[int]string{3: "% flap from lab-sw03"})
	failureOf(t, f, redNbrDir, text, parser.RuleUnmatchedLine)
	res, err := guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Key: testKey})
	if res != nil {
		t.Fatalf("a blocked reduction returned a sample: %+v", res)
	}
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("want a guard block, got %v", err)
	}
	if strings.Contains(err.Error(), "10.20.30.40") {
		t.Fatalf("the error holds the value: %v", err)
	}
}

func TestReduceBudget(t *testing.T) {
	f := redLib(t, nil)
	text := redNeighbors(12, map[int]string{9: "% flap from lab-sw07 at 203.0.113.9"})
	res := reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Budget: 1})
	if !res.BudgetExhausted || res.ParseRuns != 1 || res.Budget != 1 || res.LinesAfter != 12 {
		t.Fatalf("want the whole input, flagged, after one run: %+v", res)
	}
	res = reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Budget: 2})
	if !res.BudgetExhausted || res.ParseRuns != 2 || res.LinesAfter >= 12 {
		t.Fatalf("want a partial reduction, flagged: %+v", res)
	}
	res = reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text)})
	if res.BudgetExhausted || res.Budget != guard.DefaultReduceBudget {
		t.Fatalf("default budget: %+v", res)
	}
}

func TestReduceChoosesTheFailure(t *testing.T) {
	f := redLib(t, nil)
	text := redNeighbors(10, map[int]string{2: "% flap from lab-sw02", 7: "neighbor 192.0.2.7 host lab-sw07 state Idle"})
	_, err := guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Key: testKey})
	var re *guard.ReduceError
	if !errors.As(err, &re) || re.Check != guard.ReduceCheckFingerprint || !strings.Contains(err.Error(), "fp1:") {
		t.Fatalf("two failures and no fingerprint: want a fingerprint error listing them, got %v", err)
	}
	dm := failureOf(t, f, redNbrDir, text, parser.RuleDoubleMatch)
	res := reduce(t, f, guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Fingerprint: dm.Fingerprint})
	if res.Failure.Rule != parser.RuleDoubleMatch || res.LinesAfter != 1 {
		t.Fatalf("reduced %+v", res)
	}
	_, err = guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Key: testKey, Fingerprint: "fp1:00000000000000000000000000000000"})
	if !errors.As(err, &re) || re.Check != guard.ReduceCheckFingerprint {
		t.Fatalf("an unknown fingerprint: got %v", err)
	}
	_, err = guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(redNeighbors(3, nil)), Key: testKey})
	if !errors.As(err, &re) || re.Check != guard.ReduceCheckNoFailure {
		t.Fatalf("a passing sample: got %v", err)
	}
}

func TestReduceWithoutAKeyUsesAFreshOne(t *testing.T) {
	f := redLib(t, nil)
	text := redNeighbors(12, map[int]string{9: "% flap from lab-sw07 at 203.0.113.9"})
	opts := guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text)}
	res, err := guard.Reduce(f, &opts)
	if err != nil {
		t.Fatal(err)
	}
	checkReduce(t, f, &opts, res)
}

// TestReduceRefusesALeak: a short host name the anonymizer replaces only
// where a hostname variable captured it still stands, captured by another
// variable, on the matched line the reduction keeps: no sample.
func TestReduceRefusesALeak(t *testing.T) {
	// Two groups match a line with "via": a double match.
	via := "<group name=\"via*\">\nneighbor {{ ip | IP }} host {{ hostname | re(\"[a-z0-9.-]+\") }} state {{ state | WORD }} via {{ via | WORD }}\n</group>\n" +
		"<group name=\"gw*\">\nneighbor {{ peer | IP }} host {{ hostname | re(\"[a-z0-9.-]+\") }} state {{ state | WORD }} via {{ gateway | WORD }}\n</group>\n"
	f := redLib(t, map[string]string{redNbrDir + "/template.ttp": redNbrTmpl + via})
	text := redNeighbors(6, map[int]string{2: "neighbor 198.51.100.2 host sw9 state Established", 5: "neighbor 198.51.100.5 host lab-sw05 state Established via sw9"})
	failureOf(t, f, redNbrDir, text, parser.RuleDoubleMatch)
	res, err := guard.Reduce(f, &guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Key: testKey})
	var re *guard.ReduceError
	if res != nil || !errors.As(err, &re) || re.Check != guard.ReduceCheckLeak {
		t.Fatalf("want a leak refusal and no sample, got %+v, %v", res, err)
	}
	if strings.Contains(err.Error(), "sw9") {
		t.Fatalf("the error holds the value: %v", err)
	}
}

// Round 1 (#645): a line no template line matches keeps only vocabulary
// words, template words and what the pattern layer reads; every other word
// is a fake of its shape.
func TestReduceMasksUnmatchedLines(t *testing.T) {
	f := redLib(t, nil)
	for _, c := range []struct {
		line string
		gone []string
	}{
		{"% BGP flap from peer edge-rtr-denver, chassis FOC2231X0QZ, cust Acme Savings Bank", []string{"rtr", "denver", "FOC2231X0QZ", "Savings"}}, // "edge", "acme" and "bank" are vocabulary words: they stay
		{"% seen denver01 again", []string{"denver01"}},
		{"% resolved core1.fabrikam-isp.com", []string{"core1", "fabrikam", "isp"}},
		{"% station 001B2C3D4E5F", []string{"001B2C3D4E5F"}},
		{"% cookie 0x0a141e28", []string{"0x0a141e28", "0a141e28"}},
		{"% addr 10-20-30-40", []string{"10-20-30-40"}},
		{"% name ip-10-20-30-40", []string{"10-20-30-40"}},
		{"% flap from lab_sw03", []string{"lab_sw03", "sw03"}},
	} {
		// lab-sw03 is captured on line 3 (redNeighbors), lab_sw03 isn't.
		text := redNeighbors(8, map[int]string{5: c.line})
		for _, budget := range []int{0, 1} {
			opts := guard.ReduceOptions{Parser: redNbrDir, Text: []byte(text), Budget: budget}
			res := reduce(t, f, opts)
			data, _ := json.Marshal(struct {
				Input   string
				Failure parser.Failure
				Report  parser.FailureReport
			}{res.Input, res.Failure, res.Report})
			for _, g := range c.gone {
				if tokenIn(string(data), g) {
					t.Errorf("%q (budget %d): %q stands in the result:\n%s", c.line, budget, g, res.Input)
				}
			}
			if budget == 1 && (!res.BudgetExhausted || res.LinesAfter != 8) {
				t.Errorf("budget 1: %+v", res)
			}
		}
	}
}

// tokenIn reports whether tok stands in s as a whole run of letters and
// digits.
func tokenIn(s, tok string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], tok)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(tok)
		if (a == 0 || !alnum(s[a-1])) && (b == len(s) || !alnum(s[b])) {
			return true
		}
		i = a + 1
	}
}

func alnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
