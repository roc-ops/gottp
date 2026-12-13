package test

import (
	"slices"
	"strings"
	"testing"
)

// #873 (1): an unbound path whose key at the bound list's own key
// position is another formatted text (top.ent.{{ q | upper }} beside a
// bound top.ent.{{ name | upper }} or top.ent.{{ name }}) saves an entry
// of that list: the entry is checked as one, its key, the formatted
// text, never; no "can't be checked" warning on valid output.
func TestYANGLiteralEntryOtherFormattedText873(t *testing.T) {
	const uq = "top.ent.{{ q | upper }}"
	at := at812(uq, uq)
	var cases []klCase
	for _, bg := range []string{"top.ent.{{ name | upper }}", "top.ent.{{ name }}", "top.ent.{{ name | upper }}*", "top.ent.{{ name }}*"} {
		b := grp812(bg, "le:top/ent", "b {{ name }} {{ v | to_int }}")
		u := grp812(uq, "", "n {{ v | to_int }}")
		// A "*" path's records are a list at its key (#752).
		arrAt := func(line string) []string {
			switch bg {
			case "top.ent.{{ name }}*":
				return []string{"E " + bg + " ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:" + line}
			case "top.ent.{{ name | upper }}*":
				return []string{"E " + bg + " ent Field 'ent' entry '{{ name | upper }}' has an array, expected an object @Default_Input:" + line}
			}
			return nil
		}
		arr := arrAt("1")
		w := func(fs ...string) []string { return append(append([]string(nil), arr...), fs...) }
		w2 := func(fs ...string) []string { return append(arrAt("2"), fs...) }
		bad := "E " + bg + " v Field 'v' value is out of range" + at
		cases = append(cases,
			klCase{bg + ": valid", b + "\n" + u, "b e1 5\nn 5\n", w()},
			klCase{bg + ": valid, the unbound group first", u + "\n" + b, "n 5\nb e1 5\n", w2()},
			klCase{bg + ": a bad value", b + "\n" + u, "b e1 5\nn 99999\n", w(bad + " @Default_Input:2")},
			klCase{bg + ": a bad value, the unbound group first", u + "\n" + b, "n 99999\nb e1 5\n", w2(bad + " @Default_Input:1")},
			klCase{bg + ": a field not in the list", b + "\n" + grp812(uq, "", "n {{ zz }}"), "b e1 5\nn 5\n",
				w("W " + bg + " zz Field 'zz' not defined in YANG schema" + at + " @Default_Input:2")},
		)
	}
	runLE812(t, cases)
}

// #873 (3): a record an unbound group saved at a literal entry key where
// a bound path's own records are too (a list there): a key leaf it holds
// that disagrees with the path's key is reported, as for a record alone
// there.
func TestYANGLiteralEntryKeyDisagrees873(t *testing.T) {
	const g = "top.two.{{ a }}.{{ c }}"
	u := grp812("top.two.1.x", "", "n {{ a | to_int }} {{ c }} {{ m }}")
	dis := func(g, f, held, seg, line string) string {
		return "E " + g + " " + f + " List key '" + f + "' is '" + held + "', but the path segment '" + seg + "' keys this entry in the output" + at812("top.two.1.x", "top.two.1.x") + " @Default_Input:" + line
	}
	arr := func(g, line string) string {
		return "E " + g + " two Field 'two' entry '1.x' has an array, expected an object @Default_Input:" + line
	}
	rep := func(g, at string) string {
		return "W " + g + " two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\"); YANG requires them to differ @" + at
	}
	runLE812(t, []klCase{
		{"the issue", grp812(g+"*", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}") + "\n" + u, "b 1 x mm\nn 2 y mm\n",
			[]string{arr(g+"*", "1"), rep(g+"*", ":0"), dis(g+"*", "a", "2", "1", "2"), dis(g+"*", "c", "y", "x", "2")}},
		{"the record saved first", u + "\n" + grp812(g+"*", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}"), "n 2 y mm\nb 1 x mm\n",
			[]string{arr(g+"*", "1"), rep(g+"*", "Default_Input:2"), dis(g+"*", "a", "2", "1", "1"), dis(g+"*", "c", "y", "x", "1")}},
		{"plain", grp812(g, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}") + "\n" + u, "b 1 x mm\nn 2 y mm\n",
			[]string{arr(g, "1"), dis(g, "a", "2", "1", "2"), dis(g, "c", "y", "x", "2")}},
		{"one key disagrees", grp812(g, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}") + "\n" + u, "b 1 x mm\nn 1 y mm\n",
			[]string{arr(g, "1"), dis(g, "c", "y", "x", "2")}},
		{"the keys agree", grp812(g+"*", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}") + "\n" + u, "b 1 x mm\nn 1 x mm\n",
			[]string{arr(g+"*", "1"), rep(g+"*", "Default_Input:2")}},
	})
	// A bound group whose own path is the literal entry checks the records
	// there itself: the disagreement is reported once, not again as a
	// merged record's (#873 review r898b).
	lit := func(f, held, seg, line string) string {
		return "E top.two.1.x " + f + " List key '" + f + "' is '" + held + "', but the path segment '" + seg + "' keys this entry in the output @Default_Input:" + line
	}
	runLE812(t, []klCase{
		{"a bound literal group at the entry", grp812("top.two.1.x", "", "pa {{ m }} {{ a | to_int }}") + "\n" + grp812("top.two.1.x", "le:top/two", "pb {{ m }}"), "pa mm 7\npb nn\n",
			[]string{arr("top.two.1.x", "1"), lit("a", "7", "1", "1")}},
		{"a bound literal group first, two keys", grp812("top.two.1.x", "le:top/two", "pb {{ m }}") + "\n" + grp812("top.two.1.x", "", "pa {{ m }} {{ a | to_int }} {{ c }}"), "pb nn\npa mm 7 y\n",
			[]string{arr("top.two.1.x", "1"), lit("a", "7", "1", "2"), lit("c", "y", "x", "2")}},
	})
}

