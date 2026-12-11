package test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #808: gate 2 leftovers of #805.
//
//  1. The records of a list saved at an entry key (mport.1*, two.1.x*)
//     are each checked as the entry the output keys them as: their
//     leaves, their key leaves against the segments, their repeats of one
//     another's key, beside #752's "entry '1' has an array".
//  2. A bad key on such an entry under a bound parent (mport.300*,
//     system.mport.300*, two.1.9*) is reported, at no line.
//  3. A path bound to two lists (a bound system and a bound
//     system.mport.{{ k }} bound to another list) is read by the bound
//     parent as its own list's entries: a true count, no false 1 entry.
//  4. system._.mport.1 under a bound system is mport's entry 1, as
//     system.mport.1 is: no false '1' not defined or id missing.
//
// The module c8 has system (list mport, key id in 0..200, v, mandatory m)
// and pair (list two, keys a c), each list with min-elements 2 and
// max-elements 3, and other (list port, key k), twin (list mport, key
// k) and alike (list port, shaped as mport) for item 3.

const c808Mod = `module c8 { yang-version 1.1; namespace "urn:c8"; prefix c8;
  container system { leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3;
      leaf id { type uint8 { range "0..200"; } } leaf v { type int16; }
      leaf m { type string; mandatory true; }
      list sub { key s; leaf s { type uint8 { range "0..200"; } }
        leaf q { type string; mandatory true; } leaf r { type int16; } } } }
  container pair { leaf name { type string; }
    list two { key "a c"; min-elements 2; max-elements 3;
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } }
      leaf v { type int16; } } }
  container other { list port { key k; leaf k { type uint8; } leaf w { type string; } } }
  container twin { list mport { key k; leaf k { type uint8; } leaf w { type string; } } }
  container alike { list port { key id; leaf id { type uint8; } leaf v { type int16; }
      leaf m { type string; } } }
}`

func run808(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"c8": c808Mod})
}

const (
	sys808  = "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n"
	pair808 = "<group name=\"pair\" yang=\"c8:pair\">\nhost {{ name }}\n"
)

// arr808 is #752's finding that entry k of list at results key key holds
// an array, saved by the unbound group g, at line ln.
func arr808(key, list, k, g, item string, ln int) string {
	return "E " + key + " " + list + " Field '" + list + "' entry '" + k + "' has an array, expected an object" + item + "; saved by group '" + g + "' (unbound) @Default_Input:" + strconv.Itoa(ln)
}

