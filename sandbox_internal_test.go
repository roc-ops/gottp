package gottp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// captureOutput runs fn and returns what it wrote to stdout and stderr.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	if runtime.GOOS == "js" {
		// No pipes in js/wasm: nothing is captured.
		fn()
		return "", ""
	}
	capture := func(f **os.File) (func() string, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		old := *f
		*f = w
		done := make(chan string)
		go func() {
			var b bytes.Buffer
			_, _ = io.Copy(&b, r)
			done <- b.String()
		}()
		return func() string {
			*f = old
			w.Close()
			return <-done
		}, nil
	}
	stopOut, err := capture(&os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	stopErr, err := capture(&os.Stderr)
	if err != nil {
		stopOut()
		t.Fatal(err)
	}
	defer func() {
		stdout, stderr = stopOut(), stopErr()
	}()
	fn()
	return
}

// udpListener listens on a local UDP port and returns the port and a
// function that reports whether a packet came within wait.
func udpListener(t *testing.T) (int, func(wait time.Duration) bool) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skipf("can't listen on UDP: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn.LocalAddr().(*net.UDPAddr).Port, func(wait time.Duration) bool {
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		buf := make([]byte, 2048)
		n, _, err := conn.ReadFrom(buf)
		return err == nil && n > 0
	}
}

// sandboxCase is a template with one side effect: what Sandbox must
// refuse.
type sandboxCase struct {
	name string
	// files are written under the working directory (a new temporary
	// directory) before the template compiles.
	files map[string]string
	// env is set before the template compiles; "$DIR" is the working
	// directory.
	env map[string]string
	// template is the template text; "$PORT" is a local UDP port that
	// listens.
	template string
	// want is in the refusal.
	want string
	// effect reports, after a parse, whether the side effect happened:
	// the parse's result (as JSON), what it printed, and whether a UDP
	// packet came.
	effect func(t *testing.T, result, stdout, stderr string, packet func(time.Duration) bool) bool
}

// resultHas is an effect that shows as text in the parse's result.
func resultHas(text string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(_ *testing.T, result, _, _ string, _ func(time.Duration) bool) bool {
		return strings.Contains(result, text)
	}
}

// printed is an effect that shows as text on stdout.
func printed(text string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(_ *testing.T, _, stdout, _ string, _ func(time.Duration) bool) bool {
		return strings.Contains(stdout, text)
	}
}

// fileExists is an effect that writes the file path.
func fileExists(path string) func(*testing.T, string, string, string, func(time.Duration) bool) bool {
	return func(*testing.T, string, string, string, func(time.Duration) bool) bool {
		_, err := os.Stat(path)
		return err == nil
	}
}

