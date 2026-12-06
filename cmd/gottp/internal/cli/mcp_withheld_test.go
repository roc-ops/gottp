package cli_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
)

// The third review's fixture is the review fixture (hostsTmpl over
// hostsSample) with its sample named lab-1, so no file path the replies
// name shares a prefix with a host name.
const (
	labSample     = "lab-1"
	labSamplePath = hostsDir + "/samples/lab-1.txt"
)

func labLibrary(t *testing.T, provenance string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + provenance +
			"samples:\n  " + labSample + ":\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		hostsDir + "/template.ttp": hostsTmpl,
		labSamplePath:              hostsSample,
	})
	return root
}

// leaks reports whether text, less the fixed parts given, holds a host
// name of the fixture or any prefix of 2 or more characters of one.
func leaks(text string, fixed ...string) bool {
	for _, f := range fixed {
		text = strings.ReplaceAll(text, f, "")
	}
	for _, h := range hostNames {
		for k := 2; k <= len(h); k++ {
			if strings.Contains(text, h[:k]) {
				return true
			}
		}
	}
	return false
}

// hostsTmplWith is the review fixture's template with the host name's
// variable piped through more, and the group running macro when given.
func hostsTmplWith(macro, variable, more string) string {
	t := "<group name=\"hosts*\">\n"
	if macro != "" {
		t = "<macro>\n" + macro + "</macro>\n<group name=\"hosts*\" macro=\"m\">\n"
	}
	return t + "interface {{ name | re(\"Gi\\\\S+\") }} host {{ " + variable + " | re(\"[a-z0-9-]+\")" + more + " }}\n</group>\n"
}

// check, parse and infer_schema with a draft template, and parse with a
// sample name, on a parser whose samples MCP withholds, refuse with one
// fixed message before anything parses the samples: no error message,
// preview, count or timing of the draft over them can tell a probe that
// matches a host name from one that doesn't.
func TestMCPDraftOnWithheldParserIsRefusedUpFront(t *testing.T) {
	failMacro := func(prefix string) string {
		return "def m(d):\n    fail(\"" + prefix + "\" + d.get(\"x\", \"\"))\n"
	}
	loopMacro := func(first string) string {
		return "def m(d):\n    if d.get(\"x\", \"\").startswith(\"" + first + "\"):\n        while True:\n            pass\n    return d\n"
	}
	resub := func(k, re string) string {
		return "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"" + re + "\") | resub(\"^.{" + k + "}\", \"\") | append(\"QQQQQQQQQQQQ\") }}\n</group>\n"
	}
	type probe struct {
		name      string
		tool      string
		hit, miss map[string]any
	}
	draftCalls := func(name, hit, miss string) []probe {
		var out []probe
		for _, tool := range []string{"check", "infer_schema"} {
			out = append(out, probe{name, tool, map[string]any{"parser": hostsDir, "template": hit}, map[string]any{"parser": hostsDir, "template": miss}})
		}
		out = append(out,
			probe{name, "parse", map[string]any{"parser": hostsDir, "sample": labSample, "template": hit}, map[string]any{"parser": hostsDir, "sample": labSample, "template": miss}},
			probe{name, "parse", map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n", "template": hit}, map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n", "template": miss}},
		)
		return out
	}
	var probes []probe
	// The guard's problem message quoted the macro's failure.
	probes = append(probes, draftCalls("macro fail", hostsTmplWith(failMacro("V="), "x", ""), hostsTmplWith(failMacro("W="), "x", ""))...)
	// Previews of a resub'd value.
	for _, k := range []string{"0", "3", "6"} {
		probes = append(probes, draftCalls("resub "+k, resub(k, "[a-z0-9-]+"), resub(k, "x[a-z0-9-]+"))...)
	}
	// The number of findings.
	probes = append(probes, draftCalls("finding count", hostsProbe("c"), hostsProbe("x"))...)
	// Timing: a macro that loops only on a host name starting with c.
	probes = append(probes, draftCalls("timing", hostsTmplWith(loopMacro("c"), "x", ""), hostsTmplWith(loopMacro("x"), "x", ""))...)
	// A sample name that exists, and one that doesn't.
	probes = append(probes, probe{"sample name", "parse", map[string]any{"parser": hostsDir, "sample": labSample}, map[string]any{"parser": hostsDir, "sample": "no-such-sample"}})

	for name, prov := range map[string]string{
		"person-made, guard-blocked": "  generator: human\n",
		"model-made, unapproved":     "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n",
		"heuristic, unapproved":      heuristicProvenance,
	} {
		t.Run(name, func(t *testing.T) {
			root := labLibrary(t, prov)
			// A short time limit: a parse of the looping macro would
			// run into it.
			cs := connect(t, cli.MCPConfig{Library: root, ParseTimeout: 2 * time.Second})
			want := mcpserver.WithheldMessage + " (parser " + hostsDir + ")"
			for _, p := range probes {
				start := time.Now()
				hit := call(t, cs, p.tool, p.hit)
				if d := time.Since(start); d >= time.Second {
					t.Errorf("%s %s: took %s: something parsed the samples", p.name, p.tool, d)
				}
				miss := call(t, cs, p.tool, p.miss)
				if !hit.isError || hit.text != want || hit.data != nil {
					t.Errorf("%s %s: not the fixed refusal:\n%s", p.name, p.tool, hit.text)
				}
				if !reflect.DeepEqual(hit, miss) {
					t.Errorf("%s %s: the replies tell the probes apart:\nhit  %+v\nmiss %+v", p.name, p.tool, hit, miss)
				}
				if leaks(hit.text, mcpserver.WithheldMessage, hostsDir) || leaks(miss.text, mcpserver.WithheldMessage, hostsDir) {
					t.Errorf("%s %s: the reply holds part of a host name", p.name, p.tool)
				}
			}
		})
	}
}

