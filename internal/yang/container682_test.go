package yang

import "testing"

// #682: a value of the wrong shape under a container or list is an error,
// never skipped; a container's values are checked like a list entry's.
const containerYANG = `
module t-cont {
  namespace "urn:t:cont"; prefix tc;
  container sys {
    leaf mtu { type int16; }
    container limits { leaf mtu { type int16; } }
    list port { key name; leaf name { type string; } leaf mtu { type int16; } }
    choice mode { case a { container auto { leaf mtu { type int16; } } } }
  }
  list cpu { key id; leaf id { type uint8; } }
}`

func TestContainerShapes(t *testing.T) {
	v := newTestValidator(t, "t-cont", containerYANG)
	val := func(d interface{}) *ValidationResult { return v.Validate(d, "t-cont:sys", "sys") }

	assertValid(t, val(map[string]interface{}{"mtu": 1500, "limits": map[string]interface{}{"mtu": 9000},
		"port": []interface{}{map[string]interface{}{"name": "a", "mtu": 1}}, "auto": map[string]interface{}{"mtu": 1}}))
	// A list's one entry may come as an object, as TTP gives one match.
	assertValid(t, val(map[string]interface{}{"port": map[string]interface{}{"name": "a", "mtu": 1}}))

	assertInvalid(t, val(map[string]interface{}{"mtu": 99999}), "mtu", "out of range")
	assertInvalid(t, val(map[string]interface{}{"limits": map[string]interface{}{"mtu": "abc"}}), "mtu", "expected int16")

	r := val(map[string]interface{}{"limits": []interface{}{map[string]interface{}{"mtu": 1}, map[string]interface{}{"mtu": 99999}}})
	assertInvalid(t, r, "limits", "is a container, which holds one instance, but its value is a list of 2 entries")
	assertInvalid(t, r, "mtu", "out of range in item 1")
	// A container in a case is a container too.
	assertInvalid(t, val(map[string]interface{}{"auto": []interface{}{map[string]interface{}{"mtu": 1}}}), "auto", "is a container, which holds one instance, but its value is a list of 1 entry")

	assertInvalid(t, val(map[string]interface{}{"limits": "abc"}), "limits", "is a container, but its value has a string, expected an object")
	assertInvalid(t, val(map[string]interface{}{"port": 7}), "port", "is a list, but its value has a number (int), expected an object")
	assertInvalid(t, val(map[string]interface{}{"port": []interface{}{"x"}}), "port", "entry [0] has a string, expected an object")

	// Records of a group bound to a container: one is fine, two are a
	// list where the schema has a container, and each is still checked.
	assertValid(t, v.Validate([]map[string]interface{}{{"mtu": 1}}, "t-cont:sys", "sys"))
	r = v.Validate([]map[string]interface{}{{"mtu": 1}, {"mtu": 99999}}, "t-cont:sys", "sys*")
	assertInvalid(t, r, "", "names container 'sys', which holds one instance, but the group has 2 records")
	assertInvalid(t, r, "mtu", "out of range in item 1")
	// A list's records are its entries.
	assertValid(t, v.Validate([]map[string]interface{}{{"id": 1}, {"id": 2}}, "t-cont:cpu", "cpu*"))
}

// A leaf has one value: a list where the schema has a leaf is an error;
// RFC 7951's [null] for an empty leaf and a leaf-list's list are not.
func TestLeafGivenAList(t *testing.T) {
	v := newTestValidator(t, "t-leaf", `module t-leaf { namespace "urn:t:leaf"; prefix tl;
  container c { leaf mtu { type int16; } leaf flag { type empty; } leaf-list tags { type string; } } }`)
	r := v.Validate(map[string]interface{}{"mtu": []interface{}{1500, 99}}, "t-leaf:c", "c")
	assertInvalid(t, r, "mtu", "is a leaf, which holds one value, but its value is a list of 2 values")
	assertValid(t, v.Validate(map[string]interface{}{"mtu": 1500, "flag": []interface{}{nil}, "tags": []interface{}{"a", "b"}}, "t-leaf:c", "c"))
}

// A list of objects in Go's []map[string]interface{} is a list like
// []interface{}: one in place of a list is its entries, one in place of a
// container is a list there (#682 review, N1).
func TestTypedListOfObjects(t *testing.T) {
	v := newTestValidator(t, "t-cont", containerYANG)
	assertValid(t, v.Validate(map[string]interface{}{"port": []map[string]interface{}{{"name": "a"}}}, "t-cont:sys", "sys"))
	assertInvalid(t, v.Validate(map[string]interface{}{"port": []map[string]interface{}{{"name": "a", "mtu": 99999}}}, "t-cont:sys", "sys"), "mtu", "out of range")
	assertInvalid(t, v.Validate(map[string]interface{}{"limits": []map[string]interface{}{{"mtu": 1}, {"mtu": 2}}}, "t-cont:sys", "sys"), "limits", "is a container, which holds one instance, but its value is a list of 2 entries")
}

// With Shaped, the caller checks a container's instances in the results,
// so the records' count isn't checked: a "**" path merges them.
func TestShapedSkipsTheRecordCount(t *testing.T) {
	v := newTestValidator(t, "t-cont", containerYANG)
	r := v.ValidateRecordsWith([]map[string]interface{}{{"mtu": 1}, {"mtu": 99999}}, "t-cont:sys", "sys**", RecordOptions{Shaped: true})
	if len(r.Errors) != 1 {
		t.Fatalf("want only the range error, got: %s", formatErrors(r))
	}
	assertInvalid(t, r, "mtu", "out of range in item 1")
}
