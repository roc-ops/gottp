package test

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #757, #758, #759, #766, #767, #768: gate 2 reads a keyed list's map one
// way in every check (a bound group's own map, a bound parent's record,
// the check of a dict's siblings): from the paths that saved there, a
// segment after the list's name being its key whatever the variable is
// called, one level per key in the order of the key statement; and a key
// leaf an entry holds is compared with its segment as values of the key
// leaf's type, a disagreement reported at the line that captured the key
// leaf.

const klMod = `module kl { yang-version 1.1; namespace "urn:kl"; prefix kl;
  container system { config false;
    leaf name { type string; }
    container limits {
      leaf b { type int16; }
      list lim { key id; max-elements 3; leaf id { type uint8; } leaf v { type int16; } }
      list two { key "a c"; max-elements 3; leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } } leaf v { type int16; } }
    }
  }
  container sys { config false;
    leaf name { type string; }
    list intf { key name; leaf name { type string { pattern 'e[0-9]+'; } } leaf mtu { type int16; }
      container stats { leaf in { type uint16; } } }
    container lim { leaf b { type int16; } }
    list mk { key "a c"; leaf a { type uint8; } leaf c { type string; } leaf v { type int16; } }
    list dec { key k; leaf k { type decimal64 { fraction-digits 2; } } leaf v { type int16; } }
    list idr { key k; leaf k { type identityref { base kind; } } leaf v { type int16; } }
    list three { key "p q r"; leaf p { type uint8; } leaf q { type uint8; } leaf r { type string; } leaf v { type int16; } }
    list free { key name; leaf name { type string; } leaf mtu { type int16; } }
    list un { key k; leaf k { type union { type decimal64 { fraction-digits 2; } type string { pattern '[a-z]+'; } } } leaf v { type int16; } }
  }
  identity kind; identity foo { base kind; } identity bar { base kind; }
  container top { config false; leaf name { type string; }
    list ent { key name; leaf name { type string; } leaf v { type int16; }
      container cfg { leaf q { type int16; } } } }
}`

// klCase is a template, its input (a string for Default_Input, or
// gottp.Inputs), and the findings it wants: each a part of exactly one
// finding, and no other finding (nil: valid output, no finding).
type klCase struct {
	name, tpl string
	in        interface{}
	want      []string
}

func runKL(t *testing.T, cases []klCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, ok := tc.in.(gottp.Inputs)
			if !ok {
				in = one(tc.in.(string))
			}
			got := govFindingsIn(t, tc.tpl, in, map[string]string{"kl": klMod})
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

// limitsOf is a bound limits group holding an unbound child at path.
func limitsOf(path, body string) string {
	return "<group name=\"system.limits\" yang=\"kl:system/limits\">\nb {{ b | to_int }}\n<group name=\"" + path + "\">\n" + body + "\n</group>\n</group>"
}

// #757: a two-key path under a bound parent is read as the list's
// entries, one level per key, whatever the variables are called.
func TestYANGKeyedListTwoKeysUnderBoundParent(t *testing.T) {
	const body = "t {{ a | to_int }} {{ c }} v {{ v | to_int }}"
	runKL(t, []klCase{
		{"the issue: valid", limitsOf("two.{{ a }}.{{ c }}", body), "b 1\nt 1 x v 5\nt 2 y v 6\n", nil},
		{"renamed variables: valid", limitsOf("two.{{ p }}.{{ q }}", "t {{ p | to_int }} {{ q }} v {{ v | to_int }}"), "b 1\nt 1 x v 5\nt 2 y v 6\n", nil},
		{"literal second key: valid", limitsOf("two.{{ p }}.q", "t {{ p | to_int }} v {{ v | to_int }}"), "b 1\nt 1 v 5\nt 2 v 6\n", nil},
		{"literal keys: valid", limitsOf("two.5.q", "t {{ v | to_int }}"), "b 1\nt 5\n", nil},
		{"'**': valid", limitsOf("two.{{ a }}.{{ c }}**", body), "b 1\nt 1 x v 5\nt 1 x v 6\n", nil},
		{"a key leaf held too, agreeing: valid", limitsOf("two.{{ p }}.{{ c }}", "t {{ p }} {{ c }} a {{ a | to_int }}"), "b 1\nt 01 x a 1\n", nil},

		{"a bad first key", limitsOf("two.{{ p }}.{{ q }}", "t {{ p | to_int }} {{ q }} v {{ v | to_int }}"), "b 1\nt 300 x v 5\n",
			[]string{"E system.limits a Field 'a' value is out of range"}},
		{"a bad second key", limitsOf("two.{{ a }}.{{ c }}", body), "b 1\nt 1 9x v 5\n",
			[]string{"E system.limits c Field 'c' value \"9x\" does not match pattern"}},
		{"a bad literal key", limitsOf("two.500.q", "t {{ v | to_int }}"), "b 1\nt 5\n",
			[]string{"E system.limits a Field 'a' value is out of range in item 0 @:0"}},
		{"a bad value", limitsOf("two.{{ a }}.{{ c }}", body), "b 1\nt 1 x v 99999\n",
			[]string{"E system.limits v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"too many entries", limitsOf("two.{{ a }}.{{ c }}", body), "b 1\nt 1 x v 5\nt 1 y v 5\nt 2 x v 5\nt 2 y v 5\n",
			[]string{"Field 'two' has 4 entries, more than max-elements 3"}},
		{"a repeated key pair", limitsOf("two.{{ p }}.{{ c }}", "t {{ p }} {{ c }} v {{ v | to_int }}"), "b 1\nt 01 x v 5\nt 1 x v 6\n",
			[]string{"entry '1.x' repeats entry '01.x', a=1, c=\"x\""}},
		{"a key leaf held too, disagreeing", limitsOf("two.{{ p }}.{{ c }}", "t {{ p }} {{ c }} a {{ a | to_int }}"), "b 1\nt 1 x a 2\n",
			[]string{"E system.limits a List key 'a' is '2', but the path segment '1' keys this entry in the output @Default_Input:2"}},
	})
}

// #758: a key leaf the record captures that disagrees with the path's
// key is reported whatever the path variable is called, at the line that
// captured the key leaf.
func TestYANGKeyedListHeldKeyAnyVariableName(t *testing.T) {
	lim := func(seg string) string {
		return "<group name=\"system.limits.lim.{{ " + seg + "\" yang=\"kl:system/limits/lim\">\nt {{ v | to_int }} id {{ id | to_int }}\n</group>"
	}
	two := "<group name=\"system.limits.two.{{ v }}.{{ c }}\" yang=\"kl:system/limits/two\">\nt {{ v | to_int }} {{ c }} a {{ a | to_int }}\n</group>"
	renamed := "<group name=\"system.limits.lim.{{ x }}\" yang=\"kl:system/limits/lim\">\nt {{ x }} id {{ id | to_int }}\n</group>"
	runKL(t, []klCase{
		{"named like a leaf", lim("v }}"), "t 1 id 2\n",
			[]string{"E system.limits.lim.{{ v }} id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:1"}},
		{"named like a leaf, '**'", lim("v }}**"), "t 1 id 2\n",
			[]string{"E system.limits.lim.{{ v }}** id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:1"}},
		{"named like a leaf, two keys", two, "t 1 x a 2\n",
			[]string{"E system.limits.two.{{ v }}.{{ c }} a List key 'a' is '2', but the path segment '1' keys this entry in the output @Default_Input:1"}},
		{"named like no leaf", renamed, "t 1 id 2\n",
			[]string{"E system.limits.lim.{{ x }} id List key 'id' is '2', but the path segment '1' keys this entry in the output @Default_Input:1"}},
		{"a key that fails the leaf, at the variable's line", renamed, "t 300 id 2\n",
			[]string{"E system.limits.lim.{{ x }} id Field 'id' value is out of range in item 0 @Default_Input:1"}},

		{"named like a leaf, agreeing: valid", lim("v }}"), "t 1 id 1\n", nil},
		{"named like a leaf, '**', agreeing: valid", lim("v }}**"), "t 1 id 1\n", nil},
		{"named like a leaf, two keys, agreeing: valid", two, "t 1 x a 1\n", nil},
		{"named like no leaf, the same uint8: valid", renamed, "t 01 id 1\n", nil},
	})
}

// #759: an entry keyed "02" holding id 2 is the same uint8 key: the map
// is read, and the list's count and repeated keys are judged.
func TestYANGKeyedListKeyComparedAsItsType(t *testing.T) {
	tpl := "<group name=\"system.limits.lim.{{ id }}\" yang=\"kl:system/limits/lim\">\nid {{ id | to_int }}\n</group>\n<group name=\"h\">\nhost {{ name }}\n<group name=\"/system.limits.lim.{{ x }}\">\n  idx {{ x }} id {{ id | to_int }}\n</group>\n</group>"
	two := "<group name=\"system.limits.two.{{ a }}.{{ c }}\" yang=\"kl:system/limits/two\">\nt {{ a | to_int }} {{ c }}\n</group>\n<group name=\"h\">\nhost {{ name }}\n<group name=\"/system.limits.two.{{ x }}.{{ c }}\">\n  idx {{ x }} {{ c }} a {{ a | to_int }}\n</group>\n</group>"
	runKL(t, []klCase{
		{"the issue: too many entries", tpl, "id 1\nid 3\nid 4\nhost 1\n  idx 02 id 2\n",
			[]string{"E system.limits.lim.{{ id }} lim Field 'lim' has 4 entries, more than max-elements 3 @:0"}},
		{"a repeated key", tpl, "id 1\nid 3\nhost 1\n  idx 03 id 3\n",
			[]string{"List 'lim' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '3' repeats entry '03', id=3)"}},
		{"'02' holding 2: valid", tpl, "id 1\nid 3\nhost 1\n  idx 02 id 2\n", nil},
		{"'02' holding 3: reported", tpl, "id 1\nhost 1\n  idx 02 id 3\n",
			[]string{"List key 'id' is '3', but the path segment '02' keys this entry in the output"}},
		{"two keys: too many entries", two, "t 1 x\nt 1 y\nt 3 x\nhost 1\n  idx 02 z a 2\n",
			[]string{"Field 'two' has 4 entries, more than max-elements 3"}},
		{"two keys, '02' holding 2: valid", two, "t 1 x\nt 1 y\nhost 1\n  idx 02 z a 2\n", nil},
	})
}

// sysOf is a bound sys group holding body.
func sysOf(body string) string {
	return "<group name=\"sys\" yang=\"kl:sys\">\nhostname {{ name }}\n" + body + "</group>"
}

// #766: under a bound parent, the segment after a one-key list's name is
// its key whatever the variable is called.
func TestYANGKeyedListRenamedVariableUnderBoundParent(t *testing.T) {
	nm := sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} mtu {{ mtu | to_int }}\n</group>\n")
	held := sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} name {{ name }} mtu {{ mtu | to_int }}\n</group>\n")
	runKL(t, []klCase{
		{"the issue: valid", nm, "hostname r1\nif e0 mtu 1500\n", nil},
		{"two entries: valid", nm, "hostname r1\nif e0 mtu 1500\nif e1 mtu 1400\n", nil},
		{"holding its key: valid", held, "hostname r1\nif e0 name e0 mtu 1500\n", nil},
		{"a bad key", nm, "hostname r1\nif x0 mtu 1500\n",
			[]string{"E sys name Field 'name' value \"x0\" does not match pattern"}},
		{"a bad value", nm, "hostname r1\nif e0 mtu 99999\n",
			[]string{"E sys mtu Field 'mtu' value is out of range in item 0 @Default_Input:2"}},
		{"holding another key", held, "hostname r1\nif e0 name e1 mtu 1500\n",
			[]string{"E sys name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output @Default_Input:2"}},
	})
}

