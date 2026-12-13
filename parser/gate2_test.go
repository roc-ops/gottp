package parser_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

const ifModule = "example-os-1-2-3-a-show-interfaces-brief"

// ifSchema is a standalone schema for ifTemplate's output.
const ifSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container interfaces {
    config false;
    list interface {
      key name;
      leaf name { type string; }
      leaf ip { type string; mandatory true; }
      leaf status { type enumeration { enum up; enum down; } }
    }
  }
}
`

const ifTemplate = `<group name="interface*" yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }}
</group>
`

const ifSample = "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n"

const ifOutput = `[{"interface": [{"ip": "192.0.2.1", "name": "Gi0/0", "status": "up"}, {"ip": "198.51.100.2", "name": "Gi0/1", "status": "down"}]}]`

// fixture is a standalone parser folder.
type fixture struct {
	provenance string
	template   string
	schema     string            // "" for none
	samples    map[string]string // name -> text
	expected   map[string]string // name -> approved output
	// expectEmpty lists the samples the manifest marks expect_empty.
	expectEmpty []string
}

func (f fixture) fs() fstest.MapFS {
	prov := f.provenance
	if prov == "" {
		prov = humanMade
	}
	var m strings.Builder
	m.WriteString("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n" + prov)
	fsys := fstest.MapFS{"template.ttp": {Data: []byte(f.template)}}
	if f.schema != "" {
		fsys["schema.yang"] = &fstest.MapFile{Data: []byte(f.schema)}
	}
	names := make([]string, 0, len(f.samples))
	for n := range f.samples {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > 0 {
		m.WriteString("samples:\n")
	}
	for _, n := range names {
		fmt.Fprintf(&m, "  %s:\n    software_version: 1.2(3)A\n    version_source: asserted\n", n)
		if slices.Contains(f.expectEmpty, n) {
			m.WriteString("    expect_empty: true\n")
		}
		fsys["samples/"+n+".txt"] = &fstest.MapFile{Data: []byte(f.samples[n])}
	}
	for n, out := range f.expected {
		fsys["expected/"+n+".json"] = &fstest.MapFile{Data: []byte(out)}
	}
	fsys["manifest.yaml"] = &fstest.MapFile{Data: []byte(m.String())}
	return fsys
}

func (f fixture) load(t *testing.T) *parser.Parser {
	t.Helper()
	p, err := parser.Load(f.fs(), ".")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return p
}

func gate2(t *testing.T, f fixture) *parser.Gate2Result {
	t.Helper()
	res, err := runGate2(t, f.load(t))
	if err != nil {
		t.Fatalf("Gate2: %v", err)
	}
	checkResultJSON(t, "gate2_result", res)
	return res
}

func wantGate2Fail(t *testing.T, res *parser.Gate2Result, rule string) []parser.Failure {
	t.Helper()
	if res.Passed {
		t.Fatalf("want a %s failure, gate 2 passed", rule)
	}
	var out []parser.Failure
	for _, f := range res.Failures {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		t.Fatalf("want a %s failure, got:\n%s", rule, describe(res.Failures))
	}
	return out
}

func TestGate2Passes(t *testing.T) {
	res := gate2(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}})
	if !res.Passed || len(res.Failures) != 0 {
		t.Fatalf("want pass, got:\n%s", describe(res.Failures))
	}
	if res.Module != ifModule {
		t.Errorf("module = %q, want %q", res.Module, ifModule)
	}
}

func TestGate2NeedsASchema(t *testing.T) {
	_, err := fixture{template: ifTemplate, samples: map[string]string{"edge-1": ifSample}}.load(t).Gate2()
	if !errors.Is(err, parser.ErrNoSchema) {
		t.Fatalf("want ErrNoSchema, got %v", err)
	}
}

// A schema the output doesn't fit fails gate 2 with a YANG error, carrying
// gottp's validation error with the field and its sample line.
func TestGate2SchemaMismatchFails(t *testing.T) {
	sample := "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 testing\n"
	res := gate2(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": sample}})
	fs := wantGate2Fail(t, res, parser.RuleYANGError)
	f := fs[0]
	if f.Sample != "edge-1" || f.Validation == nil {
		t.Fatalf("unexpected failure:\n%s", describe(fs))
	}
	v := f.Validation
	if v.Severity != parser.SeverityError || v.Module != ifModule || v.Field != "status" || v.Line != 2 {
		t.Errorf("unexpected validation error %+v", v)
	}
	if len(f.Lines) != 1 || f.Lines[0] != 2 || f.TemplateLine != 1 {
		t.Errorf("want sample line 2 and template line 1, got %+v", f)
	}
}

// A YANG warning (here, a field the schema doesn't define) fails gate 2.
func TestGate2WarningFails(t *testing.T) {
	schema := strings.Replace(ifSchema, "      leaf status { type enumeration { enum up; enum down; } }\n", "", 1)
	res := gate2(t, fixture{template: ifTemplate, schema: schema, samples: map[string]string{"edge-1": ifSample}})
	fs := wantGate2Fail(t, res, parser.RuleYANGWarning)
	for _, f := range res.Failures {
		if f.Rule != parser.RuleYANGWarning {
			t.Fatalf("want only warnings, got:\n%s", describe(res.Failures))
		}
	}
	if fs[0].Validation.Severity != parser.SeverityWarning || fs[0].Validation.Field != "status" {
		t.Errorf("unexpected warning %+v", fs[0].Validation)
	}
}

func TestGate2SchemaModuleMustStandAlone(t *testing.T) {
	cases := map[string]string{
		"syntax":  "module broken { namespace \"urn:x\"; prefix x; leaf a { type string; ",
		"import":  strings.Replace(ifSchema, "  prefix sib;\n", "  prefix sib;\n  import example-types { prefix et; }\n", 1),
		"unknown": strings.Replace(ifSchema, "leaf name { type string; }", "leaf name { type nosuchtype; }", 1),
		"two":     ifSchema + "module other { namespace \"urn:o\"; prefix o; }\n",
	}
	for name, schema := range cases {
		t.Run(name, func(t *testing.T) {
			res := gate2(t, fixture{template: ifTemplate, schema: schema, samples: map[string]string{"edge-1": ifSample}})
			fs := wantGate2Fail(t, res, parser.RuleSchemaModule)
			if fs[0].Validation == nil || fs[0].Sample != "" {
				t.Errorf("want a parser-level failure with a validation error, got:\n%s", describe(fs))
			}
		})
	}
}

func TestGate2TemplateMustBindToTheSchema(t *testing.T) {
	unbound := strings.Replace(ifTemplate, ` yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface"`, "", 1)
	res := gate2(t, fixture{template: unbound, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}})
	wantGate2Fail(t, res, parser.RuleSchemaBinding)

	other := strings.Replace(ifTemplate, `yang="example-os-1-2-3-a-show-interfaces-brief:`, `yang="other-module:`, 1)
	res = gate2(t, fixture{template: other, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}})
	fs := wantGate2Fail(t, res, parser.RuleSchemaBinding)
	if fs[0].TemplateLine != 1 || !strings.Contains(fs[0].Message, "other-module") {
		t.Errorf("want the binding's template line and module, got:\n%s", describe(fs))
	}
}

