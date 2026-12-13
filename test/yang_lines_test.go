package test

import (
	"fmt"
	"regexp"
	"sort"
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
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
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

// #747: a finding about a value the template made, not one captured from
// the input (set(), let, default=, default(), a group macro's field), has
// no line and says the template set the value: no line's text produced
// it. A value captured from a line keeps that line.

const tv747Note = " (value set by the template, not captured by this record's lines)"

// tv747Mod is afterMod with a when condition and a mandatory leaf.
const tv747Mod = `module wm {
  yang-version 1.1;
  namespace "urn:wm";
  prefix wm;
  container system {
    config false;
    container limits {
      leaf mode { type string; }
      leaf mtu { when "../mode = 'jumbo'"; type int16; }
      leaf req { type string; mandatory true; }
      leaf kind { type enumeration { enum a; enum b; } }
    }
  }
}
`

// tv747Findings is every finding ("E|W key field message @input:line"),
// sorted, from validating inputs against the modules.
func tv747Findings(t *testing.T, tpl string, inputs gottp.Inputs, mods map[string]string, sm bool) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: sm, YANGModules: &gottp.YANGModules{Modules: mods}})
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

var tv747At = regexp.MustCompile(` @[^ ]*:\d+$`)

// want747 wants exactly these findings with source maps on; with them
// off, the same findings with no line and no note (only source maps tell
// where a value came from).
func want747(t *testing.T, tpl string, inputs gottp.Inputs, mods map[string]string, want ...string) {
	t.Helper()
	want = append([]string(nil), want...)
	sort.Strings(want)
	if got := tv747Findings(t, tpl, inputs, mods, true); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("source maps on, findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	off := make([]string, len(want))
	for i, w := range want {
		off[i] = tv747At.ReplaceAllString(strings.Replace(w, tv747Note, "", 1), " @:0")
	}
	sort.Strings(off)
	if got := tv747Findings(t, tpl, inputs, mods, false); strings.Join(got, "\n") != strings.Join(off, "\n") {
		t.Errorf("source maps off, findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(off, "\n  "))
	}
}

func am747() map[string]string { return map[string]string{"am": afterMod} }

func TestYANGTemplateValueHasNoLine(t *testing.T) {
	const lim = `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
`
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		{"unconditional set, range", lim + ` {{ mtu | set(99999) }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"conditional set, range", lim + `mtu big {{ mtu | set(99999) }}
</group>`, "b 5\nmtu big\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"let", `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int | let("mtu", 99999) }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"default= on the group", `<group name="system.limits" yang="am:system/limits" default="99999">
b {{ b | to_int }}
mtu {{ mtu }}
</group>`, "b 5\n", []string{
			"E system.limits mtu Field 'mtu' has invalid type string in item 0, expected int16" + tv747Note + " @:0"}},
		{"default()", lim + `mtu {{ mtu | default(99999) }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"type", lim + ` {{ mtu | set("abc") }}
</group>`, "b 5\n", []string{
			"E system.limits mtu Field 'mtu' has invalid type string in item 0, expected int16" + tv747Note + " @:0"}},
		{"pattern", lim + ` {{ s | set("A1") }}
</group>`, "b 5\n", []string{"E system.limits s Field 's' value \"A1\" does not match pattern '[a-z]+' in item 0" + tv747Note + " @:0"}},
		{"a field not in the schema", lim + ` {{ zz | set(1) }}
</group>`, "b 5\n", []string{"W system.limits zz Field 'zz' not defined in YANG schema" + tv747Note + " @:0"}},
		{"a group macro's field", `<macro>
def m(d):
    d["mtu"] = 99999
    return d
</macro>
<group name="system.limits" yang="am:system/limits" macro="m">
b {{ b | to_int }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"a key type", `<group name="system.limits.lim*" yang="am:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(999) }}
</group>`, "v 5\n", []string{"E system.limits.lim* id Field 'id' value is out of range in item 0" + tv747Note + " @:0"}},
		{"a key disagreeing with a literal segment", `<group name="system.limits.lim.7" yang="am:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(8) }}
</group>`, "v 5\n", []string{"E system.limits.lim.7 id List key 'id' is '8', but the path segment '7' keys this entry in the output" + tv747Note + " @:0"}},
		{"a repeated key", `<group name="system.limits.lim*" yang="am:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(8) }}
</group>`, "v 5\nv 6\n", []string{"W system.limits.lim*  1 of 2 records repeat the key (id) of an earlier record (first: item 1 repeats item 0, id=8); if the records are entries of one list instance, YANG requires them to differ" + tv747Note + " @:0"}},
		{"a repeated unique value", `<group name="system.limits.ul*" yang="am:system/limits/ul">
id {{ id | to_int }}
 {{ v | set(3) }}
</group>`, "id 1\nid 2\n", []string{"W system.limits.ul*  1 of 2 records repeat the unique (v) of an earlier record (first: item 1 repeats item 0, v=3); if the records are entries of one list instance, YANG requires them to differ" + tv747Note + " @:0"}},
		{"a ** merge", `<group name="system.limits**" yang="am:system/limits">
b {{ b | to_int | _start_ }}
 {{ mtu | set(99999) }}
</group>`, "b 5\nb 6\n", []string{"E system.limits** mtu " + mtuOut + tv747Note + " @:0"}},
		{"a parent's check of a child's value", `<group name="system" yang="am:system">
n {{ name }}
<group name="limits">
b {{ b | to_int }}
 {{ mtu | set(99999) }}
</group>
</group>`, "n x\nb 5\n", []string{"E system mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want747(t, tc.tpl, one(tc.in), am747(), tc.want...)
		})
	}

	t.Run("per_template", func(t *testing.T) {
		want747(t, `<template results="per_template"><group name="system.limits**" yang="am:system/limits">
b {{ b | to_int | _start_ }}
 {{ mtu | set(99999) }}
</group></template>`, gottp.Inputs{"In1": "b 5\n", "In2": "b 6\n"}, am747(),
			"E system.limits** mtu "+mtuOut+tv747Note+" @:0")
	})
	t.Run("per_input", func(t *testing.T) {
		// Each input's record holds the value: one finding each, neither
		// at its record's line.
		want747(t, lim+` {{ mtu | set(99999) }}
</group>`, gottp.Inputs{"In1": "b 5\n", "In2": "b 6\n"}, am747(),
			"E system.limits mtu "+mtuOut+" in item 0"+tv747Note+" @:0",
			"E system.limits mtu "+mtuOut+" in item 0"+tv747Note+" @:0")
	})
	t.Run("enum", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="wm:system/limits">
req {{ req }}
 {{ kind | set("c") }}
</group>`, one("req x\n"), map[string]string{"wm": tv747Mod},
			"E system.limits kind Field 'kind' has invalid value \"c\" in item 0, expected one of a, b"+tv747Note+" @:0")
	})
	t.Run("when and mandatory", func(t *testing.T) {
		// A when condition false for a set() value: no line. A missing
		// mandatory leaf is about the record, not a value: its line.
		want747(t, `<group name="system.limits" yang="wm:system/limits">
mode {{ mode }}
 {{ mtu | set(1500) }}
</group>`, one("mode std\n"), map[string]string{"wm": tv747Mod},
			"E system.limits mtu Field 'mtu' is present, but its condition (when \"../mode = 'jumbo'\") is false in item 0"+tv747Note+" @:0",
			"E system.limits req Required field 'req' is missing in item 0 @Default_Input:1")
	})
}

// Values captured from a line keep it; a valid set() value is no finding.
func TestYANGTemplateValueCapturedKeepsLine(t *testing.T) {
	t.Run("captured beside a set()", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
mtu {{ mtu | to_int }}
 {{ p | set(5) }}
</group>`, one("b 5\nmtu 99999\n"), am747(), "E system.limits mtu "+mtuOut+" in item 0 @Default_Input:2")
	})
	t.Run("default() when the line matched", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
mtu {{ mtu | to_int | default(5) }}
</group>`, one("b 5\nmtu 99999\n"), am747(), "E system.limits mtu "+mtuOut+" in item 0 @Default_Input:2")
	})
	t.Run("a macro transforming a captured value", func(t *testing.T) {
		// Unchanged by #747: captured, so no template note; a line holds
		// another value, so no line (#733).
		want747(t, `<macro>
def big(v):
    return "99999"
</macro>
<group name="system.limits" yang="am:system/limits">
b {{ b | macro("big") | to_int }}
</group>`, one("b 5\n"), am747(), "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("a when condition true for a set() value", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="wm:system/limits">
mode {{ mode }}
 {{ mtu | set(1500) }}
 {{ req | set("x") }}
</group>`, one("mode jumbo\n"), map[string]string{"wm": tv747Mod})
	})
	t.Run("valid set() values", func(t *testing.T) {
		want747(t, `<group name="system.limits.lim*" yang="am:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(8) }}
</group>`, one("v 5\n"), am747())
	})
}

