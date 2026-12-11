package parser_test

import (
	"strings"
	"testing"
)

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
			[]string{"Field 'v' value is out of range in item 0; at 'system.sys.ent.e2'" + at + ", saved by group '/system.sys.ent.e2.sub.s0' (unbound)@3"}},
		{"through a literal key: valid", lit, "b 5\nhostname r1\nc 5\n", nil},
		{"through a literal key: a bad value", lit, "b 5\nhostname r1\nc 99999\n",
			[]string{"Field 'v' value is out of range in item 0; at 'system.sys.ent.e2'" + at + ", saved by group '/system.sys.ent.e2.sub.s0' (unbound)@3"}},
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
