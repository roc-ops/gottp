package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #737, #736: gate 2's dedup never drops a copy about another value than
// the finding it keeps, and which group reports a value doesn't depend on
// whether source maps are on.

// dedupFindings is the findings ("E|W key field message @input:line"),
// sorted, of validating input against mods, with source maps on or off.
func dedupFindings(t *testing.T, mods map[string]string, tpl, input string, sourceMap bool) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(one(input), nil, &gottp.ParseOptions{EnableSourceMap: sourceMap, YANGModules: &gottp.YANGModules{Modules: mods}})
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
	return got
}

// wantDedup wants exactly on with source maps on, and exactly on with
// every line dropped ("@:0") with them off: the same groups report the
// same findings in both modes.
func wantDedup(t *testing.T, mods map[string]string, tpl, input string, on ...string) {
	t.Helper()
	sort.Strings(on)
	var off []string
	for _, w := range on {
		off = append(off, w[:strings.LastIndex(w, "@")]+"@:0")
	}
	sort.Strings(off)
	for _, m := range []struct {
		sm   bool
		want []string
	}{{true, on}, {false, off}} {
		got := dedupFindings(t, mods, tpl, input, m.sm)
		if strings.Join(got, "\n") != strings.Join(m.want, "\n") {
			t.Errorf("source maps %v, findings:\n  %s\nwant:\n  %s", m.sm, strings.Join(got, "\n  "), strings.Join(m.want, "\n  "))
		}
	}
}

// #737: the {{id}}** group checks p1's mtu as 99999999998 (line 1); the
// lineless p1** group's '_' child then sets it to 99999999999 (line 2),
// which the output holds. The output's value is named at its line; the
// {{id}}** check's finding about 99999999998, which the output no longer
// holds, is re-judged on 99999999999 and so is that finding's copy
// (#762). (p1 is the entry's key: #740 dropped the false "List key 'id'
// is missing" this test used to expect.)
func TestYANGDedupChangedValueNamed(t *testing.T) {
	wantDedup(t, map[string]string{"pm": blameMod}, `<group name="system.port.{{id}}**" yang="pm:system/port">
port {{ id }} {{ name }} {{ mtu | to_int }}
</group>
<group name="system.port.p1**" yang="pm:system/port">
<group name="_">
 mtu {{ mtu | to_int }}
</group>
</group>
`, "port p1 n1 99999999998\n mtu 99999999999\nport p2 n2 6\n",
		"E system.port.p1** mtu Field 'mtu' value is out of range @Default_Input:2")
}

// #736: the group that reports a value is the same with source maps on
// and off.
func TestYANGDedupSameGroupBothModes(t *testing.T) {
	am := map[string]string{"am": afterMod}
	f1 := `<group name="/system.limits**" yang="am:system/limits">
  p {{ p | to_int }}
</group>
<group name="/system.limits._">
  q {{ p | to_int }}
</group>`
	t.Run("system.limits with inner** and a /system.limits.inner** sibling", func(t *testing.T) {
		wantDedup(t, map[string]string{"dm": deepMod}, `<group name="system.limits" yang="dm:system/limits">
mtu {{ mtu | to_int }}
<group name="inner**" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
<group name="/system.limits.inner**" yang="dm:system/limits/inner">
  bb {{ b | to_int }}
</group>
</group>`, "mtu 5\n  b 99999\n  bb 30000\n", "E inner**[0] "+bOut+" @Default_Input:2")
	})
	t.Run("f1", func(t *testing.T) {
		wantDedup(t, am, `<group name="system" yang="am:system">
name {{ name }}
`+f1+`
</group>`, "name r1\nx\n  p 5\ny\n  q 99999\n", "E /system.limits**[0] p Field 'p' value is out of range @Default_Input:5")
	})
	t.Run("f1 inside wrap", func(t *testing.T) {
		wantDedup(t, am, `<group name="system" yang="am:system">
name {{ name }}
<group name="wrap">
`+f1+`
</group>
</group>`, "name r1\nx\n  p 5\ny\n  q 99999\n", "E /system.limits**[0] p Field 'p' value is out of range @Default_Input:5")
	})
}
