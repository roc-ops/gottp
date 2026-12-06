package library_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"regexp"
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
	placeView(f,
		parser.File{Path: dir + "/manifest.yaml", Data: []byte(bundleManifest(platform, version, command, stem))},
		parser.File{Path: dir + "/template.ttp", Data: []byte(tmpl)},
		parser.File{Path: dir + "/samples/edge-1.txt", Data: []byte(sample)})
}

// inferAndApprove infers the parser's schema with revision and approves
// its samples, writing both into f, through the public API. The schema is
// then given the module name and namespace the schema inferrer gave before
// #666, "<platform>-<software_version>-<command_stem>": these fixtures are
// a library that hasn't been renamed (gottp schema rename-modules), which
// a schema bundle export still reads (TestRenameAMultiInputParser checks
// the bundle is the same once they are renamed).
func inferAndApprove(t *testing.T, f fstest.MapFS, dir, revision string) {
	t.Helper()
	inferNamed(t, f, dir, revision, true)
}

// perVersionNames rewrites an inferred schema and template to the module
// name and namespace the schema inferrer gave before #666.
func perVersionNames(t *testing.T, p *parser.Parser, res *parser.InferResult) []parser.File {
	t.Helper()
	v := parser.CleanName(p.Manifest.SoftwareVersion)
	plat, stem := parser.CleanName(p.Manifest.Platform), p.Manifest.CommandStem
	module := plat + "-" + v + "-" + stem
	ns := strings.TrimSuffix(res.Namespace, ":"+plat+":"+stem) + ":" + plat + ":" + v + ":" + stem
	schema := strings.ReplaceAll(string(res.Schema), res.Namespace, ns)
	schema = strings.ReplaceAll(schema, res.Module, module)
	tmpl, err := parser.RebindTemplate(res.Template, res.Module, module)
	if err != nil {
		t.Fatal(err)
	}
	var out []parser.File
	for _, f := range res.Files {
		switch path.Base(f.Path) {
		case parser.SchemaFile:
			f.Data = []byte(schema)
		case parser.TemplateFile:
			f.Data = tmpl
		}
		out = append(out, f)
	}
	return out
}

func inferNamed(t *testing.T, f fstest.MapFS, dir, revision string, perVersion bool) {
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
		files := res.Files
		if perVersion {
			files = perVersionNames(t, p, res)
		}
		placeView(f, files...)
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
	// The fixtures' modules have revisions with no based_on (made before
	// it was recorded), each incompatible: exportBundle confirms what such
	// an export lists, as a person would (ADR 0006); the labelling tests
	// (labels_test.go) confirm nothing on their own.
	return library.BundleOptions{Platforms: platforms, GottpVersion: "v0.5.0", Now: exportNow, ConfirmIncompatible: []string{autoConfirm}}
}

// autoConfirm, in BundleOptions.ConfirmIncompatible, makes exportBundle
// confirm every incompatible revision the export lists.
const autoConfirm = "auto-confirm@0000-00-00"

// exportBundle is library.ExportBundle, confirming every incompatible
// revision the export lists when opts asks for it (autoConfirm).
func exportBundle(f fs.FS, opts library.BundleOptions) (*library.BundleResult, error) {
	auto := false
	var keep []string
	for _, c := range opts.ConfirmIncompatible {
		if c == autoConfirm {
			auto = true
			continue
		}
		keep = append(keep, c)
	}
	opts.ConfirmIncompatible = keep
	res, err := library.ExportBundle(f, opts)
	if err != nil || !auto || len(res.Unconfirmed()) == 0 {
		return res, err
	}
	for _, l := range res.Unconfirmed() {
		opts.ConfirmIncompatible = append(opts.ConfirmIncompatible, l.Module+"@"+l.Date)
	}
	return library.ExportBundle(f, opts)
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
	res, err := exportBundle(f, opts)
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

// copyFS is a shallow copy of f.
func copyFS(f fstest.MapFS) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range f {
		out[k] = v
	}
	return out
}

// divergeArp gives example-os/2-0/show-arp a schema of its own: a template
// with one more field, inferred with revision and approved.
func divergeArp(t *testing.T, f fstest.MapFS, revision string) {
	t.Helper()
	arpVariant(t, f, "2.0", "age", revision)
}

// arpVariant puts a show-arp parser in software version folder version
// whose template has one more field than the others' (field), inferred
// with revision and approved. Each field gives another schema.
func arpVariant(t *testing.T, f fstest.MapFS, version, field, revision string) {
	t.Helper()
	dir := "example-os/" + parser.CleanName(version) + "/show-arp"
	removeParser(f, dir)
	addRaw(f, dir, "Example OS", version, "show arp", "show-arp",
		"<group name=\"entries\">\n{{ address | IP }} {{ mac | MAC }} {{ interface }} {{ "+field+" }}\n</group>\n",
		"192.0.2.10 02:00:00:aa:bb:01 Gi0/0 5\n203.0.113.7 02:00:00:aa:bb:02 Gi0/1 12\n")
	inferAndApprove(t, f, dir, revision)
}

func bundlePaths(res *library.BundleResult) []string {
	var paths []string
	for _, file := range res.Files {
		paths = append(paths, file.Path)
	}
	return paths
}

