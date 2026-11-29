package test

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/roc-ops/gottp"
)

// Input routing through the map API (#197, #209): CompiledTemplate.Parse
// and ParseStream pick an input's groups as Python TTP's
// _input_class.extract_groups does. The gottp-repros/issue197_* and
// issue209_* cases check the Python-style API against TTP 0.10.1; these
// check the map API, whose wants are TTP's for the same inputs added in
// gottp's input order (template inputs first, then the others by name).
//
// The issue197_child_templates_* cases route within each child <template>,
// as TTP does. record.py's repros can't express them (TTP's add_input
// reaches child templates only with template_name="_all_", and the repros
// have one input), so their wants are hard-coded from TTP 0.10.1, given in
// the comments, with each list API input added with template_name="_all_".
// gottp merges the child templates' results into one (#77), so only which
// records exist is TTP's; they also run through NewParser/AddInput
// (wantPython).
func TestGroupInputRoutingMapAPI(t *testing.T) {
	const issue = "<group name=\"g\" input=\"x\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n"
	const childInput = "<template>\n<template name=\"t1\">\n" + issue + "</template>\n" +
		"<template name=\"t2\">\n<group name=\"k\">\ni {{ k }}\n</group>\n</template>\n</template>\n"
	const childGroups = "<template>\n<template name=\"t1\">\n" +
		"<input name=\"x\" load=\"text\" groups=\"h\">i z</input>\n" +
		"<group name=\"g\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n</template>\n" +
		"<template name=\"t2\">\n<group name=\"k\" input=\"x\">\ni {{ k }}\n</group>\n" +
		"<group name=\"j\">\ni {{ j }}\n</group>\n</template>\n</template>\n"
	for _, tt := range []struct {
		name       string
		tpl        string
		inputs     gottp.Inputs
		want       string
		wantStream string // group paths and records ParseStream emits, in order
		// wantPython, when set, is the result of NewParser with inputs
		// added by name.
		wantPython string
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
		{
			// t1's g input="x" takes x from t1's h only: t2's k still
			// parses x. TTP: [[{"g":{"n":"a"}},{"h":{"m":"b"}}],
			// [{"k":{"k":"a"}},{"k":{"k":"b"}}]].
			name:       "issue197_child_templates_group_input",
			tpl:        childInput,
			inputs:     gottp.Inputs{"x": "i a\n", "y": "i b\n"},
			want:       `[{"g":{"n":"a"},"k":{"k":"a"}},{"h":{"m":"b"},"k":{"k":"b"}}]`,
			wantStream: `[["g",{"n":"a"}],["h",{"m":"b"}],["k",{"k":"a"}],["k",{"k":"b"}]]`,
			wantPython: `[[{"g":{"n":"a"},"k":{"k":"a"}},{"h":{"m":"b"},"k":{"k":"b"}}]]`,
		},
		{
			// t1's <input name="x" groups="h"> is t1's alone: t2's k
			// input="x" has no data and t2's j doesn't see it. TTP:
			// [[{"h":{"m":"z"}}],[]].
			name:       "issue197_child_templates_input_groups",
			tpl:        childGroups,
			want:       `[{"h":{"m":"z"}}]`,
			wantStream: `[["h",{"m":"z"}]]`,
			wantPython: `[[{"h":{"m":"z"}}]]`,
		},
		{
			// A passed y reaches every group without input= in both
			// templates. TTP: [[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"}}],
			// [{"j":{"j":"b"}}]].
			name:       "issue197_child_templates_input_groups_passed_input",
			tpl:        childGroups,
			inputs:     gottp.Inputs{"y": "i b\n"},
			want:       `[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"},"j":{"j":"b"}}]`,
			wantStream: `[["g",{"n":"b"}],["h",{"m":"z"}],["h",{"m":"b"}],["j",{"j":"b"}]]`,
			wantPython: `[[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"},"j":{"j":"b"}}]]`,
		},
		{
			// A passed x joins t1's tag data (add_input adds groups all
			// there) and is t2's k's. TTP: [[{"g":{"n":"z"},"h":{"m":"z"}},
			// {"g":{"n":"a"},"h":{"m":"a"}}],[{"k":{"k":"a"}}]]. The map
			// API's x fills t1's tag instead (KNOWN_DIFFERENCES.md), so
			// keeps its groups="h"; t2 has no tag x.
			name:       "issue197_child_templates_input_groups_passed_tag_input",
			tpl:        childGroups,
			inputs:     gottp.Inputs{"x": "i a\n"},
			want:       `[{"h":{"m":"a"},"k":{"k":"a"}}]`,
			wantStream: `[["h",{"m":"a"}],["k",{"k":"a"}]]`,
			wantPython: `[[{"g":{"n":"z"},"h":{"m":"z"}},{"g":{"n":"a"},"h":{"m":"a"},"k":{"k":"a"}}]]`,
		},
		{
			// groups= names a group by its path split on the template's
			// pathchar and joined with ".". TTP: [[{"a":{"b":{"n":"z"}}}]];
			// gottp ignores pathchar in result paths, so the record is
			// under "a/b", but c doesn't parse x, as in TTP.
			name:       "input groups= matches a pathchar path",
			tpl:        "<template pathchar=\"/\">\n<input name=\"x\" load=\"text\" groups=\"a.b\">i z</input>\n<group name=\"a/b\">\ni {{ n }}\n</group>\n<group name=\"c\">\ni {{ m }}\n</group>\n</template>\n",
			want:       `[{"a/b":{"n":"z"}}]`,
			wantStream: `[["a/b",{"n":"z"}]]`,
			wantPython: `[[{"a/b":{"n":"z"}}]]`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.inputs == nil {
				tt.inputs = gottp.Inputs{}
			}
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

			if tt.wantPython == "" {
				return
			}
			p := gottp.NewParser()
			if err := p.AddTemplate(tt.tpl); err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(tt.inputs))
			for name := range tt.inputs {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				p.AddInput(tt.inputs[name], name)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			b, _ = json.Marshal(p.Result())
			if string(b) != tt.wantPython {
				t.Errorf("NewParser = %s, want %s", b, tt.wantPython)
			}
		})
	}
}
