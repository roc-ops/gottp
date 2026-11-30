// Package pyipaddr ports the parts of Python's ipaddress module (3.12.3)
// that TTP's functions use: the address, interface and network objects
// that ip_address(), ip_interface() and ip_network() (and the IPv4/IPv6
// classes) build, their str(), their attributes (Attr) and the exceptions
// their constructors raise, with Python's messages.
//
// The objects are values of the types Address, Interface and Network. A
// match variable's functions pass them along as TTP passes the Python
// objects (#324); once the variable's functions are done, gottp keeps
// such a value as its str().
package pyipaddr

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// Error is an exception a constructor raises: AddressValueError,
// NetmaskValueError (both subclasses of ValueError) or ValueError.
type Error struct {
	Type string
	Msg  string
}

func (e *Error) Error() string { return e.Type + ": " + e.Msg }

func addressError(format string, a ...interface{}) *Error {
	return &Error{Type: "AddressValueError", Msg: fmt.Sprintf(format, a...)}
}

func netmaskError(mask string) *Error {
	return &Error{Type: "NetmaskValueError", Msg: call.Repr(mask) + " is not a valid netmask"}
}

// u128 is a 128-bit unsigned integer, an address's _ip.
type u128 struct{ hi, lo uint64 }

func (a u128) and(b u128) u128 { return u128{a.hi & b.hi, a.lo & b.lo} }
func (a u128) or(b u128) u128  { return u128{a.hi | b.hi, a.lo | b.lo} }
func (a u128) xor(b u128) u128 { return u128{a.hi ^ b.hi, a.lo ^ b.lo} }
func (a u128) isZero() bool    { return a.hi == 0 && a.lo == 0 }

func (a u128) shr(n uint) u128 {
	switch {
	case n == 0:
		return a
	case n >= 128:
		return u128{}
	case n >= 64:
		return u128{0, a.hi >> (n - 64)}
	}
	return u128{a.hi >> n, a.lo>>n | a.hi<<(64-n)}
}

func (a u128) big() *big.Int {
	n := new(big.Int).SetUint64(a.hi)
	n.Lsh(n, 64)
	return n.Or(n, new(big.Int).SetUint64(a.lo))
}

// allOnes is the address with every bit of the version set.
func allOnes(v6 bool) u128 {
	if v6 {
		return u128{^uint64(0), ^uint64(0)}
	}
	return u128{0, 0xffffffff}
}

func maxPrefix(v6 bool) int {
	if v6 {
		return 128
	}
	return 32
}

// maskBits is _ip_int_from_prefix: prefix ones followed by zeros, of
// bits bits.
func maskBits(bits, prefix int) u128 {
	ones := allOnes(bits == 128)
	return ones.xor(ones.shr(uint(prefix)))
}

// Address is an IPv4Address or IPv6Address. Scope is an IPv6 address's
// scope id ("" when it has none).
type Address struct {
	V6    bool
	ip    u128
	Scope string
}

// Interface is an IPv4Interface or IPv6Interface: an address and the
// prefix length of its network.
type Interface struct {
	Address
	Prefix int
}

// Network is an IPv4Network or IPv6Network: its network address and
// prefix length.
type Network struct {
	Addr   Address
	Prefix int
}

// Value is an Address, an Interface or a Network.
type Value interface {
	String() string
	// PyType is the Python class name, e.g. "IPv4Address".
	PyType() string
	isValue()
}

func (Address) isValue()   {}
func (Interface) isValue() {}
func (Network) isValue()   {}

