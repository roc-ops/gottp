package cli_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/parser"
)

// The review fixture (its template in a group, so that a model's template
// passes gate 1): a parser whose samples hold host names but no address, so only the guard's field layer (through the stored template's
// hostname variable) can find them.
const (
	hostsDir    = "example-os/1-2-3-a/show-hosts"
	hostsTmpl   = "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }}\n</group>\n"
	hostsSample = "interface Gi0/0 host core-rtr1\ninterface Gi0/1 host edge-sw2\n"
	// hostsRenamed is hostsTmpl with hostname renamed to x: the field
	// layer no longer knows the values are host names.
	hostsRenamed = "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ x | re(\"[a-z0-9-]+\") }}\n</group>\n"
)

var hostNames = []string{"core-rtr1", "edge-sw2"}

// hostsLibrary holds the review fixture's parser with one unapproved
// sample, made with the given provenance (YAML lines under provenance:).
func hostsLibrary(t *testing.T, provenance string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	if provenance == "" {
		provenance = "  generator: human\n"
	}
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + provenance +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		hostsDir + "/template.ttp":       hostsTmpl,
		hostsDir + "/samples/edge-1.txt": hostsSample,
	})
	return root
}

func holdsHostName(text string) bool {
	for _, v := range hostNames {
		if strings.Contains(text, v) {
			return true
		}
	}
	return false
}

// A draft template doesn't switch off the field layer: on a parser whose
// samples the guard blocks through the stored parser, a draft (whatever it
// calls its variables) is refused before it runs.
func TestMCPDraftKeepsTheFieldLayer(t *testing.T) {
	root := hostsLibrary(t, "")
	cs := connect(t, cli.MCPConfig{Library: root})
	matchNothing := "<group name=\"g\">\nzzz {{ a | WORD }}\n</group>\n"
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1", "template": hostsRenamed}},
		{"check", map[string]any{"parser": hostsDir, "template": matchNothing}},
		{"check", map[string]any{"parser": hostsDir, "template": hostsRenamed}},
		{"infer_schema", map[string]any{"parser": hostsDir, "template": hostsRenamed}},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.HasPrefix(r.text, mcpserver.WithheldMessage) || holdsHostName(r.text) {
			t.Errorf("%s %v: not refused:\n%s", c.name, c.args, r.text)
		}
	}
}

// exclude("<text>") can't serve as an oracle for what a sample holds: a
// draft over a stored parser is blocked whether or not the sample holds
// the text.
func TestMCPExcludeIsNoOracle(t *testing.T) {
	root := hostsLibrary(t, "")
	cs := connect(t, cli.MCPConfig{Library: root})
	probe := func(guess string) [2]toolResult {
		tmpl := "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ x | re(\"[a-z0-9-]+\") | exclude(\"" + guess + "\") }}\n</group>\n"
		return [2]toolResult{
			call(t, cs, "check", map[string]any{"parser": hostsDir, "template": tmpl}),
			call(t, cs, "parse", map[string]any{"parser": hostsDir, "sample": "edge-1", "template": tmpl}),
		}
	}
	hit, miss := probe("core-rtr1"), probe("no-such-host")
	for i := range hit {
		if !hit[i].isError || !miss[i].isError {
			t.Fatalf("a probe isn't blocked:\nhit %s\nmiss %s", hit[i].text, miss[i].text)
		}
		if hit[i].text != miss[i].text {
			t.Errorf("the blocks differ, so they tell the probes apart:\nhit %s\nmiss %s", hit[i].text, miss[i].text)
		}
	}
}

