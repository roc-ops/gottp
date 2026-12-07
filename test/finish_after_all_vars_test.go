package test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestFinishAfterAllMatchedParseVars: a chain= held in a variable the parse
// passes (AddVars, TTP's vars=) can make the parse match every group of an
// input before it finishes any, as one in <vars> does (#227). The wanted
// results are Python TTP 0.10.1's, with ttp(vars=...).
func TestFinishAfterAllMatchedParseVars(t *testing.T) {
	tests := []struct {
		name, template, data string
		vars                 map[string]interface{}
		want                 string
	}{
		{
			name:     "count after set",
			template: "<group name=\"a\" chain=\"ch\">\na {{ x }}\n</group>\n<group name=\"b\">\nb {{ y | count(var=\"v\") }}\n</group>\n",
			data:     "a 1\nb 2\nb 3\n",
			vars:     map[string]interface{}{"ch": "set('v', 'n')"},
			want:     `[[{"a":{"n":2,"x":"1"},"b":[{"y":"2"},{"y":"3"}]}]]`,
		},
		{
			name:     "record read by a text-less set",
			template: "<group name=\"a\" chain=\"ch\">\na {{ x }}\n</group>\n<group name=\"b\">\nb {{ y }}\n {{ z | set(\"v\") }}\n</group>\n",
			data:     "a 1\nb 2\n",
			vars:     map[string]interface{}{"ch": "record('x','v')"},
			want:     `[[{"a":{"x":"1"},"b":{"y":"2","z":"v"}}]]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := gottp.NewParser()
			p.AddVars(tt.vars)
			if err := p.AddTemplate(tt.template); err != nil {
				t.Fatal(err)
			}
			if err := p.AddInput(tt.data, gottp.DefaultInputName); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(p.Result())
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != tt.want {
				t.Errorf("got %s, want %s", b, tt.want)
			}
		})
	}
}
