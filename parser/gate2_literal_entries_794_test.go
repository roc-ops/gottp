package parser_test

import (
	"strings"
	"testing"
)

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
