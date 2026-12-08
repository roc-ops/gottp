package parser_test

import (
	"strings"
	"testing"
)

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
			if prefix == "" {
				wantGate2Pass(t, res)
			} else {
				// system's own check runs before the later top groups
				// save mport, and reports it missing, as on base: not
				// this check's finding.
				wantGroupClean(t, res, "system.mport.{{ id }}")
			}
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

// Review F4: entries an unbound group adds to a bound group's map are in
// the output, and counted.
func TestGate2DynamicPathVarOwnMapCountUnboundAdds(t *testing.T) {
	tmpl := `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
<group name="mport.{{ id }}">
more {{ id | to_int }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: cntSchema, samples: map[string]string{"a": "port 1 rx 5\nport 2 rx 5\nmore 3 rx 5\nmore 4 rx 5\n"}})
	wantGroupFindingAt(t, res, "mport.{{ id }}", "mport", "Field 'mport' has 4 entries, more than max-elements 3", 0)
	// The bound group with a child (a tree parse).
	tree := `<group name="mport.{{ id }}" yang="` + pvSys + `/mport">
port {{ id | to_int }}
<group name="st">
  rx {{ v | to_int }}
</group>
</group>
<group name="mport.{{ id }}">
more {{ id | to_int }}
</group>
`
	res = gate2(t, fixture{template: tree, schema: cntTreeSchema, samples: map[string]string{"a": "port 1\n  rx 5\nport 2\n  rx 5\nmore 3\nmore 4\n"}})
	wantGroupFindingAt(t, res, "mport.{{ id }}", "mport", "Field 'mport' has 4 entries, more than max-elements 3", 0)
}

// cntTreeSchema is cntSchema with a container st in mport.
var cntTreeSchema = strings.Replace(cntSchema, "leaf rx { type int16; } }", "leaf rx { type int16; } container st { leaf v { type int16; } } }", 1)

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
