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
	// yangFileRevRe is what follows the @ of a YANG file name,
	// <module>@<revision>.yang (RFC 7950 5.2), which is not an email.
	yangFileRevRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}\.yang$`)
	emailRe       = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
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
		if documentationDomain(domain) || yangFileRevRe.MatchString(domain) {
			continue
		}
		out = append(out, hit{col: m[0], value: v, kind: KindEmail})
	}
	out = append(out, bareMACHits(line)...)
	out = append(out, dottedHostHits(line, out)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].col < out[j].col })
	return out
}

// macBareRe is a MAC written as 12 hex digits with no separators
// (3c22fb102030); bareMACHits decides which runs are one.
var macBareRe = regexp.MustCompile(`[0-9A-Fa-f]{12}`)

// uuidHeadRe is what comes before the last group of a UUID
// (550e8400-e29b-41d4-a716-), whose 12 hex digits are no MAC.
var uuidHeadRe = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-$`)

// bareMACHits finds the MACs of a line written as 12 bare hex digits
// (3c22fb102030, 3C22FB102030). The run must stand alone as a token: no
// letter, digit or "_" right before or after it, so it is no part of a
// longer hex or alphanumeric run (a hash, a serial, 0x3c22fb102030), and
// it is not a UUID's last group. It must hold a hex letter and a decimal
// digit, so a plain 12-digit number (a counter, a timestamp) and a word
// (deadbeefcafe) never match. The MACs the guard never flags (all zeros,
// multicast and broadcast, the documentation block) are left out.
func bareMACHits(line string) []hit {
	var out []hit
	for _, m := range macBareRe.FindAllStringIndex(line, -1) {
		s, e := m[0], m[1]
		if s > 0 && (isAlnum(line[s-1]) || line[s-1] == '_') {
			continue
		}
		if e < len(line) && (isAlnum(line[e]) || line[e] == '_') {
			continue
		}
		v := line[s:e]
		if !strings.ContainsAny(v, "0123456789") || !strings.ContainsAny(strings.ToLower(v), "abcdef") {
			continue
		}
		if uuidHeadRe.MatchString(line[:s]) {
			continue
		}
		if neverFlaggedMAC(macBytes(v)) {
			continue
		}
		out = append(out, hit{col: s, value: v, kind: KindMAC})
	}
	return out
}

// dottedHostRe is a candidate dotted host name in text: labels of letters,
// digits, inner "-" and "_" (_sip._tcp), joined by single dots.
var dottedHostRe = regexp.MustCompile(`[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?)+`)

// dottedHostHits finds the dotted host names of a line of text
// (core1.acme-cable.net, kind hostname). A candidate is a whole dotted
// token (nothing but a final "." of a sentence or a root after it, and no
// letter, digit, "-", "_" or "." before it) of three labels or more whose
// last label is letters only, 2 to 63 of them (TLD-like) and whose first
// label holds a letter; or of two labels (acme-cable.net, an operator's
// own domain) whose last is a domain's top-level domain (domainTLD) and
// no file extension (shortFileExts: notes.md, libv2lin.so). So a dotted version (7.0.3.I7, 16.12.04), an
// interface and its subinterface (Gi0/0.100, Bundle-Ether1.10), an OID and
// an address are no candidates. Left out: a name whose last label is a
// common file extension (fileExts: nxos.9.3.8.bin, image.SPA.bin), a
// documentation name (documentationDomain), a vendor's public host name
// (publicHosts: www.cisco.com), and a name inside an email or a value
// another rule found on the line (prior).
func dottedHostHits(line string, prior []hit) []hit {
	var out []hit
	for _, m := range dottedHostRe.FindAllStringIndex(line, -1) {
		s, e := m[0], m[1]
		if s > 0 && (isAlnum(line[s-1]) || strings.IndexByte("-_.", line[s-1]) >= 0) {
			continue
		}
		if e < len(line) && (isAlnum(line[e]) || line[e] == '-' || line[e] == '_') {
			continue
		}
		if e+1 < len(line) && line[e] == '.' && (isAlnum(line[e+1]) || line[e+1] == '-' || line[e+1] == '_') {
			continue
		}
		v := line[s:e]
		labels := strings.Split(v, ".")
		if len(labels) < 2 || !dottedHostName(labels) {
			continue
		}
		if last := strings.ToLower(labels[1]); len(labels) == 2 && (!domainTLD(last) || shortFileExts[last]) {
			continue
		}
		if documentationDomain(v) || publicHosts[strings.ToLower(v)] || within(s, len(v), prior) {
			continue
		}
		out = append(out, hit{col: s, value: v, kind: KindHostname})
	}
	return out
}

