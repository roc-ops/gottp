package guard_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

const reportTemplate = `<group name="interfaces*">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ hostname | WORD }}
</group>
`

// failingLib is a library whose one parser fails its compare (the approved
// output differs), so Check gives a failure report carrying the sample.
func failingLib(sample, approvedHost string) fstest.MapFS {
	return lib("", reportTemplate, sample, `[{"interfaces": [{"name": "Gi0/0", "ip": "192.0.2.1", "hostname": "`+approvedHost+`"}]}]`, nil)
}

func reports(t *testing.T, fs fstest.MapFS) []parser.FailureReport {
	t.Helper()
	p, err := parser.Load(fs, pdir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reports) == 0 {
		t.Fatal("no failure report")
	}
	return res.Reports
}

// The export blocks on an unaccepted finding, writes nothing, and is
// unblocked only by an acceptance within the finding's scope.
func TestExportFailureReportsBlocks(t *testing.T) {
	fs := failingLib("Gi0/0 10.0.3.9 edge.example.net\n", "other.example.org")
	rs := reports(t, fs)
	file, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	got, blocked := guard.IsBlocked(err)
	if !blocked || file != nil || got != res {
		t.Fatalf("not blocked: file=%v err=%v", file, err)
	}
	checkGuardJSON(t, res)
	var kinds []string
	for _, f := range res.Findings {
		if f.File != "reports.json" || f.Pointer == "" {
			t.Errorf("finding not placed in the export: %s:%d:%d %s %s", f.File, f.Line, f.Column, f.Pointer, f.Kind)
		}
		kinds = append(kinds, f.Kind+"@"+f.Pointer)
	}
	// The address in the input (pattern) and in the output (pattern and
	// field: one finding); the hostname is a documentation domain.
	want := []string{"ipv4@/0/failures/0/differences/1/actual", "ipv4@/0/input", "ipv4@/0/output/0/interfaces/0/ip"}
	if strings.Join(sorted(kinds), " ") != strings.Join(want, " ") {
		t.Fatalf("findings %v, want %v", sorted(kinds), want)
	}

	// An acceptance of another file of the parser doesn't cover it.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.9", "ipv4", "template.ttp")))}
	if _, _, err := guard.ExportFailureReports(fs, "reports.json", rs); err == nil {
		t.Fatal("an acceptance of template.ttp unblocked the sample's value")
	}
	// Accepting it for the sample covers the input, the output and the
	// failure quoting it (failures quote the files the report carries).
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.9", "ipv4", "samples/edge-1.txt")))}
	file, res, err = guard.ExportFailureReports(fs, "reports.json", rs)
	if err != nil || file == nil || !res.Passed || res.Accepted != 3 {
		t.Fatalf("accepted for the sample: err=%v res=%+v", err, res)
	}
	var back []parser.FailureReport
	if err := json.Unmarshal(file.Data, &back); err != nil || len(back) != len(rs) {
		t.Fatalf("exported file isn't the reports: %v", err)
	}
	again, _, _ := guard.ExportFailureReports(fs, "reports.json", rs)
	if !bytes.Equal(again.Data, file.Data) {
		t.Fatal("export isn't deterministic")
	}
	// A parser-scope acceptance in another parser doesn't cover it.
	other := "example-os/1-2-3-a/show-arp"
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("other", "hostname", "parser")))}
	fs[other+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.9", "ipv4", "parser")))}
	if _, _, err := guard.ExportFailureReports(fs, "reports.json", rs); err == nil {
		t.Fatal("another parser's acceptance unblocked the export")
	}
	// The library scope covers it.
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.9", "ipv4", "library")))}
	if _, _, err := guard.ExportFailureReports(fs, "reports.json", rs); err != nil {
		t.Fatalf("library acceptance: %v", err)
	}
}

// The field layer covers a report's input through its template, and its
// approved output and output by key.
func TestExportFieldLayer(t *testing.T) {
	fs := failingLib("Gi0/0 192.0.2.1 rtr-north-2\n", "rtr-south-3")
	_, res, err := guard.ExportFailureReports(fs, "reports.json", reports(t, fs))
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("hostname not blocked: %v", err)
	}
	var got []string
	for _, f := range res.Findings {
		got = append(got, f.Kind+" "+f.Layer+" "+f.Pointer)
	}
	for _, want := range []string{
		"hostname field /0/input",
		"hostname field /0/output/0/interfaces/0/hostname",
		"hostname field /0/approved_output/0/interfaces/0/hostname",
	} {
		found := false
		for _, g := range got {
			found = found || g == want
		}
		if !found {
			t.Errorf("no %q in %v", want, got)
		}
	}
}

