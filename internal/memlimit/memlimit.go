// Package memlimit bounds the memory a parse may take (#929), with two
// limits, both in a Meter:
//
//   - ParseAlloc (MacroLimits.ParseAlloc, on by default with the Sandbox
//     option) is a running budget of one parse alone. Neither
//     go.starlark.net nor goja counts what a macro allocates, and one
//     built-in call ("a" * n, ”.join(l), "a".repeat(n), new
//     ArrayBuffer(n)) can make a huge value before a macro can be
//     stopped, so the built-ins that can make a large value from small
//     ones ask Check first, with the size they would make (see package
//     macro). Each value of at least Small bytes counts, and the parse
//     fails once they add up to more than the budget: before the value
//     is made. Nothing else counts, and nothing is given back when a
//     value is freed, so the budget is of what such built-ins make, not
//     of the heap; other parses, and other work in the process, don't
//     count.
//   - ParseMemory (MacroLimits.ParseMemory, only when the caller sets it)
//     watches the process's Go heap. Every Tick it reads the bytes of
//     heap objects; once they are more than the limit past the heap at
//     the start (its base), it runs a garbage collection, and when the
//     live heap is still more than the limit past the base the Meter
//     calls its onExceed, which cancels the parse. Check asks it too,
//     with the heap as it is now. The heap is the process's: other
//     parses and other work in the process count, so a parse can fail
//     for memory another took, and a parse can go past the limit by what
//     it allocates in one Tick.
package memlimit

import (
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"

	"github.com/roc-ops/gottp/internal/sandbox"
)

// Tick is how often a Meter reads the heap.
const Tick = 2 * time.Millisecond

// ErrLimit is the error (errors.Is) of a parse that went over its memory
// limit. Such an error also matches sandbox.ErrDisallowed.
var ErrLimit = errors.New("memory limit")

// Error is the error of a parse that went, or would go, over its memory
// limit.
type Error struct {
	// Limit is the limit, in bytes.
	Limit int64
	// Alloc is set when the limit is the parse's ParseAlloc budget, else
	// it is its ParseMemory.
	Alloc bool
	// What, when set, is what would have gone over it, such as
	// `macro f's "a" * 100000000 would make 95.4 MiB`.
	What string
}

func (e *Error) Error() string {
	if e.Alloc {
		return fmt.Sprintf("%s, more than is left of the parse's %s budget for the values its macros' built-ins make, gottp's limit (MacroLimits.ParseAlloc)", e.What, Size(e.Limit))
	}
	if e.What != "" {
		return fmt.Sprintf("%s, more than is left of the parse's %s of memory, gottp's limit (MacroLimits.ParseMemory)", e.What, Size(e.Limit))
	}
	return fmt.Sprintf("parse used more than %s of memory, gottp's limit (MacroLimits.ParseMemory)", Size(e.Limit))
}

func (e *Error) Is(target error) bool {
	return target == ErrLimit || target == sandbox.ErrDisallowed
}

// Size formats n bytes for a message: 1 GiB, 512 MiB, 1.5 KiB, 100 bytes.
func Size(n int64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB"}
	f := float64(n)
	u := 0
	for f >= 1024 && u < len(units)-1 {
		f /= 1024
		u++
	}
	if u == 0 {
		return fmt.Sprintf("%d bytes", n)
	}
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d %s", int64(f), units[u])
	}
	return fmt.Sprintf("%.1f %s", f, units[u])
}

// Small is the size of a value Check doesn't count: well under any
// limit, and a macro can't make one that large in one call fast enough
// to matter.
const Small = 1 << 16

// Meter is one parse's memory limits; see the package comment. Its
// methods are safe for concurrent use, and a nil Meter limits nothing.
type Meter struct {
	alloc int64        // ParseAlloc; 0 for none
	used  atomic.Int64 // what Check has counted against alloc

	limit    int64 // ParseMemory; 0 for none, and no watcher
	onExceed func(error)

	mu       sync.Mutex
	base     uint64        // the heap objects at the start
	trigger  uint64        // the heap objects a collection is run past (plus limit)
	done     chan struct{} // closed by Stop; ends run
	stopped  bool
	paused   bool
	pausedAt uint64 // the heap objects at Pause

	err atomic.Pointer[Error] // set once over a limit
}

