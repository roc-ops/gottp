package yang

// The goyang validator's leafref checks (#635), on invented modules.

import (
	"strings"
	"testing"
)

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

// #635 G7: a leafref's value must be the value of a node its path selects
// (RFC 7950 9.9), unless require-instance is false, and of its target's
// type in either case.
func TestLeafrefValueMustExist(t *testing.T) {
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
func TestLeafrefUnresolved(t *testing.T) {
	v := newTestValidator(t, "g7u", `module g7u { yang-version 1.1; namespace "urn:example:g7u"; prefix u;
  container top { leaf a { type string; } leaf r { type leafref { path "../nosuch"; } } } }`)
	assertWarned(t, v.Validate(map[string]interface{}{"r": "x"}, "g7u:top", "g"), "r", "names no schema node")
}
