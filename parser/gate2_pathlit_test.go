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
    list mport { key id; max-elements 1; leaf id { type uint8; } leaf mtu { type int16; } }
    list rng { key id; leaf id { type uint8 { range "1..10"; } } leaf mtu { type int16; } }
    list pt { key id; leaf id { type string { pattern '[a-z].*'; } } leaf mtu { type int16; } }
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
// dynamic segment, at no line (no line captured the literal), and the
// own-map check reports the entry that is a list, at its first record's
// line, as for a dynamic segment.
func TestGate2LiteralKeyRepeated(t *testing.T) {
	tmpl := `<group name="system.nport.9" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\nagain 7\n"}})
	if len(res.Failures) != 2 {
		t.Fatalf("want two findings, got:\n%s", describe(res.Failures))
	}
	for _, f := range res.Failures {
		switch {
		case strings.Contains(f.Message, "repeat the key (id)"):
			if f.Validation.Line != 0 {
				t.Fatalf("want the repeated key at no line, got:\n%s", describe(res.Failures))
			}
		case strings.Contains(f.Message, "Field 'nport' entry '9' has an array"):
			if f.Validation.Line != 1 {
				t.Fatalf("want the array at line 1, got:\n%s", describe(res.Failures))
			}
		default:
			t.Fatalf("unexpected finding:\n%s", describe(res.Failures))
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
// which makes a list at the key, not an entry. Each record in that list
// is keyed by the segment all the same: no key leaf is missing (#785).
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
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "List key 'id' is missing") {
			t.Errorf("the segment p1 keys each record (#785): %s", f.Message)
		}
	}
	// #752: the map p1* made at port is port's entries, and entry p1 is
	// a list of records, not one entry.
	wantFindingMsg(t, res, "Field 'port' entry 'p1' has an array, expected an object")
}

// Review 1: a bound group's own map made by a literal last segment is
// checked as the list's entries, as a dynamic one's is (#732): two
// literal groups whose keys are one uint8 ("03" and "3") repeat the key,
// and two entries exceed max-elements 1, alone or with a dynamic group
// writing the same map. Neither has a line (no line captured a literal).
func TestGate2LiteralKeyOwnMap(t *testing.T) {
	tmpl := `<group name="system.nport.03" yang="` + pvSys + `/nport">
again {{ mtu | to_int }}
</group>
<group name="system.nport.3" yang="` + pvSys + `/nport">
other {{ mtu | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again 6\nother 7\n"}})
	wantFindingMsg(t, res, "repeats the key")
	wantNoLines(t, res)

	for _, tc := range []struct{ name, first, line string }{
		{"two literals", `<group name="system.mport.1" yang="` + pvSys + `/mport">
again {{ mtu | to_int }}
</group>`, "again 6\n"},
		{"literal and dynamic", `<group name="system.mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} {{ mtu | to_int }}
</group>`, "port 1 6\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := tc.first + `
<group name="system.mport.2" yang="` + pvSys + `/mport">
other {{ mtu | to_int }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": tc.line + "other 7\n"}})
			wantFindingMsg(t, res, "Field 'mport' has 2 entries, more than max-elements 1")
			for _, f := range res.Failures {
				if f.Validation != nil && f.Validation.Field == "mport" && f.Validation.Line != 0 {
					t.Fatalf("want the count at no line, got:\n%s", describe(res.Failures))
				}
			}
			res = gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": tc.line}})
			wantGate2Pass(t, res)
		})
	}
}

// wantNoLines wants every finding of res at no line.
func wantNoLines(t *testing.T, res *parser.Gate2Result) {
	t.Helper()
	for _, f := range res.Failures {
		if f.Validation != nil && f.Validation.Line != 0 {
			t.Fatalf("want no line, got:\n%s", describe(res.Failures))
		}
	}
}

// Review 2: the key leaf and the segment are compared as values of the
// key leaf's type: "03" keys the entry whose id is 3. Where one side
// isn't of the type, its type finding is the report, not a mismatch.
func TestGate2LiteralKeyFieldComparedTyped(t *testing.T) {
	tmpl := `<group name="system.nport.KEY" yang="` + pvSys + `/nport">
again {{ id | to_int }} {{ mtu | to_int }}
</group>
`
	for _, tc := range []struct{ key, line string }{{"03", "again 3 6\n"}, {"9", "again 09 6\n"}} {
		res := gate2(t, fixture{template: replaceKey(tmpl, tc.key), schema: litSchema, samples: map[string]string{"a": tc.line}})
		wantGate2Pass(t, res)
	}
	res := gate2(t, fixture{template: replaceKey(tmpl, "03"), schema: litSchema, samples: map[string]string{"a": "again 4 6\n"}})
	wantOnlyFailure(t, res, "system.nport.03", "id", "List key 'id' is '4', but the path segment '03' keys this entry in the output", 1)
	// The segment isn't a uint8: its own finding, at no line.
	res = gate2(t, fixture{template: replaceKey(tmpl, "x9"), schema: litSchema, samples: map[string]string{"a": "again 3 6\n"}})
	wantOnlyLineless(t, res, "system.nport.x9", "id")
	// The field isn't a uint8: its own finding, at its line.
	str := `<group name="system.nport.9" yang="` + pvSys + `/nport">
again {{ id }} {{ mtu | to_int }}
</group>
`
	res = gate2(t, fixture{template: str, schema: litSchema, samples: map[string]string{"a": "again abc 6\n"}})
	noMismatch(t, res)
	wantGroupFindingAt(t, res, "system.nport.9", "id", "Field 'id' has invalid type", 1)
}

// noMismatch fails on a key-disagreement finding.
func noMismatch(t *testing.T, res *parser.Gate2Result) {
	t.Helper()
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "keys this entry in the output") {
			t.Fatalf("want no mismatch finding, got:\n%s", describe(res.Failures))
		}
	}
}

