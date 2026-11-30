package pyipaddr

import (
	"fmt"
	"strconv"
	"strings"
)

// Attr returns the data attribute name of v, as Python's getattr does:
// bool, int (an int or a *big.Int), str, None (nil), an Address or a
// Network, or a list (teredo's tuple). found is false when v's class has
// no data attribute of that name (see Method and NotPorted for the
// methods). err is the exception reading it raises (exploded of an IPv6
// address with a scope id).
func Attr(v Value, name string) (result interface{}, found bool, err *Error) {
	switch x := v.(type) {
	case Address:
		return x.attr(name)
	case Interface:
		return x.attr(name)
	case Network:
		return x.attr(name)
	}
	return nil, false, nil
}

// Methods are the methods of the network classes gottp ports (Method).
var Methods = []string{"supernet"}

// NotPorted are the attributes and methods of the ipaddress classes gottp
// doesn't port: packed is bytes, which have no JSON form; hosts, subnets
// and address_exclude return iterators; the others take another
// ipaddress object, which a template can't give.
var NotPorted = []string{"packed", "hosts", "subnets", "address_exclude", "overlaps", "subnet_of", "supernet_of", "compare_networks"}

// AttrNames are the data attributes of the ipaddress classes.
var AttrNames = []string{
	"broadcast_address", "compressed", "exploded", "hostmask", "ip", "ipv4_mapped",
	"is_global", "is_link_local", "is_loopback", "is_multicast", "is_private",
	"is_reserved", "is_site_local", "is_unspecified", "max_prefixlen", "netmask",
	"network", "network_address", "num_addresses", "prefixlen", "reverse_pointer",
	"scope_id", "sixtofour", "teredo", "version", "with_hostmask", "with_netmask",
	"with_prefixlen",
}

// Supernet is network.supernet(prefixlen_diff, new_prefix); newPrefix < 0
// is None.
func (n Network) Supernet(prefixlenDiff, newPrefix int) (Network, *Error) {
	if n.Prefix == 0 {
		return n, nil
	}
	if newPrefix >= 0 {
		if newPrefix > n.Prefix {
			return Network{}, &Error{Type: "ValueError", Msg: "new prefix must be shorter"}
		}
		if prefixlenDiff != 1 {
			return Network{}, &Error{Type: "ValueError", Msg: "cannot set prefixlen_diff and new_prefix"}
		}
		prefixlenDiff = n.Prefix - newPrefix
	}
	p := n.Prefix - prefixlenDiff
	if p < 0 {
		return Network{}, &Error{Type: "ValueError", Msg: fmt.Sprintf("current prefixlen is %d, cannot have a prefixlen_diff of %d", n.Prefix, prefixlenDiff)}
	}
	if p > maxPrefix(n.Addr.V6) {
		// The class's constructor rejects the prefix length.
		return Network{}, netmaskError(strconv.Itoa(p))
	}
	out, _ := newNetwork(Address{V6: n.Addr.V6, ip: n.Addr.ip}, p, false)
	return out, nil
}

func (a Address) version() int {
	if a.V6 {
		return 6
	}
	return 4
}

