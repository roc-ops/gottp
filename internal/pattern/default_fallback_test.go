package pattern

import (
	"regexp"
	"testing"
)

// Only the last default() variable of a line without a pattern of its own
// keeps the .*? fallback; the others are \S* (#166). The fallback still
// matches a missing last column (#64).
func TestDefaultFallbackOnlyLast(t *testing.T) {
	e := NewEngine()
	tests := []struct {
		line string
		data map[string][]string // data line -> captures
	}{
		{`{{ a | default("x") }} {{ b | default("y") }}`, map[string][]string{
			"foo bar": {"foo", "bar"}, "foo": {"foo", ""}, "": {"", ""},
		}},
		{`{{ a }} {{ b | default("x") }}`, map[string][]string{
			"foo bar": {"foo", "bar"}, "foo": {"foo", ""},
		}},
		{`q {{ a | default("x") }} {{ b | default("y") }} {{ c | default("z") }}`, map[string][]string{
			"q 1 2 3": {"1", "2", "3"}, "q 1 2": {"1", "2", ""}, "q 1": {"1", "", ""},
		}},
		{`vrf {{ v | default("d") }} rd {{ w | default("e") }}`, map[string][]string{
			"vrf red rd blue": {"red", "blue"},
		}},
	}
	for _, tt := range tests {
		vars := e.ExtractVariables(tt.line)
		re, err := e.GenerateRegexFromVariables(tt.line, vars, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rx := regexp.MustCompile(re)
		for data, want := range tt.data {
			m := rx.FindStringSubmatch(data)
			if m == nil {
				t.Errorf("%q: %q doesn't match %s", tt.line, data, re)
				continue
			}
			for i, w := range want {
				if m[i+1] != w {
					t.Errorf("%q on %q: capture %d = %q, want %q (%s)", tt.line, data, i+1, m[i+1], w, re)
				}
			}
		}
	}
}
