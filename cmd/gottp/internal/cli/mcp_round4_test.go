package cli_test

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// The fourth review's fixtures: the lab library (hostsSample in lab-1)
// with a model-made template that puts the host names in a variable named
// x, which neither the guard's field layer nor the anonymizer knows as a
// host name.
const modelProvenance = "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n"

// heuristicProvenance is a template gottp's heuristic generator made and no
// person has approved: withheld exactly like a model's (every generated
// save needs a person's approval).
const heuristicProvenance = "  generator: heuristic\n  allowlist_version: 2\n  generator_version: generate-core/1\n"

// generatedProvenances are the generated, unapproved provenances each
// withholding test runs over.
var generatedProvenances = map[string]string{"model": modelProvenance, "heuristic": heuristicProvenance}

// xTmpl is the fixture's template with the host name in x, matched by re.
func xTmpl(re string) string {
	return "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ x | re(\"" + re + "\") }}\n</group>\n"
}

// loopOn is a macro that loops forever on a host name starting with first.
func loopOn(first string) string {
	return "def m(d):\n    if d.get(\"x\", \"\").startswith(\"" + first + "\"):\n        while True:\n            pass\n    return d\n"
}

var (
	jsonKey    = regexp.MustCompile(`"[a-z_]+":`)
	libraryVal = regexp.MustCompile(`"library_(digest|id)": "[^"]*"`)
)

// normalized is a reply with its library digest left out: hit and miss
// variants of a stored template differ in the template's bytes, so in the
// digest, and in nothing else.
func normalized(r toolResult) toolResult {
	r.text = libraryVal.ReplaceAllString(r.text, `"library_$1": ""`)
	if r.data != nil {
		r.data = withoutLibrary(r.data).(map[string]any)
	}
	return r
}

