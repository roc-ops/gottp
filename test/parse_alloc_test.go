package test

import (
	"errors"
	"fmt"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// The built-ins a macro could make a huge value with check its size
// before they make it (#929, #952 review): each fails the parse with
// ErrMemoryLimit while the heap has barely grown, under an explicit
// ParseMemory and under Sandbox's default per-parse budget
// (MacroLimits.ParseAlloc), and parses running side by side don't fail
// each other.

func pyMacro(body string) string {
	return "<macro>\ndef m(data):\n" + body + "\n    return data\n</macro>"
}

func jsMacro(body string) string {
	return "<macro language=\"js\">\nfunction m(data) { " + body + " return data; }\n</macro>"
}

// forcedGCs is how many collections the process has forced (runtime.GC).
func forcedGCs() uint64 {
	s := []metrics.Sample{{Name: "/gc/cycles/forced:gc-cycles"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

func heapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// heapLive is the heap the last collection found live: what is kept,
// without the garbage made since.
func heapLive() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// parsePeak parses tmpl's one-line input and returns the most the heap
// grew by while it ran, and the error.
func parsePeak(t *testing.T, tmpl string, opts *gottp.CompileOptions) (int64, error) {
	t.Helper()
	peak, _, err := parseHeaps(t, tmpl, opts)
	return peak, err
}

// parseHeaps is parsePeak's peak, and the most the live heap (as each
// collection found it) grew by: what the parse kept, which garbage the
// collector has yet to reach doesn't change.
func parseHeaps(t *testing.T, tmpl string, opts *gottp.CompileOptions) (int64, int64, error) {
	t.Helper()
	ct := compileT(t, tmpl+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", opts)
	runtime.GC()
	base, baseLive := heapObjects(), heapLive()
	var peak, live atomic.Uint64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	sample := func() {
		if h := heapObjects(); h > peak.Load() {
			peak.Store(h)
		}
		if h := heapLive(); h > live.Load() {
			live.Store(h)
		}
	}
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
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	close(done)
	wg.Wait()
	sample()
	return int64(peak.Load()) - int64(base), int64(live.Load()) - int64(baseLive), err
}

// builtinCases are the r952a review's rows: each value would take from
// several hundred MiB to GiBs.
var builtinCases = []struct{ name, tmpl, mention string }{
	{"py sorted", pyMacro("    data['n'] = len(sorted(range(50000000)))"), "sorted()"},
	{"py enumerate", pyMacro("    data['n'] = len(enumerate(range(20000000)))"), "enumerate()"},
	{"py zip", pyMacro("    data['n'] = len(zip(range(40000000), range(40000000)))"), "zip()"},
	{"py reversed", pyMacro("    data['n'] = len(reversed(range(80000000)))"), "reversed()"},
	{"py aliased join", pyMacro("    s = 'x' * 1000000\n    l = [s] * 800\n    j = ''.join\n    data['n'] = len(j(l))"), "join"},
	{"py getattr join", pyMacro("    s = 'x' * 1000000\n    l = [s] * 800\n    data['n'] = len(getattr('', 'join')(l))"), "join"},
	{"py format width", pyMacro("    data['n'] = len('{:>800000000}'.format(1))"), "str.format"},
	{"py percent width", pyMacro("    data['n'] = len('%800000000d' % 1)"), "%"},
	{"py split", pyMacro("    s = ' ' * 40000000\n    data['n'] = len(s.split(' '))"), "split"},
	// 1,200 MB of text: past the 1 GiB default by itself, now that the
	// Sandbox makes a join's text once at its size (#952 review r952o M2;
	// 800 MB failed only on goja's own join's copies).
	{"js join", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(1200).fill(s); data.n = a.join('').length;"), "join"},
	{"js string concat apply", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(1500).fill(s); data.n = ''.concat.apply('', a).length;"), "concat"},
	{"js replaceAll", jsMacro("var s = 'a'.repeat(6000); data.n = s.replaceAll('a', 'b'.repeat(200000)).length;"), "replaceAll"},
	{"js replace regexp", jsMacro("var s = 'a'.repeat(6000); data.n = s.replace(/a/g, 'b'.repeat(200000)).length;"), "replace"},
	// many matches: their count and length are found without a walk.
	{"js replace regexp many matches", jsMacro("var s = 'a'.repeat(12000); data.n = s.replace(/a/g, 'b'.repeat(100000)).length;"), "replace"},
	// A replacement's $< and $n are two chars each (goja has no named
	// groups in a replacement, and a $n past the groups is text), which
	// an empty match makes many copies of; a $n's group may be far
	// longer than its match (a lookahead's); a sticky pattern starts at
	// its lastIndex; an exec of the pattern's own, or a [Symbol.replace]
	// called directly, makes the matches (#952 review r952c M4, M5).
	{"js replaceAll '' $<", jsMacro("var s = 'x'.repeat(40000); data.n = s.replaceAll('', '$<'.repeat(15000)).length;"), "replaceAll"},
	{"js replace empty match $1", jsMacro("var s = 'x'.repeat(20000); data.n = s.replace(/(?:)/g, '$1'.repeat(30000)).length;"), "replace"},
	{"js replace lookahead group", jsMacro("var s = 'x'.repeat(1000); data.n = s.replace(/(?=(x+))/g, '$1'.repeat(2500)).length;"), "replace"},
	// A $` (or $') makes each match's size depend on where it is, so the
	// check walks the matches, and fails as soon as the count is over
	// the limit, not after the last one.
	{"js replace $` walks the matches", jsMacro("var s = 'x'.repeat(4000); data.n = s.replace(/x/g, '$\x60'.repeat(150)).length;"), "replace"},
	{"js replace sticky lastIndex", jsMacro("var s = 'a' + 'x'.repeat(300000); var re = /x+/y; re.lastIndex = 1; data.n = s.replace(re, '$&'.repeat(3000)).length;"), "replace"},
	{"js replace own exec", jsMacro("var big = 'x'.repeat(300000), s = 'q'.repeat(70000), re = /zz/g, k = 0; re.exec = function (t) { if (k++ < 1) { var m = [big]; m.index = 0; m.input = t; return m; } return null; }; data.n = s.replace(re, '$&'.repeat(4000)).length;"), "replace"},
	{"js Symbol.replace called", jsMacro("data.n = /x/g[Symbol.replace]('x'.repeat(3000), 'ab'.repeat(200000)).length;"), "Symbol.replace"},
	{"js Symbol.replace of a custom pattern", jsMacro("var o = {}; o[Symbol.replace] = function (s, r) { return RegExp.prototype[Symbol.replace].call(/x/g, s, r); }; data.n = 'x'.repeat(3000).replace(o, 'ab'.repeat(200000)).length;"), "replace"},
	{"js Uint8Array", jsMacro("data.n = new Uint8Array(1500000000).length;"), "Uint8Array"},
	{"js ArrayBuffer", jsMacro("data.n = new ArrayBuffer(1500000000).byteLength;"), "ArrayBuffer"},
	{"js spread keys", jsMacro("data.n = [...Array(50000000).keys()].length;"), "keys"},
	{"js array concat apply", jsMacro("var a = new Array(60000).fill(1); var b = new Array(800).fill(a); data.n = [].concat.apply([], b).length;"), "concat"},
	{"js JSON", jsMacro("var s = 'x'.repeat(1000000); var a = new Array(800).fill(s); data.n = JSON.stringify(a).length;"), "stringify"},
	{"js padStart", jsMacro("data.n = 'a'.padStart(1500000000).length;"), "padStart"},
	{"js Array fill", jsMacro("data.n = Array(900000000).fill(0).length;"), "fill"},
	{"js flat", jsMacro("var a = new Array(60000).fill(1); var b = new Array(800).fill(a); data.n = b.flat().length;"), "flat"},
}

func TestParseAllocBuiltins(t *testing.T) {
	for _, limits := range []struct {
		name string
		opts *gottp.CompileOptions
	}{
		// The rows want the size check's error, not a timeout's: a long
		// Timeout and ParseTimeout keep a slow (race) build to the check.
		// ParseAlloc is Sandbox's default.
		{"ParseMemory 64 MiB", &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: 64 << 20, Timeout: 30 * time.Second, ParseTimeout: time.Minute}}},
		{"default Sandbox", &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{Timeout: 30 * time.Second, ParseTimeout: time.Minute}}},
	} {
		for _, tc := range builtinCases {
			t.Run(limits.name+"/"+tc.name, func(t *testing.T) {
				// These two make the budget's worth (1 GiB) before they
				// fail, a write at a time in goja, which the race
				// detector slows about eightfold, past the Timeout (#952
				// r12); the ParseMemory row runs them under it.
				if raceEnabled && limits.name == "default Sandbox" && (tc.mention == "stringify" || tc.mention == "flat") {
					t.Skip("makes 1 GiB a write at a time; runs without -race")
				}
				grew, err := parsePeak(t, tc.tmpl, limits.opts)
				if !errors.Is(err, gottp.ErrMemoryLimit) || !errors.Is(err, gottp.ErrSandbox) {
					t.Fatalf("error %v, want one matching ErrMemoryLimit and ErrSandbox", err)
				}
				if !strings.Contains(err.Error(), tc.mention) {
					t.Errorf("error %q doesn't name %q", err, tc.mention)
				}
				// Before the value is made: the heap grows by its inputs
				// (up to 60 MiB above) and little more. JSON.stringify
				// and flat read each value once (#952 review r952h B2),
				// so they check as they read, and fail once what they
				// have made is more than is left: within the budget and
				// an eighth.
				max := int64(200 << 20)
				if tc.mention == "stringify" || tc.mention == "flat" {
					max = 1<<30 + 1<<27
				}
				if grew > max {
					t.Errorf("the heap grew by %d MiB before the error", grew>>20)
				}
				t.Logf("the heap grew by %d MiB before the error", grew>>20)
			})
		}
	}
}

// flat of many small or empty pieces keeps to the budget and passes
// when the result fits: the work per piece is counted, not only the
// items (#952 review r952k M1).
func TestParseAllocFlatPieces(t *testing.T) {
	if raceEnabled {
		t.Skip("walks millions of pieces a step at a time in goja; runs without -race")
	}
	limit := func(n int64) *gottp.CompileOptions {
		return &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: n, Timeout: 30 * time.Second, ParseTimeout: time.Minute}}
	}
	for _, tc := range []struct {
		name   string
		tmpl   string
		budget int64
		fail   bool
	}{
		{"empty pieces, small budget", jsMacro("var b = new Array(750000).fill([]); var k = []; for (var r = 0; r < 8; r++) k.push(b.flat(), b.flat().concat(b)); data.n = k.length;"), 128 << 20, true},
		{"empty pieces, big budget", jsMacro("var b = new Array(2000000).fill([]); data.n = b.flat().length;"), 1 << 30, false},
		{"one-item pieces, big budget", jsMacro("var b = new Array(2000000).fill([1]); data.n = b.flat().length;"), 1 << 30, false},
		{"one-item pieces, small budget", jsMacro("var b = new Array(750000).fill([1]); var k = []; for (var r = 0; r < 8; r++) k.push(b.flat()); data.n = k.length;"), 128 << 20, true},
		{"self-nested pieces, big budget", jsMacro("var a = []; a.push(a); var b = new Array(2000000).fill(a); data.n = b.flat().length;"), 1 << 30, false},
		{"self-nested pieces, small budget", jsMacro("var a = []; a.push(a); var b = new Array(750000).fill(a); var k = []; for (var r = 0; r < 8; r++) k.push(b.flat()); data.n = k.length;"), 128 << 20, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grew, kept, err := parseHeaps(t, tc.tmpl, limit(tc.budget))
			t.Logf("the heap grew by %d MiB, kept %d MiB (%v)", grew>>20, kept>>20, err)
			if tc.fail != (err != nil) || err != nil && !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit: %v", err, tc.fail)
			}
			// What the script keeps (the live heap at the last
			// collection) stays within the budget and an eighth. The
			// peak also counts what each flat leaves behind: garbage
			// the collector lets grow to about the live heap again
			// before it runs, so how high it gets depends on when the
			// collector runs (Sandbox off peaks at 1.6 times this
			// budget for the one-item script). Failing, the peak stays
			// under twice the budget at GOMAXPROCS 1, 2, 4 and 8 (181
			// to 195 MiB, keeping 100 to 128, measured on 128 MiB, 10 runs
			// each; #952 review r952l M2).
			if max := tc.budget + tc.budget/8; kept > max {
				t.Errorf("the heap kept %d MiB, past %d MiB", kept>>20, max>>20)
			}
			max := tc.budget + tc.budget/8
			if tc.fail {
				max = 2 * tc.budget
			}
			if grew > max {
				t.Errorf("the heap grew by %d MiB, past %d MiB", grew>>20, max>>20)
			}
		})
	}
}

