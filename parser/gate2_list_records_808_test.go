package parser_test

import (
	"strings"
	"testing"
)

// #808 through gate 2: the records of a list saved at an entry key, a bad
// key on such an entry, a path bound to two lists, and a '_' before a
// literal entry. lc808Schema is lc777Schema with a container alt holding
// a list keyed otherwise.

var lc808Schema = strings.Replace(lc777Schema, "  container other {", `  container alt { config false; list port { key k; leaf k { type uint8; } leaf w { type string; } } }
  container other {`, 1)

// Items 1 and 2: mport.1* and two.1.x* under a bound parent.
func TestGate2ListRecordsAtKey808(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.KEY*">
  port {{ rx | to_int }}
</group>
</group>
`
	one := strings.Replace(sys, "KEY", "1", 1)
	res := gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantFindingMsg(t, res, "Field 'mport' entry '1' has an array, expected an object")
	if len(res.Failures) != 1 {
		t.Fatalf("want the array finding alone, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 99999\n"}})
	wantOnlyFindingAt(t, res, "system", "rx", "Field 'rx' value is out of range", 2)
	res = gate2(t, fixture{template: one, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n  port 6\n"}})
	wantFindingMsg(t, res, "List 'mport' has 1 entry that repeats the key (id)")
	// Item 2: the key, at no line.
	bad := strings.Replace(sys, "KEY", "300", 1)
	res = gate2(t, fixture{template: bad, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantOnlyFindingAt(t, res, "system", "id", "Field 'id' value is out of range", 0)
	two := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
<group name="two.1.9*">
  port {{ rx | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: two, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 5\n"}})
	wantOnlyFindingAt(t, res, "pair", "c", "does not match pattern", 0)
	res = gate2(t, fixture{template: strings.Replace(two, "1.9*", "1.x*", 1), schema: lc808Schema, samples: map[string]string{"a": "host r1\n  port 99999\n"}})
	wantOnlyFindingAt(t, res, "pair", "rx", "Field 'rx' value is out of range", 2)
}

// Item 3: a bound system beside a bound system.mport.{{ k }} bound to
// another list: system's mport is counted as its entries.
func TestGate2PathBoundToTwoLists808(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.mport.{{ k }}" yang="` + shapeMod + `:alt/port">
d {{ k | to_int }} {{ w }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\nd 1 a\nd 2 b\n"}})
	wantNoCount(t, res)
	noNotDefined(t, res, "1")
	res = gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\nd 1 a\nd 2 b\nd 3 b\nd 4 b\n"}})
	wantCount(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
}

// Item 4: _.mport.1 in a bound system (gate 2 wants an unbound group
// inside a bound one).
func TestGate2NullBeforeLiteralEntry808(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="_.mport.1">
  b {{ rx | to_int }}
</group>
<group name="_.mport.2">
  c {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  b 5\n  c 6\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: lc808Schema, samples: map[string]string{"a": "host r1\n  b 5\n  c 99999\n"}})
	wantOnlyFindingAt(t, res, "system", "rx", "Field 'rx' value is out of range", 3)
}
