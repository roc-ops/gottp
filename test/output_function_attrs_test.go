package test

// Output functions written as attributes (traverse="x", #266), traverse and
// dict_to_list on the template's results (#274, #275) and an unknown
// format= (#273): the cases a gottp repro can't hold, because Python TTP
// fails the parse or only logs. With GOTTP_PYTHON set, each failing case is
// also run through Python TTP 0.10.1, which must fail too.

import (
	"encoding/json"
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
		{"functions is_equal with an argument", `<output functions="is_equal('a')"/>`, "is_equal() takes 1 positional argument but 2 were given"},
		{"traverse with too many arguments", `<output traverse="'x', True, 3"/>`, "traverse() takes from 2 to 3 positional arguments but 4 were given"},
		{"functions traverse with too many arguments", `<output functions="traverse('x', True, 3)"/>`, "traverse() takes from 2 to 3 positional arguments but 4 were given"},
		{"traverse path twice", `<output traverse="'x', path='y'"/>`, "traverse() got multiple values for argument 'path'"},
		{"traverse data keyword", `<output traverse="'x', data=1"/>`, "traverse() got multiple values for argument 'data'"},
		{"traverse unexpected keyword before too many", `<output traverse="'x', True, 3, bogus=1"/>`, "traverse() got an unexpected keyword argument 'bogus'"},
		{"traverse quoted 'False' is strict", `<output traverse="'y', 'False'"/>`, `key "y" not found`},
		{"traverse path= in a string is the key", `<output functions="traverse('path=x')"/>`, `key "path=x" not found`},
		{"dict_to_list unexpected keyword", `<output dict_to_list="key_name='k', bogus=1"/>`, "dict_to_list() got an unexpected keyword argument 'bogus'"},
		{"dict_to_list with too many arguments", `<output dict_to_list="1, 2, 3, 4"/>`, "dict_to_list() takes from 1 to 4 positional arguments but 5 were given"},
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

// TestValidateAttrRuns: the output function validate= (Cerberus, #80)
// replaces the results with the verdict and errors, as Python TTP 0.10.1
// does, without a warning.
func TestValidateAttrRuns(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<vars>
s = {'x': {'type': 'list', 'schema': {'type': 'dict', 'schema': {'ip': {'regex': '1\\..*'}}}}}
</vars>
<group name="x">
interface {{ intf }}
 ip {{ ip }}
</group>
<output validate="s, errors='errors'"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if w := ct.GetWarnings(); len(w) > 0 {
		t.Errorf("warnings %q, want none", w)
	}
	got, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Python TTP 0.10.1 with Cerberus 1.3.8.
	want := `[{"errors":{"x":[{"1":[{"ip":["value does not match regex '1\\..*'"]}]}]},"valid":false}]`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("result %s, want %s", b, want)
	}
}

// recordingFunc is a custom output function that returns what it was
// called with: the function's name, its arguments and its keyword
// arguments.
func recordingFunc(name string) gottp.OutputFunc {
	return func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
		kw := map[string]interface{}{}
		for k, v := range kwargs {
			kw[k] = v
		}
		return []interface{}{name, args, kw}, nil
	}
}

