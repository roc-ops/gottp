package guard_test

// #616: a value after a label naming a sensitive variable ("System Name:
// edge-1", "hostname edge-1", "SNMPv2-MIB::sysName.0 = STRING: edge-1") in
// a sample's text or version evidence is a finding though no template
// captures it, so every guard run flags it, guard.yaml accepts it, and the
// anonymizer replaces it. The names are invented.

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

func TestScanFlagsLabelValues(t *testing.T) {
	for _, c := range []struct {
		line, kind, value string
		col               int
	}{
		{"hostname rtr-north-2", guard.KindHostname, "rtr-north-2", 10},
		{"set system host-name rtr-north-2", guard.KindHostname, "rtr-north-2", 22},
		{"System Name: rtr-north-2", guard.KindHostname, "rtr-north-2", 14},
		{"  System Name.............. rtr-north-2", guard.KindHostname, "rtr-north-2", 29},
		{"SNMPv2-MIB::sysName.0 = STRING: rtr-north-2", guard.KindHostname, "rtr-north-2", 33},
		{"Device Name: lab-sw-7", guard.KindHostname, "lab-sw-7", 14},
		{"System Name:lab-sw-7", guard.KindHostname, "lab-sw-7", 13},
		{"Serial Number: FOC1234X5Y", guard.KindSerial, "FOC1234X5Y", 16},
		{"Serial #:FOC1234X5Y", guard.KindSerial, "FOC1234X5Y", 10},
		{"Description: uplink to the north hall", guard.KindDescription, "uplink to the north hall", 14},
		{"remote AS 65011, local AS 65011, internal link", guard.KindASN, "65011", 11},
		{"User Name: ops-jdoe", guard.KindUsername, "ops-jdoe", 12},
	} {
		t.Run(c.line, func(t *testing.T) {
			fs := textLib(c.line + "\n")
			res := scan(t, fs)
			if len(res.Findings) != 1 {
				t.Fatalf("findings %v", summary(res))
			}
			f := res.Findings[0]
			if f.File != pdir+"/samples/edge-1.txt" || f.Line != 1 || f.Column != c.col || f.Kind != c.kind || f.Layer != guard.LayerPattern {
				t.Fatalf("finding %v", summary(res))
			}
			if want := guard.PreviewKind(c.kind, c.value); f.Preview != want {
				t.Fatalf("preview %q, want %q (the value isn't %q)", f.Preview, want, c.value)
			}
			if strings.Contains(f.String(), c.value) {
				t.Fatalf("value shown: %s", f.String())
			}
			// guard.yaml accepts it, for the file or the parser.
			for _, scope := range []string{"samples/edge-1.txt", "parser"} {
				fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(c.value, c.kind, scope)))}
				if res := scan(t, fs); !res.Passed || res.Accepted != 1 {
					t.Fatalf("accepted for %s: %v %v (accepted %d)", scope, summary(res), res.Problems, res.Accepted)
				}
			}
		})
	}
}

// Lines whose label names no sensitive variable, or whose value is none,
// another label, a table's, an address (the pattern layer's own), or a
// secret or email (the pattern layer's rules), give no label finding.
func TestScanLabelValuesLeftOut(t *testing.T) {
	for _, line := range []string{
		"System Name: not set",
		"hostname <none>",
		"Hostname privacy: DISABLED",
		"Host Name and Name Server Settings",
		"Device ID: rtr-north-2",                      // "Device" isn't a name here
		"Local host: 192.0.2.1, Local port: 179",      // more than one word
		"Serial Number: Not Specified",                // a placeholder
		"Serial Number: Number",                       // no digit
		"System Description: Example OS Software 1.2", // a vendor's banner
		"Description: GigabitEthernet0/0/1 Interface",
		"Name                 Host      Serial", // a table's header
		"hostname   rtr-north-2   up",           // a table's row
		"sysName.0 = STRING: sysName",           // the label itself
		"description {{ description }}",         // a template line
		"remote AS 64500, local AS 64500",       // a documentation AS number
		"hostname 2001:db8::1",                  // an address
	} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
	// Only in samples and version evidence: notes are free text.
	fs := textLib("nothing\n")
	fs[pdir+"/notes.md"] = &fstest.MapFile{Data: []byte("hostname rtr-north-2\n")}
	if res := scan(t, fs); len(res.Findings) > 0 {
		t.Errorf("notes flagged: %v", summary(res))
	}
	fs[pdir+"/evidence/edge-1.txt"] = &fstest.MapFile{Data: []byte("hostname rtr-north-2\n")}
	if res := scan(t, fs); len(res.Findings) != 1 || res.Findings[0].File != pdir+"/evidence/edge-1.txt" {
		t.Errorf("version evidence: %v", summary(res))
	}
}

// A value the template captures where it stands under a variable the
// manifest tags none is no label finding: the person said it isn't
// sensitive. Under any other tag, the field layer's finding is the one
// shown (it names the variable).
func TestLabelValuesAndSensitiveTags(t *testing.T) {
	tmpl := "<group name=\"sys\">\nSystem Name: {{ system_name }}\n</group>\n"
	sample := "System Name: rtr-north-2\n"
	if got := summary(scan(t, lib("", tmpl, sample, "", nil))); strings.Join(got, "\n") != pdir+"/samples/edge-1.txt:1:14 hostname field sys.system_name" {
		t.Fatalf("captured: %v", got)
	}
	if res := scan(t, lib("sensitive:\n  sys.system_name: none\n", tmpl, sample, "", nil)); !res.Passed {
		t.Fatalf("tagged none: %v", summary(res))
	}
	// Not captured: the manifest's tags don't apply to it.
	if res := scan(t, lib("sensitive:\n  sys.system_name: none\n", "<group name=\"sys\">\nnever {{ system_name }}\n</group>\n", sample, "", nil)); len(res.Findings) != 1 {
		t.Fatalf("not captured: %v", summary(res))
	}
}

