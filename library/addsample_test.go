package library_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const tIfaces = "example-os/1-2-3-a/show-interfaces-brief"

func overlayFS(base fstest.MapFS, files []parser.File) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range base {
		out[k] = v
	}
	for _, f := range files {
		out[f.Path] = &fstest.MapFile{Data: f.Data}
	}
	return out
}

func parserIn(t *testing.T, lib *library.Library, dir string) *parser.Parser {
	t.Helper()
	for _, p := range lib.Parsers {
		if p.Dir == dir {
			return p
		}
	}
	t.Fatalf("no parser %s", dir)
	return nil
}

func TestLibraryAddSample(t *testing.T) {
	f := goodLibrary()
	id, _ := library.ParseID(tIfaces)
	res, err := library.AddSample(f, id, &parser.AddSampleRequest{
		Name: "edge-2", Text: []byte("Gi0/2 203.0.113.9 up\n"),
		SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionFromEvidence,
		Evidence: []byte("Example OS Software, Version 1.2(3)A\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	const cmd = "example-os/commands/show-interfaces-brief"
	want := []string{cmd + "/command.yaml", cmd + "/evidence/1-2-3-a/edge-2-version.txt", cmd + "/samples/1-2-3-a/edge-2.txt"}
	if !reflect.DeepEqual(res.Paths, want) {
		t.Errorf("paths = %v, want %v", res.Paths, want)
	}
	if res.Kind != library.KindSampleAdd || res.Parser != tIfaces || res.Sample != "edge-2" || res.LibraryID == "" || !strings.HasPrefix(res.LibraryDigest, "sha256:") {
		t.Errorf("result = %+v", res)
	}
	lib, err := library.Load(overlayFS(f, res.Files))
	if err != nil {
		t.Fatalf("the library with the sample doesn't load: %v", err)
	}
	p := parserIn(t, lib, tIfaces)
	if len(p.Samples) != 2 || p.Samples[1].Expected != nil {
		t.Errorf("samples = %+v", p.Samples)
	}
}

func TestLibraryAddSampleRefusals(t *testing.T) {
	ok := func() *parser.AddSampleRequest {
		return &parser.AddSampleRequest{Name: "edge-2", Text: []byte("x 192.0.2.5 up\n"), SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown}
	}
	id, _ := library.ParseID(tIfaces)
	if _, err := library.AddSample(goodLibrary(), library.ID{Platform: "example-os", SoftwareVersion: "1-2-3-a", CommandStem: "no-such"}, ok()); !errors.Is(err, library.ErrNoSuchParser) {
		t.Errorf("no such parser: got %v", err)
	}
	sid, _ := library.ParseID(tIfaces + "/samples/edge-2")
	if _, err := library.AddSample(goodLibrary(), sid, ok()); err == nil {
		t.Errorf("a sample id must be refused")
	}
	broken := goodLibrary()
	delete(broken, "other-os/platform.yaml")
	var le *parser.LoadError
	if _, err := library.AddSample(broken, id, ok()); !errors.As(err, &le) {
		t.Errorf("a broken library must be refused with its load error, got %v", err)
	}
	r := ok()
	r.Name, r.SoftwareVersion, r.VersionSource = "edge-1", "1.2(3)A", parser.VersionAsserted
	if _, err := library.AddSample(goodLibrary(), id, r); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("clash: got %v", err)
	}
}

// Adding a sample to a model-made parser no person approved leaves it
// unapproved: provenance is never touched.
func TestLibraryAddSampleKeepsModelMadeUnapproved(t *testing.T) {
	f := goodLibrary()
	replaceIn(f, "example-os/commands/show-interfaces-brief/templates.yaml", "      generator: human\n      gottp_version: v0.3.0\n", "      generator: model\n      model_id: example-model\n      created: 2026-12-01T10:00:00Z\n      allowlist_version: 2\n")
	id, _ := library.ParseID(tIfaces)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if !library.ModelMadeUnapproved(parserIn(t, lib, tIfaces).Manifest) {
		t.Fatal("fixture must be model-made and unapproved")
	}
	res, err := library.AddSample(f, id, &parser.AddSampleRequest{Name: "edge-2", Text: []byte("x 192.0.2.5 up\n"), SoftwareVersion: "1.2(3)A", VersionSource: parser.VersionAsserted})
	if err != nil {
		t.Fatal(err)
	}
	lib, err = library.Load(overlayFS(f, res.Files))
	if err != nil {
		t.Fatal(err)
	}
	p := parserIn(t, lib, tIfaces)
	if !library.ModelMadeUnapproved(p.Manifest) || p.Manifest.Provenance.Accepted != "" || p.Manifest.Provenance.HumanEdited {
		t.Errorf("adding a sample made the parser look approved: %+v", p.Manifest.Provenance)
	}
}

func TestIDFor(t *testing.T) {
	id, err := library.IDFor("Example OS", "1.2(3)A", "show interfaces brief")
	if err != nil || id.String() != tIfaces {
		t.Errorf("IDFor = %v, %v", id, err)
	}
	for _, bad := range [][3]string{{"---", "1", "show x"}, {"X", "", "show x"}, {"X", "1", "!!"}} {
		if _, err := library.IDFor(bad[0], bad[1], bad[2]); err == nil || !strings.Contains(err.Error(), "no letter or digit") {
			t.Errorf("IDFor(%q) = %v", bad, err)
		}
	}
}

var newAt = time.Date(2026, 12, 3, 11, 45, 30, 500, time.FixedZone("example", 3600))

const newTemplate = "<group name=\"routes*\">\n{{ prefix | PREFIX }} via {{ next_hop | IP }}\n</group>\n"

func TestNewParserOnAnExistingPlatform(t *testing.T) {
	f := goodLibrary()
	res, err := library.NewParser(f, &library.NewParserRequest{Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show ip route", Template: newTemplate, Created: newAt})
	if err != nil {
		t.Fatal(err)
	}
	dir := "example-os/1-2-3-a/show-ip-route"
	if res.Kind != library.KindParserNew || res.Parser != dir || res.NewPlatform {
		t.Errorf("result = %+v", res)
	}
	const cmd = "example-os/commands/show-ip-route"
	if want := []string{cmd + "/command.yaml", cmd + "/templates.yaml", cmd + "/templates/1.ttp", "example-os/versions/1-2-3-a.yaml"}; !reflect.DeepEqual(res.Paths, want) {
		t.Errorf("paths = %v, want %v", res.Paths, want)
	}
	lib, err := library.Load(overlayFS(f, res.Files))
	if err != nil {
		t.Fatal(err)
	}
	p := parserIn(t, lib, dir)
	pv := p.Manifest.Provenance
	if pv.Generator != parser.GeneratorHuman || pv.Created != "2026-12-03T10:45:30Z" || pv.Accepted != "" || pv.GottpVersion != "" || len(p.Manifest.Samples) != 0 {
		t.Errorf("manifest = %+v", p.Manifest)
	}
	if string(p.Template) != newTemplate {
		t.Errorf("template = %q", p.Template)
	}
}

func TestNewParserOnANewPlatform(t *testing.T) {
	f := goodLibrary()
	res, err := library.NewParser(f, &library.NewParserRequest{Platform: "Invented OS", SoftwareVersion: "9.0", Command: "show ip route", Template: newTemplate, Created: newAt})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NewPlatform {
		t.Errorf("want a new platform")
	}
	const cmd = "invented-os/commands/show-ip-route"
	want := []string{cmd + "/command.yaml", cmd + "/templates.yaml", cmd + "/templates/1.ttp", "invented-os/platform.yaml", "invented-os/versions/9-0.yaml"}
	if !reflect.DeepEqual(res.Paths, want) {
		t.Errorf("paths = %v, want %v", res.Paths, want)
	}
	lib, err := library.Load(overlayFS(f, res.Files))
	if err != nil {
		t.Fatal(err)
	}
	p := parserIn(t, lib, "invented-os/9-0/show-ip-route")
	if p.Manifest.Platform != "Invented OS" || p.Manifest.SoftwareVersion != "9.0" {
		t.Errorf("manifest = %+v", p.Manifest)
	}
}

func TestNewParserRefusals(t *testing.T) {
	ok := func() *library.NewParserRequest {
		return &library.NewParserRequest{Platform: "Example OS", SoftwareVersion: "1.2(3)A", Command: "show ip route", Template: newTemplate, Created: newAt}
	}
	cases := []struct {
		name string
		edit func(r *library.NewParserRequest)
		want string
	}{
		{"existing parser", func(r *library.NewParserRequest) { r.Command = "show interfaces brief" }, "already"},
		{"existing parser, other spelling", func(r *library.NewParserRequest) { r.Command = "Show Interfaces  Brief" }, "already"},
		{"platform mismatch", func(r *library.NewParserRequest) { r.Platform = "example os" }, "Example OS"},
		{"no folder name", func(r *library.NewParserRequest) { r.Platform = "---" }, "no letter or digit"},
		{"version collision", func(r *library.NewParserRequest) { r.SoftwareVersion = "1.2(3)-A" }, "collision"},
		{"empty template", func(r *library.NewParserRequest) { r.Template = " \n" }, "empty"},
		{"template not utf-8", func(r *library.NewParserRequest) { r.Template = "<group>\n{{ a }} \xff\n</group>\n" }, "UTF-8"},
		{"template nul", func(r *library.NewParserRequest) { r.Template = "<group>\n{{ a }} \x00\n</group>\n" }, "NUL"},
		{"template doesn't compile", func(r *library.NewParserRequest) {
			r.Template = "<vars include=\"vars.yaml\"/>\n<group>\n{{ a }}\n</group>\n"
		}, "compile"},
		{"no created", func(r *library.NewParserRequest) { r.Created = time.Time{} }, "created"},
		{"newline in command", func(r *library.NewParserRequest) { r.Command = "show ip route\nplatform: x" }, "control character"},
		{"control in platform", func(r *library.NewParserRequest) { r.Platform = "Example\x7fOS" }, "control character"},
		{"newline in version", func(r *library.NewParserRequest) { r.SoftwareVersion = "1.2\n" }, "control character"},
		{"bidi override in platform", func(r *library.NewParserRequest) { r.Platform = "Acme\u202eSO" }, "isn't printable"},
		{"zero-width space in version", func(r *library.NewParserRequest) { r.SoftwareVersion = "1\u200b" }, "isn't printable"},
		{"no-break space in command", func(r *library.NewParserRequest) { r.Command = "show\u00a0ip route" }, "isn't printable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ok()
			c.edit(r)
			res, err := library.NewParser(goodLibrary(), r)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want an error with %q, got %v (%+v)", c.want, err, res)
			}
		})
	}
	broken := goodLibrary()
	delete(broken, "other-os/platform.yaml")
	var le *parser.LoadError
	if _, err := library.NewParser(broken, ok()); !errors.As(err, &le) {
		t.Errorf("a broken library must be refused with its load error, got %v", err)
	}
}

// A sample of another software version goes to that version's parser of
// the command, on the same template and revision as the parser the
// sample was given to (a new version list records it as based_on).
func TestLibraryAddSampleOfAnotherVersion(t *testing.T) {
	f := goodLibrary()
	id, _ := library.ParseID(tIfaces)
	res, err := library.AddSample(f, id, &parser.AddSampleRequest{Name: "edge-2", Text: []byte("Gi0/2 192.0.2.5 up\n"), SoftwareVersion: "unknown", VersionSource: parser.VersionUnknown})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"example-os/commands/show-interfaces-brief/command.yaml", "example-os/commands/show-interfaces-brief/samples/unknown/edge-2.txt", "example-os/versions/unknown.yaml"}
	if res.Parser != "example-os/unknown/show-interfaces-brief" || !reflect.DeepEqual(res.Paths, want) {
		t.Fatalf("parser %s, paths %v", res.Parser, res.Paths)
	}
	lib, err := library.Load(overlayFS(f, res.Files))
	if err != nil {
		t.Fatal(err)
	}
	p := parserIn(t, lib, "example-os/unknown/show-interfaces-brief")
	if len(p.Samples) != 1 || lib.RealPath(p.Dir+"/template.ttp") != "example-os/commands/show-interfaces-brief/templates/1.ttp" {
		t.Errorf("unknown's parser: %+v", p.Samples)
	}
	if got := string(overlayFS(f, res.Files)["example-os/versions/unknown.yaml"].Data); !strings.Contains(got, "show-interfaces-brief:\n    template: 1\n") || !strings.Contains(got, "show-clock:") {
		t.Errorf("version list:\n%s", got)
	}
}