// Every data group must be bound with yang= or sit inside a bound group,
// so every output value is checked against the schema. Void groups don't
// count.
func TestGate2EveryDataGroupMustBeCovered(t *testing.T) {
	t.Run("unbound sibling", func(t *testing.T) {
		tmpl := ifTemplate + "<group name=\"other\">\nTotal {{ total | DIGIT | to_int }}\n</group>\n"
		res := gate2(t, fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": ifSample + "Total 2\n"}})
		fs := wantGate2Fail(t, res, parser.RuleSchemaBinding)
		if len(fs) != 1 || fs[0].TemplateLine != 4 || fs[0].Sample != "" || !strings.Contains(fs[0].Message, `"other"`) {
			t.Errorf("want one schema-binding failure on group \"other\" (template line 4), got:\n%s", describe(fs))
		}
	})
	t.Run("unbound parent", func(t *testing.T) {
		tmpl := "<group name=\"dev\">\nDevice {{ host | WORD }}\n" + ifTemplate + "</group>\n"
		res := gate2(t, fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": "Device edge-1\n" + ifSample}})
		fs := wantGate2Fail(t, res, parser.RuleSchemaBinding)
		if len(fs) != 1 || fs[0].TemplateLine != 1 || !strings.Contains(fs[0].Message, `"dev"`) {
			t.Errorf("want one schema-binding failure on group \"dev\" (template line 1), got:\n%s", describe(fs))
		}
	})
	t.Run("void groups don't count", func(t *testing.T) {
		tmpl := "<group void=\"\">\nPort Address State {{ _start_ }}\n</group>\n" + ifTemplate
		res := gate2(t, fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": "Port Address State\n" + ifSample}})
		if !res.Passed {
			t.Fatalf("want pass, got:\n%s", describe(res.Failures))
		}
	})
}

// ifNoneTemplate is ifTemplate with a void group for the line a device
// prints when it has no interfaces.
const ifNoneTemplate = "<group void=\"\">\nNo interfaces configured {{ _start_ }}\n</group>\n" + ifTemplate

// A sample no bound group makes a record from fails gate 2, unless the
// manifest marks it expect_empty; a marked sample with records fails too.
func TestGate2EmptyOutput(t *testing.T) {
	cases := map[string]fixture{
		"empty sample":          {template: ifTemplate, schema: ifSchema, samples: map[string]string{"none": ""}, expected: map[string]string{"none": "[]"}},
		"newline sample":        {template: ifTemplate, schema: ifSchema, samples: map[string]string{"none": "\n"}, expected: map[string]string{"none": "[{}]"}},
		"bound group no record": {template: ifNoneTemplate, schema: ifSchema, samples: map[string]string{"none": "No interfaces configured\n"}, expected: map[string]string{"none": "[{}]"}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			res := check(t, f)
			s := res.Samples[0]
			if res.Passed || s.Gate2 == nil || s.Gate2.Passed || s.Gate2.Failures[0].Rule != parser.RuleEmptyOutput {
				t.Fatalf("want an empty-output gate 2 failure, got %+v", s)
			}
			if s.Compare == nil || !s.Compare.Passed {
				t.Errorf("the output matches its approved output: %+v", s.Compare)
			}
			wantGate2Fail(t, gate2(t, f), parser.RuleEmptyOutput)

			f.expectEmpty = []string{"none"}
			if res := check(t, f); !res.Passed {
				b, _ := json.MarshalIndent(res.Samples, "", "  ")
				t.Fatalf("marked expect_empty, want pass, got %s", b)
			}
			if res := gate2(t, f); !res.Passed {
				t.Fatalf("marked expect_empty, want gate 2 to pass, got:\n%s", describe(res.Failures))
			}
		})
	}
	t.Run("marked sample with records", func(t *testing.T) {
		res := check(t, fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample},
			expected: map[string]string{"edge-1": ifOutput}, expectEmpty: []string{"edge-1"}})
		s := res.Samples[0]
		if res.Passed || s.Gate2 == nil || s.Gate2.Passed || s.Gate2.Failures[0].Rule != parser.RuleExpectEmpty {
			t.Fatalf("want an expect-empty gate 2 failure, got %+v", s)
		}
	})
	t.Run("no schema, no gate 2", func(t *testing.T) {
		plain := strings.Replace(ifTemplate, ` yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface"`, "", 1)
		if res := check(t, fixture{template: plain, samples: map[string]string{"none": ""}, expected: map[string]string{"none": "[]"}}); !res.Passed {
			t.Fatalf("without a schema gate 2 doesn't apply, want pass: %+v", res.Samples)
		}
	})
}

