package parser_test

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// The standard model of these tests is an invented, OpenConfig-style
// module set in testdata/standard: ex-interfaces (whose only top-level
// data comes from a uses, with a leafref list key), the ex-types module it
// imports, and ex-interfaces-dev, a deviation module that removes the
// in-errors counter.

const (
	exTypes      = "ex-types@2024-01-10.yang"
	exInterfaces = "ex-interfaces@2024-02-01.yang"
	exDev        = "ex-interfaces-dev@2024-03-01.yang"
)

const stdTemplate = `<group name="interface*" yang="ex-interfaces:interfaces/interface">
Interface {{ name }}
<group name="config">
  config name {{ name }} mtu {{ mtu | to_int }}
</group>
<group name="state">
  state name {{ name }} {{ oper-status }} mtu {{ mtu | to_int }} address {{ address }}
<group name="counters">
  counters in {{ in-octets | to_int }} out {{ out-octets | to_int }} errors {{ in-errors | to_int }}
</group>
</group>
</group>
`

const stdSample = `Interface eth0
  config name eth0 mtu 1500
  state name eth0 UP mtu 1500 address 192.0.2.1
  counters in 1234 out 5678 errors 0
Interface eth1
  config name eth1 mtu 9000
  state name eth1 DOWN mtu 9000 address 198.51.100.7
  counters in 1 out 2 errors 3
`

// stdModules reads the named files of testdata/standard into a module
// folder.
func stdModules(t *testing.T, files ...string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	for _, f := range files {
		b, err := os.ReadFile("testdata/standard/" + f)
		if err != nil {
			t.Fatal(err)
		}
		out[f] = &fstest.MapFile{Data: b}
	}
	return out
}

// pin pins each named file of mods.
func pin(t *testing.T, mods fstest.MapFS, files ...string) []parser.StandardModule {
	t.Helper()
	var out []parser.StandardModule
	for _, f := range files {
		name, rev, _ := strings.Cut(strings.TrimSuffix(f, ".yang"), "@")
		out = append(out, parser.StandardModule{Name: name, Revision: rev, SHA256: parser.ModuleSHA256(mods[f].Data)})
	}
	return out
}

// boundFolder is a standalone parser folder bound to binding, with one
// sample (approved when expected isn't empty).
func boundFolder(template, sample, expected string, binding []parser.StandardModule) fstest.MapFS {
	var m strings.Builder
	m.WriteString("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\nbinding:\n")
	for _, b := range binding {
		m.WriteString("  - name: " + b.Name + "\n    revision: " + b.Revision + "\n    sha256: " + b.SHA256 + "\n")
	}
	fsys := fstest.MapFS{
		"manifest.yaml":      {Data: []byte(m.String())},
		"template.ttp":       {Data: []byte(template)},
		"samples/edge-1.txt": {Data: []byte(sample)},
	}
	if expected != "" {
		fsys["expected/edge-1.json"] = &fstest.MapFile{Data: []byte(expected)}
	}
	return fsys
}

func loadBound(t *testing.T, fsys fstest.MapFS, sources ...fstest.MapFS) *parser.Parser {
	t.Helper()
	p, err := parser.Load(fsys, ".")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, s := range sources {
		p.StandardModules = append(p.StandardModules, s)
	}
	return p
}

func stdGate2(t *testing.T, p *parser.Parser) *parser.Gate2Result {
	t.Helper()
	res, err := runGate2(t, p)
	if err != nil {
		t.Fatalf("Gate2: %v", err)
	}
	checkResultJSON(t, "gate2_result", res)
	return res
}

func TestStandardBindingPasses(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	p := loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods)
	if !p.Bound() {
		t.Fatal("Bound() is false for a parser with a binding")
	}
	res := stdGate2(t, p)
	if !res.Passed {
		t.Fatalf("want gate 2 to pass, got:\n%s", describe(res.Failures))
	}
	if res.Module != "" {
		t.Errorf("a bound parser's gate 2 result has no module, got %q", res.Module)
	}

	// Gate 1, gate 2 and the compare all pass, with the output approved.
	pr, err := p.Parse("x", []byte(stdSample), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !pr.Passed {
		t.Fatalf("want the parse to pass: %+v", pr.Failures)
	}
	approved := boundFolder(stdTemplate, stdSample, string(pr.Output), b)
	c, err := loadBound(t, approved, mods).Check()
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", c)
	js, _ := json.MarshalIndent(c, "", "  ")
	if !c.Passed {
		t.Fatalf("want the check to pass, got %s", js)
	}
	if s := c.Samples[0]; !s.Gate1.Passed || s.Gate2 == nil || !s.Gate2.Passed || s.Compare == nil || !s.Compare.Passed {
		t.Fatalf("want gate 1, gate 2 and the compare to pass: %s", js)
	}
}

func TestStandardBindingBreaksModel(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	bad := strings.Replace(stdSample, "eth1 DOWN", "eth1 SIDEWAYS", 1)
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, bad, "", b), mods))
	fs := wantGate2Fail(t, res, parser.RuleYANGError)
	if fs[0].Validation == nil || fs[0].Validation.Module != "ex-interfaces" {
		t.Errorf("want the validation error to name module ex-interfaces: %+v", fs[0].Validation)
	}
}

