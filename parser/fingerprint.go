package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// Failure fingerprints (Failure.Fingerprint, FailureReport.Fingerprint)
// are stable keys for a problem: tools that file issues from failures use
// them to count a recurring problem instead of filing it again. A
// fingerprint is "fp1:" and the first 32 hex digits of the SHA-256 of a
// JSON array of strings (encoding/json, no spaces):
//
//	["gottp-failure-fingerprint/1", platform, kind, id, input, rule, where, ...]
//
// platform is the manifest's platform, cleaned (CleanName); kind is
// "command" with id the command stem, or "name" with id a multi-input
// parser's cleaned name (ADR 0004's identity: no software version); input
// is Failure.Input ("" for none); rule is Failure.Rule. where and what
// follows say where the problem is, by the first that applies:
//
//   - "output-paths", then the sorted, de-duplicated paths of the
//     differences (an output mismatch), each with array indexes dropped
//     and any key that isn't a word of the template or schema written "*";
//   - "schema-node", group, path, field: a gate 2 validation error's
//     template group (its "[...]" and trailing "*" removed), schema node
//     path (list predicates and indexes removed) and field, with any part
//     that isn't a word of the template or schema written "*";
//   - "template-line", the group path of the template line (groupPath;
//     "" outside a group) and "sha256:" with the SHA-256 hex of its text
//     (Failure.TemplateText, trailing whitespace and "\r" trimmed);
//   - "none": no location applies (an unmatched sample line, a parse
//     error), so all such failures of a rule on one parser share a key.
//
// The message, sample name, line numbers, sample text and any value never
// go in. A report's combined fingerprint is the same form over
// ["gottp-report-fingerprint/1", fingerprint, ...] with its failures'
// fingerprints sorted and de-duplicated.
const (
	fingerprintScheme       = "gottp-failure-fingerprint/1"
	reportFingerprintScheme = "gottp-report-fingerprint/1"
	fingerprintPrefix       = "fp1:"
)

// fingerprinter computes the fingerprints of one parser's failures.
type fingerprinter struct {
	identity []string
	// groups maps a template line (a group tag or one of its pattern
	// lines) to its group's path.
	groups map[int]string
	// words are the words of the template and schema: the only keys and
	// node names a fingerprint keeps, so no sample value reaches it.
	words map[string]bool
	// lines are the template's lines, for a failure with a template line
	// and no text.
	lines []string
}

func newFingerprinter(p *Parser, info *templateInfo) *fingerprinter {
	m := p.Manifest
	fp := &fingerprinter{groups: map[int]string{}, words: map[string]bool{}}
	if m.MultiInput() {
		fp.identity = []string{CleanName(m.Platform), "name", CleanName(m.Name)}
	} else {
		fp.identity = []string{CleanName(m.Platform), "command", m.CommandStem}
	}
	if info != nil {
		fp.lines = info.lines
		var walk func(g *tmplGroup)
		walk = func(g *tmplGroup) {
			path := groupPath(g)
			if g.tagLine > 0 {
				fp.groups[g.tagLine] = path
			}
			for _, l := range g.lines {
				if l.number > 0 {
					fp.groups[l.number] = path
				}
			}
			for _, c := range g.children {
				walk(c)
			}
		}
		for _, g := range info.groups {
			walk(g)
		}
	}
	for _, text := range [][]byte{p.Template, p.Schema} {
		for _, w := range strings.FieldsFunc(string(text), notWordRune) {
			fp.words[w] = true
		}
	}
	return fp
}

func notWordRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
}

// stamp sets the fingerprint of every failure of fs that has none.
func (fp *fingerprinter) stamp(fs []Failure) {
	for i := range fs {
		if fs[i].Fingerprint == "" {
			fs[i].Fingerprint = fp.of(&fs[i])
		}
	}
}

