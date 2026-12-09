package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #744: the keys a bound group's dynamic path holds are read back as the
// key leaves of the list it binds, judged as the output key strings, in
// every check of the output: for a "**" key segment (lim.{{ id }}**), and
// for a list with two keys, one segment per key in the order of its key
// statement (two.{{ a }}.{{ c }} for key "a c"), dynamic, literal or
// mixed. No false "List key ... is missing"; a bad key, a key leaf that
// disagrees with its segment and a repeated key are still reported.

// dkSchema has a list keyed by a uint8 and a list with two keys, a uint8
// and a string with a pattern, at most 3 entries.
const dkSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits {
      leaf b { type int16; }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
      list two {
        key "a c";
        max-elements 3;
        leaf a { type uint8; }
        leaf c { type string { pattern '[a-z].*'; } }
        leaf v { type int16; }
      }
    }
  }
}
`

// dkGroup is a top group named name bound to the list list, with body.
func dkGroup(name, list, body string) string {
	return `<group name="` + name + `" yang="` + afterSys + `/limits/` + list + `">
` + body + `
</group>
`
}

// dkTop is a bound top group holding an unbound group saving at path.
func dkTop(path, body string) string {
	return `<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/` + path + `">
  ` + body + `
</group>
</group>
`
}

func dkGate2(t *testing.T, tmpl, sample string) *parser.Gate2Result {
	t.Helper()
	return gate2(t, fixture{template: tmpl, schema: dkSchema, samples: map[string]string{"a": sample}})
}

// wantOnlyFindings wants every finding from group, about field, and each
// of msgs (at its line) among them, and no other.
func wantOnlyFindings(t *testing.T, res *parser.Gate2Result, group, field string, want map[string]int) {
	t.Helper()
	if len(res.Failures) != len(want) {
		t.Fatalf("want %d findings, got:\n%s", len(want), describe(res.Failures))
	}
	for msg, line := range want {
		found := false
		for _, f := range res.Failures {
			if v := f.Validation; v != nil && v.Group == group && v.Field == field && v.Line == line && strings.Contains(f.Message, msg) {
				found = true
			}
		}
		if !found {
			t.Fatalf("want %q from group %q about %q at line %d, got:\n%s", msg, group, field, line, describe(res.Failures))
		}
	}
}

const (
	dkStar     = "system.limits.lim.{{ id }}**"
	dkStarBody = "id {{ id | to_int }} v {{ v | to_int }}"
	dkTwo      = "system.limits.two.{{ a }}.{{ c }}"
	dkTwoBody  = "t {{ a | to_int }} {{ c }} v {{ v | to_int }}"
)

// The issue's first example: a "**" dynamic key bound to lim, and a
// second group saving into the same map. Each entry's key is in the path.
func TestGate2DynKeyStarStar(t *testing.T) {
	tmpl := dkGroup(dkStar, "lim", dkStarBody) + dkTop("system.limits.lim.{{ id }}", "idx {{ id | to_int }} v {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, tmpl, "id 1 v 5\nhost r1\n  idx 2 v 7\n"))
	// Valid controls: alone, and two records merging into one entry.
	alone := dkGroup(dkStar, "lim", dkStarBody)
	wantGate2Pass(t, dkGate2(t, alone, "id 1 v 5\nid 2 v 6\n"))
	wantGate2Pass(t, dkGate2(t, alone, "id 1 v 5\nid 1 v 6\n"))
	// A "**" literal key beside it.
	wantGate2Pass(t, dkGate2(t, dkGroup("system.limits.lim.7**", "lim", "v {{ v | to_int }}")+alone, "v 5\nid 1 v 6\n"))
}

// The "**" key is still judged as the key: type and range at the line
// that captured it, a literal "**" key at no line, a repeated key (two
// strings of one uint8) at the repeating record's line, and an entry
// holding the key leaf with another value at that value's line.
func TestGate2DynKeyStarStarFindings(t *testing.T) {
	tmpl := dkGroup(dkStar, "lim", dkStarBody) + dkTop("system.limits.lim.{{ id }}", "idx {{ id | to_int }} v {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, tmpl, "id 300 v 5\nhost r1\n  idx 2 v 7\n"), dkStar, "id", map[string]int{"Field 'id' value is out of range": 1})

	str := dkGroup(dkStar, "lim", "id {{ id }} v {{ v | to_int }}")
	wantGroupFindingAt(t, dkGate2(t, str+dkTop("system.limits.lim.{{ id }}", "idx {{ id | to_int }} v {{ v | to_int }}"), "id x1 v 5\nhost r1\n  idx 2 v 7\n"), dkStar, "id", "Field 'id' has invalid type string, expected uint8", 1)
	wantOnlyFindings(t, dkGate2(t, str, "id 01 v 5\nid 1 v 6\n"), dkStar, "lim", map[string]int{"repeats the key (id) of an earlier entry": 2})

	wantOnlyFindings(t, dkGate2(t, dkGroup("system.limits.lim.700**", "lim", "v {{ v | to_int }}"), "v 5\n"), "system.limits.lim.700**", "id", map[string]int{"Field 'id' value is out of range": 0})

	held := dkGroup(dkStar, "lim", dkStarBody) + dkTop("system.limits.lim.{{ x }}", "idx {{ x }} id {{ id | to_int }} v {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, held, "id 1 v 5\nhost r1\n  idx 2 id 3 v 7\n"), dkStar, "id", map[string]int{"List key 'id' is '3', but the path segment '2' keys this entry in the output": 3})
	wantGate2Pass(t, dkGate2(t, held, "id 1 v 5\nhost r1\n  idx 03 id 3 v 7\n"))

	// A renamed variable whose record holds the key leaf with another
	// value: the variable's value is the entry's key, and the key leaf
	// disagrees with it, at the line that captured the key leaf (#758;
	// before, the variable was reported as a field the node doesn't
	// define).
	for _, seg := range []string{"", "**"} {
		group := "system.limits.lim.{{ x }}" + seg
		res := dkGate2(t, dkGroup(group, "lim", "id {{ x }} is {{ id | to_int }} v {{ v | to_int }}"), "id 1 is 4 v 5\n")
		wantOnlyFindings(t, res, group, "id", map[string]int{"List key 'id' is '4', but the path segment '1' keys this entry in the output": 1})
	}
}

// The issue's second example: a two-key list bound with both keys in the
// path, with another group saving into the same map, and the shapes
// around it: renamed variables, a literal key in either place, "**", and
// a key leaf the record captures besides.
func TestGate2DynKeyTwoKeys(t *testing.T) {
	tmpl := dkGroup(dkTwo, "two", dkTwoBody) + dkTop(dkTwo, "idx {{ a | to_int }} {{ c }} v {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  idx 3 z v 7\n"))
	star := dkGroup(dkTwo+"**", "two", dkTwoBody) + dkTop(dkTwo, "idx {{ a | to_int }} {{ c }} v {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, star, "t 1 x v 5\nhost r1\n  idx 3 z v 7\n"))
	for _, tc := range []struct{ name, group, body, sample string }{
		{"same names", dkTwo, dkTwoBody, "t 1 x v 5\nt 2 y v 6\nt 1 y v 7\n"},
		{"renamed", "system.limits.two.{{ x }}.{{ y }}", "t {{ x | to_int }} {{ y }} v {{ v | to_int }}", "t 1 x v 5\nt 2 y v 6\n"},
		{"literal second", "system.limits.two.{{ a }}.q", "t {{ a | to_int }} v {{ v | to_int }}", "t 1 v 5\nt 2 v 6\n"},
		{"literal first", "system.limits.two.5.{{ c }}", "t {{ c }} v {{ v | to_int }}", "t x v 5\nt y v 6\n"},
		{"key leaf captured too", "system.limits.two.{{ x }}.{{ c }}", "t {{ x }} {{ c }} a {{ a | to_int }} v {{ v | to_int }}", "t 1 x a 1 v 5\n"},
		{"one segment, the other key captured", "system.limits.two.{{ a }}", dkTwoBody, "t 1 x v 5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantGate2Pass(t, dkGate2(t, dkGroup(tc.group, "two", tc.body), tc.sample))
		})
	}
	lits := dkGroup("system.limits.two.5.q", "two", "t {{ v | to_int }}") + dkGroup("system.limits.two.6.q", "two", "u {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, lits, "t 5\nu 6\n"))
	wantGate2Pass(t, dkGate2(t, dkGroup(dkTwo, "two", dkTwoBody), "t 1 x v 5\nt 1 y v 6\nt 2 x v 6\n"))
}

// Each key a two-key path holds is still judged as its key leaf.
func TestGate2DynKeyTwoKeysFindings(t *testing.T) {
	renamed := "system.limits.two.{{ x }}.{{ y }}"
	rtmpl := dkGroup(renamed, "two", "t {{ x | to_int }} {{ y }} v {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, rtmpl, "t 300 x v 5\n"), renamed, "a", map[string]int{"Field 'a' value is out of range": 1})
	wantOnlyFindings(t, dkGate2(t, rtmpl, "t 1 9x v 5\n"), renamed, "c", map[string]int{`Field 'c' value "9x" does not match pattern`: 1})

	// At another group's entry: each key, the first one too.
	tmpl := dkGroup(dkTwo, "two", dkTwoBody) + dkTop(dkTwo, "idx {{ a | to_int }} {{ c }} v {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  idx 3 9z v 7\n"), dkTwo, "c", map[string]int{"at 'system.limits.two.3.9z' in the output": 3})
	wantOnlyFindings(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  idx 300 z v 7\n"), dkTwo, "a", map[string]int{"Field 'a' value is out of range; at 'system.limits.two.300.z' in the output": 0})

	// A key leaf an entry holds that disagrees with its segment.
	held := dkGroup(dkTwo, "two", dkTwoBody) + dkTop("system.limits.two.{{ x }}.{{ c }}", "idx {{ x }} {{ c }} a {{ a | to_int }} v {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, held, "t 1 x v 5\nhost r1\n  idx 2 z a 3 v 7\n"), dkTwo, "a", map[string]int{"List key 'a' is '3', but the path segment '2' keys this entry in the output": 3})
	wantGate2Pass(t, dkGate2(t, held, "t 1 x v 5\nhost r1\n  idx 02 z a 2 v 7\n"))
	capd := "system.limits.two.{{ x }}.{{ c }}"
	wantOnlyFindings(t, dkGate2(t, dkGroup(capd, "two", "t {{ x }} {{ c }} a {{ a | to_int }} v {{ v | to_int }}"), "t 1 x a 2 v 5\n"), capd, "a", map[string]int{"List key 'a' is '2', but the path segment '1' keys this entry in the output": 1})

	// A literal key that isn't of its leaf's type: at no line.
	wantOnlyFindings(t, dkGate2(t, dkGroup("system.limits.two.500.{{ c }}", "two", "t {{ c }} v {{ v | to_int }}"), "t x v 5\n"), "system.limits.two.500.{{ c }}", "a", map[string]int{"Field 'a' value is out of range": 0})

	// Repeated keys, judged as the pair: two records at one pair (the
	// output holds a list there), two strings of one uint8 with the same
	// second key, and two literal paths of one pair.
	two := dkGroup(dkTwo, "two", dkTwoBody)
	wantOnlyFindings(t, dkGate2(t, two, "t 1 x v 5\nt 1 x v 6\n"), dkTwo, "two", map[string]int{"Field 'two' entry '1.x' has an array, expected an object": 1})
	wantOnlyFindings(t, dkGate2(t, dkGroup(dkTwo, "two", "t {{ a }} {{ c }} v {{ v | to_int }}"), "t 01 x v 5\nt 1 x v 6\n"), dkTwo, "two", map[string]int{"entry '1.x' repeats entry '01.x', a=1, c=\"x\"": 2})
	lits := dkGroup("system.limits.two.5.q", "two", "t {{ v | to_int }}") + dkGroup("system.limits.two.05.q", "two", "u {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, lits, "t 5\nu 6\n"), "system.limits.two.5.q", "two", map[string]int{"entry '5.q' repeats entry '05.q'": 0})

	// The entries of both levels are counted.
	wantOnlyFindings(t, dkGate2(t, two, "t 1 x v 5\nt 1 y v 6\nt 2 x v 6\nt 2 y v 6\n"), dkTwo, "two", map[string]int{"Field 'two' has 4 entries, more than max-elements 3": 0})
}

// Review round 2, A: under a prefix the schema doesn't hold (x., #746),
// the bound list's name and key segments at the end of the path are its
// keys still, dynamic or literal, with one key or several.
func TestGate2DynKeyNonSchemaPrefix(t *testing.T) {
	const x = "x.system.limits."
	renamed := x + "two.{{ p }}.{{ q }}"
	rbody := "t {{ p | to_int }} {{ q }} v {{ v | to_int }}"
	for _, tc := range []struct{ name, group, list, body, sample string }{
		{"renamed", renamed, "two", rbody, "t 1 x v 5\n"},
		{"literal", x + "two.5.q", "two", "t {{ v | to_int }}", "t 5\n"},
		{"literal second", x + "two.{{ a }}.q", "two", "t {{ a | to_int }} v {{ v | to_int }}", "t 1 v 5\n"},
		{"literal first", x + "two.5.{{ c }}", "two", "t {{ c }} v {{ v | to_int }}", "t x v 5\n"},
		{"one key renamed", x + "lim.{{ y }}", "lim", "id {{ y | to_int }} v {{ v | to_int }}", "id 1 v 5\nid 2 v 6\n"},
		{"one key renamed **", x + "lim.{{ y }}**", "lim", "id {{ y | to_int }} v {{ v | to_int }}", "id 1 v 5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantGate2Pass(t, dkGate2(t, dkGroup(tc.group, tc.list, tc.body), tc.sample))
		})
	}
	// Another group saving into the same map.
	same := dkGroup(x+"two.{{ p }}.{{ q }}", "two", rbody) + dkTop(x+"two.{{ a }}.{{ c }}", "idx {{ a | to_int }} {{ c }} v {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, same, "t 1 x v 5\nhost r1\n  idx 3 z v 7\n"))

	// The true findings, as without the prefix.
	wantOnlyFindings(t, dkGate2(t, dkGroup(renamed, "two", rbody), "t 300 x v 5\n"), renamed, "a", map[string]int{"Field 'a' value is out of range": 1})
	wantOnlyFindings(t, dkGate2(t, dkGroup(x+"two.500.q", "two", "t {{ v | to_int }}"), "t 5\n"), x+"two.500.q", "a", map[string]int{"Field 'a' value is out of range": 0})
	two := x + "two.{{ a }}.{{ c }}"
	wantOnlyFindings(t, dkGate2(t, dkGroup(two, "two", dkTwoBody), "t 1 x v 5\nt 1 x v 6\n"), two, "two", map[string]int{"Field 'two' entry '1.x' has an array, expected an object": 1})
	wantOnlyFindings(t, dkGate2(t, dkGroup(two, "two", dkTwoBody), "t 1 x v 5\nt 1 y v 6\nt 2 x v 6\nt 2 y v 6\n"), two, "two", map[string]int{"Field 'two' has 4 entries, more than max-elements 3": 0})
	lim := x + "lim.{{ y }}"
	wantOnlyFindings(t, dkGate2(t, dkGroup(lim, "lim", "id {{ y | to_int }} v {{ v | to_int }}"), "id 300 v 5\n"), lim, "id", map[string]int{"Field 'id' value is out of range": 1})
}

// ancSchema has a list with two keys above the bound list, and a list
// with two keys under a list with one.
const ancSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list pp {
      key "n m";
      leaf n { type string; }
      leaf m { type uint8; }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
    }
    list dev {
      key name;
      leaf name { type string; }
      list two { key "a c"; leaf a { type uint8; } leaf c { type string; } leaf v { type int16; } }
    }
  }
}
`