func versionName(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

func (a Address) PyType() string   { return versionName(a.V6) + "Address" }
func (i Interface) PyType() string { return versionName(i.V6) + "Interface" }
func (n Network) PyType() string   { return versionName(n.Addr.V6) + "Network" }

// Repr is Python's repr() of v, e.g. IPv4Address('10.0.0.1').
func Repr(v Value) string { return v.PyType() + "(" + call.Repr(v.String()) + ")" }

// PyRepr is Python's repr() of the address (call.Repr reads it).
func (a Address) PyRepr() string { return Repr(a) }

// PyRepr is Python's repr() of the interface.
func (i Interface) PyRepr() string { return Repr(i) }

// PyRepr is Python's repr() of the network.
func (n Network) PyRepr() string { return Repr(n) }

// String is str(address).
func (a Address) String() string {
	if !a.V6 {
		return formatIPv4(uint32(a.ip.lo))
	}
	s := formatIPv6(hextets(a.ip))
	if a.Scope != "" {
		s += "%" + a.Scope
	}
	return s
}

// String is str(interface): the address and its prefix length.
func (i Interface) String() string { return i.Address.String() + "/" + strconv.Itoa(i.Prefix) }

// String is str(network): the network address and the prefix length.
func (n Network) String() string { return n.Addr.String() + "/" + strconv.Itoa(n.Prefix) }

func formatIPv4(ip uint32) string {
	var b [15]byte
	out := strconv.AppendUint(b[:0], uint64(ip>>24), 10)
	for _, shift := range [3]uint{16, 8, 0} {
		out = append(out, '.')
		out = strconv.AppendUint(out, uint64(ip>>shift&0xff), 10)
	}
	return string(out)
}

func hextets(ip u128) [8]uint16 {
	var h [8]uint16
	for i := 0; i < 4; i++ {
		h[i] = uint16(ip.hi >> (48 - 16*i))
		h[4+i] = uint16(ip.lo >> (48 - 16*i))
	}
	return h
}

func fromHextets(h [8]uint16) u128 {
	var ip u128
	for i := 0; i < 4; i++ {
		ip.hi = ip.hi<<16 | uint64(h[i])
		ip.lo = ip.lo<<16 | uint64(h[4+i])
	}
	return ip
}

// parseIPv4Int is IPv4Address._ip_int_from_string.
func parseIPv4Int(s string) (uint32, *Error) {
	if ip, ok := fastIPv4(s); ok {
		return ip, nil
	}
	if s == "" {
		return 0, addressError("Address cannot be empty")
	}
	octets := strings.Split(s, ".")
	if len(octets) != 4 {
		return 0, addressError("Expected 4 octets in %s", call.Repr(s))
	}
	var ip uint32
	for _, o := range octets {
		n, msg := parseOctet(o)
		if msg != "" {
			return 0, addressError("%s in %s", msg, call.Repr(s))
		}
		ip = ip<<8 | uint32(n)
	}
	return ip, nil
}

// fastIPv4 reads a valid dotted quad without allocating; ok is false for
// anything else, which parseIPv4Int then reads for Python's message.
func fastIPv4(s string) (uint32, bool) {
	var ip uint32
	octets, n, digits := 0, 0, 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			if digits == 0 || digits > 3 || n > 255 || (digits > 1 && s[i-digits] == '0') {
				return 0, false
			}
			ip = ip<<8 | uint32(n)
			octets++
			n, digits = 0, 0
			continue
		}
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		digits++
	}
	return ip, octets == 4
}

// parseOctet is _parse_octet; msg is its ValueError's message.
func parseOctet(o string) (int, string) {
	if o == "" {
		return 0, "Empty octet not permitted"
	}
	if !asciiDigits(o) {
		return 0, "Only decimal digits permitted in " + call.Repr(o)
	}
	if len(o) > 3 {
		return 0, "At most 3 characters permitted in " + call.Repr(o)
	}
	if o != "0" && o[0] == '0' {
		return 0, "Leading zeros are not permitted in " + call.Repr(o)
	}
	n, _ := strconv.Atoi(o)
	if n > 255 {
		return 0, fmt.Sprintf("Octet %d (> 255) not permitted", n)
	}
	return n, ""
}

func asciiDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// parseIPv6Int is IPv6Address._ip_int_from_string.
func parseIPv6Int(s string) (u128, *Error) {
	if s == "" {
		return u128{}, addressError("Address cannot be empty")
	}
	parts := strings.Split(s, ":")
	if len(parts) < 3 {
		return u128{}, addressError("At least 3 parts expected in %s", call.Repr(s))
	}
	if last := parts[len(parts)-1]; strings.Contains(last, ".") {
		v4, err := parseIPv4Address(last)
		if err != nil {
			return u128{}, addressError("%s in %s", err.Msg, call.Repr(s))
		}
		ip := uint32(v4.ip.lo)
		parts = append(parts[:len(parts)-1], strconv.FormatUint(uint64(ip>>16), 16), strconv.FormatUint(uint64(ip&0xffff), 16))
	}
	if len(parts) > 9 {
		return u128{}, addressError("At most 8 colons permitted in %s", call.Repr(s))
	}
	skip := -1
	for i := 1; i < len(parts)-1; i++ {
		if parts[i] == "" {
			if skip >= 0 {
				return u128{}, addressError("At most one '::' permitted in %s", call.Repr(s))
			}
			skip = i
		}
	}
	var hi, lo int
	if skip >= 0 {
		hi, lo = skip, len(parts)-skip-1
		if parts[0] == "" {
			if hi--; hi != 0 {
				return u128{}, addressError("Leading ':' only permitted as part of '::' in %s", call.Repr(s))
			}
		}
		if parts[len(parts)-1] == "" {
			if lo--; lo != 0 {
				return u128{}, addressError("Trailing ':' only permitted as part of '::' in %s", call.Repr(s))
			}
		}
		if 8-(hi+lo) < 1 {
			return u128{}, addressError("Expected at most 7 other parts with '::' in %s", call.Repr(s))
		}
	} else {
		if len(parts) != 8 {
			return u128{}, addressError("Exactly 8 parts expected without '::' in %s", call.Repr(s))
		}
		if parts[0] == "" {
			return u128{}, addressError("Leading ':' only permitted as part of '::' in %s", call.Repr(s))
		}
		if parts[len(parts)-1] == "" {
			return u128{}, addressError("Trailing ':' only permitted as part of '::' in %s", call.Repr(s))
		}
		hi, lo = len(parts), 0
	}
	var h [8]uint16
	for i := 0; i < hi; i++ {
		v, msg := parseHextet(parts[i])
		if msg != "" {
			return u128{}, addressError("%s in %s", msg, call.Repr(s))
		}
		h[i] = v
	}
	for i := 0; i < lo; i++ {
		v, msg := parseHextet(parts[len(parts)-lo+i])
		if msg != "" {
			return u128{}, addressError("%s in %s", msg, call.Repr(s))
		}
		h[8-lo+i] = v
	}
	return fromHextets(h), nil
}

