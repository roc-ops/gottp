package guard_test

// Tests for #487: the dashed forms of addresses and host names in file and
// folder names. Some fixtures hold private and public addresses on purpose:
// they prove the guard detects them.

import (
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
		"1-2-3-a", "17-3-4a", "15-2-4-m11", "21-4r3-s2", "1-10-1-2-3",
		"2026-12-03", "capture-2026-12-03-1405",
		"192-0-2-1", "show-ip-bgp-neighbors-198-51-100-1-routes", "255-255-255-0", "0-0-0-255",
		"rtr1-corp-example-com", "rtr1-lab-test", "v2-show-ip-int-br", "n9k-vpc-up",
		"test1-empty-output", "case2-no-neighbors", "c9300-48p-uplinks", "asr1k-show-ver",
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

// A parser's platform, software version and command folders are named from
// its manifest, whose fields the guard scans as they are: the dashed rule
// leaves those folder names alone (a four-part version such as 9.12.4.37
// would flag its folder). The same folders without a manifest are flagged.
func TestDashedNamesSkipManifestFolders(t *testing.T) {
	dir := "example-os/9-12-4-37/show-ip-route-10-1-2-3"
	manifest := "format_version: 1\nplatform: Example OS\nsoftware_version: unknown\ncommand: show ip route\ncommand_stem: show-ip-route\nprovenance:\n  generator: human\n"
	fs := fstest.MapFS{
		dir + "/" + parser.ManifestFile: {Data: []byte(manifest)},
		dir + "/template.ttp":           {Data: []byte("<group name=\"x\">\nnever {{ matches }}\n</group>\n")},
	}
	if res := scan(t, fs); len(res.Findings) > 0 {
		t.Fatalf("a parser's own folders are flagged: %v", summary(res))
	}
	// A sample's name in it still is.
	fs[dir+"/samples/10-1-2-4.txt"] = &fstest.MapFile{Data: []byte("clean\n")}
	if got := summary(scan(t, fs)); len(got) != 1 || !strings.Contains(got[0], "samples/") {
		t.Fatalf("findings %v, want the sample's name only", got)
	}
	// Without the manifest, the folders are plain folders.
	delete(fs, dir+"/"+parser.ManifestFile)
	delete(fs, dir+"/samples/10-1-2-4.txt")
	if got := kindsIn(scan(t, fs)); strings.Join(got, " ") != "ipv4 ipv4" {
		t.Fatalf("kinds %v, want the version and command folders flagged", got)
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
