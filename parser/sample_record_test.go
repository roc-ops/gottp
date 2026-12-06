package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

const recordManifest = "format_version: 1\nplatform: Example OS\nsoftware_version: \"1.0\"\ncommand: show x\ncommand_stem: show-x\n" +
	"provenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: \"1.0\"\n    version_source: asserted\n"

var recordDigest = parser.TemplateDigest([]byte("t"))

// A sample's records (#624) load, and a malformed one is refused.
func TestSampleRecordsValidate(t *testing.T) {
	ok := recordManifest + "    added_with:\n      template_digest: " + recordDigest + "\n" +
		"    approved_with:\n      template_digest: " + recordDigest + "\n      schema_digest: " + recordDigest + "\n      gottp_version: v0.5.0\n"
	m, err := parser.ParseManifest([]byte(ok))
	if err != nil {
		t.Fatalf("records refused: %v", err)
	}
	if a := m.Samples["edge-1"].ApprovedWith; a == nil || a.GottpVersion != "v0.5.0" || a.SchemaDigest != recordDigest {
		t.Errorf("approved_with = %+v", a)
	}
	if m.Samples["edge-1"].AddedWith == nil {
		t.Error("added_with not loaded")
	}
	// A manifest without them loads as before.
	if m, err := parser.ParseManifest([]byte(recordManifest)); err != nil || m.Samples["edge-1"].AddedWith != nil || m.Samples["edge-1"].ApprovedWith != nil {
		t.Errorf("a manifest without records: %v, %+v", err, m)
	}
	for _, c := range []struct{ yaml, want string }{
		{"    added_with:\n      template_digest: sha256:abc\n", "added_with.template_digest"},
		{"    added_with:\n      gottp_version: v0.5.0\n", "added_with.template_digest"},
		{"    approved_with:\n      template_digest: " + recordDigest + "\n", "approved_with.gottp_version is missing"},
		{"    approved_with:\n      template_digest: " + recordDigest + "\n      schema_digest: md5:00\n      gottp_version: v1\n", "approved_with.schema_digest"},
	} {
		_, err := parser.ParseManifest([]byte(recordManifest + c.yaml))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: error %v, want one about %s", c.yaml, err, c.want)
		}
	}
}

// RecordApprovals sets approved_with and keeps everything else.
func TestRecordApprovals(t *testing.T) {
	in := "# a comment\n" + recordManifest + "    added_with:\n      template_digest: " + recordDigest + "\n"
	rec := parser.SampleRecord{TemplateDigest: recordDigest, GottpVersion: "v0.5.0"}
	out, err := parser.RecordApprovals([]byte(in), map[string]parser.SampleRecord{"edge-1": rec})
	if err != nil {
		t.Fatal(err)
	}
	want := in + "    approved_with:\n      template_digest: " + recordDigest + "\n      gottp_version: v0.5.0\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	// Replaced in place the second time.
	rec.GottpVersion = "v0.6.0"
	again, err := parser.RecordApprovals(out, map[string]parser.SampleRecord{"edge-1": rec})
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != strings.Replace(want, "v0.5.0", "v0.6.0", 1) {
		t.Errorf("replace gave\n%s", again)
	}
	if _, err := parser.RecordApprovals(out, map[string]parser.SampleRecord{"nope": rec}); err == nil {
		t.Error("a record for a sample with no entry was accepted")
	}
}
