package test

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// hostHolder is the heap other work holds beside a parse.
type hostHolder struct {
	mu sync.Mutex
	v  any
}

// hostBytes is what holding mib MiB of nodes (holdHeap) adds to the
// live heap.
func hostBytes(mib int) int64 {
	runtime.GC()
	a := int64(heapObjects())
	v := holdHeap("nodes", mib)
	runtime.GC()
	b := int64(heapObjects())
	runtime.KeepAlive(v)
	return b - a
}

// parseBesideHost parses tmpl with other work holding mib MiB of nodes
// (holdHeap), as mode:
//
//	held: held, then collected, as the other tests do.
//	after: collected, then held: the last collection before the parse
//	  found less live than the heap holds as it begins.
//	dropmid: held and collected; dropped 20 ms into the parse, and
//	  collected by the other work.
//	dropped: hb bytes in one slice held, collected, and dropped as the
//	  parse begins, left to the runtime's next collection: the last
//	  collection found more live than the heap holds. One slice, not
//	  nodes, so the heap shows it freed at once when it is swept.
//
// It returns the heap's peak growth past what other work held at the
// time (hb, what holding it adds, taken off once a collection after
// the drop has run).
func parseBesideHost(t *testing.T, tmpl string, opts *gottp.CompileOptions, mode string, mib int, hb int64) (int64, error) {
	t.Helper()
	ct := compileT(t, tmpl+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", opts)
	h := &hostHolder{}
	switch mode {
	case "held", "dropmid":
		h.v = holdHeap("nodes", mib)
		runtime.GC()
	case "after":
		runtime.GC()
		h.v = holdHeap("nodes", mib)
	case "dropped":
		b := make([]byte, hb)
		for i := range b {
			b[i] = 1
		}
		h.v = b
		runtime.GC()
	default:
		t.Fatalf("mode %q", mode)
	}
	var dropped atomic.Bool
	if mode == "dropped" {
		h.v = nil
	}
	base := int64(heapObjects())
	var peak atomic.Int64
	peak.Store(-1 << 62)
	var last atomic.Int64
	sample := func() {
		ho := int64(heapObjects())
		v := ho - base
		if mode == "dropped" && !dropped.Load() {
			// Until it is swept the slice is in the heap and in base.
			if ho > last.Load()-hb/2 {
				last.Store(ho)
			} else {
				dropped.Store(true)
			}
		}
		if dropped.Load() {
			v += hb
		}
		if v > peak.Load() {
			peak.Store(v)
		}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			sample()
			time.Sleep(200 * time.Microsecond)
		}
	}()
	if mode == "dropmid" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
			h.mu.Lock()
			h.v = nil
			h.mu.Unlock()
			runtime.GC() // swept before it returns
			dropped.Store(true)
		}()
	}
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	close(done)
	wg.Wait()
	sample()
	h.mu.Lock()
	runtime.KeepAlive(h.v)
	h.v = nil
	h.mu.Unlock()
	runtime.GC()
	return peak.Load(), err
}

// A script that keeps little and churns beside a heap other work lets
// go, just before the parse (dropped) or during it (dropmid), passes
// within an eighth of its budget. The script's churn, measured while
// the meter read the heap as other work's, came to 85 MiB before the
// watch's first collection ended the hold; that collection was then
// read as if no hold had run, the heap it found as it marked (the
// slice let go, not yet swept) taken as the parse's, and the parse
// failed at 0.08 to 0.25 of a 64 MiB budget where base, r9 and round
// 15 passed it (#959 round 16). One keeping 0.40 of it beside its
// churn passes within the eighth or fails: read as a hold, the heap
// came to 90 MiB past the slice before the watch's first collection,
// and it passed at 1.13 to 1.19 times the budget where base failed it.
// With one CPU none fails for what it makes while a collection the
// watch asks for in the hold marks, which there is how long that took:
// beside 256 MiB let go of mid-parse, pure churn failed with the heap
// at 3.0 to 3.7 times the budget where base, r9 and round 15 passed it,
// at 0.3 to 0.8. There the scripts pass and may pass the budget by
// more than the eighth (a documented limit), so the eighth isn't
// checked.
func TestParseAllocChurnBesideDroppedHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	G := "var s = 0; for (var k = 0; k < 400; k++) { var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); s += x.length; } "
	A := func(f float64) string {
		return fmt.Sprintf("var a = new Array(%d).fill(1.5); ", int(f*float64(64<<20))/16)
	}
	rows := []struct {
		name, body string
		pass       bool
	}{
		{"plain churn", G + "data.r = s;", true},
		{"fn churn", "function g() { " + G + "return s; } data.r = g();", true},
		{"plain churn beside a list", A(0.06) + G + "data.r = s + a.length;", true},
		{"plain churn beside 0.40", A(0.40) + G + "data.r = s + a.length;", false},
		{"fn churn beside 0.40", A(0.40) + "function g() { " + G + "return s; } data.r = g() + a.length;", false},
	}
	const budget = 64 << 20
	for _, mib := range []int{64, 256} {
		hb := hostBytes(mib)
		for _, r := range rows {
			for _, mode := range []string{"dropped", "dropmid"} {
				t.Run(fmt.Sprintf("%d MiB/%s/%s", mib, r.name, mode), func(t *testing.T) {
					for range iterReps() {
						peak, err := parseBesideHost(t, jsMacro(r.body), iterOpts(budget), mode, mib, hb)
						t.Logf("peak %.3f of the budget, failed %v", float64(peak)/budget, err != nil)
						if err != nil && (r.pass || !strings.Contains(err.Error(), "ParseAlloc")) {
							t.Errorf("err %v at a peak of %.2f times the budget, want none", err, float64(peak)/budget)
						} else if err == nil && peak > budget+budget/8 && runtime.GOMAXPROCS(0) > 1 {
							t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/budget)
						}
					}
				})
			}
		}
	}
}

