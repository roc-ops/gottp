package cli_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// #622: the MCP reduce tool reduces a failing sample to an anonymized one,
// through the guard, and refuses one with nothing to reduce.
func TestMCPReduce(t *testing.T) {
	root := approvedLibrary(t)
	before := treeSnapshot(t, root)
	cs := connect(t, cli.MCPConfig{Library: root})
	text := "Gi0/0 192.0.2.1 up\nGi0/1 192.0.2.2 up\nstray\nGi0/2 192.0.2.3 down\n"
	r := call(t, cs, "reduce", map[string]any{"parser": mcpParser, "text": text})
	if r.isError {
		t.Fatalf("reduce: %s", r.text)
	}
	if r.data["kind"] != "reduce" || !regexp.MustCompile(`^[a-z]{5}\n$`).MatchString(fmt.Sprint(r.data["input"])) || r.data["input"] == "stray\n" || r.data["lines_before"] != float64(4) || r.data["library_id"] == nil {
		t.Fatalf("reduce: %s", r.text)
	}
	var doc any
	json.Unmarshal([]byte(r.text), &doc)
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Fatalf("doesn't fit the result schema: %v\n%s", err, r.text)
	}
	// A passing library sample: nothing to reduce.
	if r := call(t, cs, "reduce", map[string]any{"parser": mcpParser, "sample": "edge-1"}); !r.isError || !strings.Contains(r.text, "passes its gates") {
		t.Fatalf("a passing sample: %+v", r)
	}
	if r := call(t, cs, "reduce", map[string]any{"parser": mcpParser, "text": text, "budget": 5000}); !r.isError {
		t.Fatalf("a budget over the most: %+v", r)
	}
	if r := call(t, cs, "reduce", map[string]any{"parser": mcpParser}); !r.isError {
		t.Fatalf("no sample: %+v", r)
	}
	if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
		t.Fatal("reduce wrote to the library")
	}
}

// Under --anonymize the reduce tool is labelled like every tool, and its
// result holds none of the values it was given.
func TestMCPReduceAnonymize(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	text := aText + "% flap from core-rtr1 and edge-sw2\n"
	r := call(t, cs, "reduce", map[string]any{"parser": aDir, "text": text})
	if r.isError {
		t.Fatalf("reduce: %s", r.text)
	}
	if !strings.HasPrefix(r.text, "ANONYMIZED:") || r.meta["gottp/anonymized"] != true {
		t.Fatalf("not labelled: %s", r.text)
	}
	if !strings.Contains(r.text, `"input": "% `) {
		t.Fatalf("reduce: %s", r.text)
	}
	for _, v := range realValues {
		if strings.Contains(r.text, v) {
			t.Errorf("holds the original %s", v)
		}
	}
}
