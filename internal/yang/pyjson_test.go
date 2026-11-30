package yang

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// pyJSONCases are texts and the str() of the json.JSONDecodeError Python's
// json.loads raises ("" for none); TestPyJSONOracle checks them against
// Python.
var pyJSONCases = []struct{ text, want string }{
	{"", "Expecting value: line 1 column 1 (char 0)"},
	{" ", "Expecting value: line 1 column 2 (char 1)"},
	{"{", "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)"},
	{"{\"a\"", "Expecting ':' delimiter: line 1 column 5 (char 4)"},
	{"{\"a\":", "Expecting value: line 1 column 6 (char 5)"},
	{"{\"a\":1", "Expecting ',' delimiter: line 1 column 7 (char 6)"},
	{"{\"a\":1,", "Expecting property name enclosed in double quotes: line 1 column 8 (char 7)"},
	{"{\"a\":1,}", "Expecting property name enclosed in double quotes: line 1 column 8 (char 7)"},
	{"[1,]", "Expecting value: line 1 column 4 (char 3)"},
	{"[1", "Expecting ',' delimiter: line 1 column 3 (char 2)"},
	{"[1 2]", "Expecting ',' delimiter: line 1 column 4 (char 3)"},
	{"{\"a\" 1}", "Expecting ':' delimiter: line 1 column 6 (char 5)"},
	{"{a:1}", "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)"},
	{"1.", "Extra data: line 1 column 2 (char 1)"},
	{"1e", "Extra data: line 1 column 2 (char 1)"},
	{"1e+", "Extra data: line 1 column 2 (char 1)"},
	{"-", "Expecting value: line 1 column 1 (char 0)"},
	{"--1", "Expecting value: line 1 column 1 (char 0)"},
	{"01", "Extra data: line 1 column 2 (char 1)"},
	{"[01]", "Expecting ',' delimiter: line 1 column 3 (char 2)"},
	{"\"abc", "Unterminated string starting at: line 1 column 1 (char 0)"},
	{"\"a\\qb\"", "Invalid \\escape: line 1 column 3 (char 2)"},
	{"\"\\u12\"", "Invalid \\uXXXX escape: line 1 column 3 (char 2)"},
	{"\"\\u12G4\"", "Invalid \\uXXXX escape: line 1 column 3 (char 2)"},
	{"\"\\u1234", "Invalid \\uXXXX escape: line 1 column 3 (char 2)"},
	{"\"\\ud800\\udc0", "Invalid \\uXXXX escape: line 1 column 9 (char 8)"},
	{"\"a\nb\"", "Invalid control character at: line 1 column 3 (char 2)"},
	{"\n\n  x", "Expecting value: line 3 column 3 (char 4)"},
	{"{\"a\": [1, {\"b\": tru}]}", "Expecting value: line 1 column 17 (char 16)"},
	{"null x", "Extra data: line 1 column 6 (char 5)"},
	{"NaN", ""},
	{"[Infinity, -Infinity]", ""},
	{"\ufeff{}", "Unexpected UTF-8 BOM (decode using utf-8-sig): line 1 column 1 (char 0)"},
	{"{\"a\":1}\n", ""},
	{"{}\u00e9", "Extra data: line 1 column 3 (char 2)"},
	{"[1, 2\n, 3,\n]", "Expecting value: line 3 column 1 (char 11)"},
	{"\"\\u00e9\" \u00e9", "Extra data: line 1 column 10 (char 9)"},
	{"[-]", "Expecting value: line 1 column 2 (char 1)"},
	{"[-I]", "Expecting value: line 1 column 2 (char 1)"},
	{"nul", "Expecting value: line 1 column 1 (char 0)"},
	{"[true, fals]", "Expecting value: line 1 column 8 (char 7)"},
	{"1.5e3", ""},
	{"0.e1", "Extra data: line 1 column 2 (char 1)"},
	{"\"\\", "Unterminated string starting at: line 1 column 1 (char 0)"},
}

func TestPyJSONError(t *testing.T) {
	for _, c := range pyJSONCases {
		if got := pyJSONError(c.text); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

func TestPyJSONOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	var texts []string
	for _, c := range pyJSONCases {
		texts = append(texts, c.text)
	}
	in, _ := json.Marshal(texts)
	cmd := exec.Command(py, "-I", "-c", `import json, sys
for t in json.load(sys.stdin):
    try:
        json.loads(t)
        print(json.dumps(""))
    except json.JSONDecodeError as e:
        print(json.dumps(str(e)))`)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, c := range pyJSONCases {
		var want string
		_ = json.Unmarshal([]byte(lines[i]), &want)
		if want != c.want {
			t.Errorf("%q: Python says %q, the case %q", c.text, want, c.want)
		}
	}
}
