package variable

import "testing"

// PythonSetLine gives the line of the statement that last set a name,
// and the value, when gottp runs the body and nothing it skips may have
// set the name since (#907).
func TestPythonSetLine(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		line int
		ok   bool
	}{
		"one":                    {"k = 1\n", 1, true},
		"redefined":              {"k = 1\nk = 2\n", 2, true},
		"from itself":            {"k = 'a'\nk = k + 'b'\n", 2, true},
		"augmented":              {"k = 'a'\nk += 'b'\n", 2, true},
		"an if on one line":      {"k = 1\nif True: k = 2\n", 2, true},
		"a dead branch":          {"k = 1\nif False:\n    k = 2\n", 1, true},
		"after a semicolon":      {"k = 1\nw = 0; k = 2\n", 2, true},
		"over several lines":     {"k = 1\nk = [\n  2,\n]\n", 2, true},
		"a later call":           {"k = 1\nprint(k)\n", 0, false},
		"never set":              {"w = 1\n", 0, false},
		"a syntax error":         {"k = (\n", 0, false},
		"a skipped statement":    {"k = 1\nfor k in []: pass\n", 0, false},
		"set after a later call": {"print(1)\nk = 1\n", 2, true},
		"leading blank lines":    {"\n\nk = 1\n", 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			line, _, ok := PythonSetLine(tc.body, "k")
			if line != tc.line || ok != tc.ok {
				t.Fatalf("got %d %v, want %d %v", line, ok, tc.line, tc.ok)
			}
		})
	}
}
