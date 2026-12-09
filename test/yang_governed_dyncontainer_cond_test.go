package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #749 review: a sibling is judged with its dict as the context its
// schema's conditions read (when, must), and a keyed map an unbound path
// made at a list is that list's entries keyed by its key leaf, whatever
// the segment's variable is called, or a literal.
const wqMod = `module wq { yang-version 1.1; namespace "urn:wq"; prefix wq;
  container sys { config false;
    leaf name { type string; }
    leaf mode { type string; }
    container lim { leaf b { type int16; } }
    container wide { when "../mode = 'w'"; leaf c { type string; } }
    container mw { must "../name = 'r1'"; leaf d { type string; } }
    leaf hn { when "../mode = 'w'"; type string; }
    container dp { leaf e { must "../../name = 'r1'"; type string; } }
    list intf { key name; leaf name { type string; } leaf mtu { type uint16; }
      container stats { leaf in { type uint32; } }
      list sub { key id; leaf id { type uint8; } leaf v { type int16; } } }
    list mk { key "a c"; leaf a { type uint8; } leaf c { type string; } leaf x { type int16; } }
    list kn { key id; leaf id { type string; } leaf v { type int16; } } } }`

const waMod = `module wa { yang-version 1.1; namespace "urn:wa"; prefix wa;
  import wq { prefix wq; }
  augment "/wq:sys" { when "wq:mode = 'w'"; container ax { leaf x { type string; } } leaf al { type string; } } }`

