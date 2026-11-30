package pyre

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// golden is what testdata/gen_golden.py records from Python 3.12's re.
type golden struct {
	Python string `json:"python"`
	Pool   string `json:"pool"`
	Fold   []struct {
		P     string  `json:"p"`
		M     *string `json:"m"`
		X     *string `json:"x"`
		Error bool    `json:"error"`
	} `json:"fold"`
	Find []struct {
		P     string              `json:"p"`
		S     string              `json:"s"`
		M     [][]json.RawMessage `json:"m"`
		Error bool                `json:"error"`
	} `json:"find"`
	Sub []struct {
		P     string `json:"p"`
		R     string `json:"r"`
		S     string `json:"s"`
		C     int    `json:"c"`
		Out   string `json:"out"`
		N     int    `json:"n"`
		Error bool   `json:"error"`
	} `json:"sub"`
}

// TestParityGolden checks pyre against testdata/golden.json, which needs no
// Python.
func TestParityGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, data)
}

// TestParityFuzzPython runs testdata/gen_golden.py with a new seed and a
// larger scale, and checks pyre against what Python's re does
// (GOTTP_PYTHON; GOTTP_PYRE_SEED picks the seed).
func TestParityFuzzPython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the fuzzer needs Python 3.12")
	}
	seed := time.Now().UnixNano() % 1000000
	if s := os.Getenv("GOTTP_PYRE_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	t.Logf("seed %d (GOTTP_PYRE_SEED=%d repeats it)", seed, seed)
	out, err := exec.Command(py, "-I", "testdata/gen_golden.py", "--seed", fmt.Sprint(seed), "--scale", "2", "--out", "-").Output()
	if err != nil {
		t.Fatalf("gen_golden.py: %v", err)
	}
	checkGolden(t, out)
}

func checkGolden(t *testing.T, data []byte) {
	var g golden
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	unsupported := 0
	// compile reports whether p compiled; a pattern Python rejects must be
	// rejected, and one it accepts may only be an Unsupported error.
	compile := func(p string, pyErr bool) *Regexp {
		re, err := Compile(p)
		var e *Error
		switch {
		case pyErr && err == nil:
			t.Errorf("%q: Python rejects it, pyre compiles it", p)
		case !pyErr && err != nil && errors.As(err, &e) && e.Unsupported:
			unsupported++
		case !pyErr && err != nil:
			t.Errorf("%q: Python compiles it, pyre: %v", p, err)
		}
		return re
	}
	fails := 0
	fail := func(format string, args ...interface{}) {
		fails++
		if fails <= 40 {
			t.Errorf(format, args...)
		}
	}
	pool := []rune(g.Pool)
	for _, c := range g.Fold {
		re := compile(c.P, c.Error)
		if re == nil {
			continue
		}
		want := map[rune]bool{}
		if c.M != nil {
			for _, r := range *c.M {
				want[r] = true
			}
		} else {
			miss := map[rune]bool{}
			for _, r := range *c.X {
				miss[r] = true
			}
			for _, r := range pool {
				if !miss[r] {
					want[r] = true
				}
			}
		}
		// The whole pool is non-ASCII text (the Unicode regexp); each ASCII
		// character alone is ASCII text (the ASCII one).
		got := map[rune]bool{}
		for _, loc := range re.FindAllStringSubmatchIndex(g.Pool, -1) {
			r, _ := utf8.DecodeRuneInString(g.Pool[loc[0]:])
			got[r] = true
		}
		var diff []string
		for _, r := range pool {
			if got[r] != want[r] {
				diff = append(diff, fmt.Sprintf("%U %q python=%v", r, r, want[r]))
			}
			if r < utf8.RuneSelf {
				if m := re.MatchString(string(r)); m != want[r] {
					diff = append(diff, fmt.Sprintf("%U alone python=%v", r, want[r]))
				}
			}
		}
		if len(diff) > 0 {
			if len(diff) > 6 {
				diff = append(diff[:6], fmt.Sprintf("and %d more", len(diff)-6))
			}
			fail("fold %q: %s", c.P, strings.Join(diff, "; "))
		}
	}
	for _, c := range g.Find {
		re := compile(c.P, c.Error)
		if re == nil || c.Error {
			continue
		}
		var want []string
		for _, m := range c.M {
			want = append(want, string(m[0])+string(m[1]))
		}
		var got []string
		for _, loc := range re.FindAllStringSubmatchIndex(c.S, -1) {
			groups := []interface{}{}
			for i := 2; i < len(loc); i += 2 {
				if loc[i] < 0 {
					groups = append(groups, nil)
				} else {
					groups = append(groups, []int{runeIndex(c.S, loc[i]), runeIndex(c.S, loc[i+1])})
				}
			}
			span, _ := json.Marshal([]int{runeIndex(c.S, loc[0]), runeIndex(c.S, loc[1])})
			gs, _ := json.Marshal(groups)
			got = append(got, string(span)+string(gs))
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			fail("finditer %q on %q:\n  got  %v\n  want %v", c.P, c.S, got, want)
		}
		// The first match is re.search's.
		loc := re.FindStringSubmatchIndex(c.S)
		if (loc != nil) != (len(c.M) > 0) {
			fail("search %q on %q: got %v, Python matches: %v", c.P, c.S, loc, len(c.M) > 0)
		}
		if re.Search(c.S) != (len(c.M) > 0) {
			fail("Search %q on %q: Python matches: %v", c.P, c.S, len(c.M) > 0)
		}
	}
	for _, c := range g.Sub {
		re := compile(c.P, c.Error)
		if re == nil || c.Error {
			continue
		}
		out, n, err := re.Subn(c.R, c.S, c.C)
		if err != nil {
			fail("sub %q %q on %q: %v", c.P, c.R, c.S, err)
			continue
		}
		if out != c.Out || n != c.N {
			fail("subn(%q, %q, %q, count=%d) = %q, %d; Python: %q, %d", c.P, c.R, c.S, c.C, out, n, c.Out, c.N)
		}
		if out, _ := re.Sub(c.R, c.S, c.C); out != c.Out {
			fail("sub(%q, %q, %q, count=%d) = %q; Python: %q", c.P, c.R, c.S, c.C, out, c.Out)
		}
	}
	if fails > 0 {
		t.Errorf("%d differences from Python %s", fails, g.Python)
	}
	t.Logf("%d fold, %d find, %d sub cases; %d patterns unsupported (an error naming the construct)", len(g.Fold), len(g.Find), len(g.Sub), unsupported)
}

