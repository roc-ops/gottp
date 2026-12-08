package test

import (
	"fmt"
	"slices"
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

// guardMod is the #711 review's schema for B1: a list with a container in
// each entry, and a container with a mandatory leaf.
const guardMod = `module gm {
  yang-version 1.1;
  namespace "urn:gm";
  prefix gm;
  container system {
    config false;
    list port { key id; leaf id { type uint8; } container stats { leaf rx { type int16; } } }
    container guard {
      leaf req { type string; mandatory true; }
      container inner { leaf b { type int16; } }
    }
  }
}
`

// findings parses with mods and describes every error ("E key field
// message") and warning ("W ..."), sorted.
func findings(t *testing.T, tpl string, mods map[string]string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: mods}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("E %s %s %s", k, e.Field, e.Message))
		}
		for _, e := range vr.Warnings {
			got = append(got, fmt.Sprintf("W %s %s %s", k, e.Field, e.Message))
		}
	}
	sort.Strings(got)
	return got
}

func wantFindings(t *testing.T, tpl string, mods map[string]string, inputs gottp.Inputs, want ...string) {
	t.Helper()
	got := findings(t, tpl, mods, inputs)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// #711 review, B1: what another group put in the map before counts as
// present: a mandatory leaf or a list key it holds isn't missing, though
// its value is that group's to check.
func TestYANGLinelessPresenceFromBefore(t *testing.T) {
	gm := map[string]string{"gm": guardMod}
	guard := `<group name="system.guard" yang="gm:system/guard">
req {{ req }}
</group>
<group name="system.guard%s" yang="gm:system/guard">
<group name="inner">
  b {{ b | to_int }}
</group>
</group>`
	t.Run("F2 mandatory leaf", func(t *testing.T) {
		wantFindings(t, fmt.Sprintf(guard, ""), gm, one("req x\n  b 5\n"))
	})
	t.Run("F2 mandatory leaf, ** path", func(t *testing.T) {
		wantFindings(t, fmt.Sprintf(guard, "**"), gm, one("req x\n  b 5\n"))
	})
	t.Run("F5 per_template", func(t *testing.T) {
		wantFindings(t, `<template results="per_template">`+fmt.Sprintf(guard, "")+`</template>`, gm, gottp.Inputs{"In1": "req x\n", "In2": "  b 5\n"})
	})
	t.Run("F1 list key", func(t *testing.T) {
		wantFindings(t, `<group name="system.port" yang="gm:system/port">
port {{ id | to_int }}
</group>
<group name="system.port" yang="gm:system/port">
<group name="stats">
  rx {{ rx | to_int }}
</group>
</group>`, gm, one("port 1\n  rx 5\n"))
	})
	t.Run("a bad value of the lineless group's is still reported", func(t *testing.T) {
		wantFindings(t, fmt.Sprintf(guard, ""), gm, one("req x\n  b 99999\n"), "E system.guard b Field 'b' value is out of range")
	})
}

// nullKeyMsg is the warning about the "_" key a '_' segment of group's
// path leaves in the output (#709).
func nullKeyMsg(group string) string {
	return "Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group '" + group + "', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema"
}

// #711 review, B2-B4 and N1: a bound child group's check leaves out only
// what it checks; the shape of what it saved, and the keys around it, are
// still checked. In B2, the bound "**" child checks the value an unbound
// sibling put in the map it merges into (no check at its schema node had
// validated it, #711 round 3), so the lineless group leaves it out: it is
// reported once, at the child's node.
func TestYANGLinelessOwnedValues(t *testing.T) {
	dm := map[string]string{"dm": deepMod}
	t.Run("B2 P1 bound ** child merged into a map an unbound one saved", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="inner**">
  a {{ a | to_int }}
</group>
<group name="inner**" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, dm, one("  a 99999\n  b 5\n"), "E inner**[0] a Field 'a' value is out of range")
	})
	t.Run("B2 P25 unbound child without **", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="inner">
  a {{ a | to_int }}
</group>
<group name="inner**" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, dm, one("  a 99999\n  b 5\n"), "E inner**[0] a Field 'a' value is out of range")
	})
	t.Run("B2 P5 bound ** child at a map holding another's values", func(t *testing.T) {
		wantFindings(t, `<group name="system" yang="dm:system">
<group name="limits.inner">
  b {{ b | to_int }}
</group>
<group name="limits**" yang="dm:system/limits">
  mtu {{ mtu | to_int }}
</group>
</group>`, dm, one("  b 99999\n  mtu 5\n"), "E limits**[0] b Field 'b' value is out of range")
	})
	t.Run("B3 P21 bound _ child", func(t *testing.T) {
		wantFindings(t, `<group name="system" yang="dm:system">
<group name="limits">
<group name="_" yang="dm:system/limits">
  mtu {{ mtu | to_int }}
</group>
<group name="inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, dm, one("  mtu 5\n  b 99999\n"),
			"E system b Field 'b' value is out of range",
			"W _[0] _ "+nullKeyMsg("_"))
	})
	t.Run("B4 P17 bound child's records make a list where a container is", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, dm, one("  b 5\n  b 6\n"),
			"E system.limits inner Field 'inner' is a container, which holds one instance, but its value is a list of 2 entries")
	})
	t.Run("B4 P13 a key not in the schema around a bound child's records", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="x">
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>
</group>`, dm, one("  b 5\n"),
			"E system.limits  YANG path 'dm:system/limits' defines none of the fields x; the path must name the node each match maps to (a list, not its container)",
			"W system.limits x Field 'x' not defined in YANG schema")
	})
	t.Run("N1 P11 item counts", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="inner" yang="dm:system/limits/inner">
  b {{ b | to_int }}
</group>
<group name="inner">
  a {{ a | to_int }}
</group>
</group>`, dm, one("  b 5\n  a 99999\n"),
			"E system.limits a Field 'a' value is out of range in item 1",
			"E system.limits inner Field 'inner' is a container, which holds one instance, but its value is a list of 2 entries")
	})
}

// crossMod is the #711 round-2 review's schema: limits/inner/b is an
// int16, other/inner/b a string.
const crossMod = `module xm {
  yang-version 1.1;
  namespace "urn:xm";
  prefix xm;
  container system {
    config false;
    container limits {
      leaf req { type string; mandatory true; }
      container inner { leaf b { type int16; } }
    }
    container other { container inner { leaf b { type string; } } }
  }
}
`

// #711 round 2, B5: a bound child group covers a value only where it is
// bound to the node the lineless group's check validates the value at; a
// child bound elsewhere covers nothing there.
func TestYANGLinelessChildBoundElsewhere(t *testing.T) {
	xm := map[string]string{"xm": crossMod}
	// A string where an int is expected: the validator's usual pair.
	const wantB, wantBRange = "E system.limits b Field 'b' has invalid type string, expected int16", "E system.limits b Field 'b' value is out of range"
	t.Run("PB5 child bound to another node", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="xm:system/limits">
req {{ req }}
</group>
<group name="system.limits" yang="xm:system/limits">
<group name="inner" yang="xm:system/other/inner">
  b {{ b }}
</group>
</group>`, xm, one("req r\n  b zzz\n"), wantB, wantBRange)
	})
	t.Run("PB3 child bound to another node, beside a _ child", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="xm:system/limits">
<group name="_">
  req {{ req }}
</group>
<group name="inner" yang="xm:system/other/inner">
  b {{ b }}
</group>
</group>`, xm, one("  req r\n  b zzz\n"), wantB, wantBRange, "W system.limits _ "+nullKeyMsg("_"))
	})
	t.Run("a child bound to the node it saves at covers it", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="xm:system/limits">
req {{ req }}
</group>
<group name="system.limits" yang="xm:system/limits">
<group name="inner" yang="xm:system/limits/inner">
  b {{ b | to_int }}
</group>
</group>`, xm, one("req r\n  b 99999\n"), "E inner[0] b Field 'b' value is out of range")
	})
}

