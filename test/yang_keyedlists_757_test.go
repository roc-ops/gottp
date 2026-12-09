package test

import (
	"fmt"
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
