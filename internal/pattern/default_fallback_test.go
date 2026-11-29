package pattern

import (
	"regexp"
	"testing"
)

// default() variables without a pattern of their own (#64, #166):
//   - Two or more that end the line, separated only by blanks, split all
//     their columns as TTP's WORDs do; when fewer values are there, the
//     values fill the last columns (a blank column before the last one stays
//     blank). The last one also takes any further text.
//   - Elsewhere only the last such variable of a line keeps the .*?
//     fallback; the others are \S*.
func TestDefaultFallbackColumns(t *testing.T) {
	e := NewEngine()
	tests := []struct {
		line string
		data map[string][]string // data line -> captures
	}{
		{`{{ a | default("x") }} {{ b | default("y") }}`, map[string][]string{
			"foo bar": {"foo", "bar"}, "foo": {"", "foo"}, "": {"", ""},
			"0": {"", "0"}, "gold 0": {"gold", "0"}, "gold\t0": {"gold", "0"},
			"0   ": {"", "0"}, "gold 0 \t ": {"gold", "0"}, "foo bar baz": {"foo", "bar baz"},
		}},
		{`{{ a }} {{ b | default("x") }}`, map[string][]string{
			"foo bar": {"foo", "bar"}, "foo": {"foo", ""},
		}},
		{`q {{ a | default("x") }} {{ b | default("y") }} {{ c | default("z") }}`, map[string][]string{
			"q 1 2 3": {"1", "2", "3"}, "q 1 2": {"", "1", "2"}, "q 1": {"", "", "1"}, "q": {"", "", ""},
			"q\t1\t2  ": {"", "1", "2"}, "q 1 2 3 4": {"1", "2", "3 4"},
		}},
		{`{{ sfid }} {{ dir }} {{ rate }} {{ scn | default("") }} {{ asfid | default("") }}`, map[string][]string{
			"49155    US  0                                              0": {"49155", "US", "0", "", "0"},
			"49156    DS  0     gold    7":                                  {"49156", "DS", "0", "gold", "7"},
			"49157    DS  0":                                                {"49157", "DS", "0", "", ""},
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