// publicHosts are vendors' public host names that devices print in their
// banners and version text (Cisco's "http://www.cisco.com/techsupport",
// the GPL notices' www.gnu.org), and their two-label domains (cisco.com,
// opensource.org): they name the vendor, not the network, and are left
// out of the dotted host name rule.
var publicHosts = map[string]bool{
	"www.cisco.com": true, "smartreceiver.cisco.com": true, "tools.cisco.com": true,
	"www.gnu.org": true, "www.opensource.org": true, "www.fsf.org": true,
	"www.juniper.net": true, "www.arista.com": true, "www.huawei.com": true,
	"www.extremenetworks.com": true, "www.al-enterprise.com": true, "www.arubanetworks.com": true,
	"www.paloaltonetworks.com": true, "www.fortinet.com": true, "www.nokia.com": true,
	"cisco.com": true, "gnu.org": true, "opensource.org": true, "fsf.org": true,
	"juniper.net": true, "arista.com": true, "huawei.com": true, "extremenetworks.com": true,
	"al-enterprise.com": true, "arubanetworks.com": true, "paloaltonetworks.com": true,
	"fortinet.com": true, "nokia.com": true,
}

// dottedHostName reports whether the labels of a dotted token read as a
// host name (see dottedHostHits): its last label is letters only, 2 to 63
// of them, and no file extension (fileExts); its first label holds a
// letter; no label is all digits (a version: VOSS8K.4.2.2.0.GA,
// x530-5.5.3-0.1.rel); it isn't hex groups shaped like a Cisco MAC
// (ffff.ffff.ffff, 01aa.aaaa.aaaa.aa); and either its last label is a
// known top-level domain or internal suffix (knownTLD: com, net, uk, zz,
// local, corp, ...) or another label holds a digit or "-" (nyc-dc-d01.ntc.lab),
// so a dotted key path (system.name.len, lxc.cgroup.devices.allow) isn't
// one.
func dottedHostName(labels []string) bool {
	last := labels[len(labels)-1]
	if len(last) < 2 || len(last) > 63 {
		return false
	}
	for i := 0; i < len(last); i++ {
		if c := last[i] | 0x20; c < 'a' || c > 'z' {
			return false
		}
	}
	lower := strings.ToLower(last)
	if fileExts[lower] {
		return false
	}
	if !strings.ContainsFunc(labels[0], isLetterRune) {
		return false
	}
	ciscoMAC := true
	for i, l := range labels {
		if allDigits(l) {
			return false
		}
		if !allHex(l) || (i < len(labels)-1 && len(l) != 4) {
			ciscoMAC = false
		}
	}
	if ciscoMAC {
		return false
	}
	if knownTLD(lower) {
		return true
	}
	for _, l := range labels[:len(labels)-1] {
		if strings.ContainsAny(l, "0123456789-") {
			return true
		}
	}
	return false
}

