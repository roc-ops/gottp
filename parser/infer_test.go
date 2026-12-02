package parser_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// inferTemplate has a comment, odd spacing, a void group, a stale yang=
// on the outer group and one on a nested group.
const inferTemplate = `<!-- show interfaces: one record per interface -->
<group void="">
Interfaces summary {{ _start_ }}
</group>
<group name="interfaces*"   yang="old-module:x/y">
interface {{ name | _start_ }}
 description {{ description | ORPHRASE }}
 mtu {{ mtu | to_int }}
 load {{ load | to_float }}
 mac {{ mac | MAC }}
 ip address {{ ip | IP }} {{ mask | IP }}
 ipv6 address {{ ipv6 | PREFIXV6 }}
 vlans {{ vlans | to_int | to_list | joinmatches }}
 tag {{ tags | joinmatches }}
 <group name="neighbors" yang='old-module:x/y/neighbors'>
 neighbor {{ peer | IP }} as {{ asn | to_int }}
 </group>
</group>
<group name="summary">
Total {{ total | to_int }}
</group>
`

const inferSample1 = `Interfaces summary
interface Gi0/0
 description uplink to core-1
 mtu 1500
 load 0.25
 mac 0200.5e00.0001
 ip address 192.0.2.1 255.255.255.0
 vlans 10
 vlans 20
 tag blue
 tag green
 neighbor 192.0.2.2 as 64500
 neighbor 192.0.2.3 as 64501
interface Gi0/1
 mtu 9000
 load 1
 mac 02:00:5e:00:00:02
 ip address 198.51.100.1 255.255.255.0
 ipv6 address 2001:db8::1/64
 vlans 30
Total 2
`

const inferSample2 = `interface Gi0/2
 description spare
 mtu 1500
 load 0.5
 mac 0200.5e00.0003
 ip address 203.0.113.1 255.255.255.0
 vlans 40
 neighbor 203.0.113.2 as 64502
Total 1
`

