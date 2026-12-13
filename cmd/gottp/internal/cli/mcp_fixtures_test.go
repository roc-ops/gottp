package cli_test

// Fixtures shared by the MCP tests: the hosts library, whose samples hold
// invented host names, and the tool-call helpers over an --anonymize server.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// The hosts fixture (its template in a group, so that a model's template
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

// hostsLibrary holds the hosts fixture's parser with one unapproved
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

// The model-made fixtures: the lab library (hostsSample in lab-1)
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

// otherDir is a second parser of hostsLibrary's platform and version.
const otherDir = "example-os/1-2-3-a/show-other"

// otherManifest is otherDir's manifest with the given sample entries.
func otherManifest(samples string) string {
	return "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show other\ncommand_stem: show-other\nprovenance:\n  generator: human\n" +
		"samples:\n" + samples
}

// withOther adds otherDir to root: a person-made parser of hostsTmpl with
// one sample, other-1, holding no value of hostsSample.
func withOther(t *testing.T, root string) {
	t.Helper()
	writeTree(t, root, map[string]string{
		otherDir + "/manifest.yaml":       otherManifest("  other-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n"),
		otherDir + "/template.ttp":        hostsTmpl,
		otherDir + "/samples/other-1.txt": "interface Gi0/7 host lab-sw7\n",
	})
}

// leftOut asserts r is the fixed message for the parser at dir, left out of
// the anonymized copy, naming that folder only.
func leftOut(t *testing.T, what string, r toolResult, dir string) {
	t.Helper()
	if !r.isError || !strings.Contains(r.text, mcpserver.LeftOutMessage+" "+dir+".") {
		t.Errorf("%s: not the left-out message naming %s:\n%s", what, dir, r.text)
	}
	if strings.Contains(r.text, dir+"/") {
		t.Errorf("%s: names a file path:\n%s", what, r.text)
	}
}

// served asserts r is a successful reply.
func served(t *testing.T, what string, r toolResult) {
	t.Helper()
	if r.isError {
		t.Errorf("%s: not served:\n%s", what, r.text)
	}
}
