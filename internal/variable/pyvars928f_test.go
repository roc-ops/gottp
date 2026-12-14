package variable

import "testing"

// pyVarsReview928f are the bodies review r928f of PR #928 found gottp
// failing where Python TTP 0.10.1 loads them (#904): Python doesn't
// evaluate a function's variable annotation, so an await in it
// compiles. want, unread and syntax are as in pyVarsReview928a.
var pyVarsReview928f = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// A function's annotation isn't checked for awaits.
	{"await in a def's annotation", "a = 1\ndef f():\n    x: await y\nb = 2\n", "", []string{"f"}, ""},
	{"await in a def's annotation with a value", "a = 1\ndef f():\n    x: await y = 1\nb = 2\n", "", []string{"f"}, ""},
	{"dead: await in an attribute's annotation", pyDeadBranch("def f():\n    x.a: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a subscript's annotation", pyDeadBranch("def f():\n    x[0]: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: async list in an annotation", pyDeadBranch("def f():\n    x: [await y for q in r]"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a lambda in an annotation", pyDeadBranch("def f():\n    x: lambda: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an f-string in an annotation", pyDeadBranch("def f():\n    x: f\"{await y}\""), `{"k":"upper"}`, nil, ""},
	{"dead: await in a lambda in an f-string in an annotation", pyDeadBranch("def f():\n    x: f'{(lambda: await y)}'"), `{"k":"upper"}`, nil, ""},
	{"dead: await in a list's first iterable in an annotation", pyDeadBranch("def f():\n    x: [q for r in await s]"), `{"k":"upper"}`, nil, ""},
	{"dead: async list in a list in an annotation", pyDeadBranch("def f():\n    x: [[await y for q in r] for s in t]"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation under if 0", pyDeadBranch("def f():\n    if 0:\n        x: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a for", pyDeadBranch("def f():\n    for q in r:\n        x: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a with", pyDeadBranch("def f():\n    with q:\n        x: [await y for q in r]"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a try", pyDeadBranch("def f():\n    try:\n        x: await y\n    except E:\n        pass"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in an inner def", pyDeadBranch("def f():\n    def g():\n        x: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a method", pyDeadBranch("class C:\n    def g(self):\n        x: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a def with a lambda", pyDeadBranch("def f():\n    z = lambda: 1\n    x: await y"), `{"k":"upper"}`, nil, ""},
	{"dead: await in an annotation in a def in a class in a def", pyDeadBranch("def f():\n    class C:\n        def g(self):\n            x: await y"), `{"k":"upper"}`, nil, ""},
	{"await in an annotation in a live if 0", "a = 1\nif 0:\n    def f():\n        x: [await y for q in r]\nb = 2\n", `{"a":1,"b":2}`, nil, ""},
	// A yield in a function's annotation compiles (gottp warns); in a
	// comprehension in it, it doesn't.
	{"yield in a def's annotation", "a = 1\ndef f():\n    x: (yield)\nb = 2\n", "", []string{}, ""},
	{"yield in a list in a def's annotation", pyDeadBranch("def f():\n    x: [(yield) for q in r]"), "", nil, "'yield' inside list comprehension"},
	// The target and the value are still checked.
	{"await in an annotated attribute's target", pyDeadBranch("def f():\n    (await x).a: int"), "", nil, "'await' outside async function"},
	{"await in an annotated subscript's target", pyDeadBranch("def f():\n    x[await y]: int"), "", nil, "'await' outside async function"},
	{"async list in an annotated value", pyDeadBranch("def f():\n    x: int = [await z for q in r]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in an annotated value", pyDeadBranch("def f():\n    x: await y = await z"), "", nil, "'await' outside async function"},
	// A class's or the module's annotation is evaluated.
	{"await in a class's annotation", pyDeadBranch("class C:\n    x: await y"), "", nil, "'await' outside function"},
	{"await in a class's annotation in a def", pyDeadBranch("def f():\n    class C:\n        x: await y"), "", nil, "'await' outside function"},
	{"await in the module's annotation", pyDeadBranch("x: await y"), "", nil, "'await' outside function"},
	{"async list in the module's annotation", pyDeadBranch("x: [await y for q in r]"), "", nil, "asynchronous comprehension outside of an asynchronous function"},
	{"await in an f-string in the module's annotation", pyDeadBranch("x: f'{await y}'"), "", nil, "'await' outside function"},
	{"dead: await in a generator in the module's annotation", pyDeadBranch("x: (await y for q in r)"), `{"__annotations__":{},"k":"upper"}`, nil, ""},
}

// TestPythonVarsReview928f checks review r928f's bodies.
func TestPythonVarsReview928f(t *testing.T) {
	for _, c := range pyVarsReview928f {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
}

// TestPythonVarsReview928fDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON), and that no
// body is silent.
func TestPythonVarsReview928fDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928f {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928f {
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