// save_parser may only add sensitive tags: none, removing a tag or
// changing its kind are a person's.
func TestMCPSensitiveTagsAreAddOnly(t *testing.T) {
	// A parser whose samples MCP serves (save_parser refuses any other),
	// with a tag on a variable its samples have no value for.
	root := approvedLibrary(t)
	p := filepath.Join(root, filepath.FromSlash(mcpParser), "manifest.yaml")
	b, _ := os.ReadFile(p)
	writeTree(t, root, map[string]string{mcpParser + "/manifest.yaml": string(b) + "sensitive:\n  serial: serial\n"})
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	save := func(sensitive map[string]any) toolResult {
		return call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": goodTmpl, "sensitive": sensitive})
	}
	for why, tags := range map[string]map[string]any{
		"none":           {"serial": "serial", "status": "none"},
		"removing a tag": {"status": "hostname"},
		"no tags":        {},
		"another kind":   {"serial": "secret"},
	} {
		if r := save(tags); !r.isError || !strings.Contains(r.text, "sensitive") {
			t.Errorf("%s: not refused: %+v", why, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save wrote")
	}
	// Adding a tag, keeping the existing one, is the LLM's to do.
	if r := save(map[string]any{"serial": "serial", "x": "hostname"}); r.isError {
		t.Fatalf("adding a tag: %s", r.text)
	}
	got, err := parser.Load(os.DirFS(root), mcpParser)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"serial": "serial", "x": "hostname"}; !reflect.DeepEqual(got.Manifest.Sensitive, want) {
		t.Fatalf("sensitive: %v, want %v", got.Manifest.Sensitive, want)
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

// save_parser guards its whole reply before it writes: a reply the guard
// would block refuses the save, and nothing is written.
func TestMCPSaveGuardsBeforeWriting(t *testing.T) {
	root := approvedLibrary(t)
	// A note in the parser folder holding an address: the guard finds it
	// in the folder read_parser returns, so the parser's samples are
	// withheld and the save is refused before any gate runs.
	writeTree(t, root, map[string]string{mcpParser + "/NOTES.md": "lab router at 10.0.3.77\n"})
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	// The gates pass, so without the guard the files would be written.
	r := call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief",
		"template": goodTmpl,
	})
	if !r.isError || r.text != mcpserver.SaveWithheldMessage || strings.Contains(r.text, "10.0.3.77") {
		t.Fatalf("save_parser: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a save whose reply was blocked wrote")
	}
}

// Inputs and parses are bounded: an input over 1 MiB, or a parse past the
// time limit, is a call failure.
func TestMCPLimits(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true, ParseTimeout: 100 * time.Millisecond})
	big := strings.Repeat("x", 1<<20+1)
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"parse", map[string]any{"parser": mcpParser, "text": big}},
		{"parse", map[string]any{"parser": mcpParser, "text": "x\n", "template": big}},
		{"parse", map[string]any{"parser": mcpParser, "text": "x\n", "template": goodTmpl, "schema": big}},
		{"check", map[string]any{"parser": mcpParser, "template": big}},
		{"infer_schema", map[string]any{"parser": mcpParser, "template": big}},
		{"save_parser", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": big}},
		{"save_parser", map[string]any{"platform": "Example OS", "software_version": "2.0", "command": "show clock", "template": clockTmpl, "schema": big}},
	} {
		if r := call(t, cs, c.name, c.args); !r.isError || !strings.Contains(r.text, "1 MiB") {
			t.Errorf("%s: an input over 1 MiB: %+v", c.name, r.text[:min(len(r.text), 300)])
		}
	}
	loop := "<macro>\ndef m(d):\n    while True:\n        pass\n</macro>\n<group name=\"interface*\" macro=\"m\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"parse", map[string]any{"text": "Gi0/0 192.0.2.1 up\n", "template": loop}},
		{"check", map[string]any{"parser": mcpParser, "template": loop}},
	} {
		start := time.Now()
		r := call(t, cs, c.name, c.args)
		if !r.isError || !strings.Contains(r.text, "time limit") {
			t.Errorf("%s: a parse past the time limit: %+v", c.name, r)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s took %s", c.name, d)
		}
	}
}

// save_parser edits the manifest in place: comments and key order stay.
func TestMCPSaveKeepsManifestLayout(t *testing.T) {
	root := approvedLibrary(t)
	manifest := "# The interfaces table.\nformat_version: 1\nplatform: Example OS # as platform.yaml says\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nsamples:\n  # from the lab\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\nprovenance:\n  generator: human\n"
	writeTree(t, root, map[string]string{mcpParser + "/manifest.yaml": manifest})
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	if r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": goodTmpl, "sensitive": map[string]any{"name": "hostname"}}); r.isError {
		t.Fatalf("save_parser: %s", r.text)
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(mcpParser), "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"# The interfaces table.\nformat_version: 1\nplatform: Example OS # as platform.yaml says\n", "samples:\n  # from the lab\n  edge-1:\n", "\nprovenance:\n  generator: model\n", "    generator: human\n", "sensitive:\n  name: hostname\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("the manifest lost %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "samples:") > strings.Index(got, "provenance:") {
		t.Errorf("the keys moved:\n%s", got)
	}
}

// With --anonymize, a sample the anonymizer can't prove is never served:
// it is left out of the copy, and no acceptance (anonymized ones included)
// brings it back.
func TestMCPAnonymizeNeverServesALeftSample(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	writeTree(t, root, map[string]string{
		aDir + "/expected/edge-2.json": "[{}]\n",
		// An anonymized acceptance of the raw sample's address.
		aDir + "/guard.yaml": "format_version: 1\naccepted:\n  - value: 172.20.1.9\n    kind: anonymized\n    scope: samples/edge-2.txt\n    reason: a fake\n    accepted_by: Example Person\n    accepted_at: \"2026-12-01T09:00:00Z\"\n",
	})
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": aDir}},
		{"read_parser", map[string]any{"parser": aDir + "/samples/edge-2"}},
		{"parse", map[string]any{"parser": aDir, "sample": "edge-2"}},
		{"check", map[string]any{"parser": aDir}},
		{"run_tests", nil},
	} {
		r := call(t, cs, c.name, c.args)
		for _, v := range []string{"172.20.1.9", "core-rtr1", "02:1a:2b:3c:4d:5e"} {
			if strings.Contains(r.text, v) {
				t.Errorf("%s %v: holds %s:\n%s", c.name, c.args, v, r.text)
			}
		}
	}
	r := call(t, cs, "read_parser", map[string]any{"parser": aDir})
	if r.isError || !strings.Contains(r.text, "samples/edge-2.txt") || !strings.Contains(r.text, `"withheld"`) {
		t.Fatalf("read_parser doesn't say edge-2 is withheld: %+v", r)
	}
}
