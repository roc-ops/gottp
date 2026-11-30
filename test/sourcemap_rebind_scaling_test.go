package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// rebindTemplateWith has a parent macro with the given body and a tail
// line after the child group, so the tail line's merge_with_last puts the
// macro's copies of every saved child record in place of the originals and
// the source map rebinds each record to its copy (#187).
func rebindTemplateWith(body, mask string) string {
	return `<template>
<macro>
def f(data):
` + body + `
    return data
</macro>
<group name="interfaces*" macro="f">
interface {{ name | _start_ }}
 <group name="ipv4*">
 ipv4 address {{ ip }} {{ mask` + mask + ` }}
 </group>
 description {{ description }}
</group>
</template>`
}

// rebindTemplate's macro returns its data unchanged.
var rebindTemplate = rebindTemplateWith("    pass", "")

func rebindInput(n int) string {
	var sb strings.Builder
	sb.WriteString("interface a\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, " ipv4 address 10.%d.%d.%d 255.0.0.0\n", i>>16&255, i>>8&255, i&255)
	}
	sb.WriteString(" description foo\n")
	return sb.String()
}

// rebindNaNInput gives n child records of two kinds, alternating, each
// with a NaN mask, which reflect.DeepEqual never finds equal to itself.
func rebindNaNInput(n int) string {
	var sb strings.Builder
	sb.WriteString("interface a\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, " ipv4 address %c nan\n", "xy"[i%2])
	}
	sb.WriteString(" description foo\n")
	return sb.String()
}

// TestSourceMapRebindScalesLinearly guards the #187 rebind against a
// quadratic match of old and new child records: with the list unchanged
// (the in-order fast path), reversed (the hash-bucket path) and with
// records alike but for a NaN, which DeepEqual never finds equal. Before
// the fix, 10,000 child records took about 48 s; with it, a few hundred
// milliseconds at most.
//
// An 8x increase in child records costs about 7-11x when linear and 64x
// or more when quadratic; the 20x limit sits between. Each size is the
// best of several runs, the small size has 2,500 records so its time
// (~10 ms) isn't noise-dominated, and bestScalingRatio measures again
// when one attempt's ratio is over the limit, so a noisy runner doesn't
// fail it (#335): a CI run gave 21x from a 5 ms baseline of 1,250 records.
// A single run over an absolute limit (maxSmall, maxLarge) fails at once,
// with no retry, so a quadratic rebind fails in seconds.
func TestSourceMapRebindScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	for _, tc := range []struct {
		name, body, mask string
		input            func(int) string
		// want gives line k's (1-based) ResultPath suffix, "" for none.
		want func(n, k int) string
	}{
		{"unchanged", "    pass", "", rebindInput,
			func(n, k int) string { return fmt.Sprintf("[0].ipv4[%d]", k-1) }},
		{"reversed", "    if \"ipv4\" in data:\n        data[\"ipv4\"] = list(reversed(data[\"ipv4\"]))", "", rebindInput,
			func(n, k int) string { return fmt.Sprintf("[0].ipv4[%d]", n-k) }},
		{"NaN unchanged", "    pass", " | to_float", rebindNaNInput,
			func(n, k int) string { return fmt.Sprintf("[0].ipv4[%d]", k-1) }},
		// Two kinds of record, reordered and copied (dict(x): a reversed
		// list of the records themselves keeps their identity, #383): no
		// unique copy, so no path. Before sameValue, each NaN record opened
		// its own class and this was quadratic.
		{"NaN reversed", "    if \"ipv4\" in data:\n        data[\"ipv4\"] = [dict(x) for x in reversed(data[\"ipv4\"])]", " | to_float", rebindNaNInput,
			func(n, k int) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compiled, err := gottp.CompileTemplate(rebindTemplateWith(tc.body, tc.mask))
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			opts := &gottp.ParseOptions{EnableSourceMap: true}
			const (
				small       = 2500
				large       = small * 8
				maxSlowdown = 20.0
				// maxSmall and maxLarge are absolute limits a run fails at
				// at once, with no other run or attempt: linear, the sizes
				// take ~7 ms and ~60 ms on a laptop, and quadratic, ~3 s and
				// ~190 s (10,000 records took 48 s before #187), so a
				// regression fails in seconds instead of running the
				// retries into the test binary's timeout.
				maxSmall = 1 * time.Second
				maxLarge = 5 * time.Second
			)
			measure := func(n, runs int, limit time.Duration) time.Duration {
				inputs := gottp.Inputs{"Default_Input": tc.input(n)}
				best := time.Duration(1<<62 - 1)
				for i := 0; i < runs; i++ {
					start := time.Now()
					res, err := compiled.ParseWithValidation(inputs, nil, opts)
					if err != nil {
						t.Fatalf("parse %d: %v", n, err)
					}
					d := time.Since(start)
					if d > limit {
						t.Fatalf("source-map rebind scaling regressed: one parse of %d child records took %v (limit %v). "+
							"The #187 rebind has likely become quadratic again.", n, d, limit)
					}
					if d < best {
						best = d
					}
					lines := res.SourceMap.Inputs["Default_Input"].Lines
					for _, k := range []int{1, n / 2, n} {
						want := tc.want(n, k)
						got := ""
						for _, m := range lines[k].Matches {
							if strings.HasPrefix(m.GroupName, "ipv4") {
								got = m.ResultPath
							}
						}
						if want == "" && got != "" || want != "" && !strings.HasSuffix(got, want) {
							t.Fatalf("n=%d line %d: ResultPath %q, want suffix %q", n, k, got, want)
						}
					}
				}
				return best
			}

			// One small run first, which fails in seconds when the rebind
			// is quadratic, before any large run could take minutes. Then
			// large first, so the small size is timed with a warm
			// allocator (see TestParseGroupScalesLinearly).
			measure(small, 1, maxSmall)
			ratio, smallT, largeT := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
				l := measure(large, 3, maxLarge)
				return measure(small, 5, maxSmall), l
			})
			t.Logf("%d child records: %v; %d: %v; ratio %.1fx (linear would be %dx)",
				small, smallT, large, largeT, ratio, large/small)
			if ratio > maxSlowdown {
				t.Errorf("source-map rebind scaling regressed: %dx more child records cost %.1fx more time "+
					"(limit %.0fx), %v at %d. The #187 rebind has likely become quadratic again.",
					large/small, ratio, maxSlowdown, largeT, large)
			}
		})
	}
}

// BenchmarkSourceMapRebind10k parses 10,000 child records under a parent
// macro and a tail line with the source map on.
func BenchmarkSourceMapRebind10k(b *testing.B) {
	compiled, err := gottp.CompileTemplate(rebindTemplate)
	if err != nil {
		b.Fatal(err)
	}
	inputs := gottp.Inputs{"Default_Input": rebindInput(10000)}
	opts := &gottp.ParseOptions{EnableSourceMap: true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := compiled.ParseWithValidation(inputs, nil, opts); err != nil {
			b.Fatal(err)
		}
	}
}