// ScanValues and PromptValues (the values of samples whose template must
// not run) return the label values with their kinds.
func TestLabelValuesAreValues(t *testing.T) {
	fs := textLib("System Name: rtr-north-2\nSerial Number: FOC1234X5Y\nlab-core-7#show version\n")
	_, vals, err := guard.ScanValues(fs, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"rtr-north-2": guard.KindHostname, "FOC1234X5Y": guard.KindSerial, "lab-core-7": guard.KindHostname}
	got := map[string]string{}
	for _, v := range vals {
		got[v.Value] = v.Kind
	}
	for v, k := range want {
		if got[v] != k {
			t.Errorf("ScanValues: %s is %q, want %q (%v)", v, got[v], k, got)
		}
	}
	placed, err := guard.PromptValues(fs, []string{pdir + "/samples/edge-1.txt"})
	if err != nil {
		t.Fatal(err)
	}
	got = map[string]string{}
	for _, v := range placed {
		got[v.Value] = v.Kind
	}
	for v, k := range want {
		if got[v] != k {
			t.Errorf("PromptValues: %s is %q, want %q (%v)", v, got[v], k, got)
		}
	}
}

// The anonymizer replaces a label value no template captures (#616: it
// reported success and left it), with a fake of its kind's shape, and the
// anonymized library passes the guard.
func TestAnonymizeLabelValues(t *testing.T) {
	// The labelled lines are matched, under names the guard doesn't know.
	tmpl := "<group name=\"sys\">\nSystem Name: {{ sys }}\n{{ mib }} = STRING: {{ snmp }}\nSerial Number: {{ chassis }}\n</group>\n" +
		"<group name=\"interfaces*\">\ninterface {{ name }}\n mtu {{ mtu | DIGIT }}\n</group>\n"
	text := "System Name: rtr-north-2\nSNMPv2-MIB::sysName.0 = STRING: lab-core-7\nSerial Number: FOC1234X5Y\ninterface Gi0/0\n mtu 1500\n"
	f := fstest.MapFS{
		"library.yaml":                  {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml":      {Data: []byte("platform: Example OS\n")},
		anonDir + "/manifest.yaml":      {Data: []byte(anonManifest("show-interfaces", "show interfaces", "edge-1"))},
		anonDir + "/template.ttp":       {Data: []byte(tmpl)},
		anonDir + "/samples/edge-1.txt": {Data: []byte(text)},
	}
	approveAll(t, f)
	if res := scan(t, f); len(res.Findings) != 3 {
		t.Fatalf("before: %v", summary(res))
	}
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v\n%+v", res.Failures, res.Report)
	}
	for orig, shape := range map[string]string{
		"rtr-north-2": `^[a-z]{3}-[a-z]{5}-[0-9]$`,
		"lab-core-7":  `^[a-z]{3}-[a-z]{4}-[0-9]$`,
		"FOC1234X5Y":  `^[A-Z]{3}[0-9]{4}[A-Z][0-9][A-Z]$`,
	} {
		if fk := fakeOf(t, res, orig); !regexp.MustCompile(shape).MatchString(fk) || fk == orig {
			t.Errorf("fake of %s is %q: not %s", orig, fk, shape)
		}
	}
	after := overlay(f, res.Files)
	sample := string(after[anonDir+"/samples/edge-1.txt"].Data)
	expected := string(after[anonDir+"/expected/edge-1.json"].Data)
	for _, orig := range []string{"rtr-north-2", "lab-core-7", "FOC1234X5Y"} {
		if strings.Contains(sample, orig) || strings.Contains(expected, orig) {
			t.Fatalf("sample or approved output still holds %q:\n%s\n%s", orig, sample, expected)
		}
	}
	if !strings.HasPrefix(sample, "System Name: ") || !strings.Contains(sample, "\nSNMPv2-MIB::sysName.0 = STRING: ") {
		t.Fatalf("the labels changed:\n%s", sample)
	}
	p, err := parser.Load(after, anonDir)
	if err != nil {
		t.Fatal(err)
	}
	if check, err := p.Check(); err != nil || !check.Passed {
		t.Fatalf("anonymized parser fails its check: %v %+v", err, check)
	}
	if g := scan(t, after); !g.Passed {
		t.Fatalf("the guard blocks the anonymized library: %v %+v", summary(g), g.Problems)
	}
}

// A failure report's input is read as its sample is: a value after a
// label in it is a finding of the export, accepted for the sample (#616).
func TestExportFlagsLabelValues(t *testing.T) {
	fs := failingLib("Gi0/0 192.0.2.1 edge.example.net\nSystem Name: rtr-north-2\n", "other.example.org")
	rs := reports(t, fs)
	_, res, err := guard.ExportFailureReports(fs, "reports.json", rs)
	if _, blocked := guard.IsBlocked(err); !blocked {
		t.Fatalf("not blocked: %v", err)
	}
	var hosts int
	for _, f := range res.Findings {
		if f.Kind == guard.KindHostname && f.Layer == guard.LayerPattern && f.Preview == guard.PreviewKind(guard.KindHostname, "rtr-north-2") {
			hosts++
		}
	}
	if hosts == 0 {
		t.Fatalf("no label finding: %v", summary(res))
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("rtr-north-2", guard.KindHostname, "samples/edge-1.txt")))}
	if _, res, err := guard.ExportFailureReports(fs, "reports.json", reports(t, fs)); err != nil {
		t.Fatalf("accepted, still blocked: %v %v", err, summary(res))
	}
}
