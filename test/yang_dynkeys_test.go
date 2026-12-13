package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// #744: the keys a "**" dynamic segment and a two-key dynamic path hold
// are read back as the key leaves, per results root: each input's output
// with per_input (the default), the one shared output with per_template.

const dk744Module = `module t-dk {
  namespace "urn:t:dk";
  prefix d;
  container system {
    leaf name { type string; }
    container limits {
      list lim { key id; leaf id { type uint8; } leaf v { type int16; } }
      list two { key "a c"; max-elements 3; leaf a { type uint8; } leaf c { type string; } leaf v { type int16; } }
    }
  }
}`

const dk744Groups = `<group name="system.limits.lim.{{ id }}**" yang="t-dk:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.limits.two.{{ x }}.{{ y }}" yang="t-dk:system/limits/two">
t {{ x | to_int }} {{ y }} v {{ v | to_int }}
</group>
<group name="top" yang="t-dk:system">
host {{ name }}
<group name="/system.limits.lim.{{ id }}">
  idx {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="/system.limits.two.{{ a }}.{{ c }}">
  tx {{ a | to_int }} {{ c }} v {{ v | to_int }}
</group>
</group>`

// dk744Findings parses inputs with tmpl and returns every error and
// warning, as "group: field: message @line".
func dk744Findings(t *testing.T, tmpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-dk": dk744Module}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, vr := range res.ValidationResults {
		for _, list := range [][]*yang.ValidationError{vr.Errors, vr.Warnings} {
			for _, e := range list {
				out = append(out, fmt.Sprintf("%s: %s: %s @%d", e.GroupName, e.Field, e.Message, e.Line))
			}
		}
	}
	return out
}

func wantDK744(t *testing.T, got []string, want ...string) {
	t.Helper()
	all := strings.Join(got, "\n")
	if len(want) == 0 && len(got) != 0 {
		t.Fatalf("want no finding, got:\n%s", all)
	}
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Fatalf("want %q, got:\n%s", w, all)
		}
	}
	if strings.Contains(all, "is missing") {
		t.Fatalf("want no missing key, got:\n%s", all)
	}
}

func TestYANGDynKeysPerInput(t *testing.T) {
	valid := gottp.Inputs{
		"a": "id 1 v 5\nt 1 x v 5\nhost r1\n  idx 2 v 7\n  tx 3 z v 7\n",
		"b": "id 1 v 6\nt 1 x v 6\nhost r2\n  idx 2 v 8\n",
	}
	wantDK744(t, dk744Findings(t, dk744Groups, valid))
	// Each input's own output: a pair repeated across inputs is two
	// outputs; a bad key in b is b's.
	wantDK744(t, dk744Findings(t, dk744Groups, gottp.Inputs{"a": "t 1 x v 5\n", "b": "t 1 x v 6\n"}))
	wantDK744(t, dk744Findings(t, dk744Groups, gottp.Inputs{"a": "t 1 x v 5\n", "b": "host r2\n  tx 300 z v 7\n"}),
		"Field 'a' value is out of range; at 'system.limits.two.300.z' in the output of input 'b'")
	wantDK744(t, dk744Findings(t, dk744Groups, gottp.Inputs{"a": "id 1 v 5\n", "b": "id 300 v 5\n"}),
		"system.limits.lim.{{ id }}**: id: Field 'id' value is out of range @1")
}

func TestYANGDynKeysPerTemplate(t *testing.T) {
	tmpl := `<template results="per_template">
` + dk744Groups + `
</template>`
	wantDK744(t, dk744Findings(t, tmpl, gottp.Inputs{
		"a": "id 1 v 5\nt 1 x v 5\nhost r1\n  idx 2 v 7\n  tx 3 z v 7\n",
		"b": "id 3 v 6\nt 2 y v 6\n",
	}))
	// One shared output: the same pair from both inputs is two records
	// at one entry, and four pairs are more than max-elements 3.
	wantDK744(t, dk744Findings(t, tmpl, gottp.Inputs{"a": "t 1 x v 5\n", "b": "t 1 x v 6\n"}),
		"Field 'two' entry '1.x' has an array, expected an object")
	wantDK744(t, dk744Findings(t, tmpl, gottp.Inputs{"a": "t 1 x v 5\nt 1 y v 5\n", "b": "t 2 x v 6\nt 2 y v 6\n"}),
		"Field 'two' has 4 entries, more than max-elements 3")
}

// The keys are read back once per entry: the time grows linearly with
// the entries.
func TestYANGDynKeysScaleLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	run := func(n int) time.Duration {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "id %d v 5\nt %d k%d v 5\n", i%250, i%250, i)
		}
		tmpl := strings.ReplaceAll(dk744Groups, "max-elements 3;", "")
		start := time.Now()
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ct.ParseWithValidation(gottp.Inputs{"a": b.String()}, nil, &gottp.ParseOptions{
			EnableSourceMap: true,
			YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-dk": strings.ReplaceAll(dk744Module, "max-elements 3;", "")}}}); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	run(200) // warm up
	small, large := run(1000), run(8000)
	if large > 24*small+50*time.Millisecond {
		t.Errorf("8x the entries took %v against %v: not linear", large, small)
	}
}