// of is f's fingerprint.
func (fp *fingerprinter) of(f *Failure) string {
	in := append([]string{fingerprintScheme}, fp.identity...)
	in = append(in, f.Input, f.Rule)
	v := f.Validation
	switch {
	case len(f.Differences) > 0:
		in = append(in, "output-paths")
		var paths []string
		for _, d := range f.Differences {
			p := fp.pointerShape(d.Path)
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
		slices.Sort(paths)
		in = append(in, paths...)
	case v != nil && (v.Path != "" || v.Field != "" || v.Group != ""):
		group, _, _ := strings.Cut(v.Group, "[")
		in = append(in, "schema-node", fp.word(strings.TrimRight(group, "*")), fp.nodeShape(v.Path), fp.word(v.Field))
	case f.TemplateText != "" || f.TemplateLine > 0:
		text := f.TemplateText
		if text == "" && f.TemplateLine <= len(fp.lines) {
			text = fp.lines[f.TemplateLine-1]
		}
		text = strings.TrimRight(text, " \t\r\n")
		sum := sha256.Sum256([]byte(text))
		in = append(in, "template-line", fp.groups[f.TemplateLine], "sha256:"+hex.EncodeToString(sum[:]))
	default:
		in = append(in, "none")
	}
	return fingerprintHash(in)
}

// combined is the combined fingerprint of fs: "" when fs is empty.
func combinedFingerprint(fs []Failure) string {
	var fps []string
	for _, f := range fs {
		if f.Fingerprint != "" && !slices.Contains(fps, f.Fingerprint) {
			fps = append(fps, f.Fingerprint)
		}
	}
	if len(fps) == 0 {
		return ""
	}
	slices.Sort(fps)
	return fingerprintHash(append([]string{reportFingerprintScheme}, fps...))
}

func fingerprintHash(in []string) string {
	b, err := json.Marshal(in)
	if err != nil {
		panic(err) // a []string always marshals
	}
	sum := sha256.Sum256(b)
	return fingerprintPrefix + hex.EncodeToString(sum[:])[:32]
}

// TemplateDigest is "sha256:" and the SHA-256 of data, as
// FailureReport.TemplateDigest and a sample's records (SampleRecord) write
// a template's (or schema's) digest.
func TemplateDigest(data []byte) string { return templateDigest(data) }

// templateDigest is FailureReport.TemplateDigest of template.
func templateDigest(template []byte) string {
	sum := sha256.Sum256(template)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// word is s when it is a word of the template or schema (or empty), and
// "*" otherwise: a name the data gave, such as a dynamic path key.
func (fp *fingerprinter) word(s string) string {
	if s == "" || fp.words[s] {
		return s
	}
	return "*"
}

// pointerShape is a JSON Pointer with array indexes (and any other
// all-digit token) dropped and every other token not a word of the
// template or schema written "*".
func (fp *fingerprinter) pointerShape(ptr string) string {
	var b strings.Builder
	if ptr == "" {
		return ""
	}
	for _, tok := range strings.Split(ptr[1:], "/") {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		if allDigits(tok) {
			continue
		}
		b.WriteString("/" + EscapePointerToken(fp.word(tok)))
	}
	return b.String()
}

// nodeShape is a schema node path with list predicates ("[...]") and
// all-digit steps dropped, and each step's parts ("prefix:name") not a
// word of the template or schema written "*".
func (fp *fingerprinter) nodeShape(path string) string {
	// Drop predicates, minding quotes: a key value may hold "]" or "/".
	var plain strings.Builder
	depth, quote := 0, rune(0)
	for _, r := range path {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case depth > 0 && (r == '\'' || r == '"'):
			quote = r
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			plain.WriteRune(r)
		}
	}
	lead := strings.HasPrefix(path, "/")
	var steps []string
	for _, step := range strings.Split(plain.String(), "/") {
		if step == "" || allDigits(step) {
			continue
		}
		parts := strings.Split(step, ":")
		for i, p := range parts {
			parts[i] = fp.word(p)
		}
		steps = append(steps, strings.Join(parts, ":"))
	}
	out := strings.Join(steps, "/")
	if lead {
		out = "/" + out
	}
	return out
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