func isLetterRune(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// knownTLD reports whether a last label (lower case) is a known top-level
// domain or a suffix networks use inside: the ones the anonymizer keeps
// (keptTLDs: the generic ones, the country codes and the special-use
// names), the dashed host name rule's suffixes (domainSuffixes: local,
// lan, corp, internal, ...), zz (the fixtures' invented one) and
// moreTLDs.
func knownTLD(l string) bool {
	return publicTLD(l) || domainSuffixes[l] || internalSuffixes[l]
}

// publicTLD reports whether a last label (lower case) is a top-level
// domain of the public DNS (or zz, the fixtures' invented country code):
// the ones the anonymizer keeps (keptTLDs) and moreGTLDs.
func publicTLD(l string) bool {
	return keptTLDs[l] || moreGTLDs[l] || l == "zz"
}

// domainTLD reports whether a last label (lower case) makes a two-label
// token a domain (acme-cable.net, rob.se): a top-level domain the
// anonymizer keeps (keptTLDs: com, net, org, edu, gov, mil, int, arpa and
// the country codes), less the country codes that are English words or
// common abbreviations in variable names (keyWordTLDs: as, id, in, is,
// ...), or zz. A dotted variable path (interfaces.name, bgp.as,
// system.id, ver.dev) in a manifest's sensitive map or a template is no
// domain, so the word-like generic domains (moreGTLDs: name, dev, app,
// ...) aren't taken either.
func domainTLD(l string) bool {
	return l == "zz" || (keptTLDs[l] && !keyWordTLDs[l])
}

// keyWordTLDs are country codes that are English words or abbreviations
// common as the last part of a dotted variable path (bgp.as, system.id).
var keyWordTLDs = map[string]bool{
	"as": true, "at": true, "by": true, "do": true, "id": true, "in": true, "is": true,
	"it": true, "me": true, "my": true, "no": true, "so": true, "to": true, "us": true,
}

// moreGTLDs are common generic top-level domains beyond keptTLDs.
var moreGTLDs = map[string]bool{
	"info": true, "biz": true, "name": true, "pro": true, "cloud": true, "app": true, "dev": true,
	"online": true, "site": true, "tech": true, "network": true, "systems": true, "services": true,
}

// internalSuffixes are more last labels networks use inside, beyond
// domainSuffixes.
var internalSuffixes = map[string]bool{
	"mgmt": true, "lab": true, "priv": true, "private": true, "domain": true, "office": true,
}

// shortFileExts are file extensions that are also country-code top-level
// domains. A two-label name ending in one is a file (notes.md, setup.py,
// libv2lin.so, AR610-V300R021C00SPC200.cc), not a domain; a name of three
// labels or more ending in one is still a host name.
var shortFileExts = map[string]bool{"md": true, "py": true, "sh": true, "pl": true, "ps": true, "so": true, "cc": true, "rs": true}

// fileExts are file extensions: a dotted token ending in one is a file
// name, not a host name. Extensions that are also country-code top-level
// domains (sh, py, pl, so, md, ps, ...) are not listed: a host name under
// them would be missed.
var fileExts = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields(fileExtensions) {
		m[e] = true
	}
	return m
}()

// fileExtensions lists, space-separated, the last labels that make a
// dotted token a file name, not a host name, in the pattern layer's dotted
// host name rule.
const fileExtensions = "bak bat bin cab cer cfg cgi cnf conf config crt csr css csv dat db deb dll efi elf exe gif gz htm html img inf ini iso jar java jpeg jpg js json jsp key lic log lst mib old ova ovf pdf pem php pkg png pub rpm sig smu swi swix sys tar tcl tgz tmp txt vmdk xml xz yaml yang yml zip"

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