// #767: (1) an entry a group stored at the list node, whose children's
// paths name the list's nodes, is one entry, not a keyed map; (2) a key
// leaf an unbound parent holds is compared with its literal or variable
// segment, which a bound child's path places at that list's key.
func TestYANGKeyedListEntryOrMap(t *testing.T) {
	intf := sysOf("<group name=\"intf\">\nintf\n<group name=\"stats\">\n in {{ in | to_int }}\n</group>\n<group name=\"bogus\">\n q {{ q }}\n</group>\n</group>\n")
	intfOK := sysOf("<group name=\"intf\">\nintf {{ name }}\n<group name=\"stats\">\n in {{ in | to_int }}\n</group>\n</group>\n")
	child := func(path, body string) string {
		return "<group name=\"" + path + "\">\n" + body + "\n<group name=\"cfg\" yang=\"kl:top/ent/cfg\">\n q {{ q | to_int }}\n</group>\n</group>"
	}
	lit := child("top.ent.e0", "n {{ name }} v {{ v | to_int }}")
	dyn := child("top.ent.{{ x }}", "n {{ x }} {{ name }} v {{ v | to_int }}")
	runKL(t, []klCase{
		{"one entry, its children's paths: its own findings only", intf, "hostname r1\nintf\n in 4\n q z\n",
			[]string{"W sys bogus Field 'bogus' not defined", "W sys name List key 'name' is missing"}},
		{"one entry: a bad value", intf, "hostname r1\nintf\n in -4\n q z\n",
			[]string{"W sys bogus Field 'bogus' not defined", "W sys name List key 'name' is missing", "E sys in Field 'in' value is out of range"}},
		{"one entry: valid", intfOK, "hostname r1\nintf e0\n in 4\n", nil},

		{"a literal segment under an unbound parent", lit, "n e1 v 5\n q 3\n",
			[]string{"E cfg[0] name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0' in the output of input 'Default_Input', saved by group 'top.ent.e0' (unbound) @Default_Input:1"}},
		{"a variable segment under an unbound parent", dyn, "n e0 e1 v 5\n q 3\n",
			[]string{"E cfg[0] name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output; at 'top.ent.e0' in the output of input 'Default_Input', saved by group 'top.ent.{{ x }}' (unbound) @Default_Input:1"}},
		{"a literal segment under an unbound parent: valid", lit, "n e0 v 5\n q 3\n", nil},
		{"a variable segment under an unbound parent: valid", dyn, "n e0 e0 v 5\n q 3\n", nil},
		// Under a bound parent, as before: its check compares them.
		{"a literal segment under a bound parent", "<group name=\"top\" yang=\"kl:top\">\nhost {{ name }}\n<group name=\"ent.e0\">\nn {{ name }} v {{ v | to_int }}\n</group>\n</group>", "host r1\nn e1 v 5\n",
			[]string{"E top name List key 'name' is 'e1', but the path segment 'e0' keys this entry in the output @Default_Input:2"}},
	})
}

// #768: a multi-key list's map beside a dynamic key bound to a container
// is read one level per key, its keys and values judged.
func TestYANGKeyedListMultiKeySibling(t *testing.T) {
	sib := func(body string) string {
		return "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"kl:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n" + body + "</group>"
	}
	vars := sib("<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p | to_int }} z {{ q }} v {{ v | to_int }}\n</group>\n")
	held := sib("<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p }} z {{ q }} a {{ a | to_int }}\n</group>\n")
	lits := sib("<group name=\"mk.1.x\">\nm {{ v | to_int }}\n</group>\n")
	runKL(t, []klCase{
		{"the issue: a bad key", vars, "hostname r1\nblk lim 5\nm 999 z 5 v 1\n",
			[]string{"E {{ k }}[0] a Field 'a' value is out of range in item 0; at 'sys.mk.999.5' in the output of input 'Default_Input', saved by group 'mk.{{ p }}.{{ q }}' (unbound) @Default_Input:3"}},
		{"a bad value", vars, "hostname r1\nblk lim 5\nm 9 z 5 v 99999\n",
			[]string{"E {{ k }}[0] v Field 'v' value is out of range in item 0; at 'sys.mk.9.5' in the output of input 'Default_Input', saved by group 'mk.{{ p }}.{{ q }}' (unbound) @Default_Input:3"}},
		{"a key leaf held too, disagreeing", held, "hostname r1\nblk lim 5\nm 1 z 5 a 2\n",
			[]string{"List key 'a' is '2', but the path segment '1' keys this entry in the output"}},
		{"literal keys: a bad value", lits, "hostname r1\nblk lim 5\nm 99999\n",
			[]string{"E {{ k }}[0] v Field 'v' value is out of range in item 0; at 'sys.mk.1.x'"}},
		{"valid", vars, "hostname r1\nblk lim 5\nm 9 z 5 v 1\nm 9 z 6 v 1\n", nil},
		{"a key leaf held too, agreeing: valid", held, "hostname r1\nblk lim 5\nm 01 z 5 a 1\n", nil},
		{"literal keys: valid", lits, "hostname r1\nblk lim 5\nm 5\n", nil},
	})
}

