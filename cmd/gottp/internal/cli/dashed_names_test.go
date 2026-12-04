package cli_test

import (
	"reflect"
	"strings"
	"testing"
)

// sample add and parser new refuse the dashed forms of an address and a
// host name, which the names cleanup rule makes of the dotted ones (#487),
// masked; an ordinary dashed name passes.
func TestNameChecksRefuseDashedForms(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	for _, c := range []struct{ name, kind string }{
		{"10-1-2-3", "ipv4"},
		{"rtr1-corp-lab-zz", "hostname"},
	} {
		before := treeSnapshot(t, root)
		r := run(t, root, "sample", "add", "--name", c.name, sIfaces, f)
		if r.code != 2 || !strings.Contains(r.stderr, "the sample name looks like "+map[bool]string{true: "an ", false: "a "}[c.kind == "ipv4"]+c.kind) || strings.Contains(r.stderr, c.name) {
			t.Errorf("--name %s: %+v", c.name, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("--name %s: a refusal wrote", c.name)
		}
	}
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route 10-1-2-3", "--template", sampleFile(t, "t.ttp", sTemplate)); r.code != 2 || !strings.Contains(r.stderr, "--command looks like an ipv4") {
		t.Errorf("parser new: %+v", r)
	}
	if r := run(t, root, "sample", "add", "--name", "show-ip-int-br-after-reload", sIfaces, f); r.code != 0 {
		t.Errorf("an ordinary name: %+v", r)
	}
}

// The name checks look at a name's cleaned form too: a name with spaces
// (or other separators) becomes a dashed address or host name only once
// it is cleaned into a folder or file name. The software version keeps
// the version folder's exemption (#487): its address rule is skipped, so
// a four-part version passes, but a host name doesn't.
func TestNameChecksRefuseSpacedForms(t *testing.T) {
	root := multiInputLibrary(t)
	tmpl := sampleFile(t, "t.ttp", miTemplate)
	v1 := sampleFile(t, "t1.ttp", sTemplate)
	capture := sampleFile(t, "a.txt", "192.0.2.10 0000.5e00.5301\n")
	ver := sampleFile(t, "v.txt", "Example OS Software, Version 1.2(3)A\n")
	multi := func(name string) []string {
		return []string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--name", name, "--input", "arp=show arp", "--input", "version=show version", "--template", tmpl}
	}
	single := func(platform, version, command string) []string {
		return []string{"parser", "new", "--platform", platform, "--version", version, "--command", command, "--template", v1}
	}
	set := []string{"--input", "interfaces=" + sampleFile(t, "i.txt", "Gi0/2 203.0.113.5 up\n"), "--input", "version=" + ver}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"v2 --name host":       {multi("rtr1 corp lab zz"), "--name looks like a hostname"},
		"v2 --name address":    {multi("10 1 2 3"), "--name looks like an ipv4"},
		"v1 --command host":    {single("Example OS", "1.2(3)A", "show rtr1 corp lab zz"), "--command looks like a hostname"},
		"v1 --command address": {single("Example OS", "1.2(3)A", "show ip route 10 1 2 3"), "--command looks like an ipv4"},
		"--platform host":      {single("rtr1 corp lab zz", "1.2(3)A", "show arp"), "--platform looks like a hostname"},
		"--platform address":   {single("OS 10 1 2 3", "1.2(3)A", "show arp"), "--platform looks like an ipv4"},
		"--version host":       {single("Example OS", "rtr1 corp lab zz", "show arp"), "--version looks like a hostname"},
		"parser new --sample":  {append(multi("arp join"), "--sample", "rtr1_corp_lab_zz", "--sample-input", "arp="+capture, "--sample-input", "version="+ver), "the sample name looks like a hostname"},
		"sample add --name":    {append([]string{"sample", "add", miParser, "--name", "rtr1_corp_lab_zz"}, set...), "the sample name looks like a hostname"},
		"sample add v1 --name": {[]string{"sample", "add", miSingle, ver, "--name", "10_1_2_3"}, "the sample name looks like an ipv4"},
	} {
		before := treeSnapshot(t, root)
		r := run(t, root, c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stderr, "rtr1") || strings.Contains(r.stderr, "10 1 2 3") {
			t.Errorf("%s: want exit 2 with %q, masked: %+v", name, c.want, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("%s: a refusal wrote", name)
		}
	}
	// The version folder's exemption, as it is.
	if r := run(t, root, single("Example OS", "9 12 4 37", "show arp")...); r.code != 0 {
		t.Errorf("--version 9 12 4 37: %+v", r)
	}
}

// #512: the name checks refuse a dashed IPv6 address too, full or
// "::"-compressed ("--"), as given or once cleaned, masked; a software
// version keeps the version folder's exemption from the address rule.
func TestNameChecksRefuseDashedIPv6(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")
	for _, name := range []string{"fd12-3456--1", "nbr-fd12-3456-789a-1-0-0-0-5"} {
		before := treeSnapshot(t, root)
		r := run(t, root, "sample", "add", "--name", name, sIfaces, f)
		if r.code != 2 || !strings.Contains(r.stderr, "the sample name looks like an ipv6") || strings.Contains(r.stderr, "fd12-3456") {
			t.Errorf("--name %s: %+v", name, r)
		}
		if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
			t.Errorf("--name %s: a refusal wrote", name)
		}
	}
	tmpl := sampleFile(t, "t.ttp", sTemplate)
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ipv6 neighbor fd12 3456 789a 1 0 0 0 5", "--template", tmpl); r.code != 2 || !strings.Contains(r.stderr, "--command looks like an ipv6") || strings.Contains(r.stderr, "fd12") {
		t.Errorf("parser new --command: %+v", r)
	}
	if r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "fd12 3456 789a 1 0 0 0 5", "--command", "show ipv6 neighbor", "--template", tmpl); r.code != 0 {
		t.Errorf("--version keeps the exemption: %+v", r)
	}
	if r := run(t, root, "sample", "add", "--name", "show-ipv6-route-cafe-babe", sIfaces, f); r.code != 0 {
		t.Errorf("an ordinary name: %+v", r)
	}
}
