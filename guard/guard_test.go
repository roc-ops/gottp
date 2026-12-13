package guard_test

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

const pdir = "example-os/1-2-3-a/show-interfaces"

// lib returns a library holding one parser whose sample, approved output
// and template are given; extra files are added as they are.
func lib(manifestExtra, template, sample, expected string, extra map[string]string) fstest.MapFS {
	fs := fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: lab\n")},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
		pdir + "/manifest.yaml": {Data: []byte(`format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces
command_stem: show-interfaces
provenance:
  generator: human
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: asserted
` + manifestExtra)},
		pdir + "/template.ttp":       {Data: []byte(template)},
		pdir + "/samples/edge-1.txt": {Data: []byte(sample)},
	}
	if expected != "" {
		fs[pdir+"/expected/edge-1.json"] = &fstest.MapFile{Data: []byte(expected)}
	}
	for k, v := range extra {
		fs[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return fs
}

// textLib is a library whose sample is text no template line matters for:
// a template with one catch-everything-free group, used for pattern tests.
func textLib(sample string) fstest.MapFS {
	return lib("", "<group name=\"x\">\nnever {{ matches }}\n</group>\n", sample, "", nil)
}

func scan(t *testing.T, fsys fstest.MapFS, paths ...string) *guard.Result {
	t.Helper()
	res, err := guard.Scan(fsys, &guard.Options{Paths: paths})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	checkGuardJSON(t, res)
	return res
}

// summary lists findings as "file:line:col kind layer [variable]".
func summary(res *guard.Result) []string {
	var out []string
	for _, f := range res.Findings {
		s := fmt.Sprintf("%s:%d:%d %s %s", f.File, f.Line, f.Column, f.Kind, f.Layer)
		if f.Variable != "" {
			s += " " + f.Variable
		}
		if f.Pointer != "" {
			s += " " + f.Pointer
		}
		out = append(out, s)
	}
	return out
}

func kindsIn(res *guard.Result) []string {
	var out []string
	for _, f := range res.Findings {
		out = append(out, f.Kind)
	}
	return out
}

// Each pattern kind is found, with its line and column, including an
// address right after a rejected candidate ("ID:2600::1", a MAC after a
// label, an address with a trailing ":"). Fixtures use 10.x, fd00::/8 and
// locally administered MACs, except where the case needs a public address.
// TestPatternExactValues checks each value found is exactly the address.
func TestPatternKindsDetected(t *testing.T) {
	sample := strings.Join([]string{
		"peer 10.1.2.3 up",
		"addr fd00::7",
		"mac 02:00:00:aa:bb:01",
		"mac 02-00-00-aa-bb-02",
		"mac 0200.00aa.bb03",
		"contact noc@corp-lab.zz",
		"snmp-server community s3cr3tcomm RO",
		"username admin password 7 0822455D0A16",
		"address:2600:1f18::5",
		"ipv6:2600::1",
		"nexthop:fd00::1",
		"ID:2600::1",
		"MAC:02:00:00:AA:BB:CC",
		"mac:02:00:00:aa:bb:cc",
		"hw:02:00:00:aa:bb:cc",
		"a:02:00:00:aa:bb:cc",
		"be:02:00:00:aa:bb:cc",
		"64 bytes from 2600:1f18::5: icmp_seq=1",
		"neighbor 2600::1:",
		"2600::1: up",
		"Gi0/0:2600::1",
		"",
	}, "\n")
	res := scan(t, textLib(sample))
	want := []string{
		pdir + "/samples/edge-1.txt:1:6 ipv4 pattern",
		pdir + "/samples/edge-1.txt:2:6 ipv6 pattern",
		pdir + "/samples/edge-1.txt:3:5 mac pattern",
		pdir + "/samples/edge-1.txt:4:5 mac pattern",
		pdir + "/samples/edge-1.txt:5:5 mac pattern",
		pdir + "/samples/edge-1.txt:6:9 email pattern",
		pdir + "/samples/edge-1.txt:7:23 secret pattern",
		pdir + "/samples/edge-1.txt:8:10 username pattern", // after the label "username" (#616)
		pdir + "/samples/edge-1.txt:8:27 secret pattern",
		pdir + "/samples/edge-1.txt:9:9 ipv6 pattern",
		pdir + "/samples/edge-1.txt:10:6 ipv6 pattern",
		pdir + "/samples/edge-1.txt:11:9 ipv6 pattern",
		pdir + "/samples/edge-1.txt:12:4 ipv6 pattern",
		pdir + "/samples/edge-1.txt:13:5 mac pattern",
		pdir + "/samples/edge-1.txt:14:5 mac pattern",
		pdir + "/samples/edge-1.txt:15:4 mac pattern",
		pdir + "/samples/edge-1.txt:16:3 mac pattern",
		pdir + "/samples/edge-1.txt:17:4 mac pattern",
		pdir + "/samples/edge-1.txt:18:15 ipv6 pattern",
		pdir + "/samples/edge-1.txt:19:10 ipv6 pattern",
		pdir + "/samples/edge-1.txt:20:1 ipv6 pattern",
		pdir + "/samples/edge-1.txt:21:7 ipv6 pattern",
	}
	if got := summary(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if res.Passed {
		t.Fatal("a scan with findings passed")
	}
}

// The never-flagged addresses aren't findings, and their near misses are.
func TestExclusionsAndNearMisses(t *testing.T) {
	for _, c := range []struct {
		name, value string
		flagged     bool
	}{
		{"TEST-NET-1", "192.0.2.1", false},
		{"TEST-NET-1 near miss", "192.0.3.1", true},
		{"TEST-NET-2", "198.51.100.200", false},
		{"TEST-NET-2 near miss", "198.51.101.1", true},
		{"TEST-NET-3", "203.0.113.9", false},
		{"TEST-NET-3 near miss", "203.0.114.9", true},
		{"loopback", "127.0.0.1", false},
		{"loopback /8", "127.12.0.9", false},
		{"loopback near miss", "128.0.0.2", true},
		{"unspecified", "0.0.0.0", false},
		{"mask", "255.255.255.0", false},
		{"mask /1", "128.0.0.0", false},
		{"host mask", "255.255.255.255", false},
		{"wildcard mask", "0.0.0.255", false},
		{"wildcard /30", "0.0.0.3", false},
		{"non-contiguous mask", "255.0.255.0", true},
		{"link-local", "169.254.10.1", false},
		{"link-local near miss", "169.253.10.1", true},
		{"multicast", "224.0.0.5", false},
		{"multicast top", "239.255.255.250", false},
		{"multicast near miss", "240.0.0.1", true},
		{"private", "10.1.2.3", true},
		{"v6 documentation", "2001:db8:1::1", false},
		{"v6 documentation 3fff", "3fff:1::1", false},
		{"v6 documentation near miss", "2001:db9::1", true},
		{"v6 unspecified", "::", false},
		{"v6 loopback", "::1", false},
		{"v6 loopback near miss", "::2", true},
		{"v6 link-local", "fe80::1", false},
		{"v6 link-local near miss", "fec0::1", true},
		{"v6 multicast", "ff02::1", false},
		{"v6 multicast near miss", "fe00::1", true},
		{"v4-mapped documentation", "::ffff:192.0.2.1", false},
		{"v4-mapped near miss", "::ffff:192.0.3.1", true},
		{"MAC documentation", "00:00:5e:00:53:01", false},
		{"MAC documentation near miss", "00:00:5e:00:54:01", true},
		{"MAC multicast", "01:00:5e:00:00:01", false},
		{"MAC broadcast", "ff:ff:ff:ff:ff:ff", false},
		{"MAC zero", "0000.0000.0000", false},
		{"MAC locally administered", "02:00:00:00:00:01", true},
		{"email documentation", "ops@example.com", false},
		{"email documentation subdomain", "ops@lab.example.org", false},
		{"email .test", "ops@noc.test", false},
		{"email near miss", "ops@noc.test.zz", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := scan(t, textLib("value "+c.value+" end\n"))
			if got := len(res.Findings) > 0; got != c.flagged {
				t.Fatalf("%s flagged = %v, want %v (%v)", c.value, got, c.flagged, summary(res))
			}
		})
	}
}

// Text that only looks like an address isn't one.
func TestNotAddresses(t *testing.T) {
	for _, line := range []string{
		"version 15.2.4.5.6",
		"uptime 10:20:30",
		"ratio 300.1.1.1",
		"std::string",
		"slot 1/0/1",
		"{{ ip | IP }} {{ mac | MAC }}",
	} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q: %v", line, summary(res))
		}
	}
}

