package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #709: a '_' segment in a group's path can leave a "_" key in the output
// (Python TTP 0.10.1 makes it where the segment before the '_' didn't
// exist yet: "system._" gives {"system": {"_": {}, ...}}, "system._*"
// gives "_": [], "system._**" "_": {}, and "a._.b" gives "_": {"b": {}}).
// Wherever such a key is in a bound group's data and the schema doesn't
// define '_' there, gate 2 reports it the same way for every form: one
// yang-warning about field '_', whose message says it comes from the '_'
// segment of the group's path.

// nullSchema has a container with a nested container.
const nullSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits {
      leaf b { type int16; }
      container inner { leaf b { type int16; } }
    }
  }
}
`

// nullDefinedSchema is nullSchema with a container named '_' in system
// and in limits.
var nullDefinedSchema = strings.Replace(strings.Replace(nullSchema,
	"leaf name { type string; }", "leaf name { type string; }\n    container _ { leaf x { type string; } }", 1),
	"leaf b { type int16; }\n      container inner", "leaf b { type int16; }\n      container _ { container inner { } }\n      container inner", 1)

const nullSys = shapeMod + ":system"

// nullTop is a top group bound to system whose path is path.
func nullTop(path string) string {
	return `<group name="` + path + `" yang="` + nullSys + `">
host {{ name }}
</group>
`
}

// nullChild is a group bound to system with a child group whose path is
// path, bound to childYANG when that isn't "".
func nullChild(path, childYANG string) string {
	attr := ""
	if childYANG != "" {
		attr = ` yang="` + childYANG + `"`
	}
	return `<group name="system" yang="` + nullSys + `">
host {{ name }}
<group name="` + path + `"` + attr + `>
  b {{ b | to_int }}
</group>
</group>
`
}

// wantNullKey wants exactly one finding, a yang-warning about field '_'
// at path, naming group and its path's '_' segment, at sample line line
// (0: any).
func wantNullKey(t *testing.T, res *parser.Gate2Result, path, group string, line int) {
	t.Helper()
	ws := wantGate2Fail(t, res, parser.RuleYANGWarning)
	if len(res.Failures) != 1 || len(ws) != 1 {
		t.Fatalf("want one yang-warning, got:\n%s", describe(res.Failures))
	}
	v := ws[0].Validation
	if v == nil || v.Path != path || v.Field != "_" {
		t.Fatalf("want the warning about field '_' at %s, got:\n%s", path, describe(res.Failures))
	}
	want := "Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group '" + group + "'"
	if !strings.HasPrefix(v.Message, want) || !strings.Contains(v.Message, "change the group's path") {
		t.Errorf("want a message starting %q that says to change the path, got %q", want, v.Message)
	}
	if line > 0 && v.Line != line {
		t.Errorf("want the warning at line %d, got line %d", line, v.Line)
	}
}

func TestGate2NullKeyTopGroup(t *testing.T) {
	msgs := map[string]string{}
	for _, path := range []string{"system._", "system._*", "system._**"} {
		t.Run(path, func(t *testing.T) {
			res := gate2(t, fixture{template: nullTop(path), schema: nullSchema, samples: map[string]string{"a": "host r1\n"}})
			wantNullKey(t, res, nullSys, path, 1)
			msgs[path] = strings.ReplaceAll(res.Failures[0].Validation.Message, path, "P")
		})
	}
	// The three forms are reported the same way.
	if msgs["system._"] != msgs["system._*"] || msgs["system._"] != msgs["system._**"] {
		t.Errorf("want one message for the three forms, got %q", msgs)
	}
}

// Several records merge into the one dict; its '_' key is reported once.
func TestGate2NullKeyTopGroupRecords(t *testing.T) {
	for _, path := range []string{"system._", "system._*", "system._**"} {
		t.Run(path, func(t *testing.T) {
			tmpl := strings.Replace(nullTop(path), "host {{ name }}", "host {{ name | _start_ }}", 1)
			res := gate2(t, fixture{template: tmpl, schema: nullSchema, samples: map[string]string{"a": "host r1\nhost r2\n"}})
			wantNullKey(t, res, nullSys, path, 1)
		})
	}
}

func TestGate2NullKeyChildGroup(t *testing.T) {
	lim := nullSys + "/limits"
	for _, tc := range []struct{ name, path, yang string }{
		{"end", "limits._", ""},
		{"end, bound", "limits._", lim},
		{"end **", "limits._**", ""},
		// A '_' in the middle leaves "_": {"inner": {}} in limits.
		{"middle", "limits._.inner", ""},
		{"middle, bound", "limits._.inner", lim + "/inner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample := "host r1\n  b 5\n"
			res := gate2(t, fixture{template: nullChild(tc.path, tc.yang), schema: nullSchema, samples: map[string]string{"a": sample}})
			wantNullKey(t, res, lim, tc.path, 0)
		})
	}
}

// No '_' key in the output, nothing reported: a path without a '_'
// segment, a leading '_', and a '_' after a segment that existed already.
func TestGate2NullKeyNotInOutput(t *testing.T) {
	for _, tc := range []struct{ name, template, sample string }{
		{"no '_' segment", nullTop("system"), "host r1\n"},
		{"top '_'", `<group name="_" yang="` + nullSys + `">
host {{ name }}
</group>
`, "host r1\n"},
		{"leading '_' in a child", nullChild("_.limits", ""), "host r1\n  b 5\n"},
		{"after an existing segment", nullTop("system") + `<group name="system._" yang="` + nullSys + `">
domain {{ name }}
</group>
`, "host r1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: nullSchema, samples: map[string]string{"a": tc.sample}})
			if !res.Passed {
				t.Fatalf("want pass, got:\n%s", describe(res.Failures))
			}
		})
	}
}

// A schema that defines '_' where the key is: nothing reported.
func TestGate2NullKeyDefinedBySchema(t *testing.T) {
	for _, tc := range []struct{ name, template, sample string }{
		{"system._", nullTop("system._"), "host r1\n"},
		{"system._*", nullTop("system._*"), "host r1\n"},
		{"system._**", nullTop("system._**"), "host r1\n"},
		{"child middle", nullChild("limits._.inner", ""), "host r1\n  b 5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: nullDefinedSchema, samples: map[string]string{"a": tc.sample}})
			if !res.Passed {
				t.Fatalf("want pass, got:\n%s", describe(res.Failures))
			}
		})
	}
}

// A '_' in the middle of a top group's path puts the key above the node
// the group binds ("system._.limits" bound to system/limits leaves
// "_": {"limits": {}} in system), where gate 2 checks nothing, as for any
// other key there: not reported.
func TestGate2NullKeyAboveTheBinding(t *testing.T) {
	tmpl := `<group name="system._.limits" yang="` + nullSys + `/limits">
  b {{ b | to_int }}
</group>
`
	if res := gate2(t, fixture{template: tmpl, schema: nullSchema, samples: map[string]string{"a": "  b 5\n"}}); !res.Passed {
		t.Fatalf("want pass, got:\n%s", describe(res.Failures))
	}
}
