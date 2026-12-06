package library_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// The classification of failing samples (#624): regression, drift or
// unknown, from the records sample add and approve keep in the manifest.

const (
	clsDir = "example-os/1-2-3-a/show-interfaces-brief"
	// clsEdited is runnerTemplate with status captured as a re() that only
	// matches "up": edge lines reading "down" no longer match, so the
	// output changes and gate 1 finds an unmatched line.
	clsEdited = "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | re(\"up\") }}\n</group>\n"
	// clsBadSample has a line runnerTemplate doesn't match.
	clsBadSample = "Gi0/0 192.0.2.1 up\nthis line matches nothing at all\n"
)

// clsLibrary is a library with one parser, runnerTemplate, and no samples.
func clsLibrary() fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
	}
	placeView(f, parser.File{Path: clsDir + "/manifest.yaml", Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\n" +
		"command: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n  generator: human\n")},
		parser.File{Path: clsDir + "/template.ttp", Data: []byte(runnerTemplate)})
	return f
}

func write(f fstest.MapFS, files []parser.File) {
	for _, file := range files {
		f[file.Path] = &fstest.MapFile{Data: append([]byte(nil), file.Data...)}
	}
}

// clsAdd adds a sample through library.AddSample, as gottp version
// (empty: a build with no version, which records none).
func clsAdd(t *testing.T, f fstest.MapFS, name, text, version string) {
	t.Helper()
	id, err := library.ParseID(clsDir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := library.AddSample(f, id, &parser.AddSampleRequest{Name: name, Text: []byte(text), SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionAsserted, GottpVersion: version})
	if err != nil {
		t.Fatalf("AddSample: %v", err)
	}
	write(f, res.Files)
}

// clsApprove approves one sample through library.Approve, as gottp version.
func clsApprove(t *testing.T, f fstest.MapFS, name, version string) {
	t.Helper()
	id, err := library.ParseID(clsDir + "/samples/" + name)
	if err != nil {
		t.Fatal(err)
	}
	res, err := library.Approve(f, id, library.ApproveOptions{GottpVersion: version, Accepted: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !res.Passed {
		t.Fatalf("approve %s didn't pass: %+v", name, res.Reports)
	}
	write(f, res.Files)
}

// classes runs the tests as gottp version and returns each failing
// sample's classification, checking that its failure report says the
// same and that no other sample has one.
func classes(t *testing.T, f fstest.MapFS, version string) map[string]string {
	t.Helper()
	res := runTests(t, f, &library.TestOptions{GottpVersion: version})
	if len(res.Problems) > 0 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	out := map[string]string{}
	for _, c := range res.Parsers {
		reports := map[string]string{}
		for _, r := range c.Reports {
			reports[r.Sample] = r.Classification
		}
		for _, s := range c.Samples {
			if s.Status != parser.StatusFail {
				if s.Classification != "" {
					t.Errorf("%s is %s but has classification %q", s.Sample, s.Status, s.Classification)
				}
				continue
			}
			out[s.Sample] = s.Classification
			if got, ok := reports[s.Sample]; !ok || got != s.Classification {
				t.Errorf("%s: failure report says %q (present %v), sample result %q", s.Sample, got, ok, s.Classification)
			}
		}
	}
	return out
}

func wantClass(t *testing.T, got map[string]string, sample, want string) {
	t.Helper()
	if got[sample] != want {
		t.Errorf("%s: classification %q, want %q (all: %v)", sample, got[sample], want, got)
	}
}

func TestClassifyRegressionAfterTemplateEdit(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-1", runnerSample, "v0.4.0")
	clsApprove(t, f, "edge-1", "v0.4.0")
	if got := classes(t, f, "v0.4.0"); len(got) != 0 {
		t.Fatalf("before the edit, failing: %v", got)
	}
	placeView(f, parser.File{Path: clsDir + "/template.ttp", Data: []byte(clsEdited)})
	wantClass(t, classes(t, f, "v0.4.0"), "edge-1", parser.ClassRegression)
	// The template changed since approval whatever version runs, or none.
	wantClass(t, classes(t, f, ""), "edge-1", parser.ClassRegression)
}

func TestClassifyRegressionAfterEngineChangeAlone(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-1", runnerSample, "v0.4.0")
	clsApprove(t, f, "edge-1", "v0.4.0")
	// The same template, but the output no longer matches the approved
	// output: as a new engine giving other output would.
	placeView(f, parser.File{Path: clsDir + "/expected/edge-1.json", Data: []byte(runnerStale + "\n")})
	wantClass(t, classes(t, f, "v0.5.0"), "edge-1", parser.ClassRegression)
	// Nothing the records show changed since approval: the template and
	// the engine are the ones that made the approved output. They can't
	// say why it fails now.
	wantClass(t, classes(t, f, "v0.4.0"), "edge-1", parser.ClassUnknown)
	// Without the running version the engine can't be compared.
	wantClass(t, classes(t, f, ""), "edge-1", parser.ClassUnknown)
}

func TestClassifyDrift(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-1", runnerSample, "v0.4.0")
	clsApprove(t, f, "edge-1", "v0.4.0")
	clsAdd(t, f, "edge-2", clsBadSample, "v0.4.0")
	got := classes(t, f, "v0.4.0")
	wantClass(t, got, "edge-2", parser.ClassDrift)
	if _, ok := got["edge-1"]; ok {
		t.Errorf("edge-1 passes, but is classified: %v", got)
	}
}

func TestClassifyDriftNeedsTheSameEngine(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-2", clsBadSample, "v0.4.0")
	// A newer engine may be what fails it: it may have passed the gates
	// when it was added.
	wantClass(t, classes(t, f, "v0.5.0"), "edge-2", parser.ClassUnknown)
	wantClass(t, classes(t, f, ""), "edge-2", parser.ClassUnknown)

	// Added by a build with no version: nothing says which engine.
	g := clsLibrary()
	clsAdd(t, g, "edge-2", clsBadSample, "")
	wantClass(t, classes(t, g, "v0.4.0"), "edge-2", parser.ClassUnknown)
}

// The issue's ambiguous case: a sample never approved, which passed the
// gates (unapproved, not failing), fails after a template edit. It can't
// be told from drift, and calling it drift would send our own breakage to
// the device side.
func TestClassifyNeverApprovedUsedToPassIsUnknown(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-1", runnerSample, "v0.4.0")
	res := runTests(t, f, &library.TestOptions{GottpVersion: "v0.4.0"})
	if st := res.Parsers[0].Samples[0].Status; st != parser.StatusUnapproved {
		t.Fatalf("before the edit edge-1 is %s, want unapproved", st)
	}
	placeView(f, parser.File{Path: clsDir + "/template.ttp", Data: []byte(clsEdited)})
	wantClass(t, classes(t, f, "v0.4.0"), "edge-1", parser.ClassUnknown)
}

// A library written before the records existed has none: every failure
// is unknown, never drift.
func TestClassifyOldLibraryIsUnknown(t *testing.T) {
	f := runnerLibrary()
	// An approved sample failing after a template edit, and a new,
	// never-approved sample failing gate 1 with the template untouched
	// since: with the records these would be regression and drift.
	replaceInView(f, pIPInt+"/manifest.yaml", "samples:\n", "samples:\n  edge-9:\n    software_version: 1.2(3)A\n    version_source: asserted\n")
	placeView(f,
		parser.File{Path: pIPInt + "/samples/edge-9.txt", Data: []byte(clsBadSample)},
		parser.File{Path: pInterfaces + "/template.ttp", Data: []byte(clsEdited)})
	res := runTests(t, f, &library.TestOptions{GottpVersion: "v0.4.0"})
	n := 0
	for _, c := range res.Parsers {
		for _, s := range c.Samples {
			if s.Status == parser.StatusFail {
				n++
				if s.Classification != parser.ClassUnknown {
					t.Errorf("%s/%s: %q, want unknown", c.Parser.Path, s.Sample, s.Classification)
				}
			}
		}
		for _, r := range c.Reports {
			if r.Classification != parser.ClassUnknown {
				t.Errorf("%s/%s report: %q, want unknown", c.Parser.Path, r.Sample, r.Classification)
			}
		}
	}
	if n != 3 {
		t.Errorf("%d failing samples, want 3", n)
	}
}

// Records that contradict the library give unknown.
func TestClassifyContradictoryRecordsAreUnknown(t *testing.T) {
	// An approval record, but no approved output: the record is stale or
	// the output was removed by hand.
	f := clsLibrary()
	clsAdd(t, f, "edge-1", clsBadSample, "v0.4.0")
	digest := parser.TemplateDigest([]byte(runnerTemplate))
	replaceInView(f, clsDir+"/manifest.yaml", "    added_with:\n", "    approved_with:\n      template_digest: "+digest+"\n      gottp_version: v0.4.0\n    added_with:\n")
	wantClass(t, classes(t, f, "v0.4.0"), "edge-1", parser.ClassUnknown)

	// An approved output with no approval record (a file put there by
	// hand, or approved before the records existed).
	g := clsLibrary()
	clsAdd(t, g, "edge-1", runnerSample, "v0.4.0")
	placeView(g,
		parser.File{Path: clsDir + "/expected/edge-1.json", Data: []byte(runnerStale + "\n")},
		parser.File{Path: clsDir + "/template.ttp", Data: []byte(clsEdited)})
	wantClass(t, classes(t, g, "v0.4.0"), "edge-1", parser.ClassUnknown)
}

// A schema edit is a change on the library's side, like a template edit.
func TestClassifySchemaChangeIsNotDrift(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-2", clsBadSample, "v0.4.0")
	placeView(f, parser.File{Path: clsDir + "/schema.yang", Data: []byte("module example { namespace \"urn:example\"; prefix ex; }\n")})
	got := classes(t, f, "v0.4.0")
	if got["edge-2"] == parser.ClassDrift {
		t.Errorf("edge-2 is drift after a schema was added: %v", got)
	}
}

func TestSampleAddAndApproveRecord(t *testing.T) {
	f := clsLibrary()
	clsAdd(t, f, "edge-1", runnerSample, "v0.4.0")
	digest := parser.TemplateDigest([]byte(runnerTemplate))
	m := string(viewFile(f, clsDir+"/manifest.yaml"))
	if !strings.Contains(m, "    added_with:\n      template_digest: "+digest+"\n      gottp_version: v0.4.0\n") {
		t.Errorf("sample add's manifest has no added_with record:\n%s", m)
	}
	if strings.Contains(m, "approved_with") {
		t.Errorf("sample add recorded an approval:\n%s", m)
	}
	clsApprove(t, f, "edge-1", "v0.5.0")
	m = string(viewFile(f, clsDir+"/manifest.yaml"))
	if !strings.Contains(m, "    approved_with:\n      template_digest: "+digest+"\n      gottp_version: v0.5.0\n") {
		t.Errorf("approve's manifest has no approved_with record:\n%s", m)
	}
	if !strings.Contains(m, "added_with:\n      template_digest: "+digest+"\n      gottp_version: v0.4.0\n") {
		t.Errorf("approve changed the added_with record:\n%s", m)
	}
	// Approving again with nothing changed writes nothing.
	id, _ := library.ParseID(clsDir + "/samples/edge-1")
	res, err := library.Approve(f, id, library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 {
		t.Errorf("approving again wrote %d files", len(res.Files))
	}
	// After a template edit that keeps the output, approving records the
	// new template, though no approved output changes.
	edited := strings.Replace(runnerTemplate, "</group>", "</group>\n", 1)
	placeView(f, parser.File{Path: clsDir + "/template.ttp", Data: []byte(edited)})
	clsApprove(t, f, "edge-1", "v0.5.0")
	m = string(viewFile(f, clsDir+"/manifest.yaml"))
	if !strings.Contains(m, "    approved_with:\n      template_digest: "+parser.TemplateDigest([]byte(edited))+"\n") {
		t.Errorf("re-approval didn't record the new template:\n%s", m)
	}
}