func parseWith(t *testing.T, template string, fns map[string]gottp.OutputFunc) interface{} {
	t.Helper()
	ct, err := gottp.CompileTemplateWithOptions(template, &gottp.CompileOptions{
		Functions: &gottp.Functions{Output: fns},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	got, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return got
}

// TestCustomOutputFunctionOverridesBuiltinChecks: a custom output function
// named is_equal or traverse takes any arguments, as Python TTP's
// add_function(scope="output") replaces the built-in: TTP gives
// [['custom', ('a',), {}]] for is_equal('a') and ('x', True, 3) for
// traverse="'x', True, 3".
func TestCustomOutputFunctionOverridesBuiltinChecks(t *testing.T) {
	cases := []struct {
		name, output string
		want         []string
	}{
		{"is_equal", `<output functions="is_equal('a')"/>`, []string{"a"}},
		{"is_equal", `<output is_equal="'a'"/>`, []string{"a"}},
		{"traverse", `<output traverse="'x', True, 3"/>`, []string{"x", "True", "3"}},
		{"dict_to_list", `<output dict_to_list="key_name='k', bogus=1"/>`, []string{"key_name=k", "bogus=1"}},
	}
	for _, c := range cases {
		t.Run(c.output, func(t *testing.T) {
			got := parseWith(t, attrGroup+c.output, map[string]gottp.OutputFunc{c.name: recordingFunc(c.name)})
			want := []interface{}{c.name, c.want, map[string]interface{}{}}
			if c.name == "dict_to_list" {
				want[2] = map[string]interface{}{"key_name": "k", "bogus": 1}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("result %#v, want %#v", got, want)
			}
		})
	}
}

// TestCustomOutputFunctionAsAttribute: a setting that names a custom
// output function runs it, with the setting's value as its arguments, in
// the order the settings come, as Python TTP runs it (add_function adds it
// to the output functions get_attributes reads settings as): TTP gives
// [['myfn', ('x',), {}]] for <output myfn="'x'"/>, the same after
// traverse="x", fails with KeyError 'x' for myfn before traverse, and gives
// ('zz',) for myfn = "zz" in the tag's body. It works for a function
// passed when the template compiles and for one passed to Parse.
func TestCustomOutputFunctionAsAttribute(t *testing.T) {
	myfn := map[string]gottp.OutputFunc{"myfn": recordingFunc("myfn")}
	want := []interface{}{"myfn", []string{"x"}, map[string]interface{}{}}
	for _, output := range []string{`<output myfn="'x'"/>`, `<output traverse="x" myfn="'x'"/>`} {
		if got := parseWith(t, attrGroup+output, myfn); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: result %#v, want %#v", output, got, want)
		}
	}
	body := "<output>\nmyfn = \"zz\"\n</output>"
	if got := parseWith(t, attrGroup+body, myfn); !reflect.DeepEqual(got, []interface{}{"myfn", []string{"zz"}, map[string]interface{}{}}) {
		t.Errorf("body: result %#v, want myfn called with zz", got)
	}

	ct, err := gottp.CompileTemplateWithOptions(attrGroup+`<output myfn="'x'" traverse="x"/>`, &gottp.CompileOptions{
		Functions: &gottp.Functions{Output: myfn},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil); err == nil || !strings.Contains(err.Error(), `key "x" not found`) {
		t.Errorf("myfn then traverse: Parse error %v, want traverse's KeyError on myfn's result", err)
	}

	// A function passed to Parse runs as an attribute too.
	ct, err = gottp.CompileTemplate(attrGroup + `<output myfn="'x'"/>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, &gottp.ParseOptions{
		Functions: &gottp.Functions{Output: myfn},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("ParseOptions: result %#v, want %#v", res, want)
	}
	// Without the function the setting is an ordinary one.
	got, err := ct.Parse(gottp.Inputs{"Default_Input": attrData}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.([]interface{})[0].(map[string]interface{}); !ok {
		t.Errorf("without myfn: result %#v, want the results unchanged", got)
	}
}

// TestCustomOutputAttrParseErrorFailsCompile: a custom output function's
// setting that isn't a call's arguments fails the compile, as Python TTP
// exits when it reads it.
func TestCustomOutputAttrParseErrorFailsCompile(t *testing.T) {
	_, err := gottp.CompileTemplateWithOptions(attrGroup+`<output myfn="'x"/>`, &gottp.CompileOptions{
		Functions: &gottp.Functions{Output: map[string]gottp.OutputFunc{"myfn": recordingFunc("myfn")}},
	})
	if err == nil || !strings.Contains(err.Error(), "output function myfn=") {
		t.Fatalf("compile error = %v, want one naming myfn=", err)
	}
}

// TestCustomOutputFunctionArgsAreNotTemplateVars: a custom output
// function gets a string argument as written, even when it names a
// template variable, as in Python TTP, which gives [['myfn', ('x',), {}]]
// with <vars>x="zzz"</vars>.
func TestCustomOutputFunctionArgsAreNotTemplateVars(t *testing.T) {
	got := parseWith(t, "<vars>x=\"zzz\"</vars>\n"+attrGroup+`<output functions="myfn('x')"/>`,
		map[string]gottp.OutputFunc{"myfn": recordingFunc("myfn")})
	want := []interface{}{"myfn", []string{"x"}, map[string]interface{}{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result %#v, want %#v", got, want)
	}
}

// TestEmptyOutputFormatWarns: format="" is warned about, as Python TTP
// logs "unsupported formatter ”", and the results go through unchanged.
func TestEmptyOutputFormatWarns(t *testing.T) {
	ct, err := gottp.CompileTemplate(attrGroup + `<output format=""/>`)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(ct.GetWarnings(), `unknown output format ""`) {
		t.Errorf("warnings %q, want one about format=\"\"", ct.GetWarnings())
	}
	ct, err = gottp.CompileTemplate(attrGroup + `<output traverse="x"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(ct.GetWarnings(), "unknown output format") {
		t.Errorf("warnings %q: an output without format= has none", ct.GetWarnings())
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
