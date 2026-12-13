package library_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const generatedAt = "2026-12-03T10:00:00Z"

func generatedRequest() *library.GeneratedParser {
	schema := "module x { }\n"
	return &library.GeneratedParser{
		Platform:        "Example OS",
		SoftwareVersion: "1.2(3)A",
		Command:         "show ip arp",
		Template:        "<group name=\"arp\">\n{{ ip }} {{ mac }}\n</group>\n",
		Schema:          &schema,
		Provenance:      library.GeneratedProvenance{ModelID: "example-model", ModelVersion: "1", GeneratorVersion: "prompt-3"},
		Samples: []library.GeneratedSample{
			{Name: "lab-1", Text: []byte("192.0.2.1 02:00:00:aa:bb:cc\n")},
			{Name: "empty", Text: []byte("\n"), ExpectEmpty: true},
		},
		Created: generatedAt,
	}
}

// overlayOf is f with the files over it.
func overlayOf(f fstest.MapFS, files []parser.File) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range f {
		out[k] = v
	}
	for _, file := range files {
		out[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	return out
}

func TestSaveGeneratedNewParser(t *testing.T) {
	lib := goodLibrary()
	res, err := library.SaveGenerated(lib, generatedRequest())
	if err != nil {
		t.Fatal(err)
	}
	dir := "example-os/1-2-3-a/show-ip-arp"
	if res.Path != dir || res.Replaces || res.Previous != nil {
		t.Fatalf("path %q replaces %v previous %v", res.Path, res.Replaces, res.Previous)
	}
	if res.Kind != library.KindGeneratedSave || res.LibraryID == "" || !strings.HasPrefix(res.LibraryDigest, "sha256:") {
		t.Fatalf("identity: %+v", res)
	}
	const cmd = "example-os/commands/show-ip-arp"
	want := []string{cmd + "/command.yaml", cmd + "/samples/1-2-3-a/empty.txt", cmd + "/samples/1-2-3-a/lab-1.txt", cmd + "/schema/1.yang", cmd + "/templates.yaml", cmd + "/templates/1.ttp", "example-os/versions/1-2-3-a.yaml"}
	if got := filePaths(res.Files); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files %v, want %v", got, want)
	}
	if strings.Join(res.Changed, ",") != strings.Join(want, ",") || len(res.Unchanged) != 0 {
		t.Fatalf("changed %v unchanged %v", res.Changed, res.Unchanged)
	}
	p, err := loadView(overlayOf(lib, res.Files), dir)
	if err != nil {
		t.Fatalf("the saved parser doesn't load: %v", err)
	}
	m := p.Manifest
	if m.Platform != "Example OS" || m.SoftwareVersion != "1.2(3)A" || m.Command != "show ip arp" || m.CommandStem != "show-ip-arp" {
		t.Fatalf("identity %+v", m)
	}
	pv := m.Provenance
	if pv.Generator != parser.GeneratorModel || pv.ModelID != "example-model" || pv.ModelVersion != "1" || pv.GeneratorVersion != "prompt-3" ||
		pv.Created != generatedAt || pv.AllowlistVersion == nil || *pv.AllowlistVersion != parser.LatestAllowlistVersion() ||
		pv.GottpVersion != "" || pv.Accepted != "" || pv.HumanEdited || pv.Previous != nil {
		t.Fatalf("provenance %+v", pv)
	}
	if s := m.Samples["lab-1"]; s.SoftwareVersion != "1.2(3)A" || s.VersionSource != parser.VersionAsserted || s.ExpectEmpty.All {
		t.Fatalf("lab-1 %+v", s)
	}
	if s := m.Samples["empty"]; !s.ExpectEmpty.All {
		t.Fatalf("empty %+v", s)
	}
	for _, s := range p.Samples {
		if s.ExpectedPath != "" {
			t.Fatalf("sample %s has an approved output", s.Name)
		}
	}
	// Deterministic.
	again, err := library.SaveGenerated(lib, generatedRequest())
	if err != nil {
		t.Fatal(err)
	}
	for i := range res.Files {
		if string(res.Files[i].Data) != string(again.Files[i].Data) {
			t.Fatalf("%s differs between runs", res.Files[i].Path)
		}
	}
}

