package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #710: a bound group with no lines of its own, whose path doesn't end in
// "**", has the map its child groups save at its path validated, without
// what a bound child group validates itself. Its errors have no sample
// line (input/line 0): the group has no record of its own.

const linelessTop = `<group name="system.limits" yang="dm:system/limits">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>`

func TestYANGLinelessGroup(t *testing.T) {
	t.Run("top", func(t *testing.T) {
		wantDeepErrors(t, linelessTop, one("  b 99999\n"), "system.limits b Field 'b' value is out of range @:0")
	})
	t.Run("nested, the key names the group", func(t *testing.T) {
		wantDeepErrors(t, `<group name="system">
<group name="limits" yang="dm:system/limits">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, one("  b 99999\n"), "limits[0] b Field 'b' value is out of range @:0")
	})
	t.Run("bound child checks its own values", func(t *testing.T) {
		wantDeepErrors(t, `<group name="system" yang="dm:system">
<group name="limits">
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
<group name="lim*">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>
</group>`, one("  b 99999\n  lim 1 99999\n"),
			"inner[0] b Field 'b' value is out of range @Default_Input:1",
			"system v Field 'v' value is out of range in item 0 @:0")
	})
	t.Run("a nested lineless group's map is its own", func(t *testing.T) {
		wantDeepErrors(t, `<group name="system" yang="dm:system">
<group name="limits" yang="dm:system/limits">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, one("  b 99999\n"), "limits[0] b Field 'b' value is out of range @:0")
	})
	t.Run("untouched", func(t *testing.T) {
		wantDeepErrors(t, `<group name="system" yang="dm:system">
hostname {{ name }}
</group>
`+linelessTop, one("hostname r1\n"))
	})
	t.Run("what was there before is not checked again", func(t *testing.T) {
		// The first group puts mtu 99999 at system.limits, which it
		// reports; the lineless group checks only what its child adds.
		wantDeepErrors(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
</group>
`+linelessTop, one("mtu 99999\n  b 5\n"), "system.limits mtu Field 'mtu' value is out of range in item 0 @Default_Input:1")
	})
	t.Run("two inputs", func(t *testing.T) {
		wantDeepErrors(t, linelessTop, gottp.Inputs{"In1": "  b 5\n", "In2": "  b 99999\n"}, "system.limits b Field 'b' value is out of range @:0")
	})
	t.Run("per_template, the second input's value", func(t *testing.T) {
		// In2's run turns inner into a list, so it checks the whole
		// list: the container error, and b in item 1.
		wantDeepErrors(t, `<template results="per_template">`+linelessTop+`</template>`, gottp.Inputs{"In1": "  b 5\n", "In2": "  b 99999\n"},
			"system.limits b Field 'b' value is out of range in item 1 @:0",
			"system.limits inner Field 'inner' is a container, which holds one instance, but its value is a list of 2 entries @:0")
	})
}

// wantDeepErrors wants exactly these errors, "key field message
// @input:line", sorted, from validating against deepMod.
func wantDeepErrors(t *testing.T, tpl string, inputs gottp.Inputs, want ...string) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"dm": deepMod}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("%s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("errors:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
