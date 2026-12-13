package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/smhook"
)

// #731: one parent record whose child list grows with every repeated
// parent line (interface e1, then N times " description dN" / " ip address
// ...": each description after a child is a merge_with_last record merged
// into the interface). What a source map adds over the same parse without
// one must grow linearly in N, with and without gate 1's detail. Before
// #731 the source map snapshotted the whole interface, child list
// included, and walked it again after every merge (snapshotShape,
// rebindCopies): 4 times the pairs added about 15 times the time. The
// added time is measured at 1,000 pairs and 4 times that; it may grow at
// most 1.75 times as fast as the pairs.
func TestSourceMapMergeWithLastScalesLinearly731(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const (
		smallPairs = 1000
		factor     = 4
		slack      = 1.75
		attempts   = 3
	)
	for _, tc := range []struct {
		name string
		tmpl string
	}{
		{"list child", "<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4*\">\n ip address {{ ip }}\n</group>\n</group>"},
		{"dict child", "<group name=\"ifs\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n</group>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			input := func(pairs int) gottp.Inputs {
				var sb strings.Builder
				sb.WriteString("interface e1\n")
				for i := 0; i < pairs; i++ {
					fmt.Fprintf(&sb, " description d%d\n ip address 192.0.2.%d\n", i, i%250)
				}
				return gottp.Inputs{"Default_Input": sb.String()}
			}
			best := func(runs int, parse func() error) time.Duration {
				b := time.Duration(1<<62 - 1)
				for i := 0; i < runs; i++ {
					start := gcThenNow()
					if err := parse(); err != nil {
						t.Fatal(err)
					}
					if d := time.Since(start); d < b {
						b = d
					}
				}
				return b
			}
			for _, sm := range []struct {
				name  string
				parse func(in gottp.Inputs) error
			}{
				{"source map", func(in gottp.Inputs) error {
					_, err := ct.ParseWithValidation(in, nil, &gottp.ParseOptions{EnableSourceMap: true})
					return err
				}},
				{"detail", func(in gottp.Inputs) error {
					_, err := smhook.Parse(ct, in, nil)
					return err
				}},
			} {
				t.Run(sm.name, func(t *testing.T) {
					added := func(pairs int) time.Duration {
						in := input(pairs)
						with := best(5, func() error { return sm.parse(in) })
						without := best(5, func() error {
							_, err := ct.ParseWithValidation(in, nil, nil)
							return err
						})
						if with <= without {
							return time.Microsecond
						}
						return with - without
					}
					limit := slack * factor
					ratio := -1.0
					for a := 1; a <= attempts && (ratio < 0 || ratio > limit); a++ {
						large, small := added(factor*smallPairs), added(smallPairs)
						r := float64(large) / float64(small)
						t.Logf("%d pairs: %v added; %d pairs: %v added; ratio %.1fx (attempt %d; linear is %dx)", smallPairs, small, factor*smallPairs, large, r, a, factor)
						if ratio < 0 || r < ratio {
							ratio = r
						}
					}
					if ratio > limit {
						t.Errorf("%dx more merge_with_last pairs cost %.1fx more source map time (limit %.0fx)", factor, ratio, limit)
					}
				})
			}
		})
	}
}
