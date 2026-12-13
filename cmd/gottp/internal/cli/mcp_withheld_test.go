package cli_test

import (
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// The lab fixture is the hosts fixture (hostsTmpl over
// hostsSample) with its sample named lab-1, so no file path the replies
// name shares a prefix with a host name.
const (
	labSample     = "lab-1"
	labSamplePath = hostsDir + "/samples/lab-1.txt"
)

func labLibrary(t *testing.T, provenance string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + provenance +
			"samples:\n  " + labSample + ":\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		hostsDir + "/template.ttp": hostsTmpl,
		labSamplePath:              hostsSample,
	})
	return root
}

// leaks reports whether text, less the fixed parts given, holds a host
// name of the fixture or any prefix of 2 or more characters of one.
func leaks(text string, fixed ...string) bool {
	for _, f := range fixed {
		text = strings.ReplaceAll(text, f, "")
	}
	for _, h := range hostNames {
		for k := 2; k <= len(h); k++ {
			if strings.Contains(text, h[:k]) {
				return true
			}
		}
	}
	return false
}

// hostsTmplWith is the hosts fixture's template with the host name's
// variable piped through more, and the group running macro when given.
func hostsTmplWith(macro, variable, more string) string {
	t := "<group name=\"hosts*\">\n"
	if macro != "" {
		t = "<macro>\n" + macro + "</macro>\n<group name=\"hosts*\" macro=\"m\">\n"
	}
	return t + "interface {{ name | re(\"Gi\\\\S+\") }} host {{ " + variable + " | re(\"[a-z0-9-]+\")" + more + " }}\n</group>\n"
}

// check, parse and infer_schema with a draft template, and parse with a
// sample name, on a parser whose samples MCP withholds, refuse with one
// fixed message before anything parses the samples: no error message,
// preview, count or timing of the draft over them can tell a probe that
// matches a host name from one that doesn't.
func TestMCPDraftOnWithheldParserIsRefusedUpFront(t *testing.T) {
	failMacro := func(prefix string) string {
		return "def m(d):\n    fail(\"" + prefix + "\" + d.get(\"x\", \"\"))\n"
	}
	loopMacro := func(first string) string {
		return "def m(d):\n    if d.get(\"x\", \"\").startswith(\"" + first + "\"):\n        while True:\n            pass\n    return d\n"
	}
	resub := func(k, re string) string {
		return "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"" + re + "\") | resub(\"^.{" + k + "}\", \"\") | append(\"QQQQQQQQQQQQ\") }}\n</group>\n"
	}
	type probe struct {
		name      string
		tool      string
		hit, miss map[string]any
	}
	draftCalls := func(name, hit, miss string) []probe {
		var out []probe
		for _, tool := range []string{"check", "infer_schema"} {
			out = append(out, probe{name, tool, map[string]any{"parser": hostsDir, "template": hit}, map[string]any{"parser": hostsDir, "template": miss}})
		}
		out = append(out,
			probe{name, "parse", map[string]any{"parser": hostsDir, "sample": labSample, "template": hit}, map[string]any{"parser": hostsDir, "sample": labSample, "template": miss}},
			probe{name, "parse", map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n", "template": hit}, map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n", "template": miss}},
		)
		return out
	}
	var probes []probe
	// The guard's problem message quoted the macro's failure.
	probes = append(probes, draftCalls("macro fail", hostsTmplWith(failMacro("V="), "x", ""), hostsTmplWith(failMacro("W="), "x", ""))...)
	// Previews of a resub'd value.
	for _, k := range []string{"0", "3", "6"} {
		probes = append(probes, draftCalls("resub "+k, resub(k, "[a-z0-9-]+"), resub(k, "x[a-z0-9-]+"))...)
	}
	// The number of findings.
	probes = append(probes, draftCalls("finding count", hostsProbe("c"), hostsProbe("x"))...)
	// Timing: a macro that loops only on a host name starting with c.
	probes = append(probes, draftCalls("timing", hostsTmplWith(loopMacro("c"), "x", ""), hostsTmplWith(loopMacro("x"), "x", ""))...)
	// A sample name that exists, and one that doesn't.
	probes = append(probes, probe{"sample name", "parse", map[string]any{"parser": hostsDir, "sample": labSample}, map[string]any{"parser": hostsDir, "sample": "no-such-sample"}})

	for name, prov := range map[string]string{
		"person-made, guard-blocked": "  generator: human\n",
		"model-made, unapproved":     "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n",
		"heuristic, unapproved":      heuristicProvenance,
	} {
		t.Run(name, func(t *testing.T) {
			root := labLibrary(t, prov)
			// A short time limit: a parse of the looping macro would
			// run into it.
			cs := connect(t, cli.MCPConfig{Library: root, ParseTimeout: 2 * time.Second})
			want := mcpserver.WithheldMessage + " (parser " + hostsDir + ")"
			for _, p := range probes {
				start := time.Now()
				hit := call(t, cs, p.tool, p.hit)
				if d := time.Since(start); d >= time.Second {
					t.Errorf("%s %s: took %s: something parsed the samples", p.name, p.tool, d)
				}
				miss := call(t, cs, p.tool, p.miss)
				if !hit.isError || hit.text != want || hit.data != nil {
					t.Errorf("%s %s: not the fixed refusal:\n%s", p.name, p.tool, hit.text)
				}
				if !reflect.DeepEqual(hit, miss) {
					t.Errorf("%s %s: the replies tell the probes apart:\nhit  %+v\nmiss %+v", p.name, p.tool, hit, miss)
				}
				if leaks(hit.text, mcpserver.WithheldMessage, hostsDir) || leaks(miss.text, mcpserver.WithheldMessage, hostsDir) {
					t.Errorf("%s %s: the reply holds part of a host name", p.name, p.tool)
				}
			}
		})
	}
}