// per_input and per_template results: each shape read the same way, the
// findings naming the input that holds the value.
func TestYANGKeyedListPerInputPerTemplate(t *testing.T) {
	const body = "t {{ a | to_int }} {{ c }} v {{ v | to_int }}"
	bound := limitsOf("two.{{ p }}.{{ q }}", "t {{ p | to_int }} {{ q }} v {{ v | to_int }}")
	nm := sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} mtu {{ mtu | to_int }}\n</group>\n")
	// The inputs share one result: the parent merges ("**") into one
	// instance of its container.
	perTpl := func(tpl string) string {
		tpl = strings.Replace(strings.Replace(tpl, "name=\"system.limits\"", "name=\"system.limits**\"", 1), "name=\"sys\"", "name=\"sys**\"", 1)
		return "<template results=\"per_template\">\n" + tpl + "\n</template>"
	}
	runKL(t, []klCase{
		{"per_input, two keys: valid", limitsOf("two.{{ a }}.{{ c }}", body), gottp.Inputs{"i1": "b 1\nt 1 x v 5\n", "i2": "b 2\nt 2 y v 6\n"}, nil},
		{"per_input, two keys: a bad value", bound, gottp.Inputs{"i1": "b 1\nt 1 x v 5\n", "i2": "b 2\nt 2 y v 99999\n"},
			[]string{"E system.limits v Field 'v' value is out of range in item 0 @i2:2"}},
		{"per_input, renamed: valid", nm, gottp.Inputs{"i1": "hostname r1\nif e0 mtu 1500\n", "i2": "hostname r2\nif e1 mtu 1400\n"}, nil},
		{"per_template, two keys: valid", perTpl(limitsOf("two.{{ a }}.{{ c }}", body)), gottp.Inputs{"i1": "b 1\nt 1 x v 5\n", "i2": "b 2\nt 2 y v 6\n"}, nil},
		{"per_template, two keys: a bad key", perTpl(bound), gottp.Inputs{"i1": "b 1\nt 1 x v 5\n", "i2": "b 2\nt 300 y v 6\n"},
			[]string{"E system.limits** a Field 'a' value is out of range"}},
		{"per_template, renamed: valid", perTpl(nm), gottp.Inputs{"i1": "hostname r1\nif e0 mtu 1500\n", "i2": "hostname r2\nif e1 mtu 1400\n"}, nil},
		{"per_template, renamed: a bad value", perTpl(nm), gottp.Inputs{"i1": "hostname r1\nif e0 mtu 1500\n", "i2": "hostname r2\nif e1 mtu 99999\n"},
			[]string{"E sys** mtu Field 'mtu' value is out of range in item 1 @i2:2"}},
	})
}

// Reading the keyed maps stays linear: N two-key entries under a bound
// parent, and N renamed one-key entries, against the same template
// unbound.
func TestYANGKeyedListScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const tpl = "<group name=\"system.limits\"%s>\nb {{ b | to_int }}\n<group name=\"two.{{ p }}.{{ q }}\">\nt {{ p | to_int }} {{ q }} v {{ v | to_int }}\n</group>\n</group>\n<group name=\"sys\"%s>\nhostname {{ name }}\n<group name=\"intf.{{ nm }}\">\nif {{ nm }} mtu {{ mtu | to_int }}\n</group>\n</group>"
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, " yang=\"kl:system/limits\"", " yang=\"kl:sys\""))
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
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"kl": klMod}}}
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
		sb.WriteString("b 1\nhostname r1\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "t %d x%d v 99999\nif e%d mtu 99999\n", i%200, i, i)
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
			if n < 2*rows {
				t.Fatalf("want at least %d range findings (each v and mtu), got %d", 2*rows, n)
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
		t.Errorf("keyed list reading scaling regressed: %dx more entries cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d entries took %v more, more than %v", largeRows, large, maxLarge)
	}
}