// inferParser is a parser folder at dir in a fresh MapFS, software version
// 17.3.4a (dots), with samples edge-1, edge-2 and an expect_empty sample.
func inferParser(dir, template string, samples map[string]string, expectEmpty ...string) fstest.MapFS {
	var m strings.Builder
	m.WriteString("format_version: 1\nplatform: Example OS\nsoftware_version: 17.3.4a\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\n")
	fsys := fstest.MapFS{}
	put := func(name, data string) {
		p := name
		if dir != "." {
			p = dir + "/" + name
		}
		fsys[p] = &fstest.MapFile{Data: []byte(data)}
	}
	put("template.ttp", template)
	names := make([]string, 0, len(samples))
	for n := range samples {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > 0 {
		m.WriteString("samples:\n")
	}
	for _, n := range names {
		fmt.Fprintf(&m, "  %s:\n    software_version: 17.3.4a\n    version_source: asserted\n", n)
		for _, e := range expectEmpty {
			if e == n {
				m.WriteString("    expect_empty: true\n")
			}
		}
		put("samples/"+n+".txt", samples[n])
	}
	put("manifest.yaml", m.String())
	return fsys
}

func inferSamples() map[string]string {
	return map[string]string{"edge-1": inferSample1, "edge-2": inferSample2, "idle": "Interfaces summary\n"}
}

func loadAt(t *testing.T, fsys fs.FS, dir string) *parser.Parser {
	t.Helper()
	p, err := parser.Load(fsys, dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return p
}

var inferOpts = parser.InferOptions{NamespaceBase: "urn:example:parsers", Revision: "2026-12-02"}

// inferWantSchema is the schema inferred from inferTemplate over
// inferSamples: description and ipv6 are in some records only, tags is
// joined text, vlans a leaf-list, neighbors a nested list with no key.
const inferWantSchema = `module example-os-17-3-4a-show-interfaces {
  yang-version 1.1;
  namespace "urn:example:parsers:example-os:17-3-4a:show-interfaces";
  prefix example-os-17-3-4a-show-interfaces;

  revision 2026-12-02;

  typedef ipv4-address {
    type string {
      pattern '([0-9]{1,3}\.){3}[0-9]{1,3}';
    }
  }

  typedef ipv6-prefix {
    type string {
      pattern '([a-fA-F0-9]{1,4}:|:){1,7}([a-fA-F0-9]{1,4}|:?)/[0-9]{1,3}';
    }
  }

  typedef mac-address {
    type string {
      pattern '([0-9a-fA-F]{2}(:|\.|-)){5}[0-9a-fA-F]{2}|([0-9a-fA-F]{4}(:|\.|-)){2}[0-9a-fA-F]{4}';
    }
  }

  container show-interfaces {
    config false;
    list interfaces {
      leaf description {
        type string;
      }
      leaf ip {
        type ipv4-address;
        mandatory true;
      }
      leaf ipv6 {
        type ipv6-prefix;
      }
      leaf load {
        type decimal64 {
          fraction-digits 6;
        }
        mandatory true;
      }
      leaf mac {
        type mac-address;
        mandatory true;
      }
      leaf mask {
        type ipv4-address;
        mandatory true;
      }
      leaf mtu {
        type int64;
        mandatory true;
      }
      leaf name {
        type string;
        mandatory true;
      }
      leaf tags {
        type string;
      }
      leaf-list vlans {
        type int64;
      }
      list neighbors {
        leaf asn {
          type int64;
          mandatory true;
        }
        leaf peer {
          type ipv4-address;
          mandatory true;
        }
      }
    }
    list summary {
      leaf total {
        type int64;
        mandatory true;
      }
    }
  }
}
`

// inferWantTemplate is inferTemplate with only its yang= attributes
// changed: the outer groups bound, the nested group's stale binding gone.
var inferWantTemplate = strings.NewReplacer(
	`<group name="interfaces*"   yang="old-module:x/y">`,
	`<group name="interfaces*"   yang="example-os-17-3-4a-show-interfaces:show-interfaces/interfaces">`,
	` <group name="neighbors" yang='old-module:x/y/neighbors'>`,
	` <group name="neighbors">`,
	`<group name="summary">`,
	`<group name="summary" yang="example-os-17-3-4a-show-interfaces:show-interfaces/summary">`,
).Replace(inferTemplate)

func infer(t *testing.T, p *parser.Parser) *parser.InferResult {
	t.Helper()
	res, err := p.InferSchema(inferOpts)
	if err != nil {
		t.Fatalf("InferSchema: %v", err)
	}
	return res
}

// withFiles returns fsys with the inferred files written into it.
func withFiles(fsys fstest.MapFS, files []parser.File) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range fsys {
		out[k] = v
	}
	for _, f := range files {
		out[f.Path] = &fstest.MapFile{Data: f.Data}
	}
	return out
}

func TestInferSchemaWritesSchemaAndBinding(t *testing.T) {
	p := loadAt(t, inferParser(".", inferTemplate, inferSamples(), "idle"), ".")
	res := infer(t, p)
	if got := string(res.Schema); got != inferWantSchema {
		t.Errorf("schema:\n%s\nwant:\n%s", got, inferWantSchema)
	}
	if got := string(res.Template); got != inferWantTemplate {
		t.Errorf("template:\n%s\nwant:\n%s", got, inferWantTemplate)
	}
	if len(res.Files) != 2 || res.Files[0].Path != "schema.yang" || res.Files[1].Path != "template.ttp" ||
		!bytes.Equal(res.Files[0].Data, res.Schema) || !bytes.Equal(res.Files[1].Data, res.Template) {
		t.Errorf("files: %+v", res.Files)
	}
	// The engine never writes: the parser is unchanged.
	if string(p.Template) != inferTemplate || p.Schema != nil {
		t.Error("InferSchema changed the parser it was given")
	}
}

// TestInferSchemaPassesGate2OnEverySample checks the acceptance criterion
// directly: with the inferred files in place, gate 2 passes on every
// sample, the expect_empty one included, and so does Check's gate 2.
func TestInferSchemaPassesGate2OnEverySample(t *testing.T) {
	fsys := inferParser(".", inferTemplate, inferSamples(), "idle")
	res := infer(t, loadAt(t, fsys, "."))
	p := loadAt(t, withFiles(fsys, res.Files), ".")
	g2, err := p.Gate2()
	if err != nil {
		t.Fatal(err)
	}
	if !g2.Passed {
		t.Fatalf("gate 2 failed:\n%s", describe(g2.Failures))
	}
	if g2.Module != res.Module {
		t.Errorf("gate 2 module %q, want %q", g2.Module, res.Module)
	}
	check, err := p.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Samples) != 3 {
		t.Fatalf("want 3 samples, got %d", len(check.Samples))
	}
	for _, s := range check.Samples {
		if s.Gate2 == nil || !s.Gate2.Passed {
			t.Errorf("sample %s: gate 2 = %+v", s.Sample, s.Gate2)
		}
	}
}

