package guard_test

// Tests for #553: the copy search (#526, and the anonymizer's other-files
// check, #544) compares the address- and MAC-shaped tokens of a file with
// a sample's address or MAC by identity, so any spelling of it is a copy
// (partly padded ones too); and a longer address or MAC that only holds
// the value's text (glued to it by ":" and hex, or "." and a digit) isn't
// one. Uses spellLib (copy_spellings_test.go): the samples hold 10.0.3.77,
// fd12:3456:789a::5 and 02:1a:2b:3c:4d:5e.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// partlyPadded are spellings of the samples' values with some groups
// padded or unpadded and others not, which no fixed list of spellings
// holds.
var partlyPadded = []struct{ name, copy, kind, real string }{
	{"ipv4 one octet padded", "10.0.3.077", guard.KindIPv4, "10.0.3.77"},
	{"ipv4 two octets padded", "010.0.03.77", guard.KindIPv4, "10.0.3.77"},
	{"ipv6 some groups padded", "fd12:3456:789a:0000::0005", guard.KindIPv6, "fd12:3456:789a::5"},
	{"ipv6 compressed elsewhere upper", "FD12:3456:789A:0:0::5", guard.KindIPv6, "fd12:3456:789a::5"},
	{"mac one group unpadded", "2:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e"},
	{"mac dashed unpadded", "2-1A-2B-3C-4D-5E", guard.KindMAC, "02:1a:2b:3c:4d:5e"},
}

// Guard finds a partly padded spelling in the notes as a copy (the field
// finding, which names the variable), and an acceptance of it as written
// there covers it.
func TestScanFindsPartlyPaddedSpellings(t *testing.T) {
	for _, c := range partlyPadded {
		t.Run(c.name, func(t *testing.T) {
			f := spellLib(t, map[string]string{anonDir + "/notes.md": "Mgmt at " + c.copy + ".\n"})
			res := scan(t, f)
			got := notesFindings(res)
			if len(got) != 1 || got[0].Kind != c.kind || got[0].Layer != guard.LayerField || got[0].Line != 1 || got[0].Column != 9 {
				t.Fatalf("findings %v", summary(res))
			}
			f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(c.copy, c.kind, "notes.md")))}
			if got := notesFindings(scan(t, f)); len(got) != 0 {
				t.Fatalf("accepted as written: still %v", got)
			}
		})
	}
}

// The other-files check refuses a partly padded spelling of a replaced
// address or MAC in the notes, and says how it is written there.
func TestAnonymizeRefusesPartlyPaddedSpellings(t *testing.T) {
	for _, c := range partlyPadded {
		t.Run(c.name, func(t *testing.T) {
			res := anonymizeOther(t, spellLib(t, map[string]string{anonDir + "/notes.md": "Mgmt at " + c.copy + ".\n"}))
			checkRefusedFor(t, res, anonDir+"/notes.md", "notes", c.real)
			for _, e := range res.Report.Failures {
				if e.Path == anonDir+"/notes.md" && !strings.Contains(e.Message, "written \""+c.copy+"\"") {
					t.Errorf("the report doesn't say how it is written there: %s", e.Message)
				}
			}
		})
	}
}

// longer are addresses and MACs that hold a sample value's text (in some
// spelling) inside a longer address or MAC of the same kind that parses as
// one and stands on its own (no letter or digit next to it): other
// addresses, not copies (#553 round 1).
var longer = []string{
	"fd12:3456:789a::5:1",
	"2001:db8:fd12:3456:789a::5",
	"FD12:3456:789A:0000::5:1",
	"02:1a:2b:3c:4d:5e:ff:00",
	"021a.2b3c.4d5e.ffff",
}

