package pyre

import (
	"sort"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Case-insensitive matching (#225). Go's (?i) matches the runes of a
// literal's simple-fold orbit (unicode.SimpleFold); Python's re matches by
// lowercase (re/_compiler.py): a character matches when its lowercase
// (_sre.unicode_tolower) is one the pattern's lowercased characters, or
// one re._casefix adds for them (ı for i, ſ for s). The two agree for
// almost every character. Where they don't, such as i, which Python also
// matches to ı and İ, the translation writes the characters Python
// matches as a class, with Go's i turned off around it; under (?a), where
// Python folds ASCII letters only, it writes no Go i at all and pairs the
// letters itself.

// runeSet is a set of runes as sorted, disjoint, non-adjacent lo, hi pairs.
type runeSet []rune

func (s runeSet) has(r rune) bool { return inTable(s, r) }

// normSet sorts and merges pairs into a runeSet.
func normSet(pairs []rune) runeSet {
	n := len(pairs) / 2
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { return pairs[2*idx[a]] < pairs[2*idx[b]] })
	out := make(runeSet, 0, len(pairs))
	for _, i := range idx {
		lo, hi := pairs[2*i], pairs[2*i+1]
		if k := len(out); k > 0 && lo <= out[k-1]+1 {
			if hi > out[k-1] {
				out[k-1] = hi
			}
			continue
		}
		out = append(out, lo, hi)
	}
	return out
}

func union(sets ...runeSet) runeSet {
	var all []rune
	for _, s := range sets {
		all = append(all, s...)
	}
	return normSet(all)
}

func complementSet(s runeSet) runeSet {
	var out runeSet
	next := rune(0)
	for i := 0; i < len(s); i += 2 {
		if s[i] > next {
			out = append(out, next, s[i]-1)
		}
		next = s[i+1] + 1
	}
	if next <= utf8.MaxRune {
		out = append(out, next, utf8.MaxRune)
	}
	return out
}

func intersect(a, b runeSet) runeSet {
	var out runeSet
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		lo, hi := max(a[i], b[j]), min(a[i+1], b[j+1])
		if lo <= hi {
			out = append(out, lo, hi)
		}
		if a[i+1] < b[j+1] {
			i += 2
		} else {
			j += 2
		}
	}
	return out
}

func minus(a, b runeSet) runeSet { return intersect(a, complementSet(b)) }

func equalSets(a, b runeSet) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func runesSet(rs ...rune) runeSet {
	pairs := make([]rune, 0, 2*len(rs))
	for _, r := range rs {
		pairs = append(pairs, r, r)
	}
	return normSet(pairs)
}

var asciiSet = runeSet{0, utf8.RuneSelf - 1}

// foldData is the case data, built the first time a pattern needs it.
type foldData struct {
	lower, upper map[rune]rune
	lowerInv     map[rune][]rune // the runes with each lowercase, but itself
	lowerKeys    []rune          // sorted keys of lower
	lowerKeySet  runeSet
	upperKeys    []rune
	// orbitRunes are the runes whose Go orbit isn't only themselves.
	orbitRunes []rune
	// lit holds the literals whose Python match set differs from their Go
	// orbit, on ASCII input (ascii) or any (uni): the text to write for
	// each, "" where Go's is right.
	lit map[rune]litFold
}

type litFold struct{ ascii, uni string }

var (
	foldOnce sync.Once
	folds    *foldData
)