// #873 (4): a bound path whose list keys end in literal key segments after
// a formatted or dynamic one (top.two.{{ a | upper }}.x, top.two.{{ a }}.x)
// beside an unbound literal entry (top.two.3.x): the entry ends at the
// path's end all the same; no false "List key 'a' is missing", and a bad
// value at the unbound entry's key is still reported.
func TestYANGLiteralEntryLitKeysAfter873(t *testing.T) {
	var cases []klCase
	for _, bg := range []string{"top.two.{{ a | upper }}.x", "top.two.{{ a }}.x"} {
		b := grp812(bg, "le:top/two", "b {{ a | to_int }} {{ m }}")
		u := func(seg string) string { return grp812("top.two."+seg+".x", "", "n {{ m }}") }
		at := func(seg string) string { return at812("top.two."+seg+".x", "top.two."+seg+".x") + " @:0" }
		cases = append(cases,
			klCase{bg + ": valid", b + "\n" + u("3"), "b 1 mm\nn mm\n", nil},
			klCase{bg + ": valid, the unbound group first", u("3") + "\n" + b, "n mm\nb 1 mm\n", nil},
			klCase{bg + ": a key out of range", b + "\n" + u("300"), "b 1 mm\nn mm\n", []string{"E " + bg + " a Field 'a' value is out of range" + at("300")}},
			klCase{bg + ": a key of another type", b + "\n" + u("zz"), "b 1 mm\nn mm\n", []string{"E " + bg + " a Field 'a' has invalid type string, expected uint8" + at("zz")}},
			klCase{bg + ": a mandatory leaf missing", b + "\n" + grp812("top.two.3.x", "", "n {{ v | to_int }}"), "b 1 mm\nn 5\n", []string{"E " + bg + " m Required field 'm' is missing" + at("3")}},
		)
	}
	runLE812(t, cases)
}