// A join inside a join (an item's toString joining the array again, an
// array inside an array, or one inside itself) counts each level's text
// so far as it grows: each level held its text uncounted until it ended,
// so 40 levels kept 4.2 times a 64 MiB budget and peaked at 7.4 times
// (#952 review r952n M1), and an array of 4,096 nulls inside itself
// reached 780 MB on a 64 MiB budget (#952 review r952o M2: each level's
// slots and overhead went uncounted). What the script keeps, and
// failing, the heap's peak, stay within the budget and an eighth; a
// nesting that fits gives its text.
func TestParseAllocJoinNested(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: 64 << 20, Timeout: 30 * time.Second, ParseTimeout: time.Minute}}
	reentry := func(item string, levels int) string {
		return fmt.Sprintf("var c = 0, a = new Array(65536).fill(%s); a.push({ toString: function () { return c++ < %d ? a.join() : 'y'; } }); data.n = a.join().length;", item, levels)
	}
	for _, tc := range []struct {
		name string
		tmpl string
		want int
	}{
		{"re-entry, 40 levels", jsMacro(reentry("'x'.repeat(100)", 40)), 0},
		{"re-entry past ASCII, 40 levels", jsMacro(reentry("'\u20ac'.repeat(100)", 40)), 0},
		{"inside itself", jsMacro("var a = new Array(65536).fill('x'.repeat(100)); a.push(a); data.n = a.join().length;"), 0},
		{"inside itself, empty items", jsMacro("var a = new Array(4096).fill(null); a.push(a); data.n = a.join('').length;"), 0},
		{"inside each other, 40 arrays", jsMacro("var s = 'x'.repeat(100), b = new Array(65536).fill(s), cur = 'end'; for (var k = 0; k < 40; k++) { var n = b.slice(); n.push(cur); cur = n; } data.n = cur.join().length;"), 0},
		{"re-entry that fits", jsMacro(reentry("'x'", 3)), 4*65536*2 + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grew, kept, err := parseHeaps(t, tc.tmpl, limit)
			t.Logf("the heap grew by %d MiB, kept %d MiB (%v)", grew>>20, kept>>20, err)
			if tc.want == 0 && !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if tc.want != 0 && err != nil {
				t.Fatal(err)
			}
			budget := int64(64 << 20)
			if max := budget + budget/8; kept > max {
				t.Errorf("the heap kept %d MiB, past %d MiB", kept>>20, max>>20)
			}
			// The 40 arrays' setup (slice and push) peaked 1.17 to 1.21
			// times the budget before its garbage was measured (#959).
			if max := budget + budget/8; grew > max {
				t.Errorf("the heap grew by %d MiB, past %d MiB", grew>>20, max>>20)
			}
		})
	}
}

