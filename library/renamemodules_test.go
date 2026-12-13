package library_test

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// perVersionLibrary is the shared library with software version 1.1 on
// its own copy of 1.0's template and revision (template 3, revision 3),
// named the way the schema inferrer named a schema before #666: module
// example-os-1-1-show-arp, namespace ...:example-os:1-1:show-arp. 1.0 is
// on template 1 and revision 1 (example-os-1-0-show-arp), 2.0 on template
// 2 and revision 2 (example-os-2-0-show-arp).
func perVersionLibrary(t *testing.T) fstest.MapFS {
	t.Helper()
	f := sharedFS(t)
	copyPerVersion(f, 1, 3, "1-0", "1-1")
	f["example-os/versions/1-1.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  show-arp:\n    schema: 3\n    template: 3\nsoftware_version: \"1.1\"\n")}
	if _, err := library.Load(f); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return f
}

// copyPerVersion copies template and revision n of show-arp to number to,
// renamed from version folder fromV's module to toV's.
func copyPerVersion(f fstest.MapFS, n, to int, fromV, toV string) {
	num := func(i int) string { return string(rune('0' + i)) }
	oldMod, newMod := "example-os-"+fromV+"-show-arp", "example-os-"+toV+"-show-arp"
	tmpl := strings.ReplaceAll(string(f[sharedCmd+"/templates/"+num(n)+".ttp"].Data), oldMod, newMod)
	schema := strings.ReplaceAll(string(f[sharedCmd+"/schema/"+num(n)+".yang"].Data), oldMod, newMod)
	schema = strings.ReplaceAll(schema, ":"+fromV+":", ":"+toV+":")
	f[sharedCmd+"/templates/"+num(to)+".ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
	f[sharedCmd+"/schema/"+num(to)+".yang"] = &fstest.MapFile{Data: []byte(schema)}
	tc, err := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if err != nil {
		panic(err)
	}
	e := tc.Templates[n]
	e.Schema = to
	tc.Templates[to] = e
	f[sharedCmd+"/templates.yaml"] = &fstest.MapFile{Data: encodeYAML(tc)}
}

func rename(t *testing.T, f fstest.MapFS) *library.RenameResult {
	t.Helper()
	res, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"})
	if err != nil {
		t.Fatalf("RenameModules: %v", err)
	}
	return res
}

// applyRename writes a rename's files into a copy of f and removes its
// removed files.
func applyRename(f fstest.MapFS, res *library.RenameResult) fstest.MapFS {
	g := cloneFS(f)
	for _, x := range res.Files {
		g[x.Path] = &fstest.MapFile{Data: x.Data}
	}
	for _, p := range res.Removed {
		delete(g, p)
	}
	return g
}

func testResults(t *testing.T, f fstest.MapFS) map[string]bool {
	t.Helper()
	res, err := library.Test(f, &library.TestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return statuses(res)
}

// moduleOf is the module schema revision n of show-arp holds.
func moduleOf(t *testing.T, f fstest.MapFS, n string) string {
	t.Helper()
	m, err := parser.SchemaModule(f[sharedCmd+"/schema/"+n+".yang"].Data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Two software versions on per-version copies of one template and one
// revision rename to one shared template and one shared revision, with the
// same test results; a third with another schema is renamed and kept.
func TestRenameMergesPerVersionCopies(t *testing.T) {
	f := perVersionLibrary(t)
	before := testResults(t, f)
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if len(res.Commands) != 1 {
		t.Fatalf("commands: %+v", res.Commands)
	}
	c := res.Commands[0]
	wantMerges := []library.RenameMerge{{Kind: "revision", From: 3, Into: 1}, {Kind: "template", From: 3, Into: 1}}
	if c.Module != "example-os-show-arp" || !reflect.DeepEqual(c.Merges, wantMerges) {
		t.Errorf("module %s, merges %+v", c.Module, c.Merges)
	}
	if !reflect.DeepEqual(c.Versions, map[string]library.VersionCommand{"1-1": {Template: 1, Schema: 1}}) {
		t.Errorf("repointed: %+v", c.Versions)
	}
	if want := []string{sharedCmd + "/schema/3.yang", sharedCmd + "/templates/3.ttp"}; !reflect.DeepEqual(res.Removed, want) {
		t.Errorf("removed %q, want %q", res.Removed, want)
	}
	g := applyRename(f, res)
	if after := testResults(t, g); !reflect.DeepEqual(after, before) {
		t.Errorf("results %v, were %v", after, before)
	}
	for _, n := range []string{"1", "2"} {
		if m := moduleOf(t, g, n); m != "example-os-show-arp" {
			t.Errorf("revision %s is module %s", n, m)
		}
		if s := string(g[sharedCmd+"/schema/"+n+".yang"].Data); !strings.Contains(s, `namespace "urn:gottp:parser:example-os:show-arp";`) || !strings.Contains(s, "prefix example-os-show-arp;") {
			t.Errorf("revision %s:\n%s", n, s)
		}
	}
	for _, p := range []string{"1", "2"} {
		if s := string(g[sharedCmd+"/templates/"+p+".ttp"].Data); !strings.Contains(s, `yang="example-os-show-arp:show-arp/entries"`) {
			t.Errorf("template %s:\n%s", p, s)
		}
	}
	if s := string(g["example-os/versions/1-1.yaml"].Data); !strings.Contains(s, "schema: 1") || !strings.Contains(s, "template: 1") {
		t.Errorf("1-1.yaml:\n%s", s)
	}
	// Renamed again: nothing to do.
	again := rename(t, g)
	if len(again.Files) != 0 || len(again.Removed) != 0 || len(again.Commands) != 0 {
		t.Errorf("a second rename changes %+v", again)
	}
}

// A published revision is never changed: its versions move to a new
// draft revision, recorded as based on it.
func TestRenameLeavesAPublishedRevision(t *testing.T) {
	f := sharedFS(t)
	recordInto(t, f, mustExport(t, f, exportOpts("example-os")))
	rev1, rev2 := f[sharedCmd+"/schema/1.yang"].Data, f[sharedCmd+"/schema/2.yang"].Data
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	want := []library.RenamedRevision{{Number: 1, From: "example-os-1-0-show-arp", Draft: 3}, {Number: 2, From: "example-os-2-0-show-arp", Draft: 4}}
	if !reflect.DeepEqual(res.Commands[0].Revisions, want) {
		t.Errorf("revisions %+v", res.Commands[0].Revisions)
	}
	for _, x := range res.Files {
		if x.Path == sharedCmd+"/schema/1.yang" || x.Path == sharedCmd+"/schema/2.yang" {
			t.Errorf("a published revision is written: %s", x.Path)
		}
	}
	g := applyRename(f, res)
	if string(g[sharedCmd+"/schema/1.yang"].Data) != string(rev1) || string(g[sharedCmd+"/schema/2.yang"].Data) != string(rev2) {
		t.Error("a published revision changed")
	}
	rc, err := library.ParseRevisionsConfig(g[sharedCmd+"/schema.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rc.Drafts, map[int]library.Draft{3: {BasedOn: 1}, 4: {BasedOn: 2}}) || len(rc.Revisions) != 2 {
		t.Errorf("schema.yaml: %+v", rc)
	}
	if m := moduleOf(t, g, "3"); m != "example-os-show-arp" {
		t.Errorf("draft 3 is module %s", m)
	}
	for v, want := range map[string]string{"1-0": "schema: 3", "1-1": "schema: 3", "2-0": "schema: 4"} {
		if s := string(g["example-os/versions/"+v+".yaml"].Data); !strings.Contains(s, want) {
			t.Errorf("%s.yaml:\n%s", v, s)
		}
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "published revision 1 is kept as it is") {
		t.Errorf("notes: %q", res.Notes)
	}
	if after := testResults(t, g); !reflect.DeepEqual(after, testResults(t, f)) {
		t.Errorf("results %v", after)
	}
	// The next export publishes the drafts; recording them leaves no
	// draft entry for a published revision.
	recordInto(t, g, mustExport(t, g, exportOpts("example-os")))
	if _, err := library.Load(g); err != nil {
		t.Fatalf("after recording the drafts: %v", err)
	}
}

// A renamed template's approval is reset: provenance.accepted goes, and a
// model-made template's versions need a person's approval again. That is
// the only difference in their results.
func TestRenameResetsApproval(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/templates.yaml", "  1:\n    provenance:\n      generator: human\n", "  1:\n    provenance:\n      generator: heuristic\n      allowlist_version: 4\n")
	before := testResults(t, f)
	if !before[shared10] || !before[shared11] {
		t.Fatalf("fixture: %v", before)
	}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if want := []string{shared10, shared11}; !reflect.DeepEqual(res.NeedsApproval, want) {
		t.Errorf("needs approval %q, want %q", res.NeedsApproval, want)
	}
	// Template 2 is human-made: the runner still counts it as approved, so
	// it is listed for a person to review, not as an approval reset.
	if want := []library.RenamedTemplate{{Number: 1, ApprovalReset: true}, {Number: 2, Review: true}}; !reflect.DeepEqual(res.Commands[0].Templates, want) {
		t.Errorf("templates %+v", res.Commands[0].Templates)
	}
	if want := []string{sharedCmd + "/templates/2.ttp"}; !reflect.DeepEqual(res.Review, want) {
		t.Errorf("review %q, want %q", res.Review, want)
	}
	g := applyRename(f, res)
	if s := string(g[sharedCmd+"/templates.yaml"].Data); strings.Contains(s, "accepted") {
		t.Errorf("templates.yaml keeps an approval:\n%s", s)
	}
	tr, err := library.Test(g, &library.TestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Summary.ParsersUnapproved != 2 || statuses(tr)[shared20] != true {
		t.Errorf("after: %+v %v", tr.Summary, statuses(tr))
	}
}

const renameAccept = `format_version: 1
accepted:
%s`

const renameAcceptOne = `  - value: 10.66.66.66
    kind: ipv4
    scope: %s
    reason: An address invented for this test.
    accepted_by: Test Person
    accepted_at: "2026-12-06T10:00:00Z"
`

// withLabAddress puts a lab address in a comment line of templates 1 and 3.
func withLabAddress(f fstest.MapFS) {
	for _, n := range []string{"1", "3"} {
		p := sharedCmd + "/templates/" + n + ".ttp"
		f[p] = &fstest.MapFile{Data: append([]byte("<!-- lab router 10.66.66.66 -->\n"), f[p].Data...)}
	}
}

// A guard acceptance keeps exactly its reach: templates that only one of
// them accepts a value in stay apart, and when both accept it they merge
// and the merged one's acceptance goes with its file.
func TestRenameKeepsAcceptanceReach(t *testing.T) {
	f := perVersionLibrary(t)
	withLabAddress(f)
	f[sharedCmd+"/guard.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(renameAccept, "%s", strings.Replace(renameAcceptOne, "%s", "templates/3.ttp", 1), 1))}
	if _, err := library.Load(f); err != nil {
		t.Fatal(err)
	}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if want := []library.RenameMerge{{Kind: "revision", From: 3, Into: 1}}; !reflect.DeepEqual(res.Commands[0].Merges, want) {
		t.Errorf("one version's acceptance: merges %+v, want only the revision", res.Commands[0].Merges)
	}

	f[sharedCmd+"/guard.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(renameAccept, "%s",
		strings.Replace(renameAcceptOne, "%s", "templates/1.ttp", 1)+strings.Replace(renameAcceptOne, "%s", "templates/3.ttp", 1), 1))}
	res = rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if want := []library.RenameMerge{{Kind: "revision", From: 3, Into: 1}, {Kind: "template", From: 3, Into: 1}}; !reflect.DeepEqual(res.Commands[0].Merges, want) {
		t.Errorf("both accept: merges %+v", res.Commands[0].Merges)
	}
	g := applyRename(f, res)
	if s := string(g[sharedCmd+"/guard.yaml"].Data); strings.Contains(s, "templates/3.ttp") || !strings.Contains(s, "templates/1.ttp") {
		t.Errorf("guard.yaml:\n%s", s)
	}
}

// A revision with a version-specific comment the sample guard finds a
// value in stays its own revision, and so does its template.
func TestRenameKeepsAVersionSpecificSchemaApart(t *testing.T) {
	f := perVersionLibrary(t)
	p := sharedCmd + "/schema/3.yang"
	f[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[p].Data), "  container show-arp {", "  // Only seen on the 1.1 lab router 10.66.66.66.\n  container show-arp {", 1))}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if c := res.Commands[0]; len(c.Merges) != 0 || len(c.Revisions) != 3 {
		t.Errorf("merges %+v, revisions %+v", c.Merges, c.Revisions)
	}
	g := applyRename(f, res)
	if m := moduleOf(t, g, "3"); m != "example-os-show-arp" || !strings.Contains(string(g[p].Data), "10.66.66.66") {
		t.Errorf("revision 3 (%s):\n%s", m, g[p].Data)
	}
}

// A rename whose results differ is reported, for the caller to write
// nothing: here a guard finding on the line of a yang= binding moves.
func TestRenameReportsADifference(t *testing.T) {
	f := sharedFS(t)
	p := sharedCmd + "/templates/2.ttp"
	f[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[p].Data), `show-arp/entries">`, `show-arp/entries"> <!-- 10.66.66.66 -->`, 1))}
	res := rename(t, f)
	if len(res.Differences) == 0 {
		t.Fatal("no difference")
	}
	if !strings.Contains(strings.Join(res.Differences, "\n"), "guard finding") {
		t.Errorf("differences: %q", res.Differences)
	}
}

