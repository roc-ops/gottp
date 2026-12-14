package variable

import "testing"

// pyVarsReview928e are the bodies review r928e of PR #928 found gottp
// failing where Python TTP 0.10.1 loads them, or loading with no
// finding where Python TTP fails (#904). want, unread and syntax are as
// in pyVarsReview928a.
var pyVarsReview928e = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// 1: a class's scope binds __class__ and __classdict__ for the
	// scopes in it (gottp doesn't check the binding, and says so).
	{"nonlocal __class__ in a method", "x = 1\nclass C:\n    def g(self):\n        nonlocal __class__\ny = 2\n", "", []string{}, ""},
	{"dead: nonlocal __class__ in a method", pyDeadBranch("class C:\n    def g(self):\n        nonlocal __class__"), "", []string{}, ""},
	{"dead: nonlocal __class__ in a class in a class", pyDeadBranch("class C:\n    class D:\n        def g():\n            nonlocal __class__"), "", []string{}, ""},
	{"dead: nonlocal __class__ in a nested class body", pyDeadBranch("class C:\n    class D:\n        nonlocal __class__"), "", []string{}, ""},
	{"dead: nonlocal __classdict__ in a method", pyDeadBranch("class C:\n    def g():\n        nonlocal __classdict__"), "", []string{}, ""},
	{"dead: nonlocal __class__ two defs down", pyDeadBranch("class C:\n    def g():\n        def h():\n            nonlocal __class__"), "", []string{}, ""},
	{"nonlocal __class__ and an unbound name", pyDeadBranch("class C:\n    def g():\n        nonlocal __class__, a"), "", nil, "no binding for nonlocal 'a' found"},
	{"nonlocal __class__ in a class body", pyDeadBranch("class C:\n    nonlocal __class__"), "", nil, "no binding for nonlocal '__class__' found"},
	{"nonlocal __class__ in a def", pyDeadBranch("def f():\n    nonlocal __class__"), "", nil, "no binding for nonlocal '__class__' found"},
	// 2: a comprehension's targets are in its own scope, the first's
	// too.
	{"yield in a list's first target", pyDeadBranch("def f():\n    z = [a for (yield).x in b]"), "", nil, "'yield' inside list comprehension"},
	{"yield in a subscript target", pyDeadBranch("def f():\n    z = [a for a[(yield)] in b]"), "", nil, "'yield' inside list comprehension"},
	{"yield in an attribute's subscript target", pyDeadBranch("def f():\n    z = {a for a.b[(yield)] in c}"), "", nil, "'yield' inside set comprehension"},
	{"yield in a starred target", pyDeadBranch("def f():\n    z = (a for [a, *(yield).b] in c)"), "", nil, "'yield' inside generator expression"},
	{"yield in a dict's target", pyDeadBranch("def f():\n    z = {a: 1 for a[(yield)] in b}"), "", nil, "'yield' inside dict comprehension"},
	{"yield in a later target", pyDeadBranch("def f():\n    z = [a for b in c for (yield).x in b]"), "", nil, "'yield' inside list comprehension"},
	// 3: a generator expression with an await is an async generator,
	// valid anywhere; a list, set or dict comprehension with one isn't
	// outside an async function.
	{"await in a generator's element", "k = 1\nz = (await a for a in b)\n", "", []string{"z"}, ""},
	{"await in a generator's condition", "k = 1\nz = (a for a in b if await a)\n", "", []string{"z"}, ""},
	{"dead: await in a generator's element", pyDeadBranch("z = (await a for a in b)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator in a def", pyDeadBranch("def f():\n    return (await a for a in b)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator in a class", pyDeadBranch("class C:\n    z = (await a for a in b)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator in a lambda", pyDeadBranch("z = lambda: (await a for a in b)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator in a generator", pyDeadBranch("z = ((await a for a in b) for c in d)"), `{"k":"upper"}`, nil, ""},
	{"dead: async list in a generator", pyDeadBranch("z = ([await a for a in b] for c in d)"), `{"k":"upper"}`, nil, ""},
	{"dead: async generator in a list", pyDeadBranch("z = [(await a for a in b) for c in d]"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator's later iterable", pyDeadBranch("z = (a for a in b for c in await d)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a generator's target", pyDeadBranch("z = (a for (await a).x in b)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a list's first iterable in a generator", pyDeadBranch("z = ([a for a in await b] for c in d)"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an f-string in a generator", pyDeadBranch("z = (f'{await a}' for a in b)"), `{"k":"upper"}`, nil, ""},
	{"await in a generator's first iterable", pyDeadBranch("z = (a for a in await b)"), "", nil, "'await' outside function"},
	{"await in a list", pyDeadBranch("z = [await a for a in b]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in a dict's value", pyDeadBranch("z = {a: await a for a in b}"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in a list in a def", pyDeadBranch("def f():\n    z = [await a for a in b]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"async list in a list", pyDeadBranch("z = [[await a for a in b] for c in d]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"async list in a generator's first iterable", pyDeadBranch("z = (a for a in [await c for c in d])"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"async list in a lambda in a list", pyDeadBranch("z = [lambda: [await a for a in b] for c in d]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in an f-string in a list", pyDeadBranch("z = [f'{await a}' for a in b]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in a lambda in a generator", pyDeadBranch("z = (lambda: await a for a in b)"), "", nil, "'await' outside async function"},
	{"await", pyDeadBranch("z = await a"), "", nil, "'await' outside function"},
}

// TestPythonVarsReview928e checks review r928e's bodies.
func TestPythonVarsReview928e(t *testing.T) {
	for _, c := range pyVarsReview928e {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
}

// TestPythonVarsReview928eDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON), and that no
// body is silent.
func TestPythonVarsReview928eDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928e {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928e {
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
