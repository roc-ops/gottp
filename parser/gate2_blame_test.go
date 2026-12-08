package parser_test

import "testing"

// #728: gate 2 reports a value a lineless "**" group's child saved under
// that group, at the line the value came from, not under another bound
// "**" group that only holds it, at a line holding another value.

const blameSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    list port {
      key id;
      leaf id { type string; }
      leaf name { type string; }
      leaf mtu { type uint32; }
      container stats { leaf rx { type int16; } }
    }
  }
}
`

func TestGate2LinelessChildValueBlame(t *testing.T) {
	port := shapeMod + ":system/port"
	tmpl := `<group name="system.port.p1**" yang="` + port + `">
<group name="stats">
 rx {{ rx | to_int }}
</group>
</group>
<group name="system.port.{{id}}**" yang="` + port + `">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: blameSchema, samples: map[string]string{"a": "port p1 n1 99999\nport p2 n2 5\nport p1 n1b 70000\nport p3 n3 1\n speed 99999\n rx 88888\nport p2 nX 6\n"}})
	wantGroupFindingAt(t, res, "system.port.p1**", "rx", "Field 'rx' value is out of range", 6)
	for _, f := range groupFailures(res, "system.port.{{id}}**") {
		if f.Validation.Field == "rx" {
			t.Errorf("rx also reported by the group that only holds it: %s", f.Message)
		}
	}
}
