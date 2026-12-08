package parser_test

import (
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #714: a bad value a bound group and its bound child both check is
// reported once, by the nearest bound group; a child group without a
// name= is named by its parent's name and "(unnamed)", with its <group>
// tag's template line.
func TestGate2BoundChildReportedOnce(t *testing.T) {
	for _, tc := range []struct {
		name, template, sample, group string
		line, templateLine            int
	}{
		{"group with lines", `<group name="system.limits" yang="` + llSys + `/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="` + llSys + `/limits/inner">
  b {{ b | to_int }}
</group>
</group>
`, "mtu 5\n  b 99999\n", "inner", 2, 3},
		{"unnamed child, lineless top", `<group name="system.limits" yang="` + llSys + `/limits">
<group yang="` + llSys + `/limits">
mtu {{ mtu | to_int }}
</group>
</group>
`, "mtu 99999\n", "system.limits (unnamed)", 1, 2},
		// #727 review F2: each unnamed sibling has a label of its own,
		// so the second's finding has its own <group> tag's line.
		{"second of two unnamed children", `<group name="system.limits" yang="` + llSys + `/limits">
<group yang="` + llSys + `/limits">
mtu {{ mtu | to_int }}
</group>
<group yang="` + llSys + `/limits">
mtux {{ mtu | to_int }}
</group>
</group>
`, "mtux 99999\n", "system.limits (unnamed 2)", 1, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: linelessSchema, samples: map[string]string{"a": tc.sample}})
			errs := wantGate2Fail(t, res, parser.RuleYANGError)
			if len(errs) != 1 || len(res.Failures) != 1 {
				t.Fatalf("want one yang-error, got:\n%s", describe(res.Failures))
			}
			f := errs[0]
			if f.Validation.Group != tc.group || len(f.Lines) != 1 || f.Lines[0] != tc.line || f.TemplateLine != tc.templateLine {
				t.Errorf("got group %q lines %v template line %d, want %q [%d] %d:\n%s", f.Validation.Group, f.Lines, f.TemplateLine, tc.group, tc.line, tc.templateLine, describe(res.Failures))
			}
		})
	}
}
