package cli_test

import (
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
)

const (
	sfDir   = "example-os/1-2-3-a/show-alpha"
	sfOther = "example-os/1-2-3-a/show-other"
	sfModel = "example-os/1-2-3-a/show-model"
)

// selfFakeKey returns a key (a property-test seed's, propKey) and a host
// name hostsTmpl captures whose fake under that key is the name itself.
func selfFakeKey(t *testing.T) ([]byte, string) {
	t.Helper()
	shape := regexp.MustCompile(`^[a-z][a-z0-9-]+$`)
	for seed := int64(1); seed <= 400; seed++ {
		key := propKey(seed)
		h, ok := selfFakeHost(rand.New(rand.NewSource(seed)), key)
		if !ok || !shape.MatchString(h) {
			continue
		}
		a, err := guard.NewAnonymizer(key)
		if err != nil {
			t.Fatal(err)
		}
		if f, _ := a.Fake(guard.KindHostname, h); f == h {
			return key, h
		}
	}
	t.Fatal("no seed's key fakes a host name to itself")
	return nil, ""
}

// importKey imports key as the library's anonymizer key (into the test's
// own HOME: call isolateConfig first).
func importKey(t *testing.T, root string, key []byte) {
	t.Helper()
	enc, err := guard.EncodeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := run(t, root, "anonymize", "key", "import", keyFile); res.code != 0 {
		t.Fatalf("key import: %+v", res)
	}
}

// selfFakeLibrary is a library whose show-alpha parser has two samples:
// alpha-1 holds host, alpha-2 doesn't; show-other is clean. more is added.
func selfFakeLibrary(t *testing.T, host string, more map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if res := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); res.code != 0 {
		t.Fatalf("init: %+v", res)
	}
	files := map[string]string{
		"example-os/platform.yaml":         "platform: Example OS\n",
		sfDir + "/manifest.yaml":           propManifestFor("show alpha", "show-alpha", "alpha-1", "") + "  alpha-2:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		sfDir + "/template.ttp":            hostsTmpl,
		sfDir + "/samples/alpha-1.txt":     "interface Gi0/1 host " + host + "\n",
		sfDir + "/expected/alpha-1.json":   `[{"hosts": [{"hostname": "` + host + `", "name": "Gi0/1"}]}]` + "\n",
		sfDir + "/samples/alpha-2.txt":     "interface Gi0/2 host lab-sw8\n",
		sfDir + "/expected/alpha-2.json":   `[{"hosts": [{"hostname": "lab-sw8", "name": "Gi0/2"}]}]` + "\n",
		sfOther + "/manifest.yaml":         otherManifestStamped(),
		sfOther + "/template.ttp":          hostsTmpl,
		sfOther + "/samples/other-1.txt":   "interface Gi0/7 host lab-sw7\n",
		sfOther + "/expected/other-1.json": `[{"hosts": [{"hostname": "lab-sw7", "name": "Gi0/7"}]}]` + "\n",
	}
	for k, v := range more {
		files[k] = v
	}
	writeTree(t, root, files)
	// The library passes as a person made it.
	if res := run(t, root, "test", sfDir, sfOther); res.code != 0 {
		t.Fatalf("gottp test on the raw library: %+v", res)
	}
	return root
}

