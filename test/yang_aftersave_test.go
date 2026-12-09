package test

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// #717, #722: gate 2 judges the output as saved at every bound path. A
// value changed after its bound check, entries several groups saved into
// one list, entries an unbound group added at a container path, and the
// stray '_' keys of a path with two '_' segments are checked as the output
// has them, each at the line that set the value, or at none.

// afterMod is the #717 schema: limits/b, mtu and p int16, a nested
// container, and a list keyed by id.
const afterMod = `module am {
  yang-version 1.1;
  namespace "urn:am";
  prefix am;
  container system {
    config false;
    leaf name { type string; }
    leaf-list tags { type string; }
    container limits {
      leaf b { type int16; }
      leaf mtu { type int16; }
      leaf p { type int16; }
      leaf s { type string { pattern '[a-z]+'; } }
      container inner { leaf b { type int16; } }
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
      list ul { key id; unique v; leaf id { type uint8; } leaf v { type int16; } }
    }
    container wide { leaf c { type string; } list lim { key v; leaf id { type string; } leaf v { type int16; } } }
    container sk { list e { key s; leaf s { type string; } leaf v { type int16; } } }
  }
}
`

// wantAfter wants exactly these findings ("E|W key field message
// @input:line"), sorted, from validating against afterMod.
func wantAfter(t *testing.T, tpl, input string, want ...string) {
	t.Helper()
	wantAfterIn(t, tpl, one(input), want...)
}

// wantAfterIn is wantAfter with several inputs.
func wantAfterIn(t *testing.T, tpl string, inputs gottp.Inputs, want ...string) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"am": afterMod}}})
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

const (
	afterOut = "Field 'b' value is out of range"
	mtuOut   = "Field 'mtu' value is out of range"
)

// Item 1: a value changed after its bound check is checked as it is in
// the output, at the line that changed it.
func TestYANGValueChangedAfterBoundCheck(t *testing.T) {
	bound := `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
`
	t.Run("an unbound '_' child", func(t *testing.T) {
		// {"system": {"limits": {"b": 99999}}}
		wantAfter(t, bound+`<group name="system">
<group name="limits._">
bx {{ b | to_int }}
</group>
</group>`, "b 5\nbx 99999\n", "E system.limits b "+afterOut+" @Default_Input:2")
	})
	t.Run("an unbound group on the same path", func(t *testing.T) {
		wantAfter(t, bound+`<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "b 5\nbx 99999\n", "E system.limits b "+afterOut+" @Default_Input:2")
	})
	t.Run("a later group adds a container", func(t *testing.T) {
		// {"system": {"limits": {"b": 5, "inner": {"b": 99999}}}}
		wantAfter(t, bound+`<group name="system.limits.inner">
ib {{ b | to_int }}
</group>`, "b 5\nib 99999\n", "E system.limits b "+afterOut+" @Default_Input:2")
	})
	t.Run("a later group adds a field", func(t *testing.T) {
		wantAfter(t, bound+`<group name="system.limits._">
x {{ x }}
</group>`, "b 5\nx 1\n", "W system.limits x Field 'x' not defined in YANG schema @Default_Input:2")
	})
	t.Run("unchanged values are reported once", func(t *testing.T) {
		// b is the bound record's; the later group adds a good mtu.
		wantAfter(t, bound+`<group name="system.limits._">
m {{ mtu | to_int }}
</group>`, "b 99999\nm 5\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:1")
	})
	t.Run("a bad value changed to another bad value: the held one", func(t *testing.T) {
		// The check saw 99999 at line 1; the output holds 88888, set at
		// line 2. Only the value the output holds is judged (#762): the
		// after-save check reports it at line 2; the record's finding,
		// re-judged on 88888, is its copy.
		wantAfter(t, bound+`<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "b 99999\nbx 88888\n",
			"E system.limits b "+afterOut+" @Default_Input:2")
	})
	t.Run("changed to a good value: no finding", func(t *testing.T) {
		// The output holds a valid 5: the record check's finding about
		// 99999, which the output doesn't hold, is dropped (#762).
		wantAfter(t, bound+`<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "b 99999\nbx 5\n")
	})
	t.Run("a bound group changes it: its own check", func(t *testing.T) {
		wantAfter(t, bound+`<group name="system.limits._" yang="am:system/limits">
bx {{ b | to_int }}
</group>`, "b 5\nbx 99999\n", "E system.limits._ b "+afterOut+" in item 0 @Default_Input:2")
	})
}

// Item 2: cross-entry rules are checked across the entries several
// groups saved into one list.
func TestYANGEntriesFromSeveralGroups(t *testing.T) {
	two := `<group name="system.limits.lim*" yang="am:system/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim*" yang="am:system/limits/lim">
lb {{ id | to_int }} {{ v | to_int }}
</group>`
	t.Run("two bound groups save id 1", func(t *testing.T) {
		wantAfter(t, two, "la 1 5\nlb 1 6\n",
			"W system.limits.lim*  1 of 2 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:2")
	})
	t.Run("different keys", func(t *testing.T) {
		wantAfter(t, two, "la 1 5\nlb 2 6\n")
	})
	t.Run("one group's repeats are its own check's", func(t *testing.T) {
		wantAfter(t, two, "la 1 5\nla 1 6\nlb 2 6\n",
			"W system.limits.lim*  1 of 2 records repeat the key (id) of an earlier record (first: item 1 repeats item 0, id=1); if the records are entries of one list instance, YANG requires them to differ @Default_Input:2",
			"W system.limits.lim*  1 of 3 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:2")
	})
	t.Run("an unbound group's entry", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits.lim*" yang="am:system/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim*">
lb {{ id | to_int }} {{ v | to_int }}
</group>`, "la 1 5\nlb 1 99999\n",
			"E system.limits.lim* v Field 'v' value is out of range in item 1 @Default_Input:2",
			"W system.limits.lim*  1 of 2 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:2")
	})
}

