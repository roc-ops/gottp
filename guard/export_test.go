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
