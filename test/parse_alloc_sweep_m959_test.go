//go:build m959

package test

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp"
)

// finalKept: what body keeps once it has run (Sandbox off, plain goja).
func finalKept(t *testing.T, body string) int64 {
	gcLive := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	vm := goja.New()
	before := gcLive()
	if _, err := vm.RunString("var data = {}; " + body); err != nil {
		t.Fatal(err)
	}
	k := gcLive() - before
	runtime.KeepAlive(vm)
	return k
}

// TestParseAllocSweep959 is #959's sweep, for reviewers to rerun (build
// tag m959; go test -tags m959 -run TestParseAllocSweep959 ./test, about
// an hour; ROWS picks a family, REPS repeats). Each family is sized so
// that what it keeps (Sandbox off, measured) is 0.6, 0.85 or 1.4 times
// the budget; the heap's peak over the budget is reported, and a run
// counts as valid at a need of 0.9 or less (it must pass) and over the
// budget at 1.25 or more (it should fail).
func TestParseAllocSweep959(t *testing.T) {
	fams := []struct {
		name        string
		setup, step func(n int) string
	}{
		{"spread", func(n int) string { return fmt.Sprintf("var a = [...Array(%d)].fill(1);", n) }, func(int) string { return "var k = [...a]; data.n = k.length;" }},
		{"spread floats", func(n int) string {
			return fmt.Sprintf("var a = [...Array(%d)].map(function (_, i) { return i / 7; });", n)
		}, func(int) string { return "var k = [...a]; data.n = k.length;" }},
		{"spread keys", func(n int) string { return fmt.Sprintf("var a = [...Array(%d)].fill(1);", n) }, func(int) string { return "var k = [...a.keys()]; data.n = k.length;" }},
		{"for-of", func(n int) string { return fmt.Sprintf("var a = [...Array(%d)].fill(1.5);", n) }, func(int) string { return "var s = 0; for (var x of a) s += x; data.n = s;" }},
		{"new Set", func(n int) string {
			return fmt.Sprintf("var a = [...Array(%d)].map(function (_, i) { return i; });", n)
		}, func(int) string { return "var s = new Set(a); data.n = s.size;" }},
		{"new Map pairs", func(n int) string {
			return fmt.Sprintf("var a = [...Array(%d)].map(function (_, i) { return [i, i]; });", n)
		}, func(int) string { return "var m = new Map(a); data.n = m.size;" }},
		{"new Map entries", func(n int) string {
			return fmt.Sprintf("var a = [...Array(%d)].map(function (_, i) { return i; });", n)
		}, func(int) string { return "var m = new Map(a.entries()); data.n = m.size;" }},
		{"fromEntries", func(n int) string {
			return fmt.Sprintf("var a = [...Array(%d)].map(function (_, i) { return ['k' + i, i]; });", n)
		}, func(int) string { return "var o = Object.fromEntries(a); data.n = a.length;" }},
		{"push join", func(n int) string { return fmt.Sprintf("var a = []; for (var i = 0; i < %d; i++) a.push('ab');", n) }, func(int) string { return "data.n = a.join('').length;" }},
		{"slices", func(n int) string { return "var b = [...Array(65536)].fill('x'.repeat(100)), all = [];" }, func(n int) string {
			return fmt.Sprintf("for (var k = 0; k < %d; k++) all.push(b.slice()); data.n = all.length;", max(n/65536, 1))
		}},
	}
	budgets := []int64{16 << 20, 32 << 20, 64 << 20, 128 << 20, 256 << 20}
	fracs := []float64{0.6, 0.85, 1.4}
	reps := 1
	if os.Getenv("REPS") != "" {
		fmt.Sscan(os.Getenv("REPS"), &reps)
	}
	off := &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{ParseAlloc: -1, Timeout: -1, ParseTimeout: 10 * time.Minute}}
	type stat struct {
		runs, valid, falseFail, invalid, passedOver, gray int
		maxGrew, maxOwn                                   float64
		maxAt, ownAt                                      string
	}
	all := map[string]*stat{}
	for _, f := range fams {
		if s := os.Getenv("ROWS"); s != "" && !strings.Contains(f.name, s) {
			continue
		}
		const n0 = 262144
		_, k0, err := parseHeaps(t, jsMacro(f.setup(n0)+" "+f.step(n0)), off)
		if err != nil {
			t.Fatalf("%s calibrate: %v", f.name, err)
		}
		per := float64(k0) / n0
		st := &stat{}
		all[f.name] = st
		for _, b := range budgets {
			for _, fr := range fracs {
				n := int(fr * float64(b) / per)
				body := f.setup(n) + " " + f.step(n)
				_, need, _ := parseHeaps(t, jsMacro(body), off)
				need = max(need, finalKept(t, body))
				nf := float64(need) / float64(b)
				for i := 0; i < reps; i++ {
					on := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseAlloc: b, Timeout: -1, ParseTimeout: 10 * time.Minute}}
					sg, _, serr := parseHeaps(t, jsMacro(f.setup(n)+" data.n = 1;"), on)
					grew, kept, err := parseHeaps(t, jsMacro(body), on)
					g, sgf := float64(grew)/float64(b), float64(sg)/float64(b)
					st.runs++
					if g > st.maxGrew {
						st.maxGrew, st.maxAt = g, fmt.Sprintf("%d MiB need %.2f", b>>20, nf)
					}
					// The step's own: past the eighth and past what its setup alone reached.
					if serr == nil {
						if own := g - max(sgf, 1.125); own > st.maxOwn {
							st.maxOwn, st.ownAt = own, fmt.Sprintf("%d MiB need %.2f", b>>20, nf)
						}
					}
					switch {
					case nf <= 0.9:
						st.valid++
						if err != nil {
							st.falseFail++
						}
					case nf >= 1.25:
						st.invalid++
						if err == nil {
							st.passedOver++
						}
					default:
						st.gray++
					}
					e := "ok"
					if err != nil {
						e = err.Error()
						if i := strings.Index(e, "macro m's "); i >= 0 {
							e = e[i+10:]
						}
						if len(e) > 90 {
							e = e[:90]
						}
					}
					t.Logf("%-16s %3d MiB n=%d need %.3fx setup grew %.3fx (err %v) grew %.3fx kept %.3fx: %s", f.name, b>>20, n, nf, sgf, serr != nil, g, float64(kept)/float64(b), e)
				}
			}
		}
	}
	for _, f := range fams {
		if st := all[f.name]; st != nil {
			t.Logf("SUMMARY %-16s runs %d max grew %.3fx (%s) step's own past 9/8 and its setup %.3f (%s) false fails %d/%d over-budget passes %d/%d gray %d", f.name, st.runs, st.maxGrew, st.maxAt, st.maxOwn, st.ownAt, st.falseFail, st.valid, st.passedOver, st.invalid, st.gray)
		}
	}
}