// A join inside itself whose items a macro's toString or valueOf
// converts fails within its budget with the heap's peak within an
// eighth over it, as the docs say: each such conversion is a call,
// which makes more garbage than a plain item's, and the join charged
// it as one (a peak of 1.15 to 1.28 times a 64 MiB budget, #952
// review r952p M2), nor did it charge a plain item all its garbage
// (an array of 30,000 'x' inside itself, 1.15 times a 128 MiB one).
// A join of such items that fits isn't failed.
func TestParseAllocJoinWithinEighth(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	self := func(n int, item string) string {
		return fmt.Sprintf("var e = %s; var a = new Array(%d).fill(e); a.push(a); data.n = a.join('').length;", item, n)
	}
	// toStrings that make one big value they drop, which no estimate
	// counts: a 1000-element array literal, a 200-property object
	// literal (#952 review r952s M1: 1.56 to 2.24 times the budget while
	// what was measured was capped at 4 KiB an object).
	arr := "{toString: function () { var t = [" + strings.Repeat("0, ", 999) + "0]; return ''; }}"
	var props []string
	for i := range 200 {
		props = append(props, fmt.Sprintf("p%d: %d", i, i))
	}
	obj := "{toString: function () { var t = {" + strings.Join(props, ", ") + "}; return ''; }}"
	keep := func(n int, item string) string {
		return fmt.Sprintf("var keep = 'x'.repeat(48 << 20); var e = %s; var a = new Array(%d).fill(e); data.n = a.join('').length + keep.length;", item, n)
	}
	// An array built by push isn't counted as it is built, one built by
	// fill is: what the push loop makes is measured as garbage instead
	// (#959; #952 review r952t M-a: 1.14 to 1.15 times the budget).
	keepPush := func(n int, item string) string {
		return fmt.Sprintf("var keep = 'x'.repeat(48 << 20); var e = %s; var a = []; for (var i = 0; i < %d; i++) a.push(e); data.n = a.join('').length + keep.length;", item, n)
	}
	rep := "{toString: function () { var t = 'x'.repeat(1e4); return ''; }}"
	// A toString that makes and drops 100,000 elements of literals,
	// about 1.6 MB a call: read every 16 objects, the heap let 25 MiB of
	// it pass between reads, and beside 64 MiB of nodes other work held
	// the join reached 1.22 times a 64 MiB budget (#952 review r952v
	// M2). Ten 10,000-element literals keep the script small: compiling
	// one of 100,000 elements made 75 MiB of garbage before the join.
	lits := func(k int) string {
		return fmt.Sprintf("{toString: function () { var t; for (var k = 0; k < %d; k++) t = [%s0]; return ''; }}", k, strings.Repeat("0, ", 9999))
	}
	huge := lits(10)
	pushed := func(n int, item string) string {
		return fmt.Sprintf("var e = %s; var a = []; for (var i = 0; i < %d; i++) a.push(e); data.n = a.join('').length;", item, n)
	}
	// mixed: object i's toString makes seq[i % len(seq)] 10,000-element
	// arrays, as literals or (push) built by push, or with grow > 0,
	// floor(i*grow/1000) of them.
	mixed := func(n int, seq string, push bool, grow int) string {
		t := "[" + strings.Repeat("0, ", 9999) + "0]"
		if push {
			t = "[]; for (var j = 0; j < 10000; j++) t.push(0)"
		}
		r := "seq[i % seq.length]"
		if grow > 0 {
			r = fmt.Sprintf("Math.floor(i * %d / 1000)", grow)
		}
		return fmt.Sprintf("var seq = [%s]; function mk(r) { return {toString: function () { for (var k = 0; k < r; k++) { var t = %s; } return ''; }}; } var a = []; for (var i = 0; i < %d; i++) a.push(mk(%s)); data.n = a.join('').length;", seq, t, n, r)
	}
	// every: seq of p entries, big then small p-1 times.
	every := func(p, big, small int) string {
		seq := []string{fmt.Sprint(big)}
		for range p - 1 {
			seq = append(seq, fmt.Sprint(small))
		}
		return strings.Join(seq, ", ")
	}
	// after: seq of p entries, big, then mid k times, then small.
	after := func(p, big, k, mid, small int) string {
		seq := []string{fmt.Sprint(big)}
		for i := 1; i < p; i++ {
			n := small
			if i <= k {
				n = mid
			}
			seq = append(seq, fmt.Sprint(n))
		}
		return strings.Join(seq, ", ")
	}
	// alt: seq of p entries, big, then mid and small in turn.
	alt := func(p, big, mid, small int) string {
		seq := []string{fmt.Sprint(big)}
		for i := 1; i < p; i++ {
			n := small
			if i%2 == 1 {
				n = mid
			}
			seq = append(seq, fmt.Sprint(n))
		}
		return strings.Join(seq, ", ")
	}
	// pushEvery: object i's toString pushes four 10,000-element arrays
	// every 20th call and one of 6,000 otherwise.
	pushEvery := func(n int) string {
		return fmt.Sprintf("function mk(i) { return {toString: function () { var r = i %% 20 === 0 ? 4 : 1, m = i %% 20 === 0 ? 10000 : 6000; for (var k = 0; k < r; k++) { var t = []; for (var j = 0; j <= m; j++) t.push(0); } return ''; }}; } var a = []; for (var i = 0; i < %d; i++) a.push(mk(i)); data.n = a.join('').length;", n)
	}
	for _, tc := range []struct {
		name   string
		budget int64
		body   string
		fits   bool
		held   int // MiB of nodes other work holds (holdHeap)
	}{
		{"toString objects", 64 << 20, self(4096, "{toString: function () { return ''; }}"), false, 0},
		{"toString objects, 128 MiB", 128 << 20, self(16384, "{toString: function () { return ''; }}"), false, 0},
		{"toString objects, 16384", 64 << 20, self(16384, "{toString: function () { return ''; }}"), false, 0},
		{"toString objects giving ab", 64 << 20, self(16384, "{toString: function () { return 'ab'; }}"), false, 0},
		{"valueOf objects", 64 << 20, self(16384, "{valueOf: function () { return 1; }, toString: undefined}"), false, 0},
		{"re-entry through objects", 64 << 20, "var e = {toString: function () { return ''; }}; var a = new Array(16384).fill(e), c = 0; a.push({toString: function () { return c++ < 2000 ? a.join('') : ''; }}); data.n = a.join('').length;", false, 0},
		{"numbers", 64 << 20, self(16384, "1.5"), false, 0},
		// toStrings that make a new string each call (#952 review r952q M2):
		// their garbage is counted as the heap measures it.
		{"toString giving repeat(10)", 64 << 20, self(16384, "{toString: function () { return 'x'.repeat(10); }}"), false, 0},
		{"toString giving repeat(10), 128 MiB", 128 << 20, self(16384, "{toString: function () { return 'x'.repeat(10); }}"), false, 0},
		{"toString giving repeat(100), 256 MiB", 256 << 20, self(16384, "{toString: function () { return 'x'.repeat(100); }}"), false, 0},
		{"toString giving repeat(100)", 64 << 20, self(16384, "{toString: function () { return 'x'.repeat(100); }}"), false, 0},
		// The slice and join rows run at smaller budgets: at 64 MiB they
		// took 9 and 28 s, which the CI's test package can't spare (#952
		// review r952r S1).
		{"toString giving a slice, 32 MiB", 32 << 20, "var big = 'y'.repeat(1000); " + self(16384, "{toString: function () { return big.slice(0, 100); }}"), false, 0},
		{"toString giving padStart", 64 << 20, self(16384, "{toString: function () { return ''.padStart(100, 'x'); }}"), false, 0},
		{"toString giving a join, 16 MiB", 16 << 20, "var b = ['p', 'q']; " + self(16384, "{toString: function () { return b.slice(0, 1).join(''); }}"), false, 0},
		{"short strings, 128 MiB", 128 << 20, self(30000, "'x'"), false, 0},
		// At 64 MiB these took 45 and 68 s, so they run at 16 MiB.
		{"toString making an array literal, 16 MiB", 16 << 20, self(4096, arr), false, 0},
		{"toString making an object literal, 16 MiB", 16 << 20, self(4096, obj), false, 0},
		// 65,536 items with 48 MiB kept reached 72 to 73 MiB when the
		// heap was collected only once past the ceiling.
		{"toString making an array literal, 48 MiB kept", 64 << 20, keep(65536, arr), true, 0},
		{"toString making an object literal, 48 MiB kept", 64 << 20, keep(65536, obj), true, 0},
		{"pushed, toString making an array literal, 48 MiB kept", 64 << 20, keepPush(65536, arr), true, 0},
		{"pushed, toString making repeat(1e4), 48 MiB kept", 64 << 20, keepPush(65536, rep), true, 0},
		// A script's own push loop, and goja's own slice (about 200
		// bytes an item allocated, 16 kept), make garbage no count sees:
		// numbers pushed beside 48 MiB kept reached 1.17 times the
		// budget, a push loop then a join of another array 1.22 times,
		// and 40 slices of 65,536 items, joined or not, 1.17 to 1.21
		// times; the checks now give it to Junk (#959).
		{"pushed numbers, 48 MiB kept", 64 << 20, keepPush(65536, "1.5"), true, 0},
		{"pushed numbers, then another array joined, 48 MiB kept", 64 << 20, "var keep = 'x'.repeat(48 << 20); var p = []; for (var i = 0; i < 65536; i++) p.push(1.5); var a = new Array(65536).fill(1.5); data.n = a.join('').length + keep.length + p.length;", true, 0},
		{"40 slices of 65,536 items kept", 64 << 20, "var s = 'x'.repeat(100), b = new Array(65536).fill(s), cur = 'end'; for (var k = 0; k < 40; k++) { var n = b.slice(); n.push(cur); cur = n; } data.n = cur.length;", true, 0},
		{"objects that fit, 200 levels", 64 << 20, "var e = {toString: function () { return ''; }}; var a = new Array(4096).fill(e), c = 0; a.push({toString: function () { return c++ < 200 ? a.join('') : ''; }}); data.n = a.join('').length;", true, 0},
		{"objects that fit, 20 levels", 64 << 20, "var e = {toString: function () { return 'ab'; }}; var a = new Array(4096).fill(e), c = 0; a.push({toString: function () { return c++ < 20 ? a.join('') : ''; }}); data.n = a.join('').length;", true, 0},
		{"toString making ten 10,000-element literals, 64 MiB of nodes held", 64 << 20, pushed(327, huge), true, 64},
		// One call's garbage no read of the heap can split: the peak was
		// about the ceiling plus a call's garbage, 1.16, 1.26 and 2.05
		// times a 16 MiB budget for 10, 40 and 100 literals a call (1.6,
		// 6.4 and 16 MB), and 1.25 times a 64 MiB one for 100 (#952
		// review r952w M1). The Meter now collects before a call that
		// would take the heap past the ceiling. A hundred a call at 16
		// MiB is TestParseAllocJoinNoWorseThanACall: one call alone
		// passes that budget.
		{"toString making ten 10,000-element literals, 16 MiB, 64 MiB of nodes held", 16 << 20, pushed(200, lits(10)), true, 64},
		// Calls just under a 16th of the budget get no collection ahead,
		// and the objects' own parsing grows the heap 2.5 to 2.9 MB that
		// no count covers: three literals a call grew it 18.95 to 18.96
		// MB at 16 MiB, past the 18.87 an eighth over (#952 review
		// r952z M2). The join's ceiling is now a 32nd lower.
		{"toString making three 10,000-element literals, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(200, "3", false, 0), true, 64},
		{"toString making 40 10,000-element literals, 16 MiB, 64 MiB of nodes held", 16 << 20, pushed(200, lits(40)), true, 64},
		{"toString making 40 10,000-element literals, 64 MiB of nodes held", 64 << 20, pushed(200, lits(40)), true, 64},
		{"toString making 100 10,000-element literals, 64 MiB of nodes held", 64 << 20, pushed(200, lits(100)), true, 64},
		// Calls of mixed sizes: a cheap call's read set the next window
		// to 16 objects, and nothing collected ahead of the big calls in
		// it, so alternating none and four pushed arrays (7.9 MB) reached
		// 4.33 times a 16 MiB budget, none and 40 literals 3.76 times,
		// none and 100 literals 2.61 times a 32 MiB one, and arrays
		// growing from none to three 1.96 times (#952 review r952x M1).
		{"toString making none or four pushed arrays in turn, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(100, "0, 4", true, 0), true, 64},
		{"toString making none or 40 literals in turn, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(100, "0, 40", false, 0), true, 64},
		{"toString making none or 100 literals in turn, 32 MiB, 64 MiB of nodes held", 32 << 20, mixed(100, "0, 100", false, 0), true, 64},
		{"toString making one more pushed array every 50 calls, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(200, "", true, 20), true, 64},
		// A big call every so many calls: once a collection ahead of one
		// was a guess not yet met, no further call was collected for, so
		// the cheap calls between filled the count to the ceiling and the
		// next big call landed on top: 40 literals every 50th call and two
		// otherwise reached 1.47 times a 16 MiB budget, four pushed arrays
		// every 20th call and one of 6,000 otherwise 1.55 times (#952
		// review r952y M1).
		{"toString making 40 literals every 50th call and two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, every(50, 40, 2), false, 0), true, 64},
		{"toString making four pushed arrays every 20th call and a smaller one otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, pushEvery(400), true, 64},
		// A collection ahead of a big call after the 16 reads that
		// withhold it forgot the estimate, so the next big call came
		// with none: 40 literals every 80th call and two otherwise
		// reached 1.51 times a 16 MiB budget, every 150th and one
		// otherwise 1.42 times, every 157th and one otherwise 1.49 times
		// (#952 review r952z M1).
		{"toString making 40 literals every 80th call and two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, every(80, 40, 2), false, 0), true, 64},
		{"toString making 40 literals every 150th call and one otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, every(150, 40, 1), false, 0), true, 64},
		{"toString making 40 literals every 157th call and one otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, every(157, 40, 1), false, 0), true, 64},
		// Medium calls after a big one: a guess not met was renewed by
		// each collection after its 16 reads, so next was withheld most
		// of the time, and a call of more than a 16th of the budget (but
		// under half the big one) came with no collection ahead. 40
		// literals every 80th call, then eight calls of 14 and two
		// otherwise, reached 1.22 times a 16 MiB budget; eight of 18,
		// 1.18 times; of 19, 1.24 times; 15 of ten, 1.26 times; 30 of 14,
		// 1.26 times; 80 then eight of 30 at 32 MiB, 1.15 times; ten
		// every other call, 1.43 times; 14 every other call, 1.20 times
		// (#952 review r952aa M1).
		{"toString making 40 literals every 80th call, then eight of 14, two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, after(80, 40, 8, 14, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, then eight of 18, two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, after(80, 40, 8, 18, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, then eight of 19, two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, after(80, 40, 8, 19, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, then 15 of ten, two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, after(80, 40, 15, 10, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, then 30 of 14, two otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, after(80, 40, 30, 14, 2), false, 0), true, 64},
		{"toString making 80 literals every 80th call, then eight of 30, two otherwise, 32 MiB, 64 MiB of nodes held", 32 << 20, mixed(400, after(80, 80, 8, 30, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, ten and two in turn otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, alt(80, 40, 10, 2), false, 0), true, 64},
		{"toString making 40 literals every 80th call, 14 and two in turn otherwise, 16 MiB, 64 MiB of nodes held", 16 << 20, mixed(400, alt(80, 40, 14, 2), false, 0), true, 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// No call Timeout: a row takes 8 to 20 s under load, and one
			// stopped by time is no test of the budget (#952 review r952q M1).
			var other any
			if tc.held > 0 {
				other = holdHeap("nodes", tc.held)
			}
			limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: tc.budget, Timeout: -1, ParseTimeout: 5 * time.Minute}}
			grew, kept, err := parseHeaps(t, jsMacro(tc.body), limit)
			runtime.KeepAlive(other)
			t.Logf("the heap grew by %d MiB, kept %d MiB (%v)", grew>>20, kept>>20, err)
			if !tc.fits && !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if tc.fits && err != nil {
				t.Fatal(err)
			}
			if max := tc.budget + tc.budget/8; grew > max {
				t.Errorf("the heap grew by %d MiB, past %d MiB", grew>>20, max>>20)
			}
		})
	}
}

// TestParseAllocJoinNoWorseThanACall: a toString making a hundred
// 10,000-element literals makes about 16 MB a call, so one call alone,
// beside 64 MiB other work holds (no collection of the runtime's own
// within it), takes the heap past a 16 MiB budget; no measure between
// calls can split one. A join of 200 such objects must peak no higher
// than one call does, plus a quarter of the budget (one call's own peak
// varies by 3 MiB run to run): collecting only once the count passed
// the ceiling, it reached 32 MiB against 22 to 25 for one call (#952
// review r952w M1: 2.05 times the budget); collecting ahead, 23 MiB.
func TestParseAllocJoinNoWorseThanACall(t *testing.T) {
	const budget = 16 << 20
	item := fmt.Sprintf("{toString: function () { var t; for (var k = 0; k < 100; k++) t = [%s0]; return ''; }}", strings.Repeat("0, ", 9999))
	limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget, Timeout: -1, ParseTimeout: 5 * time.Minute}}
	other := holdHeap("nodes", 64)
	var grew [2]int64
	for i, n := range []int{1, 200} {
		g, _, err := parseHeaps(t, jsMacro(fmt.Sprintf("var e = %s; var a = []; for (var i = 0; i < %d; i++) a.push(e); data.n = a.join('').length;", item, n)), limit)
		if err != nil {
			t.Fatal(err)
		}
		grew[i] = g
		t.Logf("%d objects: the heap grew by %d MiB", n, g>>20)
	}
	runtime.KeepAlive(other)
	if max := grew[0] + budget/4; grew[1] > max {
		t.Errorf("a join of 200 grew the heap by %d MiB, past one call's %d MiB and a quarter of the budget", grew[1]>>20, grew[0]>>20)
	}
}

// TestParseAllocJoinFirstBigCall: the next call's garbage is estimated
// from the calls measured recently, so a call much bigger than any of
// them isn't collected for: the cheap calls before it fill the count to
// the ceiling and it lands on top. That is a documented limit (#952
// review r952y S3, accepted for v0.5.6): 40 10,000-element literals
// every 300th call and one otherwise peaked 1.43 times a 16 MiB budget
// beside 64 MiB of nodes in 300 calls and 1.55 times in 1,200, 0.46 to
// 0.58 of the budget past what one such call makes alone. This pins
// that: the join may pass one big call alone (oneCall: 0.97 to 0.99
// times the budget measured in a test binary of its own) by 7/16 of
// the budget, no more: 1.44 times, against 1.34 to 1.37 measured, and
// under the 1.47 to 1.50 of a41968c7, which three quarters let pass
// (#952 review r952aa N2). The bound is fixed, not measured here,
// because a join of one measured after other tests grew 0.85 times
// (#952 review r952z). Uniform calls are
// TestParseAllocJoinNoWorseThanACall.
func TestParseAllocJoinFirstBigCall(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 16 << 20
	const oneCall = budget
	lit := "[" + strings.Repeat("0, ", 9999) + "0]"
	// Object i makes 40 literals when i % 300 is 299, else one.
	body := fmt.Sprintf("function mk(i) { return {toString: function () { var r = i %% 300 === 299 ? 40 : 1; for (var k = 0; k < r; k++) { var t = %s; } return ''; }}; } var a = []; for (var i = 0; i < 1200; i++) a.push(mk(i)); data.n = a.join('').length;", lit)
	limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget, Timeout: -1, ParseTimeout: 5 * time.Minute}}
	other := holdHeap("nodes", 64)
	grew, _, err := parseHeaps(t, jsMacro(body), limit)
	if err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(other)
	t.Logf("1,200 objects: the heap grew by %d MiB (%.2f times the budget)", grew>>20, float64(grew)/budget)
	if max := int64(oneCall + budget*7/16); grew > max {
		t.Errorf("a join of 1,200 grew the heap by %d MiB, past one big call's %d MiB and 7/16 of the budget", grew>>20, oneCall>>20)
	}
}

// heldNode is a pointer-dense value other work may hold: 32 bytes, as
// a parse's results are mostly small objects that point at others.
type heldNode struct {
	p, q *heldNode
	x    [2]int64
}

// holdHeap holds about mib MiB as one []byte (pointer-free: a
// collection doesn't scan it), as 32-byte linked nodes, or as small
// maps like a parse's results (pointer-dense: a collection takes
// 20-120 ms to mark them).
func holdHeap(kind string, mib int) any {
	switch kind {
	case "nodes":
		nodes := make([]*heldNode, 0, mib<<20/32)
		var last *heldNode
		for range cap(nodes) {
			last = &heldNode{p: last, q: last, x: [2]int64{int64(len(nodes))}}
			nodes = append(nodes, last)
		}
		return nodes
	case "maps":
		maps := make([]map[string]any, 0, mib<<20/400)
		for i := range cap(maps) {
			maps = append(maps, map[string]any{"interface": "Gi" + strconv.Itoa(i), "vlan": i, "desc": "x"})
		}
		return maps
	}
	kept := make([]byte, mib<<20)
	for i := 0; i < len(kept); i += 4096 {
		kept[i] = 1
	}
	return kept
}

// While other work holds the heap past the budget, a join's own
// garbage still stays within an eighth past it: the Meter collects no
// more than once a budget of it is measured, so it doesn't grow with
// what other work holds (#952 review r952t M-b: 1.88 and 4.41 times a
// 64 MiB budget beside 120 and 400 MiB held, when it waited for the
// runtime to collect on its own). That holds beside a pointer-dense
// heap too, whose collections take long enough that waiting four times
// as long between them let the join reach 1.5 to 7.1 times the budget
// (#952 review r952u M1), and beside one that holds just under the
// budget, which the runtime's own collection, marking what the join
// made meanwhile, can make look past it. The join fits and isn't
// failed.
func TestParseAllocJoinBesideHeldHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	item := "var e = {toString: function () { var t = [" + strings.Repeat("0, ", 999) + "0]; return ''; }}; "
	join := item + "var a = []; for (var i = 0; i < 32768; i++) a.push(e); data.n = a.join('').length;"
	for _, tc := range []struct {
		held int    // MiB other work holds
		kind string // as a []byte, nodes or maps; see holdHeap
		body string
	}{
		{128, "bytes", join},
		{400, "bytes", join},
		// The parse's own count near its budget leaves the least room.
		{128, "bytes", item + "var keep = 'x'.repeat(48 << 20), a = []; for (var i = 0; i < 16384; i++) a.push(e); data.n = a.join('').length + keep.length;"},
		{48, "nodes", join},
		{64, "nodes", join},
		{400, "nodes", join},
		{64, "maps", join},
		{400, "maps", join},
	} {
		held, body := tc.held, tc.body
		t.Run(fmt.Sprintf("%d MiB held as %s, %d bytes of script", held, tc.kind, len(body)), func(t *testing.T) {
			kept := holdHeap(tc.kind, held)
			limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget, Timeout: -1, ParseTimeout: 5 * time.Minute}}
			start, forced0 := time.Now(), forcedGCs()
			grew, _, err := parseHeaps(t, jsMacro(body), limit)
			t.Logf("the heap grew by %d MiB in %v, %d forced collections (%v)", grew>>20, time.Since(start), forcedGCs()-forced0, err)
			if err != nil {
				t.Fatal(err)
			}
			if max := int64(budget + budget/8); grew > max {
				t.Errorf("the heap grew by %d MiB beside %d MiB held, past %d MiB", grew>>20, held, max>>20)
			}
			runtime.KeepAlive(kept)
		})
	}
}

// Other work in the process doesn't fail a join of objects, or slow it
// much: what the heap allocated while the join converted its objects is
// measured, and some of it is other goroutines', which only makes the
// parse collect sooner (#952 review r952r M1: a join of 100,000 objects
// failed a 64 MiB budget while another goroutine held 60 MiB and made
// garbage, and took 1.5 to 2.9 s beside three making garbage).
func TestParseAllocJoinOtherWork(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	const budget = 64 << 20
	ct := compileT(t, jsMacro("var e = {toString: function () { return 'ab'; }}, a = []; for (var i = 0; i < 100000; i++) a.push(e); data.n = a.join('').length;")+
		"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", nil)
	limits := &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: budget, Timeout: -1, ParseTimeout: time.Minute}}
	var sink atomic.Pointer[[]byte]
	for _, tc := range []struct {
		name  string
		hold  int // MiB one goroutine keeps
		makes int // goroutines making garbage
	}{
		{"one keeps the budget and makes garbage", budget>>20 + budget>>21, 1},
		{"three make garbage", 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stop := make(chan struct{})
			var wg sync.WaitGroup
			kept := make([][]byte, tc.hold)
			for i := range kept {
				kept[i] = make([]byte, 1<<20)
				kept[i][0] = 1
			}
			for g := 0; g < tc.makes; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						select {
						case <-stop:
							return
						default:
						}
						b := make([]byte, 1<<20)
						b[0] = 1
						sink.Store(&b)
						time.Sleep(100 * time.Microsecond)
					}
				}()
			}
			defer func() { close(stop); wg.Wait() }()
			time.Sleep(100 * time.Millisecond)
			for r := 0; r < 3; r++ {
				start, forced0 := time.Now(), forcedGCs()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, limits)
				took, forced := time.Since(start), forcedGCs()-forced0
				t.Logf("join %d took %v, %d forced collections", r, took, forced)
				if err != nil {
					t.Fatalf("join %d: %v", r, err)
				}
				if !strings.Contains(fmt.Sprint(res), "200000") {
					t.Fatalf("join %d: result %v, want n 200000", r, res)
				}
				if took > 20*time.Second {
					t.Errorf("join %d took %v", r, took)
				}
				// After each collection Junk takes the live heap past the
				// count as what is measured so far, and when that is more
				// than an eighth of the budget and leaves no room under the
				// ceiling, the heap is other work's: Junk measures from 0
				// again and collects at most a fifth of the time, and past
				// the ceiling 5 ms after its last collection at most. It
				// forced 26 to 29 with one keeping (211 to 243 ms a join;
				// 26 to 37 and 223 to 522 ms when a big next call's estimate
				// wasn't forgotten on another collection, 35 to 54 when the
				// join read the heap after every object, about 1,000 when
				// that estimate was the join's largest, #952 round 26; 16 to 18,
				// at 179 to 190 ms, when it waited as long past the ceiling,
				// which let a join beside 400 MiB of small linked objects
				// reach 7 times its budget; none, at 161 to 165 ms, when it
				// waited for the runtime) and none with three making
				// garbage; it forced 1,100 with one keeping, at 10 times the
				// time, with no wait, 750 at 1.4 s when it collected at once
				// past the ceiling, and 65 to 77 with three when all was
				// counted.
				//
				// The cap is 100, not the 26 to 38 an idle machine sees: the
				// held wait is timed, so on a loaded machine (another job's
				// load average of 20 or more) a slower join passes more of
				// those waits, and one keep-case run forced 61, 72 and 41
				// (#952 round 28). What the cap guards is a feedback loop,
				// where each collection makes the next one sooner: those
				// forced 750 to 10,637 (round 25), far past 100; past 300 the
				// failure names it a runaway. Each join is held to these
				// fixed levels, not to join 0's count: join 0 may run idle
				// and a later one under load (#952 review r952aa N3).
				switch {
				case forced > 300:
					t.Errorf("join %d forced %d collections, past 300: a runaway", r, forced)
				case forced > 100:
					t.Errorf("join %d forced %d collections, want at most 100", r, forced)
				}
			}
			runtime.KeepAlive(kept)
		})
	}
}

