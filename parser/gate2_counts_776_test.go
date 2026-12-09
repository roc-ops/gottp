package parser_test

import (
	"strings"
	"testing"
)

// PR #776 review: the entry-count group's issues in other forms, through
// gate 2.

// Review 1: entry 9's shape is filed under system.mport.9* only, the
// group that saved it.
func TestGate2StarKeyEntryOnlyUnderSaver(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.mport.{{ id }}" yang="` + lcSys + `/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*" yang="` + lcSys + `/mport">
port {{ id | to_int }} b
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 9 b\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "entry '9' has an array") {
			n++
			if !strings.Contains(f.Message, "group 'system.mport.9*'") {
				t.Fatalf("want entry 9's shape under system.mport.9* only, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want entry 9's shape once, got:\n%s", describe(res.Failures))
	}
	wantNoCount(t, res)
	// Review 5: four objects beside the array are certainly too many.
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\nport 9 b\n"}})
	wantCount(t, res, "Field 'mport' has at least 4 entries, more than max-elements 3")
}

// Review 3: unbound mport.1* / mport.2* children of a bound system.
func TestGate2StarKeyUnboundChildren(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.1*">
  port {{ id | to_int }} a
</group>
<group name="mport.2*">
  port {{ id | to_int }} b
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'mport' entry '1' has an array, expected an object")
	wantFindingMsg(t, res, "saved by group 'mport.2*' (unbound)")
}

// Reviews 2 and 4: '_' paths with a bound child pass on valid input, and
// keep only the true count otherwise.
func TestGate2CountNullBoundChild(t *testing.T) {
	for _, path := range []string{"system._", "system._._", "system._._._"} {
		t.Run(path, func(t *testing.T) {
			tmpl := `<group name="` + path + `" yang="` + lcSys + `">
host {{ name }}
<group name="mport*" yang="` + lcSys + `/mport">
  port {{ id | to_int }}
</group>
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
			wantNoCount(t, res)
			res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n"}})
			wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
			res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n  port 3\n  port 4\n"}})
			wantOneCountError(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
		})
	}
}
