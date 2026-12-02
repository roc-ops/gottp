package pyjson

import (
	"bytes"
	"encoding/json"
	"math"
	"math/big"
	"os"
	"os/exec"
	"testing"
)

func TestDumpsTTP(t *testing.T) {
	tenth := 0.1 // a variable, so 0.1 + 0.2 is a float64 sum
	big70, _ := new(big.Int).SetString("1180591620717411303424", 10)
	tests := []struct {
		in   interface{}
		want string
	}{
		{nil, `null`},
		{true, `true`},
		{map[string]interface{}{}, `{}`},
		{[]interface{}{}, `[]`},
		{[]string{}, `[]`},
		{map[string]interface{}{"n": "a&<b>/"}, "{\n    \"n\": \"a&<b>/\"\n}"},
		{"é😀\x7f\x00\u2028\"\\\n\r\t\b\f", `"\u00e9\ud83d\ude00\u007f\u0000\u2028\"\\\n\r\t\b\f"`},
		{3.0, `3.0`}, {2.5, `2.5`}, {math.Copysign(0, -1), `-0.0`},
		{1e16, `1e+16`}, {1e15, `1000000000000000.0`}, {1e-5, `1e-05`}, {0.0001, `0.0001`},
		{123456789012345678.0, `1.2345678901234568e+17`}, {5e-324, `5e-324`}, {tenth + 0.2, `0.30000000000000004`},
		{math.NaN(), `NaN`}, {math.Inf(1), `Infinity`}, {math.Inf(-1), `-Infinity`},
		{42, `42`}, {int64(-7), `-7`}, {uint8(5), `5`}, {big70, `1180591620717411303424`},
		{json.Number("12"), `12`},
		{[]interface{}{1, map[string]interface{}{"b": 1, "a": []interface{}{}}},
			"[\n    1,\n    {\n        \"a\": [],\n        \"b\": 1\n    }\n]"},
		{map[string]string{"z": "1", "a": "2"}, "{\n    \"a\": \"2\",\n    \"z\": \"1\"\n}"},
		{struct {
			A int `json:"a"`
		}{1}, "{\n    \"a\": 1\n}"},
	}
	for _, tt := range tests {
		got, err := DumpsTTP(tt.in)
		if err != nil {
			t.Errorf("DumpsTTP(%#v): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("DumpsTTP(%#v)\n got %s\nwant %s", tt.in, got, tt.want)
		}
	}
}

// TestDumpsTTP_Python compares DumpsTTP with Python's json.dumps, called
// as TTP's json formatter calls it (GOTTP_PYTHON).
func TestDumpsTTP_Python(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	// Each case is a Python literal and the same value in Go.
	cases := []struct {
		py  string
		go_ interface{}
	}{
		{`{"g": {"n": "a&<b>"}}`, map[string]interface{}{"g": map[string]interface{}{"n": "a&<b>"}}},
		{`[{"n": "é ñ 中文 😀 \u00a0 \x1f \x7f"}]`, []interface{}{map[string]interface{}{"n": "é ñ 中文 😀 \u00a0 \x1f \x7f"}}},
		{`[[{"g": [{"x": 3.0}, {"x": 2.5}]}]]`, []interface{}{[]interface{}{map[string]interface{}{"g": []interface{}{map[string]interface{}{"x": 3.0}, map[string]interface{}{"x": 2.5}}}}}},
		{`[1e16, 1e15, 1e-5, 1e-4, -0.0, 1e300, 2.2250738585072014e-308, 0.1, 100.0, 12345678.9]`, []interface{}{1e16, 1e15, 1e-5, 1e-4, math.Copysign(0, -1), 1e300, 2.2250738585072014e-308, 0.1, 100.0, 12345678.9}},
		{`{"b": [], "a": {}, "é": None, "E": True, "": [False, 0, -1]}`, map[string]interface{}{"b": []interface{}{}, "a": map[string]interface{}{}, "é": nil, "E": true, "": []interface{}{false, 0, -1}}},
		{`{"k\n\"": "\\ / \t"}`, map[string]interface{}{"k\n\"": "\\ / \t"}},
	}
	for _, c := range cases {
		cmd := exec.Command(py, "-I", "-c", `import json, sys; sys.stdout.write(json.dumps(eval(sys.argv[1]), sort_keys=True, indent=4, separators=(",", ": ")))`, c.py)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("python %s: %v", c.py, err)
		}
		got, err := DumpsTTP(c.go_)
		if err != nil {
			t.Fatal(err)
		}
		if got != out.String() {
			t.Errorf("%s:\n got %s\nwant %s", c.py, got, out.String())
		}
		// Dumps is json.dumps with its defaults, as the syslog returner
		// calls it (#254); the cases' dicts are in sorted key order.
		cmd = exec.Command(py, "-I", "-c", `import json, sys; sys.stdout.write(json.dumps(eval(sys.argv[1]), sort_keys=True))`, c.py)
		out.Reset()
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("python %s: %v", c.py, err)
		}
		if got, err = Dumps(c.go_); err != nil {
			t.Fatal(err)
		}
		if got != out.String() {
			t.Errorf("Dumps %s:\n got %s\nwant %s", c.py, got, out.String())
		}
	}
}

