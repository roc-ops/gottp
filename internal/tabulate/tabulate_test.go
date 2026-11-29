package tabulate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/call"
)

// goldenCase is one table python-tabulate 0.9.0 drew (testdata/gen_golden.py).
type goldenCase struct {
	Rows     [][]interface{} `json:"rows"`
	Headers  []string        `json:"headers"`
	Attrs    string          `json:"attrs"`
	Expected *string         `json:"expected"`
	Error    string          `json:"error"`
}

// pyValue turns a decoded JSON value into the value Python had: a number
// without a point or exponent is an int.
func pyValue(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := x.Int64(); err == nil {
				return int(i)
			}
			n, _ := new(big.Int).SetString(s, 10)
			return n
		}
		f, _ := x.Float64()
		return f
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = pyValue(item)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, item := range x {
			out[k] = pyValue(item)
		}
		return out
	}
	return v
}

func runAttrs(rows [][]interface{}, headers []string, attrs string) (string, error) {
	c, err := call.Parse("format_attributes(" + attrs + ")")
	if err != nil {
		return "", err
	}
	o, err := FromCall(c)
	if err != nil {
		return "", err
	}
	return Tabulate(rows, headers, o)
}

func TestGolden(t *testing.T) {
	path := "testdata/golden.json"
	if p := os.Getenv("TABULATE_GOLDEN"); p != "" {
		path = p // a larger set from gen_golden.py
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var cases []goldenCase
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 1000 {
		t.Fatalf("only %d golden cases", len(cases))
	}
	for i, c := range cases {
		rows := make([][]interface{}, len(c.Rows))
		for r, row := range c.Rows {
			rows[r] = pyValue(row).([]interface{})
		}
		name := fmt.Sprintf("%04d", i)
		got, err := runAttrs(rows, c.Headers, c.Attrs)
		switch {
		case c.Error != "" && err == nil:
			t.Errorf("%s: attrs %q rows %q: want %s, got %q", name, c.Attrs, c.Rows, c.Error, got)
		case c.Error == "" && err != nil:
			t.Errorf("%s: attrs %q rows %q: unexpected error %v", name, c.Attrs, c.Rows, err)
		case c.Expected != nil && got != *c.Expected:
			t.Errorf("%s: attrs %q headers %q rows %q:\nwant:\n%s\ngot:\n%s", name, c.Attrs, c.Headers, c.Rows, *c.Expected, got)
		}
	}
}

func TestFormatsList(t *testing.T) {
	want := "asciidoc fancy_grid fancy_outline github grid heavy_grid heavy_outline html jira latex latex_booktabs latex_longtable latex_raw mediawiki mixed_grid mixed_outline moinmoin orgtbl outline pipe plain presto pretty psql rounded_grid rounded_outline rst simple simple_grid simple_outline textile tsv unsafehtml youtrack double_grid double_outline"
	got := map[string]bool{}
	for _, f := range Formats() {
		got[f] = true
	}
	for _, f := range strings.Fields(want) {
		if !got[f] {
			t.Errorf("format %s missing", f)
		}
	}
	if len(got) != len(strings.Fields(want)) {
		t.Errorf("got %d formats, want %d", len(got), len(strings.Fields(want)))
	}
}

func TestUnsupportedWrapping(t *testing.T) {
	_, err := runAttrs([][]interface{}{{"a b c"}}, []string{"h"}, "maxcolwidths=2")
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("maxcolwidths: got %v, want a not supported error", err)
	}
}

// TestSeparatingLineCellIsData: tabulate draws a row whose first or second
// cell is "\x01" (SEPARATING_LINE) as a rule, dropping its other cells; here
// it is printed as data (a documented extension).
func TestSeparatingLineCellIsData(t *testing.T) {
	got, err := Tabulate([][]interface{}{{"a", 1}, {"\x01", 2}}, []string{"x", "y"}, NewOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := "x      y\n---  ---\na      1\n\x01      2"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
