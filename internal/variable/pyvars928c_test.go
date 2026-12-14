package variable

import (
	"strings"
	"testing"
)

// pyDeadBranch puts stmt in an if 0: block after k = "upper": Python's
// compile fails the whole body on a syntax error in dead code too.
func pyDeadBranch(stmt string) string {
	return "k = \"upper\"\nif 0:\n    " + strings.ReplaceAll(stmt, "\n", "\n    ") + "\n"
}

// pyVarsReview928c are the bodies review r928c of PR #928 found gottp
// reading differently from Python TTP 0.10.1 with no finding, or failing
// where Python TTP loads them (#904). want, unread and syntax are as in
// pyVarsReview928a.
var pyVarsReview928c = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// 1: Python's compile-time syntax errors, in dead code too.
	{"dead: import __debug__", pyDeadBranch("import __debug__"), "", nil, "cannot assign to __debug__"},
	{"dead: import as __debug__", pyDeadBranch("import a as __debug__"), "", nil, "cannot assign to __debug__"},
	{"dead: import __debug__.a", pyDeadBranch("import __debug__.a"), "", nil, "cannot assign to __debug__"},
	{"dead: from import __debug__", pyDeadBranch("from a import (__debug__)"), "", nil, "cannot assign to __debug__"},
	{"dead: from import as __debug__", pyDeadBranch("from a import b as __debug__"), "", nil, "cannot assign to __debug__"},
	{"dead: def __debug__", pyDeadBranch("def __debug__(): pass"), "", nil, "cannot assign to __debug__"},
	{"dead: class __debug__", pyDeadBranch("class __debug__: pass"), "", nil, "cannot assign to __debug__"},
	{"dead: x.__debug__ =", pyDeadBranch("x.__debug__ = 1"), "", nil, "cannot assign to __debug__"},
	{"dead: for x.__debug__", pyDeadBranch("for x.__debug__ in y: pass"), "", nil, "cannot assign to __debug__"},
	{"dead: with as x.__debug__", pyDeadBranch("with a as x.__debug__: pass"), "", nil, "cannot assign to __debug__"},
	{"dead: x.__debug__: int", pyDeadBranch("x.__debug__: int = 1"), "", nil, "cannot assign to __debug__"},
	{"dead: [x.__debug__] =", pyDeadBranch("[x.__debug__] = [1]"), "", nil, "cannot assign to __debug__"},
	{"dead: future import", pyDeadBranch("from __future__ import annotations"), "", nil, "from __future__ imports must occur at the beginning of the file"},
	{"future after a statement", "k = 1; from __future__ import annotations\n", "", nil, "from __future__ imports must occur at the beginning of the file"},
	{"future after two docstrings", "\"\"\"d\"\"\"\n\"\"\"e\"\"\"\nfrom __future__ import annotations\n", "", nil, "from __future__ imports must occur at the beginning of the file"},
	{"relative future late", "x = 1\nfrom .__future__ import annotations\n", "", nil, "from __future__ imports must occur at the beginning of the file"},
	{"future nope", "from __future__ import nope\n", "", nil, "future feature nope is not defined"},
	{"future *", "from __future__ import *\n", "", nil, "future feature * is not defined"},
	{"future braces", "from __future__ import annotations, braces\n", "", nil, "not a chance"},
	{"dead: {a := 1: 2}", pyDeadBranch("{a := 1: 2}"), "", nil, "invalid syntax"},
	{"dead: lambda {a := 1: 2}", pyDeadBranch("(lambda: {a := 1: 2})"), "", nil, "invalid syntax"},
	{"dead: f(genexp, )", pyDeadBranch("f(a for a in b, )"), "", nil, "Generator expression must be parenthesized"},
	{"dead: class C(genexp)", pyDeadBranch("class C(x for x in y): pass"), "", nil, "invalid syntax"},
	{"dead: class C(genexp,)", pyDeadBranch("class C(x for x in y,): pass"), "", nil, "Generator expression must be parenthesized"},
	{"dead: walrus rebinds", pyDeadBranch("[(x := 1) for x in y]"), "", nil, "cannot rebind comprehension iteration variable 'x'"},
	{"dead: walrus rebinds outer", pyDeadBranch("[[(x := 1) for _ in y] for x in z]"), "", nil, "cannot rebind comprehension iteration variable 'x'"},
	{"dead: walrus rebinds unpacked", pyDeadBranch("{1: (x := 1) for [x, *z] in y}"), "", nil, "cannot rebind comprehension iteration variable 'x'"},
	{"dead: walrus in if rebinds", pyDeadBranch("[x for x in y if (x := 1)]"), "", nil, "cannot rebind comprehension iteration variable 'x'"},
	{"dead: walrus in lambda default", pyDeadBranch("[lambda a=(x := 1): a for x in y]"), "", nil, "cannot rebind comprehension iteration variable 'x'"},
	{"dead: walrus in iterable", pyDeadBranch("[x for x in (y := [1])]"), "", nil, "cannot be used in a comprehension iterable expression"},
	{"dead: walrus in lambda in iterable", pyDeadBranch("[x for x in (lambda: (y := 1))()]"), "", nil, "cannot be used in a comprehension iterable expression"},
	{"walrus comprehension in class", "class C:\n    [(x := 1) for _ in y]\n", "", nil, "cannot be used in a class body"},
	{"walrus comprehension in class in def", "def f():\n    class C:\n        [[(x := 1) for _ in y] for _ in z]\n", "", nil, "cannot be used in a class body"},
	// ... and the shapes Python compiles stay as they were.
	{"future at the start", "\"\"\"doc\"\"\"\nfrom __future__ import annotations, division\nfrom __future__ import generator_stop\nk = 1\n", `{"__doc__":"doc","annotations":{"compiler_flag":16777216,"mandatory":[4,0,0,"alpha",0],"optional":[3,7,0,"beta",1]},"division":{"compiler_flag":131072,"mandatory":[3,0,0,"alpha",0],"optional":[2,2,0,"alpha",2]},"generator_stop":{"compiler_flag":0,"mandatory":[3,7,0,"alpha",0],"optional":[3,5,0,"beta",1]},"k":1}`, []string{}, ""},
	{"dead: walrus in lambda body", pyDeadBranch("[lambda: (x := 1) for x in y]"), `{"k":"upper"}`, nil, ""},
	{"dead: walrus in class lambda", "k = \"upper\"\nclass C:\n    g = lambda: [(x := 1) for _ in y]\n", "", []string{"C"}, ""},
	{"dead: genexp in parens", pyDeadBranch("f((x for x in y), )"), `{"k":"upper"}`, nil, ""},
	{"dead: class C((genexp))", pyDeadBranch("class C((x for x in y)): pass"), `{"k":"upper"}`, nil, ""},
	{"dead: {(a := 1): 2}", pyDeadBranch("{(a := 1): 2}"), `{"k":"upper"}`, nil, ""},
	{"dead: del x.__debug__", pyDeadBranch("del x.__debug__"), `{"k":"upper"}`, nil, ""},
	{"dead: x.__debug__ +=", pyDeadBranch("x.__debug__ += 1"), `{"k":"upper"}`, nil, ""},
	{"dead: import a.__debug__", pyDeadBranch("import a.__debug__"), `{"k":"upper"}`, nil, ""},
	// 2: PEP 701 f-strings (Python 3.12) are text with a finding.
	{"PEP 701 quote", "k = f\"{\"x\"}\"\n", "", []string{"k"}, ""},
	{"PEP 701 spec", "k = f\"{\"a\":}\"\n", "", []string{"k"}, ""},
	{"PEP 701 nested spec", "k = f\"{1:{\"x\"}}\"\n", "", []string{"k"}, ""},
	{"PEP 701 conversion spec", "x = 1\nk = f\"{x!r:{\"a\"}}\"\n", "", []string{"k"}, ""},
	{"PEP 701 triple", "k = f\"\"\"{1:{\"\"\"<3\"\"\"}}\"\"\"\n", "", []string{"k"}, ""},
	{"PEP 701 nested f-string", "k = f\"{1:{f\"{\"<3\"}\"}}\"\n", "", []string{"k"}, ""},
	{"149 f-strings", "k = " + strings.Repeat("f\"{", 149) + "1" + strings.Repeat("}\"", 149) + "\n", "", []string{"k"}, ""},
	{"150 f-strings", "k = " + strings.Repeat("f\"{", 150) + "1" + strings.Repeat("}\"", 150) + "\n", "", nil, "too many nested f-strings"},
	// 3: a name's characters must be XID before NFKC, and after it.
	{"NFKC U+037A", "\u037a = 1\n", "", nil, "invalid character"},
	{"NFKC U+309B", "\u309b = 1\n", "", nil, "invalid character"},
	{"NFKC x U+309B", "x\u309b = 1\n", "", nil, "invalid character"},
	{"NFKC U+0E33 first", "\u0e33 = 1\n", "", nil, "invalid character"},
	{"NFKC fullwidth still a name", "ｘ = 1\n", `{"x":1}`, nil, ""},
	// 4: \N{CJK UNIFIED IDEOGRAPH-...} only in upper case.
	{"\\N CJK", "x = \"\\N{CJK UNIFIED IDEOGRAPH-4E00}\"\n", `{"x":"一"}`, nil, ""},
	{"\\N CJK lower name", "x = \"\\N{cjk unified ideograph-4e00}\"\n", "", []string{"x"}, ""},
	{"\\N CJK lower hex", "x = \"\\N{CJK UNIFIED IDEOGRAPH-4e00}\"\n", "", []string{"x"}, ""},
	// 5: deep nesting stops early, loudly, with no stack overflow.
	{"201 brackets", "x = " + strings.Repeat("(", 201) + "1" + strings.Repeat(")", 201) + "\n", "", nil, "too many nested parentheses"},
	{"90000 brackets", "x = " + strings.Repeat("[", 90000) + strings.Repeat("]", 90000) + "\n", "", nil, "too many nested parentheses"},
	{"90000 nots", "k = 1\nx = " + strings.Repeat("not ", 90000) + "1\n", "", []string{}, ""},
	{"90000 minuses", "k = 1\nx = " + strings.Repeat("-", 90000) + "1\n", "", []string{}, ""},
	{"90000 lambdas", "k = 1\nx = " + strings.Repeat("lambda: ", 90000) + "1\n", "", []string{}, ""},
	{"90000 if-elses", "k = 1\nx = " + strings.Repeat("1 if 1 else ", 90000) + "1\n", "", []string{}, ""},
	{"6001 nots in an f-string", "k = f\"{" + strings.Repeat("not ", 6001) + "1}\"\n", "", []string{}, ""},
	// Each bracket costs Python's parser some 30 frames of its 6000.
	{"199 parens around 500 minuses", "x = " + strings.Repeat("(", 199) + strings.Repeat("-", 500) + "1" + strings.Repeat(")", 199) + "\n", "", []string{"x"}, ""},
	{"190 [1, lists around 300 minuses", "x = " + strings.Repeat("[1, ", 190) + strings.Repeat("-", 300) + "1" + strings.Repeat("]", 190) + "\n", "", []string{"x"}, ""},
}