// TestGate2BindingLineAfterANestedGroup: the whitespace before a nested
// <group> tag compiles to an empty pattern; it must not throw off the
// template line of the groups after it.
func TestGate2BindingLineAfterANestedGroup(t *testing.T) {
	tmpl := `<group name="interface*" yang="example-os-1-2-3-a-show-interfaces-brief:interfaces/interface">
{{ name | re("Gi\\S+") }} {{ ip | IP }} {{ status | WORD }}
 <group name="sub">
 sub {{ s }}
 </group>
</group>
<group name="summary">
Total {{ total }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}})
	fs := wantGate2Fail(t, res, parser.RuleSchemaBinding)
	if fs[0].TemplateLine != 7 || fs[0].TemplateText != `<group name="summary">` {
		t.Fatalf("want template line 7, got %d %q", fs[0].TemplateLine, fs[0].TemplateText)
	}
}

// #716: a binding with no module prefix is refused at the schema-binding
// rule, saying so, before any value is validated: which module an
// unprefixed path names isn't left to the module set.
func TestGate2UnprefixedBindingIsRefused(t *testing.T) {
	tmpl := strings.Replace(ifTemplate, `yang="example-os-1-2-3-a-show-interfaces-brief:`, `yang="`, 1)
	res := gate2(t, fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}})
	fs := wantGate2Fail(t, res, parser.RuleSchemaBinding)
	if fs[0].TemplateLine != 1 || !strings.Contains(fs[0].Message, `has no module prefix`) || !strings.Contains(fs[0].Message, `"example-os-1-2-3-a-show-interfaces-brief:interfaces/interface"`) {
		t.Errorf("want the binding's template line and the prefixed path to write, got:\n%s", describe(fs))
	}
}

func TestSchemaModules(t *testing.T) {
	p := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	mods, _ := p.SchemaModules()
	if len(mods) != 1 || mods["example-os-1-2-3-a-show-interfaces-brief"] != ifSchema {
		t.Errorf("SchemaModules() = %v keys, want only the schema", len(mods))
	}
	got, binds := (fixture{template: ifTemplate, samples: map[string]string{"edge-1": ifSample}}).load(t).SchemaModules()
	if got != nil || binds(ifModule+":interfaces/interface") {
		t.Errorf("a parser with no schema: SchemaModules() = %v, and binds a path", got)
	}

	src := stdModules(t, exTypes, exInterfaces)
	b := pin(t, src, exTypes, exInterfaces)
	std, _ := loadBound(t, boundFolder(stdTemplate, stdSample, "", b), src).SchemaModules()
	if len(std) != 2 {
		t.Errorf("a bound parser: SchemaModules() has %d modules, want the 2 bound ones", len(std))
	}
}

// SchemaModules' binds is gate 2's module-name rule (#883): each yang=
// value it refuses is one gate 2 refuses with schema-binding, and each it
// lets through gate 2 doesn't refuse, for a standalone schema and a bound
// parser (a bundle: TestBundleBindable).
func TestSchemaModulesBinds(t *testing.T) {
	refused := func(p *parser.Parser) bool {
		res, err := p.Gate2()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res.Failures {
			if f.Rule == parser.RuleSchemaBinding && strings.Contains(f.Message, "which") {
				return true
			}
		}
		return false
	}
	// The standalone schema: only its module name, never its prefix or
	// no prefix.
	schema := map[string]bool{
		ifModule + ":interfaces/interface":       true,
		ifModule + ":interfaces/interface/ip":    true,
		"sib:interfaces/interface":               false,
		"interfaces/interface":                   false,
		"/" + ifModule + ":interfaces/interface": false,
		" " + ifModule + ":interfaces/interface": false,
		"other:interfaces/interface":             false,
	}
	_, binds := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t).SchemaModules()
	for v, want := range schema {
		if got := binds(v); got != want {
			t.Errorf("schema: binds(%q) = %v, want %v", v, got, want)
		}
		tmpl := strings.Replace(ifTemplate, ifModule+":interfaces/interface", v, 1)
		if refused(fixture{template: tmpl, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)) == want {
			t.Errorf("schema: binds(%q) = %v, and gate 2 doesn't agree", v, want)
		}
	}

	// A bound parser: any pinned module (not a submodule), by name, not
	// by prefix.
	src := stdModules(t, exTypes, exInterfaces)
	pins := pin(t, src, exTypes, exInterfaces)
	std := map[string]bool{
		"ex-interfaces:interfaces/interface": true,
		"exif:interfaces/interface":          false,
		"ex-types:interfaces/interface":      true,
		"ext:interfaces/interface":           false,
		"interfaces/interface":               false,
	}
	_, binds = loadBound(t, boundFolder(stdTemplate, stdSample, "", pins), src).SchemaModules()
	for v, want := range std {
		if got := binds(v); got != want {
			t.Errorf("standard: binds(%q) = %v, want %v", v, got, want)
		}
		tmpl := strings.Replace(stdTemplate, "ex-interfaces:interfaces/interface", v, 1)
		if refused(loadBound(t, boundFolder(tmpl, stdSample, "", pins), src)) == want {
			t.Errorf("standard: binds(%q) = %v, and gate 2 doesn't agree", v, want)
		}
	}
}
