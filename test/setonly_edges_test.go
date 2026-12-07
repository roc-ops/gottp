package test

import (
	"errors"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/smhook"
)

// setOnlyEdgeTemplates are lines with no text that hold a set() variable in
// the edge cases of #580: a duplicate name, a set() a chain() brings in,
// and a default() after set().
var setOnlyEdgeTemplates = map[string]string{
	"duplicate name": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ x | set("a") }} {{ x }}
</group>`,
	"chain": `<vars>
c = "set('a')"
</vars>
<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ x | chain("c") }}
</group>`,
	"chain beside capture": `<vars>
c = "set('a')"
</vars>
<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ y | ROW }} {{ x | chain("c") }}
</group>`,
	"set then default": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ x | set("a") | default("b") }}
</group>`,
	"set then default, duplicate name": `<group name="routes*">
{{ proto }}        {{ prefix | PREFIX }} is directly connected, {{ iface }}
{{ x | set("a") | default("b") }} {{ x }}
</group>`,
}

const setOnlyEdgeInput = "C        192.0.2.0/25 is directly connected, Gi0/0\n" +
	"L        192.0.2.1/32 is directly connected, Gi0/0\n" +
	"O        203.0.113.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1\n"

// Every edge case is a set-only line: the source map has no match of it,
// used or unused, and streaming refuses the template, as it refuses every
// group with a set-only line (#580).
func TestSetOnlyLineEdgesSourceMapAndStream(t *testing.T) {
	for name, tmpl := range setOnlyEdgeTemplates {
		t.Run(name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			cc := smhook.Compiled(ct)
			if p := cc.Groups[0].Patterns[1]; !p.UnconditionalSet {
				t.Fatalf("line %q is not a set-only line", p.Original)
			}
			sm, err := smhook.Parse(ct, map[string]string{"Default_Input": setOnlyEdgeInput}, nil)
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
			err = ct.ParseStream(gottp.Inputs{"Default_Input": setOnlyEdgeInput}, nil, nil, func(map[string]interface{}, [2]int, string) error { return nil })
			if !errors.Is(err, gottp.ErrTemplateNotStreamable) {
				t.Errorf("ParseStream: got %v, want ErrTemplateNotStreamable", err)
			}
		})
	}
}
