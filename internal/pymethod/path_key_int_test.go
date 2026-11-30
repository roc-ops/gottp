package pymethod

import "testing"

// PathKeyInt is int(name) if name.isdigit() else name (Python 3.12).
func TestPathKeyInt(t *testing.T) {
	for _, tt := range []struct {
		in, n string
		isKey bool
		err   string
	}{
		{"10", "10", true, ""},
		{"010", "10", true, ""},
		{"0", "0", true, ""},
		{"00", "0", true, ""},
		{"٣", "3", true, ""},
		{"99999999999999999999999", "99999999999999999999999", true, ""},
		{"", "", false, ""},
		{"1a", "", false, ""},
		{"-1", "", false, ""},
		{"1.5", "", false, ""},
		{"²", "", true, "ValueError: invalid literal for int() with base 10: '²'"},
	} {
		n, isKey, err := PathKeyInt(tt.in)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("PathKeyInt(%q) error = %v, want %s", tt.in, err, tt.err)
			}
			continue
		}
		if err != nil || n != tt.n || isKey != tt.isKey {
			t.Errorf("PathKeyInt(%q) = %q, %v, %v; want %q, %v", tt.in, n, isKey, err, tt.n, tt.isKey)
		}
	}
}
