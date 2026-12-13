package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #749: the siblings of a dynamic key bound to a container are judged by
// the schema under their parent: a leaf as that leaf, a list entry as
// that list, a leaf-list item as that leaf-list, a container an unbound
// child saved as the node its path resolves to. Only the keys the
// dynamic group itself saved are instances of the bound container.
func TestYANGGovernedDynamicContainerSiblings(t *testing.T) {
	const (
		stats = "<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n"
		lim   = "<group name=\"{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n"
	)
	// The parents are unbound: no other check sees the siblings.
	intfOf := func(intf, body string) string {
		return "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"" + intf + "\">\ninterface {{ name }}\n" + body + stats + "</group>\n</group>"
	}
	sysOf := func(body string) string {
		return "<group name=\"sys\">\nhostname {{ name }}\n" + lim + body + "</group>"
	}
	for _, tc := range []struct {
		name, tpl, in string
		want          []string
	}{
		// Valid output: no finding.
		{"leaf beside it: valid", intfOf("intf.{{ name }}", " mtu {{ mtu | to_int }}\n"), "hostname r1\ninterface e0\n mtu 1500\n counters stats 4\n", nil},
		{"leaf beside it, list entries: valid", intfOf("intf*", " mtu {{ mtu | to_int }}\n"), "hostname r1\ninterface e0\n mtu 1500\n counters stats 4\n", nil},
		{"leaf-list items beside it: valid", intfOf("intf.{{ name }}", "<group name=\"addr*\" itemize=\"addr\">\n addr {{ addr }}\n</group>\n"), "hostname r1\ninterface e0\n addr 192.0.2.1\n addr 192.0.2.2\n counters stats 4\n", nil},
		{"list entries beside it: valid", intfOf("intf.{{ name }}", "<group name=\"sub*\">\n sub {{ id | to_int }}\n</group>\n"), "hostname r1\ninterface e0\n sub 1\n counters stats 4\n", nil},
		{"a container beside it: valid", sysOf("<group name=\"wide\">\nwc {{ c }}\n</group>\n"), "hostname r1\nblk lim 5\nwc hello\n", nil},
		{"a keyed list beside it: valid", sysOf("<group name=\"intf.{{ name }}\">\nif {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), "hostname r1\nblk lim 5\nif e0 mtu 1500\n", nil},
		{"list entries beside it at sys: valid", sysOf("<group name=\"intf*\">\nif {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), "hostname r1\nblk lim 5\nif e0 mtu 1500\n", nil},
		{"a choice's container beside it: valid", sysOf("<group name=\"ch\">\ncv {{ cv }}\n</group>\n"), "hostname r1\nblk lim 5\ncv x\n", nil},
		{"a deeper container beside it: valid", sysOf("<group name=\"inner.deep\">\ndv {{ dv }}\n</group>\n"), "hostname r1\nblk lim 5\ndv x\n", nil},
		{"'_' then the dynamic key: valid", "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"_.{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n</group>", "hostname r1\nblk lim 5\n", nil},

		// A wrong value on each sibling kind: reported.
		{"a leaf", intfOf("intf.{{ name }}", " mtu {{ mtu | to_int }}\n"), "hostname r1\ninterface e0\n mtu 99999\n counters stats 4\n",
			[]string{"E {{ kind }}[0] mtu Field 'mtu' value is out of range; at 'sys.intf.e0.mtu' in the output of input 'Default_Input', saved by group 'intf.{{ name }}' (unbound) @Default_Input:3"}},
		{"a leaf of list entries", intfOf("intf*", " mtu {{ mtu | to_int }}\n"), "hostname r1\ninterface e0\n mtu 99999\n counters stats 4\n",
			[]string{"E {{ kind }}[0] mtu Field 'mtu' value is out of range; at 'sys.intf[0].mtu' in the output of input 'Default_Input', saved by group 'intf*' (unbound) @Default_Input:3"}},
		{"a leaf at '_' then the dynamic key", "<group name=\"sys\">\nhostname {{ name | to_int }}\n<group name=\"_.{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n</group>", "hostname 7\nblk lim 5\n",
			[]string{"E _.{{ k }}[0] name Field 'name' has invalid type int64, expected string; at 'sys.name' in the output of input 'Default_Input', saved by group 'sys' (unbound) @Default_Input:1"}},
		{"a leaf-list item", intfOf("intf.{{ name }}", "<group name=\"addr*\" itemize=\"addr\">\n addr {{ addr | to_int }}\n</group>\n"), "hostname r1\ninterface e0\n addr 7\n counters stats 4\n",
			[]string{"E {{ kind }}[0] addr Field 'addr' leaf-list element [0] has invalid type int64, expected string; at 'sys.intf.e0.addr' in the output of input 'Default_Input', saved by group 'addr*' (unbound) @:0"}},
		{"a list entry", intfOf("intf.{{ name }}", "<group name=\"sub*\">\n sub {{ id | to_int }}\n</group>\n"), "hostname r1\ninterface e0\n sub 999\n counters stats 4\n",
			[]string{"E {{ kind }}[0] id Field 'id' value is out of range in item 0; at 'sys.intf.e0.sub[0]' in the output of input 'Default_Input', saved by group 'sub*' (unbound) @Default_Input:3"}},
		{"a container saved by an unbound child", sysOf("<group name=\"wide\">\nwc {{ c | to_int }}\n</group>\n"), "hostname r1\nblk lim 5\nwc 7\n",
			[]string{"E {{ k }}[0] c Field 'c' has invalid type int64, expected string; at 'sys.wide' in the output of input 'Default_Input', saved by group 'wide' (unbound) @Default_Input:3"}},
		{"a deeper container saved by an unbound child", sysOf("<group name=\"inner.deep\">\ndv {{ dv | to_int }}\n</group>\n"), "hostname r1\nblk lim 5\ndv 7\n",
			[]string{"E {{ k }}[0] dv Field 'dv' has invalid type int64, expected string; at 'sys.inner.deep' in the output of input 'Default_Input', saved by group 'inner.deep' (unbound) @Default_Input:3"}},
		{"a keyed list's entry", sysOf("<group name=\"intf.{{ name }}\">\nif {{ name }} mtu {{ mtu | to_int }}\n</group>\n"), "hostname r1\nblk lim 5\nif e0 mtu 99999\n",
			[]string{"E {{ k }}[0] mtu Field 'mtu' value is out of range in item 0; at 'sys.intf.e0' in the output of input 'Default_Input', saved by group 'intf.{{ name }}' (unbound) @Default_Input:3"}},
		{"a key the parent doesn't define", sysOf("<group name=\"nope\">\nnv {{ nv }}\n</group>\n"), "hostname r1\nblk lim 5\nnv x\n",
			[]string{"Field 'nope' not defined in YANG schema; at 'sys.nope'"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, one(tc.in), map[string]string{"pq": pqMod})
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

// #749: judging the siblings stays linear: N list entries, each with a
// leaf, a sibling list's entry and the dynamic group's instance. The
// parse of this shape costs more than linear time on its own (before
// #749 too), so what is measured is the time the binding of the dynamic
// group adds: the same input, with and without its yang=.
func TestYANGGovernedDynamicContainerScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const tpl = "<group name=\"sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\">\ninterface {{ name }}\n mtu {{ mtu | to_int }}\n<group name=\"sub*\">\n sub {{ id | to_int }}\n</group>\n<group name=\"{{ kind }}\"%s>\n counters {{ kind }} {{ in | to_int }}\n</group>\n</group>\n</group>"
	bound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, " yang=\"pq:sys/intf/stats\""))
	if err != nil {
		t.Fatal(err)
	}
	unbound, err := gottp.CompileTemplate(fmt.Sprintf(tpl, ""))
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 1000
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"pq": pqMod}}}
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
		sb.WriteString("hostname r1\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "interface e%d\n mtu 99999\n sub 1\n counters stats 4\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		with := best(bound, in, runs, func(res *gottp.ParseResult) {
			n := 0
			for _, vr := range res.ValidationResults {
				n += len(vr.Errors)
			}
			if n != rows {
				t.Fatalf("want %d findings (each mtu), got %d", rows, n)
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
		t.Errorf("sibling judging scaling regressed: %dx more entries cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d entries took %v more, more than %v", largeRows, large, maxLarge)
	}
}
