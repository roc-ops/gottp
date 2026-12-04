package guard

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// copyTime is how long copyFindings takes to look for n sample values in a
// text of about n*18 bytes, the best of three runs.
func copyTime(n int) (time.Duration, int) {
	vals := make([]sampleValue, n)
	for i := range vals {
		vals[i] = sampleValue{FoundValue{Kind: KindHostname, Value: fmt.Sprintf("kilo-core-%05d", i)}, "ver.dev"}
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		// Every tenth line holds a value; the rest is ordinary text.
		if i%10 == 0 {
			fmt.Fprintf(&b, "seen on kilo-core-%05d\n", i)
		} else {
			b.WriteString("an ordinary note\n")
		}
	}
	data := []byte(b.String())
	best, found := time.Duration(1<<63-1), 0
	for r := 0; r < 3; r++ {
		s := &scanner{res: &Result{}, sampleVals: map[string][]sampleValue{"p": vals}}
		start := time.Now()
		s.copyFindings("p/notes.md", data, "p", nil)
		best = min(best, time.Since(start))
		found = len(s.findings)
	}
	return best, found
}

// #543 round 1: the copy search reads a file once, not once per sample
// value, so four times the values in a file four times the size take
// about four times as long (once per value: sixteen).
func TestCopyFindingsNearLinear(t *testing.T) {
	n := 4000
	if timeScale > 1 {
		n = 1000
	}
	copyTime(n / 4) // warm up
	t1, f1 := copyTime(n)
	t4, f4 := copyTime(4 * n)
	if f1 != n/10 || f4 != 4*n/10 {
		t.Fatalf("found %d and %d copies, want %d and %d", f1, f4, n/10, 4*n/10)
	}
	if t4 > 8*t1+50*time.Millisecond*timeScale {
		t.Errorf("x4 took %s, x1 %s: not near-linear", t4, t1)
	}
	if t4 > 10*time.Second*timeScale {
		t.Errorf("x4 took %s", t4)
	}
}

// The indexed search finds what foldText finds, in any case, overlapping
// matches included: ASCII and non-ASCII texts and values, texts holding a
// character that folds to an ASCII letter (U+212A, U+017F), values shorter
// than a 4-byte stretch, and lookups after the index is built.
func TestCopyTextMatchesFoldText(t *testing.T) {
	rng := rand.New(rand.NewPCG(543, 1))
	alpha := []string{"a", "A", "k", "K", "s", "S", "-", ".", "1", "é", "É", "K", "ſ", " ", "\n"}
	word := func(n int, ascii bool) string {
		var b strings.Builder
		for range n {
			c := alpha[rng.IntN(len(alpha))]
			for ascii && c[0] >= 0x80 {
				c = alpha[rng.IntN(len(alpha))]
			}
			b.WriteString(c)
		}
		return b.String()
	}
	for trial := range 300 {
		text := word(rng.IntN(400), trial%3 != 0)
		ct := newCopyText(text)
		ft := newFoldText(text)
		for range 3 * copyIndexAfter {
			var sub string
			if len(text) > 0 && rng.IntN(2) == 0 {
				i := rng.IntN(len(text))
				sub = asciiLower(text[i:min(len(text), i+1+rng.IntN(8))])
				if !utf8.ValidString(sub) {
					continue
				}
			} else {
				sub = word(1+rng.IntN(6), rng.IntN(4) != 0)
			}
			if got, want := ct.matches(sub), ft.matches(sub); !reflect.DeepEqual(got, want) {
				t.Fatalf("text %q sub %q: got %v, want %v", text, sub, got, want)
			}
		}
	}
}

// addrCopyTime is copyTime for n sample addresses or MACs of kind in a
// text where every tenth line holds one in another spelling, and every
// line an address- or MAC-shaped token, the best of three runs.
func addrCopyTime(kind string, n int) (time.Duration, int) {
	val := func(i int, other bool) string {
		switch kind {
		case KindIPv4:
			if other {
				return fmt.Sprintf("10.%03d.%d.%d", i>>16&255, i>>8&255, i&255)
			}
			return fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255)
		case KindIPv6:
			if other {
				return fmt.Sprintf("FD12:0:0:0:0:0:%x:%04x", i>>16, i&0xffff)
			}
			return fmt.Sprintf("fd12::%x:%x", i>>16, i&0xffff)
		}
		if other {
			return fmt.Sprintf("021a.2b%02x.%02x%02x", i>>16&255, i>>8&255, i&255)
		}
		return fmt.Sprintf("02:1a:2b:%02x:%02x:%02x", i>>16&255, i>>8&255, i&255)
	}
	vals := make([]sampleValue, n)
	for i := range vals {
		vals[i] = sampleValue{FoundValue{Kind: kind, Value: val(i, false)}, "ver.dev"}
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i%10 == 0 {
			fmt.Fprintf(&b, "seen on %s\n", val(i, true))
		} else {
			fmt.Fprintf(&b, "peer %s up\n", val(n+i, false))
		}
	}
	data := []byte(b.String())
	best, found := time.Duration(1<<63-1), 0
	for r := 0; r < 3; r++ {
		s := &scanner{res: &Result{}, sampleVals: map[string][]sampleValue{"p": vals}}
		start := time.Now()
		s.copyFindings("p/notes.md", data, "p", nil)
		best = min(best, time.Since(start))
		found = len(s.findings)
	}
	return best, found
}

