package udiff_test

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/udiff"
)

func TestUnifiedGolden(t *testing.T) {
	a := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\nm\n"
	b := "a\nb\nc\nd\nE\nf\ng\nh\ni\nj\nk\nl\nm\nn\n"
	want := `--- old
+++ new
@@ -2,7 +2,7 @@
 b
 c
 d
-e
+E
 f
 g
 h
@@ -11,3 +11,4 @@
 k
 l
 m
+n
`
	if got := udiff.Unified("old", "new", a, b, 3); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := udiff.Unified("old", "new", a, a, 3); got != "" {
		t.Errorf("equal texts: got %q", got)
	}
}

func TestUnifiedEdges(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"", "x\n", "--- a\n+++ b\n@@ -0,0 +1 @@\n+x\n"},
		{"x\n", "", "--- a\n+++ b\n@@ -1 +0,0 @@\n-x\n"},
		{"x", "x\n", "--- a\n+++ b\n@@ -1 +1 @@\n-x\n\\ No newline at end of file\n+x\n"},
	}
	for _, c := range cases {
		if got := udiff.Unified("a", "b", c.a, c.b, 3); got != c.want {
			t.Errorf("%q → %q: got\n%s\nwant\n%s", c.a, c.b, got, c.want)
		}
	}
}

// Applying the diff to a gives b, and the diff changes no more lines than
// a longest common subsequence leaves.
func TestUnifiedAppliesAndIsMinimal(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 500; i++ {
		a, b := randText(r), randText(r)
		for _, ctx := range []int{0, 1, 3} {
			d := udiff.Unified("a", "b", a, b, ctx)
			got, changed, err := apply(a, d)
			if err != nil {
				t.Fatalf("case %d ctx %d: %v\n%q → %q\n%s", i, ctx, err, a, b, d)
			}
			if got != b {
				t.Fatalf("case %d ctx %d: applying gives %q, want %q\n%s", i, ctx, got, b, d)
			}
			al, bl := split(a), split(b)
			if want := len(al) + len(bl) - 2*lcs(al, bl); changed != want {
				t.Fatalf("case %d: %d lines changed, a shortest edit has %d\n%s", i, changed, want, d)
			}
		}
	}
}

func randText(r *rand.Rand) string {
	var sb strings.Builder
	n := r.Intn(12)
	for i := 0; i < n; i++ {
		sb.WriteString(strconv.Itoa(r.Intn(4)) + "\n")
	}
	return sb.String()
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.SplitAfter(s, "\n")
	return out[:len(out)-1] // texts end in a newline
}

func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

// apply applies a unified diff (of newline-terminated texts) to a.
func apply(a, d string) (string, int, error) {
	if d == "" {
		return a, 0, nil
	}
	src := split(a)
	var out []string
	pos, changed := 0, 0
	ls := strings.SplitAfter(d, "\n")
	for i := 2; i < len(ls) && ls[i] != ""; {
		var as, al, bs, bl int
		h := ls[i]
		if _, err := fmt.Sscanf(rangesOf(h), "%d %d %d %d", &as, &al, &bs, &bl); err != nil {
			return "", 0, fmt.Errorf("bad hunk header %q: %v", h, err)
		}
		start := as - 1
		if al == 0 {
			start = as
		}
		if start < pos {
			return "", 0, fmt.Errorf("hunks overlap at %q", h)
		}
		out = append(out, src[pos:start]...)
		pos = start
		i++
		seenA, seenB := 0, 0
		for ; i < len(ls) && ls[i] != "" && !strings.HasPrefix(ls[i], "@@"); i++ {
			line := ls[i][1:]
			switch ls[i][0] {
			case ' ':
				if src[pos] != line {
					return "", 0, fmt.Errorf("context %q doesn't match %q", line, src[pos])
				}
				out = append(out, line)
				pos++
				seenA++
				seenB++
			case '-':
				if src[pos] != line {
					return "", 0, fmt.Errorf("deleted %q doesn't match %q", line, src[pos])
				}
				pos++
				seenA++
				changed++
			case '+':
				out = append(out, line)
				seenB++
				changed++
			default:
				return "", 0, fmt.Errorf("bad line %q", ls[i])
			}
		}
		if seenA != al || seenB != bl {
			return "", 0, fmt.Errorf("hunk %q has %d/%d lines", h, seenA, seenB)
		}
	}
	out = append(out, src[pos:]...)
	return strings.Join(out, ""), changed, nil
}

// rangesOf turns "@@ -a,b +c,d @@" (",b" and ",d" optional, meaning 1)
// into "a b c d".
func rangesOf(h string) string {
	f := strings.Fields(h)
	if len(f) < 3 {
		return ""
	}
	part := func(s string) string {
		s = s[1:]
		if n, l, ok := strings.Cut(s, ","); ok {
			return n + " " + l
		}
		return s + " 1"
	}
	return part(f[1]) + " " + part(f[2])
}

// Past the edit bound the middle is one replaced block: still a diff that
// applies.
func TestUnifiedLargeFallback(t *testing.T) {
	var a, b strings.Builder
	a.WriteString("same\n")
	b.WriteString("same\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&a, "a%d\n", i)
		fmt.Fprintf(&b, "b%d\n", i)
	}
	a.WriteString("end\n")
	b.WriteString("end\n")
	d := udiff.Unified("a", "b", a.String(), b.String(), 3)
	got, changed, err := apply(a.String(), d)
	if err != nil || got != b.String() || changed != 6000 {
		t.Fatalf("err %v, changed %d, applies %v", err, changed, got == b.String())
	}
}
