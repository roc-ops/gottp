package gottp_test

import (
	"reflect"
	"sync"
	"sync/atomic"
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

// A custom group function may change the args and kwargs it gets: each
// call has its own copy, so concurrent parses of one compiled template
// don't share a call's list or dict arguments or the template's variables
// (#349). Run with -race.
func TestCustomGroupFunctionKwargsConcurrent(t *testing.T) {
	tpl := "<vars>\ntv = [1, 2]\n</vars>\n<group functions=\"myFun('a', l=[1, 2], d={'k': 'v'})\">\ninterface {{ interface }}\n</group>"
	var bad atomic.Int32
	fn := gottp.GroupFunc(func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
		l, _ := kwargs["l"].([]interface{})
		d, _ := kwargs["d"].(map[string]interface{})
		tv, _ := kwargs["tv"].([]interface{})
		if len(args) != 1 || args[0] != "a" || len(l) != 2 || !reflect.DeepEqual(l[0], 1) || d["k"] != "v" || len(tv) != 2 || !reflect.DeepEqual(tv[0], 1) {
			bad.Add(1)
		}
		args[0] = "changed"
		l[0] = "changed"
		d["k"] = "changed"
		d["new"] = 1
		tv[0] = "changed"
		kwargs["l"] = nil
		return data, true, nil
	})
	ct, err := gottp.CompileTemplateWithOptions(tpl, &gottp.CompileOptions{Functions: &gottp.Functions{Group: map[string]gottp.GroupFunc{"myFun": fn}}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := ct.Parse(gottp.Inputs{"x": "interface Lo1\ninterface Lo2"}, nil, nil); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if n := bad.Load(); n != 0 {
		t.Errorf("%d calls saw arguments an earlier call changed", n)
	}
}
