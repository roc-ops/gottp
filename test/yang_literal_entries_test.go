package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #773: when a bound group's path keys an entry of a list (its own
// literal key, or a key above its node), every entry saved in that
// list's map is judged as the list's entry, whichever group saved it:
// (1) the values of the entry above the bound node, and (2) an entry
// beside the bound one. Keys are read from the saving paths (#772), and
// a finding names the group that saved the value, at the line that
// captured it or at none.

const leMod = `module le { yang-version 1.1; namespace "urn:le"; prefix le;
  container top { config false; leaf name { type string; }
    list ent { key name;
      leaf name { type string { pattern 'e[0-9]+'; } }
      leaf v { type int16; } leaf m { type string; }
      container cfg { leaf q { type int16; } } }
    list two { key "a c";
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } }
      leaf v { type int16; } leaf m { type string; mandatory true; }
      container cfg { leaf q { type int16; } } }
    list req { key name;
      leaf name { type string; } leaf m { type string; mandatory true; }
      container cfg { leaf q { type int16; } } } }
}`

func runLE(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"le": leMod})
}

// runLEMods is runLE with the YANG modules mods.
func runLEMods(t *testing.T, cases []klCase, mods map[string]string) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, ok := tc.in.(gottp.Inputs)
			if !ok {
				in = one(tc.in.(string))
			}
			got := govFindingsIn(t, tc.tpl, in, mods)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// leAbove is an unbound group at path (a list entry) holding body and a
// child bound to the list's container cfg (list is "ent", "two" or
// "req").
func leAbove(list, path, body string) string {
	return "<group name=\"" + path + "\">\n" + body + "\n<group name=\"cfg\" yang=\"le:top/" + list + "/cfg\">\n q {{ q | to_int }}\n</group>\n</group>"
}

// leBeside is a group bound to top/ent at bpath and an unbound group at
// path holding body.
func leBeside(bpath, path, body string) string {
	return "<group name=\"" + bpath + "\" yang=\"le:top/ent\">\nb {{ v | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
}

// leBesideDesc is a group bound to the cfg of entry e1, and an unbound
// group at path holding body.
func leBesideDesc(path, body string) string {
	return "<group name=\"top.ent.e1.cfg\" yang=\"le:top/ent/cfg\">\nb {{ q | to_int }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
}

// leStarBeside is a group bound to top/ent at "top.ent.e1*" (its records
// hold the key leaf), and an unbound group at "top.ent.e0".
const leStarBeside = "<group name=\"top.ent.e1*\" yang=\"le:top/ent\">\nb {{ v | to_int }} {{ name }}\n</group>\n<group name=\"top.ent.e0\">\nn {{ v | to_int }}\n</group>"

const leAt = " in the output of input 'Default_Input'"

// starArr is #752's finding about the list of records "top.ent.e1*"
// saves at e1.
const starArr = "E top.ent.e1* ent Field 'ent' entry 'e1' has an array, expected an object @Default_Input:1"