// Review round 2, item 2: a list with two keys above the bound node is
// keyed by one segment per key too, each checked against its key leaf;
// a list with two keys under a keyed list reads both levels' keys.
func TestGate2DynKeyTwoKeysAbove(t *testing.T) {
	anc := func(group, list, body, sample string) *parser.Gate2Result {
		t.Helper()
		tmpl := `<group name="` + group + `" yang="` + afterSys + `/` + list + `">
` + body + `
</group>
`
		return gate2(t, fixture{template: tmpl, schema: ancSchema, samples: map[string]string{"a": sample}})
	}
	wantGate2Pass(t, anc("system.pp.{{ n }}.{{ m }}.lim.{{ id }}", "pp/lim", "p {{ n }} {{ m | to_int }} {{ id | to_int }} v {{ v | to_int }}", "p r 1 2 v 5\n"))
	wantOnlyFindings(t, anc("system.pp.r.{{ m }}.lim.{{ id }}", "pp/lim", "p {{ m | to_int }} {{ id | to_int }} v {{ v | to_int }}", "p 300 2 v 5\n"),
		"system.pp.r.{{ m }}.lim.{{ id }}", "m", map[string]int{"Field 'm' value is out of range": 1})
	wantOnlyFindings(t, anc("system.pp.r.300.lim.{{ id }}", "pp/lim", "p {{ id | to_int }} v {{ v | to_int }}", "p 2 v 5\n"),
		"system.pp.r.300.lim.{{ id }}", "m", map[string]int{"Field 'm' value is out of range": 0})
	wantGate2Pass(t, anc("system.dev.{{ name }}.two.{{ a }}.{{ c }}", "dev/two", "d {{ name }} {{ a | to_int }} {{ c }} v {{ v | to_int }}", "d r1 1 x v 5\n"))
	wantGate2Pass(t, anc("system.dev.{{ dn }}.two.{{ a }}.{{ c }}", "dev/two", "d {{ dn }} {{ a | to_int }} {{ c }} v {{ v | to_int }}", "d r1 1 x v 5\n"))
}

