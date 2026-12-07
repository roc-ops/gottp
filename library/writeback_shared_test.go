package library_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
// files of show-arp, and under "shared" those in files no single version
// owns (a template, command.yaml, notes).
func findingsByVersion(t *testing.T, f fstest.MapFS) map[string]int {
	t.Helper()
	res, err := library.GuardScan(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, x := range res.Findings {
		of := "shared" // a file every version's parser is put together from
		for _, v := range []string{"1-0", "1-1", "2-0"} {
			if strings.Contains(x.File, "/"+v+"/") {
				of = v
			}
		}
		out[of]++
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
		// A typed refusal, so a front end can offer the person's
		// command-wide confirmation (#662).
		var cw *library.CommandWideError
		if !errors.As(err, &cw) || cw.Command != sharedCmd || strings.Join(cw.Versions, " ") != "example-os/1-1/show-arp example-os/2-0/show-arp" {
			t.Errorf("%s from 1-0 alone: not a CommandWideError naming the others: %#v", name, cw)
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
	real, err := library.Writeback(g, []parser.File{manifestWithTags(t, g, shared10, nil)}, library.WritebackOptions{CommandWide: []string{shared11, shared20}})
	if err != nil {
		t.Fatal(err)
	}
	// A confirmation that names fewer versions than the change reaches
	// is no confirmation (#662 review B1).
	if _, err := library.Writeback(g, []parser.File{manifestWithTags(t, g, shared10, nil)}, library.WritebackOptions{CommandWide: []string{shared11}}); err == nil {
		t.Error("confirmed for 1-1 alone, the change reached 2-0 too")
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

	if got := findingsByVersion(t, f); got["shared"] != 0 {
		t.Errorf("findings in shared files: %v", got)
	}

	// The value is in a file every version shares too (the command's
	// notes): scope parser would cover it there, so it is refused, saying
	// to accept it on the version's own files instead.
	n := taggedFS(t)
	n[sharedCmd+"/notes.md"] = &fstest.MapFile{Data: []byte("# show arp\n\nThe lab's first port is Gi0/0.\n")}
	_, err = library.Writeback(n, []parser.File{guardFile(t, shared10, acceptance(guard.ScopeParser, "Gi0/0"))})
	if err == nil || !strings.Contains(err.Error(), "which share example-os/commands/show-arp/notes.md") || !strings.Contains(err.Error(), "accept it on 1-0's own files with file scope instead") {
		t.Errorf("a parser-scope value in shared notes: %v", err)
	}
	if cw := (*library.CommandWideError)(nil); !errors.As(err, &cw) {
		t.Errorf("a parser-scope value in shared notes: not a CommandWideError through the added advice: %v", err)
	}
	// With file scope on its own sample it is written.
	if _, err := library.Writeback(n, []parser.File{guardFile(t, shared10, acceptance("samples/lab-1.txt", "Gi0/0"))}); err != nil {
		t.Errorf("file scope on its own sample: %v", err)
	}

	// A new acceptance of a file another version uses too: template 1 is
	// 1.0's and 1.1's.
	g := taggedFS(t)
	tmpl := acceptance("template.ttp", "Gi0/0")
	_, err = library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl)})
	if err == nil || !strings.Contains(err.Error(), "would accept it for example-os/1-1/show-arp too, which share example-os/commands/show-arp/templates/1.ttp") {
		t.Errorf("a shared template's acceptance from 1.0 alone: %v", err)
	}
	if cw := (*library.CommandWideError)(nil); !errors.As(err, &cw) || strings.Join(cw.Versions, " ") != "example-os/1-1/show-arp" {
		t.Errorf("a shared template's acceptance from 1.0 alone: not a CommandWideError: %#v", cw)
	}
	if _, err := library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl), guardFile(t, shared11, tmpl)}); err != nil {
		t.Errorf("accepted by every version that uses it: %v", err)
	}
	if _, err := library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl)}, library.WritebackOptions{CommandWide: []string{shared11}}); err != nil {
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
	// has, filling the same revision and vouched for alike (its stamp
	// aside), gets that template.
	newParser := func(manifest string) []parser.File {
		g := sharedFS(t)
		return []parser.File{
			{Path: "example-os/3-0/show-arp/manifest.yaml", Data: []byte(strings.ReplaceAll(manifest, `"1.0"`, `"3.0"`))},
			{Path: "example-os/3-0/show-arp/template.ttp", Data: g[sharedCmd+"/templates/1.ttp"].Data},
			{Path: "example-os/3-0/show-arp/schema.yang", Data: g[sharedCmd+"/schema/1.yang"].Data},
		}
	}
	list := func(real []parser.File) (copied []string, tmpl string) {
		for _, r := range real {
			if strings.HasSuffix(r.Path, ".ttp") || strings.HasSuffix(r.Path, ".yang") {
				copied = append(copied, r.Path)
			}
			if r.Path == "example-os/versions/3-0.yaml" {
				tmpl = string(r.Data)
			}
		}
		return copied, tmpl
	}
	real, err = library.Writeback(sharedFS(t), newParser(stamped))
	if err != nil {
		t.Fatal(err)
	}
	if copied, l := list(real); len(copied) != 0 || !strings.Contains(l, "schema: 1\n    template: 1\n") {
		t.Errorf("same template, another stamp: copied %v, list:\n%s", copied, l)
	}

	// Accepted at another time, it is vouched for otherwise: its own copy.
	later := strings.Replace(m, "accepted: \"2026-12-06T10:00:00Z\"", "accepted: \"2026-12-07T10:00:00Z\"", 1)
	if later == m {
		t.Fatalf("no accepted time to change:\n%s", m)
	}
	real, err = library.Writeback(sharedFS(t), newParser(later))
	if err != nil {
		t.Fatal(err)
	}
	if copied, l := list(real); !reflect.DeepEqual(copied, []string{sharedCmd + "/templates/3.ttp"}) || !strings.Contains(l, "schema: 1\n    template: 3\n") {
		t.Errorf("same bytes, accepted otherwise: copied %v, list:\n%s", copied, l)
	}

	// Two versions giving template 1 different provenance in one write.
	_, err = library.Writeback(f, []parser.File{{Path: shared10 + "/manifest.yaml", Data: []byte(stamped)}, {Path: shared11 + "/manifest.yaml", Data: viewFile(f, shared11+"/manifest.yaml")}})
	if err == nil || !strings.Contains(err.Error(), "different provenance") {
		t.Errorf("two provenances for template 1: %v", err)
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

// Approving one software version never approves another that shares its
// template: what vouches for a template (accepted, generator, ...) is
// changed in place only for every version that uses it.
func TestApproveOneVersionLeavesTheOtherUnapproved(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/templates.yaml", "  1:\n    provenance:\n      generator: human\n      gottp_version: v0.5.0\n      accepted: \"2026-12-06T10:00:00Z\"\n",
		fmt.Sprintf("  1:\n    provenance:\n      generator: model\n      model_id: example-model\n      created: \"2026-12-06T09:00:00Z\"\n      allowlist_version: %d\n", parser.LatestAllowlistVersion()))
	unapproved := func(f fstest.MapFS) map[string]bool {
		lib, err := library.Load(f)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, p := range lib.Parsers {
			out[p.Dir] = library.ModelMadeUnapproved(p.Manifest)
		}
		return out
	}
	if got := unapproved(f); !got[shared10] || !got[shared11] || got[shared20] {
		t.Fatalf("before: %v", got)
	}
	approved, err := parser.StampManifest(viewFile(f, shared10+"/manifest.yaml"), "", "2026-12-06T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/manifest.yaml", Data: approved}})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	if got := unapproved(f); got[shared10] || !got[shared11] {
		t.Errorf("after approving 1.0: unapproved %v", got)
	}
	lib, _ := library.Load(f)
	if got := lib.RealPath(shared10 + "/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
		t.Errorf("1.0's approved template is %s, want its own copy", got)
	}
	if got := lib.RealPath(shared11 + "/template.ttp"); got != sharedCmd+"/templates/1.ttp" {
		t.Errorf("1.1's template is %s", got)
	}

	// Both approved together: in place. (A command-wide confirmation
	// doesn't approve another version: it covers only tags and
	// acceptances, #662 review B1.)
	for _, c := range []struct {
		files []string
		opts  library.WritebackOptions
	}{{[]string{shared10, shared11}, library.WritebackOptions{}}} {
		g := sharedFS(t)
		replaceIn(g, sharedCmd+"/templates.yaml", "  1:\n    provenance:\n      generator: human\n      gottp_version: v0.5.0\n      accepted: \"2026-12-06T10:00:00Z\"\n",
			fmt.Sprintf("  1:\n    provenance:\n      generator: model\n      model_id: example-model\n      created: \"2026-12-06T09:00:00Z\"\n      allowlist_version: %d\n", parser.LatestAllowlistVersion()))
		var files []parser.File
		for _, dir := range c.files {
			data, err := parser.StampManifest(viewFile(g, dir+"/manifest.yaml"), "", "2026-12-06T12:00:00Z")
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, parser.File{Path: dir + "/manifest.yaml", Data: data})
		}
		real, err := library.Writeback(g, files, c.opts)
		if err != nil {
			t.Fatal(err)
		}
		apply(g, real)
		if got := unapproved(g); got[shared10] || got[shared11] {
			t.Errorf("%v %+v: unapproved %v", c.files, c.opts, got)
		}
		if _, ok := g[sharedCmd+"/templates/3.ttp"]; ok {
			t.Errorf("%v %+v: copied the template", c.files, c.opts)
		}
	}
}

