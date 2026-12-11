package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// #794: leftovers of #785 around literal list entries (the leMod schema).
//
//  1. A bound "{{ name }}*" and 2. a bound "e1*" keep #752's "entry 'e1'
//     has an array" beside an unbound sibling entry.
//  3. A list with two keys given one segment above a bound child
//     (top.two.2.cfg bound to top/two/cfg) is the list's map all the same:
//     the record there is reported as keyed by fewer segments, and
//     checked as the entry.
//  4. A list under a dynamic segment the schema doesn't name, above a
//     bound child: judged as #785 judges a dynamic segment above a list
//     (where the bound group saved through it).
//  5. A variable key segment of a list above a bound nested list is that
//     list's entry whatever its value: the nested list's map under each
//     of its keys is judged.
//  6. A bound "two.1.x*" (two keys, the last followed by one '*'): no
//     false missing key, and #752's array finding.
//  7. A record a one-segment path saved at a level of a two-key list's
//     map, merged into a list beside a bound path's level: checked.
//  8. A dict at a key of such a record that names a node of the list:
//     read as that node only when its fields are the node's; as the next
//     key's entry when none are; one warning when it holds both.

// leNest has a list nested in a list.
const leNest = `module ln { yang-version 1.1; namespace "urn:ln"; prefix ln;
  container top { config false;
    list ent { key name;
      leaf name { type string { pattern 'e[0-9]+'; } }
      leaf v { type int16; }
      list sub { key id;
        leaf id { type string { pattern 's[0-9]+'; } }
        leaf v { type int16; } } } }
}`

func runLE794(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"le": leMod, "ln": leNest})
}

// partial794 is #785's finding about an entry of two its path keyed with
// one segment, at key k (at where), saved by group g, in the output of
// input in.
func partial794(k, where, g, in string) string {
	return "Field 'two' entry '" + k + "' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'two' with one segment per key, in the order of its key statement; at '" + where + "'" + in + ", saved by group '" + g + "' (unbound) @:0"
}

