package test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// quirkLevels is how deep TestMacroRegexpQuirkNoCrash nests each
// literal: past JSSourceNest (200,000), and deep enough that regexp2
// overflowed the child's stack (quirkStack) where gottp's scan missed
// it.
const quirkLevels = 250000

// quirkStack is the Go stack of TestMacroRegexpQuirkNoCrash's
// children.
const quirkStack = 32 << 20

// TestMacroRegexpQuirkNoCrash (review r997g, PR #997 round 11): a
// regular expression literal where goja's lexer reads one but gottp's
// scan read a division, or text, was never counted, so a deep one
// overflowed Go's stack in regexp2 (classes subtracted from classes,
// '[!-[' a level): a keyword as a property name, or a contextual
// keyword as a name, then ++ or -- on the next line; for (let of of;
// async before a comment that holds a line break; U+0085, which goja
// reads as white space; a number or flags followed by a space past
// ASCII; a BigInt or flags followed by in; an escaped name; a class
// field named async; and the end of a source inside a class, which
// goja's lexer reads as the class's close (an eval's source can end
// there; a lookahead sends it to regexp2). Each fails with gottp's limit, as the compile reads a block
// and as the macro runs an eval of it, with the Sandbox and without.
func TestMacroRegexpQuirkNoCrash(t *testing.T) {
	forms := []string{
		"var a = {}; var x = a.if\n++\n/ 1; RE;",
		"var a = {}; var x = a.in\n--\n/ 1; RE;",
		"var a = {}; var x = a.class\n++\n/ 1; RE;",
		"var a = {}; var x = a.default\n++\n/ 1; RE;",
		"var a = {}; var x = a.static\n++\n/ 1; RE;",
		"var a = {}; var x = a.let\n++\n/ 1; RE;",
		"var a = {}; var x = a.await\n++\n/ 1; RE;",
		"var static = 5; var x = static\n--\n/ 1; RE;",
		"var await = 5; var x = await\n++\n/ 1; RE;",
		"var let = 5; var x = let\n++\n/ 1; RE;",
		"try { for (let of of RE) ; } catch (e) {}",
		"var async = 1; var x = async//c\n--\n/ 1; RE;",
		"var async = 1; var x = typeof async/*\n*/function(){} / 1; RE;",
		"{}\u0085RE;",
		"if (1)\u0085RE;",
		"function g() { return\u0085RE; } g();",
		"var x = 1\u00a0in RE;",
		"var x = /b/\u00a0in RE;",
		"var x = 1nin RE;",
		"var x = /b/in RE;",
		"var \\u{62}return = 1; var x = \\u{62}return / 1; RE;",
		"class C { async\n mm(){ var await = 1; var q = await / 1; RE; } } new C().mm();",
	}
	n := fmt.Sprint(quirkLevels)
	class := "[" + strings.Repeat("'[!-[';", quirkLevels) + "c]"
	const keep = "var saved; RegExp.prototype.keep = function () { saved = this; return this; }; "
	const run = " if (saved) { saved.lastIndex = 1; data.j = String(saved.exec('xc')); }"
	// The compile reads each form in a block; the macro builds the same
	// source as it runs and evals it.
	var blocks, evals []string
	for _, f := range forms {
		blocks = append(blocks, "function m(data) { "+keep+strings.Replace(f, "RE", "/"+class+"/y.keep()", 1)+run+" return data; }")
		pre, post, _ := strings.Cut(f, "RE")
		evals = append(evals, keep+"var b = '[' + \"'[!-[';\".repeat("+n+") + 'c]'; eval("+jsString(pre)+" + '/' + b + '/y.keep()' + "+jsString(post)+");"+run)
	}
	names := append(forms[:len(forms):len(forms)], "the end in a class")
	evals = append(evals, keep+"var b = '[' + \"'[!-[';\".repeat("+n+") + 'c]'; saved = eval('/(?=x)' + b + '[');"+run)
	// Each half runs in a child of its own, side by side, without the
	// Sandbox and with it (under -race, with it only): blocks, and evals.
	part := stackChildPartsSandbox(t, 4, time.Minute, quirkStack)
	if part < 0 {
		return
	}
	sandbox := part%2 == 1
	limit := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "JavaScript source nested too deeply") || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("error %v, want the limit JSSourceNest", err)
		}
		if !errors.Is(err, gottp.ErrMacroLimit) {
			t.Errorf("error %v isn't ErrMacroLimit", err)
		}
	}
	if part >= 2 {
		stackReproLimits(t, evals, stackLimitHalf(part%2), 0, func(t *testing.T, _ bool, err error) { limit(t, err) })
		return
	}
	for i, src := range blocks {
		t.Run(fmt.Sprintf("%q sandbox %v", names[i], sandbox), func(t *testing.T) {
			ct, err := gottp.CompileTemplateWithOptions("<macro language=\"js\">\n"+src+"\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
			if err == nil {
				// A regression: the parse runs the block (and crashed).
				var res interface{}
				res, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
				t.Fatalf("the compile passed; the parse gave %.200v, %v", res, err)
			}
			limit(t, err)
		})
	}
}

// jsString is s as a JavaScript string literal.
func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// quirkBundle is a source like a minified bundle, past 100,000 bytes (so
// gottp scans it) on a few long lines: functions, objects, templates,
// strings and regular expressions that hold brackets and slashes, and
// many divisions, some after a } or a ). Each of its n modules pushes 4
// values to M, the first 6.
func quirkBundle(n int) string {
	const mod = `!function(e){var t=function(n,r){return n/r/2},o=/[a-z]+\/(\d+)[)}\]]?/g,i=` + "`${e.length/2}px`" + `,a={k:"(",v:'[{',w:/\(/.source};M.push(t(8,2)/2+(o.test("ab/12")?1:0)+i.length/1+{q:1}.q/1);for(var s=0;s<3;s++){if(s%2){M.push(s/1)}else{M.push(/x\/[/]/.test("x//")?s/1:0)}}}("abcd");`
	var b strings.Builder
	b.WriteString("var M=[];")
	for i := range n {
		b.WriteString(mod)
		if i%200 == 199 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// TestMacroBundleValid (PR #997 round 11): a big source like a minified
// bundle, with many divisions, regular expressions and brackets on long
// lines, runs, with the Sandbox and without: gottp's scan, which counts
// a / it can't be sure of both ways, doesn't count it past the limit.
func TestMacroBundleValid(t *testing.T) {
	src := quirkBundle(600)
	if len(src) < 100000 {
		t.Fatalf("the bundle is %d bytes, not past 100,000", len(src))
	}
	for _, sandbox := range []bool{false, true} {
		t.Run(fmt.Sprintf("sandbox %v", sandbox), func(t *testing.T) {
			ct := compileT(t, jsMacro(src+"\ndata.j = M.length + ':' + M[0];")+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", &gottp.CompileOptions{Sandbox: sandbox})
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprint(res); !strings.Contains(got, "j:2400:6") {
				t.Errorf("got %.300s, want j 2400:6", got)
			}
		})
	}
}
