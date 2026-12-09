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
