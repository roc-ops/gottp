package guard

import (
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// deviceNameRe is a value that looks like a device name: labels of
// letters and digits joined by "-" or ".", starting with a letter
// ("core-rtr1", "edge-sw2").
var deviceNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?:[-.][A-Za-z0-9]+)+$`)

// looksLikeHostname reports whether v, a whole captured value, looks like a
// host name: a device name with a digit in it, or a dotted name the guard
// flags in a file path (hostnameRe), and not a documentation domain.
func looksLikeHostname(v string) bool {
	if len(v) > 253 || documentationDomain(strings.ToLower(v)) {
		return false
	}
	if deviceNameRe.MatchString(v) && strings.ContainsAny(v, "0123456789") {
		return true
	}
	return hostnameRe.FindString(v) == v && v != ""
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
// captured value, and hostname when the whole value looks like one.
func valueKinds(v string) []string {
	var out []string
	for _, line := range strings.Split(v, "\n") {
		for _, h := range lineHits(line, false) {
			out = append(out, h.kind)
		}
	}
	if looksLikeHostname(strings.TrimSpace(v)) {
		out = append(out, KindHostname)
	}
	return out
}