// #873 (5): a group bound to top, and an unbound group whose path below it
// keys the list two by a formatted segment (top.two.{{ a | upper }}.x):
// the formatted text is a key of the list's map all the same, its text,
// never a value; no false "two/m" or missing key on valid output, and the
// record's own faults are reported.
func TestYANGLiteralEntryFormattedUnderBound873(t *testing.T) {
	top := grp812("top", "le:top", "pa {{ name }}")
	u := func(p, line string) string { return top + "\n" + grp812(p, "", line) }
	full := "pb {{ a | to_int }} {{ c }} {{ m }} {{ v | to_int }}"
	runLE812(t, []klCase{
		{"formatted first key: valid", u("top.two.{{ a | upper }}.x", full), "pa e2\npb 1 x mm 5\n", nil},
		{"formatted first key, dynamic last: valid", u("top.two.{{ a | upper }}.{{ c }}", full), "pa e2\npb 1 x mm 5\n", nil},
		{"both formatted: valid", u("top.two.{{ a | upper }}.{{ c | upper }}", full), "pa e2\npb 1 x mm 5\n", nil},
		{"a bad value", u("top.two.{{ a | upper }}.x", full), "pa e2\npb 1 x mm 99999\n", []string{"E top v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"a mandatory leaf missing", u("top.two.{{ a | upper }}.x", "pb {{ v | to_int }}"), "pa e2\npb 5\n", []string{"E top m Required field 'two/m' is missing in item 0 @:0"}},
		{"a bad literal key", u("top.two.{{ a | upper }}.9y", full), "pa e2\npb 1 x mm 5\n", []string{
			"E top c Field 'c' value \"9y\" does not match pattern '[a-z].*' in item 0 @:0",
			"E top c List key 'c' is 'x', but the path segment '9y' keys this entry in the output @Default_Input:2"}},
		{"a key of another type", u("top.two.{{ a | upper }}.x", "pb {{ a }} {{ c }} {{ m }}"), "pa e2\npb 1 x mm\n", []string{"E top a Field 'a' has invalid type string in item 0, expected uint8 @Default_Input:2"}},
	})
}

// A formatted key of a list bound under a bound container is read as the
// list's entries only where no other group saves through that map: a
// holder (….x.cfg) and a record there merge into a list that the node
// above can't tell from an array, so that map is read as before, and the
// list group's own findings keep their paths (#873 review).
func TestYANGLiteralEntryFormattedBoundUnderBound873(t *testing.T) {
	top := grp812("top", "le:top", "pa {{ name }}")
	lst := func(body string) string { return grp812("top.two.{{ a | upper }}.x", "le:top/two", body) }
	full := lst("pc {{ a | to_int }} {{ m }}")
	cfg := grp812("top.two.{{ a | upper }}.x.cfg", "", "pb {{ q | to_int }}")
	before := []string{
		"E top m Required field 'two/m' is missing @:0",
		"W top a List key 'a' is missing; YANG requires it in instance data @:0",
		"W top c List key 'c' is missing; YANG requires it in instance data @:0",
		"W top {{ a | upper }} Field '{{ a | upper }}' not defined in YANG schema @:0",
	}
	runLE812(t, []klCase{
		{"alone: valid", top + "\n" + full, "pa e1\npc 7 nn\n", nil},
		{"alone: m missing", top + "\n" + lst("pc {{ a | to_int }}"), "pa e1\npc 7\n", []string{"E top.two.{{ a | upper }}.x m Required field 'm' is missing in item 0 @Default_Input:2"}},
		{"holder first: as before", top + "\n" + cfg + "\n" + full, "pa e1\npb 3\npc 7 nn\n", before},
		{"record first: as before", top + "\n" + cfg + "\n" + full, "pa e1\npc 7 nn\npb 3\n", before},
		{"holder and two records: as before", top + "\n" + cfg + "\n" + full, "pa e1\npb 3\npc 7 nn\npc 8 mm\n", before},
		{"holder and a record missing m", top + "\n" + cfg + "\n" + lst("pc {{ a | to_int }}"), "pa e1\npb 3\npc 7\n", append([]string{
			"E top.two.{{ a | upper }}.x m Required field 'm' is missing in item 0 @:0",
			"E top.two.{{ a | upper }}.x m Required field 'm' is missing in item 0 @Default_Input:3"}, before...)},
		{"unbound list with a holder: as before", top + "\n" + cfg + "\n" + grp812("top.two.{{ a | upper }}.x", "", "pc {{ a | to_int }} {{ m }}"), "pa e1\npb 3\npc 7 nn\n", before},
	})
}

// Two faults of one bound list, at two entries under a bound top saved by
// other groups through the formatted key's map, keep a finding each with
// its path (#873 review: they had merged into one).
func TestYANGLiteralEntryFormattedTwoFaults873(t *testing.T) {
	tpl := grp812("top.two.{{ a | upper }}.{{ q }}", "", "pa {{ q }}") + "\n" +
		grp812("top.two.{{ a | upper }}.{{ c }}", "le:top/two", "pb {{ a | to_int }} {{ c }} {{ m }}") + "\n" +
		grp812("top", "le:top", "pc {{ name }}") + "\n" +
		grp812("top.two.{{ a | upper }}.{{ c }}**", "", "pe {{ v | to_int }}")
	got := govFindingsIn(t, tpl, one("pa e1\npb 1 x mm\npc e1\npc e1\npe 6\n"), map[string]string{"le": leMod})
	for _, w := range []string{
		"E top.two.{{ a | upper }}.{{ c }} m Required field 'm' is missing; at 'top[0].two.{{ a | upper }}.e1' in the output of input 'Default_Input', saved by group 'top.two.{{ a | upper }}.{{ q }}' (unbound) @:0",
		"E top.two.{{ a | upper }}.{{ c }} m Required field 'm' is missing; at 'top[2].two.{{ a | upper }}.x' in the output of input 'Default_Input' @:0",
	} {
		if n := slices.Index(got, w); n < 0 {
			t.Errorf("missing %s\nfindings:\n  %s", w, strings.Join(got, "\n  "))
		}
	}
	for _, g := range got {
		if strings.Contains(g, "has an array") || strings.Contains(g, "in item") {
			t.Errorf("unexpected %s", g)
		}
	}
}
