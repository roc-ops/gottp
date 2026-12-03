package guard_test

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// Regression tests from the review of the anonymizer (slice 8). Fixtures
// are invented: RFC 1918 and ULA addresses, invented names, private-use AS
// numbers.

const reviewDir = "example-os/1-2-3-a/show-review"

// reviewLib is a library with one parser of the given template, manifest
// extra (appended to the manifest) and samples, approved.
func reviewLib(t *testing.T, tmpl, manifestExtra string, samples map[string]string) fstest.MapFS {
	t.Helper()
	var names []string
	for n := range samples {
		names = append(names, n)
	}
	f := fstest.MapFS{
		"library.yaml":               {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml":   {Data: []byte("platform: Example OS\n")},
		reviewDir + "/manifest.yaml": {Data: []byte(anonManifest("show-review", "show review", names...) + manifestExtra)},
		reviewDir + "/template.ttp":  {Data: []byte(tmpl)},
	}
	for n, text := range samples {
		f[reviewDir+"/samples/"+n+".txt"] = &fstest.MapFile{Data: []byte(text)}
	}
	approveAll(t, f)
	return f
}

func anonymizeWith(t *testing.T, key []byte, fsys fs.FS, paths ...string) *guard.AnonymizeResult {
	t.Helper()
	res, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: key, Paths: paths, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if err != nil {
		t.Fatalf("Anonymize: %v", err)
	}
	checkAnonymizeJSON(t, res)
	return res
}

func sampleAfter(t *testing.T, f fstest.MapFS, res *guard.AnonymizeResult, name string) string {
	t.Helper()
	if res.Refused {
		t.Fatalf("refused: %+v\n%+v", res.Failures, res.Report)
	}
	after := overlay(f, res.Files)
	if g := scan(t, after); !g.Passed {
		t.Fatalf("the guard blocks the anonymized library: %v", summary(g))
	}
	return string(after[reviewDir+"/samples/"+name+".txt"].Data)
}

// 1. Only well-known top-level domains are kept.
func TestReviewTLDLeak(t *testing.T) {
	an := newAnon(t)
	for _, tc := range []struct{ kind, v, tld string }{
		{guard.KindHostname, "rtr1.acmecorp", ".acmecorp"},
		{guard.KindHostname, "edge01.chicago", ".chicago"},
		{guard.KindHostname, "core.internal", ".internal"},
		{guard.KindDomain, "lab.local", ".local"},
		{guard.KindEmail, "bob@mail.acmecorp", ".acmecorp"},
		{guard.KindDescription, "uplink to rtr1.acmecorp", ".acmecorp"},
	} {
		if f := fake(t, an, tc.kind, tc.v); strings.HasSuffix(f, tc.tld) {
			t.Errorf("%s %q -> %q keeps %s", tc.kind, tc.v, f, tc.tld)
		}
	}
	for _, tc := range []struct{ v, tld string }{
		{"rtr1.acme.com", ".com"}, {"rtr1.acme.co.uk", ".uk"}, {"rtr1.acme.DE", ".DE"},
		{"lab.example", ".example"}, {"x.test", ".test"}, {"y.arpa", ".arpa"}, {"z.localhost", ".localhost"},
	} {
		if f := fake(t, an, guard.KindHostname, tc.v); !strings.HasSuffix(f, tc.tld) || f == tc.v {
			t.Errorf("%q -> %q: want %s kept", tc.v, f, tc.tld)
		}
	}
	kept := strings.Join(guard.KeptTLDs(), " ")
	for _, want := range []string{"com", "net", "org", "edu", "gov", "mil", "int", "arpa", "us", "de", "uk", "example", "test", "invalid", "localhost"} {
		if !strings.Contains(" "+kept+" ", " "+want+" ") {
			t.Errorf("%s isn't kept", want)
		}
	}
	for _, not := range []string{"zz", "local", "internal", "lan", "corp", "home"} {
		if strings.Contains(" "+kept+" ", " "+not+" ") {
			t.Errorf("%s is kept", not)
		}
	}
}

// 6. The text rule goes by shape, not kind.
func TestReviewTextRuleByShape(t *testing.T) {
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

// 2. Dense private addresses succeed for many keys: a fake equal to
// another real address is allowed, and one-digit octets may become two
// digits, so an address rarely maps to itself.
func TestReviewDenseAddresses(t *testing.T) {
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

// 3. Notations of one IPv6 address are one value; each fake is written in
// its original's notation.
func TestReviewIPv6Notations(t *testing.T) {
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

// 4. A short or all-digit value is replaced where it was found only.
func TestReviewShortValuesByPosition(t *testing.T) {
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

// 5. A value the guard flags glued to a word is replaced where the guard
// found it.
func TestReviewGluedAddresses(t *testing.T) {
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

// 10. net-snmp MAC groups never get a leading zero.
func TestReviewNetSNMPMAC(t *testing.T) {
	for k := 0; k < 200; k++ {
		key := sha256.Sum256([]byte(fmt.Sprintf("mac key %d", k)))
		an, err := guard.NewAnonymizer(key[:])
		if err != nil {
			t.Fatal(err)
		}
		v := "2:1a:b:3c:4d:5e"
		f := fake(t, an, guard.KindMAC, v)
		vg, fg := strings.Split(v, ":"), strings.Split(f, ":")
		for i := range vg {
			if len(vg[i]) != len(fg[i]) || (len(fg[i]) == 2 && fg[i][0] == '0') {
				t.Fatalf("%s -> %s: group %d", v, f, i)
			}
		}
	}
}

// OverlayFS is base with files written over it and added, as a valid
// read-only fs.FS.
func TestOverlayFS(t *testing.T) {
	base := fstest.MapFS{
		"a.txt":     {Data: []byte("old")},
		"d/b.txt":   {Data: []byte("b")},
		"d/e/c.txt": {Data: []byte("c")},
	}
	o := guard.OverlayFS(base, []parser.File{{Path: "a.txt", Data: []byte("new")}, {Path: "d/n.txt", Data: []byte("n")}, {Path: "x/y/z.txt", Data: []byte("z")}})
	if err := fstest.TestFS(o, "a.txt", "d/b.txt", "d/e/c.txt", "d/n.txt", "x/y/z.txt"); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.ReadFile(o, "a.txt"); string(data) != "new" {
		t.Fatalf("a.txt %q", data)
	}
	if data, _ := fs.ReadFile(base, "a.txt"); string(data) != "old" {
		t.Fatal("the base changed")
	}
}
