package python

import (
	"encoding/json"
	"testing"
)

// When a template's parse or output fails, Parse returns the error and the
// templates keep the results Python TTP stores before it raises: TTP
// parses every template, storing each one's results, and then runs each
// template's outputs, storing what they return.
func TestParseErrorKeepsEarlierTemplatesResults(t *testing.T) {
	add := func(p *Parser, name, tpl string) {
		t.Helper()
		if err := p.AddTemplateWithOptions(tpl, &TemplateOptions{Name: name}); err != nil {
			t.Fatal(err)
		}
		if err := p.AddInputWithOptions("i 1\n", &InputOptions{TemplateName: name}); err != nil {
			t.Fatal(err)
		}
	}
	result := func(p *Parser) string {
		b, err := json.Marshal(p.Result())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// The second template's parse raises: the first keeps its results, the
	// second has none.
	p := NewParser()
	add(p, "one", "<group name=\"a\">\ni {{ n }}\n</group>")
	add(p, "two", "<group name=\"b\">\ni {{ n | to_int | contains(\"1\") }}\n</group>")
	if err := p.Parse(); err == nil {
		t.Fatal("Parse succeeded, want the TypeError")
	}
	if got, want := result(p), `[[{"a":{"n":"1"}}],[]]`; got != want {
		t.Errorf("after a parse error, Result() = %s, want %s (TTP's)", got, want)
	}

	// The second template's output raises: the first has its outputs'
	// results, the second those of its outputs before the one that failed,
	// and the third its parse's.
	p = NewParser()
	add(p, "one", "<group name=\"a\">\ni {{ n }}\n</group>\n<output format=\"json\" indent=\"0\"/>")
	add(p, "two", "<macro>\ndef boom(data):\n    return 1 // 0\n</macro>\n<group name=\"b\">\ni {{ n }}\n</group>\n<output format=\"yaml\"/>\n<output macro=\"boom\"/>")
	add(p, "three", "<group name=\"c\">\ni {{ n }}\n</group>\n<output format=\"json\"/>")
	if err := p.Parse(); err == nil {
		t.Fatal("Parse succeeded, want the macro's error")
	}
	r := p.Result()
	if len(r) != 3 {
		t.Fatalf("Result() = %v, want three templates' results", r)
	}
	if s, ok := r[0].(string); !ok || s == "" {
		t.Errorf("first template: %#v, want its json output's text", r[0])
	}
	if s, ok := r[1].(string); !ok || s != "- b:\n    n: '1'\n" {
		t.Errorf("second template: %#v, want its yaml output's text", r[1])
	}
	if b, _ := json.Marshal(r[2]); string(b) != `[{"c":{"n":"1"}}]` {
		t.Errorf("third template: %s, want its parse's results, before its outputs", b)
	}
}
