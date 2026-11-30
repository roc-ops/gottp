// Package pyipaddr ports the parts of Python's ipaddress module (3.12) that
// TTP's functions use: ip_interface() of a string and the str() of the
// interface it returns. gottp holds an interface as that text.
package pyipaddr

import (
	"fmt"
	"strconv"
	"strings"
)

// Interface is str(ipaddress.ip_interface(s)): s is an IPv4 or IPv6
// address with an optional "/" and prefix length (an IPv4 address also
// takes a netmask or a hostmask), and the result is the address in
// Python's form with its prefix length, "10.0.0.1/24" or "2001:db8::1/64".
// ok is false where Python raises ValueError.
func Interface(s string) (string, bool) {
	if v, ok := ipv4Interface(s); ok {
		return v, true
	}
	return ipv6Interface(s)
}

// splitMask is _split_optional_netmask: the address and the mask text
// ("" with has false when there is no "/").
func splitMask(s string) (addr, mask string, has, ok bool) {
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		return parts[0], "", false, true
	case 2:
		return parts[0], parts[1], true, true
	}
	return "", "", false, false
}

func ipv4Interface(s string) (string, bool) {
	addrText, mask, has, ok := splitMask(s)
	if !ok {
		return "", false
	}
	addr, ok := parseIPv4(addrText)
	if !ok {
		return "", false
	}
	prefix := 32
	if has {
		if prefix, ok = prefixFromString(mask, 32); !ok {
			if prefix, ok = ipv4MaskPrefix(mask); !ok {
				return "", false
			}
		}
	}
	return fmt.Sprintf("%d.%d.%d.%d/%d", addr>>24, addr>>16&0xff, addr>>8&0xff, addr&0xff, prefix), true
}

// parseIPv4 is IPv4Address._ip_int_from_string: four decimal octets, no
// leading zeros, each up to 255.
func parseIPv4(s string) (uint32, bool) {
	if s == "" {
		return 0, false
	}
	octets := strings.Split(s, ".")
	if len(octets) != 4 {
		return 0, false
	}
	var ip uint32
	for _, o := range octets {
		if o == "" || len(o) > 3 || !asciiDigits(o) || (o != "0" && o[0] == '0') {
			return 0, false
		}
		n, _ := strconv.Atoi(o)
		if n > 255 {
			return 0, false
		}
		ip = ip<<8 | uint32(n)
	}
	return ip, true
}

func asciiDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// prefixFromString is _prefix_from_prefix_string: ASCII digits, at most
// max.
func prefixFromString(s string, max int) (int, bool) {
	if !asciiDigits(s) {
		return 0, false
	}
	s = strings.TrimLeft(s, "0")
	if len(s) > 3 {
		return 0, false
	}
	n, _ := strconv.Atoi("0" + s)
	return n, n <= max
}

// ipv4MaskPrefix is _prefix_from_ip_string: a netmask, or else a hostmask,
// in dotted-quad form.
func ipv4MaskPrefix(s string) (int, bool) {
	ip, ok := parseIPv4(s)
	if !ok {
		return 0, false
	}
	if p, ok := prefixFromInt(ip); ok {
		return p, true
	}
	return prefixFromInt(^ip)
}

// prefixFromInt is _prefix_from_ip_int: ip must be ones followed by zeros.
func prefixFromInt(ip uint32) (int, bool) {
	zeros := 0
	for zeros < 32 && ip&(1<<zeros) == 0 {
		zeros++
	}
	prefix := 32 - zeros
	if zeros == 32 {
		return 0, true
	}
	ones := ip >> zeros
	return prefix, uint64(ones) == (uint64(1)<<prefix)-1
}

