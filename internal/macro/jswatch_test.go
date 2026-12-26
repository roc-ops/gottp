package macro

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/memlimit"
)

// jsWatchSink holds the other work's heap the watch test runs beside.
var jsWatchSink [][]byte

// What a call's watch collects is set by what the heap allocated, not by
// how often its timer fires (#959 review r1016l M1, M2), at a ParseAlloc
// of 16 MiB beside 64 MiB another part of the program holds. A macro
// making about 3.5 MiB of garbage, under half the budget, needs no
// collection: round 14's watch read the heap from 0 with no ParseMemory
// (Paced), so it took those 64 MiB as the parse's and collected once in
// nearly every call, which marked them while the script ran on and left
// the heap past an eighth over the budget (r1016l M2), and on a slow
// runner, its timer firing more often for the same work, set the count
// at the live heap often enough that a Set's values() spread passed at
// 1.5 times the budget where base fails loud (r1016l M1). One making
// about 450 MiB is collected as its garbage reaches the ceiling, about
// once each 14 MiB, at a 20 us period as at 1 ms.
func TestJSWatchCollectsByWork(t *testing.T) {
	if raceEnabled {
		t.Skip("timing of collections; runs without -race")
	}
	was := jsWatchEvery
	t.Cleanup(func() { jsWatchEvery = was; jsWatchSink = nil })
	jsWatchSink = make([][]byte, 64)
	for i := range jsWatchSink {
		jsWatchSink[i] = make([]byte, 1<<20)
	}
	e := NewJavaScriptEngine()
	const churn = "function NAME(d) { var n = 0; for (var i = 0; i < N; i++) { var o = {a: i, b: [i, i]}; n += o.b.length; } return n; }"
	// little: about 3.5 MiB of garbage, under half the budget; churn: about
	// 450 MiB, the ceiling reached every 14 MiB.
	for name, n := range map[string]string{"little": "3000", "churn": "400000"} {
		if err := e.RegisterMacro(name, strings.NewReplacer("NAME", name, "N", n).Replace(churn)); err != nil {
			t.Fatal(err)
		}
	}
	limits := ResolveLimits(true)
	for _, every := range []time.Duration{20 * time.Microsecond, time.Millisecond} {
		jsWatchEvery = every
		for range 5 {
			runtime.GC()
			m := memlimit.Start(16<<20, 0, nil)
			b := NewParseBudget(context.Background(), 0, m)
			var st runtime.MemStats
			runtime.ReadMemStats(&st)
			gc := st.NumGC
			if _, _, err := e.ExecuteMacroCall("little", nil, TTPData{}, limits, b); err != nil {
				t.Fatalf("every %v: %v", every, err)
			}
			runtime.ReadMemStats(&st)
			m.Stop()
			if n := st.NumGC - gc; n > 0 {
				t.Errorf("every %v: little: %d collections, want none", every, n)
			}
		}
		for range 3 {
			runtime.GC()
			m := memlimit.Start(16<<20, 0, nil)
			b := NewParseBudget(context.Background(), 0, m)
			var st runtime.MemStats
			runtime.ReadMemStats(&st)
			gc, alloc := st.NumGC, st.TotalAlloc
			if _, _, err := e.ExecuteMacroCall("churn", nil, TTPData{}, limits, b); err != nil {
				t.Fatalf("every %v: %v", every, err)
			}
			runtime.ReadMemStats(&st)
			m.Stop()
			n, made := st.NumGC-gc, st.TotalAlloc-alloc
			t.Logf("every %v: %d collections for %d MiB allocated", every, n, made>>20)
			// The heap need be collected only as the garbage reaches
			// the ceiling, about once each 14 MiB here; at most once
			// each half of the budget allows for the runtime's own.
			if want := made/(8<<20) + 2; uint64(n) > want {
				t.Errorf("every %v: %d collections for %d MiB allocated, want at most %d", every, n, made>>20, want)
			}
		}
	}
	runtime.KeepAlive(jsWatchSink)
}