// PR #772 review: F1, entries that disagree with their key repeat by
// their key; F2, decimal64 and identityref keys compared as values; F3,
// a literal segment naming a leaf of the list is a key; lines for keys a
// multi-key path's variables captured.
func TestYANGKeyedListReview(t *testing.T) {
	f1 := "<group name=\"system.limits.lim.{{ id }}\" yang=\"kl:system/limits/lim\">\nid {{ id | to_int }}\n</group>\n<group name=\"h\">\nhost {{ name }}\n<group name=\"/system.limits.lim.{{ x }}\">\n  idx {{ x }} id {{ id | to_int }}\n</group>\n</group>"
	dec := "<group name=\"sys.dec.{{ x }}\" yang=\"kl:sys/dec\">\nd {{ x }} k {{ k }}\n</group>"
	idr := "<group name=\"sys.idr.{{ x }}\" yang=\"kl:sys/idr\">\nd {{ x }} k {{ k }}\n</group>"
	un := "<group name=\"sys.un.{{ x }}\" yang=\"kl:sys/un\">\nd {{ x }} k {{ k }}\n</group>"
	free := sysOf("<group name=\"free\">\nfree\n<group name=\"mtu\">\n mtu {{ mtu | to_int }}\n</group>\n</group>\n")
	three := sysOf("<group name=\"three.{{ p }}.{{ q }}.{{ r }}\">\nt {{ p | to_int }} {{ q | to_int }} {{ r }}\n</group>\n")
	sib := "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"kl:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p | to_int }} z {{ q }} v {{ v | to_int }}\n</group>\n</group>"
	nit := "<group name=\"system.limits.lim.{{ x }}\" yang=\"kl:system/limits/lim\">\nt {{ x }} id {{ id }}\n</group>"
	runKL(t, []klCase{
		{"F1: a disagreeing entry repeats by its key, not its value", f1, "id 5\nhost 1\n  idx 02 id 5\n",
			[]string{"List key 'id' is '5', but the path segment '02' keys this entry in the output"}},
		{"F1: a disagreeing entry whose key repeats is a repeat", f1, "id 2\nhost 1\n  idx 02 id 5\n",
			[]string{"List key 'id' is '5', but the path segment '02' keys this entry in the output", "entry '2' repeats entry '02'"}},
		{"F2: decimal64 1.5 holding 1.50: valid", dec, "d 1.5 k 1.50\n", nil},
		{"F2: decimal64 1.5 holding 1.25", dec, "d 1.5 k 1.25\n",
			[]string{"List key 'k' is '1.25', but the path segment '1.5' keys this entry in the output @Default_Input:1"}},
		{"F2: identityref foo holding kl:foo: valid", idr, "d foo k kl:foo\n", nil},
		{"F2: identityref foo holding kl:bar", idr, "d foo k kl:bar\n",
			[]string{"List key 'k' is 'kl:bar', but the path segment 'foo' keys this entry in the output @Default_Input:1"}},
		{"union: decimal64 1.5 holding 1.50: valid", un, "d 1.5 k 1.50\n", nil},
		{"union: decimal64 1.5 holding 1.25", un, "d 1.5 k 1.25\n",
			[]string{"List key 'k' is '1.25', but the path segment '1.5' keys this entry in the output @Default_Input:1"}},
		{"union: decimal64 1.5 holding a string", un, "d 1.5 k abc\n",
			[]string{"List key 'k' is 'abc', but the path segment '1.5' keys this entry in the output @Default_Input:1"}},
		{"union: string abc holding abd", un, "d abc k abd\n",
			[]string{"List key 'k' is 'abd', but the path segment 'abc' keys this entry in the output @Default_Input:1"}},
		{"union: string abc holding abc: valid", un, "d abc k abc\n", nil},
		{"F3: a literal segment naming a leaf of the list is a key: valid", free, "hostname r1\nfree\n mtu 5\n", nil},
		{"F3: a literal segment naming a leaf: a bad value", free, "hostname r1\nfree\n mtu 99999\n",
			[]string{"E sys mtu Field 'mtu' value is out of range in item 0 @Default_Input:3"}},
		{"a three-key path under a bound parent: valid", three, "hostname r1\nt 1 3 x\n", nil},
		{"a bad middle key of a three-key path, at its line", three, "hostname r1\nt 1 300 x\n",
			[]string{"E sys q Field 'q' value is out of range in item 0 @Default_Input:2"}},
		{"a bad first key of a three-key path, at its line", three, "hostname r1\nt 300 3 x\n",
			[]string{"E sys p Field 'p' value is out of range in item 0 @Default_Input:2"}},
		{"a bad middle key of a three-key sibling, at its line", strings.Replace(sib, "<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p | to_int }} z {{ q }} v {{ v | to_int }}", "<group name=\"three.{{ p }}.{{ q }}.{{ r }}\">\nt {{ p | to_int }} {{ q | to_int }} {{ r }}", 1), "hostname r1\nblk lim 5\nt 1 300 x\n",
			[]string{"E {{ k }}[0] q Field 'q' value is out of range in item 0; at 'sys.three.1.300.x' in the output of input 'Default_Input', saved by group 'three.{{ p }}.{{ q }}.{{ r }}' (unbound) @Default_Input:3"}},
		{"a bad first key of a multi-key sibling, at its line", sib, "hostname r1\nblk lim 5\nm 999 z 5 v 1\n",
			[]string{"E {{ k }}[0] a Field 'a' value is out of range in item 0; at 'sys.mk.999.5' in the output of input 'Default_Input', saved by group 'mk.{{ p }}.{{ q }}' (unbound) @Default_Input:3"}},
		{"a disagreeing key leaf a '**' merge wrote, at its line", "<group name=\"system.limits\" yang=\"kl:system/limits\">\nb {{ b | to_int }}\n<group name=\"lim.{{ id }}**\">\n  port {{ id | to_int }} v {{ v | to_int }}\n</group>\n<group name=\"lim.3**\">\n  idx {{ id | to_int }}\n</group>\n</group>", "b 1\n  port 3 v 5\n  idx 7\n",
			[]string{"E system.limits id List key 'id' is '7', but the path segment '3' keys this entry in the output @Default_Input:3"}},
		{"nit: a bad key and a bad held key leaf, one finding at the line", nit, "t 300 id 400\n",
			[]string{"E system.limits.lim.{{ x }} id Field 'id' has invalid type string in item 0, expected uint8 @Default_Input:1", "E system.limits.lim.{{ x }} id Field 'id' value is out of range in item 0 @Default_Input:1"}},
	})
}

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
	arr1 := arrayFinding("system", "mport", "1", "mport.1*", " in item 0", 2)
	arr2 := arrayFinding("pair", "two", "1.x", "two.1.x*", " in item 0", 2)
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
		{"a variable key: valid", dyn, "host r1\n b 1 5 x\n", []string{arrayFinding("system", "mport", "1", "mport.{{ id }}*", " in item 0", 2)}},
		{"a variable key: a bad value", dyn, "host r1\n b 1 99999 x\n", []string{arrayFinding("system", "mport", "1", "mport.{{ id }}*", " in item 0", 2),
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"a variable key: a bad key", dyn, "host r1\n b 250 5 x\n", []string{arrayFinding("system", "mport", "250", "mport.{{ id }}*", " in item 0", 2),
			"E system id Field 'id' value is out of range in item 0 @Default_Input:2"}},
		// A top unbound group below the bound system.
		{"top: valid", top, "host r1\nb 5 x\n", []string{arrayFinding("system", "mport", "1", "system.mport.1*", "", 2)}},
		{"top: a bad value", top, "host r1\nb 99999 x\n", []string{arrayFinding("system", "mport", "1", "system.mport.1*", "", 2),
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
	arr1 := arrayFinding("system", "mport", "1", "mport.1*", " in item 0", 2)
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
		{"two keys, one disagrees: the repeat at no line", twoHeld, "host r1\n b 1 x 5\n b 2 y 5\n", []string{arrayFinding("pair", "two", "1.x", "two.1.x*", " in item 0", 2),
			"E pair a List key 'a' is '2', but the path segment '1' keys this entry in the output @Default_Input:3",
			"E pair c List key 'c' is 'y', but the path segment 'x' keys this entry in the output @Default_Input:3",
			"W pair two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\" in item 0); YANG requires them to differ; saved by group 'two.1.x*' (unbound) @:0"}},
		{"three records: the saver named", one, "host r1\n b 5 x\n b 6 y\n b 7 z\n", []string{arr1, rep("2", "id=1", "mport.1*", ":0")}},
		{"a variable key: a bad key at its line", dynN, "host r1\n b 250 5 x\n", []string{arrayFinding("system", "mport", "250", "mport.{{ n }}*", " in item 0", 2),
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
	upArr := arrayFinding("system", "mport", "{{ n | upper }}", "mport.{{ n | upper }}*", " in item 0", 2)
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
	arr := arrayFinding("system", "mport", "1", "mport.1*", " in item 0", 2)
	arrN := arrayFinding("system", "mport", "1", "mport.{{ n }}*", " in item 0", 2)
	badR := "E system r Field 'r' value is out of range in item 0 @Default_Input:3"
	badS := "E system s Field 's' value is out of range in item 0 @Default_Input:3"
	noQs := "E system q Required field 'mport/sub/q' is missing in item 0 @:0"
	subArr := func(k, g string, ln int) string {
		return arrayFinding("system", "sub", k, g, " in item 0", ln)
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
// '_' above it without '*' reads the same (control). P2's entry names its
// saver, as P1's does (#827 item 15).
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
		{"P2: valid", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 3 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*.sub.{{ x }}' (unbound) @:0"}},
		{"P2: a bad nested value", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 3 a 99999\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*.sub.{{ x }}' (unbound) @:0", "E system r Field 'r' value is out of range in item 0 @Default_Input:2"}},
		{"P2: a bad nested key", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+full), "host r1\ns 1 250 a 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*.sub.{{ x }}' (unbound) @:0", "E system s Field 's' value is out of range in item 0 @Default_Input:2"}},
		{"P2: a nested mandatory leaf missing", single("system.mport.{{ n }}*.sub.{{ x }}", "{{ n }} "+noQ), "host r1\ns 1 3 1\n", []string{"E system m Required field 'mport/m' is missing in item 0 @:0", "E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*.sub.{{ x }}' (unbound) @:0", "E system q Required field 'mport/sub/q' is missing in item 0 @:0"}},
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
		{"nested", nested, "host r1\n b 5 x\n", []string{arrayFinding("system", "mport", "300", "mport.300*", " in item 0", 2), idOut}},
		{"nested, two records: the key once", nested, "host r1\n b 5 x\n b 6 y\n", []string{arrayFinding("system", "mport", "300", "mport.300*", " in item 0", 2), idOut,
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '300' repeats entry '300', id=300 in item 0); YANG requires them to differ; saved by group 'mport.300*' (unbound) @:0"}},
		{"nested: a good key", strings.ReplaceAll(nested, "300", "3"), "host r1\n b 5 x\n", []string{arrayFinding("system", "mport", "3", "mport.3*", " in item 0", 2)}},
		{"top", top, "host r1\nb 5 x\n", []string{arrayFinding("system", "mport", "300", "system.mport.300*", "", 2), idOut}},
		{"top: a good key", strings.ReplaceAll(top, "300", "3"), "host r1\nb 5 x\n", []string{arrayFinding("system", "mport", "3", "system.mport.3*", "", 2)}},
		{"two keys", two, "host r1\n b 5\n", []string{arrayFinding("pair", "two", "1.9", "two.1.9*", " in item 0", 2), cPat}},
		{"two keys, two groups: the key once", twoTwice, "host r1\n b 5\n c 6\n", []string{arrayFinding("pair", "two", "1.9", "two.1.9*", " in item 0", 2), cPat,
			"W pair two List 'two' has 1 entry that repeats the key (a c) of an earlier entry of the same list (first: entry '1.9' repeats entry '1.9', a=1, c=\"9\" in item 0); YANG requires them to differ; saved by group 'two.1.9*' (unbound) @:0"}},
		// Beside a bound system.mport.{{ id }}: #805 reported it already;
		// that finding stays, and the bound system's check says it too.
		{"beside a bound list group", beside, "host r1\nb 5 x\nd 1 5 x\n", []string{
			arrayFinding("system", "mport", "300", "system.mport.300*", "", 2),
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
		{"'*'", star, "host r1\nb 99999 x\n", []string{arrayFinding("system", "mport", "1", "system._.mport.1*", "", 2),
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
			start := gcThenNow()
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

// c827Mod has a keyed list with unique, min/max and a mandatory leaf
// (system/mport), a two-key list (pair/two), and lists of the same name
// in other containers (twin/mport, twin2/two, alike/port, twins/mport
// keyed by a string, twr/mport keyed by 0..10) for groups bound beside
// them.
const c827Mod = `module c8 { yang-version 1.1; namespace "urn:c8"; prefix c8;
  container system { leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; unique v;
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
  container twin2 { list two { key "k w"; leaf k { type uint8; } leaf w { type string; } leaf u { type string; } } }
  container alike { list port { key id; leaf id { type uint8; } leaf v { type int16; }
      leaf m { type string; } } }
  container twins { list mport { key k; leaf k { type string; } leaf w { type string; } } }
  container twr { list mport { key k; leaf k { type uint8 { range "0..10"; } } leaf w { type string; } } }
}`

const (
	s827 = "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n"
	p827 = "<group name=\"pair\" yang=\"c8:pair\">\nhost {{ name }}\n</group>\n"
	t827 = "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n"
)

// TestYANGGate2Leftovers827 covers the gate 2 leftovers of #824 (#827).
// Rows are named for the issue's items:
//   - 1–4: a group bound to another list (a twin) at a list's path
//     doesn't hide the list's other entries from its checks, in any
//     group order, with the container bound at system or system._ and
//     literal, '*' or dynamic keys beside it. Each entry is checked by
//     both lists' schemas, so each list's true faults are found and
//     neither list gets a false finding from reading the map as one
//     entry. Since #871 that holds too with two lists other than the
//     own one bound there (item 3's third list, and the r4 rows), and
//     for a twin with a literal key below a bound container; the "871"
//     rows add #871's items (a literal beside a bound "**" path too).
//   - 6: a key followed by '*' before the last key places the entry,
//     bound or unbound.
//   - 5, 8: a '_' path key is warned once, by the group that wrote it.
//   - 7: a dynamic list under a dynamic container key is the list's own.
//   - 10: unique and key repeats are counted across array entries.
//   - 11: a dynamic bound star group's records repeat its key.
//   - 12: a repeat warning sits on the first repeat.
//   - 15: an unbound dynamic group's entry finding names its saver.
//   - 16: counts and array entries of an unbound dynamic group.
//
// Not covered here: item 13 (the line of a `**` merge's held-key
// finding) and item 14 (duplicates, accepted).
//
// Since #832 a list of records at one key of a bound path gets the keys
// that path gives put back, so the false "List key 'k' is missing" that
// rows with a twin writing beside a literal at one key had is gone.
func TestYANGGate2Leftovers827(t *testing.T) {
	run827(t, []klCase{
		{"1 multikey twin valid", p827 + "<group name=\"pair.two.{{ k }}.{{ w }}\" yang=\"c8:twin2/two\">\nd {{ k | to_int }} {{ w }} {{ u }}\n</group>", "host r1\nd 1 x a\nd 2 y b\n", []string{
			"W pair u Field 'u' not defined in YANG schema @Default_Input:2",
			"W pair u Field 'u' not defined in YANG schema @Default_Input:3",
		}},
		{"1 multikey twin 4", p827 + "<group name=\"pair.two.{{ k }}.{{ w }}\" yang=\"c8:twin2/two\">\nd {{ k | to_int }} {{ w }} {{ u }}\n</group>", "host r1\nd 1 x a\nd 2 y b\nd 3 y b\nd 4 y b\n", []string{
			"E pair two Field 'two' has 4 entries, more than max-elements 3 @:0",
			"W pair u Field 'u' not defined in YANG schema @Default_Input:2",
			"W pair u Field 'u' not defined in YANG schema @Default_Input:3",
			"W pair u Field 'u' not defined in YANG schema @Default_Input:4",
			"W pair u Field 'u' not defined in YANG schema @Default_Input:5",
		}},
		{"1 S_ tTL lit", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ tTL lit uniq", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ tTL star rep", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S_ tTL star uniq", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S_ LTt lit", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ LTt lit uniq", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ LTt star rep", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S_ LTt star uniq", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S_ Tt lit", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ Tt lit uniq", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ Tt star rep", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S_ Tt star uniq", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S_ noTwin lit", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
		}},
		{"1 S_ noTwin lit uniq", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S_ noTwin star rep", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
		}},
		{"1 S_ noTwin star uniq", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S_ dyn", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nu 1 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"1 S_ dyn bad", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nu 1 5 x\nu 2 5 y\nu 3 99999 z\nu 4 6 w\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 4 @:0",
			"E system._ mport Field 'mport' has 5 entries, more than max-elements 3 @:0",
			"E system._ v Field 'v' value is out of range in item 2 @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:6",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.4' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:5",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.4' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:5",
		}},
		{"1 S tTL lit", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S tTL lit uniq", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S tTL star rep", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S tTL star uniq", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S LTt lit", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S LTt lit uniq", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S LTt star rep", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system[0].mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S LTt star uniq", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S Tt lit", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S Tt lit uniq", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S Tt star rep", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system[1].mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:4",
		}},
		{"1 S Tt star uniq", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S noTwin lit", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\nt 7 q\n", nil},
		{"1 S noTwin lit uniq", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2' (unbound) @Default_Input:3",
		}},
		{"1 S noTwin star rep", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nb 6 y\nc 7 z\nt 7 q\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @:0",
		}},
		{"1 S noTwin star uniq", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 5 y\nt 7 q\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.2*' (unbound) @Default_Input:3",
		}},
		{"1 S dyn", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nu 1 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"1 S dyn bad", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nu 1 5 x\nu 2 5 y\nu 3 99999 z\nu 4 6 w\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 4 @:0",
			"E system mport Field 'mport' has 5 entries, more than max-elements 3 @:0",
			"E system v Field 'v' value is out of range in item 2 @Default_Input:4",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:6",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.4' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:5",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.4' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:5",
		}},
		{"2 star twin", s827 + "<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nt 1 a\nt 2 b\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object @Default_Input:3",
			"E system.mport.{{ k }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
		}},
		{"2 star twin 4", s827 + "<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nt 1 a\nt 2 b\nt 3 b\nt 4 b\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system m Required field 'mport/m' is missing in item 3 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object @Default_Input:3",
			"E system mport Field 'mport' entry '3' has an array, expected an object @Default_Input:4",
			"E system mport Field 'mport' entry '4' has an array, expected an object @Default_Input:5",
			"E system.mport.{{ k }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:3",
			"E system.mport.{{ k }}* mport Field 'mport' entry '3' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ k }}* mport Field 'mport' entry '4' has an array, expected an object @Default_Input:5",
			"W system w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
		}},
		{"2c own star 4", s827 + "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 x\nb 3 7 x\nb 4 8 x\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ id }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:3",
			"E system.mport.{{ id }}* mport Field 'mport' entry '3' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ id }}* mport Field 'mport' entry '4' has an array, expected an object @Default_Input:5",
		}},
		{"2d unbound star 4", s827 + "<group name=\"system.mport.{{ n }}*\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 x\nb 3 7 x\nb 4 8 x\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' entry '3' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' entry '4' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:5",
		}},
		{"2e own star alone 4", "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "b 1 5 x\nb 2 6 x\nb 3 7 x\nb 4 8 x\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:1",
			"E system.mport.{{ id }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ id }}* mport Field 'mport' entry '3' has an array, expected an object @Default_Input:3",
			"E system.mport.{{ id }}* mport Field 'mport' entry '4' has an array, expected an object @Default_Input:4",
		}},
		// Item 3, a third group bound to a third list (alike/port) at
		// system.mport beside the twin: system's check reads the map by
		// its own key (#871), so each entry is checked; an entry of two
		// other lists can't be told apart and keeps its warning.
		{"3 three", s827 + t827 + "<group name=\"system.mport.{{ id }}\" yang=\"c8:alike/port\">\nd {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nt 1 a\nd 2 5 x\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }}  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.2' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ id }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"3 three 4", s827 + t827 + "<group name=\"system.mport.{{ id }}\" yang=\"c8:alike/port\">\nd {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nt 1 a\nt 2 a\nd 3 5 x\nd 4 6 x\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }}  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.2' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.3' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ id }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.4' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ id }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:alike/port' (the node of group 'system.mport.{{ id }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"4 unbound beside twin", s827 + t827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "b 1 5 x\nb 2 6 x\nt 3 q\n", []string{
			"E system m Required field 'mport/m' is missing; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @:0",
			"W system w Field 'w' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:1",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:1",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
		}},
		{"4 unbound beside twin host", s827 + t827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 x\nt 3 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"4 unbound first", "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>\n" + s827 + t827, "b 1 5 x\nb 2 6 x\nt 3 q\n", []string{
			"E system m Required field 'mport/m' is missing; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @:0",
			"W system w Field 'w' not defined in YANG schema; at 'system.mport.3' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:1",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:1",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
		}},
		{"4 nested", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.{{ n }}\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>\n" + t827, "host r1\n b 1 5 x\n b 2 6 x\nt 3 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"4 nested twin first", t827 + strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.{{ n }}\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>\n", "host r1\n b 1 5 x\n b 2 6 x\nt 3 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"4 twin first host", t827 + s827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 x\nt 3 q\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"5 _ after list", s827 + "<group name=\"system.mport._.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport._.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\n", []string{
			"W system _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system.mport._.1', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @:0",
		}},
		{"5 _ both", s827 + "<group name=\"system._.mport._.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._.mport._.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\n", []string{
			"W system _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._.mport._.1', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @:0",
		}},
		{"6 star first key", p827 + "<group name=\"pair.two.{{ a }}*.{{ c }}\">\nb {{ a }} {{ c }} {{ v | to_int }}\n</group>", "host r1\nb 1 x 5\nb 2 y 6\n", []string{
			"E pair two Field 'two' entry '1' has an array, expected an object; saved by group 'pair.two.{{ a }}*.{{ c }}' (unbound) @:0",
			"E pair two Field 'two' entry '2' has an array, expected an object; saved by group 'pair.two.{{ a }}*.{{ c }}' (unbound) @:0",
		}},
		{"6 bound star first key", "<group name=\"pair\" yang=\"c8:pair\">\nhost {{ name }}\n</group>\n<group name=\"pair.two.{{ a }}*.{{ c }}\" yang=\"c8:pair/two\">\nb {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>", "host r1\nb 1 x 5\nb 2 y 6\n", []string{
			"E pair.two.{{ a }}*.{{ c }} two Field 'two' entry '1' has an array, expected an object @:0",
			"E pair.two.{{ a }}*.{{ c }} two Field 'two' entry '2' has an array, expected an object @:0",
		}},
		{"6 bound star first key one", "<group name=\"pair\" yang=\"c8:pair\">\nhost {{ name }}\n</group>\n<group name=\"pair.two.{{ a }}*.{{ c }}\" yang=\"c8:pair/two\">\nb {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>", "host r1\nb 1 x 5\nb 1 y 6\n", []string{
			"E pair.two.{{ a }}*.{{ c }} two Field 'two' entry '1' has an array, expected an object @:0",
		}},
		{"6 bound star first key alone", "<group name=\"pair.two.{{ a }}*.{{ c }}\" yang=\"c8:pair/two\">\nb {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>", "b 1 x 5\nb 2 y 6\n", []string{
			"E pair.two.{{ a }}*.{{ c }} two Field 'two' entry '1' has an array, expected an object @:0",
			"E pair.two.{{ a }}*.{{ c }} two Field 'two' entry '2' has an array, expected an object @:0",
		}},
		{"7 top c mport", "<group name=\"top.{{ c }}\" yang=\"c8:system\">\nhost {{ c }} {{ name }}\n</group>\n<group name=\"top.{{ c }}.mport.{{ n }}\">\nb {{ c }} {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host s1 r1\nb s1 1 5 x\nb s1 2 6 y\n", nil},
		{"7 top c bad", "<group name=\"top.{{ c }}\" yang=\"c8:system\">\nhost {{ c }} {{ name }}\n</group>\n<group name=\"top.{{ c }}.mport.{{ n }}\">\nb {{ c }} {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"top.{{ c }}.mport.{{ n }}\">\nz {{ c }} {{ n }} {{ v | to_int }}\n</group>", "host s1 r1\nb s1 1 5 x\nb s1 2 6 y\nb s1 3 6 y\nz s1 4 99999\nb s2 1 5 x\n", []string{
			"E top.{{ c }} m Required field 'mport/m' is missing in item 3 @:0",
			"E top.{{ c }} mport Field 'mport' has 4 entries, more than max-elements 3 @:0",
			"E top.{{ c }} v Field 'v' value is out of range in item 3 @Default_Input:5",
			"W top.{{ c }} mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '3' repeats entry '2', v=6); YANG requires them to differ; saved by group 'top.{{ c }}.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"7 top c mport bad", "<group name=\"top.{{ c }}\" yang=\"c8:system\">\nhost {{ c }} {{ name }}\n</group>\n<group name=\"top.{{ c }}.mport.{{ n }}\">\nb {{ c }} {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host s1 r1\nb s1 1 5 x\nb s1 2 5 y\nb s1 3 6 z\nb s1 4 7 w\n", []string{
			"E top.{{ c }} mport Field 'mport' has 4 entries, more than max-elements 3 @:0",
			"W top.{{ c }} mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'top.{{ c }}.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		// A dynamic key and a literal key in the same map: the container
		// reads it by its own key whichever saves first, with the twin or
		// without (#827 review 2).
		{"9 S SULT lit", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S SLUT lit", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S TLUS lit", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system[0].mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S UTSL lit", "<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
		}},
		{"9 S LUS noTwin lit", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
		}},
		{"9 S ULS noTwin lit", "<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @:0",
		}},
		{"9 S_ SULT lit", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ SLUT lit", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ TLUS lit", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ UTSL lit", "<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ LUS noTwin lit", "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
		}},
		{"9 S_ ULS noTwin lit", "<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @:0",
		}},
		{"9 S SULT star", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S SLUT star", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S TLUS star", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system[0].mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S UTSL star", "<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[1].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
		}},
		{"9 S LUS noTwin star", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
		}},
		{"9 S ULS noTwin star", "<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @:0",
		}},
		{"9 S_ SULT star", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S_ SLUT star", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S_ TLUS star", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S_ UTSL star", "<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @:0",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S_ LUS noTwin star", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
		}},
		{"9 S_ ULS noTwin star", "<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\n", []string{
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @:0",
		}},
		{"9 S SULT valid", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"9 S SULT star valid", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
		}},
		{"9 S_ SULT valid", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"9 S_ SULT star valid", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
		}},
		// Review 3: the twin saves an entry too (+t, +t1), whichever of the
		// literal, dynamic and twin groups saves first; two-key twins; a
		// nested list below the map beside a twin (#827).
		{"9 S_ TLUS star +t", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 5 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1*' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S_ TLUS star +t1", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 1 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object @Default_Input:5",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:5",
			"W system._ mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:4",
		}},
		{"9 S SLUT lit +t", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 5 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S SLUT lit +t1", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 1 q\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ SLUT lit +t", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 5 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }}  1 of 2 entries of list 'mport' in the output repeat the key (k) of an earlier entry (first: entry 1 repeats entry 0, k=1); YANG requires them to differ; at 'system.mport.1' in the output of input 'Default_Input' @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"9 S_ SLUT lit +t1", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>", "host r1\nb 5 x\nu 1 7 z\nu 2 6 y\nt 1 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:5",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:4",
		}},
		{"r3 S_ L1*/S/T/U* d1", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n", "host r2\nb 5 x\nu 2 6 y\nt 5 x\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
		}},
		{"r3 S_ L1*/S/T*/U* d1", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}*\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n", "host r2\nb 5 x\nu 2 6 y\nt 5 x\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system._ mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"E system._ mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ k }}* mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}* m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }}* m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
		}},
		{"r3 S_ S/U/T*/L1 d1", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r2\nb 5 x\nu 2 6 y\nt 5 x\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"E system._ mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ k }}* mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}* m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }}* m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"r3 2192 twin array", "<group name=\"system.mport.{{ n }}\">\np0x {{ n }} {{ v | to_int }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\np1x {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\np2x {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\np3x {{ v | to_int }} {{ m }}\n</group>", "p1x r2\np0x 4 99999 x\np2x 4 5 y\np3x 5 x\np2x 2 5 y\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 1 @:0",
			"E system._ m Required field 'mport/m' is missing in item 1 @:0",
			"E system._ mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"E system._ v Field 'v' has invalid type string in item 1, expected int16 @Default_Input:4",
			"E system.mport.{{ k }}* mport Field 'mport' entry '5' has an array, expected an object @Default_Input:4",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '5' repeats entry '5', id=5); YANG requires them to differ @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}* m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:4",
			"W system.mport.{{ k }}* mport List 'mport' has 1 entry that repeats the key (k) of an earlier entry of the same list (first: entry '5' repeats entry '5', k=5); YANG requires them to differ @Default_Input:4",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}* v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:4",
		}},
		{"r3 pair P_ PU*/PT*/PL/S twd", "<group name=\"pair.two.{{ a }}.{{ c }}*\">\nu {{ a }} {{ c }} {{ v | to_int }}\n</group>\n<group name=\"pair.two.{{ k }}.{{ w }}*\" yang=\"c8:twin2/two\">\nt {{ k | to_int }} {{ w }} {{ u }}\n</group>\n<group name=\"pair.two.1.{{ c }}\">\nb {{ c }} {{ v | to_int }}\n</group>\n<group name=\"pair._\" yang=\"c8:pair\">\nhost {{ name }}\n</group>\n", "host r2\nu 1 x 6\nb x 5\nt 1 x q\n", []string{
			"E pair._ two Field 'two' entry '1.x' has an array, expected an object @Default_Input:2",
			"E pair.two.{{ k }}.{{ w }}* two Field 'two' entry '1.x' has an array, expected an object @Default_Input:2",
			"W pair._ two List 'two' has 2 entries that repeat the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\"); YANG requires them to differ @:0",
			"W pair._ u Field 'u' not defined in YANG schema @Default_Input:4",
			"W pair.two.{{ k }}.{{ w }}* two List 'two' has 2 entries that repeat the key (k w) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', k=1, w=\"x\"); YANG requires them to differ @Default_Input:4",
			"W pair.two.{{ k }}.{{ w }}* v Field 'v' not defined in YANG schema @Default_Input:2",
			"W pair.two.{{ k }}.{{ w }}* v Field 'v' not defined in YANG schema @Default_Input:3",
		}},
		{"r3 pair P_ PU/PT/PL/S twd", "<group name=\"pair.two.{{ a }}.{{ c }}\">\nu {{ a }} {{ c }} {{ v | to_int }}\n</group>\n<group name=\"pair.two.{{ k }}.{{ w }}\" yang=\"c8:twin2/two\">\nt {{ k | to_int }} {{ w }} {{ u }}\n</group>\n<group name=\"pair.two.1.{{ c }}\">\nb {{ c }} {{ v | to_int }}\n</group>\n<group name=\"pair._\" yang=\"c8:pair\">\nhost {{ name }}\n</group>\n", "host r2\nu 1 x 6\nb x 5\nt 1 x q\n", []string{
			"E pair._ two Field 'two' entry '1.x' has an array, expected an object @Default_Input:2",
			"E pair.two.{{ k }}.{{ w }} two Field 'two' entry '1.x' has an array, expected an object @Default_Input:2",
			"W pair._ two List 'two' has 2 entries that repeat the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\"); YANG requires them to differ @:0",
			"W pair._ u Field 'u' not defined in YANG schema @Default_Input:4",
			"W pair.two.{{ k }}.{{ w }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W pair.two.{{ k }}.{{ w }} v Field 'v' not defined in YANG schema @Default_Input:3",
		}},
		{"r3 S L1*/T/U/S d1", "<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n", "host r2\nb 5 x\nu 2 6 y\nt 5 x\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1*' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system[0].mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"r3 nest S_ M/NL/NS/S/T", "<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1.sub.2\">\nl {{ q }}\n</group>\n<group name=\"system.mport.{{ n }}.sub.{{ x }}\">\ns {{ n }} {{ x }} {{ q }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r2\nu 1 5 x\nu 2 6 y\ns 1 3 a\nl b\n", []string{
			"W system.mport.{{ k }}  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ n }}' (unbound), is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or a path through it of group 'system.mport.1.sub.2' (unbound); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"r3 nest S_ NL/M/NS/S/T dup", "<group name=\"system.mport.1.sub.2\">\nl {{ q }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}.sub.{{ x }}\">\ns {{ n }} {{ x }} {{ q }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r2\nu 1 5 x\nu 2 6 y\ns 1 2 a\nl b\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1.sub.2' (unbound) @:0",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.1.sub.2' (unbound) @Default_Input:2",
			"W system.mport.{{ k }}  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 2 entries there, saved by group 'system.mport.{{ n }}' (unbound), are: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or a path through it of group 'system.mport.1.sub.2' (unbound); bind the group that saved them, or give it a path of its own @:0",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** SULT +t", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** SULT +t1", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 1 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** SLUT +t", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** SLUT +t1", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 1 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** STUL +t", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 7 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 2 @:0",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.1' in the output of input 'Default_Input', saved by group 'system.mport.1' (unbound) @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		{"r3 S_ ** STUL +t1", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ n }}**\">\nu {{ n }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r1\nb 5 x\nu 2 6 y\nt 1 q\n", []string{
			"E system._ m Required field 'mport/m' is missing in item 0 @:0",
			"E system._ mport Field 'mport' entry '1' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ k }} mport Field 'mport' entry '1' has an array, expected an object @Default_Input:4",
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
			"W system._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @:0",
			"W system._ w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} m Field 'm' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema @Default_Input:2",
			"W system.mport.{{ k }} v Field 'v' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ n }}**' (unbound) @Default_Input:3",
		}},
		// r4: twins bound to two lists at one path, or a twin with a
		// literal key under a bound container. Since #871 the container
		// reads the map by its own key: the first and last rows' false
		// one-entry findings are gone and their true arr findings found.
		{"r4 S** 1* +t +twr (q8 r8)", "<group name=\"system**\" yang=\"c8:system\">\ne {{ name }}\n</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nc {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twr/mport\">\nf {{ k | to_int }} {{ w }}\n</group>", "b 5 y\nc 2 y\ne r1\nf 4 x\n", []string{
			"E system** m Required field 'mport/m' is missing in item 1 @:0",
			"E system** m Required field 'mport/m' is missing in item 2 @:0",
			"E system** mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @Default_Input:1",
			"E system** mport Field 'mport' entry '2' has an array, expected an object @Default_Input:2",
			"E system** mport Field 'mport' entry '4' has an array, expected an object @Default_Input:4",
			"E system.mport.{{ k }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:2",
			"E system.mport.{{ k }}* mport Field 'mport' entry '4' has an array, expected an object @Default_Input:4",
			"W system** w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system** w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}*  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.1*' (unbound), is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}*') or 'c8:twr/mport' (the node of group 'system.mport.{{ k }}*'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"r4 S +t +twins 7* (q9 a2)", "<group name=\"system**\" yang=\"c8:system\">\ne {{ name }}\n</group>\n<group name=\"system.mport.7*\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}*\" yang=\"c8:twin/mport\">\nc {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twins/mport\">\nd {{ k }} {{ w }}\n</group>", "b 5 y\nc 1 y\nd 2 x\ne r1\n", []string{
			"E system** m Required field 'mport/m' is missing in item 0 @:0",
			"E system** m Required field 'mport/m' is missing in item 1 @:0",
			"E system** mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"E system** mport Field 'mport' entry '7' has an array, expected an object; saved by group 'system.mport.7*' (unbound) @Default_Input:1",
			"E system.mport.{{ k }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system** w Field 'w' not defined in YANG schema @Default_Input:2",
			"W system** w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ k }}*  'system.mport.2' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}*') or 'c8:twins/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}*  'system.mport.7' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.7*' (unbound), is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}*') or 'c8:twins/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"r4 S_ no line +t +twins 7 (q14 g1)", "<group name=\"system._\" yang=\"c8:system\">\ne {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nc {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.7\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twins/mport\">\nd {{ k }} {{ w }}\n</group>", "b 5 y\nc 2 x\n", []string{
			"E system._ m Required field 'mport/m' is missing; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @:0",
			"W system._ w Field 'w' not defined in YANG schema; at 'system.mport.2' in the output of input 'Default_Input', saved by group 'system.mport.{{ k }}' @Default_Input:2",
			"W system.mport.{{ k }}  'system.mport.2' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twins/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.7' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.7' (unbound), is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twins/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"r4 P 1.w twin2 P_ 1.c (q11 0,1,4)", "<group name=\"pair.two.1.{{ w }}\" yang=\"c8:twin2/two\">\np0x {{ w }} {{ u }}\n</group>\n<group name=\"pair._\" yang=\"c8:pair\">\np1x {{ name }}\n</group>\n<group name=\"pair.two.1.{{ c }}\">\np4x {{ c }} {{ v | to_int }}\n</group>", "p4x x 6\np1x r2\np0x y 6\n", []string{
			"E pair._ two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1",
			"E pair._ two Field 'two' entry '1.y' has an array, expected an object @Default_Input:3",
			"E pair.two.1.{{ w }} two Field 'two' entry '1.x' has an array, expected an object @Default_Input:1",
			"E pair.two.1.{{ w }} two Field 'two' entry '1.y' has an array, expected an object @Default_Input:3",
			"W pair._ two List 'two' has 2 entries that repeat the key (a c) of an earlier entry of the same list (first: entry '1.x' repeats entry '1.x', a=1, c=\"x\"); YANG requires them to differ @:0",
			"W pair._ u Field 'u' not defined in YANG schema @Default_Input:1",
			"W pair._ u Field 'u' not defined in YANG schema @Default_Input:3",
			"W pair.two.1.{{ w }} v Field 'v' not defined in YANG schema @Default_Input:1",
			"W pair.two.1.{{ w }} v Field 'v' not defined in YANG schema @Default_Input:3",
		}},
		{"r4 S +t +twr x1* (q10 s3)", "<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nf {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twr/mport\">\ng {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.x1*\">\nb {{ v | to_int }} {{ m }}\n</group>", "b 5 y\nf 4 x\ng 3 x\n", []string{
			"E system.mport.{{ k }} mport Field 'mport' entry 'x1' has an array, expected an object; saved by group 'system.mport.x1*' (unbound) @Default_Input:1",
			"W system.mport.{{ k }}  'system.mport.3' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twr/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.4' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twr/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.x1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.x1*' (unbound), is: 'c8:twin/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twr/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		// #871: maps written by more than one group (twins beside the
		// own list, a third list, a literal beside a bound "**" path).
		{"871 B7 S** 1 2 valid", "<group name=\"system**\" yang=\"c8:system\">\ne {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n", "e r1\nb 5 x\nc 6 y\n", nil},
		{"871 B7 S** 1 2 bad v", "<group name=\"system**\" yang=\"c8:system\">\ne {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>\n", "e r1\nb 5 x\nc 99999 y\n", []string{
			"E system** v Field 'v' value is out of range in item 1 @Default_Input:3",
		}},
		{"871 B3 S own +t 1", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ id }}\" yang=\"c8:system/mport\">\no {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r1\no 2 5 x\nt 3 a\nb 6 y\n", []string{
			"E system m Required field 'mport/m' is missing in item 2 @:0",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system.mport.{{ id }}  'system.mport.1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.1' (unbound), is: 'c8:system/mport' (the node of group 'system.mport.{{ id }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ id }}  'system.mport.2' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ id }}', is: 'c8:system/mport' (the node of group 'system.mport.{{ id }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"871 A1 S +twr +t x1*", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twr/mport\">\nf {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.x1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r1\nb 5 y\nt 4 x\nf 3 x\n", []string{
			"E system id Field 'id' has invalid type string in item 2, expected uint8 @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system mport Field 'mport' entry 'x1' has an array, expected an object; saved by group 'system.mport.x1*' (unbound) @Default_Input:2",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}  'system.mport.3' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.4' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.x1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.x1*' (unbound), is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"871 A1 S +twr bad k +t x1*", "<group name=\"system\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twr/mport\">\nf {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.{{ k }}\" yang=\"c8:twin/mport\">\nt {{ k | to_int }} {{ w }}\n</group>\n<group name=\"system.mport.x1*\">\nb {{ v | to_int }} {{ m }}\n</group>\n", "host r1\nb 5 y\nt 4 x\nf 30 x\n", []string{
			"E system id Field 'id' has invalid type string in item 2, expected uint8 @:0",
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system mport Field 'mport' entry 'x1' has an array, expected an object; saved by group 'system.mport.x1*' (unbound) @Default_Input:2",
			"E system.mport.{{ k }} k Field 'k' value is out of range in item 0 @Default_Input:4",
			"W system w Field 'w' not defined in YANG schema @Default_Input:3",
			"W system w Field 'w' not defined in YANG schema @Default_Input:4",
			"W system.mport.{{ k }}  'system.mport.30' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.4' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.{{ k }}', is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
			"W system.mport.{{ k }}  'system.mport.x1' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.mport.x1*' (unbound), is: 'c8:twr/mport' (the node of group 'system.mport.{{ k }}') or 'c8:twin/mport' (the node of group 'system.mport.{{ k }}'); bind the group that saved it, or give it a path of its own @:0",
		}},
		{"8 two bound systems", s827 + "<group name=\"system\" yang=\"c8:system\">\nh2 {{ name }}\n<group name=\"mport.{{ id }}\">\n b {{ id }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\nh2 r1\n b 1 5 x\n b 2 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
		}},
		{"8b sys and sys_ nested", s827 + "<group name=\"system._\" yang=\"c8:system\">\nh2 {{ name }}\n<group name=\"mport.{{ id }}\">\n b {{ id }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\nh2 r1\n b 1 5 x\n b 2 6 y\n", nil},
		{"8c both nested star", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>\n<group name=\"system\" yang=\"c8:system\">\nh2 {{ name }}\n<group name=\"mport.2*\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\nh2 r1\n c 6 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 0; saved by group 'mport.2*' (unbound) @Default_Input:4",
		}},
		{"8d sys star merge", s827 + "<group name=\"system**\" yang=\"c8:system\">\nh2 {{ name }}\n<group name=\"mport.{{ id }}\">\n b {{ id }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\nh2 r1\n b 1 5 x\n b 2 6 y\n", nil},
		{"8e sys and top unbound twice", s827 + "<group name=\"system\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 y\n", nil},
		{"8f sys _ twice", s827 + "<group name=\"system._\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nh2 r1\nb 1 5 x\nb 2 6 y\n", nil},
		{"8g two _ bound", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nh2 r1\nb 1 5 x\nb 2 6 y\n", []string{
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
		}},
		{"8h two star bound", "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nc {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "b 1 5 x\nc 2 6 y\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:1",
			"E system.mport.{{ id }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:2",
		}},
		{"8i two system star", "<group name=\"system*\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system*\" yang=\"c8:system\">\nh2 {{ name }}\n</group>", "host r1\nh2 r2\n", []string{
			"E system*  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system* mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
			"E system* mport Field 'mport' has 0 entries, fewer than min-elements 2 @:0",
		}},
		{"8j two bound sys lit", s827 + "<group name=\"system\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 6 y\n", nil},
		{"8k two bound sys _ lit", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system._\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nh2 r1\nb 5 x\nc 6 y\n", []string{
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
		}},
		{"8l one _ bound", "<group name=\"system._\" yang=\"c8:system\">\nhost {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 y\n", []string{
			"W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @Default_Input:1",
		}},
		{"8m two plain bound dyn", s827 + "<group name=\"system\" yang=\"c8:system\">\nh2 {{ name }}\n</group>\n<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 y\n", nil},
		{"10 unique arrays", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n c 5 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 0; saved by group 'mport.2*' (unbound) @Default_Input:3",
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5 in item 0); YANG requires them to differ; saved by group 'mport.2*' (unbound) @Default_Input:3",
		}},
		{"10 unique objects", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.2\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n c 5 y\n", []string{
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5 in item 0); YANG requires them to differ; saved by group 'mport.2' (unbound) @Default_Input:3",
		}},
		{"10b arrays multi", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n b 5 x\n c 5 y\n c 5 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 0; saved by group 'mport.2*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1 in item 0); YANG requires them to differ @:0",
			"W system mport List 'mport' has 3 entries that repeat the unique (v) of an earlier entry of the same list (first: entry '1' repeats entry '1', v=5 in item 0); YANG requires them to differ @Default_Input:3",
		}},
		{"10c mixed", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.3\">\n d {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n d 5 x\n c 5 y\n", []string{
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 0; saved by group 'mport.2*' (unbound) @Default_Input:4",
			"W system mport List 'mport' has 2 entries that repeat the unique (v) of an earlier entry of the same list (first: entry '3' repeats entry '1', v=5 in item 0); YANG requires them to differ @Default_Input:3",
		}},
		{"10d arrays distinct", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n c 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 0; saved by group 'mport.2*' (unbound) @Default_Input:3",
		}},
		{"10e bound star unique", "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "b 1 5 x\nb 2 5 y\nb 2 5 y\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:1",
			"E system.mport.{{ id }}* mport Field 'mport' entry '2' has an array, expected an object @Default_Input:2",
			"W system.mport.{{ id }}* mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '2' repeats entry '2', id=2); YANG requires them to differ @Default_Input:3",
			"W system.mport.{{ id }}* mport List 'mport' has 2 entries that repeat the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '2', v=5); YANG requires them to differ @Default_Input:3",
		}},
		{"11 bound star alone", "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "b 1 5 x\nb 1 6 y\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:1",
			"W system.mport.{{ id }}* mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @Default_Input:2",
		}},
		{"11 bound star with sys", s827 + "<group name=\"system.mport.{{ id }}*\" yang=\"c8:system/mport\">\nb {{ id | to_int }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 1 6 y\n", []string{
			"E system.mport.{{ id }}* mport Field 'mport' entry '1' has an array, expected an object @Default_Input:2",
			"W system.mport.{{ id }}* mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ @Default_Input:3",
		}},
		{"12 two items repeat", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 5 x\n b 6 y\nhost r2\n b 7 x\n b 8 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 1; saved by group 'mport.1*' (unbound) @Default_Input:5",
			"W system mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1 in item 0); YANG requires them to differ; saved by group 'mport.1*' (unbound) @:0",
		}},
		{"12b two items repeat dyn", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.{{ n }}*\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 1 5 x\n b 1 6 y\nhost r2\n b 2 7 x\n b 2 8 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object in item 1; saved by group 'mport.{{ n }}*' (unbound) @Default_Input:5",
			"W system mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1 in item 0); YANG requires them to differ @Default_Input:3",
		}},
		{"12c two items unique", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.{{ n }}\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 1 5 x\n b 2 5 y\nhost r2\n b 1 7 x\n b 2 7 y\n", []string{
			"E system  Container 'system' is a list of 2 entries in the results at 'system' of input 'Default_Input', where YANG has one instance: bind the list they are entries of, or save one record there @:0",
			"W system mport List 'mport' has 2 entries that repeat the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5 in item 0); YANG requires them to differ; saved by group 'mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"15 unbound dyn saver", s827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 99999 y\n", []string{
			"E system v Field 'v' value is out of range in item 1 @Default_Input:3",
		}},
		{"15b nested dyn", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.{{ n }}\">\n b {{ n }} {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 1 5 x\n b 2 99999 y\n", []string{
			"E system v Field 'v' value is out of range in item 1 @Default_Input:3",
		}},
		{"15c top lit", s827 + "<group name=\"system.mport.1\">\nb {{ v | to_int }} {{ m }}\n</group>\n<group name=\"system.mport.2\">\nc {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 5 x\nc 99999 y\n", []string{
			"E system v Field 'v' value is out of range in item 1 @Default_Input:3",
		}},
		{"15d nested star", strings.TrimSuffix(s827, "</group>\n") + "<group name=\"mport.1*\">\n b {{ v | to_int }} {{ m }}\n</group>\n</group>", "host r1\n b 99999 x\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object in item 0; saved by group 'mport.1*' (unbound) @Default_Input:2",
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2",
		}},
		{"15e top unbound star", s827 + "<group name=\"system.mport.{{ n }}*\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 99999 x\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2",
			"E system v Field 'v' value is out of range in item 0 @Default_Input:2",
		}},
		{"15f top dyn repeat", s827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 5 y\n", []string{
			"W system mport List 'mport' has 1 entry that repeats the unique (v) of an earlier entry of the same list (first: entry '2' repeats entry '1', v=5); YANG requires them to differ; saved by group 'system.mport.{{ n }}' (unbound) @Default_Input:3",
		}},
		{"15g top dyn star repeat", s827 + "<group name=\"system.mport.{{ n }}*\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 1 6 y\n", []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:2",
			"W system mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry '1' repeats entry '1', id=1); YANG requires them to differ; saved by group 'system.mport.{{ n }}*' (unbound) @Default_Input:3",
		}},
		{"16 four entries", s827 + "<group name=\"system.mport.{{ n }}\">\nb {{ n }} {{ v | to_int }} {{ m }}\n</group>", "host r1\nb 1 5 x\nb 2 6 y\nb 3 7 y\nb 4 8 y\n", []string{
			"E system mport Field 'mport' has 4 entries, more than max-elements 3 @:0",
		}},
		{"16 cfg array", s827 + "<group name=\"system.mport.{{ n }}*.cfg\">\nb {{ n }} {{ c }}\n</group>", "host r1\nb 1 x\nb 2 y\n", []string{
			"E system m Required field 'mport/m' is missing in item 0 @:0",
			"E system m Required field 'mport/m' is missing in item 1 @:0",
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.{{ n }}*.cfg' (unbound) @:0",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.{{ n }}*.cfg' (unbound) @:0",
			"W system cfg Field 'cfg' not defined in YANG schema @:0",
			"W system cfg Field 'cfg' not defined in YANG schema @:0",
		}},
	})
}

// run827 wants exactly the findings of each case, in any order: a
// duplicate (one finding per array entry, say) is listed as often as it
// comes.
func run827(t *testing.T, cases []klCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, one(tc.in.(string)), map[string]string{"c8": c827Mod})
			want := append([]string(nil), tc.want...)
			sort.Strings(got)
			sort.Strings(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
		})
	}
}
