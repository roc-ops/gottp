package python

import (
	"encoding/json"
	"strings"
	"testing"
)

// ClearResult clears the results lookup(template=...) reads too, as
// TTP's clear_result empties template.results in place (#306). The wants
// are Python TTP 0.10.1's.
func TestLookupTemplateAfterClearResult(t *testing.T) {
	t.Run("later template", func(t *testing.T) {
		p := NewParser()
		if err := p.AddTemplate(`<template>
<template name="b">
<group name="g">
interface {{ n | lookup(template="a", add_field="f") }}
</group>
</template>
<template name="a">
<group name="{{ k }}">
map {{ k }} {{ v }}
</group>
</template>
<template name="c">
<group name="g">
interface {{ n | lookup(template="a", add_field="f") }}
</group>
</template>
</template>`); err != nil {
			t.Fatal(err)
		}
		if err := p.AddInputWithOptions("map Gi1 one", &InputOptions{TemplateName: "a"}); err != nil {
			t.Fatal(err)
		}
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(p.Result())
		if want := `[[],[{"Gi1":{"v":"one"}}],[]]`; string(got) != want {
			t.Fatalf("first Result = %s, want %s", got, want)
		}
		p.ClearResult()
		if err := p.AddInputWithOptions("interface Gi1", &InputOptions{TemplateName: "b"}); err != nil {
			t.Fatal(err)
		}
		// TTP: IndexError: list index out of range (a's results are []).
		err := p.Parse()
		if err == nil || !strings.Contains(err.Error(), "IndexError: list index out of range") {
			t.Fatalf("second Parse error = %v, want TTP's IndexError", err)
		}
	})

	t.Run("per_template, itself", func(t *testing.T) {
		p := NewParser()
		if err := p.AddTemplate(`<template results="per_template">
<group name="{{ k }}">
map {{ k }} {{ v }}
</group>
<group name="g">
interface {{ n | lookup(template="_root_template_", add_field="f") }}
</group>
</template>`); err != nil {
			t.Fatal(err)
		}
		parse := func(want string) {
			t.Helper()
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(p.Result()); string(got) != want {
				t.Errorf("Result = %s, want %s", got, want)
			}
		}
		p.AddInput("map Gi1 one", "")
		parse(`[{"Gi1":{"v":"one"}}]`)
		p.AddInput("interface Gi1", "")
		parse(`[{"Gi1":{"v":"one"},"g":{"f":{"v":"one"},"n":"Gi1"}}]`)
		p.ClearResult()
		parse(`[{"Gi1":{"v":"one"},"g":{"n":"Gi1"}}]`)
	})
}
