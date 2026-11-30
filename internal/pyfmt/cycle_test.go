package pyfmt

import (
	"regexp"
	"testing"
)

// A value that holds itself is written as PyYAML 6.0 and Python 3.12's
// pprint write it: an anchor and an alias, and "<Recursion on ...>" (the
// id is the Go value's address, so the tests drop it). The texts are
// Python's for the same objects.
func TestCyclicValues(t *testing.T) {
	d := map[string]interface{}{"a": []interface{}{1}}
	d["self"] = d
	l := []interface{}{1, nil}
	l[1] = l
	// A deepdiff report added to the results it compares (#286).
	r := []interface{}{map[string]interface{}{"x": "1"}}
	root := map[string]interface{}{"old_value": r}
	res := map[string]interface{}{"a": r, "diff": map[string]interface{}{"type_changes": map[string]interface{}{"root": root}}}
	root["new_value"] = res

	ids := regexp.MustCompile(`with id=\d+>`)
	for _, c := range []struct {
		name         string
		v            interface{}
		yaml, pprint string
	}{
		{"dict", d, "&id001\na:\n- 1\nself: *id001\n", "{'a': [1], 'self': <Recursion on dict with id=>}"},
		{"list", l, "&id001\n- 1\n- *id001\n", "[1, <Recursion on list with id=>]"},
		{"report", []interface{}{r, res},
			"- &id001\n  - x: '1'\n- &id002\n  a: *id001\n  diff:\n    type_changes:\n      root:\n        new_value: *id002\n        old_value: *id001\n",
			""},
		{"report dict", res, "",
			"{   'a': [{'x': '1'}],\n    'diff': {   'type_changes': {   'root': {   'new_value': <Recursion on dict with id=>,\n                                                'old_value': [{'x': '1'}]}}}}"},
	} {
		if c.yaml != "" {
			got, err := YAMLDump(c.v)
			if err != nil || got != c.yaml {
				t.Errorf("%s: YAMLDump = %q, %v; want %q", c.name, got, err, c.yaml)
			}
		}
		if c.pprint != "" {
			got, err := PFormat(c.v)
			if got = ids.ReplaceAllString(got, "with id=>"); err != nil || got != c.pprint {
				t.Errorf("%s: PFormat = %q, %v; want %q", c.name, got, err, c.pprint)
			}
		}
	}
}
