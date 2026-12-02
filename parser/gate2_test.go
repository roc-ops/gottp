package parser_test

import (
	"errors"
	"fmt"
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
	res, err := f.load(t).Gate2()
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