func TestSaveGeneratedNeverWritesApprovedOutput(t *testing.T) {
	lib := goodLibrary()
	// Replacing a parser that has approved outputs leaves them alone.
	req := generatedRequest()
	req.Command = "show interfaces brief"
	req.Samples = []library.GeneratedSample{{Name: "lab-2", Text: []byte("Gi0/2 192.0.2.9 up\n")}}
	res, err := library.SaveGenerated(lib, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Files {
		if strings.Contains(f.Path, "/expected/") || strings.HasSuffix(f.Path, ".json") || strings.HasSuffix(f.Path, "guard.yaml") {
			t.Fatalf("writes %s", f.Path)
		}
	}
}

func TestSaveGeneratedReplaceRecordsPrevious(t *testing.T) {
	lib := goodLibrary()
	dir := "example-os/1-2-3-a/show-interfaces-brief"
	req := generatedRequest()
	req.Command = "show interfaces brief"
	req.Schema = nil
	req.Samples = []library.GeneratedSample{
		{Name: "edge-1", Text: viewFile(lib, dir+"/samples/edge-1.txt")}, // the same bytes: unchanged
		{Name: "lab-2", Text: []byte("Gi0/2 192.0.2.9 up\n")},
	}
	res, err := library.SaveGenerated(lib, req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Replaces || res.Previous == nil || res.Previous.Generator != parser.GeneratorHuman || res.Previous.GottpVersion != "v0.3.0" {
		t.Fatalf("replaces %v previous %+v", res.Replaces, res.Previous)
	}
	const cmd = "example-os/commands/show-interfaces-brief"
	want := []string{cmd + "/command.yaml", cmd + "/samples/1-2-3-a/lab-2.txt", cmd + "/templates.yaml", cmd + "/templates/1.ttp"}
	if got := filePaths(res.Files); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files %v, want %v", got, want)
	}
	if strings.Join(res.Unchanged, ",") != cmd+"/samples/1-2-3-a/edge-1.txt" {
		t.Fatalf("unchanged %v", res.Unchanged)
	}
	p, err := loadView(overlayOf(lib, res.Files), dir)
	if err != nil {
		t.Fatalf("doesn't load: %v", err)
	}
	pv := p.Manifest.Provenance
	if pv.Generator != parser.GeneratorModel || pv.Previous == nil || pv.Previous.Generator != parser.GeneratorHuman || pv.Previous.GottpVersion != "v0.3.0" {
		t.Fatalf("provenance %+v", pv)
	}
	if _, ok := p.Manifest.Samples["edge-1"]; !ok {
		t.Fatal("the existing sample entry is gone")
	}
	if s := p.Manifest.Samples["edge-1"]; s.VersionSource != "evidence" {
		t.Fatalf("the existing sample entry changed: %+v", s)
	}
	if _, ok := p.Manifest.Samples["lab-2"]; !ok {
		t.Fatal("no entry for the new sample")
	}
	// The schema wasn't given: none is written.
	for _, f := range res.Files {
		if strings.HasSuffix(f.Path, "schema.yang") {
			t.Fatal("wrote a schema")
		}
	}
}

func TestSaveGeneratedRefusals(t *testing.T) {
	cases := []struct {
		name string
		edit func(fstest.MapFS, *library.GeneratedParser)
		want string
	}{
		{"no platform folder", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Platform = "Nowhere OS" }, "platform.yaml"},
		{"platform mismatch", func(f fstest.MapFS, r *library.GeneratedParser) {
			replaceIn(f, "example-os/platform.yaml", "platform: Example OS", "platform: Example-OS")
		}, "doesn't match"},
		{"no letter", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Command = "!!" }, "no letter or digit"},
		{"empty template", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Template = "" }, "template"},
		{"bad sample name", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Samples[0].Name = "Lab 1" }, "sample name"},
		{"sample twice", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Samples[1].Name = "lab-1" }, "twice"},
		{"sample replaced", func(f fstest.MapFS, r *library.GeneratedParser) {
			r.Command = "show interfaces brief"
			r.Samples = []library.GeneratedSample{{Name: "edge-1", Text: []byte("other text\n")}}
		}, "already has a sample edge-1"},
		{"no created", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Created = "" }, "created"},
		{"not a library", func(f fstest.MapFS, _ *library.GeneratedParser) { delete(f, "library.yaml") }, "library.yaml"},
		{"human generator", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Provenance.Generator = "human" }, "not heuristic, model or hybrid"},
		{"unknown generator", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Provenance.Generator = "oracle" }, "not heuristic, model or hybrid"},
		{"heuristic with a model", func(_ fstest.MapFS, r *library.GeneratedParser) { r.Provenance.Generator = "heuristic" }, "names no model"},
		{"hybrid without a model", func(_ fstest.MapFS, r *library.GeneratedParser) {
			r.Provenance = library.GeneratedProvenance{Generator: "hybrid"}
		}, "needs the model_id"},
		{"unknown allowlist version", func(_ fstest.MapFS, r *library.GeneratedParser) {
			v := 999
			r.Provenance.AllowlistVersion = &v
		}, "allowlist_version 999"},
		{"reference doc without a name", func(_ fstest.MapFS, r *library.GeneratedParser) {
			r.Provenance.ReferenceDoc = &library.GeneratedReferenceDoc{Name: " ", Hash: "sha256:" + strings.Repeat("a", 64)}
		}, "reference_doc.name"},
		{"reference doc name on two lines", func(_ fstest.MapFS, r *library.GeneratedParser) {
			r.Provenance.ReferenceDoc = &library.GeneratedReferenceDoc{Name: "guide\nmore", Hash: "sha256:" + strings.Repeat("a", 64)}
		}, "one line"},
		{"reference doc with a bad hash", func(_ fstest.MapFS, r *library.GeneratedParser) {
			r.Provenance.ReferenceDoc = &library.GeneratedReferenceDoc{Name: "guide.txt", Hash: "md5:abc"}
		}, "reference_doc.hash"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lib := goodLibrary()
			req := generatedRequest()
			c.edit(lib, req)
			res, err := library.SaveGenerated(lib, req)
			if err == nil {
				t.Fatalf("no error; files %v", filePaths(res.Files))
			}
			if res != nil {
				t.Fatal("a result with the error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q, want %q", err, c.want)
			}
		})
	}
}

