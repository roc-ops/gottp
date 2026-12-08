package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #740: a literal path segment at a keyed list node (system.port.p1,
// list port keyed by id) supplies the key, as a dynamic one does: it is
// judged as its output key string, read as the key leaf's type. No false
// "List key 'id' is missing" (or, under a bound parent, "Field 'p1' not
// defined"); a key that doesn't fit the key leaf's type is still
// reported, at no line (a literal segment is template text, which no line
// captured).

// litSchema has a list keyed by a string, one keyed by a uint8 with a
// container inside, and a list with two keys.
const litSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list port { key id; leaf id { type string; } leaf name { type string; } leaf mtu { type int16; } }
    list nport {
      key id;
      leaf id { type uint8; }
      leaf mtu { type int16; }
      container stats { leaf rx { type int16; } }
    }
    list mk { key "a b"; leaf a { type string; } leaf b { type string; } leaf mtu { type int16; } }
  }
}
`

// wantOnlyFailure wants gate 2 to fail with one finding, about field,
// mentioning msg, from group, at sample line line (0 for none).
func wantOnlyFailure(t *testing.T, res *parser.Gate2Result, group, field, msg string, line int) {
	t.Helper()
	if len(res.Failures) != 1 {
		t.Fatalf("want one finding, got:\n%s", describe(res.Failures))
	}
	wantOnlyFindingAt(t, res, group, field, msg, line)
}

// wantOnlyLineless wants gate 2 to fail with findings about field only,
// all from group, at no line.
func wantOnlyLineless(t *testing.T, res *parser.Gate2Result, group, field string) {
	t.Helper()
	if res.Passed {
		t.Fatal("want a finding, gate 2 passed")
	}
	for _, f := range res.Failures {
		if v := f.Validation; v == nil || v.Group != group || v.Field != field || v.Line != 0 {
			t.Fatalf("want findings about %q from group %q at no line only, got:\n%s", field, group, describe(res.Failures))
		}
	}
}

// The issue's example: a dynamic group and a literal "**" group writing
// the same entry, both top groups.
func TestGate2LiteralKeyIssueExample(t *testing.T) {
	tmpl := `<group name="system.port.{{id}}**" yang="` + pvSys + `/port">
port {{id}} {{name}} {{mtu|to_int}}
</group>
<group name="system.port.p1**" yang="` + pvSys + `/port">
again {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "port p1 n1 5\nagain 6\nport p2 n2 6\n"}})
	wantGate2Pass(t, res)
}

// A literal segment at the bound list's own key, at the end of the path,
// with and without "**": it is the key. A key that doesn't fit the key
// leaf's type is reported once, at no line.
func TestGate2LiteralKeyOwn(t *testing.T) {
	for _, tc := range []struct{ name, seg string }{{"end", ""}, {"**", "**"}} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := `<group name="system.port.p1` + tc.seg + `" yang="` + pvSys + `/port">
again {{ mtu | to_int }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
			wantGate2Pass(t, res)

			num := `<group name="system.nport.KEY` + tc.seg + `" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
</group>
`
			res = gate2(t, fixture{template: replaceKey(num, "9"), schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: replaceKey(num, "999"), schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
			wantOnlyFailure(t, res, "system.nport.999"+tc.seg, "id", "Field 'id' value is out of range", 0)
			// Judged as the key string the output holds: "x9" is no uint8.
			res = gate2(t, fixture{template: replaceKey(num, "x9"), schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
			wantOnlyLineless(t, res, "system.nport.x9"+tc.seg, "id")
			// "03" is the uint8 3.
			res = gate2(t, fixture{template: replaceKey(num, "03"), schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
			wantGate2Pass(t, res)
		})
	}
}

// Two records saved at one literal key: the output holds a list of
// records there, not one entry. The repeated key is reported, as for a
// dynamic segment, at no line (no line captured the literal).
func TestGate2LiteralKeyRepeated(t *testing.T) {
	tmpl := `<group name="system.nport.9" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\nagain 7\n"}})
	wantOnlyFailure(t, res, "system.nport.9", "", "repeat the key (id)", 0)
	for _, f := range res.Failures {
		if f.Validation.Line != 0 {
			t.Fatalf("want no line, got:\n%s", describe(res.Failures))
		}
	}
}

// replaceKey is tmpl with KEY replaced by key.
func replaceKey(tmpl, key string) string {
	return strings.ReplaceAll(tmpl, "KEY", key)
}

