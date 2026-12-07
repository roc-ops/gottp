package test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// Cancelling a parse and per-parse macro budgets (#363).

func TestParseContextCancelsMacro(t *testing.T) {
	for _, lang := range []string{"starlark", "js"} {
		t.Run(lang, func(t *testing.T) {
			ct := compileT(t, loopTemplate(lang), nil)
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(50*time.Millisecond, cancel)
			start := time.Now()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{Context: ctx})
			if !errors.Is(err, context.Canceled) || !errors.Is(err, gottp.ErrMacroLimit) {
				t.Fatalf("error %v, want one matching context.Canceled and ErrMacroLimit", err)
			}
			if !strings.Contains(err.Error(), "group macro m") {
				t.Errorf("error %q doesn't name the macro", err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

func TestParseContextDoneBeforeParse(t *testing.T) {
	ct := compileT(t, "<group name=\"i\">\ninterface {{ intf }}\n</group>", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{Context: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Parse: error %v, want context.Canceled", err)
	}
	err = ct.ParseStream(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{Context: ctx}, func(map[string]interface{}, [2]int, string) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ParseStream: error %v, want context.Canceled", err)
	}
	// A live context changes nothing.
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{Context: context.Background()})
	if err != nil || toJSONString(t, res) != `[{"i":{"intf":"Gi1"}}]` {
		t.Errorf("got %v, %v", toJSONString(t, res), err)
	}
}

// stepsTemplate's group macro takes 200,000 to 300,000 Starlark steps a
// record.
const stepsTemplate = `<macro>
def m(data):
    s = 0
    for i in range(20000):
        s += i
    data["s"] = s
    return data
</macro>
<group name="i*" macro="m">
interface {{ intf }}
</group>`

func TestParseStepsBudget(t *testing.T) {
	ct := compileT(t, stepsTemplate, nil)
	in := gottp.Inputs{"Default_Input": strings.Repeat("interface Gi1\n", 10)}
	// Each call is under MaxSteps, all ten together over ParseSteps.
	lim := &gottp.MacroLimits{MaxSteps: 400_000, ParseSteps: 1_000_000}
	_, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: lim})
	if !errors.Is(err, gottp.ErrMacroLimit) || !strings.Contains(err.Error(), "ParseSteps") {
		t.Fatalf("error %v, want the ParseSteps limit", err)
	}
	// Enough for all ten.
	lim.ParseSteps = 10_000_000
	if _, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: lim}); err != nil {
		t.Fatalf("with a large budget: %v", err)
	}
	// The budget is per parse: a second parse has all of it again.
	if _, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: lim}); err != nil {
		t.Fatalf("second parse: %v", err)
	}
}

func TestParseTimeout(t *testing.T) {
	for _, lang := range []string{"starlark", "js"} {
		t.Run(lang, func(t *testing.T) {
			ct := compileT(t, loopTemplate(lang), nil)
			start := time.Now()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseTimeout: 50 * time.Millisecond}})
			if !errors.Is(err, gottp.ErrMacroLimit) || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "ParseTimeout") {
				t.Fatalf("error %v, want the ParseTimeout limit", err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

// ParseTimeout doesn't count the time a ParseStream callback takes with
// its records, only the parse's own (#363).
func TestParseTimeoutStreamCallback(t *testing.T) {
	ct := compileT(t, "<group name=\"i\">\ninterface {{ intf }}\n</group>", nil)
	n := 0
	err := ct.ParseStream(gottp.Inputs{"Default_Input": "interface Gi1\ninterface Gi2\ninterface Gi3\n"}, nil,
		&gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseTimeout: 50 * time.Millisecond}},
		func(map[string]interface{}, [2]int, string) error {
			n++
			time.Sleep(40 * time.Millisecond)
			return nil
		})
	if err != nil || n != 3 {
		t.Fatalf("got %d records, error %v; want 3 and no error", n, err)
	}
	// The parse's own time still counts.
	ct = compileT(t, "<macro>\ndef m(d):\n    while True:\n        pass\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", nil)
	err = ct.ParseStream(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil,
		&gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: -1, Timeout: -1, ParseTimeout: 50 * time.Millisecond}},
		func(map[string]interface{}, [2]int, string) error { return nil })
	if !errors.Is(err, gottp.ErrMacroLimit) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error %v, want the ParseTimeout limit", err)
	}
}

