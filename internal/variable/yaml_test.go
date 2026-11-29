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
