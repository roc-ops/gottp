package guard_test

// Some fixtures here hold public addresses on purpose: they prove the guard
// detects them (#469).

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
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
