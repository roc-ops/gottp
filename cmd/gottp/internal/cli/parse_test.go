package cli_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

const parseParser = "example-os/1-2-3-a/show-interfaces-brief"

// parseLibrary makes a library with one parser that has a schema, and a
// folder of sample files outside it. It returns the library root and the
// samples folder.
func parseLibrary(t *testing.T) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	dir := parseParser + "/"
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		dir + "manifest.yaml": `format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: human
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: asserted
`,
		dir + "template.ttp": `<group name="interface*" yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }}
</group>
`,
		dir + "schema.yang": `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  container interfaces {
    config false;
    list interface {
      key name;
      leaf name { type string; }
      leaf ip { type string; }
      leaf status { type enumeration { enum up; enum down; } }
    }
  }
}
`,
		dir + "samples/edge-1.txt":   "Gi0/0 192.0.2.1 up\n",
		dir + "expected/edge-1.json": `[{"interface": [{"ip": "192.0.2.1", "name": "Gi0/0", "status": "down"}]}]`,
	})
	samples := t.TempDir()
	writeTree(t, samples, map[string]string{
		"good.txt":  "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n",
		"gate1.txt": "Gi0/0 192.0.2.1 up\nTotal: 1 interface\n",
		"gate2.txt": "Gi0/0 192.0.2.1 testing\n",
	})
	return root, samples
}