var (
	v4Linklocal  = mustNet("169.254.0.0/16")
	v4Loopback   = mustNet("127.0.0.0/8")
	v4Multicast  = mustNet("224.0.0.0/4")
	v4Public     = mustNet("100.64.0.0/10")
	v4Reserved   = mustNet("240.0.0.0/4")
	v4Private    = mustNets("0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/29", "192.0.0.170/31", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32")
	v6Linklocal  = mustNet("fe80::/10")
	v6Multicast  = mustNet("ff00::/8")
	v6Sitelocal  = mustNet("fec0::/10")
	v6Private    = mustNets("::1/128", "::/128", "::ffff:0:0/96", "100::/64", "2001::/23", "2001:2::/48", "2001:db8::/32", "2001:10::/28", "fc00::/7", "fe80::/10")
	v6Reserved   = mustNets("::/8", "100::/8", "200::/7", "400::/6", "800::/5", "1000::/4", "4000::/3", "6000::/3", "8000::/3", "a000::/3", "c000::/3", "e000::/4", "f000::/5", "f800::/6", "fe00::/9")
	v4Unassigned = u128{}
)

func mustNet(s string) Network {
	n, err := IPNetwork(s)
	if err != nil {
		panic(err)
	}
	return n
}

func mustNets(s ...string) []Network {
	out := make([]Network, len(s))
	for i, t := range s {
		out[i] = mustNet(t)
	}
	return out
}

func inAny(a Address, nets []Network) bool {
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// ipv4Mapped is IPv6Address.ipv4_mapped; ok is false for None.
func (a Address) ipv4Mapped() (Address, bool) {
	if !a.V6 || a.ip.hi != 0 || a.ip.lo>>32 != 0xffff {
		return Address{}, false
	}
	return Address{ip: u128{0, a.ip.lo & 0xffffffff}}, true
}

// flag is one of the is_* attributes of an address.
func (a Address) flag(name string) (bool, bool) {
	if !a.V6 {
		switch name {
		case "is_private":
			return inAny(a, v4Private), true
		case "is_global":
			return !v4Public.Contains(a) && !inAny(a, v4Private), true
		case "is_reserved":
			return v4Reserved.Contains(a), true
		case "is_link_local":
			return v4Linklocal.Contains(a), true
		case "is_loopback":
			return v4Loopback.Contains(a), true
		case "is_multicast":
			return v4Multicast.Contains(a), true
		case "is_unspecified":
			return a.ip == v4Unassigned, true
		}
		return false, false
	}
	switch name {
	case "is_private":
		if m, ok := a.ipv4Mapped(); ok {
			return m.flag(name)
		}
		return inAny(a, v6Private), true
	case "is_global":
		p, _ := a.flag("is_private")
		return !p, true
	case "is_reserved":
		return inAny(a, v6Reserved), true
	case "is_link_local":
		return v6Linklocal.Contains(a), true
	case "is_loopback":
		return a.ip == u128{0, 1}, true
	case "is_multicast":
		return v6Multicast.Contains(a), true
	case "is_unspecified":
		return a.ip.isZero(), true
	case "is_site_local":
		return v6Sitelocal.Contains(a), true
	}
	return false, false
}

// explodedOf is _explode_shorthand_ip_string of an IPv6 object whose
// address text is ipText; suffix is "/prefix" for a network or an
// interface.
func explodedOf(ipText, suffix string) (string, *Error) {
	ip, err := parseIPv6Int(ipText)
	if err != nil {
		return "", err
	}
	h := hextets(ip)
	parts := make([]string, 8)
	for i, v := range h {
		parts[i] = fmt.Sprintf("%04x", v)
	}
	return strings.Join(parts, ":") + suffix, nil
}

// reversePointer is _reverse_pointer of an object whose str() is s (its
// exploded form, exploded, for IPv6).
func reversePointer(v6 bool, s, exploded string) string {
	if !v6 {
		parts := strings.Split(s, ".")
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
		return strings.Join(parts, ".") + ".in-addr.arpa"
	}
	r := []rune(strings.ReplaceAll(exploded, ":", ""))
	out := make([]string, len(r))
	for i := range r {
		out[i] = string(r[len(r)-1-i])
	}
	return strings.Join(out, ".") + ".ip6.arpa"
}

func (a Address) attr(name string) (interface{}, bool, *Error) {
	if b, ok := a.flag(name); ok {
		return b, true, nil
	}
	switch name {
	case "compressed":
		return a.String(), true, nil
	case "exploded":
		if !a.V6 {
			return a.String(), true, nil
		}
		s, err := explodedOf(a.String(), "")
		return s, err == nil, err
	case "reverse_pointer":
		if !a.V6 {
			return reversePointer(false, a.String(), ""), true, nil
		}
		e, err := explodedOf(a.String(), "")
		if err != nil {
			return nil, false, err
		}
		return reversePointer(true, "", e), true, nil
	case "version":
		return a.version(), true, nil
	case "max_prefixlen":
		return maxPrefix(a.V6), true, nil
	}
	if !a.V6 {
		return nil, false, nil
	}
	switch name {
	case "ipv4_mapped":
		if m, ok := a.ipv4Mapped(); ok {
			return m, true, nil
		}
		return nil, true, nil
	case "sixtofour":
		if a.ip.hi>>48 != 0x2002 {
			return nil, true, nil
		}
		return Address{ip: u128{0, a.ip.shr(80).lo & 0xffffffff}}, true, nil
	case "teredo":
		if a.ip.hi>>32 != 0x20010000 {
			return nil, true, nil
		}
		return []interface{}{Address{ip: u128{0, a.ip.hi & 0xffffffff}}, Address{ip: u128{0, ^a.ip.lo & 0xffffffff}}}, true, nil
	case "scope_id":
		if a.Scope == "" {
			return nil, true, nil
		}
		return a.Scope, true, nil
	}
	return nil, false, nil
}

func maskAddress(v6 bool, prefix int) Address {
	return Address{V6: v6, ip: maskBits(maxPrefix(v6), prefix)}
}

func hostmaskAddress(v6 bool, prefix int) Address {
	return Address{V6: v6, ip: allOnes(v6).shr(uint(prefix))}
}

func (i Interface) attr(name string) (interface{}, bool, *Error) {
	ip := Address{V6: i.V6, ip: i.ip}
	switch name {
	case "ip":
		return ip, true, nil
	case "network":
		return i.Network(), true, nil
	case "netmask":
		return maskAddress(i.V6, i.Prefix), true, nil
	case "hostmask":
		return hostmaskAddress(i.V6, i.Prefix), true, nil
	case "with_prefixlen":
		return ip.String() + "/" + strconv.Itoa(i.Prefix), true, nil
	case "with_netmask":
		return ip.String() + "/" + maskAddress(i.V6, i.Prefix).String(), true, nil
	case "with_hostmask":
		return ip.String() + "/" + hostmaskAddress(i.V6, i.Prefix).String(), true, nil
	case "compressed":
		return i.String(), true, nil
	case "exploded":
		if !i.V6 {
			return i.String(), true, nil
		}
		s, err := explodedOf(ip.String(), "/"+strconv.Itoa(i.Prefix))
		return s, err == nil, err
	case "reverse_pointer":
		if !i.V6 {
			return reversePointer(false, i.String(), ""), true, nil
		}
		e, err := explodedOf(ip.String(), "/"+strconv.Itoa(i.Prefix))
		if err != nil {
			return nil, false, err
		}
		return reversePointer(true, "", e), true, nil
	}
	if name == "is_unspecified" && !i.V6 {
		// IPv4Address.is_unspecified compares self with the address
		// 0.0.0.0, which an interface never equals.
		return false, true, nil
	}
	if i.V6 {
		switch name {
		case "is_loopback":
			n := i.Network()
			return i.ip == u128{0, 1} && n.flagNet(name), true, nil
		case "is_unspecified":
			n := i.Network()
			return i.ip.isZero() && n.flagNet(name), true, nil
		}
	}
	return i.Address.attr(name)
}

// flagNet is one of the is_* attributes of a network.
func (n Network) flagNet(name string) bool {
	b := n.Broadcast()
	switch name {
	case "is_private":
		priv := v4Private
		if n.Addr.V6 {
			priv = v6Private
		}
		for _, p := range priv {
			if p.Contains(n.Addr) && p.Contains(b) {
				return true
			}
		}
		return false
	case "is_global":
		if n.Addr.V6 {
			return !n.flagNet("is_private")
		}
		return !(v4Public.Contains(n.Addr) && v4Public.Contains(b)) && !n.flagNet("is_private")
	}
	x, _ := n.Addr.flag(name)
	y, _ := b.flag(name)
	return x && y
}

func (n Network) attr(name string) (interface{}, bool, *Error) {
	v6 := n.Addr.V6
	switch name {
	case "is_private", "is_global", "is_reserved", "is_link_local", "is_loopback", "is_multicast", "is_unspecified":
		return n.flagNet(name), true, nil
	case "is_site_local":
		if v6 {
			return n.flagNet(name), true, nil
		}
		return nil, false, nil
	case "network_address":
		return n.Addr, true, nil
	case "broadcast_address":
		return n.Broadcast(), true, nil
	case "netmask":
		return maskAddress(v6, n.Prefix), true, nil
	case "hostmask":
		return hostmaskAddress(v6, n.Prefix), true, nil
	case "prefixlen":
		return n.Prefix, true, nil
	case "num_addresses":
		bits := maxPrefix(v6) - n.Prefix
		if bits < 63 {
			return 1 << bits, true, nil
		}
		return u128{0, 1}.big().Lsh(u128{0, 1}.big(), uint(bits)), true, nil
	case "with_prefixlen", "compressed":
		return n.String(), true, nil
	case "with_netmask":
		return n.Addr.String() + "/" + maskAddress(v6, n.Prefix).String(), true, nil
	case "with_hostmask":
		return n.Addr.String() + "/" + hostmaskAddress(v6, n.Prefix).String(), true, nil
	case "exploded":
		if !v6 {
			return n.String(), true, nil
		}
		s, err := explodedOf(n.Addr.String(), "/"+strconv.Itoa(n.Prefix))
		return s, err == nil, err
	case "reverse_pointer":
		if !v6 {
			return reversePointer(false, n.String(), ""), true, nil
		}
		e, err := explodedOf(n.Addr.String(), "/"+strconv.Itoa(n.Prefix))
		if err != nil {
			return nil, false, err
		}
		return reversePointer(true, "", e), true, nil
	case "version":
		return n.Addr.version(), true, nil
	case "max_prefixlen":
		return maxPrefix(v6), true, nil
	}
	return nil, false, nil
}
