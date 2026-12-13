package parser

import (
	"sort"
	"strings"
	"testing"
)

// In a bundle, SchemaModules' binds is gate 2's module-name rule too
// (#883): only the bundle module, by name, never another module of the
// schema context, a prefix or no module.
func TestBundleBindable(t *testing.T) {
	const other = "module ex-bb-types { yang-version 1.1; namespace \"urn:example:ex-bb-types\"; prefix bbt; container c { leaf x { type string; } } }\n"
	const mod = "module ex-bb { yang-version 1.1; namespace \"urn:example:ex-bb\"; prefix bb; import ex-bb-types { prefix bbt; } container top { config false; list item { key name; leaf name { type string; } } } }\n"
	const tmpl = "<group name=\"item*\" yang=\"ex-bb:top/item\">\nitem {{ name }}\n</group>\n"
	cases := map[string]bool{
		"ex-bb:top/item":       true,
		"bb:top/item":          false,
		"top/item":             false,
		"ex-bb-types:c":        false,
		"bbt:c":                false,
		"/ex-bb:top/item":      false,
		"ex-bb:top/item/name":  true,
		"ex-bb-types:top/item": false,
	}
	vals := make([]string, 0, len(cases))
	for v := range cases {
		vals = append(vals, v)
	}
	sort.Strings(vals)
	for _, v := range vals {
		want := cases[v]
		t.Run(v, func(t *testing.T) {
			text := strings.Replace(tmpl, "ex-bb:top/item", v, 1)
			p := &Parser{Template: []byte(text), Schema: []byte(mod), bundle: &BundleSchema{Template: []byte(text), Module: "ex-bb", Files: map[string]string{"ex-bb": mod, "ex-bb-types": other}}}
			mods, binds := p.SchemaModules()
			if len(mods) != 2 {
				t.Fatalf("SchemaModules() has %d modules, want the 2 of the context", len(mods))
			}
			if got := binds(v); got != want {
				t.Errorf("binds(%q) = %v, want %v", v, got, want)
			}
			res, err := p.Gate2()
			if err != nil {
				t.Fatal(err)
			}
			refused := false
			for _, f := range res.Failures {
				if f.Rule == RuleSchemaBinding && strings.Contains(f.Message, "which") {
					refused = true
				}
			}
			if refused == want {
				t.Errorf("binds(%q) = %v, and gate 2 doesn't agree: %+v", v, want, res.Failures)
			}
		})
	}
}
