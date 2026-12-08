package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// mergeScaleMod is the schema the merge scaling test validates against:
// a list of ports under a container.
const mergeScaleMod = `module dm {
  yang-version 1.1;
  namespace "urn:dm";
  prefix dm;
  container system {
    config false;
    leaf name { type string; }
    list port { key id; leaf id { type string; } leaf name { type string; } container info { leaf desc { type string; } } }
  }
}
`

// #723: a "**" path's merge tracking (#704, #708, #715) must scale
// linearly in the records saved, for dynamic paths (one map per record)
// as well as static ones (every record into one map) and the '_' paths
// next to them. See TestParseGroupScalesLinearly for the method. The
// quadratic version cost about 4x for 2x the records.
func TestYANGMergeScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"dm": mergeScaleMod}},
	}
	const flat = "<group name=%q yang=\"dm:system/port\">\nport {{ id }} {{ name }}\n</group>"
	for _, tc := range []struct{ name, path, tmpl string }{
		{"dynamic **", "system.port.{{id}}**", flat},
		{"dynamic ._**", "system.port.{{id}}._**", flat},
		{"static **", "system**", "<group name=%q yang=\"dm:system\">\nport {{ id }} {{ name }}\n</group>"},
		{"dynamic _", "system.port.{{id}}._", flat},
		// A child group makes the tree path save the records.
		{"nested dynamic **", "system.port.{{id}}**", "<group name=%q yang=\"dm:system/port\">\nport {{ id }} {{ name }}\n<group name=\"name\">\n desc {{ name }}\n</group>\n</group>"},
		// #727 review M2: a bound "**" child of a list group, one map per
		// parent record, each checked under its own key.
		{"bound ** child", "system.port*", "<group name=%q yang=\"dm:system/port\">\nport {{ id }} {{ name }}\n<group name=\"info**\" yang=\"dm:system/port/info\">\n desc {{ desc }}\n</group>\n</group>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(fmt.Sprintf(tc.tmpl, tc.path))
			if err != nil {
				t.Fatal(err)
			}
			measure := func(rows, runs int) time.Duration {
				var sb strings.Builder
				for i := 0; i < rows; i++ {
					fmt.Fprintf(&sb, "port p%d n%d\n desc d%d\n", i, i, i)
				}
				in := gottp.Inputs{"Default_Input": sb.String()}
				best := time.Duration(1<<62 - 1)
				for i := 0; i < runs; i++ {
					start := time.Now()
					if _, err := ct.ParseWithValidation(in, nil, opts); err != nil {
						t.Fatal(err)
					}
					if d := time.Since(start); d < best {
						best = d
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
				t.Errorf("%s merge tracking scaling regressed: %dx more records cost %.1fx more time (limit %.0fx)", tc.path, largeRows/smallRows, ratio, maxSlowdown)
			}
			if large > maxLarge {
				t.Errorf("%d records took %v, more than %v", largeRows, large, maxLarge)
			}
		})
	}
}
