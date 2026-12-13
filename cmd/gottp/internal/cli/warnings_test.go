package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// warnVars is a <vars> line no variable reads: an allowlist breach, which
// only warns in a human-made template (a draft over MCP, or a generated
// template, fails on it). It adds nothing to the output.
const warnVars = "<vars>note = \"edge\"</vars>\n"

// warn2Vars breaches the allowlist twice.
const warn2Vars = "<vars>\nnote = \"edge\"\nsite = \"core\"\n</vars>\n"

// warnTmpl is goodTmpl with warnVars: it passes with one gate 1 warning.
const warnTmpl = warnVars + goodTmpl

// warnLibrary is testLibrary with tArp's template warning once.
func warnLibrary(t *testing.T) string {
	t.Helper()
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/template.ttp": warnTmpl})
	return root
}

// testJSON is the part of a test result the warning counts live in.
type testJSON struct {
	Passed             bool `json:"passed"`
	PassedWithWarnings bool `json:"passed_with_warnings"`
	Summary            struct {
		ParsersPassed             int `json:"parsers_passed"`
		ParsersPassedWithWarnings int `json:"parsers_passed_with_warnings"`
		ParserWarnings            int `json:"parser_warnings"`
		LibraryWarnings           int `json:"library_warnings"`
	} `json:"summary"`
	Parsers []struct {
		Warnings []any `json:"warnings"`
	} `json:"parsers"`
}

func decodeTest(t *testing.T, stdout string) testJSON {
	t.Helper()
	var v testJSON
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("not a test result: %v\n%s", err, stdout)
	}
	return v
}

// A parser that passes with warnings says how many on its verdict line,
// and the summary counts the parsers that passed with warnings. The exit
// code is unchanged: 0.
func TestTestVerdictCountsWarnings(t *testing.T) {
	root := warnLibrary(t)
	r := runTest(t, root)
	if r.code != cli.ExitOK {
		t.Fatalf("warnings must not change the exit code: %+v", r)
	}
	for _, want := range []string{
		"ok   " + tArp + " (1 sample, 1 warning)\n",
		"  WARN allowlist",
		"ok   " + tInterfaces + " (2 samples)\n",
		"ok   " + tOther + " (1 sample)\n",
		"3 parsers: 3 passed (1 with warnings), 0 failed.",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("want %q in:\n%s", want, r.stdout)
		}
	}
}