func TestExportBundleNamesAndTransform(t *testing.T) {
	f := bundleLibrary(t)
	res := mustExport(t, f, exportOpts("example-os"))
	files := fileMap(res.Files)

	want := []string{
		"example-os/bundle.yaml",
		"example-os/templates/example-os/1-2-3-a/show-arp.ttp",
		"example-os/templates/example-os/1-2-3-a/show-interfaces-brief.ttp",
		"example-os/templates/example-os/2-0/show-arp.ttp",
		"example-os/templates/example-os/2-0/show-interfaces-brief.ttp",
		"example-os/versions/1-2-3-a.json",
		"example-os/versions/2-0.json",
		"example-os/yang/example-os-show-arp@2026-12-02.yang",
		"example-os/yang/example-os-show-interfaces-brief@2026-12-02.yang",
	}
	if got := bundlePaths(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("files:\n got %q\nwant %q", got, want)
	}

	// The module: the standalone schema under the module's name,
	// namespace and prefix, its container and typedef names kept.
	mod := files["example-os/yang/example-os-show-interfaces-brief@2026-12-02.yang"]
	for _, s := range []string{
		"module example-os-show-interfaces-brief {\n  yang-version 1.1;\n  namespace urn:example:os:example-os:show-interfaces-brief;\n  prefix example-os-show-interfaces-brief;\n\n  revision 2026-12-02;\n",
		"\n  typedef ipv4-address {\n",
		"type ipv4-address;",
		"\n  container show-interfaces-brief {\n    config false;\n    list interfaces {\n",
	} {
		if !strings.Contains(mod, s) {
			t.Errorf("module should hold %q:\n%s", s, mod)
		}
	}
	for _, s := range []string{"submodule", "belongs-to", "include", "1-2-3-a", "example-os-2-0", ":2-0", "revision 2026-11-01", "revision 2026-11-20"} {
		if strings.Contains(mod, s) {
			t.Errorf("module should not hold %q:\n%s", s, mod)
		}
	}
	if n := strings.Count(mod, "container "); n != 1 {
		t.Errorf("module holds %d containers, want the one it had:\n%s", n, mod)
	}

	// The template: only yang= changes, and the data path stays the same.
	orig := string(viewFile(f, "example-os/1-2-3-a/show-interfaces-brief/template.ttp"))
	got := files["example-os/templates/example-os/1-2-3-a/show-interfaces-brief.ttp"]
	from := `yang="example-os-1-2-3-a-show-interfaces-brief:show-interfaces-brief/interfaces"`
	to := `yang="example-os-show-interfaces-brief:show-interfaces-brief/interfaces"`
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
	if res.Guard == nil || !res.Guard.Passed || res.Guard.Files != len(want) {
		t.Errorf("guard: %+v", res.Guard)
	}
	digest, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	if res.LibraryDigest != digest {
		t.Errorf("digest %s, want %s", res.LibraryDigest, digest)
	}
	plat := res.Platforms[0]
	wantVersions := []library.BundleVersion{
		{Dir: "1-2-3-a", SoftwareVersion: "1.2(3)A", List: "versions/1-2-3-a.json", Modules: []library.BundleVersionModule{{Name: "example-os-show-arp", Revision: "2026-12-02"}, {Name: "example-os-show-interfaces-brief", Revision: "2026-12-02"}}},
		{Dir: "2-0", SoftwareVersion: "2.0", List: "versions/2-0.json", Modules: []library.BundleVersionModule{{Name: "example-os-show-arp", Revision: "2026-12-02"}, {Name: "example-os-show-interfaces-brief", Revision: "2026-12-02"}}},
	}
	if !reflect.DeepEqual(plat.Versions, wantVersions) {
		t.Errorf("versions:\n got %+v\nwant %+v", plat.Versions, wantVersions)
	}

	// bundle.yaml.
	arp, ifs := plat.Modules[0].Revisions[0].Digest, plat.Modules[1].Revisions[0].Digest
	wantYAML := `format_version: 1
gottp_version: v0.5.0
history:
  - date: "2026-12-02"
    digest: ` + arp + `
    label: 1.0.0
    module: example-os-show-arp
  - date: "2026-12-02"
    digest: ` + ifs + `
    label: 1.0.0
    module: example-os-show-interfaces-brief
included:
  - module: example-os-show-arp
    parser: example-os/1-2-3-a/show-arp
    revision: "2026-12-02"
    template: templates/example-os/1-2-3-a/show-arp.ttp
  - module: example-os-show-interfaces-brief
    parser: example-os/1-2-3-a/show-interfaces-brief
    revision: "2026-12-02"
    template: templates/example-os/1-2-3-a/show-interfaces-brief.ttp
  - module: example-os-show-arp
    parser: example-os/2-0/show-arp
    revision: "2026-12-02"
    template: templates/example-os/2-0/show-arp.ttp
  - module: example-os-show-interfaces-brief
    parser: example-os/2-0/show-interfaces-brief
    revision: "2026-12-02"
    template: templates/example-os/2-0/show-interfaces-brief.ttp
library_digest: ` + digest + `
library_id: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69
modules:
  - name: example-os-show-arp
    namespace: urn:example:os:example-os:show-arp
    revisions:
      - date: "2026-12-02"
        digest: ` + arp + `
        file: yang/example-os-show-arp@2026-12-02.yang
        label: 1.0.0
        software_versions:
          - 1-2-3-a
          - 2-0
  - name: example-os-show-interfaces-brief
    namespace: urn:example:os:example-os:show-interfaces-brief
    revisions:
      - date: "2026-12-02"
        digest: ` + ifs + `
        file: yang/example-os-show-interfaces-brief@2026-12-02.yang
        label: 1.0.0
        software_versions:
          - 1-2-3-a
          - 2-0
namespace_base: urn:example:os
platform: Example OS
skipped:
  - parser: example-os/2-0/show-clock
    reason: the parser has no schema.yang
  - parser: example-os/unknown/show-arp
    reason: the parser's software version is unknown
versions:
  - dir: 1-2-3-a
    list: versions/1-2-3-a.json
    software_version: 1.2(3)A
  - dir: 2-0
    list: versions/2-0.json
    software_version: "2.0"
`
	if got := files["example-os/bundle.yaml"]; got != wantYAML {
		t.Errorf("bundle.yaml:\n%s\nwant:\n%s", got, wantYAML)
	}
	for _, v := range plat.Versions {
		checkVersionList(t, files, "example-os", v)
	}
}

// Two software versions whose schemas for a command are the same after
// normalisation (here they differ in their standalone module name,
// namespace, prefix and revision) export as one module with one revision,
// and each version list points at it.
func TestExportBundleIdenticalSchemasShareARevision(t *testing.T) {
	f := bundleLibrary(t)
	a := string(viewFile(f, "example-os/1-2-3-a/show-interfaces-brief/schema.yang"))
	b := string(viewFile(f, "example-os/2-0/show-interfaces-brief/schema.yang"))
	if a == b {
		t.Fatal("the fixture's two schemas should differ in their bytes")
	}
	// Layout doesn't count: comments and quoting are normalised away.
	replaceInView(f, "example-os/2-0/show-interfaces-brief/schema.yang", "  container show-interfaces-brief {", "  // the same schema\n  container \"show-interfaces-brief\" {")
	res := mustExport(t, f, exportOpts("example-os"))
	for _, m := range res.Platforms[0].Modules {
		if len(m.Revisions) != 1 || !reflect.DeepEqual(m.Revisions[0].SoftwareVersions, []string{"1-2-3-a", "2-0"}) {
			t.Errorf("module %s: revisions %+v, want one both versions share", m.Name, m.Revisions)
		}
	}
	// A new revision is dated with the export date, whatever the
	// schemas' own revision dates (2026-11-01 and 2026-11-20).
	if r := res.Platforms[0].Modules[1].Revisions[0].Date; r != "2026-12-02" {
		t.Errorf("shared revision %s, want the export date 2026-12-02", r)
	}
	for _, v := range res.Platforms[0].Versions {
		if !reflect.DeepEqual(v.Modules, []library.BundleVersionModule{{Name: "example-os-show-arp", Revision: "2026-12-02"}, {Name: "example-os-show-interfaces-brief", Revision: "2026-12-02"}}) {
			t.Errorf("version %s: %+v", v.Dir, v.Modules)
		}
	}
}

// Different schemas of a command are two revisions of the same module, with
// the same name and namespace and unique dates; each version list names
// its own.
func TestExportBundleDifferentSchemasAreTwoRevisions(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-15")
	res := mustExport(t, f, exportOpts("example-os"))
	files := fileMap(res.Files)
	plat := res.Platforms[0]
	arp := plat.Modules[0]
	if arp.Name != "example-os-show-arp" || arp.Namespace != "urn:example:os:example-os:show-arp" || len(arp.Revisions) != 2 {
		t.Fatalf("module: %+v", arp)
	}
	// Both are new, so both start at the export date: the later software
	// version folder's revision moves a day on.
	r0, r1 := arp.Revisions[0], arp.Revisions[1]
	if r0.Date != "2026-12-02" || !reflect.DeepEqual(r0.SoftwareVersions, []string{"1-2-3-a"}) ||
		r1.Date != "2026-12-03" || !reflect.DeepEqual(r1.SoftwareVersions, []string{"2-0"}) || r0.Digest == r1.Digest {
		t.Errorf("revisions: %+v", arp.Revisions)
	}
	old, new := files["example-os/yang/example-os-show-arp@2026-12-02.yang"], files["example-os/yang/example-os-show-arp@2026-12-03.yang"]
	for _, text := range []string{old, new} {
		if !strings.HasPrefix(text, "module example-os-show-arp {\n  yang-version 1.1;\n  namespace urn:example:os:example-os:show-arp;\n  prefix example-os-show-arp;\n") {
			t.Errorf("module:\n%s", text)
		}
	}
	if strings.Contains(old, "leaf age") || !strings.Contains(new, "leaf age") {
		t.Errorf("revisions hold the wrong schema:\n%s\n%s", old, new)
	}
	want := map[string]string{"1-2-3-a": "2026-12-02", "2-0": "2026-12-03"}
	for _, v := range plat.Versions {
		if v.Modules[0].Name != "example-os-show-arp" || v.Modules[0].Revision != want[v.Dir] {
			t.Errorf("version %s: %+v", v.Dir, v.Modules)
		}
		checkVersionList(t, files, "example-os", v)
	}
	for _, inc := range plat.Included {
		if inc.Module == "example-os-show-arp" && inc.Revision != want[strings.Split(inc.Parser, "/")[1]] {
			t.Errorf("included %+v", inc)
		}
	}
}

