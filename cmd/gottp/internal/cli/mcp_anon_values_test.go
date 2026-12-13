package cli_test

// Which values gottp mcp --anonymize finds and replaces. The host names
// are invented.

import (
	"strings"
	"testing"
)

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

// A host name inside a description word holding ":", "/" or "_" is a value
// of its own: its copy in the version evidence is replaced.
func TestMCPAnonymizeDescriptionWordsSplit(t *testing.T) {
	for _, desc := range []string{"to core-rtr1:Gi0/1", "core-rtr1/Gi0/1", "TO_CORE-RTR1"} {
		t.Run(desc, func(t *testing.T) {
			isolateConfig(t)
			root := descriptionLibrary(t, "interface Gi0/0 description "+desc+"\n", "1.2(3)A core-rtr1 uptime\n")
			rs := anonymizedCalls(t, root,
				toolCall{"read_parser", map[string]any{"parser": hostsDir}},
				toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
				toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
				toolCall{"check", map[string]any{"parser": hostsDir}},
				toolCall{"run_tests", nil},
				toolCall{"list_parsers", nil},
			)
			if r := rs[0]; r.isError || !strings.Contains(r.text, " uptime") {
				t.Fatalf("edge-1's evidence isn't served:\n%s", r.text)
			}
		})
	}
}

// Interface-shaped words are no values: a description naming
// Port-channel1, and a template doc showing it, are served.
func TestMCPAnonymizeInterfaceWordsExempt(t *testing.T) {
	isolateConfig(t)
	root := descriptionLibrary(t, "interface Gi0/0 description member of Port-channel1\n", "1.2(3)A uptime\n")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nExample: interface Port-channel1 description uplink\n</doc>\n<group name=\"ifaces*\">\ninterface {{ name | re(\"\\\\S+\") }} description {{ description | ORPHRASE }}\n</group>\n"})
	rs := anonymizedCalls(t, root,
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
		toolCall{"list_parsers", nil},
	)
	served(t, "read_parser", rs[0])
	served(t, "list_parsers", rs[1])
}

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
