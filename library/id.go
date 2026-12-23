package library

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// ID is a library-relative path id, shared by the command line and MCP:
// "<platform>/<software_version>/<command_stem>" names a parser and
// "<platform>/<software_version>/<command_stem>/samples/<name>" one of its
// samples. Each part is a folder name, not the manifest field it comes from.
//
// With the library's id, and its digest to pin one state of the library, a
// parser id is a parser address, which names a parser from outside its
// library: see "Naming a parser from outside" in docs/PARSER_LIBRARY.md.
type ID struct {
	Platform        string
	SoftwareVersion string
	CommandStem     string
	// Sample is empty for a parser id.
	Sample string
}

var sampleNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ParseID parses a library-relative path id.
func ParseID(s string) (ID, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 3 && !(len(parts) == 5 && parts[3] == "samples") {
		return ID{}, fmt.Errorf("%q is not a library path: want <platform>/<software_version>/<command_stem>[/samples/<name>]", s)
	}
	for _, p := range parts[:3] {
		if p == "" || parser.CleanName(p) != p {
			return ID{}, fmt.Errorf("%q is not a library path: %q is not a cleaned folder name", s, p)
		}
	}
	id := ID{Platform: parts[0], SoftwareVersion: parts[1], CommandStem: parts[2]}
	if len(parts) == 5 {
		if !sampleNameRe.MatchString(parts[4]) || strings.HasSuffix(parts[4], ".txt") {
			return ID{}, fmt.Errorf("%q is not a library path: %q is not a sample name", s, parts[4])
		}
		id.Sample = parts[4]
	}
	return id, nil
}

// String returns the id's path form.
func (id ID) String() string {
	s := id.Platform + "/" + id.SoftwareVersion + "/" + id.CommandStem
	if id.Sample != "" {
		s += "/samples/" + id.Sample
	}
	return s
}

// ParserDir returns the library-relative parser folder the id names.
func (id ID) ParserDir() string {
	return id.Platform + "/" + id.SoftwareVersion + "/" + id.CommandStem
}
