package test

import (
	"encoding/json"
	"testing"

	"github.com/roc-ops/gottp"
)

// Python-style API input handling (#192, #147 item 3). Every want below is
// what Python TTP 0.10.1 returns for the same calls:
//
//	p = ttp(); p.add_template(tpl)
//	for data, name in inputs: p.add_input(data, input_name=name)
//	p.parse(one=True); json.dumps(p.result())
//
// record.py can't record these: it replays inputs with unique names only.

type namedInput struct{ data, name string }

func parsePythonAPI(t *testing.T, tpl string, inputs ...namedInput) string {
	t.Helper()
	p := gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	for _, in := range inputs {
		p.AddInput(in.data, in.name)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p.Result())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPythonAPIRepeatedInputName(t *testing.T) {
	const g = "<group name=\"g\">\ni {{ n }}\n</group>\n"
	perTemplate := func(s string) string { return "<template results=\"per_template\">\n" + s + "</template>\n" }
	const dyn = "<group name=\"intf.{{ n }}\">\ni {{ n }}\n</group>\n"
	for _, tt := range []struct {
		name   string
		tpl    string
		inputs []namedInput
		want   string
	}{
		{
			// The issue's repro: TTP's add_input appends the second datum to
			// input "x" instead of replacing the first.
			name:   "same name twice, per_input",
			tpl:    g,
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "x"}},
			want:   `[[{"g":{"n":"a"}},{"g":{"n":"b"}}]]`,
		},
		{
			name:   "same name twice, per_template",
			tpl:    perTemplate(g),
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "x"}},
			want:   `[{"g":[{"n":"a"},{"n":"b"}]}]`,
		},
		{
			name:   "default name twice",
			tpl:    g,
			inputs: []namedInput{{"i a\n", ""}, {"i b\n", ""}},
			want:   `[[{"g":{"n":"a"}},{"g":{"n":"b"}}]]`,
		},
		{
			// Inputs are a dict: a name keeps the place it was first added
			// at, and its datums are parsed together.
			name:   "x, y, x: datums of a name stay together",
			tpl:    g,
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "y"}, {"i c\n", "x"}},
			want:   `[[{"g":{"n":"a"}},{"g":{"n":"c"}},{"g":{"n":"b"}}]]`,
		},
		{
			name:   "x, y, x, per_template",
			tpl:    perTemplate(g),
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "y"}, {"i c\n", "x"}},
			want:   `[{"g":[{"n":"a"},{"n":"c"},{"n":"b"}]}]`,
		},
		{
			// Insertion order, not sorted by name.
			name:   "names in insertion order",
			tpl:    g,
			inputs: []namedInput{{"i a\n", "z"}, {"i b\n", "a"}},
			want:   `[[{"g":{"n":"a"}},{"g":{"n":"b"}}]]`,
		},
		{
			name:   "named input before the default one",
			tpl:    g,
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", ""}},
			want:   `[[{"g":{"n":"a"}},{"g":{"n":"b"}}]]`,
		},
		{
			// A template <input> tag holds its place in the inputs dict
			// ahead of the added inputs, and its data comes first.
			name:   "inline input then an added one of the same name",
			tpl:    "<input name=\"x\" load=\"text\">\ni e\n</input>\n" + g,
			inputs: []namedInput{{"i a\n", "x"}},
			want:   `[[{"g":{"n":"e"}},{"g":{"n":"a"}}]]`,
		},
		{
			name:   "inline input then an added one of another name",
			tpl:    "<input name=\"x\" load=\"text\">\ni e\n</input>\n" + g,
			inputs: []namedInput{{"i a\n", "y"}},
			want:   `[[{"g":{"n":"e"}},{"g":{"n":"a"}}]]`,
		},
		{
			// <vars name> results are stored in every datum's result.
			name:   "vars name in each datum's result",
			tpl:    "<vars name=\"v\">\nk=\"1\"\n</vars>\n" + g,
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "x"}},
			want:   `[[{"g":{"n":"a"},"v":{"k":"1"}},{"g":{"n":"b"},"v":{"k":"1"}}]]`,
		},
		{
			name:   "dynamic path per datum",
			tpl:    dyn,
			inputs: []namedInput{{"i a\n", "x"}, {"i b\n", "x"}},
			want:   `[[{"intf":{"a":{}}},{"intf":{"b":{}}}]]`,
		},
		{
			name:   "dynamic path, per_template, same record twice",
			tpl:    perTemplate(dyn),
			inputs: []namedInput{{"i a\n", "x"}, {"i a\n", "x"}},
			want:   `[{"intf":{"a":{}}}]`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := parsePythonAPI(t, tt.tpl, tt.inputs...); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestPythonAPIClearInputDropsRepeatedInputs(t *testing.T) {
	p := gottp.NewParser()
	if err := p.AddTemplate("<group name=\"g\">\ni {{ n }}\n</group>\n"); err != nil {
		t.Fatal(err)
	}
	p.AddInput("i a\n", "x")
	p.AddInput("i b\n", "x")
	p.ClearInput()
	p.AddInput("i c\n", "x")
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Result())
	if want := `[[{"g":{"n":"c"}}]]`; string(b) != want {
		t.Errorf("got %s, want %s", b, want)
	}
}

