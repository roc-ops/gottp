package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/library"
)

const inferParserID = "example-os/17-3-4a/show-interfaces-brief"

// inferCmd is inferParserID's command folder.
const inferCmd = "example-os/commands/show-interfaces-brief"

const inferTemplate = `<!-- one record per interface -->
<group name="interfaces*">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }} {{ mtu | to_int }}
</group>
`

// inferLibrary makes a library with one parser that has no schema yet.
// tmpl and sample default to inferTemplate and a matching sample.
func inferLibrary(t *testing.T, tmpl, sample string) string {
	t.Helper()
	if tmpl == "" {
		tmpl = inferTemplate
	}
	if sample == "" {
		sample = "Gi0/0 192.0.2.1 up 1500\nGi0/1 198.51.100.2 down 9000\n"
	}
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	dir := inferParserID + "/"
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\nschema:\n  namespace_base: urn:example:os\n",
		dir + "manifest.yaml": `format_version: 1
platform: Example OS
software_version: 17.3.4a
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: human
samples:
  edge-1:
    software_version: 17.3.4a
    version_source: asserted
`,
		dir + "template.ttp":       tmpl,
		dir + "samples/edge-1.txt": sample,
	})
	return root
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSchemaInferWritesSchemaAndBinding(t *testing.T) {
	root := inferLibrary(t, "", "")
	before := treeSnapshot(t, root)
	r := run(t, root, "schema", "infer", "--revision", "2026-12-02", inferParserID)
	if r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	schema := viewRead(t, root, inferParserID, "schema.yang")
	for _, want := range []string{
		"module example-os-17-3-4a-show-interfaces-brief {",
		`namespace "urn:example:os:example-os:17-3-4a:show-interfaces-brief";`,
		"revision 2026-12-02;",
		"typedef ipv4-address",
		"leaf mtu {\n        type int64;\n        mandatory true;",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schema lacks %q:\n%s", want, schema)
		}
	}
	wantTmpl := strings.Replace(inferTemplate, `<group name="interfaces*">`,
		`<group name="interfaces*" yang="example-os-17-3-4a-show-interfaces-brief:show-interfaces-brief/interfaces">`, 1)
	if got := viewRead(t, root, inferParserID, "template.ttp"); got != wantTmpl {
		t.Errorf("template:\n%s\nwant:\n%s", got, wantTmpl)
	}
	for _, want := range []string{"wrote " + realFile(t, root, inferParserID, "schema.yang"), "wrote " + realFile(t, root, inferParserID, "template.ttp")} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q: %q", want, r.stdout)
		}
	}

	// Only schema.yang (new) and template.ttp (rewritten) changed, and no
	// temporary file is left.
	after := treeSnapshot(t, root)
	var changed []string
	old := map[string]bool{}
	for _, s := range before {
		old[s] = true
	}
	for _, s := range after {
		if !old[s] {
			name, _, _ := strings.Cut(s, " sha256:")
			changed = append(changed, name)
		}
	}
	want := []string{inferCmd + "/schema", inferCmd + "/schema/1.yang", inferCmd + "/templates.yaml", inferCmd + "/templates/1.ttp", "example-os/versions/17-3-4a.yaml"}
	if !reflect.DeepEqual(changed, want) {
		t.Errorf("changed files = %v, want %v", changed, want)
	}
	if len(after) != len(before)+2 {
		t.Errorf("want exactly one new file (and its folder):\nbefore %v\nafter %v", before, after)
	}

	// The library loads, and the parser passes gate 2 on its sample.
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		t.Fatalf("library doesn't load: %v", err)
	}
	g2, err := lib.Parsers[0].Gate2()
	if err != nil || !g2.Passed {
		t.Fatalf("gate 2: %v %+v", err, g2)
	}

	// The same parser gives the same bytes. (library.yaml differs: each
	// library has its own random id.)
	other := inferLibrary(t, "", "")
	if r := run(t, other, "schema", "infer", "--revision", "2026-12-02", inferParserID); r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	pdir := func(root string) string { return filepath.Join(root, filepath.FromSlash(inferCmd)) }
	if a, b := treeSnapshot(t, pdir(root)), treeSnapshot(t, pdir(other)); !reflect.DeepEqual(a, b) {
		t.Errorf("two runs differ:\n%v\n%v", a, b)
	}
}