// The proof runs per software version, in a schema context of exactly the
// revisions its version list names: breaking one revision fails only the
// version that uses it.
func TestExportBundleProofPerSoftwareVersion(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	restore := library.BreakRewriteForTest(nil, func(text []byte) []byte {
		if !bytes.Contains(text, []byte("leaf age")) {
			return text
		}
		return bytes.Replace(text, []byte("leaf interface {\n        type string;"), []byte("leaf interface {\n        type int64;"), 1)
	})
	defer restore()
	res, err := exportBundle(f, exportOpts("example-os"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Files != nil {
		t.Fatal("a broken revision passed")
	}
	var failed []string
	for _, cr := range res.Proof {
		if !cr.Passed {
			failed = append(failed, cr.Parser.Path)
		}
	}
	if !reflect.DeepEqual(failed, []string{"example-os/2-0/show-arp"}) {
		t.Errorf("failed proofs %v, want only the version using the broken revision", failed)
	}
}

// versionListDoc is a version list, decoded strictly: RFC 9195 instance
// data holding an RFC 8525 yang-library.
type versionListDoc struct {
	Set *struct {
		Name          string `json:"name"`
		ContentSchema struct {
			Module []string `json:"module"`
		} `json:"content-schema"`
		Description []string `json:"description"`
		ContentData struct {
			Library *struct {
				ModuleSet []struct {
					Name   string `json:"name"`
					Module []struct {
						Name      string `json:"name"`
						Revision  string `json:"revision"`
						Namespace string `json:"namespace"`
					} `json:"module"`
				} `json:"module-set"`
				Schema []struct {
					Name      string   `json:"name"`
					ModuleSet []string `json:"module-set"`
				} `json:"schema"`
				Datastore []struct {
					Name   string `json:"name"`
					Schema string `json:"schema"`
				} `json:"datastore"`
				ContentID string `json:"content-id"`
			} `json:"ietf-yang-library:yang-library"`
		} `json:"content-data"`
	} `json:"ietf-yang-instance-data:instance-data-set"`
}

var (
	revisionRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	// RFC 9195's simplified-inline content-schema: module@revision.
	moduleAtRevRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*@[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// checkVersionList checks a version list structurally against RFC 9195
// (ietf-yang-instance-data) and RFC 8525 (ietf-yang-library): the keys
// and only they, list keys unique, leafrefs resolving, mandatory leaves
// present; and that it names exactly one revision of each module, each with
// its file in the bundle.
func checkVersionList(t *testing.T, files map[string]string, platform string, v library.BundleVersion) {
	t.Helper()
	data := files[platform+"/"+v.List]
	dec := json.NewDecoder(strings.NewReader(data))
	dec.DisallowUnknownFields()
	var doc versionListDoc
	if err := dec.Decode(&doc); err != nil || doc.Set == nil || doc.Set.ContentData.Library == nil {
		t.Fatalf("%s: not RFC 9195 instance data of an RFC 8525 yang-library: %v\n%s", v.List, err, data)
	}
	set := doc.Set
	if set.Name == "" || !reflect.DeepEqual(set.ContentSchema.Module, []string{"ietf-datastores@2018-02-14", "ietf-yang-library@2019-01-04"}) {
		t.Errorf("%s: instance-data-set name %q, content-schema %v", v.List, set.Name, set.ContentSchema.Module)
	}
	for _, m := range set.ContentSchema.Module {
		if !moduleAtRevRe.MatchString(m) {
			t.Errorf("%s: content-schema module %q is not name@revision", v.List, m)
		}
	}
	yl := set.ContentData.Library
	if !strings.HasPrefix(yl.ContentID, "sha256:") {
		t.Errorf("%s: content-id %q", v.List, yl.ContentID)
	}
	sets := map[string]bool{}
	for _, ms := range yl.ModuleSet {
		if ms.Name == "" || sets[ms.Name] {
			t.Errorf("%s: module-set name %q missing or not unique", v.List, ms.Name)
		}
		sets[ms.Name] = true
		names := map[string]bool{}
		var got []library.BundleVersionModule
		for _, m := range ms.Module {
			if names[m.Name] {
				t.Errorf("%s: module %s named twice in module-set %s (RFC 8525: one revision per module)", v.List, m.Name, ms.Name)
			}
			names[m.Name] = true
			if m.Name == "" || m.Namespace == "" || !revisionRe.MatchString(m.Revision) {
				t.Errorf("%s: module %+v", v.List, m)
			}
			if _, ok := files[platform+"/yang/"+m.Name+"@"+m.Revision+".yang"]; !ok {
				t.Errorf("%s: names %s@%s, which the bundle has no file of", v.List, m.Name, m.Revision)
			}
			got = append(got, library.BundleVersionModule{Name: m.Name, Revision: m.Revision})
		}
		if !reflect.DeepEqual(got, v.Modules) {
			t.Errorf("%s: modules %+v, want %+v", v.List, got, v.Modules)
		}
	}
	if len(yl.ModuleSet) != 1 {
		t.Errorf("%s: %d module-sets, want 1", v.List, len(yl.ModuleSet))
	}
	schemas := map[string]bool{}
	for _, s := range yl.Schema {
		if s.Name == "" || schemas[s.Name] {
			t.Errorf("%s: schema name %q missing or not unique", v.List, s.Name)
		}
		schemas[s.Name] = true
		for _, ref := range s.ModuleSet {
			if !sets[ref] {
				t.Errorf("%s: schema %s names module-set %q, which isn't there", v.List, s.Name, ref)
			}
		}
	}
	if len(yl.Datastore) == 0 {
		t.Errorf("%s: no datastore (RFC 8525: min-elements 1)", v.List)
	}
	for _, d := range yl.Datastore {
		if !strings.HasPrefix(d.Name, "ietf-datastores:") || !schemas[d.Schema] {
			t.Errorf("%s: datastore %+v", v.List, d)
		}
	}
}

// No module name or namespace in a bundle holds a software version, in
// the result, bundle.yaml or any YANG file.
func TestExportBundleNamesHoldNoSoftwareVersion(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	res := mustExport(t, f, exportOpts("example-os", "other-os"))
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, p := range lib.Parsers {
		versions = append(versions, p.Manifest.SoftwareVersion, parser.CleanName(p.Manifest.SoftwareVersion))
	}
	check := func(what, name string) {
		for _, v := range versions {
			if strings.Contains(name, v) {
				t.Errorf("%s %q holds software version %q", what, name, v)
			}
		}
	}
	n := 0
	for _, plat := range res.Platforms {
		for _, m := range plat.Modules {
			check("module", m.Name)
			check("namespace", m.Namespace)
			n++
		}
		for _, inc := range plat.Included {
			check("included module", inc.Module)
		}
	}
	nameRe := regexp.MustCompile(`(?m)^\s*(module|namespace|prefix|belongs-to|submodule) +([^ ;{]+)`)
	for _, file := range res.Files {
		if !strings.HasSuffix(file.Path, ".yang") {
			continue
		}
		for _, m := range nameRe.FindAllStringSubmatch(string(file.Data), -1) {
			check(m[1]+" in "+file.Path, m[2])
		}
		n++
	}
	if n < 6 {
		t.Errorf("scanned %d names, want every module's", n)
	}
	// The top-level texts of the inferred schemas name no software version
	// either: no warning.
	metaRe := regexp.MustCompile(`(?m)^  (description|organization|contact|reference) +(.+);$`)
	for _, file := range res.Files {
		if strings.HasSuffix(file.Path, ".yang") {
			for _, m := range metaRe.FindAllStringSubmatch(string(file.Data), -1) {
				check(m[1]+" in "+file.Path, m[2])
			}
		}
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings: %+v", res.Warnings)
	}
}

// The bundle validates: the module set loads, and a rewritten template
// parses its sample against it, as gottp's own CheckBundle shows for every
// included parser; here a second platform and the namespace override are
// checked too.
func TestExportBundleSeveralPlatformsAndNamespaceOverride(t *testing.T) {
	f := bundleLibrary(t)
	opts := exportOpts("other-os", "example-os", "other-os")
	opts.NamespaceBase = "urn:example:override"
	res := mustExport(t, f, opts)
	if len(res.Platforms) != 2 || res.Platforms[0].Dir != "example-os" || res.Platforms[1].Dir != "other-os" {
		t.Fatalf("platforms: %+v", res.Platforms)
	}
	files := fileMap(res.Files)
	if !strings.Contains(files["other-os/yang/other-os-show-arp@2026-12-02.yang"], "namespace urn:example:override:other-os:show-arp;") {
		t.Errorf("namespace override missing: %v", bundlePaths(res))
	}
	if _, ok := files["other-os/templates/other-os/9-0/show-arp.ttp"]; !ok {
		t.Errorf("other-os template missing: %v", bundlePaths(res))
	}
}

func TestExportBundleIsByteIdentical(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-15")
	a := mustExport(t, f, exportOpts("example-os", "other-os"))
	opts := exportOpts("other-os", "example-os")
	b := mustExport(t, f, opts)
	if !reflect.DeepEqual(a.Files, b.Files) {
		t.Fatal("two exports of the same library differ")
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if !bytes.Equal(ja, jb) {
		t.Fatalf("two results differ:\n%s\n%s", ja, jb)
	}
	// Exporting into a folder holding exactly that bundle changes nothing,
	// on any later day.
	opts.Previous = previousOf(a)
	opts.Now = exportNow.Add(72 * time.Hour)
	c := mustExport(t, f, opts)
	if !reflect.DeepEqual(a.Files, c.Files) {
		t.Fatal("re-exporting over the same bundle changed it")
	}
}

// previousOf is the files of res as a previous bundle folder.
func previousOf(res *library.BundleResult) fstest.MapFS {
	prev := fstest.MapFS{}
	for _, file := range res.Files {
		prev[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	return prev
}

// arpDates is the show-arp module's revision dates by software version
// folder.
func arpDates(res *library.BundleResult) map[string]string {
	out := map[string]string{}
	for _, m := range res.Platforms[0].Modules {
		if m.Name != "example-os-show-arp" {
			continue
		}
		for _, r := range m.Revisions {
			for _, v := range r.SoftwareVersions {
				out[v] = r.Date
			}
		}
	}
	return out
}

// exportOver exports f over the bundle prev with the clock at now.
func exportOver(t *testing.T, f fstest.MapFS, prev *library.BundleResult, now time.Time) *library.BundleResult {
	t.Helper()
	opts := exportOpts("example-os")
	opts.Previous = previousOf(prev)
	opts.Now = now
	return mustExport(t, f, opts)
}

// noFileChanged fails when a module file of before is in after with other
// bytes: a published module@date never changes.
func noFileChanged(t *testing.T, before, after *library.BundleResult) {
	t.Helper()
	old := fileMap(before.Files)
	for p, data := range fileMap(after.Files) {
		if strings.Contains(p, "/yang/") && old[p] != "" && old[p] != data {
			t.Errorf("%s was published before and now has other content", p)
		}
	}
}

// The previous-bundle rules, per command module (ADR 0004, every export
// publishes; the owner's date rules in #638): a revision keeps its date only
// while the previous bundle has its content as a current revision; any
// other revision is dated from the export date (never from the schema's own
// revision), after the module's latest date in the history and never on a
// date used before; and removed modules and revisions are listed.
func TestExportBundleRevisionRules(t *testing.T) {
	base := bundleLibrary(t)
	first := mustExport(t, base, exportOpts("example-os"))
	prev := previousOf(first)
	withPrev := func() library.BundleOptions {
		opts := exportOpts("example-os")
		opts.Previous = prev
		return opts
	}

	t.Run("removed command", func(t *testing.T) {
		f := copyFS(base)
		removeParser(f, "example-os/1-2-3-a/show-arp")
		removeParser(f, "example-os/2-0/show-arp")
		res := mustExport(t, f, withPrev())
		plat := res.Platforms[0]
		if !reflect.DeepEqual(plat.Removed, []string{"example-os-show-arp"}) || len(plat.Modules) != 1 || plat.Modules[0].Revisions[0].Date != "2026-12-02" {
			t.Errorf("platform: %+v", plat)
		}
		for _, p := range bundlePaths(res) {
			if strings.Contains(p, "show-arp") {
				t.Errorf("removed command still has %s", p)
			}
		}
		// The history keeps the removed module.
		if bm := fileMap(res.Files)["example-os/bundle.yaml"]; !strings.Contains(bm, "    module: example-os-show-arp\n") {
			t.Errorf("history lost the removed module:\n%s", bm)
		}
	})

	t.Run("new revision", func(t *testing.T) {
		f := copyFS(base)
		divergeArp(t, f, "2026-10-01")
		res := mustExport(t, f, withPrev())
		if got := arpDates(res); got["1-2-3-a"] != "2026-12-02" || got["2-0"] != "2026-12-03" {
			t.Errorf("dates: %v, want the kept 2026-12-02 and the day after it", got)
		}
		// Re-exporting over it, on any later day, changes nothing.
		opts := withPrev()
		opts.Previous = previousOf(res)
		opts.Now = exportNow.Add(48 * time.Hour)
		if again := mustExport(t, f, opts); !reflect.DeepEqual(again.Files, res.Files) {
			t.Error("re-exporting over the bundle changed it")
		}
	})

	t.Run("the schema's own revision date plays no part", func(t *testing.T) {
		for _, rev := range []string{"2020-01-01", "2027-06-01"} {
			f := copyFS(base)
			divergeArp(t, f, rev)
			opts := withPrev()
			opts.Now = exportNow.Add(240 * time.Hour)
			if got := arpDates(mustExport(t, f, opts)); got["2-0"] != "2026-12-12" {
				t.Errorf("schema revision %s: dates %v, want the export date 2026-12-12", rev, got)
			}
		}
	})

	t.Run("a changed schema is published under a new date", func(t *testing.T) {
		f := copyFS(base)
		for _, v := range []string{"1-2-3-a", "2-0"} {
			replaceInView(f, "example-os/"+v+"/show-arp/schema.yang", "  container show-arp {\n    config false;\n", "  container show-arp {\n    config false;\n    description \"ARP entries\";\n")
		}
		res := mustExport(t, f, withPrev())
		arp := res.Platforms[0].Modules[0]
		if len(arp.Revisions) != 1 || arp.Revisions[0].Date != "2026-12-03" || !reflect.DeepEqual(arp.Removed, []string{"2026-12-02"}) {
			t.Errorf("module: %+v", arp)
		}
		noFileChanged(t, first, res)
	})

	t.Run("removed revision", func(t *testing.T) {
		f := copyFS(base)
		divergeArp(t, f, "2026-11-25")
		two := mustExport(t, f, withPrev())
		removeParser(f, "example-os/2-0/show-arp")
		arp := exportOver(t, f, two, exportNow).Platforms[0].Modules[0]
		if len(arp.Revisions) != 1 || !reflect.DeepEqual(arp.Removed, []string{"2026-12-03"}) {
			t.Errorf("module: %+v", arp)
		}
	})

	t.Run("namespace change", func(t *testing.T) {
		opts := withPrev()
		opts.NamespaceBase = "urn:example:other"
		opts.Now = exportNow.Add(24 * time.Hour)
		for _, m := range mustExport(t, base, opts).Platforms[0].Modules {
			if len(m.Revisions) != 1 || m.Revisions[0].Date != "2026-12-03" || !reflect.DeepEqual(m.Removed, []string{"2026-12-02"}) {
				t.Errorf("module after a namespace change: %+v", m)
			}
		}
	})

	t.Run("no previous bundle", func(t *testing.T) {
		// A new folder starts a new history from the export date.
		f := copyFS(base)
		divergeArp(t, f, "2026-10-01")
		if got := arpDates(mustExport(t, f, exportOpts("example-os"))); got["1-2-3-a"] != "2026-12-02" || got["2-0"] != "2026-12-03" {
			t.Errorf("dates: %v", got)
		}
	})
}

// The review's repros (#638): dates never go back, a published file name
// never takes new content, another software version never takes over a
// removed one's file name, a re-added module never reuses a date, and
// content brought back gets a new, later date.
func TestExportBundlePublishedRevisionsNeverChange(t *testing.T) {
	t.Run("dates never go backwards", func(t *testing.T) {
		f := bundleLibrary(t)
		divergeArp(t, f, "2026-11-25")
		one := mustExport(t, f, exportOpts("example-os"))
		arpVariant(t, f, "2.0", "flags", "2026-11-15")
		two := exportOver(t, f, one, exportNow)
		if got := arpDates(two); got["2-0"] != "2026-12-04" || got["1-2-3-a"] != "2026-12-02" {
			t.Errorf("dates: %v, want 2-0's after 2026-12-03", got)
		}
		noFileChanged(t, one, two)
	})

	t.Run("same file name, new content", func(t *testing.T) {
		f := bundleLibrary(t)
		divergeArp(t, f, "2026-11-15")
		one := mustExport(t, f, exportOpts("example-os"))
		if got := arpDates(one); got["2-0"] != "2026-12-03" {
			t.Fatalf("dates: %v", got)
		}
		arpVariant(t, f, "2.0", "flags", "2026-11-15")
		two := exportOver(t, f, one, exportNow)
		if got := arpDates(two); got["2-0"] <= "2026-12-03" {
			t.Errorf("dates: %v, want a new date for 2-0", got)
		}
		noFileChanged(t, one, two)
	})

	t.Run("a version replaced by another", func(t *testing.T) {
		f := bundleLibrary(t)
		divergeArp(t, f, "2026-11-15") // @2026-12-03
		one := mustExport(t, f, exportOpts("example-os"))
		removeVersion(f, "example-os", "2-0")
		arpVariant(t, f, "3.0", "flags", "2026-11-15")
		two := exportOver(t, f, one, exportNow)
		if got := arpDates(two); got["3-0"] <= "2026-12-03" {
			t.Errorf("dates: %v, want 3-0 not to take 2-0's old date", got)
		}
		noFileChanged(t, one, two)
	})

	t.Run("a re-added module, and content brought back", func(t *testing.T) {
		f := bundleLibrary(t)
		one := mustExport(t, f, exportOpts("example-os"))
		removed := copyFS(f)
		removeParser(removed, "example-os/1-2-3-a/show-arp")
		removeParser(removed, "example-os/2-0/show-arp")
		two := exportOver(t, removed, one, exportNow)
		if len(two.Platforms[0].Modules) != 1 {
			t.Fatalf("modules: %+v", two.Platforms[0].Modules)
		}
		// Re-added with other content: a new date.
		arpVariant(t, removed, "2.0", "flags", "2026-11-15")
		three := exportOver(t, removed, two, exportNow.Add(24*time.Hour))
		if got := arpDates(three); got["2-0"] != "2026-12-03" {
			t.Errorf("dates: %v, want a new date", got)
		}
		noFileChanged(t, one, three)
		// The content it first had, brought back: a new, later date, not
		// its old 2026-12-02 (dates only move forward).
		four := exportOver(t, f, three, exportNow.Add(48*time.Hour))
		if got := arpDates(four); got["1-2-3-a"] != "2026-12-04" || got["2-0"] != "2026-12-04" {
			t.Errorf("dates: %v, want 2026-12-04 for the old content", got)
		}
		noFileChanged(t, one, four)
		// And it keeps that date from then on.
		if five := exportOver(t, f, four, exportNow.Add(96*time.Hour)); !reflect.DeepEqual(five.Files, four.Files) {
			t.Error("re-exporting over the bundle changed it")
		}
	})

	t.Run("version-aware tie-break", func(t *testing.T) {
		f := bundleLibrary(t)
		arpVariant(t, f, "10.0", "flags", "2026-11-15")
		arpVariant(t, f, "9.0", "age", "2026-11-15")
		res := mustExport(t, f, exportOpts("example-os"))
		got := arpDates(res)
		if got["1-2-3-a"] != "2026-12-02" || got["9-0"] != "2026-12-03" || got["10-0"] != "2026-12-04" {
			t.Errorf("dates: %v, want 9-0 before 10-0", got)
		}
		// Dates that run ahead of the export date by the rule itself
		// read back on the same day.
		if again := exportOver(t, f, res, exportNow); !reflect.DeepEqual(again.Files, res.Files) {
			t.Error("re-exporting over the bundle changed it")
		}
	})
}

// prevWith is the fixture with 2-0's show-arp diverged, and its bundle as
// a previous bundle: show-arp@2026-12-02 (1-2-3-a) and @2026-12-03 (2-0).
func prevWith(t *testing.T) (fstest.MapFS, fstest.MapFS) {
	t.Helper()
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	return f, previousOf(mustExport(t, f, exportOpts("example-os")))
}

// exportErr exports f over prev and returns the error.
func exportErr(f, prev fstest.MapFS, now time.Time) error {
	opts := exportOpts("example-os")
	opts.Previous = prev
	opts.Now = now
	_, err := exportBundle(f, opts)
	return err
}

// The previous bundle is checked before anything is carried forward.
func TestExportBundlePreviousBundleChecked(t *testing.T) {
	edit := func(t *testing.T, prev fstest.MapFS, file string, edit func(string) string) {
		t.Helper()
		old := string(prev[file].Data)
		n := edit(old)
		if n == old {
			t.Fatalf("the edit changed nothing in %s", file)
		}
		prev[file] = &fstest.MapFile{Data: []byte(n)}
	}
	const bm = "example-os/bundle.yaml"
	digestOf := func(prev fstest.MapFS, date string) string {
		re := regexp.MustCompile(`date: "` + date + `"\n        digest: (sha256:[0-9a-f]+)`)
		return re.FindStringSubmatch(string(prev[bm].Data))[1]
	}
	zero := "sha256:" + strings.Repeat("0", 64)
	for name, tc := range map[string]struct {
		edit func(*testing.T, fstest.MapFS)
		want string
	}{
		"one module@date, two digests": {func(t *testing.T, prev fstest.MapFS) {
			edit(t, prev, bm, func(s string) string {
				return strings.Replace(s, "history:\n", "history:\n  - date: \"2026-12-02\"\n    digest: "+zero+"\n    module: example-os-show-arp\n", 1)
			})
		}, "a published revision never changes"},
		"one digest, two dates": {func(t *testing.T, prev fstest.MapFS) {
			a, b := digestOf(prev, "2026-12-02"), digestOf(prev, "2026-12-03")
			edit(t, prev, bm, func(s string) string { return strings.ReplaceAll(s, b, a) })
		}, "at two dates, 2026-12-02 and 2026-12-03; one schema is one revision"},
		"a bad digest": {func(t *testing.T, prev fstest.MapFS) {
			edit(t, prev, bm, func(s string) string {
				return strings.Replace(s, "history:\n  - date: \"2026-12-02\"\n    digest: sha256:", "history:\n  - date: \"2026-12-02\"\n    digest: sha256:zz", 1)
			})
		}, "is not sha256: and 64 lowercase hex digits"},
		"a short digest": {func(t *testing.T, prev fstest.MapFS) {
			d := digestOf(prev, "2026-12-03")
			edit(t, prev, bm, func(s string) string { return strings.Replace(s, d, d[:20], 1) })
		}, "is not sha256: and 64 lowercase hex digits"},
		"a bad name": {func(t *testing.T, prev fstest.MapFS) {
			edit(t, prev, bm, func(s string) string {
				return strings.Replace(s, "    module: example-os-show-arp\n", "    module: ../example-os-show-arp\n", 1)
			})
		}, `module name "../example-os-show-arp" is not a bundle module name`},
		"an edited module file": {func(t *testing.T, prev fstest.MapFS) {
			edit(t, prev, "example-os/yang/example-os-show-arp@2026-12-03.yang", func(s string) string {
				return strings.Replace(s, "leaf age {", "leaf ages {", 1)
			})
		}, "example-os/yang/example-os-show-arp@2026-12-03.yang doesn't match its digest"},
		"a missing module file": {func(t *testing.T, prev fstest.MapFS) {
			delete(prev, "example-os/yang/example-os-show-arp@2026-12-02.yang")
		}, "lists example-os/yang/example-os-show-arp@2026-12-02.yang"},
		"a history date far ahead": {func(t *testing.T, prev fstest.MapFS) {
			edit(t, prev, bm, func(s string) string {
				return strings.Replace(s, "history:\n", "history:\n  - date: \"2027-06-01\"\n    digest: "+zero+"\n    module: example-os-show-arp\n", 1)
			})
		}, "example-os-show-arp@2027-06-01 is later than this export (2026-12-02) allows (2026-12-05)"},
	} {
		t.Run(name, func(t *testing.T) {
			f, prev := prevWith(t)
			tc.edit(t, prev)
			if err := exportErr(f, prev, exportNow); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want a refusal holding %q, got %v", tc.want, err)
			}
		})
	}

	// The limit is the export date plus one day per date of the module in
	// the history: three dates of show-arp allow 2026-12-05.
	f, prev := prevWith(t)
	edit(t, prev, bm, func(s string) string {
		return strings.Replace(s, "history:\n", "history:\n  - date: \"2026-12-05\"\n    digest: "+zero+"\n    module: example-os-show-arp\n", 1)
	})
	if err := exportErr(f, prev, exportNow); err != nil {
		t.Errorf("a date within the limit: %v", err)
	}
}

// The advice to clear --out is given for a bundle.yaml in the first shape
// only, not for every bundle.yaml that doesn't read.
func TestExportBundleOldShapeHint(t *testing.T) {
	f, prev := prevWith(t)
	const hint = "Clear the output folder (--out), or export to a new one"
	old := "format_version: 1\nincluded:\n  - module: example-os-1-2-3-a\n    parser: example-os/1-2-3-a/show-arp\n    submodule: example-os-1-2-3-a-show-arp\n    template: templates/example-os/1-2-3-a/show-arp.ttp\n"
	prev["example-os/bundle.yaml"] = &fstest.MapFile{Data: []byte(old)}
	if err := exportErr(f, prev, exportNow); err == nil || !strings.Contains(err.Error(), hint) {
		t.Errorf("old shape: want the hint, got %v", err)
	}
	if _, err := library.PreviousBundleFiles(prev, "example-os"); err == nil || !strings.Contains(err.Error(), hint) {
		t.Errorf("PreviousBundleFiles: %v", err)
	}
	prev["example-os/bundle.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nextra: 1\n")}
	if err := exportErr(f, prev, exportNow); err == nil || strings.Contains(err.Error(), hint) || !strings.Contains(err.Error(), "extra") {
		t.Errorf("another bad bundle.yaml: want an error without the hint, got %v", err)
	}
}

// No revision date is given after 9999-12-31.
func TestExportBundleLastDate(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	opts := exportOpts("example-os")
	opts.Now = time.Date(9999, 12, 31, 12, 0, 0, 0, time.UTC)
	res, err := exportBundle(f, opts)
	if err != nil || res.Passed || !strings.Contains(fmt.Sprint(res.Problems), "no revision date is left after 9999-12-31") {
		t.Errorf("want a problem, got %v %+v", err, res)
	}
	// One revision per module still fits on the last day.
	if res := mustExport(t, bundleLibrary(t), opts); arpDates(res)["2-0"] != "9999-12-31" {
		t.Errorf("dates: %v", arpDates(res))
	}
}

// A module that imports a module is refused: no import-only module goes
// in a version list.
func TestExportBundleRefusesImports(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceInView(f, schema, "\n  revision ", "\n  import ietf-inet-types {\n    prefix inet;\n  }\n\n  revision ")
	probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, schema+": line ") || !strings.Contains(probs, "import ietf-inet-types: a schema bundle module imports no module") {
		t.Errorf("problems:\n%s", probs)
	}
}

// Warnings: a module name over 64 characters, and a top-level text naming
// a software version that uses the module. Neither stops the export.
func TestExportBundleWarnings(t *testing.T) {
	f := bundleLibrary(t)
	stem := "show-" + strings.Repeat("x", 60)
	addRaw(f, "example-os/2-0/"+stem, "Example OS", "2.0", "show "+strings.Repeat("x", 60), stem, tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, "example-os/2-0/"+stem, "2026-11-01")
	replaceInView(f, "example-os/2-0/show-arp/schema.yang", "\n  revision ", "\n  description \"ARP table of release 2.0\";\n\n  revision ")
	res := mustExport(t, f, exportOpts("example-os"))
	var got []string
	for _, w := range res.Warnings {
		got = append(got, w.Path+": "+w.Message)
	}
	all := strings.Join(got, "\n")
	if len(got) != 2 || !strings.Contains(all, "example-os/2-0/"+stem+"/manifest.yaml: the bundle module name") || !strings.Contains(all, "RFC 8407") ||
		!strings.Contains(all, `example-os/2-0/show-arp/schema.yang: the description of module example-os-show-arp names software version "2.0"`) {
		t.Errorf("warnings:\n%s", all)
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
	if _, err := exportBundle(f, opts); err == nil || !strings.Contains(err.Error(), "not this library") {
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
	// unknown has no version list, and its schema is in no revision.
	for _, p := range bundlePaths(res) {
		if strings.Contains(p, "unknown") {
			t.Errorf("unknown exported: %s", p)
		}
	}
	for _, m := range res.Platforms[0].Modules {
		for _, r := range m.Revisions {
			for _, v := range r.SoftwareVersions {
				if v == "unknown" {
					t.Errorf("unknown in %s: %+v", m.Name, r)
				}
			}
		}
	}
	// A platform with nothing to include still gets its bundle.yaml.
	removeVersion(f, "other-os", "9-0")
	res = mustExport(t, f, exportOpts("other-os"))
	files := fileMap(res.Files)
	if len(files) != 1 || !strings.Contains(files["other-os/bundle.yaml"], "modules: []") || !strings.Contains(files["other-os/bundle.yaml"], "versions: []") {
		t.Errorf("empty platform bundle: %v", files)
	}
}

// The proof has no bypass: a deliberately broken rewrite, of the template
// or of a module, returns no file and a failure report.
func TestExportBundleProofCatchesABrokenRewrite(t *testing.T) {
	f := bundleLibrary(t)
	for name, br := range map[string]struct {
		rebind func([]byte, string, string) ([]byte, error)
		mod    func([]byte) []byte
		rule   string
	}{
		"template": {rebind: func(tmpl []byte, from, to string) ([]byte, error) {
			out, err := parser.RebindTemplate(tmpl, from, to)
			return bytes.Replace(out, []byte("/interfaces\""), []byte("/interface\""), 1), err
		}, rule: parser.RuleYANGError},
		"module": {mod: func(text []byte) []byte {
			return bytes.Replace(text, []byte("leaf status {\n        type string;"), []byte("leaf status {\n        type int64;"), 1)
		}, rule: parser.RuleYANGError},
	} {
		t.Run(name, func(t *testing.T) {
			restore := library.BreakRewriteForTest(br.rebind, br.mod)
			defer restore()
			res, err := exportBundle(f, exportOpts("example-os"))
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
						if !strings.Contains(rep.Template, "yang=\"example-os-show-interfaces-brief:") || !strings.HasPrefix(rep.Schema, "module example-os-show-interfaces-brief {") {
							t.Errorf("report should carry the rewritten template and the module: %+v", rep)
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
	delete(f, "example-os/commands/show-arp/expected/2-0/edge-1.json")
	res, err := exportBundle(f, exportOpts("example-os"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || res.Files != nil {
		t.Fatal("an unapproved sample passed the proof")
	}
}

// CheckBundle, the proof, on its own: a correct schema context passes, a
// template that binds the standalone module fails.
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
	for _, m := range res.Platforms[0].Versions[1].Modules {
		mods[m.Name] = files["example-os/yang/"+m.Name+"@"+m.Revision+".yang"]
	}
	b := parser.BundleSchema{Template: []byte(files["example-os/templates/example-os/2-0/show-arp.ttp"]), Module: "example-os-show-arp", Files: mods}
	cr, err := p.CheckBundle(b)
	if err != nil || !cr.Passed {
		t.Fatalf("CheckBundle: %v %+v", err, cr)
	}
	b.Template = p.Template
	cr, err = p.CheckBundle(b)
	if err != nil || cr.Passed || cr.Failures[0].Rule != parser.RuleSchemaBinding {
		t.Fatalf("the standalone binding should fail: %v %+v", err, cr)
	}
	if _, err := p.CheckBundle(parser.BundleSchema{Template: b.Template, Module: "nope", Files: mods}); err == nil {
		t.Error("a module the context hasn't should be an error")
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
	res, err := exportBundle(f, exportOpts(platform))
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
			schema + `: line 20:3: top-level leaf "extra": the bundle keeps the schema's one top-level container "show-arp"`},
		"other container": {"\n  container show-arp {", "\n  container extra {\n    config false;\n  }\n\n  container show-arp {",
			schema + `: line 20:3: top-level container "extra"`},
		"feature": {"\n  container show-arp {", "\n  feature lab;\n\n  container show-arp {",
			schema + `: line 20:3: top-level feature: the module transform can't carry it`},
		"no container": {"container show-arp {", "container arp {",
			`top-level container "arp"`},
		"yang 1.0":    {"yang-version 1.1;", "yang-version 1;", schema + ": line 2:3: yang-version 1: a schema bundle is YANG 1.1"},
		"no revision": {"\n  revision 2026-10-01;\n", "\n", schema + ": line 1:1: module example-os-2-0-show-arp has no revision statement"},
	} {
		t.Run(name, func(t *testing.T) {
			f := bundleLibrary(t)
			replaceInView(f, schema, tc.old, tc.new)
			probs := problemsOf(t, f, "example-os")
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("problems:\n%s\nwant one holding %q", strings.Join(probs, "\n"), tc.want)
			}
		})
	}
}

// Typedef, grouping and identity names are kept, since the module scopes
// them; references through the schema's own prefix follow the module's.
func TestExportBundleRewritesReferences(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceInView(f, schema, "\n  container show-arp {\n    config false;\n", `
  identity kind;

  identity dynamic {
    base example-os-2-0-show-arp:kind;
  }

  grouping extra {
    leaf note {
      type string;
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
    leaf kind {
      type identityref {
        base kind;
      }
      default example-os-2-0-show-arp:dynamic;
    }
    leaf text {
      type string;
      default "example-os-2-0-show-arp:x";
    }
`)
	res := mustExport(t, f, exportOpts("example-os"))
	arp := res.Platforms[0].Modules[0]
	if len(arp.Revisions) != 2 {
		t.Fatalf("revisions: %+v", arp.Revisions)
	}
	mod := fileMap(res.Files)["example-os/"+arp.Revisions[0].File]
	if !strings.Contains(mod, "identity kind;") {
		mod = fileMap(res.Files)["example-os/"+arp.Revisions[1].File]
	}
	for _, s := range []string{
		"identity kind;", "identity dynamic {\n    base example-os-show-arp:kind;",
		"grouping extra {", "uses example-os-show-arp:extra;",
		"path /example-os-show-arp:show-arp/example-os-show-arp:entries/example-os-show-arp:interface;",
		"base kind;", "default example-os-show-arp:dynamic;",
		"default example-os-2-0-show-arp:x;",
	} {
		if !strings.Contains(mod, s) {
			t.Errorf("module should hold %q:\n%s", s, mod)
		}
	}
	if strings.Count(mod, "example-os-2-0") != 1 {
		t.Errorf("module names the standalone prefix outside the string default:\n%s", mod)
	}
}

func TestExportBundleXPathLiterals(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	// The own prefix inside a string literal fails loudly.
	f := bundleLibrary(t)
	replaceInView(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceInView(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"../name != 'sib:x'\";\n")
	probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, schema+": line ") || !strings.Contains(probs, `the schema's own prefix "sib" inside a string literal`) {
		t.Errorf("problems:\n%s", probs)
	}

	// Outside a literal the own prefix is rewritten; a literal holding
	// another prefix is kept as it is.
	f = bundleLibrary(t)
	replaceInView(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceInView(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"sib:entries/sib:interface != 'other:sib:x' or \\\"a\\\" = \\\"b\\\"\";\n")
	if p := problemsOf(t, f, "example-os"); !strings.Contains(strings.Join(p, "\n"), `own prefix "sib" inside a string literal`) {
		t.Errorf("a literal holding sib: should fail: %q", p)
	}
	f = bundleLibrary(t)
	replaceInView(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceInView(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"count(sib:entries) >= 0 or 'x:sib' = \\\"x\\\"\";\n")
	res := mustExport(t, f, exportOpts("example-os"))
	found := false
	for _, file := range res.Files {
		found = found || strings.Contains(string(file.Data), `must "count(example-os-show-arp:entries) >= 0 or 'x:sib' = \"x\"";`)
	}
	if !found {
		t.Errorf("no module holds the rewritten must: %v", bundlePaths(res))
	}
}

func TestExportBundleBadExtensionPrefixReportedOnce(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceInView(f, schema, "\n  container show-arp {\n", "\n  nope:thing x;\n\n  container show-arp {\n")
	probs := problemsOf(t, f, "example-os")
	n := strings.Count(strings.Join(probs, "\n"), `statement nope:thing: its prefix "nope" names no imported module`)
	if n != 1 {
		t.Errorf("want the bad prefix reported once, got %d:\n%s", n, strings.Join(probs, "\n"))
	}
}

func TestExportBundleGuard(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceInView(f, schema, "\n  container show-arp {\n    config false;", "\n  container show-arp {\n    config false;\n    description \"seen on edge 10.20.30.40\";")
	res, err := exportBundle(f, exportOpts("example-os"))
	blocked, ok := guard.IsBlocked(err)
	if !ok {
		t.Fatalf("want a guard block, got %v %+v", err, res)
	}
	if res.Passed || res.Files != nil || res.Guard == nil || res.Guard.Passed {
		t.Fatalf("a blocked export returned files: %+v", res)
	}
	checkBundleJSON(t, res)
	if len(blocked.Findings) != 1 || blocked.Findings[0].File != "example-os/yang/example-os-show-arp@2026-12-03.yang" || blocked.Findings[0].Kind != "ipv4" {
		t.Fatalf("findings: %+v", blocked.Findings)
	}
	if strings.Contains(blocked.Findings[0].Preview, "10.20.30.40") {
		t.Error("the preview shows the value")
	}

	// An acceptance of the schema file it came from covers it.
	accept := []byte("format_version: 1\naccepted:\n  - value: 10.20.30.40\n    kind: ipv4\n    scope: schema.yang\n    reason: lab address\n    accepted_by: Example Person\n    accepted_at: 2026-12-01T10:00:00Z\n")
	placeView(f, parser.File{Path: "example-os/2-0/show-arp/guard.yaml", Data: accept})
	res, err = exportBundle(f, exportOpts("example-os"))
	if err != nil || !res.Passed || res.Guard.Accepted != 1 {
		var b *guard.Blocked
		errors.As(err, &b)
		t.Fatalf("accepted finding still blocks: %v %+v", err, b)
	}

	// A revision both versions share needs both parsers' acceptances.
	replaceInView(f, "example-os/1-2-3-a/show-arp/schema.yang", "\n  container show-arp {\n    config false;", "\n  container show-arp {\n    config false;\n    description \"seen on edge 10.20.30.40\";")
	res, err = exportBundle(f, exportOpts("example-os"))
	if blocked, ok := guard.IsBlocked(err); !ok || len(blocked.Findings) != 1 || blocked.Findings[0].File != "example-os/yang/example-os-show-arp@2026-12-02.yang" {
		t.Fatalf("one parser's acceptance covered a shared revision: %v %+v", err, res)
	}
	placeView(f, parser.File{Path: "example-os/1-2-3-a/show-arp/guard.yaml", Data: accept})
	if res, err := exportBundle(f, exportOpts("example-os")); err != nil || !res.Passed {
		t.Fatalf("both acceptances: %v", err)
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
		if _, err := exportBundle(f, opts); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	f["example-os/commands/show-arp/stray.txt"] = &fstest.MapFile{Data: []byte("x")}
	var le *parser.LoadError
	if _, err := exportBundle(f, exportOpts("example-os")); !errors.As(err, &le) {
		t.Errorf("a broken library: want a *parser.LoadError, got %v", err)
	}
}

func TestBundleFiles(t *testing.T) {
	for p, want := range map[string]bool{
		"bundle.yaml": true, "yang/example-os-show-arp@2026-11-15.yang": true, "versions/2-0.json": true,
		"templates/example-os/2-0/show-arp.ttp": true, "notes.txt": false, "yang/x/y.yang": false,
		"templates/a/b.ttp": false, "yang-library.json": false, "yang/example-os-show-arp.yang": false,
		"versions/a/b.json": false, "yang/m@2026-1-1.yang": false,
	} {
		if got := library.IsBundleFile(p); got != want {
			t.Errorf("IsBundleFile(%q) = %v", p, got)
		}
	}
}

func TestPreviousBundleFiles(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	prev := previousOf(mustExport(t, f, exportOpts("example-os")))
	got, err := library.PreviousBundleFiles(prev, "example-os")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bundle.yaml",
		"templates/example-os/1-2-3-a/show-arp.ttp",
		"templates/example-os/1-2-3-a/show-interfaces-brief.ttp",
		"templates/example-os/2-0/show-arp.ttp",
		"templates/example-os/2-0/show-interfaces-brief.ttp",
		"versions/1-2-3-a.json",
		"versions/2-0.json",
		"yang/example-os-show-arp@2026-12-02.yang",
		"yang/example-os-show-arp@2026-12-03.yang",
		"yang/example-os-show-interfaces-brief@2026-12-02.yang",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files:\n got %q\nwant %q", got, want)
	}
	if got, err := library.PreviousBundleFiles(fstest.MapFS{}, "example-os"); err != nil || got != nil {
		t.Errorf("no previous bundle: %q %v", got, err)
	}
	prev["example-os/bundle.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nincluded:\n  - template: ../../x.ttp\n")}
	if _, err := library.PreviousBundleFiles(prev, "example-os"); err == nil {
		t.Error("a bundle.yaml listing a path outside the bundle should be refused")
	}
	prev["example-os/bundle.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nversions:\n  - list: ../x.json\n")}
	if _, err := library.PreviousBundleFiles(prev, "example-os"); err == nil {
		t.Error("a bundle.yaml listing a version list outside the bundle should be refused")
	}
}

func TestExportBundleIsAPersonStep(t *testing.T) {
	if !library.IsPersonStep("export bundle") {
		t.Error("export bundle must be a person step")
	}
}

// The software version warning matches the version on token boundaries
// only: 1-0 isn't found in 11-0 or 21-05.
func TestExportBundleVersionWarningOnTokens(t *testing.T) {
	for text, want := range map[string]bool{
		"seen on 11-0 and on 21-05": false,
		"seen on 1-0.2":             false,
		"seen on 1-0":               true,
		"seen on (1-0), not later":  true,
	} {
		f := bundleLibrary(t)
		arpVariant(t, f, "1-0", "flags", "2026-11-15")
		replaceInView(f, "example-os/1-0/show-arp/schema.yang", "\n  revision ", "\n  description \""+text+"\";\n\n  revision ")
		res := mustExport(t, f, exportOpts("example-os"))
		if got := len(res.Warnings) == 1 && strings.Contains(res.Warnings[0].Message, `names software version "1-0"`); got != want || len(res.Warnings) > 1 {
			t.Errorf("%q: warnings %+v, want a warning %v", text, res.Warnings, want)
		}
	}
}
