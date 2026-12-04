package guard

import (
	"net/netip"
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
	// addrs is, per address or MAC kind, where the text's tokens of that
	// kind stand by identity (addrIndex); built on first use.
	addrs map[string]map[string][][2]int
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
// address- or MAC-shaped tokens of its kind (addrTokens) are compared with
// it by identity. A match of an address or MAC glued to more groups
// (addrGlued: "fd12::5:1", "10.0.3.77.5") is part of another address, not
// a copy.
func (ct *copyText) copySpansIn(v FoundValue, within func(at int) (string, int)) [][2]int {
	var out [][2]int
	keep := func(m [2]int) bool {
		text, base := ct.text, 0
		if within != nil {
			text, base = within(m[0])
		}
		s, e := m[0]-base, m[1]-base
		return e <= len(text) && keptCopy(text, s, e, v) && !addrGlued(v.Kind, text, s, e)
	}
	for _, m := range ct.matches(v.Value) {
		if keep(m) {
			out = append(out, m)
		}
	}
	id := addrIdentity(v.Kind, v.Value)
	if id == "" {
		return out
	}
	added := false
	for _, m := range ct.addrIndex(v.Kind)[id] {
		if !slices.Contains(out, m) && keep(m) {
			out = append(out, m)
			added = true
		}
	}
	if added {
		slices.SortFunc(out, func(a, b [2]int) int { return a[0] - b[0] })
	}
	return out
}

// addrIndex returns, for kind (an address or MAC kind), where each value
// the text's tokens of that kind (addrTokens) stand, by identity; it is
// built once per kind.
func (ct *copyText) addrIndex(kind string) map[string][][2]int {
	if x, ok := ct.addrs[kind]; ok {
		return x
	}
	x := map[string][][2]int{}
	for _, m := range addrTokens(ct.text, kind) {
		if id := addrIdentity(kind, ct.text[m[0]:m[1]]); id != "" {
			x[id] = append(x[id], m)
		}
	}
	if ct.addrs == nil {
		ct.addrs = map[string]map[string][][2]int{}
	}
	ct.addrs[kind] = x
	return x
}

// addrIdentity returns the identity of s as an address or MAC of kind (the
// anonymizer's identity, so every spelling of one value has the same),
// or "" when s isn't one: an IPv4 address of four decimal octets of one
// to three digits each, an IPv6 address without a zone, a MAC macShaped
// reads.
func addrIdentity(kind, s string) string {
	switch kind {
	case KindIPv4:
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
// (0 at the text's edge), joins them into one address or MAC: "." between
// digits (in a MAC, hex digits); ":" between hex digits, or next to
// another ":" ("::"); "-" between hex digits.
func addrJoins(kind string, prev, sep, next byte) bool {
	if sep == ':' && (prev == ':' || next == ':') {
		return true
	}
	if sep == '.' && kind != KindMAC {
		return isDigit(prev) && isDigit(next)
	}
	return isHex(prev) && isHex(next)
}

// addrTokens returns where the text's address- or MAC-shaped tokens of
// kind stand: each longest run of group characters (addrGroup) and
// separators that join them (addrJoins), so "fd12::5:1" is one token and
// "fd12::5" isn't in it.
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

// addrGlued reports whether text[s:e], a match of a value of kind (an
// address or MAC kind), is glued to more groups of an address or MAC, so
// it is part of a longer one ("fd12::5" in "fd12::5:1" or
// "2001:db8:fd12::5", "10.0.3.77" in "10.0.3.77.5"): a separator at
// either side that joins it to its neighbour (addrJoins), or a value that
// starts or ends with a separator ("::1", "fd12::") next to a group
// character. Other kinds are never glued this way.
func addrGlued(kind, text string, s, e int) bool {
	if kind != KindIPv4 && kind != KindIPv6 && kind != KindMAC || s >= e {
		return false
	}
	at := func(i int) byte {
		if i < 0 || i >= len(text) {
			return 0
		}
		return text[i]
	}
	if c := at(s - 1); addrSep(kind, c) && addrJoins(kind, at(s-2), c, text[s]) {
		return true
	}
	if c := at(e); addrSep(kind, c) && addrJoins(kind, text[e-1], c, at(e+1)) {
		return true
	}
	if addrSep(kind, text[s]) && addrGroup(kind, at(s-1)) {
		return true
	}
	return addrSep(kind, text[e-1]) && addrGroup(kind, at(e))
}

// macShaped reports whether s is a MAC in one of the spellings macBytes
// reads: six groups of one or two hex digits split by ":" or "-", or three
// of four split by ".".
func macShaped(s string) bool {
	hex := func(g string, min, max int) bool {
		if len(g) < min || len(g) > max {
			return false
		}
		for _, c := range g {
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
		return true
	}
	for _, sep := range []string{":", "-"} {
		if g := strings.Split(s, sep); len(g) == 6 && !slices.ContainsFunc(g, func(x string) bool { return !hex(x, 1, 2) }) {
			return true
		}
	}
	g := strings.Split(s, ".")
	return len(g) == 3 && !slices.ContainsFunc(g, func(x string) bool { return !hex(x, 4, 4) })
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
