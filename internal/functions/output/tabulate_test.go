package output

import (
	"strings"
	"testing"
)

// The expected texts are python-tabulate 0.9.0's, through Python TTP
// 0.10.1's tabulate formatter.
func TestFormatTabulateFormatAttributes(t *testing.T) {
	data := map[string]interface{}{"g": []interface{}{
		map[string]interface{}{"v": "1", "d": map[string]interface{}{"ip": "1.1.1.1"}},
		map[string]interface{}{"v": "22", "d": []interface{}{"a", "b"}},
	}}
	tests := []struct {
		attrs, want string
	}{
		{"", "d                    v\n-----------------  ---\n{'ip': '1.1.1.1'}    1\n['a', 'b']          22"},
		{"tablefmt='psql'", "+-------------------+-----+\n| d                 |   v |\n|-------------------+-----|\n| {'ip': '1.1.1.1'} |   1 |\n| ['a', 'b']        |  22 |\n+-------------------+-----+"},
		// A bare word is its own text, and a "|" ends the arguments.
		{"tablefmt=pipe", "| d                 |   v |\n|:------------------|----:|\n| {'ip': '1.1.1.1'} |   1 |\n| ['a', 'b']        |  22 |"},
		{"tablefmt='a|b'", "d                    v\n-----------------  ---\n{'ip': '1.1.1.1'}    1\n['a', 'b']          22"},
	}
	for _, tc := range tests {
		got, err := formatTabulate(data, nil, map[string]interface{}{"path": "g", "format_attributes": tc.attrs})
		if err != nil {
			t.Errorf("%q: %v", tc.attrs, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q:\ngot:\n%s\nwant:\n%s", tc.attrs, got, tc.want)
		}
	}
}

// Arguments Python's tabulate() rejects are errors, as TTP's parse fails.
func TestFormatTabulateBadAttributes(t *testing.T) {
	data := map[string]interface{}{"g": map[string]interface{}{"v": "1"}}
	for attrs, want := range map[string]string{
		"bogus=1":              "unexpected keyword argument 'bogus'",
		"'grid'":               "multiple values for argument 'headers'",
		"headers=['x']":        "multiple values for keyword argument 'headers'",
		"showindex=range(1,3)": "not a literal",
		"maxcolwidths=5":       "not supported",
		"intfmt=','":           "Cannot specify ','",
	} {
		_, err := formatTabulate(data, nil, map[string]interface{}{"path": "g", "format_attributes": attrs})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error with %q", attrs, err, want)
		}
	}
}
