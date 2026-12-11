package test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #777: gate 2 count follow-ups from #776.
//
//  1. A '*' key on a list with several keys (two.1.x*) is read as the
//     single-key form (mport.1*) is: the map is the list's keyed
//     entries, each a list of records, judged and counted as such.
//  2. An unbound '*' group (system.mport.9*) is read the same way under
//     bound children (a bound system holding a bound mport.{{ id }}) and
//     below a bound node; with a different prefix, where no bound group
//     places it, nothing is reported.
//  3. A key repeated across two groups whose records merge into one dict
//     under '_' is reported once, at the line that captured the second
//     key value, naming the group that saved it.
//  4. "system._._._" says its '_' keys once, at no line.
//
// The module c7 has system (list mport, key id) and pair (list two, keys
// a c), each list with min-elements 2 and max-elements 3.

const c777Mod = `module c7 { yang-version 1.1; namespace "urn:c7"; prefix c7;
  container system { leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3;
      leaf id { type uint8; } leaf v { type int16; } } }
  container pair { leaf name { type string; }
    list two { key "a c"; min-elements 2; max-elements 3;
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } }
      leaf v { type int16; } } }
}`

func run777(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"c7": c777Mod})
}

// perTemplate777 is tpl in a template with per_template results.
func perTemplate777(tpl string) string {
	return "<template results=\"per_template\">\n" + tpl + "\n</template>"
}

const (
	pair777 = "<group name=\"pair\" yang=\"c7:pair\">\nhost {{ name }}\n"
	sys777  = "<group name=\"system\" yang=\"c7:system\">\nhost {{ name }}\n"
)

// arr777 is the finding that entry k of list at a results key holds an
// array, saved by the unbound group g, at line ln.
func arr777(key, list, k, g, item string, ln int) string {
	return "E " + key + " " + list + " Field '" + list + "' entry '" + k + "' has an array, expected an object" + item + "; saved by group '" + g + "' (unbound) @Default_Input:" + strconv.Itoa(ln)
}

