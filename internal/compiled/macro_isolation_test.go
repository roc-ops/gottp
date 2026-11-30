package compiled

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/parser"
)

func compileForMacroTest(t *testing.T, text string) *compiler.CompiledTemplate {
	t.Helper()
	tmpl, err := parser.ParseTemplate(text)
	if err != nil {
		t.Fatal(err)
	}
	c, err := compiler.NewCompiler().CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// suffixMacro is a Go group macro that appends suffix to the record's name.
func suffixMacro(suffix string) macro.GoMacroFunc {
	return func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
		data["name"] = fmt.Sprint(data["name"]) + suffix
		return data, true, nil
	}
}

func groupName(t *testing.T, res interface{}) string {
	t.Helper()
	s := fmt.Sprint(res)
	i := strings.Index(s, "name:")
	if i < 0 {
		t.Fatalf("no name in %s", s)
	}
	return strings.TrimRight(strings.Fields(s[i+len("name:"):])[0], "]")
}

// TestParseOptionsMacroNotKept checks that a macro passed in one Parse's
// ParseOptions is not run by a later Parse that doesn't pass it (#85).
func TestParseOptionsMacroNotKept(t *testing.T) {
	rt := NewRuntime(compileForMacroTest(t, "<group name=\"g\" macro=\"m\">\nhostname {{ name }}\n</group>\n"))
	in := map[string]string{"Default_Input": "hostname r1"}
	res, err := rt.Parse(in, nil, &ParseOptions{Functions: &RuntimeFunctions{Macro: map[string]macro.GoMacroFunc{"m": suffixMacro("-x")}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := groupName(t, res); got != "r1-x" {
		t.Fatalf("with the macro: name %q, want r1-x", got)
	}
	res, err = rt.Parse(in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := groupName(t, res); got != "r1" {
		t.Errorf("without the macro: name %q, want r1 (the earlier parse's macro ran)", got)
	}
	if rt.GetMacroRegistry().HasGoMacro("m") {
		t.Error("the parse's macro is on the shared registry")
	}
}

// TestParseOptionsMacroOverridesCompileTime checks a parse's macro takes
// the place of a compile-time one of the same name for that parse only.
func TestParseOptionsMacroOverridesCompileTime(t *testing.T) {
	rt := NewRuntimeWithFunctions(compileForMacroTest(t, "<group name=\"g\" macro=\"m\">\nhostname {{ name }}\n</group>\n"),
		&RuntimeFunctions{Macro: map[string]macro.GoMacroFunc{"m": suffixMacro("-compiled")}})
	in := map[string]string{"Default_Input": "hostname r1"}
	for i, tt := range []struct {
		opts *ParseOptions
		want string
	}{
		{nil, "r1-compiled"},
		{&ParseOptions{Functions: &RuntimeFunctions{Macro: map[string]macro.GoMacroFunc{"m": suffixMacro("-parse")}}}, "r1-parse"},
		{nil, "r1-compiled"},
	} {
		res, err := rt.Parse(in, nil, tt.opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := groupName(t, res); got != tt.want {
			t.Errorf("parse %d: name %q, want %q", i, got, tt.want)
		}
	}
}

// TestConcurrentParseOptionsMacros runs concurrent parses on one Runtime,
// each with its own definition of the same ParseOptions macro, and checks
// each parse ran its own (#85). Run it with -race.
func TestConcurrentParseOptionsMacros(t *testing.T) {
	rt := NewRuntime(compileForMacroTest(t, "<group name=\"g\" macro=\"m\">\nhostname {{ name }}\n</group>\n"))
	const n = 32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var opts *ParseOptions
			want := "r1"
			if i%4 != 0 { // some parses pass no macro at all
				suffix := fmt.Sprintf("-%d", i)
				opts = &ParseOptions{Functions: &RuntimeFunctions{Macro: map[string]macro.GoMacroFunc{"m": suffixMacro(suffix)}}}
				want += suffix
			}
			for j := 0; j < 20; j++ {
				res, err := rt.Parse(map[string]string{"Default_Input": "hostname r1"}, nil, opts)
				if err != nil {
					errs <- err
					return
				}
				if got := groupName(t, res); got != want {
					errs <- fmt.Errorf("parse %d: name %q, want %q", i, got, want)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// counterTemplate is a Starlark macro that changes a module-level dict
// (#190).
const counterTemplate = `<macro>
counter = {"n": 0}
def number(data):
    counter["n"] += 1
    data["index"] = counter["n"]
    return data
</macro>
<group name="g" macro="number">
hostname {{ name }}
</group>
`

// TestStarlarkGlobalsPerParse checks that what a Starlark macro changes in
// its block's globals lasts for the parse, and that each parse, also
// concurrent ones on one Runtime, starts from the block's own values
// (#190). Run it with -race.
func TestStarlarkGlobalsPerParse(t *testing.T) {
	rt := NewRuntime(compileForMacroTest(t, counterTemplate))
	in := map[string]string{"Default_Input": "hostname a\nhostname b\nhostname c\n"}
	want := "[map[g:[map[index:1 name:a] map[index:2 name:b] map[index:3 name:c]]]]"
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				res, err := rt.Parse(in, nil, nil)
				if err != nil {
					errs <- err
					return
				}
				if got := fmt.Sprint(res); got != want {
					errs <- fmt.Errorf("got %s, want %s", got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestTTPDictInMacros checks what _ttp_ gives a Starlark macro (#206): the
// parse's vars, read-only, and a clear error for TTP's Python objects.
func TestTTPDictInMacros(t *testing.T) {
	for _, tt := range []struct{ body, want, wantErr string }{
		{`data["v"] = _ttp_["vars"]["myv"] + _ttp_["vars"].get("opt", "-")`, "map[name:r1 v:Xparse]", ""},
		{`data["v"] = sorted(_ttp_.keys())`, "map[name:r1 v:[global_vars macro python_major_version vars]]", ""},
		{`data["v"] = _ttp_["python_major_version"]`, "map[name:r1 v:3]", ""},
		{`data["v"] = "m" in _ttp_["macro"]`, "map[name:r1 v:true]", ""},
		{`_ttp_["vars"]["x"] = 1`, "", `_ttp_["vars"] is read-only`},
		{`_ttp_["x"] = 1`, "", `_ttp_ is read-only`},
		{`data["v"] = _ttp_["parser_object"]`, "", `_ttp_["parser_object"] is not available`},
		// "in" agrees with _ttp_[k]: a key TTP has but gottp doesn't give
		// is present, as in TTP, and reading it fails (#206)
		{`data["v"] = ["match" in _ttp_, "vars" in _ttp_, "nope" in _ttp_]`, "map[name:r1 v:[true true false]]", ""},
		{`data["v"] = _ttp_.get("match")`, "", `_ttp_["match"] is not available`},
		{`_ttp_["vars"]["lst"].append(1)`, "", `frozen`},
	} {
		src := "<vars>\nmyv = \"X\"\nlst = [1]\n</vars>\n<macro>\ndef m(data):\n    " + tt.body + "\n    return data\n</macro>\n<group name=\"g\" macro=\"m\">\nhostname {{ name }}\n</group>\n"
		rt := NewRuntime(compileForMacroTest(t, src))
		res, err := rt.Parse(map[string]string{"Default_Input": "hostname r1"}, nil, &ParseOptions{Vars: map[string]interface{}{"opt": "parse"}})
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: error %v, want %q", tt.body, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.body, err)
			continue
		}
		if got := fmt.Sprint(res); got != "[map[g:"+tt.want+"]]" {
			t.Errorf("%s: got %s, want %s", tt.body, got, tt.want)
		}
	}
}

// TestTTPLimitErrors checks that a macro using _ttp_ in a way Python TTP
// allows and gottp doesn't fails with an error that says it is gottp's
// limit, not that Python TTP fails too (#206).
func TestTTPLimitErrors(t *testing.T) {
	for _, body := range []string{`_ttp_["x"] = 1`, `_ttp_["vars"]["x"] = 1`, `x = _ttp_["match"]`} {
		src := "<macro>\ndef mv(data):\n    " + body + "\n    return data\n</macro>\n<group name=\"g\">\nhostname {{ name | macro(\"mv\") }}\n</group>\n"
		_, err := NewRuntime(compileForMacroTest(t, src)).Parse(map[string]string{"Default_Input": "hostname r1"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "a gottp limit") || strings.Contains(err.Error(), "Python TTP's parse fails") {
			t.Errorf("%s: error %v, want gottp's limit, not Python TTP's failure", body, err)
		}
	}
}

// TestTTPAtBlockTopLevel checks that a block's top-level code can read
// _ttp_ and sees what Python TTP's sees when it loads the template:
// python_major_version 3 and empty vars, global_vars and macro, while the
// block's macros see the parse's (#206).
func TestTTPAtBlockTopLevel(t *testing.T) {
	src := `<vars>
myv = "X"
</vars>
<macro>
PY3 = _ttp_["python_major_version"] == 3
LOAD = [dict(_ttp_["vars"]), dict(_ttp_["global_vars"]), dict(_ttp_["macro"])]
def m(data):
    data["v"] = [PY3, LOAD, _ttp_["vars"]["myv"]]
    return data
</macro>
<group name="g" macro="m">
hostname {{ name }}
</group>
`
	rt := NewRuntime(compileForMacroTest(t, src))
	for i := 0; i < 2; i++ {
		res, err := rt.Parse(map[string]string{"Default_Input": "hostname r1"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := fmt.Sprint(res), "[map[g:map[name:r1 v:[true [map[] map[] map[]] X]]]]"; got != want {
			t.Errorf("parse %d: got %s, want %s", i, got, want)
		}
	}
	// Setting a key of _ttp_ at the top level works in Python TTP; gottp's
	// _ttp_ is read-only, so the compile fails, saying so.
	tmpl, err := parser.ParseTemplate("<macro>\n_ttp_[\"x\"] = 1\n</macro>\n<group name=\"g\">\nh {{ n }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	_, err = compiler.NewCompiler().CompileTemplate(tmpl)
	if err == nil || !strings.Contains(err.Error(), "_ttp_ is read-only in gottp's macros") || strings.Contains(err.Error(), "Python TTP fails") {
		t.Errorf("compile: error %v, want gottp's read-only _ttp_", err)
	}
}

// TestMacroBlockStepLimit checks that a block whose top-level code never
// finishes fails the compile, where Python TTP hangs, rather than hanging
// it (the editor compiles a half-typed loop).
func TestMacroBlockStepLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("runs macro.MaxBlockSteps steps")
	}
	tmpl, err := parser.ParseTemplate("<macro>\nn = 0\nwhile True:\n    n += 1\n</macro>\n<group name=\"g\">\nh {{ n }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	_, err = compiler.NewCompiler().CompileTemplate(tmpl)
	if !errors.Is(err, macro.ErrBlockSteps) || strings.Contains(err.Error(), "Python TTP fails") {
		t.Errorf("error %v, want macro.ErrBlockSteps", err)
	}
}

// TestMacroBlockRunsOncePerCompile checks that a block of functions and
// constants runs once, at the compile: a Runtime registers it as the
// compile loaded it, and a parse shares its globals (#190).
func TestMacroBlockRunsOncePerCompile(t *testing.T) {
	ct := compileForMacroTest(t, "<macro>\nC = 1\ndef m(data):\n    return data\n</macro>\n<group name=\"g\" macro=\"m\">\nh {{ n }}\n</group>\n")
	b := ct.Macros[0].Loaded()
	if b == nil {
		t.Fatal("the compile kept no loaded block")
	}
	rt := NewRuntime(ct)
	if _, err := rt.Parse(map[string]string{"Default_Input": "h 1"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := rt.macroRegistry.GetStarlarkEngine().BlockRuns(); got != 0 {
		t.Errorf("the Runtime ran blocks %d times, want 0", got)
	}
}

// TestJavaScriptMacroInPlace checks a JavaScript group or output macro that
// changes its argument and returns nothing keeps the change, as a Starlark
// macro's is kept (#188).
func TestJavaScriptMacroInPlace(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"group, undefined", "function f(data) { data.x = \"1\"; }", "[map[g:map[n:a x:1]]]"},
		{"group, true", "function f(data) { data.x = \"1\"; return true; }", "[map[g:map[n:a x:1]]]"},
		{"group, false", "function f(data) { data.x = \"1\"; return false; }", "[map[]]"},
		{"group, new object", "function f(data) { return {y: \"2\"}; }", "[map[g:map[y:2]]]"},
	} {
		src := "<macro language=\"javascript\">\n" + tt.src + "\n</macro>\n<group name=\"g\" macro=\"f\">\ni {{ n }}\n</group>\n"
		res, err := NewRuntime(compileForMacroTest(t, src)).Parse(map[string]string{"Default_Input": "i a"}, nil, nil)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if got := fmt.Sprint(res); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
	src := "<macro language=\"javascript\">\nfunction o(data) { data.push({extra: \"1\"}); }\n</macro>\n<group name=\"g\">\ni {{ n }}\n</group>\n<output macro=\"o\"/>\n"
	res, err := NewRuntime(compileForMacroTest(t, src)).Parse(map[string]string{"Default_Input": "i a"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(res), "[map[g:map[n:a]] map[extra:1]]"; got != want {
		t.Errorf("output macro: got %s, want %s", got, want)
	}
}

// TestTTPInJavaScriptMacros checks a JavaScript macro's _ttp_ (#331): the
// same keys as a Starlark macro's, vars and global_vars read-only.
func TestTTPInJavaScriptMacros(t *testing.T) {
	for _, tt := range []struct{ body, want, wantErr string }{
		{`data.v = _ttp_["vars"]["myv"] + (_ttp_.vars.opt || "-");`, "map[name:r1 v:Xparse]", ""},
		{`data.v = Object.keys(_ttp_).sort();`, "map[name:r1 v:[global_vars macro python_major_version vars]]", ""},
		{`data.v = _ttp_["python_major_version"];`, "map[name:r1 v:3]", ""},
		{`data.v = typeof _ttp_["macro"]["m"];`, "map[name:r1 v:function]", ""},
		{`data.v = _ttp_["global_vars"]["rec"];`, "map[name:r1 v:r1]", ""},
		{`data.v = JSON.stringify(_ttp_.vars.lst);`, "map[name:r1 v:[1]]", ""},
		{`data.v = ["match" in _ttp_, "vars" in _ttp_, "nope" in _ttp_];`, "map[name:r1 v:[true true false]]", ""},
		{`_ttp_["vars"]["x"] = 1;`, "", `_ttp_["vars"] is read-only`},
		{`_ttp_["x"] = 1;`, "", `_ttp_ is read-only`},
		{`delete _ttp_.vars.myv;`, "", `_ttp_["vars"] is read-only`},
		{`_ttp_["vars"]["lst"].push(2);`, "", `_ttp_["vars"] is read-only`},
		{`data.v = _ttp_["parser_object"];`, "", `_ttp_["parser_object"] is not available`},
	} {
		src := "<vars>\nmyv = \"X\"\nlst = [1]\n</vars>\n<macro language=\"js\">\nfunction m(data) {\n    " + tt.body + "\n    return data;\n}\n</macro>\n<group name=\"g\" macro=\"m\">\nhostname {{ name | record(\"rec\") }}\n</group>\n"
		rt := NewRuntime(compileForMacroTest(t, src))
		res, err := rt.Parse(map[string]string{"Default_Input": "hostname r1"}, nil, &ParseOptions{Vars: map[string]interface{}{"opt": "parse"}})
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: error %v, want %q", tt.body, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.body, err)
			continue
		}
		if got := fmt.Sprint(res); got != "[map[g:"+tt.want+"]]" {
			t.Errorf("%s: got %s, want %s", tt.body, got, tt.want)
		}
	}
}

// TestTTPInJavaScriptBlockTopLevel: a JavaScript block's top-level code
// sees the load-time _ttp_, empty vars, as a Starlark block's does.
func TestTTPInJavaScriptBlockTopLevel(t *testing.T) {
	src := "<vars>\nmyv = \"X\"\n</vars>\n<macro language=\"js\">\nvar LOAD = JSON.stringify([_ttp_.vars, _ttp_.global_vars, _ttp_.python_major_version]);\nfunction m(data) { data.v = [LOAD, _ttp_.vars.myv]; return data; }\n</macro>\n<group name=\"g\" macro=\"m\">\nhostname {{ name }}\n</group>\n"
	res, err := NewRuntime(compileForMacroTest(t, src)).Parse(map[string]string{"Default_Input": "hostname r1"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(res), "[map[g:map[name:r1 v:[[{},{},3] X]]]]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
