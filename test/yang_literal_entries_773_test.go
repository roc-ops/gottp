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
