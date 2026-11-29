package test

// Output functions written as attributes (traverse="x", #266), traverse and
// dict_to_list on the template's results (#274, #275) and an unknown
// format= (#273): the cases a gottp repro can't hold, because Python TTP
// fails the parse or only logs. With GOTTP_PYTHON set, each failing case is
// also run through Python TTP 0.10.1, which must fail too.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

const attrGroup = `<group name="x">
interface {{ intf }}
 ip {{ ip }}
</group>
`

const attrData = "interface Lo0\n ip 1.1.1.1\ninterface Lo1\n ip 2.2.2.2\n"

// TestOutputFunctionAttrErrorsMatchTTP: an output function that raises in
// Python TTP (a KeyError, a TypeError) fails gottp's parse.
func TestOutputFunctionAttrErrorsMatchTTP(t *testing.T) {
	cases := []struct {
		name, output, want string
	}{
		{"traverse strict missing key", `<output traverse="y"/>`, `key "y" not found`},
		{"traverse through a list", `<output traverse="'x.intf'"/>`, "not in a dictionary"},
		{"traverse without a path", `<output traverse=""/>`, "missing 1 required positional argument"},
		{"functions traverse strict missing key", `<output functions="traverse('y')"/>`, `key "y" not found`},
		{"dict_to_list strict missing path", `<output dict_to_list="key_name='k', path='y', strict=True"/>`, `key "y" not found`},
		{"traverse then functions traverse", `<output traverse="x" functions="traverse('x')"/>`, `key "x" not found`},
		{"is_equal with an argument", `<output is_equal="whatever"/>`, "is_equal() takes 1 positional argument but 2 were given"},
		{"is_equal with a keyword argument", `<output is_equal="a=1"/>`, "is_equal() got an unexpected keyword argument 'a'"},
	}
	py := os.Getenv("GOTTP_PYTHON")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			template := attrGroup + c.output
			ct, err := gottp.CompileTemplate(template)
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			_, err = ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Parse error = %v, want one containing %q", err, c.want)
			}
			if py != "" {
				if got := runTTPIn(t, py, t.TempDir(), template, attrData, nil); got == "" {
					t.Errorf("Python TTP parsed %s without an error", c.output)
				}
			}
		})
	}
}

// TestOutputFunctionAttrParseErrorFailsCompile: an attribute that isn't a
// call's arguments fails the compile, as Python TTP's get_attributes exits
// when it can't eval them.
func TestOutputFunctionAttrParseErrorFailsCompile(t *testing.T) {
	_, err := gottp.CompileTemplate(attrGroup + `<output traverse="'x"/>`)
	if err == nil || !strings.Contains(err.Error(), "output function traverse=") {
		t.Fatalf("compile error = %v, want one naming traverse=", err)
	}
}

// TestUnknownOutputFormatWarns: format="nosuch" and format="traverse" (an
// output function, not a formatter) are warned about when the template
// compiles and skipped when it parses, as Python TTP logs "output.run:
// unsupported formatter" and returns the results (#273).
func TestUnknownOutputFormatWarns(t *testing.T) {
	for _, format := range []string{"nosuch", "traverse"} {
		ct, err := gottp.CompileTemplate(attrGroup + `<output format="` + format + `"/>`)
		if err != nil {
			t.Fatalf("%s: compile: %v", format, err)
		}
		if !hasWarning(ct.GetWarnings(), `unknown output format "`+format+`"`) {
			t.Errorf("%s: warnings %q, want one about the unknown format", format, ct.GetWarnings())
		}
		got, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
		if err != nil {
			t.Fatalf("%s: Parse: %v", format, err)
		}
		want := []interface{}{map[string]interface{}{"x": []interface{}{
			map[string]interface{}{"intf": "Lo0", "ip": "1.1.1.1"},
			map[string]interface{}{"intf": "Lo1", "ip": "2.2.2.2"},
		}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: result %#v, want the results unchanged", format, got)
		}
	}
}

// TestCustomFunctionAsOutputFormat: a custom output function named in
// format= is the formatter, and the compile warning about the unknown
// format is dropped.
func TestCustomFunctionAsOutputFormat(t *testing.T) {
	ct, err := gottp.CompileTemplateWithOptions(attrGroup+`<output format="count"/>`, &gottp.CompileOptions{
		Functions: &gottp.Functions{Output: map[string]gottp.OutputFunc{
			"count": func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
				return "counted", nil
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(ct.GetWarnings(), "unknown output format") {
		t.Errorf("warnings %q: the custom function provides the format", ct.GetWarnings())
	}
	got, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "counted" {
		t.Errorf("result %#v, want the custom formatter's \"counted\"", got)
	}
}

// TestValidateAttrIsUnsupported: validate= (Cerberus, not ported, #80) is
// warned about as functions="validate(...)" is, and skipped.
func TestValidateAttrIsUnsupported(t *testing.T) {
	ct, err := gottp.CompileTemplate(attrGroup + `<output validate="s"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(ct.GetWarnings(), "validate") {
		t.Errorf("warnings %q, want one about validate", ct.GetWarnings())
	}
}

func hasWarning(warnings []string, sub string) bool {
	for _, w := range warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}
