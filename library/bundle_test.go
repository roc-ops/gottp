package library_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

var exportNow = time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)

const (
	tmplInterfaces = "<group name=\"interfaces\">\n{{ name }} {{ ip | IP }} {{ status }}\n</group>\n"
	tmplArp        = "<group name=\"entries\">\n{{ address | IP }} {{ mac | MAC }} {{ interface }}\n</group>\n"
	sampleIfaces   = "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n"
	sampleArp      = "192.0.2.10 02:00:00:aa:bb:01 Gi0/0\n203.0.113.7 02:00:00:aa:bb:02 Gi0/1\n"
)

func bundleManifest(platform, version, command, stem string) string {
	return "format_version: 1\nplatform: " + platform + "\nsoftware_version: " + q(version) + "\ncommand: " + command +
		"\ncommand_stem: " + stem + "\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: " + q(version) +
		"\n    version_source: asserted\n"
}

func addRaw(f fstest.MapFS, dir, platform, version, command, stem, tmpl, sample string) {
	f[dir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(bundleManifest(platform, version, command, stem))}
	f[dir+"/template.ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
	f[dir+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte(sample)}
}

// inferAndApprove infers the parser's schema with revision and approves
// its samples, writing both into f, through the public API.
func inferAndApprove(t *testing.T, f fstest.MapFS, dir, revision string) {
	t.Helper()
	lib, err := library.Load(f)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, p := range lib.Parsers {
		if p.Dir != dir {
			continue
		}
		res, err := p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(p), Revision: revision})
		if err != nil {
			t.Fatalf("infer %s: %v", dir, err)
		}
		for _, file := range res.Files {
			f[file.Path] = &fstest.MapFile{Data: file.Data}
		}
		id, err := library.ParseID(dir)
		if err != nil {
			t.Fatal(err)
		}
		ar, err := library.Approve(f, id, library.ApproveOptions{GottpVersion: "v0.5.0", Accepted: exportNow})
		if err != nil || !ar.Passed {
			t.Fatalf("approve %s: %v %+v", dir, err, ar)
		}
		for _, file := range ar.Files {
			f[file.Path] = &fstest.MapFile{Data: file.Data}
		}
		return
	}
	t.Fatalf("no parser %s", dir)
}

// bundleLibrary has platform Example OS with two software versions, two
// commands each, and two parsers the bundle skips (one with no schema,
// one with an unknown software version), and a second platform.
func bundleLibrary(t *testing.T) fstest.MapFS {
	t.Helper()
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\nschema:\n  namespace_base: urn:example:os\n")},
		"other-os/platform.yaml":   {Data: []byte("platform: Other-OS\n")},
	}
	addRaw(f, "example-os/1-2-3-a/show-interfaces-brief", "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/1-2-3-a/show-arp", "Example OS", "1.2(3)A", "show arp", "show-arp", tmplArp, sampleArp)
	addRaw(f, "example-os/2-0/show-interfaces-brief", "Example OS", "2.0", "show interfaces brief", "show-interfaces-brief", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/2-0/show-arp", "Example OS", "2.0", "show arp", "show-arp", tmplArp, sampleArp)
	addRaw(f, "example-os/2-0/show-clock", "Example OS", "2.0", "show clock", "show-clock", "<group name=\"clock\">\n{{ time }} {{ zone }}\n</group>\n", "10:00:00 UTC\n")
	addRaw(f, "example-os/unknown/show-arp", "Example OS", "unknown", "show arp", "show-arp", tmplArp, sampleArp)
	addRaw(f, "other-os/9-0/show-arp", "Other-OS", "9.0", "show arp", "show-arp", tmplArp, sampleArp)
	inferAndApprove(t, f, "example-os/1-2-3-a/show-interfaces-brief", "2026-11-01")
	inferAndApprove(t, f, "example-os/1-2-3-a/show-arp", "2026-11-15")
	inferAndApprove(t, f, "example-os/2-0/show-interfaces-brief", "2026-11-20")
	inferAndApprove(t, f, "example-os/2-0/show-arp", "2026-10-01")
	inferAndApprove(t, f, "example-os/unknown/show-arp", "2026-10-01")
	inferAndApprove(t, f, "other-os/9-0/show-arp", "2026-09-30")
	return f
}

