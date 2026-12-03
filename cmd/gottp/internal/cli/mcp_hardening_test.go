package cli_test

import (
	"strings"
	"testing"
)

// fqdnTmpl captures a fully-qualified host name into a hostname field.
const fqdnTmpl = "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9.-]+\") }}\n</group>\n"

// fqdnLibrary is hostsLibrary whose one sample holds only the
// fully-qualified name core-rtr1.corp-example.net, with the given version
// evidence and template.
func fqdnLibrary(t *testing.T, evidence, tmpl string) string {
	t.Helper()
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n",
		hostsDir + "/template.ttp":        tmpl,
		hostsDir + "/samples/edge-1.txt":  "interface Gi0/0 host core-rtr1.corp-example.net\n",
		hostsDir + "/evidence/edge-1.txt": evidence,
	})
	return root
}

// The bare first label of a fully-qualified host name is a value of its
// own (#490): its copy in the version evidence is replaced and the sample
// served; its copy in the template leaves the parser out.
func TestMCPAnonymizeBareHostLabel(t *testing.T) {
	t.Run("evidence", func(t *testing.T) {
		isolateConfig(t)
		root := fqdnLibrary(t, "1.2(3)A core-rtr1 uptime\n", fqdnTmpl)
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
			toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
			toolCall{"check", map[string]any{"parser": hostsDir}},
			toolCall{"run_tests", nil},
			toolCall{"list_parsers", nil},
		)
		if r := rs[0]; r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, " uptime") {
			t.Fatalf("edge-1 and its evidence aren't served:\n%s", r.text)
		}
	})
	t.Run("template doc", func(t *testing.T) {
		isolateConfig(t)
		root := fqdnLibrary(t, "1.2(3)A uptime\n", "<doc>\nCaptured on core-rtr1.\n</doc>\n"+fqdnTmpl)
		withOther(t, root)
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"read_parser", map[string]any{"parser": otherDir}},
		)
		leftOut(t, "read_parser", rs[0], hostsDir)
		served(t, "list_parsers", rs[1])
		served(t, "read_parser other", rs[2])
	})
}

// asnLibrary is hostsLibrary with a BGP neighbor parser whose sample's
// remote-as field captures 65001, with the given version evidence and
// template <doc>.
func asnLibrary(t *testing.T, evidence, doc string) string {
	t.Helper()
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n",
		hostsDir + "/template.ttp":        doc + "<group name=\"peers*\">\nneighbor {{ peer | IP }} remote-as {{ remote_as | DIGIT }}\n</group>\n",
		hostsDir + "/samples/edge-1.txt":  "neighbor 192.0.2.1 remote-as 65001\n",
		hostsDir + "/evidence/edge-1.txt": evidence,
	})
	return root
}

// noASN asserts no reply of rs holds the AS number 65001.
func noASN(t *testing.T, rs []toolResult) {
	t.Helper()
	for i, r := range rs {
		if strings.Contains(r.text, "65001") {
			t.Errorf("reply %d holds 65001:\n%s", i, r.text)
		}
	}
}

// AS numbers are among the final check's kinds (#490): a template quoting
// one leaves the parser out, and a sample whose version evidence holds a
// copy the anonymizer didn't replace is withheld.
func TestMCPAnonymizeASNs(t *testing.T) {
	t.Run("template doc", func(t *testing.T) {
		isolateConfig(t)
		root := asnLibrary(t, "1.2(3)A uptime\n", "<doc>\nPeering with AS65001.\n</doc>\n")
		withOther(t, root)
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"read_parser", map[string]any{"parser": otherDir}},
		)
		noASN(t, rs)
		leftOut(t, "read_parser", rs[0], hostsDir)
		served(t, "list_parsers", rs[1])
		served(t, "read_parser other", rs[2])
	})
	t.Run("evidence", func(t *testing.T) {
		isolateConfig(t)
		root := asnLibrary(t, "1.2(3)A local AS 65001 uptime\n", "")
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"run_tests", nil},
		)
		noASN(t, rs)
		if r := rs[0]; r.isError || !strings.Contains(r.text, `"withheld"`) {
			t.Fatalf("edge-1 isn't withheld:\n%s", r.text)
		}
	})
	t.Run("served", func(t *testing.T) {
		isolateConfig(t)
		root := asnLibrary(t, "1.2(3)A uptime 165001\n", "")
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
		)
		if r := rs[0]; r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, "165001") {
			t.Fatalf("edge-1 isn't served:\n%s", r.text)
		}
		if strings.Contains(strings.ReplaceAll(rs[1].text, "165001", ""), "65001") {
			t.Fatalf("parse holds 65001:\n%s", rs[1].text)
		}
	})
}

