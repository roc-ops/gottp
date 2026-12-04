package cli_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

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

// A parser that doesn't load, whose manifest quotes a host name (a sample
// key in another case, or an unknown field), is left out of the
// anonymized copy: its load error is never served, and the rest of the
// library is.
func TestMCPAnonymizeLoadErrorMessages(t *testing.T) {
	for name, manifest := range map[string]string{
		"sample key":    otherManifest("  Core-RTR1:\n    software_version: 1.2(3)A\n    version_source: asserted\n"),
		"unknown field": otherManifest("  other-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n    core-rtr1: x\n"),
	} {
		t.Run(name, func(t *testing.T) {
			isolateConfig(t)
			root := hostsLibrary(t, "")
			writeTree(t, root, map[string]string{
				otherDir + "/manifest.yaml":         manifest,
				otherDir + "/template.ttp":          hostsTmpl,
				otherDir + "/samples/Core-RTR1.txt": "interface Gi0/9 host lab-sw9\n",
				otherDir + "/samples/other-1.txt":   "interface Gi0/9 host lab-sw9\n",
			})
			rs := anonymizedCalls(t, root,
				toolCall{"list_parsers", nil},
				toolCall{"run_tests", nil},
				toolCall{"read_parser", map[string]any{"parser": otherDir}},
				toolCall{"check", map[string]any{"parser": otherDir}},
				toolCall{"read_parser", map[string]any{"parser": hostsDir}},
			)
			served(t, "list_parsers", rs[0])
			served(t, "run_tests", rs[1])
			leftOut(t, "read_parser", rs[2], otherDir)
			leftOut(t, "check", rs[3], otherDir)
			served(t, "read_parser hosts", rs[4])
		})
	}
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

// Serials are among the final check's kinds: a sample named after its
// serial, or a template quoting one, leaves the parser out.
func TestMCPAnonymizeFinalCheckSerials(t *testing.T) {
	const snTmpl = "<group name=\"inv*\">\nchassis {{ name | WORD }} serial {{ serial | WORD }}\n</group>\n"
	for name, files := range map[string]map[string]string{
		"sample name": {
			hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
				"samples:\n  foc1234x0yz:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
			hostsDir + "/template.ttp":            snTmpl,
			hostsDir + "/samples/foc1234x0yz.txt": "chassis main serial foc1234x0yz\n",
		},
		// A sample name in upper case doesn't load: the parser is left
		// out, since its load error would quote the name.
		"sample name in upper case": {
			hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
				"samples:\n  FOC1234X0YZ:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
			hostsDir + "/template.ttp":            snTmpl,
			hostsDir + "/samples/FOC1234X0YZ.txt": "chassis main serial FOC1234X0YZ\n",
		},
		"template": {
			hostsDir + "/template.ttp":       "<doc>\nfrom chassis FOC1234X0YZ\n</doc>\n" + snTmpl,
			hostsDir + "/samples/edge-1.txt": "chassis main serial FOC1234X0YZ\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolateConfig(t)
			root := hostsLibrary(t, "")
			if strings.HasPrefix(name, "sample name") {
				if err := removeFile(root, hostsDir+"/samples/edge-1.txt"); err != nil {
					t.Fatal(err)
				}
			}
			writeTree(t, root, files)
			withOther(t, root)
			rs := anonymizedCalls(t, root,
				toolCall{"list_parsers", nil},
				toolCall{"run_tests", nil},
				toolCall{"read_parser", map[string]any{"parser": hostsDir}},
				toolCall{"infer_schema", map[string]any{"parser": hostsDir}},
				toolCall{"read_parser", map[string]any{"parser": otherDir}},
			)
			for _, r := range rs {
				if strings.Contains(strings.ToLower(r.text), "foc1234x0yz") {
					t.Errorf("holds the serial:\n%s", r.text)
				}
			}
			served(t, "list_parsers", rs[0])
			served(t, "run_tests", rs[1])
			for _, r := range rs[:2] {
				if !strings.Contains(r.text, `"passed": false`) {
					t.Errorf("passes with a parser left out:\n%s", r.text)
				}
			}
			leftOut(t, "read_parser", rs[2], hostsDir)
			leftOut(t, "infer_schema", rs[3], hostsDir)
			served(t, "read_parser other", rs[4])
		})
	}
}

// A final-check hit leaves out only its parser: every call naming it gets
// the fixed message, and list_parsers and the other parsers are served.
func TestMCPAnonymizeFinalCheckLeavesOutOneParser(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	withOther(t, root)
	rs := anonymizedCalls(t, root,
		toolCall{"list_parsers", nil},
		toolCall{"run_tests", nil},
		toolCall{"run_tests", map[string]any{"paths": []string{hostsDir}}},
		toolCall{"read_parser", map[string]any{"parser": hostsDir}},
		toolCall{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		toolCall{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
		toolCall{"check", map[string]any{"parser": hostsDir}},
		toolCall{"read_parser", map[string]any{"parser": otherDir}},
		toolCall{"check", map[string]any{"parser": otherDir}},
	)
	served(t, "list_parsers", rs[0])
	if !strings.Contains(rs[0].text, otherDir) || !strings.Contains(rs[0].text, `"left_out"`) {
		t.Errorf("list_parsers doesn't list the other parser and the left-out one:\n%s", rs[0].text)
	}
	served(t, "run_tests", rs[1])
	leftOut(t, "run_tests hosts", rs[2], hostsDir)
	for i, what := range []string{"read_parser", "read_parser sample", "parse", "check"} {
		leftOut(t, what, rs[3+i], hostsDir)
	}
	served(t, "read_parser other", rs[7])
	served(t, "check other", rs[8])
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

// A value a person accepted in guard.yaml for a file is exempt from the
// final check in that file: a template doc naming an accepted host name is
// served.
func TestMCPAnonymizeAcceptedValuesExempt(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/template.ttp": "<doc>\nExample: edge-sw2\n</doc>\n" + hostsTmpl,
		hostsDir + "/guard.yaml": "format_version: 1\naccepted:\n" +
			"  - value: edge-sw2\n    kind: hostname\n    scope: template.ttp\n    reason: a lab name\n    accepted_by: A Person\n    accepted_at: 2026-12-03T00:00:00Z\n",
	})
	rs := anonymizedCalls(t, root, toolCall{"read_parser", map[string]any{"parser": hostsDir}})
	served(t, "read_parser", rs[0])
	if !strings.Contains(rs[0].text, "Example: edge-sw2") {
		t.Errorf("the template isn't served as it is:\n%s", rs[0].text)
	}
}

// gottp anonymize --dry-run runs the same final check and names the file
// and kind, with a masked preview, never the value; it writes nothing.
func TestAnonymizeDryRunFinalCheck(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": "<doc>\nCaptured on core-rtr1.\n</doc>\n" + hostsTmpl})
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	r := runNoWrite(t, root, "anonymize", "--dry-run", "--in-place", "--by", "t")
	out := r.stdout + r.stderr
	if strings.Contains(strings.ToLower(out), "core-rtr1") {
		t.Fatalf("prints the value:\n%s", out)
	}
	if !strings.Contains(out, hostsDir+"/template.ttp") || !strings.Contains(out, "hostname") || !strings.Contains(out, "gottp mcp --anonymize") {
		t.Fatalf("doesn't name the file and kind:\n%s", out)
	}
}
