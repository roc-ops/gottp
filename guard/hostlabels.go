package guard

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"

	"github.com/roc-ops/gottp/parser"
)

// genericLabels are first labels of a host name that name a role, a
// service or a place in general, not one device ("www", "mail", "router"):
// the first label of www.corp-example.net is not a host name of its own.
var genericLabels = map[string]bool{
	"www": true, "www1": true, "www2": true, "web": true, "mail": true, "email": true, "smtp": true, "imap": true, "pop3": true,
	"mx": true, "dns": true, "ns": true, "ns1": true, "ns2": true, "ntp": true, "ntp1": true, "ntp2": true,
	"ftp": true, "sftp": true, "tftp": true, "ldap": true, "radius": true, "tacacs": true, "syslog": true, "snmp": true,
	"vpn": true, "proxy": true, "api": true, "portal": true, "login": true, "auth": true, "sso": true, "cdn": true,
	"localhost": true, "localdomain": true, "local": true, "intranet": true, "internal": true, "corp": true,
	"router": true, "switch": true, "firewall": true, "gateway": true, "host": true, "server": true, "device": true,
	"core": true, "edge": true, "access": true, "dist": true, "border": true, "spine": true, "leaf": true,
	"mgmt": true, "management": true, "console": true, "admin": true, "noc": true, "oob": true,
	"test": true, "prod": true, "stage": true, "staging": true, "dev": true, "lab": true, "home": true,
	"office": true, "remote": true, "backup": true, "primary": true, "secondary": true, "master": true, "slave": true,
	"example": true, "invalid": true, "unknown": true, "none": true, "default": true,
	"docs": true, "static": true, "assets": true, "files": true, "download": true, "update": true, "support": true,
	"help": true, "wiki": true, "git": true, "repo": true, "status": true, "monitor": true, "monitoring": true,
	// Public time and service names (time.google.com, pool.ntp.org,
	// tick.usno.navy.mil).
	"time": true, "timeserver": true, "clock": true, "tick": true, "tock": true, "pool": true, "ntp-pool": true,
	"stratum1": true, "sntp": true, "ptp": true, "gps": true, "relay": true, "smtp-relay": true, "mailhost": true,
	"resolver": true, "time-a": true, "time-b": true, "time-c": true, "time-d": true,
}

// genericLabel reports whether a first label is generic (genericLabels),
// also with a number after it ("time1", "ns3", "pool-2").
func genericLabel(l string) bool {
	l = strings.ToLower(l)
	if genericLabels[l] {
		return true
	}
	stem := strings.TrimRight(l, "0123456789")
	stem = strings.TrimRight(stem, "-_")
	return stem != l && stem != "" && genericLabels[stem]
}

//go:embed words/common.txt
var commonWordsText string

// commonWords are common English words and networking terms, lower case
// (guard/words/common.txt, about two thousand): the first label of a URL's
// or a public service's host (software., downloads., ocsp., registry.,
// github.), not a device's name.
var commonWords = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(commonWordsText, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, w := range strings.Fields(line) {
			out[w] = true
		}
	}
	return out
})

// commonWord reports whether a label of letters only is a common word
// (commonWords), also as a plural ("updates", "downloads", "registries").
// A label holding a digit, "-" or "_" ("core-rtr1", "sw2") never is.
func commonWord(l string) bool {
	l = strings.ToLower(l)
	for i := 0; i < len(l); i++ {
		if l[i] < 'a' || l[i] > 'z' {
			return false
		}
	}
	w := commonWords()
	switch {
	case w[l]:
		return true
	case strings.HasSuffix(l, "ies") && w[strings.TrimSuffix(l, "ies")+"y"]:
		return true
	case strings.HasSuffix(l, "es") && w[strings.TrimSuffix(l, "es")]:
		return true
	case strings.HasSuffix(l, "s") && w[strings.TrimSuffix(l, "s")]:
		return true
	}
	return false
}

// allowlistWords are the tags and functions of every template allowlist
// version, lower case ("group", "word", "orphrase"): a template's own
// words, never a host name.
var allowlistWords = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, v := range parser.AllowlistVersions() {
		a, err := parser.TemplateAllowlist(v)
		if err != nil {
			continue
		}
		for _, w := range append(append([]string(nil), a.Tags...), a.Functions...) {
			out[strings.ToLower(w)] = true
		}
	}
	return out
})

