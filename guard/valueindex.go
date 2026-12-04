package guard

import "strings"

// valueIndex finds where any of a set of values stands in a text in one
// pass over the text (#550), not one per value: each value is filed under
// its rarest 4-byte stretch among the values, and each 4-byte stretch of
// the text is looked up once. The anonymizer rewrites every string of
// every approved output this way, so a large library takes time about in
// line with its size.
type valueIndex struct {
	// fold: matches are in any case (Unicode simple case folding, as
	// foldText.matches finds them); else byte for byte.
	fold bool
	vals []string
	// keys are the values as compared: ASCII lower case when fold.
	keys   []string
	byGram map[uint32][]gramRef
	// rest are the values not filed under a stretch, searched for one by
	// one: those shorter than four bytes, and, when fold, non-ASCII ones.
	rest []int
}

type gramRef struct{ v, off int }

func gram32(s string, i int) uint32 {
	return uint32(s[i])<<24 | uint32(s[i+1])<<16 | uint32(s[i+2])<<8 | uint32(s[i+3])
}

func newValueIndex(vals []string, fold bool) *valueIndex {
	x := &valueIndex{fold: fold, vals: vals, keys: make([]string, len(vals)), byGram: map[uint32][]gramRef{}}
	count := map[uint32]int{}
	seen := map[uint32]bool{}
	for i, v := range vals {
		k := v
		if fold {
			k = asciiLower(v)
		}
		x.keys[i] = k
		if len(k) < 4 || (fold && !isASCII(k)) {
			continue
		}
		clear(seen)
		for j := 0; j+4 <= len(k); j++ {
			if g := gram32(k, j); !seen[g] {
				seen[g] = true
				count[g]++
			}
		}
	}
	for i, k := range x.keys {
		if len(k) < 4 || (fold && !isASCII(k)) {
			x.rest = append(x.rest, i)
			continue
		}
		best, bg := 0, gram32(k, 0)
		for j := 1; j+4 <= len(k); j++ {
			if g := gram32(k, j); count[g] < count[bg] {
				best, bg = j, g
			}
		}
		x.byGram[bg] = append(x.byGram[bg], gramRef{i, best})
	}
	return x
}

// each calls fn for every place a value stands in text, as [s, e) byte
// offsets, overlapping ones included: in order of s for each value, in no
// order between values.
func (x *valueIndex) each(text string, fn func(v, s, e int)) {
	if len(x.vals) == 0 {
		return
	}
	var ft *foldText
	fold := func() *foldText {
		if ft == nil {
			f := newFoldText(text)
			ft = &f
		}
		return ft
	}
	// A character whose simple case folding is an ASCII letter (U+212A
	// KELVIN SIGN, U+017F LONG S): only the rune-by-rune search finds
	// every copy in any case, so look for each value that way.
	if x.fold && (strings.ContainsRune(text, 'K') || strings.ContainsRune(text, 'ſ')) {
		for i, v := range x.vals {
			for _, m := range fold().matches(v) {
				fn(i, m[0], m[1])
			}
		}
		return
	}
	cmp := text
	if x.fold {
		cmp = asciiLower(text)
	}
	if len(x.byGram) > 0 {
		for i := 0; i+4 <= len(cmp); i++ {
			for _, r := range x.byGram[gram32(cmp, i)] {
				k := x.keys[r.v]
				if s := i - r.off; s >= 0 && s+len(k) <= len(cmp) && cmp[s:s+len(k)] == k {
					fn(r.v, s, s+len(k))
				}
			}
		}
	}
	for _, v := range x.rest {
		if x.fold {
			for _, m := range fold().matches(x.vals[v]) {
				fn(v, m[0], m[1])
			}
			continue
		}
		k := x.keys[v]
		if k == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(cmp[from:], k)
			if i < 0 {
				break
			}
			fn(v, from+i, from+i+len(k))
			from += i + 1
		}
	}
}