// Every MCP guard block is a fixed message and the paths of the files
// involved: no masked preview, finding count, pointer or problem message.
func TestMCPGuardBlockCarriesNoDetails(t *testing.T) {
	root := labLibrary(t, "  generator: human\n")
	cs := connect(t, cli.MCPConfig{Library: root})
	want := mcpserver.GuardBlockMessage + " " + labSamplePath + ". " + mcpserver.GuardBlockAdvice
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"read_parser", map[string]any{"parser": hostsDir}},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/" + labSample}},
		{"check", map[string]any{"parser": hostsDir}},
		{"infer_schema", map[string]any{"parser": hostsDir}},
	} {
		r := call(t, cs, c.name, c.args)
		if !r.isError || r.text != want || r.data != nil {
			t.Errorf("%s %v: not the fixed block:\n%s", c.name, c.args, r.text)
		}
		if leaks(r.text, mcpserver.GuardBlockMessage, mcpserver.GuardBlockAdvice, labSamplePath) {
			t.Errorf("%s: the block holds part of a host name", c.name)
		}
	}
}

// The guard's "can't check it by variable" problem quotes no engine error
// in the command line's output either: a macro whose failure quotes the
// sample's host name.
func TestGuardProblemQuotesNoEngineError(t *testing.T) {
	root := labLibrary(t, "  generator: human\n")
	writeTree(t, root, map[string]string{hostsDir + "/template.ttp": hostsTmplWith("def m(d):\n    fail(\"V=\" + d.get(\"hostname\", \"\"))\n", "hostname", "")})
	for _, args := range [][]string{{"guard"}, {"guard", "--format", "json"}} {
		r := run(t, root, args...)
		if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "the template couldn't read example-os/commands/show-hosts/samples/1-2-3-a/lab-1.txt, so the guard can't check it by variable") {
			t.Fatalf("%v: %+v", args, r)
		}
		if holdsHostName(r.stdout+r.stderr) || strings.Contains(r.stdout+r.stderr, "V=") {
			t.Errorf("%v: quotes the engine's error:\n%s%s", args, r.stdout, r.stderr)
		}
	}
}
