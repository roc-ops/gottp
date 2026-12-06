package library_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// The runner's fixtures: a small library of invented parsers over
// documentation-range addresses.

const runnerTemplate = "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"

const (
	runnerSample   = "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n"
	runnerApproved = `[{"interface":[{"ip":"192.0.2.1","name":"Gi0/0","status":"up"},{"ip":"198.51.100.2","name":"Gi0/1","status":"down"}]}]`
	runnerStale    = `[{"interface":[{"ip":"192.0.2.1","name":"Gi0/0","status":"down"},{"ip":"198.51.100.2","name":"Gi0/1","status":"down"}]}]`
)

type runnerParser struct {
	dir                          string
	platform, version, cmd, stem string
	stamp                        string            // provenance.gottp_version; "" for none
	samples                      map[string]string // name → approved output; "" for unapproved
}

func addRunnerParser(f fstest.MapFS, p runnerParser) {
	m := "format_version: 1\nplatform: " + p.platform + "\nsoftware_version: " + q(p.version) +
		"\ncommand: " + p.cmd + "\ncommand_stem: " + p.stem + "\nprovenance:\n  generator: human\n"
	if p.stamp != "" {
		m += "  gottp_version: " + p.stamp + "\n"
	}
	if len(p.samples) > 0 {
		m += "samples:\n"
	}
	var files []parser.File
	for _, name := range sortedKeys(p.samples) {
		m += "  " + name + ":\n    software_version: " + q(p.version) + "\n    version_source: asserted\n"
		files = append(files, parser.File{Path: p.dir + "/samples/" + name + ".txt", Data: []byte(runnerSample)})
		if out := p.samples[name]; out != "" {
			files = append(files, parser.File{Path: p.dir + "/expected/" + name + ".json", Data: []byte(out + "\n")})
		}
	}
	files = append(files, parser.File{Path: p.dir + "/manifest.yaml", Data: []byte(m)}, parser.File{Path: p.dir + "/template.ttp", Data: []byte(runnerTemplate)})
	placeView(f, files...)
}

func sortedKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

const (
	pInterfaces = "example-os/1-2-3-a/show-interfaces-brief"
	pIPInt      = "example-os/1-2-3-a/show-ip-interface"
	pOther      = "example-os/2-0/show-interfaces-brief"
	pArp        = "other-os/9-0/show-arp"
)

// runnerLibrary has four parsers on two platforms: three pass, and the
// caller breaks or changes them as a test needs.
func runnerLibrary() fstest.MapFS {
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
		"other-os/platform.yaml":   {Data: []byte("platform: Other-OS\n")},
	}
	addRunnerParser(f, runnerParser{pInterfaces, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "v0.4.0", map[string]string{"edge-1": runnerApproved, "edge-2": runnerApproved}})
	addRunnerParser(f, runnerParser{pIPInt, "Example OS", "1.2(3)A", "show ip interface", "show-ip-interface", "v0.4.0", map[string]string{"core-1": runnerApproved}})
	addRunnerParser(f, runnerParser{pOther, "Example OS", "2.0", "show interfaces brief", "show-interfaces-brief", "v0.4.0", map[string]string{"edge-1": runnerApproved}})
	addRunnerParser(f, runnerParser{pArp, "Other-OS", "9.0", "show arp", "show-arp", "v0.4.0", map[string]string{"edge-1": runnerApproved}})
	return f
}

var testSchemaOnce struct {
	sync.Once
	s   *jsonschema.Schema
	err error
}

// runTests runs the runner and validates its result's JSON against the
// published result schema, as every result the tests get must.
func runTests(t *testing.T, f fstest.MapFS, opts *library.TestOptions) *library.TestResult {
	t.Helper()
	res, err := library.Test(f, opts)
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	checkTestResultJSON(t, res)
	return res
}

