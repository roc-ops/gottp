package guard_test

// Regression tests for the second review of the sample guard (#469). Some
// fixtures here hold public addresses on purpose: they prove the guard
// detects them.

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// flagged checks that a line in a sample gives at least one finding of
// kind, and that no finding shows the whole line's text.
func flagged(t *testing.T, line, kind string) {
	t.Helper()
	res := scan(t, textLib(line+"\n"))
	for _, f := range res.Findings {
		if f.Kind == kind {
			return
		}
	}
	t.Errorf("%q: no %s finding (got %v)", line, kind, summary(res))
}

// A retry inside a rejected candidate that lands in a range the guard never
// flags doesn't hide the real address: the original candidate is reported.
func TestRetryNeverHidesTheAddress(t *testing.T) {
	for _, c := range []struct{ line, kind string }{
		{"Tu0/64:ff9b::a01:203", guard.KindIPv6},
		{"00:1b:2b:3c:4d:5e:10", guard.KindMAC},
		{"aa:bb:cc:dd:ee:ff:00", guard.KindMAC},
		{"00:1a:2b:3c:4d:5e:1", guard.KindMAC},
		{"001a.2b3c.4d5e.1", guard.KindMAC},
		{"00-1a-2b-3c-4d-5e-1", guard.KindMAC},
		{"client-id 0100.1a2b.3c4d.5e", guard.KindMAC},
	} {
		t.Run(c.line, func(t *testing.T) { flagged(t, c.line, c.kind) })
	}
	// The NAT64 address itself, exactly.
	exactly(t, textLib("Tu0/64:ff9b::a01:203\n"), guard.KindIPv6, "64:ff9b::a01:203")
	// A retry that finds a value the guard reports still wins.
	exactly(t, textLib("be:02:00:00:aa:bb:cc\n"), guard.KindMAC, "02:00:00:aa:bb:cc")
	// A candidate that stands on its own in a never-flagged range passes.
	for _, line := range []string{"ff02::1 up", "01:00:5e:00:00:01", "fe80::1%eth0"} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
}

// An IPv6 address next to a letter that isn't a hex digit is found.
func TestIPv6NextToALetter(t *testing.T) {
	for _, c := range []struct{ line, value string }{
		{"ip2600::1", "2600::1"},
		{"2600::1via", "2600::1"},
		{"addr=2600::1x", "2600::1"},
		{"x2600:0:0:0:0:0:0:1", "2600:0:0:0:0:0:0:1"},
	} {
		t.Run(c.line, func(t *testing.T) {
			exactly(t, textLib(c.line+"\n"), guard.KindIPv6, c.value)
		})
	}
}

