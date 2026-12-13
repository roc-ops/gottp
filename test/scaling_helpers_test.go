package test

import (
	"runtime"
	"testing"
	"time"
)

// scalingAttempts is how many times bestScalingRatio measures before it
// reports a ratio over the limit.
const scalingAttempts = 3

// bestScalingRatio runs measure, which times a small and a large input
// (each the best of several runs), up to scalingAttempts times, and
// returns the lowest large/small ratio, stopping at the first within
// limit (#335). Scheduler noise on a shared CI runner can inflate one
// attempt's ratio; a real regression from linear to quadratic inflates
// every attempt's, so it still fails.
func bestScalingRatio(t *testing.T, limit float64, measure func() (small, large time.Duration)) (ratio float64, small, large time.Duration) {
	t.Helper()
	ratio = -1
	for attempt := 1; attempt <= scalingAttempts; attempt++ {
		s, l := measure()
		r := float64(l) / float64(s)
		t.Logf("attempt %d: small %v, large %v, ratio %.1fx", attempt, s, l, r)
		if ratio < 0 || r < ratio {
			ratio, small, large = r, s, l
		}
		if ratio <= limit {
			break
		}
	}
	return ratio, small, large
}

// gcThenNow runs a full garbage collection and returns the time, to
// start one timed run of a scaling test (#852). A run inherits the
// collector's debt from the one before it: the garbage of a larger run
// (each of these tests times its large size first) is marked and swept
// during the next run, whenever the collector happens to get to it. Where
// spare cores run the collector beside the test, as on a developer
// machine, that is free; on a shared CI runner, or under GOMAXPROCS=1, it
// lands on whichever run is being timed. A test that subtracts an unbound
// template's time from a bound one's then sees that debt as most of a
// small difference: TestYANGLiteralEntryScalesLinearly812's 2,000-row
// side measured anywhere from 5 ms to 90 ms under GOMAXPROCS=1, putting
// linear code at 11x-150x against a 14x limit and hiding an injected
// quadratic (13.5x) on its third attempt. Collecting first, every run
// pays only for its own garbage: 10x-12x for the same code, and 48x-57x
// for the quadratic.
func gcThenNow() time.Time {
	runtime.GC()
	return time.Now()
}