// Review round 2: an unbound path ending in literal keys of the list a
// bound two-key group binds, through that group's own segments, is that
// list's entry for the governed pass (#748's rule, one segment per key):
// valid output passes, a bad value or key is reported. Through a node a
// dynamic segment took (wide), it keeps the can't-be-checked warning.
func TestGate2DynKeyTwoKeysUnboundLiteral(t *testing.T) {
	for _, pre := range []string{"", "x."} {
		bound := dkGroup(pre+dkTwo, "two", dkTwoBody)
		tmpl := bound + dkTop(pre+"system.limits.two.5.q", "w {{ v | to_int }}")
		wantGate2Pass(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  w 7\n"))
		wantOnlyFindings(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  w 99999\n"), pre+dkTwo, "v", map[string]int{"Field 'v' value is out of range; at '" + pre + "system.limits.two.5.q' in the output": 3})
		bad := bound + dkTop(pre+"system.limits.two.500.q", "w {{ v | to_int }}")
		wantOnlyFindings(t, dkGate2(t, bad, "t 1 x v 5\nhost r1\n  w 7\n"), pre+dkTwo, "a", map[string]int{"Field 'a' value is out of range; at '" + pre + "system.limits.two.500.q' in the output": 0})
	}
	wide := strings.Replace(dkSchema, "    container limits {", "    container wide { list two { key v; leaf v { type int16; } } }\n    container limits {", 1)
	other := `<group name="system.{{ k }}.two.{{ a }}.{{ c }}" yang="` + afterSys + `/limits/two">
k {{ k }} {{ a | to_int }} {{ c }} v {{ v | to_int }}
</group>
` + dkTop("system.wide.two.5.q", "w {{ v | to_int }}")
	res := gate2(t, fixture{template: other, schema: wide, samples: map[string]string{"a": "k limits 1 x v 5\nhost r1\n  w 7\n"}})
	wantOnlyFindings(t, res, "system.{{ k }}.two.{{ a }}.{{ c }}", "", map[string]int{"'system.wide.two.5.q' in the output of input 'Default_Input' can't be checked": 0})
}

// Review round 3: a single segment at a two-key list fills no key (#743),
// but an unbound literal entry beside it is still the bound list's entry
// for the governed pass (#748's one-segment rule), as before round 2.
func TestGate2DynKeyOneSegmentUnboundLiteral(t *testing.T) {
	const group = "system.limits.two.{{ a }}"
	bound := dkGroup(group, "two", "t {{ a | to_int }} {{ c }} v {{ v | to_int }}")
	tmpl := bound + dkTop("system.limits.two.5", "w {{ c }} {{ v | to_int }}")
	wantGate2Pass(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  w q 7\n"))
	wantOnlyFindings(t, dkGate2(t, tmpl, "t 1 x v 5\nhost r1\n  w Q 7\n"), group, "c", map[string]int{`Field 'c' value "Q" does not match pattern`: 3})
	bad := bound + dkTop("system.limits.two.500", "w {{ c }} {{ v | to_int }}")
	wantOnlyFindings(t, dkGate2(t, bad, "t 1 x v 5\nhost r1\n  w q 7\n"), group, "a", map[string]int{"Field 'a' value is out of range; at 'system.limits.two.500' in the output": 0})
	res := dkGate2(t, bound+dkTop("system.limits.two.5", "w {{ v }}"), "t 1 x v 5\nhost r1\n  w zz\n")
	wantGroupFindingAt(t, res, group, "v", "Field 'v' has invalid type string, expected int16; at 'system.limits.two.5' in the output", 3)
	wantGroupFindingAt(t, res, group, "v", "Field 'v' value is out of range; at 'system.limits.two.5' in the output", 3)
	wantGroupFindingAt(t, res, group, "c", "List key 'c' is missing", 0)
	if len(res.Failures) != 3 {
		t.Fatalf("want three findings, got:\n%s", describe(res.Failures))
	}
}