// #532: a host name whose fake under the library's key is itself
// (CheckUnchanged) withholds only the sample holding it, as a leftover
// does: the rest of the library, the parser's other sample included, is
// still served, and the value is in no reply.
func TestMCPAnonymizeSelfFakeWithholdsTheSample(t *testing.T) {
	isolateConfig(t)
	key, host := selfFakeKey(t)
	root := selfFakeLibrary(t, host, nil)
	importKey(t, root, key)
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	noHost := func(what string, r toolResult) {
		t.Helper()
		if strings.Contains(strings.ToLower(r.text), host) {
			t.Errorf("%s holds the self-fake host name %q:\n%s", what, host, r.text)
		}
	}

	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"`+sfDir+`/samples/alpha-1.txt"`) || strings.Contains(r.text, `"left_out"`) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	noHost("list_parsers", r)
	r = call(t, cs, "read_parser", map[string]any{"parser": sfDir})
	if r.isError || len(r.data["samples"].([]any)) != 1 || r.data["samples"].([]any)[0].(map[string]any)["name"] != "alpha-2" {
		t.Fatalf("read_parser %s:\n%s", sfDir, r.text)
	}
	noHost("read_parser", r)
	r = call(t, cs, "read_parser", map[string]any{"parser": sfOther})
	if r.isError || strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, "interface Gi0/7 host ") {
		t.Fatalf("read_parser %s:\n%s", sfOther, r.text)
	}
	for _, c := range []toolCall{
		{"check", map[string]any{"parser": sfDir}},
		{"parse", map[string]any{"parser": sfDir, "sample": "alpha-2"}},
		{"parse", map[string]any{"parser": sfOther, "sample": "other-1"}},
		{"run_tests", map[string]any{"paths": []string{sfOther}}},
	} {
		r := call(t, cs, c.tool, c.args)
		if r.isError {
			t.Errorf("%s %v: isError:\n%s", c.tool, c.args, r.text)
		}
		noHost(c.tool, r)
	}
	// #533: a run holding the withheld sample doesn't pass.
	r = call(t, cs, "run_tests", map[string]any{"paths": []string{sfDir}})
	if r.isError || r.data["passed"] != false || !strings.Contains(r.text, mcpserver.WithheldSampleMessage) {
		t.Errorf("run_tests %s:\n%s", sfDir, r.text)
	}
	noHost("run_tests", r)
	r = call(t, cs, "read_parser", map[string]any{"parser": sfDir + "/samples/alpha-1"})
	if !r.isError || !strings.Contains(r.text, "withheld samples are never served") {
		t.Fatalf("read_parser of the withheld sample:\n%s", r.text)
	}
	noHost("read_parser alpha-1", r)
}

// #532: a copy of the self-fake host name in another parser's sample is
// not replaced (the withheld sample no longer supplies it), so that
// sample is withheld too, and nothing carries the value.
func TestMCPAnonymizeSelfFakeCopyElsewhereIsWithheld(t *testing.T) {
	isolateConfig(t)
	key, host := selfFakeKey(t)
	root := selfFakeLibrary(t, host, map[string]string{
		sfOther + "/samples/other-1.txt":   "interface Gi0/7 host lab-sw7\n",
		sfOther + "/evidence/other-1.txt":  "uplink " + host + " uptime\n",
		sfOther + "/manifest.yaml":         strings.Replace(otherManifestStamped(), "    version_source: asserted\n", "    version_source: evidence\n    version_evidence: evidence/other-1.txt\n", 1),
		sfOther + "/expected/other-1.json": `[{"hosts": [{"hostname": "lab-sw7", "name": "Gi0/7"}]}]` + "\n",
	})
	importKey(t, root, key)
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	r := call(t, cs, "list_parsers", nil)
	if r.isError || !strings.Contains(r.text, `"`+sfDir+`/samples/alpha-1.txt"`) || !strings.Contains(r.text, `"`+sfOther+`/samples/other-1.txt"`) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	for _, c := range []toolCall{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": sfDir}},
		{"read_parser", map[string]any{"parser": sfOther}},
		{"run_tests", nil},
	} {
		r := call(t, cs, c.tool, c.args)
		if r.isError {
			t.Errorf("%s %v: isError:\n%s", c.tool, c.args, r.text)
		}
		if strings.Contains(strings.ToLower(r.text), host) {
			t.Errorf("%s %v holds the self-fake host name %q:\n%s", c.tool, c.args, host, r.text)
		}
	}
}

// #532: a self-fake the anonymizer can't attribute to a sample (the
// device name in the prompt of a generated, unapproved parser's sample,
// which is a value the server hands it, found in no sample it
// anonymizes) still fails the whole copy, and the loop ends.
func TestMCPAnonymizeUnattributedSelfFakeFailsTheCopy(t *testing.T) {
	isolateConfig(t)
	key, host := selfFakeKey(t)
	root := selfFakeLibrary(t, "lab-sw9", map[string]string{
		sfModel + "/manifest.yaml":       strings.Replace(propManifestFor("show model", "show-model", "model-1", ""), "  generator: human\n  gottp_version: v0.4.0\n", modelProvenance, 1),
		sfModel + "/template.ttp":        hostsTmpl,
		sfModel + "/samples/model-1.txt": host + "#show model\ninterface Gi0/3 host lab-sw3\n",
	})
	importKey(t, root, key)
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	r := call(t, cs, "list_parsers", nil)
	if !r.isError || !strings.Contains(r.text, mcpserver.SelfCheckMessage+" the library.") || strings.Contains(strings.ToLower(r.text), host) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
}

// #533: a sample that fails on the real library (gottp test fails) is
// withheld as its baseline; run_tests of a selection holding it doesn't
// pass, as for a left-out parser.
func TestMCPAnonymizeRunTestsFailsOnWithheldSample(t *testing.T) {
	isolateConfig(t)
	root := selfFakeLibrary(t, "lab-sw1", nil)
	writeTree(t, root, map[string]string{sfDir + "/expected/alpha-2.json": `[{"hosts": [{"hostname": "lab-sw8", "name": "Gi0/9"}]}]` + "\n"})
	if r := run(t, root, "test", sfDir); r.code == 0 {
		t.Fatalf("gottp test passes on the raw library: %+v", r)
	}
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	if r := call(t, cs, "list_parsers", nil); r.isError || !strings.Contains(r.text, `"`+sfDir+`/samples/alpha-2.txt"`) {
		t.Fatalf("list_parsers:\n%s", r.text)
	}
	for _, paths := range [][]string{nil, {"example-os/1-2-3-a"}, {sfDir}, {sfOther, sfDir}} {
		args := map[string]any{}
		if paths != nil {
			args["paths"] = paths
		}
		r := call(t, cs, "run_tests", args)
		if r.isError || r.data["passed"] != false || !strings.Contains(r.text, mcpserver.WithheldSampleMessage) || !strings.Contains(r.text, `"path": "`+sfDir+`/samples/alpha-2.txt"`) {
			t.Errorf("run_tests %v:\n%s", paths, r.text)
		}
	}
	if r := call(t, cs, "run_tests", map[string]any{"paths": []string{sfOther}}); r.isError || r.data["passed"] != true || strings.Contains(r.text, mcpserver.WithheldSampleMessage) {
		t.Errorf("run_tests %s:\n%s", sfOther, r.text)
	}
}

// A self-check failure other than a sample to withhold fails the call with
// a fixed message and the paths of the files involved only: no preview,
// rule name or count, so a hit and a miss read the same.
func TestMCPAnonymizeSelfCheckFailureIsFixed(t *testing.T) {
	// The template only matches host names of one shape, so anonymizing
	// changes the parse.
	tmpl := "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"core-[a-z0-9]+\") }}\n</group>\n"
	var replies []toolResult
	for _, sample := range []string{"interface Gi0/0 host core-rtr1\n", "interface Gi0/0 host core-sw77\ninterface Gi0/1 host core-sw78\n"} {
		isolateConfig(t)
		root := hostsLibrary(t, "")
		writeTree(t, root, map[string]string{hostsDir + "/template.ttp": tmpl, hostsDir + "/samples/edge-1.txt": sample})
		if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
			t.Fatalf("key new: %+v", r)
		}
		cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
		r := call(t, cs, "list_parsers", nil)
		// The other-failure path names the parser folder, never a file.
		want := mcpserver.AnonymizedNotice + "\n" + mcpserver.SelfCheckMessage + " " + hostsDir + "."
		if !r.isError || r.text != want {
			t.Fatalf("%q: reply\n%s\nwant\n%s", sample, r.text, want)
		}
		replies = append(replies, r)
	}
	if replies[0].text != replies[1].text || replies[0].isError != replies[1].isError {
		t.Fatalf("hit and miss differ:\n%s\n%s", replies[0].text, replies[1].text)
	}
}
