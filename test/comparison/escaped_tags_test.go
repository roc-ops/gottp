package comparison

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Tag-like text written with entities (&lt;b&gt;) in a group is literal
// text in Python TTP, not a tag, so it matches data lines with the tag
// written out and gets no unknown-tag warning (#499). A tag CDATA holds is
// literal too.
func TestEscapedTagTextComparison(t *testing.T) {
	cases := []struct{ name, line, data string }{
		{"escaped b", "Desc: &lt;b&gt;bold&lt;/b&gt; {{ x }}", "Desc: <b>bold</b> hello\n"},
		{"escaped group", "Members: &lt;group&gt; {{ n }} ports", "Members: <group> 5 ports\n"},
		{"numeric entities", "Desc: &#60;b&#x3E;bold&#x3c;/b> {{ x }}", "Desc: <b>bold</b> hello\n"},
		{"cdata", "<![CDATA[Desc: <b>bold</b>]]> {{ x }}", "Desc: <b>bold</b> hello\n"},
	}
	for _, tc := range cases {
		tmpl := "<group name=\"g\">\n" + tc.line + "\n</group>\n"
		t.Run(tc.name+" warning", func(t *testing.T) {
			c, err := gottp.CompileTemplate(tmpl)
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			for _, w := range c.GetWarnings() {
				if strings.Contains(w, "is read as text") {
					t.Errorf("unexpected warning %q", w)
				}
			}
		})
		t.Run(tc.name, func(t *testing.T) {
			requirePythonTTP(t)
			RunComparison(t, "escaped_tag_"+tc.name, tmpl, tc.data, nil, nil)
		})
	}
}