// #773 (1): the values of an entry above the only bound node.
func TestYANGLiteralEntryAboveBoundNode773(t *testing.T) {
	lit := leAbove("ent", "top.ent.e0", "n {{ name }} v {{ v | to_int }}")
	dyn := leAbove("ent", "top.ent.{{ x }}", "n {{ x }} v {{ v | to_int }}")
	star := leAbove("ent", "top.ent.e0**", "n {{ name }} v {{ v | to_int }}")
	runLE(t, []klCase{
		{"the issue", lit, "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:1"}},
		{"the issue: valid", lit, "n e0 v 5\n q 3\n", nil},
		{"no key leaf held: valid", leAbove("ent", "top.ent.e0", "n v {{ v | to_int }}"), "n v 5\n q 3\n", nil},
		{"a bad value, no key leaf held", leAbove("ent", "top.ent.e0", "n v {{ v | to_int }}"), "n v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:1"}},
		{"a field the list lacks", leAbove("ent", "top.ent.e0", "n {{ zz }}"), "n 5\n q 3\n",
			[]string{"W cfg[0] zz Field 'zz' not defined in YANG schema; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:1"}},
		// The literal key: the bound child's check judges it (#740), once.
		{"a bad literal key", leAbove("ent", "top.ent.x0", "v {{ v | to_int }}"), "v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x0\" does not match pattern 'e[0-9]+' @:0"}},
		{"a key leaf disagreeing (#767, once)", lit, "n e1 v 5\n q 3\n",
			[]string{"E cfg[0] name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:1"}},
		{"a missing mandatory leaf", leAbove("req", "top.req.r0", "n {{ v }}"), "n 5\n q 3\n",
			[]string{"E cfg[0] m Required field 'm' is missing; at 'top.req.r0'" + leAt + ", saved by group 'top.req.r0' (unbound) @:0",
				"W cfg[0] v Field 'v' not defined in YANG schema; at 'top.req.r0'" + leAt + ", saved by group 'top.req.r0' (unbound) @Default_Input:1"}},
		{"a mandatory leaf held: valid", leAbove("req", "top.req.r0", "n {{ m }}"), "n x\n q 3\n", nil},

		// A variable segment: the key is the value of the unbound
		// parent's variable, which no bound record captured.
		{"a variable segment: valid", dyn, "n e0 v 5\n q 3\n", nil},
		{"a variable segment: a bad value", dyn, "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:1"}},
		{"a variable segment: a bad key", dyn, "n x0 v 5\n q 3\n",
			[]string{"E cfg[0] name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:1"}},
		{"'**': valid", star, "n e0 v 5\n q 3\n", nil},
		{"'**': a bad value", star, "n e0 v 99999\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0**' (unbound) @Default_Input:1"}},
		// Two entries: each judged on its own.
		{"two entries, one bad", leAbove("ent", "top.ent.{{ x }}", "n {{ x }} v {{ v | to_int }}"), "n e0 v 5\n q 3\nn e1 v 99999\n q 4\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e1'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:3"}},
		// Under a bound parent, as before: its check judges the entry.
		{"under a bound parent", "<group name=\"top\" yang=\"le:top\">\nhost {{ name }}\n<group name=\"ent.e0\">\nn {{ name }} v {{ v | to_int }}\n<group name=\"cfg\" yang=\"le:top/ent/cfg\">\n q {{ q | to_int }}\n</group>\n</group>\n</group>", "host r1\nn e0 v 99999\n q 3\n",
			[]string{"E top v Field 'v' value is out of range in item 0 @Default_Input:2"}},
	})
}

