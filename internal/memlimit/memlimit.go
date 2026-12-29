// Package memlimit bounds the memory a parse may take (#929), with two
// limits, both in a Meter:
//
//   - ParseAlloc (MacroLimits.ParseAlloc, on by default with the Sandbox
//     option) is a running budget of one parse alone, of MinBudget (16
//     MiB) at least: gottp refuses a smaller one as a configuration
//     error, since what a join makes while a collection runs is a few
//     MiB however small the budget, too much for an eighth of it (Start
//     itself takes any budget, for tests). Neither
//     go.starlark.net nor goja counts what a macro allocates, and one
//     built-in call ("a" * n, ”.join(l), "a".repeat(n), new
//     ArrayBuffer(n)) can make a huge value before a macro can be
//     stopped, so the built-ins that can make a large value from small
//     ones ask Check first, with the size they would make (see package
//     macro). Each value of at least Small bytes counts, and once they
//     add up to more than the budget the Meter collects the heap and
//     counts from the process's live heap instead (rebase): all the
//     parse still holds is in it, so a loop that makes each value from
//     the last (s = s + line), whose old values are garbage, goes on,
//     while one that keeps them fails, before the value is made, once
//     the live heap leaves no room. Nothing else counts, so the budget
//     is of what such built-ins make; other parses, and other work in
//     the process, count only when the budget has run out and the
//     process's live heap is near it. One thing more is measured but
//     not counted (Junk): what the process's heap allocated while a
//     JavaScript join converted objects with the macro's own code (a
//     toString), past what the parse counted. With the live heap past
//     the count at the last collection, it makes the Meter collect once
//     the heap comes within a 16th of the budget of the ceiling, and
//     when the live heap then fits in the budget the count starts from
//     it, but it never fails a parse: some of it may be other work's,
//     which can make a parse collect more often, never fail. When such
//     a collection finds other work holding the heap (more than an
//     eighth of the budget past the count, with less than an eighth
//     left below the ceiling), Junk measures from 0 again, so what the
//     parse makes still makes it collect: within that 16th at most a
//     fifth of the time, past the ceiling 5 ms after its last
//     collection at most (less below a budget of 64 MiB, in step with
//     it: 1.25 ms at 16 MiB). It also collects before a call whose
//     garbage (next: more than a 16th of the budget, the most of the
//     calls the caller measured recently) would take the count into
//     the last 16th below the ceiling, since nothing can measure within
//     a call, held or not and without waiting either the fifth or the
//     5 ms, once more than a 16th has been measured since its last
//     collection; a call that alone makes more than the budget still
//     passes it, and a call bigger than any measured recently passes
//     the ceiling by as much as it passes the estimate. How far a join passes the budget
//     within the bound depends on the machine's speed; whether it stays
//     within it doesn't.
//   - ParseMemory (MacroLimits.ParseMemory, only when the caller sets it)
//     watches the process's Go heap. It collects the heap when it
//     starts, so its base is what was live then; every Tick it reads
//     the bytes of heap objects, and once they are more than the limit
//     past the base it runs a garbage collection, and when what
//     it surely found live (the live heap less what was allocated while
//     it marked) is still more than the limit past the base, and a later
//     collection, Confirm on, finds that too, the Meter calls its
//     onExceed, which cancels the parse. Garbage made fast, which a
//     collection may find live while it runs, doesn't fail it. Check asks it too,
//     with the heap as it is now. The heap is the process's: other
//     parses and other work in the process count, so a parse can fail
//     for memory another took, and a parse can go past the limit by what
//     it allocates in one Tick, and what it keeps while a collection
//     runs (which the next one counts).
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

// Confirm is how long after a collection finds a parse over its
// ParseMemory a later one must still find it before the parse fails.
const Confirm = 2 * Tick

// MaxRecheck is the longest a Meter waits to collect again after a
// collection whose marked heap was over the ParseMemory but which, for
// what was allocated while it marked, could not tell the parse was.
const MaxRecheck = 64 * Tick

// ErrLimit is the error (errors.Is) of a parse that went over its memory
// limit. Such an error also matches sandbox.ErrDisallowed.
var ErrLimit = errors.New("memory limit")

// MinBudget is the smallest ParseAlloc budget gottp's configuration
// takes (gottp.MinParseAlloc: a smaller one is an error there, never
// raised): 16 MiB. A Meter keeps the heap within its budget plus an
// eighth only with room for what a join makes between two of its
// measures and while a collection runs, which an eighth of a smaller
// budget hasn't: beside a heap other work held, a join reached 1.4
// times an 8 MiB budget and 2.9 times a 4 MiB one (#952 review r952v
// M1). Start itself
// takes any budget, for tests.
const MinBudget = 16 << 20

