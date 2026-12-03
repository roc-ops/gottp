package guard

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AnonymizerRulesVersion is the version of the rules the anonymizer makes
// fakes by. Each anonymized sample records it. A later version may make
// other fakes from the same key; it never re-anonymizes a sample.
const AnonymizerRulesVersion = 1

// Anonymizer makes fake values from one library's key: every fake is
// derived from the value by a keyed HMAC-SHA-256, so the same value always
// gives the same fake, in any file, parser or run, and nothing else is
// needed to make it again. An Anonymizer is not safe for concurrent use.
//
// The rules, per kind (see docs/PARSER_LIBRARY.md):
//
//   - ipv4: prefix-preserving octet by octet, each octet's digit count kept
//     (leading zeros too); private (10/8, 172.16/12, 192.168/16, 100.64/10)
//     stays private and public stays public.
//   - ipv6: moved into 2001:db8::/32, the low 96 bits prefix-preserved
//     within the address's original /32; written compressed, so its width
//     may change; upper case kept.
//   - mac: notation, group widths and case kept; the bytes come from the
//     key, with the locally administered bit set and the group bit clear.
//   - hostname, domain, username, serial, description: each letter or digit
//     replaced by one of its class (lower case, upper case, digit), each run
//     of letters and digits (a label or word) mapped on its own and
//     prefix-preserving, so the mapping is one-to-one; everything else kept.
//     A hostname's or domain's top-level domain is kept. Addresses, MACs and
//     emails inside the value get their own kinds' fakes.
//   - email: the local part as a username, the domain as a domain.
//   - secret: the same rule, so length and format are kept; an all-hex
//     secret stays hex, and a crypt hash keeps its "$1$"-style format id.
//   - asn: stays in its block (16-bit or 32-bit, public or private) and
//     keeps its digit count; asdot stays asdot.
type Anonymizer struct {
	key  []byte
	memo map[string]uint64
}

// NewAnonymizer returns an Anonymizer for a key of KeySize bytes.
func NewAnonymizer(key []byte) (*Anonymizer, error) {
	if len(key) != KeySize {
		return nil, errKeySize(len(key))
	}
	return &Anonymizer{key: append([]byte(nil), key...), memo: map[string]uint64{}}, nil
}

// Fake returns the fake for a value of a finding kind. A value with nothing
// to replace (no letter or digit, or a value its kind never flags, such as a
// documentation address or a reserved AS number) is returned as it is.
func (a *Anonymizer) Fake(kind, value string) (string, error) {
	if !oneOf(kind, Kinds()) {
		return "", fmt.Errorf("kind %q is not one of %s", kind, strings.Join(Kinds(), ", "))
	}
	f, _ := a.fake(kind, value)
	return f, nil
}

// label builds an unambiguous HMAC input from its parts.
func label(parts ...string) string {
	var b strings.Builder
	b.WriteString("gottp-anonymizer/1")
	for _, p := range parts {
		b.WriteString("|")
		b.WriteString(strconv.Itoa(len(p)))
		b.WriteString(":")
		b.WriteString(p)
	}
	return b.String()
}

// block is the i-th 32-byte block of the keyed stream for a label.
func (a *Anonymizer) block(lbl string, i uint32) []byte {
	m := hmac.New(sha256.New, a.key)
	m.Write([]byte(lbl))
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], i)
	m.Write(n[:])
	return m.Sum(nil)
}

