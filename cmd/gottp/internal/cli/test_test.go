package cli_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

const (
	tInterfaces = "example-os/1-2-3-a/show-interfaces-brief"
	tArp        = "example-os/1-2-3-a/show-arp"
	tOther      = "other-os/9-0/show-interfaces-brief"
)

const (
	testSample   = "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n"
	testApproved = `[{"interface": [{"ip": "192.0.2.1", "name": "Gi0/0", "status": "up"}, {"ip": "198.51.100.2", "name": "Gi0/1", "status": "down"}]}]`
)

func testParserFiles(dir, platform, version, command, stem string, samples ...string) map[string]string {
	m := "format_version: 1\nplatform: " + platform + "\nsoftware_version: " + version + "\ncommand: " + command +
		"\ncommand_stem: " + stem + "\nprovenance:\n  generator: human\n  gottp_version: v0.4.0\nsamples:\n"
	files := map[string]string{
		dir + "/template.ttp": "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n",
	}
	for _, s := range samples {
		m += "  " + s + ":\n    software_version: " + version + "\n    version_source: asserted\n"
		files[dir+"/samples/"+s+".txt"] = testSample
		files[dir+"/expected/"+s+".json"] = testApproved + "\n"
	}
	files[dir+"/manifest.yaml"] = m
	return files
}

// testLibrary makes a library of three passing parsers on two platforms.
func testLibrary(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	files := map[string]string{"example-os/platform.yaml": "platform: Example OS\n", "other-os/platform.yaml": "platform: Other-OS\n"}
	for _, f := range []map[string]string{
		testParserFiles(tInterfaces, "Example OS", "1.2(3)A", "show interfaces brief", "show-interfaces-brief", "edge-1", "edge-2"),
		testParserFiles(tArp, "Example OS", "1.2(3)A", "show arp", "show-arp", "edge-1"),
		testParserFiles(tOther, "Other-OS", `"9.0"`, "show interfaces brief", "show-interfaces-brief", "edge-1"),
	} {
		for k, v := range f {
			files[k] = v
		}
	}
	writeTree(t, root, files)
	return root
}

// runTest runs gottp test and checks it wrote nothing in the library.
func runTest(t *testing.T, root string, args ...string) result {
	t.Helper()
	before := treeSnapshot(t, root)
	r := run(t, root, append([]string{"test"}, args...)...)
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("gottp test changed the library:\nbefore %v\nafter  %v", before, after)
	}
	return r
}

func TestTestPassesExit0(t *testing.T) {
	root := testLibrary(t)
	r := runTest(t, root)
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	for _, want := range []string{"ok   " + tArp, "ok   " + tInterfaces, "ok   " + tOther, "3 parsers: 3 passed", "4 samples: 4 passed"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout should hold %q:\n%s", want, r.stdout)
		}
	}
	// Sorted by parser path.
	if strings.Index(r.stdout, tArp) > strings.Index(r.stdout, tInterfaces) || strings.Index(r.stdout, tInterfaces) > strings.Index(r.stdout, tOther) {
		t.Errorf("parsers out of order:\n%s", r.stdout)
	}
}

func TestTestCompareFailureShowsAUnifiedDiff(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/expected/edge-1.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)})
	r := runTest(t, root)
	if r.code != 1 {
		t.Fatalf("want exit 1, got %+v", r)
	}
	want := `--- ` + tArp + `/expected/edge-1.json
+++ ` + tArp + `/samples/edge-1.txt (output)
@@ -4,7 +4,7 @@
       {
         "ip": "192.0.2.1",
         "name": "Gi0/0",
-        "status": "down"
+        "status": "up"
       },
       {
         "ip": "198.51.100.2",
`
	if !strings.Contains(r.stdout, "FAIL "+tArp) || !strings.Contains(r.stdout, "output-mismatch") {
		t.Errorf("stdout should name the failing parser and rule:\n%s", r.stdout)
	}
	if !strings.Contains(unindent(r.stdout), want) {
		t.Errorf("stdout should hold the unified diff\n%s\ngot:\n%s", want, r.stdout)
	}
	if !strings.Contains(r.stdout, "ok   "+tInterfaces) {
		t.Errorf("the other parsers still pass:\n%s", r.stdout)
	}
	// The fixture has no sample records (#624), so nothing proves which
	// side broke it.
	if !strings.Contains(r.stdout, "  edge-1 is unknown: the library's records can't tell drift from regression\n") {
		t.Errorf("stdout should classify the failing sample:\n%s", r.stdout)
	}
}

