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
