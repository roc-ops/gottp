package cli_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// #620: gottp parse --source-map --format json adds the output's source
// map to the parse result, in the published shape.
func TestParseSourceMapJSON(t *testing.T) {
	root, samples := parseLibrary(t)
	r := run(t, root, "parse", "--format", "json", "--source-map", parseParser, filepath.Join(samples, "good.txt"))
	if r.code != 0 {
		t.Fatalf("parse: %+v", r)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Fatalf("result doesn't fit the published schema: %v\n%s", err, r.stdout)
	}
	var res parser.ParseResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatal(err)
	}
	sm := res.SourceMap
	if sm == nil || len(sm.Inputs) != 1 || sm.Inputs[0].Input != "" || len(sm.Inputs[0].Lines) != 3 {
		t.Fatalf("source map: %s", r.stdout)
	}
	for i, keys := range []string{`["interface",0]`, `["interface",1]`} {
		l := sm.Inputs[0].Lines[i]
		if l.Line != i+1 || !l.Matched || len(l.Matches) != 1 || l.Matches[0].TemplateLine != 2 || string(mustMarshal(t, l.Matches[0].ResultKeys)) != keys || l.Matches[0].Group != "interface*" {
			t.Errorf("line %d: %+v", i+1, l)
		}
		if v := l.Matches[0].Variables["ip"]; v.StartCol != 6 || v.EndCol <= v.StartCol {
			t.Errorf("line %d: ip at %+v", i+1, v)
		}
	}

	// Without the flag there is none.
	r = run(t, root, "parse", "--format", "json", parseParser, filepath.Join(samples, "good.txt"))
	if r.code != 0 || strings.Contains(r.stdout, "source_map") {
		t.Errorf("without --source-map: %+v", r)
	}
	// The map is JSON the guard checks: the text view refuses it.
	r = run(t, root, "parse", "--source-map", parseParser, filepath.Join(samples, "good.txt"))
	if r.code != 2 || !strings.Contains(r.stderr, "--format json") || r.stdout != "" {
		t.Errorf("--source-map without --format json: %+v", r)
	}
}

func TestParseSourceMapMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	caps := t.TempDir()
	writeTree(t, caps, map[string]string{
		"intf.txt": "Gi0/3 203.0.113.9 up\n",
		"ver.txt":  "Example OS Software, Version 1.2(3)A\n",
	})
	r := run(t, root, "parse", "--format", "json", "--source-map", miParser, "--input", "version="+filepath.Join(caps, "ver.txt"), "--input", "interfaces="+filepath.Join(caps, "intf.txt"))
	if r.code != 0 {
		t.Fatalf("parse: %+v", r)
	}
	var doc map[string]any
	json.Unmarshal([]byte(r.stdout), &doc)
	if err := testResultSchema(t).Validate(doc); err != nil {
		t.Fatalf("result doesn't fit the published schema: %v\n%s", err, r.stdout)
	}
	var res parser.ParseResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatal(err)
	}
	sm := res.SourceMap
	if sm == nil || len(sm.Inputs) != 2 || sm.Inputs[0].Input != "interfaces" || sm.Inputs[1].Input != "version" {
		t.Fatalf("source map: %s", r.stdout)
	}
	if m := sm.Inputs[0].Lines[0].Matches; len(m) != 1 || m[0].TemplateLine != 2 {
		t.Errorf("interfaces line 1: %+v", sm.Inputs[0].Lines[0])
	}
	if m := sm.Inputs[1].Lines[0].Matches; len(m) != 1 || m[0].TemplateLine != 5 {
		t.Errorf("version line 1: %+v", sm.Inputs[1].Lines[0])
	}
}

