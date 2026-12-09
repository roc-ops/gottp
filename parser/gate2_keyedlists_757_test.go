package parser_test

import (
	"strings"
	"testing"
)

// #757, #758, #759, #766, #767, #768 through gate 2: a keyed list's map is
// read from the paths that saved there in every check, and a key leaf an
// entry holds is compared with its segment as a value of the leaf's type.

// klSchema is dkSchema with a list keyed by a string under sys, and a
// list with two keys there.
var klSchema = strings.Replace(dkSchema, "    container limits {", `    container sys {
      leaf name { type string; }
      list intf { key name; leaf name { type string { pattern 'e[0-9]+'; } } leaf mtu { type int16; } }
      container lim { leaf b { type int16; } }
      list mk { key "a c"; leaf a { type uint8; } leaf c { type string; } leaf v { type int16; } }
    }
    container limits {`, 1)

func klGate2(t *testing.T, tmpl, sample string) []string {
	t.Helper()
	res := gate2(t, fixture{template: tmpl, schema: klSchema, samples: map[string]string{"a": sample}})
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

func TestGate2KeyedLists(t *testing.T) {
	limits := func(child, body string) string {
		return `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
<group name="` + child + `">
` + body + `
</group>
</group>
`
	}
	sys := func(child, body string) string {
		return `<group name="system.sys" yang="` + afterSys + `/sys">
host {{ name }}
<group name="` + child + `">
` + body + `
</group>
</group>
`
	}
	sib := `<group name="system" yang="` + afterSys + `">
n {{ name }}
<group name="sys">
host {{ name }}
<group name="{{ k }}" yang="` + afterSys + `/sys/lim">
blk {{ k }} {{ b | to_int }}
</group>
<group name="mk.{{ p }}.{{ q }}">
m {{ p | to_int }} z {{ q }} v {{ v | to_int }}
</group>
</group>
</group>
`
	lim := `<group name="system.limits.lim.{{ v }}" yang="` + afterSys + `/limits/lim">
t {{ v | to_int }} id {{ id | to_int }}
</group>
`
	two := `<group name="system.limits.two.{{ a }}.{{ c }}" yang="` + afterSys + `/limits/two">
t {{ a | to_int }} {{ c }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits.two.{{ x }}.{{ c }}">
  idx {{ x }} {{ c }} a {{ a | to_int }}
</group>
</group>
`
	for _, tc := range []struct {
		name, tmpl, sample string
		want               []string
	}{
		{"#757 valid", limits("two.{{ a }}.{{ c }}", "t {{ a | to_int }} {{ c }} v {{ v | to_int }}"), "b 1\nt 1 x v 5\nt 2 y v 6\n", nil},
		{"#757 a bad value", limits("two.{{ a }}.{{ c }}", "t {{ a | to_int }} {{ c }} v {{ v | to_int }}"), "b 1\nt 1 x v 99999\n", []string{"Field 'v' value is out of range in item 0@2"}},
		{"#758 valid", lim, "t 1 id 1\n", nil},
		{"#758 a disagreeing key leaf", lim, "t 1 id 2\n", []string{"List key 'id' is '2', but the path segment '1' keys this entry in the output@1"}},
		{"#759 valid", two, "t 1 x\nt 1 y\nhost 1\n  idx 02 z a 2\n", nil},
		{"#759 too many entries", two, "t 1 x\nt 1 y\nt 3 x\nhost 1\n  idx 02 z a 2\n", []string{"Field 'two' has 4 entries, more than max-elements 3@0"}},
		{"#766 valid", sys("intf.{{ nm }}", "if {{ nm }} mtu {{ mtu | to_int }}"), "host r1\nif e0 mtu 1500\n", nil},
		{"#766 a bad key", sys("intf.{{ nm }}", "if {{ nm }} mtu {{ mtu | to_int }}"), "host r1\nif x0 mtu 1500\n", []string{"Field 'name' value \"x0\" does not match pattern"}},
		{"#768 valid", sib, "n x\nhost r1\nblk lim 5\nm 9 z 5 v 1\n", nil},
		{"#768 a bad key", sib, "n x\nhost r1\nblk lim 5\nm 999 z 5 v 1\n", []string{"Field 'a' value is out of range"}},
		{"#768 a bad value", sib, "n x\nhost r1\nblk lim 5\nm 9 z 5 v 99999\n", []string{"Field 'v' value is out of range in item 0@4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := klGate2(t, tc.tmpl, tc.sample)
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
