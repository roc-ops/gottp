package macro

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// jsDivisionLines are statements that divide a bracketed operand: the
// / after the ) of a call or of a grouping is a division, never the
// start of a regular expression.
var jsDivisionLines = map[string]string{
	"group":   "((a)/b)/c;\n",
	"nested":  "h = ((a + b) / (c + d)) / ((e + f) / (g + h));\n",
	"calls":   "h = Math.sqrt((a - b) / c) / Math.cos((d - e) / f);\n",
	"newline": "h = (a)\n/ b / (c)\n/ d;\n",
	"comment": "h = f(a) /* q */ / b / g(c) // x\n/ d;\n",
	// A ( after a / that divides is no if, while, for or with head:
	// statements on one line, as in minified code (a line break ends
	// a regular expression, so it would hide the growth).
	"chain": "h = (a) / (b) / (c) / (d); ",
	"sqrt":  "h=Math.sqrt((1-Math.cos(a))/(Math.cos(b)*Math.cos(b))/(1-Math.cos(c)));",
}

const jsDivisionPre = "var a = 1, b = 2, c = 3, d = 4, e = 5, f = 6, g = 7, h = 8;\n"

// TestJSShadowNestDivisionLines (PR #997 round 14, r997j M1): a long
// run of statements that divide bracketed operands counts as about one
// statement does, so jsSourceCheck takes a megabyte of them.
func TestJSShadowNestDivisionLines(t *testing.T) {
	for name, line := range jsDivisionLines {
		small := jsDivisionPre + strings.Repeat(line, 300)
		if ok, count, height := checkHeightLikeGoja(t, small); !ok || count > 40 {
			t.Errorf("%s: goja parsed %v, height %d, jsShadowNest counts %d over 300 lines, want at most 40", name, ok, height, count)
		}
		big := jsDivisionPre + strings.Repeat(line, 1100000/len(line))
		if s := shadowNest(big, nil, int64(JSSourceNest)); s.peak > 40 {
			t.Errorf("%s: jsShadowNest counts %d over %d bytes", name, s.peak, len(big))
		}
		if err := jsSourceCheck(big); err != nil {
			t.Errorf("%s: %d bytes: jsSourceCheck = %v", name, len(big), err)
		}
	}
}

// jsMathSrc is minified projection-style math, as in map projection
// libraries: each function a few statements of divisions of bracketed
// sums and calls (the reviewer's r997j generator).
func jsMathSrc(r *rand.Rand, size int) string {
	vars := []string{"s", "i", "a", "e", "h", "n", "o", "l", "c", "u"}
	v := func() string { return vars[r.Intn(len(vars))] }
	atom := func() string {
		switch r.Intn(7) {
		case 0:
			return "t.x"
		case 1:
			return "t.y"
		case 2:
			return "this." + []string{"x0", "y0", "a", "k0", "es", "e", "long0", "lat0"}[r.Intn(8)]
		case 3:
			return strconv.Itoa(1 + r.Intn(9))
		case 4:
			return "Math." + []string{"sin", "cos", "tan", "sqrt", "abs", "atan"}[r.Intn(6)] + "(" + v() + ")"
		default:
			return v()
		}
	}
	var expr func(d int) string
	expr = func(d int) string {
		if d > 2 || r.Intn(3) == 0 {
			return atom()
		}
		switch r.Intn(5) {
		case 0:
			return "(" + expr(d+1) + "-" + expr(d+1) + ")/" + atom()
		case 1:
			return expr(d+1) + "*" + expr(d+1)
		case 2:
			return "(" + expr(d+1) + "+" + expr(d+1) + ")/" + "(" + expr(d+1) + ")"
		case 3:
			return atom() + "/" + atom()
		default:
			return expr(d+1) + "-" + expr(d+1)
		}
	}
	var b strings.Builder
	b.WriteString("var M={};")
	k := 0
	for b.Len() < size {
		k++
		fmt.Fprintf(&b, "M.f%d=function(t){var %s=%s,%s=%s;", k, v(), expr(0), v(), expr(0))
		for range 1 + r.Intn(4) {
			switch r.Intn(4) {
			case 0:
				fmt.Fprintf(&b, "if(Math.abs(%s)<1e-10)return t;", v())
			case 1:
				fmt.Fprintf(&b, "%s=%s,%s=%s;", v(), expr(0), v(), expr(0))
			case 2:
				fmt.Fprintf(&b, "for(var q=0;q<5;++q){%s=%s;}", v(), expr(0))
			default:
				fmt.Fprintf(&b, "t.x=%s,t.y=%s;", expr(0), expr(0))
			}
		}
		b.WriteString("return t.x=this.a*t.x+this.x0,t.y=this.a*t.y+this.y0,t};")
	}
	return b.String()
}

