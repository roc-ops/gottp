package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #803: leftovers of #802 around literal list entries (the leMod and
// leNest schemas, and leThree, a list with three keys).
//
//  1. A list with three keys given two segments above a bound child
//     (top.three.1.x.cfg bound to top/three/cfg): the record there is
//     keyed by 2 of the 3 keys, reported, and checked as the entry.
//  2. A record at a bound list's map itself (an unbound top.ent beside a
//     bound top.ent.{{ name }}*, top.ent.e1, ...): not a record where an
//     entry is (#742), whatever the bound path's last key.
//  3. #752's array finding at an unbound sibling's key names the saver,
//     for "{{ x }}", "{{ x }}*", "e2" and "e2*" alike.
//  4. A nested list beside a literal bound path (top.ent.e1.sub.{{ id }}
//     beside top.ent.e2.sub.s0): the nested map of every entry of the
//     list above is that list's.
//  5. A key segment with a formatter on a two-key '*' path: TTP writes it
//     as it is, a key of the map; never checked or compared with a key
//     leaf, and no false missing key.
//  6. The fewer-keys finding labels the entry by every key it was given.
//  7. A '*' list at a key named like a container of the list is the next
//     key's entry; a merged record's key leaf disagreeing is at its item;
//     a one-segment level that holds only a bound child gets the
//     fewer-keys finding.

const leThree = `module lt { yang-version 1.1; namespace "urn:lt"; prefix lt;
  container top { config false;
    list three { key "a b c";
      leaf a { type uint8; } leaf b { type string { pattern '[a-z].*'; } } leaf c { type string { pattern '[a-z].*'; } }
      leaf v { type int16; } leaf m { type string; mandatory true; }
      container cfg { leaf q { type int16; } } } }
}`

func runLE803(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"le": leMod, "ln": leNest, "lt": leThree})
}

// three803 is #785's finding about an entry of three its path keyed with
// two segments (the entry k), at where, saved by group g, of input in.
func three803(k, where, g, in string) string {
	return "Field 'three' entry '" + k + "' is keyed by 2 of the list's 3 keys (a b c): a path keys an entry of 'three' with one segment per key, in the order of its key statement; at '" + where + "'" + in + ", saved by group '" + g + "' (unbound) @:0"
}

// above803 is an unbound group at path holding body and a child bound to
// three's container cfg.
func above803(path, body string) string {
	return "<group name=\"" + path + "\">\n" + body + "\n<group name=\"cfg\" yang=\"lt:top/three/cfg\">\n q {{ q | to_int }}\n</group>\n</group>"
}

