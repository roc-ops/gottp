package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// TestLookupGroupScalesLinearly guards lookup(group=...) against forming
// every earlier input's results on each call (#306 review): that made a
// parse of n inputs, each looking up a group of the first, quadratic
// (500 inputs 0.55 s, 2000 inputs 8.9 s). The lookup walks the results
// one by one and stops at the first that has the group, as TTP's does, and
// each input's results are formed once.
//
// 4x the inputs should cost about 4x the time; quadratic code costs 16x.
// A parse over the absolute limit fails at once. The ratio is retried, up
// to three times, so one noisy measurement can't fail the build.
func TestLookupGroupScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate(`<group name="m.{{ k }}">
map {{ k }} {{ v }}
</group>
<group name="g">
interface {{ n | lookup(group="m", add_field="f") }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	build := func(n int) gottp.Inputs {
		inputs := make(gottp.Inputs, n)
		for i := 0; i < n; i++ {
			inputs[fmt.Sprintf("in%06d", i)] = fmt.Sprintf("map k%d v%d\ninterface k0\n", i, i)
		}
		return inputs
	}
	const (
		small      = 500
		large      = small * 4
		maxRatio   = 9.0
		absLimit   = 2 * time.Second
		attempts   = 3
		bestOfRuns = 3
	)
	measure := func(n int) time.Duration {
		inputs := build(n)
		best := time.Duration(1<<62 - 1)
		for i := 0; i < bestOfRuns; i++ {
			start := time.Now()
			res, err := ct.Parse(inputs, nil, nil)
			d := time.Since(start)
			if err != nil {
				t.Fatalf("parse %d inputs: %v", n, err)
			}
			if d > absLimit {
				t.Fatalf("parse of %d inputs took %v (limit %v): lookup(group=...) is likely quadratic again", n, d, absLimit)
			}
			if i == 0 && n == small {
				// The lookup must find the first input's group.
				if got := fmt.Sprint(res); !strings.Contains(got, "f:map[v:v0]") {
					t.Fatalf("lookup found nothing: %.300s", got)
				}
			}
			best = min(best, d)
		}
		return best
	}
	var ratio float64
	for attempt := 1; attempt <= attempts; attempt++ {
		// Large first, so the small size runs on a warm allocator.
		l := measure(large)
		s := measure(small)
		ratio = float64(l) / float64(s)
		t.Logf("attempt %d: %d inputs %v, %d inputs %v, ratio %.1fx (linear 4x)", attempt, small, s, large, l, ratio)
		if ratio <= maxRatio {
			return
		}
	}
	t.Errorf("lookup(group=...) scaling: %dx the inputs cost %.1fx the time (limit %.0fx) in %d attempts", large/small, ratio, maxRatio, attempts)
}
