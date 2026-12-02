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
	before := listTree(t, root)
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
	r = run(t, root, "parse", parseParser, parseParser+"/samples/edge-1.txt")
	if r.code != 0 {
		t.Fatalf("parse of a library sample with a stale approved output must not compare: %+v", r)
	}
	if after := listTree(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("parse wrote files:\nbefore %v\nafter  %v", before, after)
	}
}

func TestParseGateFailuresExit1(t *testing.T) {
	root, samples := parseLibrary(t)
	before := listTree(t, root)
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
	if after := listTree(t, root); !reflect.DeepEqual(before, after) {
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
