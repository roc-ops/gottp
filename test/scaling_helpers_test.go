package test

import (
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
