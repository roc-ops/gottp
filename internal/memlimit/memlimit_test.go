package memlimit

import (
	"errors"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/sandbox"
)

var keep [][]byte

// A heap that grows past the limit with live data fails the meter.
func TestMeterLiveGrowth(t *testing.T) {
	runtime.GC()
	done := make(chan error, 1)
	m := Start(0, 8<<20, func(err error) { done <- err })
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

// What was live at the last collection but is garbage when the Meter
// starts is not part of its base: the live heap the last collection
// found is out of date, and a parse that keeps more than the limit
// fails though the heap never grows past what it was.
func TestMeterStaleLive(t *testing.T) {
	keep = nil
	for i := 0; i < 96; i++ {
		keep = append(keep, make([]byte, 1<<20))
	}
	runtime.GC() // finds the 96 MiB live
	keep = nil   // garbage now, which that live count still has
	done := make(chan error, 1)
	m := Start(0, 16<<20, func(err error) { done <- err })
	defer m.Stop()
	for i := 0; i < 64; i++ {
		keep = append(keep, make([]byte, 1<<20))
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("err = %v, want ErrLimit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no error from 64 MiB kept under a 16 MiB limit after 96 MiB became garbage")
	}
	keep = nil
}

// A heap that settles over the limit fails the meter, though a
// collection that ran while it grew could not tell: what was allocated
// while it marked (another goroutine's garbage, made fast) left what it
// surely found live under the limit, and the parse then stopped growing,
// so the heap never again passed the trigger that collection set (#952
// round 17: CI's TestMeterStaleLive and TestMeterLiveGrowth under -race).
func TestMeterSettlesOver(t *testing.T) {
	runtime.GC()
	var calls atomic.Int32
	collectNow = func() collection {
		c := collect()
		if calls.Add(1) == 1 {
			c.lower = 0 // all it marked was allocated while it marked
		}
		return c
	}
	defer func() { collectNow = collect }()
	done := make(chan error, 1)
	m := Start(0, 16<<20, func(err error) { done <- err })
	defer m.Stop()
	m.mu.Lock() // no tick while the heap grows; the next one sees it all
	keep = nil
	for i := 0; i < 48; i++ {
		keep = append(keep, make([]byte, 1<<20))
	}
	m.mu.Unlock()
	select {
	case err := <-done:
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("err = %v, want ErrLimit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no error from 48 MiB kept under a 16 MiB limit once it stopped growing (%d collections)", calls.Load())
	}
	keep = nil
}

// Garbage alone doesn't fail the meter.
func TestMeterGarbage(t *testing.T) {
	runtime.GC()
	m := Start(0, 8<<20, func(err error) { t.Errorf("onExceed(%v) for garbage", err) })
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

func what(s string) func() string { return func() string { return s } }

// Check against a ParseMemory compares with the heap as it is.
func TestMeterCheck(t *testing.T) {
	m := Start(0, 1<<20, func(error) {})
	defer m.Stop()
	if err := m.Check(1000, what("small")); err != nil {
		t.Fatalf("Check(1000) = %v", err)
	}
	err := m.Check(2<<20, what(`"a" * 2097152 would make 2 MiB`))
	if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "would make 2 MiB") || !strings.Contains(err.Error(), "ParseMemory") {
		t.Fatalf("Check(2 MiB) = %v", err)
	}
	var nilMeter *Meter
	if err := nilMeter.Check(1<<40, what("x")); err != nil || nilMeter.Err() != nil || nilMeter.Poll() != nil {
		t.Fatal("a nil Meter limits something")
	}
	nilMeter.Stop()
	if Start(0, 0, nil) != nil || Start(-1, -1, nil) != nil {
		t.Fatal("Start with no limit is not nil")
	}
}

// Check against a ParseMemory sees a value made and kept since the last
// tick: it reads the heap now.
func TestMeterCheckCurrentHeap(t *testing.T) {
	runtime.GC()
	m := Start(0, 32<<20, func(error) {})
	defer m.Stop()
	m.Pause() // no tick: only Check reads the heap
	m.Resume()
	keep = [][]byte{make([]byte, 24<<20)}
	if err := m.Check(16<<20, what("16 MiB more")); !errors.Is(err, ErrLimit) {
		t.Fatalf("Check(16 MiB) with 24 MiB kept under 32 MiB = %v", err)
	}
	keep = nil
	runtime.GC()
	if err := m.Check(16<<20, what("16 MiB more")); err != nil {
		t.Fatalf("Check(16 MiB) after the 24 MiB is freed = %v", err)
	}
}

// The ParseAlloc budget counts what Check is asked for, of this Meter
// alone, with no watcher; values the parse holds fail it once they are
// more than the budget.
func TestMeterAlloc(t *testing.T) {
	m := Start(64<<20, 0, nil)
	defer m.Stop()
	if m.done != nil {
		t.Fatal("a ParseAlloc-only Meter watches the heap")
	}
	other := Start(64<<20, 0, nil) // another parse's
	var held [][]byte
	for i := 0; i < 3; i++ {
		if err := m.Check(20<<20, what("20 MiB")); err != nil {
			t.Fatalf("Check %d of 20 MiB = %v", i, err)
		}
		held = append(held, make([]byte, 20<<20))
	}
	err := m.Check(20<<20, what("the fourth 20 MiB"))
	if !errors.Is(err, ErrLimit) || !errors.Is(err, sandbox.ErrDisallowed) || !strings.Contains(err.Error(), "the fourth 20 MiB") || !strings.Contains(err.Error(), "MacroLimits.ParseAlloc") {
		t.Fatalf("fourth Check = %v", err)
	}
	if err := m.Check(Small-1, what("small")); err != nil {
		t.Fatalf("a small value counts: %v", err)
	}
	if err := other.Check(20<<20, what("20 MiB")); err != nil {
		t.Fatalf("another parse's Meter counts this one's: %v", err)
	}
	if err := m.Check(100<<10, what("100 KiB")); err != nil {
		t.Fatalf("Check(100 KiB) with 4 MiB left = %v", err)
	}
	runtime.KeepAlive(held)
}

// When the count would go over the budget but the values counted have
// been freed (s = s + line in a loop), the count starts again from the
// live heap, and the parse goes on.
func TestMeterRebase(t *testing.T) {
	m := Start(64<<20, 0, nil)
	defer m.Stop()
	var sink []byte
	for i := 0; i < 20; i++ {
		if err := m.Check(20<<20, what("20 MiB")); err != nil {
			t.Fatalf("Check %d of 20 MiB, none kept = %v", i, err)
		}
		sink = make([]byte, 20<<20)
		sink[0] = 1
	}
	_ = sink
	if err := m.Check(65<<20, what("65 MiB")); err == nil {
		t.Fatal("a value over the whole budget fits")
	}
}

// Junk never fails a parse, and doesn't count toward a failure: with
// other work holding more than the budget, the garbage measured
// collects nothing (collecting can't help), and the parse's own small
// values still fit (#952 reviews r952r M1, r952s M1). When the heap
// passes the ceiling with garbage and the live heap fits, it collects
// and starts the count from there, as a rebase does.
func TestMeterJunk(t *testing.T) {
	const budget = 16 << 20
	other := make([][]byte, 2*budget>>20)
	for i := range other {
		other[i] = make([]byte, 1<<20)
	}
	runtime.GC()
	m := Start(budget, 0, nil)
	cycles := gcCycles()
	for i := 0; i < 200; i++ {
		m.Junk(1<<20, 0)
	}
	// A held Junk collects once what it measured since the hold began
	// passes the ceiling (at most junkPast after its last collection),
	// and no sooner: these calls take far less than a collection, so
	// the wait keeps it from collecting in the last 16th below the
	// ceiling.
	if got := gcCycles() - cycles; got > 200/(budget>>20)+2 {
		t.Errorf("200 MiB of garbage measured beside other work holding twice the budget collected %d times, want at most %d (one a budget of it)", got, 200/(budget>>20)+2)
	}
	if used := m.Counted(); used != 0 {
		t.Errorf("counted %d bytes, want 0: measured garbage counts toward no failure", used)
	}
	if err := m.Check(Small, what("64 KiB")); err != nil {
		t.Fatalf("a small value of the parse's own: %v", err)
	}
	if err := m.Err(); err != nil {
		t.Fatal(err)
	}
	m.Stop()
	runtime.KeepAlive(other)
	other = nil
	runtime.GC()

	// Garbage counted, then garbage measured, with the runtime not
	// collecting: once the heap passes the ceiling, the collection finds
	// it nearly empty, and the count starts from it.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	m = Start(budget, 0, nil)
	defer m.Stop()
	if err := m.Check(budget-Small, what("fill")); err != nil {
		t.Fatal(err)
	}
	cycles = gcCycles()
	var sink []byte
	for i := 0; i < 2*budget>>20; i++ {
		sink = make([]byte, 1<<20)
		sink[0] = 1
		m.Junk(1<<20, 0)
	}
	_ = sink
	if gcCycles() == cycles {
		t.Error("twice the budget of garbage measured collected nothing")
	}
	if used := m.Counted(); used > budget/2 {
		t.Errorf("counted %d MiB after a collection of garbage, want the live heap", used>>20)
	}
	m.Stop()

	// Other work holding twice the budget, the runtime not collecting:
	// Junk still collects the parse's garbage each time about a budget
	// of it is measured, so it doesn't grow with what other work holds
	// (#952 review r952t M-b).
	other = make([][]byte, 2*budget>>20)
	for i := range other {
		other[i] = make([]byte, 1<<20)
	}
	m = Start(budget, 0, nil)
	cycles = gcCycles()
	for i := 0; i < 4*budget>>20; i++ {
		sink = make([]byte, 1<<20)
		sink[0] = 1
		m.Junk(1<<20, 0)
		time.Sleep(time.Millisecond)
	}
	if got := gcCycles() - cycles; got < 3 {
		t.Errorf("four budgets of garbage measured beside other work holding twice the budget collected %d times, want at least 3", got)
	}
	if used := m.Counted(); used != 0 {
		t.Errorf("counted %d bytes, want 0", used)
	}
	m.Stop()
	runtime.KeepAlive(other)
	other = nil

	// Other work holding just under the budget: a held collection
	// doesn't rebase the count on what other work holds, which would
	// end the hold and collect every few MiB of garbage (12 collections
	// here where 4 do; 68 where 16 do beside 60 MiB held at a 64 MiB
	// budget).
	runtime.GC()
	_, base := heap()
	other = make([][]byte, (budget*15/16-int64(base))>>20)
	for i := range other {
		other[i] = make([]byte, 1<<20)
	}
	runtime.GC()
	m = Start(budget, 0, nil)
	cycles = gcCycles()
	for i := 0; i < 4*budget>>20; i++ {
		sink = make([]byte, 1<<20)
		sink[0] = 1
		m.Junk(1<<20, 0)
		time.Sleep(time.Millisecond)
	}
	if got := gcCycles() - cycles; got > 8 {
		t.Errorf("four budgets of garbage measured beside other work holding nearly the budget collected %d times, want at most 8 (one a budget of it)", got)
	}
	runtime.KeepAlive(other)
}

// A hold's bound doesn't wait on how long its collections take (#952
// review r952u M1: beside a pointer-dense heap, one took 20-120 ms, and
// waiting four times that let a join reach 1.7 to 7.1 times the
// budget), and what the runtime's own collection marked while a join
// made garbage counts as the join's garbage, not other work's (beside
// 48 MiB of nodes at 64 MiB, it reached 1.16 times the budget).
func TestMeterJunkHold(t *testing.T) {
	const budget = 16 << 20
	// Only the collections Junk forces: one the runtime ends between
	// the setup below and Junk's call would start Junk from the real
	// heap instead (it did under -race).
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()

	// Entered from the runtime's own collection, nothing tells other
	// work's heap from what was made while it marked: all is junk.
	m.junkFrom(2*budget, false, 0)
	if !m.junkNo.Load() || m.junk.Load() != 2*budget {
		t.Fatalf("held %v with junk %d MiB, want held with all 32 MiB", m.junkNo.Load(), m.junk.Load()>>20)
	}
	// A collection the caller waited for finds what other work holds.
	m.junkFrom(2*budget, true, 0)
	if !m.junkNo.Load() || m.junk.Load() != 0 || m.junkBy.Load() != 2*budget {
		t.Fatalf("held %v with junk %d, other work %d MiB, want held from 0 beside 32 MiB", m.junkNo.Load(), m.junk.Load(), m.junkBy.Load()>>20)
	}
	// The runtime's next collection: past that is junk.
	m.junkFrom(2*budget+3<<20, false, 0)
	if !m.junkNo.Load() || m.junk.Load() != 3<<20 {
		t.Fatalf("held %v with junk %d bytes, want 3 MiB", m.junkNo.Load(), m.junk.Load())
	}
	// Other work let go of most of it.
	m.junkFrom(budget/4, false, 0)
	if m.junkNo.Load() || m.junkBy.Load() != -1 {
		t.Fatalf("held %v beside %d, want no hold", m.junkNo.Load(), m.junkBy.Load())
	}

	// Held, waiting long past now: past the ceiling it still collects.
	m.junkFrom(2*budget, true, 0)
	m.junkAt.Store(time.Now().Add(time.Hour).UnixNano())
	m.junkGC.Store(gcCycles())
	cycles := gcCycles()
	m.Junk(budget-budget/32, 0)
	if got := gcCycles() - cycles; got != 0 {
		t.Errorf("held, within the ceiling, waiting: collected %d times, want 0", got)
	}
	m.junkFrom(2*budget, true, 0)
	m.junkAt.Store(time.Now().Add(time.Hour).UnixNano())
	m.junkGC.Store(gcCycles())
	cycles = gcCycles()
	m.junkTo.Store(time.Now().Add(time.Hour).UnixNano())
	m.Junk(budget+1, 0)
	if got := gcCycles() - cycles; got != 0 {
		t.Errorf("held past the ceiling, within junkPast of the last collection: collected %d times, want 0", got)
	}
	// Below a budget of 64 MiB the wait is shorter, in step with the
	// budget: 1.25 ms at 16 MiB (#952 review
	// r952v M1: 5 ms of a toString's garbage took a join beside a held
	// heap to 1.44 times an 8 MiB budget).
	for _, c := range []struct {
		budget int64
		want   time.Duration
	}{{MinBudget, junkPast / 4}, {32 << 20, junkPast / 2}, {64 << 20, junkPast}, {128 << 20, junkPast}, {1 << 30, junkPast}} {
		if got := (&Meter{alloc: c.budget}).junkWait(); got < c.want-time.Microsecond || got > c.want+time.Microsecond {
			t.Errorf("junkWait at a %d MiB budget is %v, want %v", c.budget>>20, got, c.want)
		}
	}
	m.junkFrom(2*budget, true, 0)
	m.junkAt.Store(time.Now().Add(time.Hour).UnixNano())
	m.junkTo.Store(0)
	m.junkGC.Store(gcCycles())
	cycles = gcCycles()
	// junkTo is junkWait after the collection ended, which is between
	// these two times however long the runner takes (#952 review r952v
	// N1: one read after the call could find it past).
	before := time.Now().UnixNano()
	m.Junk(budget+1, 0)
	after := time.Now().UnixNano()
	if got := gcCycles() - cycles; got == 0 {
		t.Error("held past the ceiling, junkPast after the last collection: collected nothing")
	}
	if wait := int64(m.junkWait()); m.junkTo.Load() < before+wait || m.junkTo.Load() > after+wait {
		t.Errorf("after a held collection junkTo is %v after the call began and %v after it ended, want junkWait (%v) after the collection", time.Duration(m.junkTo.Load()-before), time.Duration(m.junkTo.Load()-after), m.junkWait())
	}
}

// TestMeterJunkAhead: a held Junk, waiting its fifth of the time or
// junkWait after its last collection, collects all the same when what
// the next measure would find (one call's garbage, more than a 16th of
// the budget, which the 16th below the ceiling can't cover) would take
// it within that 16th, since no measure can split that call (#952
// review r952w M1: a join peaked at the ceiling plus a call's garbage,
// 2.05 times a 16 MiB budget at 16 MB a call). Waiting junkWait for it
// let a join whose calls made nothing and 7.9 MB in turn reach 4.33
// times a 16 MiB budget (#952 review r952x M1). Next garbage of a 16th
// or less changes nothing: a goroutine's 1 MiB values, measured as a
// join's, collected ahead at every refill and made a join beside it
// force 100 collections (TestParseAllocJoinOtherWork).
func TestMeterJunkAhead(t *testing.T) {
	const budget = 16 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()
	for _, c := range []struct {
		name    string
		n, next int64
		recent  bool // within junkWait of the last collection
		want    bool
	}{
		{"a call's garbage past the ceiling", budget / 2, budget, false, true},
		{"a call's garbage past the ceiling, within junkWait", budget / 2, budget, true, true},
		// Less than a 16th measured since the last collection: the next
		// call takes the count past the ceiling by that much at most, so
		// it isn't collected for again (#952 review r952y M1).
		{"a call's garbage past the ceiling, a 32nd since the last collection", budget / 32, budget, false, false},
		{"a call's garbage into the last 16th", budget / 2, budget / 2, true, true},
		{"a call's garbage, the count past the ceiling, within junkWait", budget + 1, budget / 8, true, true},
		{"a call's garbage short of the last 16th", budget / 4, budget / 2, true, false},
		{"small next garbage", budget - budget/32, budget / 128, false, false},
		{"next garbage of a 16th", budget - budget/32, budget / 16, false, false},
		{"a call's garbage within the ceiling", budget / 32, budget / 32, false, false},
	} {
		m.junkFrom(2*budget, true, 0)
		m.junkAt.Store(time.Now().Add(time.Hour).UnixNano())
		m.junkTo.Store(0)
		if c.recent {
			m.junkTo.Store(time.Now().Add(time.Hour).UnixNano())
		}
		m.junkGC.Store(gcCycles())
		cycles := gcCycles()
		got := m.Junk(c.n, c.next)
		if n := gcCycles() - cycles; (n > 0) != c.want || got != c.want {
			t.Errorf("%s: held and waiting, collected %d times (Junk said %v), want a collection %v", c.name, n, got, c.want)
		}
	}
	// The ceiling Junk counts toward is a junkReserve-th of the budget
	// lower: a call's garbage that would take the count to within a
	// 64th of the budget of the meter's last 16th is collected ahead of,
	// one that stops a 64th short of the reserve isn't (#952 review
	// r952z M2: calls just under a 16th passed an eighth over the
	// budget by the parse's own growth).
	for _, c := range []struct {
		name string
		gap  int64 // what the count and next stop short of the meter's last 16th
		want bool
	}{
		{"a call's garbage into the reserve", budget / 64, true},
		{"a call's garbage short of the reserve", budget/junkReserve + budget/64, false},
	} {
		m.junkFrom(2*budget, true, 0)
		m.junkAt.Store(time.Now().Add(time.Hour).UnixNano())
		m.junkTo.Store(time.Now().Add(time.Hour).UnixNano())
		m.junkGC.Store(gcCycles())
		const next = budget / 8
		n := m.ceiling() - budget/16 - c.gap - next - m.used.Load()
		cycles := gcCycles()
		got := m.Junk(n, next)
		if k := gcCycles() - cycles; (k > 0) != c.want || got != c.want {
			t.Errorf("%s: collected %d times (Junk said %v), want a collection %v", c.name, k, got, c.want)
		}
	}
}

// Made counts a value already made: when it takes the count past the
// budget, the live heap it counts from holds the value, so the value
// isn't counted twice. Check of the same value, asked after it is made,
// counts it twice and fails.
func TestMeterMade(t *testing.T) {
	const size = 24 << 20
	runtime.GC()
	_, live := heap()
	alloc := int64(live) + size*3/2
	for _, made := range []bool{true, false} {
		runtime.GC()
		m := Start(alloc, 0, nil)
		if err := m.Check(alloc-1, what("fill")); err != nil {
			t.Fatal(err)
		}
		v := make([]byte, size)
		v[0] = 1
		var err error
		if made {
			err = m.Made(size, what("24 MiB made"))
		} else {
			err = m.Check(size, what("24 MiB made"))
		}
		if made && err != nil {
			t.Errorf("Made of a value in half again its size = %v", err)
		}
		if !made && err == nil {
			t.Errorf("Check of a value already made, in half again its size: no error")
		}
		runtime.KeepAlive(v)
		m.Stop()
	}
	// A value made that the budget can't hold fails.
	runtime.GC()
	_, live = heap()
	m := Start(int64(live)+size/2, 0, nil)
	defer m.Stop()
	if err := m.Check(int64(live)+size/2-1, what("fill")); err != nil {
		t.Fatal(err)
	}
	v := make([]byte, size)
	v[0] = 1
	if err := m.Made(size, what("24 MiB made")); err == nil {
		t.Error("Made of a value twice the budget left: no error")
	}
	runtime.KeepAlive(v)
}

// When other work holds most of the budget, a loop of garbage (s = s +
// line) doesn't collect the heap on every value: after a count from the
// live heap, the next waits for an eighth of the budget more (#952
// review r952d M3). A value kept still fails, within that eighth.
func TestMeterRebaseNearFullHeap(t *testing.T) {
	const budget = 64 << 20
	runtime.GC()
	_, live := heap()
	if live > budget/4 {
		t.Skipf("the live heap, %d MiB, leaves too little of the budget", live>>20)
	}
	// Other work's values: all the budget but the live heap, a 4 MiB
	// value and 4 MiB less a little, so after a count the next 4 MiB
	// value doesn't fit (the last is garbage by then).
	other := make([]*[1024]byte, (budget-8<<20-int(live)+256<<10)/1024)
	for i := range other {
		other[i] = new([1024]byte)
	}
	m := Start(budget, 0, nil)
	defer m.Stop()
	c0 := gcCycles()
	var sink []byte
	for i := 0; i < 200; i++ {
		if err := m.Check(4<<20, what("4 MiB")); err != nil {
			t.Fatalf("Check %d of 4 MiB, none kept = %v", i, err)
		}
		sink = make([]byte, 4<<20)
		sink[0] = 1
	}
	// 800 MiB counted, an eighth of the budget (8 MiB) between counts:
	// 100 collections, and the runtime's own.
	if n := gcCycles() - c0; n > 140 {
		t.Errorf("200 values of 4 MiB, none kept, ran %d collections", n)
	}
	var held [][]byte
	for i := 0; ; i++ {
		if err := m.Check(4<<20, what("4 MiB kept")); err != nil {
			break
		}
		if i*4<<20 > budget/8+8<<20 {
			t.Fatalf("%d values of 4 MiB kept, more than an eighth of the budget past it, and no error", i+1)
		}
		held = append(held, make([]byte, 4<<20))
	}
	runtime.KeepAlive(other)
	runtime.KeepAlive(held)
	_ = sink
}

// When the live heap leaves a quarter of the budget, a loop of garbage
// (whose collections find the live heap no bigger) collects once for
// that quarter and an eighth more, not once for the quarter (#952 review r952f: a loop over a Map that fills most of the
// budget ran twice the collections). A value kept still fails within an
// eighth past the budget.
func TestMeterRebaseInterval(t *testing.T) {
	const budget = 64 << 20
	runtime.GC()
	_, live := heap()
	if live > budget/8 {
		t.Skipf("the live heap, %d MiB, leaves too little of the budget", live>>20)
	}
	other := make([]*[1024]byte, (budget*3/4-int(live))/1024)
	for i := range other {
		other[i] = new([1024]byte)
	}
	m := Start(budget, 0, nil)
	defer m.Stop()
	s0 := gc.started.Load()
	var sink []byte
	for i := 0; i < 200; i++ {
		if err := m.Check(4<<20, what("4 MiB")); err != nil {
			t.Fatalf("Check %d of 4 MiB, none kept = %v", i, err)
		}
		sink = make([]byte, 4<<20)
		sink[0] = 1
	}
	// 800 MiB counted, about 24 MiB between collections: 34 (and 50
	// with 16 MiB).
	if n := gc.started.Load() - s0; n > 40 {
		t.Errorf("200 values of 4 MiB, none kept, collected %d times", n)
	}
	var held [][]byte
	for i := 0; ; i++ {
		if err := m.Check(4<<20, what("4 MiB kept")); err != nil {
			break
		}
		if i*4<<20 > budget/4+budget/8+4<<20 {
			t.Fatalf("%d values of 4 MiB kept, more than an eighth of the budget past it, and no error", i+1)
		}
		held = append(held, make([]byte, 4<<20))
	}
	runtime.KeepAlive(other)
	runtime.KeepAlive(held)
	_ = sink
}

// Fits tests a value against what is left of the budget without
// spending it.
func TestMeterFits(t *testing.T) {
	m := Start(64<<20, 0, nil)
	defer m.Stop()
	for i := 0; i < 10; i++ {
		if err := m.Fits(50<<20, what("50 MiB")); err != nil {
			t.Fatalf("Fits %d of 50 MiB = %v", i, err)
		}
	}
	if err := m.Check(50<<20, what("50 MiB")); err != nil {
		t.Fatalf("Check after Fits = %v", err)
	}
	held := make([]byte, 50<<20)
	err := m.Fits(20<<20, what("20 MiB more"))
	if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "20 MiB more") || !strings.Contains(err.Error(), "MacroLimits.ParseAlloc") {
		t.Fatalf("Fits over the budget = %v", err)
	}
	if err := m.Check(10<<20, what("10 MiB")); err != nil {
		t.Fatalf("a failed Fits spent the budget: %v", err)
	}
	if err := m.Fits(Small-1, what("small")); err != nil {
		t.Fatalf("a small value is tested: %v", err)
	}
	runtime.KeepAlive(held)
}

