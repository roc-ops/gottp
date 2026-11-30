package variable

import (
	"reflect"
	"testing"
)

// TestKeyOrder: a python, json or yaml <vars> body's dicts keep their
// written order, for a Cerberus schema's rules, nested in dicts and lists.
func TestKeyOrder(t *testing.T) {
	want := VarsOrder{"s": {
		`[]`:              {"b", "a"},
		`["b"]`:           {"y", "x"},
		`["a","anyof",0]`: {"z", "c"},
	}}
	cases := []struct{ format, text string }{
		{"python", "s = {'b': {'y': 1, 'x': 2}, 'a': {'anyof': [{'z': 1, 'c': 2}]}}"},
		{"python", "s = {\n  'b': {'y': 1, 'x': 2},\n  'a': {'anyof': [{'z': 1, 'c': 2}]},\n}"},
		{"python", "{'s': {'b': {'y': 1, 'x': 2}, 'a': {'anyof': [{'z': 1, 'c': 2}]}}}"},
		{"json", `{"s": {"b": {"y": 1, "x": 2}, "a": {"anyof": [{"z": 1, "c": 2}]}}}`},
		{"yaml", "s:\n  b: {y: 1, x: 2}\n  a:\n    anyof:\n      - z: 1\n        c: 2\n"},
	}
	for _, c := range cases {
		l := NewLoader()
		vars, err := l.Load(c.text, c.format)
		if err != nil {
			t.Fatalf("%s %q: %v", c.format, c.text, err)
		}
		got := l.KeyOrder(vars)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %q: KeyOrder %v, want %v", c.format, c.text, got, want)
		}
		if keys, ok := got.Var("s").Keys([]interface{}{"a", "anyof", 0}); !ok || !reflect.DeepEqual(keys, []string{"z", "c"}) {
			t.Errorf("%s: Var(s).Keys = %v, %v", c.format, keys, ok)
		}
	}
}

// TestKeyOrderUnknown: a yaml mapping with a << merge key has no known
// order, and a python dict with a repeated key keeps its first place.
func TestKeyOrderUnknown(t *testing.T) {
	l := NewLoader()
	vars, err := l.Load("base: &b {y: 1}\ns:\n  <<: *b\n  x: 2\n", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.KeyOrder(vars).Var("s").Keys(nil); ok {
		t.Error("a mapping with a merge key has a known order")
	}
	vars, err = l.Load("s = {'b': 1, 'a': 2, 'b': 3}", "python")
	if err != nil {
		t.Fatal(err)
	}
	if keys, _ := l.KeyOrder(vars).Var("s").Keys(nil); !reflect.DeepEqual(keys, []string{"b", "a"}) {
		t.Errorf("keys %v, want [b a]", keys)
	}
}

// TestKeyOrderSetVars: a later <vars> tag's variable replaces what an
// earlier one recorded for it.
func TestKeyOrderSetVars(t *testing.T) {
	o := VarsOrder{"s": {`[]`: {"b", "a"}, `["b"]`: {"y", "x"}}, "t": {`[]`: {"d", "c"}}, "u": {`[]`: {"f", "e"}}}
	o.SetVars(map[string]interface{}{"s": map[string]interface{}{}, "u": 1}, VarsOrder{"s": {`[]`: {"q", "p"}}})
	want := VarsOrder{"s": {`[]`: {"q", "p"}}, "t": {`[]`: {"d", "c"}}}
	if !reflect.DeepEqual(o, want) {
		t.Errorf("%v, want %v", o, want)
	}
	o.Keep(map[string]bool{"t": true})
	if want := (VarsOrder{"t": {`[]`: {"d", "c"}}}); !reflect.DeepEqual(o, want) {
		t.Errorf("Keep: %v, want %v", o, want)
	}
}
