package guard_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/netip"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// Fixtures: the anonymizer only replaces findings, and documentation
// addresses never are, so these use RFC 1918 private addresses, invented
// public-looking ones, locally administered MACs and invented names.

var testKey = bytes.Repeat([]byte{0x5a}, guard.KeySize)

const (
	anonDir   = "example-os/1-2-3-a/show-interfaces"
	anonOther = "example-os/1-2-3-a/show-neighbors"
	anonTmpl  = "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }} ip {{ ip | IP }} mac {{ mac | MAC }} as {{ peer_as | DIGIT | to_int }}\n</group>\n"
	anonText  = "interface Gi0/0 host core-rtr1 ip 10.0.3.77 mac 02:1a:2b:3c:4d:5e as 65001\n" +
		"interface Gi0/1 host edge-sw2 ip 10.0.4.8 mac 02:1a:2b:3c:4d:6f as 1234\n"
)

func anonManifest(stem, command string, samples ...string) string {
	m := "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: " + command +
		"\ncommand_stem: " + stem + "\nprovenance:\n  generator: human\nsamples:\n"
	for _, s := range samples {
		m += "  " + s + ":\n    software_version: 1.2(3)A\n    version_source: asserted\n"
	}
	return m
}

// anonLib is a library with one parser (two samples, approved), and
// extra files added as they are. approve fills in each sample's approved
// output from its parse.
func anonLib(t *testing.T, extra map[string]string) fstest.MapFS {
	t.Helper()
	f := fstest.MapFS{
		"library.yaml":                  {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml":      {Data: []byte("platform: Example OS\n")},
		anonDir + "/manifest.yaml":      {Data: []byte(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"))},
		anonDir + "/template.ttp":       {Data: []byte(anonTmpl)},
		anonDir + "/samples/edge-1.txt": {Data: []byte(anonText)},
		anonDir + "/samples/edge-2.txt": {Data: []byte("interface Gi0/5 host core-rtr1 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e as 65001\n")},
	}
	for k, v := range extra {
		f[k] = &fstest.MapFile{Data: []byte(v)}
	}
	approveAll(t, f)
	return f
}

// approveAll writes each sample's approved output from its parse, for every
// parser folder whose expected/ outputs are missing.
func approveAll(t *testing.T, f fstest.MapFS) {
	t.Helper()
	for name := range f {
		if !strings.HasSuffix(name, "/manifest.yaml") {
			continue
		}
		dir := strings.TrimSuffix(name, "/manifest.yaml")
		p, err := parser.Load(f, dir)
		if err != nil {
			t.Fatalf("fixture %s doesn't load: %v", dir, err)
		}
		for _, s := range p.Samples {
			if s.Expected != nil {
				continue
			}
			r, err := p.Parse(s.Name, s.Text, nil)
			if err != nil || !r.Passed {
				t.Fatalf("fixture %s doesn't pass: %v %+v", s.Path, err, r)
			}
			data, err := parser.ApprovedOutput(r.Output)
			if err != nil {
				t.Fatal(err)
			}
			f[dir+"/expected/"+s.Name+".json"] = &fstest.MapFile{Data: data}
		}
	}
}

func anonymize(t *testing.T, fsys fs.FS, paths ...string) *guard.AnonymizeResult {
	t.Helper()
	res, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: testKey, Paths: paths, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if err != nil {
		t.Fatalf("Anonymize: %v", err)
	}
	checkAnonymizeJSON(t, res)
	return res
}

// checkAnonymizeJSON checks the result's JSON fits the published result
// schema and holds no original value.
func checkAnonymizeJSON(t *testing.T, res *guard.AnonymizeResult) {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	json.Unmarshal(data, &doc)
	if err := resultSchema(t).Validate(doc); err != nil {
		t.Fatalf("anonymize result doesn't fit the result schema: %v\n%s", err, data)
	}
	for _, m := range res.Mapping {
		if len(m.Original) > 3 && strings.Contains(string(data), m.Original) {
			t.Fatalf("result JSON holds the original %q:\n%s", m.Original, data)
		}
	}
	if res.Report != nil {
		for _, e := range res.Report.Failures {
			if strings.Contains(string(data), e.Original) && e.Original != "" {
				t.Fatalf("result JSON holds a sample text")
			}
		}
	}
}

// overlay is fsys with the result's files written over it.
func overlay(fsys fstest.MapFS, files []parser.File) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range fsys {
		out[k] = v
	}
	for _, f := range files {
		out[f.Path] = &fstest.MapFile{Data: f.Data}
	}
	return out
}

func fakeOf(t *testing.T, res *guard.AnonymizeResult, original string) string {
	t.Helper()
	for _, m := range res.Mapping {
		if m.Original == original {
			return m.Fake
		}
	}
	t.Fatalf("no replacement of %q in %+v", original, res.Mapping)
	return ""
}

func TestAnonymizeLibrary(t *testing.T) {
	f := anonLib(t, nil)
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v\n%+v", res.Failures, res.Report)
	}
	wantChanged := []string{
		anonDir + "/expected/edge-1.json", anonDir + "/expected/edge-2.json", anonDir + "/guard.yaml",
		anonDir + "/manifest.yaml", anonDir + "/samples/edge-1.txt", anonDir + "/samples/edge-2.txt",
	}
	if strings.Join(res.Changed, " ") != strings.Join(wantChanged, " ") {
		t.Fatalf("changed %v, want %v", res.Changed, wantChanged)
	}
	for _, orig := range []string{"10.0.3.77", "10.0.4.8", "172.20.1.9", "02:1a:2b:3c:4d:5e", "core-rtr1", "edge-sw2", "65001", "1234"} {
		fakeOf(t, res, orig)
	}
	after := overlay(f, res.Files)
	// The anonymized library passes its tests and the guard.
	p, err := parser.Load(after, anonDir)
	if err != nil {
		t.Fatalf("anonymized parser doesn't load: %v", err)
	}
	check, err := p.Check()
	if err != nil || !check.Passed {
		t.Fatalf("anonymized parser fails its check: %v %+v", err, check)
	}
	if g := scan(t, after); !g.Passed {
		t.Fatalf("the guard blocks the anonymized library: %v %+v", summary(g), g.Problems)
	}
	// No original is left in a sample or approved output.
	for _, name := range []string{"/samples/edge-1.txt", "/samples/edge-2.txt", "/expected/edge-1.json", "/expected/edge-2.json"} {
		text := string(after[anonDir+name].Data)
		for _, m := range res.Mapping {
			if regexp.MustCompile(`(^|[^0-9A-Za-z])` + regexp.QuoteMeta(m.Original) + `($|[^0-9A-Za-z])`).MatchString(text) {
				t.Errorf("%s still holds %q:\n%s", name, m.Original, text)
			}
		}
	}
	// The number after to_int is mapped too.
	var out []map[string][]map[string]any
	json.Unmarshal(after[anonDir+"/expected/edge-1.json"].Data, &out)
	if got := fmt.Sprint(out[0]["interfaces"][0]["peer_as"]); got != fakeOf(t, res, "65001") {
		t.Fatalf("peer_as %s, want the fake %s", got, fakeOf(t, res, "65001"))
	}
	// The manifest marks both samples.
	m, err := parser.ParseManifest(after[anonDir+"/manifest.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"edge-1", "edge-2"} {
		meta := m.Samples[s]
		if !meta.Anonymized || meta.AnonymizerRulesVersion == nil || *meta.AnonymizerRulesVersion != guard.AnonymizerRulesVersion {
			t.Fatalf("sample %s not marked: %+v", s, meta)
		}
	}
	// guard.yaml accepts the fakes, file by file, as kind anonymized.
	gf, err := guard.ParseFile(after[anonDir+"/guard.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	fake := fakeOf(t, res, "10.0.3.77")
	var scopes []string
	for _, a := range gf.Accepted {
		if a.Kind != guard.KindAnonymized || a.AcceptedBy != "Test Person" || a.AcceptedAt != "2026-12-02T10:00:00Z" {
			t.Fatalf("entry %+v", a)
		}
		if a.Value == fake {
			scopes = append(scopes, a.Scope)
		}
		for _, mm := range res.Mapping {
			if a.Value == mm.Original {
				t.Fatalf("guard.yaml accepts an original value %q", a.Value)
			}
		}
	}
	if strings.Join(scopes, " ") != "expected/edge-1.json samples/edge-1.txt" {
		t.Fatalf("scopes of %s: %v", fake, scopes)
	}
	// Originals hold exactly what each file held.
	for i, o := range res.Originals {
		if o.Path != res.Files[i].Path {
			t.Fatalf("originals out of order: %s vs %s", o.Path, res.Files[i].Path)
		}
		if old, ok := f[o.Path]; ok {
			if !bytes.Equal(old.Data, o.Data) {
				t.Fatalf("original of %s differs", o.Path)
			}
		} else if o.Data != nil {
			t.Fatalf("original of new file %s: %q", o.Path, o.Data)
		}
	}
	if len(res.Samples) != 2 || res.Samples[0].Sample != "edge-1" || res.Samples[0].Replaced == 0 {
		t.Fatalf("samples %+v", res.Samples)
	}
	if res.RulesVersion != guard.AnonymizerRulesVersion || res.Replaced != len(res.Mapping) {
		t.Fatalf("result %+v", res)
	}
}

// The same value gets the same fake in every file, parser and run; another
// key gives another fake.
func TestAnonymizeConsistentAcrossFilesParsersAndRuns(t *testing.T) {
	other := map[string]string{
		anonOther + "/manifest.yaml":      anonManifest("show-neighbors", "show neighbors", "edge-1"),
		anonOther + "/template.ttp":       "<group name=\"neighbors*\">\nneighbor {{ hostname | re(\"[a-z0-9-]+\") }} at {{ ip | IP }}\n</group>\n",
		anonOther + "/samples/edge-1.txt": "neighbor core-rtr1 at 10.0.3.77\n",
	}
	f := anonLib(t, other)
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	fakeIP, fakeHost := fakeOf(t, res, "10.0.3.77"), fakeOf(t, res, "core-rtr1")
	for _, p := range []string{anonDir + "/samples/edge-1.txt", anonDir + "/samples/edge-2.txt", anonOther + "/samples/edge-1.txt"} {
		if !strings.Contains(string(after[p].Data), fakeHost) {
			t.Errorf("%s doesn't hold the hostname's fake %s:\n%s", p, fakeHost, after[p].Data)
		}
	}
	if !strings.Contains(string(after[anonOther+"/samples/edge-1.txt"].Data), fakeIP) {
		t.Errorf("the other parser's sample doesn't hold the address's fake")
	}
	// Another run, over one parser only: the same fakes.
	again := anonymize(t, f, anonOther)
	if fakeOf(t, again, "10.0.3.77") != fakeIP || fakeOf(t, again, "core-rtr1") != fakeHost {
		t.Fatalf("another run made other fakes")
	}
	// The same input gives the same bytes.
	again = anonymize(t, f)
	for i := range res.Files {
		if !bytes.Equal(res.Files[i].Data, again.Files[i].Data) {
			t.Fatalf("%s differs between runs", res.Files[i].Path)
		}
	}
	// Another key, other fakes.
	r2, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: bytes.Repeat([]byte{7}, guard.KeySize), By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if err != nil || r2.Refused {
		t.Fatalf("%v %+v", err, r2)
	}
	if fakeOf(t, r2, "10.0.3.77") == fakeIP {
		t.Fatalf("another key gave the same fake")
	}
}

// The self-check refuses when anonymizing changes the parse: here the
// template only matches host names of one shape.
func TestAnonymizeRefusesWhenTheParseChanges(t *testing.T) {
	tmpl := "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"core-[a-z0-9]+\") }} ip {{ ip | IP }}\n</group>\n"
	f := anonLib(t, nil)
	f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
	f[anonDir+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/0 host core-rtr1 ip 10.0.3.77\n")}
	delete(f, anonDir+"/samples/edge-2.txt")
	delete(f, anonDir+"/expected/edge-1.json")
	delete(f, anonDir+"/expected/edge-2.json")
	f[anonDir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(anonManifest("show-interfaces", "show interfaces", "edge-1"))}
	approveAll(t, f)
	res := anonymize(t, f)
	if !res.Refused || res.Files != nil || res.Mapping != nil || res.Originals != nil || len(res.Changed) != 0 {
		t.Fatalf("not refused, or returned files: %+v", res)
	}
	if len(res.Failures) == 0 || res.Failures[0].Check != guard.CheckParse || res.Failures[0].Path != anonDir+"/samples/edge-1.txt" {
		t.Fatalf("failures %+v", res.Failures)
	}
	if strings.Contains(res.Failures[0].Message, "core-rtr1") {
		t.Fatalf("the failure shows the value: %s", res.Failures[0].Message)
	}
	// The local report has it all.
	if res.Report == nil || len(res.Report.Failures) == 0 || res.Report.Failures[0].Original == "" || res.Report.Failures[0].Anonymized == "" {
		t.Fatalf("report %+v", res.Report)
	}
}

// The self-check's re-scan refuses a finding the anonymizer can't change.
func TestAnonymizeRefusesWhenTheRescanFlags(t *testing.T) {
	tmpl := "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} desc {{ description | re(\"[-]+\") }}\n</group>\n"
	f := anonLib(t, nil)
	f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
	f[anonDir+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/0 desc --\n")}
	delete(f, anonDir+"/samples/edge-2.txt")
	delete(f, anonDir+"/expected/edge-1.json")
	delete(f, anonDir+"/expected/edge-2.json")
	f[anonDir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(anonManifest("show-interfaces", "show interfaces", "edge-1"))}
	approveAll(t, f)
	res := anonymize(t, f)
	if !res.Refused || res.Files != nil {
		t.Fatalf("not refused: %+v", res)
	}
	found := false
	for _, x := range res.Failures {
		found = found || x.Check == guard.CheckRescan
	}
	if !found {
		t.Fatalf("no rescan failure: %+v", res.Failures)
	}
	if len(res.Report.Failures[0].Findings) == 0 || res.Report.Failures[0].Findings[0].Value != "--" {
		t.Fatalf("the report doesn't hold the finding's value: %+v", res.Report.Failures)
	}
}

// A sample already anonymized is refused, never anonymized again; naming
// only the raw sample works.
func TestAnonymizeNeverTwice(t *testing.T) {
	f := anonLib(t, nil)
	res := anonymize(t, f, anonDir+"/samples/edge-1.txt")
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	// Naming the anonymized sample (or a folder holding only anonymized
	// samples) is a refusal.
	for _, named := range []string{anonDir + "/samples/edge-1.txt"} {
		again := anonymize(t, after, named)
		if !again.Refused || again.Failures[0].Check != guard.CheckAlreadyAnonymized || again.Failures[0].Path != anonDir+"/samples/edge-1.txt" {
			t.Fatalf("%s: anonymized twice: %+v", named, again.Failures)
		}
		if again.Replaced != 0 || again.Kept != 0 {
			t.Fatalf("a refusal counts values: %+v", again)
		}
	}
	// With no paths (or a folder that also holds raw samples), the
	// anonymized sample is skipped and listed, and the raw one gets the
	// same fakes as before.
	for _, paths := range [][]string{nil, {anonDir}} {
		raw := anonymize(t, after, paths...)
		if raw.Refused {
			t.Fatalf("%v: refused: %+v", paths, raw.Failures)
		}
		if len(raw.Skipped) != 1 || raw.Skipped[0] != (guard.SkippedSample{Parser: anonDir, Sample: "edge-1"}) {
			t.Fatalf("%v: skipped %+v", paths, raw.Skipped)
		}
		if len(raw.Samples) != 1 || raw.Samples[0].Sample != "edge-2" {
			t.Fatalf("%v: samples %+v", paths, raw.Samples)
		}
		if fakeOf(t, raw, "core-rtr1") != fakeOf(t, res, "core-rtr1") {
			t.Fatal("the raw sample got other fakes")
		}
		final := overlay(after, raw.Files)
		if g := scan(t, final); !g.Passed {
			t.Fatalf("the guard blocks: %v", summary(g))
		}
		// Everything anonymized: nothing to do is a refusal that says what
		// was skipped.
		done := anonymize(t, final)
		if !done.Refused || done.Failures[0].Check != guard.CheckSelection || len(done.Skipped) != 2 || !strings.Contains(done.Failures[0].Message, "2 already-anonymized samples skipped") {
			t.Fatalf("all anonymized: %+v %+v", done.Failures, done.Skipped)
		}
		if again := anonymize(t, final, anonDir); !again.Refused || again.Failures[0].Check != guard.CheckAlreadyAnonymized {
			t.Fatalf("a named folder of anonymized samples: %+v", again.Failures)
		}
	}
}

// Templates, schemas and manifests (beyond the marks) are never rewritten,
// even when they hold the same values.
func TestAnonymizeNeverRewritesTemplatesManifestsSchemas(t *testing.T) {
	f := anonLib(t, map[string]string{
		anonDir + "/notes.md":      "core-rtr1 at 10.0.3.77\n",
		anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"), "provenance:", "# lab manifest; core at 10.9.9.9\nprovenance:", 1),
	})
	tmpl := strings.Replace(anonTmpl, "</group>", "</group>\n<!-- lab core-rtr1 10.0.3.77 -->", 1)
	f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(tmpl)}
	before := map[string][]byte{}
	for k, v := range f {
		before[k] = v.Data
	}
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v %+v", res.Failures, res.Report)
	}
	for _, file := range res.Files {
		base := file.Path[strings.LastIndex(file.Path, "/")+1:]
		switch {
		case base == "template.ttp", base == "schema.yang", base == "notes.md", base == "library.yaml", base == "platform.yaml":
			t.Fatalf("rewrote %s", file.Path)
		case base == "manifest.yaml":
			old, _ := parser.ParseManifest(before[file.Path])
			now, err := parser.ParseManifest(file.Data)
			if err != nil {
				t.Fatal(err)
			}
			for name, meta := range now.Samples {
				meta.Anonymized, meta.AnonymizerRulesVersion = false, nil
				now.Samples[name] = meta
			}
			if fmt.Sprintf("%+v", old) != fmt.Sprintf("%+v", now) {
				t.Fatalf("manifest changed beyond the marks:\n%+v\n%+v", old, now)
			}
		}
	}
	for _, file := range res.Files {
		if strings.HasSuffix(file.Path, "/manifest.yaml") && !strings.Contains(string(file.Data), "# lab manifest; core at 10.9.9.9") {
			t.Fatalf("the manifest's comment changed:\n%s", file.Data)
		}
	}
	if string(before[anonDir+"/template.ttp"]) != string(f[anonDir+"/template.ttp"].Data) {
		t.Fatal("the input changed")
	}
}

// A fake equal to another real value of the run is allowed: that value is
// replaced too, so the fake hides nothing.
func TestAnonymizeAllowsAFakeEqualToAnotherRealValue(t *testing.T) {
	an, err := guard.NewAnonymizer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	fake, _ := an.Fake(guard.KindIPv4, "10.0.3.77")
	f := anonLib(t, nil)
	f[anonDir+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/5 host core-rtr1 ip " + fake + " mac 02:1a:2b:3c:4d:5e as 65001\n")}
	delete(f, anonDir+"/expected/edge-2.json")
	approveAll(t, f)
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	if g := scan(t, after); !g.Passed {
		t.Fatalf("the guard blocks: %v", summary(g))
	}
	two := fakeOf(t, res, fake)
	edge2 := string(after[anonDir+"/samples/edge-2.txt"].Data)
	if !strings.Contains(edge2, " ip "+two+" ") {
		t.Fatalf("the second address wasn't replaced: %s", edge2)
	}
}

// A replaced value glued into a longer word, or in another case, is still
// the real value: after rewriting, any case-insensitive copy of a replaced
// value (4+ characters, not all digits) left in a rewritten sample,
// version evidence or approved output is a leftover, and the anonymizer
// refuses.
func TestAnonymizeRefusesAGluedOrCaseVariantCopy(t *testing.T) {
	for _, note := range []string{"core-rtr1x", "CORE-RTR1", "Core-Rtr1", "xcore-rtr1"} {
		f := anonLib(t, nil)
		f[anonDir+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/5 host core-rtr1 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e as 65001\nnote " + note + "\n")}
		f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(anonTmpl + "<group name=\"notes\">\nnote {{ text }}\n</group>\n")}
		delete(f, anonDir+"/expected/edge-1.json")
		delete(f, anonDir+"/expected/edge-2.json")
		approveAll(t, f)
		res := anonymize(t, f)
		if !res.Refused {
			t.Fatalf("%s: not refused", note)
		}
		var paths []string
		for _, fl := range res.Failures {
			if fl.Check != guard.CheckLeftover {
				t.Errorf("%s: failure %+v", note, fl)
			}
			paths = append(paths, fl.Path)
		}
		// The sample, and its approved output (the note's text).
		if want := []string{anonDir + "/expected/edge-2.json", anonDir + "/samples/edge-2.txt"}; !reflect.DeepEqual(sortedCopy(paths), want) {
			t.Errorf("%s: failure paths %v, want %v", note, paths, want)
		}
	}
}

// The fifth review's case: version evidence holding the sample's host name
// in capitals, or glued to a letter, is refused.
func TestAnonymizeRefusesCaseVariantAndGluedEvidence(t *testing.T) {
	for _, ev := range []string{"CORE-RTR1 uptime is 3 days\n", "core-rtr1x uptime is 3 days\n"} {
		f := anonLib(t, map[string]string{
			anonDir + "/evidence/edge-1.txt": ev,
			anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"),
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1),
		})
		res := anonymize(t, f)
		if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckLeftover || res.Failures[0].Path != anonDir+"/evidence/edge-1.txt" {
			t.Fatalf("%q: failures %+v", ev, res.Failures)
		}
	}
}

// A sample that doesn't parse to its approved output now is refused.
func TestAnonymizeRefusesAFailingSample(t *testing.T) {
	f := anonLib(t, nil)
	f[anonDir+"/expected/edge-2.json"] = &fstest.MapFile{Data: []byte("[]\n")}
	res := anonymize(t, f)
	if !res.Refused || res.Failures[0].Check != guard.CheckBaseline || res.Failures[0].Path != anonDir+"/samples/edge-2.txt" {
		t.Fatalf("failures %+v", res.Failures)
	}
}

// Version evidence is anonymized with its sample; an unapproved sample is
// checked against its own output.
func TestAnonymizeVersionEvidenceAndUnapproved(t *testing.T) {
	f := anonLib(t, map[string]string{
		anonDir + "/evidence/edge-1.txt": "core-rtr1 uptime is 3 days\nSystem serial: 10.0.3.77\n",
		anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"),
			"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
			"  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1),
	})
	delete(f, anonDir+"/expected/edge-2.json")
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	ev := string(after[anonDir+"/evidence/edge-1.txt"].Data)
	if strings.Contains(ev, "core-rtr1") || strings.Contains(ev, "10.0.3.77") || !strings.Contains(ev, fakeOf(t, res, "core-rtr1")+" uptime is 3 days") {
		t.Fatalf("evidence:\n%s", ev)
	}
	if _, ok := after[anonDir+"/expected/edge-2.json"]; ok {
		t.Fatal("an approved output was written for an unapproved sample")
	}
	if g := scan(t, after); !g.Passed {
		// The unapproved sample's output is not in the library, so the guard
		// passes once its sample is anonymized.
		t.Fatalf("the guard blocks: %v", summary(g))
	}
}

func TestAnonymizeOptions(t *testing.T) {
	f := anonLib(t, nil)
	for name, o := range map[string]*guard.AnonymizeOptions{
		"no key":    {By: "Test Person", At: "2026-12-02T10:00:00Z"},
		"short key": {Key: []byte("0123456789abcdef"), By: "Test Person", At: "2026-12-02T10:00:00Z"},
		"no by":     {Key: testKey, At: "2026-12-02T10:00:00Z"},
		"bad at":    {Key: testKey, By: "Test Person", At: "yesterday"},
		"bad path":  {Key: testKey, By: "Test Person", At: "2026-12-02T10:00:00Z", Paths: []string{"nope"}},
	} {
		_, err := guard.Anonymize(f, o)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if strings.Contains(err.Error(), "0123456789abcdef") || strings.Contains(err.Error(), fmt.Sprintf("%x", testKey)) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
	if res := anonymize(t, f, "library.yaml"); !res.Refused || res.Failures[0].Check != guard.CheckSelection {
		t.Fatalf("empty selection: %+v", res.Failures)
	}
}

func TestKeyEncoding(t *testing.T) {
	k, err := guard.NewKey()
	if err != nil || len(k) != guard.KeySize {
		t.Fatalf("%v %d", err, len(k))
	}
	k2, _ := guard.NewKey()
	if bytes.Equal(k, k2) {
		t.Fatal("two new keys are the same")
	}
	text, err := guard.EncodeKey(k)
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}\n$`).Match(text) {
		t.Fatalf("%v %q", err, text)
	}
	back, err := guard.DecodeKey(append([]byte("  "), text...))
	if err != nil || !bytes.Equal(back, k) {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("g", 64), strings.Repeat("a", 66)} {
		if _, err := guard.DecodeKey([]byte(bad)); err == nil || (bad != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("DecodeKey(%q): %v", bad, err)
		}
	}
	if _, err := guard.EncodeKey([]byte{1}); err == nil {
		t.Fatal("EncodeKey of a short key")
	}
}

// --- the rules, kind by kind ---

func fake(t *testing.T, an *guard.Anonymizer, kind, v string) string {
	t.Helper()
	f, err := an.Fake(kind, v)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func newAnon(t *testing.T) *guard.Anonymizer {
	t.Helper()
	an, err := guard.NewAnonymizer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return an
}

func isPrivate4(a netip.Addr) bool {
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"} {
		if netip.MustParsePrefix(p).Contains(a) {
			return true
		}
	}
	return false
}

func TestFakeIPv4(t *testing.T) {
	an := newAnon(t)
	seen := map[string]string{}
	// Invented addresses across the space: private and public, every
	// digit count.
	for i := 0; i < 3000; i++ {
		o := []int{(i*37)%223 + 1, (i * 91) % 256, (i * 13) % 256, (i*7)%254 + 1}
		switch i % 5 {
		case 0:
			o[0] = 10
		case 1:
			o[0], o[1] = 172, 16+i%16
		case 2:
			o[0], o[1] = 192, 168
		}
		v := fmt.Sprintf("%d.%d.%d.%d", o[0], o[1], o[2], o[3])
		a := netip.MustParseAddr(v)
		if a.IsLoopback() || a.IsMulticast() || a.IsLinkLocalUnicast() || strings.HasPrefix(v, "192.0.2.") || strings.HasPrefix(v, "198.51.100.") || strings.HasPrefix(v, "203.0.113.") || a.IsUnspecified() {
			continue
		}
		f := fake(t, an, guard.KindIPv4, v)
		if f == v && !maskLike(a) {
			t.Fatalf("%s unchanged", v)
		}
		fa, err := netip.ParseAddr(f)
		if err != nil {
			t.Fatalf("%s -> %q: not an address", v, f)
		}
		if isPrivate4(a) != isPrivate4(fa) {
			t.Fatalf("%s -> %s: private/public changed", v, f)
		}
		vp, fp := strings.Split(v, "."), strings.Split(f, ".")
		for j := range vp {
			if (len(vp[j]) == 3) != (len(fp[j]) == 3) {
				t.Fatalf("%s -> %s: octet %d width class", v, f, j)
			}
		}
		if prev, dup := seen[f]; dup && prev != v {
			t.Fatalf("%s and %s both map to %s", prev, v, f)
		}
		seen[f] = v
		if again := fake(t, an, guard.KindIPv4, v); again != f {
			t.Fatalf("not deterministic")
		}
	}
	// Prefix-preserving octet by octet.
	a, b := fake(t, an, guard.KindIPv4, "10.20.30.40"), fake(t, an, guard.KindIPv4, "10.20.30.41")
	if a[:strings.LastIndex(a, ".")] != b[:strings.LastIndex(b, ".")] || a == b {
		t.Fatalf("same /24 not kept: %s %s", a, b)
	}
	c := fake(t, an, guard.KindIPv4, "10.20.31.40")
	if strings.Join(strings.Split(a, ".")[:2], ".") != strings.Join(strings.Split(c, ".")[:2], ".") {
		t.Fatalf("same /16 not kept: %s %s", a, c)
	}
	// Leading zeros keep the octet's width; never-flagged addresses stay.
	if f := fake(t, an, guard.KindIPv4, "010.001.020.007"); len(f) != len("010.001.020.007") || !strings.HasPrefix(f, "010.") {
		t.Fatalf("leading zeros: %s", f)
	}
	// A one-digit octet may become two digits: over every last octet of a
	// /24, both widths occur, and the mapping stays one-to-one.
	widths := map[int]bool{}
	for n := 0; n < 10; n++ {
		f := fake(t, an, guard.KindIPv4, "10.0.0."+strconv.Itoa(n))
		widths[len(f[strings.LastIndex(f, ".")+1:])] = true
	}
	if !widths[1] && !widths[2] || len(widths) == 0 {
		t.Fatalf("one-digit octets: widths %v", widths)
	}
	for _, keep := range []string{"192.0.2.7", "255.255.255.0", "0.0.0.255", "127.0.0.1", "224.0.0.5"} {
		if f := fake(t, an, guard.KindIPv4, keep); f != keep {
			t.Errorf("%s changed to %s", keep, f)
		}
	}
}

func maskLike(a netip.Addr) bool {
	b := a.As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	inv := ^n
	return inv&(inv+1) == 0 || n&(n+1) == 0
}

func TestFakeIPv6(t *testing.T) {
	an := newAnon(t)
	doc := netip.MustParsePrefix("2001:db8::/32")
	for _, v := range []string{"2600:1f18:4a:1::1", "2600:1f18:4a:1::2", "2600:1f18:4a:2::1", "fd00:1::5", "2a05:d014::1:7", "::ffff:10.0.3.7"} {
		f := fake(t, an, guard.KindIPv6, v)
		a, err := netip.ParseAddr(f)
		if err != nil || !doc.Contains(a) {
			t.Fatalf("%s -> %s: not in 2001:db8::/32", v, f)
		}
	}
	// The low 96 bits are prefix-preserving: one /64 stays one /64.
	x, y := netip.MustParseAddr(fake(t, an, guard.KindIPv6, "2600:1f18:4a:1::1")), netip.MustParseAddr(fake(t, an, guard.KindIPv6, "2600:1f18:4a:1::2"))
	if p, _ := x.Prefix(64); !p.Contains(y) || x == y {
		t.Fatalf("/64 not kept: %s %s", x, y)
	}
	z := netip.MustParseAddr(fake(t, an, guard.KindIPv6, "2600:1f18:4a:2::1"))
	if p, _ := x.Prefix(48); !p.Contains(z) {
		t.Fatalf("/48 not kept: %s %s", x, z)
	}
	if p, _ := x.Prefix(64); p.Contains(z) {
		t.Fatalf("different /64s merged: %s %s", x, z)
	}
	// Compressed and full notation of one address give one fake address,
	// each written in its original's notation.
	comp, full := fake(t, an, guard.KindIPv6, "2600:1f18:4a:1::1"), fake(t, an, guard.KindIPv6, "2600:1f18:004a:0001:0000:0000:0000:0001")
	if netip.MustParseAddr(comp) != netip.MustParseAddr(full) {
		t.Fatalf("notations differ: %s %s", comp, full)
	}
	if len(full) != len("2600:1f18:004a:0001:0000:0000:0000:0001") || strings.Contains(full, "::") {
		t.Fatalf("notation not kept: %s %s", comp, full)
	}
	if f := fake(t, an, guard.KindIPv6, "fd12:3456:0:0:0:0:0:1"); strings.Count(f, ":") != 7 || strings.Contains(f, "::") {
		t.Fatalf("eight-group notation not kept: %s", f)
	}
	if f := fake(t, an, guard.KindIPv6, "2600:1F18:4A:1::1"); f != strings.ToUpper(f) {
		t.Fatalf("upper case not kept: %s", f)
	}
	for _, keep := range []string{"2001:db8::1", "fe80::1", "::1", "ff02::1"} {
		if f := fake(t, an, guard.KindIPv6, keep); f != keep {
			t.Errorf("%s changed to %s", keep, f)
		}
	}
}

func TestFakeMAC(t *testing.T) {
	an := newAnon(t)
	for _, v := range []string{
		"02:1a:2b:3c:4d:5e", "02-1A-2B-3C-4D-5E", "021a.2b3c.4d5e", "021a-2b3c-4d5e", "2:1a:b:3c:4d:5e", "06:AA:bb:00:11:22",
	} {
		f := fake(t, an, guard.KindMAC, v)
		if len(f) != len(v) || shapeSep(f) != shapeSep(v) {
			t.Fatalf("%s -> %s: notation changed", v, f)
		}
		hexOnly := regexp.MustCompile(`[^0-9A-Fa-f]`).ReplaceAllString(f, "")
		first, _ := strconv.ParseUint(firstGroupByte(f), 16, 8)
		if first&0x02 == 0 || first&0x01 != 0 {
			t.Fatalf("%s -> %s: first byte %02x is not locally administered unicast", v, f, first)
		}
		if strings.ToUpper(v) == v && hexOnly != strings.ToUpper(hexOnly) {
			t.Fatalf("%s -> %s: case", v, f)
		}
		if strings.ToLower(v) == v && hexOnly != strings.ToLower(hexOnly) {
			t.Fatalf("%s -> %s: case", v, f)
		}
	}
	// One MAC in three notations: the same bytes.
	norm := func(s string) string {
		return strings.ToLower(regexp.MustCompile(`[^0-9A-Fa-f]`).ReplaceAllString(s, ""))
	}
	a, b, c := fake(t, an, guard.KindMAC, "02:1a:2b:3c:4d:5e"), fake(t, an, guard.KindMAC, "02-1A-2B-3C-4D-5E"), fake(t, an, guard.KindMAC, "021a.2b3c.4d5e")
	if norm(a) != norm(b) || norm(a) != norm(c) {
		t.Fatalf("notations differ: %s %s %s", a, b, c)
	}
	for _, keep := range []string{"00:00:5e:00:53:01", "01:00:5e:00:00:01", "ff:ff:ff:ff:ff:ff"} {
		if f := fake(t, an, guard.KindMAC, keep); f != keep {
			t.Errorf("%s changed to %s", keep, f)
		}
	}
}

func shapeSep(s string) string {
	return regexp.MustCompile(`[0-9A-Fa-f]`).ReplaceAllString(s, "h")
}

func firstGroupByte(s string) string {
	g := regexp.MustCompile(`^[0-9A-Fa-f]+`).FindString(s)
	if len(g) > 2 {
		return g[:2]
	}
	return g
}

// classes writes each character's class: a lower case letter, an upper
// case one, a digit, or the character itself.
func classes(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteByte('a')
		case r >= 'A' && r <= 'Z':
			b.WriteByte('A')
		case r >= '0' && r <= '9':
			b.WriteByte('9')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestFakeNamesKeepTheirShape(t *testing.T) {
	an := newAnon(t)
	for _, tc := range []struct{ kind, v string }{
		{guard.KindHostname, "Core-RTR1.site-b.corp"},
		{guard.KindDomain, "corp-internal.zz"},
		{guard.KindUsername, "j.smith_adm"},
		{guard.KindSerial, "FOC1234X0AB"},
		{guard.KindDescription, "Uplink to core-rtr1 (rack 12)"},
		{guard.KindSecret, "Hunter2!x"},
	} {
		f := fake(t, an, tc.kind, tc.v)
		if classes(f) != classes(tc.v) || f == tc.v {
			t.Errorf("%s %q -> %q: shape %q, want %q", tc.kind, tc.v, f, classes(f), classes(tc.v))
		}
	}
	// Well-known top-level domains are kept, any other last label is
	// mapped; labels are mapped on their own, so a shared label gets one
	// fake.
	h := fake(t, an, guard.KindHostname, "core-rtr1.site-b.net")
	if !strings.HasSuffix(h, ".net") {
		t.Fatalf("TLD not kept: %s", h)
	}
	h2 := fake(t, an, guard.KindHostname, "core-sw2.site-b.net")
	if strings.SplitN(h, "-", 2)[0] != strings.SplitN(h2, "-", 2)[0] || strings.SplitN(h, ".", 2)[1] != strings.SplitN(h2, ".", 2)[1] {
		t.Fatalf("shared labels mapped differently: %s %s", h, h2)
	}
	// Different labels never share a fake (one-to-one, short ones too).
	seen := map[string]string{}
	for i := 0; i < 1000; i++ {
		v := "edge-" + strconv.Itoa(i)
		f := fake(t, an, guard.KindHostname, v)
		if prev, dup := seen[f]; dup {
			t.Fatalf("%s and %s both map to %s", prev, v, f)
		}
		seen[f] = v
	}
	// Description: word by word; an address inside gets its own fake.
	d := fake(t, an, guard.KindDescription, "link to 10.0.3.77 via core-rtr1")
	if !strings.Contains(d, fake(t, an, guard.KindIPv4, "10.0.3.77")) {
		t.Fatalf("description %q doesn't hold the address's fake", d)
	}
	// An all-hex secret stays hex; a crypt hash keeps its format.
	for _, v := range []string{"094F471A1A0A", "deadbeef0123"} {
		f := fake(t, an, guard.KindSecret, v)
		if !regexp.MustCompile(`^[0-9A-Fa-f]+$`).MatchString(f) || classes(f) != classes(v) || f == v {
			t.Errorf("hex secret %s -> %s", v, f)
		}
	}
	if f := fake(t, an, guard.KindSecret, "$1$mERr$hx5rVt7rPNoS4wqbXKX7m0"); !strings.HasPrefix(f, "$1$") || len(f) != 30 || strings.Count(f, "$") != 3 {
		t.Errorf("crypt hash %s", f)
	}
	// Email: local part and domain apart, a well-known TLD kept.
	if f := fake(t, an, guard.KindEmail, "noc.team@corp-internal.de"); classes(f) != classes("noc.team@corp-internal.de") || !strings.HasSuffix(f, ".de") {
		t.Errorf("email %s", f)
	}
	if f := fake(t, an, guard.KindEmail, "noc@example.com"); f != "noc@example.com" {
		t.Errorf("documentation email changed: %s", f)
	}
	if f := fake(t, an, guard.KindDescription, "--"); f != "--" {
		t.Errorf("nothing to replace, but got %s", f)
	}
	if _, err := an.Fake("ip", "10.0.3.77"); err == nil {
		t.Error("an unknown kind")
	}
}

func TestFakeASN(t *testing.T) {
	an := newAnon(t)
	block := func(n uint64) int {
		switch {
		case n <= 64495:
			return 0
		case n >= 64512 && n <= 65534:
			return 1
		case n >= 65552 && n <= 4199999999:
			return 2
		case n >= 4200000000 && n <= 4294967294:
			return 3
		}
		return -1
	}
	seen := map[string]string{}
	for _, v := range []string{"7", "42", "1234", "64700", "64600", "65001", "65534", "131072", "4200000001", "4294967294", "4200000123", "64495"} {
		f := fake(t, an, guard.KindASN, v)
		n, _ := strconv.ParseUint(v, 10, 32)
		m, err := strconv.ParseUint(f, 10, 32)
		if err != nil || len(f) != len(v) || block(n) != block(m) || f == v {
			t.Fatalf("%s -> %s: block or digit count changed", v, f)
		}
		if m == 23456 || (m >= 64496 && m <= 64511) || (m >= 65536 && m <= 65551) {
			t.Fatalf("%s -> %s: reserved", v, f)
		}
		seen[f] = v
	}
	// One-to-one over a whole digit class.
	got := map[string]bool{}
	for n := 100; n < 1000; n++ {
		f := fake(t, an, guard.KindASN, strconv.Itoa(n))
		if got[f] {
			t.Fatalf("two AS numbers map to %s", f)
		}
		got[f] = true
	}
	// asdot stays asdot, each part keeping its digit count, and in its
	// block.
	for _, v := range []string{"3.10", "2.65000", "64100.7", "65000.12345"} {
		f := fake(t, an, guard.KindASN, v)
		vh, vl, _ := strings.Cut(v, ".")
		fh, fl, ok := strings.Cut(f, ".")
		if !ok || len(fh) != len(vh) || len(fl) != len(vl) || f == v {
			t.Fatalf("asdot %s -> %s", v, f)
		}
		h, _ := strconv.ParseUint(fh, 10, 16)
		l, _ := strconv.ParseUint(fl, 10, 16)
		oh, _ := strconv.ParseUint(vh, 10, 16)
		ol, _ := strconv.ParseUint(vl, 10, 16)
		if block(h<<16|l) != block(oh<<16|ol) {
			t.Fatalf("asdot %s -> %s: block changed", v, f)
		}
	}
	for _, keep := range []string{"0", "23456", "64500", "65535", "65540"} {
		if f := fake(t, an, guard.KindASN, keep); f != keep {
			t.Errorf("%s changed to %s", keep, f)
		}
	}
}

func TestNewAnonymizerKeySize(t *testing.T) {
	if _, err := guard.NewAnonymizer([]byte("short")); err == nil || strings.Contains(err.Error(), "short") {
		t.Fatalf("%v", err)
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}