// A clean export passes, and no reports export as an empty array.
func TestExportClean(t *testing.T) {
	fs := failingLib("Gi0/0 192.0.2.1 edge.example.net\n", "other.example.org")
	file, res, err := guard.ExportFailureReports(fs, "r.json", reports(t, fs))
	if err != nil || !res.Passed || file.Path != "r.json" {
		t.Fatalf("clean export: %v %+v", err, res)
	}
	file, _, err = guard.ExportFailureReports(fs, "r.json", nil)
	if err != nil || string(file.Data) != "[]\n" {
		t.Fatalf("empty export: %v %q", err, file.Data)
	}
}

// The package has no unguarded way to export failure reports: the only
// exported function that takes failure reports is ExportFailureReports, and
// it returns no file when the guard blocks (above).
func TestNoUnguardedExport(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var takers []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := goparser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			src := name + ":" + fd.Name.Name
			ast.Inspect(fd.Type, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "FailureReport" {
					takers = append(takers, src)
					return false
				}
				return true
			})
		}
	}
	if strings.Join(takers, " ") != "export.go:ExportFailureReports" {
		t.Fatalf("functions taking failure reports: %v", takers)
	}
	var b *guard.Blocked
	if !errors.As(error(&guard.Blocked{Result: &guard.Result{}}), &b) {
		t.Fatal("Blocked is not an error")
	}
}

// #526 in an exported failure report: a value the field layer flags in
// the report's input, quoted in the template it carries, is a finding at
// the report's template, scoped to the parser's template.ttp.
func TestExportFailureReportsFindsValueInTemplate(t *testing.T) {
	tmpl := reportTemplate + "<doc>\nCaptured on kilo-core-5.\n</doc>\n"
	fs := lib("", tmpl, "Gi0/0 192.0.2.1 kilo-core-5\n", `[{"interfaces": [{"name": "Gi0/0", "ip": "192.0.2.1", "hostname": "other.example.org"}]}]`, nil)
	rs := reports(t, fs)
	_, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v", err)
	}
	found := false
	for _, f := range res.Findings {
		if f.Pointer == "/0/template" {
			found = f.Kind == guard.KindHostname && f.Layer == guard.LayerField
		}
	}
	if !found {
		t.Fatalf("no finding at the template: %v", summary(res))
	}
	// Accepted for the samples only, the template's copy still blocks;
	// for template.ttp too, it passes.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt")))}
	_, res, _ = guard.ExportFailureReports(fs, "reports.json", rs)
	if len(res.Findings) != 1 || res.Findings[0].Pointer != "/0/template" {
		t.Fatalf("accepted for the sample: %v", summary(res))
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt"), acc("kilo-core-5", guard.KindHostname, "template.ttp")))}
	if _, res, err := guard.ExportFailureReports(fs, "reports.json", rs); err != nil {
		t.Fatalf("accepted for both: %v %v", err, summary(res))
	}
}

// #543 round 1: a prompt's device name in a failure report's input,
// inputs or context samples is a host name finding of the export, scoped
// to the sample it came from, as in the library (#531).
func TestExportFailureReportsFlagsPromptNames(t *testing.T) {
	fs := failingLib("kilo-core-5#show arp\nGi0/0 198.51.100.7 other.example.org\n", "edge.example.org")
	rs := reports(t, fs)
	_, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v %v", err, summary(res))
	}
	var got []string
	for _, f := range res.Findings {
		if f.Kind == guard.KindHostname {
			got = append(got, f.Pointer)
		}
		if strings.Contains(f.String(), "kilo") {
			t.Fatalf("value shown: %s", f.String())
		}
	}
	if strings.Join(got, " ") != "/0/input" {
		t.Fatalf("hostname findings at %v: %v", got, summary(res))
	}
	// Accepted for the sample, it passes.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt")))}
	if _, res, err := guard.ExportFailureReports(fs, "reports.json", rs); err != nil {
		t.Fatalf("accepted: %v %v", err, summary(res))
	}
	// Accepted for another file only, it still blocks.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "template.ttp")))}
	if _, _, err := guard.ExportFailureReports(fs, "reports.json", rs); err == nil {
		t.Fatal("an acceptance of template.ttp unblocked the sample's prompt")
	}
}