// NoBudget is the ParseAlloc budget of a Sandbox's parse with
// ParseAlloc off: none in practice (the Meter adds an eighth to it), but
// the Sandbox's checks run with it, and a value past it (a JSON.parse
// whose estimate is a million TiB) fails on it, an error that names the
// Sandbox's limit, not a ParseAlloc budget the parse hasn't (#952 review
// r952o N1).
const NoBudget = 1 << 60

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
	if e.Alloc && e.Limit == NoBudget {
		return fmt.Sprintf("%s, more than any value may take, the Sandbox's limit (%s, with MacroLimits.ParseAlloc off)", e.What, Size(e.Limit))
	}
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
	alloc      int64         // ParseAlloc; 0 for none
	used       atomic.Int64  // what Check has counted against alloc
	floor      atomic.Int64  // used as the last rebase left it; 0 for none
	live       atomic.Int64  // the live heap the last rebase found; 0 for none
	churn      atomic.Bool   // the last rebase found the live heap no bigger
	junk       atomic.Int64  // garbage Junk has measured since the last collection
	junkGC     atomic.Uint64 // the runtime's count of collections at Junk's last call
	junkAllocs atomic.Uint64 // the runtime's count of bytes allocated at Junk's last call
	junkNo     atomic.Bool   // Junk's last collection found the live heap past the budget
	junkAt     atomic.Int64  // when a held Junk may next collect (UnixNano)
	junkBy     atomic.Int64  // in a hold, the live heap past the count its collection found; -1 for none
	junkTo     atomic.Int64  // when a held Junk past the ceiling may next collect (UnixNano)
	junkAll    atomic.Int64  // all the garbage Junk has been given
	junkSet    atomic.Int64  // junkAll at Junk's last collection
	junkGap    atomic.Int64  // what Garbage measures before it collects again (0: a 32nd of the budget)
	reserved   atomic.Int64  // what a step Peak let through holds past the count (Reserve)
	// gen counts the times the count was set from the live heap (a
	// rebase, Junk), which takes in what Hold added (Unhold).
	gen        atomic.Int64
	holds      atomic.Int64 // what Hold added that is still in the count (0 after a rebase)
	junkLive   atomic.Int64 // the live heap Garbage's last collection found
	besidePast atomic.Int32 // GarbageBeside's collections in a row in a hold that left no room
	besideHold atomic.Int64 // what the last of them found the parse would hold at once; 0 for none
	holdPast   atomic.Int64 // in a hold, the least live heap past the count its readings found
	holdBy     atomic.Bool  // in a hold, other parses with a budget ran at one of its readings

	limit    int64 // ParseMemory; 0 for none, and no watcher
	onExceed func(error)

	mu       sync.Mutex
	base     uint64        // the heap objects at the start
	trigger  uint64        // the heap objects a collection is run past (plus limit)
	done     chan struct{} // closed by Stop; ends run
	stopped  bool
	paused   bool
	pausedAt uint64        // the heap objects at Pause
	over     time.Time     // when a collection first found the parse over limit
	recheck  time.Time     // when to collect again though the heap hasn't grown; zero for none
	wait     time.Duration // the last wait before a recheck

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
	m.junkAllocs.Store(heapAllocs())
	if alloc > 0 {
		besides.Add(1)
	}
	if limit == 0 {
		return m
	}
	// The heap may hold garbage, which the base would let the parse take
	// on top of its limit: collect it first. The live heap the last
	// collection found is no guide, as what it found live (a parse's
	// results just handed back) may be garbage now.
	collect()
	objects, _ := heap()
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
		if m.alloc > 0 {
			besides.Add(-1)
		}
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
	m.over = time.Time{}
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
	// A collection is due, though the heap hasn't grown past the trigger,
	// while one has found the parse over and Confirm waits for the next,
	// and at a recheck (doubt): a trigger an earlier collection raised
	// would leave a heap that stopped growing there unchecked.
	due := !m.over.IsZero() || (!m.recheck.IsZero() && !time.Now().Before(m.recheck))
	if !due && (objects <= m.trigger || objects-m.trigger <= uint64(m.limit)) {
		return nil
	}
	// The heap may be mostly garbage: collect it, and count what was
	// live when the collection began.
	c := collectNow()
	if c.lower <= m.base || int64(c.lower-m.base) <= m.limit {
		m.over = time.Time{}
		m.trigger = c.live
		m.doubt(c)
		return nil
	}
	m.recheck, m.wait = time.Time{}, 0
	// Over: it counts once a later collection, Confirm on, still finds
	// it, so another goroutine's short-lived values, live for a moment
	// beside the parse's, don't fail it. The next Tick collects again
	// (due, above).
	if m.over.IsZero() {
		m.over = c.at
		return nil
	}
	if c.at.Sub(m.over) < Confirm {
		return nil
	}
	e := &Error{Limit: m.limit}
	m.err.Store(e)
	return e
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
		m.junkAhead(n)
		if used := m.used.Add(n); used > m.ceiling() || used < 0 {
			m.used.Add(-n)
			if !m.rebase(n, n, true) {
				return &Error{Limit: m.alloc, Alloc: true, What: what()}
			}
		}
	}
	return nil
}