// Without a warning the lines are as before.
func TestTestVerdictWithoutWarningsUnchanged(t *testing.T) {
	root := testLibrary(t)
	r := runTest(t, root)
	if r.code != cli.ExitOK {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(r.stdout, "warning") {
		t.Errorf("no warning, no count:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "ok   "+tArp+" (1 sample)\n") || !strings.Contains(r.stdout, "3 parsers: 3 passed, 0 failed.") {
		t.Errorf("lines changed:\n%s", r.stdout)
	}
}

// Several warnings on one parser are counted, in the plural.
func TestTestVerdictCountsSeveralWarnings(t *testing.T) {
	root := testLibrary(t)
	writeTree(t, root, map[string]string{tArp + "/template.ttp": warn2Vars + goodTmpl})
	r := runTest(t, root, "--format", "json")
	if r.code != cli.ExitOK {
		t.Fatalf("%+v", r)
	}
	v := decodeTest(t, r.stdout)
	n := 0
	for _, p := range v.Parsers {
		n += len(p.Warnings)
	}
	if n < 2 || v.Summary.ParserWarnings != n {
		t.Fatalf("summary.parser_warnings %d, the parsers hold %d (want at least 2)", v.Summary.ParserWarnings, n)
	}
	r = runTest(t, root)
	if want := "ok   " + tArp + " (1 sample, " + itoa(n) + " warnings)\n"; !strings.Contains(r.stdout, want) {
		t.Errorf("want %q in:\n%s", want, r.stdout)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// The JSON result carries the same counts.
func TestTestJSONCountsWarnings(t *testing.T) {
	root := warnLibrary(t)
	r := runTest(t, root, "--format", "json")
	if r.code != cli.ExitOK {
		t.Fatalf("%+v", r)
	}
	v := decodeTest(t, r.stdout)
	if !v.Passed || !v.PassedWithWarnings || v.Summary.ParsersPassed != 3 || v.Summary.ParsersPassedWithWarnings != 1 || v.Summary.ParserWarnings != 1 || v.Summary.LibraryWarnings != 0 {
		t.Fatalf("counts: %+v\n%s", v, r.stdout)
	}

	clean := testLibrary(t)
	r = runTest(t, clean, "--format", "json")
	v = decodeTest(t, r.stdout)
	if r.code != cli.ExitOK || !v.Passed || v.PassedWithWarnings || v.Summary.ParsersPassedWithWarnings != 0 || v.Summary.ParserWarnings != 0 {
		t.Fatalf("clean counts: %+v", v)
	}
	for _, key := range []string{`"passed_with_warnings": false`, `"parsers_passed_with_warnings": 0`, `"parser_warnings": 0`, `"library_warnings": 0`} {
		if !strings.Contains(r.stdout, key) {
			t.Errorf("want %s in:\n%s", key, r.stdout)
		}
	}
}

// --strict makes any warning fail the run, and says why; the output is
// the same.
func TestTestStrictFailsOnWarnings(t *testing.T) {
	root := warnLibrary(t)
	plain := runTest(t, root)
	r := runTest(t, root, "--strict")
	if r.code != cli.ExitCheckFailed {
		t.Fatalf("--strict with a warning: want exit 1, got %+v", r)
	}
	if !strings.Contains(r.stderr, "--strict") || !strings.Contains(r.stderr, "1 warning") || !strings.Contains(r.stderr, "(listed above)") {
		t.Errorf("stderr should say why, and where the warnings are:\n%s", r.stderr)
	}
	if !strings.Contains(r.stdout, "ok   "+tArp+" (1 sample, 1 warning)\n") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if strings.Contains(plain.stderr, "--strict") {
		t.Errorf("without --strict nothing is said:\n%s", plain.stderr)
	}

	j := runTest(t, root, "--strict", "--format", "json")
	if j.code != cli.ExitCheckFailed || !strings.Contains(j.stderr, "--strict") {
		t.Fatalf("--strict --format json: %+v", j)
	}
	// The warnings are in the JSON on stdout, not listed above.
	if strings.Contains(j.stderr, "listed above") || !strings.Contains(j.stderr, "parsers[].warnings") {
		t.Errorf("--strict --format json: stderr should point at the JSON result:\n%s", j.stderr)
	}
	if v := decodeTest(t, j.stdout); v.Summary.ParserWarnings != 1 {
		t.Fatalf("json: %+v", v)
	}

	// No warning: --strict passes.
	clean := testLibrary(t)
	if r := runTest(t, clean, "--strict"); r.code != cli.ExitOK || r.stderr != "" {
		t.Fatalf("--strict without a warning: %+v", r)
	}
}

// --strict on a run that already fails keeps exit 1.
func TestTestStrictKeepsFailure(t *testing.T) {
	root := warnLibrary(t)
	writeTree(t, root, map[string]string{tInterfaces + "/expected/edge-1.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)})
	for _, args := range [][]string{nil, {"--strict"}} {
		if r := runTest(t, root, args...); r.code != cli.ExitCheckFailed {
			t.Fatalf("%v: want exit 1, got %+v", args, r)
		}
	}
}

// The MCP replies that report gate results carry the warning count and
// passed_with_warnings. The warning is in the stored, human-made template:
// a draft over MCP fails on an allowlist breach.
func TestMCPRepliesCountWarnings(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root})

	r := call(t, cs, "check", map[string]any{"parser": mcpParser})
	if r.isError || r.data["passed"] != true || r.data["warning_count"] != float64(0) || r.data["passed_with_warnings"] != false {
		t.Fatalf("check without a warning: %s", r.text)
	}
	r = call(t, cs, "parse", map[string]any{"parser": mcpParser, "sample": "edge-1"})
	if r.isError || r.data["passed"] != true || r.data["warning_count"] != float64(0) || r.data["passed_with_warnings"] != false {
		t.Fatalf("parse without a warning: %s", r.text)
	}
	r = call(t, cs, "run_tests", nil)
	sum, _ := r.data["summary"].(map[string]any)
	if r.isError || r.data["passed"] != true || r.data["passed_with_warnings"] != false || sum["parser_warnings"] != float64(0) || sum["parsers_passed_with_warnings"] != float64(0) {
		t.Fatalf("run_tests without a warning: %s", r.text)
	}
	// summary.warnings would read as len(warnings), the library's load
	// warnings; the parsers' sum is parser_warnings.
	if _, has := sum["warnings"]; has {
		t.Errorf("run_tests summary has a warnings key: %s", r.text)
	}

	writeTree(t, root, map[string]string{mcpParser + "/template.ttp": warnTmpl})
	r = call(t, cs, "check", map[string]any{"parser": mcpParser})
	if r.isError || r.data["passed"] != true || r.data["warning_count"] != float64(1) || r.data["passed_with_warnings"] != true {
		t.Fatalf("check with a warning: %s", r.text)
	}
	if ws, _ := r.data["warnings"].([]any); len(ws) != 1 {
		t.Fatalf("check keeps its warnings list: %s", r.text)
	}
	r = call(t, cs, "parse", map[string]any{"parser": mcpParser, "sample": "edge-1"})
	if r.isError || r.data["passed"] != true || r.data["warning_count"] != float64(1) || r.data["passed_with_warnings"] != true {
		t.Fatalf("parse with a warning: %s", r.text)
	}
	r = call(t, cs, "run_tests", nil)
	sum, _ = r.data["summary"].(map[string]any)
	if r.isError || r.data["passed"] != true || r.data["passed_with_warnings"] != true || sum["parser_warnings"] != float64(1) || sum["parsers_passed_with_warnings"] != float64(1) {
		t.Fatalf("run_tests with a warning: %s", r.text)
	}
}

// A failing check with warnings is not passed_with_warnings.
func TestMCPFailingCheckIsNotPassedWithWarnings(t *testing.T) {
	root := approvedLibrary(t)
	writeTree(t, root, map[string]string{mcpParser + "/template.ttp": warnTmpl, mcpParser + "/expected/edge-1.json": strings.Replace(testApproved, `"up"`, `"down"`, 1)})
	cs := connect(t, cli.MCPConfig{Library: root})
	r := call(t, cs, "check", map[string]any{"parser": mcpParser})
	if r.isError || r.data["passed"] != false || r.data["warning_count"] != float64(1) || r.data["passed_with_warnings"] != false {
		t.Fatalf("failing check: %s", r.text)
	}
	r = call(t, cs, "run_tests", nil)
	sum, _ := r.data["summary"].(map[string]any)
	if r.isError || r.data["passed"] != false || r.data["passed_with_warnings"] != false || sum["parser_warnings"] != float64(1) || sum["parsers_passed_with_warnings"] != float64(0) {
		t.Fatalf("failing run_tests: %s", r.text)
	}
}

// save_parser's reply carries the counts too.
func TestMCPSaveCountsWarnings(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	r := call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "2.0(1)", "command": "show clock",
		"template": clockTmpl, "model_id": "example-model",
	})
	if r.isError || r.data["saved"] != true || r.data["warning_count"] != float64(0) || r.data["passed_with_warnings"] != false {
		t.Fatalf("save_parser: %s", r.text)
	}
}

// The descriptions of the tools that report gate results say a result
// with warnings isn't finished.
func TestMCPDescriptionsSayWarningsAreNotFinished(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"check": true, "parse": true, "run_tests": true, "save_parser": true}
	for _, tool := range res.Tools {
		has := strings.Contains(tool.Description, mcpserver.WarningsNotFinished)
		if want[tool.Name] != has {
			t.Errorf("%s: holds the warnings note %v, want %v", tool.Name, has, want[tool.Name])
		}
		delete(want, tool.Name)
	}
	if len(want) > 0 {
		t.Errorf("tools missing: %v", want)
	}
}
