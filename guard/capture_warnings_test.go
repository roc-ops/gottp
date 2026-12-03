package guard_test

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

const cwDir = "example-os/1-2-3-a/show-hosts"

// cwParser is a parser of the fifth review's fixture with the given
// provenance (YAML lines under provenance:), manifest lines after it, and
// template, and two samples.
func cwParser(t *testing.T, provenance, more, tmpl string) *parser.Parser {
	t.Helper()
	f := fstest.MapFS{
		cwDir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + provenance + more +
			"samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  lab-2:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
		cwDir + "/template.ttp":      {Data: []byte(tmpl)},
		cwDir + "/samples/lab-1.txt": {Data: []byte("interface Gi0/0 host core-rtr1 ip 10.0.3.77 mac 02:1a:2b:3c:4d:5e\n")},
		cwDir + "/samples/lab-2.txt": {Data: []byte("interface Gi0/1 host edge-sw2 ip 192.0.2.1 mac 02:00:5e:10:00:01\n")},
	}
	p, err := parser.Load(f, cwDir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func cwTmpl(host, ip, mac string) string {
	return "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ " + host + " | re(\"[a-z0-9-]+\") }} ip {{ " + ip + " | IP }} mac {{ " + mac + " | MAC }}\n</group>\n"
}

const cwModel = "  generator: model\n  allowlist_version: 2\n  model_id: example-model\n"

// A model-made template that captures values the guard would flag into
// variables it doesn't know by name and that carry no sensitive: tag gets
// one warning per variable and kind, with no value.
func TestCaptureWarnings(t *testing.T) {
	for _, c := range []struct {
		name, prov, more, tmpl, sample string
		want                           []parser.CaptureWarning
	}{
		{"model, unknown names", cwModel, "", cwTmpl("x", "y", "z"), "", []parser.CaptureWarning{
			{Variable: "hosts.x", Kind: guard.KindHostname},
			{Variable: "hosts.y", Kind: guard.KindIPv4},
			{Variable: "hosts.z", Kind: guard.KindMAC},
		}},
		// One sample: lab-2's address is in a documentation range, so only
		// its host name and MAC are flagged.
		{"one sample", cwModel, "", cwTmpl("x", "y", "z"), "lab-2", []parser.CaptureWarning{
			{Variable: "hosts.x", Kind: guard.KindHostname},
			{Variable: "hosts.z", Kind: guard.KindMAC},
		}},
		{"heuristic", "  generator: heuristic\n  allowlist_version: 2\n", "", cwTmpl("x", "y", "z"), "", []parser.CaptureWarning{
			{Variable: "hosts.x", Kind: guard.KindHostname},
			{Variable: "hosts.y", Kind: guard.KindIPv4},
			{Variable: "hosts.z", Kind: guard.KindMAC},
		}},
		{"hybrid", "  generator: hybrid\n  allowlist_version: 2\n  model_id: example-model\n", "", cwTmpl("x", "ip", "mac"), "", []parser.CaptureWarning{
			{Variable: "hosts.ip", Kind: guard.KindIPv4},
			{Variable: "hosts.mac", Kind: guard.KindMAC},
			{Variable: "hosts.x", Kind: guard.KindHostname},
		}},
		{"recognised names", cwModel, "", cwTmpl("hostname", "y", "z"), "lab-2", []parser.CaptureWarning{
			{Variable: "hosts.z", Kind: guard.KindMAC},
		}},
		{"tags", cwModel, "sensitive:\n  x: hostname\n  hosts.y: ipv4\n  z: none\n", cwTmpl("x", "y", "z"), "", nil},
		{"human", "  generator: human\n", "", cwTmpl("x", "y", "z"), "", nil},
	} {
		p := cwParser(t, c.prov, c.more, c.tmpl)
		got, err := guard.CaptureWarnings(p, c.sample)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