// A Fits that rebases counts nothing, and leaves the next rebase where
// a Check would: at the budget while the live heap is well under it. It
// set the floor to the live heap and the value it asked about, so the
// values kept after it went on unchecked (and the old copies of a list
// grown an item at a time uncollected) an eighth past that (#952 review
// r952i).
func TestMeterFitsFloor(t *testing.T) {
	const budget = 256 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	if err := m.Check(100<<20, what("100 MiB")); err != nil {
		t.Fatal(err)
	}
	if err := m.Fits(240<<20, what("240 MiB")); err != nil {
		t.Fatalf("Fits of 240 MiB, little kept = %v", err)
	}
	if c := m.ceiling(); c != budget {
		t.Fatalf("after a Fits that rebased, the next rebase is at %d MiB, want the budget, %d MiB", c>>20, budget>>20)
	}
	var held [][]byte
	for {
		if err := m.Check(4<<20, what("4 MiB kept")); err != nil {
			break
		}
		held = append(held, make([]byte, 4<<20))
		if len(held)*4<<20 > budget+8<<20 {
			t.Fatalf("%d MiB kept after a Fits, and no error", len(held)*4)
		}
	}
	runtime.KeepAlive(held)
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{100: "100 bytes", 1 << 30: "1 GiB", 1536: "1.5 KiB", 16 << 20: "16 MiB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

// Meters that tick while others start, pause, resume and stop share no
// state but under their lock: Start's first tick could run before Start
// had stored its timer, a nil Reset (PR #952's CI). Run with -race.
func TestMeterStartStopRace(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				m := Start(1<<30, 1<<30, func(error) {})
				if i%3 == 0 {
					time.Sleep(3 * Tick)
				}
				m.Pause()
				m.Resume()
				_ = m.Poll()
				m.Stop()
				m.Stop()
			}
		}()
	}
	wg.Wait()
}