// TestLoadsDumps_Python checks that JSON read by Loads and written by
// DumpsTTP gives Python's json.dumps(json.loads(text)), as TTP writes a
// JSON lookup's or vars' values (GOTTP_PYTHON).
func TestLoadsDumps_Python(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	for _, text := range []string{
		`{"big": 12345678901234567890, "neg": -12345678901234567890, "max": 9223372036854775807, "over": 9223372036854775808}`,
		`[5, 7.0, 1e2, -0, 0.5, 1E400, 123456789012345678901234567890.5]`,
	} {
		cmd := exec.Command(py, "-I", "-c", `import json, sys; sys.stdout.write(json.dumps(json.loads(sys.argv[1]), sort_keys=True, indent=4, separators=(",", ": ")))`, text)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("python %s: %v", text, err)
		}
		v, err := Loads([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		got, err := DumpsTTP(v)
		if err != nil {
			t.Fatal(err)
		}
		if got != out.String() {
			t.Errorf("%s:\n got %s\nwant %s", text, got, out.String())
		}
	}
}

// TestLoads checks that integers are read as ints, as Python's json.loads
// reads them, and that DumpsTTP writes them back unchanged.
func TestLoads(t *testing.T) {
	v, err := Loads([]byte(`{"i": 5, "f": 7.0, "e": 1e2, "n": -3, "big": 99999999999999999999, "l": [1, 2.5, {"x": 0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]interface{})
	for k, want := range map[string]interface{}{"i": 5, "f": 7.0, "e": 100.0, "n": -3} {
		if m[k] != want {
			t.Errorf("%s = %#v, want %#v", k, m[k], want)
		}
	}
	if b, ok := m["big"].(*big.Int); !ok || b.String() != "99999999999999999999" {
		t.Errorf("big = %#v, want *big.Int 99999999999999999999", m["big"])
	}
	l := m["l"].([]interface{})
	if l[0] != 1 || l[1] != 2.5 || l[2].(map[string]interface{})["x"] != 0 {
		t.Errorf("l = %#v", l)
	}
	if got, _ := DumpsTTP(l); got != "[\n    1,\n    2.5,\n    {\n        \"x\": 0\n    }\n]" {
		t.Errorf("DumpsTTP(l) = %s", got)
	}
	for _, bad := range []string{`{"a": 1} x`, `{`, ``} {
		if _, err := Loads([]byte(bad)); err == nil {
			t.Errorf("Loads(%q): no error", bad)
		}
	}
}

func TestDumpsCompact(t *testing.T) {
	got, err := DumpsCompact(map[string]interface{}{"b": []interface{}{3.0, 3, "<a&b>"}, "a": map[string]interface{}{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":{},"b":[3.0,3,"<a&b>"]}`; got != want {
		t.Errorf("DumpsCompact = %s, want %s", got, want)
	}
}
