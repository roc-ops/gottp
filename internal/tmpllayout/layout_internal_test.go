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

// TestReadElementsTemplateAfterTag: a <template> after another tag is a
// child template, as gottp's compiler reads it (parseRoot wraps a text
// that doesn't start with its template tag), so its groups are numbered
// as the compiled ones and placed (#952 review); one at the start is the
// top template.
func TestReadElementsTemplateAfterTag(t *testing.T) {
	const g = "<template>\n<group name=\"i\">\ninterface {{ intf }}\n</group>\n</template>\n"
	for text, want := range map[string]int{
		g:                              0,
		"<vars>\nx = 1\n</vars>\n" + g: 1,
		"<macro>\ndef f(d):\n    return d\n</macro>\n" + g: 1,
	} {
		tree := readElements(text)
		if tree == nil || tree.doubt || len(tree.top) != 1 {
			t.Fatalf("%q: tree %+v", text, tree)
		}
		if got := tree.top[0].tmpl; got != want {
			t.Errorf("%q: group in template %d, want %d", text, got, want)
		}
	}
}