// #553: looking an address or MAC up by identity (addrRuns) keeps the
// copy search near-linear: four times the values in a file four times the
// size take about four times as long.
func TestCopyFindingsAddressesNearLinear(t *testing.T) {
	n := 4000
	if timeScale > 1 {
		n = 1000
	}
	for _, kind := range []string{KindIPv4, KindIPv6, KindMAC} {
		t.Run(kind, func(t *testing.T) {
			addrCopyTime(kind, n/4) // warm up
			t1, f1 := addrCopyTime(kind, n)
			t4, f4 := addrCopyTime(kind, 4*n)
			if f1 != n/10 || f4 != 4*n/10 {
				t.Fatalf("found %d and %d copies, want %d and %d", f1, f4, n/10, 4*n/10)
			}
			t.Logf("%s: x1 %s, x4 %s", kind, t1, t4)
			if t4 > 8*t1+50*time.Millisecond*timeScale {
				t.Errorf("x4 took %s, x1 %s: not near-linear", t4, t1)
			}
			if t4 > 10*time.Second*timeScale {
				t.Errorf("x4 took %s", t4)
			}
		})
	}
}

// sameCopyTime is how long copyFindings takes to find n copies of one
// sample address or MAC of kind in a text of n lines: as written, in
// another spelling, and in another spelling inside a longer run that
// isn't an address of its own (an SNMP OID, a label), in turn; the best
// of three runs.
func sameCopyTime(kind string, n int) (time.Duration, int) {
	val, other, glued := "10.0.3.77", "10.0.3.077", "oid 1.3.6.1.2.1.4.20.1.1.010.0.3.77"
	switch kind {
	case KindIPv6:
		val, other, glued = "fd12:3456:789a::5", "FD12:3456:789A:0::5", "node:fd12:3456:789a:0:0::5"
	case KindMAC:
		val, other, glued = "02:1a:2b:3c:4d:5e", "021a.2b3c.4d5e", "mac:2:1a:2b:3c:4d:5e"
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "seen on %s\n", []string{val, other, glued}[i%3])
	}
	data := []byte(b.String())
	vals := []sampleValue{{FoundValue{Kind: kind, Value: val}, "ver.dev"}}
	best, found := time.Duration(1<<63-1), 0
	for r := 0; r < 3; r++ {
		s := &scanner{res: &Result{}, sampleVals: map[string][]sampleValue{"p": vals}}
		start := time.Now()
		s.copyFindings("p/notes.md", data, "p", nil)
		best = min(best, time.Since(start))
		found = len(s.findings)
	}
	return best, found
}

// #553 round 1: many copies of one value stay near-linear too (the copies
// found as written and by identity are merged, not each looked for in the
// list so far, and the addresses inside a run that isn't whole are read
// once): 5k, 20k and 80k copies, each step four times the last,
// take about four times as long.
func TestCopyFindingsManyCopiesNearLinear(t *testing.T) {
	n := 5000
	if timeScale > 1 {
		n = 1250
	}
	for _, kind := range []string{KindIPv4, KindIPv6, KindMAC} {
		t.Run(kind, func(t *testing.T) {
			sameCopyTime(kind, n/4) // warm up
			prev, f := sameCopyTime(kind, n)
			if f != n {
				t.Fatalf("found %d copies, want %d", f, n)
			}
			for _, m := range []int{4 * n, 16 * n} {
				cur, f := sameCopyTime(kind, m)
				if f != m {
					t.Fatalf("found %d copies, want %d", f, m)
				}
				t.Logf("%s: %d copies %s", kind, m, cur)
				if cur > 8*prev+50*time.Millisecond*timeScale {
					t.Errorf("%d copies took %s, a quarter as many %s: not near-linear", m, cur, prev)
				}
				prev = cur
			}
		})
	}
}