// #662 review B1: a write that reaches other versions command-wide through
// several checks is refused naming every version it reaches (the union),
// and a confirmation lands it only when it names all of them.
func TestCommandWideReachAcrossChecks(t *testing.T) {
	g := taggedFS(t)
	g[sharedCmd+"/notes.md"] = &fstest.MapFile{Data: []byte("# show arp\n\nThe uplink is Gi0/1.\n")}
	write := []parser.File{guardFile(t, shared10, acceptance("template.ttp", "Gi0/0")), guardFile(t, shared20, acceptance("notes.md", "Gi0/1"))}
	_, err := library.Writeback(g, write)
	var cw *library.CommandWideError
	if !errors.As(err, &cw) {
		t.Fatalf("not a CommandWideError: %v", err)
	}
	if got := strings.Join(cw.Versions, " "); got != "example-os/1-0/show-arp example-os/1-1/show-arp" {
		t.Errorf("versions = %s, want the union over both acceptances", got)
	}
	if !strings.Contains(err.Error(), "templates/1.ttp") || !strings.Contains(err.Error(), "notes.md") {
		t.Errorf("the refusal doesn't say both: %v", err)
	}
	// Confirmed for the first check's versions alone: refused.
	if _, err := library.Writeback(g, write, library.WritebackOptions{CommandWide: []string{shared11}}); !errors.As(err, &cw) {
		t.Errorf("confirmed for 1-1 alone: %v", err)
	}
	// Confirmed for the versions the refusal named: written, notes too.
	real, err := library.Writeback(g, write, library.WritebackOptions{CommandWide: cw.Versions})
	if err != nil {
		t.Fatal(err)
	}
	guardOut := ""
	for _, f := range real {
		if f.Path == sharedCmd+"/guard.yaml" {
			guardOut += string(f.Data)
		}
	}
	// Both versions' acceptances are kept (#673).
	if !strings.Contains(guardOut, "notes.md") || !strings.Contains(guardOut, "templates/1.ttp") {
		t.Errorf("guard.yaml = %s", guardOut)
	}
}

