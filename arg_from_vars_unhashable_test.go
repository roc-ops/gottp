package gottp

import (
	"strings"
	"testing"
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
	} {
		_, err := CompileTemplate("<group name=\"g\">\nv {{ v | " + tt.fn + " }}\n</group>")
		if err == nil || !strings.Contains(err.Error(), "TypeError: unhashable type: '"+tt.kind+"'") {
			t.Errorf("%s: err = %v, want TypeError: unhashable type: '%s'", tt.fn, err, tt.kind)
		}
	}
	// A tuple is hashable, and other functions don't look their arguments
	// up at load.
	for _, fn := range []string{`sformat((1, 2))`, `is_in([1])`} {
		if _, err := CompileTemplate("<group name=\"g\">\nv {{ v | " + fn + " }}\n</group>"); err != nil {
			t.Errorf("%s: err = %v, want none", fn, err)
		}
	}
}