// Review 4: under a bound parent, a literal child (bound or not) whose
// record holds the key leaf with another value gives the same
// disagreement finding, once, at the line that captured it: no false
// "Field '9' not defined" or missing key.
func TestGate2LiteralKeyFieldDiffersUnderParent(t *testing.T) {
	for _, tc := range []struct{ name, bind, group string }{
		{"unbound child", "", "system"},
		{"bound child", ` yang="` + pvSys + `/nport"`, "nport.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="nport.9"` + tc.bind + `>
  again {{ id | to_int }} {{ mtu | to_int }}
</group>
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "host r1\n  again 9 6\n"}})
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "host r1\n  again 8 6\n"}})
			wantOnlyFailure(t, res, tc.group, "id", "List key 'id' is '8', but the path segment '9' keys this entry in the output", 2)
		})
	}
}

// Re-review d: a segment that fails its key leaf (type, range or pattern)
// is named, at no line, also when the record holds the key leaf with
// another value: the output holds the segment as the key. The
// disagreement is reported too, at the line that captured the field,
// where both are values of the key leaf's type.
func TestGate2LiteralKeyBadSegmentBehindMismatch(t *testing.T) {
	for _, tc := range []struct{ list, key, conv, val, msg string }{
		{"nport", "999", " | to_int", "3", "Field 'id' value is out of range"},
		{"rng", "20", " | to_int", "3", "Field 'id' value is out of range"},
		{"pt", "11", "", "x1", "pattern"},
	} {
		t.Run(tc.list, func(t *testing.T) {
			group := "system." + tc.list + "." + tc.key
			tmpl := `<group name="` + group + `" yang="` + pvSys + `/` + tc.list + `">
again {{ id` + tc.conv + ` }} {{ mtu | to_int }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "again " + tc.val + " 6\n"}})
			wantLitAndMismatch(t, res, group, tc.msg, "List key 'id' is '"+tc.val+"', but the path segment '"+tc.key+"' keys this entry in the output", 1)
		})
	}
	t.Run("unbound child under a bound parent", func(t *testing.T) {
		tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="rng.20">
  again {{ id | to_int }} {{ mtu | to_int }}
</group>
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: litSchema, samples: map[string]string{"a": "host r1\n  again 3 6\n"}})
		wantLitAndMismatch(t, res, "system", "Field 'id' value is out of range", "List key 'id' is '3', but the path segment '20' keys this entry in the output", 2)
	})
}

// wantLitAndMismatch wants exactly two findings from group about id: one
// mentioning litMsg at no line, and the disagreement mismatch at line.
func wantLitAndMismatch(t *testing.T, res *parser.Gate2Result, group, litMsg, mismatch string, line int) {
	t.Helper()
	if len(res.Failures) != 2 {
		t.Fatalf("want two findings, got:\n%s", describe(res.Failures))
	}
	wantOnlyFindingAt(t, res, group, "id", litMsg, 0)
	wantOnlyFindingAt(t, res, group, "id", mismatch, line)
}
