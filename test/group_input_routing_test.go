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
// Each child template has its own results, as in TTP (#77), so the wants
// are TTP's where gottp's map API routes as TTP does; they also run
// through NewParser/AddInput (wantPython).
func TestGroupInputRoutingMapAPI(t *testing.T) {
	const issue = "<group name=\"g\" input=\"x\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n"
	const childInput = "<template>\n<template name=\"t1\">\n" + issue + "</template>\n" +
		"<template name=\"t2\">\n<group name=\"k\">\ni {{ k }}\n</group>\n</template>\n</template>\n"
	const childGroups = "<template>\n<template name=\"t1\">\n" +
		"<input name=\"x\" load=\"text\" groups=\"h\">i z</input>\n" +
		"<group name=\"g\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n</template>\n" +
		"<template name=\"t2\">\n<group name=\"k\" input=\"x\">\ni {{ k }}\n</group>\n" +
		"<group name=\"j\">\ni {{ j }}\n</group>\n</template>\n</template>\n"
	// Two child templates with same-named <input> tags: each tag's data is
	// its own template's.
	const childSameName = "<template>\n<template name=\"t1\">\n" +
		"<input name=\"x\" load=\"text\" groups=\"c\">i one</input>\n" +
		"<group name=\"c\">\ni {{ c }}\n</group>\n<group name=\"d\">\ni {{ d }}\n</group>\n</template>\n" +
		"<template name=\"t2\">\n<input name=\"x\" load=\"text\">i two</input>\n" +
		"<group name=\"e\" input=\"x\">\ni {{ e }}\n</group>\n</template>\n</template>\n"
	const childSameNameGroups = "<template>\n<template name=\"t1\">\n" +
		"<input name=\"x\" load=\"text\" groups=\"c\">i one</input>\n" +
		"<group name=\"c\">\ni {{ c }}\n</group>\n<group name=\"d\">\ni {{ d }}\n</group>\n</template>\n" +
		"<template name=\"t2\">\n<input name=\"x\" load=\"text\" groups=\"d\">i two</input>\n" +
		"<group name=\"c\">\ni {{ c }}\n</group>\n<group name=\"d\">\ni {{ d }}\n</group>\n</template>\n</template>\n"
	// Two same-named <input> tags in one template (#241).
	const sameName = "<input name=\"x\" load=\"text\" groups=\"c\">i one</input>\n" +
		"<input name=\"x\" load=\"text\" groups=\"d\">i two</input>\n" +
		"<group name=\"c\">\ni {{ c }}\n</group>\n<group name=\"d\">\ni {{ d }}\n</group>\n" +
		"<group name=\"e\">\ni {{ e }}\n</group>\n"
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
			want:       `[[{"g":{"n":"a"}},{"h":{"m":"b"}}],[{"k":{"k":"a"}},{"k":{"k":"b"}}]]`,
			wantStream: `[["g",{"n":"a"}],["h",{"m":"b"}],["k",{"k":"a"}],["k",{"k":"b"}]]`,
			wantPython: `[[{"g":{"n":"a"}},{"h":{"m":"b"}}],[{"k":{"k":"a"}},{"k":{"k":"b"}}]]`,
		},
		{
			// t1's <input name="x" groups="h"> is t1's alone: t2's k
			// input="x" has no data and t2's j doesn't see it. TTP:
			// [[{"h":{"m":"z"}}],[]].
			name:       "issue197_child_templates_input_groups",
			tpl:        childGroups,
			want:       `[[{"h":{"m":"z"}}],[]]`,
			wantStream: `[["h",{"m":"z"}]]`,
			wantPython: `[[{"h":{"m":"z"}}],[]]`,
		},
		{
			// A passed y reaches every group without input= in both
			// templates. TTP: [[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"}}],
			// [{"j":{"j":"b"}}]].
			name:       "issue197_child_templates_input_groups_passed_input",
			tpl:        childGroups,
			inputs:     gottp.Inputs{"y": "i b\n"},
			want:       `[[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"}}],[{"j":{"j":"b"}}]]`,
			wantStream: `[["g",{"n":"b"}],["h",{"m":"z"}],["h",{"m":"b"}],["j",{"j":"b"}]]`,
			wantPython: `[[{"h":{"m":"z"}},{"g":{"n":"b"},"h":{"m":"b"}}],[{"j":{"j":"b"}}]]`,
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
			want:       `[[{"h":{"m":"a"}}],[{"k":{"k":"a"}}]]`,
			wantStream: `[["h",{"m":"a"}],["k",{"k":"a"}]]`,
			wantPython: `[[{"g":{"n":"z"},"h":{"m":"z"}},{"g":{"n":"a"},"h":{"m":"a"}}],[{"k":{"k":"a"}}]]`,
		},
		{
			// Each child template's <input name="x"> reaches its own groups
			// only. TTP: [[{"c":{"c":"one"}}],[{"e":{"e":"two"}}]].
			name:       "issue197_child_templates_same_input_name",
			tpl:        childSameName,
			want:       `[[{"c":{"c":"one"}}],[{"e":{"e":"two"}}]]`,
			wantStream: `[["c",{"c":"one"}],["e",{"e":"two"}]]`,
			wantPython: `[[{"c":{"c":"one"}}],[{"e":{"e":"two"}}]]`,
		},
		{
			// A passed x: TTP's add_input (template_name="_all_") joins
			// both tags' data and adds groups all: [[{"c":{"c":"one"},
			// "d":{"d":"one"}},{"c":{"c":"A"},"d":{"d":"A"}}],
			// [{"e":{"e":"two"}},{"e":{"e":"A"}}]]. The map API's x fills
			// both templates' tags instead (KNOWN_DIFFERENCES.md): t1's
			// groups="c" and t2's e input="x".
			name:       "issue197_child_templates_same_input_name_passed",
			tpl:        childSameName,
			inputs:     gottp.Inputs{"x": "i A\n"},
			want:       `[[{"c":{"c":"A"}}],[{"e":{"e":"A"}}]]`,
			wantStream: `[["c",{"c":"A"}],["e",{"e":"A"}]]`,
			wantPython: `[[{"c":{"c":"one"},"d":{"d":"one"}},{"c":{"c":"A"},"d":{"d":"A"}}],[{"e":{"e":"two"}},{"e":{"e":"A"}}]]`,
		},
		{
			// Same name, each tag with its own groups=. TTP:
			// [[{"c":{"c":"one"}}],[{"d":{"d":"two"}}]].
			name:       "issue197_child_templates_same_input_name_groups",
			tpl:        childSameNameGroups,
			want:       `[[{"c":{"c":"one"}}],[{"d":{"d":"two"}}]]`,
			wantStream: `[["c",{"c":"one"}],["d",{"d":"two"}]]`,
			wantPython: `[[{"c":{"c":"one"}}],[{"d":{"d":"two"}}]]`,
		},
		{
			// A root <input> tag's data doesn't reach the child templates'
			// groups: with child templates TTP ignores the root's tags, and
			// gives [[],[]]. (v0.1.13 gave every child the data; a compile
			// warning now names the ignored <input>.)
			name:       "root_input_ignored_by_child_templates",
			tpl:        "<template>\n<input load=\"text\">i a</input>\n<template name=\"t1\">\n<group name=\"g\">\ni {{ n }}\n</group>\n</template>\n<template name=\"t2\">\n<group name=\"k\" input=\"Default_Input\">\ni {{ k }}\n</group>\n<group name=\"j\">\ni {{ j }}\n</group>\n</template>\n</template>\n",
			want:       `[[],[]]`,
			wantStream: `null`,
			wantPython: `[[],[]]`,
		},
		{
			// #241: both tags' data is parsed, each by the union of the
			// tags' groups= (TTP's update_input adds the second tag's
			// groups to the input's). TTP: [[{"c":{"c":"one"},
			// "d":{"d":"one"}},{"c":{"c":"two"},"d":{"d":"two"}}]].
			name:       "issue241_same_input_name_one_template",
			tpl:        sameName,
			want:       `[{"c":{"c":"one"},"d":{"d":"one"}},{"c":{"c":"two"},"d":{"d":"two"}}]`,
			wantStream: `[["c",{"c":"one"}],["c",{"c":"two"}],["d",{"d":"one"}],["d",{"d":"two"}]]`,
			wantPython: `[[{"c":{"c":"one"},"d":{"d":"one"}},{"c":{"c":"two"},"d":{"d":"two"}}]]`,
		},
		{
			// groups= names a group by its path split on the template's
			// pathchar and joined with ".". TTP: [[{"a":{"b":{"n":"z"}}}]]:
			// a/b parses x and c doesn't. ParseStream's group path is
			// TTP's group name, "a.b" (#239).
			name:       "input groups= matches a pathchar path",
			tpl:        "<template pathchar=\"/\">\n<input name=\"x\" load=\"text\" groups=\"a.b\">i z</input>\n<group name=\"a/b\">\ni {{ n }}\n</group>\n<group name=\"c\">\ni {{ m }}\n</group>\n</template>\n",
			want:       `[{"a":{"b":{"n":"z"}}}]`,
			wantStream: `[["a.b",{"n":"z"}]]`,
			wantPython: `[[{"a":{"b":{"n":"z"}}}]]`,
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
				if err := p.AddInputWithOptions(tt.inputs[name], &gottp.InputOptions{InputName: name, TemplateName: gottp.AllTemplates}); err != nil {
					t.Fatal(err)
				}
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

// stripTemplateIndex deletes every "Template" key (CompiledGroup.Template,
// CompiledInput.Template) from a decoded JSON compiled template, the shape
// gottp v0.1.13 saved.
func stripTemplateIndex(v interface{}) {
	switch v := v.(type) {
	case map[string]interface{}:
		delete(v, "Template")
		for _, x := range v {
			stripTemplateIndex(x)
		}
	case []interface{}:
		for _, x := range v {
			stripTemplateIndex(x)
		}
	}
}

// A compiled template saved before CompiledGroup.Template and
// CompiledInput.Template existed (v0.1.13) routes inputs within each child
// <template> after loading, as a fresh compile does (#197).
func TestGroupInputRoutingSavedWithoutTemplateIndex(t *testing.T) {
	const childGroups = "<template>\n<template name=\"t1\">\n" +
		"<input name=\"x\" load=\"text\" groups=\"h\">i z</input>\n" +
		"<group name=\"g\">\ni {{ n }}\n</group>\n<group name=\"h\">\ni {{ m }}\n</group>\n</template>\n" +
		"<template name=\"t2\">\n<group name=\"k\" input=\"x\">\ni {{ k }}\n</group>\n" +
		"<group name=\"j\">\ni {{ j }}\n</group>\n" +
		"<template name=\"t3\">\n<input name=\"w\" load=\"text\">i w</input>\n" +
		"<group name=\"q\" input=\"w\">\ni {{ q }}\n</group>\n</template>\n</template>\n" +
		"<template name=\"t4\">\n<input name=\"x\" load=\"text\">i four</input>\n" +
		"<group name=\"e\" input=\"x\">\ni {{ e }}\n</group>\n</template>\n</template>\n"
	fresh, err := gottp.CompileTemplate(childGroups)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := gottp.SaveCompiledTemplate(fresh, "json")
	if err != nil {
		t.Fatal(err)
	}
	var blob interface{}
	if err := json.Unmarshal(saved, &blob); err != nil {
		t.Fatal(err)
	}
	stripTemplateIndex(blob)
	old, err := json.Marshal(blob)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := gottp.LoadCompiledTemplate(old, "json")
	if err != nil {
		t.Fatal(err)
	}
	for _, inputs := range []gottp.Inputs{{}, {"x": "i a\n"}, {"y": "i b\n"}, {"x": "i a\n", "w": "i c\n"}} {
		run := func(ct *gottp.CompiledTemplate) (string, string) {
			in := gottp.Inputs{}
			for k, v := range inputs {
				in[k] = v
			}
			got, err := ct.Parse(in, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var stream [][]interface{}
			err = ct.ParseStream(in, nil, nil, func(record map[string]interface{}, _ [2]int, groupPath string) error {
				stream = append(stream, []interface{}{groupPath, record})
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(got)
			s, _ := json.Marshal(stream)
			return string(b), string(s)
		}
		wantParse, wantStream := run(fresh)
		gotParse, gotStream := run(loaded)
		if gotParse != wantParse {
			t.Errorf("inputs %v: loaded Parse = %s, fresh %s", inputs, gotParse, wantParse)
		}
		if gotStream != wantStream {
			t.Errorf("inputs %v: loaded ParseStream = %s, fresh %s", inputs, gotStream, wantStream)
		}
	}
}
