package gottp

import (
	"strings"
	"testing"
)

// An output function written as a setting whose value isn't Python that
// TTP can evaluate fails the compile, as TTP's get_attributes logs the
// error and exits, and so does a Python expression that TTP evaluates and
// gottp doesn't (KNOWN_DIFFERENCES.md); traverse with a path that is neither a string nor a
// list fails as TTP's "for i in path" does (#297).
func TestOutputAttrArgsTTPCantRead(t *testing.T) {
	tpl := func(attr string) string {
		return "<group name=\"g\">\ni {{ n }}\n</group>\n<output " + attr + "/>"
	}
	for _, attr := range []string{
		`traverse=";"`, `traverse="a.b"`, `traverse="g.0"`, `traverse="a b"`, `traverse="10.0.0.1"`,
		`dict_to_list="key_name=a b"`, `deepdiff="var_before=x;y"`,
		// TTP evaluates this one ("g"); gottp reads only literals.
		`traverse="g if 1 else g"`,
	} {
		_, err := CompileTemplate(tpl(attr))
		if err == nil || !strings.Contains(err.Error(), "is not a Python literal") {
			t.Errorf("%s: compile error = %v, want one naming the argument TTP can't evaluate", attr, err)
		}
	}
	for _, attr := range []string{`traverse="g"`, `traverse="'a.b'"`, `traverse="path='g', strict=False"`} {
		if _, err := CompileTemplate(tpl(attr)); err != nil {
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
		ct, err := CompileTemplate(tpl(attr))
		if err != nil {
			t.Fatalf("%s: %v", attr, err)
		}
		_, err = ct.Parse(Inputs{"Default_Input": "i a\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: parse error = %v, want %q", attr, err, want)
		}
	}
}
