package test

import (
	"strings"
	"testing"
)

// #716: an unprefixed yang= path that resolves in more than one module is
// refused, naming the modules, on every parse. On base it was validated
// against whichever module a Go map walk found first, so b zzz passed
// (m2: string) on some runs and failed (m1: int16) on others.
func TestYANGUnprefixedPathInTwoModules(t *testing.T) {
	const m1 = `module m1 { yang-version 1.1; namespace "urn:m1"; prefix m1;
  container system { config false; container limits { leaf b { type int16; } } } }`
	const m2 = `module m2 { yang-version 1.1; namespace "urn:m2"; prefix m2;
  container system { config false; container limits { leaf b { type string; } } } }`
	const m3 = `module m3 { yang-version 1.1; namespace "urn:m3"; prefix m3;
  container other { config false; leaf c { type int16; } } }`
	mods := map[string]string{"m1": m1, "m2": m2, "m3": m3}
	const tpl = `<group name="system.limits" yang="system/limits">
b {{ b }}
</group>
<group name="unmatched" yang="system/limits">
never {{ x }}
</group>
<group name="other" yang="other">
c {{ c }}
</group>`
	want := strings.Join([]string{
		"E other c Field 'c' has invalid type string in item 0, expected int16",
		"E other c Field 'c' value is out of range in item 0",
		"E system.limits  YANG path not found: path 'system/limits' resolves in more than one module (m1, m2): add a module prefix, such as 'm1:system/limits'",
		"E unmatched  YANG path not found: path 'system/limits' resolves in more than one module (m1, m2): add a module prefix, such as 'm1:system/limits'",
	}, "\n")
	for i := 0; i < 50; i++ {
		got := strings.Join(findings(t, tpl, mods, one("b zzz\nc zzz\n")), "\n")
		if got != want {
			t.Fatalf("run %d: findings:\n%s\nwant:\n%s", i, got, want)
		}
	}
	// With a prefix, each module's node is used.
	wantFindings(t, `<group name="system.limits" yang="m1:system/limits">
b {{ b }}
</group>`, mods, one("b zzz\n"),
		"E system.limits b Field 'b' has invalid type string in item 0, expected int16",
		"E system.limits b Field 'b' value is out of range in item 0")
	wantFindings(t, `<group name="system.limits" yang="m2:system/limits">
b {{ b }}
</group>`, mods, one("b zzz\n"))
}
