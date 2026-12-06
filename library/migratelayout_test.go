package library

// TEMPORARY (#661): tests of the one-off layout migration, deleted with
// migratelayout.go and library/testdata/old-layout-library.

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

const oldLayoutFixture = "testdata/old-layout-library"

// oldFixture reads the old-layout fixture into memory, for a test to
// change.
func oldFixture(t *testing.T) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	err := fs.WalkDir(os.DirFS(oldLayoutFixture), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(oldLayoutFixture + "/" + p)
		out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func migrate(t *testing.T, old fs.FS) *MigrateResult {
	t.Helper()
	res, err := MigrateLayout(old, &MigrateOptions{GottpVersion: "v0.5.0"})
	if err != nil {
		t.Fatalf("MigrateLayout: %v", err)
	}
	return res
}

func noDifferences(t *testing.T, res *MigrateResult) {
	t.Helper()
	for _, d := range res.Differences {
		t.Errorf("difference: %s", d)
	}
}

func resultFS(res *MigrateResult) fstest.MapFS {
	out := fstest.MapFS{}
	for _, f := range res.Files {
		out[f.Path] = &fstest.MapFile{Data: f.Data, Mode: 0o644}
	}
	return out
}

func command(t *testing.T, res *MigrateResult, dir string) MigratedCommand {
	t.Helper()
	for _, c := range res.Commands {
		if c.Dir == dir {
			return c
		}
	}
	t.Fatalf("no command %s in %+v", dir, res.Commands)
	return MigratedCommand{}
}

func refused(t *testing.T, old fs.FS, want string) {
	t.Helper()
	res, err := MigrateLayout(old, nil)
	var re *MigrateRefusedError
	if !errors.As(err, &re) {
		t.Fatalf("MigrateLayout = %+v, %v; want a refusal", res, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refusal doesn't say %q:\n%v", want, err)
	}
}

// Three versions, two of them identical: two templates, two revisions,
// and the same test results and guard findings.
func TestMigrateLayoutGroupsIdenticalVersions(t *testing.T) {
	before := oldFixture(t)
	res := migrate(t, os.DirFS(oldLayoutFixture))
	noDifferences(t, res)
	c := command(t, res, "example-os/commands/show-arp")
	if c.Templates != 2 || c.Revisions != 2 {
		t.Errorf("templates %d, revisions %d; want 2 and 2", c.Templates, c.Revisions)
	}
	want := map[string]VersionCommand{"1-0": {Template: 1, Schema: 1}, "1-1": {Template: 1, Schema: 1}, "2-0": {Template: 2, Schema: 2}}
	for v, vc := range want {
		if c.Versions[v] != vc {
			t.Errorf("version %s: %+v, want %+v", v, c.Versions[v], vc)
		}
	}
	if res.Parsers != 3 || res.Samples != 3 {
		t.Errorf("parsers %d, samples %d; want 3 and 3", res.Parsers, res.Samples)
	}

	out := resultFS(res)
	if _, err := Load(out); err != nil {
		t.Fatalf("the new library doesn't load: %v", err)
	}
	tr, err := Test(out, &TestOptions{GottpVersion: "v0.5.0"})
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed || tr.Summary.Parsers != 3 || tr.Summary.SamplesPassed != 3 {
		t.Errorf("gottp test over the new library: passed %v, %+v", tr.Passed, tr.Summary)
	}
	for _, p := range []string{"example-os/commands/show-arp/templates/1.ttp", "example-os/commands/show-arp/templates/2.ttp", "example-os/commands/show-arp/schema/1.yang", "example-os/commands/show-arp/schema/2.yang", "example-os/commands/show-arp/samples/1-0/README.md", "example-os/commands/show-arp/notes.md"} {
		if out[p] == nil {
			t.Errorf("%s is missing", p)
		}
	}
	if out["example-os/commands/show-arp/templates/3.ttp"] != nil {
		t.Error("a third template")
	}

	// Guard acceptances keep their reach.
	gf, err := guard.ParseFile(out["example-os/commands/show-arp/guard.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string][]string{}
	for _, a := range gf.Accepted {
		scopes[a.Value] = append(scopes[a.Value], a.Scope)
	}
	if got := strings.Join(scopes["10.1.2.3"], ","); got != "parser" {
		t.Errorf("10.1.2.3, accepted in parser scope by every version: scopes %s, want parser", got)
	}
	for _, s := range scopes["10.9.8.7"] {
		if s == "parser" || !strings.HasPrefix(s, "samples/1-0/") && !strings.HasPrefix(s, "expected/1-0/") {
			t.Errorf("10.9.8.7, accepted in parser scope by 1.0 alone, has scope %s", s)
		}
	}
	root, err := guard.ParseFile(out[GuardFile].Data)
	if err != nil {
		t.Fatal(err)
	}
	if got := root.Accepted[0].Scope; got != "example-os/commands/show-arp/samples/1-1/notes.md" {
		t.Errorf("root acceptance scope %s, want it moved with its file", got)
	}

	// The old tree is untouched.
	after := oldFixture(t)
	if len(after) != len(before) {
		t.Fatalf("the old library had %d files, now %d", len(before), len(after))
	}
	for p, f := range before {
		if string(after[p].Data) != string(f.Data) {
			t.Errorf("%s changed", p)
		}
	}
}

// Two schemas that differ only in layout become one revision.
func TestMigrateLayoutSchemaLayoutOnlyMerges(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/schema.yang"
	text := string(old[p].Data)
	text = strings.ReplaceAll(text, "  ", "    ")
	text = strings.Replace(text, "yang-version 1.1;", "// the same schema, laid out differently\n    yang-version \"1.1\";", 1)
	old[p] = &fstest.MapFile{Data: []byte(text), Mode: 0o644}

	res := migrate(t, old)
	noDifferences(t, res)
	c := command(t, res, "example-os/commands/show-arp")
	if c.Revisions != 2 || c.Versions["1-1"].Schema != 1 || c.Versions["1-1"].Template != 1 {
		t.Errorf("revisions %d, 1-1 %+v; want 2 revisions with 1-1 on template 1, revision 1", c.Revisions, c.Versions["1-1"])
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "1-1's schema differs from 1-0's only in what normalisation ignores") {
		t.Errorf("no note about the merged layouts: %q", res.Notes)
	}
}

// Schemas that differ in content never merge, and nor do the templates
// that fill them.
func TestMigrateLayoutSchemaContentNeverMerges(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/schema.yang"
	text := strings.Replace(string(old[p].Data), "      leaf interface {\n", "      leaf interface {\n        description \"The interface the entry was learned on.\";\n", 1)
	old[p] = &fstest.MapFile{Data: []byte(text), Mode: 0o644}

	res := migrate(t, old)
	noDifferences(t, res)
	c := command(t, res, "example-os/commands/show-arp")
	if c.Revisions != 3 || c.Templates != 3 {
		t.Errorf("revisions %d, templates %d; want 3 and 3", c.Revisions, c.Templates)
	}
	if c.Versions["1-0"].Schema == c.Versions["1-1"].Schema {
		t.Errorf("1-0 and 1-1 share revision %d", c.Versions["1-0"].Schema)
	}
}

// Identical template bytes with different provenance stay apart:
// approval is per template.
func TestMigrateLayoutProvenanceKeepsTemplatesApart(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/manifest.yaml"
	old[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(old[p].Data), `accepted: "2026-12-06T10:00:00Z"`, `accepted: "2026-12-07T09:00:00Z"`, 1)), Mode: 0o644}

	res := migrate(t, old)
	noDifferences(t, res)
	c := command(t, res, "example-os/commands/show-arp")
	if c.Templates != 3 || c.Revisions != 2 {
		t.Errorf("templates %d, revisions %d; want 3 and 2", c.Templates, c.Revisions)
	}
	if c.Versions["1-0"].Template == c.Versions["1-1"].Template {
		t.Error("1-0 and 1-1 share a template though their provenance differs")
	}
}

func TestMigrateLayoutRefusesDifferentTags(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/manifest.yaml"
	old[p] = &fstest.MapFile{Data: append(old[p].Data, []byte("sensitive:\n  interface: description\n")...), Mode: 0o644}
	refused(t, old, "different sensitive tags")
}

func TestMigrateLayoutRefusesSampleOfAnotherVersion(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/manifest.yaml"
	text := strings.Replace(string(old[p].Data), "    software_version: \"1.1\"\n    version_source: asserted\n", "    software_version: unknown\n    version_source: unknown\n", 1)
	old[p] = &fstest.MapFile{Data: []byte(text), Mode: 0o644}
	refused(t, old, `samples.lab-1 has software_version "unknown"`)
}

func TestMigrateLayoutRefusesDifferentNotes(t *testing.T) {
	old := oldFixture(t)
	old["example-os/2-0/show-arp/notes.md"] = &fstest.MapFile{Data: []byte("Other notes.\n"), Mode: 0o644}
	refused(t, old, "different notes")
}

func TestMigrateLayoutRefusesABrokenLibrary(t *testing.T) {
	old := oldFixture(t)
	delete(old, "example-os/2-0/show-arp/template.ttp")
	refused(t, old, "template.ttp: missing")
}

// Two versions' acceptances of one value land on a file they share with
// a different reason: one can't be kept without dropping the other.
func TestMigrateLayoutRefusesCollidingAcceptances(t *testing.T) {
	old := oldFixture(t)
	p := "example-os/1-1/show-arp/guard.yaml"
	old[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(old[p].Data), "invented for this fixture.", "invented for this fixture (1.1).", 1)), Mode: 0o644}
	refused(t, old, "with a different reason, person or time")
}

