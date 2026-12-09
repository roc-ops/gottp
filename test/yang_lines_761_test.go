package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #761: a repeated key (or unique) warning is at the line that captured
// the whole repeated tuple when one line holds all of it, and at no line
// otherwise; never at the repeating record's first line when that line
// captured none of it (the one line rule, #733).

const rep761 = "1 of 2 records repeat the key"

func TestYANGRepeatedKeyLine761(t *testing.T) {
	two := `<group name="system.limits.two*" yang="km:system/limits/two">
v {{ v | to_int | _start_ }}
`
	twoMsg := "W system.limits.two*  " + rep761 + " (a c) of an earlier record (first: item 1 repeats item 0, a=3, c=1); if the records are entries of one list instance, YANG requires them to differ"
	limMsg := "W system.limits.lim*  " + rep761 + " (id) of an earlier record (first: item 1 repeats item 0, id=3); if the records are entries of one list instance, YANG requires them to differ"
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		// The issue's repro: a is captured at line 4, c is a set(): no
		// one line holds the tuple (not line 3, which captured neither).
		{"one key captured, one set", two + `a {{ a | to_int }}
 {{ c | set(1) }}
</group>`, "v 1\na 3\nv 2\na 3\n", []string{twoMsg + " @:0"}},
		{"the whole tuple on a later line", two + `ac {{ a | to_int }} {{ c | to_int }}
</group>`, "v 1\nac 3 1\nv 2\nac 3 1\n", []string{twoMsg + " @Default_Input:4"}},
		{"the tuple from two lines", two + `a {{ a | to_int }}
c {{ c | to_int }}
</group>`, "v 1\na 3\nc 1\nv 2\na 3\nc 1\n", []string{twoMsg + " @:0"}},
		{"a single key on its own line", `<group name="system.limits.lim*" yang="km:system/limits/lim">
v {{ v | to_int | _start_ }}
id {{ id | to_int }}
</group>`, "v 1\nid 3\nv 2\nid 3\n", []string{limMsg + " @Default_Input:4"}},
		{"a single key on the record's first line", `<group name="system.limits.lim*" yang="km:system/limits/lim">
id {{ id | to_int }}
v {{ v | to_int }}
</group>`, "id 3\nv 1\nid 3\nv 2\n", []string{limMsg + " @Default_Input:3"}},
		{"unique on a later line", `<group name="system.limits.ul*" yang="am:system/limits/ul">
id {{ id | to_int | _start_ }}
v {{ v | to_int }}
</group>`, "id 1\nv 3\nid 2\nv 3\n", []string{"W system.limits.ul*  1 of 2 records repeat the unique (v) of an earlier record (first: item 1 repeats item 0, v=3); if the records are entries of one list instance, YANG requires them to differ @Default_Input:4"}},
		{"different keys: no warning", two + `ac {{ a | to_int }} {{ c | to_int }}
</group>`, "v 1\nac 3 1\nv 2\nac 3 2\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mods := km747()
			if strings.Contains(tc.tpl, "am:") {
				mods = am747()
			}
			want747(t, tc.tpl, one(tc.in), mods, tc.want...)
		})
	}

	group := `<group name="system.limits.lim*" yang="km:system/limits/lim">
v {{ v | to_int | _start_ }}
id {{ id | to_int }}
</group>`
	t.Run("per_input", func(t *testing.T) {
		want747(t, group, gottp.Inputs{"In1": "v 1\nid 3\nv 2\nid 3\n", "In2": "v 1\nid 4\nv 2\nid 5\n"}, km747(),
			limMsg+" @In1:4")
	})
	t.Run("per_template", func(t *testing.T) {
		// Two inputs' records in one list: In2's repeats In1's key, at
		// In2's line that captured it.
		got := tv747Findings(t, `<template results="per_template">`+group+`</template>`,
			gottp.Inputs{"In1": "v 1\nid 3\n", "In2": "v 2\nid 3\n"}, km747(), true)
		found := false
		for _, f := range got {
			if strings.Contains(f, "repeat the key (id)") {
				found = true
				if !strings.HasSuffix(f, "@In2:2") {
					t.Errorf("want the warning at In2:2, got %s", f)
				}
			}
		}
		if !found {
			t.Errorf("no repeated-key warning: %v", got)
		}
	})
	t.Run("two groups' entries in the output", func(t *testing.T) {
		// The after-save check of the output's list: at the line that
		// captured the repeating entry's key.
		want747(t, `<group name="system.limits.lim*" yang="km:system/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim*" yang="km:system/limits/lim">
lb {{ v | to_int | _start_ }}
lid {{ id | to_int }}
</group>`, one("la 1 5\nlb 6\nlid 1\n"), km747(),
			"W system.limits.lim*  1 of 2 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:3")
	})
}

