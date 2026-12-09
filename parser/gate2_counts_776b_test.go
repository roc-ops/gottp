package parser_test

import (
	"strings"
	"testing"
)

// PR #776 final review, through gate 2. (An unbound top group, final
// review 3, is rejected by gate 2 before it parses: test/
// TestYANGStarKeyUnboundTop776 covers it.)

func TestGate2StarKeysFinal(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
`
	dyn := `<group name="system.mport.{{ id }}" yang="` + lcSys + `/mport">
port {{ id | to_int }} a
</group>
`
	t.Run("two star groups", func(t *testing.T) {
		tmpl := sys + "</group>\n" + dyn + `<group name="system.mport.9*" yang="` + lcSys + `/mport">
port {{ id | to_int }} b
</group>
<group name="system.mport.8*" yang="` + lcSys + `/mport">
port {{ id | to_int }} c
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 8 c\nport 9 b\n"}})
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "has an array") && strings.Contains(f.Message, "group 'system.mport.{{ id }}'") {
				t.Fatalf("want no entry finding under system.mport.{{ id }}, got:\n%s", describe(res.Failures))
			}
		}
		wantNoCount(t, res)
	})
	t.Run("unbound child beside a bound sibling", func(t *testing.T) {
		tmpl := sys + `<group name="mport.1*">
  port {{ id | to_int }} a
</group>
<group name="mport.{{ id }}" yang="` + lcSys + `/mport">
  port {{ id | to_int }} b
</group>
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
		if len(groupMsgs(res, "system", "entry '1' has an array")) != 1 || len(groupMsgs(res, "mport.{{ id }}", "entry '1' has an array")) != 0 {
			t.Fatalf("want entry 1's shape under system only, got:\n%s", describe(res.Failures))
		}
		wantNoCount(t, res)
	})
}

func TestGate2CountNullEmptyStart(t *testing.T) {
	tmpl := `<group name="system._._._" yang="` + lcSys + `">
host {{ _start_ }}
  name {{ name }}
<group name="mport*" yang="` + lcSys + `/mport">
  port {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host\n  port 1\n  port 2\n"}})
	wantNoCount(t, res)
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host\n  port 1\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
}
