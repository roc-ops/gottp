package macro

import (
	"math"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
)

// gojaRegexp is a regular expression literal in goja's parse of a
// source: the byte offsets of its opening and closing /, and its
// pattern, the bytes between them.
type gojaRegexp struct {
	at, end int
	pattern string
}

// gojaRegexpLits is the regular expression literals in goja's parse of
// src, by offset, and whether goja parsed it without an error. goja
// compiles a literal (and regexp2 reads it) only from a program that
// parsed with none.
func gojaRegexpLits(src string) ([]gojaRegexp, bool) {
	prg, err := parser.ParseFile(nil, "", src, 0)
	if err != nil {
		return nil, false
	}
	var lits []gojaRegexp
	seen := map[uintptr]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() || seen[v.Pointer()] {
				return
			}
			seen[v.Pointer()] = true
			if re, ok := v.Interface().(*ast.RegExpLiteral); ok {
				// ParseFile's base is 1; Pattern is the source's bytes.
				at := int(re.Idx) - 1
				lits = append(lits, gojaRegexp{at, at + 1 + len(re.Pattern), re.Pattern})
				return
			}
			walk(v.Elem())
		case reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(prg))
	slices.SortFunc(lits, func(a, b gojaRegexp) int { return a.at - b.at })
	return slices.CompactFunc(lits, func(a, b gojaRegexp) bool { return a.at == b.at }), true
}

// gojaRegexps is the byte offsets of the regular expression literals in
// goja's parse of src, and whether goja parsed it without an error.
func gojaRegexps(src string) ([]int, bool) {
	lits, ok := gojaRegexpLits(src)
	var at []int
	for _, l := range lits {
		at = append(at, l.at)
	}
	return at, ok
}

// checkDepthLikeGoja fails t where jsSourceNest could count a regular
// expression literal goja compiles in src as nesting less than goja
// nests it: where jsShadowNest doesn't close a literal at its closing
// /, or counts it less deep than regexpDepth (PR #997 round 11). It
// reports whether goja parsed src, whether jsSourceNestScan read its
// literals exactly where goja does, and whether jsShadowNest counted
// more than goja: a literal goja doesn't read, or one deeper.
func checkDepthLikeGoja(t *testing.T, src string) (parsed, exact, over bool) {
	t.Helper()
	lits, ok := gojaRegexpLits(src)
	if !ok {
		return false, false, false
	}
	closes := map[int]int64{}
	jsShadowNest(src, func(at int, depth int64) { closes[at] = max(closes[at], depth) })
	// The exact counts jsShadowNest takes past the limit, taken at
	// every literal: the least it may count each.
	exactAt := map[int]int64{}
	shadowNest(src, func(at int, depth int64) { exactAt[at] = max(exactAt[at], depth) }, 0)
	var at []int
	for _, l := range lits {
		at = append(at, l.at)
		want, _ := regexpDepth(l.pattern, math.MaxInt)
		if got, ok := exactAt[l.end]; ok && got < int64(want) {
			t.Errorf("jsShadowNest's exact count of /%s/ is %d deep, goja %d, in:\n%q", l.pattern, got, want, src)
		}
		got, ok := closes[l.end]
		switch {
		case !ok:
			t.Errorf("jsShadowNest reads no regular expression closing at %d, goja reads /%s/ there, in:\n%q", l.end, l.pattern, src)
		case got < int64(want):
			t.Errorf("jsShadowNest counts /%s/ %d deep, goja %d, in:\n%q", l.pattern, got, want, src)
		case got > int64(want):
			over = true
		}
		delete(closes, l.end)
	}
	for _, d := range closes {
		if d > 0 {
			over = true
		}
	}
	return true, slices.Equal(nestRegexps(src), at), over
}

// nestRegexps is the byte offsets where jsSourceNest reads a regular
// expression literal in src.
func nestRegexps(src string) []int {
	var at []int
	jsSourceNestScan(src, func(i int) { at = append(at, i) })
	return at
}

// checkRegexpsLikeGoja fails t where jsSourceNest and goja's parser
// don't read the same / in src as a regular expression. A program goja
// rejects is skipped: goja compiles none of its literals.
func checkRegexpsLikeGoja(t *testing.T, src string) bool {
	t.Helper()
	want, ok := gojaRegexps(src)
	if !ok {
		return false
	}
	if got := nestRegexps(src); !slices.Equal(got, want) {
		t.Errorf("regular expressions at %v, goja reads them at %v, in:\n%s", got, want, src)
	}
	return true
}