// The secret-line rules (ported from Netconan) find the secret, not the
// keyword, and skip what Netconan skips.
func TestSecretRules(t *testing.T) {
	for _, c := range []struct {
		line   string
		values []string
	}{
		{"enable secret 5 $1$abcd$EFGHijklMNOP", []string{"$1$abcd$EFGHijklMNOP"}},
		{"snmp-server community  s3cr3tcomm   RO", []string{"s3cr3tcomm"}},
		{"tacacs-server host 192.0.2.1 key 7 0822455D0A16", []string{"0822455D0A16"}},
		{"isis password hunter22 level-2", []string{"hunter22"}},
		{"ip ospf message-digest-key 1 md5 7 0822455D0A16", []string{"0822455D0A16"}},
		{"snmp-server user ops grp v3 auth sha authpass99 priv aes 128 privpass99", []string{"authpass99", "privpass99"}},
		{"set community s3cr3tcomm", []string{"s3cr3tcomm"}},
		{`  authentication-key "$9$abc.def";`, []string{"$9$abc.def"}},
		{"key-hash sha256 abcdef0123", []string{"abcdef0123"}},
		{"cable shared-secret 0 topsecret", []string{"cable shared-secret 0 topsecret"}},
	} {
		res := scan(t, textLib(c.line+"\n"))
		var secrets []guard.Finding
		for _, f := range res.Findings {
			if f.Kind == guard.KindSecret {
				secrets = append(secrets, f)
			}
		}
		if len(secrets) == 0 {
			t.Errorf("%q: no secret found", c.line)
			continue
		}
		// The secret is found where it is: accepting its value clears it.
		accepted := textLib(c.line + "\n")
		var as []guard.Acceptance
		for _, v := range c.values {
			as = append(as, acc(v, "secret", "samples/edge-1.txt"))
		}
		accepted[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(as...))}
		for _, f := range scan(t, accepted).Findings {
			if f.Kind == guard.KindSecret {
				t.Errorf("%q: values %q aren't the secrets found (%s)", c.line, c.values, f.Preview)
			}
		}
	}
	for _, line := range []string{
		"set community 65000:100",               // a BGP community
		"set community no-export",               // well known
		"set community 100 additive",            // additive
		"username {{ user }} password {{ pw }}", // a template
		"key 10",                                // too short
	} {
		if res := scan(t, textLib(line+"\n")); len(res.Findings) > 0 {
			t.Errorf("%q flagged: %v", line, summary(res))
		}
	}
}

