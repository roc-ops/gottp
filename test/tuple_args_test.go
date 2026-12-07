package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// A tuple argument of a match function is a tuple where the function's
// error names its type, as in TTP 0.10.1 (#412); a list stays a list.
func TestMatchFunctionTupleArgErrors(t *testing.T) {
	for _, tt := range []struct{ fn, want string }{
		{`contains(("a",))`, "TypeError: 'in <string>' requires string as left operand, not tuple"},
		{`contains("b", ("a",))`, "TypeError: 'in <string>' requires string as left operand, not tuple"},
		{`exclude(("a",))`, "TypeError: 'in <string>' requires string as left operand, not tuple"},
		{`sformat(("a",))`, "AttributeError: 'tuple' object has no attribute 'format'"},
	} {
		ct, err := gottp.CompileTemplate("<group name=\"g\">\nv {{ x | " + tt.fn + " }}\n</group>")
		if err != nil {
			t.Fatalf("%s: %v", tt.fn, err)
		}
		_, err = ct.Parse(gottp.Inputs{"Default_Input": "v a\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.fn, err, tt.want)
		}
	}
}