// #711 round 2, B6: entries a bound child group checks are still entries
// of the list: their keys are compared with the others'.
func TestYANGLinelessListEntriesCompared(t *testing.T) {
	dm := map[string]string{"dm": deepMod}
	const dup = "W system.limits lim List 'lim' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ"
	t.Run("PC bound and unbound children", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="lim*" yang="dm:system/limits/lim">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
<group name="lim*">
  lom {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, dm, one("  lim 1 5\n  lom 1 6\n"), dup)
	})
	t.Run("PC4 two bound children", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="lim*" yang="dm:system/limits/lim">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
<group name="lim*" yang="dm:system/limits/lim">
  lom {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, dm, one("  lim 1 5\n  lom 1 6\n"), dup)
	})
	t.Run("PC3 an entry saved before and a bound child's", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits.lim*" yang="dm:system/limits/lim">
lom {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits" yang="dm:system/limits">
<group name="lim*" yang="dm:system/limits/lim">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, dm, one("lom 1 6\n  lim 1 5\n"), dup)
	})
	t.Run("PC5 one bound child: reported by both checks", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="dm:system/limits">
<group name="lim*" yang="dm:system/limits/lim">
  lim {{ id | to_int }} {{ v | to_int }}
</group>
</group>`, dm, one("  lim 1 5\n  lim 1 6\n"),
			"W lim*[0]  1 of 2 records repeat the key (id) of an earlier record (first: item 1 repeats item 0, id=1); if the records are entries of one list instance, YANG requires them to differ", dup)
	})
}

// #711 round 3, B7: findings are the same only at the same resolved
// schema node. Two modules define the same paths (m1: mtu and inner/b
// int16; m2: mtu string, inner/b int16). Unprefixed, the paths resolve in
// both and are refused, the same on every run (#716; before, the module
// was picked at random). Prefixed to different modules, the lineless check
// (m1) and the child (m2) report b with the same messages at different
// schema nodes, and dedup keeps both: they aren't the same finding.
func TestYANGLinelessUnprefixedCoversNothing(t *testing.T) {
	const m1 = `module m1 { yang-version 1.1; namespace "urn:m1"; prefix m1;
  container system { config false; container limits { leaf mtu { type int16; } container inner { leaf b { type int16; } } } } }`
	const m2 = `module m2 { yang-version 1.1; namespace "urn:m2"; prefix m2;
  container system { config false; container limits { leaf mtu { type string; } container inner { leaf b { type int16; } } } } }`
	mods := map[string]string{"m1": m1, "m2": m2}
	const tpl = `<group name="system.limits" yang="%ssystem/limits">
<group name="inner" yang="%ssystem/limits/inner">
  b {{ b }}
</group>
<group name="_">
  mtu {{ mtu }}
</group>
</group>`
	for i := 0; i < 50; i++ {
		wantFindings(t, fmt.Sprintf(tpl, "", ""), mods, one("  b zzz\n  mtu zzz\n"),
			"E inner[0]  YANG path not found: path 'system/limits/inner' resolves in more than one module (m1, m2): add a module prefix, such as 'm1:system/limits/inner'",
			"E system.limits  YANG path not found: path 'system/limits' resolves in more than one module (m1, m2): add a module prefix, such as 'm1:system/limits'")
	}
	wantFindings(t, fmt.Sprintf(tpl, "m1:", "m2:"), mods, one("  b zzz\n  mtu zzz\n"),
		"E inner[0] b Field 'b' has invalid type string, expected int16",
		"E inner[0] b Field 'b' value is out of range",
		"E system.limits b Field 'b' has invalid type string, expected int16",
		"E system.limits b Field 'b' value is out of range",
		"E system.limits mtu Field 'mtu' has invalid type string, expected int16",
		"E system.limits mtu Field 'mtu' value is out of range")
	// Control: both at m1, the same node; the lineless check's copy of b
	// is dropped for the child's.
	wantFindings(t, fmt.Sprintf(tpl, "m1:", "m1:"), mods, one("  b zzz\n  mtu zzz\n"),
		"E inner[0] b Field 'b' has invalid type string, expected int16",
		"E inner[0] b Field 'b' value is out of range",
		"E system.limits mtu Field 'mtu' has invalid type string, expected int16",
		"E system.limits mtu Field 'mtu' value is out of range")
}

// Prefixed paths naming the same node in other forms (an augment's
// node with its module's prefix) cover it: b is reported once, by the
// child.
func TestYANGLinelessCoverageBySchemaNode(t *testing.T) {
	const cm = `module cm { yang-version 1.1; namespace "urn:cm"; prefix cm;
  container system { config false; container limits { leaf mtu { type int16; } }
    container other { container inner { leaf b { type string; } } } } }`
	const am = `module am { yang-version 1.1; namespace "urn:am"; prefix am; import cm { prefix cm; }
  augment "/cm:system/cm:limits" { container aug { leaf b { type int16; } } } }`
	wantFindings(t, `<group name="system.limits" yang="cm:system/limits">
<group name="aug" yang="cm:system/limits/am:aug">
  b {{ b | to_int }}
</group>
</group>`, map[string]string{"cm": cm, "am": am}, one("  b 99999\n"), "E aug[0] b Field 'b' value is out of range")
}

// #711 round 3, N-a: a value the map held before counts as checked only
// when the check that validated it was at the same schema node.
func TestYANGLinelessPriorValueSchemaNode(t *testing.T) {
	const cm = `module cm { yang-version 1.1; namespace "urn:cm"; prefix cm;
  container system { config false;
    container limits { leaf mtu { type int16; } leaf b { type int16; } }
    container other { container inner { leaf b { type string; } } } } }`
	mods := map[string]string{"cm": cm}
	for _, star := range []string{"", "**"} {
		typeErr := "E system.limits" + star + " b Field 'b' has invalid type string, expected int16"
		rangeErr := "E system.limits" + star + " b Field 'b' value is out of range"
		t.Run("Q6 prior group bound elsewhere"+star, func(t *testing.T) {
			wantFindings(t, `<group name="system.limits" yang="cm:system/other/inner">
b {{ b }}
</group>
<group name="system.limits`+star+`" yang="cm:system/limits">
<group name="_">
  mtu {{ mtu | to_int }}
</group>
</group>`, mods, one("b zzz\n  mtu 7\n"), typeErr, rangeErr,
				// The first group, bound to other/inner, is judged by its
				// binding: mtu, which the other group wrote into its map,
				// is no field there (#733 round 2).
				"W system.limits mtu Field 'mtu' not defined in YANG schema")
		})
		t.Run("prior unbound group"+star, func(t *testing.T) {
			wantFindings(t, `<group name="system.limits">
b {{ b }}
</group>
<group name="system.limits`+star+`" yang="cm:system/limits">
<group name="_">
  mtu {{ mtu | to_int }}
</group>
</group>`, mods, one("b zzz\n  mtu 7\n"), typeErr, rangeErr)
		})
		t.Run("prior group bound to the same node"+star, func(t *testing.T) {
			wantFindings(t, `<group name="system.limits" yang="cm:system/limits">
b {{ b }}
</group>
<group name="system.limits`+star+`" yang="cm:system/limits">
<group name="_">
  mtu {{ mtu | to_int }}
</group>
</group>`, mods, one("b zzz\n  mtu 7\n"),
				"E system.limits b Field 'b' has invalid type string in item 0, expected int16",
				"E system.limits b Field 'b' value is out of range in item 0")
		})
	}
}

// #711 round 3, N-a for #706's "**" merges of a group with lines: a value
// the map held before is left to the check that validated it only when
// that check was at the group's schema node.
func TestYANGMergePriorValueSchemaNode(t *testing.T) {
	const cm = `module cm { yang-version 1.1; namespace "urn:cm"; prefix cm;
  container system { config false;
    container limits { leaf mtu { type int16; } leaf b { type int16; } }
    container other { container inner { leaf b { type string; } } } } }`
	mods := map[string]string{"cm": cm}
	const merge = `<group name="system.limits**" yang="cm:system/limits">
mtu {{ mtu | to_int }}
</group>`
	const typeErr, rangeErr = "E system.limits** b Field 'b' has invalid type string, expected int16", "E system.limits** b Field 'b' value is out of range"
	t.Run("prior group bound elsewhere", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="cm:system/other/inner">
b {{ b }}
</group>
`+merge, mods, one("b zzz\nmtu 7\n"), typeErr, rangeErr,
			"W system.limits mtu Field 'mtu' not defined in YANG schema")
	})
	t.Run("prior unbound group", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits">
b {{ b }}
</group>
`+merge, mods, one("b zzz\nmtu 7\n"), typeErr, rangeErr)
	})
	t.Run("prior group bound to the same node", func(t *testing.T) {
		wantFindings(t, `<group name="system.limits" yang="cm:system/limits">
b {{ b }}
</group>
`+merge, mods, one("b zzz\nmtu 7\n"),
			"E system.limits b Field 'b' has invalid type string in item 0, expected int16",
			"E system.limits b Field 'b' value is out of range in item 0")
	})
}

// wantFound wants, for each of subs, a finding (findings) that holds it.
func wantFound(t *testing.T, tpl string, mods map[string]string, inputs gottp.Inputs, subs ...string) {
	t.Helper()
	got := findings(t, tpl, mods, inputs)
	for _, sub := range subs {
		if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, sub) }) {
			t.Errorf("want a finding with %q, got:\n  %s", sub, strings.Join(got, "\n  "))
		}
	}
}

// pinMod is the #711 round-4 review's schema for B8.
const pinMod = `module pm { yang-version 1.1; namespace "urn:pm"; prefix pm;
  container system { config false; container limits { leaf mtu { type int16; } leaf b { type int16; }
    container inner { leaf a { type int16; } } } } }`

// #711 round 4, B8: a value a bound group saved and an unbound group then
// changed in place is checked by a later check of the map, as it is.
func TestYANGLinelessValueChangedAfterItsCheck(t *testing.T) {
	pm := map[string]string{"pm": pinMod}
	const first = `<group name="system.limits" yang="pm:system/limits">
b {{ b | to_int }}
</group>
<group name="system">
<group name="limits._">
bx {{ b }}
</group>
</group>
`
	t.Run("then a lineless group", func(t *testing.T) {
		wantFound(t, first+`<group name="system.limits" yang="pm:system/limits">
<group name="_">
  mtux {{ mtu | to_int }}
</group>
</group>`, pm, one("b 5\nbx zzz\n  mtux 7\n"), " b Field 'b' has invalid type string")
	})
	t.Run("then a ** group with lines", func(t *testing.T) {
		wantFound(t, first+`<group name="system.limits**" yang="pm:system/limits">
mtux {{ mtu | to_int }}
</group>`, pm, one("b 5\nbx zzz\nmtux 7\n"), " b Field 'b' has invalid type string")
	})
	t.Run("T2 a map inside, then a lineless group", func(t *testing.T) {
		wantFound(t, `<group name="system.limits.inner" yang="pm:system/limits/inner">
a {{ a | to_int }}
</group>
<group name="system">
<group name="limits.inner._">
ax {{ a }}
</group>
</group>
<group name="system.limits" yang="pm:system/limits">
<group name="_">
  mtux {{ mtu | to_int }}
</group>
</group>`, pm, one("a 5\nax zzz\n  mtux 7\n"), " a Field 'a' has invalid type string")
	})
}

// #711 round 4, B9: a list whose entries two bound groups saved has its
// keys compared by a later check of the map holding it.
func TestYANGLinelessListFromTwoGroups(t *testing.T) {
	um := map[string]string{"um": `module um { yang-version 1.1; namespace "urn:um"; prefix um;
  container system { config true; container limits { leaf mtu { type int16; }
    list lim { key id; leaf id { type uint8; } leaf v { type int16; } } } } }`}
	const two = `<group name="system.limits.lim*" yang="um:system/limits/lim">
lim {{ id | to_int }} {{ v | to_int }}
</group>
<group name="system.limits.lim*" yang="um:system/limits/lim">
lom {{ id | to_int }} {{ v | to_int }}
</group>
`
	const dup = "List 'lim' has 1 entry that repeats the key (id)"
	t.Run("U1 then a ** group with lines", func(t *testing.T) {
		wantFound(t, two+`<group name="system.limits**" yang="um:system/limits">
mtux {{ mtu | to_int }}
</group>`, um, one("lim 1 5\nlom 1 6\nmtux 7\n"), dup)
	})
	t.Run("U2 then a lineless group", func(t *testing.T) {
		wantFound(t, two+`<group name="system.limits" yang="um:system/limits">
<group name="_">
  mtux {{ mtu | to_int }}
</group>
</group>`, um, one("lim 1 5\nlom 1 6\n  mtux 7\n"), dup)
	})
}

// #711 round 5: a lineless group's map is validated when its child groups
// saved a record, even one that leaves the map as it was (the same value
// saved again), not only when the map's values changed.
func TestYANGLinelessChildReSavesSameValue(t *testing.T) {
	pm := map[string]string{"pm": pinMod}
	const bad = " b Field 'b' has invalid type string, expected int16"
	t.Run("L6 a group bound elsewhere saved it first", func(t *testing.T) {
		om := map[string]string{"om": `module om { yang-version 1.1; namespace "urn:om"; prefix om;
  container system { config false;
    container limits { container inner { leaf b { type int16; } } }
    container other { container inner { leaf b { type string; } } } } }`}
		wantFound(t, `<group name="system.limits.inner" yang="om:system/other/inner">
bx {{ b }}
</group>
<group name="system.limits.inner" yang="om:system/limits/inner">
<group name="_">
by {{ b }}
</group>
</group>`, om, one("bx zzz\nby zzz\n"), bad)
	})
	t.Run("L1 an unbound group saved it first", func(t *testing.T) {
		wantFound(t, `<group name="system.limits">
bx {{ b }}
</group>
<group name="system.limits" yang="pm:system/limits">
<group name="_">
by {{ b }}
</group>
</group>`, pm, one("bx zzz\nby zzz\n"), bad)
	})
	t.Run("L3 nested lineless group", func(t *testing.T) {
		wantFound(t, `<group name="system">
<group name="limits">
bx {{ b }}
</group>
</group>
<group name="system" yang="pm:system">
<group name="limits" yang="pm:system/limits">
<group name="_">
by {{ b }}
</group>
</group>
</group>`, pm, one("bx zzz\nby zzz\n"), bad)
	})
	t.Run("untouched: no child record, no check of its own", func(t *testing.T) {
		// The lineless group checks nothing, but the place is the bound
		// group's, so its value is checked as the output has it (#734).
		wantFindings(t, `<group name="system.limits">
bx {{ b }}
</group>
<group name="system.limits" yang="pm:system/limits">
<group name="_">
by {{ b }}
</group>
</group>`, pm, one("bx zzz\n"),
			"E system.limits"+bad+"; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits' (unbound)",
			"E system.limits b Field 'b' value is out of range; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits' (unbound)")
	})
}
