package pyfmt

import "testing"

// A value that holds itself fails the yaml and pprint formatters, as it
// did before #286: gottp's results never hold themselves (a deepdiff
// add_field report holds a copy of the results it is added to), so only a
// caller's own Go value can. A value held twice without a cycle is no
// cycle: yaml writes an alias for it.
func TestCyclicValues(t *testing.T) {
	d := map[string]interface{}{"a": []interface{}{1}}
	d["self"] = d
	l := []interface{}{1, nil}
	l[1] = l
	deep := map[string]interface{}{"x": []interface{}{map[string]interface{}{}}}
	deep["x"].([]interface{})[0].(map[string]interface{})["back"] = deep
	for name, v := range map[string]interface{}{"dict": d, "list": l, "deep": deep} {
		if got, err := YAMLDump(v); err == nil {
			t.Errorf("%s: YAMLDump = %q, want an error", name, got)
		}
		if got, err := PFormat(v); err == nil {
			t.Errorf("%s: PFormat = %q, want an error", name, got)
		}
	}

	shared := []interface{}{map[string]interface{}{"x": "1"}}
	twice := map[string]interface{}{"a": shared, "b": map[string]interface{}{"c": shared}}
	if got, err := YAMLDump(twice); err != nil || got != "a: &id001\n- x: '1'\nb:\n  c: *id001\n" {
		t.Errorf("shared: YAMLDump = %q, %v", got, err)
	}
	if got, err := PFormat(twice); err != nil || got != "{'a': [{'x': '1'}], 'b': {'c': [{'x': '1'}]}}" {
		t.Errorf("shared: PFormat = %q, %v", got, err)
	}
}