// TestJSSourceNestRegexpLikeGoja pins the / after each token
// jsSourceNest reads as a regular expression or a division to goja's
// parser's reading (PR #997 round 10): a regular expression read as a
// division wasn't counted, and one regexp2 reads too deep overflowed
// the stack.
func TestJSSourceNestRegexpLikeGoja(t *testing.T) {
	for _, src := range []string{
		// After }: a block, a function or class declaration or an arrow
		// function's body ends a statement; an object literal, a
		// function or class expression or a template's ${} doesn't.
		"{} /a/",
		"{}\n/a/",
		"{ x }\n/a/g.exec(y)",
		"function g(){}\n/a/",
		"function g(){} /a/",
		"async function g(){} /a/",
		"function* g(){} /a/",
		"class C {}\n/a/",
		"class C extends D {} /a/",
		"var f = () => {}\n/a/",
		"var f = async () => {}\n/a/",
		"var f = async x => {}\n/a/",
		"if (1) {}\n/a/",
		"if (1) {} else {} /a/",
		"while (0) {} /a/",
		"for (;;) {} /a/",
		"for (x of y) {} /a/",
		"switch (1) { case 1: /a/ } /b/",
		"try {} catch (e) {} /a/",
		"try {} catch {} /a/",
		"try {} finally {} /a/",
		"do {} while (0) /a/",
		"l: {} /a/",
		"x: /a/",
		"var a = {} / 2",
		"var a = {}\n/ 2",
		"({}) / x",
		"x = {a:1} / y / z",
		"x = {a: {}} / y / z",
		"x = `${1}` / 2 / 3",
		"x = `a${ {} / 2 }b` / 3 / 4",
		"x = function(){} / 2 / 3",
		"x = function(){}\n/ 2 / 3",
		"x = class {} / 2 / 3",
		"x = class extends {} {} / 2 / 3",
		"x = [function(){} / 2, class {} / 3]",
		"x = a ? {} / 2 : function(){} / 3",
		"x = a ? () => {} : /a/",
		"f(() => {}, /a/)",
		"x = { m() {}, n: 1 / 2 / 3 }",
		"x = { m() { return /a/ } }",
		"x = { get m() { return 1 }, n: /a/ }",
		"x = { *m() { yield /a/ } }",
		"x = { async m() { await /a/ } }",
		"x = { async() { return 1 } }",
		"class C { m() {} static s() {} x = 1 / 2 / 3; static { /a/ } }",
		"class C { x = 1\n y() { return /a/ } }",
		"class C { x = a\ninstanceof /a/.constructor; y = b\nin /a/ }",
		"class C { x = a, b in /a/ }",
		"class C { x = async function\nf() {} in /a/; y = function\n*\ng() {} in /b/; z = class\n{} in /c/ }",
		"x = (a) => b / let\n{ /a/ }",
		"async function g() { var f = x => of\n{ } await /a/ }",
		"class C { x = a\n*b / 2 / 3; y = /a/ }",
		"class C { x = a\n#y = /a/ }",
		"let\n{ a } = { a: 1 }",
		"var f = x => a.return, async\n/a/g.lastIndex",
		"var a\n/a/g.x; var b = 1, c\n/b/g.x; let d\n/c/g.x; const e = 1, f = 2\n/ 2 / 3; var g\n= 1\n/ 2 / 3",
		"var a = 1\nx = b, c\n/ 2 / 3",
		"{ let , b\n/ 2 / 3 }",
		"var f = x => {}\nnew X, b\n/ 2 / 3",
		"var f = x => {}, g\n/a/g.x",
		"let a\n(b), c\n/ 2 / 3",
		"let [a] = b, c\n/a/g.x; let {d} = e, f\n/b/g.x",
		"for (var x\nof /a/) ;",
		"for (let x\nof /a/) ;",
		"var a\nfunction f() { /a/ }",
		"var y = x++\n`t`, b\n/a/g.x",
		"x--\n`t${/a/}`, b\n/ 2 / 3",
		"var y = a\n`t`, b\n/a/g.x",
		"async function f() { var f = (x) => y\n{ await /a/ } }",
		"function* g() { f = x => y\n{ yield /a/ } }",
		"do ; while (x) let of\n/a/g.x",
		"do while (a) b; while (c) let of\n/a/g.x",
		"do if (a) while (b) c; while (d) let of\n/a/g.x",
		"do do a; while (b) while (c) let of\n/a/g.x",
		"do { } while (x)\nlet of\n/a/g.x",
		"var a = function () { var b }, c\n/a/g.x",
		"var a = b ? c : d, e\n/a/g.x",
		"l: for (;;) { break l\n/a/g.x; continue l\n/b/g.x; break\n/c/g.x }",
		"for (var a = 1, b; ;) { var c = [d, e]\n/ 2 / 3 }",
		"for (x of y) let\n{ /a/ }",
		"if (x) let\n{ /a/ }",
		"if (x) {} else let\n{ /b/ }",
		"while (x) let\n{ /a/ }",
		"with (x) let\n{ /a/ }",
		"l: let\n{ /a/ }",
		"switch (x) { case 1: let\n{ a } = { a: /a/ }; default: let\n{ b } = { b: /b/ } }",
		"switch (x) { case a ? b : c: let\n{ d } = /a/ }",
		"class C { x = a\n`t${/a/}`; y = /b/ }",
		"x = a\n`${/a/}` / 2 / 3",
		// Other tokens: names, keywords that are names, contextual
		// keywords, ++ and --.
		"x = a / 2 / 3",
		"x = a.return / 2 / 3",
		"x = a.if / 2 / 3",
		"x = a?.default / 2 / 3",
		"x = this / 2 / 3",
		"x = a++ / 2 / 3",
		"x = a--\n/b/g",
		"x = a\n++b\n/c/g",
		"x = ++/a/.lastIndex",
		"var let = 1; x = let / 2 / 3",
		"var of = 1; x = of / 2 / 3",
		"for (x of /a/.exec('a')) {}",
		"for (var of of [1]) x = of / 2 / 3",
		"var yield = 1; x = yield / 2 / 3",
		"function* g() { yield /a/ }",
		"function* g() { var f = () => { var yield; return yield / 2 / 3 } }",
		"function* g() { var f = () => yield /a/ }",
		"var await = 1; x = await / 2 / 3",
		"async function g() { await /a/ }",
		"async function g() { var f = () => await / 2 / 3 }",
		"function g() { var f = async () => await /a/ }",
		"var f = async x => await /a/",
		"var async = 1; x = async / 2 / 3",
		"x = typeof /a/",
		"x = void /a/",
		"x = delete /a/.x",
		"x = a in /a/",
		"x = a instanceof /a/.constructor",
		"x = new /a/.constructor",
		"function f() { return /a/ }",
		"function f() { return\n/a/ }",
		"throw /a/",
		"do /a/.exec(x); while (0)",
		"if (1) /a/.exec(x); else /b/.exec(x)",
		"debugger\n/a/",
		"x = a ? /a/ : /b/",
		"x = a?.5:/a/",
		"x = [/a/, /b/]",
		"x = (/a/)",
		"x = a /= 2 / 3",
		"x /= /a/.lastIndex",
		"x = a\n/b/g",
		// PR #997 round 11: goja's white space, numbers, flags and
		// escaped names.
		"{}\u0085/a/",
		"if (1)\u0085/a/",
		"x = 1\u00a0in /a/",
		"x = 0x1F\u2028typeof /a/",
		"x = /b/\u00a0in /a/",
		"x = 1nin /a/",
		"x = /b/in /a/",
		"x = /b/instanceof /a/.constructor",
		"x = /b/gin / 2",
		"var \\u{62}return = 1; x = \\u{62}return / 1 / 2",
	} {
		if !checkRegexpsLikeGoja(t, src) {
			t.Errorf("goja rejects %q", src)
		}
	}
}

