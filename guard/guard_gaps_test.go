package guard_test

// Tests for #531 (a prompt's device name in guard.Scan) and #526 (sample
// values the guard knows are sensitive, looked for in the parser's other
// files). The host names are invented.

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// #531: a command-line prompt's device name in a sample or version
// evidence is a host name finding of guard.Scan, as ScanValues and the
// anonymizer take it, though no sensitive variable captures it. It blocks
// until accepted.
func TestScanFlagsPromptDeviceNames(t *testing.T) {
	for _, c := range []struct {
		name, file, text string
		line, col        int
		value            string
	}{
		{"ios sample", pdir + "/samples/edge-1.txt", "kilo-core-5#show version\nExample OS 1.2\n", 1, 1, "kilo-core-5"},
		{"junos sample", pdir + "/samples/edge-1.txt", "Example OS 1.2\nops@kilo-core-5> show version\n", 2, 5, "kilo-core-5"},
		{"xr sample", pdir + "/samples/edge-1.txt", "RP/0/RSP0/CPU0:kilo-core-5#show version\n", 1, 16, "kilo-core-5"},
		{"huawei sample", pdir + "/samples/edge-1.txt", "<kilo-core-5>display version\n", 1, 2, "kilo-core-5"},
		{"evidence", pdir + "/evidence/edge-1.txt", "kilo-core-5#show version\nExample OS 1.2\n", 1, 1, "kilo-core-5"},
		{"crlf", pdir + "/samples/edge-1.txt", "x\r\nkilo-core-5#show version\r\n", 2, 1, "kilo-core-5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[c.file] = &fstest.MapFile{Data: []byte(c.text)}
			useEvidence(fs, c.file)
			res := scan(t, fs)
			if len(res.Findings) != 1 {
				t.Fatalf("findings %v", summary(res))
			}
			f := res.Findings[0]
			if f.File != c.file || f.Line != c.line || f.Column != c.col || f.Kind != guard.KindHostname || f.Layer != guard.LayerPattern {
				t.Fatalf("finding %v", summary(res))
			}
			if strings.Contains(f.String(), c.value) {
				t.Fatalf("value shown: %s", f.String())
			}
			exactly(t, fs, guard.KindHostname, c.value)
			// The parser's guard.yaml accepts it for the file.
			fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(c.value, guard.KindHostname, strings.TrimPrefix(c.file, pdir+"/"))))}
			if res := scan(t, fs); !res.Passed || res.Accepted != 1 {
				t.Fatalf("accepted: %v %v (accepted %d)", summary(res), res.Problems, res.Accepted)
			}
		})
	}
}

// A prompt the anonymizer doesn't take isn't flagged either: a default
// device name, a configuration-mode word, a short name, a documentation
// name, an XML element; and a prompt outside a sample or evidence (a
// notes file) is plain text.
func TestScanPromptNamesNotFlagged(t *testing.T) {
	for _, text := range []string{
		"Router#show version\n", "Switch>show version\n", "R1#show version\n", "<HUAWEI>display version\n",
		"interface1#exit\n", "rtr1.example.net#show version\n", "<command>show version</command>\n",
		"  kilo-core-5#show version\n", "Total> 5\n",
	} {
		fs := textLib(text)
		if res := scan(t, fs); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", text, summary(res))
		}
	}
	fs := textLib("nothing\n")
	fs[pdir+"/notes.md"] = &fstest.MapFile{Data: []byte("kilo-core-5#show version\n")}
	if res := scan(t, fs); len(res.Findings) > 0 {
		t.Errorf("notes flagged: %v", summary(res))
	}
}

// A prompt name a sensitive variable also captures is one finding (the
// field layer's), and selecting another file leaves it out.
func TestScanPromptNameWithFieldLayer(t *testing.T) {
	tmpl := "<group name=\"ver\">\n{{ hostname }}#show version\n</group>\n"
	fs := lib("", tmpl, "kilo-core-5#show version\n", "", nil)
	res := scan(t, fs)
	if len(res.Findings) != 1 || res.Findings[0].Layer != guard.LayerField {
		t.Fatalf("findings %v", summary(res))
	}
	if res := scan(t, fs, pdir+"/template.ttp"); len(res.Findings) != 0 {
		t.Fatalf("selected the template: %v", summary(res))
	}
}

