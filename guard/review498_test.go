package guard_test

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// An XML element holding a command is not a Huawei prompt: the element
// closes on the same line.
func TestPromptHostsXMLElements(t *testing.T) {
	for _, el := range []string{"command", "request", "entry", "description", "state", "action", "filter", "operation", "name"} {
		for _, text := range []string{
			"<" + el + ">show version</" + el + ">\n",
			"  <rpc>\n<" + el + ">display current-configuration</" + el + ">\n",
			"<" + el + ">show</" + el + ">\n",
		} {
			if got := guard.PromptHosts(text); got != nil {
				t.Errorf("PromptHosts(%q) = %q, want none", text, got)
			}
		}
	}
	// A Huawei prompt still is one, with or without a digit.
	for text, want := range map[string][]string{
		"<core-rtr1>display version\n": {"core-rtr1"},
		"<NYCCORE>display version\n":   {"NYCCORE"},
	} {
		if got := guard.PromptHosts(text); !slices.Equal(got, want) {
			t.Errorf("PromptHosts(%q) = %q, want %q", text, got, want)
		}
	}
}

// Interface-shaped words and configuration-mode words are no device's
// name.
func TestPromptHostsConfigWords(t *testing.T) {
	for _, text := range []string{
		"interface1#show running-config\n",
		"interface1#\n",
		"config1#\n",
		"config1#show\n",
		"configure2#exit\n",
		"Interface12(config)#end\n",
		"line1#show\n",
		"Router#show version\n",
	} {
		if got := guard.PromptHosts(text); got != nil {
			t.Errorf("PromptHosts(%q) = %q, want none", text, got)
		}
	}
	for text, want := range map[string]string{"core-rtr1#show version\n": "core-rtr1", "router1#show version\n": "router1", "switch-2#\n": "switch-2", "device-1#show\n": "device-1"} {
		if got := guard.PromptHosts(text); !slices.Equal(got, []string{want}) {
			t.Errorf("PromptHosts(%q) = %q, want %q", text, got, want)
		}
	}
}

// Public service names and documentation names give no label of their
// own.
func TestHostLabelsServiceNames(t *testing.T) {
	for _, v := range []string{
		"time.google.com", "time1.google.com", "pool.ntp.org", "clock.corp-example.net", "tick.corp-example.net",
		"tock.corp-example.net", "time.example.net", "nyc-rtr1.example.net", "core-rtr1.lab.example.com",
		"timeserver.corp-example.net", "ntp-pool.corp-example.net",
	} {
		for _, kind := range []string{guard.KindHostname, guard.KindDomain} {
			if got := guard.HostLabels(kind, v); got != nil {
				t.Errorf("HostLabels(%s, %q) = %q, want none", kind, v, got)
			}
		}
	}
	// A device's name still gives its label.
	if got := guard.HostLabels(guard.KindHostname, "core-rtr1.corp-example.net"); !slices.Equal(got, []string{"core-rtr1"}) {
		t.Errorf("a device's label is lost: %q", got)
	}
}

