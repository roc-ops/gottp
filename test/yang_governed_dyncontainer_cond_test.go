package test

import (
	"strings"
	"testing"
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
      list sub { key id; leaf id { type uint8; } leaf v { type int16; } } } } }`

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
