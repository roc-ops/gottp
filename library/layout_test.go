package library_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// sharedLibrary is a library arranged by command (ADR 0005) in which
// software versions 1.0 and 1.1 share template 1 and revision 1 of
// show-arp, and 2.0 has template 2 and revision 2.
const sharedLibrary = "testdata/shared-library"

const (
	sharedCmd = "example-os/commands/show-arp"
	shared10  = "example-os/1-0/show-arp"
	shared11  = "example-os/1-1/show-arp"
	shared20  = "example-os/2-0/show-arp"
)

func sharedFS(t *testing.T) fstest.MapFS {
	t.Helper()
	return dirFS(t, sharedLibrary)
}

// dirFS reads a library folder into memory.
func dirFS(t *testing.T, dir string) fstest.MapFS {
	t.Helper()
	src := os.DirFS(dir)
	f := fstest.MapFS{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, p)
		f[p] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// statuses is each checked parser's pass or fail, by id.
func statuses(res *library.TestResult) map[string]bool {
	out := map[string]bool{}
	for _, c := range res.Parsers {
		out[c.Parser.Path] = c.Passed
	}
	return out
}

// Two software versions sharing template 1 and revision 1, and a third on
// template 2 and revision 2, pass gottp test: each version's parser is put
// together from its own list.
func TestSharedTemplateAndRevisionPass(t *testing.T) {
	f := sharedFS(t)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Warnings) != 0 {
		t.Errorf("warnings: %v", lib.Warnings)
	}
	tmpl := map[string]string{}
	for _, p := range lib.Parsers {
		tmpl[p.Dir] = lib.RealPath(p.Dir + "/template.ttp")
		if got := lib.RealPath(p.Dir + "/schema.yang"); got == "" {
			t.Errorf("%s: no schema", p.Dir)
		}
	}
	want := map[string]string{shared10: sharedCmd + "/templates/1.ttp", shared11: sharedCmd + "/templates/1.ttp", shared20: sharedCmd + "/templates/2.ttp"}
	if !reflect.DeepEqual(tmpl, want) {
		t.Fatalf("templates: %v, want %v", tmpl, want)
	}
	res := runTests(t, f, nil)
	if !res.Passed || !reflect.DeepEqual(statuses(res), map[string]bool{shared10: true, shared11: true, shared20: true}) {
		t.Fatalf("test: %+v", res)
	}
}

// Each software version is checked against exactly its own list: pointing
// one version at the other template and revision fails that version alone.
func TestEachVersionIsCheckedAgainstItsOwnList(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, "example-os/versions/2-0.yaml", "    schema: 2\n    template: 2\n", "    schema: 1\n    template: 1\n")
	res := runTests(t, f, nil)
	if want := map[string]bool{shared10: true, shared11: true, shared20: false}; !reflect.DeepEqual(statuses(res), want) {
		t.Errorf("2.0 on template 1: %v, want %v", statuses(res), want)
	}

	f = sharedFS(t)
	replaceIn(f, "example-os/versions/1-1.yaml", "    schema: 1\n    template: 1\n", "    schema: 2\n    template: 2\n")
	res = runTests(t, f, nil)
	if want := map[string]bool{shared10: true, shared11: false, shared20: true}; !reflect.DeepEqual(statuses(res), want) {
		t.Errorf("1.1 on template 2: %v, want %v", statuses(res), want)
	}
}

// unknown may point at the same template and revision as a known version,
// and its samples are checked as its own parser.
func TestUnknownSharesATemplateWithAKnownVersion(t *testing.T) {
	f := sharedFS(t)
	f["example-os/versions/unknown.yaml"] = &fstest.MapFile{Data: []byte("software_version: unknown\ncommands:\n  show-arp:\n    template: 1\n    schema: 1\n")}
	f[sharedCmd+"/samples/unknown/lab-9.txt"] = f[sharedCmd+"/samples/1-1/lab-1.txt"]
	f[sharedCmd+"/expected/unknown/lab-9.json"] = f[sharedCmd+"/expected/1-1/lab-1.json"]
	replaceIn(f, sharedCmd+"/command.yaml", "  2-0:\n", "  unknown:\n    lab-9:\n      software_version: unknown\n      version_source: unknown\n  2-0:\n")
	res := runTests(t, f, nil)
	want := map[string]bool{shared10: true, shared11: true, shared20: true, "example-os/unknown/show-arp": true}
	if !res.Passed || !reflect.DeepEqual(statuses(res), want) {
		t.Fatalf("test: %v %+v", statuses(res), res.Problems)
	}
	for _, c := range res.Parsers {
		if c.Parser.Path == "example-os/unknown/show-arp" && (len(c.Samples) != 1 || c.Samples[0].Sample != "lab-9" || c.Parser.SoftwareVersion != "unknown") {
			t.Errorf("unknown's parser: %+v", c)
		}
	}
}

