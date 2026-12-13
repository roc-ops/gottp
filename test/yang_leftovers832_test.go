package test

import "testing"

// #832 (2): a bound list's entry path under a bound container whose
// list an unbound group's record sits in beside the entry map: the
// container's check reads neither as its own (false findings on base).
func TestYANGLiteralEntryUnderBoundTop832(t *testing.T) {
	const g = "top.two.{{ a }}.{{ c }}"
	top := grp812("top", "le:top", "t {{ name }}")
	bound := grp812(g, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
	unb := grp812("top.two", "", "n {{ m }}")
	runLE812(t, []klCase{
		{"the issue", top + "\n" + bound + "\n" + unb, "t x\nb 1 x mm\nn mm\n",
			[]string{nr812(g, "top.two[1].m", "\"mm\"", "two", "top.two")}},
		{"without the unbound group: valid", top + "\n" + bound, "t x\nb 1 x mm\n", nil},
	})
}

// #832 (3): a bound formatted entry path and an unbound path with the same
// text both save there: the key is the formatted text, never a name.
func TestYANGLiteralEntrySameFormattedText832(t *testing.T) {
	const fg = "top.ent.{{ name | upper }}"
	b := grp812(fg, "le:top/ent", "b {{ name }} {{ v | to_int }}")
	u := grp812(fg, "", "n {{ v | to_int }}")
	runLE812(t, []klCase{
		{"bound first: valid", b + "\n" + u, "b e1 5\nn 5\n", nil},
		{"unbound first: valid", u + "\n" + b, "n 5\nb e1 5\n", nil},
		{"bound first: a bad value", b + "\n" + u, "b e1 5\nn 99999\n",
			[]string{"E " + fg + " v Field 'v' value is out of range in item 1 @Default_Input:2"}},
		{"unbound first: a bad value", u + "\n" + b, "n 99999\nb e1 5\n",
			[]string{"E " + fg + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
	})
}

// #832 (4): an unbound literal entry saved first where a bound path's own
// keys then save: the keys are the path's.
func TestYANGLiteralEntryLiteralFirst832(t *testing.T) {
	const g = "top.two.{{ a }}.{{ c }}"
	u := grp812("top.two.1.x", "", "n {{ m }}")
	star := grp812(g+"*", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
	runLE812(t, []klCase{
		{"star", u + "\n" + star, "n mm\nb 1 x mm\n", []string{
			"E " + g + "* two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1",
			"W " + g + "* two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\"); YANG requires them to differ @Default_Input:2",
		}},
		{"one key, star", grp812("top.ent.e1", "", "n {{ v | to_int }}") + "\n" + grp812("top.ent.{{ name }}*", "le:top/ent", "b {{ name }} {{ v | to_int }}"), "n 5\nb e1 5\n", []string{
			"E top.ent.{{ name }}* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1",
			"W top.ent.{{ name }}* ent List 'ent' has 1 entry that repeats the key (name) of an earlier entry of the same list (first: entry 'e1' repeats entry 'e1', name=\"e1\"); YANG requires them to differ @Default_Input:2",
		}},
	})
}

// #832 (5): the unbound group saves first where a bound path whose keys
// are all formatted saves after it.
func TestYANGLiteralEntryAllFormattedFirst832(t *testing.T) {
	const g = "top.two.{{ a | upper }}.{{ c | upper }}"
	b := grp812(g, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
	runLE812(t, []klCase{
		{"same text first: valid", grp812(g, "", "n {{ m }}") + "\n" + b, "n mm\nb 1 x mm\n", nil},
		{"through it first: valid", grp812(g+".cfg", "", "n {{ q | to_int }}") + "\n" + b, "n 5\nb 1 x mm\n", nil},
		{"through it after: valid", b + "\n" + grp812(g+".cfg", "", "n {{ q | to_int }}"), "b 1 x mm\nn 5\n", nil},
		{"one formatted, same text first: valid", grp812("top.two.{{ a | upper }}.{{ c }}", "", "n {{ c }} {{ m }}") + "\n" + grp812("top.two.{{ a | upper }}.{{ c }}", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}"), "n x mm\nb 1 x mm\n", nil},
	})
}

// #832 (1): a literal key segment under a formatted segment, in a record
// an unbound group saved beside a bound entry: its text is the key's
// value, checked as the all-literal path's is.
func TestYANGLiteralKeyUnderFormatted832(t *testing.T) {
	const g = "top.two.{{ a | upper }}.x"
	const g3 = "top.three.{{ a | upper }}.x.{{ c }}"
	cbad := func(g, f, at string) string {
		return "E " + g + " " + f + " Field '" + f + "' value \"9y\" does not match pattern '[a-z].*'; at '" + at + "'" + leAt + ", saved by group '" + at + "' (unbound) @:0"
	}
	bound := grp812(g, "le:top/two", "b {{ a | to_int }} {{ m }}")
	star := grp812(g+"*", "le:top/two", "b {{ a | to_int }} {{ m }}")
	three := grp812(g3, "lt:top/three", "b {{ a | to_int }} {{ c }} {{ m }}")
	runLE812(t, []klCase{
		{"the issue", bound + "\n" + grp812("top.two.{{ a | upper }}.9y", "", "n {{ m }}"), "b 1 mm\nn mm\n",
			[]string{cbad(g, "c", "top.two.{{ a | upper }}.9y")}},
		{"the issue: valid", bound + "\n" + grp812("top.two.{{ a | upper }}.y", "", "n {{ m }}"), "b 1 mm\nn mm\n", nil},
		{"star", star + "\n" + grp812("top.two.{{ a | upper }}.9y", "", "n {{ m }}"), "b 1 mm\nn mm\n", []string{
			cbad(g+"*", "c", "top.two.{{ a | upper }}.9y"),
			"E " + g + "* two Field 'two' entry '{{ a | upper }}.x' has an array, expected an object @Default_Input:1",
		}},
		{"three keys", three + "\n" + grp812("top.three.{{ a | upper }}.9y.z", "", "n {{ m }}"), "b 1 z mm\nn mm\n",
			[]string{cbad(g3, "b", "top.three.{{ a | upper }}.9y.z")}},
		{"three keys: valid", three + "\n" + grp812("top.three.{{ a | upper }}.y.z", "", "n {{ m }}"), "b 1 z mm\nn mm\n", nil},
	})
}

// #832 review: a "**" group's records are records, not the holders a path
// through the key made, though no group is noted as saving them: one that
// lacks a mandatory leaf is reported, as with a plain or "*" path.
func TestYANGLiteralEntryDoubleStarRecord832(t *testing.T) {
	const fx = "top.two.{{ a | upper }}.x"
	const fc = "top.two.{{ a | upper }}.{{ c | upper }}"
	mMiss := func(g string) string { return "E " + g + " m Required field 'm' is missing in item 0 @:0" }
	runLE812(t, []klCase{
		{"formatted key", grp812(fx+"**", "", "pb {{ v | to_int }}") + "\n" + grp812(fx, "le:top/two", "pc {{ a | to_int }} {{ m }}"),
			"pb 6\npc 7 nn\n", []string{mMiss(fx)}},
		{"all keys formatted", grp812(fc+"**", "", "pb {{ v | to_int }}") + "\n" + grp812(fc, "le:top/two", "pc {{ a | to_int }} {{ c }} {{ m }}"),
			"pb 6\npc 7 x nn\n", []string{mMiss(fc)}},
		{"literal keys", grp812("top.two.1.x**", "", "pb {{ v | to_int }}") + "\n" + grp812("top.two.1.x", "le:top/two", "pc {{ m }}"),
			"pb 5\npc mm\n", []string{
				mMiss("top.two.1.x"),
				"E top.two.1.x two Field 'two' entry '1.x' has an array, expected an object @:0",
				"W top.two.1.x  1 of 2 entries of list 'two' in the output repeat the key (a c) of an earlier entry (first: entry 1 repeats entry 0, a=1, c=\"x\"); YANG requires them to differ @:0",
			}},
		{"variable keys", grp812("top.two.1.x**", "", "pb {{ v | to_int }}") + "\n" + grp812("top.two.{{ a }}.{{ c }}", "le:top/two", "pc {{ a | to_int }} {{ c }} {{ m }}"),
			"pb 5\npc 1 x mm\n", []string{
				mMiss("top.two.{{ a }}.{{ c }}"),
				"E top.two.{{ a }}.{{ c }} two Field 'two' entry '1.x' has an array, expected an object @:0",
			}},
	})
}

// #832 review: the keys put back into a holder a path through the key
// made don't hide the path's level error: the records hold no field of
// the bound node.
func TestYANGLiteralEntryLevelErrorKept832(t *testing.T) {
	const g = "top.ent.{{ name }}"
	runLE812(t, []klCase{
		{"nested path through a literal entry", grp812("top.ent.e1.sub.{{ id }}", "", "pa {{ id }}") + "\n" + grp812(g, "le:top/ent", "pb {{ name }}"),
			"pb e1\npa s1\n", []string{
				"E " + g + "  YANG path 'le:top/ent' defines none of the fields sub; the path must name the node each match maps to (a list, not its container) @:0",
				"E " + g + " ent Field 'ent' entry 'e1' has an array, expected an object @:0",
				"W " + g + " sub Field 'sub' not defined in YANG schema @:0",
			}},
	})
}