// Item 3: a non-"**" save to a bound container's map makes a list of
// entries; each dict entry is checked as an instance, so a bad value in
// an unbound group's entry is named.
func TestYANGContainerEntriesChecked(t *testing.T) {
	wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits">
bx {{ b | to_int }}
</group>
<group name="system.limits">
mx {{ mtu | to_int }}
</group>`, "b 5\nbx 99999\nmx 7\n",
		"E system.limits b "+afterOut+" @Default_Input:2",
		"W system.limits  Container 'limits' is a list of 3 entries in the results at 'system.limits' of input 'Default_Input', where YANG has one instance; not an error, as group 'system.limits', whose records may not be instances of this container, saves records there too @:0")
}

// #722: "system._._" bound to system puts the records in a list under a
// stray '_' key: the key is reported with the path's message, and the
// shape the output has.
func TestYANGTwoNullSegments(t *testing.T) {
	// {"system": {"_": [{"_": {}}, {"name": "r1"}]}}
	wantAfter(t, `<group name="system._._" yang="am:system">
name {{ name }}
</group>`, "name r1\n",
		"W system._._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @:0",
		`W system._._  The records of group 'system._._' are not at 'system' in the output: the '_' segments of its path put them in a list of 2 entries under the key '_' there, where the YANG node has no '_'; the output there is {"_":[{"_":{}},{"name":"r1"}]}; change the group's path @:0`)
}