// TestJSShadowNestMath (PR #997 round 14, r997j M1): minified math,
// goja height under 20, passes at every size.
func TestJSShadowNestMath(t *testing.T) {
	r := rand.New(rand.NewSource(55))
	sizes := []int{130_000, 500_000, 1_000_000, 2_000_000}
	if testing.Short() || raceEnabled {
		sizes = sizes[:2]
	}
	for i, size := range sizes {
		src := jsMathSrc(r, size)
		if i == 0 {
			if ok, count, height := checkHeightLikeGoja(t, src); !ok || count > 4*height+40 {
				t.Errorf("%d bytes: goja parsed %v, height %d, jsShadowNest counts %d", len(src), ok, height, count)
			}
		}
		if s := shadowNest(src, nil, int64(JSSourceNest)); s.peak > 200 {
			t.Errorf("%d bytes: jsShadowNest counts %d", len(src), s.peak)
		}
		if err := jsSourceCheck(src); err != nil {
			t.Errorf("%d bytes: jsSourceCheck = %v", len(src), err)
		}
	}
}

// TestJSShadowNestBundleCopies (PR #997 round 14, r997j M1): copies of
// one bundle, end to end, count about what one copy does.
func TestJSShadowNestBundleCopies(t *testing.T) {
	one := "(function(){" + jsMathSrc(rand.New(rand.NewSource(56)), 60_000) + "})();\n"
	var first int64
	for _, n := range []int{1, 2, 4, 8, 16, 32} {
		src := strings.Repeat(one, n)
		peak := shadowNest(src, nil, int64(JSSourceNest)).peak
		if n == 1 {
			first = peak
			if ok, count, height := checkHeightLikeGoja(t, src); !ok || count > 4*height+40 {
				t.Errorf("one copy: goja parsed %v, height %d, jsShadowNest counts %d", ok, height, count)
			}
			continue
		}
		if peak > first+10 {
			t.Errorf("%d copies: jsShadowNest counts %d, one copy %d", n, peak, first)
		}
		if err := jsSourceCheck(src); err != nil {
			t.Errorf("%d copies, %d bytes: jsSourceCheck = %v", n, len(src), err)
		}
	}
}

// jsAfterParen are sources where a / follows a ): after the ( of an if,
// while, for or with it may start a regular expression, which goja
// nests as deep as its groups; after any other, it is a division, past
// a line break or a comment too.
var jsAfterParen = []string{
	"var q = 1, s = '';\nif (q) /((((((((((a))))))))))/.test(s);\n",
	"var q = 1, s = '';\nif (q) /[(]((((((((((a))))))))))/.test(s);\n",
	"var q = 0;\nwhile (q) /((((((((((a))))))))))/g;\n",
	"for (var q = 0; q < 0;) /((((((((((a))))))))))/g;\n",
	"var q = {};\nwith (q) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nif\n(q) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nif /* c */ (q) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nif (q)\n/((((((((((a))))))))))/g;\n",
	"var q = 1;\nif (q) // c\n/((((((((((a))))))))))/g;\n",
	"var q = 1;\nif ((q)) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nif (q) (q) / (((((((((q)))))))));\n",
	"var q = 1, g = 2;\n(q)\n/q/g;\n",
	"var q = 1, g = 2, f = function(){};\nf(q) /* c\n*/ / q / g;\n",
	"var q = 1, g = 2, f = function(){};\nf(q) // c\n/ q / g;\n",
	"var q = 1, g = 2;\nq = [(q) / q / g, (q)/(((((((((q)))))))))];\n",
	"var q = 1, g = 2;\nq = `${(q)/q/g}` + (q)\n/ (((((((((q)))))))));\n",
	"var q = 1, g = 2, f = function(){};\nf(function(){ return (q) })/q/g;\n",
	"var q = 1;\nif /**/(q) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nif /**/(q) /[(]((((((((((a))))))))))/.x;\n",
	"var q = 1;\nwhile /* c */\n(q) /((((((((((a))))))))))/g;\n",
	"var q = 1;\nwhile /* c */\n(q) /[(]((((((((((a))))))))))/.x;\n",
	"var q = 1, g = 2;\nq = q / (q)\n/ (((((((((q)))))))));\n",
	"var q = 1, g = 2;\nq = /a/ (q) / q / g;\n",
	"var q = 1, g = 2;\nq = /a*/(q) / q / g;\n",
}

// TestJSShadowHeightAfterParen (PR #997 round 14): on each of
// jsAfterParen, jsShadowNest counts at least goja's AST height.
func TestJSShadowHeightAfterParen(t *testing.T) {
	for _, src := range jsAfterParen {
		if ok, _, _ := checkHeightLikeGoja(t, src); !ok {
			t.Errorf("goja rejects %q", src)
		}
	}
}
