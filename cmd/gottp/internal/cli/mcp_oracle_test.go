package cli_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
)

// hostsProbe is the hosts fixture's template with the host name's regular
// expression starting with first: saved or refused, or the number of gate
// failures, would tell whether a host name starts with it.
func hostsProbe(first string) string {
	return "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"" + first + "[a-z0-9-]+\") }}\n</group>\n"
}

// save_parser is no oracle on samples MCP withholds: over a parser whose
// samples the guard blocks (through the stored, person-made template) or
// whose template is model-made and unapproved, it refuses with one fixed
// message before any gate runs, so a probe that matches a host name and
// one that matches none get byte-identical replies, and nothing is written.
func TestMCPSaveIsNoOracle(t *testing.T) {
	for name, prov := range map[string]string{
		"person-made, guard-blocked": "  generator: human\n",
		"model-made, unapproved":     "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n",
		"heuristic, unapproved":      heuristicProvenance,
	} {
		t.Run(name, func(t *testing.T) {
			root := hostsLibrary(t, prov)
			cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
			before := treeSnapshot(t, root)
			save := func(first string) toolResult {
				return call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show hosts", "template": hostsProbe(first)})
			}
			hit, miss := save("c"), save("x")
			if !hit.isError || hit.text != mcpserver.SaveWithheldMessage || hit.data != nil {
				t.Fatalf("hit probe: %+v", hit)
			}
			if !reflect.DeepEqual(hit, miss) {
				t.Fatalf("the replies tell the probes apart:\nhit  %+v\nmiss %+v", hit, miss)
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Fatal("a refused save wrote")
			}
		})
	}
}

// A save refused because a gate fails on a sample says only that: no
// sample, count, status or reason, so two drafts failing differently get
// the same reply.
func TestMCPSaveGateRefusalIsFixed(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	before := treeSnapshot(t, root)
	save := func(tmpl string) toolResult {
		return call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": tmpl})
	}
	// One line left unmatched, and every line left unmatched.
	one, all := save(unmatchedTmpl), save("<group name=\"interface*\">\n{{ name | re(\"Zz\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n")
	if !one.isError || one.text != mcpserver.SaveGateMessage || one.data != nil {
		t.Fatalf("save_parser: %+v", one)
	}
	if !reflect.DeepEqual(one, all) {
		t.Fatalf("the refusals differ:\n%+v\n%+v", one, all)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save wrote")
	}
}

