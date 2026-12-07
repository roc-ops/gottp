package test

import (
	"math/big"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// parsePython parses data with tpl through the Python-style API.
func parsePython(t *testing.T, tpl, data string) ([]interface{}, error) {
	t.Helper()
	p := gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatalf("AddTemplate: %v", err)
	}
	p.AddInput(data, "Default_Input")
	if err := p.Parse(); err != nil {
		return nil, err
	}
	return p.Result(), nil
}

// A function call TTP 0.10.1 raises on fails the parse with TTP's
// exception (#220, #234, #235, #261, #278). Checked against TTP 0.10.1;
// the repros can't hold an exception.
func TestGroupAndMatchFunctionRaises(t *testing.T) {
	for _, tt := range []struct {
		name, tpl, data, want string
	}{
		{"contains_val int on a string", `<group name="g" contains_val="n, 1">
i {{ n }}
</group>`, "i 1\n", "TypeError: 'in <string>' requires string as left operand, not int"},
		{"contains_val bool on a string", `<group name="g" contains_val="n, True">
i {{ n }}
</group>`, "i 1\n", "TypeError: 'in <string>' requires string as left operand, not bool"},
		{"contains_val on an int", `<group name="g" contains_val="k, 'a'">
k {{ k | to_int }}
</group>`, "k 1\n", "TypeError: argument of type 'int' is not iterable"},
		{"equal extra argument", `<group name="g" equal="k, a, b">
k {{ k }}
</group>`, "k a\n", "TypeError: equal() takes 3 positional arguments but 4 were given"},
		{"set unexpected keyword", `<group name="g" set="zz, foo=1">
k {{ k }}
</group>`, "k a\n", "TypeError: set_func() got an unexpected keyword argument 'foo'"},
		{"to_ip one argument", `<group name="g" to_ip="k">
k {{ k }}
</group>`, "k a\n", "TypeError: to_ip() missing 1 required positional argument: 'mask_key'"},
		{"to_int unexpected keyword", `<group name="g" to_int="k, foo=1">
k {{ k }}
</group>`, "k a\n", "TypeError: to_int() got an unexpected keyword argument 'foo'"},
		{"expand with an argument", `<group name="g" expand="k">
k {{ k }}
</group>`, "k a\n", "TypeError: expand() takes 1 positional argument but 2 were given"},
		{"itemize extra argument", `<group name="g" itemize="k, x, y">
k {{ k }}
</group>`, "k a\n", "TypeError: itemize() takes from 2 to 3 positional arguments but 4 were given"},
		{"join of ints", `<group name="g">
x {{ x | to_int | to_list | join(",") }}
</group>`, "x 5\n", "TypeError: sequence item 0: expected str instance, int found"},
		{"greaterthan on an int", `<group name="g">
v {{ v | to_int | greaterthan("2") }}
</group>`, "v 5\n", "AttributeError: 'int' object has no attribute 'strip'"},
		{"greaterthan on a digit int() rejects", `<group name="g">
v {{ v | greaterthan("2") }}
</group>`, "v ²\n", "ValueError: invalid literal for int() with base 10: '²'"},
		{"match to_int of a list", `<group name="g">
v {{ v | to_list | to_int }}
</group>`, "v 5\n", "TypeError: int() argument must be a string, a bytes-like object or a real number, not 'list'"},
		{"greaterthan unquoted int", `<group name="g">
v {{ v | greaterthan(5) }}
</group>`, "v 10\n", "AttributeError: 'int' object has no attribute 'strip'"},
		{"lessthan unquoted int", `<group name="g">
v {{ v | lessthan(5) }}
</group>`, "v 3\n", "AttributeError: 'int' object has no attribute 'strip'"},
		{"equal list value", `<group name="g" equal="a, [1]">
v {{ a }}
</group>`, "v 1\n", "TypeError: unhashable type: 'list'"},
		{"exclude_val dict value", `<group name="g" exclude_val="a, {'x': 1}">
v {{ a }}
</group>`, "v 1\n", "TypeError: unhashable type: 'dict'"},
		{"contains_val keyword list value", `<group name="g" contains_val="a, value=[1]">
v {{ a }}
</group>`, "v 1\n", "TypeError: unhashable type: 'list'"},
		{"set list source", `<group name="g" set="[1]">
v {{ a }}
</group>`, "v 1\n", "TypeError: unhashable type: 'list'"},
		{"set list target", `<group name="g" set="a, [1]">
v {{ a }}
</group>`, "v 1\n", "TypeError: unhashable type: 'list'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := parsePython(t, tt.tpl, tt.data)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, %v; want an error with %q", res, err, tt.want)
			}
		})
	}
}