// Garbage is Junk for what a script's checks didn't count (#959): near
// the ceiling it collects once a 32nd of the budget has been measured
// since the last collection, not at every check (a Map's spread at its
// budget took 86 s collecting at each), and its collections leave the
// count's floor and the rebases' churn as they were, so the ceiling
// doesn't rise to an eighth past the budget for values the script keeps.
func TestMeterGarbageBetweenChecks(t *testing.T) {
	const budget = 16 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	_, base := heap()
	m := Start(budget, 0, nil)
	defer m.Stop()
	// The script holds what it counted, up to the last 16th.
	held := make([]byte, budget*15/16-int64(base))
	for i := range held {
		held[i] = 1
	}
	if err := m.Check(int64(len(held)), what("fill")); err != nil {
		t.Fatal(err)
	}
	floor := m.floor.Load()
	cycles := gcCycles()
	var sink []byte
	const steps = 2 * budget / Small
	for i := 0; i < steps; i++ {
		sink = make([]byte, Small)
		sink[0] = 1
		m.Garbage(Small, Small)
	}
	_ = sink
	got := gcCycles() - cycles
	if got == 0 {
		t.Error("twice the budget of garbage measured at the ceiling collected nothing")
	}
	if most := int64(2*junkReserve + 2); int64(got) > most {
		t.Errorf("twice the budget of garbage, %d checks, collected %d times, want at most %d (one a 32nd of the budget)", steps, got, most)
	}
	if m.churn.Load() || m.live.Load() != 0 {
		t.Errorf("Garbage's collections set churn %v and the last live heap %d, want them left as they were", m.churn.Load(), m.live.Load())
	}
	if m.floor.Load() != floor {
		t.Errorf("Garbage's collections set the count's floor %d, want %d", m.floor.Load(), floor)
	}
	if err := m.Err(); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(held)
}

