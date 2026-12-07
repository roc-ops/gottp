package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// getterTpl sets h to the template variable v, which may be a getter.
const getterTpl = "<group name=\"g\">\ni {{ n }}\n{{ h | set(v) }}\n</group>"

func myGetter(data, dataName string) (interface{}, error) { return "MY", nil }

// A template picks its variable getters when it is added, as Python TTP's
// get_var_functions does (#400): a custom getter added after AddTemplate is
// not a getter for it, one added before is, and a variable added before
// the template (ParserOptions.Vars) naming it is a getter too (#399).
// Checked against TTP 0.10.1 (add_function(fn, scope="variable")); the
// repros can't hold a Python function.
func TestPythonParserGetterOrder(t *testing.T) {
	vtpl := "<vars>\nv = \"myvar\"\n</vars>\n" + getterTpl
	for _, tt := range []struct {
		name   string
		vars   gottp.Vars
		tpl    string
		before bool // AddFunction before AddTemplate
		want   string
	}{
		{"custom getter added after the template", nil, vtpl, false, `[[{"g":{"h":"myvar","n":"a"}}]]`},
		{"custom getter added before the template", nil, vtpl, true, `[[{"g":{"h":"MY","n":"a"}}]]`},
		{"ttp vars naming a custom getter added before", gottp.Vars{"v": "myvar"}, getterTpl, true, `[[{"g":{"h":"MY","n":"a"}}]]`},
		{"ttp vars naming a custom getter added after", gottp.Vars{"v": "myvar"}, getterTpl, false, `[[{"g":{"h":"myvar","n":"a"}}]]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := gottp.NewParserWithOptions(&gottp.ParserOptions{Vars: tt.vars})
			add := func() {
				if err := p.AddFunction(gottp.VariableFunc(myGetter), "variable", "myvar"); err != nil {
					t.Fatal(err)
				}
			}
			if tt.before {
				add()
			}
			if err := p.AddTemplate(tt.tpl); err != nil {
				t.Fatal(err)
			}
			if !tt.before {
				add()
			}
			if err := p.AddInput("R1#show\ni a\n", ""); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			if got := mustJSON(t, p.Result()); got != tt.want {
				t.Errorf("Result() = %s, want %s", got, tt.want)
			}
		})
	}
}

// CompileOptions.Vars are ttp(vars=...): one naming a getter is a getter
// (#399), unless the template's <vars> sets the name or the parse passes
// another value. The native API has no order for custom getters: one given
// with CompileOptions or ParseOptions is a getter either way.
func TestCompileVarsGetters(t *testing.T) {
	for _, tt := range []struct {
		name    string
		tpl     string
		compile *gottp.CompileOptions
		vars    gottp.Vars
		opts    *gottp.ParseOptions
		want    string
	}{
		{"compile var names gethostname", getterTpl, &gottp.CompileOptions{Vars: gottp.Vars{"v": "gethostname"}}, nil, nil, `[[{"g":{"h":"R1","n":"a"}}]]`},
		{"<vars> sets the name", "<vars>\nv = \"x\"\n</vars>\n" + getterTpl, &gottp.CompileOptions{Vars: gottp.Vars{"v": "gethostname"}}, nil, nil, `[[{"g":{"h":"x","n":"a"}}]]`},
		{"parse vars override", getterTpl, &gottp.CompileOptions{Vars: gottp.Vars{"v": "gethostname"}}, gottp.Vars{"v": "p"}, nil, `[[{"g":{"h":"p","n":"a"}}]]`},
		{"parse options vars override", getterTpl, &gottp.CompileOptions{Vars: gottp.Vars{"v": "gethostname"}}, nil, &gottp.ParseOptions{Vars: map[string]interface{}{"v": "o"}}, `[[{"g":{"h":"o","n":"a"}}]]`},
		{"compile custom getter", getterTpl, &gottp.CompileOptions{Vars: gottp.Vars{"v": "myvar"}, Functions: &gottp.Functions{Variable: map[string]gottp.VariableFunc{"myvar": myGetter}}}, nil, nil, `[[{"g":{"h":"MY","n":"a"}}]]`},
		{"parse custom getter", "<vars>\nv = \"myvar\"\n</vars>\n" + getterTpl, nil, nil, &gottp.ParseOptions{Functions: &gottp.Functions{Variable: map[string]gottp.VariableFunc{"myvar": myGetter}}}, `[[{"g":{"h":"MY","n":"a"}}]]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplateWithOptions(tt.tpl, tt.compile)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "R1#show\ni a\n"}, tt.vars, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := mustJSON(t, []interface{}{res}); got != tt.want {
				t.Errorf("Parse = %s, want %s", got, tt.want)
			}
		})
	}
}
