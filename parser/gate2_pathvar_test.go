package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #713: a variable used only as a dynamic segment of a bound group's path
// ({{ k }}) becomes a key in the path, not a field of the output, so it is
// not validated as a field of the group's records (no false "Field 'k' not
// defined"). Every real finding stays: a path variable that is a key of
// the list node the group binds, or a leaf it defines, or a key of a list
// above it, is still checked against that leaf; a variable that the output
// also holds as a field is still checked there; and a bound parent judges
// a map a bound child's dynamic segment made at a list node as that list's
// entries, keyed by the variable.

// pvSchema has a container with a leaf named after no path variable, a
// list keyed by id, a container with a leaf k, a container whose leaf
// name is short, a list keyed by name with a container config (whose name
// has a pattern), a container stats and a list sub inside, and a list
// whose key is module-qualified.
const pvSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits { leaf mtu { type int16; } }
    list port { key id; leaf id { type uint8; } leaf rx { type int16; } }
    container keyed { leaf k { type int16; } leaf mtu { type int16; } }
    container cfg { leaf name { type string { length "1..3"; } } leaf mtu { type int16; } }
    list iface {
      key name;
      leaf name { type string { pattern 'Gi.*'; } }
      container config { leaf name { type string { pattern 'Gi.*'; } } leaf mtu { type int16; } }
      container stats { leaf rx { type int16; } }
      container cfg2 { leaf name { type string { pattern 'X.*'; } } leaf mtu { type int16; } }
      list sub { key idx; leaf idx { type uint8; } leaf v { type int16; } }
    }
    list pport { key "sib:id"; leaf id { type uint8; } leaf rx { type int16; } }
    list dport { key id; leaf id { type decimal64 { fraction-digits 2; } } leaf rx { type int16; } }
    list unport {
      key id;
      leaf id { type union { type decimal64 { fraction-digits 2; } type enumeration { enum auto; } } }
      leaf rx { type int16; }
    }
    list uport { key id; unique rx; max-elements 2; leaf id { type uint8; } leaf rx { type int16; } }
    list la {
      key name;
      leaf name { type string { pattern 'A.*'; } }
      list lb {
        key name;
        leaf name { type string { pattern 'B.*'; } }
        container c { leaf x { type int16; } }
      }
    }
  }
}
`

const pvSys = shapeMod + ":system"

// wantGate2Pass wants res to pass gate 2.
func wantGate2Pass(t *testing.T, res *parser.Gate2Result) {
	t.Helper()
	if !res.Passed {
		t.Fatalf("want pass, got:\n%s", describe(res.Failures))
	}
}

// noNotDefined fails if any failure says field is not defined.
func noNotDefined(t *testing.T, res *parser.Gate2Result, field string) {
	t.Helper()
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "Field '"+field+"' not defined") {
			t.Fatalf("want no %q not-defined finding, got:\n%s", field, describe(res.Failures))
		}
	}
}

// groupFailures is res's failures from the YANG check of group.
func groupFailures(res *parser.Gate2Result, group string) []parser.Failure {
	var out []parser.Failure
	for _, f := range res.Failures {
		if f.Validation != nil && f.Validation.Group == group {
			out = append(out, f)
		}
	}
	return out
}

// wantGroupClean wants no finding from the YANG check of group.
func wantGroupClean(t *testing.T, res *parser.Gate2Result, group string) {
	t.Helper()
	if fs := groupFailures(res, group); len(fs) > 0 {
		t.Fatalf("want no finding from group %q, got:\n%s", group, describe(fs))
	}
}

// wantGroupFinding wants a finding from the YANG check of group whose
// message holds msg.
func wantGroupFinding(t *testing.T, res *parser.Gate2Result, group, msg string) {
	t.Helper()
	for _, f := range groupFailures(res, group) {
		if strings.Contains(f.Message, msg) {
			return
		}
	}
	t.Fatalf("want a finding from group %q mentioning %q, got:\n%s", group, msg, describe(res.Failures))
}

func TestGate2DynamicPathVarNotAField(t *testing.T) {
	for _, tc := range []struct {
		name, template, group, ok, bad string
		// pass is set when the whole output is valid, so gate 2 passes. A
		// bound parent holds the child's dynamic key as a field it doesn't
		// define, which it reports: only the child's check is looked at.
		pass bool
	}{
		// The issue's case: a bound child group, {{ k }} at the end.
		{"child, var at end", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="limits.{{ k }}" yang="` + pvSys + `/limits">
  limit {{ k }} {{ mtu | to_int }}
</group>
</group>
`, "limits.{{ k }}", "host r1\n  limit a 5\n", "host r1\n  limit a 99999\n", false},
		// A top group, {{ k }} at the end.
		{"top, var at end", `<group name="limits.{{ k }}" yang="` + pvSys + `/limits">
limit {{ k }} {{ mtu | to_int }}
</group>
`, "limits.{{ k }}", "limit a 5\n", "limit a 99999\n", true},
		// {{ k }} in the middle of a child's path.
		{"child, var in the middle", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="{{ k }}.limits" yang="` + pvSys + `/limits">
  limit {{ k }} {{ mtu | to_int }}
</group>
</group>
`, "{{ k }}.limits", "host r1\n  limit a 5\n", "host r1\n  limit a 99999\n", false},
		// {{ k }} in the middle of a top group's path.
		{"top, var in the middle", `<group name="{{ k }}.limits" yang="` + pvSys + `/limits">
limit {{ k }} {{ mtu | to_int }}
</group>
`, "{{ k }}.limits", "limit a 5\n", "limit a 99999\n", true},
		// "**" with {{ k }}: records merge at the key.
		{"child, ** with var", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="limits.{{ k }}**" yang="` + pvSys + `/limits">
  limit {{ k }} {{ mtu | to_int }}
</group>
</group>
`, "limits.{{ k }}**", "host r1\n  limit a 5\n  limit a 6\n", "host r1\n  limit a 99999\n  limit a 6\n", false},
		{"top, ** with var", `<group name="limits.{{ k }}**" yang="` + pvSys + `/limits">
limit {{ k }} {{ mtu | to_int }}
</group>
`, "limits.{{ k }}**", "limit a 5\nlimit a 6\n", "limit a 99999\nlimit a 6\n", true},
		// The bound child of a bound parent with no lines of its own.
		{"child of a lineless parent", `<group name="system" yang="` + pvSys + `">
<group name="limits.{{ k }}" yang="` + pvSys + `/limits">
  limit {{ k }} {{ mtu | to_int }}
</group>
</group>
`, "limits.{{ k }}", "  limit a 5\n", "  limit a 99999\n", false},
		{"child of a lineless parent, var in the middle", `<group name="system" yang="` + pvSys + `">
<group name="{{ k }}.limits" yang="` + pvSys + `/limits">
  limit {{ k }} {{ mtu | to_int }}
</group>
</group>
`, "{{ k }}.limits", "  limit a 5\n", "  limit a 99999\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.ok}})
			if tc.pass {
				wantGate2Pass(t, res)
			}
			wantGroupClean(t, res, tc.group)
			if !tc.pass {
				// The parent's finding about the dynamic key, at a node
				// that is no list, is true of the output and stays.
				wantGroupFinding(t, res, "system", "Field 'a' not defined")
			}
			// A wrong value in the output is still reported.
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.bad}})
			noNotDefined(t, res, "k")
			wantYANGError(t, res, pvSys+"/limits", "mtu", "out of range")
		})
	}
}

