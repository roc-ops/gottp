// Package memlimit bounds the memory a parse may take (#929): the
// MacroLimits.ParseMemory limit, which the Sandbox option sets.
//
// Neither go.starlark.net nor goja counts what a macro allocates, and a
// parse's results, a joinmatches or a to_list are built all over gottp,
// so a Meter watches the process's Go heap instead. It notes the heap at
// the start (its base: every object then allocated, live or not, after a
// collection first when more than half the limit may be garbage), and
// every Tick it reads the bytes of heap objects again. Once they are more
// than the limit past the base, it runs a garbage collection, which
// leaves only live objects, and when the live heap is still more than the
// limit past the base the parse has gone over it: the Meter calls its
// onExceed, which cancels the parse, as its ParseTimeout does. A heap
// that is only garbage costs one collection, after which the Meter
// collects again only once the heap grows another limit past what is
// live.
//
// A parse can't be stopped in the middle of one built-in call (a Starlark
// "a" * n, a JavaScript "a".repeat(n)), so the built-ins that can make a
// large value from a small one ask Check first, with the size they would
// make (see package macro).
//
// The heap is the process's: other goroutines' growth while the parse
// runs counts too, so a parse can fail for memory another one took. The
// limit is a ceiling, not an exact measure, and a parse can go past it by
// what it allocates in one Tick.
package memlimit

import (
	"errors"
	"fmt"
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
	// What, when set, is what would have gone over it, such as
	// `macro f's "a" * 100000000 would make 100000000 bytes`.
	What string
}

func (e *Error) Error() string {
	if e.What != "" {
		return fmt.Sprintf("%s, more than is left of the parse's %s of memory, gottp's limit (MacroLimits.ParseMemory)", e.What, Size(e.Limit))
	}
	return fmt.Sprintf("parse used more than %s of memory, gottp's limit (MacroLimits.ParseMemory)", Size(e.Limit))
}

// Is reports whether target is ErrLimit or sandbox.ErrDisallowed.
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

// Meter watches one parse's memory; see the package comment. Its methods
// are safe for concurrent use, and a nil Meter limits nothing.
type Meter struct {
	limit    int64
	base     uint64
	onExceed func(error)

	mu       sync.Mutex
	trigger  uint64 // the heap objects a collection is run past (plus limit)
	timer    *time.Timer
	stopped  bool
	paused   bool
	pausedAt uint64 // the heap objects at Pause

	grown atomic.Int64          // live growth at the last collection
	err   atomic.Pointer[Error] // set once over the limit
}

var sampleNames = [2]string{"/memory/classes/heap/objects:bytes", "/gc/heap/live:bytes"}

// heap reads the bytes of heap objects (live or not yet freed) and the
// live heap at the last collection.
func heap() (objects, live uint64) {
	s := []metrics.Sample{{Name: sampleNames[0]}, {Name: sampleNames[1]}}
	metrics.Read(s)
	return s[0].Value.Uint64(), s[1].Value.Uint64()
}

// Start returns a Meter that calls onExceed (once, from its own goroutine)
// when the heap has grown more than limit bytes; nil for limit <= 0. Stop
// must follow.
func Start(limit int64, onExceed func(error)) *Meter {
	if limit <= 0 {
		return nil
	}
	objects, live := heap()
	if objects > live && objects-live > uint64(limit/2) {
		// Much of the heap may be garbage, which the base would let the
		// parse take on top of its limit: collect it first. With a
		// limit of 1 GiB that is rare.
		runtime.GC()
		objects, _ = heap()
	}
	m := &Meter{limit: limit, base: objects, trigger: objects, onExceed: onExceed}
	m.timer = time.AfterFunc(Tick, m.tick)
	return m
}

// Stop stops the Meter. It may be called more than once, and on nil.
func (m *Meter) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	m.timer.Stop()
	m.mu.Unlock()
}

// Limit is the Meter's limit; 0 for nil.
func (m *Meter) Limit() int64 {
	if m == nil {
		return 0
	}
	return m.limit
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

func (m *Meter) tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.err.Load() != nil {
		return
	}
	if m.paused {
		m.timer.Reset(Tick)
		return
	}
	if err := m.poll(); err != nil {
		m.onExceed(err)
		return
	}
	m.timer.Reset(Tick)
}

// Pause stops the Meter counting until Resume, while the parse's caller
// has a record (a ParseStream callback): what the heap grows by until
// then isn't the parse's. Pauses don't nest; the caller counts them.
func (m *Meter) Pause() {
	if m == nil {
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
	if m == nil {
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
	runtime.GC()
	_, live := heap()
	grown := int64(0)
	if live > m.base {
		grown = int64(live - m.base)
	}
	m.grown.Store(grown)
	if grown > m.limit {
		e := &Error{Limit: m.limit}
		m.err.Store(e)
		return e
	}
	m.trigger = live
	return nil
}

// Check returns an *Error when a value of n bytes, which what describes
// (`macro f's "a" * 100000000 would make 100000000 bytes`), would take
// the parse over its limit, counting its growth at the Meter's last
// collection. Built-ins that can make a large value in one call (which
// the Meter can't stop part way) call it first.
func (m *Meter) Check(n int64, what string) error {
	if m == nil || n <= 0 {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	if n <= m.limit-m.grown.Load() {
		return nil
	}
	return &Error{Limit: m.limit, What: what}
}