// dashedHits finds, in one file or folder name, the dashed forms of an
// address and a host name that the names cleanup rule (parser.CleanName)
// makes of their dotted forms, which the rest of the pattern layer looks
// for: 10.1.2.3 becomes 10-1-2-3 and rtr1.corp-lab.zz becomes
// rtr1-corp-lab-zz. It reports IPv6 addresses written with dashes
// (dashedIPv6Hits), unless skipAddr, and reads each run of letters, digits
// and dashes in the name as dash-separated labels, and reports:
//
//   - four labels in a row that are each 1 to 3 digits, 0 to 255, as an
//     IPv4 address, unless a label of 1 to 4 digits is right before them
//     (a longer run of numbers, such as a version, isn't an address) or
//     right after them, where a label of 0 to 32 (a prefix length) or four
//     more such labels (a mask) after them still make one an address. A
//     label of 5 digits or more next to them (a date, a serial) is a
//     separate token. Four such labels inside a dashed IPv6 address are
//     part of it. The addresses the guard never flags are left out, and
//     so are those whose first number is 0 (no host address starts with 0;
//     an interface path such as 0-0-0-10 does) and those that read as a
//     Junos interface (ge-1-0-0-0 is ge-1/0/0.0): right after an interface
//     type, the first number at most 15, and the run ending there. With
//     skipAddr (a name made from a software version: a parser's version
//     folder, a library's <platform>/versions/<v>.yaml) none is reported.
//   - three labels or more in a row (a window of the run) that look like a
//     dotted host name with its dots replaced, as a host name: no label of
//     the window is a command's verb (show, display), and either its last
//     label is a top-level domain no command or sample name ends in (com,
//     org, edu, gov, mil, arpa, intranet, localdomain), or its first label
//     is letters then digits (rtr1, sw01) and its last label is a common
//     domain suffix (com, net, local, internal, ...) or, with four labels or
//     more, a country code (ccTLDs, less common short words, and zz:
//     rtr1-corp-lab-zz). The longest window from the leftmost start is
//     reported, as it stands. A window that is a documentation domain with
//     its dots replaced (rtr1-example-com) is left out.
//
// See docs/PARSER_LIBRARY.md for how the rule was measured.
func dashedHits(name string, skipAddr bool) []hit {
	var out []hit
	var v6 []hit
	if !skipAddr {
		v6 = dashedIPv6Hits(name)
		out = append(out, v6...)
	}
	for _, m := range dashRunRe.FindAllStringIndex(name, -1) {
		run := name[m[0]:m[1]]
		labels := strings.Split(run, "-")
		// The byte offset of each label in name.
		offs := make([]int, len(labels))
		o := m[0]
		for i, l := range labels {
			offs[i] = o
			o += len(l) + 1
		}
		join := func(i, j int) string { return name[offs[i] : offs[j-1]+len(labels[j-1])] }
		for i := 0; !skipAddr && i+4 <= len(labels); i++ {
			if !dashedAddress(labels, i) {
				continue
			}
			v := join(i, i+4)
			a, ok := parseIPv4(strings.ReplaceAll(v, "-", "."))
			if !ok || neverFlaggedIPv4(a) {
				continue
			}
			if !within(offs[i], len(v), v6) {
				out = append(out, hit{col: offs[i], value: v, kind: KindIPv4})
			}
			i += 3
		}
		for i := 0; i+3 <= len(labels); i++ {
			for j := len(labels); j >= i+3; j-- {
				if !dashedHost(labels[i:j]) {
					continue
				}
				v := join(i, j)
				if documentationDomain(strings.ReplaceAll(v, "-", ".")) {
					continue
				}
				out = append(out, hit{col: offs[i], value: v, kind: KindHostname})
				i = j - 1
				break
			}
		}
	}
	return out
}

// dashedIPv6Hits finds, in one file or folder name, IPv6 addresses written
// with dashes for colons (dashedHits, with skipAddr false). It reads each
// run of letters, digits and dashes as dash-separated groups and takes each
// stretch of groups of 1 to 4 hex digits (an empty group is a "--", the
// "::" of a compressed address). A stretch is an address when it is:
//
//   - compressed, with one "--": it parses as an IPv6 address, has two
//     groups or more, and one of them is 3 or 4 characters with a decimal
//     digit (2001-db8--1, 2600--1-0; not cafe--babe or a1--b2);
//   - full: eight groups, one with a decimal digit
//     (fd12-3456-789a-1-0-0-0-5); in a stretch of nine or more, the
//     first window of eight from an allocated first group
//     (allocatedFirstGroup), else the first window of eight
//     (2600-1700-ab12-cd34-ef56-1234-5678-9abc-64);
//   - a compressed address whose "::" the names cleanup rule collapsed into
//     one dash: four to seven groups to the stretch's end, from a first
//     group in allocated or unique-local space (allocatedFirstGroup: 2001,
//     2003, 24xx, 26xx, 28xx, 2axx, 2cxx, fcxx, fdxx), with a hex letter
//     among them (show-ipv6-neighbor-2600-1700-ab-5; not 2026-12-03-1405,
//     show-ver-2024-12-03-a, 3850-01-02-ab or 2600-1700-12-34).
//
// The addresses the guard never flags are left out; for a collapsed one,
// the range is judged with the "::" at its end.
func dashedIPv6Hits(name string) []hit {
	var out []hit
	for _, m := range anyDashRunRe.FindAllStringIndex(name, -1) {
		run := name[m[0]:m[1]]
		labels := strings.Split(run, "-")
		offs := make([]int, len(labels))
		o := m[0]
		for i, l := range labels {
			offs[i] = o
			o += len(l) + 1
		}
		hexLabel := func(l string) bool {
			if l == "" || len(l) > 4 {
				return false
			}
			for i := 0; i < len(l); i++ {
				if !isHex(l[i]) {
					return false
				}
			}
			return true
		}
		for i := 0; i < len(labels); {
			if !hexLabel(labels[i]) && labels[i] != "" {
				i++
				continue
			}
			j := i
			for j < len(labels) && (labels[j] == "" || hexLabel(labels[j])) {
				j++
			}
			if h, ok := dashedIPv6In(name, labels[i:j], offs[i:j]); ok {
				out = append(out, h)
			}
			i = j
		}
	}
	return out
}

