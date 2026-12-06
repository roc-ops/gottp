package parser_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

var fingerprintRe = regexp.MustCompile(`^fp1:[0-9a-f]{32}$`)

// failuresOf lists every failure and warning of a check result: the
// parser-level ones, each sample's steps and each report's.
func failuresOf(res *parser.CheckResult) []parser.Failure {
	out := append(append([]parser.Failure{}, res.Failures...), res.Warnings...)
	for _, s := range res.Samples {
		out = append(out, s.Gate1.Failures...)
		if s.Gate2 != nil {
			out = append(out, s.Gate2.Failures...)
		}
		if s.Compare != nil {
			out = append(out, s.Compare.Failures...)
		}
	}
	for _, r := range res.Reports {
		out = append(out, r.Failures...)
	}
	return out
}

// fingerprints maps each rule to the sorted, de-duplicated fingerprints of
// its failures in res, checking that every failure has a well-formed one.
func fingerprints(t *testing.T, res *parser.CheckResult) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, f := range failuresOf(res) {
		if !fingerprintRe.MatchString(f.Fingerprint) {
			t.Fatalf("failure has no well-formed fingerprint: %s", describe([]parser.Failure{f}))
		}
		if !slices.Contains(out[f.Rule], f.Fingerprint) {
			out[f.Rule] = append(out[f.Rule], f.Fingerprint)
			slices.Sort(out[f.Rule])
		}
	}
	return out
}

// oneFingerprint is the one fingerprint of rule's failures in res.
func oneFingerprint(t *testing.T, res *parser.CheckResult, rule string) string {
	t.Helper()
	fps := fingerprints(t, res)[rule]
	if len(fps) != 1 {
		t.Fatalf("want one %s fingerprint, got %v in:\n%s", rule, fps, describe(failuresOf(res)))
	}
	return fps[0]
}

// digitsTemplate's line 2 fails uncaptured-digits on every sample line it
// matches: the literal 0 after asn is a digit no capture holds.
const digitsTemplate = "<group name=\"peers*\">\nneighbor {{ ip | IP }} as {{ asn | WORD }}0 iface {{ iface | WORD }}\n</group>\n"

// Two samples with different values (address, number, interface name)
// that hit the same template line get one fingerprint.
func TestFingerprintIgnoresSampleValues(t *testing.T) {
	a := check(t, fixture{template: digitsTemplate, samples: map[string]string{"s": "neighbor 192.0.2.1 as 64500 iface Gi0/1\n"}})
	b := check(t, fixture{template: digitsTemplate, samples: map[string]string{"s": "neighbor 203.0.113.9 as 65010 iface Te1/0/2\nneighbor 2001:db8::7 as 7710 iface Po12\n"}})
	if fa, fb := oneFingerprint(t, a, parser.RuleUncapturedDigits), oneFingerprint(t, b, parser.RuleUncapturedDigits); fa != fb {
		t.Errorf("same template line, different values: %s != %s", fa, fb)
	}
}

// Inserting an unrelated line above the failing one moves its template
// line but not its fingerprint.
func TestFingerprintIgnoresLineShift(t *testing.T) {
	sample := map[string]string{"s": "neighbor 192.0.2.1 as 64500 iface Gi0/1\n"}
	a := check(t, fixture{template: digitsTemplate, samples: sample})
	shifted := "<group name=\"other*\">\nunrelated {{ word | WORD }}\n</group>\n" + digitsTemplate
	b := check(t, fixture{template: shifted, samples: sample})
	if a.Reports[0].Failures[0].TemplateLine == b.Reports[0].Failures[0].TemplateLine {
		t.Fatalf("the inserted lines didn't move the failing line:\n%s", describe(b.Reports[0].Failures))
	}
	if fa, fb := oneFingerprint(t, a, parser.RuleUncapturedDigits), oneFingerprint(t, b, parser.RuleUncapturedDigits); fa != fb {
		t.Errorf("an unrelated line above changed the fingerprint: %s != %s", fa, fb)
	}
}

