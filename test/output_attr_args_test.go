package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// An output function written as a setting whose value isn't Python that
// TTP can evaluate fails the compile, as TTP's get_attributes logs the
// error and exits; traverse with a path that is neither a string nor a
// list fails as TTP's "for i in path" does (#297).
func TestOutputAttrArgsTTPCantRead(t *testing.T) {
	tpl := func(attr string) string {
		return "<group name=\"g\">\ni {{ n }}\n</group>\n<output " + attr + "/>"
	}
	for _, attr := range []string{
		`traverse=";"`, `traverse="a.b"`, `traverse="g.0"`, `traverse="a b"`, `traverse="10.0.0.1"`,
		`dict_to_list="key_name=a b"`, `deepdiff="var_before=x;y"`,
	} {
		_, err := gottp.CompileTemplate(tpl(attr))
		if err == nil || !strings.Contains(err.Error(), "is not a Python literal") && !strings.Contains(err.Error(), "is not valid Python") {
			t.Errorf("%s: compile error = %v, want one naming the argument TTP can't evaluate", attr, err)
		}
	}
	// TTP evaluates g if 1 else g to "g", and so does gottp (#272).
	for _, attr := range []string{`traverse="g"`, `traverse="'a.b'"`, `traverse="path='g', strict=False"`, `traverse="g if 1 else g"`, `traverse="'g' + ''"`} {
		if _, err := gottp.CompileTemplate(tpl(attr)); err != nil {
			t.Errorf("%s: compile error = %v, want none", attr, err)
		}
	}
	for attr, want := range map[string]string{
		`traverse="1"`:    "TypeError: 'int' object is not iterable",
		`traverse="None"`: "TypeError: 'NoneType' object is not iterable",
		`traverse="1.5"`:  "TypeError: 'float' object is not iterable",
		`traverse="True"`: "TypeError: 'bool' object is not iterable",
		`traverse="1, 2"`: "TypeError: 'int' object is not iterable",
		`traverse=""`:     "missing 1 required positional argument: 'path'",
	} {
		ct, err := gottp.CompileTemplate(tpl(attr))
		if err != nil {
			t.Fatalf("%s: %v", attr, err)
		}
		_, err = ct.Parse(gottp.Inputs{"Default_Input": "i a\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: parse error = %v, want %q", attr, err, want)
		}
	}
}

// format_attributes is evaluated when the template compiles, whatever the
// output's format, as Python TTP's extract_format_attributes evaluates it
// when the template loads and exits when that fails (#272).
func TestFormatAttributesCheckedAtCompile(t *testing.T) {
	tpl := func(attrs string) string {
		return "<group name=\"g\">\ni {{ n }}\n</group>\n<output " + attrs + "/>"
	}
	for _, format := range []string{"tabulate", "json", "raw", "yaml"} {
		for attr, want := range map[string]string{
			`format_attributes="1/0"`:          "ZeroDivisionError",
			`format_attributes="tablefmt=a.b"`: "is not a Python literal",
			`format_attributes="'a' + 1"`:      "TypeError",
			`format_attributes="lambda: 1"`:    "doesn't evaluate",
		} {
			_, err := gottp.CompileTemplate(tpl(`format="` + format + `" ` + attr))
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "format_attributes") {
				t.Errorf("format %s, %s: compile error = %v, want one with %q", format, attr, err, want)
			}
		}
	}
	for _, attr := range []string{`format_attributes="tablefmt='grid'"`, `format_attributes="tablefmt=grid"`, `format_attributes="**{'tablefmt': 'grid'}"`, `format_attributes=""`} {
		if _, err := gottp.CompileTemplate(tpl(`format="tabulate" ` + attr)); err != nil {
			t.Errorf("%s: compile error = %v, want none", attr, err)
		}
	}
}
