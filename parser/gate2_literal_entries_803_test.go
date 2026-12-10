package parser_test

import (
	"strings"
	"testing"
)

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