func TestSchemaInferRefusesWithoutReplace(t *testing.T) {
	root := inferLibrary(t, "", "")
	if r := run(t, root, "schema", "infer", "--revision", "2026-12-02", inferParserID); r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	schemaPath := filepath.Join(root, filepath.FromSlash(inferCmd), "schema", "1.yang")
	// A hand-tuned schema: still valid, but not what the inferrer writes.
	tuned := strings.Replace(readFile(t, schemaPath), "revision 2026-12-02;", "revision 2026-12-02;\n  description \"hand-tuned\";", 1)
	if err := os.WriteFile(schemaPath, []byte(tuned), 0o644); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, root)

	for _, args := range [][]string{
		{"schema", "infer", "--revision", "2026-12-03", inferParserID},
		{"schema", "infer", "--revision", "2026-12-03", "--dry-run", inferParserID},
	} {
		r := run(t, root, args...)
		if r.code != 2 || !strings.Contains(r.stderr, "refusing to overwrite") || !strings.Contains(r.stderr, "--replace") {
			t.Fatalf("%v: want exit 2 refusing to overwrite, got %+v", args, r)
		}
		if after := treeSnapshot(t, root); !reflect.DeepEqual(after, before) {
			t.Fatalf("%v: a refused run changed files:\nbefore %v\nafter %v", args, before, after)
		}
	}

	r := run(t, root, "schema", "infer", "--revision", "2026-12-03", "--replace", inferParserID)
	if r.code != 0 {
		t.Fatalf("--replace: %+v", r)
	}
	got := readFile(t, schemaPath)
	if strings.Contains(got, "hand-tuned") || !strings.Contains(got, "revision 2026-12-03;") {
		t.Fatalf("--replace didn't replace the schema:\n%s", got)
	}
	// The template already had this binding, so it is left alone.
	if !strings.Contains(r.stdout, "unchanged "+filepath.Join(root, filepath.FromSlash(inferCmd), "templates", "1.ttp")) {
		t.Errorf("stdout doesn't say the template is unchanged: %q", r.stdout)
	}
}

