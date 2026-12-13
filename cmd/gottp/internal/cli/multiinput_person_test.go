package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

const miTemplate = "<group name=\"arp*\" input=\"arp\">\n{{ ip }} {{ mac }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n</group>\n"

// approve and stamp run over a multi-input parser's sample sets on the
// fixture library: one approved output per set, a passing test, and a
// stamp that changes only gottp_version.
// miCmd is miParser's command folder.
const miCmd = "example-os/commands/interfaces-with-version"

func TestApproveAndStampMultiInputCLI(t *testing.T) {
	released(t, "v0.5.0")
	root := multiInputLibrary(t)
	r := runIn(t, root, "", "approve", "--dry-run", miParser)
	if r.code != 0 || !strings.Contains(r.stdout, "new       "+miCmd+"/expected/1-2-3-a/edge-2.json") || strings.Contains(r.stdout+r.stderr, "multi-input-unsupported") {
		t.Fatalf("approve --dry-run: %+v", r)
	}
	r = runIn(t, root, "yes\n", "approve", miParser)
	if r.code != 0 {
		t.Fatalf("approve: %+v", r)
	}
	p := loadParser(t, root, miParser)
	if p.Samples[1].Expected == nil || p.Manifest.Provenance.GottpVersion != "v0.5.0" {
		t.Fatalf("after approve: %+v", p.Manifest.Provenance)
	}
	if r := runIn(t, root, "", "test", miParser); r.code != 0 {
		t.Fatalf("test after approve: %+v", r)
	}
	released(t, "v0.6.0")
	r = runIn(t, root, "", "stamp", miParser)
	if r.code != 0 {
		t.Fatalf("stamp: %+v", r)
	}
	if p := loadParser(t, root, miParser); p.Manifest.Provenance.GottpVersion != "v0.6.0" {
		t.Errorf("stamp didn't stamp: %+v", p.Manifest.Provenance)
	}
}

