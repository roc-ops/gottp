package parser_test

import (
	"fmt"
	"testing"
)

// #734: gate 2 checks every place in the output the bound schema governs,
// whichever group saved there. Gate 2 requires every data group to be
// bound or inside a bound group, so the unbound groups here are children
// of a bound group ("top") whose absolute paths save outside it.

// A place only an unbound group saved to fails gate 2, under the bound
// group whose path it is, at the line that set the value.
func TestGate2GovernedUnboundPlace(t *testing.T) {
	tmpl := `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits">
  bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\n  bx 99999\n"}})
	wantGroupFindingAt(t, res, "system.limits", "b", "at 'system.limits' in the output", 2)
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\n  bx 7\n"}})
	wantGate2Pass(t, res)
}

// A '_' in the middle of the bound group's path: a value an unbound group
// wrote at its place later fails gate 2.
func TestGate2GovernedMidNullPath(t *testing.T) {
	tmpl := `<group name="system._.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits._">
  bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "b 5\nhost r1\n  bx 99999\n"}})
	wantGroupFindingAt(t, res, "system._.limits", "b", "at 'system.limits' in the output", 3)
}

// "_anonymous_": another anonymous group's record there fails gate 2.
func TestGate2GovernedAnonymous(t *testing.T) {
	tmpl := `<group yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/">
  bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "b 5\nhost r1\n  bx 99999\n"}})
	wantGroupFindingAt(t, res, "", "b", "at '_anonymous_' in the output", 3)
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "b 5\nhost r1\n  bx 7\n"}})
	wantGate2Pass(t, res)
}

// govSchema is afterSchema with a second container, wide, beside limits.
const govSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits { leaf b { type int16; } }
    container wide { leaf c { type string; } }
  }
}
`

// #742 review 1: anonymous groups bound to different nodes share
// "_anonymous_"; each record is its own group's, checked by its own check,
// not as the other node.
func TestGate2GovernedAnonymousTwoNodes(t *testing.T) {
	tmpl := `<group yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group yang="` + afterSys + `/wide">
c {{ c }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "b 5\nc hello\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "b 99999\nc hello\n"}})
	wantGroupFindingAt(t, res, "", "b", "Field 'b' value is out of range", 1)
}

// An unbound record in "_anonymous_" beside anonymous groups bound to two
// nodes: which node it is can't be told, so one warning says it is
// unchecked, naming both.
func TestGate2GovernedAnonymousAmbiguous(t *testing.T) {
	tmpl := `<group yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group yang="` + afterSys + `/wide">
c {{ c }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/">
  bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "b 5\nc hello\nhost r1\n  bx 7\n"}})
	wantGroupFinding(t, res, "", "can't be checked")
	wantGroupFinding(t, res, "", afterSys+"/limits")
	wantGroupFinding(t, res, "", afterSys+"/wide")
}

// #742 review 2: a dynamic segment's key that another bound group's
// static path saved is that group's place, not the dynamic group's.
func TestGate2GovernedDynamicBesideStatic(t *testing.T) {
	for _, wide := range []string{` yang="` + afterSys + `/wide"`, ""} {
		tmpl := `<group name="system.{{ name }}" yang="` + afterSys + `/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.wide"` + wide + `>
  c {{ c }}
</group>
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "n x b 5\nhost r1\n  c hello\n"}})
		if wide != "" {
			wantGate2Pass(t, res)
		} else {
			// Unbound: 'wide' is judged as the schema's 'wide' under
			// 'system' (#749), which this output fits.
			wantGate2Pass(t, res)
		}
		res = gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "n x b 99999\nhost r1\n  c hello\n"}})
		wantGroupFindingAt(t, res, "system.{{ name }}", "b", "Field 'b' value is out of range", 1)
	}
}

// #742 re-review F1: an unbound group's entry at a dynamic list-key
// segment of a bound group's path is keyed by the key the path holds.
func TestGate2GovernedDynamicListKey(t *testing.T) {
	tmpl := `<group name="system.limits.lim.{{ id }}" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits.lim.{{ id }}">
  idx {{ id | to_int }} v {{ v | to_int }}
</group>
</group>
`
	for _, sample := range []string{"id 1 v 5\nhost r1\n  idx 2 v 7\n", "host r1\n  idx 2 v 7\n"} {
		res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": sample}})
		wantGate2Pass(t, res)
	}
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\n  idx 2 v 99999\n"}})
	wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "v", "at 'system.limits.lim.2' in the output", 2)
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\n  idx 999 v 7\n"}})
	wantGroupFinding(t, res, "system.limits.lim.{{ id }}", "Field 'id' value is out of range; at 'system.limits.lim.999' in the output")
}

// #742 re-review F2: a key another bound group's path only goes through
// is not that group's place: the value there gets the can't-be-checked
// warning, not silence.
func TestGate2GovernedDynamicPassThrough(t *testing.T) {
	schema := `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits { leaf b { type int16; } }
    container wide { list lim { key v; leaf v { type int16; } } }
  }
}
`
	tmpl := `<group name="system.{{ name }}" yang="` + afterSys + `/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.lim*" yang="` + afterSys + `/wide/lim">
