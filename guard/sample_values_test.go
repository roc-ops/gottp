package guard_test

// Sample values the guard knows are sensitive, looked for in the parser's
// other files (#526). The host names are invented.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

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
