package gottp

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/smhook"
)

// An ordinary source map records no detail; one parsed for gottp's parser
// package (internal/smhook) records each match's group, its dropped
// variables and the matches no record took.
func TestSourceMapDetailOnlyWhenAsked(t *testing.T) {
	const tmpl = `<group name="p">
Section {{ s | DIGIT }}
<group name="x*">
{{ a | WORD }} {{ b | DIGIT }}
</group>
</group>
<group name="intf">
interface {{ name }}
 ip address {{ ip | IP }}
</group>`
	const input = "Section 1\nfoo 1\ninterface Gi0/0\n ip address 192.0.2.1\n ip address 192.0.2.9\n"
	ct, err := CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	targets, _ := ct.targets()
	_, plain, err := targets[0].rt.ParseWithSourceMap(map[string]string{"Default_Input": input}, nil, &compiled.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Detail != nil || plain.Unused != nil {
		t.Fatalf("ordinary source map has detail: %v %v", plain.Detail, plain.Unused)
	}

	sm, err := smhook.Parse(ct, map[string]string{"Default_Input": input}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := sm.Inputs["Default_Input"].Lines
	for i, lm := range lines {
		for _, m := range lm.Matches {
			d := sm.Detail[m]
			if d == nil || d.Group == nil || d.Group.Name != m.GroupName {
				t.Errorf("line %d: match of %q has detail %+v", i, m.GroupName, d)
			}
		}
	}
	if d := sm.Detail[lines[4].Matches[0]]; !reflect.DeepEqual(d.Dropped, []string{"ip"}) {
		t.Errorf("repeated address line: Dropped = %v, want [ip]", d.Dropped)
	}
	// The parent's start line is taken by the child's row; TTP drops
	// the parent's match, which Unused keeps.
	var unused []string
	for _, u := range sm.Unused["Default_Input"] {
		unused = append(unused, u.Group.Name)
		if u.Line != 0 {
			t.Errorf("unused match on line %d, want 0", u.Line)
		}
	}
	if !reflect.DeepEqual(unused, []string{"p"}) {
		t.Errorf("unused matches of groups %v, want [p]", unused)
	}
}

// An unconditional set() line (only set() variables, no text) has no regex
// in TTP: its value is a group default. It matches no sample line, so the
// source map has no match of it, used or unused, in a flat group or a group
// with children (#565). Streaming refuses such templates, so it isn't covered.
func TestSourceMapDetailSetOnlyLineMatchesNothing(t *testing.T) {
	const input = "C        192.0.2.0/25 is directly connected, Gi0/0\nO        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n"
	for name, tmpl := range map[string]string{
		"flat": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
{{ mask | set("subnet_mask") }}
</group>`,
		"first line": `<group name="routes*">
{{ mask | set("subnet_mask") }}
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
</group>`,
		"record and set": `<group name="routes*">
{{ proto | record("p") }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
  {{ kind | set("p") }}  {{ mask | set("subnet_mask") }}
</group>`,
		"children": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ mask | set("subnet_mask") }}
<group name="via">
{{ proto }}        {{ prefix | PREFIX }} [{{ ad | DIGIT }}/{{ metric | DIGIT }}] via {{ nexthop | IP }}, {{ age }}, {{ iface }}
{{ kind | set("x") }}
</group>
</group>`,
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			sm, err := smhook.Parse(ct, map[string]string{"Default_Input": input}, nil)
			if err != nil {
				t.Fatal(err)
			}
			setOnly := func(g *compiler.CompiledGroup, i int) bool {
				return g != nil && i >= 0 && i < len(g.Patterns) && g.Patterns[i].UnconditionalSet
			}
			for _, u := range sm.Unused["Default_Input"] {
				if setOnly(u.Group, u.PatternIndex) {
					t.Errorf("unused match of set-only line %q on line %d", u.Group.Patterns[u.PatternIndex].Original, u.Line)
				}
			}
			for i, lm := range sm.Inputs["Default_Input"].Lines {
				for _, m := range lm.Matches {
					if d := sm.Detail[m]; d != nil && setOnly(d.Group, m.PatternIndex) {
						t.Errorf("line %d matched set-only line %q", i, d.Group.Patterns[m.PatternIndex].Original)
					}
				}
			}
		})
	}
}
