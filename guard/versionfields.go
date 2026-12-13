package guard

import (
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/parser"
)

// A software version such as 9.12.4.37 has the shape of an IPv4 address.
// Where a library's own files hold it as a version, the address rules
// (IPv4, IPv6) skip it (#862); every other rule still applies, and so does
// every rule everywhere else in those files. The places are found by key
// and by place in the library's layout (ADR 0005), never by what the value
// looks like:
//
//   - a parser manifest's software_version, and each sample's
//     (samples.<sample>.software_version), in <platform>/<version>/<parser>/manifest.yaml;
//   - a command file's samples.<version>.<sample>.software_version, in
//     <platform>/commands/<command>/command.yaml;
//   - a version list's software_version and based_on, in
//     <platform>/versions/<v>.yaml (versionList);
//
// each in a platform folder at the top of the scanned file system that
// holds platform.yaml (not a dot folder). A file gottp makes to leave the
// machine (Outgoing) names its own: VersionNames and VersionFields. Only
// a value that is a version (VersionToken) is skipped, and a name only
// when it is its version's cleaned form (versionNamed).

// VersionField is where an outgoing file holds a software version as a
// version: the address rules skip exactly that value there.
type VersionField struct {
	// Pointer is the value's place: a JSON Pointer (RFC 6901) in a .json
	// file, or the same path of keys and sequence indexes in a .yaml file
	// ("/versions/0/software_version").
	Pointer string
	// Offset is where in the value (a string's decoded text) the version
	// starts; 0 for a value that is the version.
	Offset int
	// Value is the version as it is there.
	Value string
}

// VersionName is an outgoing path (the file's, or a folder above it)
// named after a software version: its name (a file's without its
// extension) is the version's cleaned form (parser.CleanName).
type VersionName struct {
	Path    string
	Version string
}

// Names in a library's layout: library.CommandsDir, library.CommandFile.
const (
	libraryCommandsDir = "commands"
	libraryCommandFile = "command.yaml"
)

// libraryVersionKeys returns the keys (with "*" for any key) of the
// fields of a library file that hold a software version as a version, or
// nil for a file with none or one outside the layout.
func (s *scanner) libraryVersionKeys(p string) [][]string {
	if s.versionList(p) {
		return [][]string{{"software_version"}, {"based_on"}}
	}
	parts := strings.Split(p, "/")
	if len(parts) != 4 || !s.platformFolder(parts[0]) {
		return nil
	}
	for _, part := range parts {
		if strings.HasPrefix(part, ".") {
			return nil
		}
	}
	switch {
	case parts[3] == parser.ManifestFile && s.parserDirs[path.Dir(p)]:
		return [][]string{{"software_version"}, {"samples", "*", "software_version"}}
	case parts[1] == libraryCommandsDir && parts[3] == libraryCommandFile:
		return [][]string{{"samples", "*", "*", "software_version"}}
	}
	return nil
}

// platformFolder reports whether dir, a folder at the top of the scanned
// file system, holds platform.yaml.
func (s *scanner) platformFolder(dir string) bool {
	if strings.HasPrefix(dir, ".") {
		return false
	}
	fi, err := fs.Stat(s.fsys, dir+"/"+libraryPlatformFile)
	return err == nil && fi.Mode().IsRegular()
}

// versionSpan is a software version in a text: on line (0-based), from
// byte col, value.
type versionSpan struct {
	line, col int
	value     string
}

// versionHit reports whether a hit on line is in a software version of
// spans: an address within one (all of 9.12.4.37, or the 9.12.4.37 of
// v9.12.4.37).
func versionHit(spans []versionSpan, line int, h hit) bool {
	if h.kind != KindIPv4 && h.kind != KindIPv6 {
		return false
	}
	for _, sp := range spans {
		if sp.line == line && within(h.col, len(h.value), []hit{{col: sp.col, value: sp.value}}) {
			return true
		}
	}
	return false
}

// yamlVersionSpans returns where, in a YAML text, the scalars at keys
// (a path of mapping keys, "*" for any, and sequence indexes) are. Only a
// plain or quoted scalar on one line, whose text is its value as it
// stands and which is a version (VersionToken), counts; each of a key
// given twice is judged on its own; a text that doesn't parse has none.
func yamlVersionSpans(data []byte, keys [][]string) []versionSpan {
	var doc yaml.Node
	if len(keys) == 0 || yaml.Unmarshal(data, &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	var out []versionSpan
	var walk func(n *yaml.Node, path []string)
	walk = func(n *yaml.Node, path []string) {
		if len(path) == 0 {
			if sp, ok := scalarSpan(lines, n); ok {
				out = append(out, sp)
			}
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind == yaml.ScalarNode && k.Tag != "!!merge" && (path[0] == "*" || k.Value == path[0]) {
					walk(n.Content[i+1], path[1:])
				}
			}
		case yaml.SequenceNode:
			// "*" is any mapping key, never an item: a layout's samples
			// are mappings.
			for i, c := range n.Content {
				if strconv.Itoa(i) == path[0] {
					walk(c, path[1:])
				}
			}
		}
	}
	for _, k := range keys {
		walk(doc.Content[0], k)
	}
	return out
}