v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.{{ k }}">
  k {{ k }} bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "n x b 5\nhost r1\n  k wide bx 99999\n"}})
	// 'wide', a key the dynamic group didn't save, is judged by the
	// schema under 'system' (#749): this 'wide' has no 'b'.
	wantGroupFindingAt(t, res, "system.{{ name }}", "b", "Field 'b' not defined in YANG schema; at 'system.wide'", 3)
	res = gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "n x b 5\nhost r1\n  k y bx 7\n"}})
	// 'y', which 'system' doesn't define (#749).
	wantGroupFindingAt(t, res, "system.{{ name }}", "y", "Field 'y' not defined in YANG schema; at 'system.y'", 0)
	res = gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "n x b 5\nhost r1\n  k limits bx 7\n"}})
	wantGate2Pass(t, res)
}

// #742 round 3, A: a bound group's path through a dynamic segment's key
// names the node there; with no unbound group there, valid output passes.
func TestGate2GovernedBoundPassThrough(t *testing.T) {
	schema := `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits { leaf b { type int16; } list lim { key id; leaf id { type uint8; } leaf v { type int16; } } }
    container wide { list lim { key v; leaf v { type int16; } } }
  }
}
`
	dyn := `<group name="system.{{ name }}" yang="` + afterSys + `/limits">
n {{ name }} b {{ b | to_int }}
</group>
`
	for _, tc := range []struct{ tmpl, sample string }{
		{dyn + `<group name="system.wide.lim*" yang="` + afterSys + `/wide/lim">
v {{ v | to_int }}
</group>
`, "n x b 5\nv 3\n"},
		{dyn + `<group name="system.wide.lim*" yang="` + afterSys + `/wide/lim">
v {{ v | to_int }}
</group>
`, "v 3\n"},
		{dyn + `<group name="system.limits.lim*" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
`, "n x b 5\nid 1 v 3\n"},
	} {
		res := gate2(t, fixture{template: tc.tmpl, schema: schema, samples: map[string]string{"a": tc.sample}})
		wantGate2Pass(t, res)
	}
}

// #742 round 3, B: an unbound entry at a dynamic list-key segment that
// holds the key leaf with another value than its key fails gate 2; the
// key itself is type-checked.
func TestGate2GovernedHeldListKey(t *testing.T) {
	tmpl := `<group name="system.limits.lim.{{ id }}" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} id {{ id | to_int }} v {{ v | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "id 1 v 5\nhost r1\n  idx 03 id 3 v 7\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "id 1 v 5\nhost r1\n  idx 2 id 3 v 7\n"}})
	wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "id", "List key 'id' is '3', but the path segment '2' keys this entry in the output", 3)
	// An out-of-range key: its own finding, at the line that captured it
	// (round 4, F4), not also a disagreement.
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "id 1 v 5\nhost r1\n  idx 300 id 3 v 7\n"}})
	wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "id", "Field 'id' value is out of range; at 'system.limits.lim.300' in the output", 3)
}

// #742 round 4, F1: the key leaf an entry holds is checked as it holds it.
func TestGate2GovernedHeldKeyType(t *testing.T) {
	tmpl := `<group name="system.limits.lim.{{ id }}" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} id {{ id }} v {{ v | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "id 1 v 5\nhost r1\n  idx 3 id 3 v 7\n"}})
	wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "id", "Field 'id' has invalid type string, expected uint8; at 'system.limits.lim.3' in the output", 3)
}