func TestSchemaInferDryRunWritesNothing(t *testing.T) {
	root := inferLibrary(t, "", "")
	before := treeSnapshot(t, root)
	r := run(t, root, "schema", "infer", "--revision", "2026-12-02", "--dry-run", inferParserID)
	if r.code != 0 {
		t.Fatalf("dry run: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("--dry-run wrote files:\nbefore %v\nafter %v", before, after)
	}
	for _, want := range []string{"would write " + realFile(t, root, inferParserID, "schema.yang"), "module example-os-17-3-4a-show-interfaces-brief {", "would write " + realFile(t, root, inferParserID, "template.ttp"), `yang="example-os-17-3-4a-show-interfaces-brief:show-interfaces-brief/interfaces"`} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("dry run stdout lacks %q:\n%s", want, r.stdout)
		}
	}

	// JSON: the files with their contents, and still nothing written.
	r = run(t, root, "schema", "infer", "--revision", "2026-12-02", "--dry-run", "--format", "json", inferParserID)
	if r.code != 0 {
		t.Fatalf("dry run json: %+v", r)
	}
	var out struct {
		DryRun bool `json:"dry_run"`
		Files  []struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		} `json:"files"`
		Module    string `json:"module"`
		Namespace string `json:"namespace"`
		Parser    string `json:"parser"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, r.stdout)
	}
	if !out.DryRun || len(out.Files) != 4 || out.Files[0].Path != inferCmd+"/schema/1.yang" || out.Files[1].Path != inferCmd+"/templates/1.ttp" ||
		out.Module != "example-os-17-3-4a-show-interfaces-brief" || out.Parser != inferParserID || !strings.HasPrefix(out.Files[0].Content, "module ") {
		t.Fatalf("json: %+v", out)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("--dry-run --format json wrote files")
	}
}

func TestSchemaInferDefaultRevisionIsToday(t *testing.T) {
	root := inferLibrary(t, "", "")
	r := run(t, root, "schema", "infer", "--dry-run", inferParserID)
	if r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	m := regexp.MustCompile(`revision ([0-9]{4}-[0-9]{2}-[0-9]{2});`).FindStringSubmatch(r.stdout)
	if m == nil {
		t.Fatalf("no revision:\n%s", r.stdout)
	}
	// Allow for the run crossing midnight.
	now := time.Now().UTC()
	if m[1] != now.Format(time.DateOnly) && m[1] != now.Add(-time.Minute).Format(time.DateOnly) {
		t.Fatalf("revision %s is not today (%s)", m[1], now.Format(time.DateOnly))
	}
}

// TestSchemaInferFailureExits1: a schema that fails gate 2 (to_int leaves
// "auto" as text) is not written; the failures go to stderr.
func TestSchemaInferFailureExits1(t *testing.T) {
	root := inferLibrary(t, "", "Gi0/0 192.0.2.1 up 1500\nGi0/1 198.51.100.2 down auto\n")
	before := treeSnapshot(t, root)
	r := run(t, root, "schema", "infer", inferParserID)
	if r.code != 1 || !strings.Contains(r.stderr, "FAIL yang-error (edge-1") || !strings.Contains(r.stderr, "doesn't pass gate 2") {
		t.Fatalf("want exit 1 with the gate 2 failures, got %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("a failed inference wrote files")
	}
}

func TestSchemaInferInvocationErrorsExit2(t *testing.T) {
	root := inferLibrary(t, "", "")
	for _, args := range [][]string{
		{"schema"},
		{"schema", "guess", inferParserID},
		{"schema", "infer"},
		{"schema", "infer", inferParserID, "extra"},
		{"schema", "infer", inferParserID + "/samples/edge-1"},
		{"schema", "infer", "example-os/17-3-4a/show-nothing"},
		{"schema", "infer", "--revision", "2026-02-30", inferParserID},
		{"schema", "infer", "--library", t.TempDir(), inferParserID},
	} {
		if r := run(t, root, args...); r.code != 2 {
			t.Errorf("%v: want exit 2, got %+v", args, r)
		}
	}
	for _, args := range [][]string{{"schema", "--help"}, {"schema", "infer", "-h"}} {
		if r := run(t, root, args...); r.code != 0 {
			t.Errorf("%v: want exit 0, got %+v", args, r)
		}
	}
}

// TestSchemaInferKeepsTheRevisionOfAnUnchangedSchema: re-inferring on a
// later day, with nothing else changed, leaves schema.yang as it was.
func TestSchemaInferKeepsTheRevisionOfAnUnchangedSchema(t *testing.T) {
	root := inferLibrary(t, "", "")
	if r := run(t, root, "schema", "infer", "--revision", "2026-12-02", inferParserID); r.code != 0 {
		t.Fatalf("schema infer: %+v", r)
	}
	before := treeSnapshot(t, root)
	r := run(t, root, "schema", "infer", "--revision", "2027-01-15", "--replace", inferParserID)
	if r.code != 0 {
		t.Fatalf("re-infer: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("re-inferring an unchanged schema changed files:\nbefore %v\nafter %v", before, after)
	}
	for _, f := range []string{"schema.yang", "template.ttp"} {
		if !strings.Contains(r.stdout, "unchanged "+realFile(t, root, inferParserID, f)) {
			t.Errorf("stdout doesn't say %s is unchanged: %q", f, r.stdout)
		}
	}
}
