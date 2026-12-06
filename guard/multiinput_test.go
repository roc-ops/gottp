package guard_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

const (
	multiInputLibrary = "../testdata/multi-input-library"
	multiInputParser  = "example-os/1-2-3-a/interfaces-with-version"
)

// The guard checks a multi-input parser's sample sets as it checks single
// samples: the fixture (documentation addresses, a host name under a
// neutral variable name) passes, with no problem.
func TestScanChecksSampleSets(t *testing.T) {
	res, err := guard.Scan(os.DirFS(multiInputLibrary), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || len(res.Problems) != 0 || len(res.Findings) != 0 {
		t.Fatalf("the fixture doesn't pass: %+v", res)
	}
}

// fixtureFS copies the multi-input fixture library into memory.
func fixtureFS(t *testing.T) fstest.MapFS {
	t.Helper()
	src := os.DirFS(multiInputLibrary)
	out := fstest.MapFS{}
	if err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, p)
		out[p] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// The field layer parses a set through the template, each capture under
// its input's name: a sensitive variable's value is flagged in its own
// capture's file, at its line and column. A sensitive: tag names a
// variable path as for any parser, and the approved output is checked by
// key too.
func TestFieldLayerOverSets(t *testing.T) {
	f := fixtureFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m].Data = append(f[m].Data, []byte("sensitive:\n  ver.dev: hostname\n")...)
	res, err := guard.Scan(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	var got []string
	for _, fd := range res.Findings {
		if fd.Layer != guard.LayerField || fd.Kind != guard.KindHostname || fd.Variable != "ver.dev" {
			t.Errorf("unexpected finding: %v", fd)
			continue
		}
		got = append(got, fd.File)
		if fd.File == multiInputParser+"/samples/edge-1/version.txt" && (fd.Line != 2 || fd.Column != 1) {
			t.Errorf("the capture's finding is at %d:%d, not 2:1", fd.Line, fd.Column)
		}
	}
	want := []string{multiInputParser + "/expected/edge-1.json", multiInputParser + "/samples/edge-1/version.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("findings in %v, want %v", got, want)
	}

	// Selecting one capture checks the set through the template, and
	// reports only what is in that capture.
	res, err = guard.Scan(f, &guard.Options{Paths: []string{multiInputParser + "/samples/edge-1/interfaces.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Errorf("the interfaces capture alone: %+v", res)
	}
	res, err = guard.Scan(f, &guard.Options{Paths: []string{multiInputParser + "/samples/edge-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || len(res.Findings) != 1 || res.Findings[0].File != multiInputParser+"/samples/edge-1/version.txt" {
		t.Errorf("the set's folder: %+v", res.Findings)
	}

	// A tag of none takes a default name off: hostname is a default
	// sensitive name.
	f[multiInputParser+"/template.ttp"].Data = bytes.ReplaceAll(f[multiInputParser+"/template.ttp"].Data, []byte("{{ dev }}"), []byte("{{ hostname }}"))
	f[m].Data = bytes.Replace(f[m].Data, []byte("ver.dev: hostname"), []byte("ver.hostname: none"), 1)
	res, err = guard.Scan(f, &guard.Options{Paths: []string{multiInputParser + "/samples"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Errorf("hostname tagged none still flagged: %+v %+v", res.Findings, res.Problems)
	}
}

// A capture the template can't read is a problem on each selected capture
// of the set, which blocks.
func TestFieldLayerSetThatDoesntParse(t *testing.T) {
	f := fixtureFS(t)
	f[multiInputParser+"/template.ttp"].Data = []byte("<group name=\"interfaces*\" input=\"interfaces\">\n{{ name }} {{ ip }} {{ status }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version | re(\"[\") }}\n</group>\n")
	res, err := guard.Scan(f, &guard.Options{Paths: []string{multiInputParser + "/samples/edge-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || len(res.Problems) != 2 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	for _, p := range res.Problems {
		if !strings.Contains(p.Message, "the template couldn't read sample set "+multiInputParser+"/samples/edge-1") {
			t.Errorf("problem: %+v", p)
		}
	}
}

// A private address in one capture blocks: the pattern layer scans each
// capture, and a selection of the set blocks on it.
func TestPrivateAddressInOneCaptureBlocks(t *testing.T) {
	f := fixtureFS(t)
	capture := multiInputParser + "/samples/edge-1/interfaces.txt"
	f[capture].Data = bytes.Replace(f[capture].Data, []byte("192.0.2.1"), []byte("10.20.30.40"), 1)
	for _, sel := range [][]string{nil, {multiInputParser + "/samples/edge-1"}} {
		res, err := guard.Scan(f, &guard.Options{Paths: sel})
		if err != nil {
			t.Fatal(err)
		}
		if res.Passed || len(res.Findings) == 0 {
			t.Fatalf("%v: passed", sel)
		}
		for _, fd := range res.Findings {
			if fd.File != capture || fd.Kind != guard.KindIPv4 || fd.Line != 1 {
				t.Errorf("%v: finding %v", sel, fd)
			}
		}
	}
}

// --- the anonymizer over sets ---

const (
	setDir  = "example-os/1-2-3-a/links-with-version"
	setTmpl = "<group name=\"links*\" input=\"links\">\n{{ port }} {{ ip | IP }} to {{ peer }}\n</group>\n" +
		"<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n{{ hostname }} uptime is {{ uptime | ORPHRASE }}\n</group>\n"
	setManifest = "format_version: 2\nplatform: Example OS\nsoftware_version: 1.2(3)A\nname: links with version\ncommand_stem: links-with-version\n" +
		"inputs:\n  links: show links\n  version: show version\nprovenance:\n  generator: human\n" +
		"samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: input\n    version_input: version\n" +
		"sensitive:\n  links.peer: hostname\n"
)

// setLibrary is a library with one multi-input parser whose set lab-1 has
// the host name core-rtr7 in both captures (a link's peer, and the
// version's host name), with its approved output made by parsing it.
func setLibrary(t *testing.T, links, version string) fstest.MapFS {
	t.Helper()
	return setLibraryWith(t, setTmpl, links, version)
}

// setLibraryWith is setLibrary with another template.
func setLibraryWith(t *testing.T, tmpl, links, version string) fstest.MapFS {
	t.Helper()
	f := fstest.MapFS{
		"library.yaml":                        {Data: []byte("format_version: 1\nid: 0d6f3c1e-8a2b-4c5d-9e7f-1a2b3c4d5e6f\nname: sets\n")},
		"example-os/platform.yaml":            {Data: []byte("platform: Example OS\n")},
		setDir + "/manifest.yaml":             {Data: []byte(setManifest)},
		setDir + "/template.ttp":              {Data: []byte(tmpl)},
		setDir + "/samples/lab-1/links.txt":   {Data: []byte(links)},
		setDir + "/samples/lab-1/version.txt": {Data: []byte(version)},
	}
	p, err := parser.Load(f, setDir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.ParseInputs("lab-1", map[string][]byte{"links": []byte(links), "version": []byte(version)}, nil)
	if err != nil || !res.Passed {
		t.Fatalf("the set doesn't pass: %v %+v", err, res)
	}
	out, err := parser.ApprovedOutput(res.Output)
	if err != nil {
		t.Fatal(err)
	}
	f[setDir+"/expected/lab-1.json"] = &fstest.MapFile{Data: out}
	return f
}

const (
	setLinks   = "Gi0/0 10.0.3.77 to core-rtr7\nGi0/1 10.0.4.8 to edge-sw2\n"
	setVersion = "Example OS Software, Version 1.2(3)A\ncore-rtr7 uptime is 3 days\n"
)

func anonymizeSet(t *testing.T, f fs.FS, paths ...string) *guard.AnonymizeResult {
	t.Helper()
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, By: "tester", At: "2026-12-03T10:00:00Z", Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func setFake(t *testing.T, res *guard.AnonymizeResult, v string) string {
	t.Helper()
	for _, m := range res.Mapping {
		if m.Original == v {
			return m.Fake
		}
	}
	t.Fatalf("no fake for %q in %+v", v, res.Mapping)
	return ""
}

func setFiles(res *guard.AnonymizeResult) map[string][]byte {
	out := map[string][]byte{}
	for _, f := range res.Files {
		out[f.Path] = f.Data
	}
	return out
}

// One mapping over a set: a host name in both captures, and in the
// approved output, gets one fake. The self-check parses the anonymized set
// to the mapped approved output, the set is marked anonymized, and the
// guard passes the anonymized files.
func TestAnonymizeSetOneFakeAcrossCaptures(t *testing.T) {
	f := setLibrary(t, setLinks, setVersion)
	for _, sel := range []string{setDir, setDir + "/samples/lab-1", setDir + "/samples/lab-1/links.txt"} {
		res := anonymizeSet(t, f, sel)
		if res.Refused {
			t.Fatalf("%s: refused: %+v", sel, res.Failures)
		}
		if len(res.Samples) != 1 || res.Samples[0].Sample != "lab-1" || res.Samples[0].Parser != setDir {
			t.Fatalf("%s: samples %+v", sel, res.Samples)
		}
		fake := setFake(t, res, "core-rtr7")
		files := setFiles(res)
		links, version, expected := string(files[setDir+"/samples/lab-1/links.txt"]), string(files[setDir+"/samples/lab-1/version.txt"]), string(files[setDir+"/expected/lab-1.json"])
		for name, text := range map[string]string{"links": links, "version": version, "expected": expected} {
			if strings.Contains(text, "core-rtr7") || !strings.Contains(text, fake) {
				t.Errorf("%s: %s holds the original or not the one fake %q:\n%s", sel, name, fake, text)
			}
		}
		// Each capture changes only where its values stand.
		if want := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(setLinks, "core-rtr7", fake), "edge-sw2", setFake(t, res, "edge-sw2")), "10.0.3.77", setFake(t, res, "10.0.3.77")), "10.0.4.8", setFake(t, res, "10.0.4.8")); links != want {
			t.Errorf("%s: links capture:\n%q\nwant\n%q", sel, links, want)
		}
		if want := strings.ReplaceAll(setVersion, "core-rtr7", fake); version != want {
			t.Errorf("%s: version capture:\n%q\nwant\n%q", sel, version, want)
		}
		m, err := parser.ParseManifest(files[setDir+"/manifest.yaml"])
		if err != nil {
			t.Fatal(err)
		}
		if meta := m.Samples["lab-1"]; !meta.Anonymized || meta.AnonymizerRulesVersion == nil || *meta.AnonymizerRulesVersion != guard.AnonymizerRulesVersion {
			t.Errorf("%s: the set isn't marked anonymized: %+v", sel, meta)
		}

		// The anonymized library: its test passes, and the guard passes.
		over := fstest.MapFS{}
		for p, mf := range f {
			over[p] = mf
		}
		for p, d := range files {
			over[p] = &fstest.MapFile{Data: d}
		}
		p, err := parser.Load(over, setDir)
		if err != nil {
			t.Fatal(err)
		}
		chk, err := p.Check()
		if err != nil || !chk.Passed {
			t.Errorf("%s: the anonymized parser fails its check: %v %+v", sel, err, chk)
		}
		g, err := guard.Scan(over, nil)
		if err != nil || !g.Passed {
			t.Errorf("%s: the guard blocks the anonymized library: %v %+v", sel, err, g)
		}
		// Anonymizing it again is refused: it's already anonymized.
		again := anonymizeSet(t, over, setDir+"/samples/lab-1")
		if !again.Refused || again.Failures[0].Check != guard.CheckAlreadyAnonymized {
			t.Errorf("%s: anonymized twice: %+v", sel, again.Failures)
		}
	}
}

// An anonymized capture keeps its bytes: CRLF line ends and a byte order
// mark stay, and only the values change.
func TestAnonymizeSetByteExact(t *testing.T) {
	// The byte order mark is kept by the engine too: it's part of the
	// first port's name.
	links := "\ufeffGi0/0 10.0.3.77 to core-rtr7\r\nGi0/1 10.0.4.8 to edge-sw2\r\n"
	version := "Example OS Software, Version 1.2(3)A\r\ncore-rtr7 uptime is 3 days\r\n"
	f := setLibrary(t, links, version)
	res := anonymizeSet(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	files := setFiles(res)
	r := strings.NewReplacer("core-rtr7", setFake(t, res, "core-rtr7"), "edge-sw2", setFake(t, res, "edge-sw2"), "10.0.3.77", setFake(t, res, "10.0.3.77"), "10.0.4.8", setFake(t, res, "10.0.4.8"))
	if got, want := string(files[setDir+"/samples/lab-1/links.txt"]), r.Replace(links); got != want {
		t.Errorf("links:\n%q\nwant\n%q", got, want)
	}
	if got, want := string(files[setDir+"/samples/lab-1/version.txt"]), r.Replace(version); got != want {
		t.Errorf("version:\n%q\nwant\n%q", got, want)
	}
}

// A value one capture can't lose (glued to a word: a leftover) refuses the
// set: nothing of it is written, and the failure names that capture.
func TestAnonymizeSetLeftoverRefusesTheSet(t *testing.T) {
	// The boot image's name holds the host name glued to a letter, which
	// no rule replaces.
	tmpl := setTmpl + "<group name=\"boot\" input=\"version\">\nboot from {{ image }}\n</group>\n"
	f := setLibraryWith(t, tmpl, setLinks, setVersion+"boot from core-rtr7x\n")
	res := anonymizeSet(t, f, setDir)
	if !res.Refused || len(res.Files) != 0 {
		t.Fatalf("not refused: %+v", res)
	}
	found := false
	for _, fl := range res.Failures {
		if fl.Check == guard.CheckLeftover && fl.Path == setDir+"/samples/lab-1/version.txt" {
			found = true
		}
	}
	if !found {
		t.Errorf("failures: %+v", res.Failures)
	}
}

// A set that doesn't parse to its approved output now is a baseline
// refusal, named by the set's folder; the local report holds its captures
// by input.
func TestAnonymizeSetBaseline(t *testing.T) {
	f := setLibrary(t, setLinks, setVersion)
	f[setDir+"/expected/lab-1.json"].Data = []byte("[]\n")
	res := anonymizeSet(t, f)
	if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckBaseline || res.Failures[0].Path != setDir+"/samples/lab-1" {
		t.Fatalf("failures: %+v", res.Failures)
	}
	e := res.Report.Failures[0]
	if e.OriginalInputs["links"] != setLinks || e.OriginalInputs["version"] != setVersion || e.Original != "" {
		t.Errorf("report entry: %+v", e)
	}
}

// The self-check parses the anonymized set: a fake that changes how the
// template reads a capture fails it, naming the set.
func TestAnonymizeSetSelfCheck(t *testing.T) {
	// peer must be a word of letters, digits and dashes ending in a digit:
	// a host name's fake is letters and digits, so it passes; an IP's
	// fake must still be an IP.
	links := "Gi0/0 10.0.3.77 to core-rtr7\n"
	f := setLibrary(t, links, setVersion)
	res := anonymizeSet(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	// The anonymized output, parsed from the anonymized set, is the
	// approved output with the values mapped.
	files := setFiles(res)
	var doc []map[string]any
	if err := json.Unmarshal(files[setDir+"/expected/lab-1.json"], &doc); err != nil || len(doc) != 2 {
		t.Fatalf("expected: %v %s", err, files[setDir+"/expected/lab-1.json"])
	}
	ver := doc[1]["ver"].(map[string]any)
	if ver["hostname"] != setFake(t, res, "core-rtr7") || ver["version"] != "1.2(3)A" {
		t.Errorf("ver = %v", ver)
	}
}

// A value of a set given as a source of values (ValuesFrom) is replaced
// in another sample's files: here a single-command parser's sample that
// names the set's host.
func TestAnonymizeValuesFromASet(t *testing.T) {
	f := setLibrary(t, setLinks, setVersion)
	const other = "example-os/1-2-3-a/show-uptime"
	f[other+"/manifest.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show uptime\ncommand_stem: show-uptime\nprovenance:\n  generator: human\nsamples:\n  up-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")}
	f[other+"/template.ttp"] = &fstest.MapFile{Data: []byte("<group name=\"up\">\nuptime is {{ uptime | ORPHRASE }}\nlast reload by {{ who | ORPHRASE }}\n</group>\n")}
	f[other+"/samples/up-1.txt"] = &fstest.MapFile{Data: []byte("uptime is 3 days\nlast reload by core-rtr7 console\n")}
	// The host name stands in the sample under no variable: only the
	// set, a source of values, says it is one.
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, By: "tester", At: "2026-12-03T10:00:00Z", Paths: []string{other}, ValuesFrom: []string{setDir}})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range res.Mapping {
		if m.Original == "core-rtr7" {
			found = true
		}
	}
	if res.Refused || !found {
		t.Fatalf("the set's host name isn't among the values: %+v %+v", res.Failures, res.Mapping)
	}
	if got := string(setFiles(res)[other+"/samples/up-1.txt"]); strings.Contains(got, "core-rtr7") || !strings.Contains(got, setFake(t, res, "core-rtr7")) {
		t.Errorf("the sample keeps the set's host name:\n%s", got)
	}
	for _, fl := range res.Failures {
		if strings.Contains(fl.Message, "multi-input") {
			t.Errorf("a set as a source is refused: %+v", fl)
		}
	}
}

// --- failure reports with sets ---

// A multi-input parser's failure report carries its set: the guard checks
// each capture through the template, by variable, as it checks a single
// sample's input, so a report with only documentation values goes through
// and one with a sensitive variable's value blocks, scoped to the capture.
func TestFailureReportsOfMultiInput(t *testing.T) {
	const routing = "../testdata/multi-input-routing"
	fsys := os.DirFS(routing)
	p, err := parser.Load(fsys, "example-os/1-2-3-a/routing-undeclared-input")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reports) != 1 || res.Reports[0].Inputs == nil {
		t.Fatalf("reports = %+v", res.Reports)
	}
	if _, r, err := guard.ExportFailureReports(fsys, "reports.json", res.Reports); err != nil {
		t.Fatalf("reports export blocked: %v %+v", err, r)
	}
	data, _ := json.Marshal(res)
	if _, err := guard.CheckOutput(fsys, "stdout", data); err != nil {
		t.Fatalf("check output blocked: %v", err)
	}
	// A parser-level report (no sample) goes through.
	rep := res.Reports[0]
	rep.Sample, rep.Inputs, rep.ContextSamples = "", nil, nil
	if _, _, err := guard.ExportFailureReports(fsys, "reports.json", []parser.FailureReport{rep}); err != nil {
		t.Errorf("parser-level report: %v", err)
	}
}

// A sensitive variable's value in a report's set is found through the
// template, in its capture's string (each capture under its input), and
// an acceptance scoped to the capture's file covers it there.
func TestFailureReportSetFieldLayer(t *testing.T) {
	f := setLibrary(t, setLinks, setVersion)
	// Make the compare fail: a report carries the set.
	f[setDir+"/expected/lab-1.json"].Data = []byte("[{\"links\": []}, {\"ver\": {}}]\n")
	p, err := parser.Load(f, setDir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reports) != 1 || res.Reports[0].Inputs["version"] != setVersion {
		t.Fatalf("reports: %+v", res.Reports)
	}
	_, r, err := guard.ExportFailureReports(f, "reports.json", res.Reports)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v", err)
	}
	vars := map[string]bool{}
	for _, fd := range r.Findings {
		if fd.Layer == guard.LayerField && fd.Kind == guard.KindHostname && strings.HasPrefix(fd.Pointer, "/0/inputs/") {
			vars[path.Base(fd.Pointer)+" "+fd.Variable] = true
		}
	}
	if !vars["version ver.hostname"] || !vars["links links.peer"] {
		t.Errorf("field findings in the set: %v (%+v)", vars, r.Findings)
	}
	for _, pr := range r.Problems {
		t.Errorf("problem: %+v", pr)
	}

	// Accepting the values for the captures' files lets the report
	// through: a finding in a capture's string is scoped to that capture.
	g := "format_version: 1\naccepted:\n"
	for _, v := range []struct{ value, kind, scope string }{
		{"core-rtr7", "hostname", "samples/lab-1/links.txt"},
		{"core-rtr7", "hostname", "samples/lab-1/version.txt"},
		{"edge-sw2", "hostname", "samples/lab-1/links.txt"},
		{"10.0.3.77", "ipv4", "samples/lab-1/links.txt"},
		{"10.0.4.8", "ipv4", "samples/lab-1/links.txt"},
	} {
		g += "  - value: " + v.value + "\n    kind: " + v.kind + "\n    scope: " + v.scope + "\n    reason: lab values\n    accepted_by: tester\n    accepted_at: 2026-12-03T10:00:00Z\n"
	}
	f[setDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(g)}
	_, r, err = guard.ExportFailureReports(f, "reports.json", res.Reports)
	// The output is scoped to the set's captures and approved output (as a
	// single sample's is to its file), so the acceptances cover it too.
	if err != nil {
		t.Fatalf("still blocked: %v %+v", err, r.Findings)
	}

	// An acceptance for one capture doesn't cover the other capture's
	// copy of a value.
	f[setDir+"/guard.yaml"].Data = []byte(strings.Replace(g, "  - value: core-rtr7\n    kind: hostname\n    scope: samples/lab-1/version.txt\n    reason: lab values\n    accepted_by: tester\n    accepted_at: 2026-12-03T10:00:00Z\n", "", 1))
	_, r, err = guard.ExportFailureReports(f, "reports.json", res.Reports)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("the version capture's host name isn't flagged: %v", err)
	}
	for _, fd := range r.Findings {
		if fd.Pointer != "/0/inputs/version" || fd.Variable != "ver.hostname" {
			t.Errorf("finding: %v", fd)
		}
	}
}