// A library that doesn't load is refused.
func TestRenameRefusesALibraryThatDoesntLoad(t *testing.T) {
	f := perVersionLibrary(t)
	delete(f, sharedCmd+"/templates/3.ttp")
	_, err := library.RenameModules(f, nil)
	var re *library.RenameRefusedError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "doesn't load") {
		t.Fatalf("err %v", err)
	}
}

// A multi-input parser's module is named after its name, as its command
// stem is: example-os-interfaces-with-version.
func TestRenameAMultiInputParser(t *testing.T) {
	f := multiInputBundleFS(t)
	before := testResults(t, f)
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	modules := map[string]string{}
	for _, c := range res.Commands {
		modules[c.Dir] = c.Module
	}
	if modules["example-os/commands/interfaces-with-version"] != "example-os-interfaces-with-version" {
		t.Errorf("modules %v", modules)
	}
	g := applyRename(f, res)
	if after := testResults(t, g); !reflect.DeepEqual(after, before) {
		t.Errorf("results %v, were %v", after, before)
	}
	lib, err := library.Load(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lib.Parsers {
		if p.Schema == nil {
			continue
		}
		if m, _ := parser.SchemaModule(p.Schema); m != parser.ModuleName(p.Manifest.Platform, p.Manifest.CommandStem) {
			t.Errorf("%s: module %s", p.Dir, m)
		}
	}
	// The bundle is the same as before the rename.
	one, two := mustExport(t, f, exportOpts("example-os")), mustExport(t, g, exportOpts("example-os"))
	a, b := fileMap(one.Files), fileMap(two.Files)
	for p := range a {
		if strings.HasSuffix(p, ".yang") && a[p] != b[p] {
			t.Errorf("bundle file %s differs after the rename", p)
		}
	}
}

// A failing sample still fails the same way after the rename. Its
// classification reads the template and revision digests its approval
// recorded, which the rename changes: a note says so, and it is no
// difference.
func TestRenameWithAFailingSample(t *testing.T) {
	f := perVersionLibrary(t)
	replaceIn(f, sharedCmd+"/expected/1-0/lab-1.json", "Gi0/1", "Gi0/9")
	before := testResults(t, f)
	if before[shared10] {
		t.Fatal("fixture: 1.0 should fail")
	}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "example-os/1-0/show-arp: the classification of a failure changes") {
		t.Errorf("notes: %q", res.Notes)
	}
	if after := testResults(t, applyRename(f, res)); !reflect.DeepEqual(after, before) {
		t.Errorf("results %v, were %v", after, before)
	}
}

