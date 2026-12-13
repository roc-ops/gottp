package guard_test

// Which values the anonymizer finds and replaces, and where. Fixtures are
// invented: RFC 1918 and ULA addresses, invented names, private-use AS
// numbers.

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// The text rule goes by shape, not kind.
func TestAnonymizeTextRuleByShape(t *testing.T) {
	an := newAnon(t)
	h := fake(t, an, guard.KindHostname, "rtr1.acme.zz")
	for _, kind := range []string{guard.KindDescription, guard.KindSerial, guard.KindDomain, guard.KindUsername} {
		if f := fake(t, an, kind, "rtr1.acme.zz"); f != h {
			t.Errorf("%s fake %q, hostname fake %q", kind, f, h)
		}
	}
	host := fake(t, an, guard.KindHostname, "rtr1.acmecorp")
	d := fake(t, an, guard.KindDescription, "to rtr1.acmecorp")
	if !strings.HasSuffix(d, " "+host) || len(d) != len("to rtr1.acmecorp") {
		t.Errorf("description %q doesn't hold the hostname's fake %q", d, host)
	}
}

// Dense private addresses succeed for many keys: a fake equal to
// another real address is allowed, and one-digit octets may become two
// digits, so an address rarely maps to itself.
func TestAnonymizeDenseAddresses(t *testing.T) {
	tmpl := "<group name=\"hosts*\">\nhost {{ name }} ip {{ ip | IP }}\n</group>\n"
	var dense strings.Builder
	n := 0
	for c := 0; c <= 3; c++ {
		for d := 1; d <= 20; d++ {
			n++
			fmt.Fprintf(&dense, "host h%d ip 192.168.%d.%d\n", n, c, d)
		}
	}
	small := "host a ip 10.0.0.1\nhost b ip 10.0.0.2\nhost c ip 10.0.1.1\nhost d ip 10.0.1.2\n"
	for _, text := range []string{dense.String(), small} {
		f := reviewLib(t, tmpl, "", map[string]string{"dense": text})
		for k := 0; k < 40; k++ {
			key := sha256.Sum256([]byte(fmt.Sprintf("review key %d", k)))
			res := anonymizeWith(t, key[:], f)
			if res.Refused {
				t.Fatalf("key %d refused: %+v", k, res.Failures)
			}
			after := sampleAfter(t, f, res, "dense")
			for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
				ip := line[strings.LastIndex(line, " ")+1:]
				if strings.Contains(after, " "+ip+"\n") && fakeOf(t, res, ip) != ip {
					// The address may stand there as another one's fake;
					// it must be that one's.
					found := false
					for _, m := range res.Mapping {
						if m.Fake == ip {
							found = true
						}
					}
					if !found {
						t.Fatalf("key %d: %s left in %s", k, ip, after)
					}
				}
			}
		}
	}
}

// Notations of one IPv6 address are one value; each fake is written in
// its original's notation.
func TestAnonymizeIPv6NotationsAreOneValue(t *testing.T) {
	tmpl := "<group name=\"hosts*\">\nhost {{ name }} ip {{ ip | IPV6 }}\n</group>\n"
	f := reviewLib(t, tmpl, "", map[string]string{"v6": "host a ip fd12:3456::1\nhost b ip fd12:3456:0:0:0:0:0:1\n"})
	res := anonymizeWith(t, testKey, f)
	after := sampleAfter(t, f, res, "v6")
	lines := strings.Split(strings.TrimSpace(after), "\n")
	a := lines[0][strings.LastIndex(lines[0], " ")+1:]
	b := lines[1][strings.LastIndex(lines[1], " ")+1:]
	if netip.MustParseAddr(a) != netip.MustParseAddr(b) {
		t.Fatalf("one address, two fakes: %s %s", a, b)
	}
	if strings.Count(b, ":") != 7 || strings.Contains(b, "::") {
		t.Fatalf("the full notation wasn't kept: %s", b)
	}
}