// unindent drops the indentation gottp test puts before each diff line.
func unindent(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		out = append(out, strings.TrimPrefix(l, "    "))
	}
	return strings.Join(out, "\n")
}

func TestTestUnapprovedIsShownApartAndFails(t *testing.T) {
	root := testLibrary(t)
	if err := removeFile(root, tInterfaces+"/expected/edge-2.json"); err != nil {
		t.Fatal(err)
	}
	r := runTest(t, root)
	if r.code != 1 {
		t.Fatalf("an unapproved sample counts as a failure: want exit 1, got %+v", r)
	}
	if strings.Contains(r.stdout, "FAIL ") {
		t.Errorf("an unapproved sample isn't shown as a failure:\n%s", r.stdout)
	}
	sec := strings.Index(r.stdout, "Unapproved")
	if sec < 0 || !strings.Contains(r.stdout[sec:], tInterfaces+"/samples/edge-2") {
		t.Errorf("want an Unapproved section naming the sample:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "1 unapproved") {
		t.Errorf("the summary counts unapproved samples:\n%s", r.stdout)
	}
}

func TestTestStampMismatchIsInformation(t *testing.T) {
	root := testLibrary(t)
	old := cli.Version
	t.Cleanup(func() { cli.Version = old })
	cli.Version = "v0.5.0"
	r := runTest(t, root)
	if r.code != 0 {
		t.Fatalf("a stamp from another gottp version is information, not a failure: %+v", r)
	}
	sec := strings.Index(r.stdout, "Information")
	if sec < 0 || !strings.Contains(r.stdout[sec:], tArp+": last stamped by gottp v0.4.0; this is gottp v0.5.0") {
		t.Errorf("want each parser's stamp under Information:\n%s", r.stdout)
	}
	cli.Version = "v0.4.0"
	if r := runTest(t, root); r.code != 0 || strings.Contains(r.stdout, "Information") {
		t.Errorf("the same version: want no information, got %+v", r)
	}
}

func TestTestPathSelection(t *testing.T) {
	root := testLibrary(t)
	r := runTest(t, root, "./other-os/", tArp)
	if r.code != 0 || !strings.Contains(r.stdout, tOther) || !strings.Contains(r.stdout, tArp) || strings.Contains(r.stdout, tInterfaces) {
		t.Fatalf("want just %s and %s, got %+v", tOther, tArp, r)
	}
	for _, bad := range []string{"no-such-os", "example-os/9-9", tArp + "/samples/edge-1", "Example OS"} {
		if r := runTest(t, root, bad); r.code != 2 || !strings.Contains(r.stderr, bad) {
			t.Errorf("%q: want exit 2 naming it, got %+v", bad, r)
		}
	}
}

// A broken parser beside good ones: exit 2, and the good ones are still
// checked and shown.
func TestTestBrokenLibraryExit2(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/stray.bin": "x"})
	r := runTest(t, root)
	if r.code != 2 || !strings.Contains(r.stderr, "example-os/commands/show-arp/stray.bin") {
		t.Fatalf("want exit 2 naming the file, got %+v", r)
	}
	if !strings.Contains(r.stdout, "ok   "+tInterfaces) || !strings.Contains(r.stdout, "ok   "+tOther) {
		t.Errorf("the good parsers must still be checked:\n%s", r.stdout)
	}
	// A failure and a broken library together: broken wins.
	writeTree(t, root, map[string]string{tOther + "/expected/edge-1.json": "[]"})
	if r := runTest(t, root); r.code != 2 {
		t.Errorf("want exit 2, got %+v", r)
	}
	// The JSON result holds the problems.
	r = runTest(t, root, "--format", "json")
	var doc struct {
		Problems []parser.Problem `json:"problems"`
	}
	if r.code != 2 || json.Unmarshal([]byte(r.stdout), &doc) != nil || len(doc.Problems) != 1 {
		t.Errorf("JSON: want exit 2 and one problem, got %+v", r)
	}
	var raw any
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(raw); err != nil {
		t.Errorf("broken-library JSON doesn't fit the result schema: %v\n%s", err, r.stdout)
	}
}

func TestTestJSONIsTheResultFormat(t *testing.T) {
	root := testLibrary(t)
	schema := testResultSchema(t)
	info := run(t, root, "info", "--format", "json")
	var lib struct {
		ID     string `json:"id"`
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal([]byte(info.stdout), &lib); err != nil {
		t.Fatal(err)
	}
	check := func(name string, code int) map[string]any {
		t.Helper()
		r := runTest(t, root, "--format", "json")
		if r.code != code {
			t.Fatalf("%s: want exit %d, got %+v", name, code, r)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, r.stdout)
		}
		if err := schema.Validate(doc); err != nil {
			t.Fatalf("%s: result doesn't fit the published schema: %v\n%s", name, err, r.stdout)
		}
		if doc["kind"] != "test" || doc["library_id"] != lib.ID || doc["library_digest"] != lib.Digest {
			t.Errorf("%s: want kind test with id %s and digest %s, got %v %v %v", name, lib.ID, lib.Digest, doc["kind"], doc["library_id"], doc["library_digest"])
		}
		return doc
	}
	check("pass", 0)
	writeTree(t, root, map[string]string{tArp + "/expected/edge-1.json": "[]"})
	lib.Digest = digestOf(t, root)
	doc := check("fail", 1)
	// The failing parser's check result and failure report name the
	// library too.
	for _, p := range doc["parsers"].([]any) {
		c := p.(map[string]any)
		if c["library_id"] != lib.ID || c["library_digest"] != lib.Digest {
			t.Errorf("check result without the library: %v", c["parser"])
		}
		for _, rep := range c["reports"].([]any) {
			if rep.(map[string]any)["library_digest"] != lib.Digest {
				t.Errorf("failure report without the library digest")
			}
		}
	}
}

func digestOf(t *testing.T, root string) string {
	t.Helper()
	var info struct {
		Digest string `json:"digest"`
	}
	json.Unmarshal([]byte(run(t, root, "info", "--format", "json").stdout), &info)
	return info.Digest
}

func libraryID(t *testing.T, root string) string {
	t.Helper()
	var info struct {
		ID string `json:"id"`
	}
	json.Unmarshal([]byte(run(t, root, "info", "--format", "json").stdout), &info)
	return info.ID
}

func TestTestInvocationErrorsExit2(t *testing.T) {
	root := testLibrary(t)
	if r := runTest(t, root, "--format", "xml"); r.code != 2 {
		t.Errorf("bad format: want exit 2, got %+v", r)
	}
	if r := run(t, t.TempDir(), "test"); r.code != 2 {
		t.Errorf("no library: want exit 2, got %+v", r)
	}
}

// testResultSchema compiles the published result schema.
func testResultSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	schema, err := jsonschema.Compile(parser.ResultSchema())
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// Paths matching no parser check nothing: exit 1. The JSON says why.
func TestTestSelectionMatchingNothingExit1(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{"empty-os/platform.yaml": "platform: Empty OS\n"})
	r := runTest(t, root, "empty-os")
	if r.code != 1 || !strings.Contains(r.stdout, "No parser matched empty-os") {
		t.Fatalf("want exit 1 saying nothing matched, got %+v", r)
	}
	r = runTest(t, root, "--format", "json", "empty-os")
	var doc map[string]any
	if r.code != 1 || json.Unmarshal([]byte(r.stdout), &doc) != nil || doc["selection_empty"] != true || doc["passed"] != false {
		t.Fatalf("JSON: want exit 1 and selection_empty, got %+v", r)
	}
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Errorf("JSON doesn't fit the result schema: %v", err)
	}
	// A path matching a parser beside it is enough.
	if r := runTest(t, root, "empty-os", "other-os"); r.code != 0 {
		t.Errorf("want exit 0, got %+v", r)
	}
}

