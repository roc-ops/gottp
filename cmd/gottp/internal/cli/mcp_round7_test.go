package cli_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

type toolCall struct {
	tool string
	args map[string]any
}

// anonymizedCalls connects an --anonymize server to root (after making its
// key), makes each call, and fails on a reply holding core-rtr1 in any
// case. It returns the replies, in order.
func anonymizedCalls(t *testing.T, root string, calls ...toolCall) []toolResult {
	t.Helper()
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	var out []toolResult
	for _, c := range calls {
		r := call(t, cs, c.tool, c.args)
		if strings.Contains(strings.ToLower(r.text), "core-rtr1") {
			t.Errorf("%s %v: holds the host name:\n%s", c.tool, c.args, r.text)
		}
		out = append(out, r)
	}
	return out
}

// selfCheckFails asserts r is the fixed self-check failure naming the hosts
// parser's folder and no file path.
func selfCheckFails(t *testing.T, what string, r toolResult) {
	t.Helper()
	if !r.isError || !strings.Contains(r.text, mcpserver.SelfCheckMessage+" "+hostsDir+".") {
		t.Errorf("%s: not the self-check failure naming %s:\n%s", what, hostsDir, r.text)
	}
	if strings.Contains(r.text, hostsDir+"/") {
		t.Errorf("%s: names a file path:\n%s", what, r.text)
	}
}

// A template holding a sample's host name (in a <doc>) is served by no
// tool: the last check covers templates, not only samples. The parser is
// left out (round 8); list_parsers is still served.
func TestMCPAnonymizeFinalCheckCoversTemplate(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	rs := anonymizedCalls(t, root,
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
		toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		toolCall{"infer_schema", map[string]any{"parser": hostsDir}},
		toolCall{"list_parsers", nil},
	)
	for i, what := range []string{"read_parser", "read_parser sample", "infer_schema"} {
		leftOut(t, what, rs[i], hostsDir)
	}
	listsLeftOut(t, rs[3])
}

// listsLeftOut asserts r is list_parsers served, listing the hosts parser
// as left out and not among the parsers.
func listsLeftOut(t *testing.T, r toolResult) {
	t.Helper()
	if r.isError || !strings.Contains(r.text, `"left_out": [`) || strings.Contains(r.text, `"path": "`+hostsDir+`"`) {
		t.Errorf("list_parsers doesn't list %s as left out only:\n%s", hostsDir, r.text)
	}
}

// A schema holding a host name in another case is caught the same way.
func TestMCPAnonymizeFinalCheckCoversSchema(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/schema.yang": "module hosts {\n  namespace \"urn:example:hosts\";\n  prefix h;\n  description \"from CORE-RTR1\";\n}\n"})
	rs := anonymizedCalls(t, root, toolCall{"read_parser", map[string]any{"parser": hostsDir}})
	leftOut(t, "read_parser", rs[0], hostsDir)
}

// A sample named after a device's host name (its file and manifest key)
// leaves its parser out: every call naming it fails, naming the parser
// folder only.
func TestMCPAnonymizeFinalCheckCoversSamplePaths(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  core-rtr1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		hostsDir + "/samples/core-rtr1.txt": hostsSample,
	})
	if err := removeFile(root, hostsDir+"/samples/edge-1.txt"); err != nil {
		t.Fatal(err)
	}
	calls := []toolCall{
		{"read_parser", map[string]any{"parser": hostsDir}},
		{"check", map[string]any{"parser": hostsDir}},
		{"run_tests", nil},
		{"parse", map[string]any{"parser": hostsDir, "sample": "core-rtr1"}},
		{"list_parsers", nil},
	}
	rs := anonymizedCalls(t, root, calls...)
	for i, c := range calls[:4] {
		if c.tool == "run_tests" {
			served(t, c.tool, rs[i])
			continue
		}
		leftOut(t, c.tool, rs[i], hostsDir)
	}
	listsLeftOut(t, rs[4])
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

// descriptionLibrary is hostsLibrary with a description template and one
// sample of the given text, with the given version evidence.
func descriptionLibrary(t *testing.T, sample, evidence string) string {
	t.Helper()
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n",
		hostsDir + "/template.ttp":        "<group name=\"ifaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} description {{ description | ORPHRASE }}\n</group>\n",
		hostsDir + "/samples/edge-1.txt":  sample,
		hostsDir + "/evidence/edge-1.txt": evidence,
	})
	return root
}

// A description shaped like a host name gets the glued check: its glued
// copy in the version evidence withholds the sample.
func TestMCPAnonymizeGluedCheckByShape(t *testing.T) {
	isolateConfig(t)
	root := descriptionLibrary(t, "interface Gi0/0 description core-rtr1\n", "1.2(3)A core-rtr1x uptime\n")
	rs := anonymizedCalls(t, root,
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
		toolCall{"list_parsers", nil},
	)
	if rs[0].isError || !strings.Contains(rs[0].text, hostsDir+"/samples/edge-1.txt") || !strings.Contains(rs[0].text, `"withheld"`) {
		t.Fatalf("edge-1 isn't withheld:\n%s", rs[0].text)
	}
}

// A host-shaped word of a description is a value of its own: its copy in
// the version evidence is replaced, and the sample is served.
func TestMCPAnonymizeDescriptionWordsAreValues(t *testing.T) {
	isolateConfig(t)
	root := descriptionLibrary(t, "interface Gi0/0 description uplink to core-rtr1\n", "1.2(3)A core-rtr1 uptime\n")
	rs := anonymizedCalls(t, root,
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
		toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
		toolCall{"run_tests", nil},
	)
	r := rs[0]
	if r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, "1.2(3)A ") || !strings.Contains(r.text, " uptime") {
		t.Fatalf("edge-1 and its evidence aren't served:\n%s", r.text)
	}
}
