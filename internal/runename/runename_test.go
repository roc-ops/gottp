package runename

import "testing"

// TestLookupCase: Python reads a name in any case, but CJK UNIFIED
// IDEOGRAPH-XXXX in upper case only (review r928c of PR #928).
func TestLookupCase(t *testing.T) {
	for _, c := range []struct {
		name string
		r    rune
		ok   bool
	}{
		{"BULLET", '•', true},
		{"bullet", '•', true},
		{"CJK UNIFIED IDEOGRAPH-4E00", '一', true},
		{"CJK UNIFIED IDEOGRAPH-04E00", '一', true},
		{"cjk unified ideograph-4e00", 0, false},
		{"CJK UNIFIED IDEOGRAPH-4e00", 0, false},
		{"Cjk Unified Ideograph-4E00", 0, false},
		{"CJK UNIFIED IDEOGRAPH-+4E0", 0, false},
		{"CJK UNIFIED IDEOGRAPH-004E00", 0, false},
	} {
		r, ok := Lookup(c.name)
		if r != c.r || ok != c.ok {
			t.Errorf("Lookup(%q) = %q, %v; want %q, %v", c.name, r, ok, c.r, c.ok)
		}
	}
}