// TestJSShadowNestTemplates checks jsShadowNest's count of ${ (PR #997
// round 11): a } closes a ${ only where no bracket opened since it may
// still be open, and that holds for ${ nested past shTK too.
func TestJSShadowNestTemplates(t *testing.T) {
	deep := func(n int, in string) string {
		return strings.Repeat("`${ ", n) + in + strings.Repeat(" }`", n)
	}
	for _, src := range []string{
		"x = `a${ {b: 1}.b }c${ (() => { return /(a)/ })() }`",
		"x = `${ `${ {a: 1}.a }` + {b: /((b))/}.b }`",
		"x = `${ a }`; { if (x) { y = `${ {b: 1} }` } } /((a))/",
		"x = " + deep(shTK, "{a: /((a))/}.a") + "; y = {a: /((b))/}",
		"x = " + deep(shTK+1, "{a: /((a))/}.a") + "; y = {a: /((b))/}",
		"x = " + deep(shTK+3, "{a: `${ {b: /((a))/} }`}.a") + "; y = [{a: /((b))/}]",
		"x = `${ `${ `${ `${ `${ `${ 1 }` }` }` }` }` + {a: 1}.a }`; /((c))/",
	} {
		if parsed, _, _ := checkDepthLikeGoja(t, src); !parsed {
			t.Errorf("goja rejects %q", src)
		}
	}
}

