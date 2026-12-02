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
}

var (
	ipv4Re = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	// ipv6Re finds candidates; netip decides what is an address.
	ipv6Re      = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,7}(?:[0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9A-Fa-f]{1,4})?`)
	macColonRe  = regexp.MustCompile(`[0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5}`)
	macDashRe   = regexp.MustCompile(`[0-9A-Fa-f]{2}(?:-[0-9A-Fa-f]{2}){5}`)
	macDottedRe = regexp.MustCompile(`[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}`)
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
// wildcard masks, link-local, multicast) are left out.
func patternHits(line string) []hit {
	var out []hit
	var v6spans [][2]int
	for _, m := range ipv6Re.FindAllStringIndex(line, -1) {
		s, e := m[0], m[1]
		if s > 0 && (isAlnum(line[s-1]) || line[s-1] == ':' || line[s-1] == '.') {
			continue
		}
		if e < len(line) && (isAlnum(line[e]) || line[e] == ':' || (line[e] == '.' && e+1 < len(line) && isDigit(line[e+1]))) {
			continue
		}
		v := line[s:e]
		a, err := netip.ParseAddr(v)
		if err != nil || !a.Is6() {
			continue
		}
		v6spans = append(v6spans, [2]int{s, e})
		if a.Is4In6() {
			if neverFlaggedIPv4(a.Unmap()) {
				continue
			}
		} else if neverFlaggedIPv6(a) {
			continue
		}
		out = append(out, hit{col: s, value: v, kind: KindIPv6})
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
	for _, re := range []*regexp.Regexp{macColonRe, macDashRe, macDottedRe} {
		for _, m := range re.FindAllStringIndex(line, -1) {
			s, e := m[0], m[1]
			sep := line[s+2]
			if re == macDottedRe {
				sep = '.'
			}
			if s > 0 && (isHex(line[s-1]) || line[s-1] == sep) {
				continue
			}
			if e < len(line) && (isHex(line[e]) || (line[e] == sep && e+1 < len(line) && isHex(line[e+1]))) {
				continue
			}
			if inV6(s) {
				continue
			}
			v := line[s:e]
			if neverFlaggedMAC(macBytes(v)) {
				continue
			}
			out = append(out, hit{col: s, value: v, kind: KindMAC})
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

// macBytes reads the six bytes of a MAC in any of the three notations.
func macBytes(s string) [6]byte {
	var hex []byte
	for i := 0; i < len(s); i++ {
		if isHex(s[i]) {
			hex = append(hex, s[i])
		}
	}
	var b [6]byte
	for i := range b {
		v, _ := strconv.ParseUint(string(hex[2*i:2*i+2]), 16, 8)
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