// Item 5: a value another group changed is named at the line that set it,
// or at none, never at the bound record's line (#717's f1 and h2).
func TestYANGChangedValueLine(t *testing.T) {
	t.Run("f1 a sibling '_' group changes a ** child's value", func(t *testing.T) {
		wantAfter(t, `<group name="system" yang="am:system">
name {{ name }}
<group name="/system.limits**" yang="am:system/limits">
  p {{ p | to_int }}
</group>
<group name="/system.limits._">
  q {{ p | to_int }}
</group>
</group>`, "name r1\nx\n  p 5\ny\n  q 99999\n", "E /system.limits**[0] p Field 'p' value is out of range @Default_Input:5")
	})
	t.Run("h2 a later '_' group changes a held value", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits**" yang="am:system/limits">
mtu {{ mtu | to_int }}
</group>
<group name="system.limits._">
mx {{ mtu | to_int }}
</group>`, "x\nmtu 5\n\nmx 99999\n", "E system.limits** mtu "+mtuOut+" @Default_Input:4")
	})
	t.Run("a sibling in the same tree changes a bound record's value", func(t *testing.T) {
		wantAfter(t, `<group name="system" yang="am:system">
name {{ name }}
<group name="/system.limits" yang="am:system/limits">
  mtu {{ mtu | to_int }}
</group>
<group name="/system.limits._">
  m {{ mtu | to_int }}
</group>
</group>`, "name r1\n  mtu 5\n  m 99999\n", "E /system.limits[0] mtu "+mtuOut+" @Default_Input:3")
	})
	t.Run("a value no line captured: no line", func(t *testing.T) {
		// The macro sets mtu: no match captured the value.
		wantAfter(t, `<macro>
def m(d):
    d["mtu"] = 99999
    return d
</macro>
<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._" macro="m">
x {{ b | to_int }}
</group>`, "b 5\nx 6\n", "E system.limits mtu "+mtuOut+tv747Note+" @:0")
	})
}

// The checks after the save must scale linearly (see
// TestParseGroupScalesLinearly for the method): two groups, one bound and
// one not, save entries into one list.
func TestYANGAfterSaveScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate(`<group name="system.limits.lim*" yang="am:system/limits/lim">
la {{ id }} {{ v | to_int }}
</group>
<group name="system.limits.lim*">
lb {{ id }} {{ v | to_int }}
</group>
<group name="system.limits._">
m {{ mtu | to_int }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	mod := strings.Replace(afterMod, "leaf id { type uint8; }", "leaf id { type string; }", 1)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"am": mod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "la a%d 1\nlb b%d 99999\n", i, i)
		}
		sb.WriteString("m 99999\n")
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
			if i == 0 && rows == smallRows && len(res.ValidationResults) == 0 {
				t.Fatal("want the unbound entries' values reported")
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("checks after the save scaling regressed: %dx more records cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d records took %v, more than %v", largeRows, large, maxLarge)
	}
}

// #733 review A1: a key or unique value changed after the check that saw
// every entry is compared again: the entries' keys as the output holds
// them, at the line that changed the repeating one.
func TestYANGKeyChangedAfterCheck(t *testing.T) {
	const dup = "1 of 2 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ"
	lim := `<group name="system.limits.lim*" yang="am:system/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
`
	t.Run("an unbound '_' group changes a key", func(t *testing.T) {
		// {"lim": [{"id": 1, "v": 5}, {"id": 1, "v": 6}]}
		wantAfter(t, lim+`<group name="system.limits.lim._">
lx {{ id | to_int }}
</group>`, "la 1 5\nla 2 6\nlx 1\n", "W system.limits.lim*  "+dup+" @Default_Input:3")
	})
	t.Run("a bound '_' group changes a key", func(t *testing.T) {
		wantAfter(t, lim+`<group name="system.limits.lim._" yang="am:system/limits/lim">
lx {{ id | to_int }}
</group>`, "la 1 5\nla 2 6\nlx 1\n", "W system.limits.lim*  "+dup+" @Default_Input:3")
	})
	t.Run("a unique value changed", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits.ul*" yang="am:system/limits/ul">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.ul._">
lx {{ v | to_int }}
</group>`, "la 1 5\nla 2 6\nlx 5\n",
			"W system.limits.ul*  1 of 2 entries of list 'ul' in the output repeat the unique (v) of an earlier entry (first: entry 1 repeats entry 0, v=5); YANG requires them to differ @Default_Input:3")
	})
	t.Run("per_template across inputs", func(t *testing.T) {
		wantAfterIn(t, `<template results="per_template">`+lim+`<group name="system.limits.lim._">
lx {{ id | to_int }}
</group></template>`, gottp.Inputs{"In1": "la 1 5\n", "In2": "la 2 6\nlx 1\n"}, "W system.limits.lim*  "+dup+" @In2:2")
	})
	t.Run("a nested list under a bound container", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
mtu {{ mtu | to_int }}
<group name="lim*">
  la {{ id | to_int }} {{ v | to_int }}
</group>
</group>
<group name="system.limits.lim._">
lx {{ id | to_int }}
</group>`, "mtu 5\n  la 1 5\n  la 2 6\nlx 1\n",
			"W system.limits lim List 'lim' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:4")
	})
}