// TestJSSourceNestRegexpLikeGojaGenerated checks, on generated
// programs, what jsSourceNest guarantees (PR #997 round 11): for every
// program goja parses, every regular expression literal goja compiles
// counts at least as deep as goja nests it (checkDepthLikeGoja). The
// programs have line breaks, comments and Unicode white space between
// tokens, keywords as property names, contextual keywords as names,
// ++ and -- across lines, BigInts and escaped names. It logs how often
// jsSourceNestScan reads a literal other than goja does and how often
// jsShadowNest counts more than goja: both are allowed. The race
// detector makes the full run slow; under it a fixed sample runs.
func TestJSSourceNestRegexpLikeGojaGenerated(t *testing.T) {
	runs := 20000
	if testing.Short() || raceEnabled {
		runs = 1000
	}
	parsed, inexact, over := jsGenCheck(t, 970, runs)
	t.Logf("%d of %d generated programs parsed; jsSourceNestScan read / other than goja in %d, jsShadowNest counted more in %d", parsed, runs, inexact, over)
	// About a quarter parse; this only catches a generator gone wrong.
	if parsed < runs/5 {
		t.Errorf("only %d of %d generated programs parsed", parsed, runs)
	}
}

// jsGenCheck runs checkDepthLikeGoja on runs programs jsGen writes from
// seed, and counts those goja parsed, those jsSourceNestScan read other
// than goja, and those jsShadowNest counted more than goja.
func jsGenCheck(t *testing.T, seed int64, runs int) (parsed, inexact, over int) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	for range runs {
		g := &jsGen{r: r}
		g.program()
		ok, exact, more := checkDepthLikeGoja(t, g.String())
		if ok {
			parsed++
			if !exact {
				inexact++
			}
			if more {
				over++
			}
		}
		if t.Failed() {
			return
		}
	}
	return
}

// jsGenLeaves are the operands jsGen writes: names, keywords as
// property names, contextual keywords as names, escaped names, numbers
// and BigInts, strings, templates, and regular expressions with groups
// and subtracted classes, with flags or without.
var jsGenLeaves = []string{"x", "1", "'s'", "/re[/]x/g", "this", "null", "`t`", "a.return", "a?.if", "let", "of", "async", "get", "static",
	"a.if", "a.in", "a.class", "a.default", "a.static", "a.let", "a.await", "await", "yield",
	"1n", "0x1Fn", "1.5e+3", "\\u{62}x", "\\u0061", "/((a))[b-[c]]/y", "/b/", "/(?:[-[a]])/i"}

// jsGen writes a random JavaScript program, a token at a time, with a
// space or a line break between tokens.
type jsGen struct {
	r   *rand.Rand
	out strings.Builder
}

func (g *jsGen) String() string { return g.out.String() }

// w writes tokens, each after a space or (sometimes) a line break.
func (g *jsGen) w(toks ...string) {
	for _, t := range toks {
		if g.out.Len() > 0 {
			g.sep()
		}
		g.out.WriteString(t)
	}
}

// jsGenBreaks are what jsGen writes between tokens to break a line, as
// goja's lexer reads one: LF, CR LF, U+2028, U+2029, and comments that
// end a line or hold a line break.
var jsGenBreaks = []string{"\n", "\n", "\n", "\r\n", "\u2028", "\u2029", "//c\n", "/*\n*/", "/*\u2028*/"}

// jsGenSpaces are what jsGen writes between tokens on a line: spaces
// goja's lexer skips (U+0085, U+00A0, U+FEFF and the Zs spaces among
// them), and comments on one line.
var jsGenSpaces = []string{" ", " ", " ", " ", "\t", "\v", "/*c*/", "\u0085", "\u00a0", "\ufeff", "\u3000", "\u1680", "\u2009"}

// sep writes a line break (one in six) or a space, between tokens, and
// rarely an HTML-like comment, which goja rejects.
func (g *jsGen) sep() {
	if g.r.Intn(1000) == 0 {
		g.out.WriteString("<!--c\n")
		return
	}
	if g.r.Intn(6) == 0 {
		g.out.WriteString(jsGenBreaks[g.r.Intn(len(jsGenBreaks))])
		return
	}
	if g.r.Intn(3) == 0 {
		g.out.WriteString(jsGenSpaces[g.r.Intn(len(jsGenSpaces))])
		return
	}
	g.out.WriteByte(' ')
}

func (g *jsGen) pick(n int) int { return g.r.Intn(n) }

// program writes a program: statements, after a #! line one time in
// four (goja reads #! at the very start of any source it parses, a
// script or a string eval compiles, as a comment's start), whose text
// would read as code otherwise.
func (g *jsGen) program() {
	if g.pick(4) == 0 {
		g.out.WriteString("#!")
		for range g.pick(3) + 1 {
			g.out.WriteString(jsGenHashbang[g.pick(len(jsGenHashbang))])
		}
		g.out.WriteString([]string{"\n", "\r\n", "\r", "\u2028", "\u2029"}[g.pick(5)])
	}
	g.stmts(3, false, false, false)
}