func TestStandardBindingMissingModule(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	delete(mods, exTypes)
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f := wantGate2Fail(t, res, parser.RuleStandardModuleMissing)
	if !strings.Contains(f[0].Message, exTypes) {
		t.Errorf("want the message to name %s: %s", exTypes, f[0].Message)
	}

	// No module folder at all.
	res = stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b)))
	f = wantGate2Fail(t, res, parser.RuleStandardModuleMissing)
	if !strings.Contains(f[0].Message, "--yang-dir") {
		t.Errorf("want the message to say how to supply one: %s", f[0].Message)
	}
}

func TestStandardBindingWrongRevision(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	// The folder holds another revision of ex-types only.
	other := strings.Replace(string(mods[exTypes].Data), "revision 2024-01-10", "revision 2024-06-30", 1)
	delete(mods, exTypes)
	mods["ex-types@2024-06-30.yang"] = &fstest.MapFile{Data: []byte(other)}
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f := wantGate2Fail(t, res, parser.RuleStandardModuleRevision)
	if !strings.Contains(f[0].Message, "2024-06-30") || !strings.Contains(f[0].Message, "2024-01-10") {
		t.Errorf("want the message to name both revisions: %s", f[0].Message)
	}

	// A file named for the pinned revision whose latest revision is
	// another, pinned by its own sha256.
	mods = stdModules(t, exTypes, exInterfaces)
	mods[exTypes] = &fstest.MapFile{Data: []byte(other)}
	b = pin(t, mods, exTypes, exInterfaces)
	res = stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	wantGate2Fail(t, res, parser.RuleStandardModuleRevision)

	// An import with a revision-date other than the pinned revision.
	mods = stdModules(t, exTypes, exInterfaces)
	mods[exInterfaces] = &fstest.MapFile{Data: []byte(strings.Replace(string(mods[exInterfaces].Data), "import ex-types { prefix ext; }", "import ex-types { prefix ext; revision-date 2023-01-01; }", 1))}
	b = pin(t, mods, exTypes, exInterfaces)
	res = stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f = wantGate2Fail(t, res, parser.RuleStandardModuleRevision)
	if !strings.Contains(f[0].Message, "revision-date 2023-01-01") {
		t.Errorf("want the message to name the revision-date: %s", f[0].Message)
	}
}

func TestStandardBindingDigestMismatch(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	mods[exInterfaces] = &fstest.MapFile{Data: append(append([]byte(nil), mods[exInterfaces].Data...), "// edited\n"...)}
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f := wantGate2Fail(t, res, parser.RuleStandardModuleDigest)
	if !strings.Contains(f[0].Message, b[1].SHA256) {
		t.Errorf("want the message to name the pinned sha256: %s", f[0].Message)
	}

	// A second folder holding the pinned copy is used: the pin decides.
	good := stdModules(t, exTypes, exInterfaces)
	res = stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods, good))
	if !res.Passed {
		t.Fatalf("want the pinned copy in the second folder to be used, got:\n%s", describe(res.Failures))
	}
}

func TestStandardBindingUnpinnedImport(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	// ex-types is in the folder, but the binding doesn't pin it: nothing
	// is found by name alone.
	b := pin(t, mods, exInterfaces)
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f := wantGate2Fail(t, res, parser.RuleStandardModuleUnpinned)
	if !strings.Contains(f[0].Message, "imports ex-types") {
		t.Errorf("want the message to name the import: %s", f[0].Message)
	}
}

func TestStandardBindingDeviation(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces, exDev)
	b := pin(t, mods, exTypes, exInterfaces, exDev)
	// The deviation removes in-errors, which the template fills.
	res := stdGate2(t, loadBound(t, boundFolder(stdTemplate, stdSample, "", b), mods))
	f := wantGate2Fail(t, res, parser.RuleYANGWarning)
	if !strings.Contains(f[0].Message, "in-errors") {
		t.Errorf("want the deviated leaf named: %s", f[0].Message)
	}
	// A template that doesn't fill it passes.
	tmpl := strings.Replace(stdTemplate, " errors {{ in-errors | to_int }}", " errors {{ ignore }}", 1)
	res = stdGate2(t, loadBound(t, boundFolder(tmpl, stdSample, "", b), mods))
	if !res.Passed {
		t.Fatalf("want gate 2 to pass, got:\n%s", describe(res.Failures))
	}
}

func TestStandardBindingNamesUnpinnedModule(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	b := pin(t, mods, exTypes, exInterfaces)
	tmpl := strings.Replace(stdTemplate, `yang="ex-interfaces:`, `yang="other-model:`, 1)
	res := stdGate2(t, loadBound(t, boundFolder(tmpl, stdSample, "", b), mods))
	wantGate2Fail(t, res, parser.RuleSchemaBinding)
}

