package guard_test

// Some fixtures here hold public addresses on purpose: they prove the guard
// detects them (#469).

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// A secret's preview is a fixed mask: no length, no leading characters.
// Other kinds keep their preview.
func TestSecretPreviewFixedMask(t *testing.T) {
	sample := "snmp-server community x RO\nsnmp-server community averyveryverylongcommunity RO\npeer 10.1.2.3\n"
	tmpl := "<group name=\"auth\">\nlogin password {{ password }}\n</group>\n"
	res := scan(t, lib("", tmpl, sample+"login password zz-top-secret-9\n", "", nil))
	secrets := 0
	for _, f := range res.Findings {
		if f.Kind == guard.KindSecret {
			secrets++
			if f.Preview != guard.SecretMask {
				t.Errorf("secret preview %q, want %q", f.Preview, guard.SecretMask)
			}
		} else if f.Preview != guard.Preview("10.1.2.3") {
			t.Errorf("%s preview %q changed", f.Kind, f.Preview)
		}
	}
	if secrets < 3 {
		t.Fatalf("want 3 secrets, have %v", summary(res))
	}
	if guard.PreviewKind(guard.KindSecret, "••") == "••" || strings.Contains(guard.PreviewKind(guard.KindSecret, "•"), "•") {
		t.Fatal("a secret of bullets is in its mask")
	}
	if guard.PreviewKind(guard.KindIPv4, "10.1.2.3") != guard.Preview("10.1.2.3") {
		t.Fatal("PreviewKind changed a non-secret preview")
	}
}

// fmt never prints a finding's value, whatever the verb, nor a result's or
// a Blocked error's.
func TestFmtNeverPrintsTheValue(t *testing.T) {
	const value = "10.123.45.67"
	fs := textLib("peer " + value + "\n")
	res := scan(t, fs)
	if len(res.Findings) != 1 {
		t.Fatalf("findings %v", summary(res))
	}
	f := res.Findings[0]
	b := &guard.Blocked{Result: res}
	for _, s := range []string{
		fmt.Sprintf("%v %+v %#v", f, f, f),
		fmt.Sprintf("%v %+v %#v", &f, &f, &f),
		fmt.Sprintf("%v %+v %#v", res, res, res),
		fmt.Sprintf("%v %+v %#v", *res, *res, *res),
		fmt.Sprintf("%v %+v %#v", res.Findings, res.Findings, res.Findings),
		fmt.Sprintf("%v %+v %#v %s", b, b, b, b),
		fmt.Sprintf("%v %+v %#v", *b, *b, *b),
		fmt.Sprint(f, res, b), fmt.Sprintln(f, res, b),
	} {
		if strings.Contains(s, value) {
			t.Fatalf("fmt printed the value: %s", s)
		}
	}
	if !strings.Contains(f.String(), f.Preview) || !strings.Contains(f.String(), "ipv4") {
		t.Fatalf("String() = %q", f.String())
	}
}

// Problem messages mask the values they quote.
func TestProblemsMaskQuotedValues(t *testing.T) {
	fs := lib("sensitive: {hostname: core-rtr-1.corp.acme.net}\n", interfacesTemplate, interfacesSample, "", nil)
	res := scan(t, fs)
	if len(res.Problems) == 0 {
		t.Fatal("a broken manifest is no problem")
	}
	fs = lib("", "<group name=\"x\">\n{{ a | re(\"core-rtr-1(\") }}\n</group>\n", "text\n", "", nil)
	res2 := scan(t, fs)
	fs = textLib("nothing\n")
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: core-rtr-1.corp\n")}
	res3 := scan(t, fs)
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: x\n    kind: core-rtr-1.corp\n    scope: library\n    reason: r\n    accepted_by: A\n    accepted_at: 2026-12-02T10:00:00Z\n")}
	res4 := scan(t, fs)
	for _, r := range []*guard.Result{res, res2, res3, res4} {
		if len(r.Problems) == 0 {
			t.Errorf("no problem")
		}
		for _, p := range r.Problems {
			if strings.Contains(p.Message, "core-rtr-1") {
				t.Errorf("problem echoes the value: %s", p.Message)
			}
		}
	}
}
