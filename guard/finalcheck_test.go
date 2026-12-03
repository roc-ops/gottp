package guard_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

func TestInterfaceShaped(t *testing.T) {
	for _, w := range []string{"Port-channel1", "Gi0/1", "Ethernet1/1", "ge-0/0/0.0", "Vlan100", "lo0", "TenGigabitEthernet1/0/1", "Bundle-Ether10", "Bundle-Ether1", "Port-channel-1", "xe-0/0/1"} {
		if !guard.InterfaceShaped(w) {
			t.Errorf("%s isn't interface-shaped", w)
		}
	}
	for _, w := range []string{"core-rtr1", "edge_sw2", "NYCCORE01", "rtr01", "port-channel", "mgmt-01", "se-1", "ma-1", "ge-1", "lo-1", "vlan-10"} {
		if guard.InterfaceShaped(w) {
			t.Errorf("%s is interface-shaped", w)
		}
	}
}

// The interface-name exemption applies to a description or username value
// only, never to a value a hostname, domain or serial field captured.
func TestFinalValueInterfaceExemption(t *testing.T) {
	for _, v := range []guard.FoundValue{
		{Kind: guard.KindHostname, Value: "mgmt01"},
		{Kind: guard.KindHostname, Value: "Port-channel1"},
		{Kind: guard.KindSerial, Value: "Gi0/1"},
		{Kind: guard.KindHostname, Value: "mgmt-01"},
	} {
		if !guard.FinalValue(v) {
			t.Errorf("%+v doesn't count", v)
		}
	}
	for _, v := range []guard.FoundValue{
		{Kind: guard.KindDescription, Value: "Port-channel1"},
		{Kind: guard.KindUsername, Value: "ge-0/0/0.0"},
	} {
		if guard.FinalValue(v) {
			t.Errorf("%+v counts", v)
		}
	}
}

// descLibrary is a library of one description parser whose sample holds
// desc, plus extra files.
func descLibrary(desc string, extra map[string]string) fstest.MapFS {
	const dir = "example-os/1-2-3-a/show-desc"
	fsys := fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n")},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
		dir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show desc\ncommand_stem: show-desc\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
		dir + "/template.ttp":       {Data: []byte("<group name=\"ifaces*\">\ninterface {{ name | re(\"\\\\S+\") }} description {{ description | ORPHRASE }}\n</group>\n")},
		dir + "/samples/edge-1.txt": {Data: []byte("interface Gi0/0 description " + desc + "\n")},
	}
	for p, d := range extra {
		fsys[dir+"/"+p] = &fstest.MapFile{Data: []byte(d)}
	}
	return fsys
}

func hostValues(t *testing.T, fsys fstest.MapFS) map[string]bool {
	t.Helper()
	_, values, err := guard.ScanValues(fsys, &guard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, v := range values {
		if v.Kind == guard.KindHostname {
			out[v.Value] = true
		}
	}
	return out
}

// Description words split at ":", "/" and "_" give their host-shaped
// pieces; interface names never are values.
func TestDescriptionWordsSplit(t *testing.T) {
	for desc, want := range map[string][]string{
		"to core-rtr1:Gi0/1":      {"core-rtr1"},
		"core-rtr1/Gi0/1":         {"core-rtr1"},
		"TO_CORE-RTR1":            {"CORE-RTR1"}, // the whole word is the description value itself
		"member of Port-channel1": nil,
	} {
		got := hostValues(t, descLibrary(desc, nil))
		if len(got) != len(want) {
			t.Errorf("%q: host values %v, want %v", desc, got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("%q: no host value %s (%v)", desc, w, got)
			}
		}
	}
}

// A guard.yaml acceptance of a word, scoped to the file the description is
// in, keeps it from being taken out.
func TestDescriptionWordsAcceptedExempt(t *testing.T) {
	fsys := descLibrary("uplink to core-rtr1", map[string]string{"guard.yaml": "format_version: 1\naccepted:\n" +
		"  - value: core-rtr1\n    kind: hostname\n    scope: samples/edge-1.txt\n    reason: a lab name\n    accepted_by: A Person\n    accepted_at: 2026-12-03T00:00:00Z\n"})
	if got := hostValues(t, fsys); got["core-rtr1"] {
		t.Fatalf("an accepted word is a value: %v", got)
	}
}

func TestFinalCheck(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-desc"
	fsys := descLibrary("x", map[string]string{
		"template.ttp":        "<doc>\nfrom FOC1234X0YZ and core-rtr1 via Port-channel1, admin\n</doc>\n",
		"samples/lab-sw9.txt": "nothing\n",
		"notes.md":            "about lab-sw9\n",
		"guard.yaml": "format_version: 1\naccepted:\n" +
			"  - value: lab-sw9\n    kind: hostname\n    scope: notes.md\n    reason: a lab name\n    accepted_by: A Person\n    accepted_at: 2026-12-03T00:00:00Z\n",
	})
	values := []guard.FoundValue{
		{Kind: guard.KindSerial, Value: "foc1234x0yz"},
		{Kind: guard.KindHostname, Value: "core-rtr1"},
		{Kind: guard.KindDescription, Value: "Port-channel1"},
		{Kind: guard.KindUsername, Value: "admin"},
		{Kind: guard.KindHostname, Value: "lab-sw9"},
		{Kind: guard.KindASN, Value: "65001"},
	}
	files := []string{dir + "/template.ttp", dir + "/samples/lab-sw9.txt", dir + "/notes.md", dir + "/guard.yaml"}
	hits, err := guard.FinalCheck(fsys, values, files, []string{dir + "/samples/gone-core-rtr1.txt"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		if strings.Contains(strings.ToLower(h.Preview), "rtr1") || strings.Contains(strings.ToLower(h.Preview), "1234") {
			t.Errorf("preview isn't masked: %+v", h)
		}
		got = append(got, strings.TrimPrefix(h.File, dir+"/")+":"+h.Kind+map[bool]string{true: ":name"}[h.InName])
	}
	want := []string{"samples/gone-core-rtr1.txt:hostname:name", "samples/lab-sw9.txt:hostname:name", "template.ttp:serial", "template.ttp:hostname"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("hits %v, want %v", got, want)
	}
}
