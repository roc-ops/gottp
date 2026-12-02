package guard

import (
	"encoding/binary"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// hit is one value found in a line of text: its 0-based byte offset in the
// line, the value and its kind. rule names the secret-line rule that found
// a secret.
type hit struct {
	col   int
	value string
	kind  string
	rule  string
	end   int // a whole-match secret's end, while secretHits runs
}

var (
	ipv4Re = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	// ipv6Re finds candidates; netip decides what is an address.
	// Up to 8 colon-terminated groups: 1:2:3:4:5:6:7:: and ::2:3:4:5:6:7:8.
	ipv6Re = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,8}(?:[0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9A-Fa-f]{1,4})?`)
	// macColonRe takes one-digit groups too, as net-snmp writes them
	// (0:1a:2b:3c:4d:5e).
	macColonRe  = regexp.MustCompile(`[0-9A-Fa-f]{1,2}(?::[0-9A-Fa-f]{1,2}){5}`)
	macDashRe   = regexp.MustCompile(`[0-9A-Fa-f]{2}(?:-[0-9A-Fa-f]{2}){5}`)
	macDottedRe = regexp.MustCompile(`[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}`)
	// macHuaweiRe is Huawei's notation (00e0-fc12-3456). It is found only
	// where it stands on its own: inside a longer run of dashed hex groups
	// it is most likely part of a UUID.
	macHuaweiRe = regexp.MustCompile(`[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}`)
	emailRe     = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
)

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// patternHits finds the addresses and emails in one line of text. Values the
// guard never flags (documentation ranges, loopback, unspecified, masks and
// wildcard masks, link-local, multicast) are left out, but only when the
// candidate stands on its own.
//
// A candidate the regex finds but that isn't an address where it stands
// (glued to more hex digits, or followed by another group) doesn't hide one
// inside it: each later window inside it is tried, so "ID:2600::1" yields
// 2600::1. When no window gives a value the guard reports (none is an
// address, or each one is in a range the guard never flags), the original
// candidate is reported as it is, so "Tu0/64:ff9b::a01:203" can't hide
// behind the multicast-looking ff9b::a01:203. An IPv6 candidate ending in
// ":" is also tried without it ("2600::1:").
func patternHits(line string) []hit {
	var out []hit
	var v6spans [][2]int
	for pos := 0; pos < len(line); {
		m := ipv6Re.FindStringIndex(line[pos:])
		if m == nil {
			break
		}
		s, e := pos+m[0], pos+m[1]
		if wordGlued(line, s, e) {
			pos = s + 1
			continue
		}
		if v, ok := ipv6At(line, s, e); ok {
			pos = s + len(v)
			v6spans = append(v6spans, [2]int{s, s + len(v)})
			if reportableIPv6(v) {
				out = append(out, hit{col: s, value: v, kind: KindIPv6})
			}
			continue
		}
		pos = e
		found := false
		for t := s + 1; t < e; t++ {
			mm := ipv6Re.FindStringIndex(line[t:])
			if mm == nil || t+mm[0] >= e {
				break
			}
			t += mm[0]
			v, ok := ipv6At(line, t, t+mm[1]-mm[0])
			if ok && reportableIPv6(v) {
				out = append(out, hit{col: t, value: v, kind: KindIPv6})
				v6spans = append(v6spans, [2]int{t, t + len(v)})
				pos, found = t+len(v), true
				break
			}
		}
		if !found {
			if v, ok := ipv6Value(line[s:e]); ok && hexGroups(v) >= 2 {
				out = append(out, hit{col: s, value: v, kind: KindIPv6})
				v6spans = append(v6spans, [2]int{s, s + len(v)})
			}
		}
	}
	inV6 := func(s int) bool {
		for _, sp := range v6spans {
			if s >= sp[0] && s < sp[1] {
				return true
			}
		}
		return false
	}
	for _, m := range ipv4Re.FindAllStringIndex(line, -1) {
		s, e := m[0], m[1]
		if inV6(s) {
			continue
		}
		if s > 0 && (isDigit(line[s-1]) || line[s-1] == '.') {
			continue
		}
		if e < len(line) && (isDigit(line[e]) || (line[e] == '.' && e+1 < len(line) && isDigit(line[e+1]))) {
			continue
		}
		a, ok := parseIPv4(line[s:e])
		if !ok || neverFlaggedIPv4(a) {
			continue
		}
		out = append(out, hit{col: s, value: line[s:e], kind: KindIPv4})
	}
	for _, mr := range []struct {
		re        *regexp.Regexp
		sep       byte
		aloneOnly bool
	}{{macColonRe, ':', false}, {macDashRe, '-', false}, {macDottedRe, '.', false}, {macHuaweiRe, '-', true}} {
		// alone reports whether the candidate line[s:e] stands on its own:
		// not glued to more hex, nor followed by another group.
		alone := func(s, e int) bool {
			return !(s > 0 && isHex(line[s-1])) &&
				!(e < len(line) && (isHex(line[e]) || (line[e] == mr.sep && e+1 < len(line) && isHex(line[e+1]))))
		}
		for pos := 0; pos < len(line); {
			m := mr.re.FindStringIndex(line[pos:])
			if m == nil {
				break
			}
			s, e := pos+m[0], pos+m[1]
			if inV6(s) {
				pos = s + 1
				continue
			}
			if alone(s, e) {
				pos = e
				if v := line[s:e]; !neverFlaggedMAC(macBytes(v)) {
					out = append(out, hit{col: s, value: v, kind: KindMAC})
				}
				continue
			}
			if mr.aloneOnly {
				pos = s + 1
				continue
			}
			// Glued: a MAC may start inside it ("be:02:00:00:aa:bb:cc").
			pos = e
			found := false
			for t := s + 1; t < e; t++ {
				mm := mr.re.FindStringIndex(line[t:])
				if mm == nil || t+mm[0] >= e {
					break
				}
				t += mm[0]
				te := t + mm[1] - mm[0]
				if !inV6(t) && alone(t, te) && !neverFlaggedMAC(macBytes(line[t:te])) {
					out = append(out, hit{col: t, value: line[t:te], kind: KindMAC})
					pos, found = te, true
					break
				}
			}
			if !found {
				out = append(out, hit{col: s, value: line[s:e], kind: KindMAC})
			}
		}
	}
	for _, m := range emailRe.FindAllStringIndex(line, -1) {
		v := line[m[0]:m[1]]
		_, domain, _ := strings.Cut(v, "@")
		if documentationDomain(domain) {
			continue
		}
		out = append(out, hit{col: m[0], value: v, kind: KindEmail})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].col < out[j].col })
	return out
}

// wordGlued reports whether the IPv6 candidate line[s:e] starts inside a
// word: after a letter that isn't a hex digit, with a first group shorter
// than four digits ("v6" of "ipv6:2600::1", "d" of "std::string"). Such a
// start is no candidate at all; the search goes on from the next byte.
func wordGlued(line string, s, e int) bool {
	if s == 0 || isHex(line[s-1]) || !isAlnum(line[s-1]) || isDigit(line[s-1]) {
		return false
	}
	g, _, _ := strings.Cut(line[s:e], ":")
	return len(g) < 4
}

// hexGroups counts an IPv6 address's groups that hold digits.
func hexGroups(v string) int {
	n := 0
	for _, g := range strings.Split(v, ":") {
		if g != "" {
			n++
		}
	}
	return n
}

// reportableIPv6 reports whether v, an IPv6 address, is one the guard
// flags where it stands on its own.
func reportableIPv6(v string) bool {
	a, err := netip.ParseAddr(v)
	if err != nil {
		return false
	}
	if a.Is4In6() {
		return !neverFlaggedIPv4(a.Unmap())
	}
	return !neverFlaggedIPv6(a)
}

// ipv6Value returns the candidate, or the candidate without a trailing ":",
// when it is an IPv6 address.
func ipv6Value(c string) (string, bool) {
	for _, v := range []string{c, strings.TrimSuffix(c, ":")} {
		if a, err := netip.ParseAddr(v); err == nil && a.Is6() && a.Zone() == "" {
			return v, true
		}
	}
	return "", false
}

// ipv6At returns the IPv6 address the candidate line[s:e] is, or the
// candidate without a trailing ":", when it parses and stands apart: not
// glued to a hex digit or "." before it, nor to a hex digit, ":" or a "."
// and digit after it. Another letter may touch it ("ip2600::1",
// "2600::1via"). A ":" before it is allowed ("ipv6:2600::1"), but a short
// decimal group right after "/" is a port, not the address's start
// ("Gi0/0:2600::1" is 2600::1).
func ipv6At(line string, s, e int) (string, bool) {
	if s > 0 && (isHex(line[s-1]) || line[s-1] == '.') {
		return "", false
	}
	if s > 0 && line[s-1] == '/' {
		g, _, _ := strings.Cut(line[s:e], ":")
		if len(g) > 0 && len(g) <= 2 && isDigit(g[0]) && (len(g) == 1 || isDigit(g[1])) {
			return "", false
		}
	}
	for _, end := range []int{e, e - 1} {
		if end < e && line[end] != ':' {
			break
		}
		if end < len(line) && (isHex(line[end]) || (end == e && line[end] == ':') || (line[end] == '.' && end+1 < len(line) && isDigit(line[end+1]))) {
			continue
		}
		v := line[s:end]
		if a, err := netip.ParseAddr(v); err == nil && a.Is6() && a.Zone() == "" {
			return v, true
		}
	}
	return "", false
}

// parseIPv4 reads a dotted quad, allowing leading zeros (read as decimal,
// as Netconan does).
func parseIPv4(s string) (netip.Addr, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n > 255 || p == "" {
			return netip.Addr{}, false
		}
		b[i] = byte(n)
	}
	return netip.AddrFrom4(b), true
}

var (
	v4Never = []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"),    // RFC 5737 TEST-NET-1
		netip.MustParsePrefix("198.51.100.0/24"), // RFC 5737 TEST-NET-2
		netip.MustParsePrefix("203.0.113.0/24"),  // RFC 5737 TEST-NET-3
		netip.MustParsePrefix("127.0.0.0/8"),     // loopback
		netip.MustParsePrefix("169.254.0.0/16"),  // link-local
		netip.MustParsePrefix("224.0.0.0/4"),     // multicast
	}
	v6Never = []netip.Prefix{
		netip.MustParsePrefix("2001:db8::/32"), // RFC 3849 documentation
		netip.MustParsePrefix("3fff::/20"),     // RFC 9637 documentation
		netip.MustParsePrefix("fe80::/10"),     // link-local
		netip.MustParsePrefix("ff00::/8"),      // multicast
	}
)

// neverFlaggedIPv4 reports whether a is an IPv4 address the guard never
// flags: a documentation range, loopback, link-local, multicast, or a mask
// or wildcard mask (at most one change between 1 and 0 bits, which covers
// 0.0.0.0 and 255.255.255.255).
func neverFlaggedIPv4(a netip.Addr) bool {
	for _, p := range v4Never {
		if p.Contains(a) {
			return true
		}
	}
	b := a.As4()
	n := binary.BigEndian.Uint32(b[:])
	inv := ^n
	return inv&(inv+1) == 0 || n&(n+1) == 0
}

// neverFlaggedIPv6 reports whether a is an IPv6 address the guard never
// flags: unspecified (::), loopback (::1), a documentation range,
// link-local or multicast.
func neverFlaggedIPv6(a netip.Addr) bool {
	if a.IsUnspecified() || a.IsLoopback() {
		return true
	}
	a = a.WithZone("")
	for _, p := range v6Never {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// macBytes reads the six bytes of a MAC in any of its notations: six
// groups of one or two digits, or three groups of four.
func macBytes(s string) [6]byte {
	groups := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' || r == '.' })
	var hex string
	for _, g := range groups {
		if len(groups) == 6 && len(g) == 1 {
			g = "0" + g
		}
		hex += g
	}
	var b [6]byte
	for i := range b {
		if 2*i+2 > len(hex) {
			break
		}
		v, _ := strconv.ParseUint(hex[2*i:2*i+2], 16, 8)
		b[i] = byte(v)
	}
	return b
}

// neverFlaggedMAC reports whether a MAC is one the guard never flags: all
// zeros (unspecified), multicast and broadcast (the I/G bit set), or the
// RFC 9542 documentation unicast block 00-00-5E-00-53-00 to FF.
func neverFlaggedMAC(b [6]byte) bool {
	if b == [6]byte{} {
		return true
	}
	if b[0]&1 == 1 {
		return true
	}
	return b[0] == 0x00 && b[1] == 0x00 && b[2] == 0x5e && b[3] == 0x00 && b[4] == 0x53
}

// documentationDomain reports whether a domain is reserved for
// documentation and testing (RFC 2606, RFC 6761): example.com, example.net,
// example.org and their subdomains, and anything under .example, .test,
// .invalid or .localhost.
func documentationDomain(d string) bool {
	d = strings.TrimSuffix(strings.ToLower(d), ".")
	for _, base := range []string{"example.com", "example.net", "example.org"} {
		if d == base || strings.HasSuffix(d, "."+base) {
			return true
		}
	}
	for _, tld := range []string{"example", "test", "invalid", "localhost"} {
		if d == tld || strings.HasSuffix(d, "."+tld) {
			return true
		}
	}
	return false
}

// documentationASN reports whether an AS number is reserved for
// documentation (RFC 5398): 64496-64511 and 65536-65551.
func documentationASN(n uint64) bool {
	return (n >= 64496 && n <= 64511) || (n >= 65536 && n <= 65551)
}
