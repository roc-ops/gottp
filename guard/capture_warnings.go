package guard

import (
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// deviceNameRe is a word that looks like a device name: labels of
// letters and digits joined by "-", "." or "_", starting with a letter
// ("core-rtr1", "edge_sw2").
var deviceNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?:[-._][A-Za-z0-9]+)+$`)

// alnumWordRe is a single word of letters and digits ("NYCCORE01").
var alnumWordRe = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// hostShaped reports whether w is shaped like a host name: letters and
// digits joined by "-", "." or "_", starting with a letter, with a digit
// ("core-rtr1", "edge_sw2", "r1.example"). An everyday word ("admin",
// "Management") never is. The anonymizer's glued-copy check
// (glueCheckedValue) and the words it takes out of a description or
// username (hostShapedWords) use it, and so does looksLikeHostname.
func hostShaped(w string) bool {
	return deviceNameRe.MatchString(w) && strings.ContainsAny(w, "0123456789")
}

// hostShapedWords returns the words of v that are shaped like a host name
// (hostShaped), in order, each once: each white-space-separated word (with
// surrounding punctuation and a sentence's final dot trimmed) when it is
// host-shaped itself, and every host-shaped piece of it, split at each
// character outside [A-Za-z0-9.-] (so at ":", "/" and "_"): "core-rtr1" of
// "core-rtr1:Gi0/1", "core-rtr1/Gi0/1" and "TO_CORE-RTR1" (which is
// host-shaped whole, too). An interface name (InterfaceShaped:
// "Port-channel1", "Gi0/1") is never taken.
func hostShapedWords(v string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(w string) {
		if hostShaped(w) && !InterfaceShaped(w) && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	for _, w := range strings.Fields(v) {
		w = strings.TrimRight(strings.Trim(w, ",;:()[]{}<>\"'`!?"), ".")
		add(w)
		for _, piece := range strings.FieldsFunc(w, func(r rune) bool { return !hostPieceRune(r) }) {
			add(strings.Trim(piece, ".-"))
		}
	}
	return out
}

// hostPieceRune reports whether r may be part of a host name piece of a
// word: an ASCII letter or digit, ".", or "-".
func hostPieceRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-'
}

// interfaceRe is an interface name: a common interface type, in full or
// abbreviated, then its number ("Port-channel1", "Gi0/1", "Ethernet1/1",
// "Vlan100", "lo0"). A hyphen before the number is allowed only after a
// full name of more than one word ("Port-channel-1", "Bundle-Ether-1"), or
// when a "/" follows the number (Junos: "ge-0/0/0.0", SR Linux:
// "ethernet-1/1"): "mgmt-01", "se-1", "lo-1" and "vlan-10" are host names,
// not interfaces. The number's first part has no leading zero ("mgmt0",
// not "mgmt01", which is a host name). A few vendor forms are written out:
// Junos "irb.100", Nokia "lag-10", IOS XR "MgmtEth0/RSP0/CPU0/0".
// TestInterfaceNamesByVendor lists the names it must and mustn't match.
var interfaceRe = regexp.MustCompile(`(?i)^(?:` +
	`(?:` + interfaceMultiWord + `)-?` + interfaceNumber +
	`|(?:` + interfaceMultiWord + `|` + interfaceOneWord + `)` + interfaceNumber +
	`|(?:` + interfaceMultiWord + `|` + interfaceOneWord + `|` + interfaceSlashOnly + `)-` + interfaceFirst + `/[0-9]+(?:[/.:][0-9]+)*` +
	`|(?:irb|vlan)\.[0-9]+` +
	`|lag-` + interfaceFirst + `(?::[0-9]+)?` +
	`|mgmteth` + interfaceFirst + `/r?s?p[0-9]+/cpu[0-9]+/[0-9]+` +
	`)$`)

const (
	// interfaceMultiWord are the full interface type names of more than
	// one word.
	interfaceMultiWord = `fastethernet|gigabitethernet|tengigabitethernet|twentyfivegigabitethernet|twentyfivegige|fortygigabitethernet|fortygige|fiftygige|` +
		`hundredgigabitethernet|hundredgige|twohundredgige|fourhundredgige|tengige|appgigabitethernet|` +
		`port-channel|portchannel|bundle-ether|virtual-template|tunnel-ip|tunnel-te`
	// interfaceOneWord are the other interface types, in full or
	// abbreviated.
	interfaceOneWord = `ethernet|loopback|vlan|tunnel|serial|mgmt|management|nve|bvi|irb|dialer|vxlan|fxp|reth|` +
		`ae|xe|ge|et|eth|gi|gig|te|ten|tw|twe|fa|fo|fh|hu|po|lo|tu|be|vl|se|mg|ma`
	// interfaceSlashOnly are interface types taken only before a hyphen
	// and a slashed number (Junos "gr-0/0/0", "lt-0/0/0"; Nokia
	// "esat-1/1/1").
	interfaceSlashOnly = `gr|lt|esat`
	// interfaceFirst is the first number of an interface: no leading zero.
	interfaceFirst = `(?:0|[1-9][0-9]*)`
	// interfaceNumber is an interface number: "1", "0/1", "1/0/1.100".
	interfaceNumber = interfaceFirst + `(?:[/.:][0-9]+)*`
)

