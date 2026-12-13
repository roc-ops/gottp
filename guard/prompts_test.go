package guard_test

// A command-line prompt's device name in guard.Scan (#531) and PromptValues.
// The host names are invented.

import (
	"slices"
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

// PromptValues reads the prompts of the files named, leaving out a name
// a guard.yaml accepts for its file.
func TestPromptValues(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-model"
	fsys := fstest.MapFS{
		dir + "/samples/model-1.txt":  {Data: []byte("qz-rtr7#show model\n")},
		dir + "/evidence/model-1.txt": {Data: []byte("lab-sw4#show version\n")},
		dir + "/guard.yaml":           {Data: []byte("format_version: 1\naccepted:\n  - value: lab-sw4\n    kind: hostname\n    scope: evidence/model-1.txt\n    reason: lab name\n    accepted_by: Example Person\n    accepted_at: \"2026-12-03T00:00:00Z\"\n")},
		dir + "/manifest.yaml":        {Data: []byte("format_version: 1\n")},
	}
	got, err := guard.PromptValues(fsys, []string{dir + "/samples/model-1.txt", dir + "/evidence/model-1.txt"})
	if err != nil {
		t.Fatal(err)
	}
	want := []guard.PlacedValue{{Kind: guard.KindHostname, Value: "qz-rtr7", File: dir + "/samples/model-1.txt"}}
	if !slices.Equal(got, want) {
		t.Errorf("PromptValues = %+v, want %+v", got, want)
	}
}
