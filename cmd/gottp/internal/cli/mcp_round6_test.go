package cli_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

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

// The last check: a served file the anonymizer doesn't rewrite (an
// already-anonymized sample's evidence) holding a value the guard finds in
// the raw library, in any case, withholds its sample.
func TestMCPAnonymizeFinalCheckWithholds(t *testing.T) {
	isolateConfig(t)
	root := twoSampleLibrary(t, hostsSample, "uptime is 3 days\n", "lab-sw5 uplink CORE-RTR1 uptime is 3 days\n", "    anonymized: true\n    anonymizer_rules_version: 1\n")
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := checkNoHostName(t, root)
	withheldOnly(t, r, "edge-2", "edge-1")
}
