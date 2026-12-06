package parser_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/parser"
)

// inferred loads the parser in f, infers its schema, writes the files into
// f, and returns the result and the parser reloaded with them.
func inferred(t *testing.T, f fstest.MapFS) (*parser.InferResult, *parser.Parser) {
	t.Helper()
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example:parsers", Revision: "2026-12-03"})
	if err != nil {
		var ie *parser.InferError
		if errors.As(err, &ie) {
			t.Fatalf("InferSchema: %v %+v", err, ie.Failures)
		}
		t.Fatalf("InferSchema: %v", err)
	}
	for _, file := range res.Files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	q, err := parser.Load(f, ".")
	if err != nil {
		t.Fatalf("the parser with the inferred files doesn't load: %v", err)
	}
	return res, q
}

// The schema inferrer infers a multi-input parser's schema from its
// template and every sample set, each parsed as a set of captures: one
// container named after the command stem holding every input's top-level
// groups, each bound with yang=, input= kept. Gate 2 then passes on every
// set, and the approved set still compares equal. A leaf is mandatory only
// when every record across every set has it: edge-2's version capture has
// no uptime line, so dev and uptime aren't.
func TestInferSchemaMultiInput(t *testing.T) {
	f := multiInputParser(t)
	res, p := inferred(t, f)
	wantSchema := `module example-os-1-2-3-a-interfaces-with-version {
  yang-version 1.1;
  namespace "urn:example:parsers:example-os:1-2-3-a:interfaces-with-version";
  prefix example-os-1-2-3-a-interfaces-with-version;

  revision 2026-12-03;

  container interfaces-with-version {
    config false;
    list interfaces {
      leaf ip {
        type string;
        mandatory true;
      }
      leaf name {
        type string;
        mandatory true;
      }
      leaf status {
        type string;
        mandatory true;
      }
    }
    list ver {
      leaf dev {
        type string;
      }
      leaf uptime {
        type string;
      }
      leaf version {
        type string;
        mandatory true;
      }
    }
  }
}
`
	if string(res.Schema) != wantSchema {
		t.Errorf("schema:\n%s\nwant:\n%s", res.Schema, wantSchema)
	}
	wantTmpl := `<group name="interfaces*" input="interfaces" yang="example-os-1-2-3-a-interfaces-with-version:interfaces-with-version/interfaces">
{{ name }} {{ ip }} {{ status }}
</group>
<group name="ver" input="version" yang="example-os-1-2-3-a-interfaces-with-version:interfaces-with-version/ver">
Example OS Software, Version {{ version }}
{{ dev }} uptime is {{ uptime | ORPHRASE }}
</group>
`
	if string(res.Template) != wantTmpl {
		t.Errorf("template:\n%s\nwant:\n%s", res.Template, wantTmpl)
	}
	g2, err := runGate2(t, p)
	if err != nil || !g2.Passed {
		t.Fatalf("gate 2 after infer: %v %+v", err, g2)
	}
	cr, err := p.Check()
	if err != nil || len(cr.Samples) != 2 || cr.Samples[0].Status != parser.StatusPass || cr.Samples[0].Gate2 == nil || !cr.Samples[0].Gate2.Passed || cr.Samples[1].Status != parser.StatusUnapproved {
		t.Fatalf("check after infer: %v %+v", err, cr)
	}
	// Re-inferring changes nothing.
	again, _ := inferred(t, f)
	if string(again.Schema) != string(res.Schema) || string(again.Template) != string(res.Template) {
		t.Errorf("re-inferring changed the files")
	}
}

// similarShapes is a multi-input parser whose two inputs have the same
// record shape. names are the top-level groups' names, for inputs a and b.
func similarShapes(nameA, nameB string) fstest.MapFS {
	manifest := `format_version: 2
platform: Example OS
software_version: 1.2(3)A
name: peers on both sides
command_stem: peers-on-both-sides
inputs:
  a: show peers left
  b: show peers right
provenance:
  generator: human
samples:
  s1:
    software_version: 1.2(3)A
    version_source: asserted
`
	tmpl := `<group name="` + nameA + `" input="a">
{{ peer }} {{ state }}
</group>
<group name="` + nameB + `" input="b">
{{ peer }} {{ state }} {{ uptime }}
</group>
`
	return fstest.MapFS{
		"manifest.yaml":    {Data: []byte(manifest)},
		"template.ttp":     {Data: []byte(tmpl)},
		"samples/s1/a.txt": {Data: []byte("192.0.2.1 up\n192.0.2.2 down\n")},
		"samples/s1/b.txt": {Data: []byte("198.51.100.1 up 3d\n")},
	}
}

