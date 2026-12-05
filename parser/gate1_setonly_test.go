package parser_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// A show ip route style sample for the set-only line tests (#565).
const setOnlyRouteSample = `      192.0.2.0/24 is variably subnetted, 2 subnets, 2 masks
C        192.0.2.0/25 is directly connected, GigabitEthernet0/0
L        192.0.2.1/32 is directly connected, GigabitEthernet0/0
O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, GigabitEthernet0/1
O        203.0.113.128/25 [110/3] via 198.51.100.1, 00:01:02, GigabitEthernet0/1
`

// setOnlyRouteTemplate puts set-only lines (a set() literal, a record()ed
// name, a line of two set() variables, and a set() beside a capture with
// no text, which TTP drops whole) in groups that share no sample line.
const setOnlyRouteTemplate = `<group name="subnets*">
      {{ net | PREFIX }} is variably subnetted, {{ subnets | DIGIT }} subnets, {{ masks | DIGIT }} masks
{{ mask | set("subnet_mask") }}
</group>
<group name="connected*">
{{ proto | record("p") | re("[CL]") }}        {{ prefix | PREFIX }} is directly connected, {{ iface | WORD }}
{{ kind | set("p") }}
  {{ mask | set("subnet_mask") }}  {{ origin | set("connected") }}
</group>
<group name="routes*">
{{ proto | re("O") }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age | re("\\d\\d:\\d\\d:\\d\\d") }}, {{ iface | WORD }}
{{ mask | set("subnet_mask") }}
{{ note | ROW }} {{ origin | set("ospf") }}
</group>
`

// A set-only line matches no input in TTP: it isn't a catch-all and is
// never blamed for a double match; set() is still off the allowlist, a
// warning for a person-made template and a failure for a generated one,
// and nothing else (#565).
func TestGate1SetOnlyLine(t *testing.T) {
	for _, tt := range []struct {
		name, provenance string
		strict           bool
	}{
		{"human made", humanMade, false},
		{"generated", "  generator: model\n  model_id: example-model\n  allowlist_version: 4\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := gate1(t, tt.provenance, setOnlyRouteTemplate, map[string]string{"a": setOnlyRouteSample})
			breaches, other := res.Warnings, res.Failures
			if tt.strict {
				breaches, other = res.Failures, res.Warnings
			}
			if len(other) > 0 {
				t.Errorf("want only allowlist breaches, got:\n%s", describe(other))
			}
			var lines []int
			for _, f := range breaches {
				if f.Rule != parser.RuleAllowlist || !strings.Contains(f.Message, "set is not on the template allowlist") && !strings.Contains(f.Message, "record is not on the template allowlist") {
					t.Errorf("unexpected %s: %s", f.Rule, f.Message)
					continue
				}
				if !slices.Contains(lines, f.TemplateLine) {
					lines = append(lines, f.TemplateLine)
				}
			}
			slices.Sort(lines)
			if want := []int{3, 6, 7, 8, 12, 13}; !slices.Equal(lines, want) {
				t.Errorf("allowlist breaches on template lines %v, want %v:\n%s", lines, want, describe(breaches))
			}
			if res.Passed == tt.strict {
				t.Errorf("Passed = %v, want %v", res.Passed, !tt.strict)
			}
		})
	}
}

// A set() line with text to match is a matching line as before: its
// catch-all capture still needs an anchor word.
func TestGate1SetLineWithTextStillMatches(t *testing.T) {
	res := gate1(t, humanMade, `<group name="g*">
{{ name | WORD }} {{ n | DIGIT }}
- {{ note | ROW }} {{ x | set("y") }}
</group>
`, map[string]string{"a": "foo 1\n- some text\n"})
	if got := rules(res.Failures); !slices.Contains(got, parser.RuleCatchAll) {
		t.Errorf("want a catch-all failure, got:\n%s", describe(res.Failures))
	}
}

