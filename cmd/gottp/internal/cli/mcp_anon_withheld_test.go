package cli_test

// gottp mcp --anonymize withholds a sample it can't prove anonymized, and
// still serves the rest. The host names are invented.

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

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

// twoSampleLibrary is hostsLibrary (person-made) with two samples, each
// with version evidence: edge-1 of the given text and evidence, and
// edge-2 ("host lab-sw5") with the given evidence. edge2Extra adds
// manifest lines under edge-2.
func twoSampleLibrary(t *testing.T, edge1, edge1Evidence, edge2Evidence, edge2Extra string) string {
	t.Helper()
	root := hostsLibrary(t, "")
	sample := func(name string) string {
		return "  " + name + ":\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/" + name + ".txt\n"
	}
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n" + sample("edge-1") + sample("edge-2") + edge2Extra,
		hostsDir + "/samples/edge-1.txt":  edge1,
		hostsDir + "/evidence/edge-1.txt": edge1Evidence,
		hostsDir + "/samples/edge-2.txt":  "interface Gi0/3 host lab-sw5\n",
		hostsDir + "/evidence/edge-2.txt": edge2Evidence,
	})
	return root
}

// checkNoHostName calls every read tool and fails on a reply holding
// core-rtr1 in any case; it returns read_parser's reply.
func checkNoHostName(t *testing.T, root string) toolResult {
	t.Helper()
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": hostsDir}},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-2"}},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-2"}},
		{"check", map[string]any{"parser": hostsDir}},
		{"infer_schema", map[string]any{"parser": hostsDir}},
		{"run_tests", nil},
	} {
		r := call(t, cs, c.tool, c.args)
		if strings.Contains(strings.ToLower(r.text), "core-rtr1") {
			t.Errorf("%s %v: holds the host name:\n%s", c.tool, c.args, r.text)
		}
	}
	r := call(t, cs, "read_parser", map[string]any{"parser": hostsDir})
	if r.isError {
		t.Fatalf("read_parser: %s", r.text)
	}
	return r
}

func withheldOnly(t *testing.T, r toolResult, withheld string, served ...string) {
	t.Helper()
	if !strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, hostsDir+"/samples/"+withheld+".txt") {
		t.Fatalf("%s isn't withheld:\n%s", withheld, r.text)
	}
	for _, s := range served {
		if !strings.Contains(r.text, `"name": "`+s+`"`) && !strings.Contains(r.text, `"name":"`+s+`"`) {
			t.Fatalf("%s isn't served:\n%s", s, r.text)
		}
	}
}

// Leftover path: edge-1 is withheld (its evidence holds its host name glued
// to a letter), and its host name, standing in edge-2's evidence, is still
// replaced: a withheld sample still supplies its values.
func TestMCPAnonymizeWithheldLeftoverStillSuppliesValues(t *testing.T) {
	isolateConfig(t)
	root := twoSampleLibrary(t, hostsSample, "CORE-RTR1 uptime is 3 days\nstandby core-rtr1x\n", "lab-sw5 uplink core-rtr1 uptime is 3 days\n", "")
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := checkNoHostName(t, root)
	withheldOnly(t, r, "edge-1", "edge-2")
	if !strings.Contains(r.text, "uplink ") {
		t.Fatalf("edge-2's evidence isn't served:\n%s", r.text)
	}
}

// Baseline path: edge-1 fails its gates (an unmatched line), so it is
// withheld, and its host name in edge-2's evidence is still replaced.
func TestMCPAnonymizeWithheldBaselineStillSuppliesValues(t *testing.T) {
	isolateConfig(t)
	root := twoSampleLibrary(t, hostsSample+"this line matches nothing\n", "uptime is 3 days\n", "lab-sw5 uplink core-rtr1 uptime is 3 days\n", "")
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := checkNoHostName(t, root)
	withheldOnly(t, r, "edge-1", "edge-2")
	if !strings.Contains(r.text, "uplink ") {
		t.Fatalf("edge-2's evidence isn't served:\n%s", r.text)
	}
}

// A withheld sample named after a host name isn't printed in the withheld
// list: its parser is left out.
func TestMCPAnonymizeWithheldPathHoldsNoHostName(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	// core-rtr1, a sample named after edge-3's host name, fails its gates
	// (an unmatched line), so it is withheld.
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  core-rtr1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  edge-3:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		hostsDir + "/samples/edge-1.txt":    "interface Gi0/0 host lab-sw7\n",
		hostsDir + "/samples/core-rtr1.txt": "interface Gi0/3 host lab-sw5\nthis line matches nothing\n",
		hostsDir + "/samples/edge-3.txt":    "interface Gi0/4 host core-rtr1\n",
	})
	rs := anonymizedCalls(t, root,
		toolCall{"list_parsers", nil},
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
	)
	listsLeftOut(t, rs[0])
	if strings.Contains(rs[0].text, `"withheld"`) {
		t.Errorf("list_parsers still lists the withheld sample:\n%s", rs[0].text)
	}
	leftOut(t, "read_parser", rs[1], hostsDir)
}

// A version evidence shared with an already-anonymized sample withholds
// every sample sharing it (#542 review); the rest of the library is
// served, and the reply names no evidence path.
func TestMCPAnonymizeSharedEvidenceWithholdsSamples(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/shared.txt\n" +
			"  edge-2:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/shared.txt\n    anonymized: true\n    anonymizer_rules_version: 1\n",
		hostsDir + "/samples/edge-2.txt":  "interface Gi0/3 host lab-sw5\n",
		hostsDir + "/evidence/shared.txt": "1.2(3)A uptime\n",
	})
	rs := anonymizedCalls(t, root, toolCall{"list_parsers", nil})
	served(t, "list_parsers", rs[0])
	for _, want := range []string{hostsDir + "/samples/edge-1.txt", hostsDir + "/samples/edge-2.txt"} {
		if !strings.Contains(rs[0].text, want) {
			t.Errorf("list_parsers: %s isn't withheld:\n%s", want, rs[0].text)
		}
	}
	if strings.Contains(rs[0].text, "shared.txt") {
		t.Errorf("list_parsers names the evidence path:\n%s", rs[0].text)
	}
}

// A library-level problem (no parser folder to name) whose message would
// carry a value is withheld with a fixed message, and the reply is served.
func TestMCPAnonymizeLibraryProblemWithheld(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{"example-os/platform.yaml": "platform: Example OS\ncore-rtr1: x\n"})
	rs := anonymizedCalls(t, root, toolCall{"list_parsers", nil}, toolCall{"run_tests", nil})
	for i, r := range rs {
		served(t, "reply", r)
		if !strings.Contains(r.text, mcpserver.ProblemWithheldMessage) {
			t.Errorf("reply %d: the problem isn't withheld with the fixed message:\n%s", i, r.text)
		}
		if strings.Contains(r.text, mcpserver.SelfCheckMessage) {
			t.Errorf("says nothing is returned while the reply is served:\n%s", r.text)
		}
	}
}
