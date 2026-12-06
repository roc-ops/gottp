package comparison

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// editorExample is one built-in example of the browser editor
// (editor/js/examples.js), with data and template as the browser sees them.
type editorExample struct {
	Key  string
	Name string
	Data string
	// Inputs holds a multi-input example's named inputs (its `inputs:`
	// map), in file order; nil for a single-input example.
	Inputs   [][2]string
	Template string
}

// exampleStartRe finds each example's key and the start of its body.
var exampleStartRe = regexp.MustCompile(`(?m)^    (\w+): \{$`)

// loadEditorExamples reads editor/js/examples.js. Each example's data and
// template are JS template literals (backticks); they are cooked the way the
// browser cooks them, so a backslash escape in a template is tested as the
// engine receives it, not as it is written in the file.
func loadEditorExamples(t *testing.T) []editorExample {
	t.Helper()
	root, err := getProjectRoot()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(root, "editor", "js", "examples.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	starts := exampleStartRe.FindAllStringSubmatchIndex(text, -1)
	if len(starts) == 0 {
		t.Fatal("no examples found in examples.js")
	}
	var examples []editorExample
	for i, m := range starts {
		end := len(text)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		body := text[m[1]:end]
		ex := editorExample{Key: text[m[2]:m[3]]}
		if nm := regexp.MustCompile(`name: '([^']*)'`).FindStringSubmatch(body); nm != nil {
			ex.Name = nm[1]
		}
		for _, field := range []struct {
			name string
			dst  *string
		}{{"data", &ex.Data}, {"template", &ex.Template}} {
			v, err := jsTemplateLiteral(body, field.name)
			if err != nil {
				t.Fatalf("example %s: %v", ex.Key, err)
			}
			*field.dst = v
		}
		if inputs, err := jsInputs(body); err != nil {
			t.Fatalf("example %s: %v", ex.Key, err)
		} else {
			ex.Inputs = inputs
		}
		examples = append(examples, ex)
	}
	return examples
}

// inputNameRe finds each named input inside an example's `inputs:` map.
var inputNameRe = regexp.MustCompile(`(?m)^\s*(\w+): ` + "`")

// jsInputs returns the named inputs of an example's `inputs: { … }` map,
// cooked like its data, or nil when it has none.
func jsInputs(body string) ([][2]string, error) {
	i := strings.Index(body, "inputs: {")
	if i < 0 {
		return nil, nil
	}
	rest := body[i+len("inputs: {"):]
	var out [][2]string
	for {
		m := inputNameRe.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		// Stop at the map's closing brace: a name after it belongs to the
		// example (template:), not to inputs.
		if end := strings.Index(rest, "\n        },"); end >= 0 && m[0] > end {
			break
		}
		name := rest[m[2]:m[3]]
		v, err := jsTemplateLiteral(rest[m[0]:], name)
		if err != nil {
			return nil, err
		}
		out = append(out, [2]string{name, v})
		// Skip past this literal: its opening backtick, body and closing one.
		start := m[1]
		close := strings.Index(rest[start:], "`")
		for close >= 0 && start+close > 0 && rest[start+close-1] == '\\' {
			next := strings.Index(rest[start+close+1:], "`")
			if next < 0 {
				close = -1
				break
			}
			close += next + 1
		}
		if close < 0 {
			return nil, fmt.Errorf("inputs.%s: unterminated template literal", name)
		}
		rest = rest[start+close+1:]
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("inputs: map with no named input")
	}
	return out, nil
}

// jsTemplateLiteral returns the cooked value of the template literal that
// follows "field: " in body. It handles the escapes JS cooks (\n, \t, \\,
// \`, \$; any other \X is X) and rejects substitutions (${...}).
func jsTemplateLiteral(body, field string) (string, error) {
	marker := field + ": `"
	i := strings.Index(body, marker)
	if i < 0 {
		return "", fmt.Errorf("no %s template literal", field)
	}
	var b strings.Builder
	for j := i + len(marker); j < len(body); j++ {
		c := body[j]
		switch {
		case c == '`':
			return b.String(), nil
		case c == '$' && j+1 < len(body) && body[j+1] == '{':
			return "", fmt.Errorf("%s: substitution ${ in template literal", field)
		case c == '\\' && j+1 < len(body):
			j++
			switch body[j] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(body[j])
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", fmt.Errorf("%s: unterminated template literal", field)
}

// TestEditorExamples keeps the browser editor's built-in examples honest:
// each one parses in gottp without error, captures something, leaves no
// unmatched line, and matches Python TTP exactly.
//
// An unmatched line is a non-blank input line no group matched, data or
// void: the lines the editor marks red. Lines without data (banners,
// headers, separators) are ignored with a void group, as the parser
// library's gate 1 requires of generated templates.
func TestEditorExamples(t *testing.T) {
	for _, ex := range loadEditorExamples(t) {
		t.Run(ex.Key, func(t *testing.T) {
			if strings.Contains(ex.Template, `\`) {
				// A backslash in a JS template literal must be doubled to
				// reach the engine; keep examples free of them so the
				// file reads the same as the template the user sees.
				t.Errorf("template contains a backslash after JS cooking:\n%s", ex.Template)
			}
			if ex.Inputs != nil {
				checkMultiInputExample(t, ex)
				return
			}
			goResult, err := runGoTTP(ex.Template, ex.Data, nil, nil)
			if err != nil {
				t.Fatalf("gottp: %v", err)
			}
			js, _ := json.MarshalIndent(goResult, "", "  ")
			t.Logf("gottp result:\n%s", js)
			if isEmptyResult(goResult) {
				t.Fatal("gottp result is empty")
			}
			for _, n := range unmatchedLines(t, ex) {
				t.Errorf("input line %d is not matched by any group (add a void group if it carries no data): %q",
					n+1, strings.Split(ex.Data, "\n")[n])
			}
			RunComparison(t, "editor_example_"+ex.Key, ex.Template, ex.Data, nil, nil)
		})
	}
}

// checkMultiInputExample runs a multi-input example with all its named
// inputs, as the editor does: the result captures something and every
// non-blank line of every input is matched. The Python TTP comparison
// harness feeds one input only, so it is not compared there.
func checkMultiInputExample(t *testing.T, ex editorExample) {
	t.Helper()
	compiled, err := gottp.CompileTemplate(ex.Template)
	if err != nil {
		t.Fatalf("gottp compile: %v", err)
	}
	inputs := gottp.Inputs{}
	for _, in := range ex.Inputs {
		inputs[in[0]] = in[1]
	}
	res, err := compiled.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatalf("gottp parse: %v", err)
	}
	js, _ := json.MarshalIndent(res.Data, "", "  ")
	t.Logf("gottp result:\n%s", js)
	if isEmptyResult(res.Data) {
		t.Fatal("gottp result is empty")
	}
	for _, in := range ex.Inputs {
		name, text := in[0], in[1]
		if res.SourceMap == nil || res.SourceMap.Inputs[name] == nil {
			t.Fatalf("no source map for input %s", name)
		}
		matched := map[int]bool{}
		for _, lm := range res.SourceMap.Inputs[name].Lines {
			if lm.Matched {
				matched[lm.LineNumber] = true
			}
		}
		for i, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) != "" && !matched[i] {
				t.Errorf("input %s line %d is not matched by any group: %q", name, i+1, line)
			}
		}
	}
}

// unmatchedLines returns the 0-based numbers of the non-blank lines of
// ex.Data that the source map shows no group matched.
func unmatchedLines(t *testing.T, ex editorExample) []int {
	t.Helper()
	compiled, err := gottp.CompileTemplate(ex.Template)
	if err != nil {
		t.Fatalf("gottp compile: %v", err)
	}
	res, err := compiled.ParseWithValidation(gottp.Inputs{"Default_Input": ex.Data}, nil,
		&gottp.ParseOptions{EnableSourceMap: true})
	if err != nil {
		t.Fatalf("gottp parse with source map: %v", err)
	}
	if res.SourceMap == nil || res.SourceMap.Inputs["Default_Input"] == nil {
		t.Fatal("no source map for Default_Input")
	}
	matched := map[int]bool{}
	for _, lm := range res.SourceMap.Inputs["Default_Input"].Lines {
		if lm.Matched {
			matched[lm.LineNumber] = true
		}
	}
	var out []int
	for i, line := range strings.Split(ex.Data, "\n") {
		if strings.TrimSpace(line) != "" && !matched[i] {
			out = append(out, i)
		}
	}
	return out
}

// isEmptyResult reports whether r holds no captured value.
func isEmptyResult(r interface{}) bool {
	switch v := r.(type) {
	case nil:
		return true
	case map[string]interface{}:
		for _, x := range v {
			if !isEmptyResult(x) {
				return false
			}
		}
		return true
	case []interface{}:
		for _, x := range v {
			if !isEmptyResult(x) {
				return false
			}
		}
		return true
	case string:
		return v == ""
	default:
		return false
	}
}
