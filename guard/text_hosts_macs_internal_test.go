package guard

import (
	"fmt"
	"testing"
)

// #612: the pattern layer flags a dotted host name and a MAC written as 12
// bare hex digits in loose text. The names are invented.
func TestTextHostNamesAndBareMACs(t *testing.T) {
	type want struct{ kind, value string }
	for _, c := range []struct {
		line string
		want []want
	}{
		// Dotted host names.
		{"cmts01.core.acme-cable.net", []want{{KindHostname, "cmts01.core.acme-cable.net"}}},
		{"ping core1.corp-lab.zz.", []want{{KindHostname, "core1.corp-lab.zz"}}},
		{"ntp server SW1.Corp.LAN prefer", []want{{KindHostname, "SW1.Corp.LAN"}}},
		{"host: rtr1.dc2.internal", []want{{KindHostname, "rtr1.dc2.internal"}}},
		{"url http://nms1.ops.acme-cable.net/path/report.txt", []want{{KindHostname, "nms1.ops.acme-cable.net"}}},
		{"srv _sip._tcp.voip.acme-cable.net", []want{{KindHostname, "_sip._tcp.voip.acme-cable.net"}}},
		{"peer nyc-dc-d01.ntc.lab up", []want{{KindHostname, "nyc-dc-d01.ntc.lab"}}},
		{"\"hostname\": \"core1.acme-cable.net\"", []want{{KindHostname, "core1.acme-cable.net"}}},
		// Bare MACs.
		{"Chassis Id: 3c22fb102030", []want{{KindMAC, "3c22fb102030"}}},
		{"First MAC Address : 3C22FB102030", []want{{KindMAC, "3C22FB102030"}}},
		{"mac=3c22fb102030,", []want{{KindMAC, "3c22fb102030"}}},
		{"(3c22fb102030)", []want{{KindMAC, "3c22fb102030"}}},
		{"MAC : 3c22fb102030-3c22fb10203f", []want{{KindMAC, "3c22fb102030"}, {KindMAC, "3c22fb10203f"}}},
		// Not host names: versions, interfaces, OIDs, addresses, files,
		// documentation names, emails, vendors' banner names, MAC-shaped
		// hex, dotted key paths and two-label names.
		{"Version 15.2(4)M3, 7.0.3.I7, 16.12.04, 9.3(8), 12.2.55.SE, VOSS8K.4.2.2.0.GA", nil},
		{"Gi0/0.100 Te1/1/1.200 Bundle-Ether1.10 Port-channel1.200", nil},
		{"1.3.6.1.2.1.1.5.0 ifDescr.1 SNMPv2-MIB::sysName.0", nil},
		{"flash:image.bin bootflash:/nxos.9.3.8.bin config.txt c3750e-universalk9-mz.152-4.E10.bin", nil},
		{"boot system flash:/cat9k_iosxe.17.03.05.SPA.bin", nil},
		{"rtr1.example.com core.lab.example.net sw1.example.org a.b.test x.y.invalid h.z.localhost sw1.site.example", nil},
		{"contact noc@ops.acme-cable.net", []want{{KindEmail, "noc@ops.acme-cable.net"}}},
		{"Technical Support: http://www.cisco.com/techsupport", nil},
		{"ffff.ffff.ffff bbbb.bbbb.ffff", nil},
		{"system.name.len lxc.cgroup.devices.allow port.desc.data", nil},
		// Two-label names: an operator's own domain under a known
		// top-level domain is flagged.
		{"ip domain-name acme-cable.net", []want{{KindHostname, "acme-cable.net"}}},
		{"Welcome to ACME-Cable.DE.", []want{{KindHostname, "ACME-Cable.DE"}}},
		{"fqdn rob.se", []want{{KindHostname, "rob.se"}}},
		{"domain lab.zz", []want{{KindHostname, "lab.zz"}}},
		// Not two-label domains: file names (country-code extensions too),
		// dotted variable paths, an internal suffix alone, documentation
		// and vendor domains.
		{"see notes.md, setup.py, run.sh, Build.PL, out.ps, libv2lin.so, flash:/AR610-V300R021C00SPC200.cc, main.rs, config.txt", nil},
		{"interfaces.name bgp.as system.id ver.dev vlan.id peer.to x.in", nil},
		{"corp.local sw1.lab rtr.internal", nil},
		{"example.com example.net test.example cisco.com opensource.org gnu.org juniper.net arista.com", nil},
		{"rtr1.corp-lab.zz-x core.lab.netx a.rtr1.corp.zz9", nil},
		// Not bare MACs: digits only, letters only, glued, longer runs,
		// a UUID's last group, a multicast MAC, a secret's value.
		{"counter 123456789012 deadbeefcafe 0x3c22fb102030 3c22fb1020304 a3c22fb102030 3c22fb102030_x", nil},
		{"id 550e8400-e29b-41d4-a716-3c22fb102030", nil},
		{"dst 013c22fb1020 ffffffffffff 000000000000", nil},
		{"username admin password 7 0822455D0A16", nil},
	} {
		var got []want
		for _, h := range lineHits(c.line, false) {
			if h.kind != KindSecret {
				got = append(got, want{h.kind, h.value})
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%q: got %v, want %v", c.line, got, c.want)
		}
	}
}

// The anonymizer's fake of a bare MAC is 12 bare hex digits in the
// value's case, with the bytes of the same MAC in any other notation.
func TestFakeBareMAC(t *testing.T) {
	a, err := NewAnonymizer(make([]byte, KeySize))
	if err != nil {
		t.Fatal(err)
	}
	lower, _ := a.fake(KindMAC, "3c22fb102030")
	upper, _ := a.fake(KindMAC, "3C22FB102030")
	colon, _ := a.fake(KindMAC, "3c:22:fb:10:20:30")
	if !macBareRe.MatchString(lower) || len(lower) != 12 || lower == "3c22fb102030" {
		t.Fatalf("fake %q", lower)
	}
	if upper != fmt.Sprintf("%X", macBytesSlice(lower)) {
		t.Fatalf("case: %q vs %q", upper, lower)
	}
	if fmt.Sprintf("%x", macBytesSlice(colon)) != lower {
		t.Fatalf("notations differ: %q vs %q", colon, lower)
	}
	if b := macBytes(lower); b[0]&0x02 == 0 || b[0]&0x01 != 0 {
		t.Fatalf("%q isn't locally administered unicast", lower)
	}
	if f, ok := a.fake(KindMAC, "013c22fb1020"); ok || f != "013c22fb1020" {
		t.Fatalf("multicast changed: %q", f)
	}
}

func macBytesSlice(v string) []byte {
	b := macBytes(v)
	return b[:]
}
