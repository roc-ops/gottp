package library_test

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
)

func TestExportBundleNestedNameCollision(t *testing.T) {
	// show-ip's nested typedef route-t and show-ip-route's top-level
	// typedef t are both renamed show-ip-route-t.
	f := bundleLibrary(t)
	addRaw(f, "example-os/2-0/show-ip", "Example OS", "2.0", "show ip", "show-ip", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/2-0/show-ip-route", "Example OS", "2.0", "show ip route", "show-ip-route", tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, "example-os/2-0/show-ip", "2026-11-01")
	inferAndApprove(t, f, "example-os/2-0/show-ip-route", "2026-11-01")
	replaceIn(f, "example-os/2-0/show-ip/schema.yang", "\n  container show-ip {\n", "\n  container show-ip {\n    typedef route-t {\n      type string;\n    }\n")
	replaceIn(f, "example-os/2-0/show-ip-route/schema.yang", "\n  container show-ip-route {\n", "\n  typedef t {\n    type string;\n  }\n\n  container show-ip-route {\n")
	probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, "example-os/2-0/show-ip/schema.yang: line ") ||
		!strings.Contains(probs, "collision after renaming: typedef show-ip-route-t is also defined by example-os/2-0/show-ip-route/schema.yang line ") {
		t.Errorf("problems:\n%s", probs)
	}

	// Nested names of the same kind in two schemas don't clash: their
	// scopes differ.
	f = bundleLibrary(t)
	addRaw(f, "example-os/2-0/show-ip", "Example OS", "2.0", "show ip", "show-ip", tmplInterfaces, sampleIfaces)
	addRaw(f, "example-os/2-0/show-ip-route", "Example OS", "2.0", "show ip route", "show-ip-route", tmplInterfaces, sampleIfaces)
	inferAndApprove(t, f, "example-os/2-0/show-ip", "2026-11-01")
	inferAndApprove(t, f, "example-os/2-0/show-ip-route", "2026-11-01")
	replaceIn(f, "example-os/2-0/show-ip/schema.yang", "\n  container show-ip {\n", "\n  container show-ip {\n    typedef route-t {\n      type string;\n    }\n")
	replaceIn(f, "example-os/2-0/show-ip-route/schema.yang", "\n  container show-ip-route {\n", "\n  container show-ip-route {\n    typedef t {\n      type string;\n    }\n")
	mustExport(t, f, exportOpts("example-os"))
}

func TestExportBundleXPathLiterals(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	// The own prefix inside a string literal fails loudly.
	f := bundleLibrary(t)
	replaceIn(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceIn(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"../name != 'sib:x'\";\n")
	probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
	if !strings.Contains(probs, schema+": line ") || !strings.Contains(probs, `the schema's own prefix "sib" inside a string literal`) {
		t.Errorf("problems:\n%s", probs)
	}

	// Outside a literal the own prefix is rewritten; a literal holding
	// another prefix is kept as it is.
	f = bundleLibrary(t)
	replaceIn(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceIn(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"sib:entries/sib:interface != 'other:sib:x' or \\\"a\\\" = \\\"b\\\"\";\n")
	if p := problemsOf(t, f, "example-os"); !strings.Contains(strings.Join(p, "\n"), `own prefix "sib" inside a string literal`) {
		t.Errorf("a literal holding sib: should fail: %q", p)
	}
	f = bundleLibrary(t)
	replaceIn(f, schema, "prefix example-os-2-0-show-arp;", "prefix sib;")
	replaceIn(f, schema, "\n  container show-arp {\n    config false;\n", "\n  container show-arp {\n    config false;\n    must \"count(sib:entries) >= 0 or 'x:sib' = \\\"x\\\"\";\n")
	sub := fileMap(mustExport(t, f, exportOpts("example-os")).Files)["example-os/yang/example-os-2-0-show-arp.yang"]
	if !strings.Contains(sub, `must "count(example-os-2-0:entries) >= 0 or 'x:sib' = \"x\"";`) {
		t.Errorf("submodule:\n%s", sub)
	}
}

func TestExportBundleBadExtensionPrefixReportedOnce(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	f := bundleLibrary(t)
	replaceIn(f, schema, "\n  container show-arp {\n", "\n  nope:thing x;\n\n  container show-arp {\n")
	probs := problemsOf(t, f, "example-os")
	n := strings.Count(strings.Join(probs, "\n"), `statement nope:thing: its prefix "nope" names no imported module`)
	if n != 1 {
		t.Errorf("want the bad prefix reported once, got %d:\n%s", n, strings.Join(probs, "\n"))
	}
}

func TestExportBundleOwnIdentityrefFails(t *testing.T) {
	const schema = "example-os/2-0/show-arp/schema.yang"
	for name, base := range map[string]string{"unprefixed": "kind", "own prefix": "example-os-2-0-show-arp:kind"} {
		t.Run(name, func(t *testing.T) {
			f := bundleLibrary(t)
			replaceIn(f, schema, "\n  container show-arp {\n    config false;\n",
				"\n  identity kind;\n\n  container show-arp {\n    config false;\n    leaf kind {\n      type identityref {\n        base "+base+";\n      }\n    }\n")
			probs := strings.Join(problemsOf(t, f, "example-os"), "\n")
			if !strings.Contains(probs, schema+": line ") || !strings.Contains(probs, "an identityref of the schema's own identity") {
				t.Errorf("problems:\n%s", probs)
			}
		})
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

func TestExportBundleRevisionBumpsOnAddAndNamespace(t *testing.T) {
	f := bundleLibrary(t)
	prev := previousOf(mustExport(t, f, exportOpts("example-os")))

	// Adding a command bumps its module's revision to the export date.
	added := fstest.MapFS{}
	for k, v := range f {
		added[k] = v
	}
	addRaw(added, "example-os/2-0/show-version", "Example OS", "2.0", "show version", "show-version", "<group name=\"version\">\n{{ text }}\n</group>\n", "hello\n")
	inferAndApprove(t, added, "example-os/2-0/show-version", "2026-10-01")
	opts := exportOpts("example-os")
	opts.Previous = prev
	mods := mustExport(t, added, opts).Platforms[0].Modules
	if mods[0].Revision != "2026-11-15" || mods[1].Name != "example-os-2-0" || mods[1].Revision != "2026-12-02" {
		t.Errorf("modules after an addition: %+v", mods)
	}

	// A namespace change bumps every module.
	opts.NamespaceBase = "urn:example:other"
	opts.Now = exportNow.Add(24 * time.Hour)
	mods = mustExport(t, f, opts).Platforms[0].Modules
	if got := []string{mods[0].Revision, mods[1].Revision}; !reflect.DeepEqual(got, []string{"2026-12-03", "2026-12-03"}) {
		t.Errorf("revisions after a namespace change: %v", got)
	}

	// No change: the latest submodule's revision.
	opts = exportOpts("example-os")
	opts.Previous = prev
	mods = mustExport(t, f, opts).Platforms[0].Modules
	if mods[0].Revision != "2026-11-15" || mods[1].Revision != "2026-11-20" {
		t.Errorf("unchanged: %+v", mods)
	}
}

func TestPreviousBundleFiles(t *testing.T) {
	f := bundleLibrary(t)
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
		"yang-library.json",
		"yang/example-os-1-2-3-a-show-arp.yang",
		"yang/example-os-1-2-3-a-show-interfaces-brief.yang",
		"yang/example-os-1-2-3-a.yang",
		"yang/example-os-2-0-show-arp.yang",
		"yang/example-os-2-0-show-interfaces-brief.yang",
		"yang/example-os-2-0.yang",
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
}
