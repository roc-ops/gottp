package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #704: a "**" path is validated by the map its records merged into, as
// saved, without what the map held before the group's first record merged
// into it: what another group, or another input's run of the group, put
// there is checked by that run, once. Each value is located at the record
// that put it there (its own line, for a value no match captured).

const mergeMod = `module mm {
  yang-version 1.1;
  namespace "urn:mm";
  prefix mm;
  container system {
    config false;
    leaf name { type string; }
    leaf mtu { type int16; }
    leaf other { type uint8; }
    container limits { leaf mtu { type int16; } }
    container load { leaf pct { type uint8 { range "0..100"; } } }
  }
}
`

// mergeErrors parses with source maps on and describes every validation
// error as "key field message @input:line", sorted.
func mergeErrors(t *testing.T, tpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"mm": mergeMod}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			out = append(out, fmt.Sprintf("%s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
	}
	sort.Strings(out)
	return out
}

func wantMergeErrors(t *testing.T, tpl string, inputs gottp.Inputs, want ...string) {
	t.Helper()
	got := mergeErrors(t, tpl, inputs)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("errors:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func one(s string) gottp.Inputs { return gottp.Inputs{"Default_Input": s} }

const mergeSys = `<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
mtu {{ mtu | to_int | _start_ }}
other {{ other | to_int | _start_ }}
</group>`

// A value the first record got without a match (let, set, default=, a
// macro) is located at that record, not at a later record whose value the
// merge dropped (#706 review, B1).
func TestYANGMergeLocatesValuesWithoutAMatch(t *testing.T) {
	for _, tc := range []struct{ name, tpl string }{
		{"let", `<group name="system**" yang="mm:system">
hostname {{ name | _start_ | let("mtu", 99999) }}
mtu {{ mtu | to_int | _start_ }}
</group>`},
		{"set", `<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
 {{ mtu | set(99999) }}
mtu {{ mtu | to_int | _start_ }}
</group>`},
		{"macro", `<macro>
def m(data):
    if data.get("name"):
        data["mtu"] = 99999
    return data
</macro>
<group name="system**" yang="mm:system" macro="m">
hostname {{ name | _start_ }}
mtu {{ mtu | to_int | _start_ }}
</group>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantMergeErrors(t, tc.tpl, one("hostname r1\nmtu 5\n"), "system** mtu Field 'mtu' value is out of range @Default_Input:1")
		})
	}
	t.Run("default", func(t *testing.T) {
		wantMergeErrors(t, `<group name="system**" yang="mm:system" default="99999">
hostname {{ name | _start_ }}
mtuz {{ mtu | to_int }}
mtu {{ mtu | to_int | _start_ }}
</group>`, one("hostname r1\nmtu 5\n"),
			"system** mtu Field 'mtu' has invalid type string, expected int16 @Default_Input:1",
			"system** mtu Field 'mtu' value is out of range @Default_Input:1")
	})
	// A value a later record put there is located at that record.
	wantMergeErrors(t, mergeSys, one("hostname r1\nmtu 5\nmtu 7\nother 999\n"), "system** other Field 'other' value is out of range @Default_Input:4")
}

// What the map held before the group's first record merged into it is not
// checked again: another input's run of the group (results per_template)
// or another group checked it, and a value dropped there isn't reported
// (#706 review, B2 and call 3).
func TestYANGMergeChecksEachValueOnce(t *testing.T) {
	perTemplate := `<template results="per_template">` + mergeSys + `</template>`
	wantMergeErrors(t, perTemplate, gottp.Inputs{"In1": "hostname r1\nmtu 99999\n", "In2": "hostname r1\nmtu 5\n"},
		"system** mtu Field 'mtu' value is out of range @In1:2")
	wantMergeErrors(t, perTemplate, gottp.Inputs{"In1": "hostname r1\nmtu 5\n", "In2": "mtu 99999\nother 999\n"},
		"system** other Field 'other' value is out of range @In2:2")

	// A second bound group merging into the map checks only what it put
	// there, whichever group comes first in the template.
	first := `<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
mtu {{ mtu | to_int | _start_ }}
</group>
`
	second := `<group name="system**" yang="mm:system">
other {{ other | to_int }}
mtu2 {{ mtu | to_int }}
</group>
`
	in := one("hostname r1\nmtu 99999\nother 999\nmtu2 7\n")
	wantMergeErrors(t, first+second, in,
		"system** mtu Field 'mtu' value is out of range @Default_Input:2",
		"system** other Field 'other' value is out of range @Default_Input:3")
	wantMergeErrors(t, second+first, one("other 999\nmtu2 99999\nhostname r1\nmtu 7\n"),
		"system** mtu Field 'mtu' value is out of range @Default_Input:2",
		"system** other Field 'other' value is out of range @Default_Input:1")

	// A value the map held that the group's child group changes (here a
	// container made a list by the second input) is checked again.
	wantMergeErrors(t, `<template results="per_template">
<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
<group name="limits">
  limit {{ mtu | to_int }}
</group>
</group>
</template>`, gottp.Inputs{"In1": "hostname r1\n  limit 5\n", "In2": "hostname r1\n  limit 99999\n"},
		"system** limits Field 'limits' is a container, which holds one instance, but its value is a list of 2 entries @In2:1",
		"system** mtu Field 'mtu' value is out of range in item 1 @In2:1")
}

// A nested "**" group under a "**" group: a value the second parent
// record's child put there is located at that parent record (as before
// #704), and a value the merge dropped isn't reported.
func TestYANGMergeNestedUnderMerge(t *testing.T) {
	nested := `<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
<group name="load**">
  load {{ pct | to_int | _start_ }}
</group>
</group>`
	wantMergeErrors(t, nested, one("hostname r1\nhostname r2\n  load 600\n"), "system** pct Field 'pct' value is out of range @Default_Input:2")
	wantMergeErrors(t, nested, one("hostname r1\n  load 500\n  load 5\nhostname r2\n  load 6\n"), "system** pct Field 'pct' value is out of range @Default_Input:1")
	wantMergeErrors(t, nested, one("hostname r1\n  load 5\n  load 500\nhostname r2\n  load 600\n"))
}
