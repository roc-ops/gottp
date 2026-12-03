package guard

import (
	"reflect"
	"testing"
)

// rewrite reports a by-value original still standing on its own outside the
// replaced spans: here a position-only value's fake ("-") unglues the word
// next to it.
func TestRewriteReportsALeftover(t *testing.T) {
	r := &anonRun{mapping: map[string]string{"7": "-", "core-rtr1": "dsdx-oos5"}, originals: []string{"core-rtr1", "7"},
		kinds: map[string]string{"7": KindASN, "core-rtr1": KindHostname}}
	text := "as 7core-rtr1 host core-rtr1\n"
	out, used, left := r.rewrite(text, []occ{{start: 3, end: 4, orig: "7"}})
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
	if _, _, left := r.rewrite("host core-rtr1 as 7\n", []occ{{start: 18, end: 19, orig: "7"}}); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	// A host name glued to a letter or digit, in any case, is left.
	for _, text := range []string{"host core-rtr1 xcore-rtr1\n", "host core-rtr1 core-rtr19\n", "host core-rtr1 CORE-RTR1X\n"} {
		if _, _, left := r.rewrite(text, nil); !reflect.DeepEqual(left, []string{"core-rtr1"}) {
			t.Errorf("%q: left %v", text, left)
		}
	}
}

// A standalone copy in another case is replaced, in its case pattern.
func TestRewriteReplacesACaseVariant(t *testing.T) {
	r := &anonRun{mapping: map[string]string{"core-rtr1": "dsdx-oos5", "Management": "Qpwzxkbrfa"}, originals: []string{"Management", "core-rtr1"},
		kinds: map[string]string{"core-rtr1": KindHostname, "Management": KindDescription}}
	for in, want := range map[string]string{
		"host core-rtr1 CORE-RTR1\n":       "host dsdx-oos5 DSDX-OOS5\n",
		"Core-rtr1 up\n":                   "Dsdx-oos5 up\n",
		"Core-Rtr1 up\n":                   "dsdx-oos5 up\n",
		"vrf management\n":                 "vrf qpwzxkbrfa\n",
		"MANAGEMENT Management\n":          "QPWZXKBRFA Qpwzxkbrfa\n",
		"vrf managementx keeps its word\n": "vrf managementx keeps its word\n",
	} {
		out, _, left := r.rewrite(in, nil)
		if out != want || len(left) != 0 {
			t.Errorf("%q: out %q left %v, want %q", in, out, left, want)
		}
	}
}

func TestCaseLike(t *testing.T) {
	for _, c := range []struct{ copy, fake, want string }{
		{"CORE-RTR1", "dsdx-oos5", "DSDX-OOS5"},
		{"core-rtr1", "Dsdx-Oos5", "dsdx-oos5"},
		{"Router", "qbcxyz", "Qbcxyz"},
		{"rOUTER", "Qbcxyz", "Qbcxyz"},
		{"1234-56", "9876-54", "9876-54"},
	} {
		if got := caseLike(c.copy, c.fake); got != c.want {
			t.Errorf("caseLike(%q, %q) = %q, want %q", c.copy, c.fake, got, c.want)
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