// A literal segment in the middle of the path, at the key of a list above
// the bound node: checked against that key leaf, once, at no line.
func TestGate2LiteralKeyMiddle(t *testing.T) {
	tmpl := `<group name="system.nport.KEY.stats" yang="` + pvSys + `/nport/stats">
rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: replaceKey(tmpl, "9"), schema: litSchema, samples: map[string]string{"a": "rx 6\n"}})
	wantGate2Pass(t, res)
	// On base, a bad key here was silent.
	res = gate2(t, fixture{template: replaceKey(tmpl, "999"), schema: litSchema, samples: map[string]string{"a": "rx 6\nrx 7\n"}})
	wantOnlyFailure(t, res, "system.nport.999.stats", "id", "Field 'id' value is out of range", 0)
}

// A parent bound by a literal segment with a bound child: the parent's
// segment is its own key; the child's copy of a bad key's finding is
// left to the parent, as for a dynamic parent.
func TestGate2LiteralKeyParentWithBoundChild(t *testing.T) {
	tmpl := `<group name="system.nport.KEY" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
<group name="stats" yang="` + pvSys + `/nport/stats">
  rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: replaceKey(tmpl, "9"), schema: litSchema, samples: map[string]string{"a": "again 6\n  rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: replaceKey(tmpl, "999"), schema: litSchema, samples: map[string]string{"a": "again 6\n  rx 5\n"}})
	wantOnlyFailure(t, res, "system.nport.999", "id", "Field 'id' value is out of range", 0)
}

// Under a bound parent, the map a literal child segment made is the list's
// entries (bound child or not): no false "Field 'p1' not defined" or
// missing key; a bad key is reported once, at no line.
func TestGate2LiteralKeyUnderBoundParent(t *testing.T) {
	for _, tc := range []struct{ name, bind string }{
		{"bound child", ` yang="` + pvSys + `/nport"`},
		{"unbound child", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="nport.KEY"` + tc.bind + `>
  again {{ mtu | to_int }}
</group>
</group>
`
			res := gate2(t, fixture{template: replaceKey(tmpl, "9"), schema: litSchema, samples: map[string]string{"a": "host r1\n  again 6\n"}})
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: replaceKey(tmpl, "999"), schema: litSchema, samples: map[string]string{"a": "host r1\n  again 6\n"}})
			group := "system"
			if tc.bind != "" {
				group = "nport.999"
			}
			wantOnlyFailure(t, res, group, "id", "Field 'id' value is out of range", 0)
			noNotDefined(t, res, "999")
		})
	}
}

// A literal segment next to a dynamic group writing into the same map,
// under a bound parent: a separate entry, and the same entry ("**" at a
// key the dynamic group made, and a child of that entry).
func TestGate2LiteralKeyNextToDynamic(t *testing.T) {
	for _, tc := range []struct{ name, lit, line string }{
		{"own entry", `<group name="nport.7**" yang="` + pvSys + `/nport">
  again {{ mtu | to_int }}
</group>`, "  again 6\n"},
		{"same entry", `<group name="nport.3**" yang="` + pvSys + `/nport">
  again {{ mtu | to_int }}
</group>`, "  again 6\n"},
		{"child of the entry", `<group name="nport.3.stats" yang="` + pvSys + `/nport/stats">
  rx {{ rx | to_int }}
</group>`, "  rx 6\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="nport.{{ id }}**" yang="` + pvSys + `/nport">
  port {{ id | to_int }} {{ mtu | to_int }}
</group>
` + tc.lit + `
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "host r1\n  port 3 5\n" + tc.line}})
			wantGate2Pass(t, res)
		})
	}
	// Top groups: the literal group's bad key is its own finding.
	tmpl := `<group name="system.nport.{{id}}**" yang="` + pvSys + `/nport">
port {{id}} {{mtu|to_int}}
</group>
<group name="system.nport.300**" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "port 3 5\nagain 6\n"}})
	wantOnlyFailure(t, res, "system.nport.300**", "id", "Field 'id' value is out of range", 0)
}

// A record that holds the key leaf as a field: the same value is the key;
// another value is reported, at the line that captured it (the output
// holds both, and they disagree).
func TestGate2LiteralKeyFieldDiffers(t *testing.T) {
	tmpl := `<group name="system.port.p1" yang="` + pvSys + `/port">
again {{ id }} {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again p1 6\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again p2 6\n"}})
	wantOnlyFailure(t, res, "system.port.p1", "id", "List key 'id' is 'p2', but the path segment 'p1' keys this entry in the output", 1)
}

// Shapes left as they were: a list with two keys, which one segment
// doesn't key (both keys are missing from the entry), and a "*" segment,
// which makes a list at the key, not an entry.
func TestGate2LiteralKeyUnchangedShapes(t *testing.T) {
	tmpl := `<group name="system.mk.x" yang="` + pvSys + `/mk">
again {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
	wantFindingMsg(t, res, "List key 'a' is missing")
	wantFindingMsg(t, res, "List key 'b' is missing")

	tmpl = `<group name="system.port.p1*" yang="` + pvSys + `/port">
again {{ mtu | to_int }}
</group>
`
	res = gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\n"}})
	wantFindingMsg(t, res, "List key 'id' is missing")
}
