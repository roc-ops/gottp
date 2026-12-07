package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// A list or dict positional argument of a function whose arguments TTP
// looks up among the template variables (get_arg_from_vars) fails the
// compile, as TTP's load fails with TypeError whatever the data (#373).
func TestArgFromVarsUnhashableFailsCompile(t *testing.T) {
	for _, tt := range []struct{ fn, kind string }{
		{`equal([1])`, "list"},
		{`notequal([1])`, "list"},
		{`contains({"a": 1})`, "dict"},
		{`exclude("x", [1])`, "list"},
		{`sformat([1])`, "list"},
		{`contains_re(["a"])`, "list"},
		// A tuple holding a list or a dict, at any depth, is unhashable.
		{`equal(("a", ["b"]))`, "list"},
		{`equal(("a", {"b": 1}))`, "dict"},
		{`equal(("a", (1, [2])))`, "list"},
		{`contains("b", ("a", [1]))`, "list"},
	} {
		_, err := gottp.CompileTemplate("<group name=\"g\">\nv {{ v | " + tt.fn + " }}\n</group>")
		if err == nil || !strings.Contains(err.Error(), "TypeError: unhashable type: '"+tt.kind+"'") {
			t.Errorf("%s: err = %v, want TypeError: unhashable type: '%s'", tt.fn, err, tt.kind)
		}
	}
	// A tuple is hashable, and other functions don't look their arguments
	// up at load.
	for _, fn := range []string{`sformat((1, 2))`, `is_in([1])`, `equal((("a",), "b"))`} {
		if _, err := gottp.CompileTemplate("<group name=\"g\">\nv {{ v | " + fn + " }}\n</group>"); err != nil {
			t.Errorf("%s: err = %v, want none", fn, err)
		}
	}
}

// A tuple argument of equal or notequal is hashable: TTP compares the
// value with it, which a string never equals, so equal(("a",)) drops the
// match and notequal(("a",)) keeps it; gottp failed the parse with
// "unhashable type: 'list'".
func TestArgFromVarsTupleCompares(t *testing.T) {
	for _, tt := range []struct{ fn, want string }{
		{`equal(("a",))`, `[{}]`},
		{`notequal(("a",))`, `[{"g":{"x":"a"}}]`},
	} {
		c, err := gottp.CompileTemplate("<group name=\"g\">\nv {{ x | " + tt.fn + " }}\n</group>")
		if err != nil {
			t.Fatalf("%s: %v", tt.fn, err)
		}
		res, err := c.Parse(gottp.Inputs{"Default_Input": "v a\n"}, nil, nil)
		if err != nil {
			t.Fatalf("%s: parse: %v", tt.fn, err)
		}
		b, _ := json.Marshal(res)
		if string(b) != tt.want {
			t.Errorf("%s: got %s, want %s", tt.fn, b, tt.want)
		}
	}
}