// A macro call that ends lets go of all it made: a time limit's timer,
// stopped, stays in the runtime's timer heap until that is next tidied,
// and its function held the call's VM, so up to 61 MiB of a failed
// parse's values were still live after the next collection, where a
// later parse's ParseAlloc check counted them as its own and failed a
// valid row (#952 round 17).
func TestParseAllocCallLetsGo(t *testing.T) {
	if raceEnabled {
		t.Skip("large values; runs without -race")
	}
	limit := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: 64 << 20, Timeout: 30 * time.Second, ParseTimeout: time.Minute}}
	tmpl := jsMacro("var s = 'x'.repeat(100), b = new Array(65536).fill(s), cur = 'end'; for (var k = 0; k < 40; k++) { var n = b.slice(); n.push(cur); cur = n; } data.n = cur.join().length;")
	runtime.GC()
	base := heapLive()
	for i := 0; i < 6; i++ {
		if _, err := parsePeak(t, tmpl, limit); !errors.Is(err, gottp.ErrMemoryLimit) {
			t.Fatalf("error %v, want ErrMemoryLimit", err)
		}
		runtime.GC()
		if live := int64(heapLive()) - int64(base); live > 8<<20 {
			t.Fatalf("parse %d: %d MiB still live after a collection", i, live>>20)
		}
	}
}

