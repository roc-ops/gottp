package memlimit

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/sandbox"
)

var keep [][]byte

// A heap that grows past the limit with live data fails the meter.
func TestMeterLiveGrowth(t *testing.T) {
	runtime.GC()
	done := make(chan error, 1)
	m := Start(8<<20, func(err error) { done <- err })
	defer m.Stop()
	keep = nil
	for i := 0; i < 64; i++ {
		keep = append(keep, make([]byte, 1<<20))
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrLimit) || !errors.Is(err, sandbox.ErrDisallowed) {
			t.Fatalf("err = %v, want ErrLimit and ErrDisallowed", err)
		}
		if !strings.Contains(err.Error(), "8 MiB") {
			t.Errorf("err = %q, want the limit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no error from 64 MiB of live data under an 8 MiB limit")
	}
	if m.Err() == nil {
		t.Error("Err() = nil after the meter fired")
	}
	keep = nil
}

// Garbage alone doesn't fail the meter.
func TestMeterGarbage(t *testing.T) {
	runtime.GC()
	m := Start(8<<20, func(err error) { t.Errorf("onExceed(%v) for garbage", err) })
	defer m.Stop()
	deadline := time.Now().Add(200 * time.Millisecond)
	var sink []byte
	for time.Now().Before(deadline) {
		sink = make([]byte, 1<<20)
		sink[0] = 1
	}
	_ = sink
	if err := m.Poll(); err != nil {
		t.Fatalf("Poll() = %v for garbage", err)
	}
}

func TestMeterCheck(t *testing.T) {
	m := Start(1<<20, func(error) {})
	defer m.Stop()
	if err := m.Check(1000, "small"); err != nil {
		t.Fatalf("Check(1000) = %v", err)
	}
	err := m.Check(2<<20, `"a" * 2097152 would make 2 MiB`)
	if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "would make 2 MiB") {
		t.Fatalf("Check(2 MiB) = %v", err)
	}
	var nilMeter *Meter
	if err := nilMeter.Check(1<<40, "x"); err != nil || nilMeter.Err() != nil || nilMeter.Poll() != nil {
		t.Fatal("a nil Meter limits something")
	}
	nilMeter.Stop()
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{100: "100 bytes", 1 << 30: "1 GiB", 1536: "1.5 KiB", 16 << 20: "16 MiB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}