func caseData() *foldData {
	foldOnce.Do(func() {
		d := &foldData{lower: map[rune]rune{}, upper: map[rune]rune{}, lowerInv: map[rune][]rune{}, lit: map[rune]litFold{}}
		for i := 0; i < len(pyLowerTable); i += 2 {
			d.lower[pyLowerTable[i]] = pyLowerTable[i+1]
			d.lowerKeys = append(d.lowerKeys, pyLowerTable[i])
		}
		d.lowerKeySet = runesSet(d.lowerKeys...)
		for i := 0; i < len(pyUpperTable); i += 2 {
			d.upper[pyUpperTable[i]] = pyUpperTable[i+1]
			d.upperKeys = append(d.upperKeys, pyUpperTable[i])
		}
		for k, l := range d.lower {
			d.lowerInv[l] = append(d.lowerInv[l], k)
		}
		for r := rune(0); r < 0x20000; r++ { // no rune past U+1FFFF has a case
			if unicode.SimpleFold(r) != r {
				d.orbitRunes = append(d.orbitRunes, r)
			}
		}
		// The literals: every rune Python calls cased or Go folds.
		cands := append([]rune(nil), d.orbitRunes...)
		for i := 0; i < len(pyCasedTable); i += 2 {
			for r := pyCasedTable[i]; r <= pyCasedTable[i+1]; r++ {
				cands = append(cands, r)
			}
		}
		seen := map[rune]bool{}
		for _, r := range cands {
			if seen[r] {
				continue
			}
			seen[r] = true
			py, goSet := d.pyLiteral(r), orbit(r)
			var lf litFold
			if !equalSets(intersect(py, asciiSet), intersect(goSet, asciiSet)) {
				lf.ascii = noFold(setClass(intersect(py, asciiSet), false))
			}
			if !equalSets(py, goSet) {
				lf.uni = noFold(setClass(py, false))
			}
			if lf != (litFold{}) {
				d.lit[r] = lf
			}
		}
		folds = d
	})
	return folds
}

func (d *foldData) toLower(r rune) rune {
	if l, ok := d.lower[r]; ok {
		return l
	}
	return r
}

// orbit is what Go's (?i) matches for the literal r.
func orbit(r rune) runeSet {
	rs := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		rs = append(rs, f)
	}
	return runesSet(rs...)
}

// preimage is the runes whose lowercase is in x.
func (d *foldData) preimage(x runeSet) runeSet {
	out := minus(x, d.lowerKeySet)
	var extra []rune
	for _, k := range d.lowerKeys {
		if x.has(d.lower[k]) {
			extra = append(extra, k, k)
		}
	}
	return union(out, normSet(extra))
}

// lowered is x's lowercase characters, with the ones re._casefix adds.
func (d *foldData) lowered(x runeSet) runeSet {
	out := minus(x, d.lowerKeySet)
	var extra []rune
	for _, k := range d.lowerKeys {
		if x.has(k) {
			l := d.lower[k]
			extra = append(extra, l, l)
		}
	}
	out = union(out, normSet(extra))
	extra = extra[:0]
	for k, fs := range pyCaseFixes {
		if out.has(k) {
			for _, f := range fs {
				extra = append(extra, f, f)
			}
		}
	}
	return union(out, normSet(extra))
}

// pyLiteral is what Python's (?i) matches for the literal r.
func (d *foldData) pyLiteral(r rune) runeSet {
	if !inTable(pyCasedTable, r) {
		return runesSet(r)
	}
	l := d.toLower(r)
	var out []rune
	for _, x := range append([]rune{l}, pyCaseFixes[l]...) {
		if d.toLower(x) == x {
			out = append(out, x)
		}
		out = append(out, d.lowerInv[x]...)
	}
	return runesSet(out...)
}

// pyItem is a literal or a range of a Python class.
type pyItem struct {
	lo, hi rune
	lit    bool
}

// pyClass is what a Python (?i) class of the literals and ranges items and
// the categories cats matches (re/_compiler.py: _optimize_charset, and the
// IN_UNI_IGNORE opcode, which tests the character's lowercase).
func (d *foldData) pyClass(items []pyItem, cats runeSet) runeSet {
	var all, bmp []rune
	nonBMP := false
	for _, it := range items {
		all = append(all, it.lo, it.hi)
		if it.lo <= 0xFFFF {
			bmp = append(bmp, it.lo, min(it.hi, 0xFFFF))
		}
		if it.hi > 0xFFFF {
			nonBMP = true
		}
	}
	lb := normSet(bmp)
	if !nonBMP && len(intersect(lb, runeSet(pyCasedTable))) == 0 {
		// No cased character: Python doesn't fold the class.
		return union(normSet(all), cats)
	}
	out := union(d.preimage(d.lowered(lb)), d.preimage(cats))
	// Past U+FFFF, _optimize_charset keeps an item whole: a range as
	// RANGE_UNI_IGNORE, which also tries the uppercase of the lowercase,
	// and a literal as LITERAL, which only the lowercase is compared with.
	for _, it := range items {
		if it.hi <= 0xFFFF {
			continue
		}
		r := runeSet{it.lo, it.hi}
		if it.lit {
			out = union(out, d.preimage(r))
			continue
		}
		var ups []rune
		for _, k := range d.upperKeys {
			if r.has(d.upper[k]) {
				ups = append(ups, k, k)
			}
		}
		out = union(out, d.preimage(r), d.preimage(normSet(ups)))
	}
	return out
}