// Two inputs with the same record shape keep their own lists: the
// inferrer never merges top-level groups of different inputs.
func TestInferSchemaMultiInputNoMerge(t *testing.T) {
	res, p := inferred(t, similarShapes("left*", "right*"))
	s := string(res.Schema)
	for _, want := range []string{"    list left {\n", "    list right {\n", "container peers-on-both-sides {"} {
		if !strings.Contains(s, want) {
			t.Errorf("schema has no %q:\n%s", want, s)
		}
	}
	// left's records have no uptime: merged, uptime would be in its list.
	left := s[strings.Index(s, "list left"):strings.Index(s, "list right")]
	if strings.Contains(left, "uptime") {
		t.Errorf("list left has right's leaf uptime:\n%s", s)
	}
	for _, want := range []string{`input="a" yang="example-os-1-2-3-a-peers-on-both-sides:peers-on-both-sides/left"`, `input="b" yang="example-os-1-2-3-a-peers-on-both-sides:peers-on-both-sides/right"`} {
		if !strings.Contains(string(res.Template), want) {
			t.Errorf("template has no %q:\n%s", want, res.Template)
		}
	}
	if g2, err := runGate2(t, p); err != nil || !g2.Passed {
		t.Fatalf("gate 2 after infer: %v %+v", err, g2)
	}
}

// Top-level groups of different inputs that share a name are refused
// loudly, before anything is merged; gate 2 refuses them too
// (input-group-name).
func TestInferSchemaMultiInputSharedName(t *testing.T) {
	p, err := parser.Load(similarShapes("peers*", "peers*"), ".")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example:parsers"})
	var ie *parser.InferError
	if !errors.As(err, &ie) {
		t.Fatalf("err = %v, want an *InferError", err)
	}
	for _, want := range []string{`"peers"`, `input="a"`, `input="b"`, "template line 1", "template line 4"} {
		if !strings.Contains(ie.Message, want) {
			t.Errorf("message %q has no %q", ie.Message, want)
		}
	}
}

// Two top-level groups of the same input with one name are one list, as
// in a single-command parser.
func TestInferSchemaMultiInputSameInputSameName(t *testing.T) {
	f := similarShapes("left*", "right*")
	f["template.ttp"] = &fstest.MapFile{Data: []byte(`<group name="left*" input="a">
{{ peer }} {{ state }}
</group>
<group name="left*" input="a">
peer {{ peer }} is {{ state }}
</group>
<group name="right*" input="b">
{{ peer }} {{ state }} {{ uptime }}
</group>
`)}
	f["samples/s1/a.txt"] = &fstest.MapFile{Data: []byte("192.0.2.1 up\npeer 192.0.2.3 is down\n")}
	res, p := inferred(t, f)
	if n := strings.Count(string(res.Schema), "list left {"); n != 1 {
		t.Errorf("schema has %d lists left:\n%s", n, res.Schema)
	}
	if g2, err := runGate2(t, p); err != nil || !g2.Passed {
		t.Fatalf("gate 2 after infer: %v %+v", err, g2)
	}
}

// A multi-input parser whose template doesn't route every top-level group
// to one declared input is refused before anything is inferred: the
// inferrer couldn't tell which input the group's records come from.
func TestInferSchemaMultiInputUnroutedGroup(t *testing.T) {
	f := similarShapes("left*", "right*")
	f["template.ttp"] = &fstest.MapFile{Data: []byte(`<group name="left*" input="a">
{{ peer }} {{ state }}
</group>
<group name="right*">
{{ peer }} {{ state }} {{ uptime }}
</group>
`)}
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example:parsers"})
	var ie *parser.InferError
	if !errors.As(err, &ie) {
		t.Fatalf("err = %v, want an *InferError", err)
	}
	if !strings.Contains(ie.Message, "right") || !strings.Contains(ie.Message, "template line 4") || !strings.Contains(ie.Message, parser.RuleInputRouting) {
		t.Errorf("message = %q", ie.Message)
	}
}

// A multi-input parser whose template has an <input> tag is refused before
// anything is inferred, even when every top-level group is routed: the tag
// adds or reorders inputs, so the inferrer couldn't tell which input a
// group's records come from.
func TestInferSchemaMultiInputInputTag(t *testing.T) {
	f := similarShapes("left*", "right*")
	f["template.ttp"] = &fstest.MapFile{Data: []byte(`<input name="a" load="text">
192.0.2.9 up
</input>
<group name="left*" input="a">
{{ peer }} {{ state }}
</group>
<group name="right*" input="b">
{{ peer }} {{ state }} {{ uptime }}
</group>
`)}
	p, err := parser.Load(f, ".")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: "urn:example:parsers"})
	var ie *parser.InferError
	if !errors.As(err, &ie) {
		t.Fatalf("err = %v, want an *InferError (result %+v)", err, res)
	}
	if !strings.Contains(ie.Message, "<input> tag") || !strings.Contains(ie.Message, parser.RuleInputRouting) {
		t.Errorf("message = %q", ie.Message)
	}
}
