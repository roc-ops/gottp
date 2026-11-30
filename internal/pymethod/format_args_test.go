package pymethod

import (
	"math/big"
	"testing"
)

// FormatArgs is s.format(*pos); the wants are Python 3.12's.
func TestFormatArgs(t *testing.T) {
	big20, _ := new(big.Int).SetString("99999999999999999999", 10)
	for _, tt := range []struct {
		s    string
		pos  []interface{}
		want string
		err  string
	}{
		{"{0}-{0}", []interface{}{"a"}, "a-a", ""},
		{"{:>5}", []interface{}{"a"}, "    a", ""},
		{"{!r}", []interface{}{"a"}, "'a'", ""},
		{"{0[1]}", []interface{}{"ab"}, "b", ""},
		{"{:,}", []interface{}{big20}, "99,999,999,999,999,999,999", ""},
		{"{{}}", []interface{}{"a"}, "{}", ""},
		{"{x}", []interface{}{"a"}, "", "KeyError: 'x'"},
		{"{1}", []interface{}{"a"}, "", "IndexError: Replacement index 1 out of range for positional args tuple"},
	} {
		got, err := FormatArgs(tt.s, tt.pos...)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("FormatArgs(%q) error = %v, want %s", tt.s, err, tt.err)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("FormatArgs(%q) = %q, %v; want %q", tt.s, got, err, tt.want)
		}
	}
}