func TestYANGGovernedDynamicContainerSiblingContext(t *testing.T) {
	mods := map[string]string{"wq": wqMod, "wa": waMod}
	const lim = "<group name=\"{{ k }}\" yang=\"wq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n"
	sysOf := func(body string) string {
		return "<group name=\"sys\">\nhostname {{ name }}\nmode {{ mode }}\n" + lim + body + "</group>"
	}
	const head = "hostname r1\nmode w\nblk lim 5\n"
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		// F1: conditions read the sibling's dict.
		{"when on a container: valid", sysOf("<group name=\"wide\">\nwc {{ c }}\n</group>\n"), head + "wc x\n", nil},
		{"when on a container: false", sysOf("<group name=\"wide\">\nwc {{ c }}\n</group>\n"), "hostname r1\nmode v\nblk lim 5\nwc x\n", []string{"is false"}},
		{"must on a container: valid", sysOf("<group name=\"mw\">\nmd {{ d }}\n</group>\n"), head + "md x\n", nil},
		{"must on a container: false", sysOf("<group name=\"mw\">\nmd {{ d }}\n</group>\n"), "hostname r2\nmode w\nblk lim 5\nmd x\n", []string{"must"}},
		{"a deeper must: valid", sysOf("<group name=\"dp\">\nde {{ e }}\n</group>\n"), head + "de x\n", nil},
		{"when on a leaf: valid", sysOf("<group name=\"_\">\nhn {{ hn }}\n</group>\n"), head + "hn x\n", nil},
		{"an augment's container: valid", sysOf("<group name=\"ax\">\nax {{ x }}\n</group>\n"), head + "ax x\n", nil},
		{"an augment's leaf: valid", sysOf("<group name=\"_\">\nal {{ al }}\n</group>\n"), head + "al x\n", nil},
		{"when, a '**' path: valid", sysOf("<group name=\"wide**\">\nwc {{ c }}\n</group>\n"), head + "wc x\n", nil},
		{"when, a later top group: valid", sysOf("") + "\n<group name=\"sys.wide\">\nwc {{ c }}\n</group>", head + "wc x\n", nil},

		// F2: a keyed map an unbound path made.
		{"a keyed sibling, its variable another name: valid", sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if e0 mtu 1500\n", nil},
		{"a keyed sibling, its variable another name: a bad value", sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if e0 mtu 99999\n",
			[]string{"E {{ k }}[0] mtu Field 'mtu' value is out of range"}},
		{"a literal keyed sibling: valid", sysOf("<group name=\"intf.e0\">\nif mtu {{ mtu | to_int }}\n</group>\n"), head + "if mtu 1500\n", nil},
		{"a literal keyed sibling: a bad value", sysOf("<group name=\"intf.e0\">\nif mtu {{ mtu | to_int }}\n</group>\n"), head + "if mtu 99999\n",
			[]string{"E {{ k }}[0] mtu Field 'mtu' value is out of range"}},
		{"a literal keyed sibling holding another key", sysOf("<group name=\"intf.e0\">\nif name {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if name e1 mtu 99999\n",
			[]string{"E {{ k }}[0] mtu Field 'mtu' value is out of range", "List key 'name' is 'e1', but the path segment 'e0' keys this entry"}},
		{"a keyed sibling, its variable another name, holding another key", sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} name {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if e0 name e1 mtu 99999\n",
			[]string{"E {{ k }}[0] mtu Field 'mtu' value is out of range", "List key 'name' is 'e1', but the path segment 'e0' keys this entry"}},
		{"a keyed sibling, its variable another name, holding its key: valid", sysOf("<group name=\"intf.{{ nm }}\">\nif {{ nm }} name {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if e0 name e0 mtu 1500\n", nil},
		{"a literal keyed sibling holding its key: valid", sysOf("<group name=\"intf.e0\">\nif name {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), head + "if name e0 mtu 1500\n", nil},
		// Review 3, then #768: a multi-key list's map is read one level
		// per key, as the bound group's own map is: no false finding, and
		// a wrong key or value there is reported. A literal key named like
		// a child of the list is the entry's key: the path puts a key
		// segment there.
		{"a multi-key sibling, literal keys: valid", sysOf("<group name=\"mk.1.x\">\nm {{ x | to_int }}\n</group>\n"), head + "m 5\n", nil},
		{"a multi-key sibling, literal keys: a bad value", sysOf("<group name=\"mk.1.x\">\nm {{ x | to_int }}\n</group>\n"), head + "m 99999\n",
			[]string{"E {{ k }}[0] x Field 'x' value is out of range in item 0; at 'sys.mk.1.x' in the output of input 'Default_Input', saved by group 'mk.1.x' (unbound) @Default_Input:4"}},
		{"a multi-key sibling, variable keys: valid", sysOf("<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p }} {{ q }} {{ x | to_int }}\n</group>\n"), head + "m 1 z 5\n", nil},
		{"a multi-key sibling, variable keys: a bad key", sysOf("<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p }} {{ q }} {{ x | to_int }}\n</group>\n"), head + "m 999 z 5\n",
			[]string{"E {{ k }}[0] a Field 'a' value is out of range in item 0; at 'sys.mk.999.z' in the output of input 'Default_Input', saved by group 'mk.{{ p }}.{{ q }}' (unbound) @Default_Input:4"}},
		{"a multi-key sibling, variable keys: a bad value", sysOf("<group name=\"mk.{{ p }}.{{ q }}\">\nm {{ p }} {{ q }} {{ x | to_int }}\n</group>\n"), head + "m 1 z 99999\n",
			[]string{"E {{ k }}[0] x Field 'x' value is out of range in item 0; at 'sys.mk.1.z' in the output of input 'Default_Input', saved by group 'mk.{{ p }}.{{ q }}' (unbound) @Default_Input:4"}},
		{"a literal key named like a leaf: valid", sysOf("<group name=\"kn.v\">\nk {{ v | to_int }}\n</group>\n"), head + "k 5\n", nil},
		{"a literal key named like the key leaf: valid", sysOf("<group name=\"kn.id\">\nk {{ v | to_int }}\n</group>\n"), head + "k 5\n", nil},
		{"a literal key named like a leaf: a bad value", sysOf("<group name=\"kn.v\">\nk {{ v | to_int }}\n</group>\n"), head + "k 99999\n",
			[]string{"E {{ k }}[0] v Field 'v' value is out of range"}},
		{"a nested keyed sibling: valid", "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\">\ninterface {{ name }}\n<group name=\"{{ kind }}\" yang=\"wq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n<group name=\"sub.{{ x }}\">\n sub {{ x }} v {{ v | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n counters stats 4\n sub 3 v 7\n", nil},
		{"a nested keyed sibling: a bad value", "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\">\ninterface {{ name }}\n<group name=\"{{ kind }}\" yang=\"wq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n<group name=\"sub.{{ x }}\">\n sub {{ x }} v {{ v | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n counters stats 4\n sub 3 v 99999\n",
			[]string{"E {{ kind }}[0] v Field 'v' value is out of range"}},
		{"a nested keyed sibling: a bad key", "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\">\ninterface {{ name }}\n<group name=\"{{ kind }}\" yang=\"wq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n<group name=\"sub.{{ x }}\">\n sub {{ x }} v {{ v | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n counters stats 4\n sub 999 v 7\n",
			[]string{"E {{ kind }}[0] id Field 'id' value is out of range"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, one(tc.in), mods)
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

// #749 review 2: judging a dict's sibling keys stays linear in their
// number: one dict with N keys beside the dynamic group's.
func TestYANGGovernedDynamicContainerManySiblings(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate("<group name=\"sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"wq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n<group name=\"{{ x }}\">\nother {{ x }} {{ v }}\n</group>\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 4000
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"wq": wqMod, "wa": waMod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		sb.WriteString("hostname r1\nblk lim 5\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "other x%d v\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
			if i == 0 && rows == smallRows {
				n := 0
				for _, vr := range res.ValidationResults {
					n += len(vr.Warnings)
				}
				if n != rows {
					t.Fatalf("want %d findings (each key not defined), got %d", rows, n)
				}
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d keys: %v; %d keys: %v; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("sibling keys scaling regressed: %dx more keys cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d keys took %v, more than %v", largeRows, large, maxLarge)
	}
}