func checkTestResultJSON(t *testing.T, res *library.TestResult) {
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
		t.Fatalf("test result doesn't fit the published result schema: %v\n%s", err, b)
	}
	// Each check result and failure report inside it is a result document
	// of its own, and must fit the schema on its own too.
	for _, c := range res.Parsers {
		cb, _ := json.Marshal(c)
		var cdoc any
		json.Unmarshal(cb, &cdoc)
		if err := testSchemaOnce.s.Validate(cdoc); err != nil {
			t.Fatalf("check result %s doesn't fit the schema: %v", c.Parser.Path, err)
		}
	}
}

func checkFor(t *testing.T, res *library.TestResult, path string) *parser.CheckResult {
	t.Helper()
	for i := range res.Parsers {
		if res.Parsers[i].Parser.Path == path {
			return &res.Parsers[i]
		}
	}
	t.Fatalf("no check result for %s", path)
	return nil
}

func paths(res *library.TestResult) []string {
	var out []string
	for _, c := range res.Parsers {
		out = append(out, c.Parser.Path)
	}
	return out
}

func TestRunnerPass(t *testing.T) {
	f := runnerLibrary()
	res := runTests(t, f, nil)
	if !res.Passed || res.Kind != library.KindTest || res.FormatVersion != parser.ResultFormatVersion {
		t.Fatalf("want a passing test result, got %+v", res)
	}
	digest, _ := library.Digest(f)
	if res.LibraryID != "5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69" || res.LibraryDigest != digest {
		t.Errorf("library id/digest = %q %q, want the library's and %q", res.LibraryID, res.LibraryDigest, digest)
	}
	if want := []string{pInterfaces, pIPInt, pOther, pArp}; !reflect.DeepEqual(paths(res), want) {
		t.Errorf("parsers = %v, want %v (sorted)", paths(res), want)
	}
	want := library.TestSummary{Parsers: 4, ParsersPassed: 4, Samples: 5, SamplesPassed: 5}
	if res.Summary != want {
		t.Errorf("summary = %+v, want %+v", res.Summary, want)
	}
	for _, c := range res.Parsers {
		if c.LibraryID != res.LibraryID || c.LibraryDigest != digest {
			t.Errorf("%s: check result should carry the library id and digest, got %q %q", c.Parser.Path, c.LibraryID, c.LibraryDigest)
		}
	}
	if len(res.Problems) != 0 || len(res.Information) != 0 {
		t.Errorf("problems %v, information %v: want none", res.Problems, res.Information)
	}
}

func TestRunnerFail(t *testing.T) {
	f := runnerLibrary()
	placeView(f, parser.File{Path: pIPInt + "/expected/core-1.json", Data: []byte(runnerStale)})
	res := runTests(t, f, nil)
	if res.Passed {
		t.Fatal("a changed output must fail the run")
	}
	c := checkFor(t, res, pIPInt)
	if c.Passed || c.Samples[0].Status != parser.StatusFail {
		t.Fatalf("want %s failing, got %+v", pIPInt, c)
	}
	f0 := c.Samples[0].Compare.Failures[0]
	if f0.Rule != parser.RuleOutputMismatch || f0.Differences[0].Path != "/0/interface/0/status" {
		t.Errorf("want an output-mismatch at /0/interface/0/status, got %+v", f0)
	}
	if len(c.Reports) != 1 || c.Reports[0].LibraryID != res.LibraryID || c.Reports[0].LibraryDigest != res.LibraryDigest {
		t.Errorf("the failure report should name the library it came from, got %+v", c.Reports)
	}
	want := library.TestSummary{Parsers: 4, ParsersPassed: 3, ParsersFailed: 1, Samples: 5, SamplesPassed: 4, SamplesFailed: 1}
	if res.Summary != want {
		t.Errorf("summary = %+v, want %+v", res.Summary, want)
	}
	// The other parsers are unaffected.
	if !checkFor(t, res, pArp).Passed {
		t.Error("a failing parser must not fail another")
	}
}