// guardOf returns the command guard.yaml's acceptances a write returns,
// by "<scope> <value>", or nil when it doesn't write it.
func guardOf(t *testing.T, real []parser.File) map[string]guard.Acceptance {
	t.Helper()
	for _, f := range real {
		if f.Path != sharedCmd+"/guard.yaml" {
			continue
		}
		gf, err := guard.ParseFile(f.Data)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]guard.Acceptance{}
		for _, a := range gf.Accepted {
			out[a.Scope+" "+a.Value] = a
		}
		return out
	}
	return nil
}

// #673: one write carrying two software versions' acceptances keeps every
// version's, and a change for one version never changes another's.
func TestWritebackMergesAcceptancesOfEveryVersion(t *testing.T) {
	f := taggedFS(t)
	// 2.0 has an acceptance already, which a write of 1.0 and 1.1 keeps.
	before, err := library.Writeback(f, []parser.File{guardFile(t, shared20, acceptance("samples/lab-1.txt", "Gi0/9"))})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, before)

	write := []parser.File{
		guardFile(t, shared10, acceptance("samples/lab-1.txt", "Gi0/0")),
		guardFile(t, shared11, acceptance("samples/lab-1.txt", "Gi0/1")),
	}
	real, err := library.Writeback(f, write)
	if err != nil {
		t.Fatal(err)
	}
	got := guardOf(t, real)
	for _, k := range []string{"samples/1-0/lab-1.txt Gi0/0", "samples/1-1/lab-1.txt Gi0/1", "samples/2-0/lab-1.txt Gi0/9"} {
		if _, ok := got[k]; !ok {
			t.Errorf("guard.yaml lost %s: %v", k, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("guard.yaml = %v, want 3 acceptances", got)
	}
	// The same in the other order.
	rev, err := library.Writeback(f, []parser.File{write[1], write[0]})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(guardOf(t, rev), got) {
		t.Errorf("order matters: %v vs %v", guardOf(t, rev), got)
	}

	// Removing 1.0's own acceptance in a write with 1.1's leaves 1.1's
	// and 2.0's as they are.
	apply(f, real)
	real, err = library.Writeback(f, []parser.File{guardFile(t, shared10), guardFile(t, shared11, acceptance("samples/lab-1.txt", "Gi0/1"), acceptance("samples/lab-1.txt", "Gi0/2"))})
	if err != nil {
		t.Fatal(err)
	}
	got = guardOf(t, real)
	if want := []string{"samples/1-1/lab-1.txt Gi0/1", "samples/1-1/lab-1.txt Gi0/2", "samples/2-0/lab-1.txt Gi0/9"}; len(got) != len(want) {
		t.Errorf("guard.yaml = %v, want %v", got, want)
	} else {
		for _, k := range want {
			if _, ok := got[k]; !ok {
				t.Errorf("guard.yaml lost %s: %v", k, got)
			}
		}
	}

	// Two versions accepting the same value of a file they share, alike:
	// one acceptance, no command-wide confirmation.
	g := taggedFS(t)
	tmpl := acceptance("template.ttp", "Gi0/0")
	real, err = library.Writeback(g, []parser.File{guardFile(t, shared10, tmpl), guardFile(t, shared11, tmpl)})
	if err != nil {
		t.Fatal(err)
	}
	if got := guardOf(t, real); len(got) != 1 || got["templates/1.ttp Gi0/0"].Reason != tmpl.Reason {
		t.Errorf("guard.yaml = %v", got)
	}
}

// #673: two versions' acceptances of the same entry with different values
// are refused, naming both, instead of one being dropped.
func TestWritebackRefusesConflictingAcceptances(t *testing.T) {
	g := taggedFS(t)
	a := acceptance("template.ttp", "Gi0/0")
	b := a
	b.Reason = "a documentation port name"
	_, err := library.Writeback(g, []parser.File{guardFile(t, shared10, a), guardFile(t, shared11, b)})
	if err == nil {
		t.Fatal("two versions accepting the same entry differently: no error")
	}
	for _, s := range []string{sharedCmd + "/guard.yaml", shared10, shared11, "templates/1.ttp", `"Gi0/0"`} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the refusal doesn't name %s: %v", s, err)
		}
	}

	// One version changing an acceptance they share while another drops
	// it, or keeps it as it was, is a conflict; so is one removing it
	// while another keeps it (#702 review B2).
	apply(g, mustWriteback(t, g, []parser.File{guardFile(t, shared10, a), guardFile(t, shared11, a)}))
	for name, write := range map[string][]parser.File{
		"changed by 1.0, removed by 1.1": {guardFile(t, shared10, b), guardFile(t, shared11)},
		"changed by 1.0, kept by 1.1":    {guardFile(t, shared10, b), guardFile(t, shared11, a)},
		"removed by 1.0, kept by 1.1":    {guardFile(t, shared10), guardFile(t, shared11, a)},
	} {
		_, err := library.Writeback(g, write)
		if err == nil || !strings.Contains(err.Error(), shared10) || !strings.Contains(err.Error(), shared11) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Changed or removed alike by both versions that use it: written.
	if got := guardOf(t, mustWriteback(t, g, []parser.File{guardFile(t, shared10, b), guardFile(t, shared11, b)})); len(got) != 1 || got["templates/1.ttp Gi0/0"].Reason != b.Reason {
		t.Errorf("changed alike: %v", got)
	}
	if got := guardOf(t, mustWriteback(t, g, []parser.File{guardFile(t, shared10), guardFile(t, shared11)})); len(got) != 0 {
		t.Errorf("removed alike: %v", got)
	}
}

