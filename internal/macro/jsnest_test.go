package macro

import (
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
)

// gojaRegexps is the byte offsets of the regular expression literals in
// goja's parse of src, and whether goja parsed it without an error.
// goja compiles a literal (and regexp2 reads it) only from a program
// that parsed with none.
func gojaRegexps(src string) ([]int, bool) {
	prg, err := parser.ParseFile(nil, "", src, 0)
	if err != nil {
		return nil, false
	}
	var at []int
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
				at = append(at, int(re.Idx)-1) // ParseFile's base is 1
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
	slices.Sort(at)
	return slices.Compact(at), true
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
	} {
		if !checkRegexpsLikeGoja(t, src) {
			t.Errorf("goja rejects %q", src)
		}
	}
}

// TestJSSourceNestRegexpLikeGojaGenerated checks jsSourceNest's reading
// of / against goja's parser on generated programs, with line breaks
// put at random between tokens.
func TestJSSourceNestRegexpLikeGojaGenerated(t *testing.T) {
	r := rand.New(rand.NewSource(970))
	runs := 20000
	if testing.Short() {
		runs = 2000
	}
	parsed := 0
	for range runs {
		g := &jsGen{r: r}
		g.stmts(3, false, false, false)
		src := g.String()
		if checkRegexpsLikeGoja(t, src) {
			parsed++
		}
		if t.Failed() {
			return
		}
	}
	t.Logf("%d of %d generated programs parsed", parsed, runs)
	if parsed < runs/4 {
		t.Errorf("only %d of %d generated programs parsed", parsed, runs)
	}
}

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
			if g.r.Intn(6) == 0 {
				g.out.WriteByte('\n')
			} else {
				g.out.WriteByte(' ')
			}
		}
		g.out.WriteString(t)
	}
}

func (g *jsGen) pick(n int) int { return g.r.Intn(n) }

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
	switch g.pick(24) {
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
		switch g.pick(6) {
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
		g.w([]string{"x", "1", "'s'", "/re[/]x/g", "this", "null", "`t`", "a.return", "a?.if", "let", "of", "async", "get", "static"}[g.pick(14)])
		return
	}
	switch g.pick(18) {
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