func TestRunnerUnapproved(t *testing.T) {
	f := runnerLibrary()
	delete(f, realPath(f, pInterfaces+"/expected/edge-2.json"))
	res := runTests(t, f, nil)
	if res.Passed {
		t.Fatal("an unapproved sample counts as a failure")
	}
	c := checkFor(t, res, pInterfaces)
	if c.Samples[1].Sample != "edge-2" || c.Samples[1].Status != parser.StatusUnapproved {
		t.Fatalf("want edge-2 unapproved, got %+v", c.Samples)
	}
	// Shown apart from failures: counted on its own, not as a failed
	// sample, and with no failure report.
	want := library.TestSummary{Parsers: 4, ParsersPassed: 3, ParsersFailed: 1, Samples: 5, SamplesPassed: 4, SamplesUnapproved: 1}
	if res.Summary != want {
		t.Errorf("summary = %+v, want %+v", res.Summary, want)
	}
	if len(c.Reports) != 0 {
		t.Errorf("an unapproved sample with no failure has no failure report, got %d", len(c.Reports))
	}
}

func TestRunnerStampIsInformation(t *testing.T) {
	f := runnerLibrary()
	replaceInView(f, pArp+"/manifest.yaml", "gottp_version: v0.4.0", "gottp_version: v0.3.0")
	replaceInView(f, pOther+"/manifest.yaml", "  gottp_version: v0.4.0\n", "")
	res := runTests(t, f, &library.TestOptions{GottpVersion: "v0.4.0"})
	if !res.Passed {
		t.Fatalf("a stamp from another gottp version is information, not a failure: %+v", res)
	}
	if res.GottpVersion != "v0.4.0" {
		t.Errorf("gottp_version = %q", res.GottpVersion)
	}
	// pOther shares its template with pInterfaces, and a stamp is the
	// template's provenance: unstamping one unstamps both.
	if len(res.Information) != 3 {
		t.Fatalf("information = %+v", res.Information)
	}
	want := []library.Information{
		{Kind: library.InfoStamp, Parser: pInterfaces, Message: res.Information[0].Message, GottpVersion: "v0.4.0"},
		{Kind: library.InfoStamp, Parser: pOther, Message: res.Information[1].Message, GottpVersion: "v0.4.0"},
		{Kind: library.InfoStamp, Parser: pArp, Message: res.Information[2].Message, Stamp: "v0.3.0", GottpVersion: "v0.4.0"},
	}
	if !reflect.DeepEqual(res.Information, want) {
		t.Fatalf("information = %+v\nwant %+v", res.Information, want)
	}
	if !strings.Contains(res.Information[2].Message, "v0.3.0") || !strings.Contains(res.Information[0].Message, "not stamped") {
		t.Errorf("messages should say what the stamp is: %+v", res.Information)
	}
	if res.Summary.Information != 3 {
		t.Errorf("summary.information = %d, want 3", res.Summary.Information)
	}
	// Without a gottp version to compare with, stamps aren't compared.
	if res := runTests(t, f, nil); len(res.Information) != 0 {
		t.Errorf("no GottpVersion: want no information, got %+v", res.Information)
	}
}