// #733 review A2: a bound group's write counts as checked only at its own
// path: one bound to system that puts name into limits isn't limits'
// check.
func TestYANGWriteCheckedAtOtherNode(t *testing.T) {
	wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._" yang="am:system">
nm {{ name }}
</group>`, "b 5\nnm r1\n", "W system.limits name Field 'name' not defined in YANG schema @Default_Input:2",
		// The group bound to system merges into limits, which holds b:
		// judged by its own binding, b is no field of system (round 2).
		"W system.limits._ b Field 'b' not defined in YANG schema @Default_Input:1")
}

// #733 review L1-L3: a bound group's own check names a value its child
// group or its own later line changed at that line, and a nested list's
// repeated key at the repeating entry's line, never the record's.
func TestYANGOwnCheckLines(t *testing.T) {
	t.Run("L1 its own '_' child changes the value", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
<group name="_">
bx {{ b | to_int }}
</group>
</group>`, "b 5\nbx 99999\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:2")
	})
	t.Run("L2 a merge_with_last line after a child", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
<group name="inner">
  ib {{ b | to_int }}
</group>
bx {{ b | to_int }}
</group>`, "b 5\n  ib 1\nbx 99999\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:3")
	})
	t.Run("L3 an unbound nested list's repeated key", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
mtu {{ mtu | to_int }}
<group name="lim*">
  la {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, "mtu 5\n  la 1 5\n  la 1 6\n",
			"W system.limits lim List 'lim' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1 in item 0); YANG requires them to differ @Default_Input:3")
	})
}

// #733 review nit: the #722 shape is cut on a character boundary.
func TestYANGTwoNullSegmentsShapeCutOnRune(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<group name="system._._" yang="am:system">
name {{ name }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	for pad := 0; pad < 3; pad++ {
		res, err := ct.ParseWithValidation(one("name "+strings.Repeat("x", pad)+strings.Repeat("é", 150)+"\n"), nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{"am": afterMod}}})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, vr := range res.ValidationResults {
			for _, e := range vr.Warnings {
				if strings.Contains(e.Message, "are not at 'system'") {
					found = true
					if !utf8.ValidString(e.Message) {
						t.Errorf("pad %d: message is not valid UTF-8: %q", pad, e.Message)
					}
				}
			}
		}
		if !found {
			t.Fatalf("pad %d: want the shape warning", pad)
		}
	}
}

// #733 round 2, M1: only a check at the place's own path counts as having
// seen a value there: a group bound to another node that merges into the
// same map hides nothing.
func TestYANGSeenOnlyAtThePath(t *testing.T) {
	t.Run("g1 a changed value", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._">
bx {{ b | to_int }}
</group>
<group name="system.limits**" yang="am:system/wide">
c {{ c }}
</group>`, "b 5\nbx 99999\nc z\n",
			"E system.limits b "+afterOut+" @Default_Input:2",
			// c, which the group bound to wide wrote, isn't limits' (A2).
			"W system.limits c Field 'c' not defined in YANG schema @Default_Input:3",
			"W system.limits** b Field 'b' not defined in YANG schema @Default_Input:2")
	})
	t.Run("g3 a changed key", func(t *testing.T) {
		// wide has a list lim keyed by v: its check sees the entries, with
		// the changed id, and compares other keys.
		wantAfter(t, `<group name="system.limits.lim*" yang="am:system/limits/lim">
la {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim._">
lx {{ id | to_int }}
</group>
<group name="system.limits**" yang="am:system/wide">
c {{ c }}
</group>`, "la 1 5\nla 2 6\nlx 1\nc z\n",
			"W system.limits.lim*  1 of 2 entries of list 'lim' in the output repeat the key (id) of an earlier entry (first: entry 1 repeats entry 0, id=1); YANG requires them to differ @Default_Input:3",
			"E system.limits** id Field 'id' has invalid type int64 in item 0, expected string @Default_Input:1",
			"E system.limits** id Field 'id' has invalid type int64 in item 1, expected string @Default_Input:3")
	})
}