// Item 1: the records of an unbound mport.1* under a bound system, and of
// two.1.x* under a bound pair, are checked as the entries they are.
func TestYANGListRecordsAtKey808(t *testing.T) {
	one := sys808 + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>"
	held := sys808 + "<group name=\"mport.1*\">\n b {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	noM := sys808 + "<group name=\"mport.1*\">\n b {{ v | to_int }}\n</group>\n</group>"
	dyn := sys808 + "<group name=\"mport.{{ id }}*\">\n b {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	top := sys808 + "</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>"
	two := pair808 + "<group name=\"two.1.x*\">\n b {{ v | to_int }}\n</group>\n</group>"
	twoHeld := pair808 + "<group name=\"two.1.x*\">\n b {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>\n</group>"
	arr1 := arr808("system", "mport", "1", "mport.1*", " in item 0", 2)
	arr2 := arr808("pair", "two", "1.x", "two.1.x*", " in item 0", 2)
	run808(t, []klCase{
		// Valid records: #752's array finding alone.
		{"one key: valid", one, "host r1\n b 5 x\n", []string{arr1}},
		{"one key, key held: valid", held, "host r1\n b 1 5 x\n", []string{arr1}},
		// The issue: base gave the array finding alone.
		{"one key: a bad value", one, "host r1\n b 99999 x\n", []string{arr1, "E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"one key: a key leaf that disagrees", held, "host r1\n b 2 5 x\n", []string{arr1,
			"E system id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:2"}},
		// Two facts: the value held fails the leaf, and it isn't the key
		// the output keys the record by.
		{"one key: a bad key leaf held", held, "host r1\n b 250 5 x\n", []string{arr1,
			"E system id Field 'id' value is out of range in item 0 @Default_Input:2",
			"E system id List key 'id' is '250', but the path segment '1' keys this entry in the output @Default_Input:2"}},
		{"one key: the records repeat the key", one, "host r1\n b 5 x\n b 6 y\n", []string{arr1,
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1 in item 0); YANG requires them to differ; saved by group 'mport.1*' (unbound) @:0"}},
		{"one key, key held: the records repeat the key", held, "host r1\n b 1 5 x\n b 1 6 y\n", []string{arr1,
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1 in item 0); YANG requires them to differ; saved by group 'mport.1*' (unbound) @Default_Input:3"}},
		{"one key: a mandatory leaf missing", noM, "host r1\n b 5\n", []string{arr1, "E system m Required field 'mport/m' is missing in item 0 @:0"}},
		// A variable key followed by one '*'.
		{"a variable key: valid", dyn, "host r1\n b 1 5 x\n", []string{arr808("system", "mport", "1", "mport.{{ id }}*", " in item 0", 2)}},
		{"a variable key: a bad value", dyn, "host r1\n b 1 99999 x\n", []string{arr808("system", "mport", "1", "mport.{{ id }}*", " in item 0", 2),
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"a variable key: a bad key", dyn, "host r1\n b 250 5 x\n", []string{arr808("system", "mport", "250", "mport.{{ id }}*", " in item 0", 2),
			"E system id Field 'id' value is out of range in item 0 @Default_Input:2"}},
		// A top unbound group below the bound system.
		{"top: valid", top, "host r1\nb 5 x\n", []string{arr808("system", "mport", "1", "system.mport.1*", "", 2)}},
		{"top: a bad value", top, "host r1\nb 99999 x\n", []string{arr808("system", "mport", "1", "system.mport.1*", "", 2),
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		// Two keys.
		{"two keys: valid", two, "host r1\n b 5\n", []string{arr2}},
		{"two keys: a bad value", two, "host r1\n b 99999\n", []string{arr2, "E pair v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"two keys: key leaves that disagree", twoHeld, "host r1\n b 2 y 5\n", []string{arr2,
			"E pair a List key 'a' is '2', but the path segment '1' keys this entry in the output @Default_Input:2",
			"E pair c List key 'c' is 'y', but the path segment 'x' keys this entry in the output @Default_Input:2"}},
		{"two keys, held: valid", twoHeld, "host r1\n b 1 x 5\n", []string{arr2}},
		{"two keys: the records repeat the keys", two, "host r1\n b 5\n b 6\n", []string{arr2,
			"W pair two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\" in item 0); YANG requires them to differ; saved by group 'two.1.x*' (unbound) @:0"}},
		// per_input and per_template.
		{"per_input", one, gottp.Inputs{"a": "host r1\n b 99999 x\n", "b": "host r2\n b 5 x\n"}, []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @a:2",
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @b:2",
			"E system v Field 'v' value is out of range in item 0 @a:2"}},
		{"per_template", perTemplate777(one), gottp.Inputs{"a": "host r1\n b 5 x\n", "b": "none\n"}, []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @a:2"}},
		{"per_template: a bad value", perTemplate777(one), gottp.Inputs{"a": "host r1\n b 99999 x\n", "b": "none\n"}, []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @a:2",
			"E system v Field 'v' value is out of range in item 0 @a:2"}},
		// Controls: '**' merges into one entry, an object; no '*' too.
		{"'**': a bad value", strings.Replace(one, "1*", "1**", 1), "host r1\n b 99999 x\n", []string{
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0", "E system v Field 'v' value is out of range in item 0 @:0"}},
		{"no '*': valid", strings.Replace(one, "1*", "1", 1) + "", "host r1\n b 5 x\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
	})
}

// Review N1: a repeat among records whose key leaf disagrees with the
// segment is about the segment's key, which no line captured: it has no
// line, never the line that captured the other value. Review nits: the
// repeat names its saver however many records repeat, and a bad key a
// variable captured is at that line.
func TestYANGListRecordsRepeatPlace808(t *testing.T) {
	held := sys808 + "<group name=\"mport.1*\">\n b {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	one := sys808 + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>"
	twoHeld := pair808 + "<group name=\"two.1.x*\">\n b {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>\n</group>"
	dynN := sys808 + "<group name=\"mport.{{ n }}*\">\n b {{ n | to_int }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	arr1 := arr808("system", "mport", "1", "mport.1*", " in item 0", 2)
	rep := func(n, first, saver, at string) string {
		e := "entry that repeats"
		if n != "1" {
			e = "entries that repeat"
		}
		return "W system mport List 'mport' has " + n + " " + e + " the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', " + first + " in item 0); YANG requires them to differ; saved by group '" + saver + "' (unbound) @" + at
	}
	run808(t, []klCase{
		{"one disagrees: the repeat at no line", held, "host r1\n b 1 5 x\n b 2 5 y\n", []string{arr1,
			"E system id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:3",
			rep("1", "id=1", "mport.1*", ":0")}},
		{"both disagree: the repeat at no line", held, "host r1\n b 2 5 x\n b 2 5 y\n", []string{arr1,
			"E system id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:2",
			"E system id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:3",
			rep("1", "id=1", "mport.1*", ":0")}},
		{"both agree: the repeat at the line of its key", held, "host r1\n b 1 5 x\n b 1 5 y\n", []string{arr1,
			rep("1", "id=1", "mport.1*", "Default_Input:3")}},
		{"two keys, one disagrees: the repeat at no line", twoHeld, "host r1\n b 1 x 5\n b 2 y 5\n", []string{arr808("pair", "two", "1.x", "two.1.x*", " in item 0", 2),
			"E pair a List key 'a' is '2', but the path segment '1' keys this entry in the output @Default_Input:3",
			"E pair c List key 'c' is 'y', but the path segment 'x' keys this entry in the output @Default_Input:3",
			"W pair two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\" in item 0); YANG requires them to differ; saved by group 'two.1.x*' (unbound) @:0"}},
		{"three records: the saver named", one, "host r1\n b 5 x\n b 6 y\n b 7 z\n", []string{arr1, rep("2", "id=1", "mport.1*", ":0")}},
		{"a variable key: a bad key at its line", dynN, "host r1\n b 250 5 x\n", []string{arr808("system", "mport", "250", "mport.{{ n }}*", " in item 0", 2),
			"E system id Field 'id' value is out of range in item 0 @Default_Input:2"}},
	})
}

// Review round 2, N2: a repeat in a bound keyed map whose repeating
// entry holds a key leaf that disagrees with its segment is at the line
// that captured the segment's variable, when its text is the repeated
// key (as on base), never at the line of the disagreeing leaf. N3: a
// formatted '*' segment is no key leaf's value (#811): never put back or
// checked.
func TestYANGListRecordsRound2_808(t *testing.T) {
	top := "<group name=\"system.mport.{{ n }}\" yang=\"c8:system/mport\">\nd {{ n }} {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>"
	nested := sys808 + "<group name=\"mport.{{ n }}\" yang=\"c8:system/mport\">\n d {{ n }} {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	own := "<group name=\"system.mport.{{ n }}\" yang=\"c8:system/mport\">\nd {{ n }}\ne {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>"
	upper := sys808 + "<group name=\"mport.{{ n | upper }}*\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>"
	rep := func(key, at string) string {
		return "W " + key + " mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '3' repeats entry '03', id=3); YANG requires them to differ @" + at
	}
	upArr := arr808("system", "mport", "{{ n | upper }}", "mport.{{ n | upper }}*", " in item 0", 2)
	run808(t, []klCase{
		{"N2: top", top, "d 03 3 5 x\nd 3 9 5 y\n", []string{
			"E system.mport.{{ n }} id List key 'id' is '9', but the path segment '3' keys this entry in the output @Default_Input:2",
			rep("system.mport.{{ n }}", "Default_Input:2")}},
		{"N2: nested", nested, "host r1\n d 03 3 5 x\n d 3 9 5 y\n", []string{
			"E mport.{{ n }}[0] id List key 'id' is '9', but the path segment '3' keys this entry in the output @Default_Input:3",
			rep("mport.{{ n }}[0]", "Default_Input:3")}},
		{"N2: the key on its own line", own, "d 03\ne 3 5 x\nd 3\ne 9 5 y\n", []string{
			"E system.mport.{{ n }} id List key 'id' is '9', but the path segment '3' keys this entry in the output @Default_Input:4",
			rep("system.mport.{{ n }}", "Default_Input:3")}},
		{"N3: valid", upper, "host r1\n b 7 5 x\n", []string{upArr, "W system n Field 'n' not defined in YANG schema @Default_Input:2"}},
		{"N3: a bad value", upper, "host r1\n b 7 99999 x\n", []string{upArr, "W system n Field 'n' not defined in YANG schema @Default_Input:2",
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
	})
}

// Review round 3: a keyed list nested in the records saved at a '*' key
// is read in each record as in an ordinary entry (its key segments are
// placed below the '*' key), once: no false missing key, q or '3' not
// defined, and its values are checked.
func TestYANGListRecordsNestedList808(t *testing.T) {
	g := func(star, b, sub, line string) string {
		return sys808 + "<group name=\"mport." + star + "\">\n b " + b + "{{ v | to_int }} {{ m }}\n<group name=\"" + sub + "\">\n  s " + line + "\n</group>\n</group>\n</group>"
	}
	two := func(star string) string {
		return sys808 + "<group name=\"mport." + star + "\">\n b {{ v | to_int }} {{ m }}\n<group name=\"sub.3\">\n  s {{ q }} {{ r | to_int }}\n</group>\n<group name=\"sub.4\">\n  t {{ q }} {{ r | to_int }}\n</group>\n</group>\n</group>"
	}
	const (
		full = "{{ x }} {{ q }} {{ r | to_int }}"
		noQ  = "{{ x }} {{ r | to_int }}"
	)
	arr := arr808("system", "mport", "1", "mport.1*", " in item 0", 2)
	arrN := arr808("system", "mport", "1", "mport.{{ n }}*", " in item 0", 2)
	badR := "E system r Field 'r' value is out of range in item 0 @Default_Input:3"
	badS := "E system s Field 's' value is out of range in item 0 @Default_Input:3"
	noQs := "E system q Required field 'mport/sub/q' is missing in item 0 @:0"
	subArr := func(k, g string, ln int) string {
		return arr808("system", "sub", k, g, " in item 0", ln)
	}
	up := "sub.{{ x | upper }}*"
	upArr := subArr("{{ x | upper }}", up, 3)
	upX := func(ln int) string {
		return "W system x Field 'x' not defined in YANG schema @Default_Input:" + strconv.Itoa(ln)
	}
	run808(t, []klCase{
		// sub.{{ x }}
		{"variable: valid", g("1*", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 3 a 1\n", []string{arr}},
		{"variable: a bad value", g("1*", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{arr, badR}},
		{"variable: a bad key", g("1*", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 250 a 1\n", []string{arr, badS}},
		{"variable: a mandatory leaf missing", g("1*", "", "sub.{{ x }}", noQ), "host r1\n b 5 x\n  s 3 1\n", []string{arr, noQs}},
		{"variable: two entries", g("1*", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 3 a 1\n  s 4 b 2\n", []string{arr}},
		// sub.{{ x }}*: the sub entries are lists of records too.
		{"variable '*': valid", g("1*", "", "sub.{{ x }}*", full), "host r1\n b 5 x\n  s 3 a 1\n", []string{arr, subArr("3", "sub.{{ x }}*", 3)}},
		{"variable '*': a bad value", g("1*", "", "sub.{{ x }}*", full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{arr, subArr("3", "sub.{{ x }}*", 3), badR}},
		{"variable '*': a bad key", g("1*", "", "sub.{{ x }}*", full), "host r1\n b 5 x\n  s 250 a 1\n", []string{arr, subArr("250", "sub.{{ x }}*", 3), badS}},
		{"variable '*': a mandatory leaf missing", g("1*", "", "sub.{{ x }}*", noQ), "host r1\n b 5 x\n  s 3 1\n", []string{arr, subArr("3", "sub.{{ x }}*", 3), noQs}},
		{"variable '*': two entries", g("1*", "", "sub.{{ x }}*", full), "host r1\n b 5 x\n  s 3 a 1\n  s 4 b 2\n", []string{arr, subArr("3", "sub.{{ x }}*", 3), subArr("4", "sub.{{ x }}*", 4)}},
		// A literal sub.3.
		{"literal: valid", g("1*", "", "sub.3", "{{ q }} {{ r | to_int }}"), "host r1\n b 5 x\n  s a 1\n", []string{arr}},
		{"literal: a bad value", g("1*", "", "sub.3", "{{ q }} {{ r | to_int }}"), "host r1\n b 5 x\n  s a 99999\n", []string{arr, badR}},
		{"literal: a bad key", g("1*", "", "sub.250", "{{ q }} {{ r | to_int }}"), "host r1\n b 5 x\n  s a 1\n", []string{arr, "E system s Field 's' value is out of range in item 0 @:0"}},
		{"literal: a mandatory leaf missing", g("1*", "", "sub.3", "{{ r | to_int }}"), "host r1\n b 5 x\n  s 1\n", []string{arr, noQs}},
		{"literal: two entries", two("1*"), "host r1\n b 5 x\n  s a 1\n  t b 2\n", []string{arr}},
		// A formatted sub.{{ x | upper }}*: never checked as a key.
		{"formatted: valid", g("1*", "", up, full), "host r1\n b 5 x\n  s 3 a 1\n", []string{arr, upArr, upX(3)}},
		{"formatted: a bad value", g("1*", "", up, full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{arr, upArr, upX(3), badR}},
		{"formatted: a mandatory leaf missing", g("1*", "", up, noQ), "host r1\n b 5 x\n  s 3 1\n", []string{arr, upArr, upX(3), noQs}},
		// Under mport.{{ n }}*.
		{"variable parent: valid", g("{{ n }}*", "{{ n }} ", "sub.{{ x }}", full), "host r1\n b 1 5 x\n  s 3 a 1\n", []string{arrN}},
		{"variable parent: a bad value", g("{{ n }}*", "{{ n }} ", "sub.{{ x }}", full), "host r1\n b 1 5 x\n  s 3 a 99999\n", []string{arrN, badR}},
		{"variable parent: a bad key", g("{{ n }}*", "{{ n }} ", "sub.{{ x }}", full), "host r1\n b 1 5 x\n  s 250 a 1\n", []string{arrN, badS}},
		{"variable parent: a mandatory leaf missing", g("{{ n }}*", "{{ n }} ", "sub.{{ x }}", noQ), "host r1\n b 1 5 x\n  s 3 1\n", []string{arrN, noQs}},
		{"variable parent: two entries", g("{{ n }}*", "{{ n }} ", "sub.{{ x }}", full), "host r1\n b 1 5 x\n  s 3 a 1\n  s 4 b 2\n", []string{arrN}},
		// Controls: without '*' on mport, as before.
		{"no '*': valid", g("1", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 3 a 1\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"no '*': a bad value", g("1", "", "sub.{{ x }}", full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0", badR}},
	})
}

// Review round 4: the nested keyed list of the records at a '*' key is
// read as in an ordinary entry when the '*' group is a top group
// (system.mport.1* beside a bound system), when a '_' merges above it
// (_.sub.{{ x }} under mport.1*), and when one group's path holds both
// (system.mport.1*.sub.{{ x }}, system.mport.{{ n }}*.sub.{{ x }}). A
// '_' above it without '*' reads the same (control).
func TestYANGListRecordsNestedListRound4_808(t *testing.T) {
	top := func(star, b, line string) string {
		return sys808 + "</group>\n<group name=\"system.mport." + star + "\">\nb " + b + "{{ v | to_int }} {{ m }}\n<group name=\"sub.{{ x }}\">\n s " + line + "\n</group>\n</group>"
	}
	nest := func(star, b, line string) string {
		return sys808 + "<group name=\"mport." + star + "\">\n b " + b + "{{ v | to_int }} {{ m }}\n<group name=\"_.sub.{{ x }}\">\n  s " + line + "\n</group>\n</group>\n</group>"
	}
	single := func(path, line string) string {
		return sys808 + "</group>\n<group name=\"" + path + "\">\ns " + line + "\n</group>"
	}
	const (
		full = "{{ x }} {{ q }} {{ r | to_int }}"
		noQ  = "{{ x }} {{ r | to_int }}"
	)
	run808(t, []klCase{
		{"top 1*: valid", top("1*", "", full), "host r1\nb 5 x\n s 3 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2"}},
		{"top 1*: a bad nested value", top("1*", "", full), "host r1\nb 5 x\n s 3 a 99999\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2", "E system r Field 'r' value is out of range in item 0 @Default_Input:3"}},
		{"top 1*: a bad nested key", top("1*", "", full), "host r1\nb 5 x\n s 250 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2", "E system s Field 's' value is out of range in item 0 @Default_Input:3"}},
		{"top 1*: a nested mandatory leaf missing", top("1*", "", noQ), "host r1\nb 5 x\n s 3 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"top n*: valid", top("{{ n }}*", "{{ n }} ", full), "host r1\nb 1 5 x\n s 3 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2"}},
		{"top n*: a bad nested value", top("{{ n }}*", "{{ n }} ", full), "host r1\nb 1 5 x\n s 3 a 99999\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2", "E system r Field 'r' value is out of range in item 0 @Default_Input:3"}},
		{"top n*: a bad nested key", top("{{ n }}*", "{{ n }} ", full), "host r1\nb 1 5 x\n s 250 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2", "E system s Field 's' value is out of range in item 0 @Default_Input:3"}},
		{"top n*: a nested mandatory leaf missing", top("{{ n }}*", "{{ n }} ", noQ), "host r1\nb 1 5 x\n s 3 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"nest_ 1*: valid", nest("1*", "", full), "host r1\n b 5 x\n  s 3 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2"}},
		{"nest_ 1*: a bad nested value", nest("1*", "", full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2", "E system r Field 'r' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ 1*: a bad nested key", nest("1*", "", full), "host r1\n b 5 x\n  s 250 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2", "E system s Field 's' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ 1*: a nested mandatory leaf missing", nest("1*", "", noQ), "host r1\n b 5 x\n  s 3 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"nest_ n*: valid", nest("{{ n }}*", "{{ n }} ", full), "host r1\n b 1 5 x\n  s 3 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:2"}},
		{"nest_ n*: a bad nested value", nest("{{ n }}*", "{{ n }} ", full), "host r1\n b 1 5 x\n  s 3 a 99999\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:2", "E system r Field 'r' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ n*: a bad nested key", nest("{{ n }}*", "{{ n }} ", full), "host r1\n b 1 5 x\n  s 250 a 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:2", "E system s Field 's' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ n*: a nested mandatory leaf missing", nest("{{ n }}*", "{{ n }} ", noQ), "host r1\n b 1 5 x\n  s 3 1\n", []string{"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:2", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"nest_ 1: valid", nest("1", "", full), "host r1\n b 5 x\n  s 3 a 1\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"nest_ 1: a bad nested value", nest("1", "", full), "host r1\n b 5 x\n  s 3 a 99999\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0", "E system r Field 'r' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ 1: a bad nested key", nest("1", "", full), "host r1\n b 5 x\n  s 250 a 1\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0", "E system s Field 's' value is out of range in item 0 @Default_Input:3"}},
		{"nest_ 1: a nested mandatory leaf missing", nest("1", "", noQ), "host r1\n b 5 x\n  s 3 1\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"P1: valid", single("system.mport.1*.sub.{{ x }}", full), "host r1\ns 3 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*.sub.{{ x }}' (unbound) @:0"}},
		{"P1: a bad nested value", single("system.mport.1*.sub.{{ x }}", full), "host r1\ns 3 a 99999\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*.sub.{{ x }}' (unbound) @:0", "E system r Field 'r' value is out of range in item 0 @Default_Input:2"}},
		{"P1: a bad nested key", single("system.mport.1*.sub.{{ x }}", full), "host r1\ns 250 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*.sub.{{ x }}' (unbound) @:0", "E system s Field 's' value is out of range in item 0 @Default_Input:2"}},
		{"P1: a nested mandatory leaf missing", single("system.mport.1*.sub.{{ x }}", noQ), "host r1\ns 3 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*.sub.{{ x }}' (unbound) @:0", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
		{"P2: valid", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 3 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object @:0"}},
		{"P2: a bad nested value", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 3 a 99999\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object @:0", "E system r Field 'r' value is out of range in item 0 @Default_Input:2"}},
		{"P2: a bad nested key", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 250 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object @:0", "E system s Field 's' value is out of range in item 0 @Default_Input:2"}},
		{"P2: a nested mandatory leaf missing", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+noQ), "host r1\ns 1 3 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object @:0", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
	})
}

// Item 2: a bad key on a '*' entry under a bound parent, nested, top, and
// of a list with two keys, is reported at no line (no line captured it).
func TestYANGBadKeyOfStarEntry808(t *testing.T) {
	nested := sys808 + "<group name=\"mport.300*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>"
	top := sys808 + "</group>\n<group name=\"system.mport.300*\">\nb {{ v | to_int }} {{ m }}\n</group>"
	two := pair808 + "<group name=\"two.1.9*\">\n b {{ v | to_int }}\n</group>\n</group>"
	twoTwice := pair808 + "<group name=\"two.1.9*\">\n b {{ v | to_int }}\n</group>\n<group name=\"two.1.9*\">\n c {{ v | to_int }}\n</group>\n</group>"
	dyn := "<group name=\"system.mport.{{ id }}\" yang=\"c8:system/mport\">\nd {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>"
	beside := sys808 + "</group>\n<group name=\"system.mport.300*\">\nb {{ v | to_int }} {{ m }}\n</group>\n" + dyn
	idOut := "E system id Field 'id' value is out of range in item 0 @:0"
	cPat := "E pair c Field 'c' value \"9\" does not match pattern '[a-z].*' in item 0 @:0"
	run808(t, []klCase{
		{"nested", nested, "host r1\n b 5 x\n", []string{arr808("system", "mport", "300", "mport.300*", " in item 0", 2), idOut}},
		{"nested, two records: the key once", nested, "host r1\n b 5 x\n b 6 y\n", []string{arr808("system", "mport", "300", "mport.300*", " in item 0", 2), idOut,
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '300' repeats entry '300', id=300 in item 0); YANG requires them to differ; saved by group 'mport.300*' (unbound) @:0"}},
		{"nested: a good key", strings.ReplaceAll(nested, "300", "3"), "host r1\n b 5 x\n", []string{arr808("system", "mport", "3", "mport.3*", " in item 0", 2)}},
		{"top", top, "host r1\nb 5 x\n", []string{arr808("system", "mport", "300", "system.mport.300*", "", 2), idOut}},
		{"top: a good key", strings.ReplaceAll(top, "300", "3"), "host r1\nb 5 x\n", []string{arr808("system", "mport", "3", "system.mport.3*", "", 2)}},
		{"two keys", two, "host r1\n b 5\n", []string{arr808("pair", "two", "1.9", "two.1.9*", " in item 0", 2), cPat}},
		{"two keys, two groups: the key once", twoTwice, "host r1\n b 5\n c 6\n", []string{arr808("pair", "two", "1.9", "two.1.9*", " in item 0", 2), cPat,
			"W pair two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.9' repeats entry '1.9', a=1, c=\"9\" in item 0); YANG requires them to differ; saved by group 'two.1.9*' (unbound) @:0"}},
		// Beside a bound system.mport.{{ id }}: #805 reported it already;
		// that finding stays, and the bound system's check says it too.
		{"beside a bound list group", beside, "host r1\nb 5 x\nd 1 5 x\n", []string{
			arr808("system", "mport", "300", "system.mport.300*", "", 2),
			"E system id Field 'id' value is out of range in item 1 @:0",
			"E system.mport.{{ id }} id Field 'id' value is out of range in item 0; at 'system.mport.300' in the output of input 'Default_Input', saved by group 'system.mport.300*' (unbound) @:0"}},
		{"per_input", nested, gottp.Inputs{"a": "host r1\n b 5 x\n", "b": "none\n"}, []string{
			"E system mport Field 'mport' entry '300' has an array, expected an object in item 0; saved by group 'mport.300*' (unbound) @a:2",
			"E system id Field 'id' value is out of range in item 0 @:0"}},
		{"per_template", perTemplate777(nested), gottp.Inputs{"a": "host r1\n b 5 x\n", "b": "none\n"}, []string{
			"E system mport Field 'mport' entry '300' has an array, expected an object in item 0; saved by group 'mport.300*' (unbound) @a:2",
			"E system id Field 'id' value is out of range in item 0 @:0"}},
	})
}

// Item 3: a bound system beside a bound system.mport.{{ k }} bound to
// another schema's list. The bound system reads its mport as its list's
// entries, keyed by id: a true count, and its schema's findings about
// the entries; never the map read as one entry.
func TestYANGPathBoundToTwoLists808(t *testing.T) {
	other := sys808 + "</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:other/port\">\nd {{ k | to_int }} {{ w }}\n</group>"
	alike := sys808 + "</group>\n<group name=\"system.mport.{{ id }}\" yang=\"c8:alike/port\">\nd {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>"
	w := func(ln int) string {
		return "W system w Field 'w' not defined in YANG schema @Default_Input:" + strconv.Itoa(ln)
	}
	m := func(i int) string {
		return "E system m Required field 'mport/m' is missing in item " + strconv.Itoa(i) + " @:0"
	}
	run808(t, []klCase{
		// The issue: base gave a false "1 entry, fewer than min 2", '1'
		// not defined and id missing.
		{"two entries", other, "host r1\nd 1 a\nd 2 b\n", []string{m(0), m(1), w(2), w(3)}},
		{"too many", other, "host r1\nd 1 a\nd 2 b\nd 3 b\nd 4 b\n", []string{m(0), m(1), m(2), m(3), w(2), w(3), w(4), w(5),
			"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
		{"too few", other, "host r1\nd 1 a\n", []string{m(0), w(2), "E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		// The other list named mport too: its path places the segment
		// at its own key leaf k.
		{"a list of the same name", strings.Replace(other, "other/port", "twin/mport", 1), "host r1\nd 1 a\nd 2 b\nd 3 b\nd 4 b\n", []string{m(0), m(1), m(2), m(3), w(2), w(3), w(4), w(5),
			"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
		// The other list's lines alike: valid for both.
		{"a list shaped alike: valid", alike, "host r1\nd 1 5 x\nd 2 5 y\n", nil},
		{"a list shaped alike: a bad value", alike, "host r1\nd 1 5 x\nd 2 99999 y\n", []string{
			"E system v Field 'v' value is out of range in item 1 @Default_Input:3",
			"E system.mport.{{ id }} v Field 'v' value is out of range in item 1 @Default_Input:3"}},
		{"a list shaped alike: too many", alike, "host r1\nd 1 5 x\nd 2 5 y\nd 3 5 y\nd 4 5 y\n", []string{
			"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
	})
}

// Item 4: system._.mport.1 under a bound system is mport's entry 1: the
// '_' merges, so the path's keys are placed as system.mport.1's are.
func TestYANGNullBeforeLiteralEntry808(t *testing.T) {
	top := func(a, b string) string {
		return sys808 + "</group>\n<group name=\"system._.mport." + a + "\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._.mport." + b + "\">\nc {{ v | to_int }} {{ m }}\n</group>"
	}
	nested := sys808 + "<group name=\"_.mport.1\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"_.mport.2\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>"
	held := sys808 + "</group>\n<group name=\"system._.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._.mport.2\">\nc {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>"
	noM := sys808 + "</group>\n<group name=\"system._.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._.mport.2\">\nc {{ v | to_int }}\n</group>"
	four := top("1", "2") + "\n<group name=\"system._.mport.3\">\nd {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._.mport.4\">\ne {{ v | to_int }} {{ m }}\n</group>"
	star := sys808 + "</group>\n<group name=\"system._.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>"
	run808(t, []klCase{
		// The issue: base gave '1' not defined, id missing, m missing
		// and a false 1-entry count.
		{"top: valid", top("1", "2"), "host r1\nb 5 x\nc 5 y\n", nil},
		{"top: one entry", top("1", "2"), "host r1\nb 5 x\n", []string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"top: a bad value", top("1", "2"), "host r1\nb 5 x\nc 99999 y\n", []string{"E system v Field 'v' value is out of range in item 1 @Default_Input:3"}},
		{"top: a bad key", top("1", "300"), "host r1\nb 5 x\nc 5 y\n", []string{"E system id Field 'id' value is out of range in item 1 @:0"}},
		{"top: a key leaf that disagrees", held, "host r1\nb 5 x\nc 3 5 y\n", []string{
			"E system id List key 'id' is '3', but the path segment '2' keys this entry in the output @Default_Input:3"}},
		{"top: a mandatory leaf missing", noM, "host r1\nb 5 x\nc 5\n", []string{"E system m Required field 'mport/m' is missing in item 1 @:0"}},
		{"top: too many", four, "host r1\nb 5 x\nc 5 y\nd 5 x\ne 5 x\n", []string{"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
		{"nested: valid", nested, "host r1\n b 5 x\n c 5 y\n", nil},
		{"nested: a bad value", nested, "host r1\n b 5 x\n c 99999 y\n", []string{"E system v Field 'v' value is out of range in item 1 @Default_Input:3"}},
		{"'*'", star, "host r1\nb 99999 x\n", []string{arr808("system", "mport", "1", "system._.mport.1*", "", 2),
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"'**': valid", top("1**", "2**"), "host r1\nb 5 x\nc 5 y\n", nil},
		{"per_input", top("1", "2"), gottp.Inputs{"a": "host r1\nb 5 x\nc 5 y\n", "b": "host r2\nb 5 x\nc 99999 y\n"}, []string{
			"E system v Field 'v' value is out of range in item 1 @b:3"}},
		{"per_template", perTemplate777(top("1", "2")), gottp.Inputs{"a": "host r1\nb 5 x\n", "b": "c 5 y\n"}, nil},
		// Controls: the same paths without '_'.
		{"no '_': valid", strings.ReplaceAll(top("1", "2"), "._.", "."), "host r1\nb 5 x\nc 5 y\n", nil},
		{"no '_': a bad value", strings.ReplaceAll(top("1", "2"), "._.", "."), "host r1\nb 5 x\nc 99999 y\n", []string{"E system v Field 'v' value is out of range in item 1 @Default_Input:3"}},
	})
}

// The records at a key are checked in time linear in their number: N
// records of mport.1* (each a bad value, so each is a finding) and N of
// two.1.x*, with system and pair bound and unbound.
func TestYANGListRecordsScalesLinearly808(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	tpl := "<group name=\"system\"%[1]s>\nhost {{ name }}\n<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>\n" +
		"<group name=\"pair\"%[2]s>\npair {{ name }}\n<group name=\"two.1.x*\">\n c {{ v | to_int }}\n</group>\n</group>"
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, " yang=\"c8:system\"", " yang=\"c8:pair\""))
	if err != nil {
		t.Fatal(err)
	}
	unbound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows = 2000
		factor    = 8
		slack     = 1.75
		attempts  = 3
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"c8": c808Mod}}}
	best := func(ct *gottp.CompiledTemplate, in gottp.Inputs, rows int, check bool) time.Duration {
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
			if i == 0 && check {
				n := 0
				for _, vr := range res.ValidationResults {
					for _, e := range vr.Errors {
						if strings.Contains(e.Message, "value is out of range") {
							n++
						}
					}
				}
				if n < 2*rows {
					t.Fatalf("want at least %d range findings, got %d", 2*rows, n)
				}
			}
		}
		return b
	}
	added := func(rows int) time.Duration {
		var sb strings.Builder
		sb.WriteString("host r1\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, " b 99999 m%d\n", i)
		}
		sb.WriteString("pair p1\n")
		for i := 0; i < rows; i++ {
			sb.WriteString(" c 99999\n")
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		with, without := best(bound, in, rows, true), best(unbound, in, rows, false)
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
		t.Errorf("#808 record checking scaling regressed: %dx more rows cost %.1fx more (limit %.0fx)", factor, ratio, limit)
	}
}