// runeIndex is the character index of byte offset i, as Python counts.
func runeIndex(s string, i int) int { return utf8.RuneCountInString(s[:i]) }

// TestVMAgreesWithGo: where Go's regexp is exact (ASCII text, no $ before
// a final newline, a regex that can't match empty), the VM finds the same
// matches and groups.
func TestVMAgreesWithGo(t *testing.T) {
	pats := append([]string{`(a|b)*c`, `(\w+)@(\w+)\.com`, `(?:x(y)?)+z`, `a.*?b`, `(?i)AbC`, `[^\s]+\s+(\d+)`,
		`^\S+ (\S+)$`, `(?m)^(\w+)$`, `\bfoo\b`, `(a)|(b)`, `x{2,3}?`}, diffPatterns...)
	inputs := append([]string{"abc foo@bar.com xyzxz aXb", "foo  12 foo bar\nbaz qux", "aabbc abcabc"}, diffInputs...)
	for _, p := range pats {
		re := MustCompile(p)
		if re.isNullable() {
			continue
		}
		vm := re.vmProg()
		for _, s := range inputs {
			if !isASCII(s) || strings.HasSuffix(s, "\n") {
				continue
			}
			want := fmt.Sprint(re.ascii.FindAllStringSubmatchIndex(s, -1))
			if got := fmt.Sprint(vm.FindAllStringSubmatchIndex(s, -1)); got != want {
				t.Errorf("%q on %q: VM %s, Go %s", p, s, got, want)
			}
		}
	}
}

// TestFindAllWithGo: for a regex that can match empty, the matches taken
// from Go's with the VM asked only around empty matches (findAllWith) are
// the VM's own, for every count.
func TestFindAllWithGo(t *testing.T) {
	pats := []string{`x*`, `x?`, `a|`, `|a`, `a*?`, `(a*)`, `\b`, `\B`, `\s*`, `x*|b`, `b|x*`, `a?b?`, `(?:x|)*`,
		`\w*`, `[^a]*`, `(a)|b*`, `a*$`, `(?m)^`, `(?m)$`, `\b|x`, `x*?b?`, `(?:ab)*`, `a{0,2}?`}
	inputs := []string{"", "a", "abxd", "xx", "ab ab", "  a b ", "xxaxxbxx", "aab\nb", "a\nb\n", "_x_ y"}
	for _, p := range pats {
		re := MustCompile(p)
		vm := re.vmProg()
		for _, s := range inputs {
			for _, n := range []int{-1, 1, 2, 3} {
				want := fmt.Sprint(vm.FindAllStringSubmatchIndex(s, n))
				if re.needVM(s, true) {
					continue // ForText gives the VM alone
				}
				if got := fmt.Sprint(re.asciiM.FindAllStringSubmatchIndex(s, n)); got != want {
					t.Errorf("%q on %q, n=%d: %s, VM %s", p, s, n, got, want)
				}
			}
		}
	}
}
