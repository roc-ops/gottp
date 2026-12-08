package test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestEmptyDefaultInput checks #470: an empty (0-byte) Default_Input parses
// to [], as Python TTP's ttp(data="") does (it never adds the input), while
// "\n" keeps its {} and a named empty input (TTP's add_input("",
// input_name=...)) keeps its {}.
func TestEmptyDefaultInput(t *testing.T) {
	tmpl := "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	c, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   gottp.Inputs
		want string
	}{
		{"empty", gottp.Inputs{"Default_Input": ""}, `[]`},
		{"newline", gottp.Inputs{"Default_Input": "\n"}, `[{}]`},
		{"blank", gottp.Inputs{"Default_Input": " "}, `[{}]`},
		{"none", gottp.Inputs{}, `[]`},
		{"named empty", gottp.Inputs{"a": ""}, `[{}]`},
		{"empty default and data", gottp.Inputs{"Default_Input": "", "b": "Gi1 192.0.2.1 up"}, `[{"interface":[{"ip":"192.0.2.1","name":"Gi1","status":"up"}]}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := c.Parse(tc.in, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(r)
			if string(b) != tc.want {
				t.Errorf("Parse(%q) = %s, want %s", tc.in, b, tc.want)
			}
			//lint:ignore SA1019 tests the Runtime API, deprecated only for registering macros
			r, err = c.NewRuntime().Parse(tc.in, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := json.Marshal(r); string(b) != tc.want {
				t.Errorf("Runtime.Parse(%q) = %s, want %s", tc.in, b, tc.want)
			}
		})
	}
}

// TestEmptyDefaultInputPythonParser checks that the Python-API parser keeps
// TTP's add_input("") behaviour: the input is added and gives {}.
func TestEmptyDefaultInputPythonParser(t *testing.T) {
	p := gottp.NewParser()
	if err := p.AddTemplate("<group name=\"g\">\nx {{ x }}\n</group>\n"); err != nil {
		t.Fatal(err)
	}
	if err := p.AddInput("", "Default_Input"); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p.Result()); string(b) != `[[{}]]` {
		t.Errorf("Result() = %s, want [[{}]]", b)
	}
}
