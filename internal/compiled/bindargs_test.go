package compiled

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/call"
)

// The built-in group functions bind their arguments to their Python
// signatures (#258, #261): positional and keyword arguments in the
// signature's order, defaults filled in, and TTP's TypeError (checked
// against TTP 0.10.1) for a call Python rejects.
func TestBindGroupStep(t *testing.T) {
	for _, tt := range []struct {
		src     string
		want    []string
		wantErr string
	}{
		{`items2dict("k", "v")`, []string{"k", "v"}, ""},
		{`items2dict(key_name="k", value_name="v")`, []string{"k", "v"}, ""},
		{`items2dict(value_name="v", key_name="k")`, []string{"k", "v"}, ""},
		{`items2dict("k", value_name="v")`, []string{"k", "v"}, ""},
		{`items2dict("key_name=k", "v")`, []string{"key_name=k", "v"}, ""},
		{`items2dict("k")`, nil, "items2dict() missing 1 required positional argument: 'value_name'"},
		{`items2dict("k", "k", "x")`, nil, "items2dict() takes 3 positional arguments but 4 were given"},
		{`items2dict("k", foo="x")`, nil, "items2dict() got an unexpected keyword argument 'foo'"},
		{`items2dict("k", key_name="v")`, nil, "items2dict() got multiple values for argument 'key_name'"},
		{`sformat(add_field="f", string="{a}")`, []string{"{a}", "f"}, ""},
		{`sformat("{k}", string="x")`, nil, "sformat() got multiple values for argument 'string'"},
		{`equal(key="k", value="a")`, []string{"k", "a"}, ""},
		{`equal(value="a", key="k")`, []string{"k", "a"}, ""},
		{`equal("k", value="a")`, []string{"k", "a"}, ""},
		{`equal("k")`, nil, "equal() missing 1 required positional argument: 'value'"},
		{`equal()`, nil, "equal() missing 2 required positional arguments: 'key' and 'value'"},
		{`equal("k", "a", "b")`, nil, "equal() takes 3 positional arguments but 4 were given"},
		{`equal("k", key="a")`, nil, "equal() got multiple values for argument 'key'"},
		{`contains_val(key="k", value="a")`, []string{"k", "a"}, ""},
		{`contains_val("k", foo=1)`, nil, "contains_val() got an unexpected keyword argument 'foo'"},
		{`exclude_val("k", "a", "x")`, nil, "exclude_val() takes 3 positional arguments but 4 were given"},
		{`to_ip("ip", "mask")`, []string{"ip", "mask"}, ""},
		{`to_ip(mask_key="m", ip_key="i")`, []string{"i", "m"}, ""},
		{`to_ip("k")`, nil, "to_ip() missing 1 required positional argument: 'mask_key'"},
		{`to_ip("k", ip_key="k")`, nil, "to_ip() got multiple values for argument 'ip_key'"},
		{`set("zz")`, []string{"zz", "_use_source_", "_no_default_value_"}, ""},
		{`set(source="zz", target="t", default="d")`, []string{"zz", "t", "d"}, ""},
		{`set("zz", "t", "d")`, []string{"zz", "t", "d"}, ""},
		{`set("zz", default="d")`, []string{"zz", "_use_source_", "d"}, ""},
		{`set()`, nil, "set_func() missing 1 required positional argument: 'source'"},
		{`set("zz", "t", "d", "e")`, nil, "set_func() takes from 2 to 4 positional arguments but 5 were given"},
		{`set("zz", source="q")`, nil, "set_func() got multiple values for argument 'source'"},
		{`set("zz", foo=1)`, nil, "set_func() got an unexpected keyword argument 'foo'"},
		{`record(source="k", target="rk")`, []string{"k", "rk"}, ""},
		{`record("k")`, []string{"k", "_use_source_"}, ""},
		{`record("k", "rk", "x")`, nil, "record() takes from 2 to 3 positional arguments but 4 were given"},
		{`record("k", bar=1)`, nil, "record() got an unexpected keyword argument 'bar'"},
		{`contains("a", "b")`, []string{"a", "b"}, ""},
		{`contains("k", foo=1)`, nil, "contains() got an unexpected keyword argument 'foo'"},
		{`del("k", foo=1)`, nil, "delete_func() got an unexpected keyword argument 'foo'"},
		{`excludeall("k", foo=1)`, nil, "excludeall() got an unexpected keyword argument 'foo'"},
		{`to_int("a", "b", intlist=True)`, []string{"a", "b"}, ""},
		{`to_int("k", foo=1)`, nil, "to_int() got an unexpected keyword argument 'foo'"},
		{`expand()`, []string{}, ""},
		{`expand("k")`, nil, "expand() takes 1 positional argument but 2 were given"},
	} {
		c, err := call.Parse(tt.src)
		if err != nil {
			t.Fatalf("%s: %v", tt.src, err)
		}
		var step groupStep
		(&Runtime{}).bindGroupStep(&step, c)
		if tt.wantErr != "" {
			if step.missing == nil || step.missing.Error() != "TypeError: "+tt.wantErr {
				t.Errorf("%s: error %v, want TypeError: %s", tt.src, step.missing, tt.wantErr)
			}
			continue
		}
		if step.missing != nil {
			t.Errorf("%s: unexpected error %v", tt.src, step.missing)
		}
		if !reflect.DeepEqual(step.args, tt.want) {
			t.Errorf("%s: args = %q, want %q", tt.src, step.args, tt.want)
		}
	}
}

// to_int's intlist is True only for the bool True, as TTP's "intlist is
// True".
func TestBindGroupStepIntlist(t *testing.T) {
	for src, want := range map[string]bool{
		`to_int("k", intlist=True)`:   true,
		`to_int("k", intlist=1)`:      false,
		`to_int("k", intlist="True")`: false,
		`to_int("k")`:                 false,
	} {
		c, err := call.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		var step groupStep
		(&Runtime{}).bindGroupStep(&step, c)
		if step.intlist != want {
			t.Errorf("%s: intlist = %v, want %v", src, step.intlist, want)
		}
	}
}

// itemize binds key and path as itemize(data, key, path="") does.
func TestAddItemizeBinding(t *testing.T) {
	for _, tt := range []struct {
		src, key, wantErr string
	}{
		{`itemize("k")`, "k", ""},
		{`itemize(key="k")`, "k", ""},
		{`itemize()`, "", "itemize() missing 1 required positional argument: 'key'"},
		{`itemize("k", "x", "y")`, "", "itemize() takes from 2 to 3 positional arguments but 4 were given"},
		{`itemize("k", key="k")`, "", "itemize() got multiple values for argument 'key'"},
		{`itemize("k", foo=1)`, "", "itemize() got an unexpected keyword argument 'foo'"},
	} {
		c, err := call.Parse(tt.src)
		if err != nil {
			t.Fatal(err)
		}
		pl := &groupPipeline{}
		pl.addItemize(c)
		step := pl.steps[0]
		if tt.wantErr != "" {
			if step.missing == nil || step.missing.Error() != "TypeError: "+tt.wantErr {
				t.Errorf("%s: error %v, want TypeError: %s", tt.src, step.missing, tt.wantErr)
			}
			continue
		}
		if step.missing != nil || step.key != tt.key {
			t.Errorf("%s: key %q, error %v; want key %q", tt.src, step.key, step.missing, tt.key)
		}
	}
}
