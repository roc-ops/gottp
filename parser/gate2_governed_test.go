package parser_test

import "testing"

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
			// Unbound: the dynamic group's node or not, it can't be told.
			wantGroupFinding(t, res, "system.{{ name }}", "can't be checked")
		}
		res = gate2(t, fixture{template: tmpl, schema: govSchema, samples: map[string]string{"a": "n x b 99999\nhost r1\n  c hello\n"}})
		wantGroupFindingAt(t, res, "system.{{ name }}", "b", "Field 'b' value is out of range", 1)
	}
}