func TestInferSchemaCleansNames(t *testing.T) {
	// "17.3.4a": the dots become dashes in the module name and namespace.
	p := loadAt(t, inferParser(".", inferTemplate, inferSamples(), "idle"), ".")
	res := infer(t, p)
	if res.Module != "example-os-17-3-4a-show-interfaces" {
		t.Errorf("module = %q", res.Module)
	}
	if res.Namespace != "urn:example:parsers:example-os:17-3-4a:show-interfaces" {
		t.Errorf("namespace = %q", res.Namespace)
	}
	if strings.Contains(string(res.Schema), "17.3") || regexp.MustCompile(`yang="[^"]*\.`).Match(res.Template) {
		t.Error("a dot survived into the schema or a yang= path, where gottp reads it as a separator")
	}
	m := p.Manifest
	m.Platform, m.SoftwareVersion = "Cisco IOS-XE", "15.2(4)M3"
	if got := parser.SchemaModuleName(m); got != "cisco-ios-xe-15-2-4-m3-show-interfaces" {
		t.Errorf("SchemaModuleName = %q", got)
	}
	if got := parser.SchemaNamespace("urn:gottp:parser", m); got != "urn:gottp:parser:cisco-ios-xe:15-2-4-m3:show-interfaces" {
		t.Errorf("SchemaNamespace = %q", got)
	}
}

// TestInferSchemaIsDeterministic runs the inferrer many times (Go's map
// order changes between runs) and once more on its own output: the bytes
// never change.
func TestInferSchemaIsDeterministic(t *testing.T) {
	fsys := inferParser(".", inferTemplate, inferSamples(), "idle")
	first := infer(t, loadAt(t, fsys, "."))
	for i := 0; i < 20; i++ {
		again := infer(t, loadAt(t, fsys, "."))
		for j := range first.Files {
			if again.Files[j].Path != first.Files[j].Path || !bytes.Equal(again.Files[j].Data, first.Files[j].Data) {
				t.Fatalf("run %d: %s differs", i, first.Files[j].Path)
			}
		}
	}
	// Inferring again from the inferred files changes nothing.
	again := infer(t, loadAt(t, withFiles(fsys, first.Files), "."))
	for j := range first.Files {
		if !bytes.Equal(again.Files[j].Data, first.Files[j].Data) {
			t.Fatalf("re-inferring changed %s:\n%s", first.Files[j].Path, again.Files[j].Data)
		}
	}
}

func TestInferSchemaPathsFollowTheParserFolder(t *testing.T) {
	dir := "example-os/17-3-4a/show-interfaces"
	res := infer(t, loadAt(t, inferParser(dir, inferTemplate, inferSamples(), "idle"), dir))
	if res.Files[0].Path != dir+"/schema.yang" || res.Files[1].Path != dir+"/template.ttp" {
		t.Errorf("paths: %s, %s", res.Files[0].Path, res.Files[1].Path)
	}
}

func TestInferSchemaRevisionIsOptional(t *testing.T) {
	p := loadAt(t, inferParser(".", inferTemplate, inferSamples(), "idle"), ".")
	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: "urn:gottp:parser"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Schema), "revision") {
		t.Errorf("no revision asked for, got:\n%s", res.Schema)
	}
}

