package guard

import (
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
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
// machine (Outgoing) names its own: VersionNames and VersionFields.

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
// (a path of mapping keys and sequence indexes, "*" for any) are. Only a
// plain or quoted scalar on one line, whose text is its value as it
// stands, counts; a text that doesn't parse has none.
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
			for i, c := range n.Content {
				if path[0] == "*" || strconv.Itoa(i) == path[0] {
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
	if n.Kind != yaml.ScalarNode || n.Value == "" || strings.ContainsAny(n.Value, "\r\n") || n.Line < 1 || n.Line > len(lines) {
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

// pointerKeys splits a JSON Pointer into its unescaped tokens.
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
		if err != nil {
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
		if f.Pointer == l.pointer && f.Offset+len(f.Value) <= len(l.value) && l.value[f.Offset:f.Offset+len(f.Value)] == f.Value &&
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
		if !fs.ValidPath(n) || (n != f.Path && !strings.HasPrefix(f.Path, n+"/")) {
			return fmt.Errorf("%s: version name %q is not the file's path or a folder above it", f.Path, n)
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
