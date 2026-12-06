package guard_test

// Tests for #549: the copy search (#526, and the anonymizer's other-files
// check, #544) finds an address or MAC a sample holds in its other usual
// spellings too (IPv6 compressed and expanded, IPv4 with its octets
// zero-padded, a MAC with colons, dashes or Cisco dots), in any case; and a
// host name's first label, which the anonymizer replaces with the name,
// inherits the name's acceptance where it stands inside an accepted copy
// of the name. Addresses are private or documentation ones, names
// invented.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// spellTmpl captures an address of each family and a MAC, which the
// manifest tags sensitive (spellLib): the field layer flags them, and
// looks for them in the parser's other files.
const spellTmpl = "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9.-]+\") }} ip {{ ip }} addr {{ ip6 }} mac {{ mac | MAC }} as {{ peer_as | DIGIT | to_int }}\n</group>\n"

// spellLib is anonLib over spellTmpl, one sample holding a fully-qualified
// host name, plus extra files.
func spellLib(t *testing.T, extra map[string]string) fstest.MapFS {
	t.Helper()
	files := map[string]string{
		anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"), "samples:",
			"sensitive:\n  interfaces.ip: ipv4\n  interfaces.ip6: ipv6\n  interfaces.mac: mac\nsamples:", 1),
		anonDir + "/template.ttp":       spellTmpl,
		anonDir + "/samples/edge-1.txt": "interface Gi0/0 host core-rtr1 ip 10.0.3.77 addr fd12:3456:789a::5 mac 02:1a:2b:3c:4d:5e as 65001\n",
		anonDir + "/samples/edge-2.txt": "interface Gi0/5 host corp-lab.zulu-labs.net ip 10.0.4.8 addr fd12:3456:789a::6 mac 02:1a:2b:3c:4d:6f as 65001\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	return anonLib(t, files)
}

// notesFindings returns the findings of res in the notes.
func notesFindings(res *guard.Result) []guard.Finding {
	var out []guard.Finding
	for _, f := range res.Findings {
		if f.File == anonDir+"/notes.md" {
			out = append(out, f)
		}
	}
	return out
}

// The other spellings of a sample's address or MAC, in a parser's notes,
// are copies, as the value as written is: one finding (the field layer's,
// which names the variable) where the pattern layer flags the address
// too.
func TestScanFindsOtherSpellings(t *testing.T) {
	for _, c := range []struct{ name, text, kind string }{
		{"ipv6 uncompressed", "Mgmt at fd12:3456:789a:0:0:0:0:5.\n", guard.KindIPv6},
		{"ipv6 expanded upper", "Mgmt at FD12:3456:789A:0000:0000:0000:0000:0005.\n", guard.KindIPv6},
		{"ipv4 zero-padded", "Mgmt at 010.000.003.077.\n", guard.KindIPv4},
		{"mac cisco", "Seen as 021a.2b3c.4d5e here.\n", guard.KindMAC},
		{"mac dashed upper", "Seen as 02-1A-2B-3C-4D-5E here.\n", guard.KindMAC},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := spellLib(t, map[string]string{anonDir + "/notes.md": c.text})
			res := scan(t, f)
			got := notesFindings(res)
			if len(got) != 1 || got[0].Kind != c.kind || got[0].Layer != guard.LayerField || got[0].Line != 1 {
				t.Fatalf("findings %v", summary(res))
			}
			// The copy as written there, accepted for the file, covers it.
			copy := strings.TrimSuffix(strings.Fields(c.text)[2], ".")
			f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(copy, c.kind, "notes.md")))}
			if got := notesFindings(scan(t, f)); len(got) != 0 {
				t.Fatalf("accepted as written: still %v", got)
			}
		})
	}
}

// A longer address or MAC that only starts with a spelling isn't a copy
// (the pattern layer may flag the longer address itself).
func TestScanOtherSpellingsBounded(t *testing.T) {
	f := spellLib(t, map[string]string{anonDir + "/notes.md": "fd12:3456:789a:0:0:0:0:50 010.000.003.0771 021a.2b3c.4d5e7\n"})
	for _, fd := range notesFindings(scan(t, f)) {
		if fd.Layer == guard.LayerField {
			t.Fatalf("finding %v", fd)
		}
	}
}

