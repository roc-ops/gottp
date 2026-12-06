package gottp

import (
	"encoding/json"
	"testing"
)

// TestEmptyDefaultInput checks #470: an empty (0-byte) Default_Input parses
// to [], as Python TTP's ttp(data="") does (it never adds the input), while
// "\n" keeps its {} and a named empty input (TTP's add_input("",
// input_name=...)) keeps its {}.
func TestEmptyDefaultInput(t *testing.T) {
	tmpl := "<group name=\"interface*\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
	c, err := CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   Inputs
		want string
	}{
		{"empty", Inputs{"Default_Input": ""}, `[]`},
		{"newline", Inputs{"Default_Input": "\n"}, `[{}]`},
		{"blank", Inputs{"Default_Input": " "}, `[{}]`},
		{"none", Inputs{}, `[]`},
		{"named empty", Inputs{"a": ""}, `[{}]`},
		{"empty default and data", Inputs{"Default_Input": "", "b": "Gi1 192.0.2.1 up"}, `[{"interface":[{"ip":"192.0.2.1","name":"Gi1","status":"up"}]}]`},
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
	p := NewParser()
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