// A parser-scope acceptance one version alone made, of a value in a file
// it shares with versions that didn't accept it, would widen: refused.
func TestMigrateLayoutRefusesAWidenedAcceptance(t *testing.T) {
	old := oldFixture(t)
	delete(old, "example-os/1-1/show-arp/guard.yaml")
	delete(old, "example-os/2-0/show-arp/guard.yaml")
	refused(t, old, "would accept it for example-os/1-1/show-arp, example-os/2-0/show-arp too, which share example-os/commands/show-arp/notes.md")
}

// planned runs the migration's planning over the fixture, for a test to
// change the new library before verify compares it.
func planned(t *testing.T) *migration {
	t.Helper()
	old, err := oldSnapshot(os.DirFS(oldLayoutFixture))
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oldLoad(old)
	if err != nil {
		t.Fatal(err)
	}
	m := &migration{old: old, lib: ol, out: fstest.MapFS{}, res: &MigrateResult{}}
	var pdirs []string
	for _, p := range ol.Parsers {
		pdirs = append(pdirs, p.Dir)
	}
	m.oldGuard = newGuardIndex(old, pdirs)
	m.plan()
	if len(m.refused) > 0 {
		t.Fatal(m.refused)
	}
	return m
}

// verify sees an acceptance that reaches further than before, also where
// no finding shows it.
func TestMigrateLayoutVerifySeesAWiderAcceptance(t *testing.T) {
	m := planned(t)
	p := "example-os/commands/show-arp/guard.yaml"
	s := strings.Replace(string(m.out[p].Data), "    scope: samples/1-0/README.md", "    scope: parser", 1)
	m.out[p] = &fstest.MapFile{Data: []byte(s), Mode: 0o644}
	m.verify("v0.5.0")
	all := strings.Join(m.res.Differences, "\n")
	if !strings.Contains(all, "an acceptance of ipv4 10****** covers example-os/1-1/show-arp/samples/lab-1.txt") {
		t.Errorf("differences don't show the wider acceptance:\n%s", all)
	}
}

