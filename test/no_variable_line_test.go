package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestNoVariableLineWarning checks #430: a template line with no {{ }}
// variable never matches, as in Python TTP (which logs "variable not found
// in line"), and the compile warns, naming the line. Blank lines, ##
// comments, XML comments, <doc> and other tags don't warn.
func TestNoVariableLineWarning(t *testing.T) {
	const header = "Interface              IP-Address      OK? Method Status                Protocol"
	warn := func(line string) string {
		return "line " + jsonQuote(line) + ": line has no variables and never matches; add {{ _start_ }} to match it as literal text"
	}
	cases := []struct {
		name, tmpl string
		want       []string // substrings of the one warning, nil for none
	}{
		{"void header", "<group void=\"\">\n" + header + "\n</group>\n", []string{"anonymous group, ", warn(header)}},
		{"top level", "Interface IP-Address\nhost {{ h }}\n", []string{warn("Interface IP-Address")}},
		{"after child group", "<group name=\"g\">\nx {{ x }}\n<group name=\"c\">\nchild {{ c }}\n</group>\ntail line\n</group>\n", []string{`group "g"`, warn("tail line")}},
		{"child template", "<template>\n<group name=\"g\">\nx {{ x }}\nfoo bar\n</group>\n</template>\n", []string{warn("foo bar")}},
		{"unclosed braces", "<group name=\"g\">\nx {{ x }}\nfoo {{\n</group>\n", []string{warn("foo {{")}},
		{"table", "<group name=\"g\" method=\"table\">\nx {{ x }}\nfoo\n</group>\n", []string{warn("foo")}},
		{"comments and blanks", "<group name=\"g\">\n## a comment\n   ## indented comment\n  \n\t\nx {{ x }}\n<!-- an XML comment -->\n</group>\n", nil},
		{"doc and vars", "<doc>\nsome documentation\nwith lines\n</doc>\n<vars>\na = 1\n</vars>\n<group name=\"g\">\nx {{ x }}\n</group>\n", nil},
		{"start indicator", "<group void=\"\">\n" + header + " {{ _start_ }}\n</group>\n", nil},
		{"empty variable", "<group name=\"g\">\nx {{ x }}\n{{ }}\n</group>\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := gottp.CompileTemplate(tc.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, w := range c.GetWarnings() {
				if strings.Contains(w, "never matches") {
					got = append(got, w)
				}
			}
			if tc.want == nil {
				if len(got) != 0 {
					t.Errorf("warnings %q, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("warnings %q, want one; all warnings: %q", got, c.GetWarnings())
			}
			for _, s := range tc.want {
				if !strings.Contains(got[0], s) {
					t.Errorf("warning %q doesn't contain %q", got[0], s)
				}
			}
		})
	}
}

// The line still never matches: parsing is unchanged.
func TestNoVariableLineParse(t *testing.T) {
	c, err := gottp.CompileTemplate("<group void=\"\">\nInterface IP-Address {{ _start_ }}\n</group>\n<group name=\"h\">\nInterface IP-Address\n</group>\n<group name=\"i*\">\n{{ name | re(\"Vlan\\\\d+\") }} {{ ip | IP }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Parse(gottp.Inputs{"Default_Input": "Interface IP-Address\nVlan10 192.0.2.10\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if string(b) != `[{"i":[{"ip":"192.0.2.10","name":"Vlan10"}]}]` {
		t.Errorf("Parse = %s", b)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