// jsGenHashbang is what a #! line holds.
var jsGenHashbang = []string{"/usr/bin/env node", "\\x", "'", "\"", "`", "}", "${", "/*", "[", "(", "/", " "}

func (g *jsGen) stmts(d int, fn, gen, async bool) {
	for range g.pick(3) + 1 {
		g.stmt(d, fn, gen, async)
	}
}

func (g *jsGen) stmt(d int, fn, gen, async bool) {
	if d <= 0 {
		g.expr(0, gen, async)
		g.w(";")
		return
	}
	switch g.pick(25) {
	case 0:
		g.expr(d-1, gen, async)
		g.w(";")
	case 1:
		g.w("{")
		g.stmts(d-1, fn, gen, async)
		g.w("}")
	case 2:
		g.w("if", "(")
		g.expr(d-1, gen, async)
		g.w(")")
		g.stmt(d-1, fn, gen, async)
		if g.pick(2) == 0 {
			g.w("else")
			g.stmt(d-1, fn, gen, async)
		}
	case 3:
		g.w("for", "(", "var", "i", "=")
		g.expr(d-1, gen, async)
		g.w(";")
		g.expr(d-1, gen, async)
		g.w(";", ")")
		g.stmt(d-1, fn, gen, async)
	case 4:
		g.w("for", "(", "var", "x", "of")
		g.expr(d-1, gen, async)
		g.w(")")
		g.stmt(d-1, fn, gen, async)
	case 5:
		g.w("while", "(")
		g.expr(d-1, gen, async)
		g.w(")")
		g.stmt(d-1, fn, gen, async)
	case 6:
		g.w("do")
		g.stmt(d-1, fn, gen, async)
		g.w("while", "(")
		g.expr(d-1, gen, async)
		g.w(")")
	case 7:
		g.fn(d, true)
	case 8:
		g.class(d, true, gen, async)
	case 9:
		g.w("switch", "(")
		g.expr(d-1, gen, async)
		g.w(")", "{", "case")
		g.expr(d-1, gen, async)
		g.w(":")
		g.stmts(d-1, fn, gen, async)
		g.w("default", ":")
		g.stmts(d-1, fn, gen, async)
		g.w("}")
	case 10:
		g.w("try", "{")
		g.stmts(d-1, fn, gen, async)
		if g.pick(2) == 0 {
			g.w("}", "catch", "(", "e", ")", "{")
		} else {
			g.w("}", "catch", "{")
		}
		g.stmts(d-1, fn, gen, async)
		g.w("}", "finally", "{")
		g.stmts(d-1, fn, gen, async)
		g.w("}")
	case 11:
		g.w("l", ":")
		g.stmt(d-1, fn, gen, async)
	case 12:
		if fn {
			g.w("return")
			g.expr(d-1, gen, async)
			g.w(";")
		} else {
			g.w("debugger", ";")
		}
	case 13:
		if gen {
			g.w("yield")
		} else if async {
			g.w("await")
		}
		g.expr(d-1, gen, async)
		g.w(";")
	case 14:
		g.w([]string{"let", "const", "var"}[g.pick(3)], "{", "a", ",", "b", "}", "=")
		g.expr(d-1, gen, async)
		g.w(";")
	case 15:
		// An expression statement that ends at a line break.
		g.expr(d-1, gen, async)
		g.out.WriteString("\n")
	case 16:
		g.w(";")
	case 17:
		g.w("throw")
		g.expr(d-1, gen, async)
		g.w(";")
	case 18:
		g.w("for", "(", "x", "in")
		g.expr(d-1, gen, async)
		g.w(")")
		g.stmt(d-1, fn, gen, async)
	case 19:
		g.w("var", "f", "=")
		g.arrow(d-1, gen, async)
		g.out.WriteString("\n")
	case 20:
		// A declaration list, some names without a value, that may end
		// at a line break.
		g.w([]string{"let", "var"}[g.pick(2)])
		for k := g.pick(3); ; k-- {
			g.w([]string{"a", "async", "of", "let", "yield"}[g.pick(5)])
			if g.pick(2) == 0 {
				g.w("=")
				g.expr(d-1, gen, async)
			}
			if k <= 0 {
				break
			}
			g.w(",")
		}
		if g.pick(2) == 0 {
			g.w(";")
		} else {
			g.out.WriteString("\n")
		}
	case 22:
		g.w("for", "(", "let", "of", "of")
		g.expr(d-1, gen, async)
		g.w(")")
		g.stmt(d-1, fn, gen, async)
	case 21:
		g.w("l", ":", "for", "(", ";", ";", ")", "{", []string{"break", "continue"}[g.pick(2)])
		if g.pick(2) == 0 {
			g.w("l")
		}
		g.out.WriteString("\n")
		g.stmts(d-1, fn, gen, async)
		g.w("}")
	default:
		g.expr(d-1, gen, async)
		g.w(";")
	}
}