// verify compares the values themselves, with no acceptance: an accepted
// value the new library serves to another version shows.
func TestMigrateLayoutVerifyComparesValuesWithNoAcceptance(t *testing.T) {
	m := planned(t)
	p := "example-os/commands/show-arp/schema/1.yang"
	m.out[p] = &fstest.MapFile{Data: []byte("// the lab box at 10.1.2.3\n" + string(m.out[p].Data)), Mode: 0o644}
	m.verify("v0.5.0")
	all := strings.Join(m.res.Differences, "\n")
	if !strings.Contains(all, "(with no acceptance)") || !strings.Contains(all, "example-os/1-1/show-arp/schema.yang") {
		t.Errorf("differences don't show the new value:\n%s", all)
	}
}

// Each library of the layout by command, seen as its view (the layout
// before ADR 0005), migrates back with the same results.
func TestMigrateLayoutRoundTripsTheFixtures(t *testing.T) {
	for _, dir := range []string{"testdata/shared-library", "../testdata/multi-input-library", "../testdata/multi-input-routing", "../editor/testdata/example-library"} {
		t.Run(dir, func(t *testing.T) {
			lib, err := Load(os.DirFS(dir))
			if err != nil {
				t.Fatal(err)
			}
			res := migrate(t, lib.View())
			noDifferences(t, res)
			if _, err := Load(resultFS(res)); err != nil {
				t.Fatalf("the new library doesn't load: %v", err)
			}
			for _, c := range res.Commands {
				orig, err := fs.ReadDir(os.DirFS(dir), c.Dir+"/"+TemplatesDir)
				if err != nil {
					t.Fatal(err)
				}
				if c.Templates != len(orig) {
					t.Errorf("%s: %d templates, want %d as before", c.Dir, c.Templates, len(orig))
				}
			}
		})
	}
}