// encodeGuard is a command guard.yaml holding accs.
func encodeGuard(t *testing.T, accs ...guard.Acceptance) *fstest.MapFile {
	t.Helper()
	data, err := (&guard.GuardFile{FormatVersion: guard.FormatVersion, Accepted: accs}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	return &fstest.MapFile{Data: data}
}

// #702 review B2: removing or changing an acceptance other software
// versions use is held to the same check as adding one, versions the
// write doesn't name included.
func TestWritebackRemovingASharedAcceptance(t *testing.T) {
	ps := acceptance(guard.ScopeParser, "Gi0/0")
	cy := acceptance("command.yaml", "Gi0/0")
	view := acceptance("manifest.yaml", "Gi0/0")
	changed := view
	changed.Reason = "a documentation port name"
	for _, c := range []struct {
		name  string
		lib   guard.Acceptance
		write []parser.File
	}{
		{"scope parser, removed by 1.0, kept by 1.1", ps, []parser.File{guardFile(t, shared10), guardFile(t, shared11, ps)}},
		{"command.yaml, removed by 1.0, kept by 1.1", cy, []parser.File{guardFile(t, shared10), guardFile(t, shared11, view)}},
		{"command.yaml, changed by 1.0, kept by 1.1", cy, []parser.File{guardFile(t, shared10, changed), guardFile(t, shared11, view)}},
	} {
		f := taggedFS(t)
		f[sharedCmd+"/guard.yaml"] = encodeGuard(t, c.lib)
		_, err := library.Writeback(f, c.write)
		if err == nil || !strings.Contains(err.Error(), shared10) || !strings.Contains(err.Error(), shared11) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// One version alone: the others (not written) are reached, so it
	// needs the command-wide confirmation.
	for _, c := range []struct {
		name  string
		lib   guard.Acceptance
		write parser.File
	}{
		{"scope parser removed", ps, guardFile(t, shared10)},
		{"command.yaml removed", cy, guardFile(t, shared10)},
		{"command.yaml changed", cy, guardFile(t, shared10, changed)},
	} {
		f := taggedFS(t)
		f[sharedCmd+"/guard.yaml"] = encodeGuard(t, c.lib)
		_, err := library.Writeback(f, []parser.File{c.write})
		var cw *library.CommandWideError
		if !errors.As(err, &cw) || strings.Join(cw.Versions, " ") != shared11+" "+shared20 {
			t.Errorf("%s by 1.0 alone: %v", c.name, err)
			continue
		}
		real, err := library.Writeback(f, []parser.File{c.write}, library.WritebackOptions{CommandWide: cw.Versions})
		if err != nil {
			t.Errorf("%s by 1.0 alone, confirmed: %v", c.name, err)
			continue
		}
		got := guardOf(t, real)
		if c.write.Data != nil && strings.Contains(string(c.write.Data), changed.Reason) {
			if len(got) != 1 || got["command.yaml Gi0/0"].Reason != changed.Reason {
				t.Errorf("%s, confirmed: %v", c.name, got)
			}
		} else if len(got) != 0 {
			t.Errorf("%s, confirmed: %v", c.name, got)
		}
	}
	// Removed by every version: written.
	f := taggedFS(t)
	f[sharedCmd+"/guard.yaml"] = encodeGuard(t, cy)
	if got := guardOf(t, mustWriteback(t, f, []parser.File{guardFile(t, shared10), guardFile(t, shared11), guardFile(t, shared20)})); len(got) != 0 {
		t.Errorf("removed by every version: %v", got)
	}
}

// #702 review B1: a version that moves to a new template number doesn't
// remove the acceptance of the template other versions still use.
func TestWritebackNewNumberKeepsTheOldFilesAcceptance(t *testing.T) {
	f := taggedFS(t)
	f[sharedCmd+"/guard.yaml"] = encodeGuard(t, acceptance("templates/1.ttp", "Gi0/0"))
	old := string(f[sharedCmd+"/templates/1.ttp"].Data)
	edited := strings.Replace(old, "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	if edited == old {
		t.Fatal("the template has no {{ interface }}")
	}
	view := acceptance("template.ttp", "Gi0/0")
	alone := []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, guardFile(t, shared10, view)}
	for name, files := range map[string][]parser.File{
		"1.0 alone":   alone,
		"1.0 and 1.1": append(append([]parser.File{}, alone...), guardFile(t, shared11, view)),
	} {
		real, err := library.Writeback(f, files, library.WritebackOptions{NewNumber: true})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := guardOf(t, real)
		if _, ok := got["templates/1.ttp Gi0/0"]; !ok || len(got) != 2 {
			t.Errorf("%s: guard.yaml = %v, want templates/1.ttp's kept beside the new number's", name, got)
		}
	}
}

// #702 review: a timestamp is not a decision. Two versions differing only
// in accepted_at agree: the original's is kept when one kept it, else the
// earliest.
func TestWritebackAcceptedAtIsNoConflict(t *testing.T) {
	f := taggedFS(t)
	a := acceptance("template.ttp", "Gi0/0")
	late := a
	late.AcceptedAt = "2026-12-06T10:00:01Z"
	early := a
	// 10:00:00Z: earlier, though it sorts after late as a string.
	early.AcceptedAt = "2026-12-06T11:00:00+01:00"
	got := guardOf(t, mustWriteback(t, f, []parser.File{guardFile(t, shared10, late), guardFile(t, shared11, early)}))
	if len(got) != 1 || got["templates/1.ttp Gi0/0"].AcceptedAt != early.AcceptedAt {
		t.Errorf("new, at differs: %v", got)
	}
	// Kept by one with another time, changed only in time by the other:
	// the original's.
	f[sharedCmd+"/guard.yaml"] = encodeGuard(t, acceptance("templates/1.ttp", "Gi0/0"))
	got = guardOf(t, mustWriteback(t, f, []parser.File{guardFile(t, shared10, a), guardFile(t, shared11, early)}))
	if got != nil && (len(got) != 1 || got["templates/1.ttp Gi0/0"].AcceptedAt != a.AcceptedAt) {
		t.Errorf("kept, at differs: %v", got)
	}
	// A reason that differs is still a conflict.
	b := early
	b.Reason = "another reason"
	if _, err := library.Writeback(taggedFS(t), []parser.File{guardFile(t, shared10, late), guardFile(t, shared11, b)}); err == nil {
		t.Error("reasons differ: no error")
	}
}

// #702 review G: a write of the command's guard.yaml itself beside a
// version's guard.yaml is refused: one would silently replace the other.
func TestWritebackDirectCommandGuardBesideAVersions(t *testing.T) {
	f := taggedFS(t)
	direct := guardFile(t, sharedCmd, acceptance("samples/2-0/lab-1.txt", "Gi0/9"))
	_, err := library.Writeback(f, []parser.File{direct, guardFile(t, shared10, acceptance("samples/lab-1.txt", "Gi0/0"))})
	if err == nil || !strings.Contains(err.Error(), sharedCmd+"/guard.yaml") {
		t.Errorf("direct and a version's guard.yaml: %v", err)
	}
	if _, err := library.Writeback(f, []parser.File{direct}); err != nil {
		t.Errorf("direct alone: %v", err)
	}
}

func mustWriteback(t *testing.T, f fstest.MapFS, files []parser.File) []parser.File {
	t.Helper()
	real, err := library.Writeback(f, files)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// #702 re-review: a command guard.yaml that reads but doesn't parse is
// refused, naming it, never replaced (which lost every acceptance).
func TestWritebackRefusesAnUnparsableCommandGuard(t *testing.T) {
	a := acceptance("samples/2-0/lab-1.txt", "Gi0/0")
	ok := string(encodeGuard(t, a).Data)
	// The same entry twice, with another reason: the encoder refuses it,
	// so it is written by hand.
	_, entry, _ := strings.Cut(ok, "accepted:\n")
	dup := ok + strings.Replace(entry, "reason: "+a.Reason, "reason: another reason", 1)
	for name, data := range map[string]string{
		"duplicate entries": dup,
		"unknown kind":      strings.Replace(ok, "kind: hostname", "kind: no-such-kind", 1),
		"format_version 2":  strings.Replace(ok, "format_version: 1", "format_version: 2", 1),
	} {
		if data == ok {
			t.Fatalf("%s: the fixture didn't change", name)
		}
		f := taggedFS(t)
		f[sharedCmd+"/guard.yaml"] = &fstest.MapFile{Data: []byte(data)}
		real, err := library.Writeback(f, []parser.File{guardFile(t, shared20, acceptance("samples/lab-1.txt", "Gi0/5"))})
		if err == nil || !strings.Contains(err.Error(), sharedCmd+"/guard.yaml") {
			t.Errorf("%s: %v %v", name, err, guardOf(t, real))
		}
	}
}

// #702 re-review: a new software version never had the command's
// acceptances in its view, so writing its guard.yaml without them
// removes nothing.
func TestWritebackNewVersionRemovesNothing(t *testing.T) {
	f := taggedFS(t)
	f[sharedCmd+"/guard.yaml"] = encodeGuard(t, acceptance(guard.ScopeParser, "Gi0/0"), acceptance("command.yaml", "Gi0/0"))
	m, err := parser.ParseManifest(viewFile(f, shared20+"/manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m.SoftwareVersion = "3.0"
	m.Samples = nil
	data, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := "example-os/3-0/show-arp"
	real, err := library.Writeback(f, []parser.File{
		{Path: dir + "/manifest.yaml", Data: data},
		{Path: dir + "/template.ttp", Data: viewFile(f, shared20+"/template.ttp")},
		guardFile(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := guardOf(t, real); got != nil && len(got) != 2 {
		t.Errorf("guard.yaml = %v, want both kept", got)
	}
}

// #702 re-review: new acceptances are written in key order, whatever
// order they come in; a command-wide change says what it changes to.
func TestWritebackGuardOrderAndChangeMessage(t *testing.T) {
	f := taggedFS(t)
	x, y := acceptance("samples/lab-1.txt", "Gi0/1"), acceptance("samples/lab-1.txt", "Gi0/0")
	one := mustWriteback(t, f, []parser.File{guardFile(t, shared10, x, y)})
	two := mustWriteback(t, f, []parser.File{guardFile(t, shared10, y, x)})
	var b1, b2 string
	for _, r := range one {
		if r.Path == sharedCmd+"/guard.yaml" {
			b1 = string(r.Data)
		}
	}
	for _, r := range two {
		if r.Path == sharedCmd+"/guard.yaml" {
			b2 = string(r.Data)
		}
	}
	if b1 == "" || b1 != b2 {
		t.Errorf("order matters:\n%s\n%s", b1, b2)
	}

	g := taggedFS(t)
	g[sharedCmd+"/guard.yaml"] = encodeGuard(t, acceptance("command.yaml", "Gi0/0"))
	c := acceptance("manifest.yaml", "Gi0/0")
	c.Reason = "a documentation port name"
	_, err := library.Writeback(g, []parser.File{guardFile(t, shared10, c)})
	if err == nil || !strings.Contains(err.Error(), `reason "a documentation port name"`) {
		t.Errorf("a command-wide change doesn't say what it changes to: %v", err)
	}
}
