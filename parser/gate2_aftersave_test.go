package parser_test

import (
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #717, #722: gate 2 judges the output as saved at every bound path.

// afterSchema is the #717 schema: limits/b an int16, and a list keyed by
// id.
const afterSchema = `module example-os-1-2-3-a-show-interfaces-brief {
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
    }
  }
}
`

const afterSys = shapeMod + ":system"

// A value an unbound group changed after the bound check fails gate 2,
// under the bound group, at the line that changed it (#717's f1).
func TestGate2ValueChangedAfterBoundCheck(t *testing.T) {
	tmpl := `<group name="system" yang="` + afterSys + `">
host {{ name }}
<group name="/system.limits**" yang="` + afterSys + `/limits">
  b {{ b | to_int }}
</group>
<group name="/system.limits._">
  bx {{ b | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\nx\n  b 5\ny\n  bx 99999\n"}})
	wantGroupFindingAt(t, res, "/system.limits**", "b", "Field 'b' value is out of range", 5)
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "host r1\nx\n  b 5\ny\n  bx 7\n"}})
	wantGate2Pass(t, res)
}

// Two bound groups saving id 1 into one list fail gate 2.
func TestGate2KeysAcrossGroups(t *testing.T) {
	tmpl := `<group name="system.limits.lim*" yang="` + afterSys + `/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim*" yang="` + afterSys + `/limits/lim">
lb {{ id | to_int }} {{ v | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "la 1 5\nlb 1 6\n"}})
	wantGate2Fail(t, res, parser.RuleYANGWarning)
	wantGroupFinding(t, res, "system.limits.lim*", "repeat the key (id)")
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "la 1 5\nlb 2 6\n"}})
	wantGate2Pass(t, res)
}

// #722: "system._._" bound to system fails gate 2, with the '_' path
// message and the shape the output has.
func TestGate2TwoNullSegments(t *testing.T) {
	res := gate2(t, fixture{template: `<group name="system._._" yang="` + afterSys + `">
host {{ name }}
</group>
`, schema: afterSchema, samples: map[string]string{"a": "host r1\n"}})
	wantGroupFinding(t, res, "system._._", "it comes from the '_' segment of the path of group 'system._._'")
	wantGroupFinding(t, res, "system._._", "are not at 'system' in the output")
}