// A library with no parsers, tested whole, passes: init then test works.
func TestTestEmptyLibraryExit0(t *testing.T) {
	dir := t.TempDir()
	if r := run(t, dir, "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	if r := runTest(t, filepath.Join(dir, "lib")); r.code != 0 || !strings.Contains(r.stdout, "0 parsers") {
		t.Fatalf("want exit 0, got %+v", r)
	}
}

// Parsers under a broken platform.yaml are still checked; the run exits 2.
func TestTestBrokenPlatformStillChecksItsParsers(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{"other-os/platform.yaml": "platform: Wrong\n"})
	r := runTest(t, root)
	if r.code != 2 || !strings.Contains(r.stderr, "other-os/platform.yaml") || !strings.Contains(r.stdout, "ok   "+tOther) {
		t.Fatalf("want exit 2 naming platform.yaml, with %s checked, got %+v", tOther, r)
	}
	r = runTest(t, root, "--format", "json")
	var doc struct {
		Summary struct {
			Parsers       int `json:"parsers"`
			ParsersPassed int `json:"parsers_passed"`
		} `json:"summary"`
	}
	if r.code != 2 || json.Unmarshal([]byte(r.stdout), &doc) != nil || doc.Summary.Parsers != 3 || doc.Summary.ParsersPassed != 3 {
		t.Fatalf("JSON: want exit 2 and 3 parsers checked, got %+v", r)
	}
}