// within reports whether the span of n bytes at col lies inside one of
// hits' values.
func within(col, n int, hits []hit) bool {
	for _, h := range hits {
		if col >= h.col && col+n <= h.col+len(h.value) {
			return true
		}
	}
	return false
}

// anyDashRunRe is a run of letters, digits and dashes.
var anyDashRunRe = regexp.MustCompile(`[A-Za-z0-9-]+`)

// dashedIPv6In returns the dashed IPv6 address in a stretch of labels of
// a name (each one 1 to 4 hex digits or empty), at offs (see
// dashedIPv6Hits).
func dashedIPv6In(name string, labels []string, offs []int) (hit, bool) {
	// Empty labels at the stretch's ends are dashes between it and a word
	// ("run--1"), unless they make the address's "::" ("2600-1700--").
	lo, hi := 0, len(labels)
	for lo < hi && labels[lo] == "" {
		lo++
	}
	for hi > lo && labels[hi-1] == "" {
		hi--
	}
	if lo == hi {
		return hit{}, false
	}
	value := func(a, b int) string { return name[offs[a] : offs[b-1]+len(labels[b-1])] }
	groups := labels[lo:hi]
	gap := false
	for _, l := range groups {
		gap = gap || l == ""
	}
	if !gap && hi < len(labels) && hi+2 == len(labels) && labels[hi] == "" && labels[hi+1] == "" {
		// A trailing "--" (the stretch ends "2600-1700--").
		gap = true
		groups = append(append([]string(nil), groups...), "", "")
		hi = len(labels)
	}
	if gap {
		v := strings.Join(groups, ":")
		// A "::" at either end is three labels joined ("::1" is ["","","1"]).
		v = strings.ReplaceAll(v, ":::", "::")
		a, err := netip.ParseAddr(v)
		if err != nil || !a.Is6() || a.Is4In6() {
			return hit{}, false
		}
		n, digit := 0, false
		for _, l := range groups {
			if l == "" {
				continue
			}
			n++
			if len(l) >= 3 && strings.ContainsAny(l, "0123456789") {
				digit = true
			}
		}
		if n < 2 || !digit || !reportableIPv6(v) {
			return hit{}, false
		}
		end := hi
		for end > lo && labels[end-1] == "" {
			end--
		}
		h := hit{col: offs[lo], value: value(lo, end), kind: KindIPv6}
		if end < hi {
			// Take the trailing "--" into the value.
			h.value = name[offs[lo] : offs[hi-1]+len(labels[hi-1])]
		}
		return h, true
	}
	if len(groups) >= 8 {
		// A full address: the stretch's eight groups, or, in a longer
		// stretch ("…-9abc-64", "be-2600-…"), the first window of eight
		// from an allocated first group, else the first window of eight.
		full := func(i int) bool {
			w := groups[i : i+8]
			return fullIPv6Groups(w) && reportableIPv6(strings.Join(w, ":"))
		}
		at := -1
		for i := 0; i+8 <= len(groups) && at < 0; i++ {
			if allocatedFirstGroup(groups[i]) && full(i) {
				at = i
			}
		}
		for i := 0; i+8 <= len(groups) && at < 0; i++ {
			if full(i) {
				at = i
			}
		}
		if at >= 0 {
			return hit{col: offs[lo+at], value: value(lo+at, lo+at+8), kind: KindIPv6}, true
		}
		if len(groups) == 8 {
			return hit{}, false
		}
	}
	for i := 0; i < len(groups); i++ {
		n := len(groups) - i
		if n < 4 || n > 7 {
			continue
		}
		if !allocatedFirstGroup(groups[i]) {
			continue
		}
		if !strings.ContainsAny(strings.ToLower(strings.Join(groups[i:], "")), "abcdef") {
			continue
		}
		if !reportableIPv6(strings.Join(groups[i:], ":") + "::") {
			continue
		}
		return hit{col: offs[lo+i], value: value(lo+i, hi), kind: KindIPv6}, true
	}
	return hit{}, false
}

