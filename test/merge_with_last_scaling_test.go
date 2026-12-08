package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/smhook"
)

// #719: with source map detail (gate 1), each merge_with_last record (a
// parent line after a child group) notes the values it replaced and the
// fields it wrote. That work must stay linear in the records. (One record
// with a child list that grows with every merge_with_last record is not
// measured: the source map's snapshotShape/rebindCopies walk the whole
// target per merge, quadratic before #719 too.) See
// TestParseGroupScalesLinearly for the method.
func TestMergeWithLastScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	const tmpl = "<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>"
	for _, tc := range []struct {
		name  string
		input func(rows int) string
	}{
		{"one per interface", func(rows int) string {
			var sb strings.Builder
			for i := 0; i < rows; i++ {
				fmt.Fprintf(&sb, "interface e%d\n description a%d\n ip address 192.0.2.%d\n description b%d\n", i, i, i%250, i)
			}
			return sb.String()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			measure := func(rows, runs int) time.Duration {
				in := map[string]string{"Default_Input": tc.input(rows)}
				best := time.Duration(1<<62 - 1)
				for i := 0; i < runs; i++ {
					start := time.Now()
					if _, err := smhook.Parse(ct, in, nil); err != nil {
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