// A changed text on the failing line, or a different rule on the same
// line, gives a different fingerprint.
func TestFingerprintChangesWithRuleAndText(t *testing.T) {
	a := check(t, fixture{template: digitsTemplate, samples: map[string]string{"s": "neighbor 192.0.2.1 as 64500 iface Gi0/1\n"}})
	edited := strings.Replace(digitsTemplate, " iface ", " port ", 1)
	b := check(t, fixture{template: edited, samples: map[string]string{"s": "neighbor 192.0.2.1 as 64500 port Gi0/1\n"}})
	if fa, fb := oneFingerprint(t, a, parser.RuleUncapturedDigits), oneFingerprint(t, b, parser.RuleUncapturedDigits); fa == fb {
		t.Errorf("a changed template line kept its fingerprint %s", fa)
	}

	// One line, two rules.
	two := check(t, fixture{template: "<group name=\"p*\">\nport {{ ignore(\"\\\\d+\") }} {{ status }}\n</group>\n", samples: map[string]string{"s": "port 1 up\nport 2 down\n"}})
	fd, fi := oneFingerprint(t, two, parser.RuleUncapturedDigits), oneFingerprint(t, two, parser.RuleIgnoreOutsideVoid)
	if fd == fi {
		t.Errorf("two rules on one line share fingerprint %s", fd)
	}
}

// The same parser in two software version folders, with the same
// template, gives the same fingerprints: the identity has no version.
func TestFingerprintIgnoresSoftwareVersion(t *testing.T) {
	f := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": "Gi0/0 192.0.2.1 testing\n"}}
	a, b := fstest.MapFS{}, fstest.MapFS{}
	for name, file := range f.fs() {
		data := file.Data
		a["example-os/1-2-3-a/show-interfaces-brief/"+name] = &fstest.MapFile{Data: data}
		if name == "manifest.yaml" {
			data = []byte(strings.ReplaceAll(string(data), "1.2(3)A", "15.2(4)M3"))
		}
		b["example-os/15-2-4-m3/show-interfaces-brief/"+name] = &fstest.MapFile{Data: data}
	}
	var got []string
	for _, c := range []struct {
		fsys fstest.MapFS
		dir  string
	}{{a, "example-os/1-2-3-a/show-interfaces-brief"}, {b, "example-os/15-2-4-m3/show-interfaces-brief"}} {
		p, err := parser.Load(c.fsys, c.dir)
		if err != nil {
			t.Fatalf("load %s: %v", c.dir, err)
		}
		res, err := p.Check()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, oneFingerprint(t, res, parser.RuleYANGError))
		if len(res.Reports) != 1 {
			t.Fatalf("want one report, got %d", len(res.Reports))
		}
		got = append(got, res.Reports[0].Fingerprint)
	}
	if got[0] != got[2] || got[1] != got[3] {
		t.Errorf("two software versions, same template: fingerprints %v", got)
	}
}

// Gate 2 failures on records with different list keys and values share
// one fingerprint.
func TestFingerprintGate2IgnoresKeys(t *testing.T) {
	a := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": "Gi0/0 192.0.2.1 testing\n"}})
	b := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": "Gi0/1 198.51.100.2 up\nGi7/9 203.0.113.77 bogus\n"}})
	if fa, fb := oneFingerprint(t, a, parser.RuleYANGError), oneFingerprint(t, b, parser.RuleYANGError); fa != fb {
		t.Errorf("gate 2, different list keys: %s != %s\n%s\n%s", fa, fb, describe(a.Reports[0].Failures), describe(b.Reports[0].Failures))
	}
}

// An output mismatch's fingerprint ignores the values and the array
// indexes of the differences.
func TestFingerprintOutputMismatch(t *testing.T) {
	first := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": ifSample},
		expected: map[string]string{"s": strings.Replace(ifOutput, "192.0.2.1", "192.0.2.9", 1)}})
	second := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": ifSample},
		expected: map[string]string{"s": strings.Replace(ifOutput, "198.51.100.2", "198.51.100.3", 1)}})
	status := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": ifSample},
		expected: map[string]string{"s": strings.Replace(ifOutput, `"up"`, `"down"`, 1)}})
	f1, f2 := oneFingerprint(t, first, parser.RuleOutputMismatch), oneFingerprint(t, second, parser.RuleOutputMismatch)
	if f1 != f2 {
		t.Errorf("the same field differing in two records: %s != %s", f1, f2)
	}
	if f3 := oneFingerprint(t, status, parser.RuleOutputMismatch); f3 == f1 {
		t.Errorf("a different field differing kept fingerprint %s", f3)
	}
}