// InterfaceShaped reports whether w is shaped like an interface name: a
// common interface type, in full or abbreviated, then its number
// ("Port-channel1", "Gi0/1", "Ethernet1/1", "ge-0/0/0"; interfaceRe).
// Such a word of a description or username is not a host name value: it is
// never taken out of one, and a description or username value that is
// one doesn't count in the final check before serving (FinalValue). A
// value a hostname, domain or serial field captured always counts.
func InterfaceShaped(w string) bool {
	return interfaceRe.MatchString(w)
}

// looksLikeHostname reports whether w, one word of a captured value, looks
// like a host name: a single word of letters and digits holding both
// ("NYCCORE01", "rtr01", "SW01"), a device name with a digit or an
// underscore in it ("core-rtr1", "edge_sw2"), or a dotted name the guard
// flags in a file path (hostnameRe); and not a documentation domain. A
// pure number never does. Interface names ("Port-channel1", "Ethernet1")
// do too: the warning never blocks, so some noise is accepted.
func looksLikeHostname(w string) bool {
	if w == "" || len(w) > 253 || documentationDomain(strings.ToLower(w)) {
		return false
	}
	digit := strings.ContainsAny(w, "0123456789")
	letter := strings.IndexFunc(w, func(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }) >= 0
	if alnumWordRe.MatchString(w) {
		return digit && letter
	}
	if hostShaped(w) || (deviceNameRe.MatchString(w) && strings.Contains(w, "_")) {
		return true
	}
	return hostnameRe.FindString(w) == w
}

// CaptureWarnings is approve's warning about a model-made template (its
// provenance generator is heuristic, model or hybrid): each captured
// variable of the samples being approved (sample, or every sample when "")
// whose values the guard's pattern layer flags (an IPv4 or IPv6 address,
// a MAC, an email address or a secret), or that look like a host name,
// when the variable has neither a name the field layer recognises
// (DefaultSensitive) nor a sensitive: tag in the manifest (any tag,
// "none" included). A model chose the template's variable names, and the
// guard and the anonymizer find values through them: a host name captured
// into a variable named x is invisible to both.
//
// It returns one warning per variable and kind, sorted, and never a value.
// A person-made parser gets none. It never blocks: the person can add a
// tag, or approve anyway. A sample the template can't read is skipped
// (approve's gates report it). A multi-input parser's sample set is parsed
// as one set (parser.CaptureInputs), so its warnings cover every capture;
// like every warning, they name the variable and the kind, not the
// capture.
func CaptureWarnings(p *parser.Parser, sample string) ([]parser.CaptureWarning, error) {
	switch p.Manifest.Provenance.Generator {
	case parser.GeneratorHeuristic, parser.GeneratorModel, parser.GeneratorHybrid:
	default:
		return nil, nil
	}
	tags := p.Manifest.Sensitive
	tagged := func(variable string) bool {
		for key := range tags {
			if key == variable || strings.HasSuffix(variable, "."+key) {
				return true
			}
		}
		return false
	}
	seen := map[parser.CaptureWarning]bool{}
	var out []parser.CaptureWarning
	for _, s := range p.Samples {
		if sample != "" && s.Name != sample {
			continue
		}
		caps, err := sampleCaptures(p, &s)
		if err != nil {
			continue
		}
		for _, c := range caps {
			if defaultSensitive[strings.ToLower(c.Name)] != "" || tagged(c.Variable) {
				continue
			}
			for _, kind := range valueKinds(c.Value) {
				w := parser.CaptureWarning{Variable: c.Variable, Kind: kind}
				if !seen[w] {
					seen[w] = true
					out = append(out, w)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Variable != out[j].Variable {
			return out[i].Variable < out[j].Variable
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

// valueKinds returns the kinds of the values the pattern layer finds in a
// captured value, and hostname when a word of it looks like one
// (looksLikeHostname): each whitespace-separated word is tested on its own,
// so "uplink to core-rtr1" is one. A word the pattern layer finds whole (an
// address, a MAC) keeps its own kind only.
func valueKinds(v string) []string {
	var out []string
	whole := map[string]bool{}
	for _, line := range strings.Split(v, "\n") {
		for _, h := range lineHits(line, false) {
			out = append(out, h.kind)
			whole[h.value] = true
		}
	}
	for _, w := range strings.Fields(v) {
		w = strings.Trim(w, ",;:()[]{}<>\"'`")
		if !whole[w] && looksLikeHostname(w) {
			return append(out, KindHostname)
		}
	}
	return out
}

// sampleCaptures returns the captured values of s: its one text, or its
// set of captures for a multi-input parser.
func sampleCaptures(p *parser.Parser, s *parser.Sample) ([]parser.Capture, error) {
	if !p.Manifest.MultiInput() {
		return p.Captures(s.Text)
	}
	set := make(map[string][]byte, len(s.Inputs))
	for _, in := range s.Inputs {
		set[in.Input] = in.Text
	}
	return p.CaptureInputs(set)
}
