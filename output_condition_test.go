package gottp

import (
	"reflect"
	"strings"
	"testing"
)

// Output condition= (#145): the output runs only when the template variable
// it names equals the value, as in Python TTP's _outputter_class.run.
func TestOutputCondition(t *testing.T) {
	raw := []interface{}{map[string]interface{}{"g": []interface{}{
		map[string]interface{}{"n": "a"}, map[string]interface{}{"n": "b"},
	}}}
	table := []interface{}{[]interface{}{"n"}, []interface{}{"a"}, []interface{}{"b"}}
	const tpl = `<vars>
mode = "prod"
level = 1
host = "gethostname"
</vars>
<group name="g">
i {{ n }}
</group>
<output condition="%s" format="table" path="g"/>
`
	for name, c := range map[string]struct {
		condition string
		vars      Vars
		want      interface{}
	}{
		"holds":                 {"mode, prod", nil, table},
		"fails":                 {"mode, test", nil, raw},
		"int":                   {"level, 1", nil, table},
		"int_vs_string":         {"level, '1'", nil, raw},
		"undefined":             {"other, x", nil, raw},
		"undef_literal":         {"other, _undef_", nil, table},
		"parse_vars":            {"other, x", Vars{"other": "x"}, table},
		"parse_vars_wins":       {"mode, test", Vars{"mode": "test"}, table},
		"getter_undef":          {"host, _undef_", nil, table},
		"getter_name":           {"host, gethostname", nil, raw},
		"parse_var_getter":      {"other, gethostname", Vars{"other": "gethostname"}, table},
		"parse_var_over_getter": {"host, gethostname", Vars{"host": "gethostname"}, table},
		"empty":                 {"", nil, table},
		"kwargs_only":           {"a=1", nil, table},
	} {
		t.Run(name, func(t *testing.T) {
			ct, err := CompileTemplate(strings.Replace(tpl, "%s", c.condition, 1))
			if err != nil {
				t.Fatal(err)
			}
			got, err := ct.Parse(Inputs{"Default_Input": "i a\ni b\n"}, c.vars, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Parse = %#v, want %#v", got, c.want)
			}
		})
	}
}

// A condition= without exactly two arguments fails the compile: Python TTP
// raises ValueError when the output runs.
func TestOutputConditionArgCount(t *testing.T) {
	for _, cond := range []string{"mode", "mode, prod, x", "mode, value=prod"} {
		_, err := CompileTemplate(`<group name="g">
i {{ n }}
</group>
<output condition="` + cond + `"/>
`)
		if err == nil || !strings.Contains(err.Error(), "ValueError") {
			t.Errorf("condition=%q: err = %v, want a ValueError", cond, err)
		}
	}
}

// A condition survives saving and loading the compiled template.
func TestOutputConditionSaveLoad(t *testing.T) {
	testOutputBodySaveLoad(t, `<vars>mode = "prod"</vars>
<group name="g">
i {{ n }}
</group>
<output condition="mode, test" format="json"/>
<output condition="mode, prod" format="table" path="g"/>
`, []interface{}{[]interface{}{"n"}, []interface{}{"a"}, []interface{}{"b"}})
}

// functions="json" names a formatter, not an output function: as in Python
// TTP the compiler warns that it is unknown and the output skips it. A
// custom output function of that name still runs.
func TestOutputFunctionsFormatterName(t *testing.T) {
	const tpl = `<group name="g">
i {{ n }}
</group>
<output functions="json"/>
`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, `"json"`) {
		t.Errorf("warnings = %q, want one for json", w)
	}
	inputs := Inputs{"Default_Input": "i a\n"}
	got, err := ct.Parse(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"g": map[string]interface{}{"n": "a"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %#v, want %#v", got, want)
	}

	custom := &Functions{Output: map[string]OutputFunc{
		"json": func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
			return "custom", nil
		},
	}}
	got, err = ct.Parse(inputs, nil, &ParseOptions{Functions: custom})
	if err != nil {
		t.Fatal(err)
	}
	if got != "custom" {
		t.Errorf("with a custom json function: Parse = %#v, want \"custom\"", got)
	}
}

// returner="file" and "syslog" write nothing yet (#254): the compiler warns,
// and the output returns its data, as TTP's does.
func TestOutputFileReturnerWarns(t *testing.T) {
	ct, err := CompileTemplate(`<group name="g">
i {{ n }}
</group>
<output format="json" returner="file" filename="r.json"/>
`)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, "#254") {
		t.Errorf("warnings = %q, want one naming #254", w)
	}
	got, err := ct.Parse(Inputs{"Default_Input": "i a\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"g": map[string]interface{}{"n": "a"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %#v, want %#v", got, want)
	}
}
