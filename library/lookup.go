package library

import "github.com/roc-ops/gottp/parser"

// ParsersFor returns the parsers of platform/softwareVersion runnable with the
// captures the caller has: each single-command parser whose command is in have,
// and each multi-input parser whose every input command is in have.
//
// platform and softwareVersion match by their cleaned form (parser.CleanName),
// the rule that names the library's folders, so the manifest's own spelling
// ("Example OS", "1.2(3)A"), the folder names ("example-os", "1-2-3-a") and
// any other spelling that cleans to them all find the same parsers. The
// loader refuses two spellings in one library that clean to the same folder,
// so the cleaned form names one platform and one software version. Only
// parsers filed under the exact version folder match: a parser for "unknown"
// is not returned for a known version, nor the other way round.
//
// Commands match exactly as the manifest writes them (Manifest.Command, and
// each value of Manifest.Inputs): no case folding, whitespace trimming,
// abbreviation or alias expansion. Commands in have that no parser reads, and
// repeats, are ignored.
//
// The parsers are returned sorted by folder (Parser.Dir), as Library.Parsers
// holds them, so the order is deterministic and doesn't depend on have's.
// A single-command parser and a multi-input parser that reads its command can
// both be returned. It returns nil when none match. Parsers that failed to
// load, or whose platform.yaml is broken, are never returned.
func (l *Library) ParsersFor(platform, softwareVersion string, have []string) []*parser.Parser {
	plat, ver := parser.CleanName(platform), parser.CleanName(softwareVersion)
	if plat == "" || ver == "" {
		return nil
	}
	has := make(map[string]bool, len(have))
	for _, c := range have {
		has[c] = true
	}
	var out []*parser.Parser
	for _, p := range l.Parsers {
		m := &p.Manifest
		if parser.CleanName(m.Platform) != plat || parser.CleanName(m.SoftwareVersion) != ver {
			continue
		}
		if runnable(m, has) {
			out = append(out, p)
		}
	}
	return out
}

// runnable reports whether every command m's parser reads is in has.
func runnable(m *parser.Manifest, has map[string]bool) bool {
	if !m.MultiInput() {
		return has[m.Command]
	}
	if len(m.Inputs) == 0 {
		return false
	}
	for _, cmd := range m.Inputs {
		if !has[cmd] {
			return false
		}
	}
	return true
}
