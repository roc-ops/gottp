package guard

import (
	"reflect"
	"testing"
)

// rewrite reports a by-value original still standing on its own outside the
// replaced spans: here a position-only value's fake ("-") unglues the word
// next to it.
func TestRewriteReportsALeftover(t *testing.T) {
	r := &anonRun{mapping: map[string]string{"7": "-", "core-rtr1": "dsdx-oos5"}, originals: []string{"core-rtr1", "7"}}
	text := "as 7core-rtr1 host core-rtr1\n"
	out, used, left := r.rewrite(text, []occ{{3, 4, "7"}})
	if out != "as -core-rtr1 host dsdx-oos5\n" {
		t.Fatalf("out %q", out)
	}
	if !used["7"] || !used["core-rtr1"] {
		t.Fatalf("used %v", used)
	}
	if !reflect.DeepEqual(left, []string{"core-rtr1"}) {
		t.Fatalf("left %v", left)
	}
	// Nothing left: no report.
	if _, _, left := r.rewrite("host core-rtr1 as 7\n", []occ{{18, 19, "7"}}); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	// A copy in another case, or glued to a letter or digit, is left too.
	for _, text := range []string{"host core-rtr1 CORE-RTR1\n", "host core-rtr1 xcore-rtr1\n", "host core-rtr1 core-rtr19\n", "host core-rtr1 Core-Rtr1\n"} {
		if _, _, left := r.rewrite(text, nil); !reflect.DeepEqual(left, []string{"core-rtr1"}) {
			t.Errorf("%q: left %v", text, left)
		}
	}
}

func TestContainsFold(t *testing.T) {
	for _, c := range []struct {
		s, sub string
		want   bool
	}{
		{"a CORE-RTR1 b", "core-rtr1", true},
		{"core-rtr1", "core-rtr1", true},
		{"core-rtr", "core-rtr1", false},
		{"ÉDGE-sw", "édge", true},
		{"", "abcd", false},
	} {
		if got := containsFold(c.s, c.sub); got != c.want {
			t.Errorf("containsFold(%q, %q) = %v", c.s, c.sub, got)
		}
	}
}