// An AS number counts only after "AS" or a BGP keyword: not a counter,
// an MTU or a year that happens to be the same number.
func TestASNCopiesNeedContext(t *testing.T) {
	for _, c := range []struct {
		text, value string
		want        bool
	}{
		{"router bgp 65001", "65001", true},
		{"router  bgp 65001", "65001", true},
		{"peer AS65001 up", "65001", true},
		{"peer AS 65001 up", "65001", true},
		{"origin as65001", "65001", true},
		{"remote-as 65001", "65001", true},
		{"local-as 65001 no-prepend", "65001", true},
		{"peer-as 65001;", "65001", true},
		{"autonomous-system 65001;", "65001", true},
		{"asn: 65001", "65001", true},
		{`"remote_as": 65001`, "65001", true},
		{`"peer_asn": "65001"`, "65001", true},
		{"neighbor 192.0.2.1 remote-as 4200000001", "4200000001", true},
		// Ordinary numbers.
		{"mtu 9000", "9000", false},
		{"  ip mtu 9000\n", "9000", false},
		{"Updates: 65001 sent", "65001", false},
		{"Date: 2026-12-03", "2026", false},
		{"Copyright (c) 2026 Example", "2026", false},
		{"has 65001 routes", "65001", false},
		{"bgp 65001", "65001", true},
		{"display bgp 65001", "65001", false},
	} {
		if got := guard.HoldsCopy(c.text, guard.KindASN, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, asn, %q) = %v, want %v", c.text, c.value, got, c.want)
		}
	}
	// A BGP summary: a message counter equal to the local AS number isn't
	// a copy of it; the "local AS number" line is.
	summary := "BGP router identifier 192.0.2.1, local AS number 65010\n" +
		"Neighbor        V    AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd\n" +
		"198.51.100.2    4 64999   65001   65002     4200    0    0 1w2d           12\n"
	if guard.HoldsCopy(summary, guard.KindASN, "65001") {
		t.Errorf("a message counter equal to an AS number is a copy of it")
	}
	if !guard.HoldsCopy(summary, guard.KindASN, "65010") {
		t.Errorf("the local AS number isn't found")
	}
	// A date equal to an AS number.
	if guard.HoldsCopy("Last reset 2026 Dec 03, uptime 2026 days\n", guard.KindASN, "2026") {
		t.Errorf("a year equal to an AS number is a copy of it")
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

// PromptValues reads the prompts of the files named, leaving out a name
// a guard.yaml accepts for its file.
func TestPromptValues(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-model"
	fsys := fstest.MapFS{
		dir + "/samples/model-1.txt":  {Data: []byte("qz-rtr7#show model\n")},
		dir + "/evidence/model-1.txt": {Data: []byte("lab-sw4#show version\n")},
		dir + "/guard.yaml":           {Data: []byte("format_version: 1\naccepted:\n  - value: lab-sw4\n    kind: hostname\n    scope: evidence/model-1.txt\n    reason: lab name\n    accepted_by: Example Person\n    accepted_at: \"2026-12-03T00:00:00Z\"\n")},
		dir + "/manifest.yaml":        {Data: []byte("format_version: 1\n")},
	}
	got, err := guard.PromptValues(fsys, []string{dir + "/samples/model-1.txt", dir + "/evidence/model-1.txt"})
	if err != nil {
		t.Fatal(err)
	}
	want := []guard.PlacedValue{{Kind: guard.KindHostname, Value: "qz-rtr7", File: dir + "/samples/model-1.txt"}}
	if !slices.Equal(got, want) {
		t.Errorf("PromptValues = %+v, want %+v", got, want)
	}
}

// A one-digit AS number never fakes to itself, under any key: its class
// is small, so its permutation has no fixed point (deterministically).
func TestFakeNeverItself(t *testing.T) {
	values := map[string][]string{guard.KindASN: {"1", "2", "3", "4", "5", "6", "7", "8", "9"}}
	for i := 0; i < 64; i++ {
		key := sha256.Sum256([]byte("reroll-" + strconv.Itoa(i)))
		a, err := guard.NewAnonymizer(key[:])
		if err != nil {
			t.Fatal(err)
		}
		b, _ := guard.NewAnonymizer(key[:])
		for kind, vs := range values {
			for _, v := range vs {
				f, err := a.Fake(kind, v)
				if err != nil {
					t.Fatal(err)
				}
				if f == v {
					t.Errorf("key %d: the %s fake of %s is itself", i, kind, v)
				}
				if g, _ := b.Fake(kind, v); g != f {
					t.Errorf("key %d: the %s fake of %s isn't deterministic: %s, %s", i, kind, v, f, g)
				}
			}
		}
	}
}

func TestAnonymizerRulesVersion2(t *testing.T) {
	if guard.AnonymizerRulesVersion != 2 {
		t.Errorf("AnonymizerRulesVersion = %d, want 2", guard.AnonymizerRulesVersion)
	}
}

// Over a whole small digit class, under many keys, the AS number fakes
// stay one-to-one and none is its value.
func TestFakeASNDerangement(t *testing.T) {
	for i := 0; i < 24; i++ {
		key := sha256.Sum256([]byte("derange-" + strconv.Itoa(i)))
		a, err := guard.NewAnonymizer(key[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range [][2]int{{1, 10}, {10, 100}, {100, 1000}, {64512, 65535}} {
			got := map[string]string{}
			for n := r[0]; n < r[1]; n++ {
				v := strconv.Itoa(n)
				if v == "23456" || v == "65535" {
					continue
				}
				f, _ := a.Fake(guard.KindASN, v)
				if f == v {
					t.Fatalf("key %d: %s maps to itself", i, v)
				}
				if o, dup := got[f]; dup {
					t.Fatalf("key %d: %s and %s both map to %s", i, o, v, f)
				}
				got[f] = v
			}
		}
	}
}
