package guard_test

// Tests for #512: IPv6 addresses written with dashes in file and folder
// names. Some fixtures hold unique-local and public addresses on purpose:
// they prove the guard detects them.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// A dashed IPv6 address in a name is flagged like the dashed IPv4 form:
// the full form (eight groups), the "::"-compressed form written "--",
// and a compressed form whose "::" the names cleanup rule collapsed into
// one dash, when it is plausibly an address (four groups or more, a
// global or unique-local first group, a hex letter).
func TestDashedIPv6NamesFlagged(t *testing.T) {
	for _, c := range []struct{ file, value string }{
		{"notes/fd12-3456-789a-1-0-0-0-5.txt", "fd12-3456-789a-1-0-0-0-5"},
		{"notes/2600-1700-ab00-12-34-56-78-9a.txt", "2600-1700-ab00-12-34-56-78-9a"},
		{"notes/2600-1700--5.txt", "2600-1700--5"},
		{"notes/FD12-3456--1.txt", "FD12-3456--1"},
		{"fd12-3456--1/notes.txt", "fd12-3456--1"},
		{"notes/show-ipv6-route-2600-1700--5-detail.txt", "2600-1700--5"},
		{"notes/arp-2600--1-0.txt", "2600--1-0"},
		{"notes/show-ipv6-neighbor-2600-1700-ab-5.txt", "2600-1700-ab-5"},
		{"notes/ping-fd12-3456-789a-5.txt", "fd12-3456-789a-5"},
		{"notes/ping-2a02-1234-ab-5.txt", "2a02-1234-ab-5"},
		{"notes/ping-2001-1234-ab-5.txt", "2001-1234-ab-5"},
		// A full address in a stretch of nine groups or more: the window
		// of eight from an allocated first group.
		{"notes/2600-1700-ab12-cd34-ef56-1234-5678-9abc-64.txt", "2600-1700-ab12-cd34-ef56-1234-5678-9abc"},
		{"notes/be-2600-1700-ab12-cd34-ef56-1234-5678-9abc.txt", "2600-1700-ab12-cd34-ef56-1234-5678-9abc"},
		{pdir + "/samples/fd12-3456--1.txt", "fd12-3456--1"},
		// "show ipv6 neighbor fd12:3456:789a:1:0:0:0:5" with its spaces and
		// colons cleaned to dashes.
		{pdir + "/samples/" + parser.CleanName("show ipv6 neighbor fd12 3456 789a 1 0 0 0 5") + ".txt", "fd12-3456-789a-1-0-0-0-5"},
	} {
		t.Run(c.file, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[c.file] = &fstest.MapFile{Data: []byte("clean\n")}
			res := scan(t, fs)
			if len(res.Findings) != 1 || res.Findings[0].Kind != guard.KindIPv6 || res.Findings[0].Line != 0 {
				t.Fatalf("findings %v", summary(res))
			}
			if s := res.Findings[0].String() + res.Findings[0].File; strings.Contains(s, c.value) {
				t.Fatalf("the path's value is shown: %s", s)
			}
			exactly(t, fs, guard.KindIPv6, c.value)
		})
	}
}

// Ordinary hex-looking words, numbers and the addresses the guard never
// flags are left alone: too few groups to be an address, no digit, no
// hex letter in a collapsed form, a first group no unicast address has,
// and the documentation, link-local, multicast and loopback ranges.
func TestDashedIPv6NamesNotFlagged(t *testing.T) {
	for _, name := range []string{
		"dead-be-cafe-ab-face-fe-bead-ad", "add-bad-bed-face", "cafe--babe", "be-ad--cafe",
		"a1--b2", "decade-facade", "fade-in-fade-out", "cab-deaf-be-c0de",
		"2001-db8--1", "2001-db8-0-0-0-0-0-1", "3fff-1--5", "fe80--1", "ff02--1", "--1", "show-run--1",
		"2026-12-03-1405", "capture-2026-12-03-10-15", "show-ipv6-route-2600-1-5",
		"123e4567-e89b-12d3-a456-426614174000", "show-cable-modem-0000-5e00-5301-verbose",
		"1-2-3-a", "17-3-4a", "15-2-4-m11", "21-4r3-s2", "c9300-48p-uplinks", "2960x-48fpd-l",
		"show-interfaces-hundredgige0-0-0-10", "show-interfaces-xe-0-0-1-0", "abc-def-a-b-c-d-e1",
		"2600-1700-12-34", "3000-1234-5678-9",
		// Dates and model numbers: a collapsed "::" is read only from a
		// first group in allocated or unique-local space.
		"show-ver-2024-12-03-a", "capture-2025-01-02-dc1", "2024-dec-15-1", "3850-01-02-ab",
		"2020-01-02-ab", "3fff-1234-ab-5", "2400-cafe", "2026-12-03-1a2b",
	} {
		t.Run(name, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[pdir+"/samples/"+name+".txt"] = &fstest.MapFile{Data: []byte("clean\n")}
			fs["notes/"+name+"/a.txt"] = &fstest.MapFile{Data: []byte("clean\n")}
			if res := scan(t, fs); len(res.Findings) > 0 {
				t.Fatalf("flagged: %v", summary(res))
			}
		})
	}
}

// A parser's software version folder keeps its exemption from the
// address rule for IPv6 too (#487), when it is its manifest's
// software_version cleaned (#862 review); other folders don't have it.
func TestDashedIPv6VersionFolderExempt(t *testing.T) {
	manifest := func(v string) string {
		return "format_version: 1\nplatform: Example OS\nsoftware_version: \"" + v + "\"\ncommand: show ip route\ncommand_stem: show-ip-route\nprovenance:\n  generator: human\n"
	}
	template := "<group name=\"x\">\nnever {{ matches }}\n</group>\n"
	for _, c := range []struct {
		dir, version string
		want         int
	}{
		{"example-os/2600-1700-ab-5/show-ip-route", "2600:1700:ab::5", 0},
		{"example-os/fd12-3456-789a-1-0-0-0-5/show-ip-route", "fd12:3456:789a:1:0:0:0:5", 0},
		// The cleanup rule makes no "--": no version is named so.
		{"example-os/2600-1700--5/show-ip-route", "2600:1700::5", 1},
		{"os-2600-1700--5/9-12-4-37/show-ip-route", "9.12.4.37", 1},
		{"example-os/9-12-4-37/show-2600-1700--5", "9.12.4.37", 1},
	} {
		t.Run(c.dir, func(t *testing.T) {
			fs := fstest.MapFS{
				strings.SplitN(c.dir, "/", 2)[0] + "/platform.yaml": {Data: []byte("platform: Example OS\n")},
				c.dir + "/" + parser.ManifestFile:                   {Data: []byte(manifest(c.version))},
				c.dir + "/template.ttp":                             {Data: []byte(template)},
			}
			res := scan(t, fs)
			if len(res.Findings) != c.want {
				t.Fatalf("findings %v, want %d", summary(res), c.want)
			}
			for _, f := range res.Findings {
				if f.Kind != guard.KindIPv6 {
					t.Fatalf("kind %s", f.Kind)
				}
			}
		})
	}
}

// The dashed rule is for names only, for IPv6 as for IPv4.
func TestDashedIPv6InContentsNotFlagged(t *testing.T) {
	if res := scan(t, textLib("peer 2600-1700--5 via fd12-3456-789a-1-0-0-0-5\n")); len(res.Findings) > 0 {
		t.Fatalf("contents flagged: %v", summary(res))
	}
}
