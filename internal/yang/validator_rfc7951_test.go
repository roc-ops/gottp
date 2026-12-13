package yang

// The goyang validator over RFC 7951's JSON encoding (#635), on invented
// modules.

import (
	"math/big"
	"testing"
)

const g4YANG = `module g4 {
  yang-version 1.1; namespace "urn:example:g4"; prefix g4;
  container top {
    leaf u64 { type uint64; }
    leaf i64 { type int64; }
    leaf r64 { type uint64 { range "10..20"; } }
    leaf d2 { type decimal64 { fraction-digits 2; } }
    leaf d2r { type decimal64 { fraction-digits 2; range "0..1.5"; } }
    leaf-list l64 { type uint64; }
    leaf un { type union { type uint64; type enumeration { enum auto; } } }
    leaf u32 { type uint32; }
  }
}`

// #635 G4: int64, uint64 and decimal64 values in RFC 7951's string form (6.1)
// are the numbers they spell; the plain number form TTP output uses is
// still accepted.
func TestRFC7951StringNumbers(t *testing.T) {
	v := newTestValidator(t, "g4", g4YANG)
	big2to64 := new(big.Int).Lsh(big.NewInt(1), 64)
	valid := []map[string]interface{}{
		{"u64": "18446744073709551615"},
		{"u64": "0"},
		{"i64": "-9223372036854775808"},
		{"i64": "+5"},
		{"r64": "15"},
		{"d2": "1.25"},
		{"d2": "-0.5"},
		{"d2": "3"},
		{"d2": "1.50"},
		{"d2r": "1.5"},
		{"l64": []interface{}{"1", "18446744073709551615"}},
		{"un": "18446744073709551615"},
		{"un": "auto"},
		// The plain number forms.
		{"u64": int64(5)},
		{"u64": new(big.Int).Sub(big2to64, big.NewInt(1))},
		{"i64": float64(-3)},
		{"d2": 1.25},
		{"d2": int64(3)},
	}
	for _, rec := range valid {
		assertClean(t, v.Validate(rec, "g4:top", "g"))
	}
	invalid := []struct {
		rec   map[string]interface{}
		field string
		want  string
	}{
		{map[string]interface{}{"u64": "18446744073709551616"}, "u64", "out of range"},
		{map[string]interface{}{"u64": "-1"}, "u64", "out of range"},
		{map[string]interface{}{"i64": "9223372036854775808"}, "i64", "out of range"},
		{map[string]interface{}{"u64": "abc"}, "u64", "expected uint64"},
		{map[string]interface{}{"u64": " 5"}, "u64", "expected uint64"},
		{map[string]interface{}{"u64": "5.0"}, "u64", "expected uint64"},
		{map[string]interface{}{"u64": "1e3"}, "u64", "expected uint64"},
		{map[string]interface{}{"r64": "21"}, "r64", "out of range"},
		{map[string]interface{}{"r64": "99999999999999999999"}, "r64", "out of range"},
		{map[string]interface{}{"d2": "1e3"}, "d2", "expected decimal64"},
		{map[string]interface{}{"d2": "NaN"}, "d2", "expected decimal64"},
		{map[string]interface{}{"d2": " 1"}, "d2", "expected decimal64"},
		{map[string]interface{}{"d2r": "1.51"}, "d2r", "out of range"},
		{map[string]interface{}{"l64": []interface{}{"1", "x"}}, "l64", "expected uint64"},
		{map[string]interface{}{"un": "18446744073709551616"}, "un", "member types"},
		// A 32-bit integer is a JSON number in RFC 7951, never a string.
		{map[string]interface{}{"u32": "5"}, "u32", "expected uint32"},
	}
	for _, tc := range invalid {
		assertInvalid(t, v.Validate(tc.rec, "g4:top", "g"), tc.field, tc.want)
	}
	// fraction-digits holds only in RFC 7951 data: the schema inferrer
	// gives every to_float leaf fraction-digits 6, counting on a parse's
	// output not being held to it.
	assertClean(t, v.Validate(map[string]interface{}{"d2": 1.255}, "g4:top", "g"))
	strict := RecordOptions{RFC7951: true}
	assertClean(t, v.ValidateRecordsWith(map[string]interface{}{"d2": "1.25"}, "g4:top", "g", strict))
	assertClean(t, v.ValidateRecordsWith(map[string]interface{}{"d2": "1.250"}, "g4:top", "g", strict))
	assertInvalid(t, v.ValidateRecordsWith(map[string]interface{}{"d2": "1.255"}, "g4:top", "g", strict), "d2", "fraction-digits 2")
	assertInvalid(t, v.ValidateRecordsWith(map[string]interface{}{"d2": 1.25}, "g4:top", "g", strict), "d2", "JSON number")
}

var g5Mods = map[string]string{
	"g5m": `module g5m {
  yang-version 1.1; namespace "urn:example:g5m"; prefix m;
  container top { list item { key name; leaf name { type string; } leaf octets { type uint64; } } }
}`,
	"g5a": `module g5a {
  yang-version 1.1; namespace "urn:example:g5a"; prefix a;
  import g5m { prefix m; }
  augment "/m:top/m:item" { leaf extra { type uint8; } container box { leaf n { type uint8; } } }
}`,
}

// #635 G5: a member named "<module>:<name>" (RFC 7951 4), the module being the
// node's own and not its parent's, is the node; its subtree is validated.
func TestRFC7951QualifiedMembers(t *testing.T) {
	v := newTestValidatorMods(t, g5Mods)
	rec := func(kv ...interface{}) map[string]interface{} {
		m := map[string]interface{}{"name": "x"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	assertClean(t, v.Validate(rec("g5a:extra", int64(9)), "g5m:top/item", "g"))
	assertClean(t, v.Validate(rec("g5a:box", map[string]interface{}{"n": int64(1)}), "g5m:top/item", "g"))
	// The bare name TTP output uses is still the node.
	assertClean(t, v.Validate(rec("extra", int64(9)), "g5m:top/item", "g"))
	assertInvalid(t, v.Validate(rec("g5a:extra", int64(300)), "g5m:top/item", "g"), "extra", "out of range")
	assertInvalid(t, v.Validate(rec("g5a:box", map[string]interface{}{"n": int64(300)}), "g5m:top/item", "g"), "n", "out of range")
	// RFC 7951 4: a node of its parent's module has the simple name.
	assertInvalid(t, v.Validate(rec("g5m:octets", int64(1)), "g5m:top/item", "g"), "g5m:octets", "simple name 'octets'")
	// A node given twice, under both names.
	assertInvalid(t, v.Validate(rec("extra", int64(1), "g5a:extra", int64(2)), "g5m:top/item", "g"), "extra", "twice")
	// A qualifier naming another module than the node's: not the node.
	assertWarned(t, v.Validate(rec("g5m:extra", int64(1)), "g5m:top/item", "g"), "g5m:extra", "not defined in YANG schema")
	assertWarned(t, v.Validate(rec("nosuch:extra", int64(1)), "g5m:top/item", "g"), "nosuch:extra", "not defined in YANG schema")
	// G4 and G5 together, as #631's repro has them.
	r := v.Validate([]map[string]interface{}{{"name": "x", "octets": "18446744073709551615", "g5a:extra": int64(300)}}, "g5m:top/item", "g")
	assertInvalid(t, r, "extra", "out of range")
	if len(r.Errors) != 1 {
		t.Errorf("want only the extra error, got %s", formatErrors(r))
	}
}