// The live heap Garbage collects to is the process's: other parses'
// values and the host's are in it, so its collections never raise the
// count to it (#959 review r1016a M1: raising it failed 2 of 6 parses
// keeping a third of their budget each, run 3 at once, and every parse
// beside a host holding 40 MiB). A check that fits in what the parse
// counted passes.
func TestMeterGarbageLeavesOthersHeap(t *testing.T) {
	const budget = 16 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()
	// Other work's, never counted: a quarter past the budget.
	held := make([]byte, budget*5/4)
	for i := range held {
		held[i] = 1
	}
	if err := m.Check(budget/4, what("own")); err != nil {
		t.Fatal(err)
	}
	// The checks measured it as allocated past what they counted.
	if !m.Garbage(int64(len(held)), Small) {
		t.Fatal("garbage past the budget collected nothing")
	}
	if used := m.used.Load(); used > budget/4 {
		t.Errorf("count %d after a collection found %d live, want what the parse counted, %d", used, len(held), budget/4)
	}
	if err := m.Check(budget/2, what("more")); err != nil {
		t.Errorf("a check that fits in the parse's own count failed beside other work's heap: %v", err)
	}
	runtime.KeepAlive(held)
}

// Peak tests what a value holds at once against the budget, beside the
// live heap, and counts nothing: a value bigger than the budget fails
// without a collection (#959 review r1016a S3), one that fits passes,
// and one that the live heap leaves no room for fails, though it is
// within the eighth past the budget a count may go (#959 review r1016a
// M3: a spread of a spread peaked at 1.38 times its budget with it).
func TestMeterPeak(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	cycles := gcCycles()
	if err := m.Peak(budget+1, what("past")); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "past") {
		t.Fatalf("Peak past the budget = %v", err)
	}
	if got := gcCycles() - cycles; got != 0 {
		t.Errorf("Peak past the budget collected %d times, want none", got)
	}
	if err := m.Peak(40<<20, what("40 MiB")); err != nil {
		t.Fatalf("Peak of 40 MiB, little live = %v", err)
	}
	if used := m.used.Load(); used != 0 {
		t.Errorf("Peak counted %d, want nothing", used)
	}
	if err := m.Peak(Small-1, what("small")); err != nil {
		t.Fatalf("a small value is tested: %v", err)
	}
	held := make([]byte, 40<<20)
	for i := range held {
		held[i] = 1
	}
	if err := m.Check(int64(len(held)), what("held")); err != nil {
		t.Fatal(err)
	}
	if err := m.Peak(30<<20, what("30 MiB more")); !errors.Is(err, ErrLimit) {
		t.Errorf("Peak of 30 MiB beside 40 MiB live, at 64 MiB = %v, want ErrLimit", err)
	}
	runtime.KeepAlive(held)
	var nilm *Meter
	if err := nilm.Peak(budget*2, what("nil")); err != nil {
		t.Errorf("nil Meter's Peak = %v", err)
	}
}

