package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// TestMacroDivisionLinesRun (PR #997 round 14, r997j M1): long runs of
// statements that divide bracketed operands, goja height under 10, run
// as a block and given to eval, with and without the Sandbox. The scan
// had read a / after their ) as a regular expression too, and counted a
// bracket more each statement, so it refused them. Each size is about
// the least 5d6db2db refuses (about 11,000 and 21,000 lines). A call
// gets a minute, not the default 2 s: under -race on a slow runner,
// goja compiling the megabyte the eval builds takes longer than 2 s.
// Under -race, only with the Sandbox, as the other long-source tests.
func TestMacroDivisionLinesRun(t *testing.T) {
	const pre = "var a=1,b=2,c=3,d=4,e=5,f=6,g=7,h=8;\n"
	calls := "  h = Math.sqrt((a - b) / c) / Math.cos((d - e) / f);\n"
	nested := "  h = ((a + b) / (c + d)) / ((e + f) / (g + h));\n"
	block := "function m(data) { " + pre + strings.Repeat(calls, 12000) + " data.h = String(h); return data; }"
	eval := "function m(data) { var src = " + fmt.Sprintf("%q", pre) + " + " + fmt.Sprintf("%q", nested) + ".repeat(21000); data.h = String(eval(src)); return data; }"
	limits := &gottp.MacroLimits{Timeout: time.Minute}
	for _, sandbox := range []bool{false, true} {
		if raceEnabled && !sandbox {
			continue
		}
		for name, src := range map[string]string{"block": block, "eval": eval} {
			t.Run(fmt.Sprintf("%s sandbox %v", name, sandbox), func(t *testing.T) {
				ct, err := gottp.CompileTemplateWithOptions("<macro language=\"js\">\n"+src+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox, MacroLimits: limits})
				if err != nil {
					t.Fatalf("compile: %.300v", err)
				}
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: limits})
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