// Two failing template lines get two fingerprints, and the report's
// combined fingerprint doesn't depend on the failures' order.
func TestFingerprintCombined(t *testing.T) {
	groupA := "<group name=\"peers*\">\nneighbor {{ ip | IP }} as {{ asn | WORD }}0\n</group>\n"
	groupB := "<group name=\"ports*\">\nport {{ port | DIGIT }}0 {{ status | WORD }}\n</group>\n"
	ab := check(t, fixture{template: groupA + groupB, samples: map[string]string{"s": "neighbor 192.0.2.1 as 64500\nport 10 up\nport 20 down\n"}})
	ba := check(t, fixture{template: groupB + groupA, samples: map[string]string{"s": "port 30 up\nneighbor 198.51.100.4 as 65000\n"}})
	fps := fingerprints(t, ab)[parser.RuleUncapturedDigits]
	if len(fps) != 2 {
		t.Fatalf("want two fingerprints for two failing lines, got %v:\n%s", fps, describe(ab.Reports[0].Failures))
	}
	if got := fingerprints(t, ba)[parser.RuleUncapturedDigits]; !slices.Equal(got, fps) {
		t.Errorf("swapping the groups changed the line fingerprints: %v != %v", got, fps)
	}
	ra, rb := ab.Reports[0], ba.Reports[0]
	if ra.Failures[0].Fingerprint == rb.Failures[0].Fingerprint {
		t.Fatalf("the failures should come in a different order:\n%s\n%s", describe(ra.Failures), describe(rb.Failures))
	}
	if !fingerprintRe.MatchString(ra.Fingerprint) || ra.Fingerprint != rb.Fingerprint {
		t.Errorf("combined fingerprints %q and %q", ra.Fingerprint, rb.Fingerprint)
	}
	if slices.Contains(fps, ra.Fingerprint) {
		t.Errorf("the combined fingerprint is one failure's")
	}
	if ra.TemplateDigest == rb.TemplateDigest {
		t.Errorf("two templates share template digest %s", ra.TemplateDigest)
	}
}

// The template digest is sha256: over template.ttp's bytes.
func TestFailureReportTemplateDigest(t *testing.T) {
	res := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"s": "Gi0/0 192.0.2.1 testing\n"}})
	sum := sha256.Sum256([]byte(ifTemplate))
	if want := "sha256:" + hex.EncodeToString(sum[:]); res.Reports[0].TemplateDigest != want {
		t.Errorf("template_digest = %q, want %q", res.Reports[0].TemplateDigest, want)
	}
}

// The fingerprint scheme is pinned: an accidental change fails here. The
// inputs are the ones docs/PARSER_LIBRARY.md documents.
func TestFingerprintGolden(t *testing.T) {
	res := check(t, fixture{template: digitsTemplate, samples: map[string]string{"s": "neighbor 192.0.2.1 as 64500 iface Gi0/1\n"}})
	got := oneFingerprint(t, res, parser.RuleUncapturedDigits)

	text := sha256.Sum256([]byte("neighbor {{ ip | IP }} as {{ asn | WORD }}0 iface {{ iface | WORD }}"))
	input, _ := json.Marshal([]string{"gottp-failure-fingerprint/1", "example-os", "command", "show-interfaces-brief", "", parser.RuleUncapturedDigits, "template-line", "peers", "sha256:" + hex.EncodeToString(text[:])})
	sum := sha256.Sum256(input)
	if want := "fp1:" + hex.EncodeToString(sum[:])[:32]; got != want {
		t.Errorf("fingerprint %s doesn't follow the documented input (want %s)", got, want)
	}
	const pinned = "fp1:1209aa9226ea0ffc7c2506379eea6efa"
	if got != pinned {
		t.Errorf("fingerprint = %s, pinned %s: the scheme changed", got, pinned)
	}

	combined, _ := json.Marshal([]string{"gottp-report-fingerprint/1", got})
	sum = sha256.Sum256(combined)
	if want := "fp1:" + hex.EncodeToString(sum[:])[:32]; res.Reports[0].Fingerprint != want {
		t.Errorf("combined fingerprint %s doesn't follow the documented input (want %s)", res.Reports[0].Fingerprint, want)
	}
}
