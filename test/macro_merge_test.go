package test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// mergeLevels is how many ! each of a merge probe's two chains holds:
// goja nests the probe about 2*mergeLevels deep, twice JSSourceNest.
const mergeLevels = 198960

// TestMacroMergeNoCrash (PR #997 round 13, r997i M3): a chain of ! that
// goes on past a } and a regular expression on the next line, which a
// division could also read, nests about 400,000 deep in goja. The scan
// merged the division's reading into goja's and lost what goja's held
// at the next ;, counting half, so the source passed the check and
// goja's parser overflowed the child's 16 MB stack, with the Sandbox
// on. Each form, as a block and given to eval, now fails on gottp's
// limit, with and without the Sandbox.
func TestMacroMergeNoCrash(t *testing.T) {
	n := fmt.Sprint(mergeLevels)
	bang := strings.Repeat("!", mergeLevels)
	forms := []struct{ name, open, fork, close string }{
		// The reviewer's: { } on a line, then /[))) ;(((((]/g.
		{"(()=>{ {}", "(()=>{ ", "{}\n/[))) ;(((((]/g; ", " })"},
		// A fork whose division reading closes and opens brackets of
		// the kinds it has open.
		{"function(){ if(q){}", "function(){ ", "if(q){}\n/};[[[[]/; ", " }"},
	}
	const pre = "var a = {}; var y = a.if\n++\n/ 1; var q=1; var x = ("
	type form struct{ name, block, eval string }
	var all []form
	for _, f := range forms {
		src := pre + bang + f.open + f.fork + bang + "q" + f.close + ");"
		all = append(all, form{
			f.name,
			"function m(data) { " + src + " data.j = 1; return data; }",
			"var q = 1; eval(" + jsString(pre) + " + '!'.repeat(" + n + ") + " + jsString(f.open+f.fork) + " + '!'.repeat(" + n + ") + " + jsString("q"+f.close+");") + "); data.j = 1;",
		})
	}
	part := stackChildPartsSandbox(t, 4, time.Minute, chainStack)
	if part < 0 {
		return
	}
	sandbox := part%2 == 1
	limit := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("error %.300v, want the limit JSSourceNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %.300v isn't ErrMacroLimit", err)
		}
	}
	if part >= 2 {
		var evals []string
		for _, f := range all {
			evals = append(evals, f.eval)
		}
		stackReproLimits(t, evals, stackLimitHalf(part%2), 0, func(t *testing.T, _ bool, err error) { limit(t, err) })
		return
	}
	for _, f := range all {
		t.Run(fmt.Sprintf("%s sandbox %v", f.name, sandbox), func(t *testing.T) {
			ct, err := gottp.CompileTemplateWithOptions("<macro language=\"js\">\n"+f.block+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
			if err == nil {
				var res interface{}
				res, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				t.Fatalf("the compile passed; the parse gave %.200v, %v", res, err)
			}
			limit(t, err)
		})
	}
}
