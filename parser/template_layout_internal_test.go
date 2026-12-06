package parser

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/smhook"
)

// lineNumbers returns the template line numbers analyzeTemplate gives the
// patterns of each top-level group of text, in order.
func lineNumbers(t *testing.T, text string) [][]int {
	t.Helper()
	ct, err := gottp.CompileTemplate(text)
	if err != nil {
		t.Fatal(err)
	}
	info := analyzeTemplate(text, smhook.Compiled(ct))
	var out [][]int
	for _, g := range info.groups {
		var ns []int
		for _, l := range g.lines {
			ns = append(ns, l.number)
		}
		out = append(out, ns)
	}
	return out
}

// Gate 1's template lines skip comments, and a line an <extend> brought in
// takes no line of the template's own text (#630 review).
func TestTemplateLinesSkipCommentsAndExtends(t *testing.T) {
	got := lineNumbers(t, "<group name=\"i\">\ninterface {{ name }}\n<!--\n mtu {{ mtu }}\n-->\n mtu {{ mtu }}\n</group>")
	if len(got) != 1 || len(got[0]) != 2 || got[0][0] != 2 || got[0][1] != 6 {
		t.Errorf("commented-out copy: %v, want [[2 6]]", got)
	}

	ext := filepath.Join(t.TempDir(), "ext.txt")
	if err := os.WriteFile(ext, []byte("interface {{ name }}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = lineNumbers(t, "<group name=\"a\">\n<extend template=\""+filepath.ToSlash(ext)+"\"/>\n</group>\n<group name=\"b\">\ninterface {{ name }}\n</group>")
	if len(got) != 2 || got[1][0] != 5 {
		t.Fatalf("extend: %v, want b's line 5", got)
	}
	for _, n := range got[0] {
		if n != 0 {
			t.Errorf("extend: a's extended line has line %d, want 0 (%v)", n, got)
		}
	}
}

// Gate 1 reads a template line's text as gottp's compiler reads it, and
// places no line of a template with a lone carriage return (#630 review 2).
func TestTemplateLinesEntitiesAndCR(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []int
	}{
		"&nbsp; beside a comment": {"<group name=\"g\">\n{{ a }} &nbsp; x\n{{ a }}   x<!-- n -->\n</group>", []int{2, 3}},
		"&lt beside CDATA":        {"<group name=\"g\">\n{{ a }} &lt x\n<![CDATA[{{ a }} < x]]>\n</group>", []int{2, 3}},
		"&lt beside a comment":    {"<group name=\"g\">\n{{ a }} &lt x\n{{ a }} < x<!-- note -->\n</group>", []int{2, 3}},
		"lone carriage return":    {"<group name=\"g\">\r{{ a }} x\r</group>\n{{ a }} x\n", []int{0}},
	} {
		t.Run(name, func(t *testing.T) {
			got := lineNumbers(t, c.text)
			if len(got) != 1 || !slices.Equal(got[0], c.want) {
				t.Errorf("%v, want [%v]", got, c.want)
			}
		})
	}
}