// A short or all-digit value is replaced where it was found only.
func TestAnonymizeShortValuesByPosition(t *testing.T) {
	tmpl := "<group name=\"peers*\">\nneighbor {{ peer }} remote-as {{ remote_as | DIGIT }} mtu {{ mtu | DIGIT }} port {{ port }}\n</group>\n"
	text := "neighbor alpha remote-as 7 mtu 7 port Gi0/7\n"
	f := reviewLib(t, tmpl, "", map[string]string{"bgp": text})
	res := anonymizeWith(t, testKey, f)
	after := sampleAfter(t, f, res, "bgp")
	as := fakeOf(t, res, "7")
	if want := "neighbor alpha remote-as " + as + " mtu 7 port Gi0/7\n"; after != want {
		t.Fatalf("got %q, want %q", after, want)
	}
	out := string(overlay(f, res.Files)[reviewDir+"/expected/bgp.json"].Data)
	if !strings.Contains(out, `"mtu": "7"`) || !strings.Contains(out, `"remote_as": "`+as+`"`) {
		t.Fatalf("approved output %s", out)
	}
}

// A value the guard flags glued to a word is replaced where the guard
// found it.
func TestAnonymizeGluedAddresses(t *testing.T) {
	tmpl := "<group name=\"lines*\">\npeer {{ addr }} up\n</group>\n"
	for _, text := range []string{"peer ip10.0.3.77 up\n", "peer 10.0.3.77x up\n"} {
		f := reviewLib(t, tmpl, "", map[string]string{"glued": text})
		if g := scan(t, f, reviewDir+"/samples/glued.txt"); g.Passed {
			t.Fatalf("%q: the guard doesn't flag it", text)
		}
		res := anonymizeWith(t, testKey, f)
		after := sampleAfter(t, f, res, "glued")
		if strings.Contains(after, "10.0.3.77") || !strings.Contains(after, fakeOf(t, res, "10.0.3.77")) {
			t.Fatalf("%q -> %q", text, after)
		}
	}
}

// The sixth review: a standalone copy of a replaced value in another case
// is replaced, in its case pattern; a host name glued to other letters or
// digits is still refused.
func TestAnonymizeReplacesCaseVariantsAndRefusesGluedHostNames(t *testing.T) {
	for _, c := range []struct {
		note    string
		refused bool
	}{
		{"CORE-RTR1", false}, {"Core-Rtr1", false}, {"core-rtr1x", true}, {"xcore-rtr1", true}, {"CORE-RTR1X", true},
	} {
		f := anonLib(t, nil)
		f[anonDir+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/5 host core-rtr1 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e as 65001\nnote " + c.note + "\n")}
		f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(anonTmpl + "<group name=\"notes\">\nnote {{ text }}\n</group>\n")}
		delete(f, anonDir+"/expected/edge-1.json")
		delete(f, anonDir+"/expected/edge-2.json")
		approveAll(t, f)
		res := anonymize(t, f)
		if !c.refused {
			if res.Refused {
				t.Fatalf("%s: refused: %+v", c.note, res.Failures)
			}
			after := overlay(f, res.Files)
			if g := scan(t, after); !g.Passed {
				t.Fatalf("%s: the guard blocks: %v", c.note, summary(g))
			}
			fake := fakeOf(t, res, "core-rtr1")
			want := fake
			if c.note == "CORE-RTR1" {
				want = strings.ToUpper(fake)
			}
			for _, p := range []string{anonDir + "/samples/edge-2.txt", anonDir + "/expected/edge-2.json"} {
				got := string(after[p].Data)
				if strings.Contains(strings.ToLower(got), "core-rtr1") {
					t.Errorf("%s: %s holds the host name:\n%s", c.note, p, got)
				}
				if !strings.Contains(got, want) {
					t.Errorf("%s: %s doesn't hold %q:\n%s", c.note, p, want, got)
				}
			}
			continue
		}
		if !res.Refused {
			t.Fatalf("%s: not refused", c.note)
		}
		var paths []string
		for _, fl := range res.Failures {
			if fl.Check != guard.CheckLeftover {
				t.Errorf("%s: failure %+v", c.note, fl)
			}
			paths = append(paths, fl.Path)
		}
		if want := []string{anonDir + "/expected/edge-2.json", anonDir + "/samples/edge-2.txt"}; !reflect.DeepEqual(sortedCopy(paths), want) {
			t.Errorf("%s: failure paths %v, want %v", c.note, paths, want)
		}
	}
}