// to_int gives an int past the uint64 range as a *big.Int, which every
// formatter writes as TTP does (#278). The expected texts are TTP 0.10.1's.
func TestToIntBigIntFormatters(t *testing.T) {
	const data = "v 99999999999999999999\nv -99999999999999999999\nv 5\n"
	res, err := parsePython(t, "<group name=\"g\">\nv {{ x | to_int }}\n</group>", data)
	if err != nil {
		t.Fatal(err)
	}
	recs := res[0].([]interface{})[0].(map[string]interface{})["g"].([]interface{})
	want, _ := new(big.Int).SetString("99999999999999999999", 10)
	if got, ok := recs[0].(map[string]interface{})["x"].(*big.Int); !ok || got.Cmp(want) != 0 {
		t.Errorf("x = %#v, want *big.Int %s", recs[0].(map[string]interface{})["x"], want)
	}
	if got := recs[2].(map[string]interface{})["x"]; got != int64(5) {
		t.Errorf("x = %#v, want int64 5", got)
	}

	for _, tt := range []struct {
		format, want string
	}{
		{"json", "[\n    {\n        \"g\": [\n            {\n                \"x\": 99999999999999999999\n            },\n            {\n                \"x\": -99999999999999999999\n            },\n            {\n                \"x\": 5\n            }\n        ]\n    }\n]"},
		{"yaml", "- g:\n  - x: 99999999999999999999\n  - x: -99999999999999999999\n  - x: 5\n"},
		{"pprint", "[{'g': [{'x': 99999999999999999999}, {'x': -99999999999999999999}, {'x': 5}]}]"},
		{"csv", "\"g\"\n\"[{'x': 99999999999999999999}, {'x': -99999999999999999999}, {'x': 5}]\""},
		{"tabulate", "g\n---------------------------------------------------------------------\n[{'x': 99999999999999999999}, {'x': -99999999999999999999}, {'x': 5}]"},
	} {
		for _, attr := range []string{"", ` to_int="x"`} {
			tpl := "<group name=\"g\"" + attr + ">\nv {{ x" + map[bool]string{true: " | to_int", false: ""}[attr == ""] + " }}\n</group>\n<output format=\"" + tt.format + "\" returner=\"self\"/>"
			res, err := parsePython(t, tpl, data)
			if err != nil {
				t.Fatalf("%s: %v", tt.format, err)
			}
			if got, _ := res[0].(string); got != tt.want {
				t.Errorf("%s%s:\n got %q\nwant %q", tt.format, attr, res[0], tt.want)
			}
		}
	}
}

// greaterthan(5) raises only once data.strip().isdigit() passes, and a
// tuple value is hashable: both checked against TTP 0.10.1.
func TestGroupAndMatchFunctionNoRaise(t *testing.T) {
	for _, tt := range []struct{ name, tpl, data string }{
		{"greaterthan unquoted int on a non-digit", "<group name=\"g\">\nv {{ v | greaterthan(5) }}\n</group>", "v abc\n"},
		{"equal tuple value", "<group name=\"g\" equal=\"a, (1, 2)\">\nv {{ a }}\n</group>", "v 1\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parsePython(t, tt.tpl, tt.data); err != nil {
				t.Errorf("parse failed: %v", err)
			}
		})
	}
}