// A script beside other work's heap stays within an eighth past its
// budget or fails for it, whether that heap was held before the parse,
// allocated after the last collection before it, or let go during it
// (#959 review r1016m M1-M3). The Meter read how much of the heap was
// other work's from the live heap the last collection found, and
// trusted it: allocated after it (after), a join's garbage passed at
// 1.20 times a 16 MiB budget, 38 parses of 40; let go mid-parse
// (dropmid), the heap stood under it, the watch never collected again,
// and a function churning beside the arguments it keeps passed at 1.30
// times 64 MiB. Beside a held heap the timer's collections take long
// enough to mark that the script, churning while they run, made a 16th
// of the budget or more beside each: those passed at 1.21 to 1.34
// times 64 MiB beside 64 MiB held and 2.4 to 2.6 times it beside 256,
// where base failed them loud; let go just before the parse (dropped),
// at 1.10 to 1.29 times. Each passes within an eighth or fails. With
// one CPU none fails for what it makes while a collection in the
// host's hold marks (TestParseAllocChurnBesideDroppedHeap), so there
// they may pass the budget by several times (a documented limit) and
// the eighth isn't checked.
func TestParseAllocBesideHostHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	G := "var s = 0; for (var k = 0; k < 400; k++) { var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); s += x.length; } "
	// 0.06 of a 64 MiB budget in 16-byte items, as the review's rows.
	A := fmt.Sprintf("var a = new Array(%d).fill(1.5); ", 251658)
	lit := "[" + strings.Repeat("0, ", 9999) + "0]"
	three := fmt.Sprintf("var seq = [3]; function mk(r) { return {toString: function () { for (var k = 0; k < r; k++) { var t = %s; } return ''; }}; } var a = []; for (var i = 0; i < 200; i++) a.push(mk(seq[i %% seq.length])); data.n = a.join('').length;", lit)
	type row struct {
		name, body string
		budget     int64
		modes      []string
	}
	all := []string{"held", "after", "dropmid", "dropped"}
	rows := []row{
		{"three lits", three, 16 << 20, []string{"held", "after"}},
		{"args apply", A + "function g() { " + G + "return s + arguments.length; } data.r = g.apply(null, a);", 64 << 20, all},
		{"nested outer", A + "function g() { " + G + "return s; } function h() { return g() + arguments.length; } data.r = h.apply(null, a);", 64 << 20, all},
		{"recursion", A + "function r(n) { if (!n) return 0; var x = []; for (var i = 0; i < 5000; i++) x.push('x' + i); return x.length + r(n - 1); } function g() { var s = 0; for (var k = 0; k < 40; k++) s += r(10); return s + arguments.length; } data.r = g.apply(null, a);", 64 << 20, all},
		{"kept then churn", A + "function k() { return arguments; } var K = k.apply(null, a); " + G + "data.r = s + K.length;", 64 << 20, all},
	}
	for _, mib := range []int{64, 256} {
		hb := hostBytes(mib)
		for _, r := range rows {
			if r.budget < 64<<20 && mib > 64 {
				continue
			}
			for _, mode := range r.modes {
				t.Run(fmt.Sprintf("%d MiB/%s/%s", mib, r.name, mode), func(t *testing.T) {
					opts := iterOpts(r.budget)
					for range iterReps() {
						peak, err := parseBesideHost(t, jsMacro(r.body), opts, mode, mib, hb)
						t.Logf("peak %.3f of the budget, failed %v", float64(peak)/float64(r.budget), err != nil)
						if err != nil && !strings.Contains(err.Error(), "ParseAlloc") {
							t.Errorf("err %v, want ParseAlloc", err)
						} else if err == nil && peak > r.budget+r.budget/8 && runtime.GOMAXPROCS(0) > 1 {
							t.Errorf("passed with the heap grown by %.2f times the budget", float64(peak)/float64(r.budget))
						}
					}
				})
			}
		}
	}
}
