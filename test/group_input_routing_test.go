package test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// Input routing through the map API (#197, #209): CompiledTemplate.Parse
// and ParseStream pick an input's groups as Python TTP's
// _input_class.extract_groups does. The gottp-repros/issue197_* and
// issue209_* cases check the Python-style API against TTP 0.10.1; these
// check the map API, whose wants are TTP's for the same inputs added in
// gottp's input order (template inputs first, then the others by name).
func TestGroupInputRoutingMapAPI(t *testing.T) {
	const issue = "<group name=\"g\" input=\"x\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n"
	for _, tt := range []struct {
		name       string
		tpl        string
		inputs     gottp.Inputs
		want       string
		wantStream string // group paths and records ParseStream emits, in order
	}{
		{
			// #197's repro: ttp.add_input("i a", "x"); add_input("i b", "y")
			// gives [[{"g":{"n":"a"}},{"h":{"m":"b"}}]].
			name:       "group input= takes the input from the others",
			tpl:        issue,
			inputs:     gottp.Inputs{"x": "i a\n", "y": "i b\n"},
			want:       `[{"g":{"n":"a"}},{"h":{"m":"b"}}]`,
			wantStream: `[["g",{"n":"a"}],["h",{"m":"b"}]]`,
		},
		{
			name:       "per_template",
			tpl:        "<template results=\"per_template\">\n" + issue + "</template>\n",
			inputs:     gottp.Inputs{"x": "i a\n", "y": "i b\n"},
			want:       `{"g":{"n":"a"},"h":{"m":"b"}}`,
			wantStream: `[["g",{"n":"a"}],["h",{"m":"b"}]]`,
		},
		{
			// #209: TTP reads input="" as [""], an input no data has.
			name:       "empty input= parses nothing",
			tpl:        "<group name=\"g\" input=\"\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n",
			inputs:     gottp.Inputs{"Default_Input": "i a\n"},
			want:       `[{"h":{"m":"a"}}]`,
			wantStream: `[["h",{"m":"a"}]]`,
		},
		{
			// Passed data under a tag's name fills the tag's input, so it
			// keeps the tag's groups= (KNOWN_DIFFERENCES.md: TTP's add_input
			// would add groups=["all"]). y has no tag: every group.
			name:       "data under a tag's name keeps its groups=",
			tpl:        "<input name=\"x\" load=\"text\" groups=\"g\">i z</input>\n<group name=\"g\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n",
			inputs:     gottp.Inputs{"x": "i a\n", "y": "i b\n"},
			want:       `[{"g":{"n":"a"}},{"g":{"n":"b"},"h":{"m":"b"}}]`,
			wantStream: `[["g",{"n":"a"}],["g",{"n":"b"}],["h",{"m":"b"}]]`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ct.Parse(tt.inputs, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(got)
			if string(b) != tt.want {
				t.Errorf("Parse = %s, want %s", b, tt.want)
			}

			var stream [][]interface{}
			err = ct.ParseStream(tt.inputs, nil, nil, func(record map[string]interface{}, _ [2]int, groupPath string) error {
				stream = append(stream, []interface{}{groupPath, record})
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			b, _ = json.Marshal(stream)
			if string(b) != tt.wantStream {
				t.Errorf("ParseStream = %s, want %s", b, tt.wantStream)
			}
		})
	}
}