// #773 (2): an unbound entry beside a bound literal entry, or beside an
// entry a bound descendant's path keys.
func TestYANGLiteralEntryBesideBoundEntry773(t *testing.T) {
	lit := leBeside("top.ent.e1", "top.ent.e0", "n {{ v | to_int }}")
	desc := leBesideDesc("top.ent.e0", "n {{ v | to_int }}")
	runLE(t, []klCase{
		{"the issue", lit, "b 5\nn 99999\n",
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"the issue: valid", lit, "b 5\nn 5\n", nil},
		{"a bad literal key", leBeside("top.ent.e1", "top.ent.x0", "n {{ v | to_int }}"), "b 5\nn 5\n",
			[]string{"E top.ent.e1 name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.x0' (unbound) @:0"}},
		{"a key leaf disagreeing", leBeside("top.ent.e1", "top.ent.e0", "n {{ name }}"), "b 5\nn e2\n",
			[]string{"E top.ent.e1 name List key 'name' is 'e2', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"a key leaf agreeing: valid", leBeside("top.ent.e1", "top.ent.e0", "n {{ name }}"), "b 5\nn e0\n", nil},
		{"a field the list lacks", leBeside("top.ent.e1", "top.ent.e0", "n {{ zz }}"), "b 5\nn 5\n",
			[]string{"W top.ent.e1 zz Field 'zz' not defined in YANG schema; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"a bad value under the entry", leBeside("top.ent.e1", "top.ent.e0.cfg", "n {{ q | to_int }}"), "b 5\nn 99999\n",
			[]string{"E top.ent.e1 q Field 'q' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0.cfg' (unbound) @Default_Input:2"}},
		{"a variable segment", leBeside("top.ent.e1", "top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b 5\nn e0 99999\n",
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:2"}},
		{"a variable segment: a bad key", leBeside("top.ent.e1", "top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b 5\nn x0 5\n",
			[]string{"E top.ent.e1 name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:2"}},
		{"a variable segment: valid", leBeside("top.ent.e1", "top.ent.{{ x }}", "n {{ x }} {{ v | to_int }}"), "b 5\nn e0 5\n", nil},
		// The unbound entry's key with one '*' makes a list at e0, which
		// the map's check reports (#752), as beside a bound dynamic key
		// (#777).
		{"'*' on the unbound entry", leBeside("top.ent.e1", "top.ent.e0*", "n {{ v | to_int }}"), "b 5\nn 99999\n",
			[]string{"E top.ent.e1 v Field 'v' value is out of range in item 0; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0*' (unbound) @Default_Input:2",
				"E top.ent.e1 ent Field 'ent' entry 'e0' has an array, expected an object; saved by group 'top.ent.e0*' (unbound) @Default_Input:2"}},
		{"'*' on the unbound entry: no other finding", leBeside("top.ent.e1", "top.ent.e0*", "n {{ v | to_int }}"), "b 5\nn 5\n",
			[]string{"E top.ent.e1 ent Field 'ent' entry 'e0' has an array, expected an object; saved by group 'top.ent.e0*' (unbound) @Default_Input:2"}},
		{"'**' on the unbound entry", leBeside("top.ent.e1", "top.ent.e0**", "n {{ v | to_int }}"), "b 5\nn 99999\n",
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0**' (unbound) @Default_Input:2"}},
		// A literal key with one '*' (#752): the map is the list's entries,
		// and the list at e1 is reported beside the unbound entry too
		// (#794).
		{"'*' on the bound entry", leStarBeside, "b 5 e1\nn 99999\n",
			[]string{starArr, "E top.ent.e1* v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"'*' on the bound entry: valid", leStarBeside, "b 5 e1\nn 5\n", []string{starArr}},
		{"'**' on the bound entry", leBeside("top.ent.e1**", "top.ent.e0", "n {{ v | to_int }}"), "b 5\nn 99999\n",
			[]string{"E top.ent.e1** v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},

		{"beside a bound descendant's entry", desc, "b 5\nn 99999\n",
			[]string{"E top.ent.e1.cfg v Field 'v' value is out of range; at 'top.ent.e0'" + leAt + ", saved by group 'top.ent.e0' (unbound) @Default_Input:2"}},
		{"beside a bound descendant's entry: valid", desc, "b 5\nn 5\n", nil},
		{"beside a bound descendant's entry: a bad key", leBesideDesc("top.ent.x0", "n {{ v | to_int }}"), "b 5\nn 5\n",
			[]string{"E top.ent.e1.cfg name Field 'name' value \"x0\" does not match pattern 'e[0-9]+'; at 'top.ent.x0'" + leAt + ", saved by group 'top.ent.x0' (unbound) @:0"}},
		// The bound entry's own values: its check's, as before.
		{"the bound entry's bad value, as before", lit, "b 99999\nn 5\n",
			[]string{"E top.ent.e1 v Field 'v' value is out of range in item 0 @Default_Input:1"}},
	})
}

// #773 with a list of two keys: a segment per key, literal or variable.
func TestYANGLiteralEntryTwoKeys773(t *testing.T) {
	bound := func(path, body string) string {
		return "<group name=\"top.two.1.x\" yang=\"le:top/two\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"" + path + "\">\n" + body + "\n</group>"
	}
	runLE(t, []klCase{
		{"beside: valid", bound("top.two.2.y", "n {{ v | to_int }} {{ m }}"), "b 5 a\nn 5 b\n", nil},
		{"beside: a bad value", bound("top.two.2.y", "n {{ v | to_int }} {{ m }}"), "b 5 a\nn 99999 b\n",
			[]string{"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.y'" + leAt + ", saved by group 'top.two.2.y' (unbound) @Default_Input:2"}},
		{"beside, the same first key: a bad value", bound("top.two.1.y", "n {{ v | to_int }} {{ m }}"), "b 5 a\nn 99999 b\n",
			[]string{"E top.two.1.x v Field 'v' value is out of range; at 'top.two.1.y'" + leAt + ", saved by group 'top.two.1.y' (unbound) @Default_Input:2"}},
		{"beside: a missing mandatory leaf", bound("top.two.2.y", "n {{ v | to_int }}"), "b 5 a\nn 5\n",
			[]string{"E top.two.1.x m Required field 'm' is missing; at 'top.two.2.y'" + leAt + ", saved by group 'top.two.2.y' (unbound) @:0"}},
		{"beside: a bad first key", bound("top.two.300.y", "n {{ v | to_int }} {{ m }}"), "b 5 a\nn 5 b\n",
			[]string{"E top.two.1.x a Field 'a' value is out of range; at 'top.two.300.y'" + leAt + ", saved by group 'top.two.300.y' (unbound) @:0"}},
		{"beside: a bad second key", bound("top.two.2.9y", "n {{ v | to_int }} {{ m }}"), "b 5 a\nn 5 b\n",
			[]string{"E top.two.1.x c Field 'c' value \"9y\" does not match pattern '[a-z].*'; at 'top.two.2.9y'" + leAt + ", saved by group 'top.two.2.9y' (unbound) @:0"}},
		{"beside, variables: a bad value", bound("top.two.{{ p }}.{{ q }}", "n {{ p }} {{ q }} {{ v | to_int }} {{ m }}"), "b 5 a\nn 2 y 99999 b\n",
			[]string{"E top.two.1.x v Field 'v' value is out of range; at 'top.two.2.y'" + leAt + ", saved by group 'top.two.{{ p }}.{{ q }}' (unbound) @Default_Input:2"}},
		{"beside, variables: a bad key", bound("top.two.{{ p }}.{{ q }}", "n {{ p }} {{ q }} {{ v | to_int }} {{ m }}"), "b 5 a\nn 2 9y 5 b\n",
			[]string{"E top.two.1.x c Field 'c' value \"9y\" does not match pattern '[a-z].*'; at 'top.two.2.9y'" + leAt + ", saved by group 'top.two.{{ p }}.{{ q }}' (unbound) @Default_Input:2"}},
		{"beside, variables: valid", bound("top.two.{{ p }}.{{ q }}", "n {{ p }} {{ q }} {{ v | to_int }} {{ m }}"), "b 5 a\nn 2 y 5 b\n", nil},
		{"beside, a key leaf disagreeing", bound("top.two.2.y", "n {{ a | to_int }} {{ m }}"), "b 5 a\nn 3 b\n",
			[]string{"E top.two.1.x a List key 'a' is '3', but the path segment '2' keys this entry in the output; at 'top.two.2.y'" + leAt + ", saved by group 'top.two.2.y' (unbound) @Default_Input:2"}},

		{"above: valid", leAbove("two", "top.two.1.x", "n {{ v | to_int }} {{ m }}"), "n 5 a\n q 3\n", nil},
		{"above: a bad value", leAbove("two", "top.two.1.x", "n {{ v | to_int }} {{ m }}"), "n 99999 a\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.two.1.x'" + leAt + ", saved by group 'top.two.1.x' (unbound) @Default_Input:1"}},
		{"above: a missing mandatory leaf", leAbove("two", "top.two.1.x", "n {{ v | to_int }}"), "n 5\n q 3\n",
			[]string{"E cfg[0] m Required field 'm' is missing; at 'top.two.1.x'" + leAt + ", saved by group 'top.two.1.x' (unbound) @:0"}},
		{"above, variables: a bad value", leAbove("two", "top.two.{{ a }}.{{ c }}", "n {{ a }} {{ c }} {{ v | to_int }} {{ m }}"), "n 1 x 99999 z\n q 3\n",
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.two.1.x'" + leAt + ", saved by group 'top.two.{{ a }}.{{ c }}' (unbound) @Default_Input:1"}},
		{"above, variables: valid", leAbove("two", "top.two.{{ a }}.{{ c }}", "n {{ a }} {{ c }} {{ v | to_int }} {{ m }}"), "n 1 x 5 z\n q 3\n", nil},
	})
}

// per_input and per_template results: the entry is judged in the output
// that holds it, the finding naming that input.
func TestYANGLiteralEntryPerInputPerTemplate773(t *testing.T) {
	perTpl := func(tpl string) string { return "<template results=\"per_template\">\n" + tpl + "\n</template>" }
	lit := leBeside("top.ent.e1", "top.ent.e0", "n {{ v | to_int }}")
	above := leAbove("ent", "top.ent.e0", "n {{ name }} v {{ v | to_int }}")
	runLE(t, []klCase{
		{"per_input, beside: valid", lit, gottp.Inputs{"i1": "b 5\n", "i2": "n 5\n"}, nil},
		{"per_input, beside: a bad value", lit, gottp.Inputs{"i1": "b 5\n", "i2": "b 6\nn 99999\n"},
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0' in the output of input 'i2', saved by group 'top.ent.e0' (unbound) @i2:2"}},
		{"per_input, above: a bad value", above, gottp.Inputs{"i1": "n e0 v 5\n q 3\n", "i2": "n e0 v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0' in the output of input 'i2', saved by group 'top.ent.e0' (unbound) @i2:1"}},
		{"per_input, above: valid", above, gottp.Inputs{"i1": "n e0 v 5\n q 3\n", "i2": "n e0 v 6\n q 3\n"}, nil},
		{"per_template, beside: valid", perTpl(lit), gottp.Inputs{"i1": "b 5\n", "i2": "n 5\n"}, nil},
		{"per_template, beside: a bad value", perTpl(lit), gottp.Inputs{"i1": "b 5\n", "i2": "n 99999\n"},
			[]string{"E top.ent.e1 v Field 'v' value is out of range; at 'top.ent.e0' in the output, saved by group 'top.ent.e0' (unbound) @i2:1"}},
		{"per_template, above: a bad value", perTpl(above), gottp.Inputs{"i1": "n e0 v 99999\n q 3\n"},
			[]string{"E cfg[0] v Field 'v' value is out of range; at 'top.ent.e0' in the output, saved by group 'top.ent.e0' (unbound) @i1:1"}},
		{"per_template, above: valid", perTpl(above), gottp.Inputs{"i1": "n e0 v 5\n q 3\n"}, nil},
	})
}

// Judging the entries stays linear: N entries beside a bound one and N
// entries above a bound child, against the same template unbound.
func TestYANGLiteralEntryScalesLinearly773(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const tpl = "<group name=\"top.ent.e1\"%s>\nb {{ v | to_int }}\n</group>\n<group name=\"top.ent.{{ x }}\">\nn {{ x }} v {{ v | to_int }}\n<group name=\"cfg\"%s>\n q {{ q | to_int }}\n</group>\n</group>"
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, " yang=\"le:top/ent\"", " yang=\"le:top/ent/cfg\""))
	if err != nil {
		t.Fatal(err)
	}
	unbound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"le": leMod}}}
	best := func(ct *gottp.CompiledTemplate, in gottp.Inputs, runs int, check func(*gottp.ParseResult)) time.Duration {
		b := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := gcThenNow()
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
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		sb.WriteString("b 1\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "n e%d v 99999\n q 3\n", i+2)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		with := best(bound, in, runs, func(res *gottp.ParseResult) {
			n := 0
			for _, vr := range res.ValidationResults {
				for _, e := range vr.Errors {
					if strings.Contains(e.Message, "value is out of range") {
						n++
					}
				}
			}
			if n < rows {
				t.Fatalf("want at least %d range findings (each v), got %d", rows, n)
			}
		})
		without := best(unbound, in, runs, nil)
		if with <= without {
			return time.Microsecond
		}
		return with - without
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v added; %d rows: %v added; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("literal entry judging scaling regressed: %dx more entries cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d entries took %v more, more than %v", largeRows, large, maxLarge)
	}
}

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
			start := gcThenNow()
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
			start := gcThenNow()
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