// pyVarsCrash928c are bodies Python 3.12's compiler crashes on (so they
// can't run through Python TTP): gottp doesn't run the statement, and
// says so.
var pyVarsCrash928c = []struct{ name, body string }{
	{"22 list comprehensions in ifs", "y = [1]\nx = " + strings.Repeat("[x for x in y if ", 22) + "1" + strings.Repeat("]", 22) + "\n"},
	{"22 list comprehensions in elements", "y = [1]\nx = " + strings.Repeat("[", 22) + "1" + strings.Repeat(" for x in y]", 22) + "\n"},
	{"22 set comprehensions in a def", "y = [1]\ndef g():\n    return " + strings.Repeat("{x for x in y if ", 22) + "1" + strings.Repeat("}", 22) + "\n"},
}

// TestPythonVarsReview928c checks review r928c's bodies.
func TestPythonVarsReview928c(t *testing.T) {
	for _, c := range pyVarsReview928c {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
	for _, c := range pyVarsCrash928c {
		t.Run(c.name, func(t *testing.T) {
			l := NewLoader()
			if _, err := l.Load(c.body, "python"); err != nil {
				t.Fatal(err)
			}
			if f := pyVarsFinding(l); !strings.Contains(f, "comprehensions, which can crash") {
				t.Errorf("finding %.200q doesn't say Python may crash", f)
			}
		})
	}
	// A first iterable and a generator start a new chain: Python compiles
	// these.
	for _, body := range []string{
		"x = " + strings.Repeat("[x for x in ", 30) + "1" + strings.Repeat("]", 30) + "\n",
		"x = " + strings.Repeat("[x for x in y if (z for z in w if ", 30) + "1" + strings.Repeat(")]", 30) + "\n",
	} {
		l := NewLoader()
		if _, err := l.Load(body, "python"); err != nil {
			t.Errorf("%.40q: %v", body, err)
		} else if f := pyVarsFinding(l); strings.Contains(f, "comprehensions") {
			t.Errorf("%.40q: finding %q", body, f)
		}
	}
}

// TestPythonVarsReview928cDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON), and that no
// body is silent.
func TestPythonVarsReview928cDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928c {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928c {
		switch {
		case c.syntax != "":
			if py[i] != "" && py[i] != "{}" {
				t.Errorf("%s: Python TTP loads %s, the case says it can't compile the body", c.name, py[i])
			}
		case c.unread == nil:
			if py[i] != c.want {
				t.Errorf("%s: Python TTP loads %s, the case says %s", c.name, py[i], c.want)
			}
		}
		if v, d := pyVarsVerdict(c.body, py[i]); v == "silent" {
			t.Errorf("%s: silent: %s", c.name, d)
		}
	}
}