func TestRunnerPathSelection(t *testing.T) {
	f := runnerLibrary()
	cases := map[string]struct {
		paths []string
		want  []string
	}{
		"platform":             {[]string{"other-os"}, []string{pArp}},
		"software version":     {[]string{"example-os/1-2-3-a"}, []string{pInterfaces, pIPInt}},
		"parser":               {[]string{pOther}, []string{pOther}},
		"several, overlapping": {[]string{pArp, "example-os/1-2-3-a", pIPInt}, []string{pInterfaces, pIPInt, pArp}},
		"whole library":        {nil, []string{pInterfaces, pIPInt, pOther, pArp}},
	}
	for name, tc := range cases {
		res := runTests(t, f, &library.TestOptions{Paths: tc.paths})
		if !reflect.DeepEqual(paths(res), tc.want) {
			t.Errorf("%s: parsers = %v, want %v", name, paths(res), tc.want)
		}
		if len(tc.paths) > 0 && len(res.Paths) != len(tc.paths) {
			t.Errorf("%s: result paths = %v", name, res.Paths)
		}
	}
	// A path that isn't in the library, or isn't a library path, is a
	// broken invocation.
	for _, bad := range []string{"no-such-os", "example-os/9-9", pIPInt + "x", pIPInt + "/samples/core-1", "../x", "/abs", "", "Example OS", "example-os//1-2-3-a"} {
		_, err := library.Test(f, &library.TestOptions{Paths: []string{bad}})
		var pe *library.PathError
		if !errors.As(err, &pe) {
			t.Errorf("%q: want a *library.PathError, got %v", bad, err)
		}
	}
}

// A broken parser beside good ones: the run reports the problem, and the
// good parsers are still checked.
func TestRunnerBrokenParserBesideGoodOnes(t *testing.T) {
	f := runnerLibrary()
	f["example-os/commands/show-ip-interface/stray.bin"] = &fstest.MapFile{Data: []byte("x")}
	replaceIn(f, "other-os/commands/show-arp/command.yaml", "command: show arp", "comand: show arp")
	res := runTests(t, f, nil)
	if res.Passed {
		t.Fatal("a broken library doesn't pass")
	}
	if len(res.Problems) != 2 || res.Problems[0].Path != "example-os/commands/show-ip-interface/stray.bin" || res.Problems[1].Path != "other-os/commands/show-arp/command.yaml" {
		t.Fatalf("problems = %+v", res.Problems)
	}
	if want := []string{pInterfaces, pOther}; !reflect.DeepEqual(paths(res), want) {
		t.Errorf("checked %v, want the good parsers %v", paths(res), want)
	}
	for _, c := range res.Parsers {
		if !c.Passed {
			t.Errorf("%s should still pass", c.Parser.Path)
		}
	}
	if res.Summary.Problems != 2 || res.Summary.Parsers != 2 {
		t.Errorf("summary = %+v", res.Summary)
	}
	// Selecting a folder that holds only the broken parser is not an
	// invocation error: the folder is there, and the problem is reported.
	res = runTests(t, f, &library.TestOptions{Paths: []string{pIPInt}})
	if len(res.Parsers) != 0 || len(res.Problems) == 0 {
		t.Errorf("selecting the broken parser: %+v", res)
	}
}

// A broken library.yaml leaves no library id, but every parser is still
// checked.
func TestRunnerBrokenLibraryFile(t *testing.T) {
	f := runnerLibrary()
	f["library.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nname: x\n")}
	res := runTests(t, f, nil)
	if res.LibraryID != "" || len(res.Problems) != 1 || res.Problems[0].Path != "library.yaml" || len(res.Parsers) != 4 {
		t.Fatalf("got id %q, problems %+v, %d parsers", res.LibraryID, res.Problems, len(res.Parsers))
	}
	if res.LibraryDigest == "" {
		t.Error("the digest covers the files as they are, broken or not")
	}
}

// Results come out in one fixed, sorted order whatever the parallelism.
func TestRunnerOrderIsStableUnderParallelism(t *testing.T) {
	f := runnerLibrary()
	// More parsers than workers, some failing, so scheduling varies.
	for i := 0; i < 12; i++ {
		stem := "show-x" + string(rune('a'+i))
		addRunnerParser(f, runnerParser{"other-os/9-0/" + stem, "Other-OS", "9.0", "show x" + string(rune('a'+i)), stem, "v0.4.0", map[string]string{"edge-1": runnerApproved, "edge-2": ""}})
	}
	placeView(f, parser.File{Path: pIPInt + "/expected/core-1.json", Data: []byte(runnerStale)})
	var first []byte
	for i, par := range []int{1, 8, 3, 16, 8, 8, 2, 0} {
		res := runTests(t, f, &library.TestOptions{Parallelism: par, GottpVersion: "v0.5.0"})
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = b
			continue
		}
		if !bytes.Equal(b, first) {
			t.Fatalf("parallelism %d gave a different result from parallelism 1", par)
		}
	}
}