// Made is Check for a value of n bytes that is already made (an
// object's keys, whose count isn't known before): it counts n, but when
// that takes the count past the budget, the live heap it counts from
// holds the value, so it adds nothing to it, and fails when the live
// heap is over the budget. (Check would count the value twice there.)
func (m *Meter) Made(n int64, what func() string) error {
	if m == nil || n < Small {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	if m.limit > 0 && !m.room(0) {
		return &Error{Limit: m.limit, What: what()}
	}
	if m.alloc > 0 {
		if used := m.used.Add(n); used > m.ceiling() || used < 0 {
			m.used.Add(-n)
			if !m.rebase(n, 0, true) {
				return &Error{Limit: m.alloc, Alloc: true, What: what()}
			}
		}
	}
	return nil
}

// rebase is for a value of n bytes that would take the budget's count
// past it: it collects the heap, and when the process's live heap and
// extra (n, or 0 for a value already made, which the live heap holds)
// fit in the budget it counts from there instead, adding extra (when
// count; Fits, which counts nothing, starts the count and the next
// ceiling from the live heap alone: a floor that took in what Fits
// asked about let a list grown an item at a time go on unchecked, and
// its old copies uncollected, until it was most of the budget, #952
// review r952i), and reports true. The count is of what the parse's
// built-ins have made, and nothing is taken off it when a value is
// freed, so a loop that makes a new value from the last (s = s + line)
// would count every value along the way. But all the parse holds is in
// the process's live heap: when that is under the budget, so is the
// parse, whatever else the process holds, and the count may start from
// it. It is false, and the value fails, when the process's live heap
// leaves no room, though other work's values may be most of it.
//
// When the live heap leaves little room (other work holds most of the
// budget), the count would soon reach the budget again, and a loop of
// garbage would collect the heap over and over (#952 review r952d M3):
// so after a rebase the count may go to an eighth of the budget past it
// (ceiling) before the next. A value the parse keeps fails at that
// rebase, so the parse can go past the budget by that eighth.
//
// When a rebase finds the live heap no bigger than the last one did
// (within a sixteenth of the budget), what was counted in between was
// garbage: a loop over a Map that fills most of the budget, whose items
// the count counts as kept, collected once for the larger of the room
// and that eighth (#952 review r952f). Then the next rebase waits for
// the room and the eighth both, so a value kept still fails within the
// eighth past the budget. A rebase that finds the heap grown goes back
// to the budget, so a parse that keeps what it makes fails at it.
func (m *Meter) rebase(n, extra int64, count bool) bool {
	// A value bigger than the budget alone fails whatever the heap
	// holds: collecting can't help it (#959 review r1016a S3).
	if extra > m.alloc {
		return false
	}
	live := int64(min(collect().live, uint64(m.alloc)+1))
	if live > m.alloc-extra {
		return false
	}
	last := m.live.Swap(live)
	m.churn.Store(last > 0 && live <= last+m.alloc/16)
	for {
		old := m.used.Load()
		if old <= m.ceiling()-n {
			// Another rebase made room meanwhile.
			if !count || m.used.CompareAndSwap(old, old+n) {
				return true
			}
			continue
		}
		if !count {
			extra = 0
		}
		m.gen.Add(1) // before the swap: an Unhold that sees the old gen subtracts from the old count
		if m.used.CompareAndSwap(old, live+extra) {
			m.holds.Store(0)
			m.floor.Store(live + extra)
			return true
		}
	}
}

// Junk is for n bytes of garbage measured, not estimated: what the
// process's heap allocated while the parse ran code no estimate bounds
// (a join's items' own toString), past what the parse counted. Some of
// it may be other work's, which must not fail the parse or slow it much
// (#952 review r952r M1), so it is kept apart from the count and never
// fails. It is kept as how far the heap is past the count: from the
// last collection's live heap less the count, plus what was measured
// since. Once the count and it come within a 16th of the budget of the
// ceiling, so has the heap, and the Meter collects it (the margin is for
// what is made between measures: a push-built array of items making a
// 1000-element literal at 64 MiB with 48 MiB kept reached 1.14 times the
// budget with a 32nd, #952 review r952t M-a); when the live heap then
// fits in the budget and is under the count, the count starts from it
// (as a rebase would). It never stops a parse: only the parse's own
// Check, Made and Fits fail.
//
// Nothing is capped, since a toString that makes one big value it
// drops (a 1000-element literal) makes KBs a call that only this sees
// (#952 review r952s M1: 1.56 to 2.24 times the budget while it was
// capped at 4 KiB an object). Collecting can't help when other work
// holds the heap: when a collection finds more than an eighth of the
// budget live past the count, leaving less than an eighth below the
// ceiling, Junk holds: it measures again from 0, so it collects once
// what the parse made since would take a heap of its own near the
// ceiling, however much other work holds; and since what it measures
// then is other work's garbage too, which can fill that room every few
// ms, within the 16th below the ceiling it collects at most a fifth of
// the time, waiting four times as long as its last collection took
// (collecting at every call made a join 7 times slower beside other
// work holding the budget; waiting for the runtime to collect let a
// join reach 1.9 and 4.4 times the budget beside other work holding 120
// and 400 MiB, #952 review r952t M-b). Past the ceiling it waits at
// most junkPast after its last collection ended: beside a pointer-dense
// heap one collection takes 20-120 ms, and waiting four times that let
// a join reach 1.7 to 7.1 times the budget (#952 review r952u M1); the
// join is slower there instead (2.4 s against 1 s beside 400 MiB of
// 32-byte nodes). Collecting at once past the ceiling made a join
// beside a goroutine keeping 96 MiB and making garbage force 750
// collections and take 1.4 s, against 26 and 0.2 s with junkPast,
// since that garbage takes the count past the ceiling within µs. Below
// a budget of 64 MiB it waits less (junkWait), in step with the budget:
// 1.25 ms at 16 MiB (#952 review r952v M1: 5 ms of a toString's garbage
// was about 10 MiB, which took a join beside a held heap to 1.44 times
// an 8 MiB budget). A cap in bytes instead, which r952v suggested (no
// wait once the count is a 16th past the ceiling), can't tell the
// join's garbage from other work's: a goroutine keeping 96 MiB and
// making garbage took the count that far every few ms, and a join
// beside it forced 400 to 2,000 collections and took 1 to 4 s (105 to
// 141 with an eighth past the ceiling, 43 to 46 with a quarter).
//
// next is the garbage the caller expects one call to make before it
// measures again (the largest of its recent calls'). Junk collects when
// next is more than a 16th of the budget and would take the count
// within the 16th below the ceiling: one call's garbage no measure can
// split, so collecting only once the count passed the ceiling let a
// join peak at about the ceiling plus a call's garbage (1.16 to 2.05
// times a 16 MiB budget for 1.6 to 16 MB a call, #952 review r952w M1).
// A hold doesn't wait for it, neither its fifth of the time nor
// junkWait: waiting junkWait let a join whose calls made nothing and
// 7.9 MB in turn reach 4.33 times a 16 MiB budget (#952 review r952x
// M1). Next garbage of a 16th or less waits as ever, since the 16th
// covers it when the caller measures after each call: a goroutine's 1
// MiB values, measured as a join's next call, made a join beside it
// collect ahead at each refill and force 100 collections in
// TestParseAllocJoinOtherWork, against 30. The caller measures again
// from after a collection Junk made, which it reports. A join of big
// calls collects before each (200 forced collections for 200 calls of
// 16 MB). Nor does Junk collect ahead until more than a 16th has been
// measured since its last collection: until then the count is within a
// 16th of where that collection left it, so a call that alone fits
// below the ceiling takes the heap past it by a 16th at most, and a
// join beside work making garbage nonstop, given one next that was
// that work's, collected twice for it, once at once: 3 joins at 16
// MiB given next throughout made 740 to 830 collections, against 450
// to 650 without next, and 490 to 790 with this rule and the
// caller withholding next for 16 reads after a collection made for
// it (#952 review r952y M1; the range is mostly the machine's load).
// A call bigger than any measured recently takes the heap past the
// ceiling by as much as it passes the estimate (a documented limit),
// and a call whose garbage alone passes the budget still takes the
// heap past it, by as much as that call does by itself.
func (m *Meter) Junk(n, next int64) (collected bool) { return m.junkIn(n, next, true, false) }

// Garbage is Junk for what the heap allocated between a script's
// checks past what they counted (#959): a script's own loop of pushes,
// or a built-in's scratch the check doesn't count. Its collections
// count from the live heap as Junk's do, but leave the count's floor
// and the rebases' churn alone: the checks between them count values
// the script may keep, and frequent collections that each found the
// live heap within a 16th of the last, or set the floor at it, let a
// loop keeping a spread of 64 KiB a step go to an eighth past the
// budget, and a step more.
func (m *Meter) Garbage(n, next int64) (collected bool) { return m.junkIn(n, next, false, false) }

// besides counts the Meters with a budget running (Start to Stop):
// what the heap allocated while a collection from GarbageBeside
// marked is shared among them, as the runtime counts no allocation by
// goroutine. Charged whole to each, three or four parses keeping 26
// MiB at 64 MiB failed (TestParseAllocIterOtherParses), and shared
// only among the calls whose timer ran, as other parses allocate
// between calls and in a built-in's loop too, one in about 40 still
// did. A parse churning beside others that make little is charged
// less than it made: a documented limit.
var besides atomic.Int64

// GarbageBeside is Garbage from beside the code still running
// (jsMemChecks' timer), which keeps making garbage while the
// collection marks: the runtime finds all of that live, so its
// collection lowers the heap by less than one from a check would.
// What was made while it marked (shared among the calls measured so,
// besides) is the parse's garbage, not other work's heap. Beside a
// heap other work holds, which makes each collection long, that is
// much: beside 64 MiB of nodes each took about 45 ms, in which a
// function churning while it kept 57 MiB of its arguments made about
// 15 MiB, so collections back to back still left the heap at 1.21 to
// 1.34 times a 64 MiB budget, and 2.4 to 2.6 times it beside 256 MiB,
// where base failed it loud (#959 review r1016m M2). In such a hold,
// a parse that would hold what it keeps and twice that past an eighth
// over the budget twice in a row, or what it keeps and that once,
// fails (three times in a row while other parses with a budget run,
// besideFrom): what(hold) names it in the error, which GarbageBeside
// returns and Err reports from then. A parse beside other work
// making garbage fast while it holds the heap may fail so too: a
// documented limit.
func (m *Meter) GarbageBeside(n, next int64, what func(hold int64) string) (collected bool, err error) {
	if !m.junkIn(n, next, false, true) {
		return false, nil
	}
	if h := m.besideHold.Load(); h > 0 {
		e := &Error{Limit: m.alloc, Alloc: true, What: what(h)}
		if m.err.CompareAndSwap(nil, e) {
			return true, e
		}
		return true, m.err.Load()
	}
	return true, nil
}

// junkIn is Junk, and Garbage when churn is false.
func (m *Meter) junkIn(n, next int64, churn, beside bool) (collected bool) {
	return m.junkRun(n, next, churn, beside, false)
}

// junkAhead collects the heap before a Check of n bytes, a 16th of the
// budget or more, would take the count, the garbage measured past it
// and n a 16th past the budget, outside a hold: the count alone is
// below the ceiling there, so nothing else collects before n is made.
// A script's Math.max that pushed its arguments onto one array, called
// with a spread, made a 38 MiB arguments list just after each push,
// with the push's old copy and what was allocated while the watch's
// collection marked (junk, from the heap that collection left) still
// on the heap: counted against the count alone, it took the heap to
// 1.19 times a 256 MiB budget before the watch collected again, in
// about one parse in three (#959 round 16). A value of a 16th or more
// makes the collection's cost a small part of the call's.
func (m *Meter) junkAhead(n int64) {
	if n < m.alloc/16 || m.junkNo.Load() || m.err.Load() != nil {
		return
	}
	if j := m.junk.Load(); j > 0 && m.used.Load()+j+m.reserved.Load()+n > m.alloc+m.alloc/16 {
		m.junkRun(0, n, false, false, true)
	}
}

// junkRun is junkIn, which with force collects whatever was measured.
func (m *Meter) junkRun(n, next int64, churn, beside, force bool) (collected bool) {
	if m == nil || m.alloc <= 0 || (n <= 0 && !force) || n < 0 || m.err.Load() != nil {
		return false
	}
	if cyc, marked, allocs := heapMarked(); m.junkGC.Swap(cyc) != cyc {
		was := m.junkAllocs.Swap(allocs)
		// A collection has ended since the last call: what was measured
		// before it is gone, and the heap is what it marked and what
		// was made after. That ended after the last call, so what was
		// allocated since it bounds what was made, kept or not: what
		// the count took on since (a push loop's items, counted as made
		// but not in what was marked) left the junk that far below the
		// heap, and the first collection of a spread after a push loop
		// came with the heap 20 MiB past count and junk (#959 review
		// r1016d MUST-3: 1.25 times a 64 MiB budget). n, measured since
		// the last call, is in it, and is added below.
		since := int64(min(allocs-min(was, allocs), 1<<62))
		m.junkFrom(int64(min(marked, 1<<62)), false, max(since-n, 0))
	} else {
		m.junkAllocs.Store(allocs)
	}
	// While other work holds the heap, junk is only what was measured
	// since the hold began, so this collects once what the parse made
	// would take a heap of its own near the ceiling, however much other
	// work holds (#952 review r952t M-b). What is measured then is
	// other work's garbage too, which can fill that room every few ms,
	// so within the last 16th a held Junk collects at most a fifth of
	// the time: not again until four times as long as its last
	// collection took has passed. Past the ceiling it waits junkWait
	// at most (#952 reviews r952u M1, r952v M1).
	held := m.junkNo.Load()
	began := holdAt{on: held}
	if held {
		began.past, began.by, began.others = m.holdPast.Load(), m.junkBy.Load(), m.holdBy.Load()
	}
	t, ceil := m.used.Load()+m.junk.Add(n)+m.reserved.Load(), m.ceiling()
	// The ceiling here is a 32nd lower than the meter's (junkReserve).
	ceil -= m.alloc / junkReserve
	all := m.junkAll.Add(n)
	// One call's garbage, more than the 16th below the ceiling covers,
	// no measure can split: when it would take the count within that
	// 16th the heap is collected before the call, held or not, once
	// more than a 16th has been measured since the last collection
	// (#952 reviews r952w M1, r952x M1, r952y M1).
	ahead := next > m.alloc/16 && t+next > ceil-m.alloc/16 && all-m.junkSet.Load() > m.alloc/16
	if t <= ceil-m.alloc/16 && !ahead && !force {
		return false
	}
	// A script's checks come every few KiB, and at a count near the
	// ceiling each would collect: Garbage collects again only once a
	// 32nd of the budget has been measured since the last, which the
	// junkReserve covers (a spread of a 300,000-item Map at its budget
	// took 86 s collecting at every check, and 2.7 s without; #959).
	//
	// Near the budget, with what the parse keeps leaving little room
	// below the ceiling, that was still a collection every 32nd measured
	// (50 spreads of 65,536 items kept at 64 MiB and 200 rounds of a
	// push loop's garbage: 316 collections and 5.4 s, against 1.4 s with
	// the Sandbox off; #959 review r1016a S3). So each Garbage collection
	// that finds the live heap no bigger than the last one did (within a
	// 64th of the budget: what was measured was garbage) doubles what
	// must be measured before the next, up to half the budget, and one
	// that finds it grown starts again from a 32nd. Whatever that gap,
	// Garbage collects once the count and its garbage pass the budget by
	// a 16th (top), within the eighth past it a parse may go.
	top := max(ceil-m.alloc/16, m.alloc+m.alloc/16)
	if m.reserved.Load() > 0 {
		// A step a Peak let through holds what it reserved beside the
		// count, and the call it steps for makes that at its end: the
		// garbage a 16th past the budget beside it took the heap to
		// 1.13 times the budget as a callee made its arguments object
		// (#959 review r1016j S-1). With a reservation the top is the
		// budget.
		top = min(top, m.alloc)
	}
	gap := max(m.junkGap.Load(), m.alloc/junkReserve)
	since := all - m.junkSet.Load()
	if !churn && !ahead && !force && since <= gap && (t <= top || since <= m.alloc/64) {
		return false
	}
	if now := time.Now().UnixNano(); held && !ahead && !force && now < m.junkAt.Load() && (t <= ceil || now < m.junkTo.Load()) {
		return false
	}
	start := time.Now()
	// The parses with a budget running when the collection began and
	// when it ended: one that ended while it marked made some of it.
	shared := besides.Load()
	c := collect()
	shared = max(shared, besides.Load(), 1)
	if held {
		took := time.Since(start)
		m.junkAt.Store(start.Add(5 * took).UnixNano())
		m.junkTo.Store(time.Now().Add(m.junkWait()).UnixNano())
	}
	m.junkGC.Store(c.cycles)
	live := int64(min(c.live, 1<<62))
	// A held collection leaves the count as it is: other work's heap
	// within the budget would otherwise become the count's floor, end
	// the hold, and make the join collect every few MiB, about as often
	// as one holding that heap itself (68 collections, a fifth slower,
	// beside other work holding 60 MiB of a 64 MiB budget).
	// Garbage's leaves the count's floor and the rebases' churn as they
	// were: the checks it measures between count values the script may
	// keep, and a floor at the live heap it found let the ceiling rise
	// to an eighth past that (flat of 500,000 items kept 8 times went to
	// 72 MiB on 64; #959). It takes the count down no further than a
	// 16th past the live heap: what a check counted past what its value
	// holds yet is room the value may still take (a plain object's
	// properties take more just after its table grows), and a count at
	// the live heap let that flat's next round take it, to 1.11 to 1.13
	// times the budget; left as it was, the count's over-counts (128
	// bytes an item for slice) failed valid parses (#959).
	to := live
	if !churn {
		to += m.alloc / 16
	}
	// One junkAhead forced leaves the count as it is too: taken down to
	// the live heap there, the Check after it fitted below the ceiling
	// a value the rebase it would have made fails (live heap and value
	// past the budget), and a Set of a map's numbers, spread, passed at
	// 1.66 times a 64 MiB budget where round 15 failed it (#959 round
	// 16, TestParseAllocIterSetSpreadWithinEighth).
	if live <= m.alloc && !held && !force {
		if churn {
			last := m.live.Swap(live)
			m.churn.Store(last > 0 && live <= last+m.alloc/16)
		}
		// What calls hold (Hold) stays in the count, and their holds as
		// they were: the live heap holds what a call has made of it so
		// far, not what it will make. Taken down to the live heap with
		// the holds let go, the arguments object a call went on making
		// after a collection from the watch went uncounted: two kept
		// beside a loop's garbage passed at 1.12 to 1.24 times a 256
		// MiB budget, the second apply asked against a count of 75 MiB
		// with 200 MiB live (#959 round 16). What the count so takes
		// in twice, a call's part made before the collection, is
		// over-counted, which costs a rebase, not a fail: a rebase
		// fails only by the live heap.
		for {
			old, h := m.used.Load(), max(m.holds.Load(), 0)
			if old <= to+h {
				break
			}
			if h == 0 {
				m.gen.Add(1)
			}
			if m.used.CompareAndSwap(old, to+h) {
				if churn {
					m.floor.Store(live)
				}
				break
			}
		}
	}
	if !churn {
		if last := m.junkLive.Swap(live); last > 0 && live <= last+m.alloc/64 {
			m.junkGap.Store(min(gap*2, m.alloc/2))
		} else {
			m.junkGap.Store(m.alloc / junkReserve)
		}
	}
	m.junkAllocs.Store(heapAllocs())
	var made int64
	if beside && c.lower > 0 && c.live > c.lower {
		made = int64(min(c.live-c.lower, 1<<62)) / shared
	}
	m.junkFrom(live, true, made)
	if x := int64(min(c.objects, 1<<62)) - live; x > 0 && shared == 1 {
		// The heap it left past what it found live is junk too, held
		// or not: what was allocated after it marked, and what it found
		// live that a call let go of as it ended. A collection from the
		// watch in a push that grew its array found 172 MiB live, with
		// the push's old copy, and left 249 MiB of heap; the junk from
		// what it found live was 45 MiB, so once the push let go the
		// meter read 215 MiB where the heap held 250, and the next 38
		// MiB copy took it to 1.19 times a 256 MiB budget. In a hold,
		// the 1 MiB a collection from the watch left past its live heap
		// as a join began took the join to 1.14 times a 16 MiB budget
		// beside 64 MiB of nodes, about one parse in 40 (#959 round
		// 16). Not while other parses with a budget run: the heap holds
		// what they make too, and junk that took it in left no Room, so
		// a PeakAfter rebased and failed by their live heap (one of four
		// parses keeping 26 MiB at 64 MiB, TestParseAllocIterOtherParses).
		m.junk.Add(x)
	}
	if beside {
		m.besideFrom(made, t, c, shared > 1, began)
	} else {
		// A collection from a check: the next beside isn't in a row.
		m.besidePast.Store(0)
		m.besideHold.Store(0)
	}
	m.junkSet.Store(all)
	return true
}

// besideFrom sets what GarbageBeside fails for after its collection,
// in which the script made made: in a hold, the script makes as much
// again while the next collection marks, so a parse whose kept count
// and twice that pass an eighth over the budget twice running, or
// whose kept count and that pass it once, would hold more at once than
// it may (besideHold). Outside a hold, the parse held at once the heap
// the collection found as it marked (c's peak), less what it found live
// past what the parse keeps (its count, or that live heap when less),
// and no more than what the meter measured before it (t: the count,
// the junk and what was reserved) and what was made while it marked.
// A parse that so held more than an eighth over the budget fails: rest
// parameters passed down a chain of calls, keeping about 100 MiB of a
// 256 MiB budget, made 36 to 110 MiB while each collection marked and
// passed at 1.18 to 1.30 times it (#959 round 16). The meter's
// measures alone failed a valid chain whose heap came to 0.79 of the
// budget, and the heap alone counted the garbage parses that had just
// ended left (TestParseAllocIterOtherParses).
//
// While other parses with a budget run (others), when the collection
// began or ended, what was made while it marked is the runtime's
// pacing of them all, and none fails for it: in a hold, their share of
// it failed one of four parses keeping 26 MiB at 64 MiB even three
// times running, and the last of them still running found 150 MiB the
// others made as they ended (TestParseAllocIterOtherParses). So it is
// for a collection that began in a hold read while they ran
// (began.others): the hold may be their values, which the collection
// found let go of once they stopped. So it is with one CPU
// (GOMAXPROCS=1) for a collection in a hold or begun in one: it marks
// the heap other work holds on the CPU the script runs on, so what the
// script made while it marked is how long that took, not what the
// script holds. Read so, a script that kept nothing, churning beside
// 64 MiB of heap the host held, or 256 MiB it let go of mid-parse,
// failed with the heap at 2.5 to 3.7 times its budget where base, r9
// and round 15 passed it (TestParseAllocChurnBesideDroppedHeap and
// review r1016m's probe rows at GOMAXPROCS=1); what the parse keeps
// still fails at its checks, and the garbage it makes there may pass
// the budget by several times (a documented limit).
//
// A collection that began in a hold (began) and ended it found gone
// the least heap past the count the hold read, less what it found past
// the count now (freed): other work's, let go of. Until swept, that is
// in the heap the collection found as it marked, and in what the meter
// measured when the hold's junk took it in (by unknown), so it is taken
// off both. Taken as the parse's, a script that kept nothing, churning
// beside a 64 MiB slice other work let go of as the parse began, failed
// with the heap at 0.08 of its 64 MiB budget, 85 MiB measured, 88 found
// (TestParseAllocChurnBesideDroppedHeap); read as a hold, one keeping
// 26 MiB beside it, the heap at 90 MiB past the slice before the
// watch's first collection, passed at 1.19 times it. There the top is
// the budget: what was freed is read from the hold's readings, and the
// parse's heap, read as 72 MiB with that taken off, came to 1.12 to
// 1.16 times the budget as the test sampled it (the slice, there since
// before the parse, kept the runtime from collecting the garbage the
// script made until the watch's first collection did).
func (m *Meter) besideFrom(made, t int64, c collection, others bool, began holdAt) {
	m.besideHold.Store(0)
	top := m.alloc + m.alloc/8
	switch {
	case others || began.others:
		m.besidePast.Store(0)
	case (m.junkNo.Load() || began.on) && runtime.GOMAXPROCS(0) < 2:
		m.besidePast.Store(0)
	case !m.junkNo.Load():
		m.besidePast.Store(0)
		peak := int64(min(c.peak, 1<<62))
		if began.on {
			freed := max(began.past-max(int64(min(c.live, 1<<62))-m.used.Load(), 0), 0)
			peak -= freed
			t -= max(freed-max(began.by, 0), 0)
			top = m.alloc
		}
		lower := int64(min(c.lower, 1<<62))
		if lower == 0 || peak <= lower {
			return
		}
		kept := min(lower, m.used.Load()+m.reserved.Load())
		if held := min(kept+peak-lower, t+made); held > top {
			m.besideHold.Store(held)
		}
	default:
		kept := m.used.Load() + m.reserved.Load()
		switch hold := kept + 2*made; {
		case hold <= top:
			m.besidePast.Store(0)
		case m.besidePast.Add(1) >= 2 || kept+made > top:
			m.besideHold.Store(hold)
		}
	}
}

// junkReserve: Junk counts toward a ceiling a junkReserve-th of the
// budget lower than the meter's, room for what the parse grows that no
// caller measures as garbage (the objects it makes and keeps, read by
// the meter only after the next collection). Without it, calls just
// under a 16th of a 16 MiB budget (three 10,000-element literals) grew
// the heap 18.95 to 18.96 MB in 10 of 10 runs, past an eighth over
// the budget (18.87 MB), with 2.5 to 2.9 MB of that parse growth
// (#952 review r952z M2). A 32nd brought them to 17.98 to 18.47 MB in
// 10 runs, with TestParseAllocJoinOtherWork forcing 26 to 34
// collections in 30 runs (30 to 32 without); 1 MiB of reserve at 16
// MiB was lower still but forced up to 40.
const junkReserve = 32

// junkPast is the longest a held Junk past the ceiling waits after its
// last collection ended.
const junkPast = 5 * time.Millisecond

// junkWait is how long a held Junk past the ceiling waits after its last
// collection ended: junkPast at a budget of 64 MiB or more, and less in
// step with a smaller budget (1.25 ms at 16 MiB), so that what a join
// makes in it is about an eighth of the budget however small: 8 MiB in
// 5 ms is 1.6 GiB/s, about the rate of the fastest join measured (a
// toString making and dropping an array literal, on an Apple M4 Pro).
func (m *Meter) junkWait() time.Duration {
	return min(time.Duration(float64(junkPast)*float64(m.alloc)/(64<<20)), junkPast)
}

// junkFrom starts Junk's garbage from a collection that found live
// bytes live: what of them the count doesn't cover (other work's, or
// the parse's own that the count missed) is on the heap too, and what
// the count covers but isn't live (it was garbage) is room. When more
// than an eighth of the budget past the count is live, and that leaves
// less than an eighth of the budget below the ceiling, other work holds
// the heap and collecting can't help it: Junk holds, and measures only
// what is made from then (see Junk). Forced is a collection Junk ran and
// waited for; the runtime's own one also marked what was made while it
// marked (beside a pointer-dense heap, tens of MiB), which is junk too:
// a hold measured from 0 after it let a join reach 1.16 times the
// budget beside 48 MiB of nodes (#952 review r952u M1). since is what
// was allocated after the collection, at most: what the heap holds past
// what it marked, outside a hold. For a forced one it is what the parse
// made while it marked (GarbageBeside; 0 from a check), which live
// takes in: in a hold, junk, not other work's.
func (m *Meter) junkFrom(live int64, forced bool, since int64) {
	d := live - m.used.Load()
	if d > m.alloc/8 && live+m.alloc/8 > m.ceiling() {
		by := m.junkBy.Load()
		switch {
		case forced:
			// The caller waited for this collection, so what it marked
			// was live as it began: other work's, to measure from.
			// What was made beside it (since, from GarbageBeside) is
			// the parse's junk, not other work's: measured from 0, the
			// next collection came that much late (#959 review r1016m
			// M1: a join at 1.18 times a 16 MiB budget).
			m.junkBy.Store(max(d-since, 0))
			m.junk.Store(since)
		case m.junkNo.Load() && by >= 0:
			// The runtime's own collection marked what was made while
			// it marked too; past what other work held, that is junk.
			m.junkBy.Store(min(by, d))
			m.junk.Store(max(d-by, 0))
		default:
			// Nothing tells other work's heap from what was made while
			// the runtime's collection marked it (beside a pointer-dense
			// heap, many MiB): all of it is junk, so a collection that
			// can tell comes within an eighth of the budget.
			m.junkBy.Store(-1)
			m.junk.Store(d)
		}
		// Other work's heap is no more than the least the hold has
		// read past the count: a reading takes in what the parse
		// allocated while the collection marked (81 MiB read beside a
		// 64 MiB slice, TestParseAllocChurnBesideDroppedHeap).
		if !m.junkNo.Load() || d < m.holdPast.Load() {
			m.holdPast.Store(d)
		}
		// The hold may be other parses' values: once they stop, a
		// collection that began in it reads their heap let go of
		// (TestParseAllocIterOtherParses spread, failed at 64.3 to
		// 66.8 MiB of 64 as the budget's top).
		if !m.junkNo.Load() {
			m.holdBy.Store(false)
		}
		if besides.Load() > 1 {
			m.holdBy.Store(true)
		}
		m.junkNo.Store(true)
		return
	}
	m.junkBy.Store(-1)
	m.junkNo.Store(false)
	if forced {
		since = 0 // in what it found live
	}
	// What calls hold (Hold) is in the count but not yet all made: the
	// junk is the heap past the count without it, or once they let go
	// of it, the count and the junk fell short of the heap by what they
	// had made of it. A runtime collection ending while a push through
	// Reflect.apply held its growth left the next push's start 10 MiB
	// past count and junk, uncollected, and it passed at 1.22 to 1.30
	// times a 64 MiB budget in 1 to 4 runs of 40 (#959 round 16).
	m.junk.Store(d + max(m.holds.Load(), 0) + since)
}

// holdAt is what a collection found of a hold as it began: whether one
// was on, the live heap past the count its last reading found
// (holdPast, the least of its readings), whether other parses with a
// budget ran at one of them (holdBy), and other work's heap it
// measured (junkBy, -1 unknown).
type holdAt struct {
	on, others bool
	past, by   int64
}

// ceiling is how far the count may go before a rebase: the budget, or
// an eighth of it past where the last rebase left it; after a rebase
// that found the live heap no bigger, an eighth past the budget.
func (m *Meter) ceiling() int64 {
	if m.churn.Load() {
		return m.alloc + m.alloc/8
	}
	return max(m.alloc, m.floor.Load()+m.alloc/8)
}

// Budget is the most one value may take: the smaller of the ParseAlloc
// budget and the ParseMemory (the one that is set), 0 for none. A value
// bigger fails its Check whatever the parse holds, so a built-in that
// sizes a value a step at a time may stop there.
func (m *Meter) Budget() int64 {
	switch {
	case m == nil:
		return 0
	case m.alloc == 0:
		return m.limit
	case m.limit == 0:
		return m.alloc
	}
	return min(m.alloc, m.limit)
}

// Room is how much the parse may still make before its heap would
// reach the budget (0 for nil, or for no ParseAlloc budget): what is
// left below it, or below the ceiling when that is lower, of the count
// and the garbage measured since the last collection (Garbage, Junk).
// The eighth past the budget a rebase's floor gives the ceiling is for
// the count's lag, not for a peak asked ahead: a spread asked against
// it, whose growth may go its own eighth past what it asked, peaked at
// 1.31 times a 256 MiB budget (#959). Other work's heap is never in it: while
// other work holds the heap, the garbage is only what was measured
// since the hold began.
func (m *Meter) Room() int64 {
	if m == nil || m.alloc <= 0 {
		return 0
	}
	return max(min(m.ceiling(), m.alloc)-m.used.Load()-max(m.junk.Load(), 0), 0)
}

// Peak is Fits for a value whose making holds n bytes at once beside
// the parse's heap, garbage included, though it keeps less (an array a
// spread grows, which holds its old copy while it makes the new; #959
// review r1016a M3): when n is more than Room, the heap is collected,
// and n fails unless the live heap and n fit in the budget. Like Fits,
// it counts nothing.
func (m *Meter) Peak(n int64, what func() string) error {
	return m.PeakAfter(n, func() int64 { return n }, what)
}

// PeakAfter is Peak for a value whose making holds n bytes at once
// unless the heap is collected while it is made, and after() once it
// is: when n is more than Room, the heap is collected, and it fails
// unless the live heap and after() fit in the budget (#959 review r1016h
// M1: the growth copies of one spread into an empty array, collected
// while it grows the array, asked as kept failed it at 1.35 times the
// heap it needed). after is called before the collection, to fail one
// past the budget without it, and again once the heap is collected, so
// it can read the heap's goal then. Its result is taken as at most n.
func (m *Meter) PeakAfter(n int64, after func() int64, what func() string) error {
	if m == nil || n < Small {
		return nil
	}
	if e := m.err.Load(); e != nil {
		return e
	}
	held := func() int64 { return min(max(after(), 0), n) }
	if m.limit > 0 && !m.room(held()) {
		return &Error{Limit: m.limit, What: what()}
	}
	if m.alloc > 0 && n > m.Room() && m.junkNo.Load() && besides.Load() > 1 && m.junk.Load() > 0 {
		// While other parses with a budget run beside a hold, what the
		// parse measured since the hold is their garbage too: collect
		// it before taking Room as short. The rebase below fails by the
		// process's live heap, theirs included, and one of four parses
		// keeping 26 MiB at 64 MiB, its junk taken to 39 MiB by the
		// others' garbage, failed a spread's 2.5 MiB in about 1 run of
		// 15 (TestParseAllocIterOtherParses, #959 round 16).
		m.junkRun(0, n, false, false, true)
	}
	if m.alloc > 0 && n > m.Room() {
		// One past the budget even before the collection fails without
		// it, as rebase's does (#959 review r1016a S3).
		if held() > m.alloc || !m.rebase(0, 0, false) || held() > m.alloc-m.live.Load() {
			return &Error{Limit: m.alloc, Alloc: true, What: what()}
		}
	}
	return nil
}

// Reserve holds n bytes beside the count for the garbage measures (Junk,
// Garbage), in place of what it held before (0 lets it go): what a step
// Peak let through holds past what it counts, the old copy of an array
// a spread grows, till the step ends. Its garbage is collected within
// what is left beside it: spaced as for a heap whose live part stays
// put, the collections let a spread of 4.3 million items, fitting at
// 256 MiB, reach 1.31 times the budget at its array's last growth
// (#959). It fails nothing and counts nothing.
func (m *Meter) Reserve(n int64) {
	if m != nil {
		m.reserved.Store(max(n, 0))
	}
}

// Hold counts n bytes the parse holds for a while and then drops (the
// items goja's stack holds for a call while the callee runs, which a
// call it makes may spread again: #959 review r1016d MUST-1), so that
// Room and the ceiling leave them out. It fails nothing: what holds
// them was counted or asked (Peak) as it was made. It returns the
// count's generation, which Unhold is given.
func (m *Meter) Hold(n int64) int64 {
	if m == nil || m.alloc <= 0 || n <= 0 {
		return 0
	}
	gen := m.gen.Load()
	m.used.Add(n)
	m.holds.Add(n)
	return gen
}

// Unhold takes off the count the n bytes Hold counted, once they are
// dropped, unless the count was set from the live heap since (gen
// changed): that took in what the heap held then, the n bytes among
// it, and what it counts past the live heap now is no more than a
// collection finds. It never takes the count below 0.
func (m *Meter) Unhold(n, gen int64) {
	if m == nil || m.alloc <= 0 || n <= 0 || m.gen.Load() != gen {
		return
	}
	for {
		old := m.used.Load()
		if m.gen.Load() != gen {
			return
		}
		if m.used.CompareAndSwap(old, max(old-n, 0)) {
			m.holds.Add(-n)
			return
		}
	}
}

// Counted is what Check has counted since the last rebase (0 for nil).
func (m *Meter) Counted() int64 {
	if m == nil {
		return 0
	}
	return m.used.Load()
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
		if used := m.used.Load(); n > m.ceiling()-used && !m.rebase(n, n, false) {
			return &Error{Limit: m.alloc, Alloc: true, What: what()}
		}
	}
	return nil
}