// asciiPreimage is the runes whose ASCII lowercase is in x.
func asciiPreimage(x runeSet) runeSet {
	return union(minus(x, runeSet{'A', 'Z'}), swapASCII(intersect(x, runeSet{'a', 'z'})))
}

// pyASCIIClass is what a Python class matches under (?a) and (?i) when it
// has an item past U+FFFF, the items in tail: _optimize_charset then folds
// it (IN_IGNORE, which tests the ASCII lowercase), and keeps those items
// as RANGE_UNI_IGNORE, which also tries the Unicode uppercase, and LITERAL.
// The categories are ASCII ones, which ASCII case doesn't change.
func (d *foldData) pyASCIIClass(items []classItem, tail []pyItem) runeSet {
	var bmp []rune
	var cats []runeSet
	for _, it := range items {
		switch {
		case it.cat != 0:
			cats = append(cats, pyASCIICategory(it.cat))
		case it.lo <= 0xFFFF:
			bmp = append(bmp, it.lo, min(it.hi, 0xFFFF))
		}
	}
	lb := normSet(bmp)
	charmap := union(minus(lb, runeSet{'A', 'Z'}), swapASCII(intersect(lb, runeSet{'A', 'Z'})))
	out := union(asciiPreimage(charmap), union(cats...))
	for _, it := range tail {
		r := runeSet{it.lo, it.hi}
		if it.lit {
			out = union(out, r)
			continue
		}
		var ups []rune
		for _, k := range d.upperKeys {
			if r.has(d.upper[k]) {
				ups = append(ups, k, k)
			}
		}
		out = union(out, asciiPreimage(union(r, normSet(ups))))
	}
	return out
}

// pyASCIICategory is what Python's \d, \D, \s, \S, \w or \W matches
// under (?a).
func pyASCIICategory(c rune) runeSet {
	var s runeSet
	switch c {
	case 'd', 'D':
		s = runeSet{'0', '9'}
	case 's', 'S':
		s = runeSet{'\t', '\r', ' ', ' '}
	default:
		s = runeSet{'0', '9', 'A', 'Z', '_', '_', 'a', 'z'}
	}
	if c == 'D' || c == 'S' || c == 'W' {
		return complementSet(s)
	}
	return s
}

// goFold is what Go's (?i) adds to the runes of s: their orbits.
func (d *foldData) goFold(s runeSet) runeSet {
	var extra []rune
	for _, r := range d.orbitRunes {
		if s.has(r) {
			for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
				extra = append(extra, f, f)
			}
		}
	}
	return union(s, normSet(extra))
}

// setClass writes s as a Go class, negated with neg.
func setClass(s runeSet, neg bool) string {
	if len(s) == 0 {
		if neg {
			return `[\x00-\x{10ffff}]`
		}
		return `[^\x00-\x{10ffff}]`
	}
	if neg {
		return "[^" + rangeItems(s) + "]"
	}
	return "[" + rangeItems(s) + "]"
}

// noFold turns Go's i off around a class.
func noFold(class string) string { return "(?-i:" + class + ")" }

// swapASCII is the other case of the ASCII letters in s, for (?a) with (?i).
func swapASCII(s runeSet) runeSet {
	var out []rune
	for _, l := range [][2]rune{{'a', 'A'}, {'A', 'a'}} {
		lo, hi := l[0], l[0]+25
		for _, p := range intersect(s, runeSet{lo, hi}) {
			out = append(out, p-lo+l[1])
		}
	}
	return normSet(out)
}