// useEvidence makes file, when it is the sample's version evidence, the
// evidence its manifest names.
func useEvidence(fs fstest.MapFS, file string) {
	if file != pdir+"/evidence/edge-1.txt" {
		return
	}
	m := pdir + "/manifest.yaml"
	fs[m] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[m].Data), "    version_source: asserted\n", "    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1))}
}

// sensitiveLib is a library whose sample's host name a sensitive tag
// marks, and whose template also holds it as literal text.
func sensitiveLib(templateExtra string, extra map[string]string) fstest.MapFS {
	tmpl := "<group name=\"ver\">\ndevice {{ dev }} up\n</group>\n" + templateExtra
	return lib("sensitive:\n  ver.dev: hostname\n", tmpl, "device kilo-core-5 up\n", "", extra)
}

// #526: a value the field layer flags in a parser's samples is looked for
// in the parser's other files (its template, schema, manifest, notes and
// evidence), as the anonymizer's leftover check looks for one: in any
// case, alone or glued for a host name. A copy is a finding (layer field)
// in that file, at its line and column, and blocks until accepted.
func TestScanFindsSampleValuesInOtherFiles(t *testing.T) {
	for _, c := range []struct {
		name, file, text string
		line, col        int
	}{
		{"template literal", pdir + "/template.ttp", "", 5, 13},
		{"schema", pdir + "/schema.yang", "module x {\n  description \"from KILO-CORE-5\";\n}\n", 2, 21},
		{"notes", pdir + "/notes.md", "Captured on kilo-core-5x.\n", 1, 13},
		{"evidence", pdir + "/evidence/edge-1.txt", "uptime kilo-core-5 3 days\n", 1, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			extra := map[string]string{}
			tx := ""
			if c.file == pdir+"/template.ttp" {
				tx = "<doc>\nCaptured on kilo-core-5.\n</doc>\n"
			} else {
				extra[c.file] = c.text
			}
			fs := sensitiveLib(tx, extra)
			useEvidence(fs, c.file)
			res := scan(t, fs)
			var got []guard.Finding
			for _, f := range res.Findings {
				if f.File == c.file {
					got = append(got, f)
				}
			}
			if len(got) != 1 || got[0].Line != c.line || got[0].Column != c.col || got[0].Kind != guard.KindHostname || got[0].Layer != guard.LayerField {
				t.Fatalf("findings %v", summary(res))
			}
			if strings.Contains(got[0].String(), "kilo") {
				t.Fatalf("value shown: %s", got[0].String())
			}
			// The template alone, selected (an export of it), still finds it.
			if sel := scan(t, fs, c.file); len(sel.Findings) != 1 {
				t.Fatalf("selected: %v", summary(sel))
			}
			// Accepted for the file only: the sample's finding remains.
			rel := strings.TrimPrefix(c.file, pdir+"/")
			fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, rel)))}
			res = scan(t, fs)
			if len(res.Findings) != 1 || res.Findings[0].File != pdir+"/samples/edge-1.txt" || res.Accepted != 1 {
				t.Fatalf("accepted for the file: %v (accepted %d)", summary(res), res.Accepted)
			}
			// Accepted for the parser: everything passes.
			fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "parser")))}
			if res := scan(t, fs); !res.Passed {
				t.Fatalf("accepted for the parser: %v", summary(res))
			}
		})
	}
}

// Only values that stand for something are looked for: a short or
// all-digit value, and a description or username that is an ordinary
// word, are not; nor is a copy in another parser's folder, or one inside
// a longer word for a value that isn't host-shaped.
func TestScanSampleValuesNotLookedFor(t *testing.T) {
	tmpl := "<group name=\"i\">\nport {{ name }} desc {{ description | ORPHRASE }} sn {{ serial }}\n</group>\n<doc>\nManagement uplink; 42; Ab1\n</doc>\n"
	fs := lib("", tmpl, "port x1 desc Management sn Ab1\nport x2 desc uplink sn 42\n", "", map[string]string{
		"example-os/1-2-3-a/show-arp/notes.md": "Management, Ab1, 42\n",
	})
	res := scan(t, fs)
	for _, f := range res.Findings {
		if !strings.Contains(f.File, "/samples/") {
			t.Errorf("finding outside the samples: %v", summary(res))
		}
	}
	// A serial value of four characters or more is looked for.
	fs = lib("", strings.Replace(tmpl, "Ab1", "FOC1234X", 1), "port x1 desc Management sn FOC1234X\n", "", nil)
	if got := kindsIn(scan(t, fs, pdir+"/template.ttp")); strings.Join(got, " ") != "serial" {
		t.Errorf("serial in the template: kinds %v", got)
	}
}