// A value made and dropped between two of the ParseMemory watcher's
// ticks is checked by its built-in all the same (#952 review M4).
func TestParseAllocOneOff(t *testing.T) {
	opts := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: 64 << 20}}
	for name, tmpl := range map[string]string{
		"ArrayBuffer": jsMacro("new ArrayBuffer(800000000); data.n = 1;"),
		"replaceAll":  jsMacro("var s = 'a'.repeat(60000); s.replaceAll('a', 'b'.repeat(10000)); data.n = 1;"),
		"py repeat":   pyMacro("    s = 'a' * 800000000\n    s = ''\n    data['n'] = 1"),
	} {
		t.Run(name, func(t *testing.T) {
			grew, err := parsePeak(t, tmpl, opts)
			if !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if grew > 200<<20 {
				t.Errorf("the heap grew by %d MiB before the error", grew>>20)
			}
		})
	}
}

// The same built-ins making ordinary values give the same results with
// and without Sandbox.
func TestParseAllocKeepsValues(t *testing.T) {
	py := pyMacro(`    l = sorted([3, 1, 2]) + list(reversed([1, 2])) + [i for i, _ in enumerate("ab")]
    z = [a + b for a, b in zip("ab", "cd")]
    j = "-".join
    s = getattr(",", "join")(["x", "y"]) + j(["p", "q"])
    f = "{:>5}|{:.2f}|%4d" % (7,) if False else "{:>5}|{:.2f}".format("a", 1.5) + ("%4d" % 7)
    d = {"k": 1}
    data["py"] = [l, z, s, f, "a b c".split(" "), "a\nb".splitlines(), list(d.items()), list(d.keys()), list(d.values())]`)
	js := jsMacro(`var a = [1, 2, 3];
data.js = [a.join("-"), "ab".concat("cd", 1), "aXbX".replaceAll("X", "$&$&"), "aXbX".replace(/X/g, function (m) { return m + "!"; }),
  [...a.keys()], [].concat.apply([], [[1], [2, 3]]), JSON.stringify({x: [1, "y"]}, null, 1), "5".padStart(3, "0"), "ab".repeat(2),
  Array(3).fill(0), [[1], [2, [3]]].flat(), Array.from("ab"), new Uint8Array(4).length, new ArrayBuffer(8).byteLength, "a,b".split(","),
  [3, 1].map(function (x) { return x * 2; }), [1, 2, 3].slice(1), Math.max.apply(null, a), [...("hé")], Array.from(a.entries())];`)
	var want string
	for _, tmpl := range []string{py, js} {
		tmpl += "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
		var first string
		for _, sandbox := range []bool{false, true} {
			ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatalf("sandbox %v: %v", sandbox, err)
			}
			got := toJSONString(t, res)
			if !sandbox {
				first = got
			} else if got != first {
				t.Errorf("Sandbox changed the results:\n%s\nwant\n%s", got, first)
			}
		}
		want += first
	}
	for _, part := range []string{`"1-2-3"`, `"abcd1"`, `"aXXbXX"`, `"aX!bX!"`, `"x,yp-q"`, `"    a|1.50   7"`, `[[0,1],[1,2],[2,3]]`} {
		if !strings.Contains(want, part) {
			t.Errorf("results %s don't hold %s", want, part)
		}
	}
}

