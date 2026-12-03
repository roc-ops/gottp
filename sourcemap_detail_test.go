package gottp

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/compiled"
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