// Each load error refuses the library with exactly this message.
func TestLayoutLoadErrors(t *testing.T) {
	published := func(f fstest.MapFS, sum string) {
		f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("revisions:\n  1:\n    date: \"2026-12-01\"\n    sha256: " + sum + "\n")}
	}
	cases := []struct {
		name string
		edit func(fstest.MapFS)
		want []string // "path: message"
	}{
		{"a sample's folder disagrees with its software version", func(f fstest.MapFS) {
			replaceIn(f, sharedCmd+"/command.yaml", "      software_version: \"1.0\"\n", "      software_version: \"1.1\"\n")
		}, []string{sharedCmd + `/command.yaml: samples.1-0.lab-1: the sample's folder 1-0 disagrees with its software_version "1.1", which cleans to "1-1"`}},
		{"samples for a software version with no version list", func(f fstest.MapFS) {
			delete(f, "example-os/versions/1-1.yaml")
		}, []string{sharedCmd + "/samples/1-1: show-arp has samples for software version 1-1, but there is no version list example-os/versions/1-1.yaml to name a template for them"}},
		{"samples for a software version whose list names no template for the command", func(f fstest.MapFS) {
			f["example-os/versions/1-1.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"1.1\"\n")}
		}, []string{sharedCmd + "/samples/1-1: show-arp has samples for software version 1-1, but example-os/versions/1-1.yaml names no template for show-arp"}},
		{"a list names a template that doesn't exist", func(f fstest.MapFS) {
			replaceIn(f, "example-os/versions/1-1.yaml", "template: 1", "template: 7")
		}, []string{"example-os/versions/1-1.yaml: commands.show-arp.template: template 7 doesn't exist (example-os/commands/show-arp/templates/7.ttp not found)"}},
		{"a list names a revision that doesn't exist", func(f fstest.MapFS) {
			replaceIn(f, "example-os/versions/1-1.yaml", "schema: 1", "schema: 9")
		}, []string{
			"example-os/versions/1-1.yaml: commands.show-arp: template 1 fills schema revision 1 (templates.yaml), but this list names schema revision 9",
			"example-os/versions/1-1.yaml: commands.show-arp.schema: revision 9 doesn't exist (example-os/commands/show-arp/schema/9.yang not found)",
		}},
		{"templates.yaml names a revision that doesn't exist", func(f fstest.MapFS) {
			replaceIn(f, sharedCmd+"/templates.yaml", "    schema: 2\n", "    schema: 5\n")
		}, []string{sharedCmd + "/templates.yaml: templates.2.schema: revision 5 doesn't exist (example-os/commands/show-arp/schema/5.yang not found)"}},
		{"a published revision changed", func(f fstest.MapFS) {
			published(f, strings.Repeat("ab", 32))
		}, []string{sharedCmd + "/schema/1.yang: revision 1 was published on 2026-12-01 and has changed since (its sha256 no longer matches schema.yaml): a published revision never changes. Save the change as revision 3 (schema/3.yang) and point the version lists that need it there"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := sharedFS(t)
			c.edit(f)
			_, err := library.Load(f)
			var le *parser.LoadError
			if !errors.As(err, &le) {
				t.Fatalf("want a load error, got %v", err)
			}
			var got []string
			for _, p := range le.Problems {
				got = append(got, p.Path+": "+p.Message)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}

	// The revision as published loads.
	f := sharedFS(t)
	sum := sha256.Sum256(f[sharedCmd+"/schema/1.yang"].Data)
	published(f, hex.EncodeToString(sum[:]))
	if _, err := library.Load(f); err != nil {
		t.Errorf("an unchanged published revision: %v", err)
	}
}

// A revision with no samples is a warning, not a problem: the library
// loads, and the test run reports it without failing.
func TestRevisionWithNoSamplesWarns(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/schema/3.yang"] = f[sharedCmd+"/schema/2.yang"]
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []parser.Problem{{Path: sharedCmd + "/schema/3.yang", Message: "revision 3 has no samples: no software version whose list names it has a sample of show-arp"}}
	if !reflect.DeepEqual(lib.Warnings, want) {
		t.Errorf("warnings %v, want %v", lib.Warnings, want)
	}
	res := runTests(t, f, nil)
	if !res.Passed || !reflect.DeepEqual(res.Warnings, want) {
		t.Errorf("test: passed %v, warnings %v", res.Passed, res.Warnings)
	}
	// A load warning is counted apart from the parsers' gate 1 warnings,
	// and the run passed with warnings.
	if res.Summary.LibraryWarnings != 1 || res.Summary.ParserWarnings != 0 || res.Summary.ParsersPassedWithWarnings != 0 || !res.PassedWithWarnings() {
		t.Errorf("counts: summary %+v, passed_with_warnings %v", res.Summary, res.PassedWithWarnings())
	}
}

// A sample's hardware is in the runner's JSON, and changes no result but
// the library digest.
func TestHardwareIsInformationOnly(t *testing.T) {
	f := sharedFS(t)
	res := runTests(t, f, nil)
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"hardware":"EX-9000-48"`); n != 3 {
		t.Errorf("hardware appears %d times in the JSON, want once per sample:\n%s", n, b)
	}

	g := sharedFS(t)
	for _, from := range []string{"      hardware: EX-9000-48\n"} {
		s := strings.ReplaceAll(string(g[sharedCmd+"/command.yaml"].Data), from, "      hardware: Other-Model 7\n")
		g[sharedCmd+"/command.yaml"] = &fstest.MapFile{Data: []byte(s)}
	}
	other := runTests(t, g, nil)
	if res.LibraryDigest == other.LibraryDigest {
		t.Error("the hardware doesn't change the library digest")
	}
	strip := func(r *library.TestResult) string {
		b, _ := json.Marshal(r)
		s := regexp.MustCompile(`"library_digest":"[^"]*"`).ReplaceAllString(string(b), "")
		return regexp.MustCompile(`"hardware":"[^"]*",?`).ReplaceAllString(s, "")
	}
	if strip(res) != strip(other) {
		t.Errorf("the hardware changed a result:\n%s\n%s", strip(res), strip(other))
	}
	for _, c := range res.Parsers {
		for _, r := range c.Reports {
			if r.Fingerprint != "" {
				t.Errorf("unexpected failure report %+v", r)
			}
		}
	}
}