// #803 (1, 6): a list with three keys given two segments.
func TestYANGLiteralEntryThreeKeys803(t *testing.T) {
	p := func(k, g string) string { return "E cfg[0] three " + three803(k, "top.three."+k, g, leAt) }
	at := func(k, g string) string {
		return "; at 'top.three." + k + "'" + leAt + ", saved by group '" + g + "' (unbound)"
	}
	issue := above803("top.three.1.x", "n {{ c }} {{ m }} {{ v | to_int }}")
	runLE803(t, []klCase{
		{"the issue", issue, "n yy mm 99999\n q 3\n",
			[]string{p("1.x", "top.three.1.x"), "E cfg[0] v Field 'v' value is out of range" + at("1.x", "top.three.1.x") + " @Default_Input:1"}},
		{"no other finding", issue, "n yy mm 5\n q 3\n", []string{p("1.x", "top.three.1.x")}},
		{"a bad key leaf it holds", above803("top.three.1.x", "n {{ c }} {{ m }}"), "n 9y mm\n q 3\n",
			[]string{p("1.x", "top.three.1.x"), "E cfg[0] c Field 'c' value \"9y\" does not match pattern '[a-z].*'" + at("1.x", "top.three.1.x") + " @Default_Input:1"}},
		{"a bad first key segment", above803("top.three.999.x", "n {{ c }} {{ m }}"), "n yy mm\n q 3\n",
			[]string{p("999.x", "top.three.999.x"), "E cfg[0] a Field 'a' value is out of range" + at("999.x", "top.three.999.x") + " @:0"}},
		{"a bad second key segment", above803("top.three.1.9x", "n {{ c }} {{ m }}"), "n yy mm\n q 3\n",
			[]string{p("1.9x", "top.three.1.9x"), "E cfg[0] b Field 'b' value \"9x\" does not match pattern '[a-z].*'" + at("1.9x", "top.three.1.9x") + " @:0"}},
		{"a key leaf disagreeing with its segment", above803("top.three.1.x", "n {{ b }} {{ c }} {{ m }}"), "n zz yy mm\n q 3\n",
			[]string{p("1.x", "top.three.1.x"), "E cfg[0] b List key 'b' is 'zz', but the path segment 'x' keys this entry in the output" + at("1.x", "top.three.1.x") + " @Default_Input:1"}},
		{"a key leaf agreeing", above803("top.three.1.x", "n {{ b }} {{ c }} {{ m }}"), "n x yy mm\n q 3\n", []string{p("1.x", "top.three.1.x")}},
		{"a missing mandatory leaf", above803("top.three.1.x", "n {{ c }}"), "n yy\n q 3\n",
			[]string{p("1.x", "top.three.1.x"), "E cfg[0] m Required field 'm' is missing" + at("1.x", "top.three.1.x") + " @:0"}},
		{"a field the list lacks", above803("top.three.1.x", "n {{ c }} {{ m }} {{ zz }}"), "n yy mm 1\n q 3\n",
			[]string{p("1.x", "top.three.1.x"), "W cfg[0] zz Field 'zz' not defined in YANG schema" + at("1.x", "top.three.1.x") + " @Default_Input:1"}},
		{"variable segments", above803("top.three.{{ p }}.{{ s }}", "n {{ p }} {{ s }} {{ c }} {{ m }} {{ v | to_int }}"), "n 1 x yy mm 99999\n q 3\n",
			[]string{p("1.x", "top.three.{{ p }}.{{ s }}"), "E cfg[0] v Field 'v' value is out of range" + at("1.x", "top.three.{{ p }}.{{ s }}") + " @Default_Input:1"}},
		{"variable segments: a bad key", above803("top.three.{{ p }}.{{ s }}", "n {{ p }} {{ s }} {{ c }} {{ m }}"), "n 1 9x yy mm\n q 3\n",
			[]string{p("1.9x", "top.three.{{ p }}.{{ s }}"), "E cfg[0] b Field 'b' value \"9x\" does not match pattern '[a-z].*'" + at("1.9x", "top.three.{{ p }}.{{ s }}") + " @Default_Input:1"}},
		{"'*'", above803("top.three.1.x*", "n {{ c }} {{ m }} {{ v | to_int }}"), "n yy mm 99999\n q 3\n",
			[]string{p("1.x", "top.three.1.x*"), "E cfg[0] v Field 'v' value is out of range in item 0" + at("1.x", "top.three.1.x*") + " @Default_Input:1"}},
		{"'**'", above803("top.three.1.x**", "n {{ c }} {{ m }} {{ v | to_int }}"), "n yy mm 99999\n q 3\n",
			[]string{p("1.x", "top.three.1.x**"), "E cfg[0] v Field 'v' value is out of range" + at("1.x", "top.three.1.x**") + " @Default_Input:1"}},
		{"the bound child's bad value, as before", above803("top.three.1.x", "n {{ c }} {{ m }}"), "n yy mm\n q 99999\n",
			[]string{p("1.x", "top.three.1.x"), "E cfg[0] q Field 'q' value is out of range @Default_Input:2"}},
		// One segment, as #802 reads it; a segment per key, unchanged.
		{"one segment, as before", above803("top.three.1", "n {{ b }} {{ c }} {{ m }} {{ v | to_int }}"), "n yy zz mm 99999\n q 3\n",
			[]string{"E cfg[0] three Field 'three' entry '1' is keyed by 1 of the list's 3 keys (a b c)",
				"E cfg[0] v Field 'v' value is out of range" + at("1", "top.three.1") + " @Default_Input:1"}},
		{"a segment per key: valid", above803("top.three.1.x.yy", "n {{ m }} {{ v | to_int }}"), "n mm 5\n q 3\n", nil},
		{"a segment per key: a bad value", above803("top.three.1.x.yy", "n {{ m }} {{ v | to_int }}"), "n mm 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range" + at("1.x.yy", "top.three.1.x.yy") + " @Default_Input:1"}},
		// Beside a bound path's level: the record two segments keyed.
		{"beside a bound level", "<group name=\"top.three.1.x.y\" yang=\"lt:top/three\">\nb {{ m }}\n</group>\n<group name=\"top.three.1.z\">\nn {{ c }} {{ m }} {{ v | to_int }}\n</group>", "b mm\nn yy mm 99999\n",
			[]string{"E top.three.1.x.y three " + three803("1.z", "top.three.1.z", "top.three.1.z", leAt),
				"E top.three.1.x.y v Field 'v' value is out of range" + at("1.z", "top.three.1.z") + " @Default_Input:2"}},
	})
}