func (g *jsGen) fn(d int, decl bool) {
	gen, async := g.pick(3) == 0, g.pick(3) == 0
	if async {
		g.w("async")
	}
	g.w("function")
	if gen {
		g.w("*")
	}
	if decl || g.pick(2) == 0 {
		g.w("f")
	}
	g.w("(", "a", ",", "b", "=")
	g.expr(d-1, gen, async)
	g.w(")", "{")
	g.stmts(d-1, true, gen, async)
	g.w("}")
}

func (g *jsGen) class(d int, decl bool, gen, async bool) {
	g.w("class")
	if decl || g.pick(2) == 0 {
		g.w("C")
	}
	if g.pick(2) == 0 {
		g.w("extends")
		g.primary(d-1, gen, async)
	}
	g.w("{")
	for range g.pick(4) {
		switch g.pick(7) {
		case 6:
			// A field named async: the method on the next line isn't
			// async.
			g.w("async")
			g.out.WriteString("\n")
			g.w("mm", "(", ")", "{")
			g.stmts(d-1, true, false, false)
			g.w("}")
		case 0:
			g.w("x", "=")
			g.expr(d-1, false, false)
			g.w(";")
		case 1:
			g.w("static", "{")
			g.stmts(d-1, false, false, false)
			g.w("}")
		default:
			mgen, masync := g.pick(3) == 0, g.pick(3) == 0
			if g.pick(3) == 0 {
				g.w("static")
			}
			if masync {
				g.w("async")
			}
			if mgen {
				g.w("*")
			}
			g.w([]string{"m", "get", "async", "of", "if"}[g.pick(5)], "(", ")", "{")
			g.stmts(d-1, true, mgen, masync)
			g.w("}")
		}
	}
	g.w("}")
}

func (g *jsGen) arrow(d int, gen, async bool) {
	a := g.pick(3) == 0
	if a {
		g.w("async")
	}
	if g.pick(2) == 0 {
		g.w("x")
	} else {
		g.w("(", "x", ")")
	}
	g.w("=>")
	if g.pick(2) == 0 {
		g.w("{")
		g.stmts(d-1, true, false, a)
		g.w("}")
		return
	}
	if a != async {
		gen = false
	}
	g.expr(d-1, gen, a)
}

func (g *jsGen) primary(d int, gen, async bool) {
	if d <= 0 {
		g.w(jsGenLeaves[g.pick(len(jsGenLeaves))])
		return
	}
	switch g.pick(19) {
	case 17:
		// A name, a keyword as a property name, or a contextual keyword
		// as a name, then ++ or -- on the next line: postfix where
		// goja's lexer inserts no semicolon after the name.
		g.w([]string{"x", "a.if", "a.in", "a.class", "a.default", "a.static", "a.let", "a.await", "static", "await", "let", "async", "yield", "of"}[g.pick(14)])
		g.out.WriteString(jsGenBreaks[g.r.Intn(len(jsGenBreaks))])
		g.out.WriteString([]string{"++", "--"}[g.pick(2)])
	case 0:
		g.w("`t${")
		g.out.WriteString(" ")
		g.expr(d-1, gen, async)
		g.w("}t`")
	case 1:
		g.w("{", "a", ":")
		g.expr(d-1, gen, async)
		g.w(",", "b", "(", ")", "{", "return")
		g.expr(d-1, false, false)
		g.w("}", ",", "...", "x", "}")
	case 2:
		g.w("[")
		g.expr(d-1, gen, async)
		g.w(",")
		g.expr(d-1, gen, async)
		g.w("]")
	case 3:
		g.w("(")
		g.expr(d-1, gen, async)
		g.w(")")
	case 4:
		g.fn(d, false)
	case 5:
		g.w("(")
		g.arrow(d, gen, async)
		g.w(")")
	case 6:
		g.w("(")
		g.class(d, false, gen, async)
		g.w(")")
	case 7:
		g.w("new", "X", "(")
		g.expr(d-1, gen, async)
		g.w(")")
	case 8:
		g.w([]string{"typeof", "void", "!", "-", "delete"}[g.pick(5)])
		g.primary(d-1, gen, async)
	case 9:
		g.w("++", "x")
	case 10:
		g.w("x", []string{"++", "--"}[g.pick(2)])
	case 11:
		g.w("a", "?.", "[")
		g.expr(d-1, gen, async)
		g.w("]")
	case 12:
		g.w("f", "(")
		g.expr(d-1, gen, async)
		g.w(")")
	case 13:
		if gen {
			g.w("(", "yield")
			g.expr(d-1, gen, async)
			g.w(")")
			return
		}
		g.w("(", "yield", ")")
	case 14:
		if async {
			g.w("(", "await")
			g.expr(d-1, gen, async)
			g.w(")")
			return
		}
		g.w("(", "await", ")")
	default:
		g.primary(0, gen, async)
	}
}