// gottp mcp refuses to start with both --allow-write and --anonymize.
func TestMCPRefusesWriteWithAnonymize(t *testing.T) {
	isolateConfig(t)
	root := anonLibrary(t)
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	if _, err := cli.NewMCPServer(cli.MCPConfig{Library: root, AllowWrite: true, Anonymize: true}); err == nil || !strings.Contains(err.Error(), "can't be used together") {
		t.Fatalf("NewMCPServer: %v", err)
	}
	before := treeSnapshot(t, root)
	r := run(t, root, "mcp", "--allow-write", "--anonymize")
	if r.code != 2 || !strings.Contains(r.stderr, "--allow-write and --anonymize can't be used together") || r.stdout != "" {
		t.Fatalf("gottp mcp --allow-write --anonymize: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("it wrote")
	}
}

// After a successful save, the parser is model-made and unapproved:
// save_parser, list_parsers and run_tests report it unapproved only, so a
// draft whose output equals the approved output and one whose output
// doesn't look the same.
func TestMCPModelMadeStatusIsUnapproved(t *testing.T) {
	type seen struct {
		saveSamples, status, summary, checks any
	}
	look := func(tmpl string) seen {
		root := approvedLibrary(t)
		cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
		r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces brief", "template": tmpl})
		if r.isError || r.data["saved"] != true {
			t.Fatalf("save_parser: %+v", r)
		}
		l := call(t, cs, "list_parsers", nil)
		if l.isError || l.data["passed"] != false {
			t.Fatalf("list_parsers passed with a model-made, unapproved parser: %+v", l)
		}
		lp := l.data["platforms"].([]any)[0].(map[string]any)["versions"].([]any)[0].(map[string]any)["parsers"].([]any)[0].(map[string]any)
		rt := call(t, cs, "run_tests", nil)
		if rt.isError || rt.data["passed"] != false {
			t.Fatalf("run_tests: %+v", rt)
		}
		checks := rt.data["parsers"].([]any)
		for _, c := range checks {
			c := c.(map[string]any)
			delete(c, "library_digest")
			delete(c, "library_id")
		}
		return seen{r.data["samples"], lp["status"], rt.data["summary"], checks}
	}
	same, differs := look(goodTmpl), look(renamedTmpl)
	if same.status != "unapproved" {
		t.Fatalf("list_parsers status %v", same.status)
	}
	if !reflect.DeepEqual(same.saveSamples, []any{map[string]any{"sample": "edge-1", "status": "unapproved"}}) {
		t.Fatalf("save_parser samples %v", same.saveSamples)
	}
	if s := same.summary.(map[string]any); s["samples_passed"] != float64(0) || s["samples_failed"] != float64(0) || s["samples_unapproved"] != float64(1) || s["parsers_passed"] != float64(0) || s["parsers_failed"] != float64(0) || s["parsers_unapproved"] != float64(1) {
		t.Fatalf("run_tests summary %v", s)
	}
	if !reflect.DeepEqual(same, differs) {
		t.Fatalf("matching and differing output are told apart:\n%+v\n%+v", same, differs)
	}
}

// keyAllDecimalMAC is an anonymizer key that maps anonLibrary's MAC
// 02:1a:2b:3c:4d:6f to 56:95:68:99:64:28, made of decimal digits only.
const keyAllDecimalMAC = "6a0100006a0100006a0100006a0100006a0100006a0100006a0100006a01005a"

// A draft's template_text in a sample-level failure is the draft's own
// line: with a literal MAC in the draft, TTP turns its digits into \d+ and
// matches an all-decimal fake MAC; gate 1 then reports the line's
// uncaptured digits, quoting the draft's line, which the pattern layer
// would take for a MAC. It is the LLM's, so the response isn't blocked;
// the failure's message (which quotes the sample) is still guarded.
func TestMCPDraftTemplateTextIsTheLLMs(t *testing.T) {
	cfg := isolateConfig(t)
	root := anonLibrary(t)
	key, err := hex.DecodeString(keyAllDecimalMAC)
	if err != nil {
		t.Fatal(err)
	}
	a, err := guard.NewAnonymizer(key)
	if err != nil {
		t.Fatal(err)
	}
	if fake, err := a.Fake("mac", "02:1a:2b:3c:4d:6f"); err != nil || fake != "56:95:68:99:64:28" {
		t.Fatalf("the key's fake MAC is %q (%v)", fake, err)
	}
	data, err := guard.EncodeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfg, "keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "keys", libraryID(t, root)), data, 0o600); err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	draft := "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }} ip {{ ip | IP }} mac 02:00:00:00:00:01\n</group>\n"
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"check", map[string]any{"parser": aDir, "template": draft}},
		{"parse", map[string]any{"parser": aDir, "sample": "edge-1", "template": draft}},
	} {
		r := call(t, cs, c.name, c.args)
		if r.isError {
			t.Fatalf("%s: isError:\n%s", c.name, r.text)
		}
		if !strings.Contains(r.text, "56:95:68:99:64:28") || !strings.Contains(r.text, `"template_text": "interface {{ name`) {
			t.Fatalf("%s: the fixture doesn't fail on the fake MAC's line:\n%s", c.name, r.text)
		}
		for _, v := range realValues {
			if strings.Contains(r.text, v) {
				t.Errorf("%s: holds the original %s", c.name, v)
			}
		}
	}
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
