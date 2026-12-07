package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #725: a static "**" group whose records each save a line of their own,
// with a child group of a dynamic name, merges every record into one map
// that grows by a key per record. The save (TTP's data.update(E);
// E.update(data)) and the "**" merge tracking's claim (yangMerges) both
// walked the whole map for each record, which made the parse quadratic:
// 10k records took about 4.4 s to parse, 6.5 s to validate with a source
// map. Both must scale linearly, with and without yang=, as must the
// static "**" and "_" shapes TestYANGMergeScalesLinearly covers. See
// TestParseGroupScalesLinearly for the method.
func TestStaticMergeScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	yangOpts := &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"dm": mergeScaleMod}},
	}
	const issue = "<group name=\"system**\"%s>\nsys {{ name }}\n<group name=\"{{id}}\">\n port {{ id }} {{ pname }}\n</group>\n</group>"
	issueInput := func(i int) string { return fmt.Sprintf("sys s%d\n port p%d x\n", i, i) }
	// The #724 review's shape: the parent's own line is a port, its child a
	// description keyed by its value.
	const review = "<group name=\"system**\"%s>\nport {{ id }} {{ name }}\n<group name=\"{{d}}\">\n desc {{ d }}\n</group>\n</group>"
	portInput := func(i int) string { return fmt.Sprintf("port p%d n%d\n desc d%d\n", i, i, i) }
	const flat = "<group name=%q%s>\nport {{ id }} {{ name }}\n</group>"
	for _, tc := range []struct {
		name, tmpl string
		input      func(int) string
	}{
		{"#725 yang=", fmt.Sprintf(issue, ` yang="dm:system"`), issueInput},
		{"#725 no yang", fmt.Sprintf(issue, ""), issueInput},
		{"#724 review yang=", fmt.Sprintf(review, ` yang="dm:system"`), portInput},
		{"#724 review no yang", fmt.Sprintf(review, ""), portInput},
		{"static **", fmt.Sprintf(flat, "system**", ` yang="dm:system"`), portInput},
		{"dynamic _", fmt.Sprintf(flat, "system.port.{{id}}._", ` yang="dm:system/port"`), portInput},
		{"static _ with a child", "<group name=\"system._\" yang=\"dm:system\">\nport {{ id }} {{ name }}\n<group name=\"{{d}}\">\n desc {{ d }}\n</group>\n</group>", portInput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			measure := func(rows, runs int) time.Duration {
				var sb strings.Builder
				for i := 0; i < rows; i++ {
					sb.WriteString(tc.input(i))
				}
				in := gottp.Inputs{"Default_Input": sb.String()}
				best := time.Duration(1<<62 - 1)
				for i := 0; i < runs; i++ {
					start := time.Now()
					if _, err := ct.ParseWithValidation(in, nil, yangOpts); err != nil {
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
				t.Errorf("%s: %dx more records cost %.1fx more time (limit %.0fx)", tc.name, largeRows/smallRows, ratio, maxSlowdown)
			}
			if large > maxLarge {
				t.Errorf("%d records took %v, more than %v", largeRows, large, maxLarge)
			}
		})
	}
}