func TestSaveGeneratedUnknownVersion(t *testing.T) {
	lib := goodLibrary()
	req := generatedRequest()
	req.SoftwareVersion = "unknown"
	res, err := library.SaveGenerated(lib, req)
	if err != nil {
		t.Fatal(err)
	}
	p, err := loadView(overlayOf(lib, res.Files), res.Path)
	if err != nil {
		t.Fatal(err)
	}
	if s := p.Manifest.Samples["lab-1"]; s.VersionSource != parser.VersionUnknown {
		t.Fatalf("%+v", s)
	}
}

// TestSaveGeneratedRecordsTrueProvenance: the generator, allowlist version
// and reference doc given are what the manifest records.
func TestSaveGeneratedRecordsTrueProvenance(t *testing.T) {
	hash := "sha256:" + strings.Repeat("0123456789abcdef", 4)
	first := parser.AllowlistVersions()[0]
	cases := []struct {
		name  string
		prov  library.GeneratedProvenance
		gen   string
		allow int
		doc   *parser.ReferenceDoc
	}{
		{"heuristic", library.GeneratedProvenance{Generator: "heuristic", GeneratorVersion: "generate-core/1"}, parser.GeneratorHeuristic, parser.LatestAllowlistVersion(), nil},
		{"model, default", library.GeneratedProvenance{ModelID: "m", ModelVersion: "1"}, parser.GeneratorModel, parser.LatestAllowlistVersion(), nil},
		{"hybrid with a doc and an older allowlist", library.GeneratedProvenance{Generator: "hybrid", ModelID: "m", AllowlistVersion: &first,
			ReferenceDoc: &library.GeneratedReferenceDoc{Name: " cli-guide.txt ", Hash: hash}}, parser.GeneratorHybrid, first, &parser.ReferenceDoc{Name: "cli-guide.txt", Hash: hash}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lib := goodLibrary()
			req := generatedRequest()
			req.Provenance = c.prov
			res, err := library.SaveGenerated(lib, req)
			if err != nil {
				t.Fatal(err)
			}
			p, err := loadView(overlayOf(lib, res.Files), res.Path)
			if err != nil {
				t.Fatal(err)
			}
			pv := p.Manifest.Provenance
			if pv.Generator != c.gen || pv.AllowlistVersion == nil || *pv.AllowlistVersion != c.allow || pv.Accepted != "" || pv.HumanEdited {
				t.Fatalf("provenance %+v", pv)
			}
			if (pv.ReferenceDoc == nil) != (c.doc == nil) || (c.doc != nil && *pv.ReferenceDoc != *c.doc) {
				t.Fatalf("reference doc %+v, want %+v", pv.ReferenceDoc, c.doc)
			}
			if c.gen == parser.GeneratorHeuristic && (pv.ModelID != "" || pv.ModelVersion != "") {
				t.Fatalf("a heuristic template names a model: %+v", pv)
			}
			// Only the doc's name and hash: nothing else of it is written.
			for _, f := range res.Files {
				if strings.HasSuffix(f.Path, "templates.yaml") && c.doc != nil && strings.Count(string(f.Data), "reference_doc:") != 1 {
					t.Fatalf("manifest:\n%s", f.Data)
				}
			}
		})
	}
}

