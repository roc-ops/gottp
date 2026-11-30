package gottp_test

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp"
)

// A custom group function gets a call's keyword arguments in kwargs, as
// Python values, and only its positional arguments in args, as TTP calls
// func(data, *args, **kwargs) (#349).
func TestCustomGroupFunctionKeywordArguments(t *testing.T) {
	type got struct {
		args   []string
		kwargs map[string]interface{}
	}
	for _, tc := range []struct {
		name, tpl string
		args      []string
		kwargs    map[string]interface{}
	}{
		{"attribute", "<group myFun=\"upper=True\">\ninterface {{ interface }}\n</group>", []string{}, map[string]interface{}{"upper": true}},
		{"functions", "<group functions=\"myFun(upper=True)\">\ninterface {{ interface }}\n</group>", []string{}, map[string]interface{}{"upper": true}},
		{"mixed", "<group myFun=\"'a', 2, n=3, s='x'\">\ninterface {{ interface }}\n</group>", []string{"a", "2"}, map[string]interface{}{"n": 3, "s": "x"}},
	} {
		for _, where := range []string{"compile", "parse", "parser"} {
			t.Run(tc.name+"/"+where, func(t *testing.T) {
				var calls []got
				fn := gottp.GroupFunc(func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
					calls = append(calls, got{args, kwargs})
					return data, true, nil
				})
				fns := &gottp.Functions{Group: map[string]gottp.GroupFunc{"myFun": fn}}
				switch where {
				case "compile":
					ct, err := gottp.CompileTemplateWithOptions(tc.tpl, &gottp.CompileOptions{Functions: fns})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := ct.Parse(gottp.Inputs{"x": "interface Lo1"}, nil, nil); err != nil {
						t.Fatal(err)
					}
				case "parse":
					ct, err := gottp.CompileTemplate(tc.tpl)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := ct.Parse(gottp.Inputs{"x": "interface Lo1"}, nil, &gottp.ParseOptions{Functions: fns}); err != nil {
						t.Fatal(err)
					}
				case "parser":
					p := gottp.NewParser()
					if err := p.AddFunction(fn, "group", "myFun"); err != nil {
						t.Fatal(err)
					}
					if err := p.AddTemplate(tc.tpl); err != nil {
						t.Fatal(err)
					}
					if err := p.AddInput("interface Lo1", ""); err != nil {
						t.Fatal(err)
					}
					if err := p.Parse(); err != nil {
						t.Fatal(err)
					}
				}
				if len(calls) != 1 {
					t.Fatalf("got %d calls, want 1", len(calls))
				}
				c := calls[0]
				if !reflect.DeepEqual(c.args, tc.args) {
					t.Errorf("args = %#v, want %#v", c.args, tc.args)
				}
				for k, v := range tc.kwargs {
					if !reflect.DeepEqual(c.kwargs[k], v) {
						t.Errorf("kwargs[%q] = %#v (%T), want %#v", k, c.kwargs[k], c.kwargs[k], v)
					}
				}
			})
		}
	}
}
