package parser

import (
	"errors"
	"strings"
	"testing"
)

// TestFindGroupTagFallbackSkipsLiterals: when gate 1 can't read the
// template as XML, a "<group" in a comment, CDATA section or processing
// instruction still starts no group (#586 review).
func TestFindGroupTagFallbackSkipsLiterals(t *testing.T) {
	text := "<!-- <group> -->\n<![CDATA[\n<group>\n]]>\n<?pi <group> ?>\n<!--\n-->\n<group name=\"a\">\nx {{ y }}\n</group>\n<!-- unclosed\n<group>\n"
	info := &templateInfo{lines: strings.Split(text, "\n"), xml: &templateXML{err: errors.New("unreadable")}}
	if got := info.findGroupTag(0); got != 7 {
		t.Errorf("findGroupTag(0) = %d, want 7", got)
	}
	// An unclosed comment is no comment: the "<group" after it counts.
	if got := info.findGroupTag(8); got != 11 {
		t.Errorf("findGroupTag(8) = %d, want 11", got)
	}
}