// The source map goes out through the sample guard with the rest of the
// result: the guard checks the bytes that hold it, and on a block exits 3
// with its masked result in their place.
func TestParseSourceMapIsGuarded(t *testing.T) {
	root, samples := parseLibrary(t)
	var checked []byte
	undo := cli.SetCheckOutput(func(_ fs.FS, _ string, data []byte) (*guard.Result, error) {
		checked = append([]byte(nil), data...)
		res := &guard.Result{Kind: "guard"}
		return res, &guard.Blocked{Result: res}
	})
	r := run(t, root, "parse", "--format", "json", "--source-map", parseParser, filepath.Join(samples, "good.txt"))
	undo()
	if r.code != 3 || strings.Contains(r.stdout, "source_map") {
		t.Fatalf("want exit 3 with no source map printed: %+v", r)
	}
	if !strings.Contains(string(checked), `"source_map"`) || !strings.Contains(string(checked), `"template_line"`) {
		t.Fatalf("the guard didn't check the source map: %s", checked)
	}

	// With the real guard: a value no guard.yaml accepts blocks the
	// response, and appears nowhere in what is printed. Its record's
	// result path (a dynamic path keyed by the address) holds it too.
	const value = "10.0.3.77"
	dir := filepath.Join(root, parseParser)
	if err := os.WriteFile(filepath.Join(dir, "template.ttp"), []byte(`<group name="by_ip.{{ ip }}">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }}
</group>
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "schema.yang")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "lab.txt")
	if err := os.WriteFile(outside, []byte("Gi0/0 "+value+" up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = run(t, root, "parse", "--format", "json", "--source-map", parseParser, outside)
	if r.code != 3 || strings.Contains(r.stdout+r.stderr, value) {
		t.Fatalf("want exit 3 with the value masked: %+v", r)
	}
	var res guard.Result
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res.Kind != "guard" || res.Passed || len(res.Findings) == 0 {
		t.Fatalf("stdout isn't the guard's result: %v\n%s", err, r.stdout)
	}
	// Accepted, the result and its source map are printed.
	if r := run(t, root, "guard", "accept", parseParser+"/template.ttp", "--scope", "library", "--value", value, "--kind", "ipv4", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	r = run(t, root, "parse", "--format", "json", "--source-map", parseParser, outside)
	// The record's keys are in result_keys, unescaped.
	if r.code != 0 || !strings.Contains(r.stdout, `"result_keys": [`) || !strings.Contains(r.stdout, `"`+value+`"`) {
		t.Fatalf("after accepting: %+v", r)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A group with an output of its own can reshape its records (format="csv")
// so a value in a dynamic path key never reaches the output; the source
// map's result_keys still hold it, unescaped, and the guard blocks them
// (#630 review). An IPv4 address, a dotted MAC address, and (#612) a
// dotted host name and a bare MAC, which only the pattern layer's text
// rules find in an outside sample's result.
func TestParseSourceMapKeysAreGuardedPastAGroupOutput(t *testing.T) {
	for name, c := range map[string]struct{ group, variable, sample, value string }{
		"ipv4":        {"by_ip.{{ ip }}", "{{ ip | IP }}", "Gi0/0 10.0.3.77 up\n", "10.0.3.77"},
		"dotted MAC":  {"by_mac.{{ mac }}", "{{ mac | MAC }}", "Gi0/0 0200.5e10.2030 up\n", "0200.5e10.2030"},
		"dotted host": {"by_peer.{{ peer }}", `{{ peer | re("\\S+") }}`, "Gi0/0 core1.acme-cable.net up\n", "core1.acme-cable.net"},
		"bare MAC":    {"by_mac.{{ mac }}", `{{ mac | re("[0-9a-f]{12}") }}`, "Gi0/0 3c22fb102030 up\n", "3c22fb102030"},
	} {
		t.Run(name, func(t *testing.T) {
			root, _ := parseLibrary(t)
			dir := filepath.Join(root, parseParser)
			tmpl := `<output name="o1" format="csv" path="` + strings.SplitN(c.group, ".", 2)[0] + `" headers="name,status"/>
<group name="` + c.group + `" output="o1">
{{ name | re("Gi\\S+") }} ` + c.variable + ` {{ status | WORD }}
</group>
`
			if err := os.WriteFile(filepath.Join(dir, "template.ttp"), []byte(tmpl), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, "schema.yang")); err != nil {
				t.Fatal(err)
			}
			sample := filepath.Join(t.TempDir(), "lab.txt")
			if err := os.WriteFile(sample, []byte(c.sample), 0o644); err != nil {
				t.Fatal(err)
			}
			// Without the map, the output doesn't hold the value.
			r := run(t, root, "parse", "--format", "json", parseParser, sample)
			if strings.Contains(r.stdout, c.value) {
				t.Fatalf("the output holds the value; the test needs an output that doesn't: %+v", r)
			}
			r = run(t, root, "parse", "--format", "json", "--source-map", parseParser, sample)
			if r.code != 3 || strings.Contains(r.stdout+r.stderr, c.value) {
				t.Fatalf("want exit 3 with the value masked: %+v", r)
			}
		})
	}
}

// A macro can make a value a field's name, which the source map's
// variables then name (the #25 rename aliasing); past a csv output the
// value is in the map only, and the guard blocks it (#630 review 2).
func TestParseSourceMapVariableNamedByAValueIsGuarded(t *testing.T) {
	const value = "10.0.3.77"
	root, _ := parseLibrary(t)
	dir := filepath.Join(root, parseParser)
	tmpl := `<macro>
def m(data):
    data[data["ip"]] = data.pop("name")
    return data
</macro>
<output name="o1" format="csv" path="intf" headers="status"/>
<group name="intf" macro="m" output="o1">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }}
</group>
`
	if err := os.WriteFile(filepath.Join(dir, "template.ttp"), []byte(tmpl), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "schema.yang")); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(t.TempDir(), "lab.txt")
	if err := os.WriteFile(sample, []byte("Gi0/0 "+value+" up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, root, "parse", "--format", "json", parseParser, sample); strings.Contains(r.stdout, value) {
		t.Fatalf("the output holds the value; the test needs an output that doesn't: %+v", r)
	}
	if r := run(t, root, "parse", "--format", "json", "--source-map", parseParser, sample); r.code != 3 || strings.Contains(r.stdout+r.stderr, value) {
		t.Fatalf("want exit 3 with the value masked: %+v", r)
	}
	// Accepted, the value is a variables key of the map.
	if r := run(t, root, "guard", "accept", parseParser+"/template.ttp", "--scope", "library", "--value", value, "--kind", "ipv4", "--reason", "lab", "--by", "Test Person"); r.code != 0 {
		t.Fatalf("accept: %+v", r)
	}
	if r := run(t, root, "parse", "--format", "json", "--source-map", parseParser, sample); r.code != 0 || !strings.Contains(r.stdout, `"`+value+`": {`) {
		t.Fatalf("after accepting: %+v", r)
	}
}

// #612: gottp parse --format json on a sample outside the library prints
// its result through the guard, whose pattern layer finds a dotted host
// name and a bare MAC in the output's strings: the command blocks (exit 3)
// with the value masked, and prints the result once it is accepted.
func TestParseOutsideSampleGuardsHostNamesAndBareMACs(t *testing.T) {
	for name, c := range map[string]struct{ variable, sample, value, kind string }{
		"dotted host": {`{{ peer | re("\\S+") }}`, "Gi0/0 core1.acme-cable.net up\n", "core1.acme-cable.net", "hostname"},
		"bare MAC":    {`{{ peer | re("[0-9a-f]{12}") }}`, "Gi0/0 3c22fb102030 up\n", "3c22fb102030", "mac"},
		"domain":      {`{{ peer | re("\\S+") }}`, "Gi0/0 acme-cable.net up\n", "acme-cable.net", "hostname"},
	} {
		t.Run(name, func(t *testing.T) {
			root, _ := parseLibrary(t)
			dir := filepath.Join(root, parseParser)
			tmpl := `<group name="intf">
{{ name | re("Gi\\S+") }} ` + c.variable + ` {{ status | WORD }}
</group>
`
			if err := os.WriteFile(filepath.Join(dir, "template.ttp"), []byte(tmpl), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, "schema.yang")); err != nil {
				t.Fatal(err)
			}
			sample := filepath.Join(t.TempDir(), "lab.txt")
			if err := os.WriteFile(sample, []byte(c.sample), 0o644); err != nil {
				t.Fatal(err)
			}
			r := run(t, root, "parse", "--format", "json", parseParser, sample)
			if r.code != 3 || strings.Contains(r.stdout+r.stderr, c.value) {
				t.Fatalf("want exit 3 with the value masked: %+v", r)
			}
			var res guard.Result
			if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || len(res.Findings) == 0 || res.Findings[0].Kind != c.kind {
				t.Fatalf("want a %s finding: %v\n%s", c.kind, err, r.stdout)
			}
			if r := run(t, root, "guard", "accept", parseParser+"/template.ttp", "--scope", "library", "--value", c.value, "--kind", c.kind, "--reason", "lab", "--by", "Test Person"); r.code != 0 {
				t.Fatalf("accept: %+v", r)
			}
			if r := run(t, root, "parse", "--format", "json", parseParser, sample); r.code != 0 || !strings.Contains(r.stdout, `"`+c.value+`"`) {
				t.Fatalf("after accepting: %+v", r)
			}
		})
	}
}