var sampleNames = [2]string{"/memory/classes/heap/objects:bytes", "/gc/heap/live:bytes"}

// heap reads the bytes of heap objects (live or not yet freed) and the
// live heap at the last collection.
func heap() (objects, live uint64) {
	s := []metrics.Sample{{Name: sampleNames[0]}, {Name: sampleNames[1]}}
	metrics.Read(s)
	return s[0].Value.Uint64(), s[1].Value.Uint64()
}

// Start returns a Meter with a ParseAlloc budget of alloc bytes and a
// ParseMemory of limit bytes (each 0 or less for none), or nil when
// neither is set. With a limit it watches the heap from its own
// goroutine, and calls onExceed once when the heap has grown more than
// limit bytes. Stop must follow.
func Start(alloc, limit int64, onExceed func(error)) *Meter {
	alloc, limit = max(alloc, 0), max(limit, 0)
	if alloc == 0 && limit == 0 {
		return nil
	}
	m := &Meter{alloc: alloc, limit: limit, onExceed: onExceed}
	if limit == 0 {
		return m
	}
	objects, live := heap()
	if objects > live && objects-live > uint64(limit/2) {
		// Much of the heap may be garbage, which the base would let the
		// parse take on top of its limit: collect it first. With a
		// large limit that is rare.
		runtime.GC()
		objects, _ = heap()
	}
	m.base, m.trigger, m.done = objects, objects, make(chan struct{})
	// The ticker and done are made before run starts and never change, so
	// run shares no field with Stop but through m.mu.
	go m.run(time.NewTicker(Tick), m.done)
	return m
}

// run ticks the Meter until Stop, or until the parse goes over its limit.
func (m *Meter) run(t *time.Ticker, done <-chan struct{}) {
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if !m.tick() {
				return
			}
		}
	}
}

// Stop stops the Meter. It may be called more than once, and on nil.
func (m *Meter) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stopped {
		m.stopped = true
		if m.done != nil {
			close(m.done)
		}
	}
}

// Err returns the Meter's error once the parse has gone over its limit,
// else nil.
func (m *Meter) Err() error {
	if m == nil {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	return nil
}

// tick is one Tick; it reports whether the Meter keeps ticking.
func (m *Meter) tick() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.err.Load() != nil {
		return false
	}
	if m.paused {
		return true
	}
	if err := m.poll(); err != nil {
		m.onExceed(err)
		return false
	}
	return true
}

// Pause stops the Meter counting until Resume, while the parse's caller
// has a record (a ParseStream callback): what the heap grows by until
// then isn't the parse's. Pauses don't nest; the caller counts them.
func (m *Meter) Pause() {
	if m == nil || m.limit == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paused = true
	m.pausedAt, _ = heap()
}

// Resume starts counting again, from the heap as it is, less what the
// parse had grown by at Pause.
func (m *Meter) Resume() {
	if m == nil || m.limit == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.paused {
		return
	}
	m.paused = false
	if now, _ := heap(); now > m.pausedAt {
		m.base += now - m.pausedAt
		m.trigger += now - m.pausedAt
	}
}

