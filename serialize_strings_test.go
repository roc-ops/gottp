package gottp

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/pyre"
)

// Issue #231: a compiled template saved as YAML must load again whatever
// its strings hold. yaml.v3 writes a string that starts with a space or a
// line break (a <macro> source starts with the line break after <macro>) as
// a literal block with an indentation indicator it can't read back inside a
// sequence, and one whose first line starts with a tab as a block it
// rejects.

var serializeStringFormats = []string{"gob", "json", "yaml"}

// roundTrip saves ct in format and loads it again, and checks that a second
// save writes the same bytes.
func roundTrip(t *testing.T, ct *CompiledTemplate, format string) *CompiledTemplate {
	t.Helper()
	data, err := SaveCompiledTemplate(ct, format)
	if err != nil {
		t.Fatalf("%s save: %v", format, err)
	}
	loaded, err := LoadCompiledTemplate(data, format)
	if err != nil {
		t.Fatalf("%s load: %v\n%s", format, err, data)
	}
	if format != "gob" {
		data2, err := SaveCompiledTemplate(loaded, format)
		if err != nil {
			t.Fatalf("%s save again: %v", format, err)
		}
		if string(data2) != string(data) {
			t.Errorf("a second %s save differs from the first:\n%s\nfirst:\n%s", format, data2, data)
		}
	}
	return loaded
}

func parseResult(t *testing.T, ct *CompiledTemplate, input string) interface{} {
	t.Helper()
	res, err := ct.Parse(Inputs{"Default_Input": input}, nil, nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return res
}

// Macro sources that yaml.v3 wrote as text it couldn't read, and others
// near them.
var awkwardMacroSources = map[string]string{
	"leading newline (#231)":  "\ndef f(data):\n    data[\"y\"] = 1\n    return data\n",
	"leading blank lines":     "\n\n\ndef f(data):\n    data[\"y\"] = 1\n    return data\n",
	"leading spaces":          "  def f(data):\n      data[\"y\"] = 1\n      return data\n",
	"newline then spaces":     "\n    def f(data):\n        data[\"y\"] = 1\n        return data\n",
	"tab indentation":         "\ndef f(data):\n\tdata[\"y\"] = 1\n\treturn data\n",
	"leading tab":             "\tdef f(data):\n\t\tdata[\"y\"] = 1\n\t\treturn data\n",
	"trailing spaces":         "\ndef f(data):  \n    data[\"y\"] = 1   \n    return data \n",
	"trailing blank lines":    "\ndef f(data):\n    data[\"y\"] = 1\n    return data\n\n\n   \n",
	"CRLF":                    "\r\ndef f(data):\r\n    data[\"y\"] = 1\r\n    return data\r\n",
	"no trailing newline":     "def f(data):\n    data[\"y\"] = 1\n    return data",
	"newline, no trailing nl": "\ndef f(data):\n    data[\"y\"] = 1\n    return data",
	"unicode":                 "\n# é ✓ 日本 🙂\ndef f(data):\n    data[\"y\"] = \"é✓日本🙂\"\n    return data\n",
	"yaml-looking text":       "\n# key: value\n# - item\n# |4\ndef f(data):\n    data[\"y\"] = \"a: b # c\"\n    return data\n",
}

func TestSaveLoadAwkwardMacroSources(t *testing.T) {
	for name, src := range awkwardMacroSources {
		t.Run(name, func(t *testing.T) {
			tpl := "<macro>" + src + "</macro>\n" +
				"<doc>" + src + "</doc>\n" +
				"<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			// The compiler keeps the text as it is, except that CRLF
			// line ends are LF (the random-strings test keeps a CR).
			if got := ct.compiled.Macros; len(got) != 1 || got[0].Source != strings.ReplaceAll(src, "\r\n", "\n") {
				t.Fatalf("compiled macros: %+v", got)
			}
			src := ct.compiled.Macros[0].Source
			want := parseResult(t, ct, "x 1\nx 2\n")
			for _, format := range serializeStringFormats {
				t.Run(format, func(t *testing.T) {
					loaded := roundTrip(t, ct, format)
					if got := loaded.compiled.Macros[0].Source; got != src {
						t.Errorf("macro source %q, want %q", got, src)
					}
					if loaded.compiled.Doc != ct.compiled.Doc {
						t.Errorf("doc %q, want %q", loaded.compiled.Doc, ct.compiled.Doc)
					}
					if got := parseResult(t, loaded, "x 1\nx 2\n"); !reflect.DeepEqual(got, want) {
						t.Errorf("parse after %s round trip:\n%#v\nwant:\n%#v", format, got, want)
					}
				})
			}
		})
	}
}

// The issue's template, with nested and child templates, vars and a regex.
func TestSaveLoadMacroTemplateYAML(t *testing.T) {
	tpl := "<macro>\ndef f(data):\n    data[\"y\"] = 1\n    return data\n</macro>\n" +
		"<vars>\n  pat = \"\\\\d+\"\n</vars>\n" +
		"<group name=\"g\" macro=\"f\">\nx {{ x | re(\"\\\\d+\") }}\n<group name=\"c\">\n  c {{ c }}\n</group>\n</group>\n" +
		"<template name=\"t2\">\n<macro>\n  def h(data):\n      return data\n</macro>\n<group name=\"h\" macro=\"h\">\nh {{ h }}\n</group>\n</template>"
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	input := "x 1\n  c a\nh z\n"
	want := parseResult(t, ct, input)
	for _, format := range serializeStringFormats {
		t.Run(format, func(t *testing.T) {
			if got := parseResult(t, roundTrip(t, ct, format), input); !reflect.DeepEqual(got, want) {
				t.Errorf("parse after %s round trip:\n%#v\nwant:\n%#v", format, got, want)
			}
		})
	}
}

// A template without such strings is saved as YAML as it was before #231:
// no string is double-quoted, and block scalars keep their form.
func TestSaveYAMLKeepsPlainForm(t *testing.T) {
	tpl := "<macro>def f(data):\n    return data\n</macro>\n<doc>Interfaces.\nSecond line.\n</doc>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"source: |\n", "doc: |"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("saved YAML lacks %q:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "gottp-yaml-str-") {
		t.Errorf("saved YAML has a placeholder:\n%s", data)
	}
}

