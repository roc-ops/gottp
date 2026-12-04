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