func TestStandardBindingAndSchemaIsLoadError(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	fsys := boundFolder(stdTemplate, stdSample, "", pin(t, mods, exTypes, exInterfaces))
	fsys["schema.yang"] = &fstest.MapFile{Data: []byte(ifSchema)}
	_, err := parser.Load(fsys, ".")
	var le *parser.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("want a load error, got %v", err)
	}
	if !strings.Contains(le.Error(), "never both") {
		t.Errorf("want the problem to say a parser has one or the other: %v", le)
	}
}

func TestStandardBindingInferRefused(t *testing.T) {
	mods := stdModules(t, exTypes, exInterfaces)
	p := loadBound(t, boundFolder(stdTemplate, stdSample, "", pin(t, mods, exTypes, exInterfaces)), mods)
	_, err := p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example"})
	var ie *parser.InferError
	if !errors.As(err, &ie) {
		t.Fatalf("want an InferError, got %v", err)
	}
	if !strings.Contains(ie.Message, "ex-interfaces@2024-02-01") {
		t.Errorf("want the refusal to name the binding: %s", ie.Message)
	}
}

func TestStandardBindingManifestRules(t *testing.T) {
	good := parser.StandardModule{Name: "ex-types", Revision: "2024-01-10", SHA256: strings.Repeat("a", 64)}
	for name, b := range map[string][]parser.StandardModule{
		"no revision":  {{Name: "ex-types", SHA256: good.SHA256}},
		"bad revision": {{Name: "ex-types", Revision: "2024-1-10", SHA256: good.SHA256}},
		"no sha256":    {{Name: "ex-types", Revision: good.Revision}},
		"short sha256": {{Name: "ex-types", Revision: good.Revision, SHA256: "abc"}},
		"no name":      {{Revision: good.Revision, SHA256: good.SHA256}},
		"twice":        {good, {Name: "ex-types", Revision: "2024-06-30", SHA256: good.SHA256}},
	} {
		if err := parser.ValidateBinding("binding", b); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if err := parser.ValidateBinding("binding", []parser.StandardModule{good}); err != nil {
		t.Errorf("good binding: %v", err)
	}
	// The manifest refuses a broken binding.
	fsys := boundFolder(stdTemplate, stdSample, "", []parser.StandardModule{{Name: "ex-types", Revision: "2024-01-10", SHA256: "abc"}})
	if _, err := parser.Load(fsys, "."); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("want a load error naming sha256, got %v", err)
	}
}

func TestStandardBindingText(t *testing.T) {
	b := []parser.StandardModule{
		{Name: "z", Revision: "2024-01-01", SHA256: strings.Repeat("1", 64)},
		{Name: "a", Revision: "2024-02-02", SHA256: strings.Repeat("2", 64)},
	}
	got := string(parser.BindingText(b))
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if !sort.StringsAreSorted(lines) || !strings.HasPrefix(lines[0], "a@2024-02-02 ") {
		t.Errorf("want one sorted line per module, got %q", got)
	}
	if !parser.SameBinding(b, []parser.StandardModule{b[1], b[0]}) {
		t.Error("SameBinding is order-sensitive")
	}
}

const (
	exSystem = "ex-system@2024-04-01.yang"
	exClock  = "ex-system-clock@2024-04-01.yang"
)

const clockTemplate = `<group name="clock*" yang="ex-system:system/clock">
Time zone {{ timezone }} offset {{ utc-offset | to_int }}
</group>
`

// A model whose data comes from a submodule: pinning the module and its
// submodule validates; leaving the submodule unpinned is refused.
func TestStandardBindingSubmodule(t *testing.T) {
	mods := stdModules(t, exSystem, exClock)
	sample := "Time zone UTC offset 0\n"
	res := stdGate2(t, loadBound(t, boundFolder(clockTemplate, sample, "", pin(t, mods, exSystem, exClock)), mods))
	if !res.Passed {
		t.Fatalf("want gate 2 to pass with the submodule pinned:\n%s", describe(res.Failures))
	}
	bad := strings.Replace(sample, "offset 0", "offset 99999", 1)
	res = stdGate2(t, loadBound(t, boundFolder(clockTemplate, bad, "", pin(t, mods, exSystem, exClock)), mods))
	wantGate2Fail(t, res, parser.RuleYANGError)
	res = stdGate2(t, loadBound(t, boundFolder(clockTemplate, sample, "", pin(t, mods, exSystem)), mods))
	f := wantGate2Fail(t, res, parser.RuleStandardModuleUnpinned)
	if !strings.Contains(f[0].Message, "includes ex-system-clock") {
		t.Errorf("want the include named: %s", f[0].Message)
	}
	// The submodule alone: its parent isn't pinned.
	res = stdGate2(t, loadBound(t, boundFolder(clockTemplate, sample, "", pin(t, mods, exClock)), mods))
	f = wantGate2Fail(t, res, parser.RuleStandardModuleUnpinned)
	if !strings.Contains(f[0].Message, "belongs to ex-system") {
		t.Errorf("want the belongs-to named: %s", f[0].Message)
	}
}