var sandboxCases = []sandboxCase{
	{
		name:     "extend",
		files:    map[string]string{"base.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		template: `<extend template="base.ttp"/>`,
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend from TTP_TEMPLATES_DIR",
		files:    map[string]string{"tpl/inner.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		env:      map[string]string{"TTP_TEMPLATES_DIR": "$DIR/tpl"},
		template: `<extend template="inner.ttp"/>`,
		want:     `<extend template="inner.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend inside a group",
		files:    map[string]string{"base.ttp": "<group name=\"in\">\nkey {{ k }}\n</group>"},
		template: "<group name=\"g\">\n<extend template=\"base.ttp\"/>\n</group>",
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "extend in a child template",
		files:    map[string]string{"base.ttp": "<group name=\"g\">\nkey {{ k }}\n</group>"},
		template: "<template>\n<template name=\"c\">\n<extend template=\"base.ttp\"/>\n</template>\n</template>",
		want:     `<extend template="base.ttp"> reads a file`,
		effect:   resultHas(`"k":"secret"`),
	},
	{
		name:     "vars include",
		files:    map[string]string{"v.txt": "leak = \"from-file\""},
		template: "<vars include=\"v.txt\"/>\n<group name=\"g\">\nkey {{ s }}\n {{ k | set(leak) }}\n</group>",
		want:     `<vars include="v.txt"> reads files`,
		effect:   resultHas("from-file"),
	},
	{
		name:     "vars include directory",
		files:    map[string]string{"vdir/a.txt": "leak = \"from-dir\""},
		template: "<vars include=\"vdir\"/>\n<group name=\"g\">\nkey {{ s }}\n {{ k | set(leak) }}\n</group>",
		want:     `<vars include="vdir"> reads files`,
		effect:   resultHas("from-dir"),
	},
	{
		name:     "lookup include",
		files:    map[string]string{"l.ini": "[secret]\nv = from-lookup\n"},
		template: "<lookup name=\"l\" load=\"ini\" include=\"l.ini\"/>\n<group name=\"g\">\nkey {{ k | lookup(\"l\", add_field=\"x\") }}\n</group>",
		want:     `<lookup include="l.ini"> reads files`,
		effect:   resultHas("from-lookup"),
	},
	{
		name:     "output include",
		files:    map[string]string{"o.yaml": "format: yaml\n"},
		template: "<output load=\"yaml\" include=\"o.yaml\"/>\n<group name=\"g\">\nkey {{ k }}\n</group>",
		want:     `<output include="o.yaml"> reads files`,
		effect:   resultHas("k: secret"),
	},
	{
		name:     "input url file",
		files:    map[string]string{"data.txt": "key from-input\n"},
		template: "<input name=\"in\" load=\"python\">\nurl = \"data.txt\"\n</input>\n<group name=\"g\" input=\"in\">\nkey {{ k }}\n</group>",
		want:     `<input name="in" url="data.txt"> reads files`,
		effect:   resultHas("from-input"),
	},
	{
		name:     "input url directory",
		files:    map[string]string{"d/data.txt": "key from-dir-input\n"},
		template: "<input name=\"in\" load=\"python\">\nurl = \"d\"\n</input>\n<group name=\"g\" input=\"in\">\nkey {{ k }}\n</group>",
		want:     `<input name="in" url="d"> reads files`,
		effect:   resultHas("from-dir-input"),
	},
	{
		name:     "validate_yangson output function",
		files:    map[string]string{"y/m.yang": "module m { namespace \"urn:m\"; prefix m; container g { leaf k { type string; } } }"},
		template: "<group name=\"m:g\">\nkey {{ k }}\n</group>\n<output validate_yangson=\"'y'\"/>",
		want:     `output function validate_yangson reads YANG module files`,
		effect:   resultHas(`"valid":{"0":true}`),
	},
	{
		name:     "returner file",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"file\" url=\"out/\" filename=\"x.txt\"/>",
		want:     `returner="file" writes a file`,
		effect:   fileExists("out/x.txt"),
	},
	{
		name:     "returner syslog",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"syslog\" load=\"python\">\nservers = \"127.0.0.1\"\nport = $PORT\ninterval = 0\n</output>",
		want:     `returner="syslog" sends UDP packets`,
		effect: func(_ *testing.T, _, _, _ string, packet func(time.Duration) bool) bool {
			return packet(2 * time.Second)
		},
	},
	{
		name:     "returner terminal",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"terminal\"/>",
		want:     `returner="terminal" prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "returner terminal among others",
		template: "<group name=\"g\">\nkey {{ k }}\n</group>\n<output returner=\"self, terminal\"/>",
		want:     `returner="terminal" prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function",
		template: "<group name=\"g\">\nkey {{ k | print }}\n</group>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function through chain",
		template: "<vars>\nc = \"print\"\n</vars>\n<group name=\"g\">\nkey {{ k | chain(\"c\") }}\n</group>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "print match function in a child template",
		template: "<template>\n<template name=\"c\">\n<group name=\"g\">\nkey {{ k | print }}\n</group>\n</template>\n</template>",
		want:     `match function print prints to stdout`,
		effect:   printed("secret"),
	},
	{
		name:     "test input function",
		template: "<input name=\"Default_Input\" functions=\"test\"/>\n<group name=\"g\">\nkey {{ k }}\n</group>",
		want:     `input function test prints to stdout`,
		effect:   printed("Running input test function"),
	},
	{
		name:     "dns match function",
		template: "<group name=\"g\">\nkey {{ k | dns }}\n</group>",
		want:     `match function dns makes DNS queries`,
	},
	{
		name:     "rdns match function",
		template: "<group name=\"g\">\nkey {{ k | rdns }}\n</group>",
		want:     `match function rdns makes DNS queries`,
	},
}

// setUpSandboxCase makes a new working directory with the case's files
// and environment, and returns the template text and the UDP check.
func setUpSandboxCase(t *testing.T, c sandboxCase) (string, func(time.Duration) bool) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for name, text := range c.files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range c.env {
		t.Setenv(k, strings.ReplaceAll(v, "$DIR", dir))
	}
	tpl := c.template
	packet := func(time.Duration) bool { return false }
	if strings.Contains(tpl, "$PORT") {
		var port int
		port, packet = udpListener(t)
		tpl = strings.ReplaceAll(tpl, "$PORT", fmt.Sprint(port))
	}
	return tpl, packet
}

// TestSandboxRefusesSideEffects: with CompileOptions.Sandbox every side
// effect a template can cause fails the compile, with an error that
// matches ErrSandbox and names the tag, and doesn't happen; without it
// the template does what Python TTP does.
func TestSandboxRefusesSideEffects(t *testing.T) {
	for _, c := range sandboxCases {
		t.Run(c.name+"/off", func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if c.name == "python macro" {
				// gottp doesn't run Python macros (#104); what matters
				// is that nothing refused the template.
				if errors.Is(err, ErrSandbox) {
					t.Fatalf("CompileTemplate() = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.effect == nil {
				return
			}
			var res interface{}
			stdout, stderr := captureOutput(t, func() {
				res, err = ct.Parse(Inputs{"Default_Input": "key secret\n"}, nil, nil)
			})
			if err != nil {
				t.Fatal(err)
			}
			result := fmt.Sprint(mustJSON(t, res))
			if !c.effect(t, result, stdout, stderr, packet) {
				t.Errorf("side effect didn't happen: result %s, stdout %q", result, stdout)
			}
		})
		t.Run(c.name+"/on", func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			var err error
			stdout, stderr := captureOutput(t, func() {
				_, err = CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: true})
			})
			if !errors.Is(err, ErrSandbox) {
				t.Fatalf("CompileTemplateWithOptions(Sandbox) = %v, want ErrSandbox", err)
			}
			if !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "Sandbox option") {
				t.Errorf("error = %q, want it to contain %q and name the option", err, c.want)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "from-") {
				t.Errorf("error = %q shows a file's text", err)
			}
			if c.effect != nil && c.effect(t, "", stdout, stderr, packet) {
				t.Errorf("side effect happened")
			}
		})
	}
}

// mustJSON is the JSON text of v, for searching.
func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := jsonMarshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSandboxGroupInputReadsNoFile: a group's input= names a file Python
// TTP reads; with Sandbox it names only an input the caller passes, as in
// the browser build.
func TestSandboxGroupInputReadsNoFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data.txt", []byte("key from-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const tpl = "<group name=\"g\" input=\"data.txt\">\nkey {{ k }}\n</group>"
	off, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := off.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, "from-file") {
		t.Fatalf("without Sandbox the file isn't read: %s", got)
	}

	on, err := CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err = on.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); strings.Contains(got, "from-file") {
		t.Fatalf("with Sandbox the file is read: %s", got)
	}
	res, err = on.Parse(Inputs{"data.txt": "key passed\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, "passed") || strings.Contains(got, "from-file") {
		t.Fatalf("with Sandbox, input passed under the name = %s", got)
	}
}

// TestSandboxStarlarkPrintIsQuiet: a Starlark macro's print writes to
// stderr; with Sandbox it prints nothing, at compile and at parse.
func TestSandboxStarlarkPrintIsQuiet(t *testing.T) {
	const tpl = "<macro>\nprint(\"loaded-macro\")\ndef m(data):\n    print(\"ran-macro\")\n    return data\n</macro>\n<group name=\"g\" macro=\"m\">\nkey {{ k }}\n</group>"
	for _, sandboxed := range []bool{false, true} {
		var err error
		_, stderr := captureOutput(t, func() {
			var ct *CompiledTemplate
			if ct, err = CompileTemplateWithOptions(tpl, &CompileOptions{Sandbox: sandboxed}); err == nil {
				_, err = ct.Parse(Inputs{"Default_Input": "key a\n"}, nil, nil)
			}
		})
		if err != nil {
			t.Fatalf("Sandbox %v: %v", sandboxed, err)
		}
		printedAny := strings.Contains(stderr, "loaded-macro") || strings.Contains(stderr, "ran-macro")
		if sandboxed == printedAny {
			t.Errorf("Sandbox %v: stderr = %q", sandboxed, stderr)
		}
	}
}

// TestSandboxAllowsCustomFunctions: a custom function is the caller's, so
// Sandbox allows it even under a refused built-in's name.
func TestSandboxAllowsCustomFunctions(t *testing.T) {
	fns := &Functions{Match: map[string]MatchFunc{
		"print": func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) {
			return fmt.Sprint(v, "!"), nil
		},
	}}
	ct, err := CompileTemplateWithOptions("<group name=\"g\">\nkey {{ k | print }}\n</group>", &CompileOptions{Sandbox: true, Functions: fns})
	if err != nil {
		t.Fatal(err)
	}
	var res interface{}
	stdout, _ := captureOutput(t, func() {
		res, err = ct.Parse(Inputs{"Default_Input": "key a\n"}, nil, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); !strings.Contains(got, `"a!"`) || stdout != "" {
		t.Errorf("result = %s, stdout = %q", got, stdout)
	}
}

// TestSandboxDefaultIsTTP: nil options, and options without Sandbox,
// compile as CompileTemplate does.
func TestSandboxDefaultIsTTP(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("base.ttp", []byte("<group name=\"g\">\nkey {{ k }}\n</group>"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []*CompileOptions{nil, {}, {Functions: &Functions{}}} {
		if _, err := CompileTemplateWithOptions(`<extend template="base.ttp"/>`, opts); err != nil {
			t.Errorf("CompileTemplateWithOptions(%+v) = %v", opts, err)
		}
	}
}

// TestSandboxSaveLoad: the option is saved with the template;
// LoadCompiledTemplateWithOptions with Sandbox checks loaded bytes as the
// compile checks text; and a parse of a template marked sandboxed refuses
// the side effects it meets, however it was made.
func TestSandboxSaveLoad(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data.txt", []byte("key from-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const groupInput = "<group name=\"g\" input=\"data.txt\">\nkey {{ k }}\n</group>"
	sandboxed, err := CompileTemplateWithOptions(groupInput, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
		data, err := SaveCompiledTemplateToBytes(sandboxed, f)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadCompiledTemplateFromBytes(data, f)
		if err != nil {
			t.Fatal(err)
		}
		res, err := loaded.Parse(nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); strings.Contains(got, "from-file") {
			t.Errorf("%s: the loaded template lost Sandbox and read the file: %s", f, got)
		}
	}

	// A template without the option, saved, doesn't say Sandbox.
	plain, err := CompileTemplate(groupInput)
	if err != nil {
		t.Fatal(err)
	}
	data, err := SaveCompiledTemplate(plain, "json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Sandbox") {
		t.Errorf("a template compiled without Sandbox saves it: %s", data)
	}
	// Loaded with Sandbox, it is sandboxed whatever the bytes say.
	loaded, err := LoadCompiledTemplateWithOptions(data, FormatJSON, &CompileOptions{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := loaded.Parse(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); strings.Contains(got, "from-file") {
		t.Errorf("loaded with Sandbox, the template read the file: %s", got)
	}

	// Each case whose side effect shows in the compiled template fails to
	// load with Sandbox, and loads without.
	for _, c := range sandboxCases {
		if c.name == "python macro" || strings.Contains(c.template, "extend") || strings.Contains(c.template, "include") {
			// <extend> and include= files are read in at compile; a
			// python macro is no side effect, as gottp doesn't run it
			// (#104).
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, _ := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := LoadCompiledTemplateWithOptions(data, FormatJSON, nil); err != nil {
				t.Errorf("LoadCompiledTemplateWithOptions(nil) = %v", err)
			}
			_, err = LoadCompiledTemplateWithOptions(data, FormatJSON, &CompileOptions{Sandbox: true})
			if !errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("LoadCompiledTemplateWithOptions(Sandbox) = %v, want ErrSandbox naming %q", err, c.want)
			}
		})
	}
}

// TestSandboxParseRefusesMarkedTemplate: bytes that say Sandbox but hold
// a side effect (made by hand) fail at the parse, which prints, writes and
// reads nothing.
func TestSandboxParseRefusesMarkedTemplate(t *testing.T) {
	for _, c := range sandboxCases {
		switch c.name {
		case "python macro", "dns match function", "rdns match function":
			continue
		}
		if strings.Contains(c.template, "extend") || strings.Contains(c.template, "include") {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, packet := setUpSandboxCase(t, c)
			ct, err := CompileTemplate(tpl)
			if err != nil {
				t.Fatal(err)
			}
			data, err := SaveCompiledTemplateToBytes(ct, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			marked := markSandboxed(t, data)
			loaded, err := LoadCompiledTemplateFromBytes(marked, FormatJSON)
			if err != nil {
				t.Fatal(err)
			}
			var res interface{}
			stdout, stderr := captureOutput(t, func() {
				res, err = loaded.Parse(Inputs{"Default_Input": "key secret\n"}, nil, nil)
			})
			if !errors.Is(err, ErrSandbox) {
				t.Errorf("Parse = %v, %v; want ErrSandbox", res, err)
			}
			if c.effect(t, mustJSON(t, res), stdout, stderr, packet) {
				t.Errorf("side effect happened")
			}
		})
	}
}

// markSandboxed sets Sandbox in a template saved as JSON, and in its child
// templates.
func markSandboxed(t *testing.T, data []byte) []byte {
	t.Helper()
	var m map[string]interface{}
	if err := jsonUnmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	var mark func(m map[string]interface{})
	mark = func(m map[string]interface{}) {
		m["Sandbox"] = true
		if children, ok := m["Templates"].([]interface{}); ok {
			for _, c := range children {
				if cm, ok := c.(map[string]interface{}); ok {
					mark(cm)
				}
			}
		}
		if own, ok := m["Own"].(map[string]interface{}); ok {
			mark(own)
		}
	}
	mark(m)
	out, err := jsonMarshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSandboxPythonParser: ParserOptions.Sandbox makes AddTemplate read
// its argument only as template text, never as a file or directory, and
// refuses a template's side effects as CompileOptions.Sandbox does.
func TestSandboxPythonParser(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("dir", 0o755); err != nil {
		t.Fatal(err)
	}
	const fileTpl = "<group name=\"g\">\nkey {{ k }}\n</group>"
	for _, f := range []string{"t.ttp", "dir/a.ttp"} {
		if err := os.WriteFile(f, []byte(fileTpl), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	parse := func(p *PythonParser) string {
		t.Helper()
		p.AddInput("key secret\n", "")
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		return mustJSON(t, p.Result())
	}
	for _, path := range []string{"t.ttp", "dir"} {
		off := NewParser()
		if err := off.AddTemplate(path); err != nil {
			t.Fatal(err)
		}
		if got := parse(off); !strings.Contains(got, "secret") {
			t.Errorf("AddTemplate(%q) without Sandbox didn't read it: %s", path, got)
		}
		on := NewParserWithOptions(&ParserOptions{Sandbox: true})
		// As template text, the path is a template without groups.
		_ = on.AddTemplate(path)
		if got := parse(on); strings.Contains(got, "secret") {
			t.Errorf("AddTemplate(%q) with Sandbox read it: %s", path, got)
		}
	}
	// What looks like a path fails, whether a file is there or not, so
	// the error says nothing about which files exist; other text is a
	// template.
	for _, c := range []struct {
		arg      string
		wantFail bool
	}{
		{"t.ttp", true}, {"missing.ttp", true}, {"dir/a.ttp", true}, {"dir/missing", true},
		{`C:\t\x`, true}, {"notes.TXT", true}, {"ttp://misc/x.txt", true}, {"  t.ttp\n", true},
		{"dir", false}, {"key {{ k }}", false}, {"<group>a/b {{ x }}</group>", false}, {"a/b\nkey {{ k }}", false},
	} {
		err := NewParserWithOptions(&ParserOptions{Sandbox: true}).AddTemplate(c.arg)
		if c.wantFail && (!errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), "template's text")) {
			t.Errorf("AddTemplate(%q) with Sandbox = %v, want ErrSandbox asking for the text", c.arg, err)
		}
		if !c.wantFail && err != nil {
			t.Errorf("AddTemplate(%q) with Sandbox = %v, want nil", c.arg, err)
		}
	}
	for _, c := range sandboxCases {
		if c.name == "python macro" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			tpl, _ := setUpSandboxCase(t, c)
			err := NewParserWithOptions(&ParserOptions{Sandbox: true}).AddTemplate(tpl)
			if !errors.Is(err, ErrSandbox) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("AddTemplate = %v, want ErrSandbox naming %q", err, c.want)
			}
			if err := NewParserWithOptions(nil).AddTemplate(tpl); err != nil {
				t.Errorf("AddTemplate without Sandbox = %v", err)
			}
		})
	}
}

func jsonMarshal(v interface{}) ([]byte, error)   { return json.Marshal(v) }
func jsonUnmarshal(b []byte, v interface{}) error { return json.Unmarshal(b, v) }

// TestSandboxRootFlagCoversChildTemplates: bytes that mark only the root
// template Sandbox (made by hand) sandbox its child templates too, in each
// format: a child's print and <input url> fail the parse, and nothing is
// printed or read.
func TestSandboxRootFlagCoversChildTemplates(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "s.txt")
	if err := os.WriteFile(secret, []byte("from-file line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tpl := `<template><group name="g">interface {{ x | print }}</group></template>` +
		`<template><input name="i" url="` + filepath.ToSlash(secret) + `"/><group name="h">{{ y }} line</group></template>`
	ct, err := CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	if len(ct.compiled.Templates) != 2 {
		t.Fatalf("want 2 child templates, got %d", len(ct.compiled.Templates))
	}
	// Mark the root only, as tampered bytes may.
	ct.compiled.Sandbox = true
	defer func() { ct.compiled.Sandbox = false }()

	check := func(t *testing.T, loaded *CompiledTemplate) {
		t.Helper()
		var res interface{}
		stdout, stderr := captureOutput(t, func() {
			res, err = loaded.Parse(Inputs{"Default_Input": "interface secret\n"}, nil, nil)
		})
		if !errors.Is(err, ErrSandbox) {
			t.Errorf("Parse = %s, %v; want ErrSandbox", mustJSON(t, res), err)
		}
		if strings.Contains(stdout+stderr, "secret") {
			t.Errorf("a child template printed: stdout %q stderr %q", stdout, stderr)
		}
		if got := mustJSON(t, res); strings.Contains(got, "from-file") {
			t.Errorf("a child template read the file: %s", got)
		}
	}
	for _, f := range []SerializationFormat{FormatGob, FormatJSON, FormatYAML} {
		t.Run(string(f), func(t *testing.T) {
			data, err := SaveCompiledTemplateToBytes(ct, f)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadCompiledTemplateFromBytes(data, f)
			if err != nil {
				t.Fatal(err)
			}
			for i, c := range loaded.compiled.Templates {
				if !c.Sandbox {
					t.Errorf("child template %d isn't marked Sandbox after load", i)
				}
			}
			check(t, loaded)
		})
	}

	// The reviewer's PoC: JSON saved without the option, "Sandbox":true
	// added to the root only, loaded with LoadCompiledTemplate.
	ct.compiled.Sandbox = false
	data, err := SaveCompiledTemplate(ct, "json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := jsonUnmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m["Sandbox"] = true
	marked, err := jsonMarshal(m)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadCompiledTemplate(marked, "json")
	if err != nil {
		t.Fatal(err)
	}
	check(t, loaded)

	// Defence in depth: a root marked after load (not through SetSandbox)
	// still sandboxes its children's runtimes.
	plain, err := LoadCompiledTemplate(data, "json")
	if err != nil {
		t.Fatal(err)
	}
	plain.compiled.Sandbox = true
	check(t, plain)
}

// hostAccessGuards are the files outside internal/sandbox that may touch
// the host directly, and how each is guarded against a template the
// Sandbox option (CompileOptions.Sandbox) refuses, or why no template
// reaches it. Every other read of a file or the environment, write,
// network use or print must go through a sandbox.Policy.
var hostAccessGuards = map[string]string{
	"internal/yang/loader.go":               "YANGModules.Files and URLs are paths the caller passes in ParseOptions, never a template",
	"internal/input/loader.go":              "input.Loader (LoadFile, LoadDirectory, LoadURL) is called only by tests; no template reaches it",
	"internal/variable/loader.go":           "variable.Loader.LoadFromFile is called by nothing a template reaches",
	"internal/compiled/runtime.go":          "printTerminal (returner=\"terminal\") runs only after Runtime.runOutput's policy check, and compiler.CheckSandbox refuses the returner",
	"internal/functions/match/more.go":      "the print match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/match/dns.go":       "the dns match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/match/rdns.go":      "the rdns match function: compiler.CheckSandbox and Runtime.getMatchFunc refuse it (compiler.SideEffectFunction)",
	"internal/functions/input/functions.go": "the test input function: compiler.CheckSandbox and Runtime.getInputFunc refuse it (compiler.SideEffectFunction)",
	"excel/excel.go":                        "format=\"excel\" with update reads the workbook only after Runtime.runOutput's policy check (compiler.CheckSandbox refuses it), and SaveXLSX runs only from returners.File, which checks its policy first",
	"editor/wasm/main.go":                   "the browser editor's syscall/js bridge only sets the global gottp object the page calls; it calls no JavaScript a template names",
	"editor/wasm/engine.go":                 "the browser editor's parser library calls only copy the files the page passes in and return the engine's JSON; they call no JavaScript a template names",
}

// hostAccessLinknames are the //go:linkname directives outside
// internal/sandbox that reach no host, each by its file and its exact
// text, and why. A linkname reaches any function, unexported ones
// included, so every other directive, in these files or any other, is
// host access still, and a file listed here has no other pass: the rest
// of what it does is scanned as before.
var hostAccessLinknames = map[string]string{
	"internal/macro/jsbuiltins.go //go:linkname gojaCreateDataProperty github.com/dop251/goja.createDataProperty":               "goja's own CreateDataProperty on a JavaScript object of the macro's VM, for the JSON.parse reviver walk (PR #997): it runs only goja's object model and the script's own Proxy traps, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaGet github.com/dop251/goja.(*Object).get":                                   "goja's own property read on a JavaScript object of the macro's VM, for the JSON.parse reviver walk and flat (PR #997): it runs only goja's object model and the script's own getters and Proxy traps, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaDelete github.com/dop251/goja.(*Object).delete":                             "goja's own property delete on a JavaScript object of the macro's VM, for the JSON.parse reviver walk (PR #997): it runs only goja's object model and the script's own Proxy traps, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaObjectKeys github.com/dop251/goja.(*Runtime).object_keys":                   "goja's own Object.keys of a JavaScript object of the macro's VM, for the JSON.parse reviver walk (PR #997): it runs only goja's object model and the script's own Proxy traps, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaToCallable github.com/dop251/goja.(*Runtime).toCallable":                    "goja's own callable of the JSON.parse reviver, a function of the macro's VM, as goja's walk calls it (PR #997 round 6): calling it runs only the script's own function, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaIsArray github.com/dop251/goja.isArray":                                     "goja's own IsArray of a JavaScript object of the macro's VM, for the JSON.parse reviver walk and flat (PR #997 round 6): it reads only goja's object model (a Proxy's target)",
	"internal/macro/jsbuiltins.go //go:linkname gojaPlainKeys github.com/dop251/goja.(*baseObject).stringKeys":                  "goja's own enumerable string keys of an ordinary JavaScript object of the macro's VM, for the JSON.parse reviver walk (PR #997 round 6): it reads only the object's own property names, and is called only on an object whose implementation is *baseObject",
	"internal/macro/jsbuiltins.go //go:linkname gojaHasProperty github.com/dop251/goja.(*Object).hasProperty":                   "goja's own HasProperty on a JavaScript object of the macro's VM, for flat as goja runs it (PR #997 round 6): it runs only goja's object model and the script's own Proxy traps, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaArraySpeciesCreate github.com/dop251/goja.arraySpeciesCreate":               "goja's own ArraySpeciesCreate for a JavaScript object of the macro's VM, for flat as goja runs it (PR #997 round 6): it runs only goja's object model and the script's own species constructor and getters, under the same guards",
	"internal/macro/jsbuiltins.go //go:linkname gojaCreateDataPropertyOrThrow github.com/dop251/goja.createDataPropertyOrThrow": "goja's own CreateDataPropertyOrThrow on a JavaScript object of the macro's VM, for flat as goja runs it (PR #997 round 6): it runs only goja's object model and the script's own Proxy traps, under the same guards",
	"internal/macro/jsregexp2.go //go:linkname gojaEscapeInvalidUtf16 github.com/dop251/goja.escapeInvalidUtf16":                "goja's own rewrite of a RegExp source's unpaired surrogates as \\u escapes, so gottp counts regexp2's depth on the text goja gives it (PR #997 round 8): it reads only the string",
	"internal/macro/jsregexp2.go //go:linkname gojaRegexpToUtf16 github.com/dop251/goja.convertRegexpToUtf16":                   "goja's own rewrite of a pattern's astral characters as \\u escape pairs, without the u flag, so gottp counts regexp2's depth on the text goja gives it (PR #997 round 8): it reads only the string",
	"internal/macro/jsregexp2.go //go:linkname gojaRegexpToUnicode github.com/dop251/goja.convertRegexpToUnicode":               "goja's own rewrite of a pattern's \\u escape pairs as astral characters, with the u flag, so gottp counts regexp2's depth on the text goja gives it (PR #997 round 8): it reads only the string",
}

// linknameModules are the module versions the hostAccessLinknames
// targets were reviewed against: a linkname reaches a function by name
// with no check of its signature, so a module update that changes one
// breaks memory safety silently, at run time (PR #997 round 7).
var linknameModules = map[string]string{
	"github.com/dop251/goja": "v0.0.0-20251103141225-af2ceb9156d7",
}

// TestLinknameModuleVersions: the build links each module a reviewed
// //go:linkname targets at the version it was reviewed against, and
// every such module is listed. It asks go list -m which version the
// build resolves, so a replace directive that swaps in another version
// or a fork fails it, and an exclude block or a second require line
// doesn't (PR #997 round 8). A test binary's debug.ReadBuildInfo lists
// no modules, so it can't say.
func TestLinknameModuleVersions(t *testing.T) {
	linked := func(module string) string {
		out, err := exec.Command("go", "list", "-m", "-f", "{{.Version}}{{with .Replace}} replaced by {{.Path}} {{.Version}}{{end}}", module).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -m %s: %v: %s", module, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for key := range hostAccessLinknames {
		// key is "file //go:linkname local target"; the target's package
		// path ends at the first "." after its last "/".
		target := strings.Fields(key)[3]
		slash := strings.LastIndex(target, "/")
		target = target[:slash+strings.Index(target[slash:], ".")]
		if _, ok := linknameModules[target]; !ok {
			t.Errorf("%s targets module %s, which linknameModules doesn't list: add it at the version its linknames were reviewed against", key, target)
		}
	}
	for module, reviewed := range linknameModules {
		if got := linked(module); got != reviewed {
			t.Errorf("the build links %s %q, but its //go:linkname targets (hostAccessLinknames, in internal/macro/jsbuiltins.go and jsregexp2.go) were reviewed against %s: re-check each linkname's signature, and what the target does, against the new version (and jsTypes, which reads goja's types by reflection), then update linknameModules", module, got, reviewed)
		}
	}
}

// hostAccessUnlisted is found, the places hostAccessInSource found in
// the file at path, less the directives hostAccessLinknames lists for
// that file, each of which it marks in listed.
func hostAccessUnlisted(path string, found []string, listed map[string]bool) []string {
	var out []string
	for _, f := range found {
		_, text, _ := strings.Cut(f, ": ")
		if key := path + " " + text; hostAccessLinknames[key] != "" {
			listed[key] = true
			continue
		}
		out = append(out, f)
	}
	return out
}

// hostAccess reports whether the selector pkg.name, in a file that imports
// pkg from path, touches the host: reads a file or the environment,
// writes, uses the network, starts a process or prints.
func hostAccess(path, name string) bool {
	switch path {
	case "os":
		switch name {
		case "ReadFile", "Open", "OpenFile", "OpenInRoot", "OpenRoot", "Create", "CreateTemp", "Stat", "Lstat",
			"ReadDir", "Readlink", "Getenv", "LookupEnv", "Environ", "ExpandEnv", "WriteFile",
			"Mkdir", "MkdirAll", "MkdirTemp", "Remove", "RemoveAll", "Rename", "Chdir", "Chmod",
			"Chown", "Chtimes", "Truncate", "Link", "Symlink", "DirFS", "CopyFS", "Hostname", "Getwd",
			"UserHomeDir", "UserCacheDir", "UserConfigDir", "Executable", "StartProcess",
			"Setenv", "Unsetenv", "Clearenv", "NewFile", "Pipe", "Lchown",
			"Stdout", "Stderr", "Stdin":
			return true
		}
	case "io/ioutil", "os/exec", "os/user", "syscall", "syscall/js", "plugin", "log", "log/slog", "log/syslog",
		"net/rpc", "net/smtp", "golang.org/x/sys/unix", "golang.org/x/sys/windows", "golang.org/x/sys/plan9", "C":
		return true
	case "crypto/tls":
		return strings.HasPrefix(name, "Dial") || strings.HasPrefix(name, "Listen") || name == "LoadX509KeyPair"
	case "archive/zip":
		return name == "OpenReader"
	case "text/template", "html/template":
		return name == "ParseFiles" || name == "ParseGlob" || name == "ParseFS"
	case "debug/elf", "debug/macho", "debug/pe", "debug/plan9obj", "debug/buildinfo":
		return name == "Open" || name == "ReadFile" || name == "OpenFat"
	case "path/filepath":
		switch name {
		case "Glob", "Walk", "WalkDir", "Abs", "EvalSymlinks":
			return true
		}
	case "net":
		return name == "DefaultResolver" || strings.HasPrefix(name, "Dial") || strings.HasPrefix(name, "Listen") ||
			strings.HasPrefix(name, "Lookup") || strings.HasPrefix(name, "Resolve") || strings.HasPrefix(name, "File")
	case "net/http":
		switch name {
		case "Get", "Post", "Head", "PostForm", "NewRequest", "NewRequestWithContext", "DefaultClient",
			"Client", "Transport", "DefaultTransport", "Serve", "ListenAndServe", "ListenAndServeTLS":
			return true
		}
	case "fmt":
		return name == "Print" || name == "Printf" || name == "Println"
	case "github.com/xuri/excelize/v2":
		return name == "OpenFile"
	}
	return false
}

// hostAccessIn returns the places in the Go file at path that touch the
// host (hostAccessInSource).
func hostAccessIn(t *testing.T, path string) []string {
	t.Helper()
	found, err := hostAccessInSource(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// hostAccessInSource returns the places in the Go source src (read from
// filename when src is nil) that touch the host: hostAccess, a .SaveAs
// method call, the print and println built-ins, a dot-import (which hides
// the package of every name it brings in), cgo (import "C") and a
// //go:linkname directive (which reaches any function, unexported ones
// included).
func hostAccessInSource(filename string, src interface{}) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var found []string
	imports := map[string]string{} // local name -> import path
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if p == "github.com/xuri/excelize/v2" {
			name = "excelize"
		}
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch {
		case name == ".":
			found = append(found, fmt.Sprintf("%s: import . %q", fset.Position(imp.Pos()), p))
		case p == "C":
			found = append(found, fmt.Sprintf("%s: import \"C\" (cgo)", fset.Position(imp.Pos())))
		}
		imports[name] = p
	}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//go:linkname") {
				found = append(found, fmt.Sprintf("%s: %s", fset.Position(c.Pos()), c.Text))
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok {
				if p, ok := imports[id.Name]; ok && hostAccess(p, n.Sel.Name) {
					found = append(found, fmt.Sprintf("%s: %s.%s", fset.Position(n.Pos()), id.Name, n.Sel.Name))
					return true
				}
			}
			if n.Sel.Name == "SaveAs" {
				found = append(found, fmt.Sprintf("%s: .SaveAs", fset.Position(n.Pos())))
			}
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
				found = append(found, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), id.Name))
			}
		}
		return true
	})
	return found, nil
}

// TestHostAccessScanFindsEachWay: each way TestHostAccessGoesThroughSandbox
// looks for is found in a snippet, and code without host access isn't.
func TestHostAccessScanFindsEachWay(t *testing.T) {
	cases := []struct {
		name, src string
		want      bool
	}{
		{"os.ReadFile", `import "os"; var _, _ = os.ReadFile("x")`, true},
		{"renamed os", `import o "os"; var _ = o.Getenv("x")`, true},
		{"os.Setenv", `import "os"; var _ = os.Setenv("x", "y")`, true},
		{"os.NewFile", `import "os"; var _ = os.NewFile(1, "stdout")`, true},
		{"filepath.Glob", `import "path/filepath"; var _, _ = filepath.Glob("*")`, true},
		{"net.Dial", `import "net"; var _, _ = net.Dial("udp", "h:1")`, true},
		{"http.Get", `import "net/http"; var _, _ = http.Get("http://h")`, true},
		{"exec", `import "os/exec"; var _ = exec.Command("sh")`, true},
		{"syscall", `import "syscall"; var _, _ = syscall.Open("x", 0, 0)`, true},
		{"log", `import "log"; func f() { log.Println("x") }`, true},
		{"log/slog", `import "log/slog"; func f() { slog.Info("x") }`, true},
		{"log/syslog", `import "log/syslog"; var _, _ = syslog.New(0, "x")`, true},
		{"crypto/tls.Dial", `import "crypto/tls"; var _, _ = tls.Dial("tcp", "h:1", nil)`, true},
		{"os/user.Current", `import "os/user"; var _, _ = user.Current()`, true},
		{"unix.Open", `import "golang.org/x/sys/unix"; var _, _ = unix.Open("x", 0, 0)`, true},
		{"windows", `import "golang.org/x/sys/windows"; var _, _ = windows.Getenv("x")`, true},
		{"syscall/js", `import "syscall/js"; var _ = js.Global()`, true},
		{"zip.OpenReader", `import "archive/zip"; var _, _ = zip.OpenReader("x")`, true},
		{"template.ParseFiles", `import "text/template"; var _, _ = template.ParseFiles("x")`, true},
		{"elf.Open", `import "debug/elf"; var _, _ = elf.Open("x")`, true},
		{"excelize.OpenFile", `import "github.com/xuri/excelize/v2"; var _, _ = excelize.OpenFile("x")`, true},
		{"fmt.Println", `import "fmt"; func f() { fmt.Println("x") }`, true},
		{"println", `func f() { println("x") }`, true},
		{".SaveAs", `func f(w interface{ SaveAs(string) error }) { _ = w.SaveAs("x") }`, true},
		{"dot-import", `import . "os"; var _, _ = ReadFile("x")`, true},
		{"dot-import of a harmless package", `import . "strings"; var _ = ToUpper("x")`, true},
		{"cgo", "// #include <stdio.h>\nimport \"C\"\nfunc f() { C.puts(nil) }", true},
		{"go:linkname", "import _ \"unsafe\"\n//go:linkname readFile os.ReadFile\nfunc readFile(string) ([]byte, error)", true},

		{"fmt.Sprintf", `import "fmt"; var _ = fmt.Sprintf("x")`, false},
		{"filepath.Join", `import "path/filepath"; var _ = filepath.Join("a", "b")`, false},
		{"os.IsNotExist", `import "os"; var _ = os.IsNotExist(nil)`, false},
		{"net.ParseIP", `import "net"; var _ = net.ParseIP("1.1.1.1")`, false},
		{"tls.Config", `import "crypto/tls"; var _ tls.Config`, false},
		{"template.New", `import "text/template"; var _ = template.New("x")`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, err := hostAccessInSource("snippet.go", "package p\n"+c.src+"\n")
			if err != nil {
				t.Fatal(err)
			}
			if got := len(found) > 0; got != c.want {
				t.Errorf("found %v, want host access %v", found, c.want)
			}
		})
	}
}

// TestHostAccessLinknamesExact: hostAccessLinknames passes only the
// directive it lists, in the file it lists it for: another directive in
// that file, the same one in another file, or one with another target
// or local name is still host access.
func TestHostAccessLinknamesExact(t *testing.T) {
	const file = "internal/macro/jsbuiltins.go"
	const listed = "//go:linkname gojaGet github.com/dop251/goja.(*Object).get"
	if hostAccessLinknames[file+" "+listed] == "" {
		t.Fatalf("%s isn't listed for %s", listed, file)
	}
	for _, c := range []struct {
		path, text string
		pass       bool
	}{
		{file, listed, true},
		{"internal/macro/javascript.go", listed, false},
		{file, "//go:linkname gojaGet os.ReadFile", false},
		{file, "//go:linkname readFile github.com/dop251/goja.(*Object).get", false},
		{file, "//go:linkname readFile os.ReadFile", false},
		{file, "os.ReadFile", false},
	} {
		found := []string{c.path + ":10:1: " + c.text}
		left := hostAccessUnlisted(c.path, found, map[string]bool{})
		if got := len(left) == 0; got != c.pass {
			t.Errorf("%s in %s: passed %v, want %v", c.text, c.path, got, c.pass)
		}
	}
}

// TestHostAccessGoesThroughSandbox fails when Go code outside
// internal/sandbox reads a file or the environment, writes, uses the
// network or prints, unless hostAccessGuards says how that file is guarded:
// a new way for a template to read a file must take a sandbox.Policy, so
// the Sandbox option covers it. Tests, examples and cmd/gottp (programs of
// their own, which no template reaches) and the Python TTP sources are not
// scanned.
func TestHostAccessGoesThroughSandbox(t *testing.T) {
	seen, listed := map[string]bool{}, map[string]bool{}
	var unguarded []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch path {
			case "ttp-original", "examples", "cmd/gottp", "test", "internal/sandbox", ".git":
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") && path != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		path = filepath.ToSlash(path)
		found := hostAccessUnlisted(path, hostAccessIn(t, path), listed)
		if len(found) == 0 {
			return nil
		}
		seen[path] = true
		if _, ok := hostAccessGuards[path]; !ok {
			unguarded = append(unguarded, found...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(unguarded)
	for _, u := range unguarded {
		t.Errorf("%s touches the host outside internal/sandbox: go through a sandbox.Policy, or say in hostAccessGuards how the file is guarded", u)
	}
	for key := range hostAccessLinknames {
		if !listed[key] {
			t.Errorf("hostAccessLinknames lists %s, which is no longer there: remove it", key)
		}
	}
	for path := range hostAccessGuards {
		if !seen[path] {
			t.Errorf("hostAccessGuards lists %s, which no longer touches the host: remove it", path)
		}
	}
	// The scan finds what it looks for.
	if !seen["internal/compiled/runtime.go"] {
		t.Error("the scan found nothing in internal/compiled/runtime.go")
	}
}
