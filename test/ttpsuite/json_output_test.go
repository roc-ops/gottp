package ttpsuite

import (
	"strings"
	"testing"
)

// TestJSONOutputText checks the text of <output format="json"/> against
// TTP's, character for character (#200, #208). These repros are listed
// under #98 in known_failures.json, because gottp's result has one more
// list level around the text, so TestGottpRepros stops at that level; this
// test looks inside it.
func TestJSONOutputText(t *testing.T) {
	repros := loadRepros(t)
	enterPytestDir(t)
	n := 0
	for _, c := range repros {
		if !strings.Contains(c.Template, `<output format="json"/>`) {
			continue
		}
		n++
		t.Run(c.Name, func(t *testing.T) {
			got, err := runCase(c)
			if err != nil {
				t.Fatal(err)
			}
			want, ok := c.Expected.([]interface{})
			if !ok || len(want) != 1 {
				t.Fatalf("expected %s, want TTP's [text]", jsonString(c.Expected))
			}
			// #98: unwrap gottp's extra list level.
			if l, ok := got.([]interface{}); ok && len(l) == 1 {
				if inner, ok := l[0].([]interface{}); ok {
					got = inner
				}
			}
			g, ok := got.([]interface{})
			if !ok || len(g) != 1 || g[0] != want[0] {
				t.Errorf("JSON text differs from TTP's:\n got %s\nwant %s", jsonString(got), jsonString(want))
			}
		})
	}
	if n < 3 {
		t.Errorf("found %d repros with JSON output, want at least 3", n)
	}
}