// #526 over a multi-input parser: a value of one capture tagged sensitive
// is looked for in the parser's template (the issue's example).
func TestScanFindsSetValuesInTemplate(t *testing.T) {
	f := fixtureFS(t)
	m := multiInputParser + "/manifest.yaml"
	f[m].Data = append(f[m].Data, []byte("sensitive:\n  ver.dev: hostname\n")...)
	tp := multiInputParser + "/template.ttp"
	f[tp].Data = append(f[tp].Data, []byte("<doc>\nCaptured on lab-rtr-alpha.\n</doc>\n")...)
	res, err := guard.Scan(f, &guard.Options{Paths: []string{tp}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 || res.Findings[0].File != tp || res.Findings[0].Kind != guard.KindHostname {
		t.Fatalf("findings %v", summary(res))
	}
}

// #526 in a schema bundle (CheckFiles): an outgoing file made from a
// parser's files is checked for the values its samples hold, and the
// parser's acceptances cover a copy.
func TestCheckFilesFindsSampleValues(t *testing.T) {
	fs := sensitiveLib("", nil)
	out := []guard.Outgoing{
		{Path: "bundle/x/template.ttp", Data: []byte("<doc>\nfrom kilo-core-5\n</doc>\n"), Sources: []string{pdir + "/template.ttp"}},
		{Path: "bundle/x/schema.json", Data: []byte(`{"description": "seen on Kilo-Core-5"}`), Sources: []string{pdir + "/schema.yang"}},
	}
	res, err := guard.CheckFiles(fs, out)
	var b *guard.Blocked
	if !errors.As(err, &b) || len(res.Findings) != 2 {
		t.Fatalf("not blocked: %v %v", err, summary(res))
	}
	for _, f := range res.Findings {
		if f.Kind != guard.KindHostname || f.Layer != guard.LayerField {
			t.Errorf("finding %v", summary(res))
		}
	}
	if res.Findings[0].File != "bundle/x/schema.json" || res.Findings[0].Pointer != "/description" {
		t.Errorf("json finding %v", summary(res))
	}
	if res.Findings[1].File != "bundle/x/template.ttp" || res.Findings[1].Line != 2 || res.Findings[1].Column != 6 {
		t.Errorf("template finding %v", summary(res))
	}
	// A file with no source, or one whose parser's samples hold no such
	// value, passes.
	if _, err := guard.CheckFiles(fs, []guard.Outgoing{{Path: "README.md", Data: []byte("kilo-core-5\n")}}); err != nil {
		t.Errorf("no source: %v", err)
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "parser")))}
	if _, err := guard.CheckFiles(fs, out); err != nil {
		t.Errorf("accepted: %v", err)
	}
}

// #526 in an exported failure report: a value the field layer flags in
// the report's input, quoted in the template it carries, is a finding at
// the report's template, scoped to the parser's template.ttp.
func TestExportFailureReportsFindsValueInTemplate(t *testing.T) {
	tmpl := reportTemplate + "<doc>\nCaptured on kilo-core-5.\n</doc>\n"
	fs := lib("", tmpl, "Gi0/0 192.0.2.1 kilo-core-5\n", `[{"interfaces": [{"name": "Gi0/0", "ip": "192.0.2.1", "hostname": "other.example.org"}]}]`, nil)
	rs := reports(t, fs)
	_, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v", err)
	}
	found := false
	for _, f := range res.Findings {
		if f.Pointer == "/0/template" {
			found = f.Kind == guard.KindHostname && f.Layer == guard.LayerField
		}
	}
	if !found {
		t.Fatalf("no finding at the template: %v", summary(res))
	}
	// Accepted for the samples only, the template's copy still blocks;
	// for template.ttp too, it passes.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt")))}
	_, res, _ = guard.ExportFailureReports(fs, "reports.json", rs)
	if len(res.Findings) != 1 || res.Findings[0].Pointer != "/0/template" {
		t.Fatalf("accepted for the sample: %v", summary(res))
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt"), acc("kilo-core-5", guard.KindHostname, "template.ttp")))}
	if _, res, err := guard.ExportFailureReports(fs, "reports.json", rs); err != nil {
		t.Fatalf("accepted for both: %v %v", err, summary(res))
	}
}