// permute returns x's image under a keyed permutation of [0, n): a Feistel
// network over the smallest even bit width that holds n, with cycle walking
// back into [0, n). Every label is its own permutation.
func (a *Anonymizer) permute(lbl string, x, n uint64) uint64 {
	if n <= 1 {
		return x
	}
	mk := lbl + "#" + strconv.FormatUint(n, 10) + "#" + strconv.FormatUint(x, 10)
	if y, ok := a.memo[mk]; ok {
		return y
	}
	w := bits.Len64(n - 1)
	if w%2 == 1 {
		w++
	}
	half := uint(w / 2)
	mask := uint64(1)<<half - 1
	enc := func(v uint64) uint64 {
		l, r := v>>half, v&mask
		for round := uint32(0); round < 8; round++ {
			b := a.block(lbl+"#"+strconv.FormatUint(r, 10), round)
			f := binary.BigEndian.Uint64(b[:8]) & mask
			l, r = r, l^f
		}
		return l<<half | r
	}
	y := enc(x)
	for y >= n {
		y = enc(y)
	}
	a.memo[mk] = y
	return y
}

// fake returns the fake for a value of a kind, and false when the value is
// left as it is: one its kind never flags, a reserved AS number, or one with
// no letter or digit. (A fake equal to its value with true is a failure the
// caller reports.)
func (a *Anonymizer) fake(kind, v string) (string, bool) {
	switch kind {
	case KindIPv4:
		if ipv4Whole.MatchString(v) {
			if addr, ok := parseIPv4(v); ok {
				if neverFlaggedIPv4(addr) {
					return v, false
				}
				return a.ipv4(v), true
			}
		}
	case KindIPv6:
		if addr, err := netip.ParseAddr(v); err == nil && addr.Is6() && addr.Zone() == "" {
			if !reportableIPv6(v) {
				return v, false
			}
			return a.ipv6(v, addr), true
		}
	case KindMAC:
		for _, re := range macWhole {
			if re.MatchString(v) {
				if neverFlaggedMAC(macBytes(v)) {
					return v, false
				}
				return a.mac(v), true
			}
		}
	case KindEmail:
		if emailWhole.MatchString(v) {
			at := strings.LastIndexByte(v, '@')
			if documentationDomain(v[at+1:]) {
				return v, false
			}
			return a.text(v[:at], false, false) + "@" + a.text(v[at+1:], true, false), true
		}
	case KindASN:
		if n, ok := parseASN(v); ok {
			return a.asn(v, n)
		}
	}
	if kind == KindSecret {
		// A crypt hash ($1$, $6$, Juniper's $9$...) keeps its format id.
		if m := cryptIDRe.FindString(v); m != "" && len(m) < len(v) {
			return m + a.text(v[len(m):], false, false), true
		}
	}
	keepTLD := kind == KindHostname || kind == KindDomain
	hexOnly := kind == KindSecret && allHex(v)
	return a.text(v, keepTLD, hexOnly), hasAlnum(v)
}

var (
	cryptIDRe  = regexp.MustCompile(`^\$[0-9A-Za-z]{1,2}\$`)
	ipv4Whole  = regexp.MustCompile(`^` + ipv4Re.String() + `$`)
	emailWhole = regexp.MustCompile(`^` + emailRe.String() + `$`)
	macWhole   = []*regexp.Regexp{
		regexp.MustCompile(`^` + macColonRe.String() + `$`),
		regexp.MustCompile(`^` + macDashRe.String() + `$`),
		regexp.MustCompile(`^` + macDottedRe.String() + `$`),
		regexp.MustCompile(`^` + macHuaweiRe.String() + `$`),
	}
)

func allHex(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if !isHex(v[i]) {
			return false
		}
	}
	return true
}