func exportOpts(platforms ...string) library.BundleOptions {
	return library.BundleOptions{Platforms: platforms, GottpVersion: "v0.5.0", Now: exportNow}
}

// checkBundleJSON validates a bundle result's JSON against the published
// result schema.
func checkBundleJSON(t *testing.T, res *library.BundleResult) {
	t.Helper()
	testSchemaOnce.Do(func() { testSchemaOnce.s, testSchemaOnce.err = jsonschema.Compile(parser.ResultSchema()) })
	if testSchemaOnce.err != nil {
		t.Fatal(testSchemaOnce.err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := testSchemaOnce.s.Validate(doc); err != nil {
		t.Fatalf("bundle result doesn't fit the published result schema: %v\n%s", err, b)
	}
}

func mustExport(t *testing.T, f fstest.MapFS, opts library.BundleOptions) *library.BundleResult {
	t.Helper()
	res, err := library.ExportBundle(f, opts)
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	checkBundleJSON(t, res)
	if !res.Passed {
		b, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("export didn't pass:\n%s", b)
	}
	return res
}

func fileMap(files []library.File) map[string]string {
	m := map[string]string{}
	for _, f := range files {
		m[f.Path] = string(f.Data)
	}
	return m
}

func TestExportBundleNamesAndTransform(t *testing.T) {
	f := bundleLibrary(t)
	res := mustExport(t, f, exportOpts("example-os"))
	files := fileMap(res.Files)

	var paths []string
	for _, file := range res.Files {
		paths = append(paths, file.Path)
	}
	want := []string{
		"example-os/bundle.yaml",
		"example-os/templates/example-os/1-2-3-a/show-arp.ttp",
		"example-os/templates/example-os/1-2-3-a/show-interfaces-brief.ttp",
		"example-os/templates/example-os/2-0/show-arp.ttp",
		"example-os/templates/example-os/2-0/show-interfaces-brief.ttp",
		"example-os/yang-library.json",
		"example-os/yang/example-os-1-2-3-a-show-arp.yang",
		"example-os/yang/example-os-1-2-3-a-show-interfaces-brief.yang",
		"example-os/yang/example-os-1-2-3-a.yang",
		"example-os/yang/example-os-2-0-show-arp.yang",
		"example-os/yang/example-os-2-0-show-interfaces-brief.yang",
		"example-os/yang/example-os-2-0.yang",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("files:\n got %q\nwant %q", paths, want)
	}

	wantModule := `module example-os-1-2-3-a {
  yang-version 1.1;
  namespace urn:example:os:example-os:1-2-3-a;
  prefix example-os-1-2-3-a;

  include example-os-1-2-3-a-show-arp {
    revision-date 2026-11-15;
  }
  include example-os-1-2-3-a-show-interfaces-brief {
    revision-date 2026-11-01;
  }

  revision 2026-11-15;
}
`
	if got := files["example-os/yang/example-os-1-2-3-a.yang"]; got != wantModule {
		t.Errorf("module:\n%s\nwant:\n%s", got, wantModule)
	}

	sub := files["example-os/yang/example-os-1-2-3-a-show-interfaces-brief.yang"]
	for _, s := range []string{
		"submodule example-os-1-2-3-a-show-interfaces-brief {\n  yang-version 1.1;\n  belongs-to example-os-1-2-3-a {\n    prefix example-os-1-2-3-a;\n  }\n",
		"\n  revision 2026-11-01;\n",
		"\n  typedef show-interfaces-brief-ipv4-address {\n",
		"type show-interfaces-brief-ipv4-address;",
		"\n  container show-interfaces-brief {\n    config false;\n    list interfaces {\n",
	} {
		if !strings.Contains(sub, s) {
			t.Errorf("submodule should hold %q:\n%s", s, sub)
		}
	}
	for _, s := range []string{"namespace", "\nmodule ", "typedef ipv4-address", "type ipv4-address;"} {
		if strings.Contains(sub, s) {
			t.Errorf("submodule should not hold %q:\n%s", s, sub)
		}
	}
	// One container only: the standalone schema's own, reused.
	if n := strings.Count(sub, "container "); n != 1 {
		t.Errorf("submodule holds %d containers, want the one it had:\n%s", n, sub)
	}

	// The template: only yang= changes, and the data path stays the same.
	orig := string(f["example-os/1-2-3-a/show-interfaces-brief/template.ttp"].Data)
	got := files["example-os/templates/example-os/1-2-3-a/show-interfaces-brief.ttp"]
	from := `yang="example-os-1-2-3-a-show-interfaces-brief:show-interfaces-brief/interfaces"`
	to := `yang="example-os-1-2-3-a:show-interfaces-brief/interfaces"`
	if !strings.Contains(orig, from) {
		t.Fatalf("standalone template lacks %s:\n%s", from, orig)
	}
	if want := strings.Replace(orig, from, to, 1); got != want {
		t.Errorf("template:\n%s\nwant:\n%s", got, want)
	}

	// The result.
	if len(res.Platforms) != 1 || res.Platforms[0].NamespaceBase != "urn:example:os" || res.Platforms[0].Platform != "Example OS" {
		t.Fatalf("platforms: %+v", res.Platforms)
	}
	if len(res.Proof) != 4 {
		t.Errorf("proof checked %d parsers, want 4", len(res.Proof))
	}
	for _, cr := range res.Proof {
		if !cr.Passed || cr.LibraryID == "" || cr.LibraryDigest == "" {
			t.Errorf("proof of %s: %+v", cr.Parser.Path, cr)
		}
	}
	if res.Guard == nil || !res.Guard.Passed {
		t.Errorf("guard: %+v", res.Guard)
	}
	digest, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	if res.LibraryDigest != digest {
		t.Errorf("digest %s, want %s", res.LibraryDigest, digest)
	}

	// bundle.yaml.
	wantYAML := `format_version: 1
gottp_version: v0.5.0
included:
  - module: example-os-1-2-3-a
    parser: example-os/1-2-3-a/show-arp
    submodule: example-os-1-2-3-a-show-arp
    template: templates/example-os/1-2-3-a/show-arp.ttp
  - module: example-os-1-2-3-a
    parser: example-os/1-2-3-a/show-interfaces-brief
    submodule: example-os-1-2-3-a-show-interfaces-brief
    template: templates/example-os/1-2-3-a/show-interfaces-brief.ttp
  - module: example-os-2-0
    parser: example-os/2-0/show-arp
    submodule: example-os-2-0-show-arp
    template: templates/example-os/2-0/show-arp.ttp
  - module: example-os-2-0
    parser: example-os/2-0/show-interfaces-brief
    submodule: example-os-2-0-show-interfaces-brief
    template: templates/example-os/2-0/show-interfaces-brief.ttp
library_digest: ` + digest + `
library_id: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69
modules:
  - name: example-os-1-2-3-a
    namespace: urn:example:os:example-os:1-2-3-a
    revision: "2026-11-15"
    submodules:
      - name: example-os-1-2-3-a-show-arp
        revision: "2026-11-15"
      - name: example-os-1-2-3-a-show-interfaces-brief
        revision: "2026-11-01"
  - name: example-os-2-0
    namespace: urn:example:os:example-os:2-0
    revision: "2026-11-20"
    submodules:
      - name: example-os-2-0-show-arp
        revision: "2026-10-01"
      - name: example-os-2-0-show-interfaces-brief
        revision: "2026-11-20"
namespace_base: urn:example:os
platform: Example OS
skipped:
  - parser: example-os/2-0/show-clock
    reason: the parser has no schema.yang
  - parser: example-os/unknown/show-arp
    reason: the parser's software version is unknown
`
	if got := files["example-os/bundle.yaml"]; got != wantYAML {
		t.Errorf("bundle.yaml:\n%s\nwant:\n%s", got, wantYAML)
	}

	// yang-library.json (RFC 8525).
	var yl struct {
		Library struct {
			ContentID string `json:"content-id"`
			ModuleSet []struct {
				Name   string `json:"name"`
				Module []struct {
					Name, Namespace, Revision string
					Submodule                 []struct{ Name, Revision string }
				} `json:"module"`
			} `json:"module-set"`
		} `json:"ietf-yang-library:yang-library"`
	}
	if err := json.Unmarshal([]byte(files["example-os/yang-library.json"]), &yl); err != nil {
		t.Fatal(err)
	}
	ms := yl.Library.ModuleSet
	if !strings.HasPrefix(yl.Library.ContentID, "sha256:") || len(ms) != 1 || len(ms[0].Module) != 2 ||
		ms[0].Module[1].Name != "example-os-2-0" || ms[0].Module[1].Revision != "2026-11-20" ||
		len(ms[0].Module[1].Submodule) != 2 || ms[0].Module[1].Submodule[0].Name != "example-os-2-0-show-arp" {
		t.Errorf("yang-library.json:\n%s", files["example-os/yang-library.json"])
	}
}

// The bundle validates: the bundle module set loads, and a rewritten
// template parses its sample against it, as gottp's own CheckBundle
// shows for every included parser; here a second platform and the
// namespace override are checked too.
func TestExportBundleSeveralPlatformsAndNamespaceOverride(t *testing.T) {
	f := bundleLibrary(t)
	opts := exportOpts("other-os", "example-os", "other-os")
	opts.NamespaceBase = "urn:example:override"
	res := mustExport(t, f, opts)
	if len(res.Platforms) != 2 || res.Platforms[0].Dir != "example-os" || res.Platforms[1].Dir != "other-os" {
		t.Fatalf("platforms: %+v", res.Platforms)
	}
	files := fileMap(res.Files)
	if !strings.Contains(files["other-os/yang/other-os-9-0.yang"], "namespace urn:example:override:other-os:9-0;") {
		t.Errorf("namespace override missing:\n%s", files["other-os/yang/other-os-9-0.yang"])
	}
	if _, ok := files["other-os/templates/other-os/9-0/show-arp.ttp"]; !ok {
		t.Errorf("other-os template missing: %v", files)
	}
}

func TestExportBundleIsByteIdentical(t *testing.T) {
	f := bundleLibrary(t)
	a := mustExport(t, f, exportOpts("example-os", "other-os"))
	opts := exportOpts("other-os", "example-os")
	opts.Now = exportNow.Add(72 * time.Hour) // the clock changes nothing without a removal
	b := mustExport(t, f, opts)
	if !reflect.DeepEqual(a.Files, b.Files) {
		t.Fatal("two exports of the same library differ")
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if !bytes.Equal(ja, jb) {
		t.Fatalf("two results differ:\n%s\n%s", ja, jb)
	}
	// Exporting into a folder holding exactly that bundle changes nothing.
	prev := fstest.MapFS{}
	for _, file := range a.Files {
		prev[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	opts.Previous = prev
	c := mustExport(t, f, opts)
	if !reflect.DeepEqual(a.Files, c.Files) {
		t.Fatal("re-exporting over the same bundle changed it")
	}
}

func TestExportBundleRevisions(t *testing.T) {
	f := bundleLibrary(t)
	first := mustExport(t, f, exportOpts("example-os"))
	prev := fstest.MapFS{}
	for _, file := range first.Files {
		prev[file.Path] = &fstest.MapFile{Data: file.Data}
	}

	// Removing a command bumps its module's revision to the export date;
	// the other module keeps the latest of its submodules'.
	for k := range f {
		if strings.HasPrefix(k, "example-os/1-2-3-a/show-arp/") {
			delete(f, k)
		}
	}
	opts := exportOpts("example-os")
	opts.Previous = prev
	res := mustExport(t, f, opts)
	mods := res.Platforms[0].Modules
	if mods[0].Name != "example-os-1-2-3-a" || mods[0].Revision != "2026-12-02" || !reflect.DeepEqual(mods[0].Removed, []string{"example-os-1-2-3-a-show-arp"}) {
		t.Errorf("module with a removed command: %+v", mods[0])
	}
	if mods[1].Revision != "2026-11-20" || len(mods[1].Removed) != 0 {
		t.Errorf("unchanged module: %+v", mods[1])
	}
	files := fileMap(res.Files)
	mod := files["example-os/yang/example-os-1-2-3-a.yang"]
	if !strings.Contains(mod, "\n  revision 2026-12-02;\n") || strings.Contains(mod, "show-arp") {
		t.Errorf("module:\n%s", mod)
	}
	// A submodule keeps its schema's revision.
	if !strings.Contains(files["example-os/yang/example-os-1-2-3-a-show-interfaces-brief.yang"], "revision 2026-11-01;") {
		t.Error("submodule lost its revision")
	}

	// Without the previous bundle there is nothing to compare against.
	res = mustExport(t, f, exportOpts("example-os"))
	if r := res.Platforms[0].Modules[0].Revision; r != "2026-11-01" {
		t.Errorf("revision without a previous bundle = %s, want the latest submodule's", r)
	}

	// Exporting again over the bumped bundle never moves the revision
	// back.
	bumped := fstest.MapFS{}
	for _, file := range mustExport(t, f, opts).Files {
		bumped[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	opts.Previous = bumped
	opts.Now = exportNow.Add(48 * time.Hour)
	res = mustExport(t, f, opts)
	if r := res.Platforms[0].Modules[0].Revision; r != "2026-12-02" {
		t.Errorf("revision after re-export = %s, want the bumped 2026-12-02 kept", r)
	}
}

func TestExportBundlePreviousOfAnotherLibrary(t *testing.T) {
	f := bundleLibrary(t)
	first := mustExport(t, f, exportOpts("example-os"))
	prev := fstest.MapFS{}
	for _, file := range first.Files {
		prev[file.Path] = &fstest.MapFile{Data: bytes.Replace(file.Data, []byte("5f0c6a8e-2b1d"), []byte("00000000-2b1d"), 1)}
	}
	opts := exportOpts("example-os")
	opts.Previous = prev
	if _, err := library.ExportBundle(f, opts); err == nil || !strings.Contains(err.Error(), "not this library") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestExportBundleSkipsAreListedNotFailed(t *testing.T) {
	f := bundleLibrary(t)
	res := mustExport(t, f, exportOpts("example-os"))
	want := []library.BundleSkipped{
		{Parser: "example-os/2-0/show-clock", Reason: library.SkipNoSchema},
		{Parser: "example-os/unknown/show-arp", Reason: library.SkipUnknownVersion},
	}
	if got := res.Platforms[0].Skipped; !reflect.DeepEqual(got, want) {
		t.Errorf("skipped %+v, want %+v", got, want)
	}
	// A platform with nothing to include still gets its bundle.yaml.
	for k := range f {
		if strings.HasPrefix(k, "other-os/9-0/") {
			delete(f, k)
		}
	}
	res = mustExport(t, f, exportOpts("other-os"))
	files := fileMap(res.Files)
	if len(files) != 2 || !strings.Contains(files["other-os/bundle.yaml"], "modules: []") {
		t.Errorf("empty platform bundle: %v", files)
	}
}

// The proof has no bypass: a deliberately broken rewrite, of the template
// or of a submodule, returns no file and a failure report.
func TestExportBundleProofCatchesABrokenRewrite(t *testing.T) {
	f := bundleLibrary(t)
	for name, br := range map[string]struct {
		rebind func([]byte, string, string) ([]byte, error)
		sub    func([]byte) []byte
		rule   string
	}{
		"template": {rebind: func(tmpl []byte, from, to string) ([]byte, error) {
			out, err := parser.RebindTemplate(tmpl, from, to)
			return bytes.Replace(out, []byte("/interfaces\""), []byte("/interface\""), 1), err
		}, rule: parser.RuleYANGError},
		"submodule": {sub: func(text []byte) []byte {
			return bytes.Replace(text, []byte("leaf status {\n        type string;"), []byte("leaf status {\n        type int64;"), 1)
		}, rule: parser.RuleYANGError},
	} {
		t.Run(name, func(t *testing.T) {
			restore := library.BreakRewriteForTest(br.rebind, br.sub)
			defer restore()
			res, err := library.ExportBundle(f, exportOpts("example-os"))
			if err != nil {
				t.Fatal(err)
			}
			if res.Passed || res.Files != nil {
				t.Fatalf("a broken rewrite passed: %+v", res)
			}
			checkBundleJSON(t, res)
			var failed []string
			var rules []string
			for _, cr := range res.Proof {
				if !cr.Passed {
					failed = append(failed, cr.Parser.Path)
					if len(cr.Reports) == 0 {
						t.Errorf("%s: no failure report", cr.Parser.Path)
					}
					for _, rep := range cr.Reports {
						for _, fl := range rep.Failures {
							rules = append(rules, fl.Rule)
						}
						if !strings.Contains(rep.Template, "yang=\"example-os-") || rep.Schema == "" || !strings.HasPrefix(rep.Schema, "submodule ") {
							t.Errorf("report should carry the rewritten template and the submodule: %+v", rep)
						}
					}
				}
			}
			if !reflect.DeepEqual(failed, []string{"example-os/1-2-3-a/show-interfaces-brief", "example-os/2-0/show-interfaces-brief"}) {
				t.Errorf("failed proofs %v", failed)
			}
			if !strings.Contains(strings.Join(rules, " "), br.rule) {
				t.Errorf("rules %v, want %s", rules, br.rule)
			}
		})
	}
}

// An unapproved sample can't be compared, so the proof fails.
func TestExportBundleProofNeedsApprovedOutput(t *testing.T) {
	f := bundleLibrary(t)
	delete(f, "example-os/2-0/show-arp/expected/edge-1.json")
	res, err := library.ExportBundle(f, exportOpts("example-os"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Files != nil {
		t.Fatal("an unapproved sample passed the proof")
	}
}

// CheckBundle, the proof, on its own: a correct bundle passes, a template
// that binds the standalone module fails.
func TestCheckBundle(t *testing.T) {
	f := bundleLibrary(t)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	res := mustExport(t, f, exportOpts("example-os"))
	files := fileMap(res.Files)
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == "example-os/2-0/show-arp" {
			p = q
		}
	}
	mods := map[string]string{}
	for _, n := range []string{"example-os-2-0", "example-os-2-0-show-arp", "example-os-2-0-show-interfaces-brief"} {
		mods[n] = files["example-os/yang/"+n+".yang"]
	}
	b := parser.BundleSchema{Template: []byte(files["example-os/templates/example-os/2-0/show-arp.ttp"]), Module: "example-os-2-0", Submodule: "example-os-2-0-show-arp", Files: mods}
	cr, err := p.CheckBundle(b)
	if err != nil || !cr.Passed {
		t.Fatalf("CheckBundle: %v %+v", err, cr)
	}
	b.Template = p.Template
	cr, err = p.CheckBundle(b)
	if err != nil || cr.Passed || cr.Failures[0].Rule != parser.RuleSchemaBinding {
		t.Fatalf("the standalone binding should fail: %v %+v", err, cr)
	}
}

func TestRebindTemplate(t *testing.T) {
	tmpl := "<!-- keep -->\n<group name='a' yang='m-x:x/a'>\n{{ v }}\n<group name=\"b\">\n{{ w }}\n</group>\n</group>\n"
	got, err := parser.RebindTemplate([]byte(tmpl), "m-x", "m")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(tmpl, "yang='m-x:x/a'", "yang='m:x/a'", 1); string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if _, err := parser.RebindTemplate([]byte(tmpl), "other", "m"); err == nil || !strings.Contains(err.Error(), "doesn't name module") {
		t.Errorf("a binding of another module should fail: %v", err)
	}
}

// problemsOf exports and returns the problems, failing when the export
// passed.
func problemsOf(t *testing.T, f fstest.MapFS, platform string) []string {
	t.Helper()
	res, err := library.ExportBundle(f, exportOpts(platform))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Files != nil || len(res.Proof) != 0 {
		t.Fatalf("want problems and no proof, got %+v", res)
	}
	checkBundleJSON(t, res)
	var out []string
	for _, p := range res.Problems {
		out = append(out, p.Path+": "+p.Message)
	}
	return out
}

func TestExportBundleFailsLoudlyOnWhatTheTransformCantCarry(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	for name, tc := range map[string]struct {
		old, new, want string
	}{
		"top-level leaf": {"\n  container show-arp {", "\n  leaf extra {\n    type string;\n  }\n\n  container show-arp {",
			schema + `: line 20:3: top-level leaf "extra": the bundle reuses the schema's one top-level container "show-arp"`},
		"other container": {"\n  container show-arp {", "\n  container extra {\n    config false;\n  }\n\n  container show-arp {",
			schema + `: line 20:3: top-level container "extra"`},
		"feature": {"\n  container show-arp {", "\n  feature lab;\n\n  container show-arp {",
			schema + `: line 20:3: top-level feature: the submodule transform can't carry it`},
		"no container": {"container show-arp {", "container arp {",
			`top-level container "arp"`},
		"yang 1.0":    {"yang-version 1.1;", "yang-version 1;", schema + ": line 2:3: yang-version 1: a schema bundle is YANG 1.1"},
		"no revision": {"\n  revision 2026-10-01;\n", "\n", schema + ": line 1:1: module example-os-2-0-show-arp has no revision statement"},
		"identity in must": {"\n  container show-arp {\n    config false;", "\n  identity kind;\n\n  container show-arp {\n    config false;\n    must \"derived-from(x, 'kind')\";",
			"names an identity in an XPath expression"},
	} {
		t.Run(name, func(t *testing.T) {
			f := bundleLibrary(t)
			replaceIn(f, schema, tc.old, tc.new)
			probs := problemsOf(t, f, "example-os")
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("problems:\n%s\nwant one holding %q", strings.Join(probs, "\n"), tc.want)
			}
		})
	}
}

func TestExportBundleNameCollisions(t *testing.T) {
	// Software version 1 with command "a show" and software version 1.a
	// with command "show" both give example-os-1-a-show.
	f := bundleLibrary(t)
	addRaw(f, "example-os/1/a-show", "Example OS", "1", "a show", "a-show", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/1-a/show", "Example OS", "1.a", "show", "show", tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, "example-os/1/a-show", "2026-11-01")
	inferAndApprove(t, f, "example-os/1-a/show", "2026-11-01")
	probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, `example-os/1-a/show/manifest.yaml: collision after cleanup: the bundle name "example-os-1-a-show" is also the name for example-os/1/a-show/manifest.yaml`) {
		t.Errorf("problems:\n%s", probs)
	}

	// Renamed typedefs collide: show + ipv4-address and show-ipv4 +
	// address.
	f = bundleLibrary(t)
	addRaw(f, "example-os/2-0/show", "Example OS", "2.0", "show", "show", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/2-0/show-ipv4", "Example OS", "2.0", "show ipv4", "show-ipv4", tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, "example-os/2-0/show", "2026-11-01")
	inferAndApprove(t, f, "example-os/2-0/show-ipv4", "2026-11-01")
	replaceIn(f, "example-os/2-0/show-ipv4/schema.yang", "typedef ipv4-address {", "typedef address {")
	replaceIn(f, "example-os/2-0/show-ipv4/schema.yang", "type ipv4-address;", "type address;")
	probs = strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, "collision after renaming: typedef show-ipv4-address is also defined by") {
		t.Errorf("problems:\n%s", probs)
	}
}

func TestExportBundleRewritesReferences(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	// A grouping used through the schema's own prefix, an identity with a
	// base, an identityref and a leafref through the own prefix.
	replaceIn(f, schema, "\n  container show-arp {\n    config false;\n", `
  identity kind;

  identity dynamic {
    base example-os-2-0-show-arp:kind;
  }

  grouping extra {
    leaf note {
      type string;
    }
    leaf kind {
      type identityref {
        base kind;
      }
    }
    leaf iface {
      type leafref {
        path "/example-os-2-0-show-arp:show-arp/example-os-2-0-show-arp:entries/example-os-2-0-show-arp:interface";
      }
    }
  }

  container show-arp {
    config false;
    container more {
      uses example-os-2-0-show-arp:extra;
    }
`)
	res := mustExport(t, f, exportOpts("example-os"))
	sub := fileMap(res.Files)["example-os/yang/example-os-2-0-show-arp.yang"]
	for _, s := range []string{
		"identity show-arp-kind;", "identity show-arp-dynamic {\n    base show-arp-kind;",
		"grouping show-arp-extra {", "base show-arp-kind;", "uses show-arp-extra;",
		"path /example-os-2-0:show-arp/example-os-2-0:entries/example-os-2-0:interface;",
	} {
		if !strings.Contains(sub, s) {
			t.Errorf("submodule should hold %q:\n%s", s, sub)
		}
	}
}

func TestExportBundleGuard(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceIn(f, schema, "\n  container show-arp {\n    config false;", "\n  container show-arp {\n    config false;\n    description \"seen on edge 10.20.30.40\";")
	res, err := library.ExportBundle(f, exportOpts("example-os"))
	blocked, ok := guard.IsBlocked(err)
	if !ok {
		t.Fatalf("want a guard block, got %v %+v", err, res)
	}
	if res.Passed || res.Files != nil || res.Guard == nil || res.Guard.Passed {
		t.Fatalf("a blocked export returned files: %+v", res)
	}
	checkBundleJSON(t, res)
	if len(blocked.Findings) != 1 || blocked.Findings[0].File != "example-os/yang/example-os-2-0-show-arp.yang" || blocked.Findings[0].Kind != "ipv4" {
		t.Fatalf("findings: %+v", blocked.Findings)
	}
	if strings.Contains(blocked.Findings[0].Preview, "10.20.30.40") {
		t.Error("the preview shows the value")
	}

	// An acceptance of the schema file it came from covers it.
	f["example-os/2-0/show-arp/guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: 10.20.30.40\n    kind: ipv4\n    scope: schema.yang\n    reason: lab address\n    accepted_by: Example Person\n    accepted_at: 2026-12-01T10:00:00Z\n")}
	res, err = library.ExportBundle(f, exportOpts("example-os"))
	if err != nil || !res.Passed || res.Guard.Accepted != 1 {
		var b *guard.Blocked
		errors.As(err, &b)
		t.Fatalf("accepted finding still blocks: %v %+v %+v", err, b.Result.Findings, b.Result.Problems)
	}
}

func TestExportBundleInvocationErrors(t *testing.T) {
	f := bundleLibrary(t)
	for name, opts := range map[string]library.BundleOptions{
		"no platform":      {GottpVersion: "v0.5.0", Now: exportNow},
		"unknown platform": {Platforms: []string{"nope"}, GottpVersion: "v0.5.0", Now: exportNow},
		"no version":       {Platforms: []string{"example-os"}, Now: exportNow},
		"no clock":         {Platforms: []string{"example-os"}, GottpVersion: "v0.5.0"},
		"bad base":         {Platforms: []string{"example-os"}, GottpVersion: "v0.5.0", Now: exportNow, NamespaceBase: "urn:a b"},
	} {
		if _, err := library.ExportBundle(f, opts); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	f["example-os/2-0/stray.txt"] = &fstest.MapFile{Data: []byte("x")}
	var le *parser.LoadError
	if _, err := library.ExportBundle(f, exportOpts("example-os")); !errors.As(err, &le) {
		t.Errorf("a broken library: want a *parser.LoadError, got %v", err)
	}
}

func TestBundleFiles(t *testing.T) {
	for p, want := range map[string]bool{
		"bundle.yaml": true, "yang-library.json": true, "yang/example-os-2-0.yang": true,
		"templates/example-os/2-0/show-arp.ttp": true, "notes.txt": false, "yang/x/y.yang": false,
		"templates/a/b.ttp": false,
	} {
		if got := library.IsBundleFile(p); got != want {
			t.Errorf("IsBundleFile(%q) = %v", p, got)
		}
	}
}

func TestExportBundleIsAPersonStep(t *testing.T) {
	if !library.IsPersonStep("export bundle") {
		t.Error("export bundle must be a person step")
	}
}
