package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #785: follow-ups of #773 (every entry of a list a bound path keys is
// judged as the list's entry).
//
//  1. Under a non-schema prefix ("x."), an entry above a bound child is
//     judged as it is without the prefix.
//  2. A list under a dynamic segment is judged where the bound group
//     itself saved through that segment's key; elsewhere the node there
//     is not known, and nothing is reported.
//  3. One segment for a list with two keys: the record there is reported
//     as keyed by fewer segments than the list has keys, and checked as
//     the entry with the key its path gave; its children are not read
//     as entries.
//  4. A key followed by one '*' keys every record saved there: no false
//     "List key ... is missing", for the bound group's records and for an
//     unbound entry beside a bound "{{ name }}*".

// leX is leAbove under the prefix "x.".
func leX(list, path, body string) string { return leAbove(list, "x."+path, body) }

// #785 (1): an entry above a bound child under a non-schema prefix.
func TestYANGLiteralEntryPrefix785(t *testing.T) {
	lit := leX("ent", "top.ent.e0", "n {{ name }} v {{ v | to_int }}")
	dyn := leX("ent", "top.ent.{{ x }}", "n {{ x }} v {{ v | to_int }}")
	runLE(t, []klCase{
		{"the issue", lit, "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.e0' (unbound) @Default_Input:1"}},
		{"the issue: valid", lit, "n e0 v 5\n q 3\n", nil},
		{"the issue: a key leaf disagreeing", lit, "n e1 v 5\n q 3\n",
			[]string{"E cfg[0] name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.e0' (unbound) @Default_Input:1"}},
		// The literal key: the bound child's check judges it (#740), once.
		{"a bad literal key", leX("ent", "top.ent.x0", "v {{ v | to_int }}"), "v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x0\" does not match pattern 'e[0-9]+' @:0"}},
		{"a field the list lacks", leX("ent", "top.ent.e0", "n {{ zz }}"), "n 5\n q 3\n",
			[]string{"W cfg[0] zz Field 'zz' not defined in YANG schema; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.e0' (unbound) @Default_Input:1"}},
		{"a missing mandatory leaf", leX("req", "top.req.r0", "n {{ name }}"), "n r0\n q 3\n",
			[]string{"E cfg[0] m Required field 'm' is missing; at 'x.top.req.r0'" + leAt + ", saved by group 'x.top.req.r0' (unbound) @:0"}},
		{"a mandatory leaf held: valid", leX("req", "top.req.r0", "n {{ m }}"), "n x\n q 3\n", nil},
		{"a variable segment: valid", dyn, "n e0 v 5\n q 3\n", nil},
		{"a variable segment: a bad value", dyn, "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.{{ x }}' (unbound) @Default_Input:1"}},
		{"a variable segment: a bad key", dyn, "n x0 v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'x.top.ent.x0'" + leAt + ", saved by group 'x.top.ent.{{ x }}' (unbound) @Default_Input:1"}},
		{"'**': a bad value", leX("ent", "top.ent.e0**", "n {{ name }} v {{ v | to_int }}"), "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.e0**' (unbound) @Default_Input:1"}},
		{"'**': valid", leX("ent", "top.ent.e0**", "n {{ name }} v {{ v | to_int }}"), "n e0 v 5\n q 3\n", nil},
		{"a longer prefix", leAbove("ent", "x.y.top.ent.e0", "n {{ name }} v {{ v | to_int }}"), "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.y.top.ent.e0'" + leAt + ", saved by group 'x.y.top.ent.e0' (unbound) @Default_Input:1"}},
		{"two keys: a bad value", leX("two", "top.two.1.x", "n {{ v | to_int }} {{ m }}"), "n 99999 a\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.two.1.x'" + leAt + ", saved by group 'x.top.two.1.x' (unbound) @Default_Input:1"}},
		{"two keys: a missing mandatory leaf", leX("two", "top.two.1.x", "n {{ v | to_int }}"), "n 5\n q 3\n",
			[]string{"E cfg[0] m Required field 'm' is missing; at 'x.top.two.1.x'" + leAt + ", saved by group 'x.top.two.1.x' (unbound) @:0"}},
		{"two keys: valid", leX("two", "top.two.1.x", "n {{ v | to_int }} {{ m }}"), "n 5 a\n q 3\n", nil},
		// The bound child's own values, and a bound child whose path keys
		// the entry with a variable: as without the prefix.
		{"the bound child's bad value", lit, "n e0 v 5\n q 99999\n",
			[]string{"E cfg[0] q Field 'q' value is out of range @Default_Input:2"}},
		{"a bound child's variable key: a bad key", "<group name=\"x.top.ent.{{ name }}.cfg\" yang=\"le:top/ent/cfg\">\nn {{ name }} q {{ q | to_int }}\n</group>", "n x0 q 3\n",
			[]string{"E x.top.ent.{{ name }}.cfg name Field 'name' value \"x0\" does not match pattern 'e[0-9]+' in item 0 @Default_Input:1"}},
		{"a bound child's variable key: valid", "<group name=\"x.top.ent.{{ name }}.cfg\" yang=\"le:top/ent/cfg\">\nn {{ name }} q {{ q | to_int }}\n</group>", "n e0 q 3\n", nil},
		// Beside: worked before, unchanged.
		{"beside", leBeside("x.top.ent.e1", "x.top.ent.e0", "n {{ v | to_int }}"), "b 5\nn 99999\n",
			[]string{"E x.top.ent.e1 v Field 'v' value is out of range; at 'x.top.ent.e0'" + leAt + ", saved by group 'x.top.ent.e0' (unbound) @Default_Input:2"}},
		{"beside: valid", leBeside("x.top.ent.e1", "x.top.ent.e0", "n {{ v | to_int }}"), "b 5\nn 5\n", nil},
	})
}