// The edge cases of #580 are set-only lines too: a duplicate name, a set()
// a chain() brings in from <vars> (alone or beside a capture), and a set()
// then default(). Gate 1 gives them no catch-all or double-match failure;
// what is off the allowlist is a warning for a person-made template.
func TestGate1SetOnlyLineEdges(t *testing.T) {
	const ospfSample = "O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, GigabitEthernet0/1\n" +
		"O        203.0.113.128/25 [110/3] via 198.51.100.1, 00:01:02, GigabitEthernet0/1\n"
	const head = `<vars>
c = "set('subnet_mask')"
</vars>
<group name="routes*">
{{ proto | re("O") }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age | re("\\d\\d:\\d\\d:\\d\\d") }}, {{ iface | WORD }}
`
	for name, line := range map[string]string{
		"duplicate name":       `{{ mask | set("subnet_mask") }} {{ mask | ROW }}`,
		"duplicate name later": `{{ mask | ROW }} {{ mask | set("subnet_mask") }}`,
		"chain":                `{{ mask | chain("c") }}`,
		"chain beside capture": `{{ note | ROW }} {{ mask | chain("c") }}`,
		"set then default":     `{{ mask | set("subnet_mask") | default("none") }}`,
	} {
		t.Run(name, func(t *testing.T) {
			res := gate1(t, humanMade, head+line+"\n</group>\n", map[string]string{"a": ospfSample})
			if len(res.Failures) > 0 {
				t.Errorf("want no failures, got:\n%s", describe(res.Failures))
			}
			for _, w := range res.Warnings {
				if w.Rule != parser.RuleAllowlist {
					t.Errorf("unexpected %s warning: %s", w.Rule, w.Message)
				}
			}
		})
	}
}

// A set-only line in a void group matches no input, as anywhere else:
// rule 4 says it never matches, not that its set() variable matches any
// text (#580).
func TestGate1SetOnlyLineInVoidGroup(t *testing.T) {
	res := gate1(t, humanMade, `<group name="routes*">
{{ proto | re("O") }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age | re("\\d\\d:\\d\\d:\\d\\d") }}, {{ iface | WORD }}
</group>
<group void="">
{{ mask | set("subnet_mask") }}
</group>
`, map[string]string{"a": "O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, GigabitEthernet0/1\n"})
	var found bool
	for _, f := range res.Failures {
		if f.Rule != parser.RuleIgnorePattern {
			t.Errorf("unexpected %s: %s", f.Rule, f.Message)
			continue
		}
		found = true
		if f.TemplateLine != 5 || !strings.Contains(f.Message, "never matches") || strings.Contains(f.Message, "matches any text") {
			t.Errorf("ignore-pattern on line %d: %q, want line 5 saying it never matches", f.TemplateLine, f.Message)
		}
	}
	if !found {
		t.Errorf("want an ignore-pattern failure, got:\n%s", describe(res.Failures))
	}
}

// A set-only line that already ends with {{ _start_ }} isn't told to end
// with it (#587 review): the advice fits the line.
func TestGate1SetOnlyLineInVoidGroupWithStart(t *testing.T) {
	res := gate1(t, humanMade, `<group name="routes*">
{{ proto | re("O") }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age | re("\\d\\d:\\d\\d:\\d\\d") }}, {{ iface | WORD }}
</group>
<group void="">
{{ x | set("a") }} {{ _start_ }}
</group>
`, map[string]string{"a": "O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, GigabitEthernet0/1\n"})
	var found bool
	for _, f := range res.Failures {
		if f.Rule != parser.RuleIgnorePattern {
			t.Errorf("unexpected %s: %s", f.Rule, f.Message)
			continue
		}
		found = true
		if f.TemplateLine != 5 || !strings.Contains(f.Message, "never matches") || strings.Contains(f.Message, "end the line with") || !strings.Contains(f.Message, "before {{ _start_ }}") {
			t.Errorf("ignore-pattern on line %d: %q, want line 5 saying it never matches and to write the text before {{ _start_ }}", f.TemplateLine, f.Message)
		}
	}
	if !found {
		t.Errorf("want an ignore-pattern failure, got:\n%s", describe(res.Failures))
	}
}
