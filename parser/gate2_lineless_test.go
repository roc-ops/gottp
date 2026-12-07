package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #710: a group bound to YANG with no lines of its own, only child groups,
// has the values its child groups save under its path checked, as a "**"
// path's already is (#706): a wrong value fails gate 2, naming the path,
// each value is reported once, and an untouched path gives no false
// "missing" error.

// linelessSchema has a container with a nested container, a list, and a
// list with a container in each entry, and a container with a mandatory
// leaf.
const linelessSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    container limits {
      leaf mtu { type int16; }
      container inner { leaf a { type int16; } leaf b { type int16; } }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
    }
    list port { key id; leaf id { type uint8; } container stats { leaf rx { type int16; } } }
  }
  container guard {
    config false;
    leaf req { type string; mandatory true; }
    container inner { leaf b { type int16; } }
  }
}
`

const llSys = shapeMod + ":system"

// linelessLimits is #710's example: the top group has no lines, its
// child group saves under its path.
const linelessLimits = `<group name="system.limits" yang="` + llSys + `/limits">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
`

// linelessNested has a lineless group inside a lineless group.
const linelessNested = `<group name="system" yang="` + llSys + `">
<group name="limits">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
</group>
`

// linelessNestedBound is linelessNested with the middle group bound too:
// it checks b, and the top group doesn't again.
var linelessNestedBound = strings.Replace(linelessNested, `<group name="limits">`, `<group name="limits" yang="`+llSys+`/limits">`, 1)

// linelessList has a child group whose records form a list.
const linelessList = `<group name="system.limits" yang="` + llSys + `/limits">
<group name="lim*">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>
`

// linelessListNode binds the lineless group to a list node.
const linelessListNode = `<group name="system.port" yang="` + llSys + `/port">
<group name="stats">
  rx {{ rx | to_int }}
</group>
</group>
`

// linelessBoundChild has a bound child group, which checks b itself.
const linelessBoundChild = `<group name="system.limits" yang="` + llSys + `/limits">
<group name="inner" yang="` + llSys + `/limits/inner">
  b {{ b | to_int }}
</group>
<group name="lim*">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>
`

// linelessUntouched has a lineless group bound to a container with a
// mandatory leaf, beside a group that matches.
const linelessUntouched = `<group name="system" yang="` + llSys + `">
host {{ name }}
</group>
<group name="guard" yang="` + shapeMod + `:guard">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
`

func TestGate2LinelessGroupPasses(t *testing.T) {
	for _, tc := range []struct{ name, template, sample string }{
		{"example", linelessLimits, "  b 5\n"},
		{"nested", linelessNested, "  b 5\n"},
		{"nested bound", linelessNestedBound, "  b 5\n"},
		{"list", linelessList, "  lim 1 5\n  lim 2 6\n"},
		{"bound child", linelessBoundChild, "  b 5\n  lim 1 6\n"},
		// The lineless group's children match nothing: its mandatory
		// leaf isn't reported missing.
		{"untouched", linelessUntouched, "host r1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: linelessSchema, samples: map[string]string{"a": tc.sample}})
			if !res.Passed {
				t.Fatalf("want pass, got:\n%s", describe(res.Failures))
			}
		})
	}
}

func TestGate2LinelessGroupBadValueFails(t *testing.T) {
	for _, tc := range []struct {
		name, template, sample, path, field, msg string
	}{
		{"example range", linelessLimits, "  b 99999\n", llSys + "/limits/inner", "b", "out of range"},
		{"example type", linelessLimits, "  b abc\n", llSys + "/limits/inner", "b", "expected int16"},
		{"nested", linelessNested, "  b 99999\n", llSys + "/limits/inner", "b", "out of range"},
		{"nested bound", linelessNestedBound, "  b 99999\n", llSys + "/limits/inner", "b", "out of range"},
		{"list entry", linelessList, "  lim 1 5\n  lim 2 99999\n", llSys + "/limits/lim", "v", "out of range in item 1"},
		// The child group matched twice without "*": a list where the
		// schema has a container.
		{"list for container", linelessLimits, "  b 5\n  b 6\n", llSys + "/limits", "inner", "is a container, which holds one instance, but its value is a list of 2 entries"},
		{"bound child", linelessBoundChild, "  b 99999\n", llSys + "/limits/inner", "b", "out of range"},
		{"beside a bound child", linelessBoundChild, "  b 5\n  lim 1 99999\n", llSys + "/limits/lim", "v", "out of range"},
		// Touched, the group's container is checked whole.
		{"touched, mandatory missing", linelessUntouched, "host r1\n  b 5\n", shapeMod + ":guard", "req", "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.template, schema: linelessSchema, samples: map[string]string{"a": tc.sample}})
			wantYANGError(t, res, tc.path, tc.field, tc.msg)
			// Each value is reported once: by the nearest bound group. A
			// string where an int is expected gives the validator's usual
			// pair, type and range.
			want := 1
			if strings.Contains(tc.msg, "expected int16") {
				want = 2
			}
			if errs := wantGate2Fail(t, res, parser.RuleYANGError); len(errs) != want {
				t.Errorf("want %d yang-errors, got:\n%s", want, describe(res.Failures))
			}
		})
	}
}

// A lineless group bound to a list node: its child groups' values are
// checked in the list entry its path holds. The entry has no key (no group
// saves one), which YANG warns about, as for an entry a group with lines
// saves without its key.
func TestGate2LinelessGroupListNode(t *testing.T) {
	res := gate2(t, fixture{template: linelessListNode, schema: linelessSchema, samples: map[string]string{"a": "  rx 5\n"}})
	if ws := wantGate2Fail(t, res, parser.RuleYANGWarning); len(ws) != 1 || len(res.Failures) != 1 || ws[0].Validation.Field != "id" {
		t.Fatalf("want only the missing key's warning, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: linelessListNode, schema: linelessSchema, samples: map[string]string{"a": "  rx 99999\n"}})
	wantYANGError(t, res, llSys+"/port/stats", "rx", "out of range")
	if errs := wantGate2Fail(t, res, parser.RuleYANGError); len(errs) != 1 {
		t.Errorf("want one yang-error, got:\n%s", describe(res.Failures))
	}
}
