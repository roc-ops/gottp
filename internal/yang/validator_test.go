package yang

import (
	"strings"
	"testing"
)

const testLeafListYANG = `
module test-leaflist {
    namespace "urn:test:leaflist";
    prefix tll;

    container test-data {
        leaf-list string-list {
            type string;
        }
        leaf-list decimal-list {
            type decimal64 {
                fraction-digits 1;
            }
        }
        leaf regular-leaf {
            type string;
        }
        leaf-list int-list {
            type uint32;
        }
    }
}
`

func setupValidator(t *testing.T) *Validator {
	t.Helper()

	ms := NewModuleSet()
	if err := ms.AddModule("test-leaflist", testLeafListYANG); err != nil {
		t.Fatalf("Failed to add YANG module: %v", err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatalf("Failed to process YANG modules: %v", err)
	}

	return NewValidator(ms)
}

func TestLeafListStringValidation(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"string-list": []interface{}{"a", "b", "c"},
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if !result.Valid {
		t.Errorf("Expected valid result, got errors: %v", formatErrors(result))
	}
}

func TestLeafListStringInvalidElement(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"string-list": []interface{}{"a", 123, "c"},
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if result.Valid {
		t.Error("Expected invalid result for non-string element in string leaf-list")
	}

	// Check that the error references element [1]
	found := false
	for _, err := range result.Errors {
		if strings.Contains(err.Message, "element [1]") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Expected error referencing element [1], got: %v", formatErrors(result))
	}
}

func TestLeafListDecimal64WithFloats(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"decimal-list": []interface{}{1.5, 2.3, 3.7},
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if !result.Valid {
		t.Errorf("Expected valid result for float64 values in decimal64 leaf-list, got errors: %v", formatErrors(result))
	}
}

func TestLeafListDecimal64WithIntegers(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"decimal-list": []interface{}{52, 52, 52},
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if !result.Valid {
		t.Errorf("Expected valid result for integer values in decimal64 leaf-list, got errors: %v", formatErrors(result))
	}
}

func TestLeafListDecimal64Mixed(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"decimal-list": []interface{}{20.2, 20.2, 17},
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if !result.Valid {
		t.Errorf("Expected valid result for mixed int/float values in decimal64 leaf-list, got errors: %v", formatErrors(result))
	}
}

func TestRegularLeafStillWorks(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"regular-leaf": "hello",
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if !result.Valid {
		t.Errorf("Expected valid result for regular string leaf, got errors: %v", formatErrors(result))
	}
}

func TestRegularLeafInvalidType(t *testing.T) {
	v := setupValidator(t)

	data := map[string]interface{}{
		"regular-leaf": 123,
	}

	result := v.Validate(data, "test-leaflist:test-data", "test")
	if result.Valid {
		t.Error("Expected invalid result for integer value in string leaf")
	}

	// Verify the error mentions the field name
	found := false
	for _, err := range result.Errors {
		if strings.Contains(err.Message, "regular-leaf") && strings.Contains(err.Message, "invalid type") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Expected type error for 'regular-leaf', got: %v", formatErrors(result))
	}
}

func formatErrors(result *ValidationResult) string {
	var msgs []string
	for _, err := range result.Errors {
		msgs = append(msgs, err.Message)
	}
	return strings.Join(msgs, "; ")
}

const g9YANG = `module g9 {
  yang-version 1.1; namespace "urn:example:g9"; prefix c;
  container top {
    list item {
      key name;
      leaf name { type string; }
      container config { leaf mtu { type uint16; } }
      container state {
        config false;
        leaf oper { type string; mandatory true; }
        leaf type { type string; mandatory true; }
      }
      list stat { config false; key k; min-elements 1; leaf k { type string; } }
    }
  }
}`

// #635 G9: validated as configuration, the data may hold no config false node,
// and those nodes' mandatory, min-elements and the like don't apply.
func TestConfigContentHoldsNoStateNodes(t *testing.T) {
	v := newTestValidator(t, "g9", g9YANG)
	cfgOnly := []map[string]interface{}{{"name": "a", "config": map[string]interface{}{"mtu": int64(1500)}}}
	// Operational (the default): every node, so the state is required.
	r := v.Validate(cfgOnly, "g9:top/item", "g")
	assertInvalid(t, r, "oper", "Required field")
	assertInvalid(t, r, "stat", "min-elements")
	// Configuration: the record is valid.
	assertClean(t, v.ValidateRecordsWith(cfgOnly, "g9:top/item", "g", RecordOptions{Config: true}))
	// and a config false node in it is an error, once, at its top.
	withState := []map[string]interface{}{{"name": "a", "state": map[string]interface{}{"oper": "up", "type": "x"}, "stat": []interface{}{map[string]interface{}{"k": "x"}}}}
	r = v.ValidateRecordsWith(withState, "g9:top/item", "g", RecordOptions{Config: true})
	assertInvalid(t, r, "state", "config false")
	assertInvalid(t, r, "stat", "config false")
	if len(r.Errors) != 2 {
		t.Errorf("want two errors, got %s", formatErrors(r))
	}
	assertClean(t, v.Validate(withState, "g9:top/item", "g"))
	// A path into config false data validated as configuration.
	r = v.ValidateRecordsWith([]map[string]interface{}{{"oper": "up", "type": "x"}}, "g9:top/item/state", "g", RecordOptions{Config: true})
	assertInvalid(t, r, "", "config false")
}

// #635 G10: the message of a missing mandatory node names its path from the
// record, so state/type and config/type are told apart.
func TestMissingMandatoryNamesItsPath(t *testing.T) {
	v := newTestValidator(t, "g9", g9YANG)
	r := v.Validate([]map[string]interface{}{{"name": "a", "state": map[string]interface{}{"oper": "up"}}}, "g9:top/item", "g")
	assertInvalid(t, r, "type", "Required field 'state/type' is missing in item 0")
	// Under an absent non-presence container too.
	r = v.Validate([]map[string]interface{}{{"name": "a", "stat": []interface{}{map[string]interface{}{"k": "x"}}}}, "g9:top/item", "g")
	assertInvalid(t, r, "oper", "Required field 'state/oper' is missing in item 0")
	// A field of the record itself keeps its plain name.
	v2 := newTestValidator(t, "g10", `module g10 { namespace "urn:example:g10"; prefix g;
  container c { leaf m { type string; mandatory true; } } }`)
	assertInvalid(t, v2.Validate(map[string]interface{}{}, "g10:c", "g"), "m", "Required field 'm' is missing")
}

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