// PeakAfter collects when its whole peak is more than Room, as Peak
// does, and then fails only when the live heap leaves no room for what
// is held past a collection (#959 review r1016h M1): 30 MiB beside 40
// MiB live fails at 64 MiB, as Peak, but passes when 16 MiB of it is
// what a collection frees, and the collection runs. What is held past
// it is read once the heap is collected, from the heap's goal then: one
// read before, from the goal of a heap holding other work's garbage,
// passed sixteen arrays pushed full at 1.18 times the budget.
func TestMeterPeakAfter(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	held := make([]byte, 40<<20)
	for i := range held {
		held[i] = 1
	}
	if err := m.Check(int64(len(held)), what("held")); err != nil {
		t.Fatal(err)
	}
	fixed := func(n int64) func() int64 { return func() int64 { return n } }
	if err := m.PeakAfter(30<<20, fixed(30<<20), what("all held")); !errors.Is(err, ErrLimit) {
		t.Errorf("PeakAfter of 30 MiB, all held, beside 40 MiB live = %v, want ErrLimit", err)
	}
	cycles := gcCycles()
	var readAt uint64
	after := func() int64 { readAt = gcCycles(); return 14 << 20 }
	if err := m.PeakAfter(30<<20, after, what("14 held")); err != nil {
		t.Errorf("PeakAfter of 30 MiB, 14 held past a collection, beside 40 MiB live = %v", err)
	}
	if gcCycles() == cycles {
		t.Error("PeakAfter past Room collected nothing")
	}
	if readAt == cycles {
		t.Error("PeakAfter read what is held past its collection before it collected")
	}
	if err := m.PeakAfter(30<<20, fixed(40<<20), what("after past n")); !errors.Is(err, ErrLimit) {
		t.Errorf("PeakAfter with after past n = %v, want n's ErrLimit", err)
	}
	runtime.KeepAlive(held)
}

