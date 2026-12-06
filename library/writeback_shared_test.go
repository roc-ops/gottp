package library_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// The review of #667: one software version's write must never change what
// every version of the command shares unasked.

// taggedFS is the shared library with show-arp's interface tagged as a
// host name, so the guard has a field finding in every version's sample
// and approved output.
func taggedFS(t *testing.T) fstest.MapFS {
	t.Helper()
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/command.yaml", "command_stem: show-arp\n", "command_stem: show-arp\nsensitive:\n  entries.interface: hostname\n")
	return f
}

// findingsByVersion counts the guard's findings in each software version's
// files of show-arp.
func findingsByVersion(t *testing.T, f fstest.MapFS) map[string]int {
	t.Helper()
	res, err := library.GuardScan(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, x := range res.Findings {
		for _, v := range []string{"1-0", "1-1", "2-0"} {
			if strings.Contains(x.File, "/"+v+"/") {
				out[v]++
			}
		}
	}
	return out
}

func apply(f fstest.MapFS, real []parser.File) {
	for _, r := range real {
		if r.Data == nil {
			delete(f, r.Path)
			continue
		}
		f[r.Path] = &fstest.MapFile{Data: r.Data}
	}
}

// manifestWithTags is a version's manifest from the view with its
// sensitive tags replaced.
func manifestWithTags(t *testing.T, f fstest.MapFS, dir string, tags map[string]string) parser.File {
	t.Helper()
	m, err := parser.ParseManifest(viewFile(f, dir+"/manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m.Sensitive = tags
	data, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return parser.File{Path: dir + "/manifest.yaml", Data: data}
}

// B1: removing or weakening a tag from one version's write is refused;
// adding one goes command-wide.
func TestWritebackTagChangeFromOneVersion(t *testing.T) {
	f := taggedFS(t)
	if got := findingsByVersion(t, f); got["1-0"] == 0 || got["1-1"] == 0 || got["2-0"] == 0 {
		t.Fatalf("every version has findings first: %v", got)
	}
	for name, tags := range map[string]map[string]string{
		"removed":            nil,
		"set to none":        {"entries.interface": parser.SensitiveNone},
		"another kind":       {"entries.interface": "username"},
		"a default untagged": {"entries.interface": "hostname", "entries.mac": parser.SensitiveNone},
	} {
		_, err := library.Writeback(f, []parser.File{manifestWithTags(t, f, shared10, tags)})
		if err == nil || !strings.Contains(err.Error(), "would change them for example-os/1-1/show-arp, example-os/2-0/show-arp too") {
			t.Errorf("%s from 1-0 alone: %v", name, err)
		}
	}

	// Every version written with the same tags: the change is theirs.
	all := []parser.File{manifestWithTags(t, f, shared10, nil), manifestWithTags(t, f, shared11, nil), manifestWithTags(t, f, shared20, nil)}
	if _, err := library.Writeback(f, all); err != nil {
		t.Errorf("every version: %v", err)
	}
	// Two versions writing different tags can't both be had.
	if _, err := library.Writeback(f, []parser.File{manifestWithTags(t, f, shared10, nil), manifestWithTags(t, f, shared11, map[string]string{"entries.interface": "username"})}); err == nil {
		t.Error("two versions with different tags: no error")
	}

	// Confirmed command-wide: written, and every version loses the tag.
	g := taggedFS(t)
	real, err := library.Writeback(g, []parser.File{manifestWithTags(t, g, shared10, nil)}, library.WritebackOptions{CommandWide: true})
	if err != nil {
		t.Fatal(err)
	}
	apply(g, real)
	if got := findingsByVersion(t, g); len(got) != 0 {
		t.Errorf("confirmed: findings %v", got)
	}

	// Adding a tag from one version is more protection: it goes
	// command-wide, unconfirmed.
	h := sharedFS(t)
	if got := findingsByVersion(t, h); len(got) != 0 {
		t.Fatalf("untagged: %v", got)
	}
	real, err = library.Writeback(h, []parser.File{manifestWithTags(t, h, shared10, map[string]string{"entries.interface": "hostname"})})
	if err != nil {
		t.Fatal(err)
	}
	apply(h, real)
	if got := findingsByVersion(t, h); got["1-0"] == 0 || got["1-1"] == 0 || got["2-0"] == 0 {
		t.Errorf("an added tag tags every version: %v", got)
	}
	// So is dropping a "none" that removed a default tag.
	if got := library.WeakenedTagsForTest(map[string]string{"entries.mac": parser.SensitiveNone}, nil); len(got) != 0 {
		t.Errorf("dropping none weakens %v", got)
	}
}

func acceptance(scope, value string) guard.Acceptance {
	return guard.Acceptance{Value: value, Kind: guard.KindHostname, Scope: scope, Reason: "lab interface name", AcceptedBy: "Test Person", AcceptedAt: "2026-12-06T10:00:00Z"}
}

func guardFile(t *testing.T, dir string, accs ...guard.Acceptance) parser.File {
	t.Helper()
	data, err := (&guard.GuardFile{FormatVersion: guard.FormatVersion, Accepted: accs}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	return parser.File{Path: dir + "/guard.yaml", Data: data}
}

// B2: a parser-scope acceptance made from 1.0's view covers 1.0's own
// files, and doesn't pass 1.1's or 2.0's samples.
func TestWritebackParserScopeAcceptanceStaysWithItsVersion(t *testing.T) {
	f := taggedFS(t)
	real, err := library.Writeback(f, []parser.File{guardFile(t, shared10, acceptance(guard.ScopeParser, "Gi0/0"), acceptance(guard.ScopeParser, "Gi0/1"))})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	gf, err := guard.ParseFile(f[sharedCmd+"/guard.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]bool{}
	for _, a := range gf.Accepted {
		scopes[a.Scope] = true
	}
	var got []string
	for s := range scopes {
		got = append(got, s)
	}
	sort.Strings(got)
	if want := []string{"expected/1-0/lab-1.json", "samples/1-0/lab-1.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("scopes %v, want %v", got, want)
	}
	if got := findingsByVersion(t, f); got["1-0"] != 0 || got["1-1"] == 0 || got["2-0"] == 0 {
		t.Errorf("findings after 1.0's acceptance: %v", got)
	}

	// A new acceptance of a file another version uses too: template 1 is
	// 1.0's and 1.1's.
	g := taggedFS(t)
	tmpl := acceptance("template.ttp", "Gi0/0")
	_, err = library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl)})
	if err == nil || !strings.Contains(err.Error(), "would accept it for example-os/1-1/show-arp too, which share example-os/commands/show-arp/templates/1.ttp") {
		t.Errorf("a shared template's acceptance from 1.0 alone: %v", err)
	}
	if _, err := library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl), guardFile(t, shared11, tmpl)}); err != nil {
		t.Errorf("accepted by every version that uses it: %v", err)
	}
	if _, err := library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl)}, library.WritebackOptions{CommandWide: true}); err != nil {
		t.Errorf("confirmed command-wide: %v", err)
	}
	// 2.0's template 2 is its own.
	if _, err := library.Writeback(g, []parser.File{guardFile(t, shared20, tmpl)}); err != nil {
		t.Errorf("a template no other version uses: %v", err)
	}
}