// parseHextet is _parse_hextet; msg is its ValueError's message.
func parseHextet(s string) (uint16, string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return 0, "Only hex digits permitted in " + call.Repr(s)
		}
	}
	if len(s) > 4 {
		return 0, "At most 4 characters permitted in " + call.Repr(s)
	}
	if s == "" {
		// int("", 16) raises ValueError.
		return 0, "invalid literal for int() with base 16: ''"
	}
	n, _ := strconv.ParseUint(s, 16, 16)
	return uint16(n), ""
}

// formatIPv6 is IPv6Address.__str__ (Python 3.12): lower-case hextets
// without leading zeros, the longest run of two or more zero hextets (the
// first, on a tie) written "::".
func formatIPv6(h [8]uint16) string {
	bestStart, bestLen, start, n := -1, 0, -1, 0
	for i, v := range h {
		if v == 0 {
			n++
			if start < 0 {
				start = i
			}
			if n > bestLen {
				bestStart, bestLen = start, n
			}
		} else {
			start, n = -1, 0
		}
	}
	text := make([]string, 0, 8)
	for _, v := range h {
		text = append(text, strconv.FormatUint(uint64(v), 16))
	}
	if bestLen > 1 {
		end := bestStart + bestLen
		tail := append([]string{""}, text[end:]...)
		if end == 8 {
			tail = append(tail, "")
		}
		head := text[:bestStart]
		if bestStart == 0 {
			head = []string{""}
		}
		text = append(append([]string{}, head...), tail...)
	}
	return strings.Join(text, ":")
}

// parseIPv4Address is IPv4Address(s) of a string.
func parseIPv4Address(s string) (Address, *Error) {
	if strings.Contains(s, "/") {
		return Address{}, addressError("Unexpected '/' in %s", call.Repr(s))
	}
	ip, err := parseIPv4Int(s)
	if err != nil {
		return Address{}, err
	}
	return Address{ip: u128{0, uint64(ip)}}, nil
}

// parseIPv6Address is IPv6Address(s) of a string.
func parseIPv6Address(s string) (Address, *Error) {
	if strings.Contains(s, "/") {
		return Address{}, addressError("Unexpected '/' in %s", call.Repr(s))
	}
	addr, scope, hasScope := strings.Cut(s, "%")
	if hasScope && (scope == "" || strings.Contains(scope, "%")) {
		return Address{}, addressError("Invalid IPv6 address: \"%s\"", call.Repr(s))
	}
	ip, err := parseIPv6Int(addr)
	if err != nil {
		return Address{}, err
	}
	return Address{V6: true, ip: ip, Scope: scope}, nil
}

// splitMask is _split_optional_netmask.
func splitMask(s string) (addr, mask string, has bool, err *Error) {
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		return parts[0], "", false, nil
	case 2:
		return parts[0], parts[1], true, nil
	}
	return "", "", false, addressError("Only one '/' permitted in %s", call.Repr(s))
}

// prefixFromString is _prefix_from_prefix_string.
func prefixFromString(s string, max int) (int, *Error) {
	if !asciiDigits(s) {
		return 0, netmaskError(s)
	}
	t := strings.TrimLeft(s, "0")
	if len(t) > 3 {
		return 0, netmaskError(s)
	}
	n, _ := strconv.Atoi("0" + t)
	if n > max {
		return 0, netmaskError(s)
	}
	return n, nil
}

