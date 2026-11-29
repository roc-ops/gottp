package pyre

import "testing"

func TestSearchDollarFollowedByCheck(t *testing.T) {
	for _, tc := range []struct {
		pat, in string
		want    bool
	}{
		{`b$\B`, "ab\n", false},
		{`b$(?m:^)`, "ab\n", false},
		{`b$\Z`, "ab\n", false},
		{`(?:b$)+\Z`, "ab\n", false},
		{`b$`, "ab\n", true},
		{`(b$)`, "ab\n", true},
		{`b$|zz`, "ab\n", true},
		{`(?:b$|c)`, "ab\n", false}, // keeps Go's $ (Python: True), as documented
	} {
		re, err := Compile(tc.pat)
		if err != nil {
			t.Fatalf("%q: %v", tc.pat, err)
		}
		if got := re.Search(tc.in); got != tc.want {
			t.Errorf("Search(%q, %q) = %v, want %v", tc.pat, tc.in, got, tc.want)
		}
	}
}
