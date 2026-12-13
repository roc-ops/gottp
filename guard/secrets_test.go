package guard_test

// Some fixtures here hold public addresses on purpose: they prove the guard
// detects them (#469).

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// The guard's own secret rule: a password, secret, community, key or psk
// after ":" or "=", in any case.
func TestGuardSecretRule(t *testing.T) {
	for _, c := range []struct{ line, value string }{
		{"Password: hunter2xyz", "hunter2xyz"},
		{"PASSWORD hunter2", "hunter2"},
		{`"password": "hunter2"`, "hunter2"},
		{`{"psk":"wifi-key-77",`, "wifi-key-77"},
		{"Community=c0mmunity9", "c0mmunity9"},
		{"pre_shared_key = abc123def", "abc123def"},
	} {
		t.Run(c.line, func(t *testing.T) {
			fs := textLib(c.line + "\n")
			exactly(t, fs, guard.KindSecret, c.value)
		})
	}
	for _, line := range []string{"monkey: banana", "password: {{ pw }}"} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
}

// Every secret on a line is reported, not only the first rule group's.
func TestEverySecretOnALine(t *testing.T) {
	line := "ip ftp password 7 ftpS3cret enable secret 5 en4bleS3cret"
	fs := textLib(line + "\n")
	res := scan(t, fs)
	if n := len(res.Findings); n != 2 {
		t.Fatalf("findings %v, want 2", summary(res))
	}
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("ftpS3cret", "secret", "library"), acc("en4bleS3cret", "secret", "library")))}
	if res := scan(t, fs); !res.Passed {
		t.Fatalf("left %v", summary(res))
	}
}

// A YANG list's key statement in schema.yang is not a secret line; the same
// text in a sample is.
func TestYANGKeyIsNotASecret(t *testing.T) {
	yang := "module m {\n  list interfaces {\n    key name;\n    key \"name unit\";\n    leaf name { type string; }\n  }\n}\n"
	fs := textLib("nothing\n")
	fs[pdir+"/schema.yang"] = &fstest.MapFile{Data: []byte(yang)}
	for _, f := range scan(t, fs).Findings {
		if f.File == pdir+"/schema.yang" {
			t.Errorf("schema.yang flagged: %v", f)
		}
	}
	if res := scan(t, textLib("key name;\n")); len(res.Findings) != 1 {
		t.Errorf("a key line in a sample isn't flagged: %v", summary(res))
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

// Overlapping whole-line secret findings on one line are one finding.
func TestOverlappingSecretsMerged(t *testing.T) {
	res := scan(t, textLib("set system root-authentication encrypted-password \"$6$abcdefgh$ijklmnop\";\n"))
	if len(res.Findings) != 1 {
		t.Fatalf("findings %v, want 1", summary(res))
	}
}
