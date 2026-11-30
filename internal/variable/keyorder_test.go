package variable

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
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

// TestKeyOrderUnknown: a yaml mapping with a << merge key has the merged
// keys first, as PyYAML's flatten_mapping puts them (#414), and a python
// dict with a repeated key keeps its first place.
func TestKeyOrderUnknown(t *testing.T) {
	l := NewLoader()
	vars, err := l.Load("base: &b {y: 1}\ns:\n  x: 2\n  <<: *b\n", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if keys, _ := l.KeyOrder(vars).Var("s").Keys(nil); !reflect.DeepEqual(keys, []string{"y", "x"}) {
		t.Errorf("merge key: keys %v, want [y x]", keys)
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
	o.Keep(map[string]bool{"t": true}, false)
	if want := (VarsOrder{"t": {`[]`: {"d", "c"}}}); !reflect.DeepEqual(o, want) {
		t.Errorf("Keep: %v, want %v", o, want)
	}
	// With tuples, a variable keep doesn't hold keeps its tuple marks.
	o = VarsOrder{"s": {`[]`: {"b", "a"}, `["b"]`: TupleMark}, "t": {`[]`: {"d", "c"}}, "u": {`[]`: {"f", "e"}}}
	o.Keep(map[string]bool{"t": true}, true)
	if want := (VarsOrder{"s": {`["b"]`: TupleMark}, "t": {`[]`: {"d", "c"}}}); !reflect.DeepEqual(o, want) {
		t.Errorf("Keep with tuples: %v, want %v", o, want)
	}
}

// TestKeyOrderSurvivesMemoryReuse: a value a later line replaces is
// garbage, whose memory a later value may get; its tuple mark or its
// dict order must not pass to that value. The test collects garbage
// before each line, so a later list or dict is likely to get a freed
// tuple's or dict's memory (#355).
func TestKeyOrderSurvivesMemoryReuse(t *testing.T) {
	testHookLine = runtime.GC
	defer func() { testHookLine = nil }()
	var text strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&text, "t = ('b', 'c')\nd = {'y': 1, 'x': 2}\nl%d = ['b', 'c']\ne%d = {'x': 1, 'y': 2}\n", i, i)
	}
	text.WriteString("sch = {'a': {'excludes': ['b', 'c']}, 'b': {}, 'c': {}}\n")
	for run := 0; run < 5; run++ {
		l := NewLoader()
		vars, err := l.Load(text.String(), "python")
		if err != nil {
			t.Fatal(err)
		}
		order := l.KeyOrder(vars)
		for name, v := range vars {
			if _, isList := v.([]interface{}); isList && name != "t" && order.Var(name).IsTuple(nil) {
				t.Fatalf("run %d: the list %s = %v is marked a tuple", run, name, v)
			}
			if name[0] == 'e' {
				if keys, ok := order.Var(name).Keys(nil); ok && !reflect.DeepEqual(keys, []string{"x", "y"}) {
					t.Fatalf("run %d: %s has the order %v, want [x y]", run, name, keys)
				}
			}
		}
		if order.Var("sch").IsTuple([]interface{}{"a", "excludes"}) {
			t.Fatalf("run %d: sch's excludes list is marked a tuple", run)
		}
		if !order.Var("t").IsTuple(nil) {
			t.Fatalf("run %d: t is not marked a tuple", run)
		}
	}
}

// A VarsOrder saved as SharedOrders expands to itself: the rest shape's
// names come from the data, but for those it doesn't hold as a dict or a
// list, and a name of data without an order stays without one (#414).
func TestSharedOrdersRoundTrip(t *testing.T) {
	a := KeyOrder{"": {"z", "a"}, "z": {"y", "x"}}
	b := KeyOrder{"": {"b", "a"}}
	o := VarsOrder{"r1": a, "r2": a, "r3": a, "r4": b, "gone": a, "scalar": a}
	data := map[string]interface{}{
		"r1": map[string]interface{}{}, "r2": map[string]interface{}{}, "r3": []interface{}{},
		"r4": map[string]interface{}{}, "none": map[string]interface{}{}, "scalar": 1,
	}
	s := o.Share(data)
	if s.Rest == 0 || len(s.Shapes) != 2 || !reflect.DeepEqual(s.None, []string{"none"}) || !reflect.DeepEqual(s.Names[s.Rest-1], []string{"gone", "scalar"}) {
		t.Fatalf("Share: %+v", s)
	}
	if got := s.Expand(data); !reflect.DeepEqual(got, o) {
		t.Errorf("Expand: %v, want %v", got, o)
	}
	if (VarsOrder{}).Share(data) != nil || (*SharedOrders)(nil).Expand(data) != nil {
		t.Error("empty")
	}
}