func ipv6Interface(s string) (string, bool) {
	addrText, mask, has, ok := splitMask(s)
	if !ok {
		return "", false
	}
	// _split_scope_id
	addrText, scope, hasScope := strings.Cut(addrText, "%")
	if hasScope && (scope == "" || strings.Contains(scope, "%")) {
		return "", false
	}
	hextets, ok := parseIPv6(addrText)
	if !ok {
		return "", false
	}
	prefix := 128
	if has {
		if prefix, ok = prefixFromString(mask, 128); !ok {
			return "", false
		}
	}
	text := formatIPv6(hextets)
	if hasScope {
		text += "%" + scope
	}
	return fmt.Sprintf("%s/%d", text, prefix), true
}

// parseIPv6 is IPv6Address._ip_int_from_string, giving the eight hextets.
func parseIPv6(s string) ([8]uint16, bool) {
	var out [8]uint16
	if s == "" {
		return out, false
	}
	parts := strings.Split(s, ":")
	if len(parts) < 3 {
		return out, false
	}
	if last := parts[len(parts)-1]; strings.Contains(last, ".") {
		v4, ok := parseIPv4(last)
		if !ok {
			return out, false
		}
		parts = append(parts[:len(parts)-1], strconv.FormatUint(uint64(v4>>16), 16), strconv.FormatUint(uint64(v4&0xffff), 16))
	}
	if len(parts) > 9 {
		return out, false
	}
	skip := -1
	for i := 1; i < len(parts)-1; i++ {
		if parts[i] == "" {
			if skip >= 0 {
				return out, false
			}
			skip = i
		}
	}
	var hi, lo int
	if skip >= 0 {
		hi, lo = skip, len(parts)-skip-1
		if parts[0] == "" {
			if hi--; hi != 0 {
				return out, false
			}
		}
		if parts[len(parts)-1] == "" {
			if lo--; lo != 0 {
				return out, false
			}
		}
		if 8-(hi+lo) < 1 {
			return out, false
		}
	} else {
		if len(parts) != 8 || parts[0] == "" || parts[len(parts)-1] == "" {
			return out, false
		}
		hi, lo = len(parts), 0
	}
	for i := 0; i < hi; i++ {
		h, ok := parseHextet(parts[i])
		if !ok {
			return out, false
		}
		out[i] = h
	}
	for i := 0; i < lo; i++ {
		h, ok := parseHextet(parts[len(parts)-lo+i])
		if !ok {
			return out, false
		}
		out[8-lo+i] = h
	}
	return out, true
}

func parseHextet(s string) (uint16, bool) {
	if s == "" || len(s) > 4 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return 0, false
		}
	}
	n, _ := strconv.ParseUint(s, 16, 16)
	return uint16(n), true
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

// Address is str(ipaddress.ip_address(s)): s is an IPv4 or IPv6 address
// without a prefix. ok is false where Python raises ValueError.
func Address(s string) (string, bool) {
	if v, ok := IPv4Address(s); ok {
		return v, true
	}
	return IPv6Address(s)
}

// IPv4Interface is str(ipaddress.IPv4Interface(s)); ok is false where
// Python raises.
func IPv4Interface(s string) (string, bool) { return ipv4Interface(s) }

// IPv6Interface is str(ipaddress.IPv6Interface(s)); ok is false where
// Python raises.
func IPv6Interface(s string) (string, bool) { return ipv6Interface(s) }

// IPv4Address is str(ipaddress.IPv4Address(s)); ok is false where Python
// raises.
func IPv4Address(s string) (string, bool) { return address(s, ipv4Interface) }

// IPv6Address is str(ipaddress.IPv6Address(s)); ok is false where Python
// raises.
func IPv6Address(s string) (string, bool) { return address(s, ipv6Interface) }

// address is the address of the interface iface reads from s, which has
// no "/": the interface's str() without its prefix length.
func address(s string, iface func(string) (string, bool)) (string, bool) {
	if strings.Contains(s, "/") {
		return "", false
	}
	v, ok := iface(s)
	if !ok {
		return "", false
	}
	return v[:strings.LastIndexByte(v, '/')], true
}
