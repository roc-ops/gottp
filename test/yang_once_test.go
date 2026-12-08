package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #714: a bad value a bound group and a bound child group (or any two
// bound groups) both check is reported once, by the nearest bound group,
// and an unnamed child group's findings are under a readable key. A
// finding is dropped only when another check at the same schema node
// found the same thing about the same value.

// otherMod binds a container "inner" whose leaf b is an int8, so a child
// bound to it checks b against another node than dm's inner.
const otherMod = `module om {
  yang-version 1.1;
  namespace "urn:om";
  prefix om;
  container inner { config false; leaf b { type int8; } }
}
`

// wantOnce wants exactly these findings ("E|W key field message
// @input:line"), sorted, from validating against deepMod and otherMod.
func wantOnce(t *testing.T, tpl string, inputs gottp.Inputs, want ...string) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"dm": deepMod, "om": otherMod}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("E %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
		for _, e := range vr.Warnings {
			got = append(got, fmt.Sprintf("W %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const bOut = "b Field 'b' value is out of range"

func TestYANGBoundChildReportedOnce(t *testing.T) {
	t.Run("group with lines, bound child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n"), "E inner[0] "+bOut+" @Default_Input:2")
	})
	t.Run("list child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="lim*" yang="dm:system/limits/lim">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, one("mtu 5\n  lim 1 99999\n"), "E lim*[0] v Field 'v' value is out of range @Default_Input:2")
	})
	t.Run("** child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner**" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n"), "E inner**[0] "+bOut+" @Default_Input:2")
	})
	t.Run("_ child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner._" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n"),
			// The record merged into the map at inner is not that map
			// (#727 review F1): the parent's finding is kept too.
			"E inner._[0] "+bOut+" @Default_Input:2",
			"E system.limits "+bOut+" in item 0 @Default_Input:2",
			"W system.limits _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'inner._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1")
	})
	t.Run("two parent records", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits*" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\nmtu 6\n  b 99998\n"),
			"E inner[0] "+bOut+" @Default_Input:2",
			"E inner[1] "+bOut+" @Default_Input:4",
			"E system.limits*  Container 'limits' is a list of 2 entries in the results at 'system.limits' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0")
	})
	t.Run("nested bound children", func(t *testing.T) {
		wantOnce(t, `<group name="system" yang="dm:system">
name {{ name }}
<group name="limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, one("name r1\nmtu 5\n  b 99999\n"), "E inner[0] "+bOut+" @Default_Input:3")
	})
	t.Run("unbound group between", func(t *testing.T) {
		wantOnce(t, `<group name="system" yang="dm:system">
name {{ name }}
<group name="limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, one("name r1\nmtu 5\n  b 99999\n"), "E inner[0] "+bOut+" @Default_Input:3")
	})
	t.Run("each group's own bad value", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 99999\n  b 99999\n"),
			"E inner[0] "+bOut+" @Default_Input:2",
			"E system.limits mtu Field 'mtu' value is out of range in item 0 @Default_Input:1")
	})
	t.Run("child bound to another node", func(t *testing.T) {
		// dm's inner/b is an int16, om's inner/b an int8: each check
		// judges b against its own node, so both report it.
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="om:inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n"),
			"E inner[0] "+bOut+" @Default_Input:2",
			// The parent's copy is at the line that captured the value
			// (#733 round 4), not the parent record's.
			"E system.limits "+bOut+" in item 0 @Default_Input:2")
	})
	t.Run("child bound to another node, bad for it only", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner" yang="om:inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 300\n"), "E inner[0] "+bOut+" @Default_Input:2")
	})
}

func TestYANGUnnamedChildReportedOnce(t *testing.T) {
	t.Run("under a lineless top", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
<group yang="dm:system/limits">
mtu {{ mtu | to_int }}
</group>
</group>`, one("mtu 99999\n"), "E system.limits (unnamed)[0] mtu Field 'mtu' value is out of range @Default_Input:1")
	})
	t.Run("under a nested group with lines", func(t *testing.T) {
		wantOnce(t, `<group name="system" yang="dm:system">
name {{ name }}
<group name="limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group yang="dm:system/limits">
  m {{ mtu | to_int }}
</group>
</group>
</group>`, one("name r1\nmtu 5\n  m 99999\n"),
			"E limits (unnamed)[0] mtu Field 'mtu' value is out of range @Default_Input:3",
			"E system limits Field 'limits' is a container, which holds one instance, but its value is a list of 2 entries in item 0 @Default_Input:1")
	})
}

// #727 review F1: a "_" record merged into a map is not that map: a
// finding about another record's equal value is kept. The parent's copy
// is at the line that wrote the value its map holds (#733 review L1).
func TestYANGUnderscoreRecordsKeptApart(t *testing.T) {
	t.Run("two records of one _ child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner._" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n  b 99999\n"),
			"E inner._[0] "+bOut+" in item 0 @Default_Input:2",
			"E inner._[0] "+bOut+" in item 1 @Default_Input:3",
			"E system.limits "+bOut+" in item 0 @Default_Input:3",
			"W system.limits _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'inner._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1")
	})
	t.Run("two _ siblings", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner._" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
<group name="inner._" yang="dm:system/limits/inner">
  bb {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  b 99999\n  bb 99999\n"),
			"E inner._[0] "+bOut+" @Default_Input:2",
			"E inner._[0] "+bOut+" @Default_Input:3",
			"E system.limits "+bOut+" in item 0 @Default_Input:3",
			"W system.limits _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'inner._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1")
	})
	t.Run("parent's value overwritten by an equal one", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="_" yang="dm:system/limits">
  m {{ mtu | to_int }}
</group>
</group>`, one("mtu 99999\n  m 99999\n"),
			"E _[0] mtu Field 'mtu' value is out of range @Default_Input:2",
			"E system.limits mtu Field 'mtu' value is out of range in item 0 @Default_Input:2")
	})
}

