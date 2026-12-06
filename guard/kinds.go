package guard

import (
	"sort"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// Finding kinds. The pattern layer finds ipv4, ipv6, mac, email and secret;
// the field layer gives a captured value the kind of its variable's tag,
// which may be any of them.
const (
	KindASN         = "asn"
	KindDescription = "description"
	KindDomain      = "domain"
	KindEmail       = "email"
	KindHostname    = "hostname"
	KindIPv4        = "ipv4"
	KindIPv6        = "ipv6"
	KindMAC         = "mac"
	KindSecret      = "secret"
	KindSerial      = "serial"
	KindUsername    = "username"
	// KindAnonymized is not a finding kind: an accepted finding of this
	// kind is a fake value the anonymizer produced, and accepts its value
	// whatever kind a finding of it has.
	KindAnonymized = "anonymized"
)

// Kinds lists every finding kind, sorted. They are the manifest's sensitive
// kinds (parser.SensitiveKinds) without "none".
func Kinds() []string {
	var out []string
	for _, k := range parser.SensitiveKinds {
		if k != parser.SensitiveNone {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// AcceptKinds lists the kinds an accepted finding may have: every finding
// kind and "anonymized", sorted.
func AcceptKinds() []string {
	out := append(Kinds(), KindAnonymized)
	sort.Strings(out)
	return out
}

// defaultSensitive maps a variable name (lowercase) to the kind the field
// layer gives its values when the manifest doesn't say otherwise.
var defaultSensitive = map[string]string{
	"hostname": KindHostname, "host": KindHostname, "host_name": KindHostname,
	"device": KindHostname, "device_name": KindHostname, "sysname": KindHostname,
	"system_name": KindHostname, "router_name": KindHostname, "switch_name": KindHostname,
	"domain": KindDomain, "domain_name": KindDomain, "fqdn": KindDomain,
	"serial": KindSerial, "sn": KindSerial, "serial_number": KindSerial,
	"serial_no": KindSerial, "serialnum": KindSerial, "chassis_serial": KindSerial,
	"user": KindUsername, "username": KindUsername, "user_name": KindUsername,
	"login":       KindUsername,
	"description": KindDescription, "desc": KindDescription, "descr": KindDescription,
	"asn": KindASN, "as_number": KindASN, "local_as": KindASN, "remote_as": KindASN,
	"peer_as": KindASN, "neighbor_as": KindASN, "local_asn": KindASN, "remote_asn": KindASN,
	"peer_asn": KindASN, "bgp_as": KindASN,
	"email": KindEmail, "mail": KindEmail,
	"password": KindSecret, "passwd": KindSecret, "secret": KindSecret,
	"community": KindSecret, "psk": KindSecret, "pre_shared_key": KindSecret,
}

// DefaultSensitive returns the variable names the field layer flags by
// default, each with its kind. A manifest's sensitive map adds to them or,
// with "none", removes them.
func DefaultSensitive() map[string]string {
	out := make(map[string]string, len(defaultSensitive))
	for k, v := range defaultSensitive {
		out[k] = v
	}
	return out
}

// fieldKind returns the kind the field layer gives a variable's values, or
// "" when the variable isn't sensitive. The manifest's sensitive map wins: its
// longest key that equals the variable path, or is a "."-separated suffix of
// it, decides ("none" removes a tag). Otherwise the variable's own name
// decides, from the default list.
func fieldKind(variable, name string, tags map[string]string) string {
	kind, tagged := tagKind(variable, tags)
	if tagged {
		if kind == parser.SensitiveNone {
			return ""
		}
		return kind
	}
	return defaultSensitive[strings.ToLower(name)]
}

// tagKind returns the manifest's sensitive tag of a variable path (see
// fieldKind; "none" included) and whether one applies.
func tagKind(variable string, tags map[string]string) (string, bool) {
	best, kind := -1, ""
	for key, k := range tags {
		if key == variable || strings.HasSuffix(variable, "."+key) {
			if len(key) > best || (len(key) == best && k < kind) {
				best, kind = len(key), k
			}
		}
	}
	return kind, best >= 0
}
