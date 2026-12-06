package yang

import (
	"math/big"
	"strings"
	"testing"
)

// The goyang validator's gaps with standard models (#635, found by #631),
// on invented modules: one test per gap.

// newTestValidatorMods loads several modules and returns a Validator.
func newTestValidatorMods(t testing.TB, mods map[string]string) *Validator {
	t.Helper()
	ms := NewModuleSet()
	for name, src := range mods {
		if err := ms.AddModule(name, src); err != nil {
			t.Fatalf("AddModule %s: %v", name, err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatalf("ProcessAllModules: %v", err)
	}
	return NewValidator(ms)
}

// assertClean checks that r is valid with no warnings.
func assertClean(t *testing.T, r *ValidationResult) {
	t.Helper()
	if !r.Valid || len(r.Errors) > 0 || len(r.Warnings) > 0 {
		t.Errorf("expected valid with no warnings, got Valid=%v errors: %s; warnings: %s", r.Valid, formatErrors(r), formatWarnings(r))
	}
}

// assertWarned checks that r has a warning on field containing want.
func assertWarned(t *testing.T, r *ValidationResult, field, want string) {
	t.Helper()
	for _, e := range r.Warnings {
		if e.Field == field && strings.Contains(e.Message, want) {
			return
		}
	}
	t.Errorf("expected a warning on %q containing %q, got: %s (errors: %s)", field, want, formatWarnings(r), formatErrors(r))
}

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

// G4: int64, uint64 and decimal64 values in RFC 7951's string form (6.1)
// are the numbers they spell; the plain number form TTP output uses is
// still accepted.
func TestGap635G4RFC7951Numbers(t *testing.T) {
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

// G5: a member named "<module>:<name>" (RFC 7951 4), the module being the
// node's own and not its parent's, is the node; its subtree is validated.
func TestGap635G5QualifiedMembers(t *testing.T) {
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

const g7YANG = `module g7 {
  yang-version 1.1; namespace "urn:example:g7"; prefix l;
  container top {
    list item {
      key name;
      leaf name { type leafref { path "../config/name"; } }
      container config {
        leaf name { type string; }
        leaf speed { type uint8; }
        leaf peer { type leafref { path "/l:top/l:item/l:name"; } }
        leaf peer-speed { type leafref { path "/l:top/l:item[l:name = current()/../peer]/l:config/l:speed"; } }
        leaf loose { type leafref { path "../../../item/name"; require-instance false; } }
        leaf-list peers { type leafref { path "/top/item/name"; } }
      }
    }
    leaf ref { type leafref { path "/l:top/l:item/l:name"; } }
    leaf sref { type leafref { path "../item/config/speed"; } }
  }
}`

// G7: a leafref's value must be the value of a node its path selects
// (RFC 7950 9.9), unless require-instance is false, and of its target's
// type in either case.
func TestGap635G7Leafref(t *testing.T) {
	v := newTestValidator(t, "g7", g7YANG)
	item := func(name, cfgName string, more ...interface{}) map[string]interface{} {
		cfg := map[string]interface{}{"name": cfgName}
		for i := 0; i < len(more); i += 2 {
			cfg[more[i].(string)] = more[i+1]
		}
		return map[string]interface{}{"name": name, "config": cfg}
	}
	// The record is the list entry: the key's path stays inside it.
	assertClean(t, v.Validate([]map[string]interface{}{item("a", "a")}, "g7:top/item", "g"))
	r := v.Validate([]map[string]interface{}{item("a", "a"), item("x", "y")}, "g7:top/item", "g")
	assertInvalid(t, r, "name", `"x"`)
	if len(r.Errors) != 1 || r.Errors[0].Path != "g7:top/item" || !strings.Contains(r.Errors[0].Message, "in item 1") {
		t.Errorf("want one error at the key of item 1, got %s", formatErrors(r))
	}
	// A record with the key but no config: there is no node with the value.
	assertInvalid(t, v.Validate([]map[string]interface{}{{"name": "a"}}, "g7:top/item", "g"), "name", "../config/name")

	// A leaf-list of leafrefs: each value.
	assertWarned(t, v.Validate([]map[string]interface{}{{"name": "a", "config": map[string]interface{}{"name": "a", "peers": []interface{}{"zz"}}}}, "g7:top/item", "g"), "peers", "isn't checked")
	// require-instance false: only the type is checked.
	assertClean(t, v.Validate([]map[string]interface{}{item("a", "a", "loose", "nowhere")}, "g7:top/item", "g"))
	// A path within the record (relative, not above it).
	tree := func(sref interface{}) map[string]interface{} {
		return map[string]interface{}{"sref": sref, "item": []interface{}{item("a", "a", "speed", int64(5))}}
	}
	assertClean(t, v.Validate(tree(int64(5)), "g7:top", "g"))
	assertInvalid(t, v.Validate(tree(int64(6)), "g7:top", "g"), "sref", "6")
	// The value is of the target's type: a leafref to a uint8.
	assertInvalid(t, v.Validate(tree(int64(300)), "g7:top", "g"), "sref", "out of range")
	assertInvalid(t, v.Validate(tree("fast"), "g7:top", "g"), "sref", "expected uint8")

	// A record's leafref whose path leaves it (an absolute path, or one
	// climbing above the record) can't be decided over partial records:
	// it is refused with a warning saying so, not accepted.
	r = v.Validate([]map[string]interface{}{item("a", "a", "peer", "b")}, "g7:top/item", "g")
	assertWarned(t, r, "peer", "isn't checked")

	// A whole instance (RecordOptions.Instance): every path is decided.
	inst := func(items ...map[string]interface{}) RecordOptions {
		var list []interface{}
		for _, it := range items {
			list = append(list, it)
		}
		return RecordOptions{Instance: map[string]map[string]interface{}{"g7": {"top": map[string]interface{}{"item": list}}}}
	}
	check := func(items ...map[string]interface{}) *ValidationResult {
		o := inst(items...)
		return v.ValidateRecordsWith(o.Instance["g7"], "g7:", "g", o)
	}
	assertClean(t, check(item("a", "a", "peer", "b"), item("b", "b", "peer", "a")))
	assertInvalid(t, check(item("a", "a", "peer", "c"), item("b", "b")), "peer", `"c"`)
	// A predicate with current().
	assertClean(t, check(item("a", "a", "speed", int64(10), "peer", "b", "peer-speed", int64(20)), item("b", "b", "speed", int64(20))))
	assertInvalid(t, check(item("a", "a", "speed", int64(10), "peer", "b", "peer-speed", int64(10)), item("b", "b", "speed", int64(20))), "peer-speed", "10")
	assertInvalid(t, check(item("a", "a", "peers", []interface{}{"a", "zz"})), "peers", `"zz"`)
	assertClean(t, check(item("a", "a", "peers", []interface{}{"a"})))
	// The top-level leafref of the whole tree.
	o := inst(item("a", "a", "speed", int64(5)))
	o.Instance["g7"]["top"].(map[string]interface{})["ref"] = "a"
	assertClean(t, v.ValidateRecordsWith(o.Instance["g7"], "g7:", "g", o))
	o.Instance["g7"]["top"].(map[string]interface{})["ref"] = "nope"
	r = v.ValidateRecordsWith(o.Instance["g7"], "g7:", "g", o)
	assertInvalid(t, r, "ref", `"nope"`)
	if r.Errors[0].Path != "g7:/top" {
		t.Errorf("the error is at %s, want the leaf's parent g7:/top", r.Errors[0].Path)
	}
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

// G9: validated as configuration, the data may hold no config false node,
// and those nodes' mandatory, min-elements and the like don't apply.
func TestGap635G9ConfigContent(t *testing.T) {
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

// G10: the message of a missing mandatory node names its path from the
// record, so state/type and config/type are told apart.
func TestGap635G10MissingFieldPath(t *testing.T) {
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

func TestParseLeafrefPath(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string // abs/up, steps with predicates
	}{
		{"../config/name", "rel1 config name"},
		{"../../a:b/c", "rel2 b c"},
		{"/l:top/l:item/l:name", "abs top item name"},
		{" / top / item [ name = current ( ) / .. / .. / peer ] / x ", "abs top item[name=2:peer] x"},
		{"/top/item[l:name = current()/../a/b][k=current()/../k]/x", "abs top item[name=1:a/b][k=1:k] x"},
	} {
		p, err := parseLeafrefPath(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		got := "rel"
		if p.abs {
			got = "abs"
		} else {
			got += string(rune('0' + p.up))
		}
		for _, st := range p.steps {
			got += " " + st.name
			for _, pr := range st.preds {
				got += "[" + pr.name + "=" + string(rune('0'+pr.up)) + ":" + strings.Join(pr.names, "/") + "]"
			}
		}
		if got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "name", "../", "/a/", "/a[b = 'x']", "/a[b = current()/c]", "deref(../a)/b", "/a/*"} {
		if _, err := parseLeafrefPath(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

// A leafref whose path names no schema node can't be checked: a warning
// says so, and the value is refused rather than accepted.
func TestGap635LeafrefUnresolved(t *testing.T) {
	v := newTestValidator(t, "g7u", `module g7u { yang-version 1.1; namespace "urn:example:g7u"; prefix u;
  container top { leaf a { type string; } leaf r { type leafref { path "../nosuch"; } } } }`)
	assertWarned(t, v.Validate(map[string]interface{}{"r": "x"}, "g7u:top", "g"), "r", "names no schema node")
}