const interfacesTemplate = `<group name="interfaces*">
interface {{ name | re("Gi\\S+") }}
 description {{ description | ORPHRASE }}
 hostname {{ peer_host | WORD }}
 serial {{ serial_no | WORD }}
 mtu {{ mtu | DIGIT }}
</group>
`

const interfacesSample = `interface Gi0/0
 description uplink to core-7
 hostname rtr-north-2
 serial FOC1234X5Y
 mtu 1500
`

// The field layer flags the default names in samples and approved outputs,
// and the manifest's sensitive map adds and removes tags.
func TestFieldLayerAndSensitiveTags(t *testing.T) {
	expected := `[{"interfaces": [{"description": "uplink to core-7", "mtu": "1500", "name": "Gi0/0", "peer_host": "rtr-north-2", "serial_no": "FOC1234X5Y"}]}]`
	res := scan(t, lib("", interfacesTemplate, interfacesSample, expected, nil))
	want := []string{
		pdir + "/expected/edge-1.json:1:34 description field interfaces.description /0/interfaces/0/description",
		pdir + "/expected/edge-1.json:1:127 serial field interfaces.serial_no /0/interfaces/0/serial_no",
		pdir + "/samples/edge-1.txt:2:14 description field interfaces.description",
		// Not captured under a sensitive name, but after the label
		// "hostname" (#616).
		pdir + "/samples/edge-1.txt:3:11 hostname pattern",
		pdir + "/samples/edge-1.txt:4:9 serial field interfaces.serial_no",
	}
	if got := summary(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("defaults:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Add peer_host (a suffix key) and mtu (a full path); remove description.
	tags := "sensitive:\n  peer_host: hostname\n  interfaces.mtu: serial\n  interfaces.description: none\n"
	res = scan(t, lib(tags, interfacesTemplate, interfacesSample, expected, nil))
	want = []string{
		pdir + "/expected/edge-1.json:1:61 serial field interfaces.mtu /0/interfaces/0/mtu",
		pdir + "/expected/edge-1.json:1:99 hostname field interfaces.peer_host /0/interfaces/0/peer_host",
		pdir + "/expected/edge-1.json:1:127 serial field interfaces.serial_no /0/interfaces/0/serial_no",
		pdir + "/samples/edge-1.txt:3:11 hostname field interfaces.peer_host",
		pdir + "/samples/edge-1.txt:4:9 serial field interfaces.serial_no",
		pdir + "/samples/edge-1.txt:5:6 serial field interfaces.mtu",
	}
	if got := summary(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("with tags:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Field values that are documentation values aren't flagged.
func TestFieldExclusions(t *testing.T) {
	tmpl := "<group name=\"bgp\">\nneighbor {{ peer | WORD }} remote-as {{ peer_as | DIGIT }} host {{ hostname | WORD }}\n</group>\n"
	tags := "sensitive:\n  bgp.peer: ipv4\n"
	res := scan(t, lib(tags, tmpl, "neighbor 192.0.2.1 remote-as 64500 host edge.example.net\n", "", nil))
	if len(res.Findings) > 0 {
		t.Fatalf("documentation values flagged: %v", summary(res))
	}
	res = scan(t, lib(tags, tmpl, "neighbor 10.0.3.1 remote-as 64512 host edge.corp.zz\n", "", nil))
	if got := kindsIn(res); strings.Join(got, " ") != "ipv4 asn hostname" {
		// The pattern and the field layer find the same ipv4 at the
		// same place: one finding.
		t.Fatalf("kinds = %v (%v)", got, summary(res))
	}
}

func acc(value, kind, scope string) guard.Acceptance {
	return guard.Acceptance{Value: value, Kind: kind, Scope: scope, Reason: "lab value", AcceptedBy: "Test Person", AcceptedAt: "2026-12-02T10:00:00Z"}
}

func guardYAML(as ...guard.Acceptance) string {
	f := &guard.GuardFile{FormatVersion: 1, Accepted: as}
	b, err := f.Encode()
	if err != nil {
		panic(err)
	}
	return string(b)
}

// An acceptance unblocks a finding only within its scope.
func TestAcceptanceScopes(t *testing.T) {
	const ip = "10.0.3.7"
	other := "example-os/1-2-3-a/show-arp"
	base := func() fstest.MapFS {
		fs := textLib("peer " + ip + "\n")
		fs[pdir+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("peer " + ip + "\n")}
		m := string(fs[pdir+"/manifest.yaml"].Data) + "  edge-2:\n    software_version: 1.2(3)A\n    version_source: asserted\n"
		fs[pdir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(m)}
		fs[other+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(strings.ReplaceAll(m, "show interfaces", "show arp"), "show-interfaces", "show-arp"))}
		fs[other+"/template.ttp"] = fs[pdir+"/template.ttp"]
		fs[other+"/samples/edge-1.txt"] = &fstest.MapFile{Data: []byte("peer " + ip + "\n")}
		fs[other+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("x\n")}
		fs["example-os/notes.md"] = &fstest.MapFile{Data: []byte("lab peer " + ip + "\n")}
		return fs
	}
	if got := len(scan(t, base()).Findings); got != 4 {
		t.Fatalf("no acceptance: %d findings, want 4", got)
	}
	for _, c := range []struct {
		name      string
		file, doc string
		left      []string
	}{
		{"file scope", pdir + "/guard.yaml", guardYAML(acc(ip, "ipv4", "samples/edge-1.txt")),
			[]string{"example-os/1-2-3-a/show-arp/samples/edge-1.txt", "example-os/notes.md", pdir + "/samples/edge-2.txt"}},
		{"parser scope", pdir + "/guard.yaml", guardYAML(acc(ip, "ipv4", "parser")),
			[]string{"example-os/1-2-3-a/show-arp/samples/edge-1.txt", "example-os/notes.md"}},
		{"library file scope", "guard.yaml", guardYAML(acc(ip, "ipv4", "example-os/notes.md")),
			[]string{"example-os/1-2-3-a/show-arp/samples/edge-1.txt", pdir + "/samples/edge-1.txt", pdir + "/samples/edge-2.txt"}},
		{"library scope", "guard.yaml", guardYAML(acc(ip, "ipv4", "library")), nil},
		{"anonymized accepts any kind", "guard.yaml", guardYAML(acc(ip, "anonymized", "library")), nil},
		{"wrong kind", "guard.yaml", guardYAML(acc(ip, "ipv6", "library")),
			[]string{"example-os/1-2-3-a/show-arp/samples/edge-1.txt", "example-os/notes.md", pdir + "/samples/edge-1.txt", pdir + "/samples/edge-2.txt"}},
		{"other value", "guard.yaml", guardYAML(acc("10.0.3.8", "ipv4", "library")),
			[]string{"example-os/1-2-3-a/show-arp/samples/edge-1.txt", "example-os/notes.md", pdir + "/samples/edge-1.txt", pdir + "/samples/edge-2.txt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := base()
			fs[c.file] = &fstest.MapFile{Data: []byte(c.doc)}
			res := scan(t, fs)
			var left []string
			for _, f := range res.Findings {
				left = append(left, f.File)
			}
			if strings.Join(left, " ") != strings.Join(sorted(c.left), " ") {
				t.Fatalf("left %v, want %v", left, c.left)
			}
			if res.Accepted != 4-len(c.left) {
				t.Fatalf("accepted = %d, want %d", res.Accepted, 4-len(c.left))
			}
		})
	}
}

// A guard.yaml in the wrong place, or with a scope that doesn't fit, is a
// problem that blocks; it accepts nothing.
func TestBadGuardFiles(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"platform folder":   {"example-os/guard.yaml": guardYAML(acc("x", "ipv4", "library"))},
		"library in parser": {pdir + "/guard.yaml": guardYAML(acc("x", "ipv4", "library"))},
		"parser at root":    {"guard.yaml": guardYAML(acc("x", "ipv4", "parser"))},
		"unknown field":     {"guard.yaml": "format_version: 1\naccepted: []\nextra: 1\n"},
		"missing reason":    {"guard.yaml": "format_version: 1\naccepted:\n  - value: x\n    kind: ipv4\n    scope: library\n    accepted_by: A\n    accepted_at: 2026-12-02T10:00:00Z\n"},
	} {
		fs := textLib("nothing\n")
		for k, v := range files {
			fs[k] = &fstest.MapFile{Data: []byte(v)}
		}
		res := scan(t, fs)
		if res.Passed || len(res.Problems) != 1 {
			t.Errorf("%s: passed=%v problems=%v", name, res.Passed, res.Problems)
		}
	}
}

// A parser the guard can't parse can't be checked by variable: a problem,
// which blocks.
func TestFieldLayerProblems(t *testing.T) {
	res := scan(t, lib("", "<group name=\"x\">\n{{ a | re(\"(\") }}\n</group>\n", "text\n", "", nil))
	if res.Passed || len(res.Problems) != 1 || !strings.Contains(res.Problems[0].Message, "by variable") {
		t.Fatalf("problems = %v", res.Problems)
	}
	fs := lib("", interfacesTemplate, interfacesSample, "", nil)
	fs[pdir+"/samples/stray.txt"] = &fstest.MapFile{Data: []byte("x\n")}
	res = scan(t, fs)
	if res.Passed || len(res.Problems) != 1 || res.Problems[0].Path != pdir {
		t.Fatalf("problems = %v", res.Problems)
	}
}

// Paths select what is scanned.
func TestScanPaths(t *testing.T) {
	fs := textLib("peer 10.0.3.1\n")
	fs["example-os/notes.md"] = &fstest.MapFile{Data: []byte("peer 10.0.3.2\n")}
	if got := summary(scan(t, fs, "example-os/notes.md")); len(got) != 1 || !strings.HasPrefix(got[0], "example-os/notes.md:1:6") {
		t.Fatalf("file selection: %v", got)
	}
	if got := summary(scan(t, fs, pdir)); len(got) != 1 || !strings.HasPrefix(got[0], pdir) {
		t.Fatalf("folder selection: %v", got)
	}
	if _, err := guard.Scan(fs, &guard.Options{Paths: []string{"no/such"}}); err == nil {
		t.Fatal("a missing path is not an error")
	}
	// guard.yaml itself is never scanned: its values are accepted.
	fs["guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("10.0.3.1", "ipv4", "library"), acc("10.0.3.2", "ipv4", "library")))}
	if res := scan(t, fs); !res.Passed {
		t.Fatalf("guard.yaml scanned: %v", summary(res))
	}
}

// A masked preview never holds the whole value, whatever its kind.
func TestPreviewsNeverHoldTheValue(t *testing.T) {
	sample := strings.Join([]string{
		"peer 10.1.2.3",
		"addr fd00::77",
		"mac 02:00:00:aa:bb:01",
		"mac 0200.00aa.bb03",
		"mail noc@corp-lab.zz",
		"snmp-server community abc RO",
		"snmp-server community x RO",
		"snmp-server community **** RO",
		"interface Gi0/0",
		" description a",
		" hostname rtr-north-2",
		" serial FOC1234X5Y",
		"",
	}, "\n")
	tmpl := "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }}\n description {{ description | ORPHRASE }}\n hostname {{ hostname | WORD }}\n serial {{ serial | WORD }}\n</group>\n"
	tags := "sensitive:\n  interfaces.name: username\n"
	fs := lib(tags, tmpl, sample, "", nil)
	res := scan(t, fs)
	kinds := map[string]bool{}
	text := sample
	for _, f := range res.Findings {
		kinds[f.Kind] = true
		b, _ := json.Marshal(f)
		// Find the value at its place and check the preview and the JSON.
		line := strings.Split(text, "\n")[f.Line-1]
		value := strings.Fields(line[f.Column-1:])[0]
		if f.Kind == guard.KindDescription {
			value = "a"
		}
		if strings.Contains(f.Preview, value) || strings.Contains(string(b), value) && len(value) > 1 {
			t.Errorf("%s finding shows its value %q: %s", f.Kind, value, b)
		}
		if f.Kind == guard.KindSecret {
			if f.Preview != guard.SecretMask {
				t.Errorf("secret preview %q isn't the fixed mask", f.Preview)
			}
		} else if len([]rune(f.Preview)) != len([]rune(value)) {
			t.Errorf("%s preview %q doesn't keep the length of %q", f.Kind, f.Preview, value)
		}
	}
	for _, k := range []string{"ipv4", "ipv6", "mac", "email", "secret", "hostname", "description", "serial", "username"} {
		if !kinds[k] {
			t.Errorf("no %s finding to check (%v)", k, summary(res))
		}
	}
	for _, v := range []string{"", "a", "ab", "****", "#", "abcdefgh", "10.0.3.1", "日本語のホスト名"} {
		p := guard.Preview(v)
		if v != "" && strings.Contains(p, v) {
			t.Errorf("Preview(%q) = %q holds the value", v, p)
		}
	}
}

// guard.yaml: Accept writes a deterministic file, and refuses a repeat.
func TestAcceptWritesDeterministicGuardFile(t *testing.T) {
	fs := textLib("peer 10.0.3.1 and 10.0.3.2\n")
	req := guard.AcceptRequest{File: pdir + "/samples/edge-1.txt", Value: "10.0.3.2", Kind: "ipv4", Reason: "lab", By: "Test Person", At: "2026-12-02T10:00:00Z"}
	f1, err := guard.Accept(fs, req)
	if err != nil {
		t.Fatal(err)
	}
	if f1.Path != pdir+"/guard.yaml" {
		t.Fatalf("path %q", f1.Path)
	}
	fs[f1.Path] = &fstest.MapFile{Data: f1.Data}
	req.Value = "10.0.3.1"
	f2, err := guard.Accept(fs, req)
	if err != nil {
		t.Fatal(err)
	}
	want := `format_version: 1
accepted:
  - value: 10.0.3.1
    kind: ipv4
    scope: samples/edge-1.txt
    reason: lab
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
  - value: 10.0.3.2
    kind: ipv4
    scope: samples/edge-1.txt
    reason: lab
    accepted_by: Test Person
    accepted_at: "2026-12-02T10:00:00Z"
`
	if string(f2.Data) != want {
		t.Fatalf("guard.yaml:\n%s\nwant:\n%s", f2.Data, want)
	}
	fs[f2.Path] = &fstest.MapFile{Data: f2.Data}
	if res := scan(t, fs); !res.Passed || res.Accepted != 2 {
		t.Fatalf("after accepting: %v", summary(res))
	}
	if _, err := guard.Accept(fs, req); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("repeat: %v", err)
	}
	// Library scope goes to the root's guard.yaml.
	req.Scope = guard.ScopeLibrary
	f3, err := guard.Accept(fs, req)
	if err != nil || f3.Path != "guard.yaml" || !strings.Contains(string(f3.Data), "scope: library") {
		t.Fatalf("library scope: %v %s", err, f3.Data)
	}
	req.Scope = guard.ScopeParser
	req.File = "example-os/platform.yaml"
	if _, err := guard.Accept(fs, req); err == nil {
		t.Fatal("parser scope outside a parser accepted")
	}
	for name, bad := range map[string]guard.AcceptRequest{
		"no reason": {File: pdir + "/samples/edge-1.txt", Value: "x", Kind: "ipv4", By: "A", At: "2026-12-02T10:00:00Z"},
		"bad kind":  {File: pdir + "/samples/edge-1.txt", Value: "x", Kind: "ip", Reason: "r", By: "A", At: "2026-12-02T10:00:00Z"},
		"no by":     {File: pdir + "/samples/edge-1.txt", Value: "x", Kind: "ipv4", Reason: "r", At: "2026-12-02T10:00:00Z"},
		"bad at":    {File: pdir + "/samples/edge-1.txt", Value: "x", Kind: "ipv4", Reason: "r", By: "A", At: "today"},
		"no file":   {File: pdir + "/samples/none.txt", Value: "x", Kind: "ipv4", Reason: "r", By: "A", At: "2026-12-02T10:00:00Z"},
		"folder":    {File: pdir, Value: "x", Kind: "ipv4", Reason: "r", By: "A", At: "2026-12-02T10:00:00Z"},
	} {
		if _, err := guard.Accept(fs, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func checkGuardJSON(t *testing.T, res *guard.Result) {
	t.Helper()
	s := resultSchema(t)
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Fatalf("guard result doesn't fit the result schema: %v\n%s", err, b)
	}
}

var compiledResultSchema *jsonschema.Schema

func resultSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	if compiledResultSchema == nil {
		s, err := jsonschema.Compile(parser.ResultSchema())
		if err != nil {
			t.Fatal(err)
		}
		compiledResultSchema = s
	}
	return compiledResultSchema
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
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
