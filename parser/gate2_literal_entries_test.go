package parser_test

import (
	"strings"
	"testing"
)

// #773 through gate 2: every entry of a list a bound path keys is judged
// as the list's entry, whichever group saved it: the values of an entry
// above the only bound node, and an unbound entry beside a bound literal
// one.

// leSchema is klSchema with a list keyed by a string, with a container,
// under sys.
var leSchema = strings.Replace(klSchema, "      container lim { leaf b { type int16; } }", `      container lim { leaf b { type int16; } }
      list ent { key name; leaf name { type string { pattern 'e[0-9]+'; } } leaf v { type int16; }
        container cfg { leaf q { type int16; } } }`, 1)

func leGate2(t *testing.T, tmpl, sample string) []string {
	t.Helper()
	res := gate2(t, fixture{template: tmpl, schema: leSchema, samples: map[string]string{"a": sample}})
	var out []string
	for _, f := range res.Failures {
		if v := f.Validation; v != nil {
			out = append(out, v.Message+"@"+string(rune('0'+v.Line)))
			continue
		}
		out = append(out, f.Rule+": "+f.Message)
	}
	return out
}

func TestGate2LiteralEntries773(t *testing.T) {
	// The unbound groups save out of a bound 'top' (an absolute path), so
	// no bound check after the save sees their entries.
	top := func(body string) string {
		return `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
` + body + `</group>
`
	}
	above := func(path, body string) string {
		return top(`<group name="/` + path + `">
` + body + `
<group name="cfg" yang="` + afterSys + `/sys/ent/cfg">
 q {{ q | to_int }}
</group>
</group>
`)
	}
	beside := func(bpath, path, body string) string {
		return `<group name="` + bpath + `" yang="` + afterSys + `/sys/ent">
b {{ v | to_int }}
</group>
` + top(`<group name="/`+path+`">
`+body+`
</group>
`)
	}
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"above: valid", above("system.sys.ent.e0", "n {{ name }} v {{ v | to_int }}"), "hostname r1\nn e0 v 5\n q 3\n", nil},
		{"above: a bad value", above("system.sys.ent.e0", "n {{ name }} v {{ v | to_int }}"), "hostname r1\nn e0 v 99999\n q 3\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e0' in the output of input 'Default_Input', saved by group '/system.sys.ent.e0' (unbound)@2"}},
		{"above, a variable segment: a bad key", above("system.sys.ent.{{ x }}", "n {{ x }} v {{ v | to_int }}"), "hostname r1\nn x0 v 5\n q 3\n",
			[]string{"Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'system.sys.ent.x0' in the output of input 'Default_Input', saved by group '/system.sys.ent.{{ x }}' (unbound)@2"}},
		{"beside: valid", beside("system.sys.ent.e1", "system.sys.ent.e0", "n {{ v | to_int }}"), "b 5\nhostname r1\nn 5\n", nil},
		{"beside: a bad value", beside("system.sys.ent.e1", "system.sys.ent.e0", "n {{ v | to_int }}"), "b 5\nhostname r1\nn 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e0' in the output of input 'Default_Input', saved by group '/system.sys.ent.e0' (unbound)@3"}},
		{"beside: a bad literal key", beside("system.sys.ent.e1", "system.sys.ent.x0", "n {{ v | to_int }}"), "b 5\nhostname r1\nn 5\n",
			[]string{"Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'system.sys.ent.x0' in the output of input 'Default_Input', saved by group '/system.sys.ent.x0' (unbound)@0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := leGate2(t, tc.tmpl, tc.sample)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #785 through gate 2: an entry above a bound child under a non-schema
// prefix, a list under a dynamic segment, one segment for a list with two
// keys, and a key followed by one '*' (no false missing key).
func TestGate2LiteralEntries785(t *testing.T) {
	const at = " in the output of input 'Default_Input'"
	// The unbound groups save out of a bound 'top' (an absolute path), so
	// no bound check after the save sees their entries (as #773's).
	top := func(body string) string {
		return `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
` + body + `</group>
`
	}
	prefixAbove := top(`<group name="/x.system.sys.ent.e0">
n {{ name }} v {{ v | to_int }}
<group name="cfg" yang="` + afterSys + `/sys/ent/cfg">
 q {{ q | to_int }}
</group>
</group>
`)
	dyn := `<group name="system.sys.{{ d }}.ent.e1" yang="` + afterSys + `/sys/ent">
d {{ d }} b {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.sub.ent.e0">
n {{ v | to_int }}
</group>
`)
	two := `<group name="system.sys.mk.1.x" yang="` + afterSys + `/sys/mk">
b {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.mk.2">
c {{ c }} {{ v | to_int }}
</group>
`)
	star := `<group name="system.sys.ent.e1*" yang="` + afterSys + `/sys/ent">
b {{ v | to_int }}
</group>
`
	starSib := `<group name="system.sys.ent.{{ name }}*" yang="` + afterSys + `/sys/ent">
b {{ name }} {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent.e0">
n {{ v | to_int }}
</group>
`)
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"prefix, above: valid", prefixAbove, "hostname r1\nn e0 v 5\n q 3\n", nil},
		{"prefix, above: a bad value", prefixAbove, "hostname r1\nn e0 v 99999\n q 3\n",
			[]string{"Field 'v' value is out of range; at 'x.system.sys.ent.e0'" + at + ", saved by group '/x.system.sys.ent.e0' (unbound)@2"}},
		{"prefix, above: a key leaf disagreeing", prefixAbove, "hostname r1\nn e1 v 5\n q 3\n",
			[]string{"List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output; at 'x.system.sys.ent.e0'" + at + ", saved by group '/x.system.sys.ent.e0' (unbound)@2"}},
		{"dynamic: valid", dyn, "d sub b 5\nhostname r1\nn 5\n", nil},
		{"dynamic: a bad value", dyn, "d sub b 5\nhostname r1\nn 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.sub.ent.e0'" + at + ", saved by group '/system.sys.sub.ent.e0' (unbound)@3"}},
		{"dynamic: unknowable", dyn, "hostname r1\nn 99999\n", nil},
		{"two keys, one segment", two, "b 5\nhostname r1\nc yy 5\n",
			[]string{"Field 'mk' entry '2' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'mk' with one segment per key, in the order of its key statement; at 'system.sys.mk.2'" + at + ", saved by group '/system.sys.mk.2' (unbound)@0"}},
		{"two keys, one segment: a bad value", two, "b 5\nhostname r1\nc yy 99999\n",
			[]string{"Field 'mk' entry '2' is keyed by 1 of the list's 2 keys (a c)",
				"Field 'v' value is out of range; at 'system.sys.mk.2'" + at + ", saved by group '/system.sys.mk.2' (unbound)@3"}},
		{"'*' key: no key leaf missing", star, "b 5\n",
			[]string{"Field 'ent' entry 'e1' has an array, expected an object@1"}},
		// No false missing key on e0; #752's shape finding for e1 is
		// made with another group's entry in the map too (#794).
		{"'*' key, an unbound sibling", starSib, "b e1 5\nhostname r1\nn 5\n",
			[]string{"Field 'ent' entry 'e1' has an array, expected an object@1"}},
		{"'*' key, an unbound sibling: a bad value", starSib, "b e1 5\nhostname r1\nn 99999\n",
			[]string{"Field 'ent' entry 'e1' has an array, expected an object@1", "Field 'v' value is out of range; at 'system.sys.ent.e0'" + at + ", saved by group '/system.sys.ent.e0' (unbound)@3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := leGate2(t, tc.tmpl, tc.sample)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #794 through gate 2: #752's array finding beside an unbound sibling,
// a list under a dynamic segment the schema doesn't name above a bound
// child, a bound two-key "mk.1.x*", a one-segment record merged beside a
// bound path's level, and a key of such a record named like a node of
// the list.
func TestGate2LiteralEntries794(t *testing.T) {
	const at = " in the output of input 'Default_Input'"
	top := func(body string) string {
		return `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
` + body + `</group>
`
	}
	litSib := `<group name="system.sys.ent.e1*" yang="` + afterSys + `/sys/ent">
b {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent.e0">
n {{ v | to_int }}
</group>
`)
	dynAbove := top(`<group name="/system.sys.{{ d }}.ent.e1">
d {{ d }} v {{ v | to_int }}
<group name="cfg" yang="` + afterSys + `/sys/ent/cfg">
 q {{ q | to_int }}
</group>
</group>
`)
	star := `<group name="system.sys.mk.1.x*" yang="` + afterSys + `/sys/mk">
b {{ v | to_int }}
</group>
`
	merged := `<group name="system.sys.mk.2.x" yang="` + afterSys + `/sys/mk">
b {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.mk.2">
c {{ v | to_int }}
</group>
`)
	named := `<group name="system.sys.mk.1.x" yang="` + afterSys + `/sys/mk">
b {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.mk.2">
c {{ c }}
</group>
<group name="/system.sys.mk.2.v">
e {{ v | to_int }}
</group>
`)
	const arrE1 = "Field 'ent' entry 'e1' has an array, expected an object@1"
	partial := "Field 'mk' entry '2' is keyed by 1 of the list's 2 keys (a c)"
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"'*' literal, an unbound sibling", litSib, "b 5\nhostname r1\nn 5\n", []string{arrE1}},
		{"'*' literal, an unbound sibling: a bad value", litSib, "b 5\nhostname r1\nn 99999\n",
			[]string{arrE1, "Field 'v' value is out of range; at 'system.sys.ent.e0'" + at + ", saved by group '/system.sys.ent.e0' (unbound)@3"}},
		{"dynamic above: valid", dynAbove, "hostname r1\nd sub v 5\n q 3\n", nil},
		{"dynamic above: a bad value", dynAbove, "hostname r1\nd sub v 99999\n q 3\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.sub.ent.e1'" + at + ", saved by group '/system.sys.{{ d }}.ent.e1' (unbound)@2"}},
		{"two keys, '*'", star, "b 5\n", []string{"Field 'mk' entry '1.x' has an array, expected an object@1"}},
		{"two keys, '*': a bad value", star, "b 99999\n",
			[]string{"Field 'mk' entry '1.x' has an array, expected an object@1", "Field 'v' value is out of range in item 0@1"}},
		{"merged beside a level", merged, "b 5\nhostname r1\nc 5\n",
			[]string{"Field 'mk' entry '2' has an array, expected an object@0", partial}},
		{"merged beside a level: a bad value", merged, "b 5\nhostname r1\nc 99999\n",
			[]string{"Field 'mk' entry '2' has an array, expected an object@0", partial,
				"Field 'v' value is out of range; at 'system.sys.mk.2[1]'" + at + ", saved by group '/system.sys.mk.2' (unbound)@3"}},
		{"a key named like a leaf: valid", named, "b 5\nhostname r1\nc yy\ne 5\n", []string{partial}},
		{"a key named like a leaf: a bad value", named, "b 5\nhostname r1\nc yy\ne 99999\n",
			[]string{partial, "Field 'v' value is out of range; at 'system.sys.mk.2.v'" + at + ", saved by group '/system.sys.mk.2.v' (unbound)@4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := leGate2(t, tc.tmpl, tc.sample)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #803 through gate 2: a list with three keys given two segments above a
// bound child, a record at a bound list's map itself, #752's array at an
// unbound sibling's key, a nested list beside a literal bound path, a key
// segment with a formatter on a '*' path, and #802's leftovers.

// l803Schema is leSchema with a list nested in ent, and a list with three
// keys, under sys.
var l803Schema = strings.Replace(leSchema, `        container cfg { leaf q { type int16; } } }`, `        container cfg { leaf q { type int16; } }
        list sub { key id; leaf id { type string { pattern 's[0-9]+'; } } leaf v { type int16; } } }
      list three { key "a b c"; leaf a { type uint8; } leaf b { type string; } leaf c { type string; } leaf v { type int16; }
        container cfg { leaf q { type int16; } } }`, 1)

func l803Gate2(t *testing.T, tmpl, sample string) []string {
	t.Helper()
	res := gate2(t, fixture{template: tmpl, schema: l803Schema, samples: map[string]string{"a": sample}})
	var out []string
	for _, f := range res.Failures {
		if v := f.Validation; v != nil {
			out = append(out, v.Message+"@"+string(rune('0'+v.Line)))
			continue
		}
		out = append(out, f.Rule+": "+f.Message)
	}
	return out
}

func TestGate2LiteralEntries803(t *testing.T) {
	const at = " in the output of input 'Default_Input'"
	// The unbound groups save out of a bound 'top' (an absolute path).
	top := func(body string) string {
		return `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
` + body + `</group>
`
	}
	three := top(`<group name="/system.sys.three.1.x">
n {{ c }} {{ v | to_int }}
<group name="cfg" yang="` + afterSys + `/sys/three/cfg">
 q {{ q | to_int }}
</group>
</group>
`)
	rec := `<group name="system.sys.ent.{{ name }}*" yang="` + afterSys + `/sys/ent">
b {{ name }} {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent">
n {{ name }}
</group>
`)
	sib := `<group name="system.sys.ent.{{ name }}" yang="` + afterSys + `/sys/ent">
b {{ name }} {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent.{{ x }}*">
n {{ x }} {{ v | to_int }}
</group>
`)
	nest := `<group name="system.sys.ent.e1.sub.{{ id }}" yang="` + afterSys + `/sys/ent/sub">
b {{ id }} {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent.e2.sub.s0">
c {{ v | to_int }}
</group>
`)
	fmtd := `<group name="system.sys.mk.{{ a | upper }}.x*" yang="` + afterSys + `/sys/mk">
b {{ a | to_int }} {{ v | to_int }}
</group>
`
	onlyCfg := top(`<group name="/system.sys.three.1.x">
c yy
<group name="cfg" yang="` + afterSys + `/sys/three/cfg">
 q {{ q | to_int }}
</group>
</group>
`)
	const threeKeyed = "Field 'three' entry '1.x' is keyed by 2 of the list's 3 keys (a b c)"
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"three keys, two segments", three, "hostname r1\nn yy 5\n q 3\n", []string{threeKeyed}},
		{"three keys, two segments: a bad value", three, "hostname r1\nn yy 99999\n q 3\n",
			[]string{threeKeyed, "Field 'v' value is out of range; at 'system.sys.three.1.x'" + at + ", saved by group '/system.sys.three.1.x' (unbound)@2"}},
		{"a record at the list", rec, "b e1 5\nhostname r1\nn e5\n",
			[]string{"'system.sys.ent[1].name'" + at + " is \"e5\", not a record, where YANG has an entry of the list 'ent' there, saved by group '/system.sys.ent' (unbound)@0",
				"Field 'ent' entry 'e1' has an array, expected an object@1"}},
		{"an unbound sibling's '*' key", sib, "b e1 5\nhostname r1\nn e2 5\n",
			[]string{"Field 'ent' entry 'e2' has an array, expected an object; saved by group '/system.sys.ent.{{ x }}*' (unbound)@3"}},
		{"a nested list beside: valid", nest, "b s1 5\nhostname r1\nc 5\n", nil},
		{"a nested list beside: a bad value", nest, "b s1 5\nhostname r1\nc 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e2.sub.s0'" + at + ", saved by group '/system.sys.ent.e2.sub.s0' (unbound)@3"}},
		{"a formatted key", fmtd, "b 1 5\n", []string{"Field 'mk' entry '{{ a | upper }}.x' has an array, expected an object@1"}},
		{"two segments holding only a bound child", onlyCfg, "hostname r1\nc yy\n q 3\n",
			[]string{threeKeyed + ": a path keys an entry of 'three' with one segment per key, in the order of its key statement; at 'system.sys.three.1.x'" + at + ", made by the path of group 'cfg'@0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := l803Gate2(t, tc.tmpl, tc.sample)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #812 through gate 2: a record at the map of a list whose bound path's
// own keys are all variables, an entry beside a bound path with a
// formatted key, and an unbound path through another entry of a list a
// bound path keys into a list below it.
func TestGate2LiteralEntries812(t *testing.T) {
	const at = " in the output of input 'Default_Input'"
	top := func(body string) string {
		return `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
` + body + `</group>
`
	}
	dynKeys := `<group name="system.sys.mk.{{ a }}.{{ c }}" yang="` + afterSys + `/sys/mk">
b {{ a }} {{ c }}
</group>
` + top(`<group name="/system.sys.mk">
n {{ v | to_int }}
</group>
`)
	fmtd := `<group name="system.sys.ent.{{ name | upper }}" yang="` + afterSys + `/sys/ent">
b {{ name }} {{ v | to_int }}
</group>
` + top(`<group name="/system.sys.ent.e2">
n {{ v | to_int }}
</group>
`)
	through := func(bound string) string {
		return bound + top(`<group name="/system.sys.ent.e2.sub.s0">
c {{ v | to_int }}
</group>
`)
	}
	dyn := through(`<group name="system.sys.ent.{{ name }}" yang="` + afterSys + `/sys/ent">
b {{ name }} {{ v | to_int }}
</group>
`)
	lit := through(`<group name="system.sys.ent.e1" yang="` + afterSys + `/sys/ent">
b {{ v | to_int }}
</group>
`)
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"all keys variables: a record at the map", dynKeys, "b 1 x\nhostname r1\nn 99999\n",
			[]string{"'system.sys.mk[1].v'" + at + " is 99999, not a record, where YANG has an entry of the list 'mk' there, saved by group '/system.sys.mk' (unbound)@0"}},
		{"all keys variables: valid", dynKeys, "b 1 x\nb 2 y\n", nil},
		{"a formatted key: a bad value beside it", fmtd, "b e1 5\nhostname r1\nn 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e2'" + at + ", saved by group '/system.sys.ent.e2' (unbound)@3"}},
		{"a formatted key: valid", fmtd, "b e1 5\nhostname r1\nn 5\n", nil},
		{"through a variable key: valid", dyn, "b e1 5\nhostname r1\nc 5\n", nil},
		{"through a variable key: a bad value", dyn, "b e1 5\nhostname r1\nc 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e2.sub.s0'" + at + ", saved by group '/system.sys.ent.e2.sub.s0' (unbound)@3"}},
		{"through a literal key: valid", lit, "b 5\nhostname r1\nc 5\n", nil},
		{"through a literal key: a bad value", lit, "b 5\nhostname r1\nc 99999\n",
			[]string{"Field 'v' value is out of range; at 'system.sys.ent.e2.sub.s0'" + at + ", saved by group '/system.sys.ent.e2.sub.s0' (unbound)@3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := l803Gate2(t, tc.tmpl, tc.sample)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}