// #543 round 1: a device's default name as a sample value ("Router",
// "Switch") stands for ordinary template text, so it isn't looked for in
// the parser's other files, as the prompt rule doesn't take it either.
func TestScanGenericSampleValuesNotLookedFor(t *testing.T) {
	for _, v := range []string{"Router", "Switch", "localhost", "firewall", "HUAWEI"} {
		tmpl := "<group name=\"ver\">\ndevice {{ dev }} up\n</group>\n<doc>\nThe " + v + " prompt.\n</doc>\n"
		fs := lib("sensitive:\n  ver.dev: hostname\n", tmpl, "device "+v+" up\n", "", map[string]string{pdir + "/notes.md": v + " notes\n"})
		for _, f := range scan(t, fs).Findings {
			if !strings.Contains(f.File, "/samples/") && !strings.Contains(f.File, "/expected/") {
				t.Errorf("%s: finding in %s", v, f.File)
			}
		}
	}
}

// #543 round 1: a prompt's device name in a failure report's input,
// inputs or context samples is a host name finding of the export, scoped
// to the sample it came from, as in the library (#531).
func TestExportFailureReportsFlagsPromptNames(t *testing.T) {
	fs := failingLib("kilo-core-5#show arp\nGi0/0 198.51.100.7 other.example.org\n", "edge.example.org")
	rs := reports(t, fs)
	_, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v %v", err, summary(res))
	}
	var got []string
	for _, f := range res.Findings {
		if f.Kind == guard.KindHostname {
			got = append(got, f.Pointer)
		}
		if strings.Contains(f.String(), "kilo") {
			t.Fatalf("value shown: %s", f.String())
		}
	}
	if strings.Join(got, " ") != "/0/input" {
		t.Fatalf("hostname findings at %v: %v", got, summary(res))
	}
	// Accepted for the sample, it passes.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "samples/edge-1.txt")))}
	if _, res, err := guard.ExportFailureReports(fs, "reports.json", rs); err != nil {
		t.Fatalf("accepted: %v %v", err, summary(res))
	}
	// Accepted for another file only, it still blocks.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "template.ttp")))}
	if _, _, err := guard.ExportFailureReports(fs, "reports.json", rs); err == nil {
		t.Fatal("an acceptance of template.ttp unblocked the sample's prompt")
	}
}

// #562: a generated template's <doc> notes sit at its top, and the guard
// still scans them: a sample value written into a note is a finding there,
// at its line.
func TestScanFindsSampleValueInGeneratedDocNote(t *testing.T) {
	note := "<doc>\nGenerated by generate-core/13 (heuristic). Notes for people: gate 1 never reads them.\n- header: sample 1 line 1, from kilo-core-5\n</doc>\n"
	tmpl := note + "<group name=\"ver\">\ndevice {{ dev }} up\n</group>\n"
	fs := lib("sensitive:\n  ver.dev: hostname\n", tmpl, "device kilo-core-5 up\n", "", nil)
	res := scan(t, fs, pdir+"/template.ttp")
	if len(res.Findings) != 1 || res.Findings[0].Line != 3 || res.Findings[0].Kind != guard.KindHostname || res.Findings[0].Layer != guard.LayerField {
		t.Fatalf("findings %v", summary(res))
	}
	// Notes with no sample value (line numbers, field names) pass.
	fs = lib("sensitive:\n  ver.dev: hostname\n", strings.Replace(tmpl, ", from kilo-core-5", "", 1), "device kilo-core-5 up\n", "", nil)
	if res := scan(t, fs, pdir+"/template.ttp"); len(res.Findings) != 0 {
		t.Fatalf("findings %v", summary(res))
	}
}