// #742 round 4, F2 and F3: a dict holding more than the bound paths
// through it put there is reported; an unbound path that saved nothing
// there makes nothing uncertain.
func TestGate2GovernedPassThroughExtraKeys(t *testing.T) {
	schema := `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits { leaf b { type int16; } }
    container wide { list lim { key v; leaf v { type int16; } } }
  }
}
`
	base := `<group name="system.{{ name }}" yang="` + afterSys + `/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.lim*" yang="` + afterSys + `/wide/lim">
v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.%s">
  k {{ k }} cc {{ c }}
</group>
</group>
`
	res := gate2(t, fixture{template: fmt.Sprintf(base, "{{ k }}.c"), schema: schema, samples: map[string]string{"a": "n x b 5\nv 3\nhost r1\n  k wide cc hello\n"}})
	// 'wide', a key the dynamic group didn't save, is judged by the
	// schema under 'system' (#749): this 'wide' has no 'c'.
	wantGroupFindingAt(t, res, "system.{{ name }}", "c", "Field 'c' not defined in YANG schema; at 'system.wide'", 0)
	res = gate2(t, fixture{template: fmt.Sprintf(base, "wide.foo"), schema: schema, samples: map[string]string{"a": "n x b 5\nv 3\nhost r1\n"}})
	wantGate2Pass(t, res)
}

// #742 round 5: G1 a literal key an unbound child makes under a bound
// group is the list entry #740 reads it as; G2 a bound path's '_'
// segment makes no node uncertain; G3 a value that isn't a record at a
// container place fails gate 2.
func TestGate2GovernedRound5(t *testing.T) {
	g1 := `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
<group name="lim.7">
  w {{ v | to_int }}
</group>
</group>
<group name="system.limits.lim.{{ id }}" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: g1, schema: afterSchema, samples: map[string]string{"a": "b 5\n  w 3\nid 1 v 5\n"}}))
	g2 := `<group name="system.{{ name }}" yang="` + afterSys + `/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.limits._.lim*" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: g2, schema: afterSchema, samples: map[string]string{"a": "id 1 v 3\n"}}))
	g3 := `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system">
  lx {{ limits }}
</group>
</group>
`
	res := gate2(t, fixture{template: g3, schema: afterSchema, samples: map[string]string{"a": "host r1\n  lx foo\n"}})
	wantGroupFinding(t, res, "system.limits", "'system.limits' in the output of input 'Default_Input' is \"foo\", not a record")
	wantGate2Pass(t, gate2(t, fixture{template: g3, schema: afterSchema, samples: map[string]string{"a": "b 5\nhost r1\n"}}))
}