// Paths that match no parser check nothing, and a run that checks nothing
// it was asked to check fails. A whole library with no parsers, and no
// paths given, still passes.
func TestRunnerSelectionMatchingNothingFails(t *testing.T) {
	f := runnerLibrary()
	f["empty-os/platform.yaml"] = &fstest.MapFile{Data: []byte("platform: Empty OS\n")}
	f["example-os/versions/3-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"3.0\"\n")}
	for _, sel := range [][]string{{"empty-os"}, {"example-os/3-0"}, {"empty-os", "example-os/3-0"}} {
		res := runTests(t, f, &library.TestOptions{Paths: sel})
		if res.Passed || !res.SelectionEmpty || len(res.Parsers) != 0 || len(res.Problems) != 0 {
			t.Errorf("%v: want a failed run with selection_empty and no problems, got passed=%v selection_empty=%v %+v",
				sel, res.Passed, res.SelectionEmpty, res)
		}
	}
	// One path matching a parser is enough.
	res := runTests(t, f, &library.TestOptions{Paths: []string{"empty-os", pArp}})
	if !res.Passed || res.SelectionEmpty || len(res.Parsers) != 1 {
		t.Errorf("a path matching a parser: got passed=%v selection_empty=%v", res.Passed, res.SelectionEmpty)
	}
	// The whole library is never an empty selection, even with no parsers.
	empty := fstest.MapFS{"library.yaml": {Data: []byte(libraryYAML)}}
	if res := runTests(t, empty, nil); !res.Passed || res.SelectionEmpty {
		t.Errorf("a library with no parsers: got passed=%v selection_empty=%v", res.Passed, res.SelectionEmpty)
	}
	if res := runTests(t, f, nil); !res.Passed || res.SelectionEmpty {
		t.Errorf("whole library: got passed=%v selection_empty=%v", res.Passed, res.SelectionEmpty)
	}
}

// Parsers under a broken platform.yaml are still checked: every parser that
// can be loaded is. The library is still broken.
func TestRunnerBrokenPlatformStillChecksItsParsers(t *testing.T) {
	for name, cfg := range map[string]*fstest.MapFile{
		"wrong platform": {Data: []byte("platform: Wrong\n")},
		"invalid":        {Data: []byte("platfrom: Other-OS\n")},
		"missing":        nil,
	} {
		f := runnerLibrary()
		if cfg == nil {
			delete(f, "other-os/platform.yaml")
		} else {
			f["other-os/platform.yaml"] = cfg
		}
		res := runTests(t, f, nil)
		if res.Passed || len(res.Problems) != 1 || res.Problems[0].Path != "other-os/platform.yaml" {
			t.Errorf("%s: want one problem on other-os/platform.yaml, got %+v", name, res.Problems)
		}
		if want := []string{pInterfaces, pIPInt, pOther, pArp}; !reflect.DeepEqual(paths(res), want) {
			t.Errorf("%s: checked %v, want %v", name, paths(res), want)
		}
		if res.Summary.Parsers != 4 || res.Summary.ParsersPassed != 4 {
			t.Errorf("%s: summary = %+v", name, res.Summary)
		}
		// Selecting it checks it too, and isn't an empty selection.
		res = runTests(t, f, &library.TestOptions{Paths: []string{"other-os"}})
		if res.SelectionEmpty || !reflect.DeepEqual(paths(res), []string{pArp}) {
			t.Errorf("%s: selecting other-os checked %v", name, paths(res))
		}
	}
}

// openCounter counts how often each regular file is opened.
type openCounter struct {
	fs.FS
	mu sync.Mutex
	n  map[string]int
}