// prefixFromIPv4String is _prefix_from_ip_string: a netmask, or else a
// hostmask, in dotted-quad form.
func prefixFromIPv4String(s string) (int, *Error) {
	ip, err := parseIPv4Int(s)
	if err != nil {
		return 0, netmaskError(s)
	}
	if p, ok := prefixFromInt(ip); ok {
		return p, nil
	}
	if p, ok := prefixFromInt(^ip); ok {
		return p, nil
	}
	return 0, netmaskError(s)
}

// prefixFromInt is _prefix_from_ip_int: ip must be ones followed by zeros.
func prefixFromInt(ip uint32) (int, bool) {
	zeros := 0
	for zeros < 32 && ip&(1<<zeros) == 0 {
		zeros++
	}
	if zeros == 32 {
		return 0, true
	}
	prefix := 32 - zeros
	ones := ip >> zeros
	return prefix, uint64(ones) == (uint64(1)<<prefix)-1
}

// makeNetmask is _make_netmask of a string: the prefix length.
func makeNetmask(v6 bool, mask string, has bool) (int, *Error) {
	if !has {
		return maxPrefix(v6), nil
	}
	p, err := prefixFromString(mask, maxPrefix(v6))
	if err != nil && !v6 {
		return prefixFromIPv4String(mask)
	}
	return p, err
}

func parseAddress(v6 bool, s string) (Address, *Error) {
	if v6 {
		return parseIPv6Address(s)
	}
	return parseIPv4Address(s)
}

// parseInterface is IPv4Interface(s) or IPv6Interface(s) of a string.
func parseInterface(v6 bool, s string) (Interface, *Error) {
	addrText, mask, has, err := splitMask(s)
	if err != nil {
		return Interface{}, err
	}
	addr, err := parseAddress(v6, addrText)
	if err != nil {
		return Interface{}, err
	}
	prefix, err := makeNetmask(v6, mask, has)
	if err != nil {
		return Interface{}, err
	}
	return Interface{Address: addr, Prefix: prefix}, nil
}

// parseNetwork is IPv4Network(s, strict) or IPv6Network(s, strict) of a
// string.
func parseNetwork(v6 bool, s string, strict bool) (Network, *Error) {
	addrText, mask, has, err := splitMask(s)
	if err != nil {
		return Network{}, err
	}
	addr, err := parseAddress(v6, addrText)
	if err != nil {
		return Network{}, err
	}
	prefix, err := makeNetmask(v6, mask, has)
	if err != nil {
		return Network{}, err
	}
	return newNetwork(addr, prefix, strict)
}

func newNetwork(addr Address, prefix int, strict bool) (Network, *Error) {
	n := Network{Addr: addr, Prefix: prefix}
	masked := addr.ip.and(maskBits(maxPrefix(addr.V6), prefix))
	if masked != addr.ip {
		if strict {
			return Network{}, &Error{Type: "ValueError", Msg: n.String() + " has host bits set"}
		}
		// IPv6Address(int): the scope id is lost.
		n.Addr = Address{V6: addr.V6, ip: masked}
	}
	return n, nil
}

// addressFromInt is IPv4Address(n) or IPv6Address(n) of an int.
func addressFromInt(v6 bool, n *big.Int) (Address, *Error) {
	if n.Sign() < 0 {
		return Address{}, addressError("%s (< 0) is not permitted as an %s address", n.String(), versionName(v6))
	}
	if n.BitLen() > maxPrefix(v6) {
		return Address{}, addressError("%s (>= 2**%d) is not permitted as an %s address", n.String(), maxPrefix(v6), versionName(v6))
	}
	var ip u128
	words := new(big.Int).Set(n)
	ip.lo = new(big.Int).And(words, new(big.Int).SetUint64(^uint64(0))).Uint64()
	ip.hi = new(big.Int).Rsh(words, 64).Uint64()
	return Address{V6: v6, ip: ip}, nil
}

// text is str(v) for a constructor's argument that isn't an int: Python's
// constructors read str(address).
func text(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case Value:
		return x.String()
	}
	return call.Str(v)
}

// bigInt returns v as an int when it is a Python int. A bool is an int
// in Python, so True is the address 1 (ip_network(True) is 0.0.0.1/32).
func bigInt(v interface{}) (*big.Int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return big.NewInt(0), true
	case int:
		return big.NewInt(int64(x)), true
	case int64:
		return big.NewInt(x), true
	case uint64:
		return new(big.Int).SetUint64(x), true
	case *big.Int:
		return x, true
	}
	return nil, false
}

