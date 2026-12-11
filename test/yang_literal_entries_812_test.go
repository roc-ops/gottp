package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #812: leftovers of #811 around literal list entries (the leMod,
// leNest and leThree schemas, and lxMod, leNest with a mandatory leaf
// and a third level).
//
//  1. A record at the map of a list with several keys beside a bound
//     path whose own keys are all variables (top.two.{{ a }}.{{ c }}):
//     not a record where an entry is (#742), as beside {{ a }}.x.
//  2. Entries beside a bound path with a formatted key segment
//     ({{ name | upper }}): a key of the map all the same, whose
//     siblings are the list's entries; the formatted key is never
//     checked or compared.
//  3. An unbound path through another entry of a list a bound path keys
//     with a variable (top.ent.e2.sub.s0 beside top.ent.{{ name }}), or
//     into a deeper list: the entry is the list's, and checked.
//  4. The same through another entry of a list a bound path names by a
//     literal key (top.ent.e2.sub.s0 beside top.ent.e1).
//  5. A formatted key above a nested bound list is not checked as a key
//     leaf's value.

const lxMod = `module lx { yang-version 1.1; namespace "urn:lx"; prefix lx;
  container top { config false;
    list ent { key name;
      leaf name { type string { pattern 'e[0-9]+'; } }
      leaf v { type int16; }
      list sub { key id;
        leaf id { type string { pattern 's[0-9]+'; } }
        leaf v { type int16; } leaf m { type string; mandatory true; }
        list deep { key k;
          leaf k { type string { pattern 'k[0-9]+'; } }
          leaf v { type int16; } } } } }
}`

func runLE812(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"le": leMod, "ln": leNest, "lt": leThree, "lx": lxMod})
}

// grp812 is a group at path, bound to yang when it is set, holding body.
func grp812(path, yang, body string) string {
	y := ""
	if yang != "" {
		y = " yang=\"" + yang + "\""
	}
	return "<group name=\"" + path + "\"" + y + ">\n" + body + "\n</group>"
}

// at812 is a finding's note: at where in the output, saved by the
// unbound group g.
func at812(where, g string) string {
	return "; at '" + where + "'" + leAt + ", saved by group '" + g + "' (unbound)"
}

// nr812 is #742's finding about the value v at where, beside the bound
// group g, saved by the unbound group u, where an entry of list is.
func nr812(g, where, v, list, u string) string {
	return "E " + g + "  '" + where + "'" + leAt + " is " + v + ", not a record, where YANG has an entry of the list '" + list + "' there, saved by group '" + u + "' (unbound) @:0"
}

// #812 (1): a record at the map of a list whose bound path's own keys
// are all variables.
func TestYANGLiteralEntryAllDynamicKeys812(t *testing.T) {
	const g = "top.two.{{ a }}.{{ c }}"
	bound := grp812(g, "le:top/two", "b {{ a }} {{ c }} {{ m }}")
	unb := grp812("top.two", "", "n {{ m }} {{ v | to_int }}")
	star := grp812(g+"*", "le:top/two", "b {{ a }} {{ c }} {{ m }}")
	const in = "b 1 x mm\nn mm 99999\n"
	runLE812(t, []klCase{
		{"the issue", bound + "\n" + unb, in,
			[]string{nr812(g, "top.two[1].m", "\"mm\"", "two", "top.two"), nr812(g, "top.two[1].v", "99999", "two", "top.two")}},
		{"the record saved first", unb + "\n" + bound, in,
			[]string{nr812(g, "top.two.m", "\"mm\"", "two", "top.two"), nr812(g, "top.two.v", "99999", "two", "top.two")}},
		{"'*'", star + "\n" + unb, in,
			[]string{nr812(g+"*", "top.two[1].m", "\"mm\"", "two", "top.two"), nr812(g+"*", "top.two[1].v", "99999", "two", "top.two"),
				"E " + g + "* two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1"}},
		{"'*', the record saved first", unb + "\n" + star, in,
			[]string{nr812(g+"*", "top.two.m", "\"mm\"", "two", "top.two"), nr812(g+"*", "top.two.v", "99999", "two", "top.two"),
				"E " + g + "* two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1"}},
		{"three keys", grp812("top.three.{{ a }}.{{ b }}.{{ c }}", "lt:top/three", "b {{ a }} {{ b }} {{ c }} {{ m }}") + "\n" + grp812("top.three", "", "n {{ m }}"), "b 1 x y mm\nn mm\n",
			[]string{nr812("top.three.{{ a }}.{{ b }}.{{ c }}", "top.three[1].m", "\"mm\"", "three", "top.three")}},
		{"a formatted first key", grp812("top.two.{{ a | upper }}.{{ c }}", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}") + "\n" + unb, in,
			[]string{nr812("top.two.{{ a | upper }}.{{ c }}", "top.two[1].m", "\"mm\"", "two", "top.two"), nr812("top.two.{{ a | upper }}.{{ c }}", "top.two[1].v", "99999", "two", "top.two")}},
		// Valid controls, and the bound group's own findings as before.
		{"the bound path alone: valid", bound, "b 1 x mm\nb 2 y mm\n", nil},
		{"an entry beside it: valid", bound + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 x mm\nn mm 5\n", nil},
		{"an entry beside it: a bad value", bound + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 x mm\nn mm 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at812("top.two.2.y", "top.two.2.y") + " @Default_Input:2"}},
		{"an entry beside it: a bad key", bound + "\n" + grp812("top.two.2.9y", "", "n {{ m }}"), "b 1 x mm\nn mm\n",
			[]string{"E " + g + " c Field 'c' value \"9y\" does not match pattern '[a-z].*'" + at812("top.two.2.9y", "top.two.2.9y") + " @:0"}},
		{"an entry beside it: a key leaf disagreeing", bound + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ a | to_int }}"), "b 1 x mm\nn mm 3\n",
			[]string{"E " + g + " a List key 'a' is '3', but the path segment '2' keys this entry in the output" + at812("top.two.2.y", "top.two.2.y") + " @Default_Input:2"}},
		{"an entry beside it: a missing mandatory leaf", bound + "\n" + grp812("top.two.2.y", "", "n {{ v | to_int }}"), "b 1 x mm\nn 5\n",
			[]string{"E " + g + " m Required field 'm' is missing" + at812("top.two.2.y", "top.two.2.y") + " @:0"}},
		{"the bound record's bad key, as before", bound, "b 300 x mm\n",
			[]string{"E " + g + " a Field 'a' value is out of range in item 0 @Default_Input:1"}},
		{"the bound record's missing leaf, as before", grp812(g, "le:top/two", "b {{ a }} {{ c }}"), "b 1 x\n",
			[]string{"E " + g + " m Required field 'm' is missing in item 0 @Default_Input:1"}},
		{"per_input", bound + "\n" + unb, gottp.Inputs{"i1": "b 1 x mm\n", "i2": "b 1 x mm\nn mm 5\n"},
			[]string{"E " + g + "  'top.two[1].m' in the output of input 'i2' is \"mm\", not a record, where YANG has an entry of the list 'two' there, saved by group 'top.two' (unbound) @:0",
				"E " + g + "  'top.two[1].v' in the output of input 'i2' is 5, not a record, where YANG has an entry of the list 'two' there, saved by group 'top.two' (unbound) @:0"}},
		{"per_template", perTemplate777(bound + "\n" + unb), gottp.Inputs{"i1": "b 1 x mm\n", "i2": "n mm 5\n"},
			[]string{"E " + g + "  'top.two[1].m' in the output is \"mm\", not a record, where YANG has an entry of the list 'two' there, saved by group 'top.two' (unbound) @:0",
				"E " + g + "  'top.two[1].v' in the output is 5, not a record, where YANG has an entry of the list 'two' there, saved by group 'top.two' (unbound) @:0"}},
	})
}