// A context sample's input in a failure report is checked by variable,
// scoped to that sample; a template that can't parse a report's input is a
// problem that blocks.
func TestExportFieldLayerGaps(t *testing.T) {
	fs := lib("", "<group name=\"sys\">\nhostname {{ hostname }}\n</group>\n", "hostname edge.example.net\n", "", nil)
	ref := parser.ParserRef{Path: pdir}
	bad := []parser.FailureReport{{Kind: parser.KindFailureReport, FormatVersion: 1, Parser: ref, Sample: "edge-1",
		Input: "hostname core-rtr-1\n", Template: "<group name=\"x\">\nhostname {{ a | re(\"(\") }}\n</group>\n"}}
	_, res, err := guard.ExportFailureReports(fs, "r.json", bad)
	if _, ok := guard.IsBlocked(err); !ok || len(res.Problems) == 0 {
		t.Fatalf("a template that doesn't compile didn't block: %v", err)
	}
	for _, p := range res.Problems {
		if strings.Contains(p.Message, "core-rtr-1") {
			t.Errorf("problem echoes the input: %s", p.Message)
		}
	}

	ctx := []parser.FailureReport{{Kind: parser.KindFailureReport, FormatVersion: 1, Parser: ref, Sample: "edge-1",
		Input: "hostname edge.example.net\n", Template: string(fs[pdir+"/template.ttp"].Data),
		ContextSamples: []parser.ContextSample{{Name: "edge-2", Input: "hostname core-rtr-2\n"}}}}
	_, res, err = guard.ExportFailureReports(fs, "r.json", ctx)
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("a context sample's hostname didn't block: %v", err)
	}
	if got := strings.Join(summary(res), " "); !strings.HasSuffix(got, "hostname field sys.hostname /0/context_samples/0/input") || len(res.Findings) != 1 {
		t.Fatalf("findings %v", got)
	}
	// Accepting it for that context sample's file clears it; for the
	// report's own sample it doesn't.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr-2", "hostname", "samples/edge-1.txt")))}
	if _, _, err := guard.ExportFailureReports(fs, "r.json", ctx); err == nil {
		t.Fatal("an acceptance of the report's sample covered the context sample")
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr-2", "hostname", "samples/edge-2.txt")))}
	if _, _, err := guard.ExportFailureReports(fs, "r.json", ctx); err != nil {
		t.Fatalf("an acceptance of the context sample didn't cover it: %v", err)
	}
}

// CheckOutput guards a command's JSON output: the exact bytes, with the
// failure reports in it scoped and checked by variable as an export is.
func TestCheckOutput(t *testing.T) {
	fs := failingLib("Gi0/0 10.0.3.77 edge.example.net\n", "other.example.org")
	rs := reports(t, fs)
	if len(rs) == 0 {
		t.Fatal("no reports")
	}
	doc := struct {
		Kind    string                 `json:"kind"`
		Problem string                 `json:"problem"`
		Reports []parser.FailureReport `json:"reports"`
	}{"test", "line 16: unknown field \"10.0.3.99\"", rs}
	data := mustJSON(t, doc)
	res, err := guard.CheckOutput(fs, "stdout", data)
	if _, ok := guard.IsBlocked(err); !ok || res == nil || res.Passed {
		t.Fatalf("not blocked: %v", err)
	}
	var inReport, outside bool
	for _, f := range res.Findings {
		if strings.HasPrefix(f.Pointer, "/reports/") {
			inReport = true
		}
		if f.Pointer == "/problem" {
			outside = true
		}
	}
	if !inReport || !outside {
		t.Fatalf("findings %v", summary(res))
	}
	// The sample's file acceptance covers the report's values; a value
	// outside every report needs the library's.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.77", "ipv4", "samples/edge-1.txt")))}
	res, _ = guard.CheckOutput(fs, "stdout", data)
	if got := summary(res); len(got) != 1 || !strings.Contains(got[0], "/problem") {
		t.Fatalf("findings %v", got)
	}
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.99", "ipv4", "library")))}
	if res, err := guard.CheckOutput(fs, "stdout", data); err != nil || !res.Passed {
		t.Fatalf("accepted output blocked: %v %v", err, summary(res))
	}
	if _, err := guard.CheckOutput(fs, "stdout", []byte("not json")); err == nil {
		t.Fatal("not JSON: no error")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