// #762 (1): only the value the output holds is judged. A record check's
// finding about a value a later save replaced is dropped when the held
// value is valid; an invalid held value is still reported, once, at the
// line that captured it.
func TestYANGReplacedValue762(t *testing.T) {
	bound := `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
`
	unbound := bound + `<group name="system.limits._">
bx {{ b | to_int }}
</group>`
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		{"replaced by a valid value", unbound, "b 99999\nbx 5\n", nil},
		{"replaced by another bad value", unbound, "b 99999\nbx 88888\n", []string{"E system.limits b " + afterOut + " @Default_Input:2"}},
		{"replaced by a value of another type", bound + `<group name="system.limits._">
bx {{ b }}
</group>`, "b 99999\nbx abc\n", []string{"E system.limits b Field 'b' has invalid type string, expected int16 @Default_Input:2"}},
		{"a valid value replaced by a bad one", unbound, "b 5\nbx 99999\n", []string{"E system.limits b " + afterOut + " @Default_Input:2"}},
		{"replaced by a template value", bound + `<group name="system.limits._">
bx {{ x | let("b", 77777) }}
</group>`, "b 99999\nbx 5\n", []string{
			"E system.limits b " + afterOut + tv747Note + " @:0",
			"W system.limits x Field 'x' not defined in YANG schema @Default_Input:2"}},
		{"replaced by a macro's valid value", `<macro>
def m(d):
    d["b"] = 5
    return d
</macro>
` + bound + `<group name="system.limits._" macro="m">
bx {{ x }}
</group>`, "b 99999\nbx 1\n", []string{"W system.limits x Field 'x' not defined in YANG schema @Default_Input:2"}},
		{"replaced by a bound group: its own check", bound + `<group name="system.limits._" yang="am:system/limits">
bx {{ b | to_int }}
</group>`, "b 99999\nbx 88888\n", []string{"E system.limits._ b " + afterOut + " in item 0 @Default_Input:2"}},
		{"a bound group's valid value", bound + `<group name="system.limits._" yang="am:system/limits">
bx {{ b | to_int }}
</group>`, "b 99999\nbx 5\n", nil},
		{"a parent's check of its child's value", `<group name="system" yang="am:system">
n {{ name }}
<group name="limits">
b {{ b | to_int }}
</group>
</group>
<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "n x\nb 99999\nbx 5\n", nil},
		{"not replaced: still reported", unbound, "b 99999\n", []string{"E system.limits b " + afterOut + " in item 0 @Default_Input:1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want747(t, tc.tpl, one(tc.in), am747(), tc.want...)
		})
	}
	t.Run("per_input", func(t *testing.T) {
		// In1's value is replaced with a valid one; In2's is not.
		want747(t, unbound, gottp.Inputs{"In1": "b 99999\nbx 5\n", "In2": "b 99999\n"}, am747(),
			"E system.limits b "+afterOut+" in item 0 @In2:1")
	})
	t.Run("per_template", func(t *testing.T) {
		got := tv747Findings(t, `<template results="per_template">`+unbound+`</template>`,
			gottp.Inputs{"In1": "b 99999\nbx 5\n", "In2": "b 88888\n"}, am747(), true)
		for _, f := range got {
			if strings.Contains(f, "Field 'b'") && !strings.HasSuffix(f, "@In2:1") {
				t.Errorf("a finding about a value the output doesn't hold: %s", f)
			}
		}
		if !strings.Contains(strings.Join(got, "\n"), afterOut+" in item 0 @In2:1") {
			t.Errorf("In2's bad value went unreported: %v", got)
		}
	})
	t.Run("a ** merge keeps the first value", func(t *testing.T) {
		// "**" doesn't replace mtu: the first record's 99999 is held,
		// and reported.
		want747(t, `<group name="system.limits**" yang="am:system/limits">
b {{ b | to_int | _start_ }}
m {{ mtu | to_int }}
</group>`, one("b 1\nm 99999\nb 2\nm 5\n"), am747(), "E system.limits** mtu "+mtuOut+" @Default_Input:2")
	})
}

// #762 (2), (3): a value of the wrong type gets its type finding only,
// never also a range, length or pattern finding that judges it as if it
// were of the type.
func TestYANGWrongTypeOnly762(t *testing.T) {
	lim := `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
`
	typeOf := func(kind string) string {
		return "E system.limits mtu Field 'mtu' has invalid type " + kind + " in item 0, expected int16"
	}
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		{"set(True)", lim + ` {{ mtu | set(True) }}
</group>`, "b 5\n", []string{typeOf("bool") + tv747Note + " @:0"}},
		{"default() on a matched line, a string captured", lim + `mtu {{ mtu | default(99999) }}
</group>`, "b 5\nmtu abc\n", []string{typeOf("string") + " @Default_Input:2"}},
		{"a captured string", lim + `mtu {{ mtu }}
</group>`, "b 5\nmtu abc\n", []string{typeOf("string") + " @Default_Input:2"}},
		// Controls: values of the type are still judged by range and
		// pattern.
		{"an int out of range", lim + `mtu {{ mtu | to_int }}
</group>`, "b 5\nmtu 99999\n", []string{"E system.limits mtu " + mtuOut + " in item 0 @Default_Input:2"}},
		{"default() out of range when its line didn't match", lim + `mtu {{ mtu | default(99999) }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"a string against a pattern", lim + `s {{ s }}
</group>`, "b 5\ns A1\n", []string{"E system.limits s Field 's' value \"A1\" does not match pattern '[a-z]+' in item 0 @Default_Input:2"}},
		{"valid", lim + `mtu {{ mtu | to_int }}
</group>`, "b 5\nmtu 1500\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want747(t, tc.tpl, one(tc.in), am747(), tc.want...)
		})
	}
	t.Run("a string against a length", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="km:system/limits">
b {{ b | to_int }}
s {{ s }}
</group>`, one("b 5\ns toolong\n"), km747(), "E system.limits s Field 's' length is out of range in item 0 @Default_Input:2")
	})
	t.Run("an int where a string with a length is expected", func(t *testing.T) {
		// Not a string: its type finding, and no length finding.
		got := tv747Findings(t, `<group name="system.limits" yang="km:system/limits">
b {{ b | to_int }}
s {{ s | to_int }}
</group>`, one("b 5\ns 12345\n"), km747(), true)
		for _, f := range got {
			if strings.Contains(f, "length") {
				t.Errorf("a length finding about a value of another type: %s", f)
			}
		}
	})
}

// Judging the held values and locating repeated tuples are linear in the
// records.
func TestYANGReplacedValueScalesLinearly762(t *testing.T) {
	run := func(n int) time.Duration {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "id %d\nb 99999\nbx 5\nv %d\n", i, i%250)
		}
		ct, err := gottp.CompileTemplate(`<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._">
bx {{ b | to_int }}
</group>
<group name="system.limits.ul*" yang="am:system/limits/ul">
id {{ id | to_int | _start_ }}
v {{ v | to_int }}
</group>`)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := ct.ParseWithValidation(gottp.Inputs{"a": b.String()}, nil, &gottp.ParseOptions{
			EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: am747()}}); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	run(200) // warm up
	small, large := run(1000), run(8000)
	if large > 24*small+50*time.Millisecond {
		t.Errorf("8x the records took %v against %v: not linear", large, small)
	}
}
