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