// After a rename and its publication, a second rename finds nothing to do:
// a published revision no version uses any more gets no new draft. And
// again after the next publication.
func TestRenameAgainAfterRecording(t *testing.T) {
	f := sharedFS(t)
	recordInto(t, f, mustExport(t, f, exportOpts("example-os")))
	g := applyRename(f, rename(t, f))
	for round := 1; round <= 2; round++ {
		recordInto(t, g, mustExport(t, g, exportOpts("example-os")))
		res := rename(t, g)
		if len(res.Files) != 0 || len(res.Removed) != 0 || len(res.Commands) != 0 || len(res.Differences) != 0 {
			t.Fatalf("round %d: a rename after recording changes %+v", round, res)
		}
	}
}

// Two templates that accept the same value with different records (another
// reason, person or time) stay apart: a merge would drop one of them.
func TestRenameKeepsDifferentAcceptanceRecordsApart(t *testing.T) {
	f := perVersionLibrary(t)
	withLabAddress(f)
	other := strings.Replace(strings.Replace(renameAcceptOne, "%s", "templates/3.ttp", 1), "Test Person", "Other Person", 1)
	f[sharedCmd+"/guard.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(renameAccept, "%s", strings.Replace(renameAcceptOne, "%s", "templates/1.ttp", 1)+other, 1))}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	if want := []library.RenameMerge{{Kind: "revision", From: 3, Into: 1}}; !reflect.DeepEqual(res.Commands[0].Merges, want) {
		t.Errorf("merges %+v, want only the revision", res.Commands[0].Merges)
	}
	g := applyRename(f, res)
	if s := string(g[sharedCmd+"/guard.yaml"].Data); !strings.Contains(s, "Other Person") || !strings.Contains(s, "Test Person") {
		t.Errorf("guard.yaml lost an acceptance:\n%s", s)
	}
}

