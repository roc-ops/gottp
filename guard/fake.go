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
//
// Version 2 makes a small AS number class's fakes a derangement (no AS
// number maps to itself, Anonymizer.walkPerm), keeps a secret that is not
// all hex from faking to an all-hex value (Anonymizer.secret), and finds
// more copies: a fully-qualified name's bare label, a prompt's device
// name, an AS number after "AS" or a BGP keyword. A sample
// anonymized under version 1 may now be withheld for a copy version 1
// left behind; a person fixes it by hand, or removes its anonymized mark
// and anonymizes it again.
//
// Version 3 finds, through the pattern layer, a dotted host name and a MAC
// written as 12 bare hex digits in any text (#612), and gives a bare MAC a
// fake of 12 bare hex digits (a bare MAC a mac-tagged variable captured got
// a text-rule fake before). A sample anonymized under version 2 that holds
// such a value in loose text is now blocked by the guard and withheld by
// gottp mcp --anonymize until a person fixes it.
//
// Version 4 finds, in a sample's text and version evidence, the value
// after a label naming a sensitive variable ("System Name: edge-1",
// "hostname edge-1", "SNMPv2-MIB::sysName.0 = STRING: edge-1": LabelValues,
// #616) though no template captures it, and replaces it with a fake of
// its name's kind. A sample anonymized under version 3 that holds such a
// value is now blocked by the guard until a person fixes it or accepts
// the value.
const AnonymizerRulesVersion = 4

// Anonymizer makes fake values from one library's key: every fake is
// derived from the value by a keyed HMAC-SHA-256, so the same value always
// gives the same fake, in any file, parser or run, and nothing else is
// needed to make it again. An Anonymizer is not safe for concurrent use.
//
// The rules, per kind (see docs/PARSER_LIBRARY.md):
//
//   - ipv4: prefix-preserving octet by octet; a one- or two-digit octet
//     maps to a one- or two-digit octet, a three-digit one to a three-digit
//     one, and leading zeros keep the octet's width; private (10/8,
//     172.16/12, 192.168/16, 100.64/10) stays private and public stays
//     public.
//   - ipv6: moved into 2001:db8::/32, the low 96 bits prefix-preserved
//     within the address's original /32; written in the original's
//     notation (compressed, or eight groups with their widths); upper case
//     kept.
//   - mac: notation, group widths and case kept; the bytes come from the
//     key, with the locally administered bit set and the group bit clear.
//   - hostname, domain, username, serial, description: each letter or digit
//     replaced by one of its class (lower case, upper case, digit), each run
//     of letters and digits (a label or word) mapped on its own and
//     prefix-preserving, so the mapping is one-to-one; everything else kept.
//     The rule goes by the value's shape, not its kind: in a dotted name
//     the last label is kept only when it is a well-known top-level domain
//     (see KeptTLDs), so .internal, .local or a company name is mapped.
//     Addresses, MACs and emails inside the value get their own kinds'
//     fakes.
//   - email: the local part as a username, the domain as a domain.
//   - secret: the same rule, so length and format are kept; an all-hex
//     secret stays hex, any other secret's fake is never all hex (cycle
//     walked, Anonymizer.secret), and a crypt hash keeps its "$1$"-style
//     format id.
//   - asn: stays in its block (16-bit or 32-bit, public or private) and
//     keeps its digit count; asdot stays asdot, each part keeping its
//     digit count.
type Anonymizer struct {
	key  []byte
	memo map[string]uint64
	// fixed caches the fixed points of a walked permutation (walkPerm),
	// by label and size.
	fixed map[string][]uint64
}

// derangeMax is the largest set walkPerm lists the fixed points of: an AS
// number's digit class within its block is often this small (the
// 16-bit private block has 1023 five-digit numbers), so a fixed point is
// likely enough to handle without breaking the one-to-one mapping.
const derangeMax = 1 << 14