func TestParsePrintsOutput(t *testing.T) {
	root, samples := parseLibrary(t)
	before := treeSnapshot(t, root)
	r := run(t, root, "parse", parseParser, filepath.Join(samples, "good.txt"))
	if r.code != 0 {
		t.Fatalf("parse: %+v", r)
	}
	var got any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout isn't the output JSON: %v\n%s", err, r.stdout)
	}
	var want any
	json.Unmarshal([]byte(`[{"interface": [{"ip": "192.0.2.1", "name": "Gi0/0", "status": "up"}, {"ip": "198.51.100.2", "name": "Gi0/1", "status": "down"}]}]`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("output = %s", r.stdout)
	}
	// No compare: the sample's approved output differs, and parse still
	// passes on a library sample.
	r = run(t, root, "parse", parseParser, "example-os/commands/show-interfaces-brief/samples/1-2-3-a/edge-1.txt")
	if r.code != 0 {
		t.Fatalf("parse of a library sample with a stale approved output must not compare: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("parse wrote files:\nbefore %v\nafter  %v", before, after)
	}
}

func TestParseGateFailuresExit1(t *testing.T) {
	root, samples := parseLibrary(t)
	before := treeSnapshot(t, root)
	for file, rule := range map[string]string{"gate1.txt": parser.RuleUnmatchedLine, "gate2.txt": parser.RuleYANGError} {
		r := run(t, root, "parse", parseParser, filepath.Join(samples, file))
		if r.code != 1 {
			t.Fatalf("%s: want exit 1, got %+v", file, r)
		}
		if !strings.Contains(r.stderr, rule) {
			t.Errorf("%s: stderr should name rule %s:\n%s", file, rule, r.stderr)
		}
		if !json.Valid([]byte(r.stdout)) {
			t.Errorf("%s: stdout should still be the output: %q", file, r.stdout)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("parse wrote files:\nbefore %v\nafter  %v", before, after)
	}
}

func TestParseJSONIsTheResultFormat(t *testing.T) {
	root, samples := parseLibrary(t)
	schema, err := jsonschema.Compile(parser.ResultSchema())
	if err != nil {
		t.Fatal(err)
	}
	for file, code := range map[string]int{"good.txt": 0, "gate1.txt": 1, "gate2.txt": 1} {
		r := run(t, root, "parse", "--format", "json", parseParser, filepath.Join(samples, file))
		if r.code != code {
			t.Fatalf("%s: want exit %d, got %+v", file, code, r)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
			t.Fatalf("%s: %v\n%s", file, err, r.stdout)
		}
		if err := schema.Validate(doc); err != nil {
			t.Errorf("%s: result doesn't fit the published schema: %v\n%s", file, err, r.stdout)
		}
		if doc["kind"] != parser.KindParse || doc["sample"].(map[string]any)["sample"] != strings.TrimSuffix(file, ".txt") {
			t.Errorf("%s: unexpected result %s", file, r.stdout)
		}
		// Run over a library, the result and its failure report name it.
		if doc["library_id"] != libraryID(t, root) || doc["library_digest"] != digestOf(t, root) {
			t.Errorf("%s: want the library's id and digest, got %v %v", file, doc["library_id"], doc["library_digest"])
		}
		if rep, ok := doc["report"].(map[string]any); ok && rep["library_digest"] != doc["library_digest"] {
			t.Errorf("%s: the failure report should name the library too", file)
		}
	}
}

func TestParseInvocationErrorsExit2(t *testing.T) {
	root, samples := parseLibrary(t)
	sample := filepath.Join(samples, "good.txt")
	cases := map[string][]string{
		"no args":        {"parse"},
		"one arg":        {"parse", parseParser},
		"too many":       {"parse", parseParser, sample, sample},
		"not an id":      {"parse", "example-os", sample},
		"sample id":      {"parse", parseParser + "/samples/edge-1", sample},
		"no such parser": {"parse", "example-os/1-2-3-a/show-version", sample},
		"no sample file": {"parse", parseParser, filepath.Join(samples, "missing.txt")},
		"bad format":     {"parse", "--format", "xml", parseParser, sample},
	}
	for name, args := range cases {
		if r := run(t, root, args...); r.code != 2 {
			t.Errorf("%s: want exit 2, got %+v", name, r)
		}
	}
	// A broken library is exit 2 too.
	writeTree(t, root, map[string]string{parseParser + "/stray.bin": "x"})
	if r := run(t, root, "parse", parseParser, sample); r.code != 2 || !strings.Contains(r.stderr, "stray.bin") {
		t.Errorf("broken library: want exit 2 naming the file, got %+v", r)
	}
}

// A sample with no record fails gate 2 unless --expect-empty says the
// command legitimately prints nothing to record.
func TestParseExpectEmpty(t *testing.T) {
	root, samples := parseLibrary(t)
	writeTree(t, samples, map[string]string{"empty.txt": ""})
	empty := filepath.Join(samples, "empty.txt")
	r := run(t, root, "parse", parseParser, empty)
	if r.code != 1 || !strings.Contains(r.stderr, parser.RuleEmptyOutput) {
		t.Fatalf("want exit 1 naming %s, got %+v", parser.RuleEmptyOutput, r)
	}
	if r := run(t, root, "parse", "--expect-empty", parseParser, empty); r.code != 0 {
		t.Fatalf("--expect-empty: want exit 0, got %+v", r)
	}
	r = run(t, root, "parse", "--expect-empty", parseParser, filepath.Join(samples, "good.txt"))
	if r.code != 1 || !strings.Contains(r.stderr, parser.RuleExpectEmpty) {
		t.Fatalf("--expect-empty with records: want exit 1 naming %s, got %+v", parser.RuleExpectEmpty, r)
	}
}

// A sample file whose name is all extension keeps its whole base name.
func TestParseSampleNameFromAnExtensionOnlyFile(t *testing.T) {
	root, samples := parseLibrary(t)
	writeTree(t, samples, map[string]string{".txt": "Gi0/0 192.0.2.1 up\n"})
	r := run(t, root, "parse", "--format", "json", parseParser, filepath.Join(samples, ".txt"))
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	var doc struct {
		Sample struct {
			Sample string `json:"sample"`
		} `json:"sample"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil || doc.Sample.Sample != ".txt" {
		t.Fatalf("sample name = %q (%v), want \".txt\"", doc.Sample.Sample, err)
	}
}

// The parser id may carry a leading "./" and a trailing "/", as shell
// completion writes it.
func TestParseTrimsTheParserID(t *testing.T) {
	root, samples := parseLibrary(t)
	sample := filepath.Join(samples, "good.txt")
	for _, id := range []string{"./" + parseParser, parseParser + "/", "./" + parseParser + "/"} {
		if r := run(t, root, "parse", id, sample); r.code != 0 {
			t.Errorf("%s: want exit 0, got %+v", id, r)
		}
	}
}

// The output is written as Python TTP writes it: nothing HTML-escaped, in
// text and JSON mode.
func TestParseDoesNotEscapeHTML(t *testing.T) {
	root, samples := parseLibrary(t)
	writeTree(t, samples, map[string]string{"html.txt": "Gi<a&b> 192.0.2.1 up\n"})
	for _, format := range []string{"text", "json"} {
		r := run(t, root, "parse", "--format", format, parseParser, filepath.Join(samples, "html.txt"))
		if !strings.Contains(r.stdout, `"Gi<a&b>"`) || strings.Contains(r.stdout, "\\u00") {
			t.Errorf("%s: want <a&b> written as it is, got %+v", format, r)
		}
	}
}

// gottp parse runs a multi-input parser over a set of captures given as
// --input name=file, and prints one output document.
func TestParseMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	caps := t.TempDir()
	writeTree(t, caps, map[string]string{
		"intf.txt":  "Gi0/3 203.0.113.9 up\n",
		"ver.txt":   "Example OS Software, Version 1.2(3)A\n",
		"odd.txt":   "Example OS Software, Version 1.2(3)A\nodd\n",
		"empty.txt": "",
	})
	in := func(name, file string) []string { return []string{"--input", name + "=" + filepath.Join(caps, file)} }
	args := func(parts ...[]string) []string {
		out := []string{"parse", miParser}
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	before := treeSnapshot(t, root)
	r := run(t, root, args(in("interfaces", "intf.txt"), in("version", "ver.txt"))...)
	if r.code != 0 || strings.TrimSpace(r.stderr) != "" {
		t.Fatalf("parse: %+v", r)
	}
	var got any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"interfaces": []any{map[string]any{"ip": "203.0.113.9", "name": "Gi0/3", "status": "up"}}}, map[string]any{"ver": map[string]any{"version": "1.2(3)A"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("output = %s", r.stdout)
	}

	// A gate 1 failure names the sample set and the capture.
	r = run(t, root, args(in("interfaces", "intf.txt"), in("version", "odd.txt"), []string{"--name", "lab"})...)
	if r.code != 1 || !strings.Contains(r.stderr, "FAIL unmatched-line (set lab, input version line 2)") {
		t.Errorf("gate 1 failure: %+v", r)
	}
	// Without --name the set is "set", told apart from the input.
	r = run(t, root, args(in("interfaces", "intf.txt"), in("version", "odd.txt"))...)
	if r.code != 1 || !strings.Contains(r.stderr, "FAIL unmatched-line (set set, input version line 2)") || !strings.Contains(r.stderr, "failed on set\n") {
		t.Errorf("gate 1 failure, default name: %+v", r)
	}
	// --expect-empty-input marks an empty capture (no schema, so gate 2
	// doesn't run; the flag is accepted and the parse passes).
	r = run(t, root, args(in("interfaces", "empty.txt"), in("version", "ver.txt"), []string{"--expect-empty-input", "interfaces"})...)
	if r.code != 0 {
		t.Errorf("expect-empty input: %+v", r)
	}

	// Refusals: each is a broken invocation (exit 2).
	for _, c := range []struct {
		args []string
		want string
	}{
		{args(in("interfaces", "intf.txt")), `no capture of input "version"`},
		{args(in("interfaces", "intf.txt"), in("version", "ver.txt"), in("clock", "ver.txt")), `input "clock" isn't declared`},
		{args(in("interfaces", "intf.txt"), in("interfaces", "ver.txt")), "--input interfaces is given twice"},
		{args([]string{"--input", "interfaces"}), `want name=file`},
		{args(in("interfaces", "intf.txt"), in("version", "ver.txt"), []string{"--expect-empty"}), "--expect-empty-input"},
		{args(in("interfaces", "intf.txt"), in("version", "ver.txt"), []string{filepath.Join(caps, "ver.txt")}), "no sample file"},
		{[]string{"parse", miParser, filepath.Join(caps, "ver.txt")}, "is a multi-input parser: give a capture of each declared input as --input name=file (interfaces, version)"},
		{[]string{"parse", miSingle, "--input", "version=" + filepath.Join(caps, "ver.txt")}, "is a single-command parser"},
		{[]string{"parse", miSingle, filepath.Join(caps, "ver.txt"), "--expect-empty-input", "version"}, "--expect-empty-input marks a capture"},
	} {
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%v: %+v\nwant %q", c.args, r, c.want)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("parse wrote to the library")
	}
}