// A draft based on a revision that merges into another is then based on
// that one, so no based_on names a revision that's gone.
func TestRenameRepointsBasedOnAfterAMerge(t *testing.T) {
	f := perVersionLibrary(t)
	copyPerVersion(f, 2, 4, "2-0", "2-0")
	tc, err := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	delete(tc.Templates, 4) // revision 4 alone, unused, based on 3
	f[sharedCmd+"/templates.yaml"] = &fstest.MapFile{Data: encodeYAML(tc)}
	delete(f, sharedCmd+"/templates/4.ttp")
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  4:\n    based_on: 3\n")}
	if _, err := library.Load(f); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	g := applyRename(f, res)
	if _, err := library.Load(g); err != nil {
		t.Fatalf("after the rename: %v", err)
	}
	rc, err := library.ParseRevisionsConfig(g[sharedCmd+"/schema.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Drafts[4].BasedOn != 1 {
		t.Errorf("drafts: %+v", rc.Drafts)
	}
}

// The namespace and prefix statements are found where the YANG parser read
// them: a comment that looks like one before them is left as it is.
func TestRenameIgnoresALookAlikeComment(t *testing.T) {
	f := sharedFS(t)
	p := sharedCmd + "/schema/2.yang"
	f[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(f[p].Data), "  yang-version 1.1;\n", "  // namespace urn:x:y; prefix example-os-2-0-show-arp;\n  yang-version 1.1;\n", 1))}
	res := rename(t, f)
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	g := applyRename(f, res)
	s := string(g[p].Data)
	for _, want := range []string{"// namespace urn:x:y; prefix example-os-2-0-show-arp;", `namespace "urn:gottp:parser:example-os:show-arp";`, "prefix example-os-show-arp;"} {
		if !strings.Contains(s, want) {
			t.Errorf("revision 2 lacks %q:\n%s", want, s)
		}
	}
}

