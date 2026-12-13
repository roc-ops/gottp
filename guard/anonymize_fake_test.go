package guard_test

// The anonymizer's fakes. Fixtures are invented: RFC 1918 and ULA
// addresses, invented names, private-use AS numbers.

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// Only well-known top-level domains are kept.
func TestFakeKeepsOnlyWellKnownTLDs(t *testing.T) {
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

// net-snmp MAC groups never get a leading zero.
func TestFakeNetSNMPMAC(t *testing.T) {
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

func TestAnonymizerRulesVersion4(t *testing.T) {
	if guard.AnonymizerRulesVersion != 4 {
		t.Errorf("AnonymizerRulesVersion = %d, want 4", guard.AnonymizerRulesVersion)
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
		for _, kind := range []string{guard.KindHostname, guard.KindUsername, guard.KindDescription, guard.KindSecret, guard.KindASN} {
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