// Grow is Check for a value of full bytes that a parse makes by adding
// growth bytes to one it has in place (l += t, l.extend(t)): it counts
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
// ParseMemory: its objects now, and when they leave none, what was live
// when a collection began. Within a Tick of the last collection, and
// when no other collection has run since, it doesn't run another, but
// counts what that one found and all the heap has grown by since, so
// that a parse near its limit doesn't collect on every value it checks.
// (Another collection, the runtime's own, frees garbage, which would
// hide what the heap grew by: #952 review r952d.)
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
	c := lastCollection()
	if c.seq == 0 || time.Since(c.at) >= Tick || gcCycles() != c.cycles {
		c = collect()
		objects, _ = heap()
	}
	est := c.lower
	if objects > c.objects {
		est += objects - c.objects
	}
	m.trigger = max(m.trigger, c.live)
	if c.lower <= m.base || int64(c.lower-m.base) <= m.limit {
		m.doubt(c)
	}
	return n <= m.limit-grown(est)
}

// doubt follows a collection that didn't find the parse over its limit
// (m.mu is held). When what it marked was over, it could not tell: the
// parse may have kept what was allocated while it marked. The trigger is
// now past that, so a heap that stops growing there would never be
// collected again and the parse would keep more than its limit without
// failing (#952 round 17: CI's TestMeterStaleLive under -race). So the
// Meter collects again, once the heap grows or after a wait that starts
// at Confirm and doubles to MaxRecheck while collections keep finding
// it so, which bounds what garbage made fast costs.
func (m *Meter) doubt(c collection) {
	if c.live <= m.base || int64(c.live-m.base) <= m.limit {
		m.recheck, m.wait = time.Time{}, 0
		return
	}
	m.wait = min(max(2*m.wait, Confirm), MaxRecheck)
	m.recheck = c.at.Add(m.wait)
}