// scalarSpan returns where a scalar's value stands in lines.
func scalarSpan(lines []string, n *yaml.Node) (versionSpan, bool) {
	if n.Kind != yaml.ScalarNode || !VersionToken(n.Value) || n.Line < 1 || n.Line > len(lines) {
		return versionSpan{}, false
	}
	quoted := 0
	switch n.Style {
	case 0, yaml.TaggedStyle:
	case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
		quoted = 1
	default:
		return versionSpan{}, false
	}
	line := lines[n.Line-1]
	// The column counts characters; the hits' columns are bytes.
	col := 0
	for c := 1; c < n.Column; c++ {
		if col >= len(line) {
			return versionSpan{}, false
		}
		_, size := utf8.DecodeRuneInString(line[col:])
		col += size
	}
	col += quoted
	if col+len(n.Value) > len(line) || line[col:col+len(n.Value)] != n.Value {
		return versionSpan{}, false
	}
	return versionSpan{line: n.Line - 1, col: col, value: n.Value}, true
}

// pointerTokens splits a JSON Pointer into its unescaped tokens.
func pointerTokens(ptr string) ([]string, error) {
	if !strings.HasPrefix(ptr, "/") {
		return nil, fmt.Errorf("%q is not a JSON Pointer", ptr)
	}
	keys := strings.Split(ptr[1:], "/")
	for i, k := range keys {
		keys[i] = unescapePointer(k)
	}
	return keys, nil
}

// outgoingYAMLSpans returns where an outgoing YAML text holds the
// software versions its producer names: each field's value, at its
// offset, must be the version.
func outgoingYAMLSpans(data []byte, fields []VersionField) []versionSpan {
	var out []versionSpan
	for _, f := range fields {
		keys, err := pointerTokens(f.Pointer)
		if err != nil || !VersionToken(f.Value) {
			continue
		}
		for _, sp := range yamlVersionSpans(data, [][]string{keys}) {
			if f.Offset+len(f.Value) <= len(sp.value) && sp.value[f.Offset:f.Offset+len(f.Value)] == f.Value {
				out = append(out, versionSpan{line: sp.line, col: sp.col + f.Offset, value: f.Value})
			}
		}
	}
	return out
}

// jsonVersionHit reports whether a hit in a JSON leaf's (one-line) text
// is in a software version its producer names (the field's value, at
// its offset, must be the version).
func jsonVersionHit(fields []VersionField, l jsonLeaf, h hit) bool {
	if l.isKey || strings.ContainsAny(l.value, "\r\n") || (h.kind != KindIPv4 && h.kind != KindIPv6) {
		return false
	}
	for _, f := range fields {
		if f.Pointer == l.pointer && VersionToken(f.Value) && f.Offset+len(f.Value) <= len(l.value) && l.value[f.Offset:f.Offset+len(f.Value)] == f.Value &&
			within(h.col, len(h.value), []hit{{col: f.Offset, value: f.Value}}) {
			return true
		}
	}
	return false
}

// checkVersionNaming checks an outgoing file's VersionNames and
// VersionFields.
func checkVersionNaming(f Outgoing) error {
	for _, n := range f.VersionNames {
		if !fs.ValidPath(n.Path) || (n.Path != f.Path && !strings.HasPrefix(f.Path, n.Path+"/")) {
			return fmt.Errorf("%s: version name %q is not the file's path or a folder above it", f.Path, n.Path)
		}
		if n.Version == "" {
			return fmt.Errorf("%s: version name %q has no version", f.Path, n.Path)
		}
	}
	if len(f.VersionFields) > 0 && path.Ext(f.Path) != ".json" && path.Ext(f.Path) != ".yaml" {
		return fmt.Errorf("%s: version fields are for a .json or .yaml file", f.Path)
	}
	for _, v := range f.VersionFields {
		if _, err := pointerTokens(v.Pointer); err != nil {
			return fmt.Errorf("%s: version field: %v", f.Path, err)
		}
		if v.Value == "" || v.Offset < 0 {
			return fmt.Errorf("%s: version field %s has no version", f.Path, v.Pointer)
		}
	}
	return nil
}

// VersionToken reports whether the address rules (IPv4, IPv6) skip s
// where a library's files hold it as a software version, or name a file
// or folder after it (#862): s is one token (no white space or control
// character) holding exactly one address the pattern layer flags, as a
// text or, dashed, as a name, and nothing but the token's start or end, a
// letter, '-' or '_' touches that address. So 9.12.4.37, v9.12.4.37,
// R9.12.4.37, 9.12.4.37-x, fd00::1:2 and 9-12-4-37 are versions; mgmt
// 10.1.2.3, http://10.1.2.3/x, a/10.1.2.3, 10.1.2.3:22, (10.1.2.3) and
// 9.12.4.37-10.1.2.3 are not, and are scanned as any value. Every other
// rule (a MAC, an email, a host name) applies to a version as before.
func VersionToken(s string) bool {
	return versionLike(s, false)
}