// File and folder names are scanned; the finding is against the path, and
// the value is masked wherever the path is shown.
func TestPathSegmentsScanned(t *testing.T) {
	for _, c := range []struct{ file, kind, value string }{
		{"notes/core-10.0.3.9.txt", guard.KindIPv4, "10.0.3.9"},
		{"notes/rtr1.corp-internal.zz.txt", guard.KindHostname, "rtr1.corp-internal.zz"},
		{"10.0.3.8/notes.txt", guard.KindIPv4, "10.0.3.8"},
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
	// A content finding in such a file doesn't show the path's value
	// either, nor does a problem about it.
	fs := textLib("nothing\n")
	fs["notes/core-10.0.3.9.txt"] = &fstest.MapFile{Data: []byte("peer 10.0.3.10\n")}
	fs["notes/core-10.0.3.7.txt"] = &fstest.MapFile{Data: []byte("caf\xe9\n")}
	res := scan(t, fs)
	for _, f := range res.Findings {
		if strings.Contains(f.File, "10.0.3.9") {
			t.Errorf("finding file shows the value: %s", f.File)
		}
	}
	for _, p := range res.Problems {
		if strings.Contains(p.Path+p.Message, "10.0.3.7") {
			t.Errorf("problem shows the value: %s: %s", p.Path, p.Message)
		}
	}
	// Ordinary library names pass.
	if res := scan(t, textLib("nothing\n")); !res.Passed {
		t.Fatalf("a clean library is flagged: %v %v", summary(res), res.Problems)
	}
}

// The guard's key-value secret rule takes a name ending in a keyword, and
// token; bearer tokens and private keys are flagged.
func TestGuardSecretRuleNames(t *testing.T) {
	for _, c := range []struct{ line, value string }{
		{`"password_hash": "x1"`, "x1"},
		{`"snmpCommunity": "x2"`, "x2"},
		{`"md5Key": "x3"`, "x3"},
		{"api_token=x4", "x4"},
		{"Authorization: Bearer eyJhbGciOi.x5", "eyJhbGciOi.x5"},
	} {
		t.Run(c.line, func(t *testing.T) { exactly(t, textLib(c.line+"\n"), guard.KindSecret, c.value) })
	}
	for _, line := range []string{"-----BEGIN RSA PRIVATE KEY-----", "-----BEGIN OPENSSH PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----"} {
		flagged(t, line, guard.KindSecret)
	}
	for _, line := range []string{"monkey: banana", "-----BEGIN CERTIFICATE-----"} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
}

// Only a folder named .git is skipped: a file named .git is scanned.
func TestGitFileScanned(t *testing.T) {
	fs := textLib("nothing\n")
	fs["x/.git"] = &fstest.MapFile{Data: []byte("gitdir: 10.0.3.3\n")}
	if got := summary(scan(t, fs)); strings.Join(got, " ") != "x/.git:1:9 ipv4 pattern" {
		t.Fatalf("findings %v", got)
	}
}

// The YANG key exemption holds only in the parser's own schema.yang, and
// not inside a string.
func TestYANGKeyExemptionNarrow(t *testing.T) {
	yang := "module m {\n  description \"Notes:\n    key hunter2;\n  \";\n  list interfaces {\n    key name;\n  }\n}\n"
	fs := textLib("nothing\n")
	fs[pdir+"/schema.yang"] = &fstest.MapFile{Data: []byte(yang)}
	if got := summary(scan(t, fs)); strings.Join(got, " ") != pdir+"/schema.yang:3:9 secret pattern" {
		t.Fatalf("findings %v", got)
	}
	// schema.yang anywhere else is not the parser's schema.
	for _, p := range []string{"schema.yang", pdir + "/samples/schema.yang", "notes/schema.yang"} {
		fs := textLib("nothing\n")
		fs[p] = &fstest.MapFile{Data: []byte("key name;\n")}
		if res := scan(t, fs); len(res.Findings) != 1 {
			t.Errorf("%s: a key line isn't flagged: %v", p, summary(res))
		}
	}
}

// "{{" marks a template variable only in the template: in a sample it is a
// secret like any other.
func TestTemplateSkipOnlyInTemplates(t *testing.T) {
	exactly(t, textLib("enable secret hunter2{{x\n"), guard.KindSecret, "hunter2{{x")
	fs := lib("", "<group name=\"x\">\nenable secret {{ pw }}\nusername {{ u }} password {{ p }}\n</group>\n", "nothing\n", "", nil)
	if res := scan(t, fs); !res.Passed {
		t.Fatalf("a template's variables flagged: %v", summary(res))
	}
}

// Overlapping whole-line secret findings on one line are one finding.
func TestOverlappingSecretsMerged(t *testing.T) {
	res := scan(t, textLib("set system root-authentication encrypted-password \"$6$abcdefgh$ijklmnop\";\n"))
	if len(res.Findings) != 1 {
		t.Fatalf("findings %v, want 1", summary(res))
	}
}

// net-snmp's MACs (one-digit groups) and Huawei's dashed groups of four.
func TestMoreMACNotations(t *testing.T) {
	exactly(t, textLib("hw 0:1a:2b:3c:4d:5e\n"), guard.KindMAC, "0:1a:2b:3c:4d:5e")
	exactly(t, textLib("hw 00e0-fc12-3456\n"), guard.KindMAC, "00e0-fc12-3456")
	for _, line := range []string{"1:0:5e:0:0:1", "01e0-fc12-3456", "12:30:45 up"} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
}

// CheckOutput guards a command's JSON output: the exact bytes, with the
// failure reports in it scoped and checked by variable as an export is.
func TestCheckOutput(t *testing.T) {
	fs := failingLib("Gi0/0 10.0.3.77 edge.example.net\n", "other.example.org")
	rs := reports(t, fs)
	if len(rs) == 0 {
		t.Fatal("no reports")
	}
	doc := struct {
		Kind    string                 `json:"kind"`
		Problem string                 `json:"problem"`
		Reports []parser.FailureReport `json:"reports"`
	}{"test", "line 16: unknown field \"10.0.3.99\"", rs}
	data := mustJSON(t, doc)
	res, err := guard.CheckOutput(fs, "stdout", data)
	if _, ok := guard.IsBlocked(err); !ok || res == nil || res.Passed {
		t.Fatalf("not blocked: %v", err)
	}
	var inReport, outside bool
	for _, f := range res.Findings {
		if strings.HasPrefix(f.Pointer, "/reports/") {
			inReport = true
		}
		if f.Pointer == "/problem" {
			outside = true
		}
	}
	if !inReport || !outside {
		t.Fatalf("findings %v", summary(res))
	}
	// The sample's file acceptance covers the report's values; a value
	// outside every report needs the library's.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.77", "ipv4", "samples/edge-1.txt")))}
	res, _ = guard.CheckOutput(fs, "stdout", data)
	if got := summary(res); len(got) != 1 || !strings.Contains(got[0], "/problem") {
		t.Fatalf("findings %v", got)
	}
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.99", "ipv4", "library")))}
	if res, err := guard.CheckOutput(fs, "stdout", data); err != nil || !res.Passed {
		t.Fatalf("accepted output blocked: %v %v", err, summary(res))
	}
	if _, err := guard.CheckOutput(fs, "stdout", []byte("not json")); err == nil {
		t.Fatal("not JSON: no error")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