// S1: a template no list names is a warning; one that doesn't compile is
// an error.
func TestUnusedTemplate(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/templates/3.ttp"] = f[sharedCmd+"/templates/1.ttp"]
	replaceIn(f, sharedCmd+"/templates.yaml", "templates:\n", "templates:\n  3:\n    provenance:\n      generator: human\n    schema: 1\n")
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []parser.Problem{{Path: sharedCmd + "/templates/3.ttp", Message: "template 3 is unused: no version list names it, so no software version checks it"}}
	if !reflect.DeepEqual(lib.Warnings, want) {
		t.Errorf("warnings %v, want %v", lib.Warnings, want)
	}
	// Text TTP reads leniently compiles: still only a warning.
	f[sharedCmd+"/templates/3.ttp"] = &fstest.MapFile{Data: []byte("garbage {{ broken\n")}
	if lib, err := library.Load(f); err != nil || len(lib.Warnings) != 1 {
		t.Errorf("garbage that compiles: %v %v", err, lib.Warnings)
	}
	f[sharedCmd+"/templates/3.ttp"] = &fstest.MapFile{Data: []byte("<group name=\"g\">\n{{ v }}\n</grp>\n")}
	_, err = library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || len(le.Problems) != 1 || le.Problems[0].Path != sharedCmd+"/templates/3.ttp" || !strings.Contains(le.Problems[0].Message, "template 3 doesn't compile, and no version list names it") {
		t.Errorf("a broken unused template: %v", err)
	}
}

// S2: a library with load errors of its layout is never written.
func TestWritebackRefusesALibraryWithLoadErrors(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, "example-os/versions/2-0.yaml", "schema: 2", "schema: 9")
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	_, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, {Path: shared11 + "/template.ttp", Data: []byte(edited)}})
	if err == nil || !strings.Contains(err.Error(), "the library has load errors") || !strings.Contains(err.Error(), "example-os/versions/2-0.yaml") {
		t.Errorf("err = %v", err)
	}
	// An in-memory copy is still made.
	if _, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}}, library.WritebackOptions{InMemory: true}); err != nil {
		t.Errorf("in memory: %v", err)
	}
}