// #733 round 2: a value a macro produced is located at no line, never at
// a line that holds another value.
func TestYANGMacroValueNoLine(t *testing.T) {
	macro := `<macro>
def m(d):
    if "b" in d or "x" in d:
        d["b"] = 99999
    return d
</macro>
`
	t.Run("the group's own macro changes a captured value", func(t *testing.T) {
		wantAfter(t, macro+`<group name="system.limits" yang="am:system/limits" macro="m">
b {{ b | to_int }}
</group>`, "b 5\n", "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("L-a a merge_with_last tail line after the macro", func(t *testing.T) {
		wantAfter(t, macro+`<group name="system.limits" yang="am:system/limits" macro="m">
mtu {{ mtu | to_int }}
<group name="inner">
  ib {{ b | to_int }}
</group>
bx {{ x }}
</group>`, "mtu 5\n  ib 1\nbx 1\n", "E system.limits b "+afterOut+" in item 0"+tv747Note+" @:0",
			"W system.limits x Field 'x' not defined in YANG schema @Default_Input:3")
	})
}

// #733 round 3, finding 1: a write counts as checked only when its
// group's own check saw it as the node the check after the save does: two
// groups bound to the same path at different places in the output don't
// vouch for each other.
func TestYANGSamePathOtherPlace(t *testing.T) {
	const pm = `module pm {
  yang-version 1.1;
  namespace "urn:pm";
  prefix pm;
  container top {
    config false;
    container limits {
      leaf s { type string; }
      container inner { leaf s { type int8; } }
    }
  }
}
`
	ct, err := gottp.CompileTemplate(`<group name="top.limits" yang="pm:top/limits">
y {{ s }}
</group>
<group name="top.limits.inner" yang="pm:top/limits">
x {{ s }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(one("y def\nx abc\n"), nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"pm": pm}}})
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
	// {"top": {"limits": {"s": "def", "inner": {"s": "abc"}}}}: inner's s,
	// an int8, holds "abc".
	want := "E top.limits s Field 's' has invalid type string, expected int8 @Default_Input:2"
	if !slices.Contains(got, want) {
		t.Errorf("findings:\n  %s\nwant among them:\n  %s", strings.Join(got, "\n  "), want)
	}
}

// #733 round 3: a value a variable's macro changed is located at no line,
// never at the line that holds the value it captured.
func TestYANGVariableMacroValueNoLine(t *testing.T) {
	macro := `<macro>
def big(v):
    return "99999"
</macro>
`
	t.Run("changed", func(t *testing.T) {
		wantAfter(t, macro+`<group name="system.limits" yang="am:system/limits">
b {{ b | macro("big") | to_int }}
</group>`, "b 5\n", "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("unchanged", func(t *testing.T) {
		wantAfter(t, macro+`<group name="system.limits" yang="am:system/limits">
b {{ b | macro("big") | to_int }}
</group>`, "b 99999\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:1")
	})
}

// #733 round 4: one rule for lines. A finding is at a line only when the
// text the line captured, read as the checked value's type (as to_int
// would), is the value checked; else it has no line. A value no line
// captured (let, set, a field only a macro added) has no line and says
// the template set it (#747; #706 gave it its record's line).
func TestYANGLineHoldsTheValue(t *testing.T) {
	macros := `<macro>
def big(v):
    return "99999"

def same(v):
    return v

def addb(v):
    return v, {"b": 99999}
</macro>
`
	t.Run("A a ** group's variable macro", func(t *testing.T) {
		wantAfter(t, macros+`<group name="system.limits**" yang="am:system/limits">
b {{ b | macro("big") | to_int }}
</group>`, "b 5\n", "E system.limits** b "+afterOut+" @:0")
	})
	t.Run("B a variable captured twice", func(t *testing.T) {
		wantAfter(t, macros+`<group name="system.limits" yang="am:system/limits">
b {{ b | macro("big") | to_int }}
c {{ b | to_int }}
</group>`, "b 5\nc 7\n", "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("C a macro sets another field", func(t *testing.T) {
		wantAfter(t, macros+`<group name="system.limits" yang="am:system/limits">
m {{ b | to_int }} {{ mtu | macro("addb") | to_int }}
</group>`, "m 5 7\n", "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("replace changes the value", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | replace("1", "9") | to_int }}
</group>`, "b 11111\n", "E system.limits b "+afterOut+" in item 0 @:0")
	})
	t.Run("an identity macro keeps the line", func(t *testing.T) {
		wantAfter(t, macros+`<group name="system.limits" yang="am:system/limits">
b {{ b | macro("same") | to_int }}
</group>`, "b 99999\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:1")
	})
	t.Run("a leading zero reads as the value", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>`, "b 099999\n", "E system.limits b "+afterOut+" in item 0 @Default_Input:1")
	})
}

// #733 round 4: a bound parent's check of a bound child's value is at the
// child's line that captured it, not the parent record's.
func TestYANGParentCheckOfChildValueLine(t *testing.T) {
	const pm = `module pm {
  yang-version 1.1;
  namespace "urn:pm";
  prefix pm;
  container top {
    config false;
    container limits {
      leaf s { type string; }
      container inner { leaf s { type int8; } }
    }
  }
}
`
	ct, err := gottp.CompileTemplate(`<group name="top.limits" yang="pm:top/limits">
y {{ s }}
<group name="inner" yang="pm:top/limits">
x {{ s }}
</group>
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(one("y def\nx abc\n"), nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"pm": pm}}})
	if err != nil {
		t.Fatal(err)
	}
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			if k == "top.limits" && e.Field == "s" && strings.Contains(e.Message, "int8") && e.Line != 2 {
				t.Errorf("parent's finding about the child's s at line %d, want 2", e.Line)
			}
		}
	}
}