// After anonymizing, the other-files check refuses another spelling of a
// replaced address or MAC in the notes.
func TestAnonymizeRefusesOtherSpellings(t *testing.T) {
	for _, c := range []struct{ name, text, real string }{
		{"ipv6", "Mgmt at fd12:3456:789a:0:0:0:0:5.\n", "fd12:3456:789a::5"},
		{"mac", "Seen as 021A.2B3C.4D5E here.\n", "02:1a:2b:3c:4d:5e"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := anonymizeOther(t, spellLib(t, map[string]string{anonDir + "/notes.md": c.text}))
			checkRefusedFor(t, res, anonDir+"/notes.md", "notes", c.real)
			for _, e := range res.Report.Failures {
				if e.Path == anonDir+"/notes.md" && !strings.Contains(e.Message, "written") {
					t.Errorf("the report doesn't say how it is written there: %s", e.Message)
				}
			}
		})
	}
}

// The full name accepted for the notes (as guard asks): the anonymizer
// replaces the name and its first label in the samples, and the label
// inside the accepted copy of the name doesn't refuse. A bare copy of the
// label elsewhere in the notes still does.
func TestAnonymizeLabelInheritsAcceptance(t *testing.T) {
	notes := "Lab gateway corp-lab.zulu-labs.net.\n"
	f := spellLib(t, map[string]string{anonDir + "/notes.md": notes})
	// Guard reports the name only, and the acceptance covers it.
	res := scan(t, f)
	if got := notesFindings(res); len(got) != 1 {
		t.Fatalf("guard findings in the notes: %v", summary(res))
	}
	f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("corp-lab.zulu-labs.net", guard.KindHostname, "notes.md")))}
	if got := notesFindings(scan(t, f)); len(got) != 0 {
		t.Fatalf("accepted: still %v", got)
	}
	ar := anonymizeOther(t, f)
	if ar.Refused {
		t.Fatalf("refused: %+v", ar.Failures)
	}
	fakeOf(t, ar, "corp-lab.zulu-labs.net")
	fakeOf(t, ar, "corp-lab")
	// A bare label elsewhere in the notes isn't inside the accepted name.
	f[anonDir+"/notes.md"] = &fstest.MapFile{Data: []byte(notes + "See corp-lab for details.\n")}
	checkRefusedFor(t, anonymizeOther(t, f), anonDir+"/notes.md", "notes", "corp-lab")
	// Accepted for another file only: the name refuses.
	f[anonDir+"/notes.md"] = &fstest.MapFile{Data: []byte(notes)}
	f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("corp-lab.zulu-labs.net", guard.KindHostname, "template.ttp")))}
	checkRefusedFor(t, anonymizeOther(t, f), anonDir+"/notes.md", "notes", "corp-lab.zulu-labs.net")
}

// A JSON key holding another spelling (or another case) of a sample's
// address or MAC is masked in the finding's pointer, as the value as
// written is (#552 review).
func TestOtherSpellingMaskedInPointer(t *testing.T) {
	f := spellLib(t, nil)
	for _, key := range []string{"010.000.003.077", "021a.2b3c.4d5e", "fd12:3456:789a:0:0:0:0:5", "FD12:3456:789A::5", "02:1A:2B:3C:4D:5E"} {
		out := []guard.Outgoing{{Path: "out/doc.json", Data: []byte(`{"peers":{"` + key + `":"up"}}`), Sources: []string{anonDir + "/template.ttp"}}}
		res, _ := guard.CheckFiles(f, out)
		if len(res.Findings) == 0 {
			t.Fatalf("%s: no finding", key)
		}
		for _, x := range res.Findings {
			if strings.Contains(x.Pointer, key) {
				t.Errorf("%s: pointer shows it: %q", key, x.Pointer)
			}
		}
	}
}
