package test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// chainLevels is how deep TestMacroChainQuirkNoCrash nests each chain:
// past JSSourceNest (200,000, a token a level at least), and deep
// enough that goja's parser or compiler overflowed the child's stack
// (chainStack) where gottp's scan missed it.
const chainLevels = 300000

// chainStack is the Go stack of TestMacroChainQuirkNoCrash's children.
const chainStack = 16 << 20

// TestMacroChainQuirkNoCrash (review r997h, PR #997 round 12): after a /
// gottp's lexer read other than goja does (a keyword as a property
// name, or a contextual keyword as a name, then ++ or -- on the next
// line), only that lexer counted what goja recurses on other than
// brackets and regular expressions, so a long chain of operators, of
// ifs or of ! overflowed Go's stack in goja; and a #! line at the very
// start of a source, which goja reads as a comment, stopped the second
// pass where it held a \, a quote or a }, so a deep regular expression
// after a misread was missed. Each fails with gottp's limit, as the
// compile reads a block and as the macro runs an eval of it, with the
// Sandbox and without.
func TestMacroChainQuirkNoCrash(t *testing.T) {
	n := fmt.Sprint(chainLevels)
	misreads := []struct{ name, pre, eval string }{
		{"a.if", "var a = {}; var x = a.if\n++\n/ 1; ", ""},
		{"static", "var static = 5; var x = static\n--\n/ 1; ", ""},
		{"#! a.if", "var a = {}; var x = a.if\n++\n/ 1; ", "#!\\x\n"},
	}
	chains := []struct{ name, block, eval string }{
		{"q+", "var y = " + strings.Repeat("q+", chainLevels) + "q /2;", "'var y = ' + 'q+'.repeat(" + n + ") + 'q /2;'"},
		{"if(q)", strings.Repeat("if(q)", chainLevels) + "y = q /2;", "'if(q)'.repeat(" + n + ") + 'y = q /2;'"},
		{"!", "var y = " + strings.Repeat("!", chainLevels) + "q /2;", "'var y = ' + '!'.repeat(" + n + ") + 'q /2;'"},
	}
	type form struct{ name, block, eval string }
	var forms []form
	for _, m := range misreads {
		for _, c := range chains {
			forms = append(forms, form{
				m.name + " then " + c.name,
				m.eval + "function m(data) { var q = 1, y = 0; " + m.pre + c.block + " data.j = String(y); return data; }",
				"var q = 1, y = 0; eval(" + jsString(m.eval+m.pre) + " + " + c.eval + "); data.j = String(y);",
			})
		}
	}
	// A #! line that holds a \ or a quote, then a misread and a deep
	// regular expression (the source's own, and an eval's).
	class := "[" + strings.Repeat("'[!-[';", quirkLevels) + "c]"
	const keep = "var saved; RegExp.prototype.keep = function () { saved = this; return this; }; "
	const run = " if (saved) { saved.lastIndex = 1; data.j = String(saved.exec('xc')); }"
	cn := fmt.Sprint(quirkLevels)
	for _, h := range []struct{ name, line, pre string }{
		{"#!\\x then a.if", "#!\\x", "var a = {}; var x = a.if\n++\n/ 1; "},
		{"#! quote then a.if", "#!/usr/bin/env node -- it's a macro", "var a = {}; var x = a.if\n++\n/ 1; "},
		{"#!\\x then static", "#!\\x", "var static = 5; var x = static\n--\n/ 1; "},
	} {
		forms = append(forms, form{
			h.name + " then a deep class",
			h.line + "\nfunction m(data) { " + keep + h.pre + "/" + class + "/y.keep();" + run + " return data; }",
			keep + "var b = '[' + \"'[!-[';\".repeat(" + cn + ") + 'c]'; eval(" + jsString(h.line+"\n"+h.pre) + " + '/' + b + '/y.keep();');" + run,
		})
	}
	part := stackChildPartsSandbox(t, 4, time.Minute, chainStack)
	if part < 0 {
		return
	}
	sandbox := part%2 == 1
	limit := func(t *testing.T, err error) {
		t.Helper()
		// At the top of a block a #! isn't at the source's first byte
		// (a line break comes first): goja can't parse it, and gottp
		// refuses it as a source it can't read.
		if err == nil || !strings.Contains(err.Error(), "JavaScript source") || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("error %v, want the limit JSSourceNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %v isn't ErrMacroLimit", err)
		}
	}
	if part >= 2 {
		var evals []string
		for _, f := range forms {
			evals = append(evals, f.eval)
		}
		stackReproLimits(t, evals, stackLimitHalf(part%2), 0, func(t *testing.T, _ bool, err error) { limit(t, err) })
		return
	}
	for _, f := range forms {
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
