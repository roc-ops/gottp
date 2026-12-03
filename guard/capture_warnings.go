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

// hostShapedWords returns the words of v (split at white space, with
// surrounding punctuation and a sentence's final dot trimmed) that are
// shaped like a host name (hostShaped), in order, each once.
func hostShapedWords(v string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(v) {
		w = strings.TrimRight(strings.Trim(w, ",;:()[]{}<>\"'`!?"), ".")
		if hostShaped(w) && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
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
// (approve's gates report it).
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
		caps, err := p.Captures(s.Text)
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
