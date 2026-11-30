"""Writes attrs.json: the ipaddress objects' constructors and attributes in
Python 3.12.3, for attr_test.go. Run with the Python TTP 0.10.1 uses:
    /tmp/gottp-venv/bin/python internal/pyipaddr/testdata/gen_attrs.py
"""
import ipaddress, json, os, sys

ATTRS = ["broadcast_address", "compressed", "exploded", "hostmask", "ip", "ipv4_mapped",
         "is_global", "is_link_local", "is_loopback", "is_multicast", "is_private",
         "is_reserved", "is_site_local", "is_unspecified", "max_prefixlen", "netmask",
         "network", "network_address", "num_addresses", "prefixlen", "reverse_pointer",
         "scope_id", "sixtofour", "teredo", "version", "with_hostmask", "with_netmask",
         "with_prefixlen"]

INPUTS = ["10.0.0.1", "10.0.0.1/24", "10.0.0.0/24", "10.0.0.1/255.255.255.0", "10.0.0.1/0.0.0.255",
          "127.0.0.1", "169.254.1.1/16", "224.0.0.1", "240.0.0.1", "0.0.0.0", "0.0.0.0/0",
          "100.64.1.1", "100.64.0.0/10", "172.16.5.4/12", "192.168.1.1/32", "8.8.8.8", "8.8.8.0/24",
          "255.255.255.255", "203.0.113.9/31",
          "::1", "::", "::/0", "::1/128", "2001:db8::1", "2001:db8::1/64", "2001:db8::/64", "fe80::1%eth0",
          "fe80::1%eth0/64", "fe80::/10", "fec0::1", "ff02::1", "::ffff:10.0.0.1", "::ffff:8.8.8.8",
          "2002:c000:204::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2", "2606:4700::1111", "2606:4700::/32",
          "1.1.1.1/33", "abc", "10.0.0.300", "010.0.0.1", "1.2.3", "1:2:3:4:5:6:7:8:9", "1::2::3",
          "10.0.0.1/24/1", "10.0.0.1/x", "10.0.0.1/255.0.255.0", ":1:2::3", "1:2::3:", "g::1", "12345::1",
          "", "1.1.1.1/", "fe80::1%", "1::/129", "1.2.3.4.5", "1.2.3.a", "1.2.3.1234"]

CTORS = {
    "ip_address": ipaddress.ip_address, "ip_interface": ipaddress.ip_interface,
    "ip_network": ipaddress.ip_network,
    "IPv4Address": ipaddress.IPv4Address, "IPv6Address": ipaddress.IPv6Address,
    "IPv4Interface": ipaddress.IPv4Interface, "IPv6Interface": ipaddress.IPv6Interface,
    "IPv4Network": ipaddress.IPv4Network, "IPv6Network": ipaddress.IPv6Network,
}


def rep(v):
    if isinstance(v, (ipaddress._BaseAddress, ipaddress._BaseNetwork)):
        return repr(v)
    if isinstance(v, tuple):
        return [rep(i) for i in v]
    return v


def main():
    out = []
    for s in INPUTS:
        for name, ctor in CTORS.items():
            case = {"ctor": name, "arg": s}
            try:
                obj = ctor(s)
            except Exception as e:
                case["error"] = "%s: %s" % (type(e).__name__, e)
                out.append(case)
                continue
            case["repr"] = repr(obj)
            case["str"] = str(obj)
            attrs = {}
            for a in ATTRS:
                try:
                    attrs[a] = rep(getattr(obj, a))
                except AttributeError:
                    pass
                except Exception as e:
                    attrs[a] = {"error": "%s: %s" % (type(e).__name__, e)}
            try:
                case["supernet"] = rep(obj.supernet())
            except AttributeError:
                pass
            try:
                case["int"] = int(obj)
            except TypeError:
                pass
            case["attrs"] = attrs
            out.append(case)
    with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "attrs.json"), "w") as f:
        json.dump(out, f, indent=0)
        f.write("\n")


main()