// Room is what is left below the ceiling of the count and the garbage
// measured since the last collection.
func TestMeterRoom(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	m := Start(budget, 0, nil)
	defer m.Stop()
	if err := m.Check(8<<20, what("8 MiB")); err != nil {
		t.Fatal(err)
	}
	room := m.Room()
	if want := min(m.ceiling(), budget) - m.used.Load(); room != want {
		t.Fatalf("Room = %d, want the budget less the count, %d", room, want)
	}
	if m.Garbage(Small, Small) {
		t.Fatal("a 64 KiB of garbage collected")
	}
	junk := m.junk.Load()
	if junk < Small {
		t.Fatalf("garbage measured %d, want at least the 64 KiB given", junk)
	}
	if got, want := m.Room(), max(room-junk, 0); got != want {
		t.Errorf("Room after %d of garbage = %d, want %d", junk, got, want)
	}
	if (*Meter)(nil).Room() != 0 || Start(0, 0, nil).Room() != 0 {
		t.Error("Room without a ParseAlloc budget is not 0")
	}
}

// Room stops at the budget, though a rebase's floor takes the ceiling
// an eighth past it: a spread of 4.3 million items at 256 MiB, asked
// against the ceiling, peaked at 1.31 times the budget (#959).
func TestMeterRoomStopsAtBudget(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	m.used.Store(budget / 2)
	m.floor.Store(budget)
	if m.ceiling() <= budget {
		t.Fatalf("ceiling %d with a floor at the budget, want past it", m.ceiling())
	}
	if got, want := m.Room(), int64(budget/2)-max(m.junk.Load(), 0); got != want {
		t.Errorf("Room = %d past a floor at the budget, want %d, what is left of the budget", got, want)
	}
}

// Garbage that finds the live heap no bigger at each collection waits
// twice as long for the next, up to half the budget (#959 review r1016a
// S3: a push loop's garbage at its budget collected 316 times and took
// 5.4 s, against 1.4 s with the Sandbox off).
func TestMeterGarbageBacksOff(t *testing.T) {
	const budget = 16 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	_, base := heap()
	m := Start(budget, 0, nil)
	defer m.Stop()
	// The script holds what it counted, up to the last 16th.
	held := make([]byte, budget*15/16-int64(base))
	for i := range held {
		held[i] = 1
	}
	if err := m.Check(int64(len(held)), what("fill")); err != nil {
		t.Fatal(err)
	}
	cycles := gcCycles()
	var sink []byte
	const steps = 8 * budget / Small
	for i := 0; i < steps; i++ {
		sink = make([]byte, Small)
		sink[0] = 1
		m.Garbage(Small, Small)
	}
	_ = sink
	got := gcCycles() - cycles
	if got == 0 {
		t.Error("8 times the budget of garbage collected nothing")
	}
	// A 32nd at a time would be 256; with the gap at half the budget,
	// one each 8th the count and its garbage pass the budget's 16th
	// past it by is 64.
	if got > 80 {
		t.Errorf("8 times the budget of garbage, the live heap flat, collected %d times, want at most 80", got)
	}
	if err := m.Err(); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(held)
}

// What a step holds past its count (Reserve) takes the garbage's room:
// garbage that a count alone leaves room for collects beside it, and not
// once it is let go (#959).
func TestMeterReserve(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	m := Start(budget, 0, nil)
	defer m.Stop()
	if err := m.Check(budget/4, what("a quarter")); err != nil {
		t.Fatal(err)
	}
	m.Reserve(budget / 2)
	if !m.Garbage(budget/4, Small) {
		t.Error("a quarter of garbage beside a quarter counted and a half reserved did not collect")
	}
	m.Reserve(0)
	if m.Garbage(Small, Small) {
		t.Error("64 KiB of garbage collected once the reserve was let go")
	}
	(*Meter)(nil).Reserve(1)
}

// With a reservation held, Garbage collects once the count, the
// garbage and the reservation pass the budget, not a 16th past it: a
// call that reserved its peak makes it at its end, beside that garbage
// (#959 review r1016j S-1: a callee keeping its arguments object ran to
// 1.13 times the budget). The same count without a reservation waits
// for the 16th.
func TestMeterGarbageReservedTop(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	for _, reserve := range []bool{true, false} {
		m := Start(budget, 0, nil)
		m.Garbage(1, 0) // its first call: the runtime's count of collections
		if err := m.Check(budget/4, what("a quarter")); err != nil {
			t.Fatal(err)
		}
		rest := int64(budget*3/4 - budget/64)
		if reserve {
			m.Reserve(rest)
		} else if err := m.Check(rest, what("the rest")); err != nil {
			t.Fatal(err)
		}
		m.junkGap.Store(budget / 2) // as backed off: only the top collects
		if got := m.Garbage(budget/32, Small); got != reserve {
			t.Errorf("reserved %v: a 32nd of garbage a 64th past the budget collected %v, want %v", reserve, got, reserve)
		}
		m.Stop()
	}
}

