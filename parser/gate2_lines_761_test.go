package parser_test

import (
	"strings"
	"testing"
)

// #761 through gate 2: a repeated key warning is at the line that
// captured the whole key, or at none, never at the repeating record's
// first line when that line captured none of it.
func TestGate2RepeatedKeyLine761(t *testing.T) {
	tmpl := `<group name="system.limits.lim*" yang="` + afterSys + `/limits/lim">
v {{ v | to_int | _start_ }}
id {{ id | to_int }}
</group>
`
	const msg = "repeat the key (id)"
	res := gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "v 1\nid 3\nv 2\nid 3\n"}})
	wantGroupFindingAt(t, res, "system.limits.lim*", "", msg, 4)
	// Control: different keys pass.
	res = gate2(t, fixture{template: tmpl, schema: afterSchema, samples: map[string]string{"a": "v 1\nid 3\nv 2\nid 4\n"}})
	wantGroupClean(t, res, "system.limits.lim*")
}

// #762 through gate 2: only the value the output holds is judged, and a
// value of the wrong type gets its type finding only.
func TestGate2ReplacedValueAndWrongType762(t *testing.T) {
	bound := `<group name="system.limits" yang="` + afterSys + `/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._" yang="` + afterSys + `/limits">
bx {{ b | to_int }}
</group>
`
	// The output holds a valid 7: no finding about the 99999 it replaced.
	wantGate2Pass(t, gate2(t, fixture{template: bound, schema: afterSchema, samples: map[string]string{"a": "b 99999\nbx 7\n"}}))
	// A bad held value is reported once, by the group that wrote it, at
	// the line that captured it.
	res := gate2(t, fixture{template: bound, schema: afterSchema, samples: map[string]string{"a": "b 99999\nbx 88888\n"}})
	wantGroupFindingAt(t, res, "system.limits._", "b", "Field 'b' value is out of range", 2)
	if len(res.Failures) != 1 {
		t.Errorf("want one finding, got:\n%s", describe(res.Failures))
	}
	// Not replaced: reported.
	res = gate2(t, fixture{template: bound, schema: afterSchema, samples: map[string]string{"a": "b 99999\n"}})
	wantGroupFindingAt(t, res, "system.limits", "b", "Field 'b' value is out of range", 1)

	set := `<group name="system.limits" yang="` + afterSys + `/limits">
b on {{ b | set(True) }}
</group>
`
	res = gate2(t, fixture{template: set, schema: afterSchema, samples: map[string]string{"a": "b on\n"}})
	wantGroupFindingAt(t, res, "system.limits", "b", "has invalid type bool", 0)
	for _, f := range res.Failures {
		if f.Validation != nil && f.Validation.Field == "b" && strings.Contains(f.Message, "out of range") {
			t.Errorf("a range finding about a bool:\n%s", describe(res.Failures))
		}
	}
}