// Every MCP guard block is a fixed message and the paths of the files
// involved: no masked preview, finding count, pointer or problem message.
func TestMCPGuardBlockCarriesNoDetails(t *testing.T) {
	root := labLibrary(t, "  generator: human\n")
	cs := connect(t, cli.MCPConfig{Library: root})
	want := mcpserver.GuardBlockMessage + " " + labSamplePath + ". " + mcpserver.GuardBlockAdvice
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"read_parser", map[string]any{"parser": hostsDir}},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/" + labSample}},
		{"check", map[string]any{"parser": hostsDir}},
		{"infer_schema", map[string]any{"parser": hostsDir}},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || r.text != want || r.data != nil {
			t.Errorf("%s %v: not the fixed block:\n%s", c.name, c.args, r.text)
		}
		if leaks(r.text, mcpserver.GuardBlockMessage, mcpserver.GuardBlockAdvice, labSamplePath) {
			t.Errorf("%s: the block holds part of a host name", c.name)
		}
	}
}

// The guard's "can't check it by variable" problem quotes no engine error
// in the command line's output either: a macro whose failure quotes the
// sample's host name.
func TestGuardProblemQuotesNoEngineError(t *testing.T) {
	root := labLibrary(t, "  generator: human\n")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": hostsTmplWith("def m(d):\n    fail(\"V=\" + d.get(\"hostname\", \"\"))\n", "hostname", "")})
	for _, args := range [][]string{{"guard"}, {"guard", "--format", "json"}} {
		r := run(t, root, args...)
		if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "the template couldn't read example-os/commands/show-hosts/samples/1-2-3-a/lab-1.txt, so the guard can't check it by variable") {
			t.Fatalf("%v: %+v", args, r)
		}
		if holdsHostName(r.stdout+r.stderr) || strings.Contains(r.stdout+r.stderr, "V=") {
			t.Errorf("%v: quotes the engine's error:\n%s%s", args, r.stdout, r.stderr)
		}
	}
}

// A parser whose current template a model made, and no person has
// approved since, never has its samples or reports built from them
// returned, whether or not the server anonymizes.
func TestMCPModelMadeTemplateNeedsAPerson(t *testing.T) {
	// The template a model wrote, with the host names in x.
	root := hostsLibrary(t, "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": hostsRenamed})
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	approve, refused := "a person must approve", mcpserver.WithheldMessage
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"read_parser", map[string]any{"parser": hostsDir}, approve},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}, approve},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}, refused},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1", "template": hostsTmpl}, refused},
		{"check", map[string]any{"parser": hostsDir}, approve},
		{"check", map[string]any{"parser": hostsDir, "template": hostsRenamed}, refused},
		{"infer_schema", map[string]any{"parser": hostsDir}, approve},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.Contains(r.text, c.want) || holdsHostName(r.text) || r.data != nil {
			t.Errorf("%s %v: not blocked:\n%s", c.name, c.args, r.text)
		}
	}
	if r := call(t, cs, "run_tests", nil); holdsHostName(r.text) {
		t.Errorf("run_tests holds a host name:\n%s", r.text)
	}
	if r := call(t, cs, "list_parsers", nil); r.isError || holdsHostName(r.text) {
		t.Errorf("list_parsers: %+v", r)
	}

	// A failure report of such a parser is withheld from a run.
	root = approvedLibrary(t)
	cs = connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	if r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": renamedTmpl}); r.isError {
		t.Fatalf("save_parser: %s", r.text)
	}
	if r := call(t, cs, "run_tests", nil); r.isError || strings.Contains(r.text, "192.0.2.1") || strings.Contains(r.text, `"reports": [{`) {
		t.Fatalf("run_tests with a report of a model-made template: %+v", r)
	}

	// The test is provenance: a generated template (heuristic, model or
	// hybrid), not edited by a person, with no accepted time.
	for prov, blocked := range map[string]bool{
		"  generator: model\n  allowlist_version: 2\n":                                           true,
		"  generator: hybrid\n  allowlist_version: 2\n":                                          true,
		"  generator: model\n  allowlist_version: 2\n  human_edited: true\n":                     false,
		"  generator: model\n  allowlist_version: 2\n  accepted: \"2026-12-01T09:00:00Z\"\n":     false,
		"  generator: heuristic\n  allowlist_version: 2\n":                                       true,
		"  generator: heuristic\n  allowlist_version: 2\n  accepted: \"2026-12-01T09:00:00Z\"\n": false,
		"  generator: human\n": false,
	} {
		root := hostsLibrary(t, prov)
		r := call(t, connect(t, cli.MCPConfig{Library: root}), "read_parser", map[string]any{"parser": hostsDir})
		if got := strings.Contains(r.text, "a person must approve"); got != blocked {
			t.Errorf("provenance %q: approval block %v, want %v:\n%s", prov, got, blocked, r.text)
		}
		// Either way the host names don't leave: the guard blocks them.
		if holdsHostName(r.text) {
			t.Errorf("provenance %q: the response holds a host name", prov)
		}
	}

	// With --anonymize it is withheld too (see
	// TestMCPAnonymizeWithholdsModelMade).
	isolateConfig(t)
	root = hostsLibrary(t, "  generator: model\n  allowlist_version: 2\n")
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := call(t, connect(t, cli.MCPConfig{Library: root, Anonymize: true}), "read_parser", map[string]any{"parser": hostsDir})
	if !r.isError || holdsHostName(r.text) || !strings.Contains(r.text, "a person must approve") {
		t.Fatalf("read_parser --anonymize: %+v", r)
	}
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