// collection is what one garbage collection found.
type collection struct {
	seq     uint64    // the collection's number; 0 for none
	at      time.Time // when it ended
	live    uint64    // the live heap it marked
	lower   uint64    // at least what was live when it began
	peak    uint64    // the most heap objects read while it ran
	objects uint64    // the heap objects when it ended
	cycles  uint64    // the runtime's count of collections when it ended
}

// heapMarked is the runtime's count of collections and the bytes the
// last of them marked live (with what was allocated while it marked).
func heapMarked() (uint64, uint64, uint64) {
	s := []metrics.Sample{{Name: cyclesName}, {Name: "/gc/heap/live:bytes"}, {Name: allocsName}}
	metrics.Read(s)
	return s[0].Value.Uint64(), s[1].Value.Uint64(), s[2].Value.Uint64()
}

// heapAllocs is the runtime's count of bytes allocated.
func heapAllocs() uint64 {
	s := []metrics.Sample{{Name: allocsName}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// gcCycles is the runtime's count of collections.
func gcCycles() uint64 {
	s := []metrics.Sample{{Name: cyclesName}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// gc serializes the Meters' collections: one that begins after a caller
// asks is as good to it as its own, so callers at the same time share
// one.
var gc struct {
	mu      sync.Mutex
	started atomic.Uint64
	last    collection
}

// lastCollection returns the last collection collect ran.
func lastCollection() collection {
	gc.mu.Lock()
	defer gc.mu.Unlock()
	return gc.last
}

// collectNow is collect; a test replaces it to have a collection find
// what a busy process's might.
var collectNow = collect

// collect returns a collection that began after it was called: its own,
// or one run for another caller meanwhile.
func collect() collection {
	asked := gc.started.Load()
	gc.mu.Lock()
	defer gc.mu.Unlock()
	if gc.last.seq > asked {
		return gc.last
	}
	seq := gc.started.Add(1) // so a caller that asks from now on waits for the next
	c := runGC()
	c.seq = seq
	gc.last = c
	return c
}

const (
	cyclesName = "/gc/cycles/total:gc-cycles"
	allocsName = "/gc/heap/allocs:bytes"
)

// runGCPoll is how often runGC reads the runtime's count of cycles.
const runGCPoll = 50 * time.Microsecond

// runGC runs a garbage collection. Its live is what the collection
// marked, which takes in all that was allocated while it marked, live
// or not: a process making garbage fast (a parse in a loop of large
// temporary values) can look many MiB over a limit after any
// collection. Its lower is that less what was allocated from before the
// collection to the end of its marking, which a goroutine reads as the
// count of cycles ticks over: it is at most what was live when the
// collection began, and what a parse keeps of what it allocated meanwhile
// counts in the next. Its peak is the most heap objects read as it
// polled: what the heap came to while it marked, before its sweep freed
// any garbage.
func runGC() collection {
	s := []metrics.Sample{{Name: cyclesName}, {Name: allocsName}, {Name: sampleNames[0]}}
	metrics.Read(s)
	cycles, before, peak := s[0].Value.Uint64(), s[1].Value.Uint64(), s[2].Value.Uint64()
	marked := uint64(0)
	done := make(chan struct{})
	go func() {
		runtime.GC()
		close(done)
	}()
	// The cycle's tick is read every runGCPoll, not in a loop of
	// runtime.Gosched: that took a P from the collection's own workers,
	// and a script's loop running beside it (a call's, collected from a
	// timer: jsMemChecks) made a quarter of the budget more while it
	// marked, to 1.22 times a 64 MiB budget with 0.93 of it live (#959
	// review r1016k M2).
	poll := time.NewTicker(runGCPoll)
	defer poll.Stop()
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true
		case <-poll.C:
		}
		metrics.Read(s)
		peak = max(peak, s[2].Value.Uint64())
		if c := s[0].Value.Uint64(); c > cycles {
			cycles, marked = c, s[1].Value.Uint64()
		}
	}
	if marked == 0 {
		marked = s[1].Value.Uint64() // no tick seen: all until now
	}
	// The count first: a collection that ends after it makes the two
	// differ, and room collects again.
	count := gcCycles()
	objects, live := heap()
	c := collection{at: time.Now(), live: live, objects: objects, cycles: count, peak: max(peak, objects)}
	if during := marked - before; marked >= before && during < live {
		c.lower = live - during
	}
	return c
}
