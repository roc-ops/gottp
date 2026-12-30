package test

import (
	"fmt"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"testing"
	"time"
)

// heapGuard is the most bytes of Go heap objects a test in this package
// may have. Several tests here (TestParseMemory*, TestParseAlloc*) make
// a value that only a memory limit stops, such as a string doubled in a
// loop; if a limit missed, that would grow until the machine ran out of
// memory. The guard stops the test binary at this size first (with
// -v the last test started is the one). GOTTP_HEAP_GUARD sets it in
// MiB (0 for none).
const heapGuard = 3 << 30

func TestMain(m *testing.M) {
	limit := uint64(heapGuard)
	if s := os.Getenv("GOTTP_HEAP_GUARD"); s != "" {
		mib, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			fmt.Fprintf(os.Stderr, "GOTTP_HEAP_GUARD=%q: %v\n", s, err)
			os.Exit(2)
		}
		limit = mib << 20
	}
	if limit > 0 {
		go guardHeap(limit)
	}
	os.Exit(m.Run())
}

// guardHeap reads the heap every millisecond and exits the process when
// it is over limit bytes, and still is after a collection (garbage an
// earlier test left doesn't count).
func guardHeap(limit uint64) {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	for range time.Tick(time.Millisecond) {
		if metrics.Read(s); s[0].Value.Uint64() <= limit {
			continue
		}
		runtime.GC()
		if metrics.Read(s); s[0].Value.Uint64() > limit {
			h := s[0].Value.Uint64()
			fmt.Fprintf(os.Stderr, "heap guard: the Go heap is at %d MiB, over the test package's %d MiB (a memory limit missed?); stopping\n", h>>20, limit>>20)
			os.Exit(3)
		}
	}
}