// sample add takes a multi-input parser's set: one capture per declared
// input, written byte for byte (CRLF and a BOM kept), named by --name,
// with the version from a capture and an expect-empty input; the guard's
// checks the set by variable, and it exits 0.
func TestSampleAddMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	intf := "\xef\xbb\xbfGi0/2 203.0.113.5 up\r\nGi0/3 203.0.113.6 down\r\n"
	ver := "Example OS Software, Version 1.2(3)A\r\nlab-rtr-beta uptime is 1 day\r\n"
	r := run(t, root, "sample", "add", miParser, "--name", "edge-3",
		"--input", "interfaces="+sampleFile(t, "rtr7.example-campus.intf", intf),
		"--input", "version="+sampleFile(t, "ver.txt", ver),
		"--version-input", "version")
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	for _, f := range []string{"samples/edge-3/interfaces.txt", "samples/edge-3/version.txt", "manifest.yaml"} {
		if !strings.Contains(r.stdout, "wrote "+realFile(t, root, miParser, filepath.FromSlash(f))) {
			t.Errorf("stdout doesn't list %s:\n%s", f, r.stdout)
		}
	}
	// The guard checks the set by variable, as it checks a single
	// sample, and passes it: no note, no problem.
	if !strings.Contains(r.stdout, "The sample guard passes these files") || strings.Contains(r.stdout, "Note:") || strings.Contains(r.stdout, "PROBLEM") {
		t.Errorf("want the guard's verdict on the set:\n%s", r.stdout)
	}
	for f, want := range map[string]string{"interfaces.txt": intf, "version.txt": ver} {
		got, err := os.ReadFile(realFile(t, root, miParser, "samples", "edge-3", f))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", f, got, err, want)
		}
	}
	p := loadParser(t, root, miParser)
	s := p.Samples[2]
	if s.Name != "edge-3" || s.Meta.VersionSource != parser.VersionFromInput || s.Meta.VersionInput != "version" || s.Meta.SoftwareVersion != "1.2(3)A" || s.Expected != nil {
		t.Errorf("sample = %+v", s.Meta)
	}

	// An empty capture marked expect-empty (the flag given twice in its
	// two spellings), asserted, as JSON with the note.
	r = run(t, root, "sample", "add", miParser, "--name", "edge-4", "--format", "json",
		"--input", "interfaces="+sampleFile(t, "i.txt", ""), "--expect-empty-input", "interfaces",
		"--input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input=version",
		"--version", "2.0", "--asserted")
	if r.code != 0 {
		t.Fatalf("sample add edge-4: %+v", r)
	}
	var doc struct {
		Guard  guard.Result `json:"guard"`
		Files  []string     `json:"files"`
		Sample string       `json:"sample"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.stdout, "guard_note") || doc.Sample != "edge-4" || len(doc.Files) != 4 || !doc.Guard.Passed {
		t.Errorf("json = %+v", doc)
	}
	// A sample of software version 2.0 goes to 2.0's parser of the
	// command, made on the same template.
	p = loadParser(t, root, "example-os/2-0/interfaces-with-version")
	if m := p.Samples[0].Meta; !reflect.DeepEqual(m.ExpectEmpty.Inputs, []string{"interfaces", "version"}) || m.VersionSource != parser.VersionAsserted {
		t.Errorf("edge-4 = %+v", m)
	}
}

// sample add refuses a bad sample set and writes nothing.
func TestSampleAddMultiInputRefusals(t *testing.T) {
	root := multiInputLibrary(t)
	intf := sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n")
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")
	empty := sampleFile(t, "e.txt", " \n")
	nul := sampleFile(t, "n.txt", "a\x00b\n")
	ok := []string{"--input", "interfaces=" + intf, "--input", "version=" + ver}
	cases := map[string]struct {
		args []string
		want string
	}{
		"no name":                     {append([]string{miParser}, ok...), "--name is required"},
		"a sample file too":           {append([]string{miParser, intf, "--name", "x"}, ok...), "with no sample file"},
		"missing capture":             {[]string{miParser, "--name", "x", "--input", "interfaces=" + intf}, "capture of version is missing"},
		"undeclared capture":          {append([]string{miParser, "--name", "x", "--input", "arp=" + intf}, ok...), `"arp" is not one of the parser's inputs`},
		"input twice":                 {append([]string{miParser, "--name", "x", "--input", "version=" + ver}, ok...), "given twice"},
		"bad input flag":              {[]string{miParser, "--name", "x", "--input", "interfaces"}, "want input=file"},
		"empty capture":               {[]string{miParser, "--name", "x", "--input", "interfaces=" + empty, "--input", "version=" + ver}, "capture of input interfaces is empty"},
		"NUL":                         {[]string{miParser, "--name", "x", "--input", "interfaces=" + nul, "--input", "version=" + ver}, "holds a NUL"},
		"missing file":                {[]string{miParser, "--name", "x", "--input", "interfaces=/nonexistent/x", "--input", "version=" + ver}, "capture of input interfaces"},
		"expect-empty bare":           {append([]string{miParser, "--name", "x", "--expect-empty"}, ok...), "--expect-empty-input <input>"},
		"version-input, v1":           {[]string{miSingle, intf, "--version-input", "version"}, "--version-input names a capture"},
		"expect-empty-input, v1":      {[]string{miSingle, intf, "--expect-empty-input=version"}, "--expect-empty-input marks"},
		"version-input and --version": {append([]string{miParser, "--name", "x", "--version-input", "version", "--version", "1.2(3)A"}, ok...), "give it alone"},
		"version-input undeclared":    {append([]string{miParser, "--name", "x", "--version-input", "arp"}, ok...), `version input "arp"`},
		"name the guard flags":        {append([]string{miParser, "--name", "rtr1.example-campus.zz"}, ok...), "looks like"},
		"name clash":                  {append([]string{miParser, "--name", "edge-1", "--version", "1.2(3)A", "--asserted"}, ok...), "already has a sample edge-1"},
		"set on a v1 parser":          {append([]string{miSingle, "--name", "x"}, ok...), "a set of captures is for a multi-input parser"},
		"file on a v2 parser":         {[]string{miParser, intf}, "not one text"},
	}
	before := treeSnapshot(t, root)
	for name, c := range cases {
		r := run(t, root, append([]string{"sample", "add"}, c.args...)...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: want exit 2 with %q: %+v", name, c.want, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a refusal wrote")
	}
}

// parser new makes a multi-input parser from --name, --input
// input="command" and a template, with an optional first sample set, and
// prints the guard's verdict on the new files.
func TestParserNewMultiInput(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := sampleFile(t, "t.ttp", miTemplate)
	dir := "example-os/1-2-3-a/arp-with-version"
	r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "arp with version",
		"--input", "arp=show arp", "--input", "version=show version", "--template", tmpl,
		"--sample", "lab-1", "--sample-input", "arp="+sampleFile(t, "a.txt", "192.0.2.10 0000.5e00.5301\r\n"),
		"--sample-input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--version-input", "version")
	if r.code != 0 {
		t.Fatalf("parser new: %+v", r)
	}
	if !strings.Contains(r.stdout, "created parser "+dir+" with sample set lab-1") || !strings.Contains(r.stdout, "The sample guard passes these files") || strings.Contains(r.stdout, "Note:") || strings.Contains(r.stdout, "PROBLEM") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	p := loadParser(t, root, dir)
	if !p.Manifest.MultiInput() || p.Manifest.Name != "arp with version" || p.Manifest.Inputs["arp"] != "show arp" || len(p.Samples) != 1 || string(p.Samples[0].Inputs[0].Text) != "192.0.2.10 0000.5e00.5301\r\n" {
		t.Fatalf("parser = %+v", p.Manifest)
	}
	// Its first set approves.
	released(t, "v0.5.0")
	if r := runIn(t, root, "", "approve", "--yes", dir); r.code != 0 {
		t.Errorf("approve the new parser: %+v", r)
	}

	// Without a sample set, as JSON.
	r = run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "arp with version 2",
		"--input", "arp=show arp", "--input", "version=show version", "--template", tmpl, "--format", "json")
	if r.code != 0 || strings.Contains(r.stdout, `"guard_note"`) || !strings.Contains(r.stdout, `"passed": true`) || strings.Contains(r.stdout, `"sample"`) {
		t.Errorf("parser new --format json: %+v", r)
	}
}