// A replace gives the same result with and without Sandbox whatever
// makes its matches: a string, a regexp goja matches itself, or one it
// matches through the regexp's own exec, flags or properties, which the
// Sandbox replaces by a function of its own (#952 review r952c M4, M5),
// and an empty pattern, which matches at each place (#952 review r952d M1).
func TestParseAllocReplaceKeepsValues(t *testing.T) {
	exprs := []string{
		`s.replace('b', '[$1|$<|$0|$&|$$|$]')`, `s.replaceAll('b', "$\x60|$'|$2")`, `s.replaceAll('', '.')`,
		`s.replace(/a(b)/g, '[$1|$&|$2|$10|$01|$<n>|$0|$$|$]')`, `s.replace(/a(?<n>b)/g, '[$<n>|$1]')`,
		`s.replace(/(?=(b+))/g, '[$1]')`, `s.replace(/(?:)/gu, '|')`, `s.replace(/b/g, "$\x60$'")`,
		`(function () { var r = /ab/y; r.lastIndex = 3; return s.replace(r, 'Z') + r.lastIndex; })()`,
		`(function () { var r = /ab/gy; r.lastIndex = 3; return s.replace(r, 'Z') + r.lastIndex; })()`,
		`(function () { var r = /a(b)/g; r.foo = 1; return s.replace(r, '[$1|$&|$2|$10|$0|$$|$]'); })()`,
		`(function () { var r = /a(b)/g; r.exec = function (t) { return RegExp.prototype.exec.call(this, t); }; return s.replace(r, '<$1$&>'); })()`,
		`(function () { var r = /a/g, k = 0; r.exec = function (t) { if (k++ < 2) { var m = ['ab', 'b']; m.index = 0; m.input = t; return m; } return null; }; return s.replace(r, '$1$&'); })()`,
		`(function () { var r = /b/g; Object.defineProperty(r, 'flags', {value: ''}); return s.replace(r, '$&$&'); })()`,
		`(function () { var r = /b/g; Object.defineProperty(r, 'global', {value: false}); return s.replace(r, "$\x60"); })()`,
		`(function () { var r = /(b)/g; r.foo = 1; return s.replace(r, function (m, g, i) { return g + i; }); })()`,
		`/b/g[Symbol.replace](s, '$&$&')`,
		`(function () { var o = {}; o[Symbol.replace] = function (t, r) { return typeof r + String(r); }; return s.replace(o, '$&'); })()`,
		// An empty pattern matches at the end too, and no further
		// (#952 review r952d M1: the walk stayed at the end).
		"'aXbXc'.repeat(60).replaceAll('', '$\x60')", `'x'.repeat(256).replaceAll('', "$'")`,
		"'x'.repeat(300).replace(/(?:)/g, '$\x60')",
	}
	var b strings.Builder
	b.WriteString("var s = 'ab\\ncab\\uD83D\\uDE00cbb'.repeat(4); data.out = [];\n")
	for _, e := range exprs {
		fmt.Fprintf(&b, "try { data.out.push(String(%s)); } catch (e) { data.out.push('ERR ' + e); }\n", e)
	}
	tmpl := jsMacro(b.String()) + "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	var first []any
	for _, sandbox := range []bool{false, true} {
		ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("sandbox %v: %v", sandbox, err)
		}
		got := res.([]any)[0].(map[string]any)["i"].(map[string]any)["out"].([]any)
		if !sandbox {
			first = got
			continue
		}
		for i := range got {
			if fmt.Sprint(got[i]) != fmt.Sprint(first[i]) {
				t.Errorf("%s: Sandbox gives\n%v\nwant\n%v", exprs[i], got[i], first[i])
			}
		}
	}
	for i, v := range first {
		if strings.HasPrefix(fmt.Sprint(v), "ERR") {
			t.Errorf("%s: %v", exprs[i], v)
		}
	}
}

// Parses running side by side under the default Sandbox don't fail each
// other: each parse has its own budget (#952 review M2).
func TestParseAllocParallel(t *testing.T) {
	tmpl := pyMacro("    l = []\n    for i in range(30):\n        l.append('x' * 5000000)\n    data['n'] = len(l)") +
		"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: true})
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("parse failed: %v", err)
		}
	}
}

// The Python-style API's Sandbox bounds a <vars> or <lookup> body, and an
// AddLookup table, as CompileTemplateWithOptions' Sandbox does (#952
// review).
func TestParseAllocPythonAPIBodies(t *testing.T) {
	doubling := "a = \"x\"\n" + strings.Repeat("a = a + a\n", 60)
	for name, tmpl := range map[string]string{
		"vars":   "<vars>\n" + doubling + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>",
		"lookup": "<lookup name=\"l\" load=\"python\">\n" + doubling + "</lookup>\n<group name=\"i\">\ninterface {{ intf }}\n</group>",
	} {
		p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
		err := p.AddTemplate(tmpl)
		if !errors.Is(err, gottp.ErrMemoryLimit) || !strings.Contains(err.Error(), "MacroLimits.ParseAlloc") {
			t.Errorf("%s: AddTemplate = %v, want ErrMemoryLimit naming MacroLimits.ParseAlloc", name, err)
		}
	}
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	if err := p.AddTemplate("<group name=\"i\">\ninterface {{ intf }}\n</group>"); err != nil {
		t.Fatal(err)
	}
	err := p.AddLookup("l", &gottp.LookupOptions{TextData: doubling})
	if !errors.Is(err, gottp.ErrMemoryLimit) {
		t.Errorf("AddLookup = %v, want ErrMemoryLimit", err)
	}
	// Without Sandbox nothing is bounded, as in Python TTP; an ordinary
	// body loads either way.
	for _, sandbox := range []bool{false, true} {
		p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: sandbox})
		if err := p.AddTemplate("<vars>\na = 'x' * 3\n</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>"); err != nil {
			t.Errorf("sandbox %v: %v", sandbox, err)
		}
	}
}

