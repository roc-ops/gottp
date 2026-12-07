package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #713: a variable used only as a dynamic segment of a bound group's path
// ({{ k }}) becomes a key in the path, not a field of the output, so it is
// not validated as a field of the group's records (no false "Field 'k' not
// defined"). A path variable that is a key of the list node the group binds
// is still checked against the key leaf's type, and a variable that the
// output also holds as a field is still checked there.

// pvSchema has a container with a leaf named after no path variable, a
// list keyed by id, and a container with a leaf k.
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

// wantFinding wants a failure whose message holds msg.
func wantFinding(t *testing.T, res *parser.Gate2Result, msg string) {
	t.Helper()
	if res.Passed {
		t.Fatalf("want a failure mentioning %q, gate 2 passed", msg)
	}
	for _, f := range res.Failures {
		if strings.Contains(f.Message, msg) {
			return
		}
	}
	t.Fatalf("want a failure mentioning %q, got:\n%s", msg, describe(res.Failures))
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
			// A bound parent holds the dynamic key as a field it doesn't
			// define, which it reports: only the child's check is looked at.
			res := gate2(t, fixture{template: tc.template, schema: pvSchema, samples: map[string]string{"a": host + "port 3 rx 5\n"}})
			if host == "" {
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
	res := gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "seed 30000\nseed 99999\nkeyed a 5\n"}})
	wantGroupFinding(t, res, group, "Field 'k' value is out of range")
	res = gate2(t, fixture{template: tmpl, schema: pvSchema, samples: map[string]string{"a": "seed 7\nkeyed a 5\n"}})
	wantGroupClean(t, res, group)
	// The same group bound to limits, which has no leaf k: the output's k
	// is not defined there, and that is reported.
	lim := strings.Replace(tmpl, pvSys+"/keyed", pvSys+"/limits", 1)
	res = gate2(t, fixture{template: lim, schema: pvSchema, samples: map[string]string{"a": "seed 7\nkeyed a 5\n"}})
	wantGroupFinding(t, res, group, "Field 'k' not defined")
}