// #803 (2): a record at a bound list's map itself, not an entry of it.
func TestYANGLiteralEntryRecordAtList803(t *testing.T) {
	beside := func(bpath, list, bbody, ubody string, first bool) string {
		b := "<group name=\"" + bpath + "\" yang=\"le:top/" + list + "\">\n" + bbody + "\n</group>"
		u := "<group name=\"top." + list + "\">\n" + ubody + "\n</group>"
		if first {
			return u + "\n" + b
		}
		return b + "\n" + u
	}
	nr := func(g, where, v, list string) string {
		return "E " + g + "  '" + where + "'" + leAt + " is " + v + ", not a record, where YANG has an entry of the list '" + list + "' there, saved by group 'top." + list + "' (unbound) @:0"
	}
	const dyn, lit = "top.ent.{{ name }}*", "top.ent.e1"
	const body = "n {{ name }} {{ v | to_int }}"
	// #752's array at the bound key, a level of the map in the list.
	arr := func(g, list, k string) string {
		return "E " + g + " " + list + " Field '" + list + "' entry '" + k + "' has an array, expected an object @Default_Input:1"
	}
	runLE803(t, []klCase{
		{"the issue", beside(dyn, "ent", "b {{ name }} {{ v | to_int }}", "n {{ name }}", false), "b e1 5\nn e5\n",
			[]string{nr(dyn, "top.ent[1].name", "\"e5\"", "ent"), arr(dyn, "ent", "e1")}},
		{"a bad value", beside(dyn, "ent", "b {{ name }} {{ v | to_int }}", body, false), "b e1 5\nn e5 99999\n",
			[]string{nr(dyn, "top.ent[1].name", "\"e5\"", "ent"), nr(dyn, "top.ent[1].v", "99999", "ent"), arr(dyn, "ent", "e1")}},
		{"a missing mandatory leaf", beside("top.req.{{ name }}*", "req", "b {{ name }} {{ m }}", "n {{ name }}", false), "b r1 x\nn r5\n",
			[]string{nr("top.req.{{ name }}*", "top.req[1].name", "\"r5\"", "req"), arr("top.req.{{ name }}*", "req", "r1")}},
		{"no '*', as before", beside("top.ent.{{ name }}", "ent", "b {{ name }} {{ v | to_int }}", body, false), "b e1 5\nn e5 5\n",
			[]string{nr("top.ent.{{ name }}", "top.ent[1].name", "\"e5\"", "ent"), nr("top.ent.{{ name }}", "top.ent[1].v", "5", "ent")}},
		{"a literal key", beside(lit, "ent", "b {{ v | to_int }}", body, false), "b 5\nn e5 5\n",
			[]string{nr(lit, "top.ent[1].name", "\"e5\"", "ent"), nr(lit, "top.ent[1].v", "5", "ent")}},
		{"a literal key, '*'", beside("top.ent.e1*", "ent", "b {{ v | to_int }}", body, false), "b 5\nn e5 5\n",
			[]string{nr("top.ent.e1*", "top.ent[1].name", "\"e5\"", "ent"), nr("top.ent.e1*", "top.ent[1].v", "5", "ent"), arr("top.ent.e1*", "ent", "e1")}},
		{"a literal key, '**': merged into the entry, valid", beside("top.ent.e1**", "ent", "b {{ v | to_int }}", "n {{ v | to_int }}", false), "b 5\nn 5\n",
			[]string{nr("top.ent.e1**", "top.ent[1].v", "5", "ent")}},
		{"two keys", beside("top.two.1.x", "two", "b {{ m }}", "n {{ a | to_int }} {{ c }} {{ m }}", false), "b mm\nn 2 yy mm\n",
			[]string{nr("top.two.1.x", "top.two[1].a", "2", "two"), nr("top.two.1.x", "top.two[1].c", "\"yy\"", "two"), nr("top.two.1.x", "top.two[1].m", "\"mm\"", "two")}},
		// Saved first: the record and the entries share the map.
		{"saved first", beside(dyn, "ent", "b {{ name }} {{ v | to_int }}", body, true), "n e5 5\nb e1 5\n",
			[]string{nr(dyn, "top.ent.name", "\"e5\"", "ent"), nr(dyn, "top.ent.v", "5", "ent"),
				"E " + dyn + " ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:2"}},
		{"saved first, a literal key", beside("top.req.r1", "req", "b {{ m }}", "n {{ name }}", true), "n r5\nb x\n",
			[]string{nr("top.req.r1", "top.req.name", "\"r5\"", "req")}},
		// Entries the list's map holds as it should: valid.
		{"valid: an entry beside", beside(dyn, "ent", "b {{ name }} {{ v | to_int }}", "", false) + "\n<group name=\"top.ent.e5\">\nn {{ v | to_int }}\n</group>", "b e1 5\nn 5\n",
			[]string{"E " + dyn + " ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"}},
		{"valid: a literal key alone", "<group name=\"top.ent.e1\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>", "b 5\n", nil},
	})
}

