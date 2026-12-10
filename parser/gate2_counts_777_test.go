package parser_test

import (
	"strings"
	"testing"
)

// #777: the count follow-ups of #776 through gate 2. lc777Schema is
// lcSchema with a container pair holding a list with two keys.

const lc777Schema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } leaf rx { type int16; } }
  }
  container other { config false; leaf name { type string; } }
  container pair {
    config false;
    leaf name { type string; }
    list two { key "a c"; min-elements 2; max-elements 3;
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } } leaf rx { type int16; } }
  }
}
`

const (
	lcPair  = shapeMod + ":pair"
	lcOther = shapeMod + ":other"
)

// Item 1: unbound two.1.x* children of a bound pair, and a top
// pair.two.1.x* beside a bound pair.two.{{ a }}.{{ c }}.
func TestGate2TwoKeyStar777(t *testing.T) {
	children := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
<group name="two.1.x*">
  port {{ rx | to_int }} a
</group>
<group name="two.1.y*">
  port {{ rx | to_int }} b
</group>
</group>
`
	res := gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'two' entry '1.x' has an array, expected an object")
	wantFindingMsg(t, res, "saved by group 'two.1.y*' (unbound)")
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "is missing") || strings.Contains(f.Message, "Field '1' not defined") {
			t.Fatalf("want the map read as two's entries, got:\n%s", describe(res.Failures))
		}
	}
	// An absolute child of a bound group passes gate 2's binding rule,
	// and is placed as a top group is.
	beside := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
</group>
<group name="other" yang="` + lcOther + `">
sys {{ name }}
<group name="/pair.two.1.x*">
b {{ rx | to_int }}
</group>
</group>
<group name="pair.two.{{ a }}.{{ c }}" yang="` + lcPair + `/two">
d {{ a | to_int }} {{ c }} {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: beside, schema: lc777Schema, samples: map[string]string{"a": "host r1\nsys s1\nb 5\nd 2 y 5\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "saved by group '/pair.two.1.x*' (unbound)")
	res = gate2(t, fixture{template: beside, schema: lc777Schema, samples: map[string]string{"a": "host r1\nsys s1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n"}})
	wantCount(t, res, "Field 'two' has at least 4 entries, more than max-elements 3")
}

// Item 2: an unbound /system.mport.9* beside a bound system holding a
// bound mport.{{ id }}, and /system.mport.1 / .2 below a bound system
// (absolute children of a bound other, placed as top groups are).
func TestGate2UnboundStarElsewhere777(t *testing.T) {
	children := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.{{ id }}" yang="` + lcSys + `/mport">
d {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
<group name="other" yang="` + lcOther + `">
pair {{ name }}
<group name="/system.mport.9*">
b {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\nd 1 5\npair p1\nb 9 5\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'mport' entry '9' has an array, expected an object; saved by group '/system.mport.9*' (unbound)")
	res = gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\nd 1 5\nd 2 5\nd 3 5\nd 4 5\npair p1\nb 9 5\n"}})
	wantCount(t, res, "Field 'mport' has at least 4 entries, more than max-elements 3")
	below := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="other" yang="` + lcOther + `">
pair {{ name }}
<group name="/system.mport.1">
b {{ id | to_int }} {{ rx | to_int }}
</group>
<group name="/system.mport.2">
c {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: below, schema: lc777Schema, samples: map[string]string{"a": "host r1\npair p1\nb 1 5\nc 2 5\n"}})
	if !res.Passed {
		t.Fatalf("want valid output to pass, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: below, schema: lc777Schema, samples: map[string]string{"a": "host r1\npair p1\nb 1 5\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// Items 3 and 4: a key repeated across two groups' records merged under
// '_', and the '_' keys of system._._._ told once.
func TestGate2NullRecords777(t *testing.T) {
	two := `<group name="system._._" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
<group name="system._._" yang="` + lcSys + `">
hx {{ _start_ }}
<group name="mport*">
  pp {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: two, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\nhx\n  pp 1\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "repeats the key (id)") {
			n++
			if f.Validation == nil || f.Validation.Line != 5 || !strings.Contains(f.Message, "saved by group 'mport*' (unbound) of group 'system._._'") {
				t.Fatalf("want the repeat at line 5, naming its group, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want the repeated key once, got:\n%s", describe(res.Failures))
	}
	nested := `<group name="system._._._" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: nested, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	n = 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "Field '_' not defined") {
			n++
			if f.Validation != nil && f.Validation.Line != 0 {
				t.Fatalf("want the '_' keys at no line, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want the '_' keys told once, got:\n%s", describe(res.Failures))
	}
}