// TestPythonAPIAndCompileTemplateAgree checks that NewParser/AddTemplate and
// CompileTemplate read templates without a <template> wrapper the same way
// (#147 item 3): both keep every top group. The Python-style API's result
// has one more list level, one item per template.
func TestPythonAPIAndCompileTemplateAgree(t *testing.T) {
	const data = "A 1\nB 2\nC 3\nA 4\n C 5\n"
	for _, tt := range []struct{ name, tpl, want string }{
		{"two groups", "<group name=\"a\">\nA {{ x }}\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n",
			`[{"a":[{"x":"1"},{"x":"4"}],"b":{"y":"2"}}]`},
		{"three groups", "<group name=\"a\">\nA {{ x }}\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n<group name=\"c\">\nC {{ z }}\n</group>\n",
			`[{"a":[{"x":"1"},{"x":"4"}],"b":{"y":"2"},"c":{"z":"3"}}]`},
		{"vars first", "<vars>\nk = \"v\"\n</vars>\n<group name=\"a\">\nA {{ x }}\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n",
			`[{"a":[{"x":"1"},{"x":"4"}],"b":{"y":"2"}}]`},
		{"doc and comment first", "<doc>\nd\n</doc>\n<!-- c -->\n<group name=\"a\">\nA {{ x }}\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n",
			`[{"a":[{"x":"1"},{"x":"4"}],"b":{"y":"2"}}]`},
		{"child group", "<group name=\"a\">\nA {{ x }}\n<group name=\"c\">\n C {{ z }}\n</group>\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n",
			`[{"a":[{"x":"1"},{"c":{"z":"5"},"x":"4"}],"b":{"y":"2"}}]`},
		{"anonymous then named", "<group>\nA {{ x }}\n</group>\n<group name=\"b\">\nB {{ y }}\n</group>\n",
			`[[{"x":"1"},{"x":"4"},{"b":{"y":"2"}}]]`},
		{"same name twice", "<group name=\"a\">\nA {{ x }}\n</group>\n<group name=\"a\">\nB {{ y }}\n</group>\n",
			`[{"a":[{"x":"1"},{"x":"4"},{"y":"2"}]}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := parsePythonAPI(t, tt.tpl, namedInput{data, ""}); got != "["+tt.want+"]" {
				t.Errorf("NewParser:       got %s, want [%s]", got, tt.want)
			}
			ct, err := gottp.CompileTemplate(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := json.Marshal(res); string(b) != tt.want {
				t.Errorf("CompileTemplate: got %s, want %s", b, tt.want)
			}
		})
	}
}