// parser new refuses a bad multi-input parser and writes nothing.
func TestParserNewMultiInputRefusals(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := sampleFile(t, "t.ttp", miTemplate)
	cap := sampleFile(t, "a.txt", "192.0.2.10 0000.5e00.5301\n")
	base := []string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--template", tmpl}
	cases := map[string]struct {
		args []string
		want string
	}{
		"one input":              {[]string{"--name", "arp join", "--input", "arp=show arp"}, "at least 2 inputs"},
		"no name":                {[]string{"--input", "arp=show arp", "--input", "version=show version"}, "--name is required"},
		"command and name":       {[]string{"--command", "show arp", "--name", "arp join", "--input", "arp=show arp", "--input", "version=show version"}, "not both"},
		"name is its command":    {[]string{"--name", "Show ARP", "--input", "arp=show arp", "--input", "version=show version"}, "the cleaned form of its own input arp's command"},
		"same command twice":     {[]string{"--name", "arp join", "--input", "arp=show arp", "--input", "version=Show  ARP"}, "same command once cleaned"},
		"input twice":            {[]string{"--name", "arp join", "--input", "arp=show arp", "--input", "arp=show arp"}, "given twice"},
		"bad input flag":         {[]string{"--name", "arp join", "--input", "arp", "--input", "version=show version"}, `want input="command"`},
		"input the guard flags":  {[]string{"--name", "arp join", "--input", "rtr1.example-campus.zz=show arp", "--input", "version=show version"}, "looks like"},
		"name the guard flags":   {[]string{"--name", "rtr1.example-campus.zz", "--input", "arp=show arp", "--input", "version=show version"}, "looks like"},
		"exists":                 {[]string{"--name", "Interfaces with version", "--input", "arp=show arp", "--input", "version=show version"}, "exists already"},
		"sample on v1":           {[]string{"--command", "show arp", "--sample", "x", "--sample-input", "arp=" + cap}, "first sample set is for a multi-input parser"},
		"sample without name":    {[]string{"--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--sample-input", "arp=" + cap}, "needs --sample <name>"},
		"incomplete set":         {[]string{"--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--sample", "lab-1", "--sample-input", "arp=" + cap}, "capture of version is missing"},
		"sample the guard flags": {[]string{"--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--sample", "10.20.30.40", "--sample-input", "arp=" + cap}, "looks like"},
	}
	before := treeSnapshot(t, root)
	for name, c := range cases {
		r := run(t, root, append(append([]string{}, base...), c.args...)...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: want exit 2 with %q: %+v", name, c.want, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a refusal wrote")
	}
}