// A bad path is echoed as typed, with the expected form shown once.
func TestTestPathErrorMessages(t *testing.T) {
	root := testLibrary(t)
	const hint = "<platform>[/<software_version>[/<command_stem>]]"
	for _, bad := range []string{"./", "/", "././x", "no-such-os/", "./Example OS"} {
		r := runTest(t, root, bad)
		if r.code != 2 || !strings.Contains(r.stderr, strconv.Quote(bad)) || strings.Count(r.stderr, hint) != 1 {
			t.Errorf("%q: want exit 2, the path as typed and the hint once, got %+v", bad, r)
		}
	}
}

// A parser whose template a model made and no person has approved is
// unapproved, never ok or FAIL, even when a sample fails.
func TestTestModelMadeUnapprovedParser(t *testing.T) {
	root := testLibrary(t)
	data := viewRead(t, root, tArp, "manifest.yaml")
	data = strings.Replace(data, "  generator: human\n  gottp_version: v0.4.0\n", "  generator: model\n  model_id: example-model\n  allowlist_version: 2\n", 1)
	writeTree(t, root, map[string]string{
		tArp + "/manifest.yaml":        data,
		tArp + "/expected/edge-1.json": "[]\n",
	})
	r := runTest(t, root)
	if r.code != 1 {
		t.Fatalf("an unapproved parser fails the run: want exit 1, got %+v", r)
	}
	if strings.Contains(r.stdout, "FAIL ") || strings.Contains(r.stdout, "ok   "+tArp) {
		t.Errorf("a model-made, unapproved parser is neither ok nor FAIL:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "--   "+tArp+" (unapproved:") {
		t.Errorf("want the parser shown as unapproved:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, tArp+"/samples/edge-1") {
		t.Errorf("its samples aren't listed as samples with no approved output:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "3 parsers: 2 passed, 0 failed, 1 unapproved.") {
		t.Errorf("the summary counts the unapproved parser:\n%s", r.stdout)
	}
	j := run(t, root, "test", "--format", "json")
	var doc struct {
		Parsers []struct {
			Parser     struct{ Path string }
			Unapproved bool
		}
	}
	if err := json.Unmarshal([]byte(j.stdout), &doc); err != nil {
		t.Fatalf("%v\n%s", err, j.stdout)
	}
	for _, p := range doc.Parsers {
		if (p.Parser.Path == tArp) != p.Unapproved {
			t.Errorf("%s: unapproved %v", p.Parser.Path, p.Unapproved)
		}
	}
}

// A heuristic template no person has approved is unapproved too, even when
// every sample still matches the approved outputs of the earlier template:
// every generated save needs a person's approval.
func TestTestHeuristicUnapprovedParser(t *testing.T) {
	root := testLibrary(t)
	data := strings.Replace(viewRead(t, root, tArp, "manifest.yaml"), "  generator: human\n  gottp_version: v0.4.0\n", "  generator: heuristic\n  generator_version: generate-core/1\n  allowlist_version: 2\n", 1)
	writeTree(t, root, map[string]string{tArp + "/manifest.yaml": data})
	r := runTest(t, root)
	if r.code != 1 || strings.Contains(r.stdout, "ok   "+tArp) || !strings.Contains(r.stdout, "--   "+tArp+" (unapproved: its template was generated") {
		t.Fatalf("want the heuristic parser unapproved and the run failing, got %+v", r)
	}
}

// A schema revision with no samples is a warning: listed, and the run
// still passes.
func TestTestPrintsWarnings(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{"example-os/commands/show-arp/schema/1.yang": "module example-os-show-arp {\n  yang-version 1.1;\n  namespace \"urn:example:arp\";\n  prefix arp;\n}\n"})
	r := runTest(t, root)
	if r.code != 0 || !strings.Contains(r.stdout, "Warnings (not failures):\n  example-os/commands/show-arp/schema/1.yang: revision 1 has no samples") {
		t.Fatalf("want the warning and a pass: %+v", r)
	}
}