// #803 (3): #752's array finding at an unbound sibling's key.
func TestYANGLiteralEntrySiblingArray803(t *testing.T) {
	b := "<group name=\"top.ent.{{ name }}\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>"
	u := func(p, body string) string { return "<group name=\"" + p + "\">\n" + body + "\n</group>" }
	arr := func(g string, line string) string {
		return "E top.ent.{{ name }} ent Field 'ent' entry 'e2' has an array, expected an object; saved by group '" + g + "' (unbound) @Default_Input:" + line
	}
	const rep = "W top.ent.{{ name }}  1 of 2 entries of list 'ent' in the output repeat the key (name) of an earlier entry (first: entry 1 repeats entry 0, name=\"e2\"); YANG requires them to differ; at 'top.ent.e2'" + leAt + " @:0"
	const x, xs = "n {{ x }} {{ v | to_int }}", "n {{ v | to_int }}"
	runLE803(t, []klCase{
		{"'{{ x }}'", b + "\n" + u("top.ent.{{ x }}", x), "b e1 5\nn e2 5\nn e2 6\n", []string{arr("top.ent.{{ x }}", "2"), rep}},
		{"'{{ x }}*'", b + "\n" + u("top.ent.{{ x }}*", x), "b e1 5\nn e2 5\nn e2 6\n", []string{arr("top.ent.{{ x }}*", "2"), rep}},
		{"'e2'", b + "\n" + u("top.ent.e2", xs), "b e1 5\nn 5\nn 6\n", []string{arr("top.ent.e2", "2"), rep}},
		{"'e2*'", b + "\n" + u("top.ent.e2*", xs), "b e1 5\nn 5\nn 6\n", []string{arr("top.ent.e2*", "2"), rep}},
		{"'{{ x }}*' saved first", u("top.ent.{{ x }}*", x) + "\n" + b, "n e2 5\nn e2 6\nb e1 5\n", []string{arr("top.ent.{{ x }}*", "1"), rep}},
		{"'{{ x }}' saved first", u("top.ent.{{ x }}", x) + "\n" + b, "n e2 5\nn e2 6\nb e1 5\n", []string{arr("top.ent.{{ x }}", "1"), rep}},
		// One record with '*': a list at the key all the same.
		{"'{{ x }}*', one record", b + "\n" + u("top.ent.{{ x }}*", x), "b e1 5\nn e2 5\n", []string{arr("top.ent.{{ x }}*", "2")}},
		{"'{{ x }}*', one record: a bad value", b + "\n" + u("top.ent.{{ x }}*", x), "b e1 5\nn e2 99999\n",
			[]string{arr("top.ent.{{ x }}*", "2"), "E top.ent.{{ name }} v Field 'v' value is out of range in item 0; at 'top.ent.e2'" + leAt + ", saved by group 'top.ent.{{ x }}*' (unbound) @Default_Input:2"}},
		{"'{{ x }}*', one record: a bad key", b + "\n" + u("top.ent.{{ x }}*", x), "b e1 5\nn x2 5\n",
			[]string{"E top.ent.{{ name }} ent Field 'ent' entry 'x2' has an array, expected an object; saved by group 'top.ent.{{ x }}*' (unbound) @Default_Input:2",
				"E top.ent.{{ name }} name Field 'name' value \"x2\" does not match pattern 'e[0-9]+' in item 0; at 'top.ent.x2'" + leAt + ", saved by group 'top.ent.{{ x }}*' (unbound) @:0"}},
		{"'{{ x }}', one record: valid", b + "\n" + u("top.ent.{{ x }}", x), "b e1 5\nn e2 5\n", nil},
		{"'{{ x }}*' with no bound path: nothing, as before", u("top.ent.{{ x }}*", x), "n e2 5\n", nil},
	})
}