// allocatedFirstGroup reports whether a dashed group is a first group of
// the space the registries allocate addresses from (2001, 2003, 24xx,
// 26xx, 28xx, 2axx, 2cxx) or of unique-local addresses (fcxx, fdxx): the
// only first groups a collapsed "::" is read from, so a date
// (2024-12-03-a) or a model number (3850-01-02-ab) isn't an address.
func allocatedFirstGroup(g string) bool {
	g = strings.ToLower(g)
	if len(g) != 4 || !isHex(g[2]) || !isHex(g[3]) {
		return false
	}
	switch g[:2] {
	case "24", "26", "28", "2a", "2c", "fc", "fd":
		return true
	case "20":
		return g == "2001" || g == "2003"
	}
	return false
}

// fullIPv6Groups reports whether eight dashed groups are plausibly a full
// IPv6 address: one holds a decimal digit, and one holds a hex letter or
// two are 4 characters long, so an IPv4 address with its mask
// (10-1-2-3-255-255-255-0) or a date and time isn't one.
func fullIPv6Groups(groups []string) bool {
	all := strings.ToLower(strings.Join(groups, ""))
	if !strings.ContainsAny(all, "0123456789") {
		return false
	}
	four := 0
	for _, g := range groups {
		if len(g) == 4 {
			four++
		}
	}
	return strings.ContainsAny(all, "abcdef") || four >= 2
}

// dashedAddress reports whether labels[i:i+4] are a dashed IPv4 address in
// their run (see dashedHits); the caller checks the address itself.
func dashedAddress(labels []string, i int) bool {
	if !octets(labels[i : i+4]) {
		return false
	}
	if labels[i][0] == '0' && strings.Trim(labels[i], "0") == "" {
		return false
	}
	if i > 0 && allDigits(labels[i-1]) && len(labels[i-1]) < 5 {
		return false
	}
	end := i+4 == len(labels)
	if !end && allDigits(labels[i+4]) && len(labels[i+4]) < 5 {
		n, _ := strconv.Atoi(labels[i+4])
		mask := i+8 <= len(labels) && octets(labels[i+4:i+8])
		if n > 32 && !mask {
			return false
		}
	}
	if i > 0 && junosIfTypes[strings.ToLower(labels[i-1])] && end {
		if n, _ := strconv.Atoi(labels[i]); n <= 15 {
			return false
		}
	}
	return true
}

// dashRunRe is a run of labels joined by single dashes.
var dashRunRe = regexp.MustCompile(`[A-Za-z0-9]+(?:-[A-Za-z0-9]+)+`)

// hostLabelRe is a device-style first label: letters, then a digit, then
// anything (rtr1, sw01, cmts01a).
var hostLabelRe = regexp.MustCompile(`^[A-Za-z]+[0-9][A-Za-z0-9]*$`)

// dashedHost reports whether labels (three or more, a window of a run)
// look like a dotted host name with its dots replaced by dashes (see
// dashedHits).
func dashedHost(labels []string) bool {
	if len(labels) < 3 {
		return false
	}
	for _, l := range labels {
		if commandVerbs[strings.ToLower(l)] {
			return false
		}
	}
	last := strings.ToLower(labels[len(labels)-1])
	if tldOnly[last] {
		return true
	}
	if !hostLabelRe.MatchString(labels[0]) {
		return false
	}
	return domainSuffixes[last] || (len(labels) >= 4 && countryCode(last))
}

