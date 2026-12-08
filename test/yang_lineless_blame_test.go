package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #728: a value a lineless "**" group's child saved into a map that
// another bound "**" group also merges into is reported by the same group
// with source maps on and off: the lineless group, whose child wrote it,
// not the group that only holds it. With source maps on it is at the line
// the value came from; with them off, at none.

// blameMod is #728's schema: ports keyed by id, stats/rx an int16.
const blameMod = `module pm {
  yang-version 1.1;
  namespace "urn:pm";
  prefix pm;
  container system {
    config false;
    list port {
      key id;
      leaf id { type string; }
      leaf name { type string; }
      leaf mtu { type uint32; }
      container stats { leaf rx { type int16; } }
    }
  }
}
`

// blameIn is #728's input: rx 88888 is on line 6.
const blameIn = "port p1 n1 99999\nport p2 n2 5\nport p1 n1b 70000\nport p3 n3 1\n speed 99999\n rx 88888\nport p2 nX 6\n"

// blameFindings is the findings ("E|W key field message @input:line") of
// validating input against blameMod, with source maps on or off.
func blameFindings(t *testing.T, tpl, input string, sourceMap bool) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(one(input), nil, &gottp.ParseOptions{EnableSourceMap: sourceMap, YANGModules: &gottp.YANGModules{Modules: map[string]string{"pm": blameMod}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("E %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
		for _, e := range vr.Warnings {
			got = append(got, fmt.Sprintf("W %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
	}
	sort.Strings(got)
	return got
}

func TestYANGLinelessChildValueBlame(t *testing.T) {
	for _, tc := range []struct {
		name, tpl string
		// group is the group that reports rx.
		group string
	}{
		{"issue", `<group name="system.port.p1**" yang="pm:system/port">
<group name="stats">
 rx {{ rx | to_int }}
</group>
</group>
<group name="system.port.{{id}}**" yang="pm:system/port">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
`, "system.port.p1**"},
		// The holding group's name sorts first: the choice is not by name.
		{"holder sorts first", `<group name="system.port.p1**" yang="pm:system/port">
<group name="stats">
 rx {{ rx | to_int }}
</group>
</group>
<group name="/system.port.{{id}}**" yang="pm:system/port">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
`, "system.port.p1**"},
		// The holding group nested deeper in its template, inside an
		// unbound group (#735 review): template nesting comes after who
		// wrote the value.
		{"holder wrapped in an unbound group", `<group name="system.port.p1**" yang="pm:system/port">
<group name="stats">
 rx {{ rx | to_int }}
</group>
</group>
<group name="wrap">
<group name="/system.port.{{id}}**" yang="pm:system/port">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
</group>
`, "system.port.p1**"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			on := blameFindings(t, tc.tpl, blameIn, true)
			off := blameFindings(t, tc.tpl, blameIn, false)
			rxOf := func(got []string) []string {
				var out []string
				for _, g := range got {
					if strings.Contains(g, " rx ") {
						out = append(out, g)
					}
				}
				return out
			}
			ron, roff := rxOf(on), rxOf(off)
			if len(ron) != 1 || len(roff) != 1 {
				t.Fatalf("want one rx finding in each mode, got\n on:  %q\n off: %q", on, off)
			}
			gon, goff := strings.Fields(ron[0])[1], strings.Fields(roff[0])[1]
			if gon != goff {
				t.Errorf("rx reported by %s with source maps and %s without", gon, goff)
			}
			if tc.group != "" && gon != tc.group {
				t.Errorf("rx reported by %s, want %s", gon, tc.group)
			}
			if !strings.HasSuffix(ron[0], "@Default_Input:6") {
				t.Errorf("with source maps, want rx at line 6, got %q", ron[0])
			}
			if !strings.HasSuffix(roff[0], "@:0") {
				t.Errorf("without source maps, want rx at no line, got %q", roff[0])
			}
		})
	}
}