// #727 review F2: two unnamed siblings have a label each.
func TestYANGUnnamedSiblingsLabelled(t *testing.T) {
	wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
<group yang="dm:system/limits">
mtu {{ mtu | to_int }}
</group>
<group yang="dm:system/limits">
mtux {{ mtu | to_int }}
</group>
</group>`, one("mtux 99999\n"), "E system.limits (unnamed 2)[0] mtu Field 'mtu' value is out of range @Default_Input:1")
}

// #727 round 2, N1: a "**" view's copy of a value its own record didn't
// set (the merge kept an earlier value) has no line of its own, and never
// wins over the copy of the check whose record set it.
func TestYANGMergeViewKeepsRealLine(t *testing.T) {
	t.Run("d07 parent's value kept by a ** child", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="/system.limits**" yang="dm:system/limits">
  m {{ mtu | to_int }}
</group>
</group>`, one("mtu 99999\n  m 5\n"), "E system.limits mtu Field 'mtu' value is out of range in item 0 @Default_Input:1")
	})
	t.Run("d07 with the parent unbound: the parent's line", func(t *testing.T) {
		// Only the view checks mtu, which its record didn't set (it
		// matched m 5): the finding is at the line that set the value the
		// output holds, the unbound parent's (#717), not line 2.
		wantOnce(t, `<group name="system.limits">
mtu {{ mtu | to_int }}
<group name="/system.limits**" yang="dm:system/limits">
  m {{ mtu | to_int }}
</group>
</group>`, one("mtu 99999\n  m 5\n"), "E /system.limits**[0] mtu Field 'mtu' value is out of range @Default_Input:1")
	})
	siblings := `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner**" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
%s
</group>`
	second := `<group name="/system.limits.inner**" yang="dm:system/limits/inner">
  bb {{ b | to_int }}
</group>`
	t.Run("d04 two ** siblings", func(t *testing.T) {
		wantOnce(t, fmt.Sprintf(siblings, second), one("mtu 5\n  b 99999\n  bb 30000\n"), "E inner**[0] "+bOut+" @Default_Input:2")
	})
	t.Run("d06 second sibling in an unbound group", func(t *testing.T) {
		wantOnce(t, fmt.Sprintf(siblings, `<group name="wrap">
`+second+`
</group>`), one("mtu 5\n  b 99999\n  bb 30000\n"), "E inner**[0] "+bOut+" @Default_Input:2")
	})
}

// #727 round 3, M1: a key another group put in a "**" map after this
// group's first merge isn't this group's: its view's copy has no line and
// never wins over the copy of the group that set it.
func TestYANGMergeViewOtherGroupsKey(t *testing.T) {
	t.Run("r4 two ** siblings, the first by an outside path", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="/system.limits.inner**" yang="dm:system/limits/inner">
  a {{ a | to_int }}
</group>
<group name="inner**" yang="dm:system/limits/inner">
  bb {{ b | to_int }}
</group>
</group>`, one("mtu 5\n  a 1\n  bb 99999\n"), "E inner**[0] "+bOut+" @Default_Input:3")
	})
	t.Run("r1 a ** child's view, the parent's later record", func(t *testing.T) {
		wantOnce(t, `<group name="system.limits**" yang="dm:system/limits">
s {{ s | _start_ }}
mtu {{ mtu | to_int }}
<group name="/system.limits**" yang="dm:system/limits">
  x {{ x }}
</group>
</group>`, one("s 1\n  x 1\ns 2\nmtu 99999\n"),
			"E system.limits** mtu Field 'mtu' value is out of range in item 0 @Default_Input:4",
			"W /system.limits**[0] x Field 'x' not defined in YANG schema @Default_Input:2",
			// The child's key, at the line that set it (#733 review), the
			// child's copy's line: one is kept.
			"W system.limits** s Field 's' not defined in YANG schema @Default_Input:1")
	})
}