// What a call's spread holds while its callee runs (Hold) takes the
// room, and is let go when the callee returns (Unhold): unless a rebase
// set the count from the live heap meanwhile, which took it in (#959
// review r1016d MUST-1).
func TestMeterHold(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	if err := m.Check(budget/4, what("a quarter")); err != nil {
		t.Fatal(err)
	}
	room := m.Room()
	gen := m.Hold(budget / 4)
	if got := m.Room(); got != max(room-budget/4, 0) {
		t.Errorf("Room with a quarter held = %d, want %d", got, room-budget/4)
	}
	m.Unhold(budget/4, gen)
	if got := m.Room(); got != room {
		t.Errorf("Room once the hold is let go = %d, want %d", got, room)
	}
	// A rebase between takes the hold in: Unhold takes nothing off.
	gen = m.Hold(budget / 4)
	if !m.rebase(budget, 0, true) {
		t.Fatal("rebase failed")
	}
	used := m.used.Load()
	m.Unhold(budget/4, gen)
	if got := m.used.Load(); got != used {
		t.Errorf("Unhold after a rebase took the count from %d to %d, want it kept", used, got)
	}
	// It never fails, and takes the count no lower than 0.
	gen = m.Hold(1)
	m.used.Store(0)
	m.Unhold(1, gen)
	if got := m.used.Load(); got != 0 {
		t.Errorf("Unhold past the count left %d, want 0", got)
	}
	(*Meter)(nil).Unhold(1, (*Meter)(nil).Hold(1))
	if err := m.Err(); err != nil {
		t.Fatal(err)
	}
}

// A collection that ends while a call holds what it makes (Hold) marks
// only what the call has made of it: the junk is the heap past the
// count without the hold, so that once the call lets it go, count and
// junk still come to the heap. From the count with it, a push through
// Reflect.apply started 10 MiB past both and passed at 1.22 to 1.30
// times a 64 MiB budget (#959 round 16). A rebase takes the hold in.
func TestMeterJunkBesideHold(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	m.used.Store(20 << 20)
	gen := m.Hold(24 << 20)
	// The call has made 10 MiB of its 24 as the collection marks 30.
	m.junkFrom(30<<20, false, 0)
	if got := m.junk.Load(); got != 10<<20 {
		t.Errorf("junk with 24 MiB held = %d MiB, want 10", got>>20)
	}
	m.Unhold(24<<20, gen)
	if got := m.used.Load() + m.junk.Load(); got != 30<<20 {
		t.Errorf("count and junk once the hold is let go = %d MiB, want the 30 marked", got>>20)
	}
	if got := m.holds.Load(); got != 0 {
		t.Errorf("holds once let go = %d, want 0", got)
	}
	// A rebase sets the count from the live heap, the hold in it.
	m.Hold(24 << 20)
	if !m.rebase(budget, 0, true) {
		t.Fatal("rebase failed")
	}
	if got := m.holds.Load(); got != 0 {
		t.Errorf("holds after a rebase = %d, want 0", got)
	}
}

// A collection the runtime ran, not the Meter, marks what the heap held
// then; what the parse made after it, counted as kept or not, is on the
// heap past what it marked. Garbage's next call starts its junk from
// both: from what was marked less the count alone, the count's items
// made since (a push loop's) cancelled as much garbage, and a spread's
// first collection after a push loop came with the heap 20 MiB past
// count and junk (#959 review r1016d MUST-3: 1.25 times a 64 MiB
// budget).
func TestMeterGarbageAfterRuntimeCollection(t *testing.T) {
	const budget = 64 << 20
	m := Start(budget, 0, nil)
	defer m.Stop()
	m.Garbage(1, 0) // its first call: the runtime's count of collections
	runtime.GC()
	_, marked, _ := heapMarked()
	const kept = 16 << 20
	keep := make([]byte, kept)
	if err := m.Check(kept, what("kept")); err != nil {
		t.Fatal(err)
	}
	m.Garbage(1, 0)
	runtime.KeepAlive(keep)
	if got, want := m.used.Load()+m.junk.Load(), int64(marked)+kept; got < want {
		t.Errorf("count and junk = %d MiB after the runtime collected, want at least the %d MiB marked and made since", got>>20, want>>20)
	}
}

// Garbage's collections take the count down no further than a 16th of
// the budget past the live heap they find: what a check counted past
// what its value holds yet is room the value may still take, and a
// count set to the live heap let flat of 500,000 items into a plain
// object, kept 8 times, go to 72 MiB on 64 (#959). A rebase, at the
// ceiling, still starts the count from it.
func TestMeterGarbageLowersCountToMargin(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()
	// Counted, but nothing holds it: the live heap is far below.
	if err := m.Check(budget*7/8, what("counted")); err != nil {
		t.Fatal(err)
	}
	// Junk is kept as how far the heap is past the count, so a budget
	// of garbage takes it to the ceiling.
	if !m.Garbage(budget, Small) {
		t.Fatal("a budget of garbage beside seven eighths counted did not collect")
	}
	_, live := heap()
	got := m.used.Load()
	if lo := int64(live) + budget/16 - budget/64; got < lo {
		t.Errorf("Garbage's collection set the count to %d, want at least %d (a 16th past the live heap %d)", got, lo, live)
	}
	if hi := int64(live) + budget/16 + budget/64; got > hi {
		t.Errorf("Garbage's collection left the count at %d, want at most %d (a 16th past the live heap %d)", got, hi, live)
	}
}