// Poll checks the heap now, as each Tick does, and returns the Meter's
// error once the parse has gone over its limit (onExceed is not called).
func (m *Meter) Poll() error {
	if m == nil {
		return nil
	}
	if m.limit == 0 {
		return m.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.err.Load(); e != nil {
		return e
	}
	return m.poll()
}

// poll is one check; m.mu is held.
func (m *Meter) poll() error {
	objects, _ := heap()
	if objects <= m.trigger || objects-m.trigger <= uint64(m.limit) {
		return nil
	}
	// The heap may be mostly garbage: collect it, and count what is
	// live.
	live := liveAfterGC(func(live uint64) bool { return live > m.base && int64(live-m.base) > m.limit })
	if live > m.base && int64(live-m.base) > m.limit {
		e := &Error{Limit: m.limit}
		m.err.Store(e)
		return e
	}
	m.trigger = live
	return nil
}

// Check returns an *Error when a value of n bytes, which what describes
// (`macro f's "a" * 100000000 would make 95.4 MiB`), would take the
// parse over a limit: when it is more than is left of the ParseAlloc
// budget, which then counts it, or (with a ParseMemory) when the heap's
// growth since the start, collected first when that is near the limit,
// leaves no room for it. Built-ins that can make a large value in one
// call ask it first. A value under Small bytes is not checked.
func (m *Meter) Check(n int64, what func() string) error {
	if m == nil || n < Small {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	if m.limit > 0 && !m.room(n) {
		return &Error{Limit: m.limit, What: what()}
	}
	if m.alloc > 0 {
		if used := m.used.Add(n); used > m.alloc || used < 0 {
			m.used.Add(-n)
			return &Error{Limit: m.alloc, Alloc: true, What: what()}
		}
	}
	return nil
}

// Fits is Check without the charge: it returns the error of a value of n
// bytes that would not fit in what is left of the parse's budget (and,
// with a ParseMemory, the heap's room) now, but does not count n. It is
// for a value that may not be made at all (a lazy iterator, which a
// spread makes into an array but a for-of loop does not), which would
// spend the budget on every loop if charged.
func (m *Meter) Fits(n int64, what func() string) error {
	if m == nil || n < Small {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	if m.limit > 0 && !m.room(n) {
		return &Error{Limit: m.limit, What: what()}
	}
	if m.alloc > 0 {
		if used := m.used.Load(); n > m.alloc-used {
			return &Error{Limit: m.alloc, Alloc: true, What: what()}
		}
	}
	return nil
}

// Grow is Check for a value of full bytes that a parse makes by adding
// growth bytes to one it has (s + t, l += t, l.extend(t)): it counts
// only growth, so that a value grown a little at a time, in a loop,
// costs the budget its size, not the sum of its sizes along the way
// (#952 review). It also asks Fits with full, but only when full has
// grown past a power of two, so that the loop asks it a few times in all.
// what describes the value (it is given full).
func (m *Meter) Grow(growth, full int64, what func(full int64) string) error {
	if m == nil || full < Small {
		return nil
	}
	desc := func() string { return what(full) }
	if growth >= Small || bits.Len64(uint64(full)) != bits.Len64(uint64(max(full-growth, 0))) {
		if err := m.Fits(full, desc); err != nil {
			return err
		}
	}
	return m.Check(growth, desc)
}

// room reports whether the heap has room for n more bytes under the
// ParseMemory: its objects now, and when they leave none, what is live
// after a collection.
func (m *Meter) room(n int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	grown := func(h uint64) int64 {
		if h <= m.base {
			return 0
		}
		return int64(h - m.base)
	}
	objects, _ := heap()
	if n <= m.limit-grown(objects) {
		return true
	}
	live := liveAfterGC(func(live uint64) bool { return n > m.limit-grown(live) })
	m.trigger = max(m.trigger, live)
	return n <= m.limit-grown(live)
}

// gcTries is how many collections liveAfterGC may run.
const gcTries = 4

// liveAfterGC collects the heap and returns what is live. While over
// says that is too much it collects again, up to gcTries times, and
// keeps the least: what is allocated while a collection marks counts as
// live in it, though it may be garbage by the end, so a process making
// garbage fast can look many MiB over its limit after one collection
// and be under it after the next. (Subtracting what was allocated while
// the collection ran would undercount: that also takes in what is
// allocated after the marking, while the collection sweeps, such as the
// next string of a macro that doubles one.)
func liveAfterGC(over func(live uint64) bool) uint64 {
	runtime.GC()
	_, live := heap()
	for i := 1; i < gcTries && over(live); i++ {
		runtime.GC()
		_, l := heap()
		live = min(live, l)
	}
	return live
}
