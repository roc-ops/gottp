package guard

import (
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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
	// addrs is, per address or MAC kind, the text's runs of that kind and
	// where its addresses stand by identity (addrRuns); built on first use.
	addrs map[string]*addrRuns
}

// addrRuns is what copySpansIn needs to know of a text's address- or
// MAC-shaped runs of one kind (addrTokens).
type addrRuns struct {
	runs [][2]int // in order
	// whole[i] is set when runs[i] is an address or MAC of the kind on its
	// own (longAddr) standing at a word boundary, so a match inside it is
	// part of it, not a copy.
	whole []bool
	// index is where each address or MAC of the kind stands, by identity:
	// each run that is one, and, in a run that isn't whole, each stretch of
	// it that is (the "02:1a:2b:3c:4d:5e" of "mac:02:1a:2b:3c:4d:5e").
	index map[string][][2]int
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
// leftover rule counts one (HoldsCopy), as [start, end) byte offsets, in
// order; within, when set, gives the text a match is judged in (a JSON
// string among others) and its offset in ct.
// An address or MAC is also found in any other spelling: the text's
// address- or MAC-shaped runs of its kind are compared with it by
// identity (addrRuns). A match of an address or MAC inside a longer run
// that is itself an address or MAC of that kind, standing at a word
// boundary ("fd12::5" in "fd12::5:1"), is part of it, not a copy; inside
// any other run ("mac:02:1a:2b:3c:4d:5e", "1.3.6.1.4.10.0.3.77",
// "10.0.3.77.5") it is a copy.
func (ct *copyText) copySpansIn(v FoundValue, within func(at int) (string, int)) [][2]int {
	ar := ct.addrRuns(v.Kind)
	keep := func(m [2]int) bool {
		text, base := ct.text, 0
		if within != nil {
			text, base = within(m[0])
		}
		s, e := m[0]-base, m[1]-base
		return e <= len(text) && keptCopy(text, s, e, v) && !ar.inLonger(m)
	}
	var out [][2]int
	for _, m := range ct.matches(v.Value) {
		if keep(m) {
			out = append(out, m)
		}
	}
	id := addrIdentity(v.Kind, v.Value)
	if id == "" {
		return out
	}
	n := len(out)
	for _, m := range ar.index[id] {
		if keep(m) {
			out = append(out, m)
		}
	}
	if len(out) > n {
		slices.SortFunc(out, func(a, b [2]int) int {
			if a[0] != b[0] {
				return a[0] - b[0]
			}
			return a[1] - b[1]
		})
		out = slices.Compact(out)
	}
	return out
}

// addrRuns returns the text's runs of kind and its addresses or MACs of
// that kind by identity (addrRuns), built once per kind; nil for any other
// kind. The runs of a text of JSON strings joined by NULs (joinedLeaves)
// are the strings' own, as a NUL is neither a group character nor a letter
// or digit.
func (ct *copyText) addrRuns(kind string) *addrRuns {
	if kind != KindIPv4 && kind != KindIPv6 && kind != KindMAC {
		return nil
	}
	if x, ok := ct.addrs[kind]; ok {
		return x
	}
	x := &addrRuns{runs: addrTokens(ct.text, kind), index: map[string][][2]int{}}
	x.whole = make([]bool, len(x.runs))
	for i, r := range x.runs {
		run := ct.text[r[0]:r[1]]
		if id := addrIdentity(kind, run); id != "" {
			x.index[id] = append(x.index[id], r)
		}
		x.whole[i] = longAddr(kind, run) && wordBounded(ct.text, r[0], r[1])
		if !x.whole[i] {
			addrStretches(ct.text, r, kind, func(m [2]int, id string) {
				x.index[id] = append(x.index[id], m)
			})
		}
	}
	if ct.addrs == nil {
		ct.addrs = map[string]*addrRuns{}
	}
	ct.addrs[kind] = x
	return x
}

// inLonger reports whether m lies inside a longer run that is whole: an
// address or MAC of its own the match is part of.
func (x *addrRuns) inLonger(m [2]int) bool {
	if x == nil {
		return false
	}
	// The last run starting at or before m.
	i, found := slices.BinarySearchFunc(x.runs, m[0], func(r [2]int, at int) int { return r[0] - at })
	if !found {
		i--
	}
	if i < 0 {
		return false
	}
	r := x.runs[i]
	return x.whole[i] && m[1] <= r[1] && r != m
}

// addrMax is the longest an address or MAC of kind is written, its
// groups padded: "255.255.255.255", an IPv6 address with an IPv4 tail,
// "02:1a:2b:3c:4d:5e".
func addrMax(kind string) int {
	switch kind {
	case KindIPv4:
		return 15
	case KindIPv6:
		return 45
	}
	return 17
}

// addrStretches calls found for each stretch of the run r of kind, other
// than r itself, that is an address or MAC of the kind (addrIdentity): one
// starting at the run's start or a group or separator's start, and ending
// at the run's end or a group or separator's end.
func addrStretches(text string, r [2]int, kind string, found func(m [2]int, id string)) {
	if !strings.ContainsFunc(text[r[0]:r[1]], func(c rune) bool { return c < 0x80 && addrSep(kind, byte(c)) }) {
		return
	}
	edge := func(i int) bool { // a group or separator starts or ends at i
		return i == r[0] || i == r[1] || addrSep(kind, text[i-1]) != addrSep(kind, text[i])
	}
	for s := r[0]; s < r[1]; s++ {
		if !edge(s) {
			continue
		}
		for e := s + 1; e <= r[1] && e-s <= addrMax(kind); e++ {
			if !edge(e) || s == r[0] && e == r[1] {
				continue
			}
			if id := addrIdentity(kind, text[s:e]); id != "" {
				found([2]int{s, e}, id)
			}
		}
	}
}

// longAddr reports whether run, a run of kind (addrTokens), is an address
// or MAC of that kind of its own, so a match inside it is part of it: an
// IPv4 address (addrIdentity), an IPv6 address, or a MAC or EUI-64 (eight
// groups of one or two hex digits split by ":" or "-", or four of four
// split by ".").
func longAddr(kind, run string) bool {
	if addrIdentity(kind, run) != "" {
		return true
	}
	return kind == KindMAC && (hexSplit(run, ":", 8, 1, 2) || hexSplit(run, "-", 8, 1, 2) || hexSplit(run, ".", 4, 4, 4))
}

// wordBounded reports whether text[s:e] stands at a word boundary: no
// letter or digit right before or after it.
func wordBounded(text string, s, e int) bool {
	alnum := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	if before, n := utf8.DecodeLastRuneInString(text[:s]); n > 0 && alnum(before) {
		return false
	}
	after, n := utf8.DecodeRuneInString(text[e:])
	return n == 0 || !alnum(after)
}

// addrIdentity returns the identity of s as an address or MAC of kind (the
// anonymizer's identity, so every spelling of one value has the same),
// or "" when s isn't one: an IPv4 address of four decimal octets of one
// to three digits each, an IPv6 address without a zone, a MAC macShaped
// reads.
func addrIdentity(kind, s string) string {
	switch kind {
	case KindIPv4:
		if len(s) < 7 || len(s) > 15 || strings.Count(s, ".") != 3 {
			return ""
		}
		parts := strings.Split(s, ".")
		if len(parts) != 4 || slices.ContainsFunc(parts, func(p string) bool {
			return len(p) < 1 || len(p) > 3 || strings.Trim(p, "0123456789") != ""
		}) {
			return ""
		}
		id := identity(KindIPv4, s)
		if a, err := netip.ParseAddr(id[len("ipv4:"):]); err != nil || !a.Is4() {
			return ""
		}
		return id
	case KindIPv6:
		if a, err := netip.ParseAddr(s); err == nil && a.Is6() && a.Zone() == "" {
			return "ipv6:" + a.String()
		}
	case KindMAC:
		if macShaped(s) {
			return identity(KindMAC, s)
		}
	}
	return ""
}

// addrSep reports whether c separates the groups of an address or MAC of
// kind: "." in an IPv4 address; ":" and "." (before an IPv4 tail) in an
// IPv6 one; ":", "-" and "." in a MAC.
func addrSep(kind string, c byte) bool {
	switch kind {
	case KindIPv4:
		return c == '.'
	case KindIPv6:
		return c == ':' || c == '.'
	case KindMAC:
		return c == ':' || c == '-' || c == '.'
	}
	return false
}

// addrGroup reports whether c may be in a group of an address or MAC of
// kind: a digit in an IPv4 address, a hex digit else.
func addrGroup(kind string, c byte) bool {
	if kind == KindIPv4 {
		return isDigit(c)
	}
	return isHex(c)
}

// addrJoins reports whether sep, an addrSep of kind between prev and next
// (0 at the text's edge), joins them into one run: "." between digits (in
// a MAC, hex digits); ":" between hex digits, or next to another ":"
// ("::"); "-" between hex digits.
func addrJoins(kind string, prev, sep, next byte) bool {
	if sep == ':' && (prev == ':' || next == ':') {
		return true
	}
	if sep == '.' && kind != KindMAC {
		return isDigit(prev) && isDigit(next)
	}
	return isHex(prev) && isHex(next)
}

// addrTokens returns where the text's address- or MAC-shaped runs of kind
// stand: each longest run of group characters (addrGroup) and separators
// that join them (addrJoins), so "fd12::5:1" is one run and "fd12::5"
// isn't in it. A run doesn't start or end inside a word: one that would
// (the "ac:02:1a:2b:3c:4d:5e" of "mac:02:1a:2b:3c:4d:5e") still stands,
// but isn't whole (addrRuns), so the addresses in it are copies.
func addrTokens(text, kind string) [][2]int {
	var out [][2]int
	at := func(i int) byte {
		if i < 0 || i >= len(text) {
			return 0
		}
		return text[i]
	}
	in := func(i int) bool {
		c := text[i]
		if addrGroup(kind, c) {
			return true
		}
		return addrSep(kind, c) && addrJoins(kind, at(i-1), c, at(i+1))
	}
	for i := 0; i < len(text); {
		if !in(i) {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && in(j) {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

// macShaped reports whether s is a MAC in one of the spellings macBytes
// reads: six groups of one or two hex digits split by ":", "-" or ".", or
// three of four split by ".".
func macShaped(s string) bool {
	return hexSplit(s, ":", 6, 1, 2) || hexSplit(s, "-", 6, 1, 2) || hexSplit(s, ".", 6, 1, 2) || hexSplit(s, ".", 3, 4, 4)
}

// hexSplit reports whether s is n groups of min to max hex digits split
// by sep.
func hexSplit(s, sep string, n, min, max int) bool {
	if len(s) < n*min+n-1 || len(s) > n*max+n-1 {
		return false
	}
	g := strings.Split(s, sep)
	return len(g) == n && !slices.ContainsFunc(g, func(x string) bool {
		if len(x) < min || len(x) > max {
			return true
		}
		for i := 0; i < len(x); i++ {
			if !isHex(x[i]) {
				return true
			}
		}
		return false
	})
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
