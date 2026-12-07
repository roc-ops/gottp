package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// nullKeyMod is the #721 review's schema.
const nullKeyMod = `module dm {
  yang-version 1.1;
  namespace "urn:dm";
  prefix dm;
  container system {
    config false;
    leaf name { type string; }
    leaf dom { type string; }
    container limits {
      leaf b { type int16; }
      leaf name { type string; }
      container inner { leaf b { type int16; } }
    }
    list port { key id; leaf id { type string; } leaf name { type string; } }
  }
}
`

// #721 review, B2 and N1: a "_" key the output holds that a group's path
// didn't make (the element before the '_' existed, or the record's own
// field replaced it) is reported with the usual message, once, not blamed
// on the path. Outputs as Python TTP 0.10.1 gives them.
func TestYANGNullKeyNotMadeByThePath(t *testing.T) {
	dm := map[string]string{"dm": nullKeyMod}
	const generic = "Field '_' not defined in YANG schema"
	t.Run("B2 a captured '_', system existed", func(t *testing.T) {
		// {"system": {"_": "x", "dom": "d", "name": "r1"}}
		wantFindings(t, `<group name="system" yang="dm:system">
host {{ name }}
dom {{ _ }}
</group>
<group name="system._" yang="dm:system">
xx {{ dom }}
</group>`, dm, one("host r1\ndom x\nxx d\n"), "W system _ "+generic)
	})
	t.Run("B2 a captured '_' saved after the path's, nested", func(t *testing.T) {
		// {"system": {"limits": {"_": "zz", "b": 1, "name": "x"}, "name": "r1"}}
		wantFindings(t, `<group name="system" yang="dm:system">
host {{ name }}
<group name="limits._">
name {{ name }}
</group>
<group name="limits._">
b {{ b | to_int }}
c {{ _ }}
</group>
</group>`, dm, one("host r1\nname x\nb 1\nc zz\n"), "W system _ "+generic)
	})
	t.Run("B2 a captured '_' saved after the path's, top", func(t *testing.T) {
		// {"system": {"limits": {"_": "zz", "b": 1, "name": "x"}}}
		got := findings(t, `<group name="system.limits._" yang="dm:system/limits">
name {{ name }}
</group>
<group name="system.limits._" yang="dm:system/limits">
b {{ b | to_int }}
c {{ _ }}
</group>`, dm, one("name x\nb 1\nc zz\n"))
		if len(got) != 1 || !strings.HasSuffix(got[0], " _ "+generic) {
			t.Errorf("want one generic finding about '_', got:\n  %s", strings.Join(got, "\n  "))
		}
	})
	macro := `<macro>
def m(d):
    d["_"] = "mac"
    return d
</macro>
`
	t.Run("N1 the record's own '_' replaces the path's", func(t *testing.T) {
		// {"system": {"_": "mac", "name": "r1"}}
		wantFindings(t, macro+`<group name="system._" macro="m" yang="dm:system">
host {{ name }}
</group>`, dm, one("host r1\n"), "W system._ _ "+generic)
	})
	t.Run("N1 ** keeps the path's '_'", func(t *testing.T) {
		// {"system": {"_": {}, "name": "r1"}}
		wantFindings(t, macro+`<group name="system._**" macro="m" yang="dm:system">
host {{ name }}
</group>`, dm, one("host r1\n"), "W system._** _ "+nullKeyMsg("system._**"))
	})
}

// #721 review, B1: a bound dynamic path ending in '_' makes a "_" key per
// record; its checks must scale linearly (see TestParseGroupScalesLinearly
// for the method). The quadratic version cost 50x for 2x the records.
func TestYANGNullKeyScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate(`<group name="system.port.{{id}}._" yang="dm:system/port">
port {{ id }} {{ name }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{"dm": nullKeyMod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "port p%d n\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
			if i == 0 && rows == smallRows && len(res.ValidationResults) == 0 {
				t.Fatal("want the '_' keys reported")
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("'_' key checks scaling regressed: %dx more records cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d records took %v, more than %v", largeRows, large, maxLarge)
	}
}