// hostLabel reports whether l is one label of a host name: letters,
// digits, "-" and "_".
func hostLabel(l string) bool {
	if l == "" {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !isAlnum(c) && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// HostLabels returns the label prefixes of a value the guard found that
// name the same host on their own: "core-rtr1" of core-rtr1.corp-example.net,
// and "core-rtr1" and "core-rtr1.site2" of
// core-rtr1.site2.corp-example.net (every prefix but the ones that only
// drop the top-level domain). A sample holding only the full name may
// have the bare name elsewhere (version evidence, a template's <doc>);
// the anonymizer replaces each such prefix as a host name value of its
// own, and the final check looks for it.
//
// Only a host name, a domain, or a value of any kind shaped like a host
// name (a description's "core-rtr1.lab") gives prefixes, and only when
// every label is letters, digits, "-" and "_" (not an address, an
// interface "Gi0/1.100", an email). A domain of two labels
// (corp-example.net) gives none unless its first label holds a digit: its
// first label names the organisation, not a host. A prefix is left out
// when it is too short or all digits to count as a copy (four characters
// at least, as the anonymizer's by-value rule), its first label is
// generic (genericLabels: "www", "mail", "router", "time", "pool", also
// with a number: "time1"; a common English or networking word of letters
// only, "software", "downloads", "ocsp", "github": commonWords; or a word
// of the template allowlist), it is an
// interface name (InterfaceShaped) or a documentation name ("example").
// A name under a documentation domain (time.example.net) gives none.
//
// A first label of letters only ("nyccore") still gives a label: device
// names are often written so, and a bare copy of one names the device as
// well as a hyphenated one does.
func HostLabels(kind, value string) []string {
	switch {
	case kind == KindHostname || kind == KindDomain:
	case kind == KindDescription || kind == KindUsername:
		if !hostShaped(value) {
			return nil
		}
	default:
		return nil
	}
	labels := strings.Split(strings.TrimSuffix(value, "."), ".")
	n := len(labels)
	if n < 2 {
		return nil
	}
	for _, l := range labels {
		if !hostLabel(l) {
			return nil
		}
	}
	first := labels[0]
	letter := strings.IndexFunc(first, func(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }) >= 0
	if !letter {
		return nil
	}
	if kind == KindDomain && n == 2 && !strings.ContainsAny(first, "0123456789") {
		return nil
	}
	lower := strings.ToLower(first)
	if genericLabel(lower) || commonWord(lower) || allowlistWords()[lower] || InterfaceShaped(first) || documentationDomain(lower) || documentationDomain(value) {
		return nil
	}
	var out []string
	for k := 1; k <= max(1, n-2); k++ {
		p := strings.Join(labels[:k], ".")
		if !byValue(p) || InterfaceShaped(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// promptRe is a line starting with a device's command-line prompt, the
// device name in groups 1 to 5 by vendor shape:
//
//	core-rtr1#show version            Cisco IOS, NX-OS, Arista EOS
//	core-rtr1(config-if)#exit         (a configuration mode)
//	RP/0/RSP0/CPU0:core-rtr1#show     Cisco IOS XR
//	admin@core-rtr1> show version     Juniper Junos (user@host)
//	A:core-rtr1# show router          Nokia SR OS (*A:, B:, admin@)
//	<core-rtr1>display version        Huawei VRP, H3C Comware
//	[~core-rtr1]display               Huawei VRP (system view)
//
// A command follows the prompt (group 6: a common command word, so
// "Note> see below" isn't one), or the prompt ends the line; PromptHosts
// takes a prompt that ends the line only when its name holds a digit,
// since "Total>" ends lines too, and never a bare "<name>" or "[name]"
// (XML and INI lines: "<ipv4>", "[sw-1.conf]") but Huawei's "[~name]".
// A "<name>" closed later on the line ("<command>show version</command>")
// is an XML element, not a prompt.
var promptRe = regexp.MustCompile(`^(?:` +
	`(?:RP/[0-9]+/[A-Za-z0-9]+/CPU[0-9]+:)?([A-Za-z][A-Za-z0-9_.-]*)(?:\([A-Za-z0-9_./:-]*\))?[#>]` +
	`|[A-Za-z][A-Za-z0-9_.-]*@([A-Za-z][A-Za-z0-9_.-]*)(?:\([A-Za-z0-9_./:-]*\))?[#>%]` +
	`|\*?[AB]:(?:[A-Za-z][A-Za-z0-9_.-]*@)?([A-Za-z][A-Za-z0-9_.-]*)(?:>[A-Za-z0-9_>-]*)?[#>$]` +
	`|<([A-Za-z][A-Za-z0-9_.-]*)>` +
	`|\[[~*]?([A-Za-z][A-Za-z0-9_.-]*)\]` +
	`)(?:\s*$|\s*(` + promptCommands + `)\b)`)

// promptConfigRe is a Cisco-style prompt in a configuration mode
// ("core-rtr1(config)#", "core-rtr1(config-if)#"), the device name in
// group 1. It is a prompt whatever follows it: a configuration command
// ("interface Gi0/1", "description uplink") is no promptCommands word.
var promptConfigRe = regexp.MustCompile(`^(?:RP/[0-9]+/[A-Za-z0-9]+/CPU[0-9]+:)?([A-Za-z][A-Za-z0-9_.-]*)\(config[A-Za-z0-9_./:-]*\)#`)

// promptCommands are the command words a prompt is taken before.
const promptCommands = `show|sh|sho|display|dis|disp|more|terminal|term|ping|traceroute|run|admin|monitor|request|file|dir|` +
	`configure|conf|exit|end|commit|copy|write|reload|enable|environment|info|get|tools|cat|ls|system-view|quit|return|undo`

// configWords are words of a configuration mode or a command, not a
// device's name, also with a number after them ("interface1#",
// "config1#").
var configWords = map[string]bool{
	"interface": true, "interfaces": true, "int": true, "intf": true, "if": true, "subif": true, "config": true,
	"configure": true, "conf": true, "configuration": true, "line": true, "vty": true, "con": true, "aux": true,
	"policy": true, "policy-map": true, "class": true, "class-map": true, "route-map": true, "route": true,
	"vrf": true, "bgp": true, "ospf": true, "isis": true, "rip": true, "eigrp": true, "mpls": true, "aaa": true,
	"logging": true, "system": true, "context": true, "controller": true, "port": true, "slot": true,
	"module": true, "card": true, "member": true, "session": true, "terminal": true, "term": true, "tty": true,
	"prompt": true, "hostname": true, "cli": true, "shell": true,
}

// configWord reports whether w is a configuration-mode word, alone or
// with a number after it (configWords), or a default device name
// (genericPrompts; with a number, "router1" and "switch-2" may be names a
// person gave).
func configWord(w string) bool {
	l := strings.ToLower(w)
	stem := strings.TrimRight(strings.TrimRight(l, "0123456789"), "-_")
	return configWords[l] || configWords[stem] || genericPrompts[l]
}

// genericPrompts are device names that come with a device, not ones a
// person gave it ("Router", "Switch", "HUAWEI").
var genericPrompts = map[string]bool{
	"router": true, "switch": true, "huawei": true, "h3c": true, "cisco": true, "juniper": true, "arista": true,
	"nokia": true, "localhost": true, "ruijie": true, "hp": true, "procurve": true, "dlink": true, "mikrotik": true,
	"fortigate": true, "firewall": true, "ap": true, "ios": true, "nxos": true, "eos": true, "junos": true,
	"vrp": true, "config": true, "edit": true, "root": true, "admin": true, "user": true, "ce": true,
}

// PromptHosts returns the device names in the command-line prompts of
// text, a sample or its version evidence, in order, each once: "core-rtr1"
// of "core-rtr1#show version", "RP/0/RSP0/CPU0:core-rtr1#",
// "admin@core-rtr1> show", "A:core-rtr1#", "<core-rtr1>" and
// "[~core-rtr1]" (promptRe), and the label prefixes of a dotted one
// (HostLabels). A sample's own prompt names the device it was captured
// on, though no template captures it. A device's default name
// ("Router", "Switch", "HUAWEI"), a generic one, a configuration-mode
// word ("interface1", "config1": configWords), an interface name and a
// name of fewer than four characters are not taken.
//
// It reads text only and runs no template, so it can run over samples
// whose template no person approved.
func PromptHosts(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		for _, p := range linePrompts(strings.TrimRight(line, "\r")) {
			for _, w := range p.names {
				if !seen[w] {
					seen[w] = true
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// linePrompt is a device name of a line's prompt: its column (0-based
// bytes), and the names PromptHosts takes from it, the name first when it
// takes it, then its label prefixes.
type linePrompt struct {
	col   int
	names []string
}

// promptName reports whether PromptHosts takes w as a device name.
func promptName(w string) bool {
	if !byValue(w) || InterfaceShaped(w) {
		return false
	}
	l := strings.ToLower(w)
	return !configWord(w) && !genericLabels[l] && !allowlistWords()[l] && !documentationDomain(l)
}

// linePrompts returns the device names of a line's prompt (see
// PromptHosts), with where each name stands in the line.
func linePrompts(line string) []linePrompt {
	m := promptRe.FindStringSubmatchIndex(line)
	if m == nil {
		c := promptConfigRe.FindStringSubmatchIndex(line)
		if c == nil {
			return nil
		}
		// As a prompt before a command (group 6).
		m = []int{c[0], c[1], c[2], c[3], -1, -1, -1, -1, -1, -1, -1, -1, 0, 0}
	}
	group := func(i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return line[m[2*i]:m[2*i+1]]
	}
	command := m[12] >= 0
	var out []linePrompt
	for i := 1; i <= 5; i++ {
		g := group(i)
		if g == "" {
			continue
		}
		g = strings.TrimRight(g, ".-_")
		if !command && !strings.ContainsAny(g, "0123456789") {
			continue
		}
		// "<name>" and "[name]" end lines of XML and INI files too:
		// alone on a line, only Huawei's "[~name]" is a prompt.
		if !command && (group(4) != "" || (group(5) != "" && !strings.HasPrefix(line, "[~") && !strings.HasPrefix(line, "[*"))) {
			continue
		}
		// "<command>show version</command>" is an XML element, not a
		// Huawei prompt: the element closes on the line.
		if group(4) != "" && strings.Contains(line[m[1]:], "</") {
			continue
		}
		p := linePrompt{col: m[2*i]}
		for _, w := range append([]string{g}, HostLabels(KindHostname, g)...) {
			if promptName(w) {
				p.names = append(p.names, w)
			}
		}
		if len(p.names) > 0 {
			out = append(out, p)
		}
	}
	return out
}