// walkPerm returns x's image under the keyed permutation of [0, m) for
// lbl (permute), cycle walking past every y with skip(y) (x itself is
// never skipped), and with no fixed point when m is at most derangeMax:
// the fixed points are moved among themselves, each to the next one;
// a single fixed point f is swapped with the smallest other point y0
// (f to y0's image, y0 to f). So the map stays one-to-one and no value
// maps to itself. skip must depend on lbl and m only.
func (a *Anonymizer) walkPerm(lbl string, x, m uint64, skip func(uint64) bool) uint64 {
	walk := func(x uint64) uint64 {
		y := a.permute(lbl, x, m)
		for skip(y) {
			y = a.permute(lbl, y, m)
		}
		return y
	}
	y := walk(x)
	if m > derangeMax {
		return y
	}
	key := lbl + "#" + strconv.FormatUint(m, 10)
	fix, ok := a.fixed[key]
	if !ok {
		for z := uint64(0); z < m; z++ {
			if !skip(z) && walk(z) == z {
				fix = append(fix, z)
			}
		}
		if a.fixed == nil {
			a.fixed = map[string][]uint64{}
		}
		a.fixed[key] = fix
	}
	switch {
	case len(fix) == 0:
		return y
	case len(fix) >= 2:
		i := sort.Search(len(fix), func(i int) bool { return fix[i] >= x })
		if i < len(fix) && fix[i] == x {
			return fix[(i+1)%len(fix)]
		}
		return y
	}
	f := fix[0]
	y0 := uint64(0)
	for ; y0 < m && (y0 == f || skip(y0)); y0++ {
	}
	switch {
	case y0 >= m:
		return y
	case x == f:
		return walk(y0)
	case x == y0:
		return f
	}
	return y
}

// sameAsValue reports whether a fake would leave its value in place: the
// same, or for a value the anonymizer replaces wherever it stands
// (byValue), the same in another case. Anonymize refuses such a value
// (CheckUnchanged) rather than make it another fake: any other fake is
// some other value's, under the same key, in another run.
func sameAsValue(f, v string) bool {
	return f == v || (byValue(v) && strings.EqualFold(f, v))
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
// no letter or digit. Every rule is one-to-one under a key, in any run. A
// fake equal to its value with true (sameAsValue: a short word, rarely) is
// a failure the caller reports; an AS number in a small class never maps
// to itself (walkPerm).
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
	// The text rule goes by the value's shape: a hostname, a description
	// or a serial holding the same name gets the same fake. Only a secret
	// keeps no top-level domain, and stays hex when it is (secret).
	if kind == KindSecret {
		return a.secret(v), hasAlnum(v)
	}
	return a.text(v, true, false), hasAlnum(v)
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
		regexp.MustCompile(`^` + macBareRe.String() + `$`),
	}
)

// secret returns a secret's fake by the text rule: an all-hex secret's
// fake is all hex (the word rule over the hex classes), and any other
// secret's fake is not all hex, so the two classes never share a fake, in
// any run (#503). It is one-to-one under a key, for secrets of ASCII
// letters and digits (and the kept characters between them):
//
//   - An all-hex secret maps by the word rule over the classes digit,
//     hexlower and hexupper: a bijection on the hex strings of its class
//     pattern (each character is permuted by a keyed permutation chosen
//     by the characters before it, so the fake decodes left to right).
//   - Any other secret maps by the word rule over digit, lower and upper.
//     Its fake keeps every character that is not a letter or digit, and an
//     address, MAC or email inside it gets a fake holding a separator
//     (".", ":", "-" or "@"), so the fake can only be all hex when the
//     secret is one run of letters and digits. Then the word rule W is a
//     bijection on S, the strings of the secret's class pattern, and the
//     fake is cycle walked: W applied again until it leaves H, the all-hex
//     strings. For x in S\H that is the first W^k(x) (k >= 1) outside H,
//     which is a bijection of S\H onto itself (the standard cycle-walking
//     argument: W's cycle through x holds x, so the walk ends, and the
//     inverse walks W's inverse the same way). Fakes of secrets that are
//     not one run never were all hex, and the walk leaves them as they
//     were.
//
// So the "fake equals itself" rule still holds: when the walk comes back
// to the secret, the fake is the secret, and Anonymize refuses it
// (CheckUnchanged). A letter outside ASCII maps by a hash, not a
// permutation (word), so it may share a fake as before; when such a
// secret's walk comes back to its first fake without leaving H, the
// secret is returned as it is and refused the same way.
func (a *Anonymizer) secret(v string) string {
	// A secret of digits outside ASCII (and ASCII hex letters) takes the
	// hex rule too: its digits hash to ASCII digits, so every fake the
	// other rule could give is all hex and the walk would never leave H.
	if allHex(v) || hexDigitsOnly(v) {
		return a.text(v, false, true)
	}
	f := a.text(v, false, false)
	for start := f; allHex(f); {
		f = a.word([]rune(f), false)
		if f == start {
			return v
		}
	}
	return f
}

// hexDigitsOnly reports whether v is made of digits (in any script) and
// ASCII hex letters only.
func hexDigitsOnly(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		if !unicode.IsDigit(r) && (r >= utf8.RuneSelf || !isHex(byte(r))) {
			return false
		}
	}
	return true
}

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

