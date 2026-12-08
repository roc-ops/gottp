package parser_test

import "testing"

// #737, #736 through gate 2 (which parses with source maps on): a value
// changed between checks is named at the line that holds it, and a value
// a sibling '_' group changed in a "**" view is reported by the "**"
// group, in a wrap group or not.

func TestGate2DedupChangedValueNamed(t *testing.T) {
	port := shapeMod + ":system/port"
	tmpl := `<group name="system.port.{{id}}**" yang="` + port + `">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
<group name="system.port.p1**" yang="` + port + `">
<group name="_">
 mtu {{ mtu | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: blameSchema, samples: map[string]string{"a": "port p1 n1 99999999998\n mtu 99999999999\nport p2 n2 6\n"}})
	wantGroupFindingAt(t, res, "system.port.{{id}}**", "mtu", "Field 'mtu' value is out of range", 1)
	wantGroupFindingAt(t, res, "system.port.p1**", "mtu", "Field 'mtu' value is out of range", 2)
}

func TestGate2DedupChangedValueInWrap(t *testing.T) {
	tmpl := `<group name="system" yang="` + afterSys + `">
host {{ name }}
<group name="wrap">
<group name="/system.limits**" yang="` + afterSys + `/limits">
  b {{ b | to_int }}
</group>
<group name="/system.limits._">
  bx {{ b | to_int }}
</group>
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\nx\n  b 5\ny\n  bx 99999\n"}})
	wantGroupFindingAt(t, res, "/system.limits**", "b", "Field 'b' value is out of range", 5)
	wantGroupClean(t, res, "system")
}
