package variable

import (
	"strings"
	"testing"
)

// pyNested nests n block heads, each one level deeper, around pass.
func pyNested(n int, head string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(strings.Repeat("    ", i) + head + "\n")
	}
	b.WriteString(strings.Repeat("    ", n) + "pass")
	return b.String()
}

// pyVarsReview928d are the bodies review r928d of PR #928 found gottp
// failing where Python TTP 0.10.1 loads them, or loading with no
// finding where Python TTP fails (#904). want, unread and syntax are as
// in pyVarsReview928a.
var pyVarsReview928d = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// 1: nonlocal in a class body binds through to the enclosing def
	// (gottp doesn't check the binding, and says so).
	{"dead: nonlocal in a class in a def", pyDeadBranch("def f():\n    zz = 1\n    class C:\n        nonlocal zz"), `{"k":"upper"}`, []string{}, ""},
	{"dead: nonlocal then a binding in the class", pyDeadBranch("def f():\n    zz = 1\n    class C:\n        nonlocal zz\n        zz = 2"), `{"k":"upper"}`, []string{}, ""},
	{"dead: nonlocal in a class in a class in a def", pyDeadBranch("def f():\n    zz = 1\n    lambda: [zz for _ in y]\n    class C:\n        class D:\n            nonlocal zz"), `{"k":"upper"}`, []string{}, ""},
	{"dead: nonlocal after a comprehension of lambdas", pyDeadBranch("def f():\n    zz = 1\n    class C:\n        [(lambda: zz) for q in r]\n        nonlocal zz"), `{"k":"upper"}`, []string{}, ""},
	{"nonlocal at module level", pyDeadBranch("nonlocal zz"), "", nil, "nonlocal declaration not allowed at module level"},
	{"nonlocal in a class", pyDeadBranch("class C:\n    nonlocal zz"), "", nil, "no binding for nonlocal 'zz' found"},
	{"nonlocal in a def", pyDeadBranch("def f():\n    nonlocal zz"), "", nil, "no binding for nonlocal 'zz' found"},
	// 2: a comprehension's first iterable is in the enclosing scope.
	{"dead: yield in a list's first iterable", pyDeadBranch("def f():\n    return [x for x in (yield)]"), `{"k":"upper"}`, nil, ""},
	{"dead: yield in a set's first iterable", pyDeadBranch("def f():\n    return {x for x in (yield)}"), `{"k":"upper"}`, nil, ""},
	{"dead: yield in a dict's first iterable", pyDeadBranch("def f():\n    return {x: 1 for x in (yield)}"), `{"k":"upper"}`, nil, ""},
	{"dead: yield in a generator's first iterable", pyDeadBranch("def f():\n    return (x for x in (yield))"), `{"k":"upper"}`, nil, ""},
	{"dead: yield from in a first iterable", pyDeadBranch("def f():\n    return [x for x in (yield from y)]"), `{"k":"upper"}`, nil, ""},
	{"dead: yield in a lambda's first iterable", pyDeadBranch("g = lambda: [x for x in (yield)]"), `{"k":"upper"}`, nil, ""},
	{"yield in an inner first iterable", pyDeadBranch("def f():\n    return [[x for x in (yield)] for z in w]"), "", nil, "'yield' inside list comprehension"},
	{"dead: yield in a first iterable's first iterable", pyDeadBranch("def f():\n    return [x for x in [y for y in (yield)]]"), `{"k":"upper"}`, nil, ""},
	{"dead: yield in a lambda in a comprehension", pyDeadBranch("def f():\n    return [x for x in y if (lambda: (yield))]"), `{"k":"upper"}`, nil, ""},
	{"yield in a list's element", pyDeadBranch("def f():\n    return [(yield) for x in y]"), "", nil, "'yield' inside list comprehension"},
	{"yield in a dict's key", pyDeadBranch("def f():\n    return {(yield): 1 for x in y}"), "", nil, "'yield' inside dict comprehension"},
	{"yield in a dict's value", pyDeadBranch("def f():\n    return {x: (yield) for x in y}"), "", nil, "'yield' inside dict comprehension"},
	{"yield in a set's if", pyDeadBranch("def f():\n    return {x for x in y if (yield)}"), "", nil, "'yield' inside set comprehension"},
	{"yield in a second iterable", pyDeadBranch("def f():\n    return (x for z in w for x in (yield))"), "", nil, "'yield' inside generator expression"},
	{"yield in an inner element", pyDeadBranch("def f():\n    return [x for x in [(yield) for y in z]]"), "", nil, "'yield' inside list comprehension"},
	{"yield in an f-string in an element", pyDeadBranch("def f():\n    return [f\"{(yield)}\" for x in y]"), "", nil, "'yield' inside list comprehension"},
	// 3: Python 3.12 f-strings with newlines and comments in fields.
	{"dead: f-string field with newlines", pyDeadBranch("y = f\"{\n1\n}\""), `{"k":"upper"}`, []string{}, ""},
	{"dead: f-string field with a comment", pyDeadBranch("y = f\"{1 # c\n}\""), `{"k":"upper"}`, []string{}, ""},
	{"f-string field with newlines", "k = 1\nx = f\"{\n1\n}\"\n", "", []string{"x"}, ""},
	{"f-string field with a comment", "k = 1\nx = f\"{1 # c\n}\"\n", "", []string{"x"}, ""},
	{"f-string field starting a line", "k = 1\nx = f'{\n1}'\n", "", []string{"x"}, ""},
	{"f-string spec with a newline", "k = 1\nx = f\"{1:\n}\"\n", "", []string{"x"}, ""},
	{"f-string list over lines", "k = 1\nx = f\"{[\n1]}\"\n", "", []string{"x"}, ""},
	{"f-string conversion then a newline", "k = 1\nx = f\"{1!r\n}\"\n", "", []string{"x"}, ""},
	{"f-string text with a newline", "x = f\"a\nb\"\n", "", nil, "unterminated f-string literal"},
	// 4: Python's 20 statically nested blocks, in dead code too.
	{"21 whiles", pyDeadBranch(pyNested(21, "while 1:")), "", nil, "too many statically nested blocks"},
	{"21 fors", pyDeadBranch(pyNested(21, "for a in b:")), "", nil, "too many statically nested blocks"},
	{"21 withs", pyDeadBranch(pyNested(21, "with a:")), "", nil, "too many statically nested blocks"},
	{"11 double withs", pyDeadBranch(pyNested(11, "with a, b:")), "", nil, "too many statically nested blocks"},
	{"21 whiles after a return", "def f():\n    return\n    " + strings.ReplaceAll(pyNested(21, "while 1:"), "\n", "\n    ") + "\nx = 1\n", "", nil, "too many statically nested blocks"},
	{"dead: 20 whiles", pyDeadBranch(pyNested(20, "while 1:")), `{"k":"upper"}`, nil, ""},
	{"dead: 20 whiles and ifs", pyDeadBranch(pyNested(20, "while 1:") + "\n" + pyNested(20, "if 1:")), `{"k":"upper"}`, nil, ""},
	{"dead: 20 whiles in a def in 19 whiles", pyDeadBranch(pyNested(19, "while 1:") + "\n" + strings.Repeat("    ", 19) + "def f():\n" + strings.Repeat("    ", 20) + strings.ReplaceAll(pyNested(20, "while 1:"), "\n", "\n"+strings.Repeat("    ", 20))), `{"k":"upper"}`, nil, ""},
	{"dead: 18 whiles around try-except-else", pyDeadBranch(pyNested(18, "while 1:") + "\n" + strings.Repeat("    ", 18) + "try: pass\n" + strings.Repeat("    ", 18) + "except E: pass\n" + strings.Repeat("    ", 18) + "else:\n" + strings.Repeat("    ", 19) + "while 1: pass"), `{"k":"upper"}`, nil, ""},
	{"19 whiles around an except", pyDeadBranch(pyNested(19, "while 1:") + "\n" + strings.Repeat("    ", 19) + "try: pass\n" + strings.Repeat("    ", 19) + "except E: pass"), "", nil, "too many statically nested blocks"},
	{"dead: 18 whiles around an except", pyDeadBranch(pyNested(18, "while 1:") + "\n" + strings.Repeat("    ", 18) + "try: pass\n" + strings.Repeat("    ", 18) + "except E: pass"), `{"k":"upper"}`, nil, ""},
	// 5: each elif is one more level of Python's parser.
	{"5966 elifs", "k = 1\nif 0: pass\n" + strings.Repeat("elif 0: pass\n", 5966) + "x = 1\n", "", []string{}, ""},
	{"4000 elifs", "if 0: pass\n" + strings.Repeat("elif 0: pass\n", 4000) + "x = 1\n", `{"x":1}`, nil, ""},
	// 6: bracket nesting overflowed the goroutine stack before 4340dd3a.
	{"90000 parens", "x = " + strings.Repeat("(", 90000) + "1" + strings.Repeat(")", 90000) + "\n", "", nil, "too many nested parentheses"},
}

// TestPythonVarsReview928d checks review r928d's bodies.
func TestPythonVarsReview928d(t *testing.T) {
	for _, c := range pyVarsReview928d {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
}

// TestPythonVarsReview928dDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON), and that no
// body is silent.
func TestPythonVarsReview928dDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928d {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928d {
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