// The device name in a sample's prompt is a host name value (#490),
// though no template captures it: it is replaced in the sample and its
// evidence, and a template quoting it leaves the parser out.
func TestMCPAnonymizePromptHosts(t *testing.T) {
	const sample = "core-rtr1#show hosts\ninterface Gi0/0 host lab-sw5\n"
	// promptTmpl reads the prompt into a variable the guard doesn't know
	// (gate 1 lets no void group ignore it).
	const promptTmpl = "<group name=\"device\">\n{{ prompt | re(\"[a-z0-9-]+\") }}#show hosts\n</group>\n" + hostsTmpl
	t.Run("sample and evidence", func(t *testing.T) {
		isolateConfig(t)
		root := descriptionLibrary(t, "", "1.2(3)A core-rtr1 uptime\n")
		writeTree(t, root, map[string]string{
			hostsDir + "/template.ttp":       promptTmpl,
			hostsDir + "/samples/edge-1.txt": sample,
		})
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
			toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
			toolCall{"check", map[string]any{"parser": hostsDir}},
			toolCall{"run_tests", nil},
		)
		if r := rs[0]; r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, "#show hosts") || !strings.Contains(r.text, " uptime") {
			t.Fatalf("edge-1 and its evidence aren't served:\n%s", r.text)
		}
	})
	t.Run("template doc", func(t *testing.T) {
		isolateConfig(t)
		root := hostsLibrary(t, "")
		writeTree(t, root, map[string]string{
			hostsDir + "/template.ttp":       "<doc>\nCaptured on core-rtr1.\n</doc>\n" + promptTmpl,
			hostsDir + "/samples/edge-1.txt": sample,
		})
		withOther(t, root)
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"read_parser", map[string]any{"parser": otherDir}},
		)
		leftOut(t, "read_parser", rs[0], hostsDir)
		served(t, "list_parsers", rs[1])
		served(t, "read_parser other", rs[2])
	})
	// A prompt in the sample of a generated parser no person approved
	// (never served, its template never run) still gives a value: its
	// copy in a served parser's evidence is replaced.
	t.Run("unapproved parser", func(t *testing.T) {
		isolateConfig(t)
		root := descriptionLibrary(t, "interface Gi0/0 description uplink\n", "1.2(3)A core-rtr1 uptime\n")
		writeTree(t, root, map[string]string{
			otherDir + "/manifest.yaml":       strings.Replace(otherManifest("  other-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n"), "  generator: human\n", modelProvenance, 1),
			otherDir + "/template.ttp":        promptTmpl,
			otherDir + "/samples/other-1.txt": sample,
		})
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"run_tests", nil},
		)
		if r := rs[0]; r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, " uptime") {
			t.Fatalf("edge-1 and its evidence aren't served:\n%s", r.text)
		}
	}) // A prompt only an unapproved parser's sample holds is a final-check
	// value too: a served parser's template quoting it is left out.
	t.Run("unapproved parser, template doc", func(t *testing.T) {
		isolateConfig(t)
		root := hostsLibrary(t, "")
		writeTree(t, root, map[string]string{
			hostsDir + "/template.ttp":        "<doc>\nCaptured on qz-rtr7.\n</doc>\n" + hostsTmpl,
			otherDir + "/manifest.yaml":       strings.Replace(otherManifest("  other-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n"), "  generator: human\n", modelProvenance, 1),
			otherDir + "/template.ttp":        promptTmpl,
			otherDir + "/samples/other-1.txt": "qz-rtr7#show hosts\ninterface Gi0/0 host lab-sw5\n",
		})
		rs := anonymizedCalls(t, root,
			toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			toolCall{"list_parsers", nil},
			toolCall{"run_tests", nil},
			toolCall{"check", map[string]any{"parser": hostsDir}},
		)
		for i, r := range rs {
			if strings.Contains(strings.ToLower(r.text), "qz-rtr7") {
				t.Errorf("reply %d holds qz-rtr7:\n%s", i, r.text)
			}
		}
		leftOut(t, "read_parser", rs[0], hostsDir)
		served(t, "list_parsers", rs[1])
	})
}
