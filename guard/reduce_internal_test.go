package guard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestDDMin: with no seed to help, ddmin finds the two lines a failure
// needs among many, and stops at the budget with what it has.
func TestDDMin(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 64; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	needs := func(texts map[string][]byte) bool {
		s := string(texts[""])
		return strings.Contains(s, "line 17\n") && strings.Contains(s, "line 50\n")
	}
	r := &reducer{budget: 1000, try: needs, caps: []*capture{newCapture("", []byte(b.String()))}}
	got := r.ddmin(0, r.caps[0].keep)
	if !slices.Equal(got, []int{17, 50}) || r.exhausted {
		t.Fatalf("ddmin = %v (exhausted %v, %d runs)", got, r.exhausted, r.runs)
	}
	if r.runs > 100 {
		t.Fatalf("ddmin took %d runs for 64 lines", r.runs)
	}
	r = &reducer{budget: 12, try: needs, caps: []*capture{newCapture("", []byte(b.String()))}}
	got = r.ddmin(0, r.caps[0].keep)
	if !r.exhausted || r.runs != 12 || !needs(map[string][]byte{"": r.caps[0].text(got)}) || len(got) >= 64 {
		t.Fatalf("with a budget of 12: %v (exhausted %v, %d runs)", got, r.exhausted, r.runs)
	}
}

func TestCaptureText(t *testing.T) {
	c := newCapture("", []byte("a\nb\nc"))
	if string(c.text([]int{0, 2})) != "a\nc" || string(c.text(nil)) != "" {
		t.Fatal(string(c.text([]int{0, 2})))
	}
	c = newCapture("", []byte("a\r\nb\r\n"))
	if string(c.text([]int{1})) != "b\r\n" || len(c.lines) != 2 {
		t.Fatalf("%q", c.text([]int{1}))
	}
	if c := newCapture("", nil); len(c.lines) != 0 || string(c.text(nil)) != "" {
		t.Fatal("empty")
	}
}