// With Sandbox a parse has a 30 s ParseTimeout by default; -1 turns it
// off, and a parse's own value replaces it.
func TestSandboxParseTimeoutDefault(t *testing.T) {
	ct := compileT(t, loopTemplate("starlark"), &gottp.CompileOptions{Sandbox: true})
	start := time.Now()
	_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{MaxSteps: -1, Timeout: -1, ParseTimeout: 60 * time.Millisecond}})
	if !strings.Contains(err.Error(), "ParseTimeout") {
		t.Fatalf("error %v, want the ParseTimeout limit", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

// The child templates of a template share one ParseSteps budget.
func TestParseStepsBudgetChildTemplates(t *testing.T) {
	tmpl := "<template name=\"a\">\n" + stepsTemplate + "\n</template>\n<template name=\"b\">\n" + stepsTemplate + "\n</template>"
	ct := compileT(t, tmpl, nil)
	in := gottp.Inputs{"Default_Input": strings.Repeat("interface Gi1\n", 4)}
	// Four records take about 1,000,000 steps: one child's fit, two
	// children's don't.
	lim := &gottp.MacroLimits{ParseSteps: 1_500_000}
	one := compileT(t, stepsTemplate, nil)
	if _, err := one.Parse(in, nil, &gottp.ParseOptions{MacroLimits: lim}); err != nil {
		t.Fatalf("one template: %v", err)
	}
	if _, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: lim}); err == nil || !strings.Contains(err.Error(), "ParseSteps") {
		t.Fatalf("error %v, want the ParseSteps limit", err)
	}
}

// A macro whose result holds itself fails the parse, naming the macro,
// rather than crashing the process with a stack overflow (#396).
func TestMacroCyclicResult(t *testing.T) {
	for _, src := range []string{
		"<macro>\ndef m(d):\n    d['s'] = d\n    return d\n</macro>",
		"<macro>\ndef m(d):\n    d['s'] = [d]\n</macro>",
		"<macro>\ndef m(d):\n    x = {}\n    x['x'] = x\n    return [x]\n</macro>",
		"<macro language=\"js\">\nfunction m(d) { d.s = d; return d; }\n</macro>",
		"<macro language=\"js\">\nfunction m(d) { d.s = [d]; }\n</macro>",
	} {
		ct := compileT(t, src+"\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", nil)
		_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if !errors.Is(err, gottp.ErrMacroCyclicResult) || !strings.Contains(err.Error(), "macro m") {
			t.Errorf("%s: error %v, want ErrMacroCyclicResult naming macro m", src, err)
		}
	}
	// A value that holds the record but isn't the result is dropped with
	// the record, as in Python TTP; one dict twice is no cycle.
	ct := compileT(t, "<macro>\ndef m(d):\n    d['s'] = d\n    x = {'k': 1}\n    return {'a': x, 'b': x}\n</macro>\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>", nil)
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
	if err != nil || toJSONString(t, res) != `[{"i":{"a":{"k":1},"b":{"k":1}}}]` {
		t.Errorf("got %s, %v", toJSONString(t, res), err)
	}
}

// A shared dict (a lookup's result) a macro makes hold itself is kept as
// Python TTP keeps it: the parse fails only when a result holds it, in the
// record the macro returns, a record saved before, or one saved after
// (#383, #396).
func TestMacroSharedDictCycle(t *testing.T) {
	const lookup = "<lookup name=\"t\" load=\"csv\">\nk,v\nGi1,one\n</lookup>\n"
	const macroSrc = "<macro>\ndef m(d):\n    if d['id'] == '2':\n        d['x']['self'] = d['x']\n        return RET\n    return d\n</macro>\n"
	const group = "<group name=\"g\" macro=\"m\">\ninterface {{ n | lookup(\"t\", add_field=\"x\") }} {{ id }}\n</group>\n"
	const other = "<group name=\"h\">\ninterface {{ n | lookup(\"t\", add_field=\"x\") }} {{ id }}\n</group>\n"
	for _, tc := range []struct {
		ret, input, extra, want string
	}{
		// The cycle is dropped with the record or never reaches a result.
		{`{"ok": 1}`, "interface Gi1 2\ninterface Gi1 2\n", "", `[{"g":[{"ok":1},{"ok":1}]}]`},
		{`False`, "interface Gi1 2\ninterface Gi1 2\n", "", `[{}]`},
		// The record returned, an earlier record or a later one holds it.
		{`d`, "interface Gi1 2\n", "", ""},
		{`{"ok": 1}`, "interface Gi1 1\ninterface Gi1 2\n", "", ""},
		{`{"ok": 1}`, "interface Gi1 2\n", other, ""},
	} {
		src := lookup + strings.Replace(macroSrc, "RET", tc.ret, 1) + group + tc.extra
		ct := compileT(t, src, nil)
		res, err := ct.Parse(gottp.Inputs{"Default_Input": tc.input}, nil, nil)
		if tc.want == "" {
			if !errors.Is(err, gottp.ErrMacroCyclicResult) {
				t.Errorf("return %s on %q (%q): error %v, want ErrMacroCyclicResult", tc.ret, tc.input, tc.extra, err)
			}
			continue
		}
		if err != nil || toJSONString(t, res) != tc.want {
			t.Errorf("return %s on %q: got %s, %v; want %s", tc.ret, tc.input, toJSONString(t, res), err, tc.want)
		}
	}
}