// #812 (2): entries beside a bound path with a formatted key segment.
func TestYANGLiteralEntryFormattedSegment812(t *testing.T) {
	const g = "top.ent.{{ name | upper }}"
	ent := func(path string) string { return grp812(path, "le:top/ent", "b {{ name }} {{ v | to_int }}") }
	e2 := func(body string) string { return grp812("top.ent.e2", "", body) }
	arr := "E " + g + "* ent Field 'ent' entry '{{ name | upper }}' has an array, expected an object @Default_Input:1"
	const g2 = "top.two.{{ a | upper }}.x*"
	two := grp812(g2, "le:top/two", "b {{ a | to_int }} {{ m }}")
	arr2 := "E " + g2 + " two Field 'two' entry '{{ a | upper }}.x' has an array, expected an object @Default_Input:1"
	const g3 = "top.two.1.{{ c | upper }}*"
	one := grp812(g3, "le:top/two", "b {{ c }} {{ m }}")
	arr3 := "E " + g3 + " two Field 'two' entry '1.{{ c | upper }}' has an array, expected an object @Default_Input:1"
	runLE812(t, []klCase{
		// One key.
		{"the issue", ent(g) + "\n" + e2("n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		{"the issue: valid", ent(g) + "\n" + e2("n {{ v | to_int }}"), "b e1 5\nn 5\n", nil},
		{"the entry saved first", e2("n {{ v | to_int }}") + "\n" + ent(g), "b e1 5\nn 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		{"'*'", ent(g+"*") + "\n" + e2("n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{arr, "E " + g + "* v Field 'v' value is out of range" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		{"'*': valid but for the array", ent(g+"*") + "\n" + e2("n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{arr}},
		{"'**'", ent(g+"**") + "\n" + e2("n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{"E " + g + "** v Field 'v' value is out of range" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		{"a bad key", ent(g) + "\n" + grp812("top.ent.x2", "", "n {{ v | to_int }}"), "b e1 5\nn 5\n",
			[]string{"E " + g + " name Field 'name' value \"x2\" does not match pattern 'e[0-9]+'" + at812("top.ent.x2", "top.ent.x2") + " @:0"}},
		{"a key leaf disagreeing", ent(g) + "\n" + e2("n {{ name }}"), "b e1 5\nn e5\n",
			[]string{"E " + g + " name List key 'name' is 'e5', but the path segment 'e2' keys this entry in the output" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		{"a missing mandatory leaf", grp812("top.req.{{ name | upper }}", "le:top/req", "b {{ name }} {{ m }}") + "\n" + grp812("top.req.r2", "", "n {{ q }}"), "b r1 x\nn 5\n",
			[]string{"E top.req.{{ name | upper }} m Required field 'm' is missing" + at812("top.req.r2", "top.req.r2") + " @:0",
				"W top.req.{{ name | upper }} q Field 'q' not defined in YANG schema" + at812("top.req.r2", "top.req.r2") + " @Default_Input:2"}},
		// The formatted key itself is never checked or compared.
		{"the bound path alone: valid", ent(g), "b e1 5\n", nil},
		{"the bound path alone: a bad value", ent(g), "b e1 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		// Two keys, the first formatted.
		{"two keys: a sibling entry", two + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 mm\nn mm 99999\n",
			[]string{arr2, "E " + g2 + " v Field 'v' value is out of range" + at812("top.two.2.y", "top.two.2.y") + " @Default_Input:2"}},
		{"two keys: a sibling entry, valid", two + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 mm\nn mm 5\n", []string{arr2}},
		{"two keys: a sibling's bad key", two + "\n" + grp812("top.two.300.y", "", "n {{ m }}"), "b 1 mm\nn mm\n",
			[]string{arr2, "E " + g2 + " a Field 'a' value is out of range" + at812("top.two.300.y", "top.two.300.y") + " @:0"}},
		{"two keys: a sibling's key leaf disagreeing", two + "\n" + grp812("top.two.2.y", "", "n {{ m }} {{ a | to_int }}"), "b 1 mm\nn mm 3\n",
			[]string{arr2, "E " + g2 + " a List key 'a' is '3', but the path segment '2' keys this entry in the output" + at812("top.two.2.y", "top.two.2.y") + " @Default_Input:2"}},
		{"two keys: a sibling's missing mandatory leaf", two + "\n" + grp812("top.two.2.y", "", "n {{ v | to_int }}"), "b 1 mm\nn 5\n",
			[]string{arr2, "E " + g2 + " m Required field 'm' is missing" + at812("top.two.2.y", "top.two.2.y") + " @:0"}},
		{"two keys: under the formatted key, a bad c", two + "\n" + grp812("top.two.{{ a | upper }}.y", "", "n {{ m }} {{ c }}"), "b 1 mm\nn mm 9y\n",
			[]string{arr2, "E " + g2 + " c Field 'c' value \"9y\" does not match pattern '[a-z].*'" + at812("top.two.{{ a | upper }}.y", "top.two.{{ a | upper }}.y") + " @Default_Input:2"}},
		{"two keys: under the formatted key, a bad v", two + "\n" + grp812("top.two.{{ a | upper }}.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 mm\nn mm 99999\n",
			[]string{arr2, "E " + g2 + " v Field 'v' value is out of range" + at812("top.two.{{ a | upper }}.y", "top.two.{{ a | upper }}.y") + " @Default_Input:2"}},
		{"two keys: under the formatted key, valid", two + "\n" + grp812("top.two.{{ a | upper }}.y", "", "n {{ m }} {{ v | to_int }}"), "b 1 mm\nn mm 5\n", []string{arr2}},
		{"two keys: the sibling saved first", grp812("top.two.2.y", "", "n {{ m }} {{ v | to_int }}") + "\n" + two, "b 1 mm\nn mm 99999\n",
			[]string{arr2, "E " + g2 + " v Field 'v' value is out of range" + at812("top.two.2.y", "top.two.2.y") + " @Default_Input:2"}},
		// Two keys, the last formatted.
		{"the last key formatted", one + "\n" + grp812("top.two.1.y", "", "n {{ m }} {{ v | to_int }}"), "b x mm\nn mm 99999\n",
			[]string{arr3, "E " + g3 + " v Field 'v' value is out of range" + at812("top.two.1.y", "top.two.1.y") + " @Default_Input:2"}},
		{"the last key formatted: valid", one + "\n" + grp812("top.two.1.y", "", "n {{ m }} {{ v | to_int }}"), "b x mm\nn mm 5\n", []string{arr3}},
		{"the last key formatted: a bad key", one + "\n" + grp812("top.two.1.9y", "", "n {{ m }}"), "b x mm\nn mm\n",
			[]string{arr3, "E " + g3 + " c Field 'c' value \"9y\" does not match pattern '[a-z].*'" + at812("top.two.1.9y", "top.two.1.9y") + " @:0"}},
		{"the last key formatted: a key leaf disagreeing", one + "\n" + grp812("top.two.1.y", "", "n {{ m }} {{ c }}"), "b x mm\nn mm zz\n",
			[]string{arr3, "E " + g3 + " c List key 'c' is 'zz', but the path segment 'y' keys this entry in the output" + at812("top.two.1.y", "top.two.1.y") + " @Default_Input:2"}},
		{"the last key formatted: a missing mandatory leaf", one + "\n" + grp812("top.two.1.y", "", "n {{ v | to_int }}"), "b x mm\nn 5\n",
			[]string{arr3, "E " + g3 + " m Required field 'm' is missing" + at812("top.two.1.y", "top.two.1.y") + " @:0"}},
		{"per_input", ent(g) + "\n" + e2("n {{ v | to_int }}"), gottp.Inputs{"i1": "b e1 5\nn 5\n", "i2": "b e1 5\nn 99999\n"},
			[]string{"E " + g + " v Field 'v' value is out of range; at 'top.ent.e2' in the output of input 'i2', saved by group 'top.ent.e2' (unbound) @i2:2"}},
		{"per_template", perTemplate777(ent(g) + "\n" + e2("n {{ v | to_int }}")), gottp.Inputs{"i1": "b e1 5\n", "i2": "n 99999\n"},
			[]string{"E " + g + " v Field 'v' value is out of range; at 'top.ent.e2' in the output, saved by group 'top.ent.e2' (unbound) @i2:1"}},
	})
}

// #812 (3, 4): an unbound path through another entry of a list a bound
// path keys, into a list below it.
func TestYANGLiteralEntryThroughSibling812(t *testing.T) {
	// A nested entry's finding is at its own place (#811's wording).
	// map reads as.
	in0 := func(g, f, msg, u string, line string) string {
		item := ""
		if strings.HasSuffix(u, "*") && !strings.HasSuffix(u, "**") {
			item = " in item 0" // the record in the '*' list
		}
		return "E " + g + " " + f + " " + msg + item + at812(strings.TrimRight(u, "*"), u) + " @" + line
	}
	type shape struct{ name, g, bound, in string }
	shapes := []shape{
		{"a variable key (3)", "top.ent.{{ name }}", grp812("top.ent.{{ name }}", "lx:top/ent", "b {{ name }} {{ v | to_int }}"), "b e1 5\n"},
		{"a variable key, '*' (3)", "top.ent.{{ name }}*", grp812("top.ent.{{ name }}*", "lx:top/ent", "b {{ name }} {{ v | to_int }}"), "b e1 5\n"},
		{"a literal key (4)", "top.ent.e1", grp812("top.ent.e1", "lx:top/ent", "b {{ v | to_int }}"), "b 5\n"},
		{"a formatted key (4)", "top.ent.{{ name | upper }}", grp812("top.ent.{{ name | upper }}", "lx:top/ent", "b {{ name }} {{ v | to_int }}"), "b e1 5\n"},
	}
	var cases []klCase
	for _, s := range shapes {
		u := func(path, body string) string { return s.bound + "\n" + grp812(path, "", body) }
		var extra []string
		if s.name == "a variable key, '*' (3)" {
			extra = []string{"E " + s.g + " ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"}
		}
		w := func(fs ...string) []string { return append(append([]string(nil), extra...), fs...) }
		// The bound record on line 2.
		first := func(fs ...string) []string {
			out := append([]string(nil), fs...)
			for _, e := range extra {
				out = append(out, strings.Replace(e, "@Default_Input:1", "@Default_Input:2", 1))
			}
			return out
		}
		cases = append(cases,
			klCase{s.name + ": valid", u("top.ent.e2.sub.s0", "c {{ m }} {{ v | to_int }}"), s.in + "c mm 5\n", w()},
			klCase{s.name + ": a bad value", u("top.ent.e2.sub.s0", "c {{ m }} {{ v | to_int }}"), s.in + "c mm 99999\n",
				w(in0(s.g, "v", "Field 'v' value is out of range", "top.ent.e2.sub.s0", "Default_Input:2"))},
			klCase{s.name + ": a bad key", u("top.ent.e2.sub.q0", "c {{ m }}"), s.in + "c mm\n",
				w(in0(s.g, "id", "Field 'id' value \"q0\" does not match pattern 's[0-9]+'", "top.ent.e2.sub.q0", ":0"))},
			klCase{s.name + ": a bad key of the entry", u("top.ent.x2.sub.s0", "c {{ m }}"), s.in + "c mm\n",
				w("E " + s.g + " name Field 'name' value \"x2\" does not match pattern 'e[0-9]+'; at 'top.ent.x2'" + leAt + " (value set by the template, not captured by this record's lines) @:0")},
			klCase{s.name + ": a key leaf disagreeing", u("top.ent.e2.sub.s0", "c {{ m }} {{ id }}"), s.in + "c mm s7\n",
				w("E " + s.g + " id List key 'id' is 's7', but the path segment 's0' keys this entry in the output" + at812("top.ent.e2.sub.s0", "top.ent.e2.sub.s0") + " @Default_Input:2")},
			klCase{s.name + ": a missing mandatory leaf", u("top.ent.e2.sub.s0", "c {{ v | to_int }}"), s.in + "c 5\n",
				w(in0(s.g, "m", "Required field 'sub/m' is missing", "top.ent.e2.sub.s0", ":0"))},
			klCase{s.name + ": '*'", u("top.ent.e2.sub.s0*", "c {{ m }} {{ v | to_int }}"), s.in + "c mm 99999\n",
				w("E "+s.g+" sub Field 'sub' entry 's0' has an array, expected an object"+"; at 'top.ent.e2'"+leAt+"; saved by group 'top.ent.e2.sub.s0*' (unbound) @Default_Input:2",
					in0(s.g, "v", "Field 'v' value is out of range", "top.ent.e2.sub.s0*", "Default_Input:2"))},
			klCase{s.name + ": '**'", u("top.ent.e2.sub.s0**", "c {{ m }} {{ v | to_int }}"), s.in + "c mm 99999\n",
				w(in0(s.g, "v", "Field 'v' value is out of range", "top.ent.e2.sub.s0**", ":0"))},
			klCase{s.name + ": the unbound path saved first", grp812("top.ent.e2.sub.s0", "", "c {{ m }} {{ v | to_int }}") + "\n" + s.bound, "c mm 99999\n" + s.in,
				first(in0(s.g, "v", "Field 'v' value is out of range", "top.ent.e2.sub.s0", "Default_Input:1"))},
		)
	}
	runLE812(t, cases)
}

// #812 (3, 4): the issue's shapes in leNest, a list below the nested
// one, variables in the unbound path, and where the node isn't known.
func TestYANGLiteralEntryThroughSiblingShapes812(t *testing.T) {
	const dyn = "top.ent.{{ name }}"
	dynB := grp812(dyn, "ln:top/ent", "b {{ name }} {{ v | to_int }}")
	litB := grp812("top.ent.e1", "ln:top/ent", "b {{ v | to_int }}")
	s0 := grp812("top.ent.e2.sub.s0", "", "c {{ v | to_int }}")
	fmtB := grp812("top.ent.{{ name | upper }}.sub.{{ id }}", "ln:top/ent/sub", "b {{ id }} {{ v | to_int }}")
	const fg = "top.ent.{{ name | upper }}.sub.{{ id }}"
	in0 := func(g, where, u, line string) string {
		return "E " + g + " v Field 'v' value is out of range" + at812(where, u) + " @" + line
	}
	// Three levels: the bound path keys sub; the unbound one goes
	// through another ent's sub entry into deep.
	deepLit := grp812("top.ent.e1.sub.{{ id }}", "lx:top/ent/sub", "b {{ id }} {{ m }}")
	deepDyn := grp812("top.ent.{{ name }}.sub.{{ id }}", "lx:top/ent/sub", "b {{ name }} {{ id }} {{ m }}")
	k0 := func(seg, body string) string {
		return grp812("top.ent.e2.sub.s2", "", "d {{ m }}") + "\n" + grp812("top.ent.e2.sub.s2.deep."+seg, "", body)
	}
	deepAt := func(g, f, msg, u, line string) string {
		return "E " + g + " " + f + " " + msg + "; at '" + strings.TrimPrefix(u, "") + "'" + leAt + ", saved by group '" + u + "' (unbound) @" + line
	}
	two := gottp.Inputs{"i1": "b e1 5\nc 5\n", "i2": "b e1 5\nc 99999\n"}
	runLE812(t, []klCase{
		// The issue's schema.
		{"a variable key: valid", dynB + "\n" + s0, "b e1 5\nc 5\n", nil},
		{"a variable key: a bad value", dynB + "\n" + s0, "b e1 5\nc 99999\n", []string{in0(dyn, "top.ent.e2.sub.s0", "top.ent.e2.sub.s0", "Default_Input:2")}},
		{"a literal key: valid", litB + "\n" + s0, "b 5\nc 5\n", nil},
		{"a literal key: a bad value", litB + "\n" + s0, "b 5\nc 99999\n", []string{in0("top.ent.e1", "top.ent.e2.sub.s0", "top.ent.e2.sub.s0", "Default_Input:2")}},
		{"a formatted key above a bound sub: valid", fmtB + "\n" + s0, "b s1 5\nc 5\n", nil},
		{"a formatted key above a bound sub: a bad value", fmtB + "\n" + s0, "b s1 5\nc 99999\n",
			[]string{"E " + fg + " v Field 'v' value is out of range" + at812("top.ent.e2.sub.s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		{"a formatted key above a bound sub: a bad key", fmtB + "\n" + grp812("top.ent.e2.sub.x0", "", "c {{ v | to_int }}"), "b s1 5\nc 5\n",
			[]string{"E " + fg + " id Field 'id' value \"x0\" does not match pattern 's[0-9]+'" + at812("top.ent.e2.sub.x0", "top.ent.e2.sub.x0") + " @:0"}},
		{"a formatted key above a bound sub: a key leaf disagreeing", fmtB + "\n" + grp812("top.ent.e2.sub.s0", "", "c {{ id }}"), "b s1 5\nc s5\n",
			[]string{"E " + fg + " id List key 'id' is 's5', but the path segment 's0' keys this entry in the output" + at812("top.ent.e2.sub.s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		// Variables in the unbound path.
		{"a variable entry key: valid", dynB + "\n" + grp812("top.ent.{{ x }}.sub.s0", "", "c {{ x }} {{ v | to_int }}"), "b e1 5\nc e2 5\n", nil},
		{"a variable entry key: a bad value", dynB + "\n" + grp812("top.ent.{{ x }}.sub.s0", "", "c {{ x }} {{ v | to_int }}"), "b e1 5\nc e2 99999\n",
			[]string{in0(dyn, "top.ent.e2.sub.s0", "top.ent.{{ x }}.sub.s0", "Default_Input:2")}},
		{"a variable nested key: valid", dynB + "\n" + grp812("top.ent.e2.sub.{{ i }}", "", "c {{ i }} {{ v | to_int }}"), "b e1 5\nc s3 5\n", nil},
		{"a variable nested key: a bad value", dynB + "\n" + grp812("top.ent.e2.sub.{{ i }}", "", "c {{ i }} {{ v | to_int }}"), "b e1 5\nc s3 99999\n",
			[]string{in0(dyn, "top.ent.e2.sub.s3", "top.ent.e2.sub.{{ i }}", "Default_Input:2")}},
		{"a variable nested key: a bad key", dynB + "\n" + grp812("top.ent.e2.sub.{{ i }}", "", "c {{ i }} {{ v | to_int }}"), "b e1 5\nc x3 5\n",
			[]string{"E " + dyn + " id Field 'id' value \"x3\" does not match pattern 's[0-9]+'" + at812("top.ent.e2.sub.x3", "top.ent.e2.sub.{{ i }}") + " @Default_Input:2"}},
		// The entry a nested unbound group saves under an unbound parent.
		{"an unbound parent's bad value", dynB + "\n<group name=\"top.ent.e2\">\nx {{ v | to_int }}\n<group name=\"sub.s0\">\nc {{ v | to_int }}\n</group>\n</group>", "b e1 5\nx 99999\n",
			[]string{"E " + dyn + " v Field 'v' value is out of range" + at812("top.ent.e2", "top.ent.e2") + " @Default_Input:2"}},
		// A list below the nested one.
		{"three levels: valid", deepLit + "\n" + k0("k0", "c {{ v | to_int }}"), "b s1 mm\nd mm\nc 5\n", nil},
		{"three levels: a bad value", deepLit + "\n" + k0("k0", "c {{ v | to_int }}"), "b s1 mm\nd mm\nc 99999\n",
			[]string{deepAt("top.ent.e1.sub.{{ id }}", "v", "Field 'v' value is out of range", "top.ent.e2.sub.s2.deep.k0", "Default_Input:3")}},
		{"three levels: a bad key", deepLit + "\n" + k0("x0", "c {{ v | to_int }}"), "b s1 mm\nd mm\nc 5\n",
			[]string{deepAt("top.ent.e1.sub.{{ id }}", "k", "Field 'k' value \"x0\" does not match pattern 'k[0-9]+'", "top.ent.e2.sub.s2.deep.x0", ":0")}},
		{"three levels: a key leaf disagreeing", deepLit + "\n" + k0("k0", "c {{ k }}"), "b s1 mm\nd mm\nc k5\n",
			[]string{"E top.ent.e1.sub.{{ id }} k List key 'k' is 'k5', but the path segment 'k0' keys this entry in the output; at 'top.ent.e2.sub.s2.deep.k0'" + leAt + ", saved by group 'top.ent.e2.sub.s2.deep.k0' (unbound) @Default_Input:3"}},
		{"three levels: the nested entry lacks its mandatory leaf", deepLit + "\n" + grp812("top.ent.e2.sub.s2.deep.k0", "", "c {{ v | to_int }}"), "b s1 mm\nc 5\n",
			[]string{"E top.ent.e1.sub.{{ id }} m Required field 'm' is missing; at 'top.ent.e2.sub.s2'" + leAt + " @:0"}},
		{"three levels, a variable key: valid", deepDyn + "\n" + k0("k0", "c {{ v | to_int }}"), "b e1 s1 mm\nd mm\nc 5\n", nil},
		{"three levels, a variable key: a bad value", deepDyn + "\n" + k0("k0", "c {{ v | to_int }}"), "b e1 s1 mm\nd mm\nc 99999\n",
			[]string{deepAt("top.ent.{{ name }}.sub.{{ id }}", "v", "Field 'v' value is out of range", "top.ent.e2.sub.s2.deep.k0", "Default_Input:3")}},
		// Where the node isn't known (two bound groups place the entry in
		// different modules), the warning stays.
		{"two bound modules: the warning stays", dynB + "\n" + grp812(dyn, "le:top/ent", "d {{ name }} {{ v | to_int }}") + "\n" + s0, "b e1 5\nd e3 5\nc 5\n",
			[]string{"W " + dyn + "  'top.ent.e1'" + leAt + " can't be checked",
				"W " + dyn + "  'top.ent.e2'" + leAt + " can't be checked: nothing tells which YANG node the value there is: 'ln:top/ent' (the node of group 'top.ent.{{ name }}') or 'le:top/ent' (the node of group 'top.ent.{{ name }}') or a path through it of group 'top.ent.e2.sub.s0' (unbound)",
				"W " + dyn + "  'top.ent.e3'" + leAt + " can't be checked"}},
		// per_input and per_template.
		{"per_input, a variable key", dynB + "\n" + s0, two,
			[]string{"E " + dyn + " v Field 'v' value is out of range; at 'top.ent.e2.sub.s0' in the output of input 'i2', saved by group 'top.ent.e2.sub.s0' (unbound) @i2:2"}},
		{"per_input, a literal key", litB + "\n" + s0, gottp.Inputs{"i1": "b 5\nc 5\n", "i2": "b 5\nc 99999\n"},
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e2.sub.s0' in the output of input 'i2', saved by group 'top.ent.e2.sub.s0' (unbound) @i2:2"}},
		{"per_template, a variable key", perTemplate777(dynB + "\n" + s0), gottp.Inputs{"i1": "b e1 5\n", "i2": "c 99999\n"},
			[]string{"E " + dyn + " v Field 'v' value is out of range; at 'top.ent.e2.sub.s0' in the output, saved by group 'top.ent.e2.sub.s0' (unbound) @i2:1"}},
		{"per_template, a literal key", perTemplate777(litB + "\n" + s0), gottp.Inputs{"i1": "b 5\n", "i2": "c 99999\n"},
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e2.sub.s0' in the output, saved by group 'top.ent.e2.sub.s0' (unbound) @i2:1"}},
	})
}

// #812 (5): a formatted key above a nested bound list is not checked as
// the key leaf's value.
func TestYANGLiteralEntryFormattedAbove812(t *testing.T) {
	const g = "top.ent.{{ name | upper }}.sub.{{ id }}"
	b := grp812(g, "ln:top/ent/sub", "b {{ id }} {{ v | to_int }}")
	runLE812(t, []klCase{
		{"valid", b, "b s1 5\n", nil},
		{"a bad value", b, "b s1 99999\n", []string{"E " + g + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"a bad key", b, "b x1 5\n", []string{"E " + g + " id Field 'id' value \"x1\" does not match pattern 's[0-9]+' in item 0 @Default_Input:1"}},
		{"a literal key above is still checked", grp812("top.ent.x1.sub.{{ id }}", "ln:top/ent/sub", "b {{ id }} {{ v | to_int }}"), "b s1 5\n",
			[]string{"E top.ent.x1.sub.{{ id }} name Field 'name' value \"x1\" does not match pattern 'e[0-9]+'"}},
	})
}

// Judging stays linear in the new shapes: N records at the map of a list
// whose bound path's keys are all variables, N entries beside a bound
// path with a formatted key, and N entries through which unbound paths
// go into a nested list, beside a bound variable key (scale803).
func TestYANGLiteralEntryScalesLinearly812(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	t.Run("records at the map, every key a variable", func(t *testing.T) {
		scale803(t, "<group name=\"top.two.{{ a }}.{{ c }}\"%[1]s>\nb {{ a }} {{ c }} {{ m }}\n</group>\n<group name=\"top.two\">\nn {{ m }} {{ v | to_int }}\n</group>",
			// Sixteen records a row: one alone took 2-4 ms at 2,000 rows,
			// within timing noise (#812 review 3).
			[]string{" yang=\"le:top/two\""}, "b 1 x mm\n", strings.Repeat("n m%[1]d 99999\n", 16), "not a record", 32)
	})
	t.Run("entries beside a formatted key", func(t *testing.T) {
		scale803(t, "<group name=\"top.ent.{{ name | upper }}\"%[1]s>\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.{{ x }}\">\nn {{ x }} {{ v | to_int }}\n</group>",
			[]string{" yang=\"le:top/ent\""}, "b e1 5\n", "n e%[1]d 99999\n", "value is out of range", 1)
	})
	t.Run("through other entries into a nested list", func(t *testing.T) {
		scale803(t, "<group name=\"top.ent.{{ name }}\"%[1]s>\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.{{ x }}.sub.s0\">\nn {{ x }} {{ v | to_int }}\n</group>",
			[]string{" yang=\"ln:top/ent\""}, "b e1 5\n", "n e%[1]d 99999\n", "value is out of range", 1)
	})
}

// #827 item 9 is the shape of #812 (4) with variables in the unbound
// path: beside a bound system.mport.1, an unbound
// system.mport.{{ n }}.sub.{{ x }} goes through another entry of mport
// into sub, whose map is read by its key (no false '4' not defined or
// s missing), and a bad value there is reported. The entry it makes
// lacks mport's mandatory m: that is true.
func TestYANGLiteralEntryOverlap827(t *testing.T) {
	const g = "system.mport.1"
	b := grp812(g, "c8:system/mport", "b {{ v | to_int }} {{ m }}")
	u := grp812("system.mport.{{ n }}.sub.{{ x }}", "", "d {{ n }} {{ x }} {{ q }} {{ r | to_int }}")
	m := "E " + g + " m Required field 'm' is missing; at 'system.mport.3'" + leAt + " @:0"
	runLEMods(t, []klCase{
		{"valid but for m", b + "\n" + u, "b 5 mm\nd 3 4 qq 5\n", []string{m}},
		{"a bad value", b + "\n" + u, "b 5 mm\nd 3 4 qq 99999\n",
			[]string{m, "E " + g + " r Field 'r' value is out of range; at 'system.mport.3.sub.4'" + leAt + ", saved by group 'system.mport.{{ n }}.sub.{{ x }}' (unbound) @Default_Input:2"}},
	}, map[string]string{"c8": c808Mod})
}

// #812 review round 1.
//
// N1: a bound path on a list with several keys whose own key segments
// hold a formatted one, beside an unbound sibling entry: every key is put
// back into the sibling (no false List key … is missing), and its values
// and keys are checked. The same fixes a '*' last variable key
// (two.{{ a }}.{{ c }}*), which gave the false missing keys on base too.
//
// N2: a record at a nested list's map in another entry (top.ent.e2.sub
// beside a bound top.ent.{{ name }}) is that list's one entry, as base
// reads it beside a literal top.ent.e1 and as a bound entry's child
// group "sub" is read: its values, key and mandatory leaves are checked.
//
// N3: an unbound path whose formatted segment is the bound one's text
// saves at the same key: no warning that the node isn't known.
//
// N4: a finding in a nested list's entry is at that entry's place, and
// a bound path into it keeps it (#811's wording).
func TestYANGLiteralEntryReview1_812(t *testing.T) {
	sib := func(g, path, f, msg, line string) string {
		return "E " + g + " " + f + " " + msg + at812(path, path) + " @" + line
	}
	var cases []klCase
	for _, bp := range []string{"top.two.{{ a }}.{{ c | upper }}", "top.two.{{ a | upper }}.{{ c }}", "top.two.{{ a }}.{{ c }}*"} {
		b := grp812(bp, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
		var arr []string
		if bp == "top.two.{{ a }}.{{ c }}*" {
			arr = []string{"E " + bp + " two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1"}
		}
		w := func(fs ...string) []string { return append(append([]string(nil), arr...), fs...) }
		u := func(path, body string) string { return b + "\n" + grp812(path, "", body) }
		cases = append(cases,
			klCase{bp + ": 2.y valid", u("top.two.2.y", "n {{ m }} {{ v | to_int }}"), "b 1 x mm\nn mm 5\n", w()},
			klCase{bp + ": 1.y valid", u("top.two.1.y", "n {{ m }} {{ v | to_int }}"), "b 1 x mm\nn mm 5\n", w()},
			klCase{bp + ": a bad sibling leaf", u("top.two.2.y", "n {{ m }} {{ v | to_int }}"), "b 1 x mm\nn mm 99999\n",
				w(sib(bp, "top.two.2.y", "v", "Field 'v' value is out of range", "Default_Input:2"))},
			klCase{bp + ": a bad sibling key", u("top.two.2.9y", "n {{ m }}"), "b 1 x mm\nn mm\n",
				w(sib(bp, "top.two.2.9y", "c", "Field 'c' value \"9y\" does not match pattern '[a-z].*'", ":0"))},
			klCase{bp + ": a bad first sibling key", u("top.two.300.y", "n {{ m }}"), "b 1 x mm\nn mm\n",
				w(sib(bp, "top.two.300.y", "a", "Field 'a' value is out of range", ":0"))},
			klCase{bp + ": a sibling's key leaf disagreeing", u("top.two.1.y", "n {{ m }} {{ c }}"), "b 1 x mm\nn mm zz\n",
				w(sib(bp, "top.two.1.y", "c", "List key 'c' is 'zz', but the path segment 'y' keys this entry in the output", "Default_Input:2"))},
			klCase{bp + ": a sibling's missing mandatory leaf", u("top.two.2.y", "n {{ v | to_int }}"), "b 1 x mm\nn 5\n",
				w(sib(bp, "top.two.2.y", "m", "Required field 'm' is missing", ":0"))},
		)
	}
	for _, bp := range []string{"top.three.{{ a }}.{{ b | upper }}.{{ c }}", "top.three.{{ a }}.{{ b }}.{{ c | upper }}", "top.three.{{ a }}.{{ b | upper }}.{{ c }}*"} {
		b := grp812(bp, "lt:top/three", "b {{ a | to_int }} {{ b }} {{ c }} {{ m }}")
		var arr []string
		if bp == "top.three.{{ a }}.{{ b | upper }}.{{ c }}*" {
			arr = []string{"E " + bp + " three Field 'three' entry '1.{{ b | upper }}.y' has an array, expected an object @Default_Input:1"}
		}
		w := func(fs ...string) []string { return append(append([]string(nil), arr...), fs...) }
		u := func(path, body string) string { return b + "\n" + grp812(path, "", body) }
		cases = append(cases,
			klCase{bp + ": 1.y.z valid", u("top.three.1.y.z", "n {{ m }} {{ v | to_int }}"), "b 1 x y mm\nn mm 5\n", w()},
			klCase{bp + ": 2.q.r valid", u("top.three.2.q.r", "n {{ m }} {{ v | to_int }}"), "b 1 x y mm\nn mm 5\n", w()},
			klCase{bp + ": a bad sibling leaf", u("top.three.2.q.r", "n {{ m }} {{ v | to_int }}"), "b 1 x y mm\nn mm 99999\n",
				w(sib(bp, "top.three.2.q.r", "v", "Field 'v' value is out of range", "Default_Input:2"))},
			klCase{bp + ": a bad sibling key", u("top.three.2.9q.r", "n {{ m }}"), "b 1 x y mm\nn mm\n",
				w(sib(bp, "top.three.2.9q.r", "b", "Field 'b' value \"9q\" does not match pattern '[a-z].*'", ":0"))},
		)
	}
	// N2.
	for _, s := range []struct{ g, body, in string }{
		{"top.ent.{{ name }}", "b {{ name }} {{ v | to_int }}", "b e1 5\n"},
		{"top.ent.{{ name }}*", "b {{ name }} {{ v | to_int }}", "b e1 5\n"},
		{"top.ent.{{ name }}**", "b {{ name }} {{ v | to_int }}", "b e1 5\n"},
		{"top.ent.e1", "b {{ v | to_int }}", "b 5\n"},
	} {
		b := grp812(s.g, "lx:top/ent", s.body)
		var arr []string
		if s.g == "top.ent.{{ name }}*" {
			arr = []string{"E " + s.g + " ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"}
		}
		w := func(fs ...string) []string { return append(append([]string(nil), arr...), fs...) }
		rec := func(body string) string { return b + "\n" + grp812("top.ent.e2.sub", "", body) }
		at := func(f, msg, line string) string {
			return "E " + s.g + " " + f + " " + msg + at812("top.ent.e2", "top.ent.e2.sub") + " @" + line
		}
		cases = append(cases,
			klCase{"N2 " + s.g + ": valid", rec("c {{ id }} {{ m }} {{ v | to_int }}"), s.in + "c s1 mm 5\n", w()},
			klCase{"N2 " + s.g + ": a bad value", rec("c {{ id }} {{ m }} {{ v | to_int }}"), s.in + "c s1 mm 99999\n", w(at("v", "Field 'v' value is out of range", "Default_Input:2"))},
			klCase{"N2 " + s.g + ": a bad key", rec("c {{ id }} {{ m }}"), s.in + "c x1 mm\n", w(at("id", "Field 'id' value \"x1\" does not match pattern 's[0-9]+'", "Default_Input:2"))},
			klCase{"N2 " + s.g + ": a missing mandatory leaf", rec("c {{ id }}"), s.in + "c s1\n", w(at("m", "Required field 'sub/m' is missing", ":0"))},
		)
	}
	// N3.
	fb := grp812("top.ent.{{ name | upper }}", "le:top/ent", "b {{ name }} {{ v | to_int }}")
	const fg = "top.ent.{{ name | upper }}"
	nameMissing := "W " + fg + " name List key 'name' is missing; YANG requires it in instance data @:0" // as on base
	cases = append(cases,
		klCase{"N3 the same text: no warning", fb + "\n" + grp812(fg, "", "n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{nameMissing}},
		klCase{"N3 the same text: a bad value", fb + "\n" + grp812(fg, "", "n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{nameMissing, "E " + fg + " v Field 'v' value is out of range in item 1 @Default_Input:2"}},
		klCase{"N3 another text: the warning stays", fb + "\n" + grp812("top.ent.{{ q | upper }}", "", "n {{ q }} {{ v | to_int }}"), "b e1 5\nn e2 5\n",
			[]string{"W " + fg + "  'top.ent.{{ q | upper }}'" + leAt + " can't be checked: nothing tells which YANG node the 1 record there, saved by group 'top.ent.{{ q | upper }}' (unbound), is: 'le:top/ent' (the node of group 'top.ent.{{ name | upper }}') or the path of group 'top.ent.{{ q | upper }}' (unbound)"}},
	)
	// N4.
	n4 := grp812("top.ent.{{ name }}", "ln:top/ent", "b {{ name }} {{ v | to_int }}") + "\n" + grp812("top.ent.e1.sub.{{ id }}", "ln:top/ent/sub", "d {{ id }} {{ v | to_int }}") + "\n" + grp812("top.ent.e2.sub.s0", "", "c {{ v | to_int }}")
	cases = append(cases,
		klCase{"N4 valid", n4, "b e1 5\nd s1 5\nc 5\n", nil},
		klCase{"N4 a bad value: the bound path into it keeps it", n4, "b e1 5\nd s1 5\nc 99999\n",
			[]string{"E top.ent.e1.sub.{{ id }} v Field 'v' value is out of range" + at812("top.ent.e2.sub.s0", "top.ent.e2.sub.s0") + " @Default_Input:3"}},
	)
	runLE812(t, cases)
}

// #812 review round 2.
//
//  1. A path through the bound group's own formatted key, its text
//     (top.ent.{{ name | upper }}.cfg beside a bound
//     top.ent.{{ name | upper }}): that entry, its deeper values checked
//     as its own, with no warning that the node isn't known.
//  2. A key is opaque only when a formatted segment made it (the bound
//     group's, or the saving group's), not when its text reads like one:
//     a value another group captured is checked.
//  3. A record of a nested '*' list is numbered by its own item.
func TestYANGLiteralEntryReview2_812(t *testing.T) {
	const fg = "top.ent.{{ name | upper }}"
	cfg := grp812(fg+".cfg", "", "n {{ q | to_int }}")
	var cases []klCase
	for _, suf := range []string{"", "*", "**"} {
		g := fg + suf
		b := grp812(g, "le:top/ent", "b {{ name }} {{ v | to_int }}")
		var arr, arrFirst []string
		in := "in item 0 "
		if suf == "*" {
			arr = []string{"E " + g + " ent Field 'ent' entry '{{ name | upper }}' has an array, expected an object @Default_Input:1"}
			arrFirst = []string{"E " + g + " ent Field 'ent' entry '{{ name | upper }}' has an array, expected an object @:0"}
		}
		if suf != "*" {
			in = ""
		}
		// As on base: the record the unbound group saved first lacks
		// name, the map's own check says so (leftover).
		var miss []string
		if suf != "**" {
			miss = []string{"W " + g + " name List key 'name' is missing; YANG requires it in instance data @:0"}
		}
		w := func(base []string, fs ...string) []string { return append(append([]string(nil), base...), fs...) }
		cases = append(cases,
			klCase{"through the same text" + suf + ": valid", b + "\n" + cfg, "b e1 5\nn 5\n", w(arr)},
			klCase{"through the same text" + suf + ": a bad value", b + "\n" + cfg, "b e1 5\nn 99999\n",
				w(arr, "E "+g+" q Field 'q' value is out of range "+in+"@Default_Input:2")},
			klCase{"through the same text" + suf + ", saved first: valid", cfg + "\n" + b, "n 5\nb e1 5\n", w(append(arrFirst, miss...))},
			klCase{"through the same text" + suf + ", saved first: a bad value", cfg + "\n" + b, "n 99999\nb e1 5\n",
				w(append(arrFirst, miss...), "E "+g+" q Field 'q' value is out of range"+map[bool]string{true: " in item 0", false: ""}[suf != "**"]+" @Default_Input:1")},
		)
	}
	// Two keys, the last formatted (a warning on base too).
	two := grp812("top.two.1.{{ c | upper }}", "le:top/two", "b {{ c }} {{ m }}") + "\n" + grp812("top.two.1.{{ c | upper }}.cfg", "", "n {{ q | to_int }}")
	cases = append(cases,
		klCase{"two keys, through the same text: valid", two, "b x mm\nn 5\n", nil},
		klCase{"two keys, through the same text: a bad value", two, "b x mm\nn 99999\n",
			[]string{"E top.two.1.{{ c | upper }} q Field 'q' value is out of range @Default_Input:2"}},
	)
	// Into a nested list under the same text (false findings on base).
	lx := grp812(fg, "lx:top/ent", "b {{ name }} {{ v | to_int }}")
	cases = append(cases,
		klCase{"into sub under the same text: valid", lx + "\n" + grp812(fg+".sub.s0", "", "c {{ m }} {{ v | to_int }}"), "b e1 5\nc mm 5\n", nil},
		klCase{"into sub under the same text: a bad value", lx + "\n" + grp812(fg+".sub.s0", "", "c {{ m }} {{ v | to_int }}"), "b e1 5\nc mm 99999\n",
			[]string{"E " + fg + " v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		klCase{"into sub under the same text: a bad key", lx + "\n" + grp812(fg+".sub.x0", "", "c {{ m }}"), "b e1 5\nc mm\n",
			[]string{"E " + fg + " id Field 'id' value \"x0\" does not match pattern 's[0-9]+' in item 0 @:0"}},
		klCase{"into sub under the same text: a missing mandatory leaf", lx + "\n" + grp812(fg+".sub.s0", "", "c {{ v | to_int }}"), "b e1 5\nc 5\n",
			[]string{"E " + fg + " m Required field 'sub/m' is missing in item 0 @:0"}},
	)
	// 2: a captured value that reads like a formatted segment is checked.
	for _, s := range []struct{ g, body, in string }{
		{"top.two.{{ a }}.{{ c }}", "b {{ a }} {{ c }} {{ m }}", "b 1 x mm\n"},
		{"top.two.1.{{ c }}", "b {{ c }} {{ m }}", "b x mm\n"},
	} {
		b := grp812(s.g, "le:top/two", s.body) + "\n" + grp812("top.two.2.{{ q }}", "", "n {{ q | re(\".+\") }} {{ m }}")
		const at = "; at 'top.two.2.{{ c | upper }}'" + leAt + ", saved by group 'top.two.2.{{ q }}' (unbound)"
		cases = append(cases,
			klCase{s.g + ": a captured key like a formatted segment", b, s.in + "n {{ c | upper }} mm\n",
				[]string{"E " + s.g + " c Field 'c' value \"{{ c | upper }}\" does not match pattern '[a-z].*'" + at + " @Default_Input:2"}},
			klCase{s.g + ": a captured key, valid", b, s.in + "n y mm\n", nil},
		)
	}
	// ... while the saving group's own formatted segment is not.
	sav := grp812("top.two.1.{{ c }}", "le:top/two", "b {{ c }} {{ m }}") + "\n" + grp812("top.two.2.{{ q | upper }}", "", "n {{ m }} {{ v | to_int }}")
	cases = append(cases,
		klCase{"the saver's formatted key: valid", sav, "b x mm\nn mm 5\n", nil},
		klCase{"the saver's formatted key: a bad value", sav, "b x mm\nn mm 99999\n",
			[]string{"E top.two.1.{{ c }} v Field 'v' value is out of range; at 'top.two.2.{{ q | upper }}'" + leAt + ", saved by group 'top.two.2.{{ q | upper }}' (unbound) @Default_Input:2"}},
	)
	// 3: each record of a nested '*' list by its own item.
	for _, s := range []struct{ g, body, in string }{
		{"top.ent.{{ name }}", "b {{ name }} {{ v | to_int }}", "b e1 5\n"},
		{"top.ent.e1", "b {{ v | to_int }}", "b 5\n"},
	} {
		b := grp812(s.g, "lx:top/ent", s.body) + "\n" + grp812("top.ent.e2.sub.s0*", "", "c {{ m }} {{ v | to_int }}")
		arr := "E " + s.g + " sub Field 'sub' entry 's0' has an array, expected an object; at 'top.ent.e2'" + leAt + "; saved by group 'top.ent.e2.sub.s0*' (unbound) @Default_Input:2"
		rep := "W " + s.g + " sub List 'sub' has 1 entry that repeats the key (id)"
		rep2 := "W " + s.g + " sub List 'sub' has 2 entries that repeat the key (id)"
		item := func(i int, line string) string {
			return "E " + s.g + " v Field 'v' value is out of range in item " + string(rune('0'+i)) + at812("top.ent.e2.sub.s0", "top.ent.e2.sub.s0*") + " @Default_Input:" + line
		}
		cases = append(cases,
			klCase{s.g + ": the second record", b, s.in + "c mm 5\nc mm 99999\n", []string{arr, rep, item(1, "3")}},
			klCase{s.g + ": the third record", b, s.in + "c mm 5\nc mm 5\nc mm 99999\n", []string{arr, rep2, item(2, "4")}},
			klCase{s.g + ": the first record", b, s.in + "c mm 99999\nc mm 5\n", []string{arr, rep, item(0, "2")}},
		)
	}
	runLE812(t, cases)
}

// #812 review round 3.
//
//	N1, P3. A key is opaque only when the segment at its own index of the
//	   path that made it is formatted, with that text: a value a plain
//	   segment captured there is checked, whatever it reads like, and
//	   wherever else a formatted segment stands.
//	P1. A path through a bound top.ent.{{ name | upper }}* (or **) into
//	   sub, or deep below it, is that entry's.
//	P2. A path below a bound top.ent.{{ name | upper }}.sub.{{ id | upper }}
//	   into deep is that sub entry's.
func TestYANGLiteralEntryReview3_812(t *testing.T) {
	var cases []klCase
	// N1: the formatted segment made the first key; the second is a
	// captured value.
	b := grp812("top.two.{{ a }}.{{ c }}", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
	u := grp812("top.two.{{ p | upper }}.{{ q }}", "", "n {{ q | re(\".+\") }}\nm {{ m }}")
	cbad := func(line string) string {
		return "E top.two.{{ a }}.{{ c }} c Field 'c' value \"{{ p | upper }}\" does not match pattern '[a-z].*'" + at812("top.two.{{ p | upper }}.{{ p | upper }}", "top.two.{{ p | upper }}.{{ q }}") + " @Default_Input:" + line
	}
	cases = append(cases,
		klCase{"N1: a captured second key", b + "\n" + u, "b 1 x mm\nn {{ p | upper }}\nm mm\n", []string{cbad("2")}},
		klCase{"N1: a captured second key, saved first", u + "\n" + b, "n {{ p | upper }}\nm mm\nb 1 x mm\n", []string{cbad("1")}},
		klCase{"N1: valid", b + "\n" + u, "b 1 x mm\nn y\nm mm\n", nil},
	)
	// P3: a captured key at the bound path's own formatted position.
	p3 := grp812("top.two.1.{{ c | upper }}", "le:top/two", "b {{ c }} {{ m }}") + "\n" + grp812("top.two.2.{{ q }}", "", "n {{ q | re(\".+\") }} {{ m }}")
	cases = append(cases,
		klCase{"P3: a captured key like the bound formatted text", p3, "b x mm\nn {{ c | upper }} mm\n",
			[]string{"E top.two.1.{{ c | upper }} c Field 'c' value \"{{ c | upper }}\" does not match pattern '[a-z].*'" + at812("top.two.2.{{ c | upper }}", "top.two.2.{{ q }}") + " @Default_Input:2"}},
		klCase{"P3: valid", p3, "b x mm\nn y mm\n", nil},
	)
	// P1.
	const fg = "top.ent.{{ name | upper }}"
	for _, suf := range []string{"*", "**"} {
		bb := grp812(fg+suf, "lx:top/ent", "b {{ name }} {{ v | to_int }}")
		var arr []string
		if suf == "*" {
			arr = []string{"E " + fg + suf + " ent Field 'ent' entry '{{ name | upper }}' has an array, expected an object @Default_Input:1"}
		}
		w := func(fs ...string) []string { return append(append([]string(nil), arr...), fs...) }
		sub := grp812(fg+".sub.s0", "", "c {{ m }} {{ v | to_int }}")
		deep := grp812(fg+".sub.s0", "", "c {{ m }}") + "\n" + grp812(fg+".sub.s0.deep.k0", "", "d {{ v | to_int }}")
		bad := func(line string) string {
			return "E " + fg + suf + " v Field 'v' value is out of range in item 0 @Default_Input:" + line
		}
		cases = append(cases,
			klCase{"P1" + suf + ": into sub, valid", bb + "\n" + sub, "b e1 5\nc mm 5\n", w()},
			klCase{"P1" + suf + ": into sub, a bad value", bb + "\n" + sub, "b e1 5\nc mm 99999\n", w(bad("2"))},
			klCase{"P1" + suf + ": into deep, valid", bb + "\n" + deep, "b e1 5\nc mm\nd 5\n", w()},
			klCase{"P1" + suf + ": into deep, a bad value", bb + "\n" + deep, "b e1 5\nc mm\nd 99999\n", w(bad("3"))},
		)
	}
	// P2.
	const p2 = fg + ".sub.{{ id | upper }}"
	pb := grp812(p2, "lx:top/ent/sub", "b {{ id }} {{ m }}") + "\n" + grp812(p2+".deep.k0", "", "d {{ v | to_int }}")
	cases = append(cases,
		klCase{"P2: valid", pb, "b s1 mm\nd 5\n", nil},
		klCase{"P2: a bad value", pb, "b s1 mm\nd 99999\n", []string{"E " + p2 + " v Field 'v' value is out of range in item 0 @Default_Input:2"}},
	)
	runLE812(t, cases)
}

// #812 review round 4.
//
//	N1. A key is judged by the savers of the entries checked, which made
//	    every key of their path, not by every group that saved under the
//	    dict at that key (shared with sibling entries): a captured value
//	    in a sibling formatted segment's position is checked in either
//	    declaration order. The same holds where the bound path's own
//	    segment is formatted (two and three keys; silent or a false
//	    missing key on base).
//	P-c. A different formatted text above a nested bound list, made by a
//	    deeper path through it, is not checked as a key value; the
//	    warning that its node isn't known stays.
func TestYANGLiteralEntryReview4_812(t *testing.T) {
	var cases []klCase
	const g = "top.two.{{ a }}.{{ c }}"
	b := grp812(g, "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}")
	s1 := grp812("top.two.{{ p | upper }}.y", "", "w {{ m }}")
	s2 := grp812("top.two.{{ q }}.z", "", "n {{ q | re(\".+\") }}\nm {{ m }}")
	warn := "W " + g + "  'top.two.{{ p | upper }}.y'" + leAt + " can't be checked"
	abad := "E " + g + " a Field 'a' has invalid type string, expected uint8" + at812("top.two.{{ p | upper }}.z", "top.two.{{ q }}.z") + " @:0"
	const in = "b 1 x mm\nw mm\nn {{ p | upper }}\nm mm\n"
	cases = append(cases,
		klCase{"N1: S1 then S2", b + "\n" + s1 + "\n" + s2, in, []string{warn, abad}},
		klCase{"N1: S2 then S1", b + "\n" + s2 + "\n" + s1, in, []string{warn, abad}},
		klCase{"N1: S2 then S1, valid", b + "\n" + s2 + "\n" + s1, "b 1 x mm\nw mm\nn 2\nm mm\n", []string{warn}},
	)
	for _, s := range []struct{ name, g, yang, body, sib, sp, in, bin string }{
		{"two keys", "top.two.{{ a | upper }}.{{ c }}", "le:top/two", "b {{ a | to_int }} {{ c }} {{ m }}", "top.two.{{ q }}.z", "top.two.{{ a | upper }}.z", "n {{ a | upper }}\nm mm\n", "b 1 x mm\n"},
		{"three keys", "top.three.{{ a | upper }}.{{ b }}.{{ c }}", "lt:top/three", "b {{ a | to_int }} {{ b }} {{ c }} {{ m }}", "top.three.{{ q }}.y.z", "top.three.{{ a | upper }}.y.z", "n {{ a | upper }}\nm mm\n", "b 1 x y mm\n"},
	} {
		bb := grp812(s.g, s.yang, s.body)
		sib := grp812(s.sib, "", "n {{ q | re(\".+\") }}\nm {{ m }}")
		bad := func(line string) string {
			return "E " + s.g + " a Field 'a' has invalid type string, expected uint8" + at812(s.sp, s.sib) + " @" + line
		}
		cases = append(cases,
			klCase{s.name + ": the bound group first", bb + "\n" + sib, s.bin + s.in, []string{bad(":0")}},
			klCase{s.name + ": the sibling first", sib + "\n" + bb, s.in + s.bin, []string{bad(":0")}},
		)
	}
	// P-c.
	const pg = "top.ent.{{ name | upper }}.sub.{{ id | upper }}"
	pc := grp812(pg, "lx:top/ent/sub", "b {{ id }} {{ m }}") + "\n" + grp812("top.ent.{{ q | upper }}.sub.{{ id | upper }}.deep.k0", "", "d {{ v | to_int }}")
	pw := "W " + pg + "  'top.ent.{{ q | upper }}.sub.{{ id | upper }}'" + leAt + " can't be checked"
	cases = append(cases,
		klCase{"P-c: another formatted text, valid", pc, "b s1 mm\nd 5\n", []string{pw}},
		klCase{"P-c: another formatted text, a bad value", pc, "b s1 mm\nd 99999\n", []string{pw}},
	)
	runLE812(t, cases)
}

// #812 review round 5.
//
//	N5. A key no group saved at is judged only by the groups that saved
//	    below it, which went through it: a group elsewhere in the
//	    template whose path has the captured text formatted at the same
//	    index (another tree, another module, no input) does not make the
//	    captured value opaque.
func TestYANGLiteralEntryReview5_812(t *testing.T) {
	var cases []klCase
	nameBad := func(line string) string {
		return "name Field 'name' value \"{{ x | upper }}\" does not match pattern 'e[0-9]+'; at 'top.ent.{{ x | upper }}'" + leAt + " @" + line
	}
	b1 := grp812("top.ent.{{ name }}", "lx:top/ent", "b {{ name }} {{ v | to_int }}")
	u1 := grp812("top.ent.{{ q }}.sub.s0", "", "n {{ q | re(\".+\") }}\nc {{ m }} {{ v | to_int }}")
	b2 := grp812("top.ent.{{ name }}.sub.{{ id }}", "lx:top/ent/sub", "b {{ name }} {{ id }} {{ m }}")
	u2 := grp812("top.ent.{{ q }}.sub.{{ id }}.deep.k0", "", "n {{ q | re(\".+\") }} {{ id }}\nd {{ v | to_int }}")
	u4 := grp812("top.ent.e1.sub.{{ q }}.deep.k0", "", "n {{ q | re(\".+\") }}\nd {{ v | to_int }}")
	for _, d := range []struct{ name, g, in string }{
		{"no other group", "", ""},
		{"another tree", grp812("other.foo.{{ x | upper }}.y", "", "z {{ zz }}"), "z zz\n"},
		{"another tree, no input", grp812("other.foo.{{ x | upper }}.y", "", "z {{ zz }}"), ""},
	} {
		j := func(gs ...string) string {
			var o []string
			for _, g := range gs {
				if g != "" {
					o = append(o, g)
				}
			}
			return strings.Join(o, "\n")
		}
		g1, g2 := "E top.ent.{{ name }} ", "E top.ent.{{ name }}.sub.{{ id }} "
		cases = append(cases,
			klCase{"N5 one level: " + d.name, j(b1, u1, d.g), "b e1 5\nn {{ x | upper }}\nc mm 5\n" + d.in, []string{g1 + nameBad("Default_Input:2")}},
			klCase{"N5 one level, the deeper group first: " + d.name, j(u1, b1, d.g), "n {{ x | upper }}\nc mm 5\nb e1 5\n" + d.in, []string{g1 + nameBad("Default_Input:1")}},
			klCase{"N5 one level, valid: " + d.name, j(b1, u1, d.g), "b e1 5\nn e2\nc mm 5\n" + d.in, nil},
			klCase{"N5 above a nested list: " + d.name, j(b2, u2, d.g), "b e1 s1 mm\nn {{ x | upper }} s1\nd 5\n" + d.in,
				[]string{g2 + "m Required field 'm' is missing; at 'top.ent.{{ x | upper }}.sub.s1'", g2 + nameBad("Default_Input:2")}},
		)
		if d.g != "" {
			d4 := grp812("o.p.q.r.{{ x | upper }}.y", "", "z {{ zz }}")
			cases = append(cases, klCase{"N5 at the nested key: " + d.name, j(b2, u4, d4), "b e1 s1 mm\nn {{ x | upper }}\nd 5\n" + d.in,
				[]string{g2 + "id Field 'id' value \"{{ x | upper }}\" does not match pattern 's[0-9]+'; at 'top.ent.e1.sub.{{ x | upper }}'" + leAt + " @Default_Input:2",
					g2 + "m Required field 'm' is missing; at 'top.ent.e1.sub.{{ x | upper }}'"}})
		}
	}
	runLE812(t, cases)
}