// Outside a hold, a collection from beside a script still running
// fails the parse once what it held at once passes the budget by an
// eighth: the heap the collection found as it marked, less what it
// found live past what the parse keeps (its count, or that live heap
// when less), and no more than what the meter measured before it (t)
// and what was made while it marked; beside other parses with a budget running, none
// fails for it (#959 round 16: rest parameters down a chain of calls
// passed at 1.18 to 1.30 times 256 MiB).
func TestMeterGarbageBesideOutsideHold(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()
	for _, c := range []struct {
		name                       string
		others                     bool
		used, t, lower, peak, made int64 // MiB
		fails                      bool
		began                      int64 // MiB past the count a hold read as the collection began; 0 for none
		beganOthers                bool  // other parses with a budget ran at one of that hold's readings
	}{
		{"room", false, 30, 50, 30, 60, 10, false, 0, false},
		{"past", false, 30, 70, 30, 80, 10, true, 0, false},
		// Garbage past what the meter measured is other work's:
		// parses that ended left it.
		{"heap past what was measured", false, 30, 40, 30, 100, 10, false, 0, false},
		// What the meter measured past the heap was freed.
		{"measured past the heap", false, 30, 100, 30, 60, 10, false, 0, false},
		// What it keeps is its count, not other work's live heap.
		{"count below the live heap", false, 20, 70, 40, 90, 10, false, 0, false},
		// Nor more than the live heap when the count is past it.
		{"live heap below the count", false, 50, 80, 20, 60, 10, false, 0, false},
		{"no lower", false, 30, 70, 0, 200, 10, false, 0, false},
		{"others", true, 30, 70, 30, 80, 10, false, 0, false},
		// Begun in a hold of 66 MiB past the count that it ended: the
		// heap it found and what was measured held what other work let
		// go of (TestParseAllocChurnBesideDroppedHeap's traces).
		{"begun in a hold, kept nothing", false, 0, 85, 1, 88, 0, false, 66, false},
		{"begun in a hold, past it", false, 36, 150, 27, 156, 4, true, 66, false},
		// There the top is the budget: 68 MiB held, within the eighth.
		{"begun in a hold, past the budget", false, 36, 134, 27, 134, 4, true, 66, false},
		{"begun in a hold, within the budget", false, 36, 120, 27, 120, 4, false, 66, false},
		// A hold other parses ran in may be their values, let go of
		// once they stopped: none fails for it.
		{"begun in a hold other parses ran in", false, 36, 134, 27, 134, 4, false, 66, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m.used.Store(c.used << 20)
			m.junkFrom(c.used<<20, true, 0)
			if m.junkNo.Load() {
				t.Fatal("held")
			}
			m.besideFrom(c.made<<20, c.t<<20, collection{lower: uint64(c.lower) << 20, peak: uint64(c.peak) << 20, live: uint64(c.lower) << 20}, c.others, holdAt{on: c.began > 0, past: c.began << 20, by: -1, others: c.beganOthers})
			if got := m.besideHold.Load() > 0; got != c.fails {
				t.Errorf("fails %v (hold %d MiB), want %v", got, m.besideHold.Load()>>20, c.fails)
			}
		})
	}
}

// A collection from beside a script still running (GarbageBeside)
// finds live what the script made while it marked: in a hold, that is
// the parse's junk, not other work's heap (#959 review r1016m M1), and
// a parse that would hold what it keeps and twice that past an eighth
// over the budget twice running, or what it keeps and that once,
// fails (r1016m M2); while other parses with a budget run, none fails
// for it (TestParseAllocIterOtherParses). Outside a hold, the heap the
// collection found counts (TestMeterGarbageBesideOutsideHold).
func TestMeterGarbageBeside(t *testing.T) {
	const budget = 64 << 20
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()

	// Held beside 96 MiB of other work's heap, of which 6 MiB was made
	// beside the collection.
	m.used.Store(40 << 20)
	m.junkFrom(m.used.Load()+96<<20, true, 6<<20)
	if !m.junkNo.Load() || m.junk.Load() != 6<<20 || m.junkBy.Load() != 90<<20 {
		t.Fatalf("held %v with junk %d MiB beside %d MiB, want held with 6 beside 90", m.junkNo.Load(), m.junk.Load()>>20, m.junkBy.Load()>>20)
	}
	// Outside a hold what it found live is the count's: since is in it.
	m.junkFrom(m.used.Load()+4<<20, true, 3<<20)
	if m.junkNo.Load() || m.junk.Load() != 4<<20 {
		t.Fatalf("held %v with junk %d MiB, want no hold with 4", m.junkNo.Load(), m.junk.Load()>>20)
	}

	for _, c := range []struct {
		name       string
		others     int64 // other Meters with a budget running
		kept, made int64
		fails      []bool // after each collection in a row
	}{
		{"room", 0, 40 << 20, 8 << 20, []bool{false, false, false}},
		{"past twice running", 0, 56 << 20, 9 << 20, []bool{false, true}},
		{"past at once", 0, 60 << 20, 14 << 20, []bool{true}},
		{"others: past", 3, 56 << 20, 9 << 20, []bool{false, false, false, false}},
		{"others: far past", 3, 60 << 20, 14 << 20, []bool{false, false, false, false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer besides.Store(besides.Load())
			besides.Store(1 + c.others)
			m.used.Store(c.kept)
			m.besidePast.Store(0)
			for i, want := range c.fails {
				m.junkFrom(c.kept+96<<20, true, c.made)
				m.besideFrom(c.made, 0, collection{}, c.others > 0, holdAt{})
				if got := m.besideHold.Load() > 0; got != want {
					t.Errorf("collection %d: fails %v (hold %d MiB), want %v", i+1, got, m.besideHold.Load()>>20, want)
				}
			}
			// Out of the hold, none fails for what was made alone.
			m.junkFrom(c.kept, true, 0)
			m.besideFrom(c.made, 0, collection{}, c.others > 0, holdAt{})
			if m.besideHold.Load() != 0 || m.besidePast.Load() != 0 {
				t.Errorf("outside a hold: hold %d, in a row %d, want none", m.besideHold.Load(), m.besidePast.Load())
			}
		})
	}
}

// With one CPU a collection the watch asks for in a hold marks the
// heap other work holds on the CPU the script runs on, so what the
// script makes while it marks is how long that took, not what the
// script holds: beside 256 MiB of heap other work let go of mid-parse,
// a script that kept nothing failed for it where base, r9 and round 15
// passed it (TestParseAllocChurnBesideDroppedHeap at GOMAXPROCS=1).
// None fails for it in a hold or begun in one; outside a hold the heap
// the collection found still counts.
func TestMeterGarbageBesideOneCPU(t *testing.T) {
	const budget = 64 << 20
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	m := Start(budget, 0, nil)
	defer m.Stop()
	defer besides.Store(besides.Load())
	besides.Store(1)

	m.used.Store(60 << 20)
	for i := range 3 {
		m.junkFrom(m.used.Load()+96<<20, true, 14<<20)
		m.besideFrom(14<<20, 0, collection{}, false, holdAt{})
		if h := m.besideHold.Load(); h > 0 {
			t.Fatalf("in a hold, collection %d: fails for %d MiB, want none", i+1, h>>20)
		}
	}
	m.used.Store(36 << 20)
	m.junkFrom(m.used.Load(), true, 0)
	m.besideFrom(4<<20, 150<<20, collection{lower: 27 << 20, peak: 156 << 20, live: 27 << 20}, false, holdAt{on: true, past: 66 << 20, by: -1})
	if h := m.besideHold.Load(); h > 0 {
		t.Fatalf("begun in a hold: fails for %d MiB, want none", h>>20)
	}
	m.besideFrom(10<<20, 70<<20, collection{lower: 30 << 20, peak: 80 << 20, live: 30 << 20}, false, holdAt{})
	if m.besideHold.Load() == 0 {
		t.Fatal("outside a hold: fails for none, want the heap it found")
	}
}