func (g *jsGen) expr(d int, gen, async bool) {
	g.primary(d, gen, async)
	for d > 0 && g.pick(3) != 0 {
		switch g.pick(8) {
		case 0:
			g.w("?")
			g.expr(d-1, gen, async)
			g.w(":")
			g.expr(d-1, gen, async)
			return
		case 1:
			g.w([]string{"=", "/=", "+="}[g.pick(3)])
		default:
			g.w([]string{"/", "/", "+", "*", "-", "<", "&&", "??", "in", "instanceof", "==", ","}[g.pick(12)])
		}
		g.primary(d-1, gen, async)
	}
}

// jsQuirks are programs where goja's lexer reads a / or } in a way
// jsSourceNestScan's may not (review r997g, PR #997 round 11): a
// keyword as a property name, or a contextual keyword as a name, then
// ++ or -- on the next line (goja inserts no semicolon after it), for
// (let of of, async before a comment that holds a line break, U+0085
// (white space to goja), numbers and flags followed by a space past
// ASCII, a BigInt or flags followed by in, an escaped name, and a class
// field named async. DEEP stands for a regular expression class nested
// as regexp2 recurses on it.
var jsQuirks = []string{
	"var a = {}; var x = a.if\n++\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.in\n--\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.class\n++\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.default\n++\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.static\n++\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.let\n++\n/ 1; /DEEP/y;",
	"var a = {}; var x = a.await\n++\n/ 1; /DEEP/y;",
	"var static = 5; var x = static\n--\n/ 1; /DEEP/y;",
	"var await = 5; var x = await\n++\n/ 1; /DEEP/y;",
	"var await = 5; var x = await\r++\n/ 1; /DEEP/y;",
	"var let = 5; var x = let\n++\n/ 1; /DEEP/y;",
	"try { for (let of of /DEEP/y) ; } catch (e) {}",
	"var async = 1; var x = async//c\n--\n/ 1; /DEEP/y;",
	"var async = 1; var x = typeof async/*\n*/function(){} / 1; /DEEP/y;",
	"{}\u0085/DEEP/y;",
	"if (1)\u0085/DEEP/y;",
	"function g() { return\u0085/DEEP/y; }",
	"var x = 1\u00a0in /DEEP/y;",
	"var x = 1\u3000in /DEEP/y;",
	"var x = /b/\u00a0in /DEEP/y;",
	"var x = 1nin /DEEP/y;",
	"var x = 1ninstanceof /DEEP/y.constructor;",
	"var x = /b/in /DEEP/y;",
	"var x = /b/instanceof /DEEP/y.constructor;",
	"var \\u{62}return = 1; var x = \\u{62}return / 1; /DEEP/y;",
	"class C { async\n mm(){ var await = 1; var q = await / 1; /DEEP/y; } }",
	// goja's lexer ends a class at a line break without an error, and
	// at the end of the source closes the literal.
	"var x = /[\n; /DEEP/y;",
	"var x = /[\r\n; /DEEP/y;",
	"var x = /[\\\n]/; /DEEP/y;",
	"var x = 1; /DEEP[",
	"var x = 1; /DEEP[\\",
}

// jsDeep is DEEP in jsQuirks, n levels deep.
func jsDeep(n int) string {
	return "[" + strings.Repeat("'[!-[';", n) + "c]"
}

// TestJSSourceNestQuirks (PR #997 round 11): in each of jsQuirks goja
// compiles the literal, and jsSourceNest counts it at least as deep as
// goja nests it, so one nested past the limit fails, where before it
// was missed.
func TestJSSourceNestQuirks(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	for _, q := range jsQuirks {
		src := strings.Replace(q, "DEEP", jsDeep(3), 1)
		if ok, _, _ := checkDepthLikeGoja(t, src); !ok {
			t.Errorf("goja rejects %q", src)
		}
		JSSourceNest = 1000
		src = strings.Replace(q, "DEEP", jsDeep(1000), 1)
		if at := jsSourceNest(src); at < 0 {
			t.Errorf("jsSourceNest passes %.120q", src)
		}
		JSSourceNest = saved
	}
}