// #794 (1, 2): #752's array finding beside an unbound sibling.
func TestYANGLiteralEntryStarSibling794(t *testing.T) {
	dyn := func(path, body string) string {
		return "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	lit := func(path, body string) string {
		return "<group name=\"top.ent.e1*\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	const dynArr = "E top.ent.{{ name }}* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"
	runLE794(t, []klCase{
		{"1: the issue", dyn("top.ent.e0", "n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{dynArr}},
		{"1: a bad value beside", dyn("top.ent.e0", "n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{dynArr, "E top.ent.{{ name }}* v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"1: a bad value in the bound records", dyn("top.ent.e0", "n {{ v | to_int }}"), "b e1 99999\nn 5\n",
			[]string{dynArr, "E top.ent.{{ name }}* v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"1: a bad bound key", dyn("top.ent.e0", "n {{ v | to_int }}"), "b x1 5\nn 5\n",
			[]string{"E top.ent.{{ name }}* ent Field 'ent' entry 'x1' has an array, expected an object @Default_Input:1",
				"E top.ent.{{ name }}* name Field 'name' value \"x1\" does not match pattern 'e[0-9]+' in item 0 @Default_Input:1"}},
		{"1: a variable sibling", dyn("top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b e1 5\nn e0 5\n", []string{dynArr}},
		{"1: a '**' sibling", dyn("top.ent.e0**", "n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{dynArr}},
		{"1: an object entry alone, valid", "<group name=\"top.ent.{{ name }}\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>", "b e1 5\nn 5\n", nil},

		{"2: the issue", lit("top.ent.e0", "n {{ v | to_int }}"), "b 5\nn 5\n", []string{starArr}},
		{"2: a bad value beside", lit("top.ent.e0", "n {{ v | to_int }}"), "b 5\nn 99999\n",
			[]string{starArr, "E top.ent.e1* v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"2: a bad key beside", lit("top.ent.x0", "n {{ v | to_int }}"), "b 5\nn 5\n",
			[]string{starArr, "E top.ent.e1* name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.x0' (unbound) @:0"}},
		{"2: a key leaf disagreeing beside", lit("top.ent.e0", "n {{ name }}"), "b 5\nn e2\n",
			[]string{starArr, "E top.ent.e1* name List key 'name' is 'e2', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"2: a missing mandatory leaf beside", "<group name=\"top.req.r1*\" yang=\"le:top/req\">\nb {{ m }}\n</group>\n<group name=\"top.req.r0\">\nn {{ name }}\n</group>", "b x\nn r0\n",
			[]string{"E top.req.r1* req Field 'req' entry 'r1' has an array, expected an object @Default_Input:1",
				"E top.req.r1* m Required field 'm' is missing; at 'top.req.r0'" + leAt + ", saved by group 'top.req.r0' (unbound) @:0"}},
		{"2: '**' on the bound entry, valid", "<group name=\"top.ent.e1**\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>", "b 5\nn 5\n", nil},
	})
}

// #794 (3): a list with two keys given one segment above a bound child.
func TestYANGLiteralEntryTwoKeysAbove794(t *testing.T) {
	above := func(path, body string) string { return leAbove("two", path, body) }
	p := func(k, g string) string { return "E cfg[0] two " + partial794(k, "top.two."+k, g, leAt) }
	issue := above("top.two.2", "c {{ c }} {{ m }} {{ v | to_int }}")
	runLE794(t, []klCase{
		{"the issue", issue, "c yy mm 99999\n q 3\n",
			[]string{p("2", "top.two.2"), "E cfg[0] v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:1"}},
		// The path keys the entry with one segment for two keys: that is
		// the finding (#785's), on output that is otherwise valid.
		{"no other finding", issue, "c yy mm 5\n q 3\n", []string{p("2", "top.two.2")}},
		{"a bad key leaf it holds", issue, "c 1y mm 5\n q 3\n",
			[]string{p("2", "top.two.2"), "E cfg[0] c Field 'c' value \"1y\" does not match pattern '[a-z].*'; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:1"}},
		{"a bad key its segment gave", above("top.two.999", "c {{ c }} {{ m }}"), "c yy mm\n q 3\n",
			[]string{p("999", "top.two.999"), "E cfg[0] a Field 'a' value is out of range; at 'top.two.999'" + leAt + ", saved by group 'top.two.999' (unbound) @:0"}},
		{"a key leaf disagreeing with its segment", above("top.two.2", "c {{ a | to_int }} {{ c }} {{ m }}"), "c 3 yy mm\n q 3\n",
			[]string{p("2", "top.two.2"), "E cfg[0] a List key 'a' is '3', but the path segment '2' keys this entry in the output; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:1"}},
		{"a missing mandatory leaf", above("top.two.2", "c {{ c }}"), "c yy\n q 3\n",
			[]string{p("2", "top.two.2"), "E cfg[0] m Required field 'm' is missing; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @:0"}},
		{"a field the list lacks", above("top.two.2", "c {{ c }} {{ m }} {{ zz }}"), "c yy mm 1\n q 3\n",
			[]string{p("2", "top.two.2"), "W cfg[0] zz Field 'zz' not defined in YANG schema; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:1"}},
		{"a variable segment", above("top.two.{{ p }}", "c {{ p }} {{ c }} {{ m }} {{ v | to_int }}"), "c 2 yy mm 99999\n q 3\n",
			[]string{p("2", "top.two.{{ p }}"), "E cfg[0] v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.{{ p }}' (unbound) @Default_Input:1"}},
		{"a variable segment: a bad key", above("top.two.{{ p }}", "c {{ p }} {{ c }} {{ m }}"), "c 999 yy mm\n q 3\n",
			[]string{p("999", "top.two.{{ p }}"), "E cfg[0] a Field 'a' value is out of range; at 'top.two.999'" + leAt + ", saved by group 'top.two.{{ p }}' (unbound) @Default_Input:1"}},
		{"'*'", above("top.two.2*", "c {{ c }} {{ m }} {{ v | to_int }}"), "c yy mm 99999\n q 3\n",
			[]string{p("2", "top.two.2*"), "E cfg[0] v Field 'v' value is out of range in item 0; at 'top.two.2'" + leAt + ", saved by group 'top.two.2*' (unbound) @Default_Input:1"}},
		{"'**'", above("top.two.2**", "c {{ c }} {{ m }} {{ v | to_int }}"), "c yy mm 99999\n q 3\n",
			[]string{p("2", "top.two.2**"), "E cfg[0] v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.2**' (unbound) @Default_Input:1"}},
		// The bound child's own value, as before; nothing blames it.
		{"the bound child's bad value", above("top.two.2", "c {{ c }} {{ m }}"), "c yy mm\n q 99999\n",
			[]string{p("2", "top.two.2"), "E cfg[0] q Field 'q' value is out of range @Default_Input:2"}},
		// Controls: a segment per key, unchanged.
		{"a segment per key: valid", above("top.two.2.yy", "c {{ m }} {{ v | to_int }}"), "c mm 5\n q 3\n", nil},
		{"a segment per key: a bad value", above("top.two.2.yy", "c {{ m }} {{ v | to_int }}"), "c mm 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.two.2.yy'" + leAt + ", saved by group 'top.two.2.yy' (unbound) @Default_Input:1"}},
	})
}

// #794 (4): a list under a dynamic segment the schema doesn't name,
// above a bound child.
func TestYANGLiteralEntryDynamicAbove794(t *testing.T) {
	ent := func(path, body string) string { return leAbove("ent", path, body) }
	lit := ent("top.{{ d }}.ent.e1", "d {{ d }} v {{ v | to_int }}")
	dyn := ent("top.{{ d }}.ent.{{ n }}", "d {{ d }} {{ n }} v {{ v | to_int }}")
	at := func(k, g string) string {
		return "; at 'top.sub.ent." + k + "'" + leAt + ", saved by group '" + g + "' (unbound)"
	}
	runLE794(t, []klCase{
		{"the issue", lit, "d sub v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range" + at("e1", "top.{{ d }}.ent.e1") + " @Default_Input:1"}},
		{"valid", lit, "d sub v 5\n q 3\n", nil},
		{"a bad literal key", ent("top.{{ d }}.ent.x1", "d {{ d }} v {{ v | to_int }}"), "d sub v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x1\" does not match pattern 'e[0-9]+'" + at("x1", "top.{{ d }}.ent.x1") + " @:0"}},
		{"a key leaf disagreeing", ent("top.{{ d }}.ent.e1", "d {{ d }} {{ name }}"), "d sub e2\n q 3\n",
			[]string{"E cfg[0] name List key 'name' is 'e2', but the path segment 'e1' keys this entry in the output" + at("e1", "top.{{ d }}.ent.e1") + " @Default_Input:1"}},
		{"a field the list lacks", ent("top.{{ d }}.ent.e1", "d {{ d }} {{ zz }}"), "d sub 5\n q 3\n",
			[]string{"W cfg[0] zz Field 'zz' not defined in YANG schema" + at("e1", "top.{{ d }}.ent.e1") + " @Default_Input:1"}},
		{"a missing mandatory leaf", leAbove("req", "top.{{ d }}.req.r1", "d {{ d }} {{ name }}"), "d sub r1\n q 3\n",
			[]string{"E cfg[0] m Required field 'm' is missing; at 'top.sub.req.r1'" + leAt + ", saved by group 'top.{{ d }}.req.r1' (unbound) @:0"}},
		{"a variable key: valid", dyn, "d sub e1 v 5\n q 3\n", nil},
		{"a variable key: a bad value", dyn, "d sub e1 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range" + at("e1", "top.{{ d }}.ent.{{ n }}") + " @Default_Input:1"}},
		{"a variable key: a bad key", dyn, "d sub x1 v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x1\" does not match pattern 'e[0-9]+'" + at("x1", "top.{{ d }}.ent.{{ n }}") + " @Default_Input:1"}},
		{"'*'", ent("top.{{ d }}.ent.e1*", "d {{ d }} v {{ v | to_int }}"), "d sub v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range in item 0" + at("e1", "top.{{ d }}.ent.e1*") + " @Default_Input:1"}},
		{"'**'", ent("top.{{ d }}.ent.e1**", "d {{ d }} v {{ v | to_int }}"), "d sub v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range" + at("e1", "top.{{ d }}.ent.e1**") + " @Default_Input:1"}},
		{"'**': valid", ent("top.{{ d }}.ent.e1**", "d {{ d }} v {{ v | to_int }}"), "d sub v 5\n q 3\n", nil},
		{"a static segment the schema doesn't name", ent("top.zz.ent.e1", "v {{ v | to_int }}"), "v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.zz.ent.e1'" + leAt + ", saved by group 'top.zz.ent.e1' (unbound) @Default_Input:1"}},
		// Beside, through the key the bound child saved under: judged
		// (#785's rule); through another key: not known, nothing.
		{"an entry beside it", lit + "\n<group name=\"top.sub.ent.e0\">\nn {{ v | to_int }}\n</group>", "d sub v 5\n q 3\nn 99999\n",
			[]string{"E cfg[0] v Field 'v' value is out of range" + at("e0", "top.sub.ent.e0") + " @Default_Input:3"}},
		{"unknowable: another key", lit + "\n<group name=\"top.other.ent.e0\">\nn {{ v | to_int }}\n</group>", "d sub v 5\n q 3\nn 99999\n", nil},
		{"the bound child's bad value", lit, "d sub v 5\n q 99999\n",
			[]string{"E cfg[0] q Field 'q' value is out of range @Default_Input:2"}},
	})
}

// #794 (5): a variable key segment above a bound nested list.
func TestYANGLiteralEntryNestedUnderVariable794(t *testing.T) {
	nest := func(path, body string) string {
		return "<group name=\"top.ent.{{ n }}.sub.s1\" yang=\"ln:top/ent/sub\">\nb {{ n }} {{ v | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	const g = "E top.ent.{{ n }}.sub.s1 "
	at := func(e, k, grp string) string {
		return "; at 'top.ent." + e + ".sub." + k + "'" + leAt + ", saved by group '" + grp + "' (unbound)"
	}
	runLE794(t, []klCase{
		{"the issue", nest("top.ent.e7.sub.s0", "c {{ v | to_int }}"), "b e1 5\nc 99999\n",
			[]string{g + "v Field 'v' value is out of range" + at("e7", "s0", "top.ent.e7.sub.s0") + " @Default_Input:2"}},
		{"valid", nest("top.ent.e7.sub.s0", "c {{ v | to_int }}"), "b e1 5\nc 5\n", nil},
		{"a bad key", nest("top.ent.e7.sub.x0", "c {{ v | to_int }}"), "b e1 5\nc 5\n",
			[]string{g + "id Field 'id' value \"x0\" does not match pattern 's[0-9]+'" + at("e7", "x0", "top.ent.e7.sub.x0") + " @:0"}},
		{"a key leaf disagreeing", nest("top.ent.e7.sub.s0", "c {{ id }}"), "b e1 5\nc s5\n",
			[]string{g + "id List key 'id' is 's5', but the path segment 's0' keys this entry in the output" + at("e7", "s0", "top.ent.e7.sub.s0") + " @Default_Input:2"}},
		{"a field the list lacks", nest("top.ent.e7.sub.s0", "c {{ zz }}"), "b e1 5\nc 5\n",
			[]string{"W top.ent.{{ n }}.sub.s1 zz Field 'zz' not defined in YANG schema" + at("e7", "s0", "top.ent.e7.sub.s0") + " @Default_Input:2"}},
		{"a variable segment", nest("top.ent.e7.sub.{{ i }}", "c {{ i }} {{ v | to_int }}"), "b e1 5\nc s0 99999\n",
			[]string{g + "v Field 'v' value is out of range" + at("e7", "s0", "top.ent.e7.sub.{{ i }}") + " @Default_Input:2"}},
		{"'*'", nest("top.ent.e7.sub.s0*", "c {{ v | to_int }}"), "b e1 5\nc 99999\n",
			[]string{g + "v Field 'v' value is out of range in item 0" + at("e7", "s0", "top.ent.e7.sub.s0*") + " @Default_Input:2"}},
		{"'**'", nest("top.ent.e7.sub.s0**", "c {{ v | to_int }}"), "b e1 5\nc 99999\n",
			[]string{g + "v Field 'v' value is out of range" + at("e7", "s0", "top.ent.e7.sub.s0**") + " @Default_Input:2"}},
		{"'**': valid", nest("top.ent.e7.sub.s0**", "c {{ v | to_int }}"), "b e1 5\nc 5\n", nil},
		{"under the bound group's own key, as before", nest("top.ent.e1.sub.s0", "c {{ v | to_int }}"), "b e1 5\nc 99999\n",
			[]string{g + "v Field 'v' value is out of range" + at("e1", "s0", "top.ent.e1.sub.s0") + " @Default_Input:2"}},
	})
}

// #794 (6): a bound two.1.x* (two keys, the last followed by one '*').
func TestYANGLiteralEntryTwoKeyStar794(t *testing.T) {
	b := func(path, body string) string {
		return "<group name=\"" + path + "\" yang=\"le:top/two\">\n" + body + "\n</group>"
	}
	arr := func(g, k string) string {
		return "E " + g + " two Field 'two' entry '" + k + "' has an array, expected an object @Default_Input:1"
	}
	const g = "top.two.1.x*"
	runLE794(t, []klCase{
		{"the issue", b(g, "b {{ v | to_int }} {{ m }}"), "b 5 mm\n", []string{arr(g, "1.x")}},
		{"a bad value", b(g, "b {{ v | to_int }} {{ m }}"), "b 99999 mm\n",
			[]string{arr(g, "1.x"), "E " + g + " v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"a bad first key", b("top.two.999.x*", "b {{ v | to_int }} {{ m }}"), "b 5 mm\n",
			[]string{arr("top.two.999.x*", "999.x"), "E top.two.999.x* a Field 'a' value is out of range in item 0 @:0"}},
		{"a bad last key", b("top.two.1.9x*", "b {{ v | to_int }} {{ m }}"), "b 5 mm\n",
			[]string{arr("top.two.1.9x*", "1.9x"), "E top.two.1.9x* c Field 'c' value \"9x\" does not match pattern '[a-z].*' in item 0 @:0"}},
		{"the last key leaf disagreeing", b(g, "b {{ v | to_int }} {{ m }} {{ c }}"), "b 5 mm yy\n",
			[]string{arr(g, "1.x"), "E " + g + " c List key 'c' is 'yy', but the path segment 'x' keys this entry in the output @Default_Input:1"}},
		{"the first key leaf disagreeing", b(g, "b {{ v | to_int }} {{ m }} {{ a | to_int }}"), "b 5 mm 3\n",
			[]string{arr(g, "1.x"), "E " + g + " a List key 'a' is '3', but the path segment '1' keys this entry in the output @Default_Input:1"}},
		{"key leaves agreeing", b(g, "b {{ v | to_int }} {{ m }} {{ a | to_int }} {{ c }}"), "b 5 mm 1 x\n", []string{arr(g, "1.x")}},
		{"a missing mandatory leaf", b(g, "b {{ v | to_int }}"), "b 5\n",
			[]string{arr(g, "1.x"), "E " + g + " m Required field 'm' is missing in item 0 @Default_Input:1"}},
		{"a variable first key", b("top.two.{{ a }}.x*", "b {{ a | to_int }} {{ m }}"), "b 1 mm\n", []string{arr("top.two.{{ a }}.x*", "1.x")}},
		{"a variable last key", b("top.two.1.{{ c }}*", "b {{ c }} {{ m }}"), "b yy mm\n", []string{arr("top.two.1.{{ c }}*", "1.yy")}},
		{"two records", b(g, "b {{ v | to_int }} {{ m }}"), "b 5 mm\nb 6 mm\n",
			[]string{arr(g, "1.x"), "W " + g + "  1 of 2 records repeat the key (a c) of an earlier record (first: item 1 repeats item 0, a=1, c=\"x\")"}},
		// Entries beside it, judged as #773 judges them.
		{"an unbound sibling: valid", b(g, "b {{ v | to_int }} {{ m }}") + "\n<group name=\"top.two.1.y\">\nc {{ v | to_int }} {{ m }}\n</group>", "b 5 mm\nc 5 mm\n", []string{arr(g, "1.x")}},
		{"an unbound sibling: a bad value", b(g, "b {{ v | to_int }} {{ m }}") + "\n<group name=\"top.two.2.y\">\nc {{ v | to_int }} {{ m }}\n</group>", "b 5 mm\nc 99999 mm\n",
			[]string{arr(g, "1.x"), "E " + g + " v Field 'v' value is out of range; at 'top.two.2.y'" + leAt + ", saved by group 'top.two.2.y' (unbound) @Default_Input:2"}},
		// '**' merges into the entry: valid, as before.
		{"'**': valid", b("top.two.1.x**", "b {{ v | to_int }} {{ m }}"), "b 5 mm\n", nil},
		{"'**': a bad value", b("top.two.1.x**", "b {{ v | to_int }} {{ m }}"), "b 99999 mm\n",
			[]string{"E top.two.1.x** v Field 'v' value is out of range @Default_Input:1"}},
	})
}

// #794 (7): a one-segment record merged into a list beside a bound
// path's level of a two-key list's map.
func TestYANGLiteralEntryMergedBesideLevel794(t *testing.T) {
	two := func(path, body string) string {
		return "<group name=\"top.two.2.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	const g = "E top.two.2.x "
	arr := g + "two Field 'two' entry '2' has an array, expected an object @:0"
	p := func(grp string) string { return g + "two " + partial794("2", "top.two.2", grp, leAt) }
	at := func(where, grp string) string {
		return "; at '" + where + "'" + leAt + ", saved by group '" + grp + "' (unbound)"
	}
	runLE794(t, []klCase{
		{"the issue", two("top.two.2", "c {{ v | to_int }} {{ m }}"), "b 5 mm\nc 99999 mm\n",
			[]string{arr, p("top.two.2"), g + "v Field 'v' value is out of range" + at("top.two.2[1]", "top.two.2") + " @Default_Input:2"}},
		{"no other finding", two("top.two.2", "c {{ v | to_int }} {{ m }}"), "b 5 mm\nc 5 mm\n", []string{arr, p("top.two.2")}},
		{"a bad key leaf", two("top.two.2", "c {{ c }} {{ m }}"), "b 5 mm\nc 1y mm\n",
			[]string{arr, p("top.two.2"), g + "c Field 'c' value \"1y\" does not match pattern '[a-z].*'" + at("top.two.2[1]", "top.two.2") + " @Default_Input:2"}},
		// At the record's own item, as its other findings are (#803).
		{"a key leaf disagreeing", two("top.two.2", "c {{ a | to_int }} {{ m }}"), "b 5 mm\nc 3 mm\n",
			[]string{arr, p("top.two.2"), g + "a List key 'a' is '3', but the path segment '2' keys this entry in the output" + at("top.two.2[1]", "top.two.2") + " @Default_Input:2"}},
		{"a missing mandatory leaf", two("top.two.2", "c {{ v | to_int }}"), "b 5 mm\nc 5\n",
			[]string{arr, p("top.two.2"), g + "m Required field 'm' is missing" + at("top.two.2[1]", "top.two.2") + " @:0"}},
		{"'*'", two("top.two.2*", "c {{ v | to_int }} {{ m }}"), "b 5 mm\nc 99999 mm\n",
			[]string{arr, p("top.two.2*"), g + "v Field 'v' value is out of range" + at("top.two.2[1]", "top.two.2*") + " @Default_Input:2"}},
		{"'**' (merged into the level)", two("top.two.2**", "c {{ v | to_int }} {{ m }}"), "b 5 mm\nc 99999 mm\n",
			[]string{p("top.two.2**"), g + "v Field 'v' value is out of range" + at("top.two.2", "top.two.2**") + " @Default_Input:2"}},
		{"the record first (merged)", "<group name=\"top.two.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.2.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>", "c 99999 mm\nb 5 mm\n",
			[]string{p("top.two.2"), g + "v Field 'v' value is out of range" + at("top.two.2", "top.two.2") + " @Default_Input:1"}},
		{"the bound entry's bad value, as before", two("top.two.2", "c {{ v | to_int }} {{ m }}"), "b 99999 mm\nc 5 mm\n",
			[]string{arr, p("top.two.2"), g + "v Field 'v' value is out of range in item 0 @Default_Input:1"}},
	})
}

// #794 (8): a key of a one-segment record that names a node of the list.
func TestYANGLiteralEntryKeyNamedLikeNode794(t *testing.T) {
	sep := func(child, body string) string {
		return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.2\">\nc {{ m }}\n</group>\n<group name=\"top.two.2." + child + "\">\ne " + body + "\n</group>"
	}
	childGrp := func(child, body string) string {
		return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.2\">\nc {{ m }}\n<group name=\"" + child + "\">\n q " + body + "\n</group>\n</group>"
	}
	const g = "E top.two.1.x "
	p := func() string { return g + "two " + partial794("2", "top.two.2", "top.two.2", leAt) }
	at := func(where, grp string) string {
		return "; at '" + where + "'" + leAt + ", saved by group '" + grp + "' (unbound)"
	}
	runLE794(t, []klCase{
		// The issue: cfg's fields are the entry's, none cfg's: the second
		// key's value.
		{"the issue", sep("cfg", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 99999 mm\n",
			[]string{p(), g + "v Field 'v' value is out of range" + at("top.two.2.cfg", "top.two.2.cfg") + " @Default_Input:3"}},
		{"the issue: valid", sep("cfg", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 5 mm\n", []string{p()}},
		{"a leaf's name", sep("v", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 99999 mm\n",
			[]string{p(), g + "v Field 'v' value is out of range" + at("top.two.2.v", "top.two.2.v") + " @Default_Input:3"}},
		{"a leaf's name: valid", sep("v", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 5 mm\n", []string{p()}},
		{"a key leaf disagreeing", sep("cfg", "{{ c }} {{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne zz 5 mm\n",
			[]string{p(), g + "c List key 'c' is 'zz', but the path segment 'cfg' keys this entry in the output" + at("top.two.2.cfg", "top.two.2.cfg") + " @Default_Input:3"}},
		{"a missing mandatory leaf", sep("cfg", "{{ v | to_int }}"), "b 5 mm\nc mm\ne 5\n",
			[]string{p(), g + "m Required field 'm' is missing" + at("top.two.2.cfg", "top.two.2.cfg") + " @:0"}},
		{"'**'", sep("cfg**", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\ne 99999 mm\n",
			[]string{p(), g + "v Field 'v' value is out of range" + at("top.two.2.cfg", "top.two.2.cfg**") + " @Default_Input:3"}},
		{"a child group", childGrp("cfg", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\n q 99999 mm\n",
			[]string{p(), g + "v Field 'v' value is out of range" + at("top.two.2.cfg", "cfg") + " @Default_Input:3"}},
		{"a child group: valid", childGrp("cfg", "{{ v | to_int }} {{ m }}"), "b 5 mm\nc mm\n q 5 mm\n", []string{p()}},
		// cfg's own fields: the node, as before.
		{"the node: a bad value", childGrp("cfg", "{{ q | to_int }}"), "b 5 mm\nc mm\n q 99999\n",
			[]string{p(), g + "q Field 'q' value is out of range" + at("top.two.2", "cfg") + " @Default_Input:3"}},
		{"the node: valid", childGrp("cfg", "{{ q | to_int }}"), "b 5 mm\nc mm\n q 5\n", []string{p()}},
		// Fields of both: not known which; one warning at the group that
		// saved it, not a guess.
		{"fields of both", sep("cfg", "{{ v | to_int }} {{ q | to_int }}"), "b 5 mm\nc mm\ne 5 3\n",
			[]string{p(), "W top.two.1.x cfg 'top.two.2.cfg'" + leAt + " can't be checked: nothing tells which YANG node the value there, saved by group 'top.two.2.cfg' (unbound), is: 'le:top/two/cfg' (the node 'cfg' of the list 'two') or the entry of 'two' whose key 'c' is 'cfg'; it holds fields of both (q of 'cfg'; v not); save it under a path that gives each of the list's keys (a c) a segment of its own, or under one that only names the node @:0"}},
	})
}

// per_input and per_template results for the shapes.
func TestYANGLiteralEntryPerInputPerTemplate794(t *testing.T) {
	perTpl := func(tpl string) string { return "<template results=\"per_template\">\n" + tpl + "\n</template>" }
	sib := "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>"
	above := leAbove("two", "top.two.2", "c {{ c }} {{ m }} {{ v | to_int }}")
	dyn := leAbove("ent", "top.{{ d }}.ent.e1", "d {{ d }} v {{ v | to_int }}")
	nest := "<group name=\"top.ent.{{ n }}.sub.s1\" yang=\"ln:top/ent/sub\">\nb {{ n }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.e7.sub.s0\">\nc {{ v | to_int }}\n</group>"
	star := "<group name=\"top.two.1.x*\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>"
	named := "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.2\">\nc {{ m }}\n</group>\n<group name=\"top.two.2.cfg\">\ne {{ v | to_int }} {{ m }}\n</group>"
	const i2, out = " in the output of input 'i2'", " in the output"
	runLE794(t, []klCase{
		{"per_input, star sibling", sib, gottp.Inputs{"i1": "b e1 5\nn 5\n", "i2": "b e2 5\nn 99999\n"},
			[]string{"entry 'e1' has an array, expected an object @i1:1", "entry 'e2' has an array, expected an object @i2:1",
				"E top.ent.{{ name }}* v Field 'v' value is out of range; at 'top.ent.e0'" + i2 + ", saved by group 'top.ent.e0' (unbound) @i2:2"}},
		{"per_input, two keys above", above, gottp.Inputs{"i1": "c yy mm 5\n q 3\n", "i2": "c yy mm 99999\n q 3\n"},
			[]string{"E cfg[0] two " + partial794("2", "top.two.2", "top.two.2", " in the output of input 'i1'"), "E cfg[0] two " + partial794("2", "top.two.2", "top.two.2", i2),
				"E cfg[0] v Field 'v' value is out of range; at 'top.two.2'" + i2 + ", saved by group 'top.two.2' (unbound) @i2:1"}},
		{"per_input, dynamic above", dyn, gottp.Inputs{"i1": "d sub v 5\n q 3\n", "i2": "d sub v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.sub.ent.e1'" + i2 + ", saved by group 'top.{{ d }}.ent.e1' (unbound) @i2:1"}},
		{"per_input, nested", nest, gottp.Inputs{"i1": "b e1 5\nc 5\n", "i2": "b e1 5\nc 99999\n"},
			[]string{"E top.ent.{{ n }}.sub.s1 v Field 'v' value is out of range; at 'top.ent.e7.sub.s0'" + i2 + ", saved by group 'top.ent.e7.sub.s0' (unbound) @i2:2"}},
		{"per_input, two-key star", star, gottp.Inputs{"i1": "b 5 mm\n", "i2": "b 6 mm\n"},
			[]string{"entry '1.x' has an array, expected an object @i1:1", "entry '1.x' has an array, expected an object @i2:1"}},
		{"per_input, a key named like a node", named, gottp.Inputs{"i1": "b 5 mm\nc mm\ne 5 mm\n", "i2": "b 5 mm\nc mm\ne 99999 mm\n"},
			[]string{"E top.two.1.x two " + partial794("2", "top.two.2", "top.two.2", " in the output of input 'i1'"), "E top.two.1.x two " + partial794("2", "top.two.2", "top.two.2", i2),
				"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.cfg'" + i2 + ", saved by group 'top.two.2.cfg' (unbound) @i2:3"}},
		{"per_template, star sibling", perTpl(sib), gottp.Inputs{"i1": "b e1 5\n", "i2": "n 99999\n"},
			[]string{"entry 'e1' has an array, expected an object @i1:1",
				"E top.ent.{{ name }}* v Field 'v' value is out of range; at 'top.ent.e0'" + out + ", saved by group 'top.ent.e0' (unbound) @i2:1"}},
		{"per_template, two keys above", perTpl(above), gottp.Inputs{"i1": "c yy mm 99999\n q 3\n"},
			[]string{"E cfg[0] two " + partial794("2", "top.two.2", "top.two.2", out),
				"E cfg[0] v Field 'v' value is out of range; at 'top.two.2'" + out + ", saved by group 'top.two.2' (unbound) @i1:1"}},
		{"per_template, dynamic above", perTpl(dyn), gottp.Inputs{"i1": "d sub v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.sub.ent.e1'" + out + ", saved by group 'top.{{ d }}.ent.e1' (unbound) @i1:1"}},
		{"per_template, nested", perTpl(nest), gottp.Inputs{"i1": "b e1 5\n", "i2": "c 99999\n"},
			[]string{"E top.ent.{{ n }}.sub.s1 v Field 'v' value is out of range; at 'top.ent.e7.sub.s0'" + out + ", saved by group 'top.ent.e7.sub.s0' (unbound) @i2:1"}},
		{"per_template, two-key star", perTpl(star), gottp.Inputs{"i1": "b 5 mm\n"}, []string{"entry '1.x' has an array, expected an object @i1:1"}},
		{"per_template, a key named like a node", perTpl(named), gottp.Inputs{"i1": "b 5 mm\n", "i2": "c mm\ne 99999 mm\n"},
			[]string{"E top.two.1.x two " + partial794("2", "top.two.2", "top.two.2", out),
				"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.cfg'" + out + ", saved by group 'top.two.2.cfg' (unbound) @i2:2"}},
	})
}