// #733 round 5: a string a function changed keeps no line that holds
// other text: strings compare as text, the captured text trimmed only; a
// number is read as Python reads it, digit separators included.
func TestYANGStringLineHoldsTheText(t *testing.T) {
	ct := func(t *testing.T, line, input string) []string {
		t.Helper()
		tpl, err := gottp.CompileTemplate(`<group name="system.limits" yang="am:system/limits">
` + line + `
</group>`)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tpl.ParseWithValidation(one(input), nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"am": afterMod}}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, vr := range res.ValidationResults {
			for _, e := range append(append([]*yang.ValidationError{}, vr.Errors...), vr.Warnings...) {
				got = append(got, fmt.Sprintf("%s@%d", e.Field, e.Line))
			}
		}
		sort.Strings(got)
		return got
	}
	for _, tc := range []struct{ name, line, input, want string }{
		{"prepend", `s {{ s | prepend("0") }}`, "s 1\n", "s@0"},
		{"append", `s {{ s | append(".0") }}`, "s 1\n", "s@0"},
		{"replace", `s {{ s | replace("inf", "Infinity") }}`, "s inf\n", "s@0"},
		{"sformat", `s {{ s | sformat(" {}") }}`, "s ab\n", "s@0"},
		{"unchanged string", `s {{ s }}`, "s A1\n", "s@1"},
		{"digit separators", `b {{ b | to_int }}`, "b 99_999\n", "b@1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ct(t, tc.line, tc.input); len(got) != 1 || got[0] != tc.want {
				t.Errorf("findings (field@line) %v, want [%s]", got, tc.want)
			}
		})
	}
}