// gluedCopies hold a sample value (as written, or in another spelling)
// next to more groups, where the run around it isn't an address or MAC of
// the value's kind on its own: a label ending in a hex letter
// ("mac:", "node:"), a word glued to the run ("…5e.Done"), an SNMP OID or a
// dotted run, a run of the wrong length. Each is a copy, as before #553
// (#553 round 1).
var gluedCopies = []struct{ text, kind, real, copy string }{
	{"mac:02:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"src:02:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"bssid:02:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"mac:2:1A:2B:3C:4D:5E", guard.KindMAC, "02:1a:2b:3c:4d:5e", "2:1A:2B:3C:4D:5E"},
	{"02:1a:2b:3c:4d:5e.Done", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"02:1a:2b:3c:4d:5e-eth0", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"02:1a:2b:3c:4d:5e:ff", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"ff:02:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"fe80::02:1a:2b:3c:4d:5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02:1a:2b:3c:4d:5e"},
	{"mac=02.1a.2b.3c.4d.5e", guard.KindMAC, "02:1a:2b:3c:4d:5e", "02.1a.2b.3c.4d.5e"},
	{"node:fd12:3456:789a::5", guard.KindIPv6, "fd12:3456:789a::5", "fd12:3456:789a::5"},
	{"id:fd12:3456:789a::5", guard.KindIPv6, "fd12:3456:789a::5", "fd12:3456:789a::5"},
	{"vrf:fd12:3456:789a::5", guard.KindIPv6, "fd12:3456:789a::5", "fd12:3456:789a::5"},
	{"node:FD12:3456:789A:0::5", guard.KindIPv6, "fd12:3456:789a::5", "FD12:3456:789A:0::5"},
	{"fd12:3456:789a::5::", guard.KindIPv6, "fd12:3456:789a::5", "fd12:3456:789a::5"},
	{"fd12:3456:789a:0:0:0:0:5:1", guard.KindIPv6, "fd12:3456:789a::5", "fd12:3456:789a:0:0:0:0:5"},
	{"oid 1.3.6.1.2.1.4.20.1.1.10.0.3.77 ok", guard.KindIPv4, "10.0.3.77", "10.0.3.77"},
	{"ipNetToMediaPhysAddress.3.10.0.3.77", guard.KindIPv4, "10.0.3.77", "10.0.3.77"},
	{"ipNetToMediaPhysAddress.3.10.0.3.077", guard.KindIPv4, "10.0.3.77", "10.0.3.077"},
	{"10.0.3.77.5", guard.KindIPv4, "10.0.3.77", "10.0.3.77"},
	{"1.10.0.3.77", guard.KindIPv4, "10.0.3.77", "10.0.3.77"},
	{"10.0.3.77.255.1", guard.KindIPv4, "10.0.3.77", "10.0.3.77"},
}

// Guard reports a copy (a field finding of the value's kind) for each of
// gluedCopies in the notes.
func TestScanGluedCopies(t *testing.T) {
	for _, c := range gluedCopies {
		t.Run(c.text, func(t *testing.T) {
			res := scan(t, spellLib(t, map[string]string{anonDir + "/notes.md": "Peer " + c.text + " is up.\n"}))
			for _, fd := range notesFindings(res) {
				if fd.Layer == guard.LayerField && fd.Kind == c.kind {
					return
				}
			}
			t.Fatalf("no copy finding: %v", summary(res))
		})
	}
}

// The other-files check refuses each of gluedCopies in the notes, and says
// how the copy is written there.
func TestAnonymizeRefusesGluedCopies(t *testing.T) {
	for _, c := range gluedCopies {
		t.Run(c.text, func(t *testing.T) {
			res := anonymizeOther(t, spellLib(t, map[string]string{anonDir + "/notes.md": "Peer " + c.text + " is up.\n"}))
			checkRefusedFor(t, res, anonDir+"/notes.md", "notes", c.real)
			found := false
			for _, e := range res.Report.Failures {
				if e.Path == anonDir+"/notes.md" && strings.Contains(e.Message, "written \""+c.copy+"\"") {
					found = true
				}
			}
			if !found && c.copy != c.real {
				t.Errorf("the report doesn't say it is written %q there: %+v", c.copy, res.Report.Failures)
			}
		})
	}
}

// Guard reports no copy (no field finding) for a longer address or MAC in
// the notes; the pattern layer may flag the longer one itself.
func TestScanLongerAddressNotACopy(t *testing.T) {
	for _, l := range longer {
		t.Run(l, func(t *testing.T) {
			res := scan(t, spellLib(t, map[string]string{anonDir + "/notes.md": "Peer " + l + " is up.\n"}))
			for _, fd := range notesFindings(res) {
				if fd.Layer == guard.LayerField {
					t.Fatalf("copy finding %v", summary(res))
				}
			}
		})
	}
}

// The other-files check doesn't refuse a longer address or MAC in the
// notes.
func TestAnonymizeLongerAddressNotACopy(t *testing.T) {
	for _, l := range longer {
		t.Run(l, func(t *testing.T) {
			res := anonymizeOther(t, spellLib(t, map[string]string{anonDir + "/notes.md": "Peer " + l + " is up.\n"}))
			if res.Refused {
				t.Fatalf("refused: %+v", res.Failures)
			}
		})
	}
}

// A copy next to punctuation that doesn't extend it (a port, brackets, a
// sentence's end, a comma, a prefix length, a zone) is still a copy.
func TestScanCopyNextToPunctuation(t *testing.T) {
	for _, c := range []struct{ text, kind string }{
		{"Mgmt at 10.0.3.77:22 now.", guard.KindIPv4},
		{"Mgmt at 10.0.3.77/24 now.", guard.KindIPv4},
		{"Mgmt at 10.0.3.77.", guard.KindIPv4},
		{"Mgmt at [fd12:3456:789a::5]:22 now.", guard.KindIPv6},
		{"Mgmt at fd12:3456:789a::5/64 now.", guard.KindIPv6},
		{"Mgmt at fd12:3456:789a::5%eth0 now.", guard.KindIPv6},
		{"Mgmt at fd12:3456:789a::5: up.", guard.KindIPv6},
		{"Mgmt at fd12:3456:789a::5.", guard.KindIPv6},
		{"Seen as 02:1a:2b:3c:4d:5e, then.", guard.KindMAC},
		{"Seen as 021a.2b3c.4d5e.", guard.KindMAC},
		{"Seen as mac=02-1a-2b-3c-4d-5e; then.", guard.KindMAC},
	} {
		t.Run(c.text, func(t *testing.T) {
			res := scan(t, spellLib(t, map[string]string{anonDir + "/notes.md": c.text + "\n"}))
			got := notesFindings(res)
			if len(got) != 1 || got[0].Kind != c.kind || got[0].Layer != guard.LayerField {
				t.Fatalf("findings %v", summary(res))
			}
		})
	}
}

// A JSON key holding a partly padded spelling is masked in the finding's
// pointer, as other spellings are (#552 review).
func TestPartlyPaddedMaskedInPointer(t *testing.T) {
	f := spellLib(t, nil)
	for _, c := range partlyPadded {
		out := []guard.Outgoing{{Path: "out/doc.json", Data: []byte(`{"peers":{"` + c.copy + `":"up"}}`), Sources: []string{anonDir + "/template.ttp"}}}
		res, _ := guard.CheckFiles(f, out)
		if len(res.Findings) == 0 {
			t.Fatalf("%s: no finding", c.copy)
		}
		for _, x := range res.Findings {
			if strings.Contains(x.Pointer, c.copy) {
				t.Errorf("%s: pointer shows it: %q", c.copy, x.Pointer)
			}
		}
	}
}