// hasAlnum reports whether v holds a letter or digit: something the
// anonymizer can replace.
func hasAlnum(v string) bool {
	for _, r := range v {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// --- IPv4 ---

// ipv4KeptFirst are the first octets kept as they are: blocks that are
// special, private or shared with private space (the second octet then
// decides, see ipv4Second).
var ipv4KeptFirst = map[int]bool{0: true, 10: true, 100: true, 127: true, 169: true, 172: true, 192: true}

// ipv4Second is, for a kept first octet, the second octets of its private
// (or special) block: an address inside stays inside, one outside stays
// outside.
var ipv4Second = map[int]func(int) bool{
	100: func(x int) bool { return x >= 64 && x <= 127 }, // 100.64.0.0/10, shared address space
	169: func(x int) bool { return x == 254 },            // 169.254.0.0/16, link-local
	172: func(x int) bool { return x >= 16 && x <= 31 },  // 172.16.0.0/12
	192: func(x int) bool { return x == 168 },            // 192.168.0.0/16
}

func digitCount(n int) int { return len(strconv.Itoa(n)) }

// ipv4Choices returns the values octet i (of value n, after the octets
// before it) may map to, sorted, and a tag naming that set.
func ipv4Choices(i int, prev []int, n int) ([]int, string) {
	d := digitCount(n)
	var set []int
	var tag string
	switch {
	case i == 0 && (ipv4KeptFirst[n] || n >= 224):
		return []int{n}, "kept"
	case i == 0:
		for x := 1; x <= 223; x++ {
			if !ipv4KeptFirst[x] && digitCount(x) == d {
				set = append(set, x)
			}
		}
		tag = "public"
	case i == 1 && ipv4Second[prev[0]] != nil:
		in := ipv4Second[prev[0]]
		for x := 0; x <= 255; x++ {
			if in(x) == in(n) && digitCount(x) == d {
				set = append(set, x)
			}
		}
		tag = "block-" + strconv.FormatBool(in(n))
	default:
		for x := 0; x <= 255; x++ {
			if digitCount(x) == d {
				set = append(set, x)
			}
		}
		tag = "any"
	}
	return set, tag + "-" + strconv.Itoa(d)
}

// ipv4 maps a dotted quad (leading zeros allowed) octet by octet.
func (a *Anonymizer) ipv4(v string) string {
	parts := strings.Split(v, ".")
	vals := make([]int, 0, 4)
	out := make([]string, 4)
	for i, p := range parts {
		n, _ := strconv.Atoi(p)
		set, tag := ipv4Choices(i, vals, n)
		idx := sort.SearchInts(set, n)
		var prefix []string
		for _, x := range vals {
			prefix = append(prefix, strconv.Itoa(x))
		}
		o := set[a.permute(label("ipv4", strconv.Itoa(i), strings.Join(prefix, "."), tag), uint64(idx), uint64(len(set)))]
		s := strconv.Itoa(o)
		if len(s) < len(p) {
			s = strings.Repeat("0", len(p)-len(s)) + s
		}
		out[i] = s
		vals = append(vals, n)
	}
	return strings.Join(out, ".")
}

// --- IPv6 ---

// ipv6 moves an address into 2001:db8::/32. Its low 96 bits are mapped
// prefix-preserving bit by bit (each bit flipped by a keyed function of the
// bits before it and of the original /32).
func (a *Anonymizer) ipv6(v string, addr netip.Addr) string {
	b := addr.As16()
	top := hex.EncodeToString(b[:4])
	var low, res [12]byte
	copy(low[:], b[4:])
	for i := 0; i < 96; i++ {
		var pre [12]byte
		for j := 0; j < i; j++ {
			pre[j/8] |= low[j/8] & (1 << (7 - j%8))
		}
		f := a.block(label("ipv6", top, strconv.Itoa(i), hex.EncodeToString(pre[:])), 0)[0] & 1
		bit := (low[i/8]>>(7-i%8))&1 ^ f
		res[i/8] |= bit << (7 - i%8)
	}
	var out [16]byte
	copy(out[:4], []byte{0x20, 0x01, 0x0d, 0xb8})
	copy(out[4:], res[:])
	s := netip.AddrFrom16(out).String()
	if upperOnly(v) {
		s = strings.ToUpper(s)
	}
	return s
}

// upperOnly reports whether v has an upper case letter and no lower case
// one.
func upperOnly(v string) bool {
	return strings.ToLower(v) != v && strings.ToUpper(v) == v
}

// --- MAC ---

// mac keeps the notation, the width of each group and the case. The six
// bytes come from the key and the MAC's own bytes, so the same MAC gets the
// same bytes in every notation (unless a one-digit group, net-snmp's, needs
// a byte under 16). The locally administered bit is set and the group bit
// clear.
func (a *Anonymizer) mac(v string) string {
	b := macBytes(v)
	src := a.block(label("mac", hex.EncodeToString(b[:])), 0)
	var fb [6]byte
	copy(fb[:], src[:6])
	sep := byte(0)
	for i := 0; i < len(v); i++ {
		if !isHex(v[i]) {
			sep = v[i]
			break
		}
	}
	groups := strings.Split(v, string(sep))
	var out []string
	if len(groups) == 6 {
		for i, g := range groups {
			if len(g) == 1 {
				fb[i] &= 0x0f
			}
		}
		fb[0] = (fb[0] | 0x02) &^ 0x01
		for i, g := range groups {
			out = append(out, fmt.Sprintf("%0*x", len(g), fb[i]))
		}
	} else {
		fb[0] = (fb[0] | 0x02) &^ 0x01
		h := hex.EncodeToString(fb[:])
		for i := range groups {
			out = append(out, h[4*i:4*i+4])
		}
	}
	s := strings.Join(out, string(sep))
	if upperOnly(v) {
		s = strings.ToUpper(s)
	}
	return s
}

// --- AS numbers ---

// asBlocks are the AS number blocks a fake stays in: 16-bit public, 16-bit
// private, 32-bit public, 32-bit private. The documentation blocks
// (64496-64511, 65536-65551) are never flagged, and 0, 23456 (AS_TRANS),
// 65535 and 4294967295 are reserved: they are left as they are.
var asBlocks = [][2]uint64{
	{1, 64495},
	{64512, 65534},
	{65552, 4199999999},
	{4200000000, 4294967294},
}

func reservedASN(n uint64) bool {
	return n == 0 || n == 23456 || n == 65535 || n == 4294967295 || documentationASN(n)
}

// asn maps an AS number within its block and digit count; asdot stays
// asdot.
func (a *Anonymizer) asn(v string, n uint64) (string, bool) {
	if reservedASN(n) {
		return v, false
	}
	var lo, hi uint64
	for _, b := range asBlocks {
		if n >= b[0] && n <= b[1] {
			lo, hi = b[0], b[1]
		}
	}
	d := len(strconv.FormatUint(n, 10))
	pow := func(k int) uint64 {
		p := uint64(1)
		for ; k > 0; k-- {
			p *= 10
		}
		return p
	}
	lo, hi = max(lo, pow(d-1)), min(hi, pow(d)-1)
	lbl := label("asn", strconv.FormatUint(lo, 10), strconv.FormatUint(hi, 10))
	m := hi - lo + 1
	y := a.permute(lbl, n-lo, m)
	for reservedASN(lo + y) {
		y = a.permute(lbl, y, m)
	}
	f := lo + y
	if strings.Contains(v, ".") {
		return strconv.FormatUint(f>>16, 10) + "." + strconv.FormatUint(f&0xffff, 10), true
	}
	return strconv.FormatUint(f, 10), true
}

// --- text: names, words and secrets ---

type charClass struct {
	name  string
	chars string
}

var (
	classLower    = charClass{"lower", "abcdefghijklmnopqrstuvwxyz"}
	classUpper    = charClass{"upper", "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
	classDigit    = charClass{"digit", "0123456789"}
	classHexLower = charClass{"hexlower", "abcdef"}
	classHexUpper = charClass{"hexupper", "ABCDEF"}
)

func classOf(r rune, hexOnly bool) charClass {
	switch {
	case unicode.IsDigit(r):
		return classDigit
	case hexOnly && r >= 'a' && r <= 'f':
		return classHexLower
	case hexOnly && r >= 'A' && r <= 'F':
		return classHexUpper
	case unicode.IsUpper(r):
		return classUpper
	}
	return classLower
}

// word maps one run of letters and digits character by character: each one
// is replaced by one of its class, through a keyed permutation of the class
// chosen by the characters before it. Two runs sharing a prefix share the
// fake's prefix, and two different runs never map to the same fake (a
// letter outside ASCII is mapped to an ASCII letter, which may).
func (a *Anonymizer) word(run []rune, hexOnly bool) string {
	var b strings.Builder
	for i, r := range run {
		c := classOf(r, hexOnly)
		prefix := string(run[:i])
		if idx := strings.IndexRune(c.chars, r); idx >= 0 {
			j := a.permute(label("char", c.name, prefix), uint64(idx), uint64(len(c.chars)))
			b.WriteByte(c.chars[j])
			continue
		}
		src := a.block(label("rune", c.name, prefix, string(r)), 0)
		b.WriteByte(c.chars[int(binary.BigEndian.Uint32(src[:4])%uint32(len(c.chars)))])
	}
	return b.String()
}

// span is a part of a text the word rule leaves to another rule: an
// address, MAC or email inside it (replaced by its own kind's fake, or kept
// when the guard never flags it), or a kept top-level domain.
type span struct {
	start, end int
	repl       string
}

// text applies the word rule to a value: each run of letters and digits is
// mapped on its own and everything else is kept. Addresses, MACs and
// emails inside it get their own kinds' fakes, and those the guard never
// flags (documentation ranges, masks and the like) are kept. With keepTLD,
// a final ".tld" of letters is kept.
func (a *Anonymizer) text(v string, keepTLD, hexOnly bool) string {
	var spans []span
	off := 0
	for _, line := range strings.SplitAfter(v, "\n") {
		for _, h := range patternHits(line) {
			f, _ := a.fake(h.kind, h.value)
			spans = append(spans, span{off + h.col, off + h.col + len(h.value), f})
		}
		for _, re := range []*regexp.Regexp{ipv4Re, ipv6Re, macColonRe, macDashRe, macDottedRe, macHuaweiRe, emailRe} {
			for _, m := range re.FindAllStringIndex(line, -1) {
				if keptAddress(line[m[0]:m[1]]) {
					spans = append(spans, span{off + m[0], off + m[1], line[m[0]:m[1]]})
				}
			}
		}
		off += len(line)
	}
	if keepTLD {
		if i := strings.LastIndexByte(v, '.'); i >= 0 && i+3 <= len(v) && isLetters(v[i+1:]) {
			spans = append(spans, span{i + 1, len(v), v[i+1:]})
		}
	}
	// The earliest span wins; a longer one first at the same place.
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	var b strings.Builder
	pos := 0
	var run []rune
	flush := func() {
		if len(run) > 0 {
			b.WriteString(a.word(run, hexOnly))
			run = run[:0]
		}
	}
	for _, sp := range spans {
		if sp.start < pos {
			continue
		}
		for _, r := range v[pos:sp.start] {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				run = append(run, r)
				continue
			}
			flush()
			b.WriteRune(r)
		}
		flush()
		b.WriteString(sp.repl)
		pos = sp.end
	}
	for _, r := range v[pos:] {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			run = append(run, r)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

// keptAddress reports whether a candidate is an address, MAC or email the
// guard never flags, which the word rule keeps.
func keptAddress(c string) bool {
	if a, ok := parseIPv4(c); ok && ipv4Whole.MatchString(c) {
		return neverFlaggedIPv4(a)
	}
	if v, ok := ipv6Value(c); ok && v == c {
		return !reportableIPv6(v)
	}
	for _, re := range macWhole {
		if re.MatchString(c) {
			return neverFlaggedMAC(macBytes(c))
		}
	}
	if emailWhole.MatchString(c) {
		return documentationDomain(c[strings.LastIndexByte(c, '@')+1:])
	}
	return false
}

func isLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return s != "" && utf8.ValidString(s)
}
