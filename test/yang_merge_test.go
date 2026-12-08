package test

import (
	"fmt"
	"slices"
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
// macro) is not located at a later record whose value the merge dropped
// (#706 review, B1), nor at its own record, whose lines didn't capture it:
// no line, and the template set it (#747).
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
			wantMergeErrors(t, tc.tpl, one("hostname r1\nmtu 5\n"), "system** mtu Field 'mtu' value is out of range"+tv747Note+" @:0")
		})
	}
	t.Run("default", func(t *testing.T) {
		wantMergeErrors(t, `<group name="system**" yang="mm:system" default="99999">
hostname {{ name | _start_ }}
mtuz {{ mtu | to_int }}
mtu {{ mtu | to_int | _start_ }}
</group>`, one("hostname r1\nmtu 5\n"),
			"system** mtu Field 'mtu' has invalid type string, expected int16"+tv747Note+" @:0",
			"system** mtu Field 'mtu' value is out of range"+tv747Note+" @:0")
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
		"system** mtu Field 'mtu' value is out of range in item 1 @In2:2")
}

// A nested "**" group under a "**" group: a value the second parent
// record's child put there is located at the child's line that set it
// (#733 review; before, at that parent record), and a value the merge
// dropped isn't reported.
func TestYANGMergeNestedUnderMerge(t *testing.T) {
	nested := `<group name="system**" yang="mm:system">
hostname {{ name | _start_ }}
<group name="load**">
  load {{ pct | to_int | _start_ }}
</group>
</group>`
	wantMergeErrors(t, nested, one("hostname r1\nhostname r2\n  load 600\n"), "system** pct Field 'pct' value is out of range @Default_Input:3")
	wantMergeErrors(t, nested, one("hostname r1\n  load 500\n  load 5\nhostname r2\n  load 6\n"), "system** pct Field 'pct' value is out of range @Default_Input:2")
	wantMergeErrors(t, nested, one("hostname r1\n  load 5\n  load 500\nhostname r2\n  load 600\n"))
}

const deepMod = `module dm {
  yang-version 1.1;
  namespace "urn:dm";
  prefix dm;
  container system {
    config false;
    leaf name { type string; }
    container limits {
      leaf mtu { type int16; }
      container inner { leaf a { type int16; } leaf b { type int16; } }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
    }
  }
}
`

// deepErrors is mergeErrors against deepMod; it also reports whether
// every validation result is valid.
func deepErrors(t *testing.T, tpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"dm": deepMod}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			out = append(out, fmt.Sprintf("%s %s %s", k, e.Field, e.Message))
		}
	}
	sort.Strings(out)
	return out
}

// wantDeepError wants an out-of-range error for field b, the bad value in
// the output, at least once (a deep change re-checks the whole value the
// map held, so it may be reported twice).
func wantDeepError(t *testing.T, tpl string, inputs gottp.Inputs) {
	t.Helper()
	got := deepErrors(t, tpl, inputs)
	for _, e := range got {
		if strings.Contains(e, " b Field 'b' value is out of range") {
			return
		}
	}
	t.Errorf("want b's out-of-range error, got:\n  %s", strings.Join(got, "\n  "))
}

// A value the map held that this run changes deep inside (a child group
// saving two levels down, or appending to a list there) is checked again,
// all of it (#706 re-review, B3).
func TestYANGMergeDeepChangeChecked(t *testing.T) {
	e1 := `<template results="per_template">
<group name="system**" yang="dm:system">
hostname {{ name | _start_ }}
<group name="limits.inner**">
  a {{ a | to_int | _start_ }}
  b {{ b | to_int | _start_ }}
</group>
</group>
</template>`
	t.Run("E1 per_template, child two levels down", func(t *testing.T) {
		wantDeepError(t, e1, gottp.Inputs{"In1": "hostname r1\n  a 5\n", "In2": "hostname r1\n  b 99999\n"})
	})
	e3 := `<group name="system**" yang="dm:system">
hostname {{ name | _start_ }}
<group name="limits.inner**">
  a {{ a | to_int | _start_ }}
</group>
</group>
<group name="system**" yang="dm:system">
host2 {{ name | _start_ }}
<group name="limits.inner**">
  b {{ b | to_int | _start_ }}
</group>
</group>`
	t.Run("E3 second bound group's child two levels down", func(t *testing.T) {
		wantDeepError(t, e3, one("hostname r1\n  a 5\nhost2 r1\n  b 99999\n"))
	})
	t.Run("E3r the same, lines swapped", func(t *testing.T) {
		wantDeepError(t, e3, one("host2 r1\n  b 99999\nhostname r1\n  a 5\n"))
	})
	t.Run("E5 per_template, append to a list two levels down", func(t *testing.T) {
		got := deepErrors(t, `<template results="per_template">
<group name="system**" yang="dm:system">
hostname {{ name | _start_ }}
<group name="limits.lim*">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>
</template>`, gottp.Inputs{"In1": "hostname r1\n  lim 1 5\n", "In2": "hostname r1\n  lim 2 99999\n"})
		if !slices.ContainsFunc(got, func(e string) bool { return strings.Contains(e, " v Field 'v' value is out of range") }) {
			t.Errorf("want v's out-of-range error, got:\n  %s", strings.Join(got, "\n  "))
		}
	})
}

// N2: a bound group with no lines of its own, whose child group saves
// into the map at its path, has that map checked.
func TestYANGMergeBoundGroupWithoutLines(t *testing.T) {
	wantDeepError(t, `<group name="system**" yang="dm:system">
hostname {{ name | _start_ }}
<group name="limits.inner**">
  a {{ a | to_int | _start_ }}
</group>
</group>
<group name="system.limits**" yang="dm:system/limits">
<group name="inner**">
  b {{ b | to_int | _start_ }}
</group>
</group>`, one("hostname r1\n  a 5\n  b 99999\n"))
}