// A path variable that is a key of the list node the group binds is
// checked against the key leaf's type, wherever it is in the path.
func TestGate2DynamicPathVarListKeyChecked(t *testing.T) {
	for _, tc := range []struct {
		name, template, group string
	}{
		{"top", `<group name="port.{{ id }}" yang="` + pvSys + `/port">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, "port.{{ id }}"},
		{"top **", `<group name="port.{{ id }}**" yang="` + pvSys + `/port">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, "port.{{ id }}**"},
		{"child", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "port.{{ id }}"},
		{"child, var in the middle", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="{{ id }}.port" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "{{ id }}.port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := ""
			if strings.Contains(tc.template, "host {{ name }}") {
				host = "host r1\n  "
			}
			// A bound parent judges the map the child's dynamic segment
			// made at the list port as port's entries; with the segment in
			// the middle, the map is at system, which is no list, and the
			// parent's finding about it stays.
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": host + "port 3 rx 5\n"}})
			if strings.HasPrefix(tc.group, "{{") {
				wantGroupFinding(t, res, "system", "Field '3' not defined")
			} else {
				wantGate2Pass(t, res)
			}
			wantGroupClean(t, res, tc.group)
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": host + "port 300 rx 5\n"}})
			wantGroupFinding(t, res, tc.group, "Field 'id' value is out of range")
		})
	}
}

// A variable that is both a path segment and a field of the output (here
// another group saved k in the dict a "**" record merges into) is checked
// as the field the output holds.
func TestGate2DynamicPathVarAlsoAField(t *testing.T) {
	// The seed group is bound to system, which has no leaf k; the "**"
	// group to keyed, which has one: each check is its own finding.
	tmpl := `<group name="system.keyed.a" yang="` + pvSys + `">
seed {{ k | to_int }}
</group>
<group name="system.keyed.{{ k }}**" yang="` + pvSys + `/keyed">
keyed {{ k }} {{ mtu | to_int }}
</group>
`
	const group = "system.keyed.{{ k }}**"
	// The merged dict at system.keyed.a holds k from the seed group: it is
	// in the output, and a wrong value there is reported.
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "seed 99999\nkeyed a 5\n"}})
	wantGroupFinding(t, res, group, "Field 'k' value is out of range")
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "seed 7\nkeyed a 5\n"}})
	wantGroupClean(t, res, group)
	// The same group bound to limits, which has no leaf k: the output's k
	// is not defined there, and that is reported.
	lim := strings.Replace(tmpl, pvSys+"/keyed", pvSys+"/limits", 1)
	res = gate2(t, fixture{template: lim, schema: pvSchema, samples: map[string]string{"a": "seed 7\nkeyed a 5\n"}})
	wantGroupFinding(t, res, group, "Field 'k' not defined")
}

// wantGroupFindingAt wants a finding from group mentioning msg about
// field, at sample line line.
func wantGroupFindingAt(t *testing.T, res *parser.Gate2Result, group, field, msg string, line int) {
	t.Helper()
	for _, f := range groupFailures(res, group) {
		if v := f.Validation; v.Field == field && strings.Contains(f.Message, msg) && v.Line == line {
			return
		}
	}
	t.Fatalf("want a finding from group %q about %q mentioning %q at line %d, got:\n%s", group, field, msg, line, describe(res.Failures))
}

