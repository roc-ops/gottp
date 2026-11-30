package pattern

import (
	"strings"
	"testing"
)

// A _headers_ column wider than the regex engine's largest repeat count is
// split into several repeats (#177).
func TestDotRepeat(t *testing.T) {
	tests := []struct {
		lo, hi int
		want   string
	}{
		{10, 10, ".{10}"},
		{1, 19, ".{1,19}"},
		{0, 7, ".{0,7}"},
		{1000, 1000, ".{1000}"},
		{1104, 1104, ".{1000}.{104}"},
		{1, 1104, ".{1,1000}.{0,104}"},
		{0, 2500, ".{0,1000}.{0,1000}.{0,500}"},
		{2001, 2001, ".{1000}.{1000}.{1}"},
	}
	for _, tt := range tests {
		if got := dotRepeat(tt.lo, tt.hi); got != tt.want {
			t.Errorf("dotRepeat(%d, %d) = %s, want %s", tt.lo, tt.hi, got, tt.want)
		}
	}
}

func TestHeadersLine_WideColumn(t *testing.T) {
	e := NewEngine()
	line := "Port" + strings.Repeat(" ", 1100) + "Name Status Vlan {{ _headers_ }}"
	cp, err := e.CompilePattern(line, false, false)
	if err != nil {
		t.Fatal(err)
	}
	data := "Gi1" + strings.Repeat(" ", 1101) + "desc up   10"
	m := cp.Regex.FindStringSubmatch(data)
	if m == nil {
		t.Fatalf("%s doesn't match the data", cp.Regex)
	}
	if strings.TrimSpace(m[1]) != "Gi1" || strings.TrimSpace(m[2]) != "desc" {
		t.Errorf("captures %q", m[1:])
	}
}