// Item 1: unbound two-key '*' children under a bound pair, read as the
// single-key children under a bound system are (#776 review 3).
func TestYANGCountTwoKeyStarChildren777(t *testing.T) {
	two := pair777 + "<group name=\"two.1.x*\">\n b {{ v | to_int }}\n</group>\n<group name=\"two.1.y*\">\n c {{ v | to_int }}\n</group>\n</group>"
	one := sys777 + "<group name=\"mport.1*\">\n b {{ v | to_int }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }}\n</group>\n</group>"
	dyn := pair777 + "<group name=\"two.{{ a }}.x*\">\n b {{ a }} {{ v | to_int }}\n</group>\n</group>"
	run777(t, []klCase{
		// The single-key form, as #776 left it.
		{"one key: two entries", one, "host r1\n b 5\n c 5\n", []string{
			arr777("system", "mport", "1", "mport.1*", " in item 0", 2), arr777("system", "mport", "2", "mport.2*", " in item 0", 3)}},
		{"one key: one entry", one, "host r1\n b 5\n", []string{arr777("system", "mport", "1", "mport.1*", " in item 0", 2)}},
		// The issue: no false count, key-missing or '1' not defined.
		{"two keys: two entries", two, "host r1\n b 5\n c 5\n", []string{
			arr777("pair", "two", "1.x", "two.1.x*", " in item 0", 2), arr777("pair", "two", "1.y", "two.1.y*", " in item 0", 3)}},
		{"two keys: one entry", two, "host r1\n b 5\n", []string{arr777("pair", "two", "1.x", "two.1.x*", " in item 0", 2)}},
		{"two keys: a variable first key", dyn, "host r1\n b 1 5\n", []string{arr777("pair", "two", "1.x", "two.{{ a }}.x*", " in item 0", 2)}},
		// #808: the record is checked as the entry it is, its key 300
		// (captured at line 2) out of a's range.
		{"two keys: a bad variable first key", dyn, "host r1\n b 300 5\n", []string{
			arr777("pair", "two", "300.x", "two.{{ a }}.x*", " in item 0", 2), "E pair a Field 'a' value is out of range in item 0 @Default_Input:2"}},
		{"two keys: per_template", perTemplate777(two), gottp.Inputs{"a": "host r1\n b 5\n c 5\n", "b": "none\n"}, []string{
			"E pair two Field 'two' entry '1.x' has an array, expected an object in item 0; saved by group 'two.1.x*' (unbound) @a:2",
			"E pair two Field 'two' entry '1.y' has an array, expected an object in item 0; saved by group 'two.1.y*' (unbound) @a:3"}},
		// Controls: without '*' the entries are objects, counted.
		{"two keys, no '*': valid", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n c 5\n", nil},
		{"two keys, no '*': too few", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n",
			[]string{"E pair two Field 'two' has 1 entry, fewer than min-elements 2 @:0"}},
		{"two keys, no '*': a bad value", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n c 99999\n",
			[]string{"E pair v Field 'v' value is out of range in item 1 @Default_Input:3"}},
		// '**' merges into the entry: an object, counted.
		{"two keys, '**': too few", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x**"), ".y*", ".y**"), "host r1\n b 5\n",
			[]string{"E pair two Field 'two' has 1 entry, fewer than min-elements 2 @:0"}},
		{"two keys, '**': valid", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x**"), ".y*", ".y**"), "host r1\n b 5\n c 5\n", nil},
	})
}

// Item 1, beside a bound list group: a top unbound two.1.x* beside a
// bound pair.two.{{ a }}.{{ c }}, as mport.1* beside mport.{{ id }}.
func TestYANGCountTwoKeyStarBesideBound777(t *testing.T) {
	const (
		dynTwo  = "<group name=\"pair.two.{{ a }}.{{ c }}\" yang=\"c7:pair/two\">\nd {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>"
		dynPort = "<group name=\"system.mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>"
	)
	two := pair777 + "</group>\n<group name=\"pair.two.1.x*\">\nb {{ v | to_int }}\n</group>\n" + dynTwo
	one := sys777 + "</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }}\n</group>\n" + dynPort
	twoLit := "<group name=\"pair.two.1.x\">\nb {{ v | to_int }}\n</group>\n" + dynTwo
	atLeast := func(key, list string) string {
		return "E " + key + " " + list + " Field '" + list + "' has at least 4 entries, more than max-elements 3 @:0"
	}
	run777(t, []klCase{
		{"one key: an object beside", one, "host r1\nb 5\nd 2 5\n", []string{arr777("system", "mport", "1", "system.mport.1*", "", 2)}},
		{"one key: too many", one, "host r1\nb 5\nd 2 5\nd 3 5\nd 4 5\nd 5 5\n", []string{
			arr777("system", "mport", "1", "system.mport.1*", "", 2), atLeast("system.mport.{{ id }}", "mport")}},
		// The issue: base gave a false 1-entry count and '1' not defined,
		// and no count of the five entries.
		{"two keys: an object beside", two, "host r1\nb 5\nd 2 y 5\n", []string{arr777("pair", "two", "1.x", "pair.two.1.x*", "", 2)}},
		{"two keys: too many", two, "host r1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n", []string{
			arr777("pair", "two", "1.x", "pair.two.1.x*", "", 2), atLeast("pair.two.{{ a }}.{{ c }}", "two")}},
		{"two keys: a bad value beside", two, "host r1\nb 5\nd 2 y 99999\n", []string{
			arr777("pair", "two", "1.x", "pair.two.1.x*", "", 2), "E pair.two.{{ a }}.{{ c }} v Field 'v' value is out of range in item 0 @Default_Input:3"}},
		{"two keys: per_input", two, gottp.Inputs{"a": "host r1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n", "b": "host r2\nb 5\nd 2 y 5\n"}, []string{
			"E pair two Field 'two' entry '1.x' has an array, expected an object; saved by group 'pair.two.1.x*' (unbound) @a:2",
			"E pair two Field 'two' entry '1.x' has an array, expected an object; saved by group 'pair.two.1.x*' (unbound) @b:2",
			"E pair.two.{{ a }}.{{ c }} two Field 'two' has at least 4 entries, more than max-elements 3 in the output of input 'a' @:0"}},
		// The same without '*', and with no bound pair: base counted
		// nothing (the map held a key no path segment noted).
		{"two keys, a literal: valid", twoLit, "b 5\nd 2 y 5\n", nil},
		{"two keys, a literal: too many", twoLit, "b 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\n",
			[]string{"E pair.two.{{ a }}.{{ c }} two Field 'two' has 4 entries, more than max-elements 3 @:0"}},
		{"two keys, a literal: too many, per_template", perTemplate777(twoLit), gottp.Inputs{"a": "b 5\nd 2 y 5\n", "b": "d 3 y 5\nd 4 y 5\n"},
			[]string{"E pair.two.{{ a }}.{{ c }} two Field 'two' has 4 entries, more than max-elements 3 @:0"}},
	})
}

// Item 2: an unbound '*' group under bound children, below a bound node,
// and with another prefix.
func TestYANGCountUnboundStarElsewhere777(t *testing.T) {
	const (
		star = "<group name=\"system.mport.9*\">\nb {{ id | to_int }} {{ v | to_int }}\n</group>"
		dyn  = "<group name=\"system.mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>"
	)
	children := sys777 + "<group name=\"mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>\n</group>\n" + star
	below := sys777 + "</group>\n<group name=\"system.mport.1*\">\nb {{ id | to_int }} {{ v | to_int }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ id | to_int }} {{ v | to_int }}\n</group>"
	same := star + "\n" + dyn
	xPre := strings.ReplaceAll(same, "system.", "x.")
	other := star + "\n" + strings.ReplaceAll(dyn, "system.", "x.")
	nine := func(g string) string { return arr777("system", "mport", "9", g, "", 2) }
	run777(t, []klCase{
		// Under bound children: base read the map as one entry (a false
		// 1-entry count, '9' and '1' not defined, id missing) and lost the
		// count.
		{"bound children: one object beside", children, "host r1\nb 9 5\nd 1 5\n", []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:2"}},
		{"bound children: too many", children, "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:2",
			"E mport.{{ id }}[0] mport Field 'mport' has at least 4 entries, more than max-elements 3 @:0"}},
		{"bound children: the array alone", children, "host r1\nb 9 5\n", []string{nine("system.mport.9*")}},
		{"bound children, no '*': valid", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 5\nd 1 5\n", nil},
		{"bound children, no '*': too many", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\n",
			[]string{"E mport.{{ id }}[0] mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
		{"bound children, no '*': a bad value", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 99999\nd 1 5\n",
			[]string{"E system v Field 'v' value is out of range in item 1 @Default_Input:2"}},
		{"bound children: per_input", children, gottp.Inputs{"a": "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", "b": "host r1\nd 1 5\nd 2 5\n"}, []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @a:2",
			"E mport.{{ id }}[0] mport Field 'mport' has at least 4 entries, more than max-elements 3 in the output of input 'a' @:0"}},
		// Below a bound system, no list group bound: base gave a false
		// 1-entry count, '1' not defined and id missing.
		{"below a bound node", below, "host r1\nb 1 5\nc 2 5\n", []string{
			arr777("system", "mport", "1", "system.mport.1*", "", 2), arr777("system", "mport", "2", "system.mport.2*", "", 3)}},
		{"below a bound node, no '*': valid", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 5\nc 2 5\n", nil},
		{"below a bound node, no '*': too few", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 5\n",
			[]string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"below a bound node, no '*': a bad value", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 99999\nc 2 5\n",
			[]string{"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"below a bound node, per_template", perTemplate777(below), gottp.Inputs{"a": "host r1\nb 1 5\n", "b": "c 2 5\n"}, []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @a:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @b:1"}},
		// The same prefix, nothing bound above: base dropped entry 9's
		// array from the list group's check, as another group's.
		{"same prefix", same, "b 9 5\nd 1 5\n", []string{
			"E system.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:1"}},
		{"same prefix: too many", same, "b 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", []string{
			"E system.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:1",
			"E system.mport.{{ id }} mport Field 'mport' has at least 4 entries, more than max-elements 3 @:0"}},
		{"an x prefix", xPre, "b 9 5\nd 1 5\n", []string{
			"E x.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'x.mport.9*' (unbound) @Default_Input:1"}},
		// Another prefix: system.mport is not the x list's map, and no
		// bound group places it; nothing is said of it.
		{"another prefix", other, "b 9 5\nd 1 5\nd 2 5\n", nil},
		{"another prefix: the bound list's count", other, "b 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n",
			[]string{"E x.mport.{{ id }} mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
	})
}

// Item 3: two groups with one '_' path merge their records into one
// dict: a key repeated across them is reported once, at the line that
// captured the second key value, naming the group that saved it.
func TestYANGRepeatAcrossNullRecords777(t *testing.T) {
	g := func(path string) string {
		return "<group name=\"" + path + "\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>\n" +
			"<group name=\"" + path + "\" yang=\"c7:system\">\nhx {{ _start_ }}\n<group name=\"mport*\">\n pp {{ id | to_int }}\n</group>\n</group>"
	}
	rep := func(path, first string, ln int) string {
		return "W " + path + " mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: " + first + ", id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '" + path + "' @Default_Input:" + strconv.Itoa(ln)
	}
	for _, path := range []string{"system._._", "_._"} {
		var shape []string
		if path == "system._._" {
			shape = []string{"W system._._  The records of group 'system._._' are not at 'system'", "W system._._ _ Field '_' not defined"}
		} else {
			shape = []string{"W _._  The records of group '_._' are not at the top of the output"}
		}
		with := func(more ...string) []string { return append(append([]string(nil), shape...), more...) }
		run777(t, []klCase{
			{path + ": the issue", g(path), "host r1\n port 1\n port 2\nhx\n pp 1\n", with(rep(path, "entry 2 repeats entry 0", 5))},
			{path + ": right after", g(path), "host r1\n port 1\nhx\n pp 1\n", with(rep(path, "entry 1 repeats entry 0", 4))},
			{path + ": valid", g(path), "host r1\n port 1\nhx\n pp 2\n", with()},
			{path + ": too many", g(path), "host r1\n port 1\n port 2\nhx\n pp 3\n pp 4\n",
				with("E " + path + " mport Field 'mport' has 4 entries, more than max-elements 3 @:0")},
			// One list, one finding, with every repeat it holds.
			{path + ": also within the first group", g(path), "host r1\n port 1\n port 1\nhx\n pp 1\n",
				with("W " + path + " mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '" + path + "' @Default_Input:3")},
			// The shape warning once per input (their outputs differ),
			// told apart by the output it shows.
			{path + ": per_input", g(path), gottp.Inputs{"a": "host r1\n port 1\nhx\n pp 1\n", "b": "host r1\n port 1\nhx\n pp 2\n"},
				append([]string{`{"id":1},{"id":1}]`, `{"id":1},{"id":2}]`}, append(shape[1:],
					"W "+path+" mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '"+path+"' @a:4")...)},
		})
	}
	// One group, as before: the records' check reports its own repeat,
	// once.
	one := "<group name=\"system._._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	run777(t, []klCase{
		{"one group", one, "host r1\n port 1\n port 1\n", []string{
			"W system._._  The records of group 'system._._' are not at 'system'", "W system._._ _ Field '_' not defined",
			"W system._._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1 in item 0); YANG requires them to differ @Default_Input:3"}},
	})
}

// Item 4: the '_' keys "system._._._" leaves are one fault, its path:
// told once, at no line (no line captured a '_' value).
func TestYANGNullKeysOnce777(t *testing.T) {
	tpl := "<group name=\"system._._._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	const w = "W system._._._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._._._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @:0"
	run777(t, []klCase{
		{"the issue", tpl, "host r1\n port 1\n port 2\n", []string{w}},
		{"a count beside", tpl, "host r1\n port 1\n", []string{w, "E system._._._ mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"per_template", perTemplate777(tpl), gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n"}, []string{w}},
	})
	// Two groups' paths: two faults, one each.
	two := tpl + "\n" + strings.ReplaceAll(strings.ReplaceAll(tpl, "system._._._", "system._._._*"), "host", "hx")
	got := govFindingsIn(t, two, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\nhx r2\n port 3\n"}, map[string]string{"c7": c777Mod})
	n := 0
	for _, f := range got {
		if strings.Contains(f, "Field '_' not defined") {
			n++
			if !strings.HasSuffix(f, "@:0") {
				t.Errorf("want each '_' finding at no line, got %q", f)
			}
		}
	}
	if n == 0 {
		t.Errorf("want the '_' findings, got %q", got)
	}
}

// Item 4 is folded only where a lineless copy of the same '_' fault
// exists: "system._" with per_input results tells its '_' key once per
// input, each at its line, as before (PR #805 review).
func TestYANGNullKeysPerInputKept777(t *testing.T) {
	tpl := "<group name=\"system._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	const w = "W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema"
	in := gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r1\n port 1\n port 2\n"}
	run777(t, []klCase{
		{"per_input: one copy per input", tpl, in, []string{w + " @a:1", w + " @b:1"}},
	})
}
