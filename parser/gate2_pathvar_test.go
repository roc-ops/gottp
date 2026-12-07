package parser_test

import (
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
      list sub { key idx; leaf idx { type uint8; } leaf v { type int16; } }
    }
    list pport { key "sib:id"; leaf id { type uint8; } leaf rx { type int16; } }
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

// The parent's finding about an entry of a child's dynamic map is at the
// line the bad key or value came from, the child record's, never the
// parent record's line (which doesn't hold it); with no such line, it
// has none.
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
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
			wantGroupFindingAt(t, res, "system", "id", "out of range", 3)
			res = gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 99999\n  port 4 rx 6\n"}})
			wantGroupFindingAt(t, res, "system", "rx", "out of range", 2)
		})
	}
}

// Under a "**" child, the entry is the merge's dict, no record's own: the
// parent's finding about its key is at the line the record that made the
// entry captured it, and one about another value has no line.
func TestGate2DynamicPathVarParentFindingLineMerged(t *testing.T) {
	tmpl := `<group name="system" yang="` + pvSys + `">
host {{ name }}
<group name="port.{{ id }}**" yang="` + pvSys + `/port">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 300 rx 6\n"}})
	wantGroupFindingAt(t, res, "system", "id", "out of range", 3)
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "host r1\n  port 3 rx 5\n  port 4 rx 99999\n"}})
	wantGroupFindingAt(t, res, "system", "rx", "out of range", 0)
}