func (c *openCounter) Open(name string) (fs.File, error) {
	f, err := c.FS.Open(name)
	if err == nil {
		if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
			c.mu.Lock()
			c.n[name]++
			c.mu.Unlock()
		}
	}
	return f, err
}

// The digest is of the very bytes the checks read: each file is read once.
func TestRunnerReadsEachFileOnce(t *testing.T) {
	f := runnerLibrary()
	c := &openCounter{FS: f, n: map[string]int{}}
	res, err := library.Test(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	if res.LibraryDigest != want || !res.Passed {
		t.Fatalf("digest %s, want %s; passed %v", res.LibraryDigest, want, res.Passed)
	}
	for name, n := range c.n {
		if n != 1 {
			t.Errorf("%s read %d times", name, n)
		}
	}
	if len(c.n) != len(f) {
		t.Errorf("read %d files, the library has %d", len(c.n), len(f))
	}
}

// A path error names the path as given and shows the expected form once.
func TestRunnerPathErrorMessage(t *testing.T) {
	const hint = "<platform>[/<software_version>[/<command_stem>]]"
	for _, bad := range []string{"no-such-os", "./x", "Example OS", "a/b/c/d", ""} {
		_, err := library.Test(runnerLibrary(), &library.TestOptions{Paths: []string{bad}})
		var pe *library.PathError
		if !errors.As(err, &pe) || pe.Path != bad {
			t.Fatalf("%q: got %v", bad, err)
		}
		if msg := err.Error(); strings.Count(msg, hint) != 1 || !strings.HasPrefix(msg, strconv.Quote(bad)) {
			t.Errorf("%q: message %q", bad, msg)
		}
	}
}

// A parser whose template a model made and no person has approved is
// unapproved: never pass or fail, whatever its samples do.
func TestRunnerModelMadeUnapproved(t *testing.T) {
	for _, tc := range []struct {
		name, provenance string
		stale            bool
	}{
		{"model, passing samples", "  generator: model\n  model_id: example-model\n  allowlist_version: 2\n", false},
		{"hybrid, failing sample", "  generator: hybrid\n  model_id: example-model\n  allowlist_version: 2\n", true},
		// Every generated template needs a person's approval: the approved
		// outputs from the earlier template never make a heuristic one pass.
		{"heuristic, passing samples", "  generator: heuristic\n  generator_version: generate-core/1\n  allowlist_version: 2\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := runnerLibrary()
			replaceInView(f, pArp+"/manifest.yaml", "  generator: human\n  gottp_version: v0.4.0\n", tc.provenance)
			if tc.stale {
				placeView(f, parser.File{Path: pArp + "/expected/edge-1.json", Data: []byte(runnerStale + "\n")})
			}
			res := runTests(t, f, nil)
			c := checkFor(t, res, pArp)
			if !c.Unapproved || c.Passed {
				t.Fatalf("want %s unapproved and not passed, got %+v", pArp, c)
			}
			for _, s := range c.Samples {
				if s.Status != parser.StatusUnapproved {
					t.Errorf("sample %s: status %q, want unapproved (no pass or fail)", s.Sample, s.Status)
				}
			}
			if len(c.Reports) != 0 {
				t.Errorf("an unapproved parser has no failure report, got %d", len(c.Reports))
			}
			want := library.TestSummary{Parsers: 4, ParsersPassed: 3, ParsersUnapproved: 1, Samples: 5, SamplesPassed: 4, SamplesUnapproved: 1}
			if res.Summary != want {
				t.Errorf("summary = %+v, want %+v", res.Summary, want)
			}
			if res.Passed {
				t.Error("an unapproved parser fails the run, as an unapproved sample does")
			}
		})
	}
}

