package guard_test

import (
	"crypto/sha256"
	"strconv"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// Two different values never share a fake under one key, even when each is
// anonymized in a separate run (so no collision check sees both): the
// text rule is one-to-one, and a fake that would be its value is refused,
// not re-rolled onto another value's fake.
func TestFakeOneToOneAcrossRuns(t *testing.T) {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	var values []string
	for _, c := range chars {
		values = append(values, string(c))
	}
	for _, c := range chars {
		for _, d := range chars {
			values = append(values, string(c)+string(d))
		}
	}
	values = append(values, "A", "Z", "AB", "Q7", "a-b", "x.y")
	for i := 0; i < 16; i++ {
		key := sha256.Sum256([]byte("one-to-one-" + strconv.Itoa(i)))
		// (A secret is left out: an all-hex secret stays hex, so "d" and
		// "h" may share a fake; see the PR's notes.)
		for _, kind := range []string{guard.KindHostname, guard.KindUsername, guard.KindDescription, guard.KindASN} {
			vs := values
			if kind == guard.KindASN {
				vs = nil
				for n := 1; n < 1000; n++ {
					vs = append(vs, strconv.Itoa(n))
				}
			}
			got := map[string]string{}
			shared, err := guard.NewAnonymizer(key[:])
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range vs {
				// A fresh Anonymizer per value is a separate run (the AS
				// numbers share one: listing a class's fixed points for
				// each would be slow, and the fake is the same).
				a := shared
				if kind != guard.KindASN {
					a, _ = guard.NewAnonymizer(key[:])
				}
				f, err := a.Fake(kind, v)
				if err != nil {
					t.Fatal(err)
				}
				if o, dup := got[f]; dup {
					t.Fatalf("key %d: the %s fakes of %q and %q are both %q", i, kind, o, v, f)
				}
				got[f] = v
			}
		}
	}
}

// The AS keyword rule finds the shapes vendors and parsers write an AS
// number in, not only "keyword 65001".
func TestASNContextShapes(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"<peer-as>65001</peer-as>", true},
		{"<local-as>65001</local-as>", true},
		{"<as-number>65001</as-number>", true},
		{`"peer-as" : [{"data" : "65001"}]`, true},
		{"\"peer-as\" : [\n    {\n        \"data\" : \"65001\"\n    }\n]", true},
		{`"asn" : "65001"`, true},
		{"bgp 65001\n peer 192.0.2.1 as-number 65002\n", true},
		{"#\n bgp 65001\n", true},
		{"localas 65001", true},
		{"neighboras 65001", true},
		{"remoteas 65001", true},
		{"peeras 65001", true},
		{`"peerAs": 65001`, true},
		{"remoteAs=65001", true},
		{"localAs: 65001", true},
		{"remote-as      65001", true},
		{"neighbor 192.0.2.1     remote-as\t\t65001", true},
		{"AS-65001", true},
		{"origin AS-65001 path", true},
		// Still not copies.
		{"show bgp 65001", false},
		{"has 65001 routes", false},
		{"mtu 65001", false},
		{"Updates: 65001 sent", false},
		{`"data" : "65001"`, false},
		{"known as\n\n\n   65001 things", false},
	} {
		if got := guard.HoldsCopy(c.text, guard.KindASN, "65001"); got != c.want {
			t.Errorf("HoldsCopy(%q, asn, 65001) = %v, want %v", c.text, got, c.want)
		}
	}
}

// A URL's or public service's first label that is a common word is not a
// host name of its own; a device name of letters only still is.
func TestHostLabelsCommonWords(t *testing.T) {
	for _, w := range []string{"software", "tools", "license", "downloads", "updates", "logs", "ocsp",
		"registry", "registries", "dhcp", "netflow", "webmail", "exchange", "github", "Software"} {
		if got := guard.HostLabels(guard.KindHostname, w+".vendor-example.com"); len(got) != 0 {
			t.Errorf("HostLabels(%s.vendor-example.com) = %q, want none", w, got)
		}
	}
	for _, c := range []struct{ value, want string }{
		{"nyccore.corp-example.net", "nyccore"},
		{"chirtr.corp-example.net", "chirtr"},
		{"core-rtr1.corp-example.net", "core-rtr1"},
		{"software1.corp-example.net", "software1"},
		{"tools-sw2.corp-example.net", "tools-sw2"},
	} {
		got := guard.HostLabels(guard.KindHostname, c.value)
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("HostLabels(%s) = %q, want %q first", c.value, got, c.want)
		}
	}
}

// A configuration-mode prompt is a prompt whatever command follows it.
func TestPromptHostsConfigMode(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"core-rtr1(config)#interface Gi0/1\n", "core-rtr1"},
		{"core-rtr1(config-if)#description uplink\n", "core-rtr1"},
		{"RP/0/RSP0/CPU0:core-rtr2(config)#router bgp 65001\n", "core-rtr2"},
		{"edge-sw3(config-router)# neighbor 192.0.2.1\n", "edge-sw3"},
	} {
		if got := guard.PromptHosts(c.text); len(got) != 1 || got[0] != c.want {
			t.Errorf("PromptHosts(%q) = %q, want [%s]", c.text, got, c.want)
		}
	}
	// Not a prompt: "(config)" text not right before "#".
	for _, text := range []string{"Total(config) entries# 4\n", "set(configured)#x\n"} {
		if got := guard.PromptHosts(text); len(got) != 0 {
			t.Errorf("PromptHosts(%q) = %q, want none", text, got)
		}
	}
}
