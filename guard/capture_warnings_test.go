package guard_test

import (
	"encoding/json"
	"reflect"
	"strings"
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

// The sixth review's wider host-name shapes: a single word of letters and
// digits holding a digit, an underscore name, and a phrase holding one of
// those as a word. Pure numbers, addresses and MACs keep their own kinds.
func TestCaptureWarningsHostNameShapes(t *testing.T) {
	tmpl := "<group name=\"notes*\">\nnote {{ x | ORPHRASE }}\n</group>\n"
	for _, c := range []struct {
		value string
		want  []string
	}{
		{"NYCCORE01", []string{guard.KindHostname}},
		{"rtr01", []string{guard.KindHostname}},
		{"SW01", []string{guard.KindHostname}},
		{"edge_sw2", []string{guard.KindHostname}},
		{"edge_sw", []string{guard.KindHostname}},
		{"uplink to core-rtr1", []string{guard.KindHostname}},
		{"uplink to NYCCORE01, port 3", []string{guard.KindHostname}},
		{"core-rtr1", []string{guard.KindHostname}},
		{"65001", nil},
		{"uplink to the core", nil},
		{"10.0.3.77", []string{guard.KindIPv4}},
		{"peer 10.0.3.77 up", []string{guard.KindIPv4}},
		{"02:1a:2b:3c:4d:5e", []string{guard.KindMAC}},
		{"switch.example.com", nil},
	} {
		f := fstest.MapFS{
			cwDir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n" + cwModel +
				"samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
			cwDir + "/template.ttp":      {Data: []byte(tmpl)},
			cwDir + "/samples/lab-1.txt": {Data: []byte("note " + c.value + "\n")},
		}
		p, err := parser.Load(f, cwDir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := guard.CaptureWarnings(p, "")
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, w := range got {
			if w.Variable != "notes.x" {
				t.Errorf("%q: variable %q", c.value, w.Variable)
			}
			kinds = append(kinds, w.Kind)
			if b, _ := json.Marshal(w); strings.Contains(string(b), c.value) {
				t.Errorf("%q: the warning holds the value: %s", c.value, b)
			}
		}
		if !reflect.DeepEqual(kinds, c.want) {
			t.Errorf("%q: kinds %v, want %v", c.value, kinds, c.want)
		}
	}
}
