package compiled

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// multiGroupTemplate has five flat groups and nothing a group writes (no
// record or count), so finishing a group before the next one is matched
// gives the same output as matching every group first (#221 review).
const multiGroupTemplate = `<group name="interfaces*">
interface {{ name }}
 description {{ description | re(".+") }}
 ip address {{ ip }} {{ mask }}
</group>
<group name="routes*">
ip route {{ prefix }} {{ mask }} {{ nh }}
</group>
<group name="vlans*">
vlan {{ id }}
 name {{ name }}
</group>
<group name="users*">
username {{ user }} privilege {{ priv }} secret {{ secret }}
</group>
<group name="ntp*">
ntp server {{ server }}
</group>`

// multiGroupConfig generates a config about size bytes long for
// multiGroupTemplate, every group matching about a fifth of it.
func multiGroupConfig(size int) string {
	var b strings.Builder
	b.Grow(size + 256)
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "interface GigabitEthernet0/%d\n description link number %d to the core\n ip address 10.%d.%d.1 255.255.255.0\n!\n", i, i, i/250%250, i%250)
		fmt.Fprintf(&b, "ip route 172.%d.%d.0 255.255.255.0 10.0.%d.254\nip route 192.168.%d.0 255.255.255.0 10.1.%d.254\n", i/250%250, i%250, i%250, i%250, i%250)
		fmt.Fprintf(&b, "vlan %d\n name vlan_number_%d\n!\n", i, i)
		fmt.Fprintf(&b, "username user%d privilege 15 secret 5 $1$abcd$efghijklmnopqrstuv%d\n", i, i)
		fmt.Fprintf(&b, "ntp server 10.200.%d.%d\n", i/250%250, i%250)
	}
	return b.String()
}

// peakHeap runs fn and returns the highest heap in use, above what was in
// use before, that sampling every millisecond saw.
func peakHeap(fn func()) uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := ms.HeapInuse
	var peak atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(time.Millisecond)
		defer t.Stop()
		var s runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				runtime.ReadMemStats(&s)
				if s.HeapInuse > peak.Load() {
					peak.Store(s.HeapInuse)
				}
			}
		}
	}()
	fn()
	runtime.ReadMemStats(&ms)
	if ms.HeapInuse > peak.Load() {
		peak.Store(ms.HeapInuse)
	}
	close(stop)
	wg.Wait()
	if p := peak.Load(); p > base {
		return p - base
	}
	return 0
}

// TestMultiGroupPeakHeap pins the peak heap of parsing a large input with
// several groups (#221 review): a template where finishing each group right
// after it is matched gives the same output must not hold every group's
// matches until the last group matched. Doing that took the peak heap of
// a 50 MB config to about 1.8 times main's; this measures the parse against
// the same parse with every group matched first, which is what that did.
func TestMultiGroupPeakHeap(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures a parse of a large input")
	}
	// A low GC target keeps the heap close to what the parse holds, so
	// the peaks compare what each parse holds rather than GC timing.
	defer debug.SetGCPercent(debug.SetGCPercent(20))
	ct := compileForTest(t, multiGroupTemplate)
	data := multiGroupConfig(8 << 20)
	in := map[string]string{"Default_Input": data}

	rt := NewRuntime(ct)
	if rt.finishAfterAll {
		t.Fatal("a template where no group writes a variable matches every group before finishing any")
	}
	held := NewRuntime(ct)
	held.finishAfterAll = true

	measure := func(r *Runtime) uint64 {
		var best uint64
		// The lowest of three runs, so a late GC doesn't fail the test.
		for i := 0; i < 3; i++ {
			p := peakHeap(func() {
				if _, err := r.Parse(in, nil, nil); err != nil {
					t.Fatal(err)
				}
			})
			if i == 0 || p < best {
				best = p
			}
		}
		return best
	}
	perGroup := measure(rt)
	allMatched := measure(held)
	ratio := float64(perGroup) / float64(allMatched)
	t.Logf("input %.1f MB: peak heap %.1f MB finishing each group after it matched, %.1f MB matching every group first (%.2fx)",
		float64(len(data))/(1<<20), float64(perGroup)/(1<<20), float64(allMatched)/(1<<20), ratio)
	// About 0.6 to 0.7; about 1 when every group is matched first.
	if ratio > 0.85 {
		t.Errorf("peak heap %.1f MB is %.2f of the %.1f MB of matching every group first; want at most 0.85 (each group finished before the next is matched)",
			float64(perGroup)/(1<<20), ratio, float64(allMatched)/(1<<20))
	}
}