// sample add and parser new take the library's write lock for a
// multi-input parser too: while another process holds it, they write
// nothing.
func TestMultiInputWritersRefuseAHeldLock(t *testing.T) {
	host := thisHost(t)
	root := multiInputLibrary(t)
	lock := writeLock(t, root, os.Getpid(), host)
	before := treeSnapshot(t, root)
	for name, args := range map[string][]string{
		"sample add": {"sample", "add", miParser, "--name", "edge-9", "--input", "interfaces=" + sampleFile(t, "i.txt", "Gi0/9 192.0.2.9 up\n"), "--input", "version=" + sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")},
		"parser new": {"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--template", sampleFile(t, "t.ttp", miTemplate)},
		"approve":    {"approve", "--yes", miParser},
		"stamp":      {"stamp", miParser},
	} {
		released(t, "v0.5.0")
		r := runIn(t, root, "", args...)
		if r.code != 2 || !strings.Contains(r.stderr, lock) {
			t.Errorf("%s: want a refusal naming the lock: %+v", name, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused writer wrote")
	}
}

// --expect-empty is the plain boolean everywhere; a multi-input parser's
// captures are marked with --expect-empty-input <input>, as gottp parse
// takes it, even for an input named true.
func TestExpectEmptyInputFlag(t *testing.T) {
	root := multiInputLibrary(t)
	// A single-command sample, with the v1 boolean forms.
	for name, flag := range map[string]string{"quiet-1": "--expect-empty", "quiet-2": "--expect-empty=true"} {
		r := run(t, root, "sample", "add", miSingle, sampleFile(t, "q.txt", "nothing here\n"), "--name", name, flag)
		if r.code != 0 {
			t.Errorf("%s: %+v", flag, r)
		}
	}
	r := run(t, root, "sample", "add", miSingle, sampleFile(t, "q.txt", "Example OS Software, Version 1.2(3)A\n"), "--name", "loud-1", "--expect-empty=false")
	if r.code != 0 {
		t.Errorf("--expect-empty=false: %+v", r)
	}
	p := loadParser(t, root, miSingle)
	for _, s := range p.Samples {
		want := strings.HasPrefix(s.Name, "quiet-")
		if s.Meta.ExpectEmpty.All != want {
			t.Errorf("%s expect_empty = %+v, want %v", s.Name, s.Meta.ExpectEmpty, want)
		}
	}

	// A multi-input parser with an input named true.
	tmpl := "<group name=\"t*\" input=\"true\">\n{{ a }} {{ b }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n</group>\n"
	dir := "example-os/1-2-3-a/truth-with-version"
	r = run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "truth with version",
		"--input", "true=show truth", "--input", "version=show version", "--template", sampleFile(t, "t.ttp", tmpl),
		"--sample", "lab-1", "--sample-input", "true="+sampleFile(t, "e.txt", "\n"),
		"--sample-input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true", "--asserted")
	if r.code != 0 {
		t.Fatalf("parser new --expect-empty-input true: %+v", r)
	}
	r = run(t, root, "sample", "add", dir, "--name", "lab-2", "--input", "true="+sampleFile(t, "e.txt", "\n"),
		"--input", "version="+sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n"), "--expect-empty-input", "true", "--expect-empty-input=version", "--version", "1.2(3)A", "--asserted")
	if r.code != 0 {
		t.Fatalf("sample add --expect-empty-input true: %+v", r)
	}
	p = loadParser(t, root, dir)
	if got := p.Samples[0].Meta.ExpectEmpty.Inputs; !reflect.DeepEqual(got, []string{"true"}) {
		t.Errorf("lab-1 expect_empty = %v", got)
	}
	if got := p.Samples[1].Meta.ExpectEmpty.Inputs; !reflect.DeepEqual(got, []string{"true", "version"}) {
		t.Errorf("lab-2 expect_empty = %v", got)
	}

	// The wrong flag for the parser's kind is a clear error.
	intf := sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n")
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")
	set := []string{"--input", "interfaces=" + intf, "--input", "version=" + ver}
	before := treeSnapshot(t, root)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"sample add: --expect-empty on a set":      {append([]string{"sample", "add", miParser, "--name", "x", "--expect-empty"}, set...), "use --expect-empty-input <input>"},
		"sample add: --expect-empty-input on a v1": {[]string{"sample", "add", miSingle, intf, "--expect-empty-input", "version"}, "--expect-empty-input marks a capture"},
		"parser new: --expect-empty":               {[]string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", "arp join", "--input", "arp=show arp", "--input", "version=show version", "--template", sampleFile(t, "t.ttp", miTemplate), "--sample", "lab-1", "--sample-input", "arp=" + intf, "--sample-input", "version=" + ver, "--expect-empty"}, "use --expect-empty-input <input>"},
		"parser new: --expect-empty-input on a v1": {[]string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show arp", "--template", sampleFile(t, "t.ttp", miTemplate), "--expect-empty-input", "arp"}, "first sample set is for a multi-input parser"},
	} {
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: want exit 2 with %q: %+v", name, c.want, r)
		}
	}
	if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
		t.Errorf("a refusal wrote")
	}
}

// --expect-empty-input with a sample file, on any parser, says how a set
// is given and how a single sample is marked, without telling a
// multi-input parser to use --expect-empty.
func TestExpectEmptyInputWithAFile(t *testing.T) {
	root := multiInputLibrary(t)
	f := sampleFile(t, "q.txt", "Gi0/0 192.0.2.1 up\n")
	for _, p := range []string{miParser, miSingle} {
		r := run(t, root, "sample", "add", p, f, "--expect-empty-input", "interfaces")
		if r.code != 2 || !strings.Contains(r.stderr, "--expect-empty-input marks a capture") || !strings.Contains(r.stderr, "--name <set> --input <input>=<file>") || strings.Contains(r.stderr, "use --expect-empty for") {
			t.Errorf("%s: %+v", p, r)
		}
	}
}