// leDyn is a group bound to the list at path (with a dynamic segment
// above the list) capturing that segment's value, and an unbound group
// at upath holding body.
func leDyn(path, list, upath, body string) string {
	return "<group name=\"" + path + "\" yang=\"le:top/" + list + "\">\nd {{ d }} b {{ m }}\n</group>\n<group name=\"" + upath + "\">\n" + body + "\n</group>"
}

// #785 (2): a list under a dynamic segment.
func TestYANGLiteralEntryDynamicSegment785(t *testing.T) {
	ent := func(upath, body string) string { return leDyn("top.{{ d }}.ent.e1", "ent", upath, body) }
	runLE(t, []klCase{
		{"the issue", ent("top.sub.ent.e0", "n {{ v | to_int }}"), "d sub b x\nn 99999\n",
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.e0' (unbound) @Default_Input:2"}},
		{"the issue: valid", ent("top.sub.ent.e0", "n {{ v | to_int }}"), "d sub b x\nn 5\n", nil},
		{"a bad literal key", ent("top.sub.ent.x0", "n {{ v | to_int }}"), "d sub b x\nn 5\n",
			[]string{"E top.{{ d }}.ent.e1 name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.sub.ent.x0'" + leAt + ", saved by group 'top.sub.ent.x0' (unbound) @:0"}},
		{"a key leaf disagreeing", ent("top.sub.ent.e0", "n {{ name }}"), "d sub b x\nn e2\n",
			[]string{"E top.{{ d }}.ent.e1 name List key 'name' is 'e2', but the path segment 'e0' keys this entry in the output; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.e0' (unbound) @Default_Input:2"}},
		{"a key leaf agreeing: valid", ent("top.sub.ent.e0", "n {{ name }}"), "d sub b x\nn e0\n", nil},
		{"a field the list lacks", ent("top.sub.ent.e0", "n {{ zz }}"), "d sub b x\nn 5\n",
			[]string{"W top.{{ d }}.ent.e1 zz Field 'zz' not defined in YANG schema; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.e0' (unbound) @Default_Input:2"}},
		{"a missing mandatory leaf", leDyn("top.{{ d }}.req.r1", "req", "top.sub.req.r0", "n {{ name }}"), "d sub b x\nn r0\n",
			[]string{"E top.{{ d }}.req.r1 m Required field 'm' is missing; at 'top.sub.req.r0'" + leAt + ", saved by group 'top.sub.req.r0' (unbound) @:0"}},
		{"a mandatory leaf held: valid", leDyn("top.{{ d }}.req.r1", "req", "top.sub.req.r0", "n {{ m }}"), "d sub b x\nn y\n", nil},
		{"a variable segment: a bad value", ent("top.sub.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "d sub b x\nn e0 99999\n",
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.{{ x }}' (unbound) @Default_Input:2"}},
		{"a variable segment: a bad key", ent("top.sub.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "d sub b x\nn x0 5\n",
			[]string{"E top.{{ d }}.ent.e1 name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.sub.ent.x0'" + leAt + ", saved by group 'top.sub.ent.{{ x }}' (unbound) @Default_Input:2"}},
		{"'*' on the unbound entry", ent("top.sub.ent.e0*", "n {{ v | to_int }}"), "d sub b x\nn 99999\n",
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range in item 0; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.e0*' (unbound) @Default_Input:2"}},
		{"'**' on the unbound entry", ent("top.sub.ent.e0**", "n {{ v | to_int }}"), "d sub b x\nn 99999\n",
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.sub.ent.e0'" + leAt + ", saved by group 'top.sub.ent.e0**' (unbound) @Default_Input:2"}},
		{"'**': valid", ent("top.sub.ent.e0**", "n {{ v | to_int }}"), "d sub b x\nn 5\n", nil},
		// A dynamic segment the schema names (the module's top node).
		{"a dynamic first segment", "<group name=\"{{ d }}.ent.e1\" yang=\"le:top/ent\">\nd {{ d }} b {{ m }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>", "d top b x\nn 99999\n",
			[]string{"E {{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		// Where the bound group saved nothing through the dynamic key,
		// the node there is not known: nothing is reported, not a guess.
		{"unknowable: another key", ent("top.other.ent.e0", "n {{ v | to_int }}"), "d sub b x\nn 99999\n", nil},
		{"unknowable: no bound record", ent("top.sub.ent.e0", "n {{ v | to_int }}"), "n 99999\n", nil},
		// The bound entry's own values: its check's, as before.
		{"the bound entry's bad value, as before", "<group name=\"top.{{ d }}.ent.e1\" yang=\"le:top/ent\">\nd {{ d }} b {{ v | to_int }}\n</group>\n<group name=\"top.sub.ent.e0\">\nn {{ v | to_int }}\n</group>", "d sub b 99999\nn 5\n",
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range in item 0 @Default_Input:1"}},
	})
}

// leTwo is a group bound to the two-key list at top.two.1.x, and an
// unbound group at path holding body.
func leTwo(path, body string) string {
	return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
}

// leTwoCfg is leTwo with a child cfg capturing q under the unbound group.
func leTwoCfg(path, body string) string {
	return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n<group name=\"cfg\">\n q {{ q | to_int }}\n</group>\n</group>"
}

// partial785 is the finding about an entry its path keyed with one of
// two's two keys, at key k, saved by group g.
func partial785(k, g string) string {
	return "E top.two.1.x two Field 'two' entry '" + k + "' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'two' with one segment per key, in the order of its key statement; at 'top.two." + k + "'" + leAt + ", saved by group '" + g + "' (unbound) @:0"
}

// #785 (3): one segment for a list with two keys.
func TestYANGLiteralEntryOneSegmentTwoKeys785(t *testing.T) {
	issue := leTwoCfg("top.two.2", "c {{ c }} {{ m }} {{ v | to_int }}")
	runLE(t, []klCase{
		// The issue: no finding blames cfg, read as an entry keyed "cfg".
		{"the issue", leTwoCfg("top.two.2", "c {{ c }} {{ m }}"), "b 5 mm\nc yy mm\n q 3\n",
			[]string{partial785("2", "top.two.2")}},
		{"a bad value", issue, "b 5 mm\nc yy mm 99999\n q 3\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:2"}},
		{"a bad key leaf it holds", issue, "b 5 mm\nc 1y mm 5\n q 3\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x c Field 'c' value \"1y\" does not match pattern '[a-z].*'; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:2"}},
		{"a bad key its segment gave", leTwoCfg("top.two.999", "c {{ c }} {{ m }}"), "b 5 mm\nc yy mm\n q 3\n",
			[]string{partial785("999", "top.two.999"), "E top.two.1.x a Field 'a' value is out of range; at 'top.two.999'" + leAt + ", saved by group 'top.two.999' (unbound) @:0"}},
		{"a key leaf disagreeing with its segment", leTwoCfg("top.two.2", "c {{ a | to_int }} {{ c }} {{ m }}"), "b 5 mm\nc 3 yy mm\n q 3\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x a List key 'a' is '3', but the path segment '2' keys this entry in the output; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:2"}},
		{"a missing mandatory leaf", leTwoCfg("top.two.2", "c {{ c }}"), "b 5 mm\nc yy\n q 3\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x m Required field 'm' is missing; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @:0"}},
		// The key no segment gave is the first finding's, not repeated.
		{"the second key not held", leTwoCfg("top.two.2", "c {{ m }}"), "b 5 mm\nc yy\n q 3\n",
			[]string{partial785("2", "top.two.2")}},
		{"a bad value under it", issue, "b 5 mm\nc yy mm 5\n q 99999\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x q Field 'q' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'cfg' (unbound) @Default_Input:3"}},
		{"a field the list lacks", leTwo("top.two.2", "c {{ c }} {{ m }} {{ zz }}"), "b 5 mm\nc yy mm 1\n",
			[]string{partial785("2", "top.two.2"), "W top.two.1.x zz Field 'zz' not defined in YANG schema; at 'top.two.2'" + leAt + ", saved by group 'top.two.2' (unbound) @Default_Input:2"}},
		{"a variable segment", leTwo("top.two.{{ p }}", "c {{ p }} {{ c }} {{ m }} {{ v | to_int }}"), "b 5 mm\nc 2 yy mm 99999\n",
			[]string{partial785("2", "top.two.{{ p }}"), "E top.two.1.x v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.{{ p }}' (unbound) @Default_Input:2"}},
		{"'*'", leTwo("top.two.2*", "c {{ c }} {{ m }} {{ v | to_int }}"), "b 5 mm\nc yy mm 99999\n",
			[]string{partial785("2", "top.two.2*"), "E top.two.1.x v Field 'v' value is out of range in item 0; at 'top.two.2'" + leAt + ", saved by group 'top.two.2*' (unbound) @Default_Input:2"}},
		{"'**'", leTwo("top.two.2**", "c {{ c }} {{ m }} {{ v | to_int }}"), "b 5 mm\nc yy mm 99999\n",
			[]string{partial785("2", "top.two.2**"), "E top.two.1.x v Field 'v' value is out of range; at 'top.two.2'" + leAt + ", saved by group 'top.two.2**' (unbound) @Default_Input:2"}},
		// A dict in the record that is no node of the list is the next
		// key's entry (#772's reading), judged as one: its child group's
		// path gives the second key (#785 review F1).
		{"a child group giving the second key: a bad value", leTwo("top.two.2", "c {{ m }}\n<group name=\"yy\">\n q {{ v | to_int }} {{ m }}\n</group>"), "b 5 mm\nc mm\n q 99999 mm\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.yy'" + leAt + ", saved by group 'yy' (unbound) @Default_Input:3"}},
		{"a child group giving the second key: valid", leTwo("top.two.2", "c {{ m }}\n<group name=\"yy\">\n q {{ v | to_int }} {{ m }}\n</group>"), "b 5 mm\nc mm\n q 5 mm\n",
			[]string{partial785("2", "top.two.2")}},
		{"a child group giving the second key: a bad key", leTwo("top.two.2", "c {{ m }}\n<group name=\"9y\">\n q {{ v | to_int }} {{ m }}\n</group>"), "b 5 mm\nc mm\n q 5 mm\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x c Field 'c' value \"9y\" does not match pattern '[a-z].*'; at 'top.two.2.9y'" + leAt + ", saved by group '9y' (unbound) @:0"}},
		{"a group of its own giving both keys: a bad value", leTwo("top.two.2", "c {{ c }} {{ m }}") + "\n<group name=\"top.two.2.yy\">\ne {{ v | to_int }} {{ m }}\n</group>", "b 5 mm\nc yy mm\ne 99999 mm\n",
			[]string{partial785("2", "top.two.2"), "E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.yy'" + leAt + ", saved by group 'top.two.2.yy' (unbound) @Default_Input:3"}},
		{"a group of its own giving both keys: valid", leTwo("top.two.2", "c {{ c }} {{ m }}") + "\n<group name=\"top.two.2.yy\">\ne {{ v | to_int }} {{ m }}\n</group>", "b 5 mm\nc yy mm\ne 5 mm\n",
			[]string{partial785("2", "top.two.2")}},
		// Controls: a segment per key, valid; and a parent with no value
		// of its own, whose child's segment is the second key.
		{"a segment per key: valid", leTwoCfg("top.two.2.y", "c {{ m }} {{ v | to_int }}"), "b 5 mm\nc yy 5\n q 3\n", nil},
		{"a parent of no value: its child is the entry", leTwo("top.two.2", "c {{ _start_ }}\n<group name=\"y\">\nn {{ m }} {{ v | to_int }}\n</group>"), "b 5 mm\nc\nn mm 99999\n",
			[]string{"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.y'" + leAt + ", saved by group 'y' (unbound) @Default_Input:3"}},
	})
}

// #785 (4): a key followed by one '*' keys every record saved there.
func TestYANGLiteralEntryStarKey785(t *testing.T) {
	const arr = "E top.ent.e1* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"
	// #794: made with an unbound sibling too.
	const dynArr = "E top.ent.{{ name }}* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"
	star := "<group name=\"top.ent.e1*\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>"
	dynStar := func(path, body string) string {
		return "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	runLE(t, []klCase{
		// #752: the list at the key is reported; no key leaf is missing.
		{"the issue: records without the key leaf", star, "b 5\n", []string{arr}},
		{"a bad value", star, "b 99999\n", []string{arr, "E top.ent.e1* v Field 'v' value is out of range in item 0 @Default_Input:1"}},
		{"a bad literal key", "<group name=\"top.ent.x1*\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>", "b 5\n",
			[]string{"E top.ent.x1* ent Field 'ent' entry 'x1' has an array, expected an object @Default_Input:1",
				"E top.ent.x1* name Field 'name' value \"x1\" does not match pattern 'e[0-9]+' in item 0 @:0"}},
		{"a key leaf disagreeing (once)", "<group name=\"top.ent.e1*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>", "b e2 5\n",
			[]string{arr, "E top.ent.e1* name List key 'name' is 'e2', but the path segment 'e1' keys this entry in the output; at 'top.ent.e1'" + leAt + ", saved by group 'top.ent.e1*' @Default_Input:1"}},
		// Two records at one key repeat it, as two at "top.ent.e1" do.
		{"two records", star, "b 5\nb 6\n",
			[]string{arr, "W top.ent.e1*  1 of 2 records repeat the key (name) of an earlier record (first: item 1 repeats item 0, name=\"e1\")"}},

		{"the issue: an unbound sibling", dynStar("top.ent.e0", "n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{dynArr}},
		{"an unbound sibling: a bad value", dynStar("top.ent.e0", "n {{ v | to_int }}"), "b e1 5\nn 99999\n",
			[]string{dynArr, "E top.ent.{{ name }}* v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"an unbound sibling: a bad key", dynStar("top.ent.x0", "n {{ v | to_int }}"), "b e1 5\nn 5\n",
			[]string{dynArr, "E top.ent.{{ name }}* name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.x0' (unbound) @:0"}},
		{"an unbound sibling: a key leaf disagreeing", dynStar("top.ent.e0", "n {{ name }}"), "b e1 5\nn e2\n",
			[]string{dynArr, "E top.ent.{{ name }}* name List key 'name' is 'e2', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"a variable sibling: valid", dynStar("top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b e1 5\nn e0 5\n", []string{dynArr}},
		{"a variable sibling: a bad value", dynStar("top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b e1 5\nn e0 99999\n",
			[]string{dynArr, "E top.ent.{{ name }}* v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:2"}},
		{"'**' sibling: valid", dynStar("top.ent.e0**", "n {{ v | to_int }}"), "b e1 5\nn 5\n", []string{dynArr}},
		{"alone, as before", "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>", "b e1 5\n",
			[]string{"E top.ent.{{ name }}* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"}},
	})
}

// per_input and per_template results for each shape.
func TestYANGLiteralEntryPerInputPerTemplate785(t *testing.T) {
	perTpl := func(tpl string) string { return "<template results=\"per_template\">\n" + tpl + "\n</template>" }
	x := leX("ent", "top.ent.e0", "n {{ name }} v {{ v | to_int }}")
	dyn := leDyn("top.{{ d }}.ent.e1", "ent", "top.sub.ent.e0", "n {{ v | to_int }}")
	two := leTwoCfg("top.two.2", "c {{ c }} {{ m }} {{ v | to_int }}")
	sib := "<group name=\"top.ent.{{ name }}*\" yang=\"le:top/ent\">\nb {{ name }} {{ v | to_int }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>"
	runLE(t, []klCase{
		{"per_input, prefix: a bad value", x, gottp.Inputs{"i1": "n e0 v 5\n q 3\n", "i2": "n e0 v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.ent.e0' in the output of input 'i2', saved by group 'x.top.ent.e0' (unbound) @i2:1"}},
		{"per_input, prefix: valid", x, gottp.Inputs{"i1": "n e0 v 5\n q 3\n", "i2": "n e0 v 6\n q 3\n"}, nil},
		{"per_input, dynamic: a bad value", dyn, gottp.Inputs{"i1": "d sub b x\n", "i2": "d sub b x\nn 99999\n"},
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.sub.ent.e0' in the output of input 'i2', saved by group 'top.sub.ent.e0' (unbound) @i2:2"}},
		// Not in the output where the bound group saved: not known.
		{"per_input, dynamic: unknowable", dyn, gottp.Inputs{"i1": "d sub b x\n", "i2": "n 99999\n"}, nil},
		{"per_input, two keys: a bad value", two, gottp.Inputs{"i1": "b 5 mm\n", "i2": "b 5 mm\nc yy mm 99999\n q 3\n"},
			[]string{"E top.two.1.x two Field 'two' entry '2' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'two' with one segment per key, in the order of its key statement; at 'top.two.2' in the output of input 'i2', saved by group 'top.two.2' (unbound) @:0",
				"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2' in the output of input 'i2', saved by group 'top.two.2' (unbound) @i2:2"}},
		// #752's array at each bound entry (#794).
		{"per_input, star sibling: valid", sib, gottp.Inputs{"i1": "b e1 5\nn 5\n", "i2": "b e2 5\nn 6\n"},
			[]string{"entry 'e1' has an array, expected an object @i1:1", "entry 'e2' has an array, expected an object @i2:1"}},
		{"per_template, prefix: a bad value", perTpl(x), gottp.Inputs{"i1": "n e0 v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'x.top.ent.e0' in the output, saved by group 'x.top.ent.e0' (unbound) @i1:1"}},
		{"per_template, prefix: valid", perTpl(x), gottp.Inputs{"i1": "n e0 v 5\n q 3\n"}, nil},
		{"per_template, dynamic: a bad value", perTpl(dyn), gottp.Inputs{"i1": "d sub b x\n", "i2": "n 99999\n"},
			[]string{"E top.{{ d }}.ent.e1 v Field 'v' value is out of range; at 'top.sub.ent.e0' in the output, saved by group 'top.sub.ent.e0' (unbound) @i2:1"}},
		{"per_template, dynamic: valid", perTpl(dyn), gottp.Inputs{"i1": "d sub b x\n", "i2": "n 5\n"}, nil},
		{"per_template, two keys: a bad value", perTpl(two), gottp.Inputs{"i1": "b 5 mm\n", "i2": "c yy mm 99999\n q 3\n"},
			[]string{"E top.two.1.x two Field 'two' entry '2' is keyed by 1 of the list's 2 keys (a c): a path keys an entry of 'two' with one segment per key, in the order of its key statement; at 'top.two.2' in the output, saved by group 'top.two.2' (unbound) @:0",
				"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2' in the output, saved by group 'top.two.2' (unbound) @i2:1"}},
		{"per_template, star sibling: valid", perTpl(sib), gottp.Inputs{"i1": "b e1 5\n", "i2": "n 5\n"},
			[]string{"entry 'e1' has an array, expected an object @i1:1"}},
	})
}

// Judging stays linear: N entries in each of the shapes, and N records
// keyed by one segment of two alone, each a finding of its own (#785
// review F2: one merge per finding was quadratic). What binding adds over
// the same template unbound is measured at 2,000 rows and at 8 (every
// shape) or 16 (two keys) times that: it may grow at most 1.75 times as
// fast as the rows (linear is about 1.1, as base's own growth is; the
// quadratic merge was over 3.5 at 16 times). The small side is large
// enough that its noise doesn't decide it.
func TestYANGLiteralEntryScalesLinearly785(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	all := "<group name=\"top.{{ d }}.ent.e1\"%[1]s>\nd {{ d }} b {{ v | to_int }}\n</group>\n" +
		"<group name=\"top.sub.ent.{{ x }}\">\nn {{ x }} v {{ v | to_int }}\n</group>\n" +
		"<group name=\"x.top.ent.{{ y }}\">\ny {{ y }} v {{ v | to_int }}\n<group name=\"cfg\"%[2]s>\n q {{ q | to_int }}\n</group>\n</group>\n" +
		"<group name=\"top.two.1.x\"%[3]s>\nb2 {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.{{ p }}\">\nc {{ p }} {{ c }} {{ m }} {{ v | to_int }}\n</group>"
	two := "<group name=\"top.two.1.x\"%[3]s>\nb2 {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.two.{{ p }}\">\nc {{ p }} {{ c }} {{ m }} {{ v | to_int }}\n</group>"
	t.Run("every shape", func(t *testing.T) {
		scale785(t, all, "d sub b 1\nb2 1 mm\n", "n e%[1]d v 99999\ny e%[1]d v 99999\n q 3\nc %[1]d yy mm 99999\n", 3, 8)
	})
	t.Run("two keys, one segment", func(t *testing.T) {
		scale785(t, two, "b2 1 mm\n", "c %[1]d yy mm 99999\n", 1, 16)
	})
}

// scale785 checks that what binding adds to tpl (a format of the three
// yang= attributes) over the same template unbound, for N rows of row (a
// format of the row's number) after head, each giving per range
// findings, grows at most 1.75 times as fast as N from 2,000 to factor
// times that.
func scale785(t *testing.T, tpl, head, row string, per, factor int) {
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, " yang=\"le:top/ent\"", " yang=\"le:top/ent/cfg\"", " yang=\"le:top/two\""))
	if err != nil {
		t.Fatal(err)
	}
	unbound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, "", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows = 2000
		slack     = 1.75
		attempts  = 3
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"le": leMod}}}
	best := func(ct *gottp.CompiledTemplate, in gottp.Inputs, runs int, check func(*gottp.ParseResult)) time.Duration {
		b := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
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
		with := best(bound, in, 2, func(res *gottp.ParseResult) {
			n := 0
			for _, vr := range res.ValidationResults {
				for _, e := range vr.Errors {
					if strings.Contains(e.Message, "value is out of range") {
						n++
					}
				}
			}
			if n < per*rows {
				t.Fatalf("want at least %d range findings, got %d", per*rows, n)
			}
		})
		without := best(unbound, in, 2, nil)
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
		t.Errorf("#785 entry judging scaling regressed: %dx more rows cost %.1fx more (limit %.0fx)", factor, ratio, limit)
	}
}
