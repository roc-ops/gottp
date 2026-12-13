package guard_test

// Tests for #487: the dashed forms of addresses and host names in file and
// folder names. Some fixtures hold private and public addresses on purpose:
// they prove the guard detects them.

import (
	"fmt"
	"path"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// The names cleanup rule turns 10.1.2.3 into 10-1-2-3 and
// rtr1.corp-lab.zz into rtr1-corp-lab-zz: a file or folder name holding
// the dashed form is flagged as the dotted form is, and the finding's
// value is the dashed form as it stands in the name.
func TestDashedNamesFlagged(t *testing.T) {
	for _, c := range []struct{ file, kind, value string }{
		{"notes/10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/capture-172-16-0-10-after.txt", guard.KindIPv4, "172-16-0-10"},
		{"notes/ip-100-64-1-1.txt", guard.KindIPv4, "100-64-1-1"},
		{"10-0-3-8/notes.txt", guard.KindIPv4, "10-0-3-8"},
		{"notes/rtr1-corp-lab-zz.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		{"notes/sw01-lab-internal.txt", guard.KindHostname, "sw01-lab-internal"},
		{"notes/edge1-nyc-isp-net.txt", guard.KindHostname, "edge1-nyc-isp-net"},
		{"notes/fw-dmz-corp-com.txt", guard.KindHostname, "fw-dmz-corp-com"},
		{pdir + "/samples/10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{pdir + "/samples/rtr1-corp-lab-zz.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		// A host name inside a longer run: the window that is one is
		// reported, and a command's verb outside it doesn't hide it.
		{"notes/rtr1-corp-lab-zz-show-arp.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		{"notes/show-ver-rtr1-corp-lab-zz.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		{"notes/rtr1-corp-lab-zz-2026-12-03.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		{"notes/arp-rtr1-corp-lab-zz-1405.txt", guard.KindHostname, "rtr1-corp-lab-zz"},
		// An address followed by a prefix length, a mask, a port or a
		// date.
		{"notes/10-1-2-0-24.txt", guard.KindIPv4, "10-1-2-0"},
		{"notes/10-1-2-3-255-255-255-0.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/capture-10-1-2-3-22.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/10-1-2-3-20261203.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/20261203-10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		// A five-part number whose last part could be a prefix length
		// reads as an address with one.
		{"notes/1-10-1-2-3.txt", guard.KindIPv4, "1-10-1-2"},
		// A word that is also a Junos interface type doesn't hide an
		// address; nor does an interface type when the address can't be
		// an interface.
		{"notes/pe-10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/peer-pe-10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/at-10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/so-10-1-2-3.txt", guard.KindIPv4, "10-1-2-3"},
		{"notes/ge-100-1-2-3.txt", guard.KindIPv4, "100-1-2-3"},
		{"notes/xe-10-1-2-3-up.txt", guard.KindIPv4, "10-1-2-3"},
		// A domain-only last label, without a command's verb in the
		// window.
		{"notes/fw-dmz-corp-com-show-arp.txt", guard.KindHostname, "fw-dmz-corp-com"},
	} {
		t.Run(c.file, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[c.file] = &fstest.MapFile{Data: []byte("clean\n")}
			res := scan(t, fs)
			if len(res.Findings) != 1 || res.Findings[0].Kind != c.kind || res.Findings[0].Line != 0 {
				t.Fatalf("findings %v", summary(res))
			}
			if s := res.Findings[0].String() + res.Findings[0].File; strings.Contains(s, c.value) {
				t.Fatalf("the path's value is shown: %s", s)
			}
			exactly(t, fs, c.kind, c.value)
		})
	}
}

// Ordinary names don't match: command stems (also as sample names),
// versions, interface paths, dates, the addresses the guard never flags,
// documentation domains, and device models.
func TestDashedNamesNotFlagged(t *testing.T) {
	for _, name := range []string{
		"show-ip-route", "show-ip-interface-brief", "show-ip-int-br", "show-cdp-ne",
		"show-bgp-ipv4-unicast-summary", "show-ip-bgp-vrf-all-summary",
		"show-ip-route-local", "show-isis-net", "show-system-internal-flash",
		"show-interfaces-hundredgige0-0-0-10", "show-controllers-optics-0-0-0-10",
		"show-interfaces-ge-1-0-0-0", "show-interfaces-xe-2-0-5-100",
		"show-interfaces-xe-0-0-1-0", "show-cable-modem-0000-5e00-5301-verbose",
		"show-route-table-vrf1-inet-0", "display-ip-routing-table",
		"1-2-3-a", "17-3-4a", "15-2-4-m11", "21-4r3-s2",
		"2026-12-03", "capture-2026-12-03-1405",
		"192-0-2-1", "show-ip-bgp-neighbors-198-51-100-1-routes", "255-255-255-0", "0-0-0-255",
		"rtr1-corp-example-com", "rtr1-lab-test", "v2-show-ip-int-br", "n9k-vpc-up",
		"test1-empty-output", "case2-no-neighbors", "c9300-48p-uplinks", "asr1k-show-ver",
		// Two-letter last labels that are words, not country codes.
		"n9k-arp-entries-ok", "sw01-vlan-brief-ok", "mx960-bfd-sessions-up",
		"n7k-int-errors-rx", "asr9k-bgp-peers-ok", "sw01-port-channel-be",
		// Junos interfaces, and a command's verb in a domain-only window.
		"show-interfaces-ge-1-0-0-0", "show-interfaces-et-15-1-2-3", "show-run-com", "display-dns-org",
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

// A parser's software version folder is named from its manifest, whose
// field the guard scans as it is: the address rule leaves that folder's
// name alone (a four-part version such as 9.12.4.37 would flag it), and
// only that rule. The platform and command folders, and the host-name rule
// everywhere, are as for any folder.
func TestDashedNamesSkipVersionFolderAddresses(t *testing.T) {
	// The folder's name is its parser's software_version, cleaned (#862
	// review).
	manifest := "format_version: 1\nplatform: Example OS\nsoftware_version: 9.12.4.37\ncommand: show ip route\ncommand_stem: show-ip-route\nprovenance:\n  generator: human\n"
	template := "<group name=\"x\">\nnever {{ matches }}\n</group>\n"
	for _, c := range []struct {
		dir  string
		want []string // the flagged folders' depth (0 is the platform's), with their kinds
	}{
		{"example-os/9-12-4-37/show-ip-route", nil},
		{"example-os/9-12-4-37/show-ip-route-10-1-2-3", []string{"2 ipv4"}},
		{"os-10-1-2-3/9-12-4-37/show-ip-route", []string{"0 ipv4"}},
		{"example-os/rtr1-corp-lab-zz/show-ip-route", []string{"1 hostname"}},
		{"rtr1-corp-lab-zz/9-12-4-37/show-ip-route", []string{"0 hostname"}},
		{"example-os/9-12-4-37/rtr1-corp-lab-zz", []string{"2 hostname"}},
	} {
		t.Run(c.dir, func(t *testing.T) {
			fs := fstest.MapFS{
				strings.SplitN(c.dir, "/", 2)[0] + "/platform.yaml": {Data: []byte("platform: Example OS\n")},
				c.dir + "/" + parser.ManifestFile:                   {Data: []byte(manifest)},
				c.dir + "/template.ttp":                             {Data: []byte(template)},
			}
			var got []string
			for _, f := range scan(t, fs).Findings {
				got = append(got, fmt.Sprint(strings.Count(f.File, "/"), " ", f.Kind))
			}
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("findings %v, want %v", got, c.want)
			}
		})
	}
	// A sample's name in it still is flagged; without the manifest, the
	// version folder is a plain folder.
	dir := "example-os/9-12-4-37/show-ip-route"
	fs := fstest.MapFS{
		"example-os/platform.yaml":      {Data: []byte("platform: Example OS\n")},
		dir + "/" + parser.ManifestFile: {Data: []byte(manifest)},
		dir + "/template.ttp":           {Data: []byte(template)},
		dir + "/samples/10-1-2-4.txt":   {Data: []byte("clean\n")},
	}
	if got := summary(scan(t, fs)); len(got) != 1 || !strings.Contains(got[0], "samples/") {
		t.Fatalf("findings %v, want the sample's name only", got)
	}
	delete(fs, dir+"/"+parser.ManifestFile)
	delete(fs, dir+"/samples/10-1-2-4.txt")
	if got := kindsIn(scan(t, fs)); strings.Join(got, " ") != "ipv4" {
		t.Fatalf("kinds %v, want the version folder flagged", got)
	}
}

// The dashed rule is for names only: file contents hold dashed numbers and
// labels for many other reasons.
func TestDashedFormsInContentsNotFlagged(t *testing.T) {
	if res := scan(t, textLib("peer 10-1-2-3 via rtr1-corp-lab-zz\n")); len(res.Findings) > 0 {
		t.Fatalf("contents flagged: %v", summary(res))
	}
}

// The library's write lock (the gottp command's, naming the process and
// host that hold it) is skipped at the top of the library, and only there.
func TestLockFileSkipped(t *testing.T) {
	// Host names in text are the field layer's; an address shows the file
	// is read.
	lock := "gottp library lock\npid: 4242\nhost: rtr1.corp-lab.zz\nseen at 10.1.2.3\n"
	fs := textLib("nothing\n")
	fs[parser.LockFile] = &fstest.MapFile{Data: []byte(lock)}
	if res := scan(t, fs); !res.Passed || res.Files != len(fs)-1 {
		t.Fatalf("lock file scanned: %v (files %d)", summary(res), res.Files)
	}
	fs["notes/"+parser.LockFile] = &fstest.MapFile{Data: []byte(lock)}
	if res := scan(t, fs); res.Passed {
		t.Fatalf("a lock file below the top is skipped too")
	}
}

// #862: in a library's own layout (ADR 0005) a software version names a
// file, <platform>/versions/<v>.yaml, made from the version list's
// software_version. The address rules (IPv4 and IPv6) leave that file's
// name alone, as they do the version folder of a parser folder; every
// other rule, every other name and the file's contents are as for any
// file.
func TestVersionListNameSkipsAddresses(t *testing.T) {
	const list = "commands:\n  show-arp:\n    template: 1\nsoftware_version: \"9_12_4_37\"\n"
	for _, c := range []struct {
		file string
		want []string // the flagged paths' depth (0 is the platform folder's), with their kinds
	}{
		{"example-os/versions/9-12-4-37.yaml", nil},
		{"example-os/versions/9-12-4-37-x.yaml", nil},
		{"example-os/versions/v9-12-4-37.yaml", nil},
		{"example-os/versions/10-1-2-3.yaml", nil},
		// A name that isn't its version's cleaned form (the cleanup rule
		// makes no "--") is any file's (#862 review).
		{"example-os/versions/fd12-3456--1.yaml", []string{"2 ipv6"}},
		// The other rules still apply to the version.
		{"example-os/versions/rtr1-corp-lab-zz.yaml", []string{"2 hostname"}},
		{"example-os/versions/02-00-5e-00-53-01.yaml", []string{"2 mac"}},
		// Only the dashed forms, which the cleanup rule makes: a dotted
		// name (no version list's, which is cleaned) is any file's.
		{"example-os/versions/10.1.2.3.yaml", []string{"2 ipv4"}},
		{"example-os/versions/fd12:3456::1.yaml", []string{"2 ipv6"}},
		// No other name: the platform folder, a file under versions/ that
		// isn't <v>.yaml right in it, or a version file elsewhere.
		{"os-10-1-2-3/versions/9-12-4-37.yaml", []string{"0 ipv4"}},
		{"example-os/versions/10-1-2-3.yml", []string{"2 ipv4"}},
		{"example-os/versions/10-1-2-3.txt", []string{"2 ipv4"}},
		{"example-os/versions/10-1-2-3/1.yaml", []string{"2 ipv4"}},
		{"example-os/versions/old/10-1-2-3.yaml", []string{"3 ipv4"}},
		{"example-os/other/10-1-2-3.yaml", []string{"2 ipv4"}},
		{"example-os/commands/10-1-2-3.yaml", []string{"2 ipv4"}},
		{"example-os/commands/show-arp/samples/10-1-2-3.txt", []string{"4 ipv4"}},
		{"lib/example-os/versions/10-1-2-3.yaml", []string{"3 ipv4"}},
		{".example-os/versions/10-1-2-3.yaml", []string{"2 ipv4"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			platform := strings.SplitN(c.file, "/", 2)[0]
			if strings.HasPrefix(c.file, "lib/") {
				platform = "lib/example-os"
			}
			// The list's software_version is the one its name is made
			// from, where the name is to pass (#862 review).
			data := list
			if c.want == nil {
				data = "software_version: " + strings.TrimSuffix(path.Base(c.file), ".yaml") + "\n"
			}
			fs := fstest.MapFS{
				platform + "/platform.yaml": {Data: []byte("platform: Example OS\n")},
				c.file:                      {Data: []byte(data)},
			}
			var got []string
			for _, f := range scan(t, fs).Findings {
				got = append(got, fmt.Sprint(strings.Count(f.File, "/"), " ", f.Kind))
			}
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("findings %v, want %v", got, c.want)
			}
		})
	}
	// A platform folder is one holding platform.yaml: without it, the
	// version file is a plain file.
	fs := fstest.MapFS{"example-os/versions/10-1-2-3.yaml": {Data: []byte(list)}}
	if got := kindsIn(scan(t, fs)); strings.Join(got, " ") != "ipv4" {
		t.Fatalf("kinds %v, want the file's name flagged without platform.yaml", got)
	}
	// The contents are scanned too: the list's software_version is a
	// version (TestVersionFieldsSkipAddresses), and any other address is
	// flagged.
	fs = fstest.MapFS{
		"example-os/platform.yaml":           {Data: []byte("platform: Example OS\n")},
		"example-os/versions/9-12-4-37.yaml": {Data: []byte("commands:\n  show-arp:\n    template: 1\nsoftware_version: \"9.12.4.37\"\n# peer 10.1.2.3\n")},
	}
	if got := summary(scan(t, fs)); strings.Join(got, ",") != "example-os/versions/9-12-4-37.yaml:5:8 ipv4 pattern" {
		t.Fatalf("contents: %v", got)
	}
}
