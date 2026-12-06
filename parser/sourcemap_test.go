package parser_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #620: Parse and ParseInputs with ParseOptions.SourceMap return the
// output's source map in the published shape, each match with its
// template line; without the option there is none.
func TestParseSourceMap(t *testing.T) {
	p := fixture{template: ifTemplate, schema: ifSchema, samples: map[string]string{"edge-1": ifSample}}.load(t)
	res, err := p.Parse("new-capture", []byte("Gi0/5 203.0.113.9 up\nGi0/6 192.0.2.6 down\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.SourceMap != nil {
		t.Fatalf("source map without ParseOptions.SourceMap: %+v", res.SourceMap)
	}
	if b, _ := json.Marshal(res); strings.Contains(string(b), `"source_map"`) {
		t.Errorf("JSON has source_map without the option: %s", b)
	}

	res, err = p.Parse("new-capture", []byte("Gi0/5 203.0.113.9 up\nGi0/6 192.0.2.6 down\n"), &parser.ParseOptions{SourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", res)
	sm := res.SourceMap
	if sm == nil || len(sm.Inputs) != 1 || sm.Inputs[0].Input != "" || len(sm.Inputs[0].Lines) != 3 {
		t.Fatalf("source map: %+v", sm)
	}
	l0 := sm.Inputs[0].Lines[0]
	want := parser.SourceMapMatch{
		Group: "interface*", PatternIndex: 0, TemplateLine: 2, StartCol: 0, EndCol: 20,
		Variables:  map[string]parser.SourceMapSpan{"name": {0, 5}, "ip": {6, 17}, "status": {18, 20}},
		ResultKeys: []parser.ResultKey{{Key: "interface"}, {Index: 0, IsIndex: true}},
	}
	if l0.Line != 1 || !l0.Matched || len(l0.Matches) != 1 || !equalMatch(l0.Matches[0], want) {
		t.Errorf("line 1: %+v, want %+v", l0, want)
	}
	if l1 := sm.Inputs[0].Lines[1]; l1.Line != 2 || l1.Matches[0].TemplateLine != 2 || !keysAre(l1.Matches[0].ResultKeys, `["interface",1]`) {
		t.Errorf("line 2: %+v", l1)
	}
	if l2 := sm.Inputs[0].Lines[2]; l2.Line != 3 || l2.Matched || l2.Matches == nil || len(l2.Matches) != 0 {
		t.Errorf("last, empty line: %+v", l2)
	}
}

func TestParseInputsSourceMap(t *testing.T) {
	p, err := parser.Load(withSchema(t), ".")
	if err != nil {
		t.Fatal(err)
	}
	set := map[string][]byte{"interfaces": []byte("Gi0/3 203.0.113.9 up\n"), "version": []byte("Example OS Software, Version 1.2(3)A\n")}
	pr, err := p.ParseInputs("lab", set, &parser.ParseOptions{SourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	checkResultFits(t, pr)
	sm := pr.SourceMap
	if sm == nil || len(sm.Inputs) != 2 || sm.Inputs[0].Input != "interfaces" || sm.Inputs[1].Input != "version" {
		t.Fatalf("source map: %+v", sm)
	}
	tmpl := templateLines(p)
	for _, in := range sm.Inputs {
		m := in.Lines[0].Matches
		if len(m) != 1 || m[0].TemplateLine == 0 {
			t.Fatalf("input %s line 1: %+v", in.Input, in.Lines[0])
		}
		t.Logf("%s line 1 -> template line %d: %s", in.Input, m[0].TemplateLine, tmpl[m[0].TemplateLine-1])
	}
	if got := sm.Inputs[0].Lines[0].Matches[0]; got.Group != "interfaces*" || !keysAre(got.ResultKeys, `["interfaces",0]`) {
		t.Errorf("interfaces line 1: %+v", got)
	}
	if got := sm.Inputs[1].Lines[0].Matches[0]; got.Group != "ver" || got.PatternIndex != 0 {
		t.Errorf("version line 1: %+v", got)
	}
	// The template lines are those the template has the patterns on.
	if got, want := tmpl[sm.Inputs[1].Lines[0].Matches[0].TemplateLine-1], "Example OS Software, Version {{ version }}"; got != want {
		t.Errorf("version line 1 maps to template line %q, want %q", got, want)
	}
}

// A {{ _headers_ }} template's header row is matched (#431), so a parser
// whose template reads a table passes gate 1, and the source map shows the
// header row mapped to the _headers_ line.
func TestParseSourceMapHeaders(t *testing.T) {
	const tmpl = "<group name=\"ports*\">\nPort    Name    Status {{ _headers_ }}\n</group>\n"
	p := fixture{template: tmpl, samples: map[string]string{"edge-1": "Port    Name    Status\nGi0/1   up1     up\n"}}.load(t)
	res, err := p.Parse("table", []byte("Port    Name    Status\nGi0/2   up2     down\n"), &parser.ParseOptions{SourceMap: true})
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, "", res)
	for _, f := range res.Sample.Gate1.Failures {
		if f.Rule == parser.RuleUnmatchedLine {
			t.Errorf("gate 1 reports an unmatched line: %+v", f)
		}
	}
	h := res.SourceMap.Inputs[0].Lines[0]
	if !h.Matched || len(h.Matches) != 1 || h.Matches[0].TemplateLine != 2 || len(h.Matches[0].Variables) != 0 || !keysAre(h.Matches[0].ResultKeys, `[]`) {
		t.Errorf("header row: %+v", h)
	}
}

func equalMatch(a, b parser.SourceMapMatch) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// templateLines returns p's template's lines.
func templateLines(p *parser.Parser) []string {
	return strings.Split(string(p.Template), "\n")
}

// keysAre reports whether keys are, as JSON, want.
func keysAre(keys []parser.ResultKey, want string) bool {
	b, _ := json.Marshal(keys)
	return string(b) == want
}