// TestInferSchemaMandatoryAcrossSamples: a leaf in every record of one
// sample but missing from a record of another is optional; a group with
// no record anywhere still gets its list, every leaf optional.
func TestInferSchemaMandatoryAcrossSamples(t *testing.T) {
	tmpl := `<group name="peers">
peer {{ peer | IP | _start_ }} state {{ state }}
peer {{ peer | IP | _start_ }}
</group>
<group name="routes">
route {{ prefix | PREFIX }}
</group>
`
	samples := map[string]string{
		"a": "peer 192.0.2.1 state up\npeer 192.0.2.2 state down\n",
		"b": "peer 198.51.100.1\n",
	}
	res := infer(t, loadAt(t, inferParser(".", tmpl, samples), "."))
	schema := string(res.Schema)
	for _, want := range []string{
		"      leaf peer {\n        type ipv4-address;\n        mandatory true;\n      }\n",
		"      leaf state {\n        type string;\n      }\n",
		"    list routes {\n      leaf prefix {\n        type ipv4-prefix;\n      }\n    }\n",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schema lacks\n%s\ngot:\n%s", want, schema)
		}
	}
}

func TestInferSchemaFailsLoudly(t *testing.T) {
	cases := []struct {
		name, template string
		samples        map[string]string
		opts           *parser.InferOptions
		want           string
	}{
		{"no samples", inferTemplate, nil, nil, "no samples"},
		{"does not compile", "<group name=\"a\">\n{{ name }} {{ status }}\n", map[string]string{"a": "x 1\n"}, nil, "doesn't compile"},
		{"parse fails", "<macro>\ndef m(data):\n    fail(\"boom\")\n</macro>\n<group name=\"a\" macro=\"m\">\n{{ name }} {{ status }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "sample a"},
		{"unnamed group", "<group>\nx {{ a }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "named with a plain identifier"},
		{"path name", "<group name=\"a.b\">\nx {{ a }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "named with a plain identifier"},
		{"dynamic name", "<group name=\"{{ a }}\">\nx {{ a }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "named with a plain identifier"},
		{"double star", "<group name=\"a**\">\nx {{ a }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "named with a plain identifier"},
		{"data group in a void group", "<group void=\"\">\nhdr {{ _start_ }}\n<group name=\"d\">\nx {{ a }}\n</group>\n</group>\n", map[string]string{"a": "hdr\nx 1\n"}, nil, "inside void group"},
		{"untraceable output key", "<macro>\ndef m(data):\n    data[\"extra\"] = 1\n    return data\n</macro>\n<group name=\"a\" macro=\"m\">\nx {{ v }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, `"extra"`},
		{"no data group", "<group void=\"\">\nhdr {{ _start_ }}\n</group>\n", map[string]string{"a": "hdr\n"}, nil, "no data group"},
		{"conflicting types", "<group name=\"a\">\nx {{ v | to_int }}\ny {{ v }}\n</group>\n", map[string]string{"a": "x 1\n"}, nil, "on another"},
		{"bad namespace base", inferTemplate, inferSamples(), &parser.InferOptions{NamespaceBase: "urn:a b"}, "namespace base"},
		{"bad revision", inferTemplate, inferSamples(), &parser.InferOptions{NamespaceBase: "urn:x", Revision: "2026-13-01"}, "revision"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := inferOpts
			if c.opts != nil {
				opts = *c.opts
			}
			p := loadAt(t, inferParser(".", c.template, c.samples), ".")
			_, err := p.InferSchema(opts)
			var ie *parser.InferError
			if !errors.As(err, &ie) {
				t.Fatalf("want an *InferError, got %v", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q doesn't say %q", err, c.want)
			}
		})
	}
}

// TestInferSchemaProofFailsLoudly: to_int leaves a value it can't convert
// as text, so the int64 leaf the template claims fails gate 2, and the
// inferrer returns the gate 2 failures instead of a schema.
func TestInferSchemaProofFailsLoudly(t *testing.T) {
	tmpl := "<group name=\"ports\">\nport {{ n | to_int }}\n</group>\n"
	p := loadAt(t, inferParser(".", tmpl, map[string]string{"a": "port 1\nport auto\n"}), ".")
	_, err := p.InferSchema(inferOpts)
	var ie *parser.InferError
	if !errors.As(err, &ie) {
		t.Fatalf("want an *InferError, got %v", err)
	}
	if len(ie.Failures) == 0 || ie.Failures[0].Rule != parser.RuleYANGError || ie.Failures[0].Sample != "a" {
		t.Fatalf("want a yang-error on sample a, got %v", err)
	}
}
