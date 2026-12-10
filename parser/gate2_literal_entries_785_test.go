package parser_test

import (
	"strings"
	"testing"
)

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