// withoutLibrary is v with every library_digest and library_id left out.
func withoutLibrary(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range v {
			if k != "library_digest" && k != "library_id" {
				out[k] = withoutLibrary(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = withoutLibrary(e)
		}
		return out
	}
	return v
}

// leaksIn is leaks over a reply whose JSON keys, library id and digest,
// and the fixture's fixed values are left out.
func leaksIn(r toolResult) bool {
	text := libraryVal.ReplaceAllString(r.text, "")
	text = jsonKey.ReplaceAllString(text, "")
	return leaks(text, mcpserver.AnonymizedNotice, mcpserver.ApprovalMessage, mcpserver.WithheldMessage,
		mcpserver.GuardBlockMessage, mcpserver.GuardBlockAdvice, mcpserver.GuardBlockAdviceAnonymized,
		hostsDir, labSamplePath, "Example OS", "show hosts", "show-hosts", "1.2(3)A", `"parsers"`, `"test"`, `"check"`, `"unapproved"`)
}

// Under --anonymize a model-made, unapproved parser is withheld exactly as
// without it: the anonymizer finds host names through the template's
// variable names, so x hid them from it, and read_parser and parse
// returned them raw.
func TestMCPAnonymizeWithholdsModelMade(t *testing.T) {
	for gen, prov := range generatedProvenances {
		t.Run(gen, func(t *testing.T) { testAnonymizeWithholds(t, prov) })
	}
}

func testAnonymizeWithholds(t *testing.T, prov string) {
	isolateConfig(t)
	root := labLibrary(t, prov)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	calls := []struct {
		tool string
		args map[string]any
		want string // "" for a reply that isn't blocked
	}{
		{"read_parser", map[string]any{"parser": hostsDir}, mcpserver.ApprovalMessage},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/" + labSample}, mcpserver.ApprovalMessage},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/no-such-sample"}, mcpserver.ApprovalMessage},
		{"parse", map[string]any{"parser": hostsDir, "sample": labSample}, mcpserver.WithheldMessage},
		{"parse", map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n"}, mcpserver.ApprovalMessage},
		{"parse", map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n", "template": xTmpl("[a-z0-9-]+")}, mcpserver.WithheldMessage},
		{"check", map[string]any{"parser": hostsDir}, mcpserver.ApprovalMessage},
		{"check", map[string]any{"parser": hostsDir, "template": xTmpl("[a-z0-9-]+")}, mcpserver.WithheldMessage},
		{"infer_schema", map[string]any{"parser": hostsDir}, mcpserver.ApprovalMessage},
		{"list_parsers", nil, ""},
		{"run_tests", nil, ""},
	}
	replies := map[string][]toolResult{}
	for _, variant := range []struct{ name, re string }{{"hit", "[a-z0-9-]+"}, {"miss", "x[a-z0-9-]+"}} {
		writeTree(t, root, map[string]string{hostsDir + "/template.ttp": xTmpl(variant.re)})
		cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
		for _, c := range calls {
			r := call(t, cs, c.tool, c.args)
			if c.want != "" && (!r.isError || !strings.Contains(r.text, c.want) || r.data != nil) {
				t.Errorf("%s %s %v: not withheld:\n%s", variant.name, c.tool, c.args, r.text)
			}
			if c.want == "" && r.isError {
				t.Errorf("%s %s: %s", variant.name, c.tool, r.text)
			}
			if !strings.HasPrefix(r.text, mcpserver.AnonymizedNotice) {
				t.Errorf("%s %s: not labelled anonymized", variant.name, c.tool)
			}
			if leaksIn(r) {
				t.Errorf("%s %s %v: the reply holds part of a host name:\n%s", variant.name, c.tool, c.args, r.text)
			}
			replies[variant.name] = append(replies[variant.name], normalized(r))
		}
	}
	for i, c := range calls {
		if !reflect.DeepEqual(replies["hit"][i], replies["miss"][i]) {
			t.Errorf("%s %v: the replies tell the probes apart:\nhit  %+v\nmiss %+v", c.tool, c.args, replies["hit"][i], replies["miss"][i])
		}
	}
}

// list_parsers and run_tests don't run a model-made, unapproved parser's
// template: it is reported from its manifest alone, so a macro that loops
// on a host name starting with c can't tell, by the time the call takes
// or a limit's error, whether one does.
func TestMCPUnapprovedListAndTestsRunNoTemplate(t *testing.T) {
	for gen, prov := range generatedProvenances {
		t.Run(gen, func(t *testing.T) { testUnapprovedListAndTests(t, prov) })
	}
}

func testUnapprovedListAndTests(t *testing.T, prov string) {
	isolateConfig(t)
	root := labLibrary(t, prov)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	for _, anonymize := range []bool{false, true} {
		replies := map[string][]toolResult{}
		for _, first := range []string{"c", "x"} {
			writeTree(t, root, map[string]string{hostsDir + "/template.ttp": hostsTmplWith(loopOn(first), "x", "")})
			// A time limit shorter than the sandbox's step limit on a
			// macro call (about 0.7 s): a parse of the looping macro would
			// run into it and fail the call.
			cs := connect(t, cli.MCPConfig{Library: root, Anonymize: anonymize, ParseTimeout: 100 * time.Millisecond})
			for _, tool := range []string{"list_parsers", "run_tests"} {
				start := time.Now()
				r := call(t, cs, tool, nil)
				if d := time.Since(start); d >= 500*time.Millisecond {
					t.Errorf("anonymize %v, probe %s, %s: took %s: the template ran", anonymize, first, tool, d)
				}
				if r.isError || leaksIn(r) {
					t.Errorf("anonymize %v, probe %s, %s: %+v", anonymize, first, tool, r)
				}
				replies[first] = append(replies[first], normalized(r))
			}
		}
		list, tests := replies["c"][0], replies["c"][1]
		if !strings.Contains(list.text, `"samples": 1,`) || !strings.Contains(list.text, `"status": "unapproved"`) || list.data["passed"] != false {
			t.Errorf("anonymize %v: list_parsers: %s", anonymize, list.text)
		}
		if !strings.Contains(tests.text, `"parsers_unapproved": 1,`) || !strings.Contains(tests.text, `"samples_unapproved": 1,`) || strings.Contains(tests.text, "the checks can't run") {
			t.Errorf("anonymize %v: run_tests: %s", anonymize, tests.text)
		}
		for i := range replies["c"] {
			if !reflect.DeepEqual(replies["c"][i], replies["x"][i]) {
				t.Errorf("anonymize %v: the replies tell the probes apart:\nhit  %+v\nmiss %+v", anonymize, replies["c"][i], replies["x"][i])
			}
		}
	}
}

// read_parser with a sample id, on a parser whose samples MCP withholds,
// gives one fixed reply whatever the id: the parser's own blocked reply,
// so the model can't tell whether a sample name exists.
func TestMCPSampleIDOnWithheldParser(t *testing.T) {
	for name, prov := range map[string]string{
		"person-made, guard-blocked": "  generator: human\n",
		"model-made, unapproved":     modelProvenance,
		"heuristic, unapproved":      heuristicProvenance,
	} {
		t.Run(name, func(t *testing.T) {
			root := labLibrary(t, prov)
			cs := connect(t, cli.MCPConfig{Library: root})
			whole := call(t, cs, "read_parser", map[string]any{"parser": hostsDir})
			if !whole.isError || whole.data != nil {
				t.Fatalf("read_parser: not withheld: %+v", whole)
			}
			// lab-1 exists; core-rtr1 is a host name in it; the others
			// don't exist.
			for _, id := range []string{labSample, "no-such-sample", "core-rtr1", "co"} {
				r := call(t, cs, "read_parser", map[string]any{"parser": hostsDir + "/samples/" + id})
				if !reflect.DeepEqual(r, whole) {
					t.Errorf("sample %s: not the parser's reply:\n%+v\nwant %+v", id, r, whole)
				}
				if leaksIn(r) {
					t.Errorf("sample %s: the reply holds part of a host name:\n%s", id, r.text)
				}
			}
			// parse names a sample: the fixed refusal, whatever the name.
			hit := call(t, cs, "parse", map[string]any{"parser": hostsDir, "sample": labSample})
			miss := call(t, cs, "parse", map[string]any{"parser": hostsDir, "sample": "no-such-sample"})
			if !hit.isError || hit.text != mcpserver.WithheldMessage+" (parser "+hostsDir+")" || !reflect.DeepEqual(hit, miss) || leaksIn(hit) {
				t.Errorf("parse by sample name:\nhit  %+v\nmiss %+v", hit, miss)
			}
		})
	}
	// A parser whose samples are served still says when a sample doesn't
	// exist.
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})
	if r := call(t, cs, "read_parser", map[string]any{"parser": mcpParser + "/samples/no-such-sample"}); !r.isError || !strings.Contains(r.text, `has no sample "no-such-sample"`) {
		t.Errorf("a missing sample of a served parser: %+v", r)
	}
	if r := call(t, cs, "read_parser", map[string]any{"parser": mcpParser + "/samples/edge-1"}); r.isError {
		t.Errorf("a sample of a served parser: %+v", r)
	}
}