// A value grown a little at a time doesn't run out of the budget: these
// valid parses pass under the Sandbox, with the results they have
// without it, while a value that doubles still fails (#952 reviews
// r952b M2, r952c M1). An in-place list += or extend costs its growth;
// a str + costs its whole size, and the budget, once spent, is re-based
// on the live heap. The Sandbox runs with a 16 MiB budget, which the
// str rows' + spend five times over (out grows past 64 KiB to 100 KiB,
// by 33 bytes a step); 3000 lines keep their copying (some 150 MB,
// quadratic in the lines) quick under -race.
func TestParseAllocGrowsInSteps(t *testing.T) {
	section := func(lines int) string {
		var b strings.Builder
		b.WriteString("section A\n")
		for i := 0; i < lines; i++ {
			fmt.Fprintf(&b, " set item-%06d value 192.0.2.%d\n", i, i%250)
		}
		return b.String()
	}
	grp := "\n<group name=\"sec\" macro=\"m\">\nsection {{ name }}\n {{ cfg | _line_ | joinmatches }}\n</group>"
	loop := func(init, step string) string {
		return pyMacro("    out = "+init+"\n    for l in data.pop('cfg').splitlines():\n        "+step+"\n    data['n'] = len(out)") + grp
	}
	for _, tc := range []struct {
		name, tmpl string
		lines      int
		want       int
	}{
		{"list += [l.strip()]", loop("[]", "out += [l.strip()]"), 10000, 10000},
		{"list += [x]", loop("[]", "out += [l]"), 50000, 50000},
		{"str += line", loop("''", "out += l.strip() + '\\n'"), 3000, 100680},
		{"list.extend", loop("[]", "out.extend([l, l])"), 50000, 100000},
		{"str = str + line", loop("''", "out = out + l + '\\n'"), 3000, 100680},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := gottp.Inputs{"Default_Input": section(tc.lines)}
			var first string
			for _, sandbox := range []bool{false, true} {
				opts := &gottp.CompileOptions{Sandbox: sandbox}
				if sandbox {
					opts.MacroLimits = &gottp.MacroLimits{ParseAlloc: 16 << 20}
				}
				ct := compileT(t, tc.tmpl, opts)
				res, err := ct.Parse(in, nil, nil)
				if err != nil {
					t.Fatalf("sandbox %v: %v", sandbox, err)
				}
				got := toJSONString(t, res)
				if !sandbox {
					first = got
				} else if got != first {
					t.Errorf("Sandbox changed the results:\n%s\nwant\n%s", got, first)
				}
			}
			if !strings.Contains(first, fmt.Sprintf(`"n":%d`, tc.want)) {
				t.Errorf("results %s, want n %d", first, tc.want)
			}
		})
	}
	for name, body := range map[string]string{
		"s += s":      "    s = 'x'\n    for i in range(40):\n        s += s\n    data['n'] = len(s)",
		"s = s + s":   "    s = 'x'\n    for i in range(40):\n        s = s + s\n    data['n'] = len(s)",
		"l += l":      "    l = [1]\n    for i in range(40):\n        l += l\n    data['n'] = len(l)",
		"l.extend(l)": "    l = [1]\n    for i in range(40):\n        l.extend(l)\n    data['n'] = len(l)",
	} {
		t.Run("doubling "+name, func(t *testing.T) {
			grew, err := parsePeak(t, pyMacro(body), &gottp.CompileOptions{Sandbox: true})
			if !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Fatalf("error %v, want ErrMemoryLimit", err)
			}
			if grew > 1536<<20 {
				t.Errorf("the heap grew by %d MiB before the error", grew>>20)
			}
		})
	}
}

// The same in a <vars> body under the Python-style API's Sandbox.
func TestParseAllocVarsGrowInSteps(t *testing.T) {
	var body strings.Builder
	body.WriteString("a = ''\n")
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&body, "a += 'set item-%06d value 192.0.2.%d and some more text here\\n'\n", i, i%250)
	}
	grp := "\n<group name=\"i\">\ninterface {{ intf }}\n</group>"
	p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	if err := p.AddTemplate("<vars>\n" + body.String() + "</vars>" + grp); err != nil {
		t.Errorf("a <vars> body grown a line at a time: %v", err)
	}
	p = gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
	err := p.AddTemplate("<vars>\na = 'x'\n" + strings.Repeat("a += a\n", 60) + "</vars>" + grp)
	if !errors.Is(err, gottp.ErrMemoryLimit) {
		t.Errorf("a <vars> body doubling a += a: %v, want ErrMemoryLimit", err)
	}
}

// keptCopies are built-ins that copy a value sized by their input (#952
// review r952d M2): each copy is about 1 MB (one whose built-in checks
// an iterator's spread fits, or that calls back per item, 512 KiB or
// less), and setup makes the input. 100 copies of 1 MB are still about
// three times the 32 MiB ParseAlloc, so a copy
// left uncharged lets the kept run pass, and the dropped runs still need
// the meter to collect; at 4 MB the test took ten minutes on CI.
var keptCopies = []struct{ name, js, setup, expr string }{
	{"py upper", "", "a = 'x' * 1000000", "a.upper()"},
	{"py lower", "", "a = 'X' * 1000000", "a.lower()"},
	{"py title", "", "a = 'x' * 1000000", "a.title()"},
	{"py capitalize", "", "a = 'x' * 1000000", "a.capitalize()"},
	{"py replace same size", "", "a = 'x' * 1000000", "a.replace('x', 'y')"},
	{"py replace shorter", "", "a = 'x' * 2000000", "a.replace('xx', 'y')"},
	{"py str[::-1]", "", "a = 'x' * 1000000", "a[::-1]"},
	{"py str[::2]", "", "a = 'x' * 2000000", "a[::2]"},
	{"py non-ASCII str[1:]", "", "a = 'é' * 500000", "a[1:]"},
	{"py bytes[::-1]", "", "a = bytes('x' * 1000000)", "a[::-1]"},
	{"py list(elems)", "", "a = 'x' * 62500", "list(a.elems())"},
	{"py list(codepoint_ords)", "", "a = 'x' * 62500", "list(a.codepoint_ords())"},
	{"py tuple(codepoints)", "", "a = 'x' * 62500", "tuple(a.codepoints())"},
	{"py list(elem_ords)", "", "a = 'x' * 62500", "list(a.elem_ords())"},
	{"py join(elems)", "", "a = 'é' * 500000", "''.join(a.elems())"},
	{"py dict(d)", "", "d = {i: i for i in range(15000)}", "dict(d)"},
	{"py dict(**d)", "", "d = {'k%d' % i: i for i in range(15000)}", "dict(**d)"},
	{"py {} | dict", "", "d = {i: i for i in range(15000)}", "{} | d"},
	{"py dict | dict", "", "d = {i: i for i in range(15000)}", "d | {}"},
	{"py list(l)", "", "l = [0] * 62500", "list(l)"},
	{"py l[:]", "", "l = [0] * 62500", "l[:]"},
	{"py l[::-1]", "", "l = [0] * 62500", "l[::-1]"},
	{"py l[::2]", "", "l = [0] * 500000", "l[::2]"},
	{"py tuple[::-1]", "", "t = tuple([0] * 62500)", "t[::-1]"},
	{"py set union", "", "s = set(range(15000))", "s.union([])"},
	{"py set |", "", "s = set(range(15000))", "s | set()"},
	{"py set difference", "", "s = set(range(15000))", "s.difference([])"},
	{"py set symmetric_difference", "", "s = set(range(15000))", "s.symmetric_difference([])"},
	{"py set intersection", "", "s = set(range(15000))", "s.intersection(s)"},
	{"py set(l)", "", "l = list(range(15000))", "set(l)"},
	{"js toUpperCase", "js", "var a = 'x'.repeat(1000000);", "a.toUpperCase()"},
	{"js toLowerCase", "js", "var a = 'X'.repeat(1000000);", "a.toLowerCase()"},
	{"js toLocaleUpperCase", "js", "var a = 'x'.repeat(1000000);", "a.toLocaleUpperCase()"},
	{"js toLocaleLowerCase", "js", "var a = 'X'.repeat(1000000);", "a.toLocaleLowerCase()"},
	{"js normalize", "js", "var a = '\\u00e9'.repeat(131072);", "a.normalize('NFD')"},
	{"js encodeURIComponent", "js", "var a = '\\u00e9'.repeat(400000);", "encodeURIComponent(a)"},
	{"js encodeURI", "js", "var a = '\\u00e9'.repeat(400000);", "encodeURI(a)"},
	{"js escape", "js", "var a = '\\u0100'.repeat(400000);", "escape(a)"},
	{"js decodeURIComponent", "js", "var a = '%41'.repeat(1000000);", "decodeURIComponent(a)"},
	{"js unescape", "js", "var a = '%41'.repeat(1000000);", "unescape(a)"},
	{"js Object.keys", "js", "var a = new Array(100000).fill(0);", "Object.keys(a)"},
	{"js Object.values", "js", "var a = new Array(62500).fill(0);", "Object.values(a)"},
	{"js Object.entries", "js", "var a = new Array(12000).fill(0);", "Object.entries(a)"},
	{"js Object.getOwnPropertyNames", "js", "var a = new Array(100000).fill(0);", "Object.getOwnPropertyNames(a)"},
	{"js Object.assign", "js", "var o = {}; for (var i = 0; i < 30000; i++) o['k' + i] = i;", "Object.assign({}, o)"},
	{"js Object.fromEntries", "js", "var e = []; for (var i = 0; i < 10000; i++) e.push(['k' + i, i]);", "Object.fromEntries(e)"},
	{"js filter", "js", "var a = new Array(62500).fill(0);", "a.filter(function () { return true; })"},
	{"js toReversed", "js", "var a = new Array(62500).fill(0);", "a.toReversed()"},
	{"js toSorted", "js", "var a = new Array(62500).fill(0);", "a.toSorted()"},
	{"js toSpliced", "js", "var a = new Array(62500).fill(0);", "a.toSpliced(0, 0)"},
	{"js with", "js", "var a = new Array(62500).fill(0);", "a.with(0, 1)"},
	{"js spread array", "js", "var a = new Array(30000).fill(0);", "[...a]"},
	{"js spread string", "js", "var a = 'x'.repeat(30000);", "[...a]"},
	{"js spread Map", "js", "var m = new Map(); for (var i = 0; i < 30000; i++) m.set(i, i);", "[...m.keys()]"},
	{"js Array.from", "js", "var a = new Array(30000).fill(0);", "Array.from(a)"},
	{"js Array.from string", "js", "var a = 'x'.repeat(30000);", "Array.from(a)"},
	{"js apply", "js", "var a = new Array(60000).fill(65);", "Array.of.apply(null, a)"},
	{"js match", "js", "var a = 'x'.repeat(62500);", "a.match(/x/g)"},
	{"js JSON.parse string", "js", "var a = '\"' + 'x'.repeat(1000000) + '\"';", "JSON.parse(a)"},
	{"js JSON.parse array", "js", "var a = '[' + '0,'.repeat(62500) + '0]';", "JSON.parse(a)"},
	{"js new Map", "js", "var e = []; for (var i = 0; i < 10000; i++) e.push([i, i]);", "new Map(e)"},
	{"js new Set", "js", "var a = []; for (var i = 0; i < 10000; i++) a.push(i);", "new Set(a)"},
	{"js non-ASCII slice", "js", "var a = '\u00e9'.repeat(500000);", "a.slice(1)"},
	{"js non-ASCII substring", "js", "var a = '\u00e9'.repeat(500000);", "a.substring(1)"},
	{"js ASCII part of non-ASCII", "js", "var a = '\u00e9' + 'x'.repeat(1000000);", "a.slice(1)"},
	{"js non-ASCII split", "js", "var a = '\u00e9'.repeat(500000) + ',';", "a.split(',')"},
	{"js typed slice", "js", "var a = new Uint8Array(1000000);", "a.slice()"},
	{"js typed map", "js", "var a = new Float64Array(65536);", "a.map(function (x) { return x; })"},
	{"js typed filter", "js", "var a = new Float64Array(65536);", "a.filter(function () { return true; })"},
	{"js typed from", "js", "var a = new Float64Array(65536);", "Float64Array.from(a)"},
	{"js typed toReversed", "js", "var a = new Uint8Array(1000000);", "a.toReversed()"},
	{"js new typed of typed", "js", "var a = new Uint8Array(1000000);", "new Uint8Array(a)"},
	{"js ArrayBuffer slice", "js", "var a = new ArrayBuffer(1000000);", "a.slice(0)"},
}

