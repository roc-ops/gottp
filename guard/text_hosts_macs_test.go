package guard_test

// #612: a dotted host name and a bare MAC in loose text are findings of
// the pattern layer (kinds hostname and mac). guard.yaml accepts them, and
// the anonymizer replaces them with fakes of their shape. The names are
// invented.

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

func TestScanFlagsTextHostNamesAndBareMACs(t *testing.T) {
	for _, c := range []struct {
		name, file, text, kind, value string
		line, col                     int
	}{
		{"host in a sample", pdir + "/samples/edge-1.txt", "ntp server core1.acme-cable.net\n", guard.KindHostname, "core1.acme-cable.net", 1, 12},
		{"host in notes", pdir + "/notes.md", "Captured from\ncmts01.core.acme-cable.net\n", guard.KindHostname, "cmts01.core.acme-cable.net", 2, 1},
		{"domain in a sample", pdir + "/samples/edge-1.txt", "ip domain-name acme-cable.net\n", guard.KindHostname, "acme-cable.net", 1, 16},
		{"bare MAC in a sample", pdir + "/samples/edge-1.txt", "Chassis Id: 3c22fb102030\n", guard.KindMAC, "3c22fb102030", 1, 13},
		{"bare MAC in notes", pdir + "/notes.md", "bridge 3C22FB102030\n", guard.KindMAC, "3C22FB102030", 1, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[c.file] = &fstest.MapFile{Data: []byte(c.text)}
			res := scan(t, fs)
			if len(res.Findings) != 1 {
				t.Fatalf("findings %v", summary(res))
			}
			f := res.Findings[0]
			if f.File != c.file || f.Line != c.line || f.Column != c.col || f.Kind != c.kind || f.Layer != guard.LayerPattern {
				t.Fatalf("finding %v", summary(res))
			}
			if strings.Contains(f.String(), c.value) {
				t.Fatalf("value shown: %s", f.String())
			}
			// guard.yaml accepts it, for the file or the parser.
			for _, scope := range []string{strings.TrimPrefix(c.file, pdir+"/"), "parser"} {
				fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(c.value, c.kind, scope)))}
				if res := scan(t, fs); !res.Passed || res.Accepted != 1 {
					t.Fatalf("accepted for %s: %v %v (accepted %d)", scope, summary(res), res.Problems, res.Accepted)
				}
			}
		})
	}
}

// The anonymizer replaces a dotted host name and a bare MAC the pattern
// layer finds in a sample (and the approved output holding them): the host
// name by the text rule, keeping its dots, dashes and top-level domain; the
// MAC by the MAC rule, as 12 bare hex digits. The result passes its check
// and the guard.
func TestAnonymizeTextHostNamesAndBareMACs(t *testing.T) {
	tmpl := "<group name=\"peers*\">\npeer {{ peer | re(\"\\\\S+\") }} chassis {{ chassis | re(\"[0-9a-f]{12}\") }}\n</group>\n"
	text := "peer core1.acme-cable.net chassis 3c22fb102030\npeer acme-cable.net chassis 3c22fb102031\n"
	f := fstest.MapFS{
		"library.yaml":                  {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml":      {Data: []byte("platform: Example OS\n")},
		anonDir + "/manifest.yaml":      {Data: []byte(anonManifest("show-interfaces", "show interfaces", "edge-1"))},
		anonDir + "/template.ttp":       {Data: []byte(tmpl)},
		anonDir + "/samples/edge-1.txt": {Data: []byte(text)},
	}
	approveAll(t, f)
	if res := scan(t, f); len(res.Findings) != 8 {
		t.Fatalf("before: %v", summary(res))
	}
	res := anonymize(t, f)
	if res.Refused {
		t.Fatalf("refused: %+v\n%+v", res.Failures, res.Report)
	}
	if dom := fakeOf(t, res, "acme-cable.net"); !regexp.MustCompile(`^[a-z]+-[a-z]+\.net$`).MatchString(dom) {
		t.Fatalf("domain fake %q doesn't keep the shape", dom)
	}
	host := fakeOf(t, res, "core1.acme-cable.net")
	if !regexp.MustCompile(`^[a-z]+[0-9]\.[a-z]+-[a-z]+\.net$`).MatchString(host) || host == "core1.acme-cable.net" {
		t.Fatalf("host fake %q doesn't keep the shape", host)
	}
	mac := fakeOf(t, res, "3c22fb102030")
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(mac) || mac == "3c22fb102030" {
		t.Fatalf("MAC fake %q isn't 12 bare hex digits", mac)
	}
	after := overlay(f, res.Files)
	sample := string(after[anonDir+"/samples/edge-1.txt"].Data)
	for _, orig := range []string{"core1", "acme-cable", "3c22fb102030", "3c22fb102031"} {
		if strings.Contains(sample, orig) {
			t.Fatalf("sample still holds %q:\n%s", orig, sample)
		}
	}
	if !strings.Contains(sample, host) || !strings.Contains(sample, mac) {
		t.Fatalf("sample lacks the fakes:\n%s", sample)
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