// addBoundCommand adds show-interfaces, bound to ex-interfaces (binding
// 1), to software version 1.0's list of f, with an approved sample. The
// modules are in no folder of the library.
func addBoundCommand(t *testing.T, f fstest.MapFS) fstest.MapFS {
	t.Helper()
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte("command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte(stdTemplate)}
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)))}
	f[cdir+"/samples/1-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	replaceIn(f, "example-os/versions/1-0.yaml", "commands:\n", "commands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")
	dir := fstest.MapFS{exTypes: {Data: stdModule(t, exTypes)}, exInterfaces: {Data: stdModule(t, exInterfaces)}}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	lib.SupplyModules(dir)
	for _, p := range lib.Parsers {
		if p.Dir == "example-os/1-0/show-interfaces" {
			out, err := p.Parse("edge-1", []byte(stdSample), nil)
			if err != nil || !out.Passed {
				t.Fatalf("parse: %v %+v", err, out)
			}
			f[cdir+"/expected/1-0/edge-1.json"] = &fstest.MapFile{Data: out.Output}
		}
	}
	return dir
}

// Rename-modules on a library with a bound command refuses without
// its modules, rather than claim its results are the same; with them
// (--yang-dir) it renames and finds no difference, leaving the bound
// command as it was.
func TestRenameModulesWithBoundCommand(t *testing.T) {
	f := perVersionLibrary(t)
	dir := addBoundCommand(t, f)
	_, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"})
	var re *library.RenameRefusedError
	if !errors.As(err, &re) || !strings.Contains(re.Error(), "example-os/1-0/show-interfaces") || !strings.Contains(re.Error(), "--yang-dir") {
		t.Fatalf("want a refusal naming the bound version and --yang-dir, got %v", err)
	}
	res, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0", YANGDirs: []fs.FS{dir}})
	if err != nil {
		t.Fatalf("with the modules: %v", err)
	}
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	for _, file := range res.Files {
		if strings.Contains(file.Path, "show-interfaces") {
			t.Errorf("the rename wrote the bound command's %s", file.Path)
		}
	}
	g := applyRename(f, res)
	tr, err := library.Test(g, &library.TestOptions{YANGDirs: []fs.FS{dir}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tr.Parsers {
		if c.Parser.Path == "example-os/1-0/show-interfaces" && !c.Passed {
			t.Errorf("the bound parser fails after the rename: %s", failureRules(c))
		}
	}
}

// Rename-modules checks that bound versions' modules can be read
// only for the selected platforms, and only when it has something to
// write or remove.
func TestRenameModulesBoundScope(t *testing.T) {
	// Nothing to rename: no refusal, though the modules aren't there.
	f := stdLibrary(t, true)
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"}); err != nil {
		t.Errorf("nothing to rename, but refused: %v", err)
	}
	// A bound command on another platform than the one renamed.
	f = perVersionLibrary(t)
	cdir := "other-os/commands/show-interfaces"
	f["other-os/platform.yaml"] = &fstest.MapFile{Data: []byte("platform: Other OS\n")}
	f["other-os/versions/1-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"1.0\"\ncommands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")}
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte("command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte(stdTemplate)}
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)))}
	f[cdir+"/samples/1-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	if _, err := library.Load(f); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0", Platforms: []string{"example-os"}}); err != nil {
		t.Errorf("the bound command is on another platform, but refused: %v", err)
	}
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"}); err == nil || !strings.Contains(err.Error(), "other-os/1-0/show-interfaces") {
		t.Errorf("every platform selected: want the bound version refused, got %v", err)
	}
}
