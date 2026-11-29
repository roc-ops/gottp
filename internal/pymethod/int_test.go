package pymethod

import (
	"fmt"
	"testing"
)

// TestIntString checks int(s) against Python 3.12's results, on the fast
// path (fastIntString) and off it.
func TestIntString(t *testing.T) {
	cases := []struct {
		in   string
		want string // "" for ValueError
	}{
		{" 12 ", "12"}, {"+5", "5"}, {"-0", "0"}, {"0005", "5"}, {"1_0", "10"},
		{"١٢", "12"}, {"\x1c7\x1f", ""}, {"\x1c7", ""},
		{"999999999999999999", "999999999999999999"},
		{"-999999999999999999", "-999999999999999999"},
		{"9999999999999999999", "9999999999999999999"},
		{"-9223372036854775808", "-9223372036854775808"},
		{"18446744073709551616", "18446744073709551616"},
		{" 5", "5"}, {" 7", "7"}, {"\u00857", "7"},
		{"+", ""}, {"-", ""}, {" ", ""}, {"", ""}, {"1 2", ""}, {"\t-42\n", "-42"},
		{"+-1", ""}, {"5_", ""}, {"_5", ""}, {"1__0", ""}, {"1.5", ""}, {"0x10", ""},
	}
	for _, c := range cases {
		n, ok := IntString(c.in)
		got := ""
		if ok {
			got = fmt.Sprint(n)
		}
		if got != c.want {
			t.Errorf("IntString(%q) = %q, want %q", c.in, got, c.want)
		}
		_, err := Int(c.in)
		if (err == nil) != (c.want != "") {
			t.Errorf("Int(%q) error = %v, want ok %v", c.in, err, c.want != "")
		}
	}
}

func TestFastIntStringAllocs(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { fastIntString(" -12345 ") }); n != 0 {
		t.Errorf("fastIntString allocates %v times", n)
	}
}
