package cli_test

// gottp mcp --anonymize's final check over every file it serves. The host
// names are invented.

import (
	"strings"
	"testing"
)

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

// A template holding a sample's host name (in a <doc>) is served by no
// tool: the last check covers templates, not only samples. The parser is
// left out; list_parsers is still served.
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