// #742 round 6: a dynamic key naming a leaf of the parent is checked as
// that leaf (valid output passes); an unbound itemized scalar among a
// bound list's entries, and a scalar above the place, fail gate 2.
func TestGate2GovernedRound6(t *testing.T) {
	leaf := `<group name="system" yang="` + afterSys + `">
host {{ name }}
<group name="{{ lname }}" yang="` + afterSys + `/limits">
  n {{ lname }} b {{ b | to_int }}
</group>
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: leaf, schema: afterSchema, samples: map[string]string{"a": "host r1\n  n limits b 5\n"}}))
	items := `<group name="system.limits.lim*" yang="` + afterSys + `/limits/lim" itemize="id">
id {{ id | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits.lim*" itemize="x">
  x {{ x }}
</group>
</group>
`
	res := gate2(t, fixture{template: items, schema: afterSchema, samples: map[string]string{"a": "id 1\nhost r1\n  x foo\n"}})
	wantGroupFinding(t, res, "system.limits.lim*", "'system.limits.lim[1]' in the output of input 'Default_Input' is \"foo\", not a record")
	above := `<group name="system.limits.lim.{{ id }}" yang="` + afterSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits">
  lim {{ lim }}
</group>
</group>
`
	res = gate2(t, fixture{template: above, schema: afterSchema, samples: map[string]string{"a": "host r1\n  lim foo\n"}})
	wantGroupFinding(t, res, "system.limits.lim.{{ id }}", "'system.limits.lim' in the output of input 'Default_Input' is \"foo\", not a record")
}

// #742 round 7: a scalar key a dynamic segment reaches but the walk
// doesn't enter is checked (not a skeleton key); a value proven only as
// another candidate node gets the can't-be-checked warning.
func TestGate2GovernedRound7(t *testing.T) {
	scalar := `<group name="system" yang="` + afterSys + `">
nm {{ name }}
</group>
<group name="system.{{ k }}.lim*" yang="` + afterSys + `/limits/lim">
k {{ k }} id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system._">
  hn {{ name | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: scalar, schema: afterSchema, samples: map[string]string{"a": "k limits id 1 v 3\nhost r1\n  hn 7\n"}})
	wantGroupFinding(t, res, "system", "Field 'name' has invalid type int64, expected string; at 'system' in the output")
	other := `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._" yang="` + afterSys + `">
nm {{ name }}
</group>
`
	res = gate2(t, fixture{template: other, schema: afterSchema, samples: map[string]string{"a": "nm r1\n"}})
	wantGroupFinding(t, res, "system.limits", "'system.limits' in the output of input 'Default_Input' can't be checked")
}

// #742 round 8: a path ending above the place is no candidate at it; an
// unbound child under a bound parent has the node the parent's schema
// gives it; both valid shapes pass gate 2.
func TestGate2GovernedRound8(t *testing.T) {
	above := `<group name="top" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits">
  b {{ b | to_int }}
</group>
</group>
<group name="system.{{ k }}.lim*" yang="` + afterSys + `/limits/lim">
k {{ k }} id {{ id | to_int }} v {{ v | to_int }}
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: above, schema: afterSchema, samples: map[string]string{"a": "host r1\n  b 5\nk limits id 1 v 6\n"}}))
	child := `<group name="system.{{ k }}" yang="` + afterSys + `/limits">
k {{ k }} b {{ b | to_int }}
</group>
<group name="system" yang="` + afterSys + `">
nm {{ name }}
<group name="limits">
  lb {{ b | to_int }}
</group>
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: child, schema: afterSchema, samples: map[string]string{"a": "nm r1\n  lb 4\n"}}))
}

// #749: the keys beside a dynamic key bound to a container are judged by
// the schema under their parent in gate 2: valid output passes, a wrong
// leaf beside it is reported at its line.
func TestGate2GovernedDynamicContainerSiblings(t *testing.T) {
	schema := `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list intf { key name; leaf name { type string; } leaf mtu { type uint16; }
      container stats { leaf in { type uint32; } } }
  }
}
`
	// The entries are saved out of the bound 'top' (an absolute path),
	// so no bound check after the save sees them.
	tmpl := `<group name="top" yang="` + afterSys + `">
hostname {{ name }}
<group name="/system.intf.{{ name }}">
interface {{ name }}
 mtu {{ mtu | to_int }}
<group name="{{ kind }}" yang="` + afterSys + `/intf/stats">
 counters {{ kind }} {{ in | to_int }}
</group>
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "hostname r1\ninterface e0\n mtu 1500\n counters stats 4\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "hostname r1\ninterface e0\n mtu 99999\n counters stats 4\n"}})
	wantGroupFindingAt(t, res, "{{ kind }}", "mtu", "Field 'mtu' value is out of range; at 'system.intf.e0.mtu'", 3)
}