// VersionNameSkips reports whether the address rules skip name, a name
// made from a software version (the version as given, or its cleaned
// form, parser.CleanName): name is a version (VersionToken), and when it
// is the cleaned form, the version as given is one token holding at most
// one address, bounded as VersionToken says (9_12_4_37 names 9-12-4-37;
// "9.12.4.37 mgmt 10.1.2.3" names nothing the rules skip).
func VersionNameSkips(version, name string) bool {
	switch {
	case !VersionToken(name):
		return false
	case name == version:
		return true
	}
	return name == parser.CleanName(version) && versionLike(version, true)
}

// versionLike is VersionToken, also taking a token with no address with
// none.
func versionLike(s string, none bool) bool {
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	var addrs []hit
	for _, h := range lineHits(s, false) {
		if h.kind == KindIPv4 || h.kind == KindIPv6 {
			addrs = append(addrs, h)
		}
	}
	for _, h := range dashedHits(s, false) {
		if (h.kind == KindIPv4 || h.kind == KindIPv6) && !within(h.col, len(h.value), addrs) {
			addrs = append(addrs, h)
		}
	}
	if len(addrs) == 0 {
		return none
	}
	if len(addrs) != 1 {
		return false
	}
	// No second IPv4 address hides next to the one: the token, cleaned,
	// holds at most one run of four octets. The pattern layer counts one
	// address in 9-12-4-37-10-1-2-3, 9.12.4.37-2 or 1.10.1.2.3 (it skips a
	// group that follows a number) and none for an address it never flags
	// (192.0.2.1-10.1.2.3, fe80::1-10.1.2.3, 255.255.255.0-10.1.2.3).
	// Only for an IPv4 hit: an IPv6 address's own groups can hold such a
	// run (fd12-3456-789a-1-0-0-0-5).
	labels := strings.Split(parser.CleanName(s), "-")
	quads := 0
	for i := 0; i+4 <= len(labels); i++ {
		if octets(labels[i : i+4]) {
			quads++
		}
	}
	h := addrs[0]
	if h.kind == KindIPv4 && quads > 1 {
		return false
	}
	bound := func(r rune) bool { return r == '-' || r == '_' || unicode.IsLetter(r) }
	if h.col > 0 {
		if r, _ := utf8.DecodeLastRuneInString(s[:h.col]); !bound(r) {
			return false
		}
	}
	if end := h.col + len(h.value); end < len(s) {
		if r, _ := utf8.DecodeRuneInString(s[end:]); !bound(r) {
			return false
		}
	}
	return true
}

// versionNamed reports whether the address rules skip the dashed form of
// name, the name (a file's without its extension) of p, a segment of
// file's path: p is a library's version list file, a parser's version
// folder or an outgoing path named after a software version, name is
// that version's cleaned form (or the version itself), and the address
// rules skip it as a name made from that version (VersionNameSkips). A
// version list's version is its software_version; a version folder's is
// the software_version of a parser's manifest in it (any of them).
func (s *scanner) versionNamed(p, file, name string) bool {
	var versions []string
	if p == file && s.versionList(p) {
		versions = append(versions, s.softwareVersion(p))
	}
	if s.versionFolder(p) {
		for d := range s.parserDirs {
			if path.Dir(d) == p {
				versions = append(versions, s.softwareVersion(d+"/"+parser.ManifestFile))
			}
		}
	}
	versions = append(versions, s.versionNames[p]...)
	for _, v := range versions {
		if v != "" && VersionNameSkips(v, name) {
			return true
		}
	}
	return false
}

// softwareVersion returns a YAML file's top-level software_version: a
// scalar, given once; "" for none, or a file that doesn't parse.
func (s *scanner) softwareVersion(p string) string {
	if v, ok := s.versionOf[p]; ok {
		return v
	}
	if s.versionOf == nil {
		s.versionOf = map[string]string{}
	}
	v := ""
	var doc yaml.Node
	if data, err := fs.ReadFile(s.fsys, p); err == nil && yaml.Unmarshal(data, &doc) == nil && doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		m := doc.Content[0]
		n := 0
		for i := 0; i+1 < len(m.Content); i += 2 {
			if k := m.Content[i]; k.Kind == yaml.ScalarNode && k.Value == "software_version" {
				n++
				if val := m.Content[i+1]; val.Kind == yaml.ScalarNode {
					v = val.Value
				}
			}
		}
		if n != 1 {
			v = ""
		}
	}
	s.versionOf[p] = v
	return v
}