// countryCode reports whether s (lower case) is a two-letter country-code
// top-level domain that isn't also a common short word in a command or
// sample name (ok, up, be, ge, in, is, ...), or zz, the test fixtures'.
func countryCode(s string) bool {
	if s == "zz" {
		return true
	}
	if len(s) != 2 || shortWords[s] {
		return false
	}
	return strings.Contains(ccTLDs, " "+s+" ")
}

// ccTLDs are the two-letter country-code top-level domains.
const ccTLDs = " ac ad ae af ag ai al am ao aq ar as at au aw ax az ba bb bd be bf bg bh bi bj bm bn bo br bs bt bw by bz ca cc cd cf cg ch ci ck cl cm cn co cr cu cv cw cx cy cz de dj dk dm do dz ec ee eg er es et eu fi fj fk fm fo fr ga gd ge gf gg gh gi gl gm gn gp gq gr gs gt gu gw gy hk hm hn hr ht hu id ie il im in io iq ir is it je jm jo jp ke kg kh ki km kn kp kr kw ky kz la lb lc li lk lr ls lt lu lv ly ma mc md me mg mh mk ml mm mn mo mp mq mr ms mt mu mv mw mx my mz na nc ne nf ng ni nl no np nr nu nz om pa pe pf pg ph pk pl pm pn pr ps pt pw py qa re ro rs ru rw sa sb sc sd se sg sh si sk sl sm sn so sr ss st sv sx sy sz tc td tf tg th tj tk tl tm tn to tr tt tv tw tz ua ug uk us uy uz va vc ve vg vi vn vu wf ws ye yt za zm zw "

// shortWords are country codes that are also common words or abbreviations
// in command and sample names: interface types (ae, be, et, ge, gr, so,
// ...), protocols and units, and English words.
var shortWords = map[string]bool{
	"ac": true, "ae": true, "am": true, "as": true, "at": true, "be": true, "bd": true, "br": true, "by": true,
	"ca": true, "cc": true, "ch": true, "cr": true, "do": true, "ec": true, "es": true, "et": true, "ge": true,
	"gr": true, "id": true, "in": true, "io": true, "is": true, "it": true, "lb": true, "lc": true, "ls": true,
	"lt": true, "ma": true, "mc": true, "md": true, "me": true, "mm": true, "mp": true, "ms": true, "mt": true,
	"my": true, "no": true, "pa": true, "pe": true, "pm": true, "pr": true, "ps": true, "pt": true, "re": true,
	"rs": true, "sa": true, "sc": true, "se": true, "sh": true, "si": true, "sm": true, "so": true, "st": true,
	"sv": true, "tc": true, "td": true, "tm": true, "to": true, "tr": true, "tt": true, "tv": true, "us": true,
	"vc": true, "ve": true, "vi": true, "vn": true,
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// octets reports whether each label is 1 to 3 digits, 0 to 255.
func octets(labels []string) bool {
	for _, l := range labels {
		if len(l) > 3 || !allDigits(l) {
			return false
		}
		if n, _ := strconv.Atoi(l); n > 255 {
			return false
		}
	}
	return true
}

var (
	// tldOnly are last labels that mark a dashed host name on their own.
	tldOnly = map[string]bool{"com": true, "org": true, "edu": true, "gov": true, "mil": true, "arpa": true, "intranet": true, "localdomain": true}
	// domainSuffixes are last labels that mark one after a device-style
	// first label.
	domainSuffixes = map[string]bool{"com": true, "net": true, "org": true, "edu": true, "gov": true, "mil": true, "int": true, "arpa": true, "local": true, "lan": true, "corp": true, "home": true, "internal": true, "intranet": true, "localdomain": true}
	// commandVerbs are labels that make a run a command, not a host name
	// (v2-show-ip-int-br).
	commandVerbs = map[string]bool{"show": true, "sh": true, "display": true, "disp": true, "get": true}
	// junosIfTypes are Junos interface types written type-fpc/pic/port.unit.
	// Types that are also common words or roles (pe, at, so) are left out:
	// pe-10-1-2-3 is more likely a provider edge's address.
	junosIfTypes = map[string]bool{"ge": true, "xe": true, "et": true, "fe": true, "lt": true, "gr": true, "mt": true, "vt": true, "pd": true, "ms": true, "sp": true, "rlsq": true}
)