// The library digest and the zip of a library arranged by command are
// deterministic.
func TestLayoutDigestAndZipAreDeterministic(t *testing.T) {
	a, b := digest(t, sharedFS(t)), digest(t, sharedFS(t))
	if a != b {
		t.Fatalf("digests differ: %s %s", a, b)
	}
	za, err := library.ExportZip(sharedFS(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	zb, err := library.ExportZip(sharedFS(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(za.Zip, zb.Zip) || za.Digest != a {
		t.Errorf("zips differ, or the zip's digest %s isn't the library's %s", za.Digest, a)
	}
	back, err := library.ReadZip(za.Zip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := library.Test(back, nil); err != nil || !res.Passed {
		t.Errorf("the zip read back doesn't pass: %v %+v", err, res)
	}
}

// A write to one software version's parser never changes a template or
// revision another version shares: it gets one of its own.
func TestWritebackNeverChangesASharedTemplateForOthers(t *testing.T) {
	// A change of 1.1's template that passes for 1.0 too is made in place
	// (#660, the shared-change rule: sharedchange_test.go has the
	// refusals). An in-memory mapping, which checks nobody, gives 1.1 its
	// own copy and leaves 1.0 as it is.
	f := sharedFS(t)
	edited := strings.Replace(string(viewFile(f, shared11+"/template.ttp")), "{{ interface }}", "{{ interface | WORD }}", 1)
	real, err := library.Writeback(f, []parser.File{{Path: shared11 + "/template.ttp", Data: []byte(edited)}}, library.WritebackOptions{InMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range real {
		paths = append(paths, r.Path)
	}
	want := []string{sharedCmd + "/templates/3.ttp", sharedCmd + "/templates.yaml", "example-os/versions/1-1.yaml"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("writes %v, want %v", paths, want)
	}
	placeView(f, parser.File{Path: shared11 + "/template.ttp", Data: []byte(edited)})
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.RealPath(shared10 + "/template.ttp"); got != sharedCmd+"/templates/1.ttp" {
		t.Errorf("1.0's template moved to %s", got)
	}
	if got := lib.RealPath(shared11 + "/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
		t.Errorf("1.1's template is %s", got)
	}
	real, err = library.Writeback(sharedFS(t), []parser.File{{Path: shared11 + "/template.ttp", Data: []byte(edited)}})
	if err != nil || len(real) != 1 || real[0].Path != sharedCmd+"/templates/1.ttp" {
		t.Errorf("saved: %v %v", real, err)
	}

	// The same change for every version that shares it is made in place.
	g := sharedFS(t)
	real, err = library.Writeback(g, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, {Path: shared11 + "/template.ttp", Data: []byte(edited)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(real) != 1 || real[0].Path != sharedCmd+"/templates/1.ttp" {
		t.Errorf("a change for all its users: %v", real)
	}

	// A published revision is never written: the change gets a new number.
	h := sharedFS(t)
	sum := sha256.Sum256(h[sharedCmd+"/schema/2.yang"].Data)
	h[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("revisions:\n  2:\n    date: \"2026-12-01\"\n    sha256: " + hex.EncodeToString(sum[:]) + "\n")}
	changed := strings.Replace(string(viewFile(h, shared20+"/schema.yang")), "\n  revision ", "\n  description \"ARP entries\";\n\n  revision ", 1)
	real, err = library.Writeback(h, []parser.File{{Path: shared20 + "/schema.yang", Data: []byte(changed)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range real {
		if r.Path == sharedCmd+"/schema/2.yang" {
			t.Fatalf("wrote the published revision")
		}
	}
	if real[0].Path != sharedCmd+"/schema/3.yang" {
		t.Errorf("writes %v", real)
	}
}
