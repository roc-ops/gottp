package cli_test

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const coverageMarker = "zq-marker-5521"

// coverageLibrary is testLibrary with a gap in tInterfaces: a template
// line no sample matches, and an unmatched line in edge-2.
func coverageLibrary(t *testing.T) string {
	t.Helper()
	root := testLibrary(t)
	writeTree(t, root, map[string]string{
		tInterfaces + "/template.ttp":       "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\nMTU {{ mtu | DIGIT }}\n</group>\n",
		tInterfaces + "/samples/edge-2.txt": testSample + "%% " + coverageMarker + " %%\n",
	})
	return root
}

// runCoverage runs gottp coverage and checks it wrote nothing.
func runCoverage(t *testing.T, root string, args ...string) result {
	t.Helper()
	before := treeSnapshot(t, root)
	r := run(t, root, append([]string{"coverage"}, args...)...)
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("gottp coverage changed the library:\nbefore %v\nafter  %v", before, after)
	}
	return r
}

func TestCoverageText(t *testing.T) {
	root := coverageLibrary(t)
	r := runCoverage(t, root)
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	for _, want := range []string{
		tInterfaces + ": template lines 1/2 exercised (50.0%), sample lines 4/5 matched (80.0%), 0 ignored (0.0%), 1 unmatched",
		"  gap: template line 3 (group \"interface*\") matches no sample line",
		"  edge-2: 1 unmatched line: 3",
		tArp + ": template lines 1/1 exercised (100.0%)",
		"3 parsers: template lines 3/4 exercised (75.0%), sample lines 8/9 matched (88.9%), 0 ignored (0.0%), 1 unmatched.",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, coverageMarker) || strings.Contains(r.stdout, "192.0.2.1") {
		t.Errorf("the text quotes sample text:\n%s", r.stdout)
	}

	// A selection works as gottp test's.
	r = runCoverage(t, root, "./"+tArp+"/")
	if r.code != 0 || strings.Contains(r.stdout, tInterfaces) || !strings.Contains(r.stdout, "\n1 parser: ") {
		t.Errorf("selection: %+v", r)
	}
	if r = runCoverage(t, root, "nope"); r.code != 2 || !strings.Contains(r.stderr, `"nope"`) {
		t.Errorf("bad path: %+v", r)
	}
}

func TestCoverageJSON(t *testing.T) {
	root := coverageLibrary(t)
	r := runCoverage(t, root, "--format", "json", tInterfaces)
	if r.code != 0 {
		t.Fatalf("want exit 0, got %+v", r)
	}
	schema, err := jsonschema.Compile(parser.ResultSchema())
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Fatalf("doesn't fit the result schema: %v\n%s", err, r.stdout)
	}
	var res library.CoverageResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatal(err)
	}
	if res.Kind != library.KindCoverage || len(res.Parsers) != 1 || res.LibraryDigest == "" {
		t.Fatalf("result %+v", res)
	}
	in := res.Parsers[0].Inputs[0]
	if len(in.TemplateLines) != 2 || in.TemplateLines[1].Matches != 0 || !reflect.DeepEqual(in.Samples[1].UnmatchedLines, []int{3}) {
		t.Errorf("input %+v", in)
	}
	for _, s := range []string{coverageMarker, "192.0.2.1", "198.51.100.2"} {
		if strings.Contains(r.stdout, s) {
			t.Errorf("the JSON quotes sample text %q", s)
		}
	}
}

// The JSON goes out through the sample guard: on a block, exit 3 with the
// guard's result in its place.
func TestCoverageJSONIsGuarded(t *testing.T) {
	root := coverageLibrary(t)
	var checked []byte
	undo := cli.SetCheckOutput(func(_ fs.FS, _ string, data []byte) (*guard.Result, error) {
		checked = append([]byte(nil), data...)
		res := &guard.Result{Kind: "guard"}
		return res, &guard.Blocked{Result: res}
	})
	r := run(t, root, "coverage", "--format", "json")
	undo()
	if r.code != 3 || strings.Contains(r.stdout, `"coverage"`) {
		t.Fatalf("want exit 3 with no coverage printed: %+v", r)
	}
	if !strings.Contains(string(checked), `"kind": "coverage"`) {
		t.Fatalf("the guard didn't check the coverage: %s", checked)
	}
}