// A heuristic save over a parser whose samples pass against their approved
// outputs is unapproved, like a model's: the approved outputs were a
// person's verdict on the earlier template, not this one.
func TestSaveGeneratedHeuristicIsUnapproved(t *testing.T) {
	lib := runnerLibrary()
	if c := checkFor(t, runTests(t, lib, nil), pInterfaces); !c.Passed {
		t.Fatalf("fixture: want %s passing before the save, got %+v", pInterfaces, c)
	}
	req := &library.GeneratedParser{
		Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show interfaces brief",
		Template:   string(viewFile(lib, pInterfaces+"/template.ttp")),
		Provenance: library.GeneratedProvenance{Generator: parser.GeneratorHeuristic, GeneratorVersion: "generate-core/1"},
		Samples: []library.GeneratedSample{
			{Name: "edge-1", Text: viewFile(lib, pInterfaces+"/samples/edge-1.txt")},
			{Name: "edge-2", Text: viewFile(lib, pInterfaces+"/samples/edge-2.txt")},
		},
		Created: generatedAt,
	}
	res, err := library.SaveGenerated(lib, req)
	if err != nil {
		t.Fatal(err)
	}
	after := overlayOf(lib, res.Files)
	c := checkFor(t, runTests(t, after, nil), pInterfaces)
	if !c.Unapproved || c.Passed {
		t.Fatalf("want a heuristic save unapproved and not passed, got %+v", c)
	}
	for _, s := range c.Samples {
		if s.Status != parser.StatusUnapproved {
			t.Errorf("sample %s: status %q, want unapproved", s.Sample, s.Status)
		}
	}
	if c := checkFor(t, runTests(t, after, &library.TestOptions{SkipUnapproved: true}), pInterfaces); !c.Unapproved {
		t.Fatalf("SkipUnapproved: want unapproved, got %+v", c)
	}
	// A person's approval makes it pass.
	ar, err := library.Approve(after, mustID(t, pInterfaces), library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	applyFiles(after, ar.Files)
	if c := checkFor(t, runTests(t, after, nil), pInterfaces); c.Unapproved || !c.Passed {
		t.Fatalf("an approved heuristic parser passes, got %+v", c)
	}
}

// A model-made template saved over a bound parser keeps its binding;
// a schema for a bound version is refused up front.
func TestSaveGeneratedBound(t *testing.T) {
	f := stdLibrary(t, true)
	req := &library.GeneratedParser{
		Platform: "Example OS", SoftwareVersion: "1.0", Command: "show interfaces",
		Template:   stdTemplate + "\n",
		Provenance: library.GeneratedProvenance{ModelID: "example-model"},
		Created:    generatedAt,
	}
	res, err := library.SaveGenerated(f, req)
	if err != nil {
		t.Fatalf("a template-only save on a bound parser: %v", err)
	}
	out := overlayOf(f, res.Files)
	if l := string(out["example-os/versions/1-0.yaml"].Data); !strings.Contains(l, "binding: 1") {
		t.Errorf("the save moved the binding:\n%s", l)
	}
	p, err := loadView(out, "example-os/1-0/show-interfaces")
	if err != nil || !p.Bound() {
		t.Fatalf("the saved parser isn't bound: %v", err)
	}
	schema := "module x { }\n"
	req.Schema = &schema
	if _, err := library.SaveGenerated(f, req); err == nil || !strings.Contains(err.Error(), "bound to a standard YANG model") {
		t.Errorf("want a schema for a bound version refused, got %v", err)
	}
}
