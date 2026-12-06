package tmpllayout

import (
	"errors"
	"strings"
	"testing"
)

// TestFindGroupTagFallbackSkipsLiterals: when the template can't be read
// as XML, a "<group" in a comment, CDATA section or processing
// instruction still starts no group (#586 review).
func TestFindGroupTagFallbackSkipsLiterals(t *testing.T) {
	text := "<!-- <group> -->\n<![CDATA[\n<group>\n]]>\n<?pi <group> ?>\n<!--\n-->\n<group name=\"a\">\nx {{ y }}\n</group>\n<!-- unclosed\n<group>\n"
	l := &Layout{Lines: strings.Split(text, "\n"), XML: &XML{Err: errors.New("unreadable")}}
	if got := l.findGroupTag(0); got != 7 {
		t.Errorf("findGroupTag(0) = %d, want 7", got)
	}
	// An unclosed comment is no comment: the "<group" after it counts.
	if got := l.findGroupTag(8); got != 11 {
		t.Errorf("findGroupTag(8) = %d, want 11", got)
	}
}