// Review F1: a path variable named like a leaf the bound node defines is
// checked against that leaf, as on base.
func TestGate2DynamicPathVarLeafOfNodeChecked(t *testing.T) {
	for _, tc := range []struct {
		name, template, group, ok, bad, msg string
	}{
		{"var at end", `<group name="cfg.{{ name }}" yang="` + pvSys + `/cfg">
cfg {{ name }} mtu {{ mtu | to_int }}
</group>
`, "cfg.{{ name }}", "cfg abc mtu 5\n", "cfg toolong mtu 5\n", "length"},
		{"var in the middle", `<group name="iface.{{ name }}.config" yang="` + pvSys + `/iface/config">
if {{ name }} mtu {{ mtu | to_int }}
</group>
`, "iface.{{ name }}.config", "if Gi1 mtu 5\n", "if Xx mtu 5\n", "pattern"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.ok}})
			wantGroupClean(t, res, tc.group)
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.bad}})
			wantGroupFindingAt(t, res, tc.group, "name", tc.msg, 1)
		})
	}
}

// Review F2: a path variable that is a key of a list above the bound node
// is checked against that list's key leaf, named after the key, at the
// line that captured it.
func TestGate2DynamicPathVarAncestorKeyChecked(t *testing.T) {
	stats := `<group name="iface.{{ name }}.stats" yang="` + pvSys + `/iface/stats">
if {{ name }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: stats, schema: pvSchema, samples: map[string]string{"a": "if Gi1 rx 5\n"}})
	wantGroupClean(t, res, "iface.{{ name }}.stats")
	res = gate2(t, fixture{template: stats, schema: pvSchema, samples: map[string]string{"a": "if Xx rx 5\n"}})
	wantGroupFindingAt(t, res, "iface.{{ name }}.stats", "name", "pattern", 1)

	sub := `<group name="iface.{{ name }}.sub.{{ idx }}" yang="` + pvSys + `/iface/sub">
if {{ name }} sub {{ idx | to_int }} v {{ v | to_int }}
</group>
`
	const g = "iface.{{ name }}.sub.{{ idx }}"
	res = gate2(t, fixture{template: sub, schema: pvSchema, samples: map[string]string{"a": "if Gi1 sub 3 v 5\n"}})
	wantGroupClean(t, res, g)
	res = gate2(t, fixture{template: sub, schema: pvSchema, samples: map[string]string{"a": "if Xx sub 3 v 5\n"}})
	wantGroupFindingAt(t, res, g, "name", "pattern", 1)
	res = gate2(t, fixture{template: sub, schema: pvSchema, samples: map[string]string{"a": "if Gi1 sub 300 v 5\n"}})
	wantGroupFindingAt(t, res, g, "idx", "out of range", 1)
}

// Review F3: a list whose key is module-qualified (key "sib:id") has the
// path variable id checked as its key.
func TestGate2DynamicPathVarQualifiedKey(t *testing.T) {
	tmpl := `<group name="pport.{{ id }}" yang="` + pvSys + `/pport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "port 3 rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "port 300 rx 5\n"}})
	wantGroupFindingAt(t, res, "pport.{{ id }}", "id", "out of range", 1)
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "List key 'id' is missing") {
			t.Fatalf("want no missing-key finding, got:\n%s", describe(res.Failures))
		}
	}
}

// Review F4: #713's case, a bound child under a bound parent. The map the
// child's dynamic segment made at the list port is port's entries, keyed
// by id: valid output passes, and a bad key or value is still reported.
func TestGate2DynamicPathVarParentSeesKeyedEntries(t *testing.T) {
	for _, tc := range []struct {
		name, template, prefix string
	}{
		{"parent with lines", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "host r1\n"},
		{"parent with lines, **", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}**" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "host r1\n"},
		{"lineless parent", `<group name="system" yang="` + pvSys + `">
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, ""},
		{"qualified key", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="pport.{{ id }}" yang="` + pvSys + `/pport">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "host r1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.prefix + "  port 3 rx 5\n  port 4 rx 6\n"}})
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.prefix + "  port 300 rx 5\n"}})
			wantFindingMsg(t, res, "Field 'id' value is out of range")
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": tc.prefix + "  port 3 rx 99999\n"}})
			wantFindingMsg(t, res, "Field 'rx' value is out of range")
		})
	}
	// Only the parent bound: its check alone judges the entries, key
	// included.
	only := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: only, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: only, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 300 rx 5\n"}})
	wantGroupFinding(t, res, "system", "Field 'id' value is out of range")
}

// wantFindingMsg wants gate 2 to fail with a finding mentioning msg.
func wantFindingMsg(t *testing.T, res *parser.Gate2Result, msg string) {
	t.Helper()
	for _, f := range res.Failures {
		if strings.Contains(f.Message, msg) {
			return
		}
	}
	t.Fatalf("want a finding mentioning %q, got:\n%s", msg, describe(res.Failures))
}

// wantOnlyFindingAt wants exactly one finding about field mentioning msg,
// from group, at sample line line (0 for none).
func wantOnlyFindingAt(t *testing.T, res *parser.Gate2Result, group, field, msg string, line int) {
	t.Helper()
	var got []parser.Failure
	for _, f := range res.Failures {
		if v := f.Validation; v != nil && v.Field == field && strings.Contains(f.Message, msg) {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].Validation.Group != group || got[0].Validation.Line != line {
		t.Fatalf("want one finding about %q mentioning %q, from group %q at line %d, got:\n%s", field, msg, group, line, describe(res.Failures))
	}
}

// The parent's finding about an entry of a child's dynamic map is at the
// line the bad key or value came from, the child record's, never the
// parent record's line (which doesn't hold it); with no such line, it
// has none. A bound child reports the same value itself, at that line:
// the parent's copy is then dropped (#714), and the child's kept.
func TestGate2DynamicPathVarParentFindingLine(t *testing.T) {
	for _, tc := range []struct {
		name, template string
	}{
		{"bound child", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`},
		{"unbound child", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := "system"
			if tc.name == "bound child" {
				group = "port.{{ id }}"
			}
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
			wantOnlyFindingAt(t, res, group, "id", "out of range", 3)
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 99999\n  port 4 rx 6\n"}})
			wantOnlyFindingAt(t, res, group, "rx", "out of range", 2)
		})
	}
}

