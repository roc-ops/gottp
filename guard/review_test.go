package guard_test

// Regression tests for the review of the sample guard (#469). Some fixtures
// here hold public addresses on purpose: they prove the guard detects them.

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// exactly checks that the scan of fsys flags value as kind exactly: a
// library acceptance of that value and kind clears every finding of the
// kind.
func exactly(t *testing.T, fsys fstest.MapFS, kind, value string) {
	t.Helper()
	before := 0
	for _, f := range scan(t, fsys).Findings {
		if f.Kind == kind {
			before++
		}
	}
	if before == 0 {
		t.Errorf("no %s finding for %q", kind, value)
		return
	}
	withAcc := fstest.MapFS{}
	for k, v := range fsys {
		withAcc[k] = v
	}
	withAcc["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc(value, kind, "library")))}
	for _, f := range scan(t, withAcc).Findings {
		if f.Kind == kind {
			t.Errorf("the %s finding at %s:%d:%d (%s) isn't exactly %q", kind, f.File, f.Line, f.Column, f.Preview, value)
		}
	}
}

// Dotfiles and dot folders are scanned by the pattern layer; only .git is
// skipped.
func TestDotfilesScanned(t *testing.T) {
	fs := textLib("nothing\n")
	fs[pdir+"/samples/.raw-capture.txt"] = &fstest.MapFile{Data: []byte("hostname core-rtr-1 10.1.2.3\n")}
	fs[".notes"] = &fstest.MapFile{Data: []byte("core 10.9.9.9 secret hunter2\n")}
	fs[".hidden/dump.txt"] = &fstest.MapFile{Data: []byte("peer 10.4.4.4\n")}
	fs[".git/config"] = &fstest.MapFile{Data: []byte("url = 10.5.5.5\n")}
	res := scan(t, fs)
	want := []string{
		".hidden/dump.txt:1:6 ipv4 pattern",
		".notes:1:6 ipv4 pattern",
		".notes:1:22 secret pattern",
		pdir + "/samples/.raw-capture.txt:1:10 hostname pattern", // after the label "hostname" (#616)
		pdir + "/samples/.raw-capture.txt:1:21 ipv4 pattern",
	}
	if got := summary(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	exactly(t, fs, guard.KindSecret, "hunter2")
}

func utf16LE(s string, bom bool) []byte {
	var out []byte
	if bom {
		out = append(out, 0xff, 0xfe)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// A file that isn't UTF-8, or holds NUL, is a problem that blocks; a file
// with a UTF-16 byte order mark is decoded and scanned.
func TestNotUTF8Blocks(t *testing.T) {
	fs := textLib("nothing\n")
	fs["notes.txt"] = &fstest.MapFile{Data: utf16LE("ip 10.1.2.3\n", true)}
	res := scan(t, fs)
	if got := summary(res); strings.Join(got, " ") != "notes.txt:1:4 ipv4 pattern" {
		t.Fatalf("UTF-16LE with a BOM: %v %v", got, res.Problems)
	}
	exactly(t, fs, guard.KindIPv4, "10.1.2.3")
	be := []byte{0xfe, 0xff}
	for _, u := range utf16.Encode([]rune("ip 10.1.2.4\n")) {
		be = binary.BigEndian.AppendUint16(be, u)
	}
	fs["notes.txt"] = &fstest.MapFile{Data: be}
	if got := summary(scan(t, fs)); strings.Join(got, " ") != "notes.txt:1:4 ipv4 pattern" {
		t.Fatalf("UTF-16BE with a BOM: %v", got)
	}

	for name, data := range map[string][]byte{
		"UTF-16 without a BOM": utf16LE("ip 10.1.2.3\n", false),
		"Latin-1":              []byte("caf\xe9 10.1.2.3\n"),
		"NUL":                  []byte("ip\x0010.1.2.3\n"),
		"odd UTF-16":           append(utf16LE("ip 10.1.2.3\n", true), 'x'),
	} {
		fs := textLib("nothing\n")
		fs["notes.txt"] = &fstest.MapFile{Data: data}
		res := scan(t, fs)
		if res.Passed || len(res.Problems) != 1 || res.Problems[0].Path != "notes.txt" {
			t.Errorf("%s: passed=%v problems=%v", name, res.Passed, res.Problems)
		}
	}
}

// A rejected candidate doesn't hide the address after it: the exact
// address is flagged.
func TestPatternExactValues(t *testing.T) {
	for _, c := range []struct{ line, kind, value string }{
		{"address:2600:1f18::5", guard.KindIPv6, "2600:1f18::5"},
		{"ipv6:2600::1", guard.KindIPv6, "2600::1"},
		{"nexthop:fd00::1", guard.KindIPv6, "fd00::1"},
		{"ID:2600::1", guard.KindIPv6, "2600::1"},
		{"MAC:02:00:00:AA:BB:CC", guard.KindMAC, "02:00:00:AA:BB:CC"},
		{"mac:02:00:00:aa:bb:cc", guard.KindMAC, "02:00:00:aa:bb:cc"},
		{"hw:02:00:00:aa:bb:cc", guard.KindMAC, "02:00:00:aa:bb:cc"},
		{"a:02:00:00:aa:bb:cc", guard.KindMAC, "02:00:00:aa:bb:cc"},
		{"be:02:00:00:aa:bb:cc", guard.KindMAC, "02:00:00:aa:bb:cc"},
		{"64 bytes from 2600:1f18::5: icmp_seq=1", guard.KindIPv6, "2600:1f18::5"},
		{"neighbor 2600::1:", guard.KindIPv6, "2600::1"},
		{"2600::1: up", guard.KindIPv6, "2600::1"},
		{"Gi0/0:2600::1", guard.KindIPv6, "2600::1"},
		{"route 1:2:3:4:5:6:7:: up", guard.KindIPv6, "1:2:3:4:5:6:7::"},
		{"route ::2:3:4:5:6:7:8 up", guard.KindIPv6, "::2:3:4:5:6:7:8"},
		{"peer /2600::1", guard.KindIPv6, "2600::1"},
	} {
		t.Run(c.line, func(t *testing.T) {
			fs := textLib(c.line + "\n")
			res := scan(t, fs)
			if len(res.Findings) != 1 {
				t.Fatalf("findings %v, want one %s", summary(res), c.kind)
			}
			exactly(t, fs, c.kind, c.value)
		})
	}
}

// A context sample's input in a failure report is checked by variable,
// scoped to that sample; a template that can't parse a report's input is a
// problem that blocks.
func TestExportFieldLayerGaps(t *testing.T) {
	fs := lib("", "<group name=\"sys\">\nhostname {{ hostname }}\n</group>\n", "hostname edge.example.net\n", "", nil)
	ref := parser.ParserRef{Path: pdir}
	bad := []parser.FailureReport{{Kind: parser.KindFailureReport, FormatVersion: 1, Parser: ref, Sample: "edge-1",
		Input: "hostname core-rtr-1\n", Template: "<group name=\"x\">\nhostname {{ a | re(\"(\") }}\n</group>\n"}}
	_, res, err := guard.ExportFailureReports(fs, "r.json", bad)
	if _, ok := guard.IsBlocked(err); !ok || len(res.Problems) == 0 {
		t.Fatalf("a template that doesn't compile didn't block: %v", err)
	}
	for _, p := range res.Problems {
		if strings.Contains(p.Message, "core-rtr-1") {
			t.Errorf("problem echoes the input: %s", p.Message)
		}
	}

	ctx := []parser.FailureReport{{Kind: parser.KindFailureReport, FormatVersion: 1, Parser: ref, Sample: "edge-1",
		Input: "hostname edge.example.net\n", Template: string(fs[pdir+"/template.ttp"].Data),
		ContextSamples: []parser.ContextSample{{Name: "edge-2", Input: "hostname core-rtr-2\n"}}}}
	_, res, err = guard.ExportFailureReports(fs, "r.json", ctx)
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("a context sample's hostname didn't block: %v", err)
	}
	if got := strings.Join(summary(res), " "); !strings.HasSuffix(got, "hostname field sys.hostname /0/context_samples/0/input") || len(res.Findings) != 1 {
		t.Fatalf("findings %v", got)
	}
	// Accepting it for that context sample's file clears it; for the
	// report's own sample it doesn't.
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr-2", "hostname", "samples/edge-1.txt")))}
	if _, _, err := guard.ExportFailureReports(fs, "r.json", ctx); err == nil {
		t.Fatal("an acceptance of the report's sample covered the context sample")
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr-2", "hostname", "samples/edge-2.txt")))}
	if _, _, err := guard.ExportFailureReports(fs, "r.json", ctx); err != nil {
		t.Fatalf("an acceptance of the context sample didn't cover it: %v", err)
	}
}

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

// guard.yaml's free text is scanned (all but the accepted values), and a
// finding there can't be accepted away.
func TestGuardFileFreeTextScanned(t *testing.T) {
	fs := textLib("peer 10.9.9.9\n")
	a := acc("10.9.9.9", "ipv4", "library")
	a.Reason = "seen on core-rtr-1 at 10.9.9.9"
	b := acc("10.9.9.8", "ipv4", "library")
	b.AcceptedBy = "ops@corp-lab.zz"
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(a, b))}
	res := scan(t, fs)
	got := summary(res)
	want := []string{"guard.yaml:7:18 email pattern", "guard.yaml:12:35 ipv4 pattern"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), fs["guard.yaml"].Data)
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

// Keys of an approved output that a dynamic-path group made from captured
// values are checked by their variable, or flagged as secrets when the
// variable can't be told.
func TestDynamicPathKeys(t *testing.T) {
	tmpl := "<group name=\"devices.{{ hostname }}\">\nhostname {{ hostname }}\n mtu {{ mtu }}\n</group>\n"
	expected := `[{"devices": {"core-rtr-3": {"mtu": "1500"}}}]`
	res := scan(t, lib("", tmpl, "hostname core-rtr-3\n mtu 1500\n", expected, nil))
	var got []string
	for _, s := range summary(res) {
		if strings.Contains(s, "expected/") {
			got = append(got, s)
		}
	}
	// The pointer names the key, masked: it is the value.
	if strings.Join(got, " ") != pdir+"/expected/edge-1.json:1:15 hostname field devices.hostname /0/devices/"+guard.Preview("core-rtr-3") {
		t.Fatalf("findings %v", summary(res))
	}
	// A key under a variable that isn't sensitive passes.
	tmpl2 := "<group name=\"ports.{{ port }}\">\nport {{ port }} mtu {{ mtu }}\n</group>\n"
	res = scan(t, lib("", tmpl2, "port Gi0/0 mtu 1500\n", `[{"ports": {"Gi0/0": {"mtu": "1500"}}}]`, nil))
	if len(res.Findings) > 0 {
		t.Fatalf("a port name flagged: %v", summary(res))
	}
	// Two dynamic variables that can't be told apart: the strictest kind.
	tmpl3 := "<group name=\"{{ site }}.{{ hostname }}\">\nhost {{ hostname }} at {{ site }}\n</group>\n"
	res = scan(t, lib("sensitive:\n  hostname: none\n", tmpl3, "host core-rtr-4 at lab\n", `[{"lab": {"core-rtr-4": {}}}]`, nil))
	kinds := map[string]bool{}
	for _, f := range res.Findings {
		if strings.Contains(f.File, "expected/") {
			kinds[f.Kind+" "+f.Pointer] = true
		}
	}
	if !kinds["secret /0/"+guard.Preview("lab")] || !kinds["secret /0/"+guard.Preview("lab")+"/"+guard.Preview("core-rtr-4")] {
		t.Fatalf("unrecoverable dynamic keys not flagged as secret: %v", summary(res))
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
