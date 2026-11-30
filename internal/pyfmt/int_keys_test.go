package pyfmt

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/pyjson"
)

// Options.IntKey makes keys Python ints: pprint and yaml write them
// unquoted, sorted by value before the str keys, as Python 3.12 and PyYAML
// 6 do; yaml fails on a dict with both.
func TestIntKeys(t *testing.T) {
	inner := map[string]interface{}{"9": "a", "10": "b", "x": "c"}
	data := map[string]interface{}{"k": inner}
	opts := &Options{IntKey: func(m map[string]interface{}, k string) (string, bool) {
		if _, inner := m["9"]; inner && k != "x" {
			return k, true
		}
		return "", false
	}}
	got, err := PFormatWith(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{'k': {9: 'a', 10: 'b', 'x': 'c'}}"; got != want {
		t.Errorf("PFormatWith = %s, want %s", got, want)
	}
	if _, err := YAMLDumpWith(data, opts); err == nil || !strings.Contains(err.Error(), "int keys (9, 10) and str keys ('x')") {
		t.Errorf("YAMLDumpWith error = %v", err)
	}
	delete(inner, "x")
	y, err := YAMLDumpWith(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := "k:\n  9: a\n  10: b\n"; y != want {
		t.Errorf("YAMLDumpWith = %q, want %q", y, want)
	}
}

func TestIntKeysJSON(t *testing.T) {
	m := map[string]interface{}{"9": 1, "010": 2}
	got, err := pyjson.DumpsTTPWith(m, func(_ map[string]interface{}, k string) (string, bool) {
		return strings.TrimLeft(k, "0"), true
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n    \"9\": 1,\n    \"10\": 2\n}"; got != want {
		t.Errorf("DumpsTTPWith = %q, want %q", got, want)
	}
}