// Under a "**" child, the entry is the merge's dict, no record's own: the
// parent's finding about its key is at the line the record that made the
// entry captured it, and one about another value has no line. The bound
// child reports both itself, at the lines the values came from: the
// parent's copies are dropped (#714).
func TestGate2DynamicPathVarParentFindingLineMerged(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}**" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
	wantOnlyFindingAt(t, res, "port.{{ id }}**", "id", "out of range", 3)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 99999\n"}})
	wantOnlyFindingAt(t, res, "port.{{ id }}**", "rx", "out of range", 3)
	// An unbound "**" child: only the parent checks, with no line for a
	// value in the merge's dict, and the key's line.
	un := strings.Replace(tmpl, ` yang="`+pvSys+`/port"`, "", 1)
	res = gate2(t, fixture{template: un, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
	wantOnlyFindingAt(t, res, "system", "id", "out of range", 3)
	res = gate2(t, fixture{template: un, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 99999\n"}})
	wantOnlyFindingAt(t, res, "system", "rx", "out of range", 0)
}

// Round 2, item 1: the map key itself is always checked against the key
// leaf. An entry that holds the key leaf with another value is still the
// list's entry: the key and the disagreement are reported (#759; before,
// the map was read as fields, "Field '300' not defined").
func TestGate2DynamicPathVarMapKeyAlwaysChecked(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}**">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="port.300**">
  idx {{ id | to_int }}
</group>
</group>
`
	// port: {"300": {id: 7, rx: 5}}: the key 300 and the id 7 disagree,
	// and 300 is out of range for the key.
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 300 rx 5\n  idx 7\n"}})
	wantGroupFindingAt(t, res, "system", "id", "List key 'id' is '7', but the path segment '300' keys this entry in the output", 3)
	wantGroupFinding(t, res, "system", "Field 'id' value is out of range")
	noNotDefined(t, res, "300")
	// port: {"300": {id: 300, rx: 5}}: they agree, and 300 is out of
	// range for the key.
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 300 rx 5\n  idx 300\n"}})
	wantGroupFinding(t, res, "system", "Field 'id' value is out of range")
}

// Round 2, item 2: a path variable that is the key of a list above the
// bound node is checked against the key leaf of the list its segment
// belongs to in the path, not the nearest list with a key of that name.
// Where the path can't be matched to the schema, the variable is put back
// as it was on base ("not defined").
func TestGate2DynamicPathVarAncestorKeyOfItsList(t *testing.T) {
	tmpl := `<group name="la.{{ name }}.lb.B1.c" yang="` + pvSys + `/la/lb/c">
a {{ name }} x {{ x | to_int }}
</group>
`
	const g = "la.{{ name }}.lb.B1.c"
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "a A1 x 5\n"}})
	wantGroupClean(t, res, g)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "a B1 x 5\n"}})
	wantGroupFindingAt(t, res, g, "name", "pattern", 1)

	odd := `<group name="x.{{ name }}.y" yang="` + pvSys + `/iface/stats">
if {{ name }} rx {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: odd, schema: pvSchema, samples: map[string]string{"a": "if Gi1 rx 5\n"}})
	wantGroupFinding(t, res, "x.{{ name }}.y", "Field 'name' not defined")
}

// Round 2, item 3: a finding about the whole list of a child's dynamic map
// is at the line of an entry involved (for unique, the later repeating
// entry), or has none; never the parent record's line. An entry is named
// by its key.
func TestGate2DynamicPathVarParentListFindingLines(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="uport.{{ id }}">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 5\n"}})
	wantGroupFindingAt(t, res, "system", "uport", "repeats the unique", 3)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 6\n  port 5 rx 7\n"}})
	wantGroupFindingAt(t, res, "system", "uport", "max-elements", 0)
	// The same key twice without "**": the entry is a list of records.
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 3 rx 6\n"}})
	wantGroupFindingAt(t, res, "system", "uport", "entry '3' has an array", 2)
}

// Round 2, item 4: a path value is judged by the key it is in the output:
// its string form, read as the key leaf's type. "3.0" is no uint8; a
// string "3" makes the same key as the number 3. The bound child and the
// parent judge it alike.
func TestGate2DynamicPathVarJudgedAsOutputKey(t *testing.T) {
	for _, bound := range []bool{true, false} {
		yang := ""
		if bound {
			yang = ` yang="` + pvSys + `/port"`
		}
		for _, tc := range []struct {
			name, capture string
			ok            bool
		}{
			{"to_float", "{{ id | to_float }}", false},
			{"string", "{{ id }}", true},
			{"to_int", "{{ id | to_int }}", true},
		} {
			t.Run(fmt.Sprintf("%s bound=%v", tc.name, bound), func(t *testing.T) {
				tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}"` + yang + `>
  port ` + tc.capture + ` rx {{ rx | to_int }}
</group>
</group>
`
				res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n"}})
				if tc.ok {
					wantGate2Pass(t, res)
					return
				}
				// Once: by the bound child when there is one (the
				// parent's copy is dropped, #714), else by the parent.
				if bound {
					wantOnlyFindingAt(t, res, "port.{{ id }}", "id", "Field 'id'", 2)
				} else {
					wantOnlyFindingAt(t, res, "system", "id", "Field 'id'", 2)
				}
			})
		}
	}
	// A top group the same way.
	top := `<group name="port.{{ id }}" yang="` + pvSys + `/port">
port {{ id }} rx {{ rx | to_int }}
</group>
`
	wantGate2Pass(t, gate2(t, fixture{template: top, schema: pvSchema, samples: map[string]string{"a": "port 3 rx 5\n"}}))
	top = strings.Replace(top, "{{ id }} rx", "{{ id | to_float }} rx", 1)
	wantGroupFindingAt(t, gate2(t, fixture{template: top, schema: pvSchema, samples: map[string]string{"a": "port 3 rx 5\n"}}), "port.{{ id }}", "id", "Field 'id'", 1)
}

// Round 3, item 1: an entry of a dynamic map that holds the key leaf has
// its own value checked; the key leaf is filled only when it is absent.
func TestGate2DynamicPathVarEntryOwnKeyChecked(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="port.3**">
  tag {{ id }}
</group>
</group>
`
	// port: {"3": {"id": "3", rx: 5}}: a string in a uint8 leaf.
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  tag 3\n"}})
	wantGroupFinding(t, res, "system", "Field 'id' has invalid type string")
}

// Round 3, item 2: a key string is read with the validator's lexical
// rules for its type: decimal64's (no 1e1), integers' (-0 is 0), and each
// union member's.
func TestGate2DynamicPathVarKeyLexical(t *testing.T) {
	for _, tc := range []struct {
		name, list, in string
		ok             bool
	}{
		{"decimal64 exponent", "dport", "port 1e1 rx 5\n", false},
		{"decimal64 hex", "dport", "port 0x1p3 rx 5\n", false},
		{"decimal64 underscore", "dport", "port 1_0 rx 5\n", false},
		{"decimal64", "dport", "port 1.5 rx 5\n", true},
		{"union exponent", "unport", "port 1e1 rx 5\n", false},
		{"union decimal", "unport", "port 1.5 rx 5\n", true},
		{"union enum", "unport", "port auto rx 5\n", true},
		{"uint8 -0", "port", "port -0 rx 5\n", true},
		{"uint8 +3", "port", "port +3 rx 5\n", true},
		{"uint8 1_0", "port", "port 1_0 rx 5\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := `<group name="` + tc.list + `.{{ id }}" yang="` + pvSys + `/` + tc.list + `">
port {{ id }} rx {{ rx | to_int }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": tc.in}})
			if tc.ok {
				wantGate2Pass(t, res)
				return
			}
			wantGroupFindingAt(t, res, tc.list+".{{ id }}", "id", "Field 'id'", 1)
		})
	}
}

// Round 3, item 3: a key variable named otherwise than the key is mapped
// to the key leaf by its place in the path, and the finding is named
// after the key, at the line that captured the variable.
func TestGate2DynamicPathVarKeyVarRenamed(t *testing.T) {
	stats := `<group name="iface.{{ ifn }}.stats" yang="` + pvSys + `/iface/stats">
if {{ ifn }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: stats, schema: pvSchema, samples: map[string]string{"a": "if Gi1 rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: stats, schema: pvSchema, samples: map[string]string{"a": "if Xx rx 5\n"}})
	wantGroupFindingAt(t, res, "iface.{{ ifn }}.stats", "name", "Field 'name'", 1)

	nested := `<group name="la.{{ name }}.lb.{{ n2 }}.c" yang="` + pvSys + `/la/lb/c">
a {{ name }} b {{ n2 }} x {{ x | to_int }}
</group>
`
	res = gate2(t, fixture{template: nested, schema: pvSchema, samples: map[string]string{"a": "a A1 b B1 x 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: nested, schema: pvSchema, samples: map[string]string{"a": "a A1 b Xx x 5\n"}})
	wantGroupFindingAt(t, res, "la.{{ name }}.lb.{{ n2 }}.c", "name", "B.*", 1)

	// The bound list's own key segment: pid is the key id.
	own := `<group name="port.{{ pid }}" yang="` + pvSys + `/port">
port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: own, schema: pvSchema, samples: map[string]string{"a": "port 3 rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: own, schema: pvSchema, samples: map[string]string{"a": "port 300 rx 5\n"}})
	wantGroupFindingAt(t, res, "port.{{ pid }}", "id", "Field 'id' value is out of range", 1)
	// The key contradicts the entry's own id: the disagreement, at the
	// line that captured id (#758; before, "Field 'pid' not defined").
	both := `<group name="port.{{ pid }}" yang="` + pvSys + `/port">
port {{ pid | to_int }} id {{ id | to_int }}
</group>
`
	res = gate2(t, fixture{template: both, schema: pvSchema, samples: map[string]string{"a": "port 3 id 7\n"}})
	wantGroupFindingAt(t, res, "port.{{ pid }}", "id", "List key 'id' is '7', but the path segment '3' keys this entry in the output", 1)
	noNotDefined(t, res, "pid")
	res = gate2(t, fixture{template: both, schema: pvSchema, samples: map[string]string{"a": "port 3 id 3\n"}})
	wantGate2Pass(t, res)
}

// Round 3, item 4: keys that differ only in form ("03" and "3") make two
// entries with one key: a group's own dynamic map at a list node is
// checked for repeated keys, as a bound parent's check of it is.
func TestGate2DynamicPathVarOwnMapKeysUnique(t *testing.T) {
	tmpl := `<group name="port.{{ id }}" yang="` + pvSys + `/port">
port {{ id }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "port 03 rx 5\nport 3 rx 6\n"}})
	wantGroupFindingAt(t, res, "port.{{ id }}", "port", "repeats the key", 2)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "port 4 rx 5\nport 3 rx 6\n"}})
	wantGate2Pass(t, res)
}

// Round 3, item 5: where the path places a variable at the key of a list
// above the bound node, it is judged against that key, not against a leaf
// of the same name in the bound node.
func TestGate2DynamicPathVarPlanWins(t *testing.T) {
	tmpl := `<group name="iface.{{ name }}.cfg2" yang="` + pvSys + `/iface/cfg2">
if {{ name }} mtu {{ mtu | to_int }}
</group>
`
	const g = "iface.{{ name }}.cfg2"
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "if Gi1 mtu 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "if Xx mtu 5\n"}})
	wantGroupFindingAt(t, res, g, "name", "Gi.*", 1)
}

// Round 3, nit: a value a record captured, nested below an entry of a
// parent's dynamic map, is located at the line that captured it.
func TestGate2DynamicPathVarNestedValueLine(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="iface.{{ name }}.stats">
  if {{ name }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  if Gi1 rx 99999\n"}})
	wantGroupFindingAt(t, res, "system", "rx", "out of range", 2)
}

// Round 4: one variable in several key segments fills each of those keys
// in the output, and is checked against each key leaf, each finding at
// the line that captured it.
func TestGate2DynamicPathVarOneVarSeveralKeys(t *testing.T) {
	for _, tc := range []struct {
		name, template, group string
	}{
		{"named otherwise", `<group name="la.{{ n }}.lb.{{ n }}.c" yang="` + pvSys + `/la/lb/c">
r {{ n }} x {{ x | to_int }}
</group>
`, "la.{{ n }}.lb.{{ n }}.c"},
		{"named as the keys", `<group name="la.{{ name }}.lb.{{ name }}.c" yang="` + pvSys + `/la/lb/c">
r {{ name }} x {{ x | to_int }}
</group>
`, "la.{{ name }}.lb.{{ name }}.c"},
		{"bound list's own key too", `<group name="la.{{ name }}.lb.{{ name }}" yang="` + pvSys + `/la/lb">
r {{ name }} x {{ x | to_int }}
</group>
`, "la.{{ name }}.lb.{{ name }}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, x := tc.template, " x 5"
			if strings.HasSuffix(tc.group, "}}") {
				// lb holds no x: capture only the key.
				tmpl, x = strings.Replace(tmpl, " x {{ x | to_int }}", "", 1), ""
			}
			res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "r A1" + x + "\n"}})
			wantGroupFindingAt(t, res, tc.group, "name", "B.*", 1)
			res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "r B1" + x + "\n"}})
			wantGroupFindingAt(t, res, tc.group, "name", "A.*", 1)
		})
	}
	// An ancestor's key and the bound list's own key (idx, uint8).
	tmpl := `<group name="iface.{{ name }}.sub.{{ name }}" yang="` + pvSys + `/iface/sub">
if {{ name }} v {{ v | to_int }}
</group>
`
	const g = "iface.{{ name }}.sub.{{ name }}"
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "if Gi1 v 5\n"}})
	wantGroupFindingAt(t, res, g, "idx", "Field 'idx'", 1)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "if 3 v 5\n"}})
	wantGroupFindingAt(t, res, g, "name", "Gi.*", 1)
}

// Round 5, item 1: with a string-captured key (no to_int), the record a
// bound child validates is a copy with the key read as its leaf's type;
// it still stands for the record in the output, so the parent's copy of
// the child's finding is dropped and the value reported once.
func TestGate2DynamicPathVarStringKeyOnce(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 99999\n  port 4 rx 6\n"}})
	wantOnlyFindingAt(t, res, "port.{{ id }}", "rx", "out of range", 2)
}

// Round 5, items 2 and 3: a bound child's own dynamic map is checked under
// the group's name (not its results key), and its findings stand for the
// parent's record, so the parent's copy is dropped: one finding, at the
// repeating entry's line.
func TestGate2DynamicPathVarOwnMapUnderParent(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 03 rx 5\n  port 3 rx 6\n"}})
	wantOnlyFindingAt(t, res, "port.{{ id }}", "port", "repeats the key", 3)
	uniq := strings.ReplaceAll(tmpl, "port.{{ id }}\" yang=\""+pvSys+"/port", "uport.{{ id }}\" yang=\""+pvSys+"/uport")
	res = gate2(t, fixture{template: uniq, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 5\n"}})
	wantOnlyFindingAt(t, res, "uport.{{ id }}", "uport", "repeats the unique", 3)
}

// #732: two dynamic-path gaps left after #713.

// cntSchema has a list with min-elements and max-elements, and a list
// keyed by id with no limits.
const cntSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } leaf rx { type int16; } }
  }
}
`

// ports is n sample lines "port <i> rx 5", each prefixed with indent.
func ports(indent string, n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(indent + "port " + string(rune('0'+i)) + " rx 5\n")
	}
	return b.String()
}

// 1. min-elements and max-elements are checked on a group's own dynamic
// map: one finding, from the group, at no line (a count is held by no
// one line).
func TestGate2DynamicPathVarOwnMapCount(t *testing.T) {
	for _, tc := range []struct {
		name, template, group, prefix, indent string
	}{
		{"top", `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, "mport.{{ id }}", "", ""},
		{"top **", `<group name="mport.{{ id }}**" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, "mport.{{ id }}**", "", ""},
		{"top, string key", `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id }} rx {{ rx | to_int }}
</group>
`, "mport.{{ id }}", "", ""},
		{"top, renamed key", `<group name="mport.{{ pid }}" yang="` + pvSys + `/mport">
port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
`, "mport.{{ pid }}", "", ""},
		{"under a bound parent", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "mport.{{ id }}", "host r1\n", "  "},
		{"under a bound parent, **", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="mport.{{ id }}**" yang="` + pvSys + `/mport">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "mport.{{ id }}**", "host r1\n", "  "},
		{"under a bound parent, renamed key", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="mport.{{ pid }}" yang="` + pvSys + `/mport">
  port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "mport.{{ pid }}", "host r1\n", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range []int{2, 3} {
				res := gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": tc.prefix + ports(tc.indent, n)}})
				wantGate2Pass(t, res)
			}
			res := gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": tc.prefix + ports(tc.indent, 4)}})
			wantOnlyFindingAt(t, res, tc.group, "mport", "more than max-elements 3", 0)
			res = gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": tc.prefix + ports(tc.indent, 1)}})
			wantOnlyFindingAt(t, res, tc.group, "mport", "fewer than min-elements 2", 0)
		})
	}
}

// 2. Under a bound parent, a child whose path variable is the bound
// list's key under another name (port.{{ pid }}, port keyed by id) makes
// port's entries, as a same-named one does: the parent reads its map as
// the list's entries, so no false "Field '3' not defined" or "List key
// 'id' is missing", and a bad key or value is still reported.
func TestGate2DynamicPathVarRenamedKeyUnderParent(t *testing.T) {
	for _, tc := range []struct {
		name, template, group string
	}{
		{"renamed", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ pid }}" yang="` + pvSys + `/port">
  port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "port.{{ pid }}"},
		{"renamed, **", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ pid }}**" yang="` + pvSys + `/port">
  port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "port.{{ pid }}**"},
		{"renamed, string key", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ pid }}" yang="` + pvSys + `/port">
  port {{ pid }} rx {{ rx | to_int }}
</group>
</group>
`, "port.{{ pid }}"},
		{"same-named", `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "port.{{ id }}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 6\n"}})
			wantGate2Pass(t, res)
			// A bad key: the child's finding, at the line that captured it.
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
			wantOnlyFindingAt(t, res, tc.group, "id", "Field 'id' value is out of range", 3)
			noNotDefined(t, res, "300")
			// A bad value.
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 99999\n"}})
			wantOnlyFindingAt(t, res, tc.group, "rx", "Field 'rx' value is out of range", 2)
			noNotDefined(t, res, "3")
		})
	}
	// Repeated keys and unique under another name, as for a same-named
	// variable (TestGate2DynamicPathVarOwnMapUnderParent).
	rep := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ pid }}" yang="` + pvSys + `/port">
  port {{ pid }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: rep, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 03 rx 5\n  port 3 rx 6\n"}})
	wantOnlyFindingAt(t, res, "port.{{ pid }}", "port", "repeats the key", 3)
	uniq := strings.ReplaceAll(rep, "port.{{ pid }}\" yang=\""+pvSys+"/port", "uport.{{ pid }}\" yang=\""+pvSys+"/uport")
	res = gate2(t, fixture{template: uniq, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 5\n"}})
	wantOnlyFindingAt(t, res, "uport.{{ pid }}", "uport", "repeats the unique", 3)
	res = gate2(t, fixture{template: uniq, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 6\n  port 5 rx 7\n"}})
	wantOnlyFindingAt(t, res, "uport.{{ pid }}", "uport", "max-elements", 0)
}

// 2. A renamed key variable whose value the output also holds as a field
// of the entry (here a sibling group saved pid in the dict the "**"
// record merges into): the entry is still the list's entry, keyed by the
// map key, and pid, a field port doesn't define, is reported.
func TestGate2DynamicPathVarRenamedKeyAlsoAField(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}**">
  seed {{ id | to_int }} {{ pid | to_int }}
</group>
<group name="port.{{ pid }}**" yang="` + pvSys + `/port">
  port {{ pid | to_int }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  seed 3 3\n  port 3 rx 5\n"}})
	wantGroupFinding(t, res, "system", "Field 'pid' not defined")
	noNotDefined(t, res, "3")
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "List key 'id' is missing") {
			t.Fatalf("want no missing-key finding, got:\n%s", describe(res.Failures))
		}
	}
}

// 1. Too few entries in a group's own dynamic map is an error only when
// the map can hold the whole list: when another group of the template
// binds the same list, it may save the other entries elsewhere, and the
// finding is a warning that says so. Too many is an error either way.
func TestGate2DynamicPathVarOwnMapCountSplit(t *testing.T) {
	tmpl := `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="more.{{ id }}" yang="` + pvSys + `/mport">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: cntSchema, samples: map[string]string{"a": "port 1 rx 5\nmore 2 rx 5\n"}})
	wantOnlyFindingAt(t, res, "mport.{{ id }}", "mport", "fewer than min-elements 2; group 'more.{{ id }}' binds this list too", 0)
	if !strings.Contains(groupFailures(res, "mport.{{ id }}")[0].Message, "warning") {
		t.Fatalf("want a warning, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: tmpl, schema: cntSchema, samples: map[string]string{"a": ports("", 4) + "more 5 rx 5\nmore 6 rx 5\n"}})
	wantOnlyFindingAt(t, res, "mport.{{ id }}", "mport", "more than max-elements 3", 0)
}

// Review F1: the map is counted as the output holds it, once every group
// has saved: two bound groups that save into the same map make one list
// instance, whose entries are counted together. Too few is then an error
// (the other group binding the list saves into this map, not elsewhere).
func TestGate2DynamicPathVarOwnMapCountShared(t *testing.T) {
	for _, tc := range []struct {
		name, template, group string
	}{
		{"two top groups", `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, "mport.{{ id }}"},
		{"second **", `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="mport.{{ id }}**" yang="` + pvSys + `/mport">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, ""},
		{"next to a bound system", `<group name="system" yang="` + pvSys + `">
host {{ name }}
</group>
<group name="system.mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="system.mport.{{ id }}" yang="` + pvSys + `/mport">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := ""
			if strings.Contains(tc.template, "host {{ name }}") {
				prefix = "host r1\n"
			}
			res := gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": prefix + "more 2 rx 5\nport 1 rx 5\n"}})
			// system's lists are counted once the later top groups have
			// saved into them (#741).
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": prefix + "more 2 rx 5\nport 1 rx 5\nport 3 rx 5\nmore 4 rx 5\n"}})
			wantFindingMsg(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
			res = gate2(t, fixture{template: tc.template, schema: cntSchema, samples: map[string]string{"a": prefix + "port 1 rx 5\n"}})
			wantFindingMsg(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "min-elements") && !strings.Contains(f.Message, "validation error") {
					t.Fatalf("want an error, got:\n%s", describe(res.Failures))
				}
			}
		})
	}
}

