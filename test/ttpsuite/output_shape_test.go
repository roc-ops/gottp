package ttpsuite

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestOutputResultShape covers result shapes of <output> (#98) and of
// group-specific outputs (#110) that the repros can't: several templates,
// returner="terminal" (which prints) and per_template with several inputs.
// The expected results are Python TTP 0.10.1's (ttp().result() after
// add_template for each template, then add_input for each input), except
// where noted.
func TestOutputResultShape(t *testing.T) {
	const jsonTpl = "<template>\n<group name=\"g\">\ni {{ n }}\n</group>\n<output format=\"json\"%s/>\n</template>"
	const groupTpl = "<template%s>\n<group name=\"a\" output=\"o\">\ni {{ n }}\n</group>\n<group name=\"b\">\nj {{ m }}\n</group>\n%s\n</template>"
	sprintf := func(format string, args ...string) string {
		for _, a := range args {
			format = strings.Replace(format, "%s", a, 1)
		}
		return format
	}
	jsonA := `"[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]"`
	cases := []struct {
		name      string
		template  string
		templates int
		inputs    [][2]string
		want      string
		stdout    string // what the terminal returner prints
	}{
		{
			name:      "json_two_templates",
			template:  sprintf(jsonTpl, ""),
			templates: 2,
			inputs:    [][2]string{{"Default_Input", "i a\n"}},
			want:      `[` + jsonA + `, ` + jsonA + `]`,
		},
		{
			name:      "group_output_two_templates",
			template:  sprintf(groupTpl, "", `<output name="o"/>`),
			templates: 2,
			inputs:    [][2]string{{"Default_Input", "i 1\nj 2\n"}},
			want:      `[[[{"b": {"m": "2"}}, {"a": {"n": "1"}}]], [[{"b": {"m": "2"}}, {"a": {"n": "1"}}]]]`,
		},
		{
			name:      "json_terminal_returner",
			template:  sprintf(jsonTpl, ` returner="terminal"`),
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i a\n"}},
			want:      `[[{"g": {"n": "a"}}]]`,
			stdout:    "[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]\n",
		},
		{
			// The functions run and their result is printed, but the
			// output's data is returned as it came in.
			name:      "terminal_returner_returns_data_before_functions",
			template:  sprintf(jsonTpl, ` returner="terminal" functions="traverse('g')"`),
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i a\n"}},
			want:      `[[{"g": {"n": "a"}}]]`,
			stdout:    "[\n    {\n        \"n\": \"a\"\n    }\n]\n",
		},
		{
			name:      "group_output_terminal_returner",
			template:  sprintf(groupTpl, "", `<output name="o" format="json" returner="terminal"/>`),
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i 1\nj 2\n"}},
			want:      `[[[{"b": {"m": "2"}}, {"a": {"n": "1"}}]]]`,
			stdout:    "{\n    \"a\": {\n        \"n\": \"1\"\n    }\n}\n",
		},
		{
			// Without a format TTP prints str(data); gottp prints the
			// same Python-style text, with dict keys sorted (TTP keeps
			// insertion order, here also f before n).
			name:      "terminal_returner_without_format",
			template:  "<template>\n<group name=\"g\">\ni {{ n }}\nflag {{ f | set(True) }}\n</group>\n<output returner=\"terminal\"/>\n</template>",
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i a\nflag\n"}},
			want:      `[[{"g": {"f": true, "n": "a"}}]]`,
			stdout:    "[{'g': {'f': True, 'n': 'a'}}]\n",
		},
		{
			name:      "terminal_and_self_returners",
			template:  sprintf(jsonTpl, ` returner="terminal, self"`),
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i a\n"}},
			want:      `[` + jsonA + `]`,
			stdout:    "[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]\n",
		},
		{
			// As in TTP, the output returns its data: the list has no
			// "self". The file returner writes the file too (#254), in a
			// temporary directory (TMPDIR).
			name:      "terminal_and_file_returners",
			template:  sprintf(jsonTpl, ` name="o" returner="terminal, file" url="TMPDIR/" filename="r.json"`),
			templates: 1,
			inputs:    [][2]string{{"Default_Input", "i a\n"}},
			want:      `[[{"g": {"n": "a"}}]]`,
			stdout:    "[\n    {\n        \"g\": {\n            \"n\": \"a\"\n        }\n    }\n]\n",
		},
		{
			// No format: TTP prints str() of the results, strings quoted
			// and escaped as Python's repr() writes them, with each "\n"
			// of that text (here the input's backslash-n) a newline (#265).
			name:      "terminal_returner_python_str",
			template:  "<template>\n<group name=\"g\">\nx {{ x | re(\".*\") }}\n</group>\n<output returner=\"terminal\"/>\n</template>",
			templates: 1,
			inputs:    [][2]string{{"Default_Input", `x it's \d "q" a\nb` + "\n"}},
			want:      `[[{"g": {"x": "it's \\d \"q\" a\\nb"}}]]`,
			stdout:    `[{'g': {'x': 'it\'s \\d "q" a\` + "\nb'}}]\n",
		},
		{
			// A documented difference: TTP gives
			// [[{"b": {"m": "2"}}, {"a": {"n": "1"}, "b": {"m": "4"}}, {"a": {"n": "3"}}]],
			// adding the second input's records to the first input's
			// group-output item. gottp keeps every input's records in the
			// first item and adds each group-output item after it.
			name:      "group_output_per_template_two_inputs",
			template:  sprintf(groupTpl, ` results="per_template"`, `<output name="o"/>`),
			templates: 1,
			inputs:    [][2]string{{"x", "i 1\nj 2\n"}, {"y", "i 3\nj 4\n"}},
			want:      `[[{"b": [{"m": "2"}, {"m": "4"}]}, {"a": {"n": "1"}}, {"a": {"n": "3"}}]]`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := gottp.NewParser()
			template := strings.ReplaceAll(c.template, "TMPDIR", filepath.ToSlash(t.TempDir()))
			for i := 0; i < c.templates; i++ {
				if err := p.AddTemplate(template); err != nil {
					t.Fatal(err)
				}
			}
			for _, in := range c.inputs {
				p.AddInput(in[1], in[0])
			}
			stdout := captureStdout(t, func() {
				if err := p.Parse(); err != nil {
					t.Fatal(err)
				}
			})
			got, err := jsonRoundTrip(p.Result())
			if err != nil {
				t.Fatal(err)
			}
			var want interface{}
			if err := json.Unmarshal([]byte(c.want), &want); err != nil {
				t.Fatal(err)
			}
			if jsonString(got) != jsonString(want) {
				t.Errorf("Result()\n got %s\nwant %s", jsonString(got), jsonString(want))
			}
			if stdout != c.stdout {
				t.Errorf("printed %q, want %q", stdout, c.stdout)
			}
		})
	}
}

// captureStdout runs fn and returns what it wrote to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = saved }()
	fn()
	w.Close()
	os.Stdout = saved
	return <-done
}