// A copy that a built-in makes counts in full, as x + y does (#952 review
// r952d M2): 100 kept copies fail the parse under a small ParseAlloc, and
// 100 that aren't kept give the results they give without Sandbox.
func TestParseAllocKeptCopies(t *testing.T) {
	if raceEnabled {
		// 100 copies of each row's value, under the race detector, pass
		// the 30 s macro Timeout; the charges run on one goroutine, and
		// the test runs without -race.
		t.Skip("too slow under -race")
	}
	limits := &gottp.MacroLimits{ParseAlloc: 32 << 20, Timeout: 30 * time.Second, ParseTimeout: time.Minute}
	for _, tc := range keptCopies {
		t.Run(tc.name, func(t *testing.T) {
			var kept, dropped string
			if tc.js == "" {
				kept = pyMacro("    " + strings.ReplaceAll(tc.setup, "\n", "\n    ") + "\n    keep_ = []\n    for i in range(100):\n        keep_.append(" + tc.expr + ")\n    data['n'] = len(keep_)")
				dropped = pyMacro("    " + strings.ReplaceAll(tc.setup, "\n", "\n    ") + "\n    lens_ = []\n    for i in range(100):\n        x_ = " + tc.expr + "\n        lens_.append(len(x_))\n    data['n'] = lens_")
			} else {
				kept = jsMacro(tc.setup + " var keep_ = []; for (var i_ = 0; i_ < 100; i_++) keep_.push(" + tc.expr + "); data.n = keep_.length;")
				dropped = jsMacro(tc.setup + " var lens_ = []; for (var i_ = 0; i_ < 100; i_++) { var x_ = " + tc.expr + "; lens_.push(x_.length === undefined ? (x_.size === undefined ? Object.keys(x_).length : x_.size) : x_.length); } data.n = lens_;")
			}
			grp := "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
			in := gottp.Inputs{"Default_Input": "interface Gi1\n"}
			_, err := compileT(t, kept+grp, &gottp.CompileOptions{Sandbox: true, MacroLimits: limits}).Parse(in, nil, nil)
			if !errors.Is(err, gottp.ErrMemoryLimit) {
				t.Errorf("100 kept copies: error %v, want ErrMemoryLimit", err)
			}
			var first string
			for _, sandbox := range []bool{false, true} {
				opts := &gottp.CompileOptions{Sandbox: sandbox}
				if sandbox {
					opts.MacroLimits = limits
				}
				res, err := compileT(t, dropped+grp, opts).Parse(in, nil, nil)
				if err != nil {
					t.Fatalf("100 copies not kept, sandbox %v: %v", sandbox, err)
				}
				if got := toJSONString(t, res); !sandbox {
					first = got
				} else if got != first {
					t.Errorf("Sandbox changed the results:\n%s\nwant\n%s", got, first)
				}
			}
		})
	}
}

// A ParseAlloc budget under 16 MiB is a configuration error, which the
// compile, the load and the parse given it return before any macro runs
// (#952 round 24, the owner's decision of 2026-12-18): the Meter's
// bound of the budget plus an eighth leaves too little room below it for
// what a join makes between two of its measures. 16 MiB works, and an
// unset (zero) or negative one keeps its meaning: the default (1 GiB
// with the Sandbox, none without), or none.
func TestParseAllocMinimum(t *testing.T) {
	tmpl := jsMacro("data.n = ['a', 'b'].join('-').length;") + "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
	small := func(err error) bool {
		return errors.Is(err, gottp.ErrInvalidMacroLimits) && strings.Contains(err.Error(), "MacroLimits.ParseAlloc") && strings.Contains(err.Error(), "16 MiB")
	}
	for _, sandbox := range []bool{true, false} {
		for _, budget := range []int64{1, 1 << 20, 15 << 20, gottp.MinParseAlloc - 1} {
			name := fmt.Sprintf("sandbox %v, %d bytes", sandbox, budget)
			opts := &gottp.CompileOptions{Sandbox: sandbox, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget}}
			if _, err := gottp.CompileTemplateWithOptions(tmpl, opts); !small(err) {
				t.Errorf("%s: compile error %v, want ErrInvalidMacroLimits naming MacroLimits.ParseAlloc and 16 MiB", name, err)
			}
			if _, err := gottp.ValidateTemplateWithOptions(tmpl, opts); !small(err) {
				t.Errorf("%s: validate error %v, want ErrInvalidMacroLimits", name, err)
			}
			ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
			data, err := gottp.SaveCompiledTemplateToBytes(ct, gottp.FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gottp.LoadCompiledTemplateWithOptions(data, gottp.FormatJSON, opts); !small(err) {
				t.Errorf("%s: load error %v, want ErrInvalidMacroLimits", name, err)
			}
			popts := &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: budget}}
			if _, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, popts); !small(err) {
				t.Errorf("%s: parse error %v, want ErrInvalidMacroLimits", name, err)
			}
		}
		for _, budget := range []int64{0, -1, gottp.MinParseAlloc, 64 << 20} {
			name := fmt.Sprintf("sandbox %v, %d bytes", sandbox, budget)
			opts := &gottp.CompileOptions{Sandbox: sandbox, MacroLimits: &gottp.MacroLimits{ParseAlloc: budget}}
			ct, err := gottp.CompileTemplateWithOptions(tmpl, opts)
			if err != nil {
				t.Fatalf("%s: compile: %v", name, err)
			}
			popts := &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: budget}}
			if res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, popts); err != nil || !strings.Contains(fmt.Sprint(res), "n:3") {
				t.Errorf("%s: parse = %v, %v, want n 3", name, res, err)
			}
		}
	}
	if gottp.MinParseAlloc != 16<<20 {
		t.Errorf("MinParseAlloc = %d, want 16 MiB", gottp.MinParseAlloc)
	}
}
