package cli_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// noMgmt asserts no reply of rs holds mgmt-01 in any case.
func noMgmt(t *testing.T, rs []toolResult) {
	t.Helper()
	for i, r := range rs {
		if strings.Contains(strings.ToLower(r.text), "mgmt-01") {
			t.Errorf("reply %d holds mgmt-01:\n%s", i, r.text)
		}
	}
}

// A host name shaped like an interface type and a number with a hyphen
// ("mgmt-01") is a value: a hostname field's capture of it is checked
// before serving, and a description word naming it is replaced.
func TestMCPAnonymizeHyphenHostNamesAreValues(t *testing.T) {
	t.Run("hostname field", func(t *testing.T) {
		isolateConfig(t)
		root := hostsLibrary(t, "")
		writeTree(t, root, map[string]string{
			hostsDir + "/template.ttp":       "<doc>\nCaptured on mgmt-01.\n</doc>\n" + hostsTmpl,
			hostsDir + "/samples/edge-1.txt": "interface Gi0/0 host mgmt-01\n",
		})
		withOther(t, root)
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"read_parser", map[string]any{"parser": otherDir}},
		)
		noMgmt(t, rs)
		leftOut(t, "read_parser", rs[0], hostsDir)
		served(t, "list_parsers", rs[1])
		served(t, "read_parser other", rs[2])
	})
	t.Run("description word", func(t *testing.T) {
		isolateConfig(t)
		root := descriptionLibrary(t, "interface Gi0/0 description uplink to mgmt-01\n", "1.2(3)A mgmt-01 uptime\n")
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
			toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
			toolCall{"list_parsers", nil},
		)
		noMgmt(t, rs)
		if r := rs[0]; r.isError || !strings.Contains(r.text, " uptime") {
			t.Fatalf("edge-1's evidence isn't served:\n%s", r.text)
		}
	})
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

// gottp anonymize --dry-run runs the final check when the anonymizer
// refuses a sample too: over the copy MCP would serve, with the refused
// sample withheld. The exit code stays the refusal's.
func TestAnonymizeDryRunFinalCheckWhenRefused(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	withOther(t, root)
	// A template with no group: the anonymizer refuses other-1 as its
	// baseline, and MCP withholds it.
	writeTree(t, root, map[string]string{otherDir + "/template.ttp": "interface {{ name }} host {{ hostname }}\n"})
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := runNoWrite(t, root, "anonymize", "--dry-run", "--in-place", "--by", "t")
	out := r.stdout + r.stderr
	if r.code != cli.ExitCheckFailed || !strings.Contains(out, "refused") {
		t.Fatalf("not refused (code %d):\n%s", r.code, out)
	}
	if strings.Contains(strings.ToLower(out), "core-rtr1") {
		t.Fatalf("prints the value:\n%s", out)
	}
	if !strings.Contains(out, "FINAL CHECK "+hostsDir+"/template.ttp") || !strings.Contains(out, "gottp mcp --anonymize leaves its parser out") {
		t.Fatalf("doesn't show the final check:\n%s", out)
	}
}