// NewAddress is IPv4Address(v) (v6 false) or IPv6Address(v).
func NewAddress(v6 bool, v interface{}) (Address, *Error) {
	if n, ok := bigInt(v); ok {
		return addressFromInt(v6, n)
	}
	return parseAddress(v6, text(v))
}

// NewInterface is IPv4Interface(v) or IPv6Interface(v).
func NewInterface(v6 bool, v interface{}) (Interface, *Error) {
	if n, ok := bigInt(v); ok {
		a, err := addressFromInt(v6, n)
		return Interface{Address: a, Prefix: maxPrefix(v6)}, err
	}
	return parseInterface(v6, text(v))
}

// NewNetwork is IPv4Network(v) or IPv6Network(v) (strict).
func NewNetwork(v6 bool, v interface{}) (Network, *Error) {
	if n, ok := bigInt(v); ok {
		a, err := addressFromInt(v6, n)
		if err != nil {
			return Network{}, err
		}
		return Network{Addr: a, Prefix: maxPrefix(v6)}, nil
	}
	return parseNetwork(v6, text(v), true)
}

// reprArg is the repr() of a constructor's argument in ip_address's,
// ip_interface's and ip_network's ValueError.
func reprArg(v interface{}) string {
	switch x := v.(type) {
	case string:
		return call.Repr(x)
	case Value:
		return Repr(x)
	}
	return call.Repr(v)
}

// IPAddress is ipaddress.ip_address(v).
func IPAddress(v interface{}) (Address, *Error) {
	if a, err := NewAddress(false, v); err == nil {
		return a, nil
	}
	if a, err := NewAddress(true, v); err == nil {
		return a, nil
	}
	return Address{}, &Error{Type: "ValueError", Msg: reprArg(v) + " does not appear to be an IPv4 or IPv6 address"}
}

// IPInterface is ipaddress.ip_interface(v).
func IPInterface(v interface{}) (Interface, *Error) {
	if a, err := NewInterface(false, v); err == nil {
		return a, nil
	}
	if a, err := NewInterface(true, v); err == nil {
		return a, nil
	}
	return Interface{}, &Error{Type: "ValueError", Msg: reprArg(v) + " does not appear to be an IPv4 or IPv6 interface"}
}

// IPNetwork is ipaddress.ip_network(v) (strict). Only an
// AddressValueError or a NetmaskValueError tries the next version: the
// ValueError for host bits set is raised as it is.
func IPNetwork(v interface{}) (Network, *Error) {
	n, err := NewNetwork(false, v)
	if err == nil || err.Type == "ValueError" {
		return n, err
	}
	n, err = NewNetwork(true, v)
	if err == nil || err.Type == "ValueError" {
		return n, err
	}
	return Network{}, &Error{Type: "ValueError", Msg: reprArg(v) + " does not appear to be an IPv4 or IPv6 network"}
}

// InterfaceString is str(ipaddress.ip_interface(s)); ok is false where
// Python raises.
func InterfaceString(s string) (string, bool) {
	v, err := IPInterface(s)
	if err != nil {
		return "", false
	}
	return v.String(), true
}

// Network returns the interface's network, IPv4Network((ip, prefix),
// strict=False).
func (i Interface) Network() Network {
	n, _ := newNetwork(i.Address, i.Prefix, false)
	return n
}

// Contains is Python's addr in network.
func (n Network) Contains(a Address) bool {
	if n.Addr.V6 != a.V6 {
		return false
	}
	return a.ip.and(maskBits(maxPrefix(a.V6), n.Prefix)) == n.Addr.ip
}

// Broadcast is the network's broadcast_address.
func (n Network) Broadcast() Address {
	host := allOnes(n.Addr.V6).shr(uint(n.Prefix))
	return Address{V6: n.Addr.V6, ip: n.Addr.ip.or(host)}
}

// Overlaps is network.overlaps(other).
func (n Network) Overlaps(o Network) bool {
	return o.Contains(n.Addr) || o.Contains(n.Broadcast()) || n.Contains(o.Addr) || n.Contains(o.Broadcast())
}

// Int is int(address), Python's int of the address (an int, or a
// *big.Int beyond 64 bits).
func (a Address) Int() interface{} {
	if a.ip.hi == 0 {
		if a.ip.lo <= 1<<63-1 {
			return int(a.ip.lo)
		}
		return a.ip.lo
	}
	return a.ip.big()
}