// Review nit: the count names the map's key in the output.
func TestGate2DynamicPathVarOwnMapCountNamesOutputKey(t *testing.T) {
	tmpl := `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="more.{{ id }}" yang="` + pvSys + `/mport">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: cntSchema, samples: map[string]string{"a": "port 1 rx 5\nport 2 rx 5\nmore 3 rx 5\n"}})
	wantOnlyFindingAt(t, res, "more.{{ id }}", "more", "Field 'more' has 1 entry, fewer than min-elements 2; group 'mport.{{ id }}' binds this list too", 0)
}

// Review F2: a bound group with no lines of its own whose path holds the
// key under another name (port.{{ pid }}, pid from <vars>), whose records
// an unbound child saves: the parent reads the map as port's entries, as
// for the same-named port.{{ id }}.
func TestGate2DynamicPathVarRenamedKeyLinelessChild(t *testing.T) {
	for _, v := range []string{"pid", "id"} {
		t.Run(v, func(t *testing.T) {
			tmpl := `<vars>
` + v + ` = "VAL"
</vars>
<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ ` + v + ` }}" yang="` + pvSys + `/port">
<group name="stats">
  stats {{ rx | to_int }}
</group>
</group>
</group>
`
			res := gate2(t, fixture{template: strings.Replace(tmpl, "VAL", "3", 1), schema: pvSchema, samples: map[string]string{"a": "host r1\n  stats 5\n"}})
			noNotDefined(t, res, "3")
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "List key 'id' is missing") {
					t.Fatalf("want no missing-key finding, got:\n%s", describe(res.Failures))
				}
			}
			res = gate2(t, fixture{template: strings.Replace(tmpl, "VAL", "300", 1), schema: pvSchema, samples: map[string]string{"a": "host r1\n  stats 5\n"}})
			wantFindingMsg(t, res, "Field 'id' value is out of range")
			noNotDefined(t, res, "300")
		})
	}
}