// appendTo appends text to a file of an in-memory library.
func appendTo(old fstest.MapFS, p, text string) {
	old[p] = &fstest.MapFile{Data: append(append([]byte(nil), old[p].Data...), text...), Mode: 0o644}
}

func replaceIn(t *testing.T, old fstest.MapFS, p, from, to string) {
	t.Helper()
	s := string(old[p].Data)
	if !strings.Contains(s, from) {
		t.Fatalf("%s doesn't hold %q", p, from)
	}
	old[p] = &fstest.MapFile{Data: []byte(strings.Replace(s, from, to, 1)), Mode: 0o644}
}

const acceptMgmt = `  - value: 10.20.30.40
    kind: ipv4
    scope: %s
    reason: The management address, invented for this test.
    accepted_by: Fixture Author
    accepted_at: "2026-12-06T10:00:00Z"
`

// B1: one version's parser-scope acceptance of a value in its manifest
// would land on command.yaml, which every version's manifest comes from.
func TestMigrateLayoutRefusesOneVersionsAcceptanceOfCommandYAML(t *testing.T) {
	for _, both := range []bool{false, true} {
		old := oldFixture(t)
		replaceIn(t, old, "example-os/1-0/show-arp/manifest.yaml", "hardware: EX-9000-48", `hardware: "EX-9000-48 mgmt 10.20.30.40"`)
		if both {
			replaceIn(t, old, "example-os/1-1/show-arp/manifest.yaml", "hardware: EX-9000-48", `hardware: "EX-9000-48 mgmt 10.20.30.40"`)
		}
		appendTo(old, "example-os/1-0/show-arp/guard.yaml", strings.ReplaceAll(acceptMgmt, "%s", "parser"))
		refused(t, old, `accepting ipv4 "10.20.30.40" for example-os/1-0/show-arp/manifest.yaml would accept it for`)
	}
}

// B1: a root file-scope acceptance of one version's manifest.yaml would
// cover every version's.
func TestMigrateLayoutRefusesARootAcceptanceOfOneManifest(t *testing.T) {
	old := oldFixture(t)
	replaceIn(t, old, "example-os/1-0/show-arp/manifest.yaml", "hardware: EX-9000-48", `hardware: "EX-9000-48 mgmt 10.20.30.40"`)
	replaceIn(t, old, "example-os/1-1/show-arp/manifest.yaml", "hardware: EX-9000-48", `hardware: "EX-9000-48 mgmt 10.20.30.40"`)
	appendTo(old, GuardFile, strings.ReplaceAll(acceptMgmt, "%s", "example-os/1-0/show-arp/manifest.yaml"))
	refused(t, old, `accepting ipv4 "10.20.30.40" for example-os/1-0/show-arp/manifest.yaml would accept it for`)
}

// B2: a schema whose comment holds a value the guard finds doesn't merge
// with one that doesn't: the merged revision would serve the comment, and
// its acceptance, to the other version.
func TestMigrateLayoutKeepsSchemasWithDifferentGuardValuesApart(t *testing.T) {
	old := oldFixture(t)
	replaceIn(t, old, "example-os/1-0/show-arp/schema.yang", "  yang-version 1.1;\n", "  // built against the lab box at 10.66.66.66\n  yang-version 1.1;\n")
	appendTo(old, "example-os/1-0/show-arp/guard.yaml", `  - value: 10.66.66.66
    kind: ipv4
    scope: parser
    reason: The lab box, invented for this test.
    accepted_by: Fixture Author
    accepted_at: "2026-12-06T10:00:00Z"
`)
	res := migrate(t, old)
	noDifferences(t, res)
	c := command(t, res, "example-os/commands/show-arp")
	if c.Versions["1-0"].Schema == c.Versions["1-1"].Schema {
		t.Errorf("1-0 and 1-1 share revision %d though only 1-0's schema names 10.66.66.66", c.Versions["1-0"].Schema)
	}
	if c.Revisions != 3 {
		t.Errorf("revisions %d, want 3", c.Revisions)
	}
}