// Version evidence holding the sample's host name in capitals is
// anonymized; glued to a letter, it is refused.
func TestAnonymizeCaseVariantAndGluedEvidence(t *testing.T) {
	for _, ev := range []string{"CORE-RTR1 uptime is 3 days\n", "core-rtr1x uptime is 3 days\n"} {
		f := anonLib(t, map[string]string{
			anonDir + "/evidence/edge-1.txt": ev,
			anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"),
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1),
		})
		res := anonymize(t, f)
		if strings.HasPrefix(ev, "CORE") {
			if res.Refused {
				t.Fatalf("%q: refused: %+v", ev, res.Failures)
			}
			got := string(overlay(f, res.Files)[anonDir+"/evidence/edge-1.txt"].Data)
			if want := strings.ToUpper(fakeOf(t, res, "core-rtr1")) + " uptime is 3 days\n"; got != want {
				t.Fatalf("evidence %q, want %q", got, want)
			}
			continue
		}
		if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckLeftover || res.Failures[0].Path != anonDir+"/evidence/edge-1.txt" {
			t.Fatalf("%q: failures %+v", ev, res.Failures)
		}
	}
}

// A username or description is often an everyday word: its glued copies
// aren't leftovers, and a standalone copy in another case is replaced.
func TestAnonymizeUsernameAndDescriptionWords(t *testing.T) {
	t.Run("username admin", func(t *testing.T) {
		f := evidenceLib(t, "<group name=\"users*\">\nusername {{ username }} privilege {{ level | DIGIT }}\n</group>\n",
			"username admin privilege 15\n", "Gi0/1 is administratively down\n")
		res := anonymizeWith(t, testKey, f)
		if res.Refused {
			t.Fatalf("refused: %+v", res.Failures)
		}
		after := overlay(f, res.Files)
		if g := scan(t, after); !g.Passed {
			t.Fatalf("the guard blocks: %v", summary(g))
		}
		if got := string(after[reviewDir+"/evidence/edge-1.txt"].Data); got != "Gi0/1 is administratively down\n" {
			t.Fatalf("evidence %q", got)
		}
		if strings.Contains(string(after[reviewDir+"/samples/edge-1.txt"].Data), "admin ") {
			t.Fatalf("the username stayed: %s", after[reviewDir+"/samples/edge-1.txt"].Data)
		}
	})
	t.Run("description Management", func(t *testing.T) {
		f := evidenceLib(t, "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} description {{ description }}\n</group>\n",
			"interface Gi0/0 description Management\n", "vrf management\n")
		res := anonymizeWith(t, testKey, f)
		if res.Refused {
			t.Fatalf("refused: %+v", res.Failures)
		}
		after := overlay(f, res.Files)
		if g := scan(t, after); !g.Passed {
			t.Fatalf("the guard blocks: %v", summary(g))
		}
		fake := fakeOf(t, res, "Management")
		if got, want := string(after[reviewDir+"/evidence/edge-1.txt"].Data), "vrf "+strings.ToLower(fake)+"\n"; got != want {
			t.Fatalf("evidence %q, want %q", got, want)
		}
	})
}

// A host name glued into a longer word is refused, and the advice says to
// accept a common word in guard.yaml; accepting it lets the run through.
func TestAnonymizeGluedCommonWordAdvice(t *testing.T) {
	tmpl := "<group name=\"system\">\nhostname {{ hostname }}\n</group>\n"
	f := evidenceLib(t, tmpl, "hostname Router\n", "routerboot 6.1\n")
	res := anonymizeWith(t, testKey, f)
	if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckLeftover || res.Failures[0].Path != reviewDir+"/evidence/edge-1.txt" {
		t.Fatalf("failures %+v", res.Failures)
	}
	msg := res.Failures[0].Message
	if !strings.Contains(msg, "accept the value in guard.yaml") || strings.Contains(msg, "Router\"") {
		t.Fatalf("message %q", msg)
	}
	f[reviewDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: Router\n    kind: hostname\n    scope: parser\n    reason: a common word\n    accepted_by: Example Person\n    accepted_at: \"2026-12-01T09:00:00Z\"\n")}
	if res := anonymizeWith(t, testKey, f); res.Refused {
		t.Fatalf("refused with the value accepted: %+v", res.Failures)
	}
}

