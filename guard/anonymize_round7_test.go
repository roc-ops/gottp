package guard_test

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// A value shaped like a host name gets the glued check whatever its kind;
// everyday words don't.
func TestHoldsCopyGluedByShape(t *testing.T) {
	for _, c := range []struct {
		text, kind, value string
		want              bool
	}{
		{"1.2(3)A core-rtr1x uptime", guard.KindDescription, "core-rtr1", true},
		{"1.2(3)A core-rtr1x uptime", guard.KindUsername, "core-rtr1", true},
		{"edge_sw2b", guard.KindDescription, "edge_sw2", true},
		{"administratively down", guard.KindUsername, "admin", false},
		{"vrf managements", guard.KindDescription, "Management", false},
		{"vrf management", guard.KindDescription, "Management", true},
	} {
		if got := guard.HoldsCopy(c.text, c.kind, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, %s, %q) = %v, want %v", c.text, c.kind, c.value, got, c.want)
		}
	}
	if !guard.GlueChecked(guard.KindDescription, "core-rtr1") || guard.GlueChecked(guard.KindUsername, "admin") || guard.GlueChecked(guard.KindDescription, "Management") {
		t.Error("GlueChecked by shape is wrong")
	}
}

// A host-shaped word of a description is a host name value of its own:
// ScanValues returns it, and the anonymizer replaces its copy in the
// version evidence.
func TestDescriptionHostWordsAreValues(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-desc"
	fsys := fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n")},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
		dir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show desc\ncommand_stem: show-desc\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n")},
		dir + "/template.ttp":        {Data: []byte("<group name=\"ifaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} description {{ description | ORPHRASE }}\n</group>\n")},
		dir + "/samples/edge-1.txt":  {Data: []byte("interface Gi0/0 description uplink to core-rtr1\n")},
		dir + "/evidence/edge-1.txt": {Data: []byte("1.2(3)A core-rtr1 uptime\n")},
	}
	_, values, err := guard.ScanValues(fsys, &guard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range values {
		if v.Value == "core-rtr1" && v.Kind == guard.KindHostname {
			found = true
		}
	}
	if !found {
		t.Fatalf("core-rtr1 isn't a host name value: %+v", values)
	}
	res, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: make([]byte, 32), By: "t", At: "2026-12-03T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	for _, f := range res.Files {
		if guard.HoldsCopy(string(f.Data), guard.KindHostname, "core-rtr1") {
			t.Errorf("%s holds core-rtr1:\n%s", f.Path, f.Data)
		}
	}
}
