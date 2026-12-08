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

// #747: a finding about a value the template made, not one captured from
// the input (set(), let, default=, default(), a group macro's field), has
// no line and says the template set the value: no line's text produced
// it. A value captured from a line keeps that line.

const tv747Note = " (value set by the template, not read from the input)"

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
			"E system.limits mtu Field 'mtu' has invalid type string in item 0, expected int16" + tv747Note + " @:0",
			"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"default()", lim + `mtu {{ mtu | default(99999) }}
</group>`, "b 5\n", []string{"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
		{"type", lim + ` {{ mtu | set("abc") }}
</group>`, "b 5\n", []string{
			"E system.limits mtu Field 'mtu' has invalid type string in item 0, expected int16" + tv747Note + " @:0",
			"E system.limits mtu " + mtuOut + " in item 0" + tv747Note + " @:0"}},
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