// ValuesFrom: a sample left out of the run still supplies its values, so a
// copy of them in another sample's files is replaced; the source sample's
// own files aren't rewritten.
func TestAnonymizeValuesFrom(t *testing.T) {
	f := reviewLib(t, "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname }}\n</group>\n<group name=\"notes\">\nnote {{ text | ORPHRASE }}\n</group>\n", "", map[string]string{
		"edge-1": "interface Gi0/0 host core-rtr1\n",
		"edge-2": "interface Gi0/1 host lab-sw5\nnote uplink core-rtr1\n",
	})
	edge1, edge2 := reviewDir+"/samples/edge-1.txt", reviewDir+"/samples/edge-2.txt"
	without := anonymizeWith(t, testKey, f, edge2)
	if got := string(overlay(f, without.Files)[edge2].Data); !strings.Contains(got, "core-rtr1") {
		t.Fatalf("without ValuesFrom the note is expected to keep the value (the test's premise): %s", got)
	}
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, Paths: []string{edge2}, ValuesFrom: []string{edge1}, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	if got := string(after[edge2].Data); strings.Contains(strings.ToLower(got), "core-rtr1") || !strings.Contains(got, fakeOf(t, res, "core-rtr1")) {
		t.Fatalf("edge-2 %q", got)
	}
	for _, file := range res.Files {
		if strings.Contains(file.Path, "edge-1") {
			t.Fatalf("the source sample was rewritten: %s", file.Path)
		}
	}
	if !reflect.DeepEqual(res.Samples, []guard.AnonymizedSample{{Parser: reviewDir, Sample: "edge-2", Replaced: res.Samples[0].Replaced}}) {
		t.Fatalf("samples %+v", res.Samples)
	}
	// A ValuesFrom path that names nothing is an error.
	if _, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, Paths: []string{edge2}, ValuesFrom: []string{"nope"}, By: "Test Person", At: "2026-12-02T10:00:00Z"}); err == nil {
		t.Fatal("no error for a missing ValuesFrom path")
	}
}

// HoldsCopy is the leftover rule.
func TestHoldsCopy(t *testing.T) {
	for _, c := range []struct {
		text, kind, value string
		want              bool
	}{
		{"uplink CORE-RTR1 up", guard.KindHostname, "core-rtr1", true},
		{"uplink core-rtr1x up", guard.KindHostname, "core-rtr1", true},
		{"Gi0/1 is administratively down", guard.KindUsername, "admin", false},
		{"user ADMIN", guard.KindUsername, "admin", true},
		{"vrf management", guard.KindDescription, "Management", true},
		{"mtu 7", guard.KindASN, "7", false},
	} {
		if got := guard.HoldsCopy(c.text, c.kind, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, %s, %q) = %v", c.text, c.kind, c.value, got)
		}
	}
}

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

// A caller's value (AnonymizeOptions.Values) a guard.yaml accepts for the
// file it was found in is not a value: it is left as it is.
func TestAnonymizeValuesAccepted(t *testing.T) {
	const other = "example-os/1-2-3-a/show-model/samples/model-1.txt"
	fsys := hostFQDNLib("1.2(3)A qz-rtr7 uptime\n")
	fsys["guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: qz-rtr7\n    kind: hostname\n    scope: " + other + "\n    reason: lab name\n    accepted_by: Example Person\n    accepted_at: \"2026-12-03T00:00:00Z\"\n")}
	opts := func() *guard.AnonymizeOptions {
		return &guard.AnonymizeOptions{Key: make([]byte, 32), By: "t", At: "2026-12-03T00:00:00Z",
			Values: []guard.PlacedValue{{Kind: guard.KindHostname, Value: "qz-rtr7", File: other}}}
	}
	res, err := guard.Anonymize(fsys, opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	for _, m := range res.Mapping {
		if m.Original == "qz-rtr7" {
			t.Errorf("an accepted value is replaced: %+v", m)
		}
	}
	// Not accepted for its own file: it is replaced.
	fsys["guard.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(string(fsys["guard.yaml"].Data), other, "example-os/1-2-3-a/show-model/samples/model-2.txt", 1))}
	res, err = guard.Anonymize(fsys, opts())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range res.Mapping {
		found = found || m.Original == "qz-rtr7"
	}
	if res.Refused || !found {
		t.Errorf("an unaccepted value isn't replaced: refused %v, mapping %+v", res.Refused, res.Mapping)
	}
}