func TestModelMadeUnapproved(t *testing.T) {
	for _, tc := range []struct {
		pv   parser.Provenance
		want bool
	}{
		{parser.Provenance{Generator: parser.GeneratorModel}, true},
		{parser.Provenance{Generator: parser.GeneratorHybrid}, true},
		{parser.Provenance{Generator: parser.GeneratorModel, HumanEdited: true}, false},
		{parser.Provenance{Generator: parser.GeneratorModel, Accepted: "2026-12-03T10:00:00Z"}, false},
		{parser.Provenance{Generator: parser.GeneratorHuman}, false},
		{parser.Provenance{Generator: parser.GeneratorHeuristic}, true},
		{parser.Provenance{Generator: parser.GeneratorHeuristic, HumanEdited: true}, false},
		{parser.Provenance{Generator: parser.GeneratorHeuristic, Accepted: "2026-12-03T10:00:00Z"}, false},
		// An empty generator counts as generated, the safest reading.
		{parser.Provenance{}, true},
	} {
		if got := library.ModelMadeUnapproved(parser.Manifest{Provenance: tc.pv}); got != tc.want {
			t.Errorf("%+v: got %v, want %v", tc.pv, got, tc.want)
		}
	}
	// A person's approval makes it approved.
	f := runnerLibrary()
	replaceInView(f, pArp+"/manifest.yaml", "  generator: human\n", "  generator: model\n  model_id: example-model\n  allowlist_version: 2\n  accepted: \"2026-12-03T10:00:00Z\"\n")
	if c := checkFor(t, runTests(t, f, nil), pArp); c.Unapproved || !c.Passed {
		t.Errorf("an approved model-made parser passes, got %+v", c)
	}
}

// TestOptions.SkipUnapproved reports a model-made, unapproved parser from
// its manifest alone: the same status and counts, without running its
// template.
func TestRunnerSkipUnapproved(t *testing.T) {
	f := runnerLibrary()
	replaceInView(f, pArp+"/manifest.yaml", "  generator: human\n  gottp_version: v0.4.0\n", "  generator: hybrid\n  model_id: example-model\n  allowlist_version: 2\n")
	placeView(f, parser.File{Path: pArp + "/expected/edge-1.json", Data: []byte(runnerStale + "\n")})
	ran := runTests(t, f, nil)
	skipped := runTests(t, f, &library.TestOptions{SkipUnapproved: true})
	if ran.Summary != skipped.Summary || ran.Passed != skipped.Passed {
		t.Fatalf("summary %+v passed %v, want %+v passed %v", skipped.Summary, skipped.Passed, ran.Summary, ran.Passed)
	}
	c := checkFor(t, skipped, pArp)
	if !c.Unapproved || c.Passed || len(c.Samples) != 1 || c.Samples[0].Sample != "edge-1" || c.Samples[0].Status != parser.StatusUnapproved {
		t.Fatalf("skipped parser: %+v", c)
	}
	if c.Samples[0].Compare != nil || len(c.Failures) != 0 || len(c.Reports) != 0 || c.AllowlistVersion != 2 {
		t.Errorf("the template ran, or the result isn't from the manifest: %+v", c)
	}
	// The other parsers are checked as ever.
	for _, p := range []string{pInterfaces, pIPInt, pOther} {
		if !reflect.DeepEqual(checkFor(t, skipped, p), checkFor(t, ran, p)) {
			t.Errorf("%s: checked differently", p)
		}
	}
	// No parse runs: a cancelled run over the unapproved parser alone
	// never reaches its limit.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	lim := &parser.Limits{Context: cancelled}
	if _, err := library.Test(f, &library.TestOptions{Paths: []string{pArp}, SkipUnapproved: true, Limits: lim}); err != nil || lim.Exceeded() {
		t.Fatalf("the unapproved parser's template ran: exceeded %v, err %v", lim.Exceeded(), err)
	}
	if _, err := library.Test(f, &library.TestOptions{Paths: []string{pArp}, Limits: lim}); err != nil || !lim.Exceeded() {
		t.Fatalf("without the switch it runs: exceeded %v, err %v", lim.Exceeded(), err)
	}
}
