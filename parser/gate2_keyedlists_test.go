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

// gate2Messages is the failures of tmpl over sample against schema, each
// a validation message at its line (message@line) or a rule and its
// message.
func gate2Messages(t *testing.T, schema, tmpl, sample string) []string {
	t.Helper()
	res := gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": sample}})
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

func klGate2(t *testing.T, tmpl, sample string) []string {
	t.Helper()
	return gate2Messages(t, klSchema, tmpl, sample)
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

// #808 through gate 2: the records of a list saved at an entry key, a bad
// key on such an entry, a path bound to two lists, and a '_' before a
// literal entry. lc808Schema is lc777Schema with a container alt holding
// a list keyed otherwise.

var lc808Schema = strings.Replace(lc777Schema, "  container other {", `  container alt { config false; list port { key k; leaf k { type uint8; } leaf w { type string; } } }
  container other {`, 1)

// Items 1 and 2: mport.1* and two.1.x* under a bound parent.
func TestGate2ListRecordsAtKey808(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.KEY*">
  port {{ rx | to_int }}
</group>
</group>
`
	one := strings.Replace(sys, "KEY", "1", 1)
	res := gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantFindingMsg(t, res, "Field 'mport' entry '1' has an array, expected an object")
	if len(res.Failures) != 1 {
		t.Fatalf("want the array finding alone, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 99999\n"}})
	wantOnlyFindingAt(t, res, "system", "rx", "Field 'rx' value is out of range", 2)
	res = gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n  port 6\n"}})
	wantFindingMsg(t, res, "List 'mport' has 1 entry that repeats the key (id)")
	// Item 2: the key, at no line.
	bad := strings.Replace(sys, "KEY", "300", 1)
	res = gate2(t, fixture{template: bad, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantOnlyFindingAt(t, res, "system", "id", "Field 'id' value is out of range", 0)
	two := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
<group name="two.1.9*">
  port {{ rx | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: two, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantOnlyFindingAt(t, res, "pair", "c", "does not match pattern", 0)
	res = gate2(t, fixture{template: strings.Replace(two, "1.9*", "1.x*", 1), schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 99999\n"}})
	wantOnlyFindingAt(t, res, "pair", "rx", "Field 'rx' value is out of range", 2)
}

// Item 3: a bound system beside a bound system.mport.{{ k }} bound to
// another list: system's mport is counted as its entries.
func TestGate2PathBoundToTwoLists808(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.mport.{{ k }}" yang="` + shapeMod + `:alt/port">
d {{ k | to_int }} {{ w }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\nd 1 a\nd 2 b\n"}})
	wantNoCount(t, res)
	noNotDefined(t, res, "1")
	res = gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\nd 1 a\nd 2 b\nd 3 b\nd 4 b\n"}})
	wantCount(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
}

// Item 4: _.mport.1 in a bound system (gate 2 wants an unbound group
// inside a bound one).
func TestGate2NullBeforeLiteralEntry808(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="_.mport.1">
  b {{ rx | to_int }}
</group>
<group name="_.mport.2">
  c {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  b 5\n  c 6\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  b 5\n  c 99999\n"}})
	wantOnlyFindingAt(t, res, "system", "rx", "Field 'rx' value is out of range", 3)
}