// S3: a stamp (provenance alone) updates the template's entry in place;
// a byte-identical template is never copied.
func TestWritebackStampUpdatesTheTemplateInPlace(t *testing.T) {
	f := sharedFS(t)
	m := string(viewFile(f, shared10+"/manifest.yaml"))
	stamped := strings.Replace(m, "gottp_version: v0.5.0", "gottp_version: v0.6.0", 1)
	if stamped == m {
		t.Fatal("no stamp to change")
	}
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/manifest.yaml", Data: []byte(stamped)}})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range real {
		paths = append(paths, r.Path)
	}
	if want := []string{sharedCmd + "/templates.yaml"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("writes %v, want %v", paths, want)
	}
	tc, err := library.ParseTemplatesConfig(real[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	if len(tc.Templates) != 2 || tc.Templates[1].Provenance.GottpVersion != "v0.6.0" || tc.Templates[2].Provenance.GottpVersion != "v0.5.0" {
		t.Errorf("templates.yaml:\n%s", real[0].Data)
	}

	// A new parser whose template is byte-identical to one the command
	// has, filling the same revision, gets that template.
	g := sharedFS(t)
	// Its provenance differs (accepted later): provenance is the
	// template's, so the template is still the same one.
	later := strings.Replace(m, "accepted: \"2026-12-06T10:00:00Z\"", "accepted: \"2026-12-07T10:00:00Z\"", 1)
	if later == m {
		t.Fatalf("no accepted time to change:\n%s", m)
	}
	files := []parser.File{
		{Path: "example-os/3-0/show-arp/manifest.yaml", Data: []byte(strings.ReplaceAll(later, `"1.0"`, `"3.0"`))},
		{Path: "example-os/3-0/show-arp/template.ttp", Data: g[sharedCmd+"/templates/1.ttp"].Data},
		{Path: "example-os/3-0/show-arp/schema.yang", Data: g[sharedCmd+"/schema/1.yang"].Data},
	}
	real, err = library.Writeback(g, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range real {
		if strings.HasSuffix(r.Path, ".ttp") || strings.HasSuffix(r.Path, ".yang") {
			t.Errorf("copied %s", r.Path)
		}
		if r.Path == "example-os/versions/3-0.yaml" && !strings.Contains(string(r.Data), "schema: 1\n    template: 1\n") {
			t.Errorf("3.0's list:\n%s", r.Data)
		}
	}
}

// S5: a draft changed to bytes identical to a published revision is
// pointed at the published revision, never copied.
func TestWritebackReusesAnIdenticalPublishedRevision(t *testing.T) {
	f := sharedFS(t)
	sum := sha256.Sum256(f[sharedCmd+"/schema/1.yang"].Data)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("revisions:\n  1:\n    date: \"2026-12-01\"\n    sha256: " + hex.EncodeToString(sum[:]) + "\n")}
	// 2.0 takes 1.0's template and revision, byte for byte.
	real, err := library.Writeback(f, []parser.File{
		{Path: shared20 + "/template.ttp", Data: f[sharedCmd+"/templates/1.ttp"].Data},
		{Path: shared20 + "/schema.yang", Data: f[sharedCmd+"/schema/1.yang"].Data},
	})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range real {
		paths = append(paths, r.Path)
		if r.Path == "example-os/versions/2-0.yaml" && !strings.Contains(string(r.Data), "schema: 1\n    template: 1\n") {
			t.Errorf("2.0's list:\n%s", r.Data)
		}
	}
	if want := []string{"example-os/versions/2-0.yaml"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("writes %v, want %v", paths, want)
	}
	apply(f, real)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.RealPath(shared20 + "/schema.yang"); got != sharedCmd+"/schema/1.yang" {
		t.Errorf("2.0's revision is %s", got)
	}
}

// N2: a command folder selects every software version's parser of it.
func TestSelectACommandFolder(t *testing.T) {
	f := sharedFS(t)
	res := runTests(t, f, &library.TestOptions{Paths: []string{sharedCmd}})
	if want := []string{shared10, shared11, shared20}; !reflect.DeepEqual(res.Paths, want) || len(res.Parsers) != 3 {
		t.Errorf("paths %v, %d parsers", res.Paths, len(res.Parsers))
	}
	if _, err := library.Test(f, &library.TestOptions{Paths: []string{"example-os/commands/show-nothing"}}); err == nil || !strings.Contains(err.Error(), "no version list names this command") {
		t.Errorf("an unknown command: %v", err)
	}
}
