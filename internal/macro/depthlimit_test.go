package macro

import (
	"math"
	"testing"
	"unsafe"
)

// TestDepthLimit: an int MaxDepth past an int32's range is the largest
// int32 (no limit in practice), and Limits keeps its size, so a Sandbox-off
// parse allocates what it did before the Sandbox's flags (#952).
func TestDepthLimit(t *testing.T) {
	for _, c := range []struct {
		in   int
		want int32
	}{{0, 0}, {-1, -1}, {1000, 1000}, {math.MaxInt32, math.MaxInt32}, {math.MaxInt32 + 1, math.MaxInt32}, {math.MinInt32 - 1, math.MinInt32}} {
		if got := DepthLimit(c.in); got != c.want {
			t.Errorf("DepthLimit(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	if got := ResolveLimits(true, Limits{MaxDepth: DepthLimit(math.MaxInt32 + 1)}); got.MaxDepth != SandboxMaxDepth || !got.SandboxDepth {
		t.Errorf("Sandbox with a huge MaxDepth: MaxDepth %d SandboxDepth %v, want %d true", got.MaxDepth, got.SandboxDepth, SandboxMaxDepth)
	}
	if s := unsafe.Sizeof(Limits{}); unsafe.Sizeof(0) == 8 && s != 56 {
		t.Errorf("Limits is %d bytes, want 56", s)
	}
}
