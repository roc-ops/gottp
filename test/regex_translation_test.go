package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Template regexes are Python's (#151). Python accepts these constructs, but
// Go's RE2 can't express them: the template fails to compile, naming the
// construct, instead of matching nothing.
func TestRegexUnsupportedConstructsFailCompile(t *testing.T) {
	for _, tc := range []struct{ line, construct string }{
		{`id {{ v | re("x(?=1)\d") }}`, "lookahead (?=...)"},
		{`id {{ v | re("(?&lt;=x)\d") }}`, "lookbehind (?<=...)"},
		{`{{ k }} {{ v | re("(a)\\1") }}`, `backreference \1`},
		{`id {{ v | re("(?&gt;a)b") }}`, "atomic group (?>...)"},
		{`id {{ v | re("a++") }}`, "possessive quantifier ++"},
		{`{{ ignore("x(?!y)") }} {{ v }}`, "negative lookahead (?!...)"},
		{`interface {{ _start_ | re("Gi(?=1)\S+") }}`, "lookahead (?=...)"},
		{`id {{ v | contains_re("(?&lt;=a)b") }}`, "lookbehind (?<=...)"},
		{`id {{ v | exclude_re("(a)\\1") }}`, `backreference \1`},
		{`id {{ v | startswith_re("a(?=b)") }}`, "lookahead (?=...)"},
		{`id {{ v | notendswith_re("(?&lt;!a)b") }}`, "negative lookbehind (?<!...)"},
		{`id {{ v | resub("(?=a)", "Q") }}`, "lookahead (?=...)"},
		{`id {{ v | resuball("Q", "x(?=a)") }}`, "lookahead (?=...)"},
	} {
		tmpl := "<group name=\"g\">\n" + tc.line + "\n</group>"
		_, err := gottp.CompileTemplate(tmpl)
		if err == nil || !strings.Contains(err.Error(), tc.construct) || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%s: compile error = %v, want one naming %s", tc.line, err, tc.construct)
		}
	}
}

// An unsupported construct in a match function's regex argument names the
// function, the argument and the construct, with its position in the
// argument. On main the function's value was dropped silently; TTP runs it.
func TestRegexArgumentErrorNamesArgument(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{`id {{ v | contains_re("(?=a)") }}`, `contains_re argument 1 "(?=a)": lookahead (?=...) at position 0 is not supported`},
		{`id {{ v | startswith_re("a(?=b)") }}`, `startswith_re argument 1 "a(?=b)": lookahead (?=...) at position 1 is not supported`},
		{`id {{ v | notendswith_re("(a)\\1") }}`, `notendswith_re argument 1 "(a)\\1": backreference \1 at position 3 is not supported`},
		{`id {{ v | resuball("Q", "x", "x(?=a)") }}`, `resuball argument 3 "x(?=a)": lookahead (?=...) at position 1 is not supported`},
	} {
		tmpl := "<group name=\"g\">\n" + tc.line + "\n</group>"
		_, err := gottp.CompileTemplate(tmpl)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `match variable "v"`) {
			t.Errorf("%s: compile error = %v, want one containing %s", tc.line, err, tc.want)
		}
	}
}

// A regex Python rejects too fails the parse when its function runs, as
// TTP's does with re.error; the compile only warns.
func TestRegexPythonErrorFailsParse(t *testing.T) {
	for _, tc := range []struct{ line, msg string }{
		{`id {{ v | contains_re("(ab") }}`, "missing ), unterminated subpattern"},
		{`id {{ v | resub("a", "\d") }}`, `bad escape \d`},
		{`id {{ v | resub("(a)", "\\2") }}`, "invalid group reference 2"},
	} {
		tmpl := "<group name=\"g\">\n" + tc.line + "\n</group>"
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Errorf("%s: compile: %v", tc.line, err)
			continue
		}
		warned := false
		for _, w := range ct.GetWarnings() {
			warned = warned || strings.Contains(w, tc.msg)
		}
		if !warned {
			t.Errorf("%s: no warning about %q in %v", tc.line, tc.msg, ct.GetWarnings())
		}
		_, err = ct.Parse(gottp.Inputs{"Default_Input": "id xab\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: parse error = %v, want %q", tc.line, err, tc.msg)
		}
	}
}

// A saved template keeps its regexes as Python source.
func TestRegexSurvivesSaveLoad(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"g\">\nid {{ v | re(\"\\d+\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "gob", "yaml"} {
		data, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatalf("%s: save: %v", format, err)
		}
		loaded, err := gottp.LoadCompiledTemplate(data, format)
		if err != nil {
			t.Fatalf("%s: load: %v", format, err)
		}
		res, err := loaded.Parse(gottp.Inputs{"Default_Input": "id ١٢\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: parse: %v", format, err)
		}
		b, _ := json.Marshal(res)
		if got := string(b); !strings.Contains(got, "١٢") {
			t.Errorf("%s: %s, want the Arabic-Indic digits matched", format, got)
		}
	}
}