// octetClass is an octet's width class: 2 for 0-99 (one or two digits),
// 3 for 100-255. An octet maps within its class, so a one-digit octet may
// become two digits and back, and an address rarely maps to itself.
func octetClass(n int) int {
	if n < 100 {
		return 2
	}
	return 3
}

// ipv4Choices returns the values octet i (of value n, after the octets
// before it) may map to, sorted, and a tag naming that set.
func ipv4Choices(i int, prev []int, n int) ([]int, string) {
	d := octetClass(n)
	var set []int
	var tag string
	switch {
	case i == 0 && (ipv4KeptFirst[n] || n >= 224):
		return []int{n}, "kept"
	case i == 0:
		for x := 1; x <= 223; x++ {
			if !ipv4KeptFirst[x] && octetClass(x) == d {
				set = append(set, x)
			}
		}
		tag = "public"
	case i == 1 && ipv4Second[prev[0]] != nil:
		in := ipv4Second[prev[0]]
		for x := 0; x <= 255; x++ {
			if in(x) == in(n) && octetClass(x) == d {
				set = append(set, x)
			}
		}
		tag = "block-" + strconv.FormatBool(in(n))
	default:
		for x := 0; x <= 255; x++ {
			if octetClass(x) == d {
				set = append(set, x)
			}
		}
		tag = "any"
	}
	return set, tag + "-class" + strconv.Itoa(d)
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
		if len(p) > 1 && p[0] == '0' && len(s) < len(p) {
			// A zero-padded octet keeps its width.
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
	s := ipv6Notation(v, netip.AddrFrom16(out))
	if upperOnly(v) {
		s = strings.ToUpper(s)
	}
	return s
}

// ipv6Notation writes addr in v's notation: compressed when v is (or
// holds an embedded IPv4 address), else as eight groups, each as wide as
// v's (a four-digit group keeps its leading zeros).
func ipv6Notation(v string, addr netip.Addr) string {
	groups := strings.Split(v, ":")
	if strings.Contains(v, "::") || strings.Contains(v, ".") || len(groups) != 8 {
		return addr.String()
	}
	b := addr.As16()
	out := make([]string, 8)
	for i := range out {
		g := uint16(b[2*i])<<8 | uint16(b[2*i+1])
		if len(groups[i]) == 4 {
			out[i] = fmt.Sprintf("%04x", g)
		} else {
			out[i] = strconv.FormatUint(uint64(g), 16)
		}
	}
	return strings.Join(out, ":")
}

// upperOnly reports whether v has an upper case letter and no lower case
// one.
func upperOnly(v string) bool {
	return strings.ToLower(v) != v && strings.ToUpper(v) == v
}

// --- MAC ---

// mac keeps the notation (12 bare hex digits too), the width of each group
// and the case. The six bytes come from the key and the MAC's own bytes, so
// the same MAC gets the same bytes in every notation (unless a one-digit
// group, net-snmp's, needs a byte under 16). The locally administered bit is set and the group bit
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
		netSNMP := false
		for _, g := range groups {
			if len(g) == 1 {
				netSNMP = true
			}
		}
		fb[0] = (fb[0] | 0x02) &^ 0x01
		for i, g := range groups {
			switch {
			case len(g) == 1:
				// A one-digit group (net-snmp's notation) holds a byte
				// under 16; keeping the low nibble keeps the LA bit.
				fb[i] &= 0x0f
			case netSNMP && fb[i] < 0x10:
				// net-snmp never writes a leading zero, so a two-digit
				// group holds a byte of 16 or more.
				fb[i] |= 0x10
			}
		}
		for i, g := range groups {
			out = append(out, fmt.Sprintf("%0*x", len(g), fb[i]))
		}
	} else {
		fb[0] = (fb[0] | 0x02) &^ 0x01
		h := hex.EncodeToString(fb[:])
		if sep == 0 {
			// 12 bare hex digits (3c22fb102030) stay bare.
			out = []string{h}
			groups = nil
		}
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
// asdot, each part keeping its digit count. In a small class no number
// maps to itself (walkPerm).
func (a *Anonymizer) asn(v string, n uint64) (string, bool) {
	if reservedASN(n) {
		return v, false
	}
	blockOf := func(n uint64) int {
		for i, b := range asBlocks {
			if n >= b[0] && n <= b[1] {
				return i
			}
		}
		return -1
	}
	blk := blockOf(n)
	digitRange := func(s string, lo, hi uint64) (uint64, uint64) {
		d := len(s)
		p := uint64(1)
		for k := 1; k < d; k++ {
			p *= 10
		}
		if d == 1 {
			return max(lo, 0), min(hi, 9)
		}
		return max(lo, p), min(hi, p*10-1)
	}
	if hiS, loS, ok := strings.Cut(v, "."); ok {
		// asdot: the pair (high, low) is permuted as one number over the
		// pairs whose parts have the original's digit counts, cycle
		// walking until the AS number is in the original's block and not
		// reserved.
		h0, h1 := digitRange(hiS, 0, 65535)
		l0, l1 := digitRange(loS, 0, 65535)
		hn, ln := n>>16, n&0xffff
		width := l1 - l0 + 1
		m := (h1 - h0 + 1) * width
		lbl := label("asdot", strconv.Itoa(len(hiS)), strconv.Itoa(len(loS)), strconv.Itoa(blk))
		as := func(y uint64) uint64 { return (h0+y/width)<<16 | (l0 + y%width) }
		y := a.walkPerm(lbl, (hn-h0)*width+(ln-l0), m, func(y uint64) bool { return reservedASN(as(y)) || blockOf(as(y)) != blk })
		f := as(y)
		return strconv.FormatUint(f>>16, 10) + "." + strconv.FormatUint(f&0xffff, 10), true
	}
	lo, hi := digitRange(v, asBlocks[blk][0], asBlocks[blk][1])
	lbl := label("asn", strconv.FormatUint(lo, 10), strconv.FormatUint(hi, 10))
	m := hi - lo + 1
	y := a.walkPerm(lbl, n-lo, m, func(y uint64) bool { return reservedASN(lo + y) })
	return strconv.FormatUint(lo+y, 10), true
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
// the last label of a dotted name is kept when it is a well-known
// top-level domain (keptTLDs).
func (a *Anonymizer) text(v string, keepTLD, hexOnly bool) string {
	var spans []span
	off := 0
	for _, line := range strings.SplitAfter(v, "\n") {
		for _, h := range patternHits(line) {
			if h.kind == KindHostname {
				// A dotted host name is what this rule maps, word by word.
				continue
			}
			if hexOnly && h.kind == KindMAC && allHex(h.value) {
				// A bare MAC in an all-hex secret is the secret's hex
				// (secret).
				continue
			}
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
		spans = append(spans, keptTLDSpans(v)...)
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

// keptTLDs are the top-level domains the text rule keeps: the generic
// ones every network uses, the two-letter country codes (ISO 3166-1
// alpha-2, with IANA's ac, eu, su and uk), and the special-use names. Any
// other last label (.internal, .local, .lan, a company or city name) can
// name the network, and is mapped like any other label.
var keptTLDs = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(`com net org edu gov mil int arpa example test invalid localhost
		ac eu su uk
		ad ae af ag ai al am ao aq ar as at au aw ax az ba bb bd be bf bg bh bi bj bl bm bn bo bq br bs bt bv bw by bz
		ca cc cd cf cg ch ci ck cl cm cn co cr cu cv cw cx cy cz de dj dk dm do dz ec ee eg eh er es et
		fi fj fk fm fo fr ga gb gd ge gf gg gh gi gl gm gn gp gq gr gs gt gu gw gy hk hm hn hr ht hu
		id ie il im in io iq ir is it je jm jo jp ke kg kh ki km kn kp kr kw ky kz la lb lc li lk lr ls lt lu lv ly
		ma mc md me mf mg mh mk ml mm mn mo mp mq mr ms mt mu mv mw mx my mz na nc ne nf ng ni nl no np nr nu nz
		om pa pe pf pg ph pk pl pm pn pr ps pt pw py qa re ro rs ru rw
		sa sb sc sd se sg sh si sj sk sl sm sn so sr ss st sv sx sy sz tc td tf tg th tj tk tl tm tn to tr tt tv tw tz
		ua ug um us uy uz va vc ve vg vi vn vu wf ws ye yt za zm zw`) {
		m[t] = true
	}
	return m
}()

// KeptTLDs returns the top-level domains the anonymizer keeps, sorted.
func KeptTLDs() []string {
	out := make([]string, 0, len(keptTLDs))
	for t := range keptTLDs {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// dottedNameRe is a dotted name: two or more labels of letters, digits and
// inner hyphens.
var dottedNameRe = regexp.MustCompile(`[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+`)

// keptTLDSpans returns, for each dotted name in v whose last label is a
// kept top-level domain, a span keeping that label.
func keptTLDSpans(v string) []span {
	var out []span
	for _, m := range dottedNameRe.FindAllStringIndex(v, -1) {
		i := strings.LastIndexByte(v[m[0]:m[1]], '.') + m[0]
		if tld := v[i+1 : m[1]]; keptTLDs[strings.ToLower(tld)] {
			out = append(out, span{i + 1, m[1], tld})
		}
	}
	return out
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
