package guard

import (
	"slices"
	"strings"
)

// copyText is a text the copy search (copyFindings) reads once and looks
// many sample values up in: its ASCII lower case, and, after a few
// lookups, an index of where each 4-byte stretch of it stands, so a
// parser with thousands of sample values doesn't read a large file once
// per value.
type copyText struct {
	text  string
	lower string
	// foldOnly is set when the text holds a character whose simple case
	// folding is an ASCII letter (U+212A KELVIN SIGN, U+017F LONG S): only
	// the rune-by-rune search (foldText) then finds every copy, as it
	// does a non-ASCII value's.
	foldOnly bool
	ft       *foldText
	grams    []uint64 // gram<<32 | offset, sorted; nil until built
	lookups  int
}

// copyIndexAfter is how many values are looked up in a text the plain way
// before its index is built.
const copyIndexAfter = 8

func newCopyText(text string) *copyText {
	ct := &copyText{text: text}
	ct.foldOnly = strings.ContainsRune(text, '\u212a') || strings.ContainsRune(text, '\u017f')
	if !ct.foldOnly {
		ct.lower = asciiLower(text)
	}
	return ct
}

// asciiLower lowers a text's ASCII letters only, so its byte offsets are
// the text's.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func gramAt(s string, i int) uint64 {
	return uint64(s[i])<<24 | uint64(s[i+1])<<16 | uint64(s[i+2])<<8 | uint64(s[i+3])
}

// matches returns where sub stands in the text in any case, as
// foldText.matches does: [start, end) byte offsets, overlapping ones
// included, in order.
func (ct *copyText) matches(sub string) [][2]int {
	if sub == "" {
		return nil
	}
	if ct.foldOnly || !isASCII(sub) {
		if ct.ft == nil {
			ft := newFoldText(ct.text)
			ct.ft = &ft
		}
		return ct.ft.matches(sub)
	}
	ls := asciiLower(sub)
	ct.lookups++
	if len(ls) < 4 || len(ct.text) < 4 || ct.lookups <= copyIndexAfter {
		var out [][2]int
		for from := 0; from < len(ct.lower); {
			i := strings.Index(ct.lower[from:], ls)
			if i < 0 {
				break
			}
			out = append(out, [2]int{from + i, from + i + len(ls)})
			from += i + 1
		}
		return out
	}
	if ct.grams == nil {
		ct.grams = make([]uint64, 0, len(ct.lower)-3)
		for i := 0; i+4 <= len(ct.lower); i++ {
			ct.grams = append(ct.grams, gramAt(ct.lower, i)<<32|uint64(i))
		}
		slices.Sort(ct.grams)
	}
	// The value's rarest 4-byte stretch, and the places it stands.
	span := func(g uint64) (int, int) {
		lo, _ := slices.BinarySearch(ct.grams, g<<32)
		hi, _ := slices.BinarySearch(ct.grams, (g+1)<<32)
		return lo, hi
	}
	best, blo, bhi := 0, 0, len(ct.grams)+1
	for k := 0; k+4 <= len(ls); k++ {
		lo, hi := span(gramAt(ls, k))
		if hi-lo < bhi-blo {
			best, blo, bhi = k, lo, hi
		}
		if hi == lo {
			return nil
		}
	}
	var out [][2]int
	for _, e := range ct.grams[blo:bhi] {
		at := int(uint32(e)) - best
		if at >= 0 && at+len(ls) <= len(ct.lower) && ct.lower[at:at+len(ls)] == ls {
			out = append(out, [2]int{at, at + len(ls)})
		}
	}
	return out
}

// copySpansIn returns where ct holds a copy of v as the anonymizer's
// leftover rule counts one (HoldsCopy), as [start, end) byte offsets;
// within, when set, gives the text a match is judged in (a JSON string
// among others) and its offset in ct.
func (ct *copyText) copySpansIn(v FoundValue, within func(at int) (string, int)) [][2]int {
	var out [][2]int
	for _, m := range ct.matches(v.Value) {
		text, base := ct.text, 0
		if within != nil {
			text, base = within(m[0])
		}
		s, e := m[0]-base, m[1]-base
		if e > len(text) {
			continue
		}
		if keptCopy(text, s, e, v) {
			out = append(out, m)
		}
	}
	return out
}

// keptCopy reports whether text[s:e], a match of v in any case, is a copy
// of it the leftover rule counts: an AS number exactly, on its own and
// after "AS" or a BGP keyword (numberAt); a value glued to other letters
// or digits only when GlueChecked; else one standing on its own.
func keptCopy(text string, s, e int, v FoundValue) bool {
	if v.Kind == KindASN {
		return text[s:e] == v.Value && numberHere(text, s, e)
	}
	return GlueChecked(v.Kind, v.Value) || bounded(text, s, e)
}

// joinedLeaves joins strings with a NUL between each two (a sample value
// never holds one, so no match spans two), and returns where each starts.
func joinedLeaves(values []string) (string, []int) {
	var b strings.Builder
	starts := make([]int, len(values))
	for i, v := range values {
		if i > 0 {
			b.WriteByte(0)
		}
		starts[i] = b.Len()
		b.WriteString(v)
	}
	return b.String(), starts
}
