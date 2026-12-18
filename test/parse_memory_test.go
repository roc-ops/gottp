package test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// The Sandbox option's memory limit (MacroLimits.ParseMemory, #929): each
// way a template could take the host's memory fails the parse, or the
// compile, with an error that matches ErrMemoryLimit and ErrSandbox,
// rather than growing without limit.

const smallMemory = 16 << 20

func sandboxSmallMemory() *gottp.CompileOptions {
	return &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: smallMemory}}
}

func wantMemoryError(t *testing.T, err error, mention string) {
	t.Helper()
	if !errors.Is(err, gottp.ErrMemoryLimit) || !errors.Is(err, gottp.ErrSandbox) {
		t.Fatalf("error %v, want one matching ErrMemoryLimit and ErrSandbox", err)
	}
	if !strings.Contains(err.Error(), "ParseMemory") || !strings.Contains(err.Error(), mention) {
		t.Errorf("error %q, want it to name ParseMemory and %q", err, mention)
	}
}

// manyLines is an input of n interface lines.
func manyLines(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "interface GigabitEthernet0/0/%d description link to host-%d.example.net\n", i, i)
	}
	return b.String()
}

func TestParseMemoryMacros(t *testing.T) {
	for _, tc := range []struct {
		name, tmpl, mention string
	}{
		{"starlark doubling string", `<macro>
def m(data):
    s = "x"
    for i in range(60):
        s = s + s
    data["n"] = len(s)
    return data
</macro>`, "16 MiB"},
		{"starlark repeat", `<macro>
def m(data):
    data["n"] = len("a" * 900000000)
    return data
</macro>`, " * 900000000"},
		{"starlark list repeat", `<macro>
def m(data):
    data["n"] = len([0] * 900000000)
    return data
</macro>`, " * 900000000"},
		{"starlark augmented repeat", `<macro>
def m(data):
    s = "ab"
    s *= 900000000
    data["n"] = len(s)
    return data
</macro>`, " * 900000000"},
		{"starlark list of range", `<macro>
def m(data):
    data["n"] = len(list(range(900000000)))
    return data
</macro>`, "list("},
		{"starlark extend", `<macro>
def m(data):
    l = []
    l.extend(range(900000000))
    data["n"] = len(l)
    return data
</macro>`, "extend"},
		{"starlark replace", `<macro>
def m(data):
    s = "a" * 100000
    data["n"] = len(s.replace("a", "b" * 10000))
    return data
</macro>`, "replace"},
		{"starlark growing list", `<macro>
def m(data):
    l = []
    for i in range(20000000):
        l.append("item %d" % i)
    data["n"] = len(l)
    return data
</macro>`, "16 MiB"},
		// No JS doubling string (s = s + s): ParseMemory doesn't bound it
		// (it passed 3 GiB under -race before the watcher stopped it), and
		// ParseAlloc doesn't count JS + yet (#957).
		{"js repeat", `<macro language="js">
function m(data) { data.n = "a".repeat(900000000).length; return data; }
</macro>`, "repeat"},
		{"js padEnd", `<macro language="js">
function m(data) { data.n = "a".padEnd(900000000).length; return data; }
</macro>`, "padEnd"},
		{"js array fill", `<macro language="js">
function m(data) { data.n = new Array(900000000).fill(0).length; return data; }
</macro>`, "Array"},
		{"js array join", `<macro language="js">
function m(data) { var a = []; a.length = 900000000; data.n = a.join("abc").length; return data; }
</macro>`, "join"},
		{"js growing array", `<macro language="js">
function m(data) { var a = []; for (var i = 0; i < 50000000; i++) { a.push("item " + i); } data.n = a.length; return data; }
</macro>`, "16 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := tc.tmpl + "\n<group name=\"i\" macro=\"m\">\ninterface {{ intf }}\n</group>"
			// The memory limit, not the 2 s call Timeout, must stop each
			// macro: a growing one takes about 1 s to reach 16 MiB under
			// -race, and longer on a loaded machine.
			opts := sandboxSmallMemory()
			opts.MacroLimits.Timeout = 20 * time.Second
			ct := compileT(t, tmpl, opts)
			start := time.Now()
			_, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
			wantMemoryError(t, err, tc.mention)
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

func TestParseMemoryResults(t *testing.T) {
	if raceEnabled {
		// 20 to 30 s each under -race on 300,000 lines, which the race
		// job can't spare (#952 review r952s S1); the plain step runs it,
		// and TestParseMemoryVarsAndLookup runs the watcher under -race.
		t.Skip("300,000 lines; runs without -race")
	}
	in := gottp.Inputs{"Default_Input": manyLines(300000)}
	for _, tc := range []struct{ name, tmpl string }{
		{"many records", `<group name="intf*">
interface {{ name }} description {{ desc | ORPHRASE }}
</group>`},
		{"joinmatches", `<group name="all">
interface {{ line | _line_ | joinmatches }}
</group>`},
		{"to_list", `<group name="all">
interface {{ line | _line_ | to_list | joinmatches }}
</group>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct := compileT(t, tc.tmpl, sandboxSmallMemory())
			_, err := ct.Parse(in, nil, nil)
			wantMemoryError(t, err, "16 MiB")
			// The default (1 GiB) parses it.
			ct = compileT(t, tc.tmpl, &gottp.CompileOptions{Sandbox: true})
			if _, err := ct.Parse(in, nil, nil); err != nil {
				t.Fatalf("default limit: %v", err)
			}
		})
	}
}

// ParseOptions.MacroLimits.ParseMemory overrides the compile's, and a
// negative one turns the limit off.
func TestParseMemoryParseOptions(t *testing.T) {
	if raceEnabled {
		// 20 to 30 s each under -race on 300,000 lines, which the race
		// job can't spare (#952 review r952s S1); the plain step runs it,
		// and TestParseMemoryVarsAndLookup runs the watcher under -race.
		t.Skip("300,000 lines; runs without -race")
	}
	in := gottp.Inputs{"Default_Input": manyLines(300000)}
	tmpl := "<group name=\"intf*\">\ninterface {{ name }} description {{ desc | ORPHRASE }}\n</group>"
	ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: true})
	_, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseMemory: smallMemory}})
	wantMemoryError(t, err, "16 MiB")
	ct = compileT(t, tmpl, sandboxSmallMemory())
	if _, err := ct.Parse(in, nil, &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseMemory: -1}}); err != nil {
		t.Fatalf("ParseMemory -1: %v", err)
	}
	// Without Sandbox there is no limit unless one is set.
	ct = compileT(t, tmpl, &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{ParseMemory: smallMemory}})
	_, err = ct.Parse(in, nil, nil)
	wantMemoryError(t, err, "16 MiB")
}

// Earlier parses' results, live at the last collection and garbage when
// the next parse begins, are not part of its starting point: a parse
// that keeps 110 MiB under a 16 MiB ParseMemory still fails. (The live
// heap the last collection found, 330 MiB of results, was taken as the
// start, and the parse ran to the end; under -race on CI the third parse
// of TestParseMemoryParseOptions did, #952.)
func TestParseMemoryAfterResults(t *testing.T) {
	if raceEnabled {
		// 20 to 30 s each under -race on 300,000 lines, which the race
		// job can't spare (#952 review r952s S1); the plain step runs it,
		// and TestParseMemoryVarsAndLookup runs the watcher under -race.
		t.Skip("300,000 lines; runs without -race")
	}
	in := gottp.Inputs{"Default_Input": manyLines(300000)}
	tmpl := "<group name=\"intf*\">\ninterface {{ name }} description {{ desc | ORPHRASE }}\n</group>"
	func() {
		ct := compileT(t, tmpl, &gottp.CompileOptions{})
		var res []any
		for i := 0; i < 3; i++ {
			r, err := ct.Parse(in, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			res = append(res, r)
		}
		runtime.GC() // finds the results live
		runtime.KeepAlive(res)
	}()
	ct := compileT(t, tmpl, &gottp.CompileOptions{MacroLimits: &gottp.MacroLimits{ParseMemory: smallMemory}})
	_, err := ct.Parse(in, nil, nil)
	wantMemoryError(t, err, "16 MiB")
}

// ParseStream is bounded too; the records a callback has taken are the
// caller's, but the parse's own growth counts.
func TestParseMemoryStream(t *testing.T) {
	tmpl := `<macro>
def m(data):
    s = "x"
    for i in range(60):
        s = s + s
    data["n"] = len(s)
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
	ct := compileT(t, tmpl, sandboxSmallMemory())
	err := ct.ParseStream(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil, func(map[string]interface{}, [2]int, string) error { return nil })
	wantMemoryError(t, err, "16 MiB")
}

func TestParseMemoryVarsAndLookup(t *testing.T) {
	doubling := "a = \"x\"\n" + strings.Repeat("a = a + a\n", 60)
	listDoubling := "a = [1, 2]\n" + strings.Repeat("a += a\n", 60)
	big := strings.Repeat("k%d = 'value of a fair length for a lookup table entry'\n", 1)
	var bigBody strings.Builder
	for i := 0; i < 200000; i++ {
		fmt.Fprintf(&bigBody, big, i)
	}
	for _, tc := range []struct{ name, tmpl, mention string }{
		{"vars doubling string", "<vars>\n" + doubling + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>", `line "a = a + a" would make`},
		{"vars doubling list", "<vars>\n" + listDoubling + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>", `line "a += a" would make`},
		{"lookup doubling", "<lookup name=\"l\" load=\"python\">\n" + doubling + "</lookup>\n<group name=\"i\">\ninterface {{ intf }}\n</group>", `line "a = a + a" would make`},
		{"big lookup", "<lookup name=\"l\" load=\"python\">\n" + bigBody.String() + "</lookup>\n<group name=\"i\">\ninterface {{ intf }}\n</group>", "4 MiB"},
		{"big vars", "<vars>\n" + bigBody.String() + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>", "4 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := &gottp.CompileOptions{Sandbox: true, MacroLimits: &gottp.MacroLimits{ParseMemory: 4 << 20}}
			_, err := gottp.CompileTemplateWithOptions(tc.tmpl, opts)
			wantMemoryError(t, err, "4 MiB")
			wantMemoryError(t, err, tc.mention)
		})
	}
	// The default limit takes the big body.
	tmpl := "<vars>\n" + bigBody.String() + "</vars>\n<group name=\"i\">\ninterface {{ intf }}\n</group>"
	if _, err := gottp.CompileTemplateWithOptions(tmpl, &gottp.CompileOptions{Sandbox: true}); err != nil {
		t.Fatalf("default limit: %v", err)
	}
}

// Under the default limit a macro that makes ordinary values runs as
// before.
func TestParseMemoryDefaultKeepsMacros(t *testing.T) {
	tmpl := `<macro>
def m(data):
    s = ""
    for i in range(2000):
        s += "line %d\n" % i
    l = [0] * 1000 + list(range(1000))
    l.extend(range(10))
    data["n"] = len(s) + len(l) + len(" ".join(["a"] * 100)) + len("abc".replace("b", "xyz"))
    data["r"] = "ab" * 3
    a = [1]
    b = a
    a += [2]
    a += (3,)
    t = (1,) + (2,)
    t += (3,)
    data["alias"] = [len(b), len(t), 2 * 3, "x" + "y"]
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>`
	for _, sandbox := range []bool{false, true} {
		ct := compileT(t, tmpl, &gottp.CompileOptions{Sandbox: sandbox})
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("sandbox %v: %v", sandbox, err)
		}
		if got := toJSONString(t, res); got != `[{"i":{"alias":[3,3,6,"xy"],"intf":"Gi1","n":21104,"r":"ababab"}}]` {
			t.Errorf("sandbox %v: got %s", sandbox, got)
		}
	}
}

// The PythonParser runs output macros once the parse is over and its
// context released: with Sandbox (a ParseTimeout and a ParseMemory) they
// must still run, not fail with "context canceled".
func TestSandboxOutputMacroAfterParse(t *testing.T) {
	for _, lang := range []string{"python", "js"} {
		t.Run(lang, func(t *testing.T) {
			body := "def srt(data):\n    return data\n"
			attr := ""
			if lang == "js" {
				body, attr = "function srt(data) { return data; }\n", ` language="javascript"`
			}
			p := gottp.NewParserWithOptions(&gottp.ParserOptions{Sandbox: true})
			tmpl := "<macro" + attr + ">\n" + body + "</macro>\n" +
				"<group name=\"i\">\ninterface {{ name }}\n</group>\n<output macro=\"srt\"/>"
			if err := p.AddTemplate(tmpl); err != nil {
				t.Fatal(err)
			}
			p.AddInput("interface Gi1\n", "Default_Input")
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprint(p.Result()); got != "[[map[i:map[name:Gi1]]]]" {
				t.Errorf("result %s", got)
			}
		})
	}
}

// A Sandbox template saved and loaded keeps its memory checks: those of
// macro values a + or * makes too, which the Sandbox compile adds.
func TestParseMemorySavedTemplate(t *testing.T) {
	tmpl := `<macro>
def m(data):
    s = "ab"
    s = s * 900000000
    data["n"] = len(s)
    return data
def d(data):
    s = "ab"
    for i in range(60):
        s = s + s
    data["n"] = len(s)
    return data
</macro>
<group name="i" macro="m">
interface {{ intf }}
</group>
<group name="j" macro="d">
port {{ intf }}
</group>`
	for _, format := range []string{"gob", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			ct := compileT(t, tmpl, sandboxSmallMemory())
			data, err := gottp.SaveCompiledTemplate(ct, format)
			if err != nil {
				t.Fatal(err)
			}
			for _, load := range []func() (*gottp.CompiledTemplate, error){
				func() (*gottp.CompiledTemplate, error) { return gottp.LoadCompiledTemplate(data, format) },
				func() (*gottp.CompiledTemplate, error) {
					return gottp.LoadCompiledTemplateWithOptions(data, gottp.SerializationFormat(format), &gottp.CompileOptions{Sandbox: true})
				},
			} {
				lt, err := load()
				if err != nil {
					t.Fatal(err)
				}
				opts := &gottp.ParseOptions{MacroLimits: &gottp.MacroLimits{ParseMemory: smallMemory}}
				_, err = lt.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, opts)
				wantMemoryError(t, err, "16 MiB")
				_, err = lt.Parse(gottp.Inputs{"Default_Input": "port Gi1\n"}, nil, opts)
				wantMemoryError(t, err, "16 MiB")
			}
		})
	}
}