// Deciding which findings are the template's is linear in the findings
// and the records.
func TestYANGTemplateValueScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	run := func(n int) time.Duration {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "id %d\n", i%250)
		}
		start := time.Now()
		ct, err := gottp.CompileTemplate(`<group name="system.limits.ul*" yang="am:system/limits/ul">
id {{ id | to_int }}
 {{ v | set(99999) }}
</group>`)
		if err != nil {
			t.Fatal(err)
		}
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

// tv747KeyMod has a list keyed by two leaves, for path keys.
const tv747KeyMod = `module km {
  yang-version 1.1;
  namespace "urn:km";
  prefix km;
  container system {
    config false;
    container limits {
      leaf b { type int16; }
      leaf mtu { type int16; }
      leaf s { type string { length "1..3"; } }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
      list two { key "a c"; leaf a { type uint8; } leaf c { type uint8; } leaf v { type int16; } }
    }
  }
}
`

func km747() map[string]string { return map[string]string{"km": tv747KeyMod} }

// #747 review A1: a group macro that copies or renames a captured value
// doesn't make it the template's: a line captured it under another name.
// No line (a macro changed the field, #733), and no note.
func TestYANGTemplateValueMacroMovesCapture(t *testing.T) {
	group := `<group name="system.limits" yang="km:system/limits" macro="m">
b {{ b | to_int }}
q {{ q | to_int }}
</group>`
	t.Run("pop", func(t *testing.T) {
		want747(t, `<macro>
def m(d):
    d["mtu"] = d.pop("q")
    return d
</macro>
`+group, one("b 5\nq 99999\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0 @:0")
	})
	t.Run("copy", func(t *testing.T) {
		want747(t, `<macro>
def m(d):
    d["mtu"] = d["q"]
    return d
</macro>
`+group, one("b 5\nq 99999\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0 @:0",
			"W system.limits q Field 'q' not defined in YANG schema @Default_Input:2")
	})
	t.Run("a string renamed", func(t *testing.T) {
		want747(t, `<macro>
def m(d):
    d["s"] = d.pop("n")
    return d
</macro>
<group name="system.limits" yang="km:system/limits" macro="m">
b {{ b | to_int }}
n {{ n }}
</group>`, one("b 5\nn toolong\n"), km747(), "E system.limits s Field 's' length is out of range in item 0 @:0")
	})
}

// #747 review call 3: a path key is judged by its segment's variable: one
// no line of the record captured (set(), default() on a line that didn't
// match) has no line; a captured one keeps its line (#744).
func TestYANGTemplateValuePathKey(t *testing.T) {
	for _, tc := range []struct{ name, tpl, in, want string }{
		{"set()", `<group name="system.limits.lim.{{ id }}" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(999) }}
</group>`, "v 5\n", "E system.limits.lim.{{ id }} id Field 'id' value is out of range in item 0" + tv747Note + " @:0"},
		{"a renamed key", `<group name="system.limits.lim.{{ y }}" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ y | set(999) }}
</group>`, "v 5\n", "E system.limits.lim.{{ y }} id Field 'id' value is out of range in item 0" + tv747Note + " @:0"},
		{"one key of two", `<group name="system.limits.two.{{ a }}.{{ c }}" yang="km:system/limits/two">
t {{ a | to_int }} {{ v | to_int }}
 {{ c | set(999) }}
</group>`, "t 3 5\n", "E system.limits.two.{{ a }}.{{ c }} c Field 'c' value is out of range in item 0" + tv747Note + " @:0"},
		{"default() on a line that didn't match", `<group name="system.limits.lim.{{ id }}" yang="km:system/limits/lim">
v {{ v | to_int }}
id {{ id | default(999) }}
</group>`, "v 5\n", "E system.limits.lim.{{ id }} id Field 'id' value is out of range in item 0" + tv747Note + " @:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want747(t, tc.tpl, one(tc.in), km747(), tc.want)
		})
	}
	t.Run("captured under another name keeps its line", func(t *testing.T) {
		got := tv747Findings(t, `<group name="system.limits.two.{{ x }}.{{ y }}" yang="km:system/limits/two">
t {{ x | to_int }} {{ y }}
</group>`, one("t 300 x\n"), km747(), true)
		want := []string{
			"E system.limits.two.{{ x }}.{{ y }} a Field 'a' value is out of range in item 0 @Default_Input:1",
			"E system.limits.two.{{ x }}.{{ y }} c Field 'c' has invalid type string in item 0, expected uint8 @Default_Input:1",
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	})
}

// #747 review B1: a set() line, or a one-argument let(), replacing what
// the field's capture held in the same record: the template's value.
func TestYANGTemplateValueOverridesCapture(t *testing.T) {
	t.Run("set()", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="km:system/limits">
b {{ b | to_int }}
mtu {{ mtu | to_int }}
jumbo {{ mtu | set(99999) }}
</group>`, one("b 5\njumbo\nmtu 5\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0"+tv747Note+" @:0")
	})
	t.Run("let()", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="km:system/limits">
b {{ b | to_int }}
mtu {{ mtu | to_int | let(99999) }}
</group>`, one("b 5\nmtu 5\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0"+tv747Note+" @:0")
	})
	t.Run("a capture that holds the value keeps its line", func(t *testing.T) {
		want747(t, `<group name="system.limits" yang="km:system/limits">
b {{ b | to_int }}
mtu {{ mtu | to_int }}
jumbo {{ mtu | set(99999) }}
</group>`, one("b 5\nmtu 99999\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0 @Default_Input:2")
	})
}

// #747 review round 2, item 1: a macro computing from the field's value
// after a set() line matched is no template value unless it is the
// set() (or let()) argument itself: no note.
func TestYANGTemplateValueMacroAfterSet(t *testing.T) {
	tpl := `<macro>
def m(d):
    d["mtu"] = d["mtu"] * 1000
    return d
</macro>
<group name="system.limits" yang="km:system/limits" macro="m">
b {{ b | to_int }}
mtu {{ mtu | to_int }}
jumbo {{ mtu | set(99) }}
</group>`
	want747(t, tpl, one("b 5\nmtu 50\njumbo\n"), km747(), "E system.limits mtu "+mtuOut+" in item 0 @:0")
}

// #747 review round 2, item 2: a path key under "**" is judged by its
// segment's variable, as without "**".
func TestYANGTemplateValuePathKeyMerge(t *testing.T) {
	for _, tc := range []struct{ name, tpl, in, want string }{
		{"set()", `<group name="system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(999) }}
</group>`, "v 5\n", "E system.limits.lim.{{ id }}** id Field 'id' value is out of range" + tv747Note + " @:0"},
		{"two records", `<group name="system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(999) }}
</group>`, "v 5\nv 6\n", "E system.limits.lim.{{ id }}** id Field 'id' value is out of range" + tv747Note + " @:0"},
		{"a renamed key", `<group name="system.limits.lim.{{ y }}**" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ y | set(999) }}
</group>`, "v 5\n", "E system.limits.lim.{{ y }}** id Field 'id' value is out of range" + tv747Note + " @:0"},
		{"one key of two", `<group name="system.limits.two.{{ a }}.{{ c }}**" yang="km:system/limits/two">
t {{ a | to_int }} {{ v | to_int }}
 {{ c | set(999) }}
</group>`, "t 3 5\n", "E system.limits.two.{{ a }}.{{ c }}** c Field 'c' value is out of range" + tv747Note + " @:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want747(t, tc.tpl, one(tc.in), km747(), tc.want)
		})
	}
	t.Run("captured keeps its line", func(t *testing.T) {
		want747(t, `<group name="system.limits.two.{{ x }}.{{ y }}**" yang="km:system/limits/two">
t {{ x | to_int }} {{ y | to_int }}
</group>`, one("t 300 7\n"), km747(), "E system.limits.two.{{ x }}.{{ y }}** a Field 'a' value is out of range @Default_Input:1")
	})
}

// #747 final review: a "**" key node one record keys with a set() value
// and another with a capture of the same value. The value came from the
// input: no note, and a line only where a capture holds it (k 999 first:
// the finding is at it); a finding located at a line that didn't capture
// the key has none (a missing line, never a wrong one).
func TestYANGTemplateValueMergedKeyMixed(t *testing.T) {
	const out = "Field 'id' value is out of range"
	oneGroup := `<group name="system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
v {{ v | to_int | _start_ }}
k {{ id | to_int | _start_ }}
 {{ id | set(999) }}
</group>`
	t.Run("(1) a key-only record captures it", func(t *testing.T) {
		want747(t, oneGroup, one("v 5\nk 999\n"), km747(), "E system.limits.lim.{{ id }}** id "+out+" @:0")
	})
	t.Run("(1) reversed", func(t *testing.T) {
		want747(t, oneGroup, one("k 999\nv 5\n"), km747(), "E system.limits.lim.{{ id }}** id "+out+" @Default_Input:1")
	})
	t.Run("(1) per_input", func(t *testing.T) {
		want747(t, oneGroup, gottp.Inputs{"In1": "v 5\nk 999\n", "In2": "k 999\nv 5\n"}, km747(),
			"E system.limits.lim.{{ id }}** id "+out+" @:0",
			"E system.limits.lim.{{ id }}** id "+out+" @In2:1")
	})
	twoGroups := `<group name="system.limits.lim.{{ y }}**" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ y | set(999) }}
</group>
<group name="system.limits.lim.{{ z }}**" yang="km:system/limits/lim">
k {{ z | to_int }}
</group>`
	t.Run("(2) another group captures it", func(t *testing.T) {
		got := tv747Findings(t, twoGroups, one("v 5\nk 999\n"), km747(), true)
		if off := tv747Findings(t, twoGroups, one("v 5\nk 999\n"), km747(), false); len(off) != len(got) {
			t.Errorf("%d findings with source maps on, %d off", len(got), len(off))
		}
		for _, f := range got {
			if strings.Contains(f, tv747Note) || strings.Contains(f, "@Default_Input:1") {
				t.Errorf("a captured key with the note, or at the line that didn't capture it: %s", f)
			}
		}
		if len(got) == 0 {
			t.Error("the bad key went unreported")
		}
	})
	t.Run("(2) reversed", func(t *testing.T) {
		got := tv747Findings(t, twoGroups, one("k 999\nv 5\n"), km747(), true)
		if off := tv747Findings(t, twoGroups, one("k 999\nv 5\n"), km747(), false); len(off) != len(got) {
			t.Errorf("%d findings with source maps on, %d off", len(got), len(off))
		}
		for _, f := range got {
			if strings.Contains(f, tv747Note) || strings.Contains(f, "@Default_Input:2") {
				t.Errorf("a captured key with the note, or at the line that didn't capture it: %s", f)
			}
		}
		if len(got) == 0 {
			t.Error("the bad key went unreported")
		}
	})
	t.Run("(3) a line that didn't capture the key", func(t *testing.T) {
		want747(t, `<group name="system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
v {{ v | to_int | _start_ }}
k {{ id | to_int | _start_ }} {{ w | to_int }}
 {{ id | set(999) }}
</group>`, one("v 5\nk 999 7\n"), km747(), "E system.limits.lim.{{ id }}** id "+out+" @:0",
			"W system.limits.lim.{{ id }}** w Field 'w' not defined in YANG schema @Default_Input:2")
	})
	setGroup := `<group name="system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
v {{ v | to_int }}
 {{ id | set(999) }}
</group>
`
	capGroup := `<group name="/system.limits.lim.{{ id }}**" yang="km:system/limits/lim">
k {{ id | to_int }}
</group>
`
	for _, tc := range []struct {
		name, tpl string
		inputs    gottp.Inputs
	}{
		{"(3) two groups", setGroup + capGroup, one("v 5\nk 999\n")},
		{"(3) two groups reversed", capGroup + setGroup, one("v 5\nk 999\n")},
		{"(3) two groups, the capture first", setGroup + capGroup, one("k 999\nv 5\n")},
		{"(3) two groups per_input", setGroup + capGroup, gottp.Inputs{"In1": "v 5\nk 999\n", "In2": "k 999\nv 5\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if on, off := tv747Findings(t, tc.tpl, tc.inputs, km747(), true), tv747Findings(t, tc.tpl, tc.inputs, km747(), false); len(on) != len(off) {
				t.Errorf("%d findings with source maps on, %d off:\n  %s\n  %s", len(on), len(off), strings.Join(on, "\n  "), strings.Join(off, "\n  "))
			}
			for _, sm := range []bool{true, false} {
				got := tv747Findings(t, tc.tpl, tc.inputs, km747(), sm)
				if len(got) == 0 {
					t.Fatalf("source maps %v: the bad key went unreported", sm)
				}
				for _, f := range got {
					if strings.Contains(f, tv747Note) {
						t.Errorf("source maps %v: a captured key with the note: %s", sm, f)
					}
					// v 5 never captured the key.
					if in := tc.inputs; (strings.HasPrefix(in["Default_Input"], "v 5") || strings.HasPrefix(in["In1"], "v 5")) && strings.HasSuffix(f, ":1") && !strings.Contains(f, "@In2:1") {
						t.Errorf("source maps %v: at the line that didn't capture the key: %s", sm, f)
					}
					if strings.Contains(f, "@Default_Input:2") && strings.HasPrefix(tc.inputs["Default_Input"], "k 999") {
						t.Errorf("source maps %v: at the line that didn't capture the key: %s", sm, f)
					}
				}
			}
		})
	}
}
