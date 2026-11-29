package variable

import (
	"reflect"
	"testing"
)

// TestUnmarshalYAMLRepeatedKeys checks that a repeated mapping key keeps
// its last value, as PyYAML's safe_load does, at any depth and also under
// an anchor.
func TestUnmarshalYAMLRepeatedKeys(t *testing.T) {
	data := "a: 1\nb: {x: 1, x: 2}\na: [1, 2]\nc: &anchor\n  y: 1\n  y: 3\nd: *anchor\n"
	var got map[string]interface{}
	if err := UnmarshalYAML([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"a": []interface{}{1, 2},
		"b": map[string]interface{}{"x": 2},
		"c": map[string]interface{}{"y": 3},
		"d": map[string]interface{}{"y": 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	var empty map[string]interface{}
	if err := UnmarshalYAML([]byte(""), &empty); err != nil || empty != nil {
		t.Errorf("empty: got %#v, %v", empty, err)
	}
	if err := UnmarshalYAML([]byte("a: [1"), &empty); err == nil {
		t.Error("malformed YAML: want an error")
	}
}

// TestUnmarshalYAMLPyYAMLKeys checks keys PyYAML's safe_load reads as one
// Python dict key, and repeated << merge keys, against PyYAML's results.
func TestUnmarshalYAMLPyYAMLKeys(t *testing.T) {
	anchors := "a: &a {w: 1, a: 1}\nb: &b {w: 2, b: 2}\nc: &c {w: 3, c: 3}\n"
	for _, c := range []struct {
		data string
		key  string
		want interface{}
	}{
		// 1, 1.0 and true are one Python key: the first, with the last value.
		{"1: int\n1.0: float\ntrue: bool\nb: s\n", "", map[string]interface{}{"1": "bool", "b": "s"}},
		{anchors + "x:\n  <<: *a\n  <<: *b\n", "x", map[string]interface{}{"a": 1, "b": 2, "w": 2}},
		{anchors + "x:\n  <<: [*a, *b]\n  <<: *c\n", "x", map[string]interface{}{"a": 1, "b": 2, "c": 3, "w": 3}},
		{anchors + "x:\n  <<: *c\n  w: 0\n  <<: [*a, *b]\n", "x", map[string]interface{}{"a": 1, "b": 2, "c": 3, "w": 0}},
		{anchors + "x:\n  <<: *c\n  <<: [*a, *b]\n", "x", map[string]interface{}{"a": 1, "b": 2, "c": 3, "w": 1}},
	} {
		var got map[string]interface{}
		if err := UnmarshalYAML([]byte(c.data), &got); err != nil {
			t.Fatalf("%q: %v", c.data, err)
		}
		var v interface{} = got
		if c.key != "" {
			v = got[c.key]
		}
		if !reflect.DeepEqual(v, c.want) {
			t.Errorf("%q: got %#v, want %#v", c.data, v, c.want)
		}
	}
}

// TestPythonDictEqualKeys checks that dict keys Python finds equal (1, 1.0
// and True) are one key, the first, with the last value, as in Python.
func TestPythonDictEqualKeys(t *testing.T) {
	got, err := NewLoader().LoadPython(`{1: "int", 1.0: "float", True: "bool", 0: "z", False: "f", "b": "s"}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"1": "bool", "0": "f", "b": "s"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}