// Text a version before the fix saved for a macro whose source has no
// leading line break still loads.
func TestLoadYAMLSavedBeforeFix(t *testing.T) {
	ct, err := CompileTemplate("<macro>def f(data):\n    data[\"y\"] = 1\n    return data\n</macro>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "      source: |\n            def f(data):\n") &&
		!strings.Contains(string(data), "source: |\n") {
		t.Fatalf("unexpected form:\n%s", data)
	}
	loaded, err := LoadCompiledTemplate(data, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := parseResult(t, loaded, "x 1\n"), parseResult(t, ct, "x 1\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// Random strings in every kind of string slot round-trip exactly: the macro
// source, the doc, a var's value, a var name (a map key), strings in a
// var's list and dict, and warnings.
func TestSaveLoadRandomStrings(t *testing.T) {
	alphabet := []string{"a", "z", "0", " ", "  ", "\t", "\n", "\r", "\r\n", "#", ":", "- ", "|", ">", "\"", "'", "\\", "é", "日", "🙂", "\u0085", "\u2028", "\u2029", "\x00", "{{", "%"}
	rng := rand.New(rand.NewSource(231))
	randString := func() string {
		var b strings.Builder
		for n := rng.Intn(12); n >= 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		return b.String()
	}
	const tpl = "<macro>\ndef f(data):\n    return data\n</macro>\n<group name=\"g\" macro=\"f\">\nx {{ x }}\n</group>"
	for i := 0; i < 300; i++ {
		ct, err := CompileTemplate(tpl)
		if err != nil {
			t.Fatal(err)
		}
		c := ct.compiled
		strs := []string{randString(), randString(), randString(), randString(), randString(), randString()}
		c.Macros[0].Source = strs[0]
		c.Doc = strs[1]
		c.Vars = map[string]interface{}{"v": strs[2], strs[3]: []interface{}{strs[4], map[string]interface{}{"k": strs[5]}}}
		c.Warnings = []string{strs[5], strs[0]}
		for _, format := range []string{"json", "yaml"} {
			loaded := roundTrip(t, ct, format)
			l := loaded.compiled
			if l.Macros[0].Source != strs[0] || l.Doc != strs[1] || !reflect.DeepEqual(l.Warnings, c.Warnings) {
				t.Fatalf("%s: strings %q came back as source %q, doc %q, warnings %q", format, strs, l.Macros[0].Source, l.Doc, l.Warnings)
			}
			if !reflect.DeepEqual(l.Vars, c.Vars) {
				t.Fatalf("%s: vars %#v came back as %#v", format, c.Vars, l.Vars)
			}
		}
	}
}

// A line's regex is saved as its Python source text (MarshalText), which
// needs quoting like any other string. Saving doesn't change the template.
func TestSaveLoadAwkwardRegexSource(t *testing.T) {
	for _, src := range []string{"\nx (\\S+)", "  x (\\S+)\n", "\tx\n(\\S+)", "x (\\S+)\n"} {
		ct, err := CompileTemplate("<group name=\"g\">\nx {{ x }}\n</group>")
		if err != nil {
			t.Fatal(err)
		}
		ct.compiled.Groups[0].Patterns[0].Regex = pyre.MustCompile(src)
		for _, format := range serializeStringFormats {
			loaded := roundTrip(t, ct, format)
			if got := loaded.compiled.Groups[0].Patterns[0].Regex.String(); got != src {
				t.Errorf("%s: regex %q came back as %q", format, src, got)
			}
			if got := ct.compiled.Groups[0].Patterns[0].Regex.String(); got != src {
				t.Fatalf("%s: saving changed the regex to %q", format, got)
			}
		}
	}
}

// A mapping with keys that need quoting is written in the byte order of its
// keys, so a save is repeatable whatever Go's map order.
func TestSaveYAMLQuotedKeysRepeatable(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"g\">\nx {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]interface{}{"a": 1, "zz": 3}
	for _, k := range "abcdefghij" {
		vars["\n k"+string(k)] = "\nv"
	}
	ct.compiled.Vars = vars
	first, err := SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		data, err := SaveCompiledTemplate(ct, "yaml")
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(first) {
			t.Fatalf("save %d differs from the first:\n%s\nfirst:\n%s", i, data, first)
		}
	}
	text := string(first)
	ka, kj, a, zz := strings.Index(text, `"\n ka"`), strings.Index(text, `"\n kj"`), strings.Index(text, "a: 1"), strings.Index(text, "zz: 3")
	if !(ka >= 0 && ka < kj && kj < a && a < zz) {
		t.Errorf("keys not in byte order (\"\\n ka\" < \"\\n kj\" < a < zz):\n%s", text)
	}
	loaded := roundTrip(t, ct, "yaml")
	if !reflect.DeepEqual(loaded.compiled.Vars, vars) {
		t.Errorf("vars %#v came back as %#v", vars, loaded.compiled.Vars)
	}
}
