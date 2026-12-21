package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestMacroDivisionLinesRun (PR #997 round 14, r997j M1): long runs of
// statements that divide bracketed operands, goja height under 10, run
// as a block and given to eval, with and without the Sandbox. The scan
// had read a / after their ) as a regular expression too, and counted a
// bracket more each statement, so it refused them.
func TestMacroDivisionLinesRun(t *testing.T) {
	const pre = "var a=1,b=2,c=3,d=4,e=5,f=6,g=7,h=8;\n"
	calls := "  h = Math.sqrt((a - b) / c) / Math.cos((d - e) / f);\n"
	nested := "  h = ((a + b) / (c + d)) / ((e + f) / (g + h));\n"
	block := "function m(data) { " + pre + strings.Repeat(calls, 12000) + " data.h = String(h); return data; }"
	eval := "function m(data) { var src = " + fmt.Sprintf("%q", pre) + " + " + fmt.Sprintf("%q", nested) + ".repeat(21000); data.h = String(eval(src)); return data; }"
	for _, sandbox := range []bool{false, true} {
		for name, src := range map[string]string{"block": block, "eval": eval} {
			t.Run(fmt.Sprintf("%s sandbox %v", name, sandbox), func(t *testing.T) {
				ct, err := gottp.CompileTemplateWithOptions("<macro language=\"js\">\n"+src+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
				if err != nil {
					t.Fatalf("compile: %.300v", err)
				}
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				if err != nil {
					t.Fatalf("parse: %.300v", err)
				}
				if s := fmt.Sprint(res); !strings.Contains(s, "h:") {
					t.Errorf("result %.300v has no h", s)
				}
			})
		}
	}
}