// #803 (4): a nested list beside a literal bound path.
func TestYANGLiteralEntryNestedBeside803(t *testing.T) {
	nest := func(bp, up, body string) string {
		return "<group name=\"" + bp + "\" yang=\"ln:top/ent/sub\">\nb {{ id }} {{ v | to_int }}\n</group>\n<group name=\"" + up + "\">\n" + body + "\n</group>"
	}
	const g = "top.ent.e1.sub.{{ id }}"
	const bp = "top.ent.e1.sub.{{ id }}"
	at := func(e, k, grp string) string {
		return "; at 'top.ent." + e + ".sub." + k + "'" + leAt + ", saved by group '" + grp + "' (unbound)"
	}
	runLE803(t, []klCase{
		{"the issue", nest(bp, "top.ent.e2.sub.s0", "c {{ v | to_int }}"), "b s1 5\nc 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at("e2", "s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		{"the issue: valid", nest(bp, "top.ent.e2.sub.s0", "c {{ v | to_int }}"), "b s1 5\nc 5\n", nil},
		{"a bad key", nest(bp, "top.ent.e2.sub.x0", "c {{ v | to_int }}"), "b s1 5\nc 5\n",
			[]string{"E " + g + " id Field 'id' value \"x0\" does not match pattern 's[0-9]+'" + at("e2", "x0", "top.ent.e2.sub.x0") + " @:0"}},
		{"a bad key of the list above", nest(bp, "top.ent.x2.sub.s0", "c {{ v | to_int }}"), "b s1 5\nc 5\n",
			[]string{"E " + g + " name Field 'name' value \"x2\" does not match pattern 'e[0-9]+'; at 'top.ent.x2'" + leAt + " (value set by the template, not captured by this record's lines) @:0"}},
		{"a key leaf disagreeing", nest(bp, "top.ent.e2.sub.s0", "c {{ id }}"), "b s1 5\nc s5\n",
			[]string{"E " + g + " id List key 'id' is 's5', but the path segment 's0' keys this entry in the output" + at("e2", "s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		{"a field the list lacks", nest(bp, "top.ent.e2.sub.s0", "c {{ zz }}"), "b s1 5\nc 5\n",
			[]string{"W " + g + " zz Field 'zz' not defined in YANG schema" + at("e2", "s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		{"a variable segment", nest(bp, "top.ent.e2.sub.{{ i }}", "c {{ i }} {{ v | to_int }}"), "b s1 5\nc s0 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at("e2", "s0", "top.ent.e2.sub.{{ i }}") + " @Default_Input:2"}},
		{"'*'", nest(bp, "top.ent.e2.sub.s0*", "c {{ v | to_int }}"), "b s1 5\nc 99999\n",
			[]string{"E " + g + " sub Field 'sub' entry 's0' has an array, expected an object; saved by group 'top.ent.e2.sub.s0*' (unbound) @Default_Input:2",
				"E " + g + " v Field 'v' value is out of range in item 0" + at("e2", "s0", "top.ent.e2.sub.s0*") + " @Default_Input:2"}},
		{"'*': no other finding", nest(bp, "top.ent.e2.sub.s0*", "c {{ v | to_int }}"), "b s1 5\nc 5\n",
			[]string{"E " + g + " sub Field 'sub' entry 's0' has an array, expected an object; saved by group 'top.ent.e2.sub.s0*' (unbound) @Default_Input:2"}},
		{"'**'", nest(bp, "top.ent.e2.sub.s0**", "c {{ v | to_int }}"), "b s1 5\nc 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at("e2", "s0", "top.ent.e2.sub.s0**") + " @Default_Input:2"}},
		{"'**': valid", nest(bp, "top.ent.e2.sub.s0**", "c {{ v | to_int }}"), "b s1 5\nc 5\n", nil},
		{"the entry above's own value", nest(bp, "top.ent.e2", "c {{ v | to_int }}"), "b s1 5\nc 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range; at 'top.ent.e2'" + leAt + ", saved by group 'top.ent.e2' (unbound) @Default_Input:2"}},
		{"a literal bound key", "<group name=\"top.ent.e1.sub.s1\" yang=\"ln:top/ent/sub\">\nb {{ v | to_int }}\n</group>\n<group name=\"top.ent.e2.sub.s0\">\nc {{ v | to_int }}\n</group>", "b 5\nc 99999\n",
			[]string{"E top.ent.e1.sub.s1 v Field 'v' value is out of range" + at("e2", "s0", "top.ent.e2.sub.s0") + " @Default_Input:2"}},
		{"a literal bound key: valid", "<group name=\"top.ent.e1.sub.s1\" yang=\"ln:top/ent/sub\">\nb {{ v | to_int }}\n</group>\n<group name=\"top.ent.e2.sub.s0\">\nc {{ v | to_int }}\n</group>", "b 5\nc 5\n", nil},
		// Under the bound path's own entry, as before.
		{"under e1, as before", nest(bp, "top.ent.e1.sub.s0", "c {{ v | to_int }}"), "b s1 5\nc 99999\n",
			[]string{"E " + g + " v Field 'v' value is out of range" + at("e1", "s0", "top.ent.e1.sub.s0") + " @Default_Input:2"}},
		{"the bound group's bad value, as before", nest(bp, "top.ent.e2.sub.s0", "c {{ v | to_int }}"), "b s1 99999\nc 5\n",
			[]string{"E " + g + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
	})
}

// #803 (5): a key segment with a formatter on a '*' path. TTP writes
// the segment as it is: the key is the template's text, never checked
// or compared with a key leaf; the list at it is #752's.
func TestYANGLiteralEntryFormatterSegment803(t *testing.T) {
	b := func(path, list, body string) string {
		return "<group name=\"" + path + "\" yang=\"le:top/" + list + "\">\n" + body + "\n</group>"
	}
	arr := func(g, list, k string) string {
		return "E " + g + " " + list + " Field '" + list + "' entry '" + k + "' has an array, expected an object @Default_Input:1"
	}
	const a, c = "top.two.{{ a | upper }}.x*", "top.two.1.{{ c | upper }}*"
	runLE803(t, []klCase{
		{"the issue: a formatted first key", b(a, "two", "b {{ a | to_int }} {{ m }}"), "b 1 mm\n", []string{arr(a, "two", "{{ a | upper }}.x")}},
		{"a formatted first key: a bad value", b(a, "two", "b {{ a | to_int }} {{ m }} {{ v | to_int }}"), "b 1 mm 99999\n",
			[]string{arr(a, "two", "{{ a | upper }}.x"), "E " + a + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"a formatted first key: the literal last key leaf disagreeing", b(a, "two", "b {{ a | to_int }} {{ m }} {{ c }}"), "b 1 mm yy\n",
			[]string{arr(a, "two", "{{ a | upper }}.x"), "E " + a + " c List key 'c' is 'yy', but the path segment 'x' keys this entry in the output @Default_Input:1"}},
		{"a formatted first key: a missing mandatory leaf", b(a, "two", "b {{ a | to_int }}"), "b 1\n",
			[]string{arr(a, "two", "{{ a | upper }}.x"), "E " + a + " m Required field 'm' is missing in item 0 @Default_Input:1"}},
		{"the issue: a formatted last key, never compared", b(c, "two", "b {{ c }} {{ m }}"), "b yy mm\n", []string{arr(c, "two", "1.{{ c | upper }}")}},
		{"a formatted last key: a bad value", b(c, "two", "b {{ c }} {{ m }} {{ v | to_int }}"), "b yy mm 99999\n",
			[]string{arr(c, "two", "1.{{ c | upper }}"), "E " + c + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"a formatted last key: a bad key leaf it holds", b(c, "two", "b {{ c }} {{ m }}"), "b 9y mm\n",
			[]string{arr(c, "two", "1.{{ c | upper }}"), "E " + c + " c Field 'c' value \"9y\" does not match pattern '[a-z].*' in item 0 @Default_Input:1"}},
		{"one key, formatted, never compared", b("top.ent.{{ name | upper }}*", "ent", "b {{ name }} {{ v | to_int }}"), "b e1 5\n",
			[]string{arr("top.ent.{{ name | upper }}*", "ent", "{{ name | upper }}")}},
		// Without a formatter, as before.
		{"no formatter, as before", b("top.two.{{ a }}.x*", "two", "b {{ a | to_int }} {{ m }}"), "b 1 mm\n", []string{arr("top.two.{{ a }}.x*", "two", "1.x")}},
		{"no '*', as before", b("top.ent.{{ name | upper }}", "ent", "b {{ name }} {{ v | to_int }}"), "b e1 5\n", nil},
	})
}

// #803 (7): #802's leftovers.
func TestYANGLiteralEntryLeftovers802(t *testing.T) {
	const g = "E top.two.1.x "
	p := g + "two " + partial794("2", "top.two.2", "top.two.2", leAt)
	at := func(where, grp string) string {
		return "; at '" + where + "'" + leAt + ", saved by group '" + grp + "' (unbound)"
	}
	cfgStar := func(body string) string {
		return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.2\">\nc {{ m }}\n</group>\n<group name=\"top.two.2.cfg*\">\ne " + body + "\n</group>"
	}
	const cfgArr = g + "two Field 'two' entry '2.cfg' has an array, expected an object; saved by group 'top.two.2.cfg*' (unbound) @Default_Input:3"
	onlyCfg := func(path string) string {
		return "<group name=\"" + path + "\">\nc yy\n<group name=\"cfg\" yang=\"le:top/two/cfg\">\n q {{ q | to_int }}\n</group>\n</group>"
	}
	const made = "E cfg[0] two Field 'two' entry '2' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'two' with one segment per key, in the order of its key statement; at 'top.two.2'" + leAt + ", made by the path of group 'cfg' @:0"
	runLE803(t, []klCase{
		// (a) A list of records at a key named like a container: the
		// next key's entry, no container holding a list.
		{"a '*' at a container's name", cfgStar("{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 5 mm\n", []string{p, cfgArr}},
		{"a '*' at a container's name: a bad value", cfgStar("{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 99999 mm\n",
			[]string{p, cfgArr, g + "v Field 'v' value is out of range in item 0" + at("top.two.2.cfg", "top.two.2.cfg*") + " @Default_Input:3"}},
		{"a '*' at a container's name: the container's fields", cfgStar("{{ q | to_int }}"), "b 5 mm\nc mm\ne 5\n",
			[]string{p, cfgArr, g + "m Required field 'm' is missing in item 0" + at("top.two.2.cfg", "top.two.2.cfg*") + " @:0",
				"W top.two.1.x q Field 'q' not defined in YANG schema" + at("top.two.2.cfg", "top.two.2.cfg*") + " @Default_Input:3"}},
		{"a '*' at a container's name, bound", "<group name=\"top.two.2.cfg*\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>", "b 5 mm\n",
			[]string{"E top.two.2.cfg* two Field 'two' entry '2.cfg' has an array, expected an object @Default_Input:1"}},
		// (c) A one-segment level that holds only a bound child.
		{"only a bound child", onlyCfg("top.two.2"), "c yy\n q 3\n", []string{made}},
		{"only a bound child: its bad value", onlyCfg("top.two.2"), "c yy\n q 99999\n", []string{made, "E cfg[0] q Field 'q' value is out of range @Default_Input:2"}},
		{"only a bound child, three keys", "<group name=\"top.three.1.x\">\nc yy\n<group name=\"cfg\" yang=\"lt:top/three/cfg\">\n q {{ q | to_int }}\n</group>\n</group>", "c yy\n q 3\n",
			[]string{"E cfg[0] three Field 'three' entry '1.x' is keyed by 2 of the list's 3 keys (a b c): a path keys an entry of 'three' with one segment per key, in the order of its key statement; at 'top.three.1.x'" + leAt + ", made by the path of group 'cfg' @:0"}},
		{"a segment per key: valid", "<group name=\"top.two.2.yy\">\nc {{ m }}\n<group name=\"cfg\" yang=\"le:top/two/cfg\">\n q {{ q | to_int }}\n</group>\n</group>", "c mm\n q 3\n", nil},
	})
}

// per_input and per_template results for the shapes.
func TestYANGLiteralEntryPerInputPerTemplate803(t *testing.T) {
	perTpl := func(tpl string) string { return "<template results=\"per_template\">\n" + tpl + "\n</template>" }
	three := above803("top.three.1.x", "n {{ c }} {{ m }} {{ v | to_int }}")
	rec := "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent\">\nn {{ name }}\n</group>"
	sib := "<group name=\"top.ent.{{ name }}\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.{{ x }}*\">\nn {{ x }} {{ v | to_int }}\n</group>"
	nest := "<group name=\"top.ent.e1.sub.{{ id }}\" yang=\"ln:top/ent/sub\">\nb {{ id }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.e2.sub.s0\">\nc {{ v | to_int }}\n</group>"
	fmtd := "<group name=\"top.two.{{ a | upper }}.x*\" yang=\"le:top/two\">\nb {{ a | to_int }} {{ m }}\n</group>"
	const i1, i2, out = " in the output of input 'i1'", " in the output of input 'i2'", " in the output"
	runLE803(t, []klCase{
		{"per_input, three keys", three, gottp.Inputs{"i1": "n yy mm 5\n q 3\n", "i2": "n yy mm 99999\n q 3\n"},
			[]string{"E cfg[0] three " + three803("1.x", "top.three.1.x", "top.three.1.x", i1), "E cfg[0] three " + three803("1.x", "top.three.1.x", "top.three.1.x", i2),
				"E cfg[0] v Field 'v' value is out of range; at 'top.three.1.x'" + i2 + ", saved by group 'top.three.1.x' (unbound) @i2:1"}},
		{"per_input, a record at the list", rec, gottp.Inputs{"i1": "b e1 5\n", "i2": "b e2 5\nn e5\n"},
			[]string{"E top.ent.{{ name }}*  'top.ent[1].name'" + i2 + " is \"e5\", not a record, where YANG has an entry of the list 'ent' there, saved by group 'top.ent' (unbound) @:0",
				"entry 'e1' has an array, expected an object @i1:1", "entry 'e2' has an array, expected an object @i2:1"}},
		{"per_input, a sibling's array", sib, gottp.Inputs{"i1": "b e1 5\nn e2 5\n", "i2": "b e1 5\n"},
			[]string{"E top.ent.{{ name }} ent Field 'ent' entry 'e2' has an array, expected an object; saved by group 'top.ent.{{ x }}*' (unbound) @i1:2"}},
		{"per_input, nested beside", nest, gottp.Inputs{"i1": "b s1 5\nc 5\n", "i2": "b s1 5\nc 99999\n"},
			[]string{"E top.ent.e1.sub.{{ id }} v Field 'v' value is out of range; at 'top.ent.e2.sub.s0'" + i2 + ", saved by group 'top.ent.e2.sub.s0' (unbound) @i2:2"}},
		{"per_input, a formatted key", fmtd, gottp.Inputs{"i1": "b 1 mm\n", "i2": "b 2 mm\n"},
			[]string{"entry '{{ a | upper }}.x' has an array, expected an object @i1:1", "entry '{{ a | upper }}.x' has an array, expected an object @i2:1"}},
		{"per_template, three keys", perTpl(three), gottp.Inputs{"i1": "n yy mm 99999\n q 3\n"},
			[]string{"E cfg[0] three " + three803("1.x", "top.three.1.x", "top.three.1.x", out),
				"E cfg[0] v Field 'v' value is out of range; at 'top.three.1.x'" + out + ", saved by group 'top.three.1.x' (unbound) @i1:1"}},
		{"per_template, a record at the list", perTpl(rec), gottp.Inputs{"i1": "b e1 5\n", "i2": "n e5\n"},
			[]string{"E top.ent.{{ name }}*  'top.ent[1].name'" + out + " is \"e5\", not a record, where YANG has an entry of the list 'ent' there, saved by group 'top.ent' (unbound) @:0",
				"entry 'e1' has an array, expected an object @i1:1"}},
		{"per_template, a sibling's array", perTpl(sib), gottp.Inputs{"i1": "b e1 5\n", "i2": "n e2 5\n"},
			[]string{"E top.ent.{{ name }} ent Field 'ent' entry 'e2' has an array, expected an object; saved by group 'top.ent.{{ x }}*' (unbound) @i2:1"}},
		{"per_template, nested beside", perTpl(nest), gottp.Inputs{"i1": "b s1 5\n", "i2": "c 99999\n"},
			[]string{"E top.ent.e1.sub.{{ id }} v Field 'v' value is out of range; at 'top.ent.e2.sub.s0'" + out + ", saved by group 'top.ent.e2.sub.s0' (unbound) @i2:1"}},
		{"per_template, a formatted key", perTpl(fmtd), gottp.Inputs{"i1": "b 1 mm\n"}, []string{"entry '{{ a | upper }}.x' has an array, expected an object @i1:1"}},
	})
}

// Judging stays linear in the new shapes: N sibling entries each holding
// a nested list's map beside a literal bound path, N entries of a list
// with three keys keyed by two segments, and N records at a bound list's
// map. What binding adds over the same template unbound is measured at
// 2,000 rows and 8 times that; it may grow at most 1.75 times as fast as
// the rows, as #785's test allows.
func TestYANGLiteralEntryScalesLinearly803(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	t.Run("nested beside a literal path", func(t *testing.T) {
		scale803(t, "<group name=\"top.ent.e1.sub.{{ id }}\"%[1]s>\nb {{ id }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.{{ x }}.sub.s0\">\nn {{ x }} {{ v | to_int }}\n</group>",
			[]string{" yang=\"ln:top/ent/sub\""}, "b s1 5\n", "n e%[1]d 99999\n", "value is out of range", 1)
	})
	t.Run("three keys, two segments", func(t *testing.T) {
		scale803(t, "<group name=\"top.three.{{ p }}.x\">\nn {{ p }} {{ c }} {{ m }} {{ v | to_int }}\n<group name=\"cfg\"%[1]s>\n q {{ q | to_int }}\n</group>\n</group>",
			[]string{" yang=\"lt:top/three/cfg\""}, "", "n %[1]d yy mm 99999\n q 3\n", "value is out of range", 1)
	})
	t.Run("records at the list", func(t *testing.T) {
		scale803(t, "<group name=\"top.ent.{{ name }}*\"%[1]s>\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent\">\nn {{ name }} {{ v | to_int }}\n</group>",
			[]string{" yang=\"le:top/ent\""}, "b e1 5\n", "n e%[1]d 99999\n", "not a record", 2)
	})
}

// scale803 is scale785 for tpl, a format of the yang= attributes attrs,
// against leMod, leNest and leThree: each row gives per findings holding
// find.
func scale803(t *testing.T, tpl string, attrs []string, head, row, find string, per int) {
	args := make([]interface{}, len(attrs))
	none := make([]interface{}, len(attrs))
	for i, a := range attrs {
		args[i], none[i] = a, ""
	}
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, args...))
	if err != nil {
		t.Fatal(err)
	}
	unbound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, none...))
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows = 2000
		factor    = 8
		slack     = 1.75
		attempts  = 3
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"le": leMod, "ln": leNest, "lt": leThree}}}
	best := func(ct *gottp.CompiledTemplate, in gottp.Inputs, check func(*gottp.ParseResult)) time.Duration {
		b := time.Duration(1<<62 - 1)
		for i := 0; i < 2; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < b {
				b = d
			}
			if i == 0 && check != nil {
				check(res)
			}
		}
		return b
	}
	added := func(rows int) time.Duration {
		var sb strings.Builder
		sb.WriteString(head)
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, row, i+2)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		with := best(bound, in, func(res *gottp.ParseResult) {
			n := 0
			for _, vr := range res.ValidationResults {
				for _, e := range vr.Errors {
					if strings.Contains(e.Message, find) {
						n++
					}
				}
			}
			if n < per*rows {
				t.Fatalf("want at least %d findings holding %q, got %d", per*rows, find, n)
			}
		})
		without := best(unbound, in, nil)
		if with <= without {
			return time.Microsecond
		}
		return with - without
	}
	limit := slack * float64(factor)
	ratio := -1.0
	for a := 1; a <= attempts && (ratio < 0 || ratio > limit); a++ {
		large, small := added(factor*smallRows), added(smallRows)
		r := float64(large) / float64(small)
		t.Logf("%d rows: %v added; %d rows: %v added; ratio %.1fx (attempt %d; linear is %dx)", smallRows, small, factor*smallRows, large, r, a, factor)
		if ratio < 0 || r < ratio {
			ratio = r
		}
	}
	if ratio > limit {
		t.Errorf("#803 scaling regressed: %dx more rows cost %.1fx more (limit %.0fx)", factor, ratio, limit)
	}
}