// TestJSShadowNestBrackets (PR #997 round 11): brackets goja nests
// count, after a / goja reads as a division where jsSourceNestScan
// reads a regular expression and so reads the code after it as a
// template's or a string's text: jsShadowNest reads both.
func TestJSShadowNestBrackets(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	JSSourceNest = 1000
	const n = 600
	for _, src := range []string{
		"var a = {}; var x = a.if\n++\n/ 1; /[`]/; var y = " + strings.Repeat("(", n) + "1" + strings.Repeat(")", n) + ";",
		"var a = {}; var x = a.if\n++\n/ 1; /[`]/; var y = " + strings.Repeat("[", n) + strings.Repeat("]", n) + ";",
		"var a = {}; var x = a.if\n++\n/ 1; /'/; var y = " + strings.Repeat("{a:", n) + "1" + strings.Repeat("}", n) + "; //'",
	} {
		if _, err := parser.ParseFile(nil, "", src, 0); err != nil {
			t.Fatalf("goja rejects %.80q: %v", src, err)
		}
		if at := jsShadowNest(src, nil); at < 0 {
			t.Errorf("jsShadowNest passes %.80q", src)
		}
		if at := jsSourceNest(src); at < 0 {
			t.Errorf("jsSourceNest passes %.80q", src)
		}
	}
}

// TestJSShadowNestRegexpExact (PR #997 round 11): where jsShadowNest's
// bound on a regular expression literal's classes passes the limit, it
// takes the exact count, so classes side by side that each subtract
// one (regexp2 stops at the second: a subtraction must be last) pass;
// subtractions nested in each other still fail, and so does a literal
// that readings opened at different / read at once, where no one
// pattern is known and the bound stands.
func TestJSShadowNestRegexpExact(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	JSSourceNest = 1000
	const n = 1200
	nested := "[" + strings.Repeat("a-[", n) + "b" + strings.Repeat("]", n+1)
	for _, c := range []struct {
		src  string
		fail bool
	}{
		{"x = /(?=a)" + strings.Repeat("[!--[]", n) + "/;", false},
		{"x = /(?=a)" + strings.Repeat("[!--[^]", n) + "/;", false},
		{"x = /" + strings.Repeat("[!-[a]", n) + "/u;", false},
		{"x = /" + strings.Repeat("[a-z0-9.-[_]", n) + "/;", false},
		{"x = /" + nested + "/;", true},
		{"x = /(?=a)" + nested + "/y;", true},
		{"y = (b) / [/" + nested + "/];", true},
		{"y = /(?=x)[" + strings.Repeat("a-[", n) + "b", true},
		{"y = /(?=x)" + strings.Repeat("[!-[a]", n) + "[", false},
	} {
		if _, err := parser.ParseFile(nil, "", c.src, 0); err != nil {
			t.Fatalf("goja rejects %.80q: %v", c.src, err)
		}
		if at := jsShadowNest(c.src, nil); (at >= 0) != c.fail {
			t.Errorf("jsShadowNest(%.80q) = %d, want failing %v", c.src, at, c.fail)
		}
	}
}

// TestJSShadowNestBundle (PR #997 round 11): on a source like a
// minified bundle, where the same few lines of code repeat on long
// lines with many divisions, regular expressions and brackets,
// jsShadowNest's count, which reads each / it can't be sure of both
// ways, stays near what the code nests, far under JSSourceNest: it
// doesn't add up as the source grows.
func TestJSShadowNestBundle(t *testing.T) {
	const mod = `!function(e){var t=function(n,r){return n/r/2},o=/[a-z]+\/(\d+)[)}\]]?/g,i=` + "`${e.length/2}px${[1].map(x=>{return {v:x/1}.v}).join(\"\")}`" + `,a={k:"(",v:'[{',w:/\(/.source};M.push(t(8,2)/2+(o.test("ab/12")?1:0)+i.length/1+{q:1}.q/1);for(var s=0;s<3;s++){if(s%2){M.push(s/1)}else{M.push(/x\/[/]/.test("x//")?s/1:0)}}}("abcd");`
	src := "var M=[];" + strings.Repeat(mod, 2000)
	if _, err := parser.ParseFile(nil, "", src, 0); err != nil {
		t.Fatal(err)
	}
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	// The least limit jsShadowNest passes the source at.
	lo, hi := 1, saved
	for lo < hi {
		JSSourceNest = (lo + hi) / 2
		if jsShadowNest(src, nil) >= 0 {
			lo = JSSourceNest + 1
		} else {
			hi = JSSourceNest
		}
	}
	if lo > 100 {
		t.Errorf("jsShadowNest counts the bundle %d deep, want at most 100", lo)
	}
	t.Logf("jsShadowNest counts the bundle %d deep", lo)
}
